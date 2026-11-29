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
	"time"
)

// AI subtitle translation (#20, #40: see pipeline.go and jobs.go) and match
// check. The model only ever sees cue texts by number: timing is never sent.

// MatchSample is how many cue pairs the match check sends.
const MatchSample = 40

// SubtitleWork is what the model is told about the subtitle's item. It never
// holds tokens, Plex URLs or file paths.
type SubtitleWork struct {
	RatingKey   string   `json:"rating_key"`
	ReferenceID int      `json:"reference_id"`
	Type        string   `json:"type"` // movie | episode
	Title       string   `json:"title"`
	Year        int      `json:"year"`
	ShowTitle   string   `json:"show_title,omitempty"` // episodes
	Season      int      `json:"season,omitempty"`
	Episode     int      `json:"episode,omitempty"`
	Synopsis    string   `json:"synopsis"`
	Characters  []string `json:"characters"`
	SourceLang  string   `json:"source_lang"` // the reference track's language
	TargetLang  string   `json:"target_lang"`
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

// plainJSON marshals v keeping <i> tags as they are (no \u003c escapes).
func plainJSON(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSpace(b.String())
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
		"translation, one entry per cue to translate and nothing else. Cues often split a sentence over " +
		"several numbers (captions wrap mid-sentence): keep that split, each number with its own part of the " +
		"translated sentence; never move text into another cue nor leave a number out."
	if c := conventions[w.TargetLang]; c != "" {
		s += " " + c
	}
	return s + "\n\n" + describeWork(w)
}

// cachedTranslation returns a finished translation of the same reference
// into the same language by the same models (nil when there is none, or the
// reference changed under the same stream id).
func (s *Service) cachedTranslation(ctx context.Context, w SubtitleWork, models string, n int) ([]string, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT texts FROM ai_subtitle_translations
		WHERE rating_key = ? AND reference_id = ? AND lang = ? AND model = ?`,
		w.RatingKey, w.ReferenceID, w.TargetLang, models).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var texts []string
	if json.Unmarshal([]byte(raw), &texts) != nil || len(texts) != n {
		return nil, nil
	}
	return texts, nil
}

func (s *Service) saveTranslation(ctx context.Context, w SubtitleWork, models string, texts []string, cost float64) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO ai_subtitle_translations
			(rating_key, reference_id, lang, model, texts, cost, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(rating_key, reference_id, lang, model) DO UPDATE SET texts = excluded.texts,
			cost = excluded.cost, created_at = excluded.created_at`,
		w.RatingKey, w.ReferenceID, w.TargetLang, models, plainJSON(texts), cost, s.now().UTC().Format(time.RFC3339))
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
