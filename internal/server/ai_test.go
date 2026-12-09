package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/ai/aitest"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/tmdb"
	"github.com/metadatarr/metadatarr/internal/tmdb/tmdbtest"
)

func TestAIRoutesRequireSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, r := range []struct{ method, path string }{
		{http.MethodGet, "/api/ai/status"}, {http.MethodPost, "/api/ai/test"},
		{http.MethodGet, "/api/ai/models"}, {http.MethodPost, "/api/items/101/ai/text"},
		{http.MethodPost, "/api/items/101/ai/logo"}, {http.MethodGet, "/api/items/101/ai/logos"},
		{http.MethodGet, "/api/items/101/ai/logos/x"}, {http.MethodDelete, "/api/items/101/ai/logos/x"},
	} {
		if resp := e.do(r.method, r.path, `{}`); resp.Code != http.StatusUnauthorized {
			t.Errorf("%s %s = %d, want 401", r.method, r.path, resp.Code)
		}
	}
}

func TestAIKeyAndModels(t *testing.T) {
	t.Parallel()
	e := signedIn(t)
	var st struct {
		Configured bool              `json:"configured"`
		WebSearch  bool              `json:"web_search"`
		Models     map[string]string `json:"models"`
	}
	e.do(http.MethodGet, "/api/ai/status", "").decode(t, &st)
	if st.Configured || !st.WebSearch || st.Models["draft"] != st.Models["translate"] || st.Models["web"] == "" {
		t.Fatalf("status = %+v", st)
	}
	if r := e.do(http.MethodGet, "/api/ai/models", ""); r.Code != http.StatusConflict {
		t.Errorf("models without key = %d %s, want 409", r.Code, r.Body)
	}

	var test struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	e.do(http.MethodPost, "/api/ai/test", `{"api_key":"sk-wrong"}`).decode(t, &test)
	if test.OK || test.Error != "OpenRouter rejected the API key" {
		t.Errorf("wrong key = %+v", test)
	}
	e.do(http.MethodPost, "/api/ai/test", `{"api_key":"sk-or-key"}`).decode(t, &test)
	if !test.OK {
		t.Errorf("good key = %+v", test)
	}

	// The key is write-only.
	r := e.do(http.MethodPut, "/api/settings", `{"openrouter_api_key":"sk-or-key","ai_model_web":"openai/gpt-4.1-mini"}`)
	if r.Code != http.StatusOK || strings.Contains(r.Body, "sk-or-key") {
		t.Fatalf("save = %d %s", r.Code, r.Body)
	}
	if !strings.Contains(r.Body, `"options":"ai_models"`) {
		t.Errorf("settings should mark model settings as dropdowns: %s", r.Body)
	}
	e.do(http.MethodGet, "/api/ai/status", "").decode(t, &st)
	if !st.Configured {
		t.Errorf("status after save = %+v", st)
	}
	e.do(http.MethodPost, "/api/ai/test", ``).decode(t, &test)
	if !test.OK {
		t.Errorf("saved key = %+v", test)
	}

	var list struct {
		Models    []ai.Model `json:"models"`
		FetchedAt string     `json:"fetched_at"`
	}
	e.do(http.MethodGet, "/api/ai/models?case=web", "").decode(t, &list)
	if len(list.Models) != 2 || list.FetchedAt == "" {
		t.Errorf("text models = %+v", list)
	}
	e.do(http.MethodGet, "/api/ai/models", "").decode(t, &list)
	if len(list.Models) != 4 {
		t.Errorf("all models = %d, want 4", len(list.Models))
	}
	if r := e.do(http.MethodGet, "/api/ai/models?case=nope", ""); r.Code != http.StatusBadRequest {
		t.Errorf("bad case = %d", r.Code)
	}
	e.ai.NoModelList = true
	r = e.do(http.MethodGet, "/api/ai/models?refresh=1", "")
	if r.Code != http.StatusOK || !strings.Contains(r.Body, `"models":null`) {
		t.Errorf("no model list = %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodPut, "/api/settings", `{"ai_web_max_results":"11"}`); r.Code != http.StatusBadRequest {
		t.Errorf("max results 11 = %d", r.Code)
	}
	if r := e.do(http.MethodPut, "/api/settings", `{"openrouter_base_url":"ftp://x"}`); r.Code != http.StatusBadRequest {
		t.Errorf("ftp base URL = %d", r.Code)
	}
}

// seedAI: a French library with a movie TMDB has only an English overview
// for, and one with no text at all.
func seedAI(e *testEnv) {
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1",
		plex.Metadata{RatingKey: "101", Type: "movie", Title: "Matrix", Year: 1999,
			Guids: []plex.GUID{{ID: "tmdb://603"}, {ID: "imdb://tt0133093"}}},
		plex.Metadata{RatingKey: "102", Type: "movie", Title: "Obscur", Year: 1971, Guids: []plex.GUID{{ID: "tmdb://999"}}})
	e.tmdb.Add(tmdbtest.Entry{Kind: "movie", ID: 603, Title: "The Matrix", Language: "en",
		Translations: []tmdb.Translation{{Language: "en", Region: "US", Overview: "A hacker learns the truth.", Tagline: "Welcome to the Real World."}}})
	e.tmdb.Add(tmdbtest.Entry{Kind: "movie", ID: 999, Title: "Obscur", Language: "fr"})
}

func TestAIText(t *testing.T) {
	t.Parallel()
	e := configured(t)
	seedAI(e)
	e.do(http.MethodPut, "/api/settings", `{"tmdb_token":"tmdb-token","openrouter_api_key":"sk-or-key"}`)
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}
	e.ai.Reply = func(req ai.ChatRequest) aitest.Answer {
		if len(req.Plugins) > 0 {
			return aitest.Answer{Text: "Un film rare.", Cost: 0.03, Citations: []ai.Citation{{Title: "Ciné", URL: "https://cine.example/obscur"}}}
		}
		return aitest.Answer{Text: "Un pirate découvre la vérité.", Cost: 0.001}
	}

	var d ai.Draft
	r := e.do(http.MethodPost, "/api/items/101/ai/text", `{"field":"summary"}`)
	r.decode(t, &d)
	if r.Code != http.StatusOK || d.Basis != ai.BasisTranslation || d.SourceLang != "en" || d.Text != "Un pirate découvre la vérité." || d.Lang != "fr" {
		t.Fatalf("translation = %d %+v", r.Code, d)
	}
	r = e.do(http.MethodPost, "/api/items/102/ai/text", `{"field":"summary"}`)
	r.decode(t, &d)
	if r.Code != http.StatusOK || d.Basis != ai.BasisWeb || len(d.Citations) != 1 || d.Cost != 0.03 {
		t.Fatalf("web = %d %+v", r.Code, d)
	}
	chats := e.ai.Chats()
	if len(chats) != 2 {
		t.Fatalf("chats = %d", len(chats))
	}
	if u := chats[0].Messages[1].Content; !strings.Contains(u, "A hacker learns the truth.") || !strings.Contains(u, "IMDb ID: tt0133093") {
		t.Errorf("translation prompt = %q", u)
	}
	for _, c := range chats {
		for _, m := range c.Messages {
			if strings.Contains(m.Content, "server-token") || strings.Contains(m.Content, "/library/") {
				t.Errorf("prompt leaks Plex data: %q", m.Content)
			}
		}
	}

	// Cached, then regenerated; web search off for one request.
	e.do(http.MethodPost, "/api/items/102/ai/text", `{"field":"summary"}`).decode(t, &d)
	if !d.Cached || len(e.ai.Chats()) != 2 {
		t.Errorf("second call = %+v, chats %d", d, len(e.ai.Chats()))
	}
	e.do(http.MethodPost, "/api/items/102/ai/text", `{"field":"summary","web":false}`).decode(t, &d)
	if d.Basis != ai.BasisMetadata || d.Cached {
		t.Errorf("without web = %+v", d)
	}

	// Drafting never writes to Plex.
	if n := len(e.pms.Writes()); n != 0 {
		t.Errorf("Plex edits = %d, want 0", n)
	}

	for _, tt := range []struct {
		path, body string
		code       int
	}{
		{"/api/items/101/ai/text", `{"field":"studio"}`, http.StatusBadRequest},
		{"/api/items/101/ai/text", `not json`, http.StatusBadRequest},
		{"/api/items/nope/ai/text", `{"field":"summary"}`, http.StatusNotFound},
	} {
		if r := e.do(http.MethodPost, tt.path, tt.body); r.Code != tt.code {
			t.Errorf("%s %s = %d %s, want %d", tt.path, tt.body, r.Code, r.Body, tt.code)
		}
	}

	// A model the endpoint no longer lists falls back to the case's default (#81).
	e.do(http.MethodPut, "/api/settings", `{"ai_model_web":"gone/model"}`)
	e.do(http.MethodGet, "/api/ai/models", "") // the model list is cached
	r = e.do(http.MethodPost, "/api/items/102/ai/text", `{"field":"tagline","regenerate":true}`)
	if r.Code != http.StatusOK || !strings.Contains(r.Body, `"model":"openai/gpt-4.1-mini"`) {
		t.Errorf("unlisted model = %d %s", r.Code, r.Body)
	}
	var status struct {
		Replaced map[string]string `json:"replaced"`
	}
	if e.do(http.MethodGet, "/api/ai/status", "").decode(t, &status); status.Replaced["web"] != "gone/model" {
		t.Errorf("status replaced = %v", status.Replaced)
	}
	e.do(http.MethodPut, "/api/settings", `{"openrouter_api_key":null}`)
	if r := e.do(http.MethodPost, "/api/items/101/ai/text", `{"field":"tagline"}`); r.Code != http.StatusConflict {
		t.Errorf("without key = %d %s, want 409", r.Code, r.Body)
	}
}
