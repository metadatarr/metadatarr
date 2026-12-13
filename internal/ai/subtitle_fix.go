package ai

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

// FixAnswer is the model's answer for one doubtful row of a download (#155),
// as subtitles.FixAnswer.
type FixAnswer struct {
	F    []string `json:"f"`
	R    []string `json:"r"`
	Do   string   `json:"do"`
	Text string   `json:"text"`
	Why  string   `json:"why"`
}

// FixResult is what the AI fix returned: the answers of the requests that
// worked, what they cost, and how many requests failed.
type FixResult struct {
	Answers []FixAnswer
	Cost    float64
	Model   string
	Failed  int
}

// FixEstimate is the expected cost of the AI fix, before anything is sent.
type FixEstimate struct {
	Rows     int     `json:"rows"`
	Requests int     `json:"requests"`
	Model    string  `json:"model"`
	Cost     float64 `json:"cost"` // -1: the model's price is unknown
}

// fixOut is the expected answer size per doubtful row (tokens).
const fixOut = 45

// fixPrompt asks for a verdict on each doubtful row of the windows (each a
// list of formatted lines, "*" marking the doubtful ones).
func fixPrompt(from, to string, windows [][]string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Subtitle fix. %s reference lines (R) and the %s subtitle lines (F) timed against them: id start-end (seconds) text. "+
		"Lines starting with * are doubtful, why in [brackets]; the others are context.\n", from, to)
	b.WriteString("Translations often put one R line on two F lines, or two R lines on one F line: that is fine, and the F timing may need to follow the R lines.\n")
	b.WriteString("For each doubtful row give one item: f = the F ids, r = the R ids they translate, do =\n" +
		"ok: fine as it is;\nretime: the F lines translate these R lines and should take their timing (merged or split lines, too fast);\n" +
		"rewrite: one F line says something else than its R lines: text = the corrected line, same language and style;\n" +
		"add: R lines with no F line that need one: f = [], text = the new line;\nwrong: cannot be fixed this way.\n")
	fmt.Fprintf(&b, `Write texts in %s, " / " between the two lines of a subtitle. why = a few words in English. Answer JSON only: {"fixes":[{"f":["F12"],"r":["R40","R41"],"do":"retime","text":"","why":"..."}]}`, to)
	for _, w := range windows {
		b.WriteString("\n---")
		for _, l := range w {
			b.WriteString("\n" + l)
		}
	}
	return b.String()
}

// parseFix reads the model's JSON (code fences tolerated); ok false when it isn't one.
func parseFix(text string) ([]FixAnswer, bool) {
	i, j := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if i < 0 || j <= i {
		return nil, false
	}
	var out struct {
		Fixes []FixAnswer `json:"fixes"`
	}
	if json.Unmarshal([]byte(text[i:j+1]), &out) != nil || out.Fixes == nil {
		return nil, false
	}
	return out.Fixes, true
}

// FixLines asks the subtitle model about each batch of doubtful rows (each a
// list of windows of formatted lines), 4 requests at a time. An invalid
// answer is retried once; a batch that still fails is left out (Failed).
func (s *Service) FixLines(ctx context.Context, from, to string, batches [][][]string) (FixResult, error) {
	c, model, err := s.subtitleClient(ctx)
	if err != nil {
		return FixResult{}, err
	}
	from, to = cmp.Or(from, "reference"), cmp.Or(to, "subtitle")
	res := FixResult{Model: model}
	var mu sync.Mutex
	var wg sync.WaitGroup
	var lastErr error
	sem := make(chan struct{}, 4)
	for _, batch := range batches {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			req := ChatRequest{Model: model, Temperature: ptr(0.0), MaxTokens: 120 + fixOut*2*FixRowsIn(batch),
				Messages: []Message{{Role: "user", Content: fixPrompt(from, to, batch)}}}
			cost := 0.0
			var answers []FixAnswer
			ok := false
			for range 2 {
				r, err := c.Chat(ctx, req)
				if err != nil {
					mu.Lock()
					lastErr = err
					mu.Unlock()
					break
				}
				cost += r.Cost
				if answers, ok = parseFix(r.Text); ok {
					if r.Model != "" {
						mu.Lock()
						res.Model = r.Model
						mu.Unlock()
					}
					break
				}
			}
			mu.Lock()
			defer mu.Unlock()
			res.Cost += cost
			if ok {
				res.Answers = append(res.Answers, answers...)
			} else {
				res.Failed++
			}
		}()
	}
	wg.Wait()
	if res.Failed == len(batches) && len(batches) > 0 {
		if lastErr != nil {
			return res, lastErr
		}
		return res, &AnswerError{"the model's answers to the AI fix were invalid: try again or pick another model"}
	}
	return res, nil
}

// FixRowsIn counts the doubtful lines ("*") of a batch.
func FixRowsIn(batch [][]string) int {
	n := 0
	for _, w := range batch {
		for _, l := range w {
			if strings.HasPrefix(l, "*") {
				n++
			}
		}
	}
	return max(1, n)
}

// EstimateFix prices the AI fix of these batches with the subtitle model; no
// request is made.
func (s *Service) EstimateFix(ctx context.Context, from, to string, batches [][][]string, rows int) (FixEstimate, error) {
	_, model, err := s.subtitleClient(ctx)
	if err != nil {
		return FixEstimate{}, err
	}
	e := FixEstimate{Rows: rows, Requests: len(batches), Model: model, Cost: -1}
	models, _, err := s.Models(ctx, false)
	if err != nil || len(batches) == 0 {
		return e, nil
	}
	var u Usage
	for _, b := range batches {
		u.PromptTokens += tokens(fixPrompt(cmp.Or(from, "reference"), cmp.Or(to, "subtitle"), b))
		u.CompletionTokens += fixOut * FixRowsIn(b)
	}
	for _, m := range models {
		if m.ID == model {
			e.Cost = m.Pricing.At(u.PromptTokens / len(batches)).Cost(u)
		}
	}
	return e, nil
}
