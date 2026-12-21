package ai

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// checkRetryTokens is the AI check's room when its first answer was cut off.
const checkRetryTokens = 4000

// CheckPair is a reference line and the subtitle line timed against it, with
// GapMS the subtitle's start minus the reference's (Line "" when none).
type CheckPair struct {
	Reference string
	Line      string
	GapMS     int
	HasLine   bool
}

// Verdict kinds of the AI check (spec §8 "AI checks score", as in the iOS app).
const (
	VerdictMatch     = "match"
	VerdictPartial   = "partial"
	VerdictWrongFile = "wrong_file"
)

// Verdict is the AI check's answer for a timed subtitle.
type Verdict struct {
	Kind       string  `json:"verdict"`
	Confidence float64 `json:"confidence"` // 0–1
	Reason     string  `json:"reason"`
	Bad        []int   `json:"bad"` // indexes into the pairs sent
	Model      string  `json:"model"`
	Cost       float64 `json:"cost"`
}

// checkRequest is the iOS app's compact prompt: no system message, one line
// per pair ("index|reference|line|gap"), a short JSON answer.
func checkRequest(pairs []CheckPair, from, to, model string) ChatRequest {
	clip := func(s string) string {
		s = strings.ReplaceAll(s, "\n", " ")
		if r := []rune(s); len(r) > 90 {
			s = string(r[:90])
		}
		return s
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Subtitle check. Each line: index|%s line|%s line paired by timing|%s start minus %s start.\n", from, to, to, from)
	fmt.Fprintf(&b, "Does the %s subtitle say the same as the %s one, in time? Translations differ in wording; that's fine.\n", to, from)
	b.WriteString(`Answer JSON only: {"verdict":"match|partial|wrong_file","confidence":0-1,"reason":"one short sentence in English","bad":[indexes not matching or off by over 1s]}`)
	for i, p := range pairs {
		line, gap := "-", "none"
		if p.HasLine {
			line, gap = clip(p.Line), fmt.Sprintf("%+.1fs", float64(p.GapMS)/1000)
		}
		fmt.Fprintf(&b, "\n%d|%s|%s|%s", i, clip(p.Reference), line, gap)
	}
	// No reasoning: the answer is a short verdict, and a model that thinks by
	// default spent all 150 tokens thinking and answered nothing (#203).
	return ChatRequest{Model: model, Temperature: ptr(0.0), MaxTokens: 150, Reasoning: &Reasoning{Effort: "none"},
		Messages: []Message{{Role: "user", Content: b.String()}}}
}

// parseVerdict reads the model's JSON (code fences tolerated); ok false when it isn't one.
func parseVerdict(text string, n int) (Verdict, bool) {
	i, j := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if i < 0 || j <= i {
		return Verdict{}, false
	}
	var out struct {
		Verdict    string   `json:"verdict"`
		Confidence *float64 `json:"confidence"`
		Reason     string   `json:"reason"`
		Bad        []int    `json:"bad"`
	}
	if json.Unmarshal([]byte(text[i:j+1]), &out) != nil {
		return Verdict{}, false
	}
	switch out.Verdict {
	case VerdictMatch, VerdictPartial, VerdictWrongFile:
	default:
		return Verdict{}, false
	}
	v := Verdict{Kind: out.Verdict, Reason: out.Reason, Bad: []int{}}
	if out.Confidence != nil {
		v.Confidence = min(1, max(0, *out.Confidence))
	}
	for _, k := range out.Bad {
		if k >= 0 && k < n {
			v.Bad = append(v.Bad, k)
		}
	}
	return v, true
}

// CheckSubtitle asks the subtitle model whether a timed subtitle says the same
// as its reference (spec §8 "AI checks score"). An invalid answer is retried once.
func (s *Service) CheckSubtitle(ctx context.Context, from, to string, pairs []CheckPair) (Verdict, error) {
	c, model, err := s.subtitleClient(ctx)
	if err != nil {
		return Verdict{}, err
	}
	req := checkRequest(pairs, cmp.Or(from, "reference"), cmp.Or(to, "subtitle"), model)
	cost := 0.0
	for range 2 {
		res, err := c.Chat(ctx, req)
		if err != nil {
			return Verdict{Cost: cost}, err
		}
		cost += res.Cost
		if v, ok := parseVerdict(res.Text, len(pairs)); ok {
			v.Model, v.Cost = cmp.Or(res.Model, model), cost
			return v, nil
		}
		if res.FinishReason == "length" || res.FinishReason == "max_tokens" {
			// Cut off (a model that thinks anyway): room to think and answer.
			req.MaxTokens = checkRetryTokens
		}
	}
	return Verdict{Cost: cost}, &AnswerError{"the model's AI check answer was invalid twice: try again or pick another model"}
}

// CheckDialogue asks the subtitle model whether lines made from a video's
// audio read as the dialogue of that work (#239, spec FR-008): a sample of
// lines with the title, the synopsis and the character names. A wrong film,
// a transcript of noise or a wrong language is "wrong_file"; names or lines
// that look misheard, "partial".
func (s *Service) CheckDialogue(ctx context.Context, w SubtitleWork, lang string, lines []string) (Verdict, error) {
	c, model, err := s.subtitleClient(ctx)
	if err != nil {
		return Verdict{}, err
	}
	clip := func(t string) string {
		t = strings.ReplaceAll(t, "\n", " ")
		if r := []rune(t); len(r) > 90 {
			t = string(r[:90])
		}
		return t
	}
	var b strings.Builder
	title := w.Title
	if w.ShowTitle != "" {
		title = fmt.Sprintf("%s, season %d episode %d, %q", w.ShowTitle, w.Season, w.Episode, w.Title)
	}
	fmt.Fprintf(&b, "Subtitle check. These lines were made by speech recognition from the audio of %s", title)
	if w.Year > 0 {
		fmt.Fprintf(&b, " (%d)", w.Year)
	}
	fmt.Fprintf(&b, ", spoken in %q.\n", lang)
	if w.Synopsis != "" {
		fmt.Fprintf(&b, "Synopsis: %s\n", clip(w.Synopsis))
	}
	if len(w.Characters) > 0 {
		fmt.Fprintf(&b, "Characters: %s\n", strings.Join(w.Characters[:min(len(w.Characters), 25)], ", "))
	}
	b.WriteString("Do they read as the dialogue of this work: right language, sensible sentences, the right names? " +
		`Answer JSON only: {"verdict":"match|partial|wrong_file","confidence":0-1,"reason":"one short sentence in English"}` + "\n")
	for i, l := range lines {
		fmt.Fprintf(&b, "%d|%s\n", i, clip(l))
	}
	req := ChatRequest{Model: model, Temperature: ptr(0.0), MaxTokens: 150, Reasoning: &Reasoning{Effort: "none"},
		Messages: []Message{{Role: "user", Content: b.String()}}}
	cost := 0.0
	for range 2 {
		res, err := c.Chat(ctx, req)
		if err != nil {
			return Verdict{Cost: cost}, err
		}
		cost += res.Cost
		if v, ok := parseVerdict(res.Text, len(lines)); ok {
			v.Model, v.Cost = cmp.Or(res.Model, model), cost
			return v, nil
		}
		if res.FinishReason == "length" || res.FinishReason == "max_tokens" {
			req.MaxTokens = checkRetryTokens
		}
	}
	return Verdict{Cost: cost}, &AnswerError{"the model's AI check answer was invalid twice: try again or pick another model"}
}
