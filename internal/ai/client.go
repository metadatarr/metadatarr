// Package ai talks to an OpenRouter-compatible chat completions API and
// drafts missing text (summary, tagline, title) for Plex items, from TMDB's
// text in another language, a web search, or the metadata alone.
//
// Nothing here runs during a scan: every call follows a click in the UI.
package ai

import (
	"bytes"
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
	case resp.StatusCode == http.StatusOK:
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
}

// Model cases: each has its own model setting.
const (
	CaseTranslate = "translate"
	CaseWeb       = "web"
	CaseDraft     = "draft"
	CaseLogo      = "logo"
	CaseSubtitle  = "subtitle" // subtitle translation and match check (#20)
)

// Cases are the model cases, in Settings order.
var Cases = []string{CaseTranslate, CaseWeb, CaseDraft, CaseLogo, CaseSubtitle}

// Fits reports whether the model can serve a case. A model whose list entry
// has no modalities is assumed to be a text model.
func (m Model) Fits(c string) bool {
	switch c {
	case CaseTranslate, CaseWeb, CaseDraft, CaseSubtitle:
		out := m.Architecture.OutputModalities
		// Image generators that also answer in text stay out of the text lists.
		return len(out) == 0 || (slices.Contains(out, "text") && !slices.Contains(out, "image"))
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
	return models, nil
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
}

type contentPart struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	ImageURL *struct {
		URL string `json:"url"`
	} `json:"image_url,omitempty"`
}

// MarshalJSON implements json.Marshaler.
func (m Message) MarshalJSON() ([]byte, error) {
	if len(m.Images) == 0 {
		return json.Marshal(struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		}{m.Role, m.Content})
	}
	parts := []contentPart{{Type: "text", Text: m.Content}}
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
	// Usage asks OpenRouter to return the cost of the call.
	Usage *struct {
		Include bool `json:"include"`
	} `json:"usage,omitempty"`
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
		Cost float64 `json:"cost"`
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
	if len(resp.Choices) == 0 {
		return ChatResult{}, errors.New("the model returned no answer")
	}
	ch := resp.Choices[0]
	msg := ch.Message
	out := ChatResult{Model: resp.Model, Cost: resp.Usage.Cost, Citations: []Citation{},
		FinishReason: ch.NativeFinishReason, Refusal: strings.TrimSpace(msg.Refusal)}
	if out.FinishReason == "" {
		out.FinishReason = ch.FinishReason
	}
	if out.Model == "" {
		out.Model = req.Model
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
