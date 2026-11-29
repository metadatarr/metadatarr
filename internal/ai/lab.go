package ai

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Translation lab (#42): the same sample of a reference translated by 1 to 4
// variants (a model and reasoning per step), each as a job of kind
// subtitle_lab, then compared: cost, tokens, retries, flags, corrections and
// chrF against a human subtitle when there is one. Nothing changes Settings.

// LabMaxVariants is how many variants a lab run takes.
const LabMaxVariants = 4

// LabVariant is one configuration tried.
type LabVariant struct {
	Name     string                `json:"name"`
	Steps    map[string]StepConfig `json:"steps"`
	JobID    int64                 `json:"job_id"`
	Estimate JobEstimate           `json:"estimate"`
}

// LabRun is a lab test of one sample.
type LabRun struct {
	ID          int64        `json:"id"`
	RatingKey   string       `json:"rating_key"`
	Title       string       `json:"title"`
	ReferenceID int          `json:"reference_id"`
	Lang        string       `json:"lang"`
	From        int          `json:"from"`
	To          int          `json:"to"`
	Total       int          `json:"total"`
	HumanID     int          `json:"human_id"`
	Mode        string       `json:"mode"`
	NewBible    bool         `json:"new_bible"`
	Variants    []LabVariant `json:"variants"`
	CreatedAt   string       `json:"created_at"`
	// List only: each variant's job state and cost.
	States []string  `json:"states,omitempty"`
	Costs  []float64 `json:"costs,omitempty"`
}

// NewLabRun is a lab run to start. Input is the sample (its texts and
// durations only); Human, per sample cue, the human subtitle's text.
type NewLabRun struct {
	Title    string
	Mode     string
	NewBible bool
	Input    JobInput
	From     int
	To       int
	Total    int
	HumanID  int
	Human    []string
	Variants []LabVariant
}

// CheckLabVariants checks a run's variants: 1 to LabMaxVariants, distinct
// names, a translate model each.
func CheckLabVariants(vs []LabVariant) error {
	if len(vs) == 0 || len(vs) > LabMaxVariants {
		return &SetupError{fmt.Sprintf("a lab run takes 1 to %d variants", LabMaxVariants)}
	}
	seen := map[string]bool{}
	for _, v := range vs {
		if strings.TrimSpace(v.Name) == "" || seen[v.Name] {
			return &SetupError{"each variant needs its own name"}
		}
		seen[v.Name] = true
		if v.Steps[StepTranslate].Model == "" {
			return &SetupError{"variant " + v.Name + " has no translate model"}
		}
		for st, c := range v.Steps {
			if !slices.Contains(ModelSteps, st) {
				return &SetupError{"unknown step " + st}
			}
			switch c.Reasoning {
			case "", "none", "low", "medium", "high":
			default:
				return &SetupError{"reasoning must be default, none, low, medium or high"}
			}
		}
	}
	return nil
}

// CreateLabRun estimates every variant, then starts one job per variant.
func (s *Service) CreateLabRun(ctx context.Context, nr NewLabRun) (LabRun, error) {
	if err := CheckLabVariants(nr.Variants); err != nil {
		return LabRun{}, err
	}
	vs := slices.Clone(nr.Variants)
	for i := range vs {
		e, err := s.EstimateSteps(ctx, nr.Input, vs[i].Steps, nr.NewBible)
		if err != nil {
			return LabRun{}, err
		}
		vs[i].Estimate = e
	}
	run := LabRun{RatingKey: nr.Input.Work.RatingKey, Title: nr.Title, ReferenceID: nr.Input.Work.ReferenceID,
		Lang: nr.Input.Work.TargetLang, From: nr.From, To: nr.To, Total: nr.Total, HumanID: nr.HumanID, Mode: nr.Mode,
		NewBible: nr.NewBible, CreatedAt: s.now().UTC().Format(time.RFC3339)}
	human := nr.Human
	if human == nil {
		human = []string{}
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO ai_lab_runs (rating_key, title, reference_id, lang, cue_from, cue_to,
			cues_total, human_id, mode, new_bible, source, human, variants, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '[]', ?)`,
		run.RatingKey, run.Title, run.ReferenceID, run.Lang, run.From, run.To, run.Total, run.HumanID, run.Mode, run.NewBible,
		plainJSON(nr.Input.Texts), plainJSON(human), run.CreatedAt)
	if err != nil {
		return LabRun{}, err
	}
	run.ID, _ = res.LastInsertId()
	for i := range vs {
		j, err := s.CreateJob(ctx, NewJob{Kind: JobKindLab, Mode: nr.Mode, Input: nr.Input, Steps: vs[i].Steps,
			NewBible: nr.NewBible, Title: fmt.Sprintf("Lab #%d %s · %s (cues %d–%d)", run.ID, vs[i].Name, nr.Title, nr.From, nr.To)})
		if err != nil {
			return LabRun{}, err // the variants already started keep running; the run lists them
		}
		vs[i].JobID = j.ID
		run.Variants = vs[:i+1]
		if _, err := s.db.ExecContext(ctx, `UPDATE ai_lab_runs SET variants = ? WHERE id = ?`, plainJSON(run.Variants), run.ID); err != nil {
			return LabRun{}, err
		}
	}
	return run, nil
}

const labColumns = `id, rating_key, title, reference_id, lang, cue_from, cue_to, cues_total, human_id, mode, new_bible, variants, created_at`

func scanLabRun(sc interface{ Scan(...any) error }, extra ...any) (LabRun, error) {
	var r LabRun
	var vs string
	err := sc.Scan(append([]any{&r.ID, &r.RatingKey, &r.Title, &r.ReferenceID, &r.Lang, &r.From, &r.To, &r.Total, &r.HumanID,
		&r.Mode, &r.NewBible, &vs, &r.CreatedAt}, extra...)...)
	_ = json.Unmarshal([]byte(vs), &r.Variants)
	return r, err
}

// LabRuns lists the lab runs, newest first, with each variant's job state and cost.
func (s *Service) LabRuns(ctx context.Context, limit int) ([]LabRun, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+labColumns+` FROM ai_lab_runs ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	out := []LabRun{}
	for rows.Next() {
		r, err := scanLabRun(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		out = append(out, r)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	for i := range out {
		for _, v := range out[i].Variants {
			state, cost := "gone", 0.0 // the item and its jobs were deleted
			j, err := scanJob(s.db.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM ai_jobs WHERE id = ?`, v.JobID))
			if err == nil {
				state, cost = j.State, j.Cost
			} else if !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
			out[i].States, out[i].Costs = append(out[i].States, state), append(out[i].Costs, cost)
		}
	}
	return out, nil
}

// ErrLabRunNotFound is a lab run id that doesn't exist.
var ErrLabRunNotFound = errors.New("lab run not found")

// LabStep is what one step of a variant did.
type LabStep struct {
	Step            string  `json:"step"`
	Model           string  `json:"model"`
	Reasoning       string  `json:"reasoning"`
	Requests        int     `json:"requests"`
	PromptTokens    int     `json:"prompt_tokens"`
	CachedTokens    int     `json:"cached_tokens"`
	OutputTokens    int     `json:"output_tokens"`
	ReasoningTokens int     `json:"reasoning_tokens"`
	Cost            float64 `json:"cost"`
	EstCost         float64 `json:"est_cost"` // the same requests at the listed prices
	Estimate        float64 `json:"estimate"` // before the run, in the run's mode (-1 unknown)
	Reused          bool    `json:"reused,omitempty"`
}

// LabReason is how many corrections gave one reason.
type LabReason struct {
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

// LabResult is a variant's outcome.
type LabResult struct {
	Name     string    `json:"name"`
	Job      *Job      `json:"job"` // nil: the job is gone
	Seconds  int       `json:"seconds"`
	Steps    []LabStep `json:"steps"`
	Estimate float64   `json:"estimate"`
	Retries  int       `json:"retries"`
	Shifted  int       `json:"shifted"` // retries because translations moved off their cues
	// FlagsTranslate and FlagsEnd are the Go checks' flags after translate
	// and at the end (-1: not there yet).
	FlagsTranslate int         `json:"flags_translate"`
	FlagsEnd       int         `json:"flags_end"`
	Corrections    int         `json:"corrections"`
	Reasons        []LabReason `json:"reasons"`
	// ChrF against the human subtitle, 0–100 (-1: no human subtitle or not done).
	ChrF  float64  `json:"chrf"`
	Texts []string `json:"texts"`
}

// LabRunDetail is a run with its sample, the human subtitle and every variant's result.
type LabRunDetail struct {
	Run     LabRun      `json:"run"`
	Source  []string    `json:"source"`
	Human   []string    `json:"human"`
	Results []LabResult `json:"results"`
}

// LabRunDetail reads a run and measures its variants.
func (s *Service) LabRunDetail(ctx context.Context, id int64) (LabRunDetail, error) {
	var src, human string
	r, err := scanLabRun(s.db.QueryRowContext(ctx, `SELECT `+labColumns+`, source, human FROM ai_lab_runs WHERE id = ?`, id), &src, &human)
	if errors.Is(err, sql.ErrNoRows) {
		return LabRunDetail{}, ErrLabRunNotFound
	} else if err != nil {
		return LabRunDetail{}, err
	}
	d := LabRunDetail{Run: r, Source: []string{}, Human: []string{}, Results: []LabResult{}}
	if err := errors.Join(json.Unmarshal([]byte(src), &d.Source), json.Unmarshal([]byte(human), &d.Human)); err != nil {
		return d, fmt.Errorf("lab run %d: %w", id, err)
	}
	for _, v := range r.Variants {
		j, err := s.GetJob(ctx, v.JobID)
		if errors.Is(err, ErrJobNotFound) {
			d.Results = append(d.Results, LabResult{Name: v.Name, FlagsTranslate: -1, FlagsEnd: -1, ChrF: -1,
				Steps: []LabStep{}, Reasons: []LabReason{}, Texts: []string{}})
			continue
		} else if err != nil {
			return d, err
		}
		reqs, err := s.requests(ctx, "r.job_id = ?", v.JobID)
		if err != nil {
			return d, err
		}
		d.Results = append(d.Results, labResult(v, j, reqs, d.Human, r.Mode, s.now()))
	}
	return d, nil
}

var checksLine = regexp.MustCompile(`^checks: (\d+) of`)

// labResult measures a variant's job.
func labResult(v LabVariant, j Job, reqs []JobRequest, human []string, mode string, now time.Time) LabResult {
	res := LabResult{Name: v.Name, Job: &j, Estimate: v.Estimate.Cost, FlagsTranslate: -1, FlagsEnd: -1, ChrF: -1,
		Reasons: []LabReason{}, Texts: j.Texts}
	if mode == ModeBatch {
		res.Estimate = v.Estimate.BatchCost
	}
	start, _ := time.Parse(time.RFC3339, j.CreatedAt)
	end, _ := time.Parse(time.RFC3339, j.UpdatedAt)
	if j.State == JobRunning {
		end = now
	}
	res.Seconds = int(end.Sub(start).Seconds())
	for _, st := range ModelSteps {
		c := j.Steps[st]
		if c.Model == "" {
			continue
		}
		ls := LabStep{Step: st, Model: c.Model, Reasoning: c.Reasoning, Estimate: -1}
		for _, e := range v.Estimate.Steps {
			if e.Step == st {
				ls.Estimate, ls.Reused = e.Cost, e.Reused
				if mode == ModeBatch {
					ls.Estimate = e.BatchCost
				}
			}
		}
		for _, r := range reqs {
			if r.Step != st {
				continue
			}
			ls.Requests++
			ls.PromptTokens += r.PromptTokens
			ls.CachedTokens += r.CachedTokens
			ls.OutputTokens += r.OutputTokens
			ls.ReasoningTokens += r.ReasoningTokens
			ls.Cost += r.Cost
			ls.EstCost += r.EstCost
		}
		res.Steps = append(res.Steps, ls)
	}
	for _, r := range reqs {
		if r.Attempt > 1 {
			res.Retries++
		}
		if strings.Contains(r.Error, "don't line up") {
			res.Shifted++
		}
	}
	for _, l := range j.Log {
		if m := checksLine.FindStringSubmatch(l.Msg); m != nil {
			n, _ := strconv.Atoi(m[1])
			if res.FlagsTranslate < 0 {
				res.FlagsTranslate = n
			}
			res.FlagsEnd = n
		}
	}
	res.Corrections = len(j.Corrections)
	count := map[string]int{}
	for _, c := range j.Corrections {
		count[reasonKey(c.Why)]++
	}
	for k, n := range count {
		res.Reasons = append(res.Reasons, LabReason{k, n})
	}
	slices.SortFunc(res.Reasons, func(a, b LabReason) int { return cmpInt(b.Count, a.Count, a.Reason, b.Reason) })
	if j.State == JobReady && len(human) == len(j.Texts) {
		res.ChrF = ChrF(j.Texts, human)
	}
	return res
}

func cmpInt(a, b int, sa, sb string) int {
	if a != b {
		return a - b
	}
	return strings.Compare(sa, sb)
}

// reasonKey groups a correction's reason: lower case, up to its first
// separator ("reading speed 21 chars/s (source 14)" → "reading speed").
func reasonKey(why string) string {
	why = strings.ToLower(strings.TrimSpace(why))
	if i := strings.IndexAny(why, ":(,;0123456789"); i >= 0 {
		why = why[:i]
	}
	if why = strings.TrimSpace(why); why == "" {
		return "(no reason)"
	}
	return why
}

// ChrF is the corpus chrF of hyp against ref (character n-grams of 1 to 6,
// β = 2, spaces and tags left out, as sacreBLEU's default), 0–100. Pairs with
// an empty ref are skipped; -1 when none is left.
func ChrF(hyp, ref []string) float64 {
	const order, beta = 6, 2.0
	var match, hypN, refN [order + 1]float64
	pairs := 0
	for i := range min(len(hyp), len(ref)) {
		r := []rune(chrfText(ref[i]))
		if len(r) == 0 {
			continue
		}
		pairs++
		h := []rune(chrfText(hyp[i]))
		for n := 1; n <= order; n++ {
			hc, rc := ngrams(h, n), ngrams(r, n)
			for g, c := range hc {
				match[n] += float64(min(c, rc[g]))
				hypN[n] += float64(c)
			}
			for _, c := range rc {
				refN[n] += float64(c)
			}
		}
	}
	if pairs == 0 {
		return -1
	}
	// An F-score per order, averaged over the orders both sides have (sacreBLEU 2).
	var f float64
	orders := 0
	for n := 1; n <= order; n++ {
		if hypN[n] == 0 || refN[n] == 0 {
			continue
		}
		orders++
		if p, r := match[n]/hypN[n], match[n]/refN[n]; p+r > 0 {
			f += (1 + beta*beta) * p * r / (beta*beta*p + r)
		}
	}
	if orders == 0 {
		return 0
	}
	return 100 * f / float64(orders)
}

func chrfText(t string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, tags.ReplaceAllString(t, ""))
}

func ngrams(r []rune, n int) map[string]int {
	out := map[string]int{}
	for i := 0; i+n <= len(r); i++ {
		out[string(r[i:i+n])]++
	}
	return out
}
