package server

import (
	"net/http"
	"testing"

	"github.com/metadatarr/metadatarr/internal/ai/aitest"
	"github.com/metadatarr/metadatarr/internal/plex"
)

func TestItemHistory(t *testing.T) {
	t.Parallel()
	e := configured(t)
	seedLogo(e)
	e.do(http.MethodPut, "/api/settings", `{"tmdb_token":"tmdb-token","openrouter_api_key":"sk-or-key"}`)
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}
	history := func(key string) (out struct{ Events []historyEvent }) {
		t.Helper()
		r := e.do(http.MethodGet, "/api/items/"+key+"/history", "")
		if r.Code != http.StatusOK {
			t.Fatalf("history = %d %s", r.Code, r.Body)
		}
		r.decode(t, &out)
		return out
	}
	if h := history("101"); len(h.Events) != 0 {
		t.Fatalf("an untouched item has a history: %+v", h.Events)
	}
	type status struct{ Costs map[string]float64 }
	var st status
	e.do(http.MethodGet, "/api/ai/status", "").decode(t, &st)
	if len(st.Costs) != 0 {
		t.Errorf("costs before any call = %v", st.Costs)
	}

	e.ai.Reply = aitest.Upscaler(5, 0.04)
	if r := e.do(http.MethodPost, "/api/items/101/ai/logo", ``); r.Code != http.StatusOK {
		t.Fatalf("logo = %d %s", r.Code, r.Body)
	}
	h := history("101")
	if len(h.Events) != 1 || h.Events[0].Kind != "logo" || h.Events[0].Cost != 0.04 || h.Events[0].At == "" {
		t.Errorf("history = %+v", h.Events)
	}
	e.do(http.MethodGet, "/api/ai/status", "").decode(t, &st)
	if st.Costs["logo"] != 0.04 {
		t.Errorf("typical costs = %v", st.Costs)
	}
}

func TestItemFileAndRescan(t *testing.T) {
	t.Parallel()
	e := configured(t)
	film := func(title string) plex.Metadata {
		return plex.Metadata{RatingKey: "101", Type: "movie", Title: title, Year: 2019,
			Media: []plex.Media{{Duration: 6_720_000, Part: []plex.Part{{ID: 1, File: "/films/The.Quiet.Harbour.2019.mkv"}}}}}
	}
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1", film("Old title"))
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}
	var f struct {
		Files    []string `json:"files"`
		Duration int      `json:"duration_ms"`
	}
	e.do(http.MethodGet, "/api/items/101/file", "").decode(t, &f)
	if len(f.Files) != 1 || f.Files[0] != "The.Quiet.Harbour.2019.mkv" || f.Duration != 6_720_000 {
		t.Errorf("file = %+v", f)
	}

	e.pms.SetItems("1", film("The Quiet Harbour"))
	var d struct {
		Item struct {
			Title string `json:"title"`
		} `json:"item"`
	}
	r := e.do(http.MethodPost, "/api/items/101/rescan", "")
	r.decode(t, &d)
	if r.Code != http.StatusOK || d.Item.Title != "The Quiet Harbour" {
		t.Errorf("rescan = %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodPost, "/api/items/999/rescan", ""); r.Code != http.StatusNotFound {
		t.Errorf("rescan of an unknown item = %d, want 404", r.Code)
	}
	if n := len(e.pms.Writes()); n != 0 {
		t.Errorf("a rescan wrote to Plex: %d writes", n)
	}
}
