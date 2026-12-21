package ai_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/ai/aitest"
	"github.com/metadatarr/metadatarr/internal/secret"
	"github.com/metadatarr/metadatarr/internal/store/storetest"
)

const key = "sk-or-test-key"

func TestClientModelsAndValidate(t *testing.T) {
	t.Parallel()
	f := aitest.New(t, key)
	ctx := context.Background()
	models, err := f.Client("", key).Models(ctx)
	if err != nil || len(models) != 4 || models[0].ID != "google/gemini-2.5-flash-image" {
		t.Fatalf("models = %+v, %v", models, err)
	}
	if err := f.Client("", key).Validate(ctx); err != nil {
		t.Errorf("validate = %v", err)
	}
	err = f.Client("", "sk-wrong").Validate(ctx)
	if !errors.Is(err, ai.ErrUnauthorized) {
		t.Errorf("wrong key = %v, want ErrUnauthorized", err)
	}
	if err := ai.NewClient(f.URL, "").Validate(ctx); !errors.Is(err, ai.ErrNoKey) {
		t.Errorf("no key = %v, want ErrNoKey", err)
	}

	f.NoModelList = true
	if _, err := f.Client("", key).Models(ctx); !errors.Is(err, ai.ErrNoModelList) {
		t.Errorf("no list = %v, want ErrNoModelList", err)
	}
	if err := f.Client("", key).Validate(ctx); err != nil {
		t.Errorf("validate without a model list = %v", err)
	}
}

func TestChatRetriesAndCitations(t *testing.T) {
	t.Parallel()
	f := aitest.New(t, key)
	f.Fail429 = 2
	f.Reply = func(ai.ChatRequest) aitest.Answer {
		return aitest.Answer{Text: "Texte", Cost: 0.012, Citations: []ai.Citation{
			{Title: "Wiki", URL: "https://fr.wikipedia.org/wiki/Matrix"},
			{Title: "dup", URL: "https://fr.wikipedia.org/wiki/Matrix"},
			{Title: "bad", URL: "javascript:alert(1)"},
			{URL: "https://example.org/x"},
		}}
	}
	res, err := f.Client("", key).Chat(context.Background(), ai.ChatRequest{Model: "openai/gpt-4.1-mini",
		Messages: []ai.Message{{Role: "user", Content: "hi"}}, Plugins: []ai.Plugin{{ID: "web", MaxResults: 3}}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "Texte" || res.Cost != 0.012 || res.Model != "openai/gpt-4.1-mini" {
		t.Errorf("res = %+v", res)
	}
	want := []ai.Citation{{Title: "Wiki", URL: "https://fr.wikipedia.org/wiki/Matrix"}, {Title: "https://example.org/x", URL: "https://example.org/x"}}
	if fmt.Sprint(res.Citations) != fmt.Sprint(want) {
		t.Errorf("citations = %+v, want %+v", res.Citations, want)
	}
	reqs := f.Chats()
	if len(reqs) != 1 || reqs[0].Usage == nil || !reqs[0].Usage.Include || reqs[0].Plugins[0].MaxResults != 3 {
		t.Errorf("requests = %+v", reqs)
	}
}

func TestErrorsNeverContainTheKey(t *testing.T) {
	t.Parallel()
	f := aitest.New(t, key)
	_, err := f.Client("", key).Chat(context.Background(), ai.ChatRequest{Model: "nope/model"})
	if err == nil || !strings.Contains(err.Error(), "not a valid model ID") {
		t.Fatalf("err = %v, want the provider's message", err)
	}
	c := f.Client("", key)
	for _, s := range []string{err.Error(), fmt.Sprintf("%v %+v", c, c)} {
		if strings.Contains(s, key) {
			t.Errorf("key leaked in %q", s)
		}
	}
}

type env struct {
	f   *aitest.Fake
	svc *ai.Service
	cfg *ai.Config
	db  *sql.DB
}

func newService(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	db := storetest.Open(t)
	if _, err := db.ExecContext(ctx, `INSERT INTO libraries (key, title, type) VALUES ('1', 'Films', 'movie');
		INSERT INTO items (rating_key, library_key, type, title, scan_id, scanned_at) VALUES ('101', '1', 'movie', 'Matrix', 1, 'x')`); err != nil {
		t.Fatal(err)
	}
	f := aitest.New(t, key)
	cfg := &ai.Config{BaseURL: f.URL, APIKey: secret.String(key), WebSearch: true, WebMaxResults: 4,
		Models: map[string]string{ai.CaseTranslate: "google/gemini-3.1-flash-lite", ai.CaseWeb: "openai/gpt-4.1-mini"}}
	svc := ai.NewService(db, func(context.Context) (ai.Config, error) { return *cfg, nil })
	svc.NewClient = f.Client
	return &env{f: f, svc: svc, cfg: cfg, db: db}
}

func TestModelsCache(t *testing.T) {
	t.Parallel()
	e := newService(t)
	ctx := context.Background()
	m1, at1, err := e.svc.Models(ctx, false)
	if err != nil || len(m1) != 4 || at1 == "" {
		t.Fatalf("models = %d %q %v", len(m1), at1, err)
	}
	e.f.Models = e.f.Models[:1]
	if m2, _, _ := e.svc.Models(ctx, false); len(m2) != 4 {
		t.Errorf("cached list = %d models, want 4", len(m2))
	}
	if m3, _, _ := e.svc.Models(ctx, true); len(m3) != 1 {
		t.Errorf("refreshed list = %d models, want 1", len(m3))
	}
	e.cfg.APIKey = ""
	if _, _, err := e.svc.Models(ctx, false); !errors.Is(err, ai.ErrNoKey) {
		t.Errorf("no key = %v", err)
	}
}

var matrix = ai.Item{RatingKey: "101", Type: "movie", Title: "Matrix", Year: 1999, OriginalLanguage: "en",
	TargetLanguage: "fr", Genres: []string{"Action"}, GUIDs: []string{"imdb://tt0133093", "plex://movie/abc", "tmdb://603"}}

func TestDraft(t *testing.T) {
	t.Parallel()
	no := false
	tests := []struct {
		name      string
		item      func(ai.Item) ai.Item
		web       bool
		opt       ai.Options
		answer    aitest.Answer
		wantBasis string
		wantModel string
		wantText  string
		check     func(t *testing.T, req ai.ChatRequest, d ai.Draft)
	}{
		{name: "translation from TMDB's English text",
			item: func(it ai.Item) ai.Item {
				it.Sources = []ai.Source{{Lang: "en", Text: "A hacker learns the truth."}}
				return it
			},
			web: true, answer: aitest.Answer{Text: `"Un hacker découvre la vérité."`, Cost: 0.0001},
			wantBasis: ai.BasisTranslation, wantModel: "google/gemini-3.1-flash-lite", wantText: "Un hacker découvre la vérité.",
			check: func(t *testing.T, req ai.ChatRequest, d ai.Draft) {
				if len(req.Plugins) != 0 || d.SourceLang != "en" || !strings.Contains(req.Messages[1].Content, "A hacker learns the truth.") {
					t.Errorf("req = %+v, draft = %+v", req, d)
				}
			}},
		{name: "web search with citations",
			web: true, answer: aitest.Answer{Text: "Thomas Anderson, un pirate…", Citations: []ai.Citation{{Title: "W", URL: "https://w.example/m"}}},
			wantBasis: ai.BasisWeb, wantModel: "openai/gpt-4.1-mini", wantText: "Thomas Anderson, un pirate…",
			check: func(t *testing.T, req ai.ChatRequest, d ai.Draft) {
				if len(req.Plugins) != 1 || req.Plugins[0].ID != "web" || req.Plugins[0].MaxResults != 4 {
					t.Errorf("plugins = %+v", req.Plugins)
				}
				u := req.Messages[1].Content
				if !strings.Contains(u, "IMDb ID: tt0133093") || !strings.Contains(u, "TMDB ID: 603") || strings.Contains(u, "plex://") {
					t.Errorf("prompt = %q", u)
				}
				if d.Unverified || len(d.Citations) != 1 {
					t.Errorf("draft = %+v", d)
				}
			}},
		{name: "web draft without citations is unverified",
			web: true, answer: aitest.Answer{Text: "Un film."}, wantBasis: ai.BasisWeb, wantModel: "openai/gpt-4.1-mini", wantText: "Un film.",
			check: func(t *testing.T, _ ai.ChatRequest, d ai.Draft) {
				if !d.Unverified {
					t.Error("want unverified")
				}
			}},
		{name: "not found",
			web: true, answer: aitest.Answer{Text: "NOT_FOUND"}, wantBasis: ai.BasisWeb, wantModel: "openai/gpt-4.1-mini",
			check: func(t *testing.T, _ ai.ChatRequest, d ai.Draft) {
				if !d.NotFound || d.Unverified {
					t.Errorf("draft = %+v", d)
				}
			}},
		{name: "web search off in settings",
			web: false, answer: aitest.Answer{Text: "Un film."}, wantBasis: ai.BasisMetadata, wantModel: "google/gemini-3.1-flash-lite", wantText: "Un film.",
			check: func(t *testing.T, req ai.ChatRequest, d ai.Draft) {
				if len(req.Plugins) != 0 || len(d.Citations) != 0 {
					t.Errorf("req = %+v", req)
				}
			}},
		{name: "web search off for one request",
			web: true, opt: ai.Options{Web: &no}, answer: aitest.Answer{Text: "Un film.", Citations: []ai.Citation{{URL: "https://x.example"}}},
			wantBasis: ai.BasisMetadata, wantModel: "google/gemini-3.1-flash-lite", wantText: "Un film.",
			check: func(t *testing.T, req ai.ChatRequest, d ai.Draft) {
				if len(req.Plugins) != 0 || len(d.Citations) != 0 {
					t.Errorf("req = %+v, draft = %+v", req, d)
				}
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newService(t)
			e.cfg.WebSearch = tt.web
			e.f.Reply = func(ai.ChatRequest) aitest.Answer { return tt.answer }
			it := matrix
			if tt.item != nil {
				it = tt.item(it)
			}
			d, err := e.svc.Draft(context.Background(), ai.FieldSummary, it, tt.opt)
			if err != nil {
				t.Fatal(err)
			}
			if d.Basis != tt.wantBasis || d.Model != tt.wantModel || d.Text != tt.wantText || d.Lang != "fr" || d.Cached {
				t.Errorf("draft = %+v", d)
			}
			reqs := e.f.Chats()
			if len(reqs) != 1 || reqs[0].Model != tt.wantModel {
				t.Fatalf("requests = %+v", reqs)
			}
			if !strings.Contains(reqs[0].Messages[0].Content, `"fr"`) {
				t.Errorf("system prompt = %q", reqs[0].Messages[0].Content)
			}
			if tt.check != nil {
				tt.check(t, reqs[0], d)
			}
		})
	}
}

func TestDraftCache(t *testing.T) {
	t.Parallel()
	e := newService(t)
	ctx := context.Background()
	e.f.Reply = func(ai.ChatRequest) aitest.Answer {
		return aitest.Answer{Text: "v1", Cost: 0.02, Citations: []ai.Citation{{Title: "W", URL: "https://w.example"}}}
	}
	if _, err := e.svc.Draft(ctx, ai.FieldSummary, matrix, ai.Options{}); err != nil {
		t.Fatal(err)
	}
	d, err := e.svc.Draft(ctx, ai.FieldSummary, matrix, ai.Options{})
	if err != nil || !d.Cached || d.Text != "v1" || d.Cost != 0.02 || len(d.Citations) != 1 || len(e.f.Chats()) != 1 {
		t.Fatalf("cached = %+v %v (requests %d)", d, err, len(e.f.Chats()))
	}
	// Another field or language is another draft.
	other := matrix
	other.TargetLanguage = "de"
	if _, err := e.svc.Draft(ctx, ai.FieldTagline, matrix, ai.Options{}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Draft(ctx, ai.FieldSummary, other, ai.Options{}); err != nil {
		t.Fatal(err)
	}
	if n := len(e.f.Chats()); n != 3 {
		t.Errorf("requests = %d, want 3", n)
	}
	e.f.Reply = func(ai.ChatRequest) aitest.Answer { return aitest.Answer{Text: "v2"} }
	d, err = e.svc.Draft(ctx, ai.FieldSummary, matrix, ai.Options{Regenerate: true})
	if err != nil || d.Cached || d.Text != "v2" {
		t.Fatalf("regenerated = %+v %v", d, err)
	}
	if d, _ = e.svc.Draft(ctx, ai.FieldSummary, matrix, ai.Options{}); d.Text != "v2" || !d.Unverified {
		t.Errorf("cache after regenerate = %+v", d)
	}
}

func TestDraftErrors(t *testing.T) {
	t.Parallel()
	e := newService(t)
	ctx := context.Background()
	if _, err := e.svc.Draft(ctx, "studio", matrix, ai.Options{}); err == nil {
		t.Error("studio: want an error")
	}
	noLang := matrix
	noLang.TargetLanguage = ""
	if _, err := e.svc.Draft(ctx, ai.FieldSummary, noLang, ai.Options{}); err == nil {
		t.Error("no target language: want an error")
	}
	delete(e.cfg.Models, ai.CaseWeb)
	if _, err := e.svc.Draft(ctx, ai.FieldSummary, matrix, ai.Options{}); err == nil || !strings.Contains(err.Error(), "no AI model") {
		t.Errorf("no web model = %v", err)
	}
	e.cfg.APIKey = ""
	if _, err := e.svc.Draft(ctx, ai.FieldSummary, matrix, ai.Options{}); !errors.Is(err, ai.ErrNoKey) {
		t.Errorf("no key = %v", err)
	}
	if n := len(e.f.Chats()); n != 0 {
		t.Errorf("requests = %d, want 0", n)
	}
}

func TestRetiredModelFallsBack(t *testing.T) {
	t.Parallel()
	e := newService(t)
	ctx := context.Background()
	e.cfg.Models[ai.CaseTranslate] = "google/retired-model"
	e.cfg.Models[ai.CaseSubtitleReview] = "vendor/gone"
	e.cfg.Models[ai.CaseLogo] = ai.ModelOff
	e.cfg.Defaults = map[string]string{ai.CaseTranslate: "google/gemini-3.1-flash-lite", ai.CaseWeb: "vendor/not-listed-either"}

	// No cached model list yet: nothing is replaced (no request is made).
	if cfg, err := e.svc.Config(ctx); err != nil || cfg.Model(ai.CaseTranslate) != "google/retired-model" || cfg.Replaced != nil {
		t.Fatalf("without a list: %q %v %v", cfg.Model(ai.CaseTranslate), cfg.Replaced, err)
	}
	if _, _, err := e.svc.Models(ctx, false); err != nil {
		t.Fatal(err)
	}
	e.cfg.Models[ai.CaseWeb] = "vendor/retired-web" // its default isn't listed either: kept
	cfg, err := e.svc.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for cs, want := range map[string]string{
		ai.CaseTranslate:      "google/gemini-3.1-flash-lite",
		ai.CaseSubtitleReview: "google/gemini-3.1-flash-lite", // no default of its own: its parent's model
		ai.CaseWeb:            "vendor/retired-web",
		ai.CaseLogo:           "",
	} {
		if got := cfg.Model(cs); got != want {
			t.Errorf("Model(%s) = %q, want %q", cs, got, want)
		}
	}
	want := map[string]string{ai.CaseTranslate: "google/retired-model", ai.CaseSubtitleReview: "vendor/gone"}
	if fmt.Sprint(cfg.Replaced) != fmt.Sprint(want) {
		t.Errorf("Replaced = %v, want %v", cfg.Replaced, want)
	}
	if e.cfg.Models[ai.CaseTranslate] != "google/retired-model" {
		t.Error("the fallback changed the configured map")
	}
	_, cfg2, err := e.svc.Client(ctx)
	if err != nil || cfg2.Model(ai.CaseTranslate) != "google/gemini-3.1-flash-lite" {
		t.Errorf("Client's config: %q %v", cfg2.Model(ai.CaseTranslate), err)
	}
}

func TestRunJobsStopsWithItsContext(t *testing.T) {
	t.Parallel()
	e := newService(t)
	e.svc.PollInterval = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.svc.RunJobs(ctx); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("RunJobs did not return after its context ended")
	}
	// Only the first call runs the worker.
	e.svc.RunJobs(context.Background())
}
