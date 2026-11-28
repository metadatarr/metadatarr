package ai

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// AI subtitle translation and match check (#20). The model only ever sees
// and returns cue texts by number: timing is never sent nor changed.

const (
	// SubtitleBatch is how many cues one request translates.
	SubtitleBatch = 50
	// subtitleContext is how many cues before a batch are sent as context.
	subtitleContext = 3
	// subtitleParallel is how many batches run at once.
	subtitleParallel = 4
	// MatchSample is how many cue pairs the match check sends.
	MatchSample = 40
)

// SubtitleWork is what the model is told about the subtitle's item. It never
// holds tokens, Plex URLs or file paths.
type SubtitleWork struct {
	RatingKey   string
	ReferenceID int
	Type        string // movie | episode
	Title       string
	Year        int
	ShowTitle   string // episodes
	Season      int
	Episode     int
	Synopsis    string
	Characters  []string
	SourceLang  string // the reference track's language
	TargetLang  string
}

// SubtitleTranslation is a reference track's cue texts in the target language.
type SubtitleTranslation struct {
	Texts     []string `json:"-"`
	Model     string   `json:"model"`
	Cost      float64  `json:"cost"`
	Cached    bool     `json:"cached"`
	CreatedAt string   `json:"created_at"`
}

// SubtitleEstimate is the expected size and cost of a translation, from the
// model's listed prices. Cost is -1 when the model's price is unknown.
type SubtitleEstimate struct {
	Model        string  `json:"model"`
	Cues         int     `json:"cues"`
	Batches      int     `json:"batches"`
	InputTokens  int     `json:"input_tokens"`
	OutputTokens int     `json:"output_tokens"`
	Cost         float64 `json:"cost"`
	// Cached: this translation is already stored and costs nothing.
	Cached bool `json:"cached"`
}

// subtitleClient returns a client and the subtitle model, or a SetupError.
func (s *Service) subtitleClient(ctx context.Context) (*Client, string, error) {
	c, cfg, err := s.Client(ctx)
	if err != nil {
		return nil, "", err
	}
	m := cfg.Model(CaseSubtitle)
	if m == "" {
		return nil, "", &SetupError{"no AI model is set for subtitles: pick one in Settings"}
	}
	return c, m, nil
}

// tokens estimates a text's token count (about 3.5 characters a token).
func tokens(s string) int { return (utf8.RuneCountInString(s)*2 + 6) / 7 }

// EstimateSubtitle estimates translating texts (one per cue), with no
// request to the model (only the cached model list for prices).
func (s *Service) EstimateSubtitle(ctx context.Context, w SubtitleWork, texts []string) (SubtitleEstimate, error) {
	_, model, err := s.subtitleClient(ctx)
	if err != nil {
		return SubtitleEstimate{}, err
	}
	e := SubtitleEstimate{Model: model, Cues: len(texts), Cost: -1}
	if _, ok, err := s.cachedSubtitle(ctx, w, model); err != nil {
		return e, err
	} else if ok {
		e.Cached = true
	}
	sys := tokens(subtitleSystem(w))
	for lo := 0; lo < len(texts); lo += SubtitleBatch {
		hi := min(lo+SubtitleBatch, len(texts))
		e.Batches++
		e.InputTokens += sys + tokens(batchMessage(texts, lo, hi))
		for _, t := range texts[lo:hi] {
			e.OutputTokens += tokens(t)*6/5 + 6 // a translation runs ~20 % longer, plus `"12": "",`
		}
	}
	models, _, err := s.Models(ctx, false)
	if err != nil {
		return e, nil // no price: the estimate still has the sizes
	}
	for _, m := range models {
		in, err1 := strconv.ParseFloat(m.Pricing.Prompt, 64)
		out, err2 := strconv.ParseFloat(m.Pricing.Completion, 64)
		if m.ID == model && err1 == nil && err2 == nil {
			e.Cost = float64(e.InputTokens)*in + float64(e.OutputTokens)*out
		}
	}
	return e, nil
}

// TranslateSubtitle translates texts (one per reference cue) into
// w.TargetLang, in batches; a batch whose answer is invalid is retried once.
// The result is cached per item, reference, language and model.
func (s *Service) TranslateSubtitle(ctx context.Context, w SubtitleWork, texts []string, regenerate bool) (SubtitleTranslation, error) {
	if w.TargetLang == "" {
		return SubtitleTranslation{}, &SetupError{"the library has no target language"}
	}
	c, model, err := s.subtitleClient(ctx)
	if err != nil {
		return SubtitleTranslation{}, err
	}
	if !regenerate {
		if t, ok, err := s.cachedSubtitle(ctx, w, model); err != nil || ok {
			if ok && len(t.Texts) != len(texts) { // the reference changed under the same stream id
				ok = false
			}
			if err != nil || ok {
				return t, err
			}
		}
	}
	out := make([]string, len(texts))
	sys := subtitleSystem(w)
	var mu sync.Mutex
	var cost float64
	var used string
	var errs []error
	var wg sync.WaitGroup
	sem := make(chan struct{}, subtitleParallel)
	for lo := 0; lo < len(texts); lo += SubtitleBatch {
		hi := min(lo+SubtitleBatch, len(texts))
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			got, c2, m, err := translateBatch(ctx, c, model, sys, texts, lo, hi)
			mu.Lock()
			defer mu.Unlock()
			cost += c2
			if err != nil {
				errs = append(errs, err)
				return
			}
			used = m
			copy(out[lo:hi], got)
		}()
	}
	wg.Wait()
	if len(errs) > 0 {
		return SubtitleTranslation{Cost: cost}, errs[0]
	}
	t := SubtitleTranslation{Texts: out, Model: cmp.Or(used, model), Cost: cost, CreatedAt: s.now().UTC().Format(time.RFC3339)}
	return t, s.saveSubtitle(ctx, w, model, t)
}

// translateBatch translates texts[lo:hi], retrying once on an invalid answer.
func translateBatch(ctx context.Context, c *Client, model, sys string, texts []string, lo, hi int) ([]string, float64, string, error) {
	req := ChatRequest{Model: model, Temperature: ptr(0.2), MaxTokens: 8000,
		Messages: []Message{{Role: "system", Content: sys}, {Role: "user", Content: batchMessage(texts, lo, hi)}}}
	var cost float64
	var bad error
	for range 2 {
		res, err := c.Chat(ctx, req)
		if err != nil {
			return nil, cost, "", err
		}
		cost += res.Cost
		got, err := parseNumbered(res.Text, lo, hi)
		if err == nil {
			return got, cost, res.Model, nil
		}
		bad = err
	}
	return nil, cost, "", &AnswerError{fmt.Sprintf("the model's translation of cues %d–%d was invalid twice (%v): try again or pick another model", lo+1, hi, bad)}
}

type numbered struct {
	N    int    `json:"n"`
	Text string `json:"text"`
}

// batchMessage is the user message for texts[lo:hi], with a few cues before
// as context. Cues are numbered from 1.
func batchMessage(texts []string, lo, hi int) string {
	var ctxCues, cues []numbered
	for i := max(0, lo-subtitleContext); i < lo; i++ {
		ctxCues = append(ctxCues, numbered{i + 1, texts[i]})
	}
	for i := lo; i < hi; i++ {
		cues = append(cues, numbered{i + 1, texts[i]})
	}
	return fmt.Sprintf("Translate the %d cues of \"translate\" (numbers %d to %d). \"context\" is only there to help: "+
		"don't translate it.\n\n%s", hi-lo, lo+1, hi, plainJSON(map[string]any{"context": ctxCues, "translate": cues}))
}

// plainJSON marshals v keeping <i> tags as they are (no \u003c escapes).
func plainJSON(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSpace(b.String())
}

// parseNumbered reads a {"<n>": "<text>"} answer that must hold exactly the
// numbers lo+1..hi.
func parseNumbered(answer string, lo, hi int) ([]string, error) {
	answer = strings.TrimSpace(answer)
	if i, j := strings.Index(answer, "{"), strings.LastIndex(answer, "}"); i >= 0 && j > i {
		answer = answer[i : j+1] // drop a ```json fence or a sentence around it
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(answer), &m); err != nil {
		return nil, errors.New("not a JSON object of texts")
	}
	out := make([]string, hi-lo)
	for i := lo; i < hi; i++ {
		t, ok := m[strconv.Itoa(i+1)]
		if !ok {
			return nil, fmt.Errorf("cue %d is missing", i+1)
		}
		out[i-lo] = strings.TrimSpace(t)
	}
	if len(m) != hi-lo {
		return nil, fmt.Errorf("%d texts for %d cues", len(m), hi-lo)
	}
	return out, nil
}

// conventions are a language's subtitle rules beyond the common ones.
var conventions = map[string]string{
	"fr": "French typography: a no-break space before ? ! : ; and inside « »; « » for quotes.",
	"es": "Spanish punctuation: opening ¿ and ¡.",
	"de": "German quotes „…“.",
}

// describeWork identifies the work for the model.
func describeWork(w SubtitleWork) string {
	var b strings.Builder
	if w.Type == "episode" && w.ShowTitle != "" {
		fmt.Fprintf(&b, "Episode S%02dE%02d %q of the TV series %q", w.Season, w.Episode, w.Title, w.ShowTitle)
	} else {
		fmt.Fprintf(&b, "The film %q", w.Title)
	}
	if w.Year > 0 {
		fmt.Fprintf(&b, " (%d)", w.Year)
	}
	b.WriteString(".\n")
	if w.Synopsis != "" {
		fmt.Fprintf(&b, "Synopsis: %s\n", w.Synopsis)
	}
	if len(w.Characters) > 0 {
		fmt.Fprintf(&b, "Main characters: %s\n", strings.Join(w.Characters, ", "))
	}
	return b.String()
}

func subtitleSystem(w SubtitleWork) string {
	s := "You translate subtitles from the language with ISO 639-1 code " + strconv.Quote(w.SourceLang) +
		" into " + strconv.Quote(w.TargetLang) + ". Translate each cue on its own, naturally and concisely, as " +
		"professional subtitles: at most 2 lines of at most 42 characters (a line break is \\n), condensing when " +
		"needed; keep names as they are known in that language; keep sound descriptions and music cues as such " +
		"(e.g. [door slams], ♪). Answer with a JSON object only, mapping each cue number (as a string) to its " +
		"translation, one entry per cue to translate and nothing else."
	if c := conventions[w.TargetLang]; c != "" {
		s += " " + c
	}
	return s + "\n\n" + describeWork(w)
}

func (s *Service) cachedSubtitle(ctx context.Context, w SubtitleWork, model string) (SubtitleTranslation, bool, error) {
	t := SubtitleTranslation{Model: model, Cached: true}
	var texts string
	err := s.db.QueryRowContext(ctx, `SELECT texts, cost, created_at FROM ai_subtitle_translations
		WHERE rating_key = ? AND reference_id = ? AND lang = ? AND model = ?`,
		w.RatingKey, w.ReferenceID, w.TargetLang, model).Scan(&texts, &t.Cost, &t.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return t, false, nil
	}
	if err != nil {
		return t, false, err
	}
	return t, true, json.Unmarshal([]byte(texts), &t.Texts)
}

func (s *Service) saveSubtitle(ctx context.Context, w SubtitleWork, model string, t SubtitleTranslation) error {
	texts, _ := json.Marshal(t.Texts)
	_, err := s.db.ExecContext(ctx, `INSERT INTO ai_subtitle_translations
			(rating_key, reference_id, lang, model, texts, cost, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(rating_key, reference_id, lang, model) DO UPDATE SET texts = excluded.texts,
			cost = excluded.cost, created_at = excluded.created_at`,
		w.RatingKey, w.ReferenceID, w.TargetLang, model, string(texts), t.Cost, t.CreatedAt)
	return err
}

// MatchPair is a subtitle cue and the reference cue it is aligned with.
type MatchPair struct {
	Reference string `json:"reference"`
	Subtitle  string `json:"subtitle"`
}

// MatchResult says which pairs (indexes) don't mean the same thing.
type MatchResult struct {
	Checked    int     `json:"checked"`
	Mismatches []int   `json:"-"`
	Model      string  `json:"model"`
	Cost       float64 `json:"cost"`
}

// MatchSubtitle asks the model, for each pair, whether the subtitle says the
// same thing as the reference (in another language): a check for the wrong
// film or release. An invalid answer is retried once.
func (s *Service) MatchSubtitle(ctx context.Context, w SubtitleWork, pairs []MatchPair) (MatchResult, error) {
	c, model, err := s.subtitleClient(ctx)
	if err != nil {
		return MatchResult{}, err
	}
	list := make([]map[string]any, len(pairs))
	for i, p := range pairs {
		list[i] = map[string]any{"n": i + 1, "reference": p.Reference, "subtitle": p.Subtitle}
	}
	sys := "You check that a subtitle in the language " + strconv.Quote(w.TargetLang) + " belongs to a film: for each " +
		"numbered pair, tell whether the subtitle line says the same thing as the reference line in " +
		strconv.Quote(w.SourceLang) + " (a free translation, a shorter line or a slightly shifted line still match). " +
		`Answer with a JSON object only: {"mismatch": [numbers of the pairs that clearly don't match]}.` + "\n\n" + describeWork(w)
	req := ChatRequest{Model: model, Temperature: ptr(0.0), MaxTokens: 1000,
		Messages: []Message{{Role: "system", Content: sys}, {Role: "user", Content: plainJSON(list)}}}
	r := MatchResult{Checked: len(pairs), Model: model, Mismatches: []int{}}
	for range 2 {
		res, err := c.Chat(ctx, req)
		if err != nil {
			return r, err
		}
		r.Cost += res.Cost
		r.Model = cmp.Or(res.Model, model)
		text := res.Text
		if i, j := strings.Index(text, "{"), strings.LastIndex(text, "}"); i >= 0 && j > i {
			text = text[i : j+1]
		}
		var ans struct {
			Mismatch []int `json:"mismatch"`
		}
		if json.Unmarshal([]byte(text), &ans) != nil {
			continue
		}
		for _, n := range ans.Mismatch {
			if n >= 1 && n <= len(pairs) {
				r.Mismatches = append(r.Mismatches, n-1)
			}
		}
		return r, nil
	}
	return r, &AnswerError{"the model's match check answer was invalid twice: try again or pick another model"}
}
