package ai_test

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/ai/aitest"
)

func TestChrF(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		hyp, ref []string
		want     float64 // -1: no pair; otherwise within 0.5
	}{
		{"identical", []string{"Où étais-tu ?", "Bonjour."}, []string{"Où étais-tu ?", "Bonjour."}, 100},
		{"spaces and tags don't count", []string{"<i>Où  étais-tu?</i>"}, []string{"Où étais-tu ?"}, 100},
		{"nothing in common", []string{"xyz"}, []string{"abc"}, 0},
		{"no human line", []string{"Bonjour."}, []string{""}, -1},
		{"empty", nil, nil, -1},
		// "chat" vs "chats": orders 1–4 (no 5-gram in "chat"), precision 1,
		// recall 4/5, 3/4, 2/3, 1/2; F2 = 5·P·R/(4P+R) per order, averaged.
		{"partial", []string{"chat"}, []string{"chats"}, 100 * (4.0/4.8 + 3.75/4.75 + (10.0/3)/(14.0/3) + 2.5/4.5) / 4},
	} {
		got := ai.ChrF(tc.hyp, tc.ref)
		if math.Abs(got-tc.want) > 0.5 {
			t.Errorf("%s: chrF = %.2f, want %.2f", tc.name, got, tc.want)
		}
	}
}

func TestCheckLabVariants(t *testing.T) {
	t.Parallel()
	tr := map[string]ai.StepConfig{ai.StepTranslate: {Model: "a/x"}}
	for _, tc := range []struct {
		name string
		vs   []ai.LabVariant
		ok   bool
	}{
		{"one", []ai.LabVariant{{Name: "A", Steps: tr}}, true},
		{"none", nil, false},
		{"five", []ai.LabVariant{{Name: "A", Steps: tr}, {Name: "B", Steps: tr}, {Name: "C", Steps: tr}, {Name: "D", Steps: tr}, {Name: "E", Steps: tr}}, false},
		{"same name", []ai.LabVariant{{Name: "A", Steps: tr}, {Name: "A", Steps: tr}}, false},
		{"no translate model", []ai.LabVariant{{Name: "A", Steps: map[string]ai.StepConfig{ai.StepReview: {Model: "a/x"}}}}, false},
		{"bad reasoning", []ai.LabVariant{{Name: "A", Steps: map[string]ai.StepConfig{ai.StepTranslate: {Model: "a/x", Reasoning: "max"}}}}, false},
		{"unknown step", []ai.LabVariant{{Name: "A", Steps: map[string]ai.StepConfig{ai.StepTranslate: {Model: "a/x"}, "polish": {Model: "a/x"}}}}, false},
	} {
		if err := ai.CheckLabVariants(tc.vs); (err == nil) != tc.ok {
			t.Errorf("%s: err = %v", tc.name, err)
		}
	}
}

// A lab run: two variants on a sample, each its own job of kind
// subtitle_lab, compared with a human subtitle. No draft, no translation
// cache, no stored bible.
func TestLabRun(t *testing.T) {
	t.Parallel()
	e := jobEnv(t)
	ctx := context.Background()
	e.f.Reply = (&aitest.Translator{Cost: 0.001}).Reply
	drafts := 0
	e.svc.OnJobReady = func(context.Context, ai.Job) (string, string, error) { drafts++; return "d", "", nil }
	in := film()
	in.Texts, in.Durations = in.Texts[:40], in.Durations[:40]
	human := make([]string, 40)
	for i := range human {
		human[i] = fmt.Sprintf("FR Line %d.", i) // what the fake translator answers
	}
	human[3], human[5] = "", "Tout autre chose." // no human line; a different one
	strong := ai.StepConfig{Model: "anthropic/claude-haiku-5.5"}
	vs := []ai.LabVariant{
		{Name: "A", Steps: map[string]ai.StepConfig{ai.StepPrepare: strong, ai.StepTranslate: {Model: "google/gemini-3.1-flash-lite", Reasoning: "none"}, ai.StepReview: strong}},
		{Name: "B", Steps: map[string]ai.StepConfig{ai.StepTranslate: {Model: "anthropic/claude-haiku-5.5", Reasoning: "low"}}},
	}
	run, err := e.svc.CreateLabRun(ctx, ai.NewLabRun{Title: "Matrix (1999)", Mode: ai.ModeNow, NewBible: true, Input: in,
		From: 1, To: 40, Total: 350, Human: human, Variants: vs})
	if err != nil || len(run.Variants) != 2 || run.Variants[0].JobID == 0 || run.Variants[0].Estimate.Steps == nil {
		t.Fatalf("run = %+v, %v", run, err)
	}
	tick(t, e, 2)
	d, err := e.svc.LabRunDetail(ctx, run.ID)
	if err != nil || len(d.Results) != 2 || len(d.Source) != 40 || len(d.Human) != 40 {
		t.Fatalf("detail = %+v, %v", d, err)
	}
	a, b := d.Results[0], d.Results[1]
	if a.Job.Kind != ai.JobKindLab || a.Job.State != ai.JobReady || a.Job.DraftID != "" || drafts != 0 {
		t.Errorf("job A = %s %s draft %q, drafts made %d", a.Job.Kind, a.Job.State, a.Job.DraftID, drafts)
	}
	if steps := fmt.Sprint(len(a.Steps), len(b.Steps)); steps != "3 1" || a.Steps[0].Step != ai.StepPrepare || a.Steps[0].Requests != 1 {
		t.Errorf("steps = %+v / %+v", a.Steps, b.Steps)
	}
	if b.Steps[0].Reasoning != "low" || b.Job.Steps[ai.StepReview].Model != "" {
		t.Errorf("variant B didn't keep its own steps: %+v", b.Job.Steps)
	}
	// 39 human lines: 1 different, 2 more changed by the review and escalate.
	if a.ChrF < 80 || a.ChrF >= 100 || a.FlagsTranslate < 0 || a.FlagsEnd < 0 || a.Seconds < 0 {
		t.Errorf("A: chrF %.1f, flags %d → %d", a.ChrF, a.FlagsTranslate, a.FlagsEnd)
	}
	var n int
	if err := e.db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM ai_bibles) + (SELECT COUNT(*) FROM ai_subtitle_translations)`).Scan(&n); err != nil || n != 0 {
		t.Errorf("a lab run stored %d bibles or translations (%v)", n, err)
	}
	runs, err := e.svc.LabRuns(ctx, 10)
	if err != nil || len(runs) != 1 || strings.Join(runs[0].States, ",") != "ready,ready" || runs[0].Costs[0] <= 0 {
		t.Errorf("runs = %+v, %v", runs, err)
	}
	if _, err := e.svc.LabRunDetail(ctx, 99); err != ai.ErrLabRunNotFound {
		t.Errorf("missing run: %v", err)
	}
}
