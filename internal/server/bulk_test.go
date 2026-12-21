package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/checks"
	"github.com/metadatarr/metadatarr/internal/tmdb"
)

type bulkResponse struct {
	Job *struct {
		ID    int64  `json:"id"`
		State string `json:"state"`
		Items []struct {
			Key    string `json:"rating_key"`
			Title  string `json:"title"`
			Status string `json:"status"`
			Reason string `json:"reason"`
			After  string `json:"after"`
		} `json:"items"`
	} `json:"job"`
}

// waitBulk waits until the bulk job is in state.
func (e *testEnv) waitBulk(state string) bulkResponse {
	e.t.Helper()
	var b bulkResponse
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		b = bulkResponse{}
		e.do(http.MethodGet, "/api/bulk", "").decode(e.t, &b)
		if b.Job != nil && b.Job.State == state {
			return b
		}
	}
	e.t.Fatalf("bulk job never got %s: %+v", state, b.Job)
	return b
}

func (b bulkResponse) item(t *testing.T, key string) (status, reason, after string) {
	t.Helper()
	for _, it := range b.Job.Items {
		if it.Key == key {
			return it.Status, it.Reason, it.After
		}
	}
	t.Fatalf("no bulk item %s", key)
	return
}

func TestBulkActions(t *testing.T) {
	t.Parallel()
	e := configured(t)
	seedLibrary(e) // 101 linked, with a TMDB logo; 102 a suggested match (Heat)
	e.do(http.MethodPut, "/api/settings", `{"tmdb_token":"tmdb-token"}`)
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}

	// Prepare: a preview per row, nothing written.
	if r := e.do(http.MethodPost, "/api/bulk", `{"action":"logo","keys":["101","102"]}`); r.Code != http.StatusOK {
		t.Fatalf("start = %d %s", r.Code, r.Body)
	}
	b := e.waitBulk(bulkReady)
	if s, _, after := b.item(t, "101"); s != bulkReady || !strings.Contains(after, "/l.png") {
		t.Errorf("101 = %s %s", s, after)
	}
	if s, reason, _ := b.item(t, "102"); s != bulkSkipped || !strings.Contains(reason, "no logo") {
		t.Errorf("102 = %s %s", s, reason)
	}
	if w := e.pms.Writes(); len(w) != 0 {
		t.Fatalf("preparing wrote to Plex: %v", w)
	}
	// The Jobs page lists it, waiting for a review.
	var jobs struct {
		Others []otherJob `json:"others"`
	}
	e.do(http.MethodGet, "/api/jobs?state=ready", "").decode(t, &jobs)
	if len(jobs.Others) != 1 || jobs.Others[0].Kind != "bulk" || jobs.Others[0].Step != "1 change to review" || jobs.Others[0].Href != "/review/batch" {
		t.Errorf("jobs others = %+v", jobs.Others)
	}
	// "Change…": only one of the item's own images, and nothing is written.
	for body, want := range map[string]int{
		`{"id":%d,"image":{"source":"tmdb","file_path":"/other.png"}}`: http.StatusBadRequest,
		`{"id":%d,"image":{"source":"ai","id":"nope"}}`:                http.StatusBadRequest,
		`{"id":%d,"text":"words"}`:                                     http.StatusBadRequest,
		`{"id":%d,"image":{"file_path":"/l.png"}}`:                     http.StatusOK,
	} {
		if r := e.do(http.MethodPut, "/api/bulk/items/101", fmt.Sprintf(body, b.Job.ID)); r.Code != want {
			t.Errorf("change to %s = %d %s, want %d", body, r.Code, r.Body, want)
		}
	}
	if r := e.do(http.MethodPut, "/api/bulk/items/101", `{"id":99,"image":{"file_path":"/l.png"}}`); r.Code != http.StatusConflict {
		t.Errorf("change another job = %d", r.Code)
	}
	if w := e.pms.Writes(); len(w) != 0 {
		t.Fatalf("changing a row wrote to Plex: %v", w)
	}
	if r := e.do(http.MethodPost, "/api/bulk/apply", `{"id":99,"keys":["101"]}`); r.Code != http.StatusConflict {
		t.Errorf("apply another job = %d", r.Code)
	}
	if r := e.do(http.MethodPost, "/api/bulk/apply", fmt.Sprintf(`{"id":%d,"keys":["102"]}`, b.Job.ID)); r.Code != http.StatusBadRequest {
		t.Errorf("apply a skipped row = %d", r.Code)
	}

	// Apply: the item's own artwork route, for the checked rows.
	if r := e.do(http.MethodPost, "/api/bulk/apply", fmt.Sprintf(`{"id":%d,"keys":["101","102"]}`, b.Job.ID)); r.Code != http.StatusOK {
		t.Fatalf("apply = %d %s", r.Code, r.Body)
	}
	b = e.waitBulk(bulkDone)
	if s, reason, _ := b.item(t, "101"); s != bulkApplied {
		t.Errorf("101 after apply = %s %s", s, reason)
	}
	if w := strings.Join(e.pms.Writes(), "\n"); !strings.Contains(w, "POST /library/metadata/101/clearLogos?url=https%3A%2F%2Fimage.tmdb.org%2Ft%2Fp%2Foriginal%2Fl.png") {
		t.Errorf("apply writes = %s", w)
	}

	// Confirm a suggested TMDB match.
	e.do(http.MethodPost, "/api/bulk", `{"action":"match","keys":["102","101"]}`)
	b = e.waitBulk(bulkReady)
	if s, reason, _ := b.item(t, "102"); s != bulkReady || reason != "Heat (1995)" {
		t.Errorf("102 match = %s %s", s, reason)
	}
	if s, _, _ := b.item(t, "101"); s != bulkSkipped {
		t.Errorf("101 (already linked) = %s", s)
	}
	e.do(http.MethodPost, "/api/bulk/apply", fmt.Sprintf(`{"id":%d,"keys":["102"]}`, b.Job.ID))
	e.waitBulk(bulkDone)
	if n := e.links()["linked"]; n != 2 {
		t.Errorf("linked after confirming = %d", n)
	}

	for _, body := range []string{`{}`, `{"action":"theme","keys":["101"]}`, `{"action":"logo","keys":[]}`,
		`{"action":"ai_text","keys":["101"]}`, `{"action":"logo","field":"summary","keys":["101"]}`} {
		if r := e.do(http.MethodPost, "/api/bulk", body); r.Code != http.StatusBadRequest {
			t.Errorf("start %s = %d", body, r.Code)
		}
	}
	if r := e.do(http.MethodDelete, "/api/bulk", ""); r.Code != http.StatusNoContent {
		t.Errorf("clear = %d", r.Code)
	}
}

func TestBulkRequiresSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, m := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
		if r := e.do(m, "/api/bulk", `{}`); r.Code != http.StatusUnauthorized {
			t.Errorf("%s = %d", m, r.Code)
		}
	}
	if r := e.do(http.MethodPost, "/api/bulk/apply", `{}`); r.Code != http.StatusUnauthorized {
		t.Errorf("apply = %d", r.Code)
	}
}

// A restart keeps the job: a prepared one is back as it was, an interrupted
// preparation carries on with the rows left, and an interrupted "Write to
// Plex" writes the checked rows not written yet, and only those (#233).
func TestBulkSurvivesRestart(t *testing.T) {
	t.Parallel()
	e := configured(t)
	seedLibrary(e) // 101 linked, with a TMDB logo; 102 a suggested match (Heat)
	e.do(http.MethodPut, "/api/settings", `{"tmdb_token":"tmdb-token"}`)
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}
	restart := func() {
		srv := httptest.NewServer(New(testUI(), e.deps))
		t.Cleanup(srv.Close)
		e.srv = srv
	}
	ctx := context.Background()

	// A prepared job is back after a restart, and can be applied.
	e.do(http.MethodPost, "/api/bulk", `{"action":"logo","keys":["101","102"]}`)
	before := e.waitBulk(bulkReady)
	restart()
	b := e.waitBulk(bulkReady)
	if b.Job.ID != before.Job.ID || len(b.Job.Items) != 2 {
		t.Fatalf("after a restart: %+v", b.Job)
	}
	if s, _, after := b.item(t, "101"); s != bulkReady || !strings.Contains(after, "/l.png") {
		t.Errorf("101 after a restart = %s %s", s, after)
	}
	if s, reason, _ := b.item(t, "102"); s != bulkSkipped || !strings.Contains(reason, "no logo") {
		t.Errorf("102 after a restart = %s %s", s, reason)
	}

	// An apply cut off by a restart: 101 checked and not written yet.
	job, err := e.deps.Bulk.Load(ctx)
	if err != nil || job == nil {
		t.Fatalf("load = %v %v", job, err)
	}
	job.State, job.Items[0].Queued = bulkApplying, true
	if err := e.deps.Bulk.Save(ctx, job, 0); err != nil {
		t.Fatal(err)
	}
	if w := e.pms.Writes(); len(w) != 0 {
		t.Fatalf("writes before the restart: %v", w)
	}
	restart()
	b = e.waitBulk(bulkDone)
	if s, reason, _ := b.item(t, "101"); s != bulkApplied {
		t.Errorf("101 after the resumed apply = %s %s", s, reason)
	}
	if s, _, _ := b.item(t, "102"); s != bulkSkipped {
		t.Errorf("102 after the resumed apply = %s", s)
	}
	if w := e.pms.Writes(); len(w) != 2 || !strings.Contains(w[0], "/library/metadata/101/clearLogos") { // the logo, then its lock
		t.Errorf("resumed apply writes = %v", w)
	}
	// Done is kept too, and a restart does not write again.
	restart()
	if b := e.waitBulk(bulkDone); len(b.Job.Items) != 2 {
		t.Errorf("done after a restart: %+v", b.Job)
	}
	if w := e.pms.Writes(); len(w) != 2 {
		t.Errorf("writes after another restart = %v", w)
	}

	// A preparation cut off by a restart: 102 prepared, 101 still pending.
	e.do(http.MethodPost, "/api/bulk", `{"action":"match","keys":["102","101"]}`)
	e.waitBulk(bulkReady)
	job, _ = e.deps.Bulk.Load(ctx)
	job.State = bulkPreparing
	job.Items[1] = bulkItem{Key: "101", Title: "101", Status: bulkPending}
	if err := e.deps.Bulk.Save(ctx, job, 1); err != nil {
		t.Fatal(err)
	}
	restart()
	b = e.waitBulk(bulkReady)
	if s, reason, _ := b.item(t, "102"); s != bulkReady || reason != "Heat (1995)" {
		t.Errorf("102 kept = %s %s", s, reason)
	}
	if s, _, _ := b.item(t, "101"); s != bulkSkipped {
		t.Errorf("101 prepared after the restart = %s", s)
	}
	if r := e.do(http.MethodPost, "/api/bulk/apply", fmt.Sprintf(`{"id":%d,"keys":["102"]}`, b.Job.ID)); r.Code != http.StatusOK {
		t.Fatalf("apply after a restart = %d %s", r.Code, r.Body)
	}
	if s, reason, _ := e.waitBulk(bulkDone).item(t, "102"); s != bulkApplied {
		t.Errorf("102 applied = %s %s", s, reason)
	}

	// Cleared stays cleared.
	if r := e.do(http.MethodDelete, "/api/bulk", ""); r.Code != http.StatusNoContent {
		t.Fatalf("clear = %d", r.Code)
	}
	restart()
	var got bulkResponse
	e.do(http.MethodGet, "/api/bulk", "").decode(t, &got)
	if got.Job != nil {
		t.Errorf("after clear and a restart: %+v", got.Job)
	}
}

func TestBulkDoubts(t *testing.T) {
	t.Parallel()
	d := checks.ItemDetail{}
	d.RatingKey, d.Title, d.Year, d.TargetLanguage = "1", "Le Port", 2019, "fr"
	image := func(lang string, unknown bool, w, h int) string {
		var it bulkItem
		setBulkImage(&it, d, "logo", &checks.LogoCandidate{Source: checks.SourceTMDB, FilePath: "/a.png", Language: lang, LangUnknown: unknown, Width: w, Height: h})
		return it.Lang + "/" + it.Doubt
	}
	for _, c := range [][2]string{
		{image("fr", false, 1000, 300), "fr/"}, {image("en", false, 1000, 300), "en/language"}, {image("", false, 1000, 300), "none/"},
		{image("", true, 0, 0), "/"}, {image("fr", false, 300, 90), "fr/small"},
		{matchDoubt(d, tmdb.Result{Title: "The Harbour", OriginalName: "Le port", Year: 2020}), ""},
		{matchDoubt(d, tmdb.Result{Title: "Le Port", Year: 2001}), "year"}, {matchDoubt(d, tmdb.Result{Title: "Port", Year: 2019}), "title"},
	} {
		if c[0] != c[1] {
			t.Errorf("doubt = %q, want %q", c[0], c[1])
		}
	}
}
