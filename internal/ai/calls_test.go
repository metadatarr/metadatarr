package ai_test

import (
	"context"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/ai/aitest"
)

// #199: the calls panel counts a batch job's requests per step and per
// OpenRouter batch, from what the worker stored, and flags a slow provider.
func TestJobCalls(t *testing.T) {
	t.Parallel()
	e := jobEnv(t)
	ctx := context.Background()
	tr := &aitest.Translator{}
	e.f.Reply = tr.Reply
	j, err := e.svc.CreateJob(ctx, ai.NewJob{Mode: ai.ModeBatch, Input: film()})
	if err != nil {
		t.Fatal(err)
	}
	e.f.HoldBatches = true
	tick(t, e, 2) // the bible directly, the translation in a batch, polled once
	c, err := e.svc.CallsOfJob(ctx, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	held := len(e.f.Batches["batch-1"].Requests)
	if c.Requests != held+1 || c.InBatch != held || c.Done != 1 || c.Waiting+c.Sending+c.Failed != 0 || c.EndedAt != "" || c.StartedAt == "" {
		t.Fatalf("calls = %+v", c)
	}
	steps := map[string]ai.StepCalls{}
	for _, s := range c.Steps {
		steps[s.Step] = s
	}
	if p := steps[ai.StepPrepare]; p.How != "direct" || p.Done != 1 || p.EndedAt == "" || p.Model != "anthropic/claude-haiku-5.5" {
		t.Errorf("prepare = %+v", p)
	}
	if tl := steps[ai.StepTranslate]; tl.How != "batch" || tl.InBatch != held || tl.EndedAt != "" || tl.Model != "google/gemini-3.1-flash-lite" {
		t.Errorf("translate = %+v", tl)
	}
	if r := steps[ai.StepReview]; r.How != "" || r.Model != "anthropic/claude-haiku-5.5" {
		t.Errorf("review (not started) = %+v", r)
	}
	if len(c.Batches) != 1 {
		t.Fatalf("batches = %+v", c.Batches)
	}
	b := c.Batches[0]
	if b.Mine != held || b.Done != 0 || b.CheckedAt == "" || b.ExpiresAt != "2026-12-16T13:41:11Z" || b.Slow || b.ProgressAt != b.SubmittedAt {
		t.Errorf("batch = %+v", b)
	}
	sums, err := e.svc.CallSummaries(ctx, []int64{j.ID})
	if err != nil || sums[j.ID].InBatch != held || len(sums[j.ID].Open) != 1 || sums[j.ID].Open[0].Slow {
		t.Fatalf("summary = %+v %v", sums, err)
	}

	// 40 minutes at the provider with no answer: slow.
	old := time.Now().Add(-40 * time.Minute).UTC().Format(time.RFC3339)
	if _, err := e.db.ExecContext(ctx, `UPDATE ai_batches SET submitted_at = ?`, old); err != nil {
		t.Fatal(err)
	}
	if c, _ := e.svc.CallsOfJob(ctx, j.ID); !c.Batches[0].Slow {
		t.Errorf("batch not slow after 40 min: %+v", c.Batches[0])
	}
	if sums, _ := e.svc.CallSummaries(ctx, []int64{j.ID}); !sums[j.ID].Open[0].Slow || sums[j.ID].Open[0].Provider != "FakeProvider" {
		t.Errorf("summary not slow: %+v", sums[j.ID])
	}

	// The provider answers: everything comes back, the job ends.
	e.f.HoldBatches = false
	tick(t, e, 6)
	c, err = e.svc.CallsOfJob(ctx, j.ID)
	if err != nil || c.InBatch != 0 || c.Done != c.Requests || c.EndedAt == "" || c.LastAnswerAt == "" {
		t.Fatalf("calls at the end = %+v %v", c, err)
	}
	for _, b := range c.Batches {
		if b.State != ai.BatchCompleted || b.Done != b.Requests || b.Slow {
			t.Errorf("finished batch = %+v", b)
		}
	}
	if sums, _ := e.svc.CallSummaries(ctx, []int64{j.ID}); len(sums[j.ID].Open) != 0 || sums[j.ID].Done != c.Requests {
		t.Errorf("summary at the end = %+v", sums[j.ID])
	}
	if jobs, err := e.svc.JobsOfBatch(ctx, ""); err != nil || len(jobs) != 0 {
		t.Errorf("jobs of no batch = %v %v", jobs, err)
	}
}

// #199: a request sent directly is "sending" until its answer comes.
func TestJobCallsInFlight(t *testing.T) {
	t.Parallel()
	e := jobEnv(t)
	ctx := context.Background()
	tr := &aitest.Translator{}
	release := make(chan struct{})
	e.f.Reply = func(req ai.ChatRequest) aitest.Answer {
		<-release
		return tr.Reply(req)
	}
	j, err := e.svc.CreateJob(ctx, ai.NewJob{Mode: ai.ModeNow, Input: film()})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- e.svc.TickJobs(ctx) }()
	var c ai.JobCalls
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if c, err = e.svc.CallsOfJob(ctx, j.ID); err != nil || c.Sending > 0 {
			break
		}
	}
	if err != nil || c.Sending != 1 || len(c.InFlight) != 1 || c.InFlight[0].Step != ai.StepPrepare || c.InFlight[0].SentAt == "" {
		t.Fatalf("calls while sending = %+v %v", c, err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if c, _ := e.svc.CallsOfJob(ctx, j.ID); c.Sending != 0 || len(c.InFlight) != 0 {
		t.Errorf("calls after = %+v", c)
	}
}
