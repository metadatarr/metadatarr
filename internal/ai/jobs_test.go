package ai_test

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/ai/aitest"
)

// jobEnv is a service with a model per step: prepare and review on an
// Anthropic model (cache_control) with a batch price, translate on a cheap one.
func jobEnv(t *testing.T) *env {
	t.Helper()
	e := newService(t)
	text := ai.Architecture{InputModalities: []string{"text"}, OutputModalities: []string{"text"}}
	e.f.Models = append(e.f.Models,
		ai.Model{ID: "anthropic/claude-haiku-5.5", Name: "Haiku", Architecture: text,
			Pricing: ai.Pricing{Prompt: "0.0000001", Completion: "0.0000005", InputCacheRead: "0.00000001"}},
		ai.Model{ID: "anthropic/claude-haiku-5.5:batch", Name: "Haiku (batch)", Architecture: text,
			Pricing: ai.Pricing{Prompt: "0.00000005", Completion: "0.00000025", InputCacheRead: "0.000000005"}})
	e.cfg.Models[ai.CaseSubtitle] = "google/gemini-3.1-flash-lite"
	e.cfg.Models[ai.CaseSubtitlePrepare] = "anthropic/claude-haiku-5.5"
	e.cfg.Models[ai.CaseSubtitleReview] = "anthropic/claude-haiku-5.5"
	e.cfg.Models[ai.CaseSubtitleEscalate] = "anthropic/claude-haiku-5.5"
	e.cfg.Reasoning = map[string]string{ai.StepTranslate: "none", ai.StepReview: "medium"}
	return e
}

// film is 350 cues: one wordless, one naming the Matrix, one too long once
// translated.
func film() ai.JobInput {
	texts := make([]string, 350)
	dur := make([]int, 350)
	for i := range texts {
		texts[i], dur[i] = fmt.Sprintf("Line %d.", i), 3000
	}
	texts[3] = "..."
	texts[10] = "Welcome to the Matrix."
	texts[20] = "This line is long enough to break the forty-two limit."
	return ai.JobInput{Work: work(), Texts: texts, Durations: dur, BibleKey: "item:101"}
}

func tick(t *testing.T, e *env, n int) {
	t.Helper()
	for range n {
		if err := e.svc.TickJobs(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestJobNow(t *testing.T) {
	t.Parallel()
	e := jobEnv(t)
	ctx := context.Background()
	tr := &aitest.Translator{Drop: []int{7}, Cost: 0.001}
	e.f.Reply = tr.Reply
	var ready ai.Job
	e.svc.OnJobReady = func(_ context.Context, j ai.Job) (string, string, error) { ready = j; return "d1", "", nil }

	est, err := e.svc.EstimateJob(ctx, film())
	if err != nil || est.Sent != 349 || len(est.Steps) != 4 || est.Cached {
		t.Fatalf("estimate = %+v, %v", est, err)
	}
	j, err := e.svc.CreateJob(ctx, ai.NewJob{Title: "Matrix (1999)", Mode: ai.ModeNow, Input: film(), Payload: map[string]int{"x": 1}, Batch: "plan-1"})
	if err != nil || j.Step != ai.StepPrepare || j.State != ai.JobRunning {
		t.Fatalf("create = %s %s, %v", j.Step, j.State, err)
	}
	tick(t, e, 1)
	j, reqs, _, prefix, err := e.svc.JobDetail(ctx, j.ID)
	if err != nil || j.State != ai.JobReady || j.DraftID != "d1" || ready.ID != j.ID || string(ready.Payload) != `{"x":1}` || j.Batch != "plan-1" {
		t.Fatalf("job = %s %q %v (log %v)", j.State, j.Error, err, j.Log)
	}
	// Prepare 1, translate 4 (+1 retry of the chunk that left out cue 7),
	// review 1, escalate 1 (the long line).
	steps := map[string]int{}
	for _, r := range reqs {
		steps[r.Step]++
	}
	if fmt.Sprint(steps) != "map[escalate:1 prepare:1 review:1 translate:5]" {
		t.Errorf("requests per step = %v", steps)
	}
	// Reasoning gets room on top of the answer (#52): review (medium) and
	// prepare (the model's default) do, a first translate (none) doesn't.
	for _, r := range reqs {
		if (r.Step == ai.StepReview || r.Step == ai.StepPrepare) && r.MaxTokens != 32000 ||
			r.Step == ai.StepTranslate && r.Attempt == 1 && r.MaxTokens > 16000 {
			t.Errorf("%s try %d: max tokens %d", r.Step, r.Attempt, r.MaxTokens)
		}
	}
	us := []string{}
	for _, r := range reqs {
		if r.Step == ai.StepTranslate && r.Attempt == 2 && strings.Contains(r.User, "1 of 100 cues missing (7)") {
			us = append(us, "retry")
		}
	}
	if len(us) != 1 {
		t.Errorf("no retry naming the missing cue: %+v", reqs)
	}
	got := ready.Texts
	if got[0] != "FR Line 0." || got[3] != "..." || got[7] != "FR Line 7." || got[10] != "FR Welcome to the Matrice." || got[20] != "Court." {
		t.Errorf("texts = %q", []string{got[0], got[3], got[7], got[10], got[20]})
	}
	if len(j.Corrections) != 2 || j.Corrections[0].Why != "glossary" || j.Corrections[1].Step != ai.StepEscalate ||
		!strings.Contains(j.Bible, "Matrice") {
		t.Errorf("corrections = %+v, bible %s", j.Corrections, j.Bible)
	}
	// Every request: the same cached prefix (the whole script, no timing), its
	// own message, the step's reasoning; translate requests don't repeat the text.
	chats := e.f.Chats()
	for _, c := range chats {
		if len(c.Messages) == 1 { // escalate, and a review of the flagged cues (#90): its own whole prompt, no script
			if !strings.Contains(c.Messages[0].Content, "still break the subtitle rules") && !strings.Contains(c.Messages[0].Content, "Cues to review") ||
				strings.Contains(c.Messages[0].Content, "The whole source subtitle") {
				t.Errorf("escalate prompt: %.200s", c.Messages[0].Content)
			}
			continue
		}
		if c.Messages[0].Content != prefix || c.Messages[0].Cache != strings.HasPrefix(c.Model, "anthropic/") {
			t.Fatalf("request to %s: prefix differs or cache %v", c.Model, c.Messages[0].Cache)
		}
		if strings.Contains(c.Messages[1].Content, "Translate cues") && strings.Contains(c.Messages[1].Content, "Line 5.") {
			t.Errorf("translate message repeats the script")
		}
		want := map[string]string{"google/gemini-3.1-flash-lite": "none"}[c.Model]
		switch {
		case strings.Contains(c.Messages[1].Content, "Draft translation"):
			want = "medium"
		case strings.Contains(c.Messages[1].Content, "could not be used"):
			want = "low" // a translate retry thinks more
		}
		if (c.Reasoning == nil) != (want == "") || (c.Reasoning != nil && c.Reasoning.Effort != want) {
			t.Errorf("request to %s: reasoning %+v, want %q", c.Model, c.Reasoning, want)
		}
	}
	if !strings.Contains(prefix, "10|Welcome to the Matrix.\n") || strings.Contains(prefix, "|...") || strings.Contains(prefix, "-->") {
		t.Errorf("prefix: %.300s", prefix)
	}
	if math.Abs(j.Cost-float64(len(chats))*0.001) > 1e-9 {
		t.Errorf("cost = %v for %d requests", j.Cost, len(chats))
	}

	// The same translation again: reused, no request. Another episode of the
	// same show (same bible key): no prepare request.
	n := len(e.f.Chats())
	j2, err := e.svc.CreateJob(ctx, ai.NewJob{Mode: ai.ModeNow, Input: film()})
	tick(t, e, 1)
	if j2, _ = e.svc.GetJob(ctx, j2.ID); err != nil || j2.State != ai.JobReady || len(e.f.Chats()) != n {
		t.Errorf("cached job = %s %v, chats %d → %d", j2.State, err, n, len(e.f.Chats()))
	}
	in := film()
	in.Work.ReferenceID = 12
	j3, _ := e.svc.CreateJob(ctx, ai.NewJob{Mode: ai.ModeNow, Input: in})
	if j3.Step != ai.StepTranslate || !strings.Contains(j3.Log[len(j3.Log)-1].Msg, "names and tone known") {
		t.Errorf("bible not reused: %s %v", j3.Step, j3.Log)
	}
}

// Models that take a JSON schema get one per step, and their JSON answers
// are read as the text ones are (#45).
func TestJobStructured(t *testing.T) {
	t.Parallel()
	e := jobEnv(t)
	for i := range e.f.Models {
		e.f.Models[i].SupportedParameters = []string{"structured_outputs", "reasoning"}
	}
	ctx := context.Background()
	tr := &aitest.Translator{Drop: []int{7}}
	e.f.Reply = tr.Reply
	var ready ai.Job
	e.svc.OnJobReady = func(_ context.Context, j ai.Job) (string, string, error) { ready = j; return "d1", "", nil }
	j, _ := e.svc.CreateJob(ctx, ai.NewJob{Mode: ai.ModeNow, Input: film()})
	tick(t, e, 1)
	if j, _ = e.svc.GetJob(ctx, j.ID); j.State != ai.JobReady {
		t.Fatalf("job = %s %q (log %v)", j.State, j.Error, j.Log)
	}
	got := ready.Texts
	if got[0] != "FR Line 0." || got[7] != "FR Line 7." || got[10] != "FR Welcome to the Matrice." || got[20] != "Court." {
		t.Errorf("texts = %q", []string{got[0], got[7], got[10], got[20]})
	}
	if len(j.Corrections) != 2 || j.Corrections[0].Why != "glossary" || !strings.Contains(j.Bible, "Matrice") {
		t.Errorf("corrections = %+v, bible %s", j.Corrections, j.Bible)
	}
	names := map[string]bool{}
	for _, c := range e.f.Chats() {
		if c.ResponseFormat == nil || c.ResponseFormat.Type != "json_schema" || !c.ResponseFormat.JSONSchema.Strict || c.Stop != nil {
			t.Fatalf("request to %s: format %+v, stop %q", c.Model, c.ResponseFormat, c.Stop)
		}
		names[c.ResponseFormat.JSONSchema.Name] = true
	}
	if fmt.Sprint(names) != "map[escalate:true prepare:true review:true translate:true]" {
		t.Errorf("schemas = %v", names)
	}
}

func TestJobBatch(t *testing.T) {
	t.Parallel()
	e := jobEnv(t)
	ctx := context.Background()
	tr := &aitest.Translator{}
	e.f.Reply = tr.Reply
	e.f.BatchCost = 0.004
	j, err := e.svc.CreateJob(ctx, ai.NewJob{Mode: ai.ModeBatch, Input: film()})
	if err != nil {
		t.Fatal(err)
	}
	// The prepare request (the bible) is sent directly (#197); the translate
	// requests go in a batch, held at the provider.
	e.f.HoldBatches = true
	tick(t, e, 1)
	if len(e.f.Batches) != 1 || e.f.Batches["batch-1"].Model != "google/gemini-3.1-flash-lite" {
		t.Fatalf("batches = %+v", e.f.Batches)
	}
	if b := e.f.Batches["batch-1"]; len(b.Requests) != len(e.f.Chats())-1 {
		t.Fatalf("%d requests in the batch of %d, want all but the bible", len(b.Requests), len(e.f.Chats()))
	}
	// A restart: a new service on the same database picks the batch up.
	svc := ai.NewService(e.db, func(context.Context) (ai.Config, error) { return *e.cfg, nil })
	svc.NewClient = e.f.Client
	e.svc = svc
	e.f.HoldBatches = false
	tick(t, e, 6)
	j, reqs, batches, _, err := e.svc.JobDetail(ctx, j.ID)
	if err != nil || j.State != ai.JobReady {
		t.Fatalf("job = %s %q %v\n%v", j.State, j.Error, err, j.Log)
	}
	// translate, review, escalate: one batch each (one model per batch).
	if len(batches) != 3 || batches[0].Model != "google/gemini-3.1-flash-lite" || batches[0].Provider != "FakeProvider" {
		t.Fatalf("batches = %+v", batches)
	}
	// Each batch's real cost (0.004) is shared over its requests.
	perBatch := map[string]float64{}
	direct := 0.0
	for _, r := range reqs {
		if r.State != "done" || r.EstCost <= 0 || (r.BatchID == "") != (r.Step == ai.StepPrepare) {
			t.Errorf("request %+v", r)
		}
		if r.BatchID == "" {
			direct += r.Cost
			continue
		}
		perBatch[r.BatchID] += r.Cost
	}
	for id, c := range perBatch {
		if math.Abs(c-0.004) > 1e-9 {
			t.Errorf("batch %s: requests cost %v, want 0.004", id, c)
		}
	}
	if math.Abs(j.Cost-0.012-direct) > 1e-9 {
		t.Errorf("job cost = %v, want 0.012 + %v", j.Cost, direct)
	}
}

// #197: a bible request that an older server put in a batch, which the
// provider holds, is sent directly; the batch's late answer is ignored.
func TestJobBibleHeldInBatchIsSentDirectly(t *testing.T) {
	t.Parallel()
	e := jobEnv(t)
	ctx := context.Background()
	tr := &aitest.Translator{}
	e.f.Reply = tr.Reply
	j, err := e.svc.CreateJob(ctx, ai.NewJob{Mode: ai.ModeBatch, Input: film()})
	if err != nil {
		t.Fatal(err)
	}
	// As before #197: the prepare request was submitted in a batch that stays open.
	if _, err := e.db.ExecContext(ctx, `INSERT INTO ai_batches (id, model, state, provider, requests, submitted_at)
		VALUES ('old-batch', 'anthropic/claude-haiku-5.5', 'in_progress', 'Slow', 1, '2026-12-15T12:31:31Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.ExecContext(ctx, `INSERT INTO ai_job_requests (job_id, step, chunk, attempt, nums, model, reasoning,
		max_tokens, state, batch_id, user, created_at) VALUES (?, 'prepare', 0, 1, '[]', 'anthropic/claude-haiku-5.5', '', 16000,
		'submitted', 'old-batch', 'Now write the translation bible.', '2026-12-15T12:31:30Z')`, j.ID); err != nil {
		t.Fatal(err)
	}
	e.f.HoldBatches = true
	tick(t, e, 1) // the bible is answered directly, the old batch still open
	e.f.HoldBatches = false
	tick(t, e, 6)
	if j, _ = e.svc.GetJob(ctx, j.ID); j.State != ai.JobReady || !strings.Contains(j.Bible, "Matrice") {
		t.Fatalf("job = %s %q\n%v", j.State, j.Error, j.Log)
	}
}

func TestJobRefusedBatchAndRetry(t *testing.T) {
	t.Parallel()
	e := jobEnv(t)
	ctx := context.Background()
	tr := &aitest.Translator{}
	e.f.Reply = tr.Reply
	e.f.RefuseBatches = true
	j, _ := e.svc.CreateJob(ctx, ai.NewJob{Mode: ai.ModeBatch, Input: film()})
	tick(t, e, 1)
	if j, _ = e.svc.GetJob(ctx, j.ID); j.State != ai.JobFailed || !strings.Contains(j.Error, "balance is too low") {
		t.Fatalf("job = %s %q", j.State, j.Error)
	}
	e.f.RefuseBatches = false
	if j, err := e.svc.RetryJob(ctx, j.ID); err != nil || j.State != ai.JobRunning {
		t.Fatalf("retry = %s %v", j.State, err)
	}
	tick(t, e, 6)
	if j, _ = e.svc.GetJob(ctx, j.ID); j.State != ai.JobReady {
		t.Fatalf("after retry = %s %v", j.State, j.Log)
	}
}

// #201: a translate retry (at "low") that thinks until max_tokens and writes
// nothing gets a third try without reasoning, instead of failing the job.
func TestJobTranslateRetryCutOffThirdTry(t *testing.T) {
	t.Parallel()
	e := jobEnv(t)
	ctx := context.Background()
	tr := &aitest.Translator{Drop: []int{7}}
	e.f.Reply = func(req ai.ChatRequest) aitest.Answer {
		if req.Reasoning != nil && req.Reasoning.Effort == "low" && strings.Contains(req.Messages[len(req.Messages)-1].Content, "could not be used") {
			return aitest.Answer{FinishReason: "length", ReasoningTokens: 20000}
		}
		return tr.Reply(req)
	}
	j, _ := e.svc.CreateJob(ctx, ai.NewJob{Mode: ai.ModeNow, Input: film()})
	tick(t, e, 1)
	j, reqs, _, _, err := e.svc.JobDetail(ctx, j.ID)
	if err != nil || j.State != ai.JobReady {
		t.Fatalf("job = %s %q %v\n%v", j.State, j.Error, err, j.Log)
	}
	var tries []string
	for _, r := range reqs {
		if r.Step == ai.StepTranslate && r.Chunk == 0 {
			tries = append(tries, fmt.Sprintf("%d:%s:%s", r.Attempt, r.Reasoning, r.State))
		}
	}
	if fmt.Sprint(tries) != "[1:none:failed 2:low:failed 3:none:done]" {
		t.Errorf("tries of the first chunk = %v", tries)
	}
}

func TestJobFailsAfterTwoBadAnswers(t *testing.T) {
	t.Parallel()
	e := jobEnv(t)
	ctx := context.Background()
	e.f.Reply = func(req ai.ChatRequest) aitest.Answer { return aitest.Answer{Text: "I can't."} }
	j, _ := e.svc.CreateJob(ctx, ai.NewJob{Mode: ai.ModeNow, Input: film()})
	tick(t, e, 1)
	j, _ = e.svc.GetJob(ctx, j.ID)
	if j.State != ai.JobFailed || !strings.Contains(j.Error, "prepare, request 1: the bible is not a JSON object") {
		t.Fatalf("job = %s %q", j.State, j.Error)
	}
	if c, _ := e.svc.CancelJob(ctx, j.ID); c.State != ai.JobFailed {
		t.Errorf("cancel of a failed job changed it: %s", c.State)
	}
	j2, _ := e.svc.CreateJob(ctx, ai.NewJob{Mode: ai.ModeBatch, Input: film()})
	if c, _ := e.svc.CancelJob(ctx, j2.ID); c.State != ai.JobCancelled {
		t.Errorf("cancel = %s", c.State)
	}
	tick(t, e, 2)
	if len(e.f.Batches) != 0 {
		t.Errorf("a cancelled job was submitted: %+v", e.f.Batches)
	}
}

func TestJobBatchFailedSaysWhy(t *testing.T) {
	t.Parallel()
	e := jobEnv(t)
	ctx := context.Background()
	tr := &aitest.Translator{}
	e.f.Reply = tr.Reply // the bible is made directly (#197); the translate batch fails
	e.f.FailBatches = "Reasoning is mandatory for this endpoint and cannot be disabled."
	j, _ := e.svc.CreateJob(ctx, ai.NewJob{Mode: ai.ModeBatch, Input: film()})
	tick(t, e, 6)
	j, _ = e.svc.GetJob(ctx, j.ID)
	if j.State != ai.JobFailed || !strings.Contains(j.Error, "failed without an answer for it: Reasoning is mandatory") {
		t.Fatalf("job = %s %q", j.State, j.Error)
	}
}

// #90: "flagged" (also a job's "") reads the cues the checks flagged and 1 in
// 20; "all" reads every cue, as before; #181: "doubtful" (the setting's
// default) reads only the cues whose flag needs judgement, here the glossary
// one: the line too long is left to escalate, and nothing is sampled.
func TestJobReviewScope(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		scope string
		want  func(nums []int) bool
	}{
		{"", func(nums []int) bool {
			// 349 units: 1 in 20 sampled (10, 30, …, 330), with the flagged 10 (glossary) and 20 (too long).
			return len(nums) == 18 && slices.Contains(nums, 10) && slices.Contains(nums, 20) && slices.Contains(nums, 330) &&
				!slices.Contains(nums, 11)
		}},
		{ai.ReviewAll, func(nums []int) bool { return len(nums) == 349 }},
		{ai.ReviewDoubtful, func(nums []int) bool { return slices.Equal(nums, []int{10}) }},
	} {
		e := jobEnv(t)
		e.cfg.ReviewScope = tc.scope
		ctx := context.Background()
		tr := &aitest.Translator{Cost: 0.001}
		e.f.Reply = tr.Reply
		e.svc.OnJobReady = func(context.Context, ai.Job) (string, string, error) { return "d1", "", nil }
		j, err := e.svc.CreateJob(ctx, ai.NewJob{Title: "Matrix (1999)", Mode: ai.ModeNow, Input: film()})
		if err != nil {
			t.Fatal(err)
		}
		tick(t, e, 1)
		j, reqs, _, _, err := e.svc.JobDetail(ctx, j.ID)
		if err != nil || j.State != ai.JobReady {
			t.Fatalf("%q: job = %s %q %v", tc.scope, j.State, j.Error, err)
		}
		var nums []int
		for _, r := range reqs {
			if r.Step == ai.StepReview {
				nums = append(nums, r.Nums...)
				if tc.scope == "" && (!strings.Contains(r.User, "Cues to review") || !strings.Contains(r.User, "30|Line 30.|FR Line 30.|-")) {
					t.Errorf("review prompt:\n%.3000s", r.User[strings.Index(r.User, "Cues to review"):])
				}
				if tc.scope == ai.ReviewDoubtful && !strings.Contains(r.User, "no rewording or condensing for style") {
					t.Errorf("doubtful review prompt:\n%s", r.User)
				}
			}
		}
		if !tc.want(nums) {
			t.Errorf("%q: reviewed %d cues: %v", tc.scope, len(nums), nums)
		}
		if got := j.Steps[ai.StepReview].Scope; got != cmp.Or(tc.scope, ai.ReviewFlagged) {
			t.Errorf("%q: job's review scope = %q", tc.scope, got)
		}
		// The review still corrects the flagged glossary cue.
		if len(j.Corrections) == 0 || j.Corrections[0].Why != "glossary" {
			t.Errorf("%q: corrections = %+v", tc.scope, j.Corrections)
		}
	}
}

// #90: a step without a model of its own uses the Saver mix's, and the
// subtitle model once the Saver model leaves the endpoint's list.
func TestSaverMix(t *testing.T) {
	t.Parallel()
	e := newService(t)
	ctx := context.Background()
	e.cfg.Models[ai.CaseSubtitleReview] = "openai/gpt-4.1-mini" // set by hand: kept
	e.cfg.Saver = map[string]string{ai.CaseSubtitlePrepare: "vendor/strong", ai.CaseSubtitleTranslate: "google/gemini-3.1-flash-lite",
		ai.CaseSubtitleReview: "vendor/strong"}
	cfg, err := e.svc.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Model(ai.CaseSubtitlePrepare) != "vendor/strong" || cfg.Model(ai.CaseSubtitleReview) != "openai/gpt-4.1-mini" ||
		cfg.Model(ai.CaseSubtitleEscalate) != "google/gemini-3.1-flash-lite" || cfg.Model(ai.CaseSubtitle) != "google/gemini-3.1-flash-lite" {
		t.Errorf("models = %q %q %q", cfg.Model(ai.CaseSubtitlePrepare), cfg.Model(ai.CaseSubtitleReview), cfg.Model(ai.CaseSubtitleEscalate))
	}
	if _, _, err := e.svc.Models(ctx, false); err != nil { // the fake doesn't list vendor/strong
		t.Fatal(err)
	}
	if cfg, _ = e.svc.Config(ctx); cfg.Model(ai.CaseSubtitlePrepare) != "google/gemini-3.1-flash-lite" ||
		cfg.Replaced[ai.CaseSubtitlePrepare] != "vendor/strong" || e.cfg.Saver[ai.CaseSubtitlePrepare] != "vendor/strong" {
		t.Errorf("after the list: prepare %q, replaced %v", cfg.Model(ai.CaseSubtitlePrepare), cfg.Replaced)
	}
}

// Eight episodes of a season started together make the season's bible once:
// the first prepares, the others wait and reuse it (and the same for batches).
func TestJobBibleOncePerSeason(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{ai.ModeNow, ai.ModeBatch} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			e := jobEnv(t)
			ctx := context.Background()
			tr := &aitest.Translator{Cost: 0.001}
			e.f.Reply = tr.Reply
			e.svc.OnJobReady = func(context.Context, ai.Job) (string, string, error) { return "d", "", nil }
			var ids []int64
			for i := range 8 {
				in := film()
				in.BibleKey = "show:900:season:1"
				in.Work.ReferenceID = 20 + i
				in.Texts = slices.Clone(in.Texts)
				in.Texts[0] = fmt.Sprintf("Episode %d.", i) // not the cached translation of another
				j, err := e.svc.CreateJob(ctx, ai.NewJob{Mode: mode, Input: in})
				if err != nil || j.Step != ai.StepPrepare {
					t.Fatalf("job %d: step %q, %v", i, j.Step, err)
				}
				ids = append(ids, j.ID)
			}
			for range 30 {
				tick(t, e, 1)
			}
			prepares := 0
			for _, c := range e.f.Chats() {
				for _, m := range c.Messages {
					if strings.Contains(m.Content, "Read the whole script") {
						prepares++
						break
					}
				}
			}
			if prepares != 1 {
				t.Errorf("%d prepare requests for one season, want 1", prepares)
			}
			var first string
			for i, id := range ids {
				j, err := e.svc.GetJob(ctx, id)
				if err != nil || j.State != ai.JobReady || j.Bible == "" {
					t.Fatalf("job %d: %s %q %v", id, j.State, j.Bible, err)
				}
				if i == 0 {
					first = j.Bible
				} else if j.Bible != first {
					t.Errorf("job %d has another bible", id)
				}
			}
		})
	}
}
