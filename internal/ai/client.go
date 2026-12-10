// Package ai talks to an OpenRouter-compatible chat completions API and
// drafts missing text (summary, tagline, title) for Plex items, from TMDB's
// text in another language, a web search, or the metadata alone.
//
// Nothing here runs during a scan: every call follows a click in the UI.
package ai

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/metadatarr/metadatarr/internal/secret"
)

// Errors.
var (
	ErrNoKey        = errors.New("no OpenRouter API key configured")
	ErrUnauthorized = errors.New("OpenRouter rejected the API key")
	ErrNoModelList  = errors.New("the AI endpoint has no model list")
	ErrNoCredits    = errors.New("the OpenRouter account has no credits left")
	errNotFound     = errors.New("not found")
)

// Client is a throttled OpenRouter client. It is safe for concurrent use.
// The key travels only in the Authorization header, never in a URL or an
// error.
type Client struct {
	BaseURL string
	APIKey  secret.String
	HTTP    *http.Client

	// Interval is the minimum delay between two requests (throttle).
	Interval time.Duration
	// MaxAttempts bounds retries on 429 and 5xx.
	MaxAttempts int
	// Backoff is the first retry delay; it doubles on each attempt.
	Backoff time.Duration

	mu   sync.Mutex
	next time.Time
}

// NewClient returns a client for baseURL (e.g. https://openrouter.ai/api/v1).
func NewClient(baseURL string, apiKey secret.String) *Client {
	return &Client{
		BaseURL:     baseURL,
		APIKey:      apiKey,
		HTTP:        &http.Client{Timeout: 2 * time.Minute}, // web search + generation can be slow
		Interval:    250 * time.Millisecond,
		MaxAttempts: 4,
		Backoff:     time.Second,
	}
}

func (c *Client) wait(ctx context.Context) error {
	c.mu.Lock()
	now := time.Now()
	at := c.next
	if at.Before(now) {
		at = now
	}
	c.next = at.Add(c.Interval)
	c.mu.Unlock()
	return sleep(ctx, time.Until(at))
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// do sends one request (body nil for GET) and decodes the JSON answer.
func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	if !c.APIKey.IsSet() {
		return ErrNoKey
	}
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return err
		}
	}
	u := strings.TrimRight(c.BaseURL, "/") + path
	backoff := c.Backoff
	for attempt := 1; ; attempt++ {
		if err := c.wait(ctx); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+c.APIKey.Reveal())
		req.Header.Set("Accept", "application/json")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		// OpenRouter's app attribution headers (no user data).
		req.Header.Set("HTTP-Referer", "https://github.com/metadatarr/metadatarr")
		req.Header.Set("X-Title", "Metadatarr")

		resp, err := c.HTTP.Do(req)
		if err != nil {
			if attempt >= c.MaxAttempts || ctx.Err() != nil {
				return fmt.Errorf("AI %s: %w", path, err)
			}
		} else {
			retry, err := handle(resp, path, out)
			if !retry || attempt >= c.MaxAttempts {
				return err
			}
			if ra := resp.Header.Get("Retry-After"); ra != "" {
				if s, perr := strconv.Atoi(ra); perr == nil && time.Duration(s)*time.Second > backoff {
					backoff = time.Duration(s) * time.Second
				}
			}
		}
		if err := sleep(ctx, backoff); err != nil {
			return err
		}
		backoff *= 2
	}
}

// apiError is the error body of OpenAI-compatible APIs.
type apiError struct {
	Error struct {
		Message string `json:"message"`
	} `json:"error"`
}

// handle consumes a response. It reports whether the request should be retried.
func handle(resp *http.Response, path string, out any) (bool, error) {
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusAccepted: // 202: a batch stored
		if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(out); err != nil {
			return false, fmt.Errorf("decode AI %s: %w", path, err)
		}
		return false, nil
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return false, ErrUnauthorized
	case resp.StatusCode == http.StatusNotFound:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		return false, fmt.Errorf("AI %s: %w", path, errNotFound)
	case resp.StatusCode == http.StatusPaymentRequired:
		return false, ErrNoCredits
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		return true, fmt.Errorf("AI %s: HTTP %d", path, resp.StatusCode)
	default:
		// The provider's message helps (unknown model, bad request); it never
		// contains the key, which is only in a request header.
		var e apiError
		_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&e)
		if msg := strings.TrimSpace(e.Error.Message); msg != "" {
			if len(msg) > 300 {
				msg = msg[:300] + "…"
			}
			return false, fmt.Errorf("AI %s: HTTP %d: %s", path, resp.StatusCode, msg)
		}
		return false, fmt.Errorf("AI %s: HTTP %d", path, resp.StatusCode)
	}
}

// Pricing is a model's price in USD per token (prompt, completion), per
// image, per request or per web search, as decimal strings.
type Pricing struct {
	Prompt     string `json:"prompt,omitempty"`
	Completion string `json:"completion,omitempty"`
	Image      string `json:"image,omitempty"`
	Request    string `json:"request,omitempty"`
	WebSearch  string `json:"web_search,omitempty"`
	// Cache reads and writes, per token (OpenRouter lists them per model).
	InputCacheRead  string `json:"input_cache_read,omitempty"`
	InputCacheWrite string `json:"input_cache_write,omitempty"`
	// InputCacheWrite1h is the write price of a 1-hour cache, the one
	// Metadatarr asks for (cache_control ttl 1h).
	InputCacheWrite1h string `json:"input_cache_write_1h,omitempty"`
	// Overrides are the prices from a prompt size on (e.g. Claude Haiku 5.5
	// costs 5× from 100,000 prompt tokens, cache included).
	Overrides []PriceOverride `json:"overrides,omitempty"`
}

// PriceOverride is a model's price for requests of MinPromptTokens or more.
type PriceOverride struct {
	MinPromptTokens int `json:"min_prompt_tokens"`
	Pricing
}

// At returns the price of a request of prompt tokens: the largest override
// it reaches (prices it doesn't list stay as they are), without overrides.
func (p Pricing) At(prompt int) Pricing {
	best := -1
	for i, o := range p.Overrides {
		if prompt >= o.MinPromptTokens && (best < 0 || o.MinPromptTokens > p.Overrides[best].MinPromptTokens) {
			best = i
		}
	}
	out := p
	if best >= 0 {
		o := p.Overrides[best].Pricing
		out = Pricing{Prompt: cmp.Or(o.Prompt, p.Prompt), Completion: cmp.Or(o.Completion, p.Completion),
			Image: cmp.Or(o.Image, p.Image), Request: cmp.Or(o.Request, p.Request), WebSearch: cmp.Or(o.WebSearch, p.WebSearch),
			InputCacheRead: cmp.Or(o.InputCacheRead, p.InputCacheRead), InputCacheWrite: cmp.Or(o.InputCacheWrite, p.InputCacheWrite),
			InputCacheWrite1h: cmp.Or(o.InputCacheWrite1h, p.InputCacheWrite1h)}
	}
	out.Overrides = nil
	return out
}

// Cost prices a request's usage at the price of its prompt size: fresh input,
// cache reads and writes (at the input price when the model lists none) and
// output (reasoning included).
func (p Pricing) Cost(u Usage) float64 {
	p = p.At(u.PromptTokens)
	f := func(s string) float64 { v, _ := strconv.ParseFloat(s, 64); return v }
	in, out := f(p.Prompt), f(p.Completion)
	read, write := cmp.Or(f(p.InputCacheRead), in), cmp.Or(f(p.InputCacheWrite1h), f(p.InputCacheWrite), in)
	fresh := max(0, u.PromptTokens-u.CachedTokens-u.CacheWriteTokens)
	return float64(fresh)*in + float64(u.CachedTokens)*read + float64(u.CacheWriteTokens)*write + float64(u.CompletionTokens)*out
}

// Architecture lists what a model takes and returns (text, image, ...).
type Architecture struct {
	InputModalities  []string `json:"input_modalities"`
	OutputModalities []string `json:"output_modalities"`
}

// Model is one entry of the provider's model list.
type Model struct {
	ID            string       `json:"id"`
	Name          string       `json:"name"`
	ContextLength int          `json:"context_length"`
	Pricing       Pricing      `json:"pricing"`
	Architecture  Architecture `json:"architecture"`
	// Batch is the price of the model's ":batch" variant (OpenRouter's Batch
	// API), nil when it has none.
	Batch *Pricing `json:"batch,omitempty"`
	// SupportedParameters lists the request parameters the model takes
	// (e.g. "structured_outputs", "reasoning").
	SupportedParameters []string `json:"supported_parameters,omitempty"`
}

// structuredOutput reports whether model id is listed as taking a JSON schema
// (response_format json_schema).
func structuredOutput(models []Model, id string) bool {
	for _, m := range models {
		if m.ID == id {
			return slices.Contains(m.SupportedParameters, "structured_outputs")
		}
	}
	return false
}

// batchSuffix ends the model list's ids of batch variants.
const batchSuffix = ":batch"

// foldBatch moves each ":batch" entry of a model list into its model's Batch
// price, so pickers list each model once.
func foldBatch(models []Model) []Model {
	batch := map[string]Pricing{}
	for _, m := range models {
		if base, ok := strings.CutSuffix(m.ID, batchSuffix); ok {
			batch[base] = m.Pricing
		}
	}
	out := models[:0:0]
	for _, m := range models {
		if strings.HasSuffix(m.ID, batchSuffix) {
			continue
		}
		if p, ok := batch[m.ID]; ok {
			m.Batch = &p
		}
		out = append(out, m)
	}
	return out
}

// Model cases: each has its own model setting.
const (
	CaseTranslate = "translate"
	CaseWeb       = "web"
	CaseDraft     = "draft"
	CaseLogo      = "logo"
	CaseSubtitle  = "subtitle" // subtitle translation and match check (#20)
	// The subtitle translation steps (#40), each defaulting to CaseSubtitle.
	CaseSubtitlePrepare   = "subtitle_" + StepPrepare
	CaseSubtitleTranslate = "subtitle_" + StepTranslate
	CaseSubtitleReview    = "subtitle_" + StepReview
	CaseSubtitleEscalate  = "subtitle_" + StepEscalate
	// CaseImageText reads the text of image subtitles (PGS, #104): takes images, answers text.
	CaseImageText = "image_text"
)

// subtitleCase is a translation step's model case.
func subtitleCase(step string) string { return CaseSubtitle + "_" + step }

// Cases are the model cases, in Settings order.
var Cases = []string{CaseTranslate, CaseWeb, CaseDraft, CaseLogo, CaseSubtitle,
	CaseSubtitlePrepare, CaseSubtitleTranslate, CaseSubtitleReview, CaseSubtitleEscalate, CaseImageText}

// Fits reports whether the model can serve a case. A model whose list entry
// has no modalities is assumed to be a text model.
func (m Model) Fits(c string) bool {
	switch c {
	case CaseTranslate, CaseWeb, CaseDraft, CaseSubtitle, CaseSubtitlePrepare, CaseSubtitleTranslate, CaseSubtitleReview, CaseSubtitleEscalate:
		out := m.Architecture.OutputModalities
		// Image generators that also answer in text stay out of the text lists.
		return len(out) == 0 || (slices.Contains(out, "text") && !slices.Contains(out, "image"))
	case CaseImageText: // reads pictures: takes images, answers text
		out := m.Architecture.OutputModalities
		return slices.Contains(m.Architecture.InputModalities, "image") && (len(out) == 0 || slices.Contains(out, "text") && !slices.Contains(out, "image"))
	case CaseLogo: // redraws an image: takes one and returns one
		return slices.Contains(m.Architecture.InputModalities, "image") && slices.Contains(m.Architecture.OutputModalities, "image")
	}
	return false
}

// Models returns the provider's model list (GET /models).
func (c *Client) Models(ctx context.Context) ([]Model, error) {
	var resp struct {
		Data []Model `json:"data"`
	}
	err := c.do(ctx, http.MethodGet, "/models", nil, &resp)
	if errors.Is(err, errNotFound) {
		return nil, ErrNoModelList
	}
	if err != nil {
		return nil, err
	}
	models := resp.Data[:0]
	for _, m := range resp.Data {
		if m.ID != "" {
			if m.Name == "" {
				m.Name = m.ID
			}
			models = append(models, m)
		}
	}
	slices.SortFunc(models, func(a, b Model) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return foldBatch(models), nil
}

// Validate checks that the key is accepted: OpenRouter's GET /key needs a
// valid key (the model list does not). On a gateway without that route, the
// model list is used instead.
func (c *Client) Validate(ctx context.Context) error {
	var out json.RawMessage
	err := c.do(ctx, http.MethodGet, "/key", nil, &out)
	if errors.Is(err, errNotFound) {
		_, err = c.Models(ctx)
		if errors.Is(err, ErrNoModelList) {
			return nil // nothing else to check without spending tokens
		}
	}
	return err
}

// Message is one chat message. Images, when set, are sent with the text as
// content parts (OpenAI format); otherwise the content is a plain string.
type Message struct {
	Role    string
	Content string
	Images  []string // data URLs (data:image/png;base64,...)
	// Cache marks the message as the end of a cacheable prefix (Anthropic's
	// cache_control; other providers cache on their own).
	Cache bool
}

type cacheControl struct {
	Type string `json:"type"`
	TTL  string `json:"ttl,omitempty"`
}

type contentPart struct {
	Type         string        `json:"type"`
	Text         string        `json:"text,omitempty"`
	CacheControl *cacheControl `json:"cache_control,omitempty"`
	ImageURL     *struct {
		URL string `json:"url"`
	} `json:"image_url,omitempty"`
}

// MarshalJSON implements json.Marshaler.
func (m Message) MarshalJSON() ([]byte, error) {
	if len(m.Images) == 0 && !m.Cache {
		return json.Marshal(struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		}{m.Role, m.Content})
	}
	parts := []contentPart{{Type: "text", Text: m.Content}}
	if m.Cache {
		// One hour: a batch runs when the provider gets to it, often more than
		// the default 5 minutes after the previous one (a real job paid the
		// prefix's write again twice).
		parts[0].CacheControl = &cacheControl{Type: "ephemeral", TTL: "1h"}
	}
	for _, u := range m.Images {
		p := contentPart{Type: "image_url"}
		p.ImageURL = &struct {
			URL string `json:"url"`
		}{u}
		parts = append(parts, p)
	}
	return json.Marshal(struct {
		Role    string        `json:"role"`
		Content []contentPart `json:"content"`
	}{m.Role, parts})
}

// UnmarshalJSON implements json.Unmarshaler (both content forms).
func (m *Message) UnmarshalJSON(b []byte) error {
	var raw struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*m = Message{Role: raw.Role}
	if len(raw.Content) == 0 || raw.Content[0] != '[' {
		return json.Unmarshal(raw.Content, &m.Content)
	}
	var parts []contentPart
	if err := json.Unmarshal(raw.Content, &parts); err != nil {
		return err
	}
	for _, p := range parts {
		switch {
		case p.Type == "text":
			m.Content += p.Text
			m.Cache = m.Cache || p.CacheControl != nil
		case p.Type == "image_url" && p.ImageURL != nil:
			m.Images = append(m.Images, p.ImageURL.URL)
		}
	}
	return nil
}

// Plugin enables an OpenRouter plugin (only "web" is used).
type Plugin struct {
	ID         string `json:"id"`
	MaxResults int    `json:"max_results,omitempty"`
}

// ChatRequest is an OpenAI-compatible chat completion request.
type ChatRequest struct {
	Model       string    `json:"model"`
	Messages    []Message `json:"messages"`
	Temperature *float64  `json:"temperature,omitempty"`
	MaxTokens   int       `json:"max_tokens,omitempty"`
	Plugins     []Plugin  `json:"plugins,omitempty"`
	// Modalities asks for image output (["image", "text"]).
	Modalities []string `json:"modalities,omitempty"`
	// ImageConfig tunes image output (e.g. {"aspect_ratio": "16:9"}); models
	// that don't support it ignore it.
	ImageConfig map[string]string `json:"image_config,omitempty"`
	// Reasoning sets the model's thinking effort (none, low, medium, high);
	// nil leaves the model's default.
	Reasoning *Reasoning `json:"reasoning,omitempty"`
	// ResponseFormat makes the answer follow a JSON schema (models that list
	// "structured_outputs" only).
	ResponseFormat *ResponseFormat `json:"response_format,omitempty"`
	// Stop ends the answer where the model writes one of these.
	Stop []string `json:"stop,omitempty"`
	// Usage asks OpenRouter to return the cost of the call.
	Usage *struct {
		Include bool `json:"include"`
	} `json:"usage,omitempty"`
}

// ResponseFormat is an OpenAI-compatible response_format of type json_schema.
type ResponseFormat struct {
	Type       string     `json:"type"`
	JSONSchema JSONSchema `json:"json_schema"`
}

// JSONSchema names a schema the answer must follow.
type JSONSchema struct {
	Name   string         `json:"name"`
	Strict bool           `json:"strict"`
	Schema map[string]any `json:"schema"`
}

// Reasoning is OpenRouter's reasoning setting.
type Reasoning struct {
	Effort string `json:"effort"`
}

// Usage is what a request used, as the provider reports it. Reasoning
// tokens are part of the completion tokens.
type Usage struct {
	PromptTokens     int     `json:"prompt_tokens"`
	CachedTokens     int     `json:"cached_tokens"`
	CacheWriteTokens int     `json:"cache_write_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	ReasoningTokens  int     `json:"reasoning_tokens"`
	Cost             float64 `json:"cost"` // USD, 0 if not reported
}

// Citation is a web source the model used.
type Citation struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// ChatResult is the first choice of a chat completion.
type ChatResult struct {
	Model     string
	Text      string
	Citations []Citation
	Images    []string // generated images, as data URLs
	Cost      float64  // USD, 0 if not reported
	// FinishReason is why the model stopped: the provider's own reason when
	// given (e.g. IMAGE_SAFETY), else the normalised one (stop, length, ...).
	FinishReason string
	Refusal      string
	Usage        Usage
}

// dataURLs finds base64 image data URLs in text (e.g. Markdown ![](data:...)).
func dataURLs(text string) []string {
	var out []string
	for {
		i := strings.Index(text, "data:image/")
		if i < 0 {
			return out
		}
		text = text[i:]
		end := strings.IndexAny(text, ") \n\t\"'")
		if end < 0 {
			end = len(text)
		}
		if u := text[:end]; strings.Contains(u, ";base64,") {
			out = append(out, u)
		}
		text = text[end:]
	}
}

type chatResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		FinishReason       string `json:"finish_reason"`
		NativeFinishReason string `json:"native_finish_reason"`
		Message            struct {
			// Content is a string, or (some providers) an array of parts.
			Content json.RawMessage `json:"content"`
			Refusal string          `json:"refusal"`
			Images  []struct {
				ImageURL struct {
					URL string `json:"url"`
				} `json:"image_url"`
			} `json:"images"`
			Annotations []struct {
				Type        string `json:"type"`
				URLCitation struct {
					Title string `json:"title"`
					URL   string `json:"url"`
				} `json:"url_citation"`
			} `json:"annotations"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens        int     `json:"prompt_tokens"`
		CompletionTokens    int     `json:"completion_tokens"`
		Cost                float64 `json:"cost"`
		PromptTokensDetails struct {
			CachedTokens     int `json:"cached_tokens"`
			CacheWriteTokens int `json:"cache_write_tokens"`
		} `json:"prompt_tokens_details"`
		CompletionTokensDetails struct {
			ReasoningTokens int `json:"reasoning_tokens"`
		} `json:"completion_tokens_details"`
	} `json:"usage"`
}

// Chat sends a chat completion and returns the first answer with its web
// citations (deduplicated, https/http only).
func (c *Client) Chat(ctx context.Context, req ChatRequest) (ChatResult, error) {
	req.Usage = &struct {
		Include bool `json:"include"`
	}{true}
	var resp chatResponse
	if err := c.do(ctx, http.MethodPost, "/chat/completions", req, &resp); err != nil {
		return ChatResult{}, err
	}
	return resp.result(req.Model)
}

// result reads a chat completion (a direct answer or a batch result's body).
func (resp chatResponse) result(model string) (ChatResult, error) {
	if len(resp.Choices) == 0 {
		return ChatResult{}, errors.New("the model returned no answer")
	}
	ch := resp.Choices[0]
	msg := ch.Message
	u := resp.Usage
	out := ChatResult{Model: resp.Model, Cost: u.Cost, Citations: []Citation{},
		FinishReason: ch.NativeFinishReason, Refusal: strings.TrimSpace(msg.Refusal),
		Usage: Usage{PromptTokens: u.PromptTokens, CompletionTokens: u.CompletionTokens, Cost: u.Cost,
			CachedTokens: u.PromptTokensDetails.CachedTokens, CacheWriteTokens: u.PromptTokensDetails.CacheWriteTokens,
			ReasoningTokens: u.CompletionTokensDetails.ReasoningTokens}}
	if out.FinishReason == "" {
		out.FinishReason = ch.FinishReason
	}
	if out.Model == "" {
		out.Model = model
	}
	// Content: a string, or parts (text and images) for some providers.
	var parts []contentPart
	if err := json.Unmarshal(msg.Content, &out.Text); err != nil && json.Unmarshal(msg.Content, &parts) == nil {
		for _, p := range parts {
			switch {
			case p.Type == "text":
				out.Text += p.Text
			case p.Type == "image_url" && p.ImageURL != nil:
				out.Images = append(out.Images, p.ImageURL.URL)
			}
		}
	}
	for _, im := range msg.Images {
		out.Images = append(out.Images, im.ImageURL.URL)
	}
	out.Images = append(out.Images, dataURLs(out.Text)...) // an image written into the text
	kept := out.Images[:0]
	for _, u := range out.Images {
		if strings.HasPrefix(u, "data:image/") {
			kept = append(kept, u)
		}
	}
	out.Images = kept
	seen := map[string]bool{}
	for _, a := range msg.Annotations {
		u := a.URLCitation.URL
		web := strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://")
		if a.Type != "url_citation" || seen[u] || !web {
			continue
		}
		seen[u] = true
		title := strings.TrimSpace(a.URLCitation.Title)
		if title == "" {
			title = u
		}
		out.Citations = append(out.Citations, Citation{Title: title, URL: u})
	}
	return out, nil
}
