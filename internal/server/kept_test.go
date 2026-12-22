package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/ai/aitest"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/tmdb"
	"github.com/metadatarr/metadatarr/internal/tmdb/tmdbtest"
)

// keptEnv: 101 has an English title and summary, both in French on TMDB; 102 an
// English summary that TMDB has in Canadian French only.
func keptEnv(t *testing.T) *testEnv {
	t.Helper()
	e := configured(t)
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1",
		plex.Metadata{RatingKey: "101", Type: "movie", Title: "The Quiet Harbour", Summary: "A harbour master.", Year: 2019, Guids: []plex.GUID{{ID: "tmdb://1"}}},
		plex.Metadata{RatingKey: "102", Type: "movie", Title: "Ferry", Summary: "A night crossing.", Year: 2003, Guids: []plex.GUID{{ID: "tmdb://2"}}})
	e.tmdb.Add(tmdbtest.Entry{Kind: "movie", ID: 1, Title: "The Quiet Harbour", Year: 2019, Translations: []tmdb.Translation{
		{Language: "en", Region: "US", Title: "The Quiet Harbour", Overview: "A harbour master."},
		{Language: "fr", Region: "FR", Title: "Le Port tranquille", Overview: "Une capitaine de port."},
	}})
	e.tmdb.Add(tmdbtest.Entry{Kind: "movie", ID: 2, Title: "Ferry", Year: 2003, Translations: []tmdb.Translation{
		{Language: "en", Region: "US", Title: "Ferry", Overview: "A night crossing."},
		{Language: "fr", Region: "FR", Tagline: "Minuit."},
		{Language: "fr", Region: "CA", Overview: "Une traversée."},
	}})
	e.do(http.MethodPut, "/api/settings", `{"tmdb_token":"tmdb-token","openrouter_api_key":"sk-or-key"}`)
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}
	return e
}

type keptItem struct {
	Item struct {
		Score  float64 `json:"score"`
		Checks []struct {
			ID     string `json:"id"`
			Result string `json:"result"`
		} `json:"checks"`
		Kept []struct {
			Field string `json:"field"`
		} `json:"kept"`
	} `json:"item"`
}

func (e *testEnv) keptItem(key string) keptItem {
	e.t.Helper()
	var it keptItem
	e.do(http.MethodGet, "/api/items/"+key, "").decode(e.t, &it)
	return it
}

func (k keptItem) result(check string) string {
	for _, c := range k.Item.Checks {
		if c.ID == check {
			return c.Result
		}
	}
	return ""
}

func TestKeepText(t *testing.T) {
	t.Parallel()
	e := keptEnv(t)
	before := e.keptItem("101")
	if before.result("title_in_target_lang") != "fail" {
		t.Fatalf("title = %+v", before.Item.Checks)
	}
	writes := len(e.pms.Writes())

	r := e.do(http.MethodPut, "/api/items/101/kept/title", "")
	var kept keptItem
	r.decode(t, &kept)
	if r.Code != http.StatusOK || kept.result("title_in_target_lang") != "na" || len(kept.Item.Kept) != 1 || kept.Item.Score <= before.Item.Score {
		t.Fatalf("keep = %d %s", r.Code, r.Body)
	}
	if len(e.pms.Writes()) != writes {
		t.Error("keeping a text must not write to Plex")
	}
	if l := e.do(http.MethodGet, "/api/items", "").Body; !strings.Contains(l, `"kept":true`) {
		t.Errorf("list = %s", l)
	}

	// Undone, then kept again.
	e.do(http.MethodDelete, "/api/items/101/kept/title", "")
	if got := e.keptItem("101"); got.result("title_in_target_lang") != "fail" || len(got.Item.Kept) != 0 {
		t.Fatalf("after undo = %+v", got.Item)
	}
	e.do(http.MethodPut, "/api/items/101/kept/title", "")

	// A rescan keeps the choice; a change of the text in Plex ends it.
	e.scanAll()
	if got := e.keptItem("101"); len(got.Item.Kept) != 1 {
		t.Fatalf("after a rescan = %+v", got.Item)
	}
	if _, err := e.db.ExecContext(context.Background(), `UPDATE items SET title = 'Other' WHERE rating_key = '101'`); err != nil {
		t.Fatal(err)
	}
	if err := e.deps.Checks.Recompute(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if got := e.keptItem("101"); len(got.Item.Kept) != 0 {
		t.Fatalf("after a new title = %+v", got.Item)
	}

	// So does another library language.
	e.do(http.MethodPut, "/api/items/101/kept/summary", "")
	e.do(http.MethodPut, "/api/libraries/1/target-language", `{"language":"de"}`)
	if got := e.keptItem("101"); len(got.Item.Kept) != 0 {
		t.Fatalf("after a new language = %+v", got.Item)
	}

	for path, want := range map[string]int{
		"/api/items/101/kept/tagline": http.StatusBadRequest,
		"/api/items/999/kept/title":   http.StatusNotFound,
		"/api/items/101/kept/title":   http.StatusConflict, // nothing fails in German
	} {
		if r := e.do(http.MethodPut, path, ""); r.Code != want {
			t.Errorf("%s = %d %s", path, r.Code, r.Body)
		}
	}
}

func TestKeepTextsOfAList(t *testing.T) {
	t.Parallel()
	e := keptEnv(t)
	r := e.do(http.MethodPost, "/api/kept", `{"keys":["101","102"]}`)
	var done struct {
		Rows []keptRow `json:"rows"`
	}
	r.decode(t, &done)
	if r.Code != http.StatusOK || len(done.Rows) != 3 {
		t.Fatalf("keep = %d %s", r.Code, r.Body)
	}
	b, _ := json.Marshal(done)
	if r := e.do(http.MethodPost, "/api/kept", string(b)); r.Code != http.StatusOK {
		t.Fatalf("undo = %d %s", r.Code, r.Body)
	}
	if got := e.keptItem("101"); len(got.Item.Kept) != 0 || got.result("summary_in_target_lang") != "fail" {
		t.Fatalf("after undo = %+v", got.Item)
	}
}

func TestBulkFixTexts(t *testing.T) {
	t.Parallel()
	e := keptEnv(t)
	calls := 0
	e.ai.Reply = func(ai.ChatRequest) aitest.Answer {
		calls++
		return aitest.Answer{Text: "Une traversée de nuit.", Cost: 0.001}
	}
	var plan struct{ Texts, TMDB int }
	e.do(http.MethodPost, "/api/bulk/texts", `{"keys":["101","102"]}`).decode(t, &plan)
	if plan.Texts != 3 || plan.TMDB != 2 {
		t.Fatalf("plan = %+v", plan)
	}
	if r := e.do(http.MethodPost, "/api/bulk", `{"action":"fix_texts","keys":["101","102"]}`); r.Code != http.StatusBadRequest {
		t.Fatalf("no source = %d", r.Code)
	}
	writes := len(e.pms.Writes())
	if r := e.do(http.MethodPost, "/api/bulk", `{"action":"fix_texts","keys":["101","102"],"tmdb":true,"ai":true}`); r.Code != http.StatusOK {
		t.Fatalf("start = %d %s", r.Code, r.Body)
	}
	e.waitBulk(bulkReady)
	job, err := e.deps.Bulk.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, it := range job.Items {
		got[it.ID()] = it.Source + " " + it.After
	}
	want := map[string]string{"101/title": "tmdb Le Port tranquille", "101/summary": "tmdb Une capitaine de port.", "102/summary": "ai Une traversée de nuit."}
	if fmt.Sprint(got) != fmt.Sprint(want) || calls != 1 || len(e.pms.Writes()) != writes {
		t.Fatalf("rows = %v, %d AI calls", got, calls)
	}

	// "Keep the old one" leaves that row out of the write, and can be undone.
	body := fmt.Sprintf(`{"id":%d,"keep":true}`, job.ID)
	if r := e.do(http.MethodPut, "/api/bulk/items/101?field=title", body); r.Code != http.StatusOK || !strings.Contains(r.Body, `"status":"kept"`) {
		t.Fatalf("keep = %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodPut, "/api/bulk/items/101?field=title", fmt.Sprintf(`{"id":%d,"keep":false}`, job.ID)); r.Code != http.StatusOK || len(e.keptItem("101").Item.Kept) != 0 {
		t.Fatalf("undo = %d %s", r.Code, r.Body)
	}
	e.do(http.MethodPut, "/api/bulk/items/101?field=title", body)

	apply := fmt.Sprintf(`{"id":%d,"keys":["101/title","101/summary","102/summary"]}`, job.ID)
	if r := e.do(http.MethodPost, "/api/bulk/apply", apply); r.Code != http.StatusOK {
		t.Fatalf("apply = %d %s", r.Code, r.Body)
	}
	e.waitBulk(bulkDone)
	sent := strings.Join(e.pms.Writes()[writes:], "\n")
	if !strings.Contains(sent, "summary.value=Une capitaine de port.") && !strings.Contains(sent, "summary.value=Une+capitaine") {
		t.Errorf("writes = %s", sent)
	}
	if strings.Contains(sent, "title.value") {
		t.Errorf("the kept title was written: %s", sent)
	}
}
