package server

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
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
	if len(jobs.Others) != 1 || jobs.Others[0].Kind != "bulk" || jobs.Others[0].Step != "1 change to review" || jobs.Others[0].Href != "/bulk" {
		t.Errorf("jobs others = %+v", jobs.Others)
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
	if s, reason, _ := b.item(t, "102"); s != bulkReady || reason != "Heat (1995), TMDB #949" {
		t.Errorf("102 match = %s %s", s, reason)
	}
	if s, _, _ := b.item(t, "101"); s != bulkSkipped {
		t.Errorf("101 (already linked) = %s", s)
	}
	e.do(http.MethodPost, "/api/bulk/apply", fmt.Sprintf(`{"id":%d,"keys":["102"]}`, b.Job.ID))
	e.waitBulk(bulkDone)
	var items itemsResponse
	e.do(http.MethodGet, "/api/items?library=1&link=linked", "").decode(t, &items)
	if items.Total != 2 {
		t.Errorf("linked after confirming = %d", items.Total)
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
