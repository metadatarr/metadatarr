// Package aitest provides a fake OpenRouter API for tests. Nothing here
// talks to the real OpenRouter or the web.
package aitest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/secret"
)

// Answer is what the fake model replies.
type Answer struct {
	Text      string
	Citations []ai.Citation
	Images    []string // data URLs
	Cost      float64
	// NativeFinishReason is the provider's reason (e.g. IMAGE_SAFETY).
	NativeFinishReason string
	// ImagesInContent sends the images as content parts instead of in
	// message.images (some providers do).
	ImagesInContent bool
}

// Fake is a fake OpenRouter API.
type Fake struct {
	*httptest.Server
	APIKey string

	mu sync.Mutex
	// Models is the model list served by GET /models.
	Models []ai.Model
	// NoModelList makes GET /models (and GET /key) answer 404, like a
	// gateway without those routes.
	NoModelList bool
	// Reply returns the answer to a chat request (default: "draft"). It may
	// be called concurrently.
	Reply func(req ai.ChatRequest) Answer
	// Fail429 makes the next n chat requests answer 429.
	Fail429 int
	// Requests are the chat requests received.
	Requests []ai.ChatRequest
}

// New starts a fake accepting apiKey; it is closed when the test ends.
func New(t *testing.T, apiKey string) *Fake {
	t.Helper()
	f := &Fake{APIKey: apiKey, Models: DefaultModels()}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

// DefaultModels are two text models, an image editing model (logo case) and
// a text-to-image model.
func DefaultModels() []ai.Model {
	text := ai.Architecture{InputModalities: []string{"text"}, OutputModalities: []string{"text"}}
	return []ai.Model{
		{ID: "google/gemini-2.5-flash", Name: "Google: Gemini 2.5 Flash", ContextLength: 1048576, Architecture: text,
			Pricing: ai.Pricing{Prompt: "0.0000003", Completion: "0.0000025"}},
		{ID: "openai/gpt-4.1-mini", Name: "OpenAI: GPT-4.1 Mini", ContextLength: 1047576, Architecture: text,
			Pricing: ai.Pricing{Prompt: "0.0000004", Completion: "0.0000016", WebSearch: "0.01"}},
		{ID: "google/gemini-2.5-flash-image", Name: "Google: Gemini 2.5 Flash Image", Pricing: ai.Pricing{Image: "0.03"},
			Architecture: ai.Architecture{InputModalities: []string{"text", "image"}, OutputModalities: []string{"image", "text"}}},
		{ID: "vendor/text-to-image", Name: "Vendor: Text to image", Pricing: ai.Pricing{Image: "0.04"},
			Architecture: ai.Architecture{InputModalities: []string{"text"}, OutputModalities: []string{"image"}}},
	}
}

// Client returns an ai.Client pointed at the fake, without throttling.
func (f *Fake) Client(_ string, apiKey secret.String) *ai.Client {
	c := ai.NewClient(f.URL, apiKey)
	c.Interval = 0
	c.Backoff = time.Millisecond
	return c
}

// Chats returns the chat requests received so far.
func (f *Fake) Chats() []ai.ChatRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ai.ChatRequest{}, f.Requests...)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *Fake) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+f.APIKey {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": map[string]any{"message": "No auth credentials found"}})
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case r.Method == http.MethodGet && (r.URL.Path == "/models" || r.URL.Path == "/key"):
		if f.NoModelList {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == "/key" {
			writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"label": "test"}})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": f.Models})
	case r.Method == http.MethodPost && r.URL.Path == "/chat/completions":
		var req ai.ChatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": "bad json"}})
			return
		}
		if f.Fail429 > 0 {
			f.Fail429--
			writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": map[string]any{"message": "slow down"}})
			return
		}
		f.Requests = append(f.Requests, req)
		known := false
		for _, m := range f.Models {
			known = known || m.ID == req.Model
		}
		if !known && !f.NoModelList {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": req.Model + " is not a valid model ID"}})
			return
		}
		a := Answer{Text: "draft"}
		if reply := f.Reply; reply != nil {
			// Unlocked: concurrent requests (subtitle batches) are answered in parallel.
			f.mu.Unlock()
			a = reply(req)
			f.mu.Lock()
		}
		var annotations []map[string]any
		for _, c := range a.Citations {
			annotations = append(annotations, map[string]any{"type": "url_citation",
				"url_citation": map[string]any{"url": c.URL, "title": c.Title, "start_index": 0, "end_index": 1}})
		}
		var images []map[string]any
		for _, u := range a.Images {
			images = append(images, map[string]any{"type": "image_url", "image_url": map[string]any{"url": u}})
		}
		var content any = a.Text
		if a.ImagesInContent {
			parts := []map[string]any{{"type": "text", "text": a.Text}}
			content, images = append(parts, images...), nil
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"id": "gen-1", "model": req.Model,
			"choices": []map[string]any{{"index": 0, "finish_reason": "stop", "native_finish_reason": a.NativeFinishReason,
				"message": map[string]any{"role": "assistant", "content": content, "annotations": annotations, "images": images}}},
			"usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 20, "cost": a.Cost},
		})
	default:
		http.NotFound(w, r)
	}
}
