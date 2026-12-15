package ai

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"
)

func TestParseLines(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in   string
		want map[int]string
	}{
		{"1|Bonjour\n2|Ça va ?\\nOui.", map[int]string{1: "Bonjour", 2: `Ça va ?\nOui.`}},
		{"```\n 3 | Salut\nnot a line\n3|Again\n```", map[int]string{3: "Again"}},
		{"NONE", map[int]string{}},
		{`{"cues": [{"n": 1, "text": "Ça va ?\nOui."}, {"n": 2, "text": "Salut"}]}`, map[int]string{1: `Ça va ?\nOui.`, 2: "Salut"}},
		{`{"cues": [{"n": 4, "text": "Bon", "reason": "ton"}, {"n": 5, "text": "Oui", "reason": ""}]}`, map[int]string{4: "Bon|ton", 5: "Oui|"}},
		{`{"cues": []}`, map[int]string{}},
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
	t.Parallel()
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
		{"a full name stays", "Jay Poots.", "Jay Poots.", 1000, ""},
		{"every word capitalised reads as a name", "Where Were You?", "Where Were You?", 2000, ""},
		{"long line", "Hi", "Une ligne beaucoup trop longue pour un sous-titre lisible", 9000, IssueLongLine},
		{"three lines", "Hi", "Un\nDeux\nTrois", 3000, IssueLines},
		{"tags", "<i>Hi</i>", "<i>Salut", 2000, IssueTags},
		{"tags don't count", "<i>Hi</i>", "<i>Salut tout le monde, on y va maintenant</i>", 9000, ""},
		{"reading speed", "Go", "On n'a vraiment plus le temps", 1000, "reading speed 29 chars/s (source 2)"},
		{"fast source, as fast", "We don't have any time left at all", "On n'a vraiment plus le temps", 1000, ""},
		{"fast source, much faster", "No time left", "On n'a vraiment plus du tout le temps", 1000, "reading speed 37 chars/s (source 12)"},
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
	t.Parallel()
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
	// Claude Haiku 5.5's listing (#52): 5× from 100,000 prompt tokens, cache included.
	var haiku Pricing
	_ = json.Unmarshal([]byte(`{"prompt": "0.0000001", "completion": "0.0000005", "web_search": "0.01",
		"overrides": [{"min_prompt_tokens": 100000, "prompt": "0.0000005", "completion": "0.0000025"}]}`), &haiku)
	for _, tc := range []struct {
		prompt int
		want   float64
	}{
		{99999, 99999*1e-7 + 1000*5e-7},
		{100000, 100000*5e-7 + 1000*25e-7},
	} {
		if got := haiku.Cost(Usage{PromptTokens: tc.prompt, CompletionTokens: 1000}); math.Abs(got-tc.want) > 1e-12 {
			t.Errorf("cost of %d prompt tokens = %v, want %v", tc.prompt, got, tc.want)
		}
	}
	if at := haiku.At(200000); at.WebSearch != "0.01" || at.Overrides != nil {
		t.Errorf("At = %+v", at)
	}
}

// A request stopped by max_tokens is a cut-off, whatever the provider calls it (#52).
func TestValidateCutOff(t *testing.T) {
	t.Parallel()
	r := JobRequest{Step: StepReview}
	for _, reason := range []string{"length", "max_tokens"} {
		if msg := validate(r, ChatResult{FinishReason: reason}, nil); !strings.HasPrefix(msg, errCutOff) {
			t.Errorf("%s: %q", reason, msg)
		}
	}
	if msg := validate(r, ChatResult{FinishReason: "stop"}, nil); msg != "empty answer" {
		t.Errorf("stop: %q", msg)
	}
}

func TestFoldBatch(t *testing.T) {
	t.Parallel()
	got := foldBatch([]Model{{ID: "a/x", Pricing: Pricing{Prompt: "2"}}, {ID: "a/x:batch", Pricing: Pricing{Prompt: "1"}}, {ID: "b/y"}})
	if len(got) != 2 || got[0].Batch == nil || got[0].Batch.Prompt != "1" || got[1].Batch != nil {
		t.Fatalf("foldBatch = %+v", got)
	}
}

func TestEstimate(t *testing.T) {
	t.Parallel()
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
	e := estimate(in, steps, "", models, nil)
	if e.Cues != 700 || e.Sent != 699 || e.Wordless != 1 || len(e.Steps) != 4 {
		t.Fatalf("estimate = %+v", e)
	}
	byStep := map[string]StepEstimate{}
	for _, s := range e.Steps {
		byStep[s.Step] = s
	}
	tr, rv := byStep[StepTranslate], byStep[StepReview]
	if tr.Requests != 7 || rv.Requests != 1 || tr.CachedTokens == 0 || tr.HasBatch || !rv.HasBatch ||
		rv.BatchCost >= rv.Cost || tr.BatchCost != tr.Cost || e.BatchCost >= e.Cost || e.Cost <= 0 {
		t.Errorf("steps = %+v", e.Steps)
	}
	// A full review (#90): every cue, in chunks of 600, costs more.
	all := maps.Clone(steps)
	all[StepReview] = StepConfig{Model: "a/strong", Scope: ReviewAll}
	if full := estimate(in, all, "", models, nil); full.Steps[2].Requests != 2 || full.Steps[2].Cost <= rv.Cost*2 {
		t.Errorf("full review = %+v, flagged %+v", full.Steps[2], rv)
	}
	// A reused bible: no prepare request.
	if e := estimate(in, steps, `{"tone":"dry"}`, models, nil); !e.Steps[0].Reused || e.Steps[0].Requests != 0 {
		t.Errorf("reused bible = %+v", e.Steps[0])
	}
	// An unknown model: unknown cost.
	if e := estimate(in, map[string]StepConfig{StepTranslate: {Model: "x/unknown"}}, "", models, nil); e.Cost != -1 {
		t.Errorf("unknown model cost = %v", e.Cost)
	}
}

func TestEstimateCalibrated(t *testing.T) {
	t.Parallel()
	texts := make([]string, 400)
	for i := range texts {
		texts[i] = fmt.Sprintf("Line number %d of the film.", i)
	}
	in := JobInput{Work: SubtitleWork{SourceLang: "en", TargetLang: "fr"}, Texts: texts}
	steps := map[string]StepConfig{StepTranslate: {Model: "a/cheap"}, StepReview: {Model: "a/strong"}}
	raw := estimate(in, steps, "", nil, nil).Steps
	got := estimate(in, steps, "", nil, map[string]calibration{"review/a/strong": {In: 2, Out: 3, Jobs: 4}}).Steps
	if got[0] != raw[0] {
		t.Errorf("translate changed without calibration: %+v", got[0])
	}
	if r := got[1]; r.InputTokens != raw[1].InputTokens*2 || r.OutputTokens != raw[1].OutputTokens*3 || r.Calibrated != 4 {
		t.Errorf("calibrated review = %+v, raw %+v", r, raw[1])
	}
}

func TestShifted(t *testing.T) {
	t.Parallel()
	src := make([]string, 120)
	for i := range src {
		src[i] = strings.Repeat("x", 5+(i*i*7919+i*104729)%40) // lengths from 5 to 44, no pattern between neighbours
	}
	aligned := make([]string, len(src))
	for i, s := range src {
		aligned[i] = s + "yy" // a translation runs a bit longer
	}
	nums := span(1, len(src))
	if lo, hi := shifted(src, aligned, nums); lo != 0 || hi != 0 {
		t.Errorf("aligned: shifted %d–%d", lo, hi)
	}
	moved := slices.Clone(aligned)
	copy(moved[60:], aligned[59:119]) // from cue 61 on, each holds the previous cue's translation
	if lo, hi := shifted(src, moved, nums); lo != 61 || hi != 120 {
		t.Errorf("moved from cue 61: shifted %d–%d", lo, hi)
	}
	one := make([]string, len(src)) // every cue of one length: can't tell
	for i := range one {
		one[i] = "Line."
	}
	if lo, _ := shifted(one, slices.Clone(moved), nums); lo != 0 {
		t.Errorf("one length: shifted from %d", lo)
	}
}

func TestAllCaps(t *testing.T) {
	t.Parallel()
	if !allCaps([]string{"WHERE WERE YOU?", "<i>I WAITED.</i>", "..."}, []int{0, 1}) {
		t.Error("caps captions not seen")
	}
	if allCaps([]string{"Where were you, FBI?", "I waited."}, []int{0, 1}) {
		t.Error("normal text taken for caps")
	}
	w := SubtitleWork{SourceLang: "en", TargetLang: "fr"}
	if !strings.Contains(subtitlePrefix(w, []string{"WHERE WERE YOU?"}, []int{0}), "sentence case") {
		t.Error("the prefix doesn't ask for sentence case")
	}
}

func TestValidateShifted(t *testing.T) {
	t.Parallel()
	src := make([]string, 60)
	var ok, moved strings.Builder
	for i := range src {
		src[i] = strings.Repeat("x", 5+(i*i*7919+i*104729)%40)
		fmt.Fprintf(&ok, "%d|%s\n", i+1, src[i])
		prev := src[max(i-1, 0)] // each line holds the previous cue's text
		fmt.Fprintf(&moved, "%d|%s\n", i+1, prev)
	}
	r := JobRequest{Step: StepTranslate, Attempt: 1, Nums: span(1, 60)}
	if msg := validate(r, ChatResult{Text: ok.String()}, src); msg != "" {
		t.Errorf("aligned answer refused: %s", msg)
	}
	if msg := validate(r, ChatResult{Text: moved.String()}, src); !strings.Contains(msg, "cues 1–60 don't line up") {
		t.Errorf("shifted answer: %q", msg)
	}
	r.Attempt = maxAttempts // the last try is kept: the review realigns it
	if msg := validate(r, ChatResult{Text: moved.String()}, src); msg != "" {
		t.Errorf("last try refused: %s", msg)
	}
}

func TestSentenceCase(t *testing.T) {
	t.Parallel()
	got := sentenceCase([]string{
		"AND THE ROOSEVELT ROOM\nWAS NAMED FOR THEODORE",
		"ROOSEVELT. I'M SURE OF IT.",
		"<i>WHERE IS LEO McGARRY?</i>",
		"- JOSH!\n- WHAT?",
		"...",
		"WE'RE LATE.",
		"THE WHITE HOUSE IS IN THE HOUSE.",
	}, "en", []string{"Leo McGarry", "Josh Lyman"}, []string{"White House", "press secretary"})
	want := []string{
		"And the roosevelt room\nwas named for theodore", // not a known name: the review can fix it
		"roosevelt. I'm sure of it.",                     // continues the previous cue
		"<i>Where is Leo McGarry?</i>",
		"- Josh!\n- What?",
		"...",
		"We're late.",
		"The White House is in the house.",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("sentenceCase =\n%q\nwant\n%q", got, want)
	}
}

func TestTranslateRequest(t *testing.T) {
	t.Parallel()
	src := []string{"One.", "Two\nlines.", "Three."}
	msg := translateMessage(SubtitleWork{TargetLang: "fr"}, "", src, 2, 3)
	if !strings.Contains(msg, "2|Two\\nlines.\n3|Three.\n") || strings.Contains(msg, "1|One.") {
		t.Errorf("message = %q", msg)
	}
	req := chatRequest("prefix", JobRequest{Step: StepTranslate, Model: "a/x", Nums: []int{2, 3}, User: msg}, false)
	if fmt.Sprint(req.Stop) != "[\n4|]" {
		t.Errorf("stop = %q", req.Stop)
	}
	if req := chatRequest("prefix", JobRequest{Step: StepReview, Model: "a/x", Nums: []int{2, 3}}, false); req.Stop != nil {
		t.Errorf("review stop = %q", req.Stop)
	}
}

func TestOneHourCache(t *testing.T) {
	t.Parallel()
	b, _ := json.Marshal(Message{Role: "system", Content: "x", Cache: true})
	if !strings.Contains(string(b), `"cache_control":{"type":"ephemeral","ttl":"1h"}`) {
		t.Errorf("message = %s", b)
	}
	p := Pricing{Prompt: "0.000001", InputCacheWrite: "0.00000125", InputCacheWrite1h: "0.000002"}
	if got := p.Cost(Usage{PromptTokens: 1000, CacheWriteTokens: 1000}); math.Abs(got-0.002) > 1e-12 {
		t.Errorf("a cache write is priced at %v, want the 1-hour price", got)
	}
}

func TestEstimateReasoning(t *testing.T) {
	t.Parallel()
	texts := make([]string, 700)
	for i := range texts {
		texts[i] = fmt.Sprintf("Line number %d of the film.", i)
	}
	in := JobInput{Work: SubtitleWork{SourceLang: "en", TargetLang: "fr"}, Texts: texts}
	with := func(effort string) StepEstimate {
		e := estimate(in, map[string]StepConfig{StepTranslate: {Model: "a/cheap", Reasoning: "none"},
			StepReview: {Model: "a/strong", Reasoning: effort, Scope: ReviewFlagged}}, "", nil, nil)
		return e.Steps[1]
	}
	none, low, high := with("none"), with("low"), with("high")
	if none.ReasoningTokens != 0 || low.ReasoningTokens == 0 || high.ReasoningTokens <= low.ReasoningTokens {
		t.Fatalf("reasoning none %d, low %d, high %d", none.ReasoningTokens, low.ReasoningTokens, high.ReasoningTokens)
	}
	// Reasoning is billed as output: it is in the output tokens.
	if low.OutputTokens != none.OutputTokens+low.ReasoningTokens {
		t.Errorf("low output %d = %d + %d?", low.OutputTokens, none.OutputTokens, low.ReasoningTokens)
	}
	// About 150 cues flagged of 700: a review at low thinks well past its answer
	// (a real one spent 24k-32k on 184 cues).
	if low.ReasoningTokens < 10000 || low.ReasoningTokens > 32000 {
		t.Errorf("review reasoning at low = %d", low.ReasoningTokens)
	}
	if r := reasoningTokens(StepReview, "high", 600); r != 32000 {
		t.Errorf("a request's reasoning stops at its room: %d", r)
	}
}

func TestRetrySpec(t *testing.T) {
	t.Parallel()
	base := spec{maxTokens: 32000}
	cut := JobRequest{Step: StepReview, Reasoning: "low", Error: errCutOffEmpty + " (reasoning used the token budget?)"}
	cases := []struct {
		name      string
		step      string
		c         StepConfig
		r         JobRequest
		reasoning string
		max       int
	}{
		{"cut off before any text thinks less", StepReview, StepConfig{Reasoning: "low"}, cut, "none", 48000},
		{"from high", StepReview, StepConfig{Reasoning: "high"}, JobRequest{Reasoning: "high", Error: cut.Error}, "medium", 48000},
		{"the model's default", StepReview, StepConfig{}, JobRequest{Error: cut.Error}, "low", 48000},
		{"cut off mid-answer: more room only", StepReview, StepConfig{Reasoning: "low"},
			JobRequest{Reasoning: "low", Error: errCutOff + " (12 of 100 cues missing)"}, "", 48000},
		{"translate without reasoning gets to think", StepTranslate, StepConfig{Reasoning: "none"},
			JobRequest{Reasoning: "none", Error: "3 of 100 cues missing"}, "low", 48000},
		{"a translate retry that thought until the limit: none (#201)", StepTranslate, StepConfig{Reasoning: "none"},
			JobRequest{Reasoning: "low", Attempt: 2, Error: cut.Error}, "none", 48000},
		{"a bad format: same request", StepReview, StepConfig{Reasoning: "low"},
			JobRequest{Reasoning: "low", Error: "line 3 has no number"}, "", 32000},
	}
	for _, tc := range cases {
		got, _ := retrySpec(tc.step, tc.c, tc.r, base)
		if got.reasoning != tc.reasoning || got.maxTokens != tc.max {
			t.Errorf("%s: reasoning %q, max %d; want %q, %d", tc.name, got.reasoning, got.maxTokens, tc.reasoning, tc.max)
		}
	}
}

func TestLastTry(t *testing.T) {
	t.Parallel()
	cut := errCutOffEmpty + " (reasoning used the token budget?)"
	cases := []struct {
		name string
		r    JobRequest
		last bool
	}{
		{"first try", JobRequest{Attempt: 1, Reasoning: "none", Error: "3 of 100 cues missing"}, false},
		{"second try, bad answer", JobRequest{Attempt: 2, Reasoning: "low", Error: "3 of 100 cues missing"}, true},
		{"second try thought until the limit: one more (#201)", JobRequest{Attempt: 2, Reasoning: "low", Error: cut}, false},
		{"the model's default thought until the limit", JobRequest{Attempt: 2, Error: cut}, false},
		{"second try without reasoning cut off", JobRequest{Attempt: 2, Reasoning: "none", Error: cut}, true},
		{"third try", JobRequest{Attempt: 3, Reasoning: "none", Error: cut}, true},
		{"third try that reasoned", JobRequest{Attempt: 3, Reasoning: "low", Error: cut}, true},
	}
	for _, tc := range cases {
		if got := lastTry(tc.r); got != tc.last {
			t.Errorf("%s: lastTry = %v", tc.name, got)
		}
	}
}

// #181: the doubtful review reads what needs judgement, not cosmetic flags.
func TestReviewNumsDoubtful(t *testing.T) {
	t.Parallel()
	flags := []Flag{
		{N: 2, Issues: []string{IssueLongLine}},
		{N: 3, Issues: []string{"reading speed 19 chars/s (source 12)"}},
		{N: 4, Issues: []string{"reading speed 24 chars/s (source 15)"}},
		{N: 5, Issues: []string{"glossary: Neo → Néo"}},
		{N: 6, Issues: []string{IssueMissing}},
		{N: 7, Issues: []string{IssueUntranslated, IssueLongLine}},
	}
	if got := reviewNums(40, flags, ReviewDoubtful); !slices.Equal(got, []int{4, 5, 6, 7}) {
		t.Errorf("doubtful = %v", got)
	}
	if got := reviewNums(40, flags, ReviewFlagged); !slices.Equal(got, []int{2, 3, 4, 5, 6, 7, 10, 30}) {
		t.Errorf("flagged = %v", got)
	}
	// The estimate expects fewer cues, so a cheaper review.
	texts := make([]string, 1000)
	for i := range texts {
		texts[i] = fmt.Sprintf("Line number %d of the episode.", i)
	}
	in := JobInput{Work: SubtitleWork{SourceLang: "en", TargetLang: "fr"}, Texts: texts}
	review := func(scope string) StepEstimate {
		return estimate(in, map[string]StepConfig{StepReview: {Model: "a/strong", Reasoning: "low", Scope: scope}}, "", nil, nil).Steps[0]
	}
	d, f := review(ReviewDoubtful), review(ReviewFlagged)
	if d.OutputTokens*3 > f.OutputTokens || d.ReasoningTokens != 50*120 {
		t.Errorf("doubtful %d out (%d reasoning), flagged %d", d.OutputTokens, d.ReasoningTokens, f.OutputTokens)
	}
}
