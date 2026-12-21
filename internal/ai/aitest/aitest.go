// Package aitest provides a fake OpenRouter API for tests. Nothing here
// talks to the real OpenRouter or the web.
package aitest

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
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
	// FinishReason is the answer's finish_reason (default "stop"; "length"
	// is an answer cut off by max_tokens).
	FinishReason string
	// NativeFinishReason is the provider's reason (e.g. IMAGE_SAFETY).
	NativeFinishReason string
	// ImagesInContent sends the images as content parts instead of in
	// message.images (some providers do).
	ImagesInContent bool
	// Usage reported (defaults: 10 prompt and 20 completion tokens).
	PromptTokens, CompletionTokens, CachedTokens, ReasoningTokens int
}

// Batch is a batch the fake received (OpenRouter's Batch API).
type Batch struct {
	ID       string
	Model    string
	Requests []ai.BatchRequest
	// Status is validating until the first read, then completed (unless the
	// fake holds batches).
	Status  string
	answers []Answer
	err     string // why it failed (FailBatches)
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
	// Requests are the chat requests received, batches' included.
	Requests []ai.ChatRequest
	// Batches are the batches received, by id; HoldBatches keeps them in
	// progress; BatchCost is the cost each finished batch reports (default:
	// the sum of its answers' costs).
	Batches     map[string]*Batch
	HoldBatches bool
	BatchCost   float64
	// RefuseBatches answers new batches with 402 (balance too low).
	RefuseBatches bool
	// FailBatches makes batches end "failed" with this error message, as
	// OpenRouter does when the provider refuses a request's settings.
	FailBatches string
	// Credits is the account's balance (GET /credits).
	Credits ai.Credits
	credits int // reads of the balance
	// Transcribe answers a speech-to-text request (POST /audio/transcriptions);
	// Transcriptions are the requests received (the audio itself is dropped).
	Transcribe     func(model, format, language string, audio []byte) ai.Transcription
	Transcriptions []Transcription
	// STTModels is the transcription model list (GET /models?output_modalities=transcription).
	STTModels []ai.Model
}

// Transcription is a speech-to-text request the fake received.
type Transcription struct {
	Model, Format, Language string
	Bytes                   int
}

// New starts a fake accepting apiKey; it is closed when the test ends.
func New(t *testing.T, apiKey string) *Fake {
	t.Helper()
	f := &Fake{APIKey: apiKey, Models: DefaultModels(), Batches: map[string]*Batch{}, Credits: ai.Credits{Total: 10, Usage: 2.5}}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

// DefaultModels are two text models (the first also reads images), an image
// editing model (logo case) and a text-to-image model.
func DefaultModels() []ai.Model {
	text := ai.Architecture{InputModalities: []string{"text"}, OutputModalities: []string{"text"}}
	return []ai.Model{
		{ID: "google/gemini-3.1-flash-lite", Name: "Google: Gemini 3.1 Flash Lite", ContextLength: 1048576,
			Architecture: ai.Architecture{InputModalities: []string{"text", "image"}, OutputModalities: []string{"text"}},
			Pricing:      ai.Pricing{Prompt: "0.0000003", Completion: "0.0000025"}},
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
// CreditReads counts the reads of the balance (GET /credits).
func (f *Fake) CreditReads() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.credits
}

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
	case r.Method == http.MethodGet && r.URL.Path == "/models" && r.URL.Query().Get("output_modalities") == "transcription":
		writeJSON(w, http.StatusOK, map[string]any{"data": f.STTModels})
	case r.Method == http.MethodPost && r.URL.Path == "/audio/transcriptions":
		var req struct {
			Model      string `json:"model"`
			Language   string `json:"language"`
			InputAudio struct {
				Data   string `json:"data"`
				Format string `json:"format"`
			} `json:"input_audio"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": "bad json"}})
			return
		}
		audio, _ := base64.StdEncoding.DecodeString(req.InputAudio.Data)
		f.Transcriptions = append(f.Transcriptions, Transcription{req.Model, req.InputAudio.Format, req.Language, len(audio)})
		var t ai.Transcription
		if f.Transcribe != nil {
			f.mu.Unlock()
			t = f.Transcribe(req.Model, req.InputAudio.Format, req.Language, audio)
			f.mu.Lock()
		}
		writeJSON(w, http.StatusOK, map[string]any{"text": t.Text, "duration": t.Duration, "segments": t.Segments, "words": t.Words,
			"usage": map[string]any{"seconds": t.Duration, "cost": t.Usage.Cost}})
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
	case r.Method == http.MethodGet && r.URL.Path == "/credits":
		f.credits++
		writeJSON(w, http.StatusOK, map[string]any{"data": f.Credits})
	case r.Method == http.MethodPost && r.URL.Path == "/batches":
		f.createBatch(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/batches/"):
		f.readBatch(w, r)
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
		writeJSON(w, http.StatusOK, completion(req.Model, a, content, annotations, images))
	default:
		http.NotFound(w, r)
	}
}

func completion(model string, a Answer, content any, annotations, images []map[string]any) map[string]any {
	prompt, out := a.PromptTokens, a.CompletionTokens
	if prompt == 0 {
		prompt = 10
	}
	if out == 0 {
		out = 20
	}
	return map[string]any{
		"id": "gen-1", "model": model,
		"choices": []map[string]any{{"index": 0, "finish_reason": cmp.Or(a.FinishReason, "stop"), "native_finish_reason": a.NativeFinishReason,
			"message": map[string]any{"role": "assistant", "content": content, "annotations": annotations, "images": images}}},
		"usage": map[string]any{"prompt_tokens": prompt, "completion_tokens": out, "cost": a.Cost,
			"prompt_tokens_details":     map[string]any{"cached_tokens": a.CachedTokens},
			"completion_tokens_details": map[string]any{"reasoning_tokens": a.ReasoningTokens}},
	}
}

// createBatch stores a batch (the lock is held).
func (f *Fake) createBatch(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Endpoint string            `json:"endpoint"`
		Model    string            `json:"model"`
		Requests []ai.BatchRequest `json:"requests"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Endpoint != "/v1/chat/completions" || len(body.Requests) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": "bad batch"}})
		return
	}
	if f.RefuseBatches {
		writeJSON(w, http.StatusPaymentRequired, map[string]any{"error": map[string]any{"message": "insufficient credits"}})
		return
	}
	b := &Batch{ID: fmt.Sprintf("batch-%d", len(f.Batches)+1), Model: body.Model, Requests: body.Requests, Status: ai.BatchValidating}
	f.Batches[b.ID] = b
	for _, x := range body.Requests {
		f.Requests = append(f.Requests, x.Body)
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"id": b.ID, "status": b.Status})
}

// readBatch answers GET /batches/{id} and /batches/{id}/results (the lock
// is held; it is released while Reply runs).
func (f *Fake) readBatch(w http.ResponseWriter, r *http.Request) {
	id, results := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/batches/"), "/results")
	b := f.Batches[id]
	if b == nil {
		http.NotFound(w, r)
		return
	}
	if b.Status == ai.BatchValidating && f.FailBatches != "" {
		b.Status, b.err = "failed", f.FailBatches
	}
	if b.Status == ai.BatchValidating && !f.HoldBatches {
		reply := f.Reply
		f.mu.Unlock()
		answers := make([]Answer, len(b.Requests))
		for i, x := range b.Requests {
			answers[i] = Answer{Text: "draft"}
			if reply != nil {
				answers[i] = reply(x.Body)
			}
		}
		f.mu.Lock()
		b.answers, b.Status = answers, ai.BatchCompleted
	}
	cost := f.BatchCost
	if cost == 0 {
		for _, a := range b.answers {
			cost += a.Cost
		}
	}
	if !results {
		info := map[string]any{"id": b.ID, "status": b.Status, "provider": "FakeProvider", "usage": map[string]any{"cost": cost},
			"request_counts": map[string]any{"total": len(b.Requests), "completed": len(b.answers), "failed": 0},
			"expires_at":     1797428471}
		if b.err != "" {
			info["error"] = map[string]any{"message": b.err}
		}
		writeJSON(w, http.StatusOK, info)
		return
	}
	if b.Status != ai.BatchCompleted {
		writeJSON(w, http.StatusConflict, map[string]any{"error": map[string]any{"message": "not finished"}})
		return
	}
	var rows []map[string]any
	for i, x := range b.Requests {
		a := b.answers[i]
		a.Cost = 0 // batch rows carry no cost: only the batch does
		rows = append(rows, map[string]any{"custom_id": x.CustomID,
			"response": map[string]any{"status_code": 200, "body": completion(b.Model, a, a.Text, nil, nil)}})
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": rows, "has_more": false})
}

// CaptionReader is a Reply that "reads" subtitle pictures (#104): each picture
// is answered "Caption N", N its data URL's length, so a test can tell which
// picture got which text; the lengths in unsure are answered as unsure.
func CaptionReader(unsure ...int) func(req ai.ChatRequest) Answer {
	return func(req ai.ChatRequest) Answer {
		type entry struct {
			I    int    `json:"i"`
			Text string `json:"text"`
			Sure bool   `json:"sure"`
		}
		var out []entry
		for i, u := range req.Messages[0].Images {
			n := len(u)
			out = append(out, entry{i, fmt.Sprintf("Caption %d", n), !slices.Contains(unsure, n)})
		}
		b, _ := json.Marshal(out)
		return Answer{Text: "```json\n" + string(b) + "\n```", Cost: 0.001, PromptTokens: 300 * len(out), CompletionTokens: 20 * len(out)}
	}
}
