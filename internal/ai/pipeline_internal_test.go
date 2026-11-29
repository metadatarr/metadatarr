package ai

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

func TestParseLines(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want map[int]string
	}{
		{"1|Bonjour\n2|Ça va ?\\nOui.", map[int]string{1: "Bonjour", 2: `Ça va ?\nOui.`}},
		{"```\n 3 | Salut\nnot a line\n3|Again\n```", map[int]string{3: "Again"}},
		{"NONE", map[int]string{}},
	} {
		if got := parseLines(tc.in); fmt.Sprint(got) != fmt.Sprint(tc.want) {
			t.Errorf("parseLines(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
	if got := decodeLine(` Ça va ?\nOui. `); got != "Ça va ?\nOui." {
		t.Errorf("decodeLine = %q", got)
	}
	if got := encodeLine("Ça va ?\nOui."); got != `Ça va ?\nOui.` {
		t.Errorf("encodeLine = %q", got)
	}
	if got := units([]string{"Hello", "...", "♪", "[door slams]", "- Yes"}); fmt.Sprint(got) != "[0 3 4]" {
		t.Errorf("units = %v", got)
	}
}

func TestCheckCues(t *testing.T) {
	bible := `{"glossary": [{"source": "the caves", "target": "les grottes"}]}`
	for _, tc := range []struct {
		name, src, out string
		dur            int
		want           string
	}{
		{"fine", "Where were you?", "Où étais-tu ?", 2000, ""},
		{"missing", "Where were you?", "", 2000, IssueMissing},
		{"untranslated", "Where were you?", "Where were you?", 2000, IssueUntranslated},
		{"a name stays", "Jonas!", "Jonas!", 1000, ""},
		{"long line", "Hi", "Une ligne beaucoup trop longue pour un sous-titre lisible", 9000, IssueLongLine},
		{"three lines", "Hi", "Un\nDeux\nTrois", 3000, IssueLines},
		{"tags", "<i>Hi</i>", "<i>Salut", 2000, IssueTags},
		{"tags don't count", "<i>Hi</i>", "<i>Salut tout le monde, on y va maintenant</i>", 9000, ""},
		{"reading speed", "Go", "On n'a vraiment plus le temps", 1000, "reading speed 29 chars/s"},
		{"glossary", "Into the caves", "Dans la caverne", 3000, "glossary: the caves → les grottes"},
		{"glossary kept", "Into the caves", "Dans les grottes", 3000, ""},
	} {
		got := checkCues([]string{tc.src}, []string{tc.out}, []int{tc.dur}, bible)
		s := ""
		if len(got) > 0 {
			s = strings.Join(got[0].Issues, ", ")
		}
		if s != tc.want {
			t.Errorf("%s: issues %q, want %q", tc.name, s, tc.want)
		}
	}
	flags := []Flag{{N: 1, Issues: []string{"reading speed 30 chars/s"}}, {N: 2, Issues: []string{IssueMissing, "glossary: a → b"}}}
	if got := hardFlags(flags); fmt.Sprint(got) != "[{2 [missing]}]" {
		t.Errorf("hardFlags = %v", got)
	}
}

func TestPricingCost(t *testing.T) {
	p := Pricing{Prompt: "0.000001", Completion: "0.000005", InputCacheRead: "0.0000001", InputCacheWrite: "0.00000125"}
	u := Usage{PromptTokens: 10000, CachedTokens: 8000, CacheWriteTokens: 1000, CompletionTokens: 2000}
	// 1,000 fresh × 1e-6 + 8,000 × 1e-7 + 1,000 × 1.25e-6 + 2,000 × 5e-6
	if got, want := p.Cost(u), 0.001+0.0008+0.00125+0.01; math.Abs(got-want) > 1e-12 {
		t.Errorf("cost = %v, want %v", got, want)
	}
	// No cache prices listed: cached tokens at the input price.
	if got := (Pricing{Prompt: "0.000001"}).Cost(Usage{PromptTokens: 100, CachedTokens: 50}); math.Abs(got-0.0001) > 1e-12 {
		t.Errorf("cost without cache prices = %v", got)
	}
}

func TestFoldBatch(t *testing.T) {
	got := foldBatch([]Model{{ID: "a/x", Pricing: Pricing{Prompt: "2"}}, {ID: "a/x:batch", Pricing: Pricing{Prompt: "1"}}, {ID: "b/y"}})
	if len(got) != 2 || got[0].Batch == nil || got[0].Batch.Prompt != "1" || got[1].Batch != nil {
		t.Fatalf("foldBatch = %+v", got)
	}
}

func TestEstimate(t *testing.T) {
	texts := make([]string, 700)
	for i := range texts {
		texts[i] = fmt.Sprintf("Line number %d of the film.", i)
	}
	texts[5] = "..."
	in := JobInput{Work: SubtitleWork{Title: "Matrix", SourceLang: "en", TargetLang: "fr"}, Texts: texts}
	steps := map[string]StepConfig{StepPrepare: {Model: "a/strong"}, StepTranslate: {Model: "a/cheap", Reasoning: "none"},
		StepReview: {Model: "a/strong"}, StepEscalate: {Model: "a/strong"}}
	models := []Model{
		{ID: "a/strong", Pricing: Pricing{Prompt: "0.000002", Completion: "0.00001", InputCacheRead: "0.0000002"},
			Batch: &Pricing{Prompt: "0.000001", Completion: "0.000005", InputCacheRead: "0.0000001"}},
		{ID: "a/cheap", Pricing: Pricing{Prompt: "0.0000001", Completion: "0.0000005"}},
	}
	e := estimate(in, steps, "", models)
	if e.Cues != 700 || e.Sent != 699 || e.Wordless != 1 || len(e.Steps) != 4 {
		t.Fatalf("estimate = %+v", e)
	}
	byStep := map[string]StepEstimate{}
	for _, s := range e.Steps {
		byStep[s.Step] = s
	}
	tr, rv := byStep[StepTranslate], byStep[StepReview]
	if tr.Requests != 3 || rv.Requests != 2 || tr.CachedTokens == 0 || tr.HasBatch || !rv.HasBatch ||
		rv.BatchCost >= rv.Cost || tr.BatchCost != tr.Cost || e.BatchCost >= e.Cost || e.Cost <= 0 {
		t.Errorf("steps = %+v", e.Steps)
	}
	// A reused bible: no prepare request.
	if e := estimate(in, steps, `{"tone":"dry"}`, models); !e.Steps[0].Reused || e.Steps[0].Requests != 0 {
		t.Errorf("reused bible = %+v", e.Steps[0])
	}
	// An unknown model: unknown cost.
	if e := estimate(in, map[string]StepConfig{StepTranslate: {Model: "x/unknown"}}, "", models); e.Cost != -1 {
		t.Errorf("unknown model cost = %v", e.Cost)
	}
}
