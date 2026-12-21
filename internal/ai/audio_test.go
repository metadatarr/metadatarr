package ai_test

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/ai/aitest"
)

func words(start float64, text string) []ai.Word {
	var out []ai.Word
	at := start
	for _, w := range strings.Fields(text) {
		out = append(out, ai.Word{Word: w, Start: at, End: at + 0.3})
		at += 0.35
	}
	return out
}

func TestBuildLines(t *testing.T) {
	t.Parallel()
	var w []ai.Word
	w = append(w, words(1, "Hello Marcos, welcome back.")...)
	w = append(w, words(2.5, "Thank you.")...) // right after: its own line (sentence end)
	w = append(w, words(10, "This is a very long sentence that has to be wrapped over two lines.")...)
	segs := []ai.SpeechSegment{
		{Start: 0.9, End: 2.4, Text: "Hello Marcos, welcome back.", AvgLogprob: -0.2},
		{Start: 2.5, End: 3.6, Text: "Thank you.", NoSpeechProb: 0.8},
		{Start: 10, End: 14, Text: "long", AvgLogprob: -1.4},
	}
	cues := ai.BuildLines(w, segs)
	if len(cues) != 3 {
		t.Fatalf("lines = %+v", cues)
	}
	if cues[0].Text != "Hello Marcos, welcome back." || cues[0].Start != 1000 || len(cues[0].Flags) != 0 {
		t.Errorf("line 0 = %+v", cues[0])
	}
	if cues[1].Text != "Thank you." || len(cues[1].Flags) == 0 || cues[1].Flags[0] != ai.FlagNoise {
		t.Errorf("filler over noise not flagged: %+v", cues[1])
	}
	if !strings.Contains(cues[2].Text, "\n") || cues[2].Flags[0] != ai.FlagUnsure {
		t.Errorf("long line = %+v", cues[2])
	}
	for i, c := range cues {
		if c.End-c.Start < 1000 || (i+1 < len(cues) && c.End > cues[i+1].Start) {
			t.Errorf("line %d timing %d–%d", i, c.Start, c.End)
		}
	}
	if got := ai.TimingShare(cues); got != 33 {
		t.Errorf("timing share = %d, want 33", got)
	}
	if d := ai.Doubtful(cues); fmt.Sprint(d) != "[1 2]" {
		t.Errorf("doubtful = %v", d)
	}
}

func TestChunkSpeechKeepsTheOverlapOnce(t *testing.T) {
	t.Parallel()
	tr := ai.Transcription{Words: []ai.Word{{Word: "a", Start: 1}, {Word: "b", Start: 5}, {Word: "c", Start: 9}}}
	// A chunk that starts at 100 s and owns [100, 108): "c" (109 s) is the next chunk's.
	w, _ := ai.ChunkSpeech(tr, 100, 100, 108)
	if len(w) != 2 || w[1].Start != 105 {
		t.Errorf("words = %+v", w)
	}
	// Segments only: the words are spread over the segment.
	only := ai.Transcription{Segments: []ai.SpeechSegment{{Start: 0, End: 2, Text: "one two"}}}
	w, _ = ai.ChunkSpeech(only, 0, 0, 10)
	if len(w) != 2 || w[0].Word != "one" || w[1].End != 2 {
		t.Errorf("spread words = %+v", w)
	}
}

func audioEnv(t *testing.T) (*env, ai.JobInput, map[string]ai.StepConfig) {
	t.Helper()
	e := jobEnv(t)
	e.f.STTModels = []ai.Model{{ID: ai.DefaultListenModel, Name: "Whisper", Pricing: ai.Pricing{Prompt: "0.0000075", Completion: "0"}}}
	e.f.Transcribe = func(model, format, language string, audio []byte) ai.Transcription {
		var tr ai.Transcription
		tr.Usage.Cost = 0.0005
		switch audio[0] {
		case 0:
			tr.Words = append(words(0.5, "Hello Marcos, welcome."), words(5, "Thank you.")...)
			tr.Segments = []ai.SpeechSegment{{Start: 0.5, End: 2.5, Text: "Hello Marcos, welcome."}, {Start: 5, End: 6, Text: "Thank you.", NoSpeechProb: 0.9}}
		default: // starts at 296 s: its first 4 s are the previous chunk's
			tr.Words = append(words(1, "Marcos waves."), words(6, "Where is Marcos?")...)
		}
		return tr
	}
	e.svc.Audio = func(_ context.Context, _ ai.Job, fn func(ai.AudioChunk) error) error {
		if err := fn(ai.AudioChunk{Index: 0, Offset: 0, From: 0, To: 300, Format: "mp3", Data: []byte{0}}); err != nil {
			return err
		}
		return fn(ai.AudioChunk{Index: 1, Offset: 296, From: 300, To: 600, Format: "mp3", Data: []byte{1}})
	}
	w := work()
	w.SourceLang = "en"
	in := ai.JobInput{Work: w, BibleKey: "item:101", Audio: &ai.AudioInput{Stream: 3, Lang: "en", Seconds: 600,
		Outputs: []string{ai.OutputTarget, ai.OutputAudio}}}
	steps := map[string]ai.StepConfig{
		ai.StepListen:    {Model: ai.DefaultListenModel},
		ai.StepCorrect:   {Model: "openai/gpt-4.1-mini", Reasoning: "none", Scope: ai.ReviewDoubtful},
		ai.StepTranslate: {Model: "google/gemini-3.1-flash-lite", Reasoning: "none"},
	}
	return e, in, steps
}

func TestAudioEstimate(t *testing.T) {
	t.Parallel()
	e, in, steps := audioEnv(t)
	in.Audio.Seconds = 3600
	est, err := e.svc.EstimateAudio(context.Background(), in, steps)
	if err != nil {
		t.Fatal(err)
	}
	if len(est.Steps) != 3 || est.Steps[0].Step != ai.StepListen || math.Abs(est.Steps[0].Cost-0.027) > 1e-9 {
		t.Fatalf("steps = %+v", est.Steps)
	}
	if est.Steps[1].Step != ai.StepCorrect || est.Steps[2].Step != ai.StepTranslate || est.Cost <= est.Steps[0].Cost || !est.Translated {
		t.Errorf("estimate = %+v", est)
	}
	// The same language: nothing to translate.
	in.Work.TargetLang = "en"
	est, _ = e.svc.EstimateAudio(context.Background(), in, steps)
	if est.Translated || len(est.Steps) != 2 {
		t.Errorf("same language: %+v", est.Steps)
	}
}

func TestAudioJob(t *testing.T) {
	t.Parallel()
	e, in, steps := audioEnv(t)
	ctx := context.Background()
	tr := &aitest.Translator{Cost: 0.001}
	var corrects []string
	e.f.Reply = func(req ai.ChatRequest) aitest.Answer {
		user := req.Messages[len(req.Messages)-1].Content
		switch {
		case strings.Contains(user, "misheard names"):
			corrects = append(corrects, user)
			return aitest.Answer{Text: "```json\n{\"names\": {\"Marcos\": \"Marcus\"}}\n```", Cost: 0.0001}
		case strings.Contains(user, "Doubtful lines of the transcript"):
			corrects = append(corrects, user)
			return aitest.Answer{Text: `{"fix": [], "drop": [2]}`, Cost: 0.0001}
		}
		return tr.Reply(req)
	}
	var ready ai.Job
	e.svc.OnJobReady = func(_ context.Context, j ai.Job) (string, string, error) { ready = j; return "d1", "", nil }
	j, err := e.svc.CreateJob(ctx, ai.NewJob{Title: "Matrix (1999)", Mode: ai.ModeNow, Input: in, Steps: steps, Payload: map[string]string{"source": "audio"}})
	if err != nil || j.Step != ai.StepListen {
		t.Fatalf("create = %s, %v", j.Step, err)
	}
	for range 20 {
		tick(t, e, 1)
		if cur, _ := e.svc.GetJob(ctx, j.ID); cur.State != ai.JobRunning {
			break
		}
		// the listening runs in its own goroutine: let it finish
		waitStep(t, e, j.ID, ai.StepListen)
	}
	j, reqs, _, _, err := e.svc.JobDetail(ctx, j.ID)
	if err != nil || j.State != ai.JobReady || ready.ID != j.ID {
		t.Fatalf("job = %s %q %v\n%s", j.State, j.Error, err, strings.Join(logs(j), "\n"))
	}
	a := ready.Input.Audio
	if len(a.Heard) != 2 || len(a.Dropped) != 1 || a.Dropped[0].Text != "Thank you." {
		t.Fatalf("heard %+v dropped %+v", a.Heard, a.Dropped)
	}
	if a.Heard[0].Text != "Hello Marcus, welcome." || a.Heard[0].Heard != "Hello Marcos, welcome." || a.Heard[0].Changed {
		t.Errorf("line 0 = %+v", a.Heard[0])
	}
	// 296 + 6 s: the words of the first 4 s of the second chunk (its overlap) are the first chunk's, not heard twice.
	if a.Heard[1].Text != "Where is Marcus?" || a.Heard[1].Start != 302000 {
		t.Errorf("line 1 = %+v", a.Heard[1])
	}
	if got := ready.Texts; len(got) != 2 || got[0] != "FR Hello Marcus, welcome." || got[1] != "FR Where is Marcus?" {
		t.Errorf("texts = %q", got)
	}
	if len(ready.Corrections) != 2 || ready.Corrections[0].Step != ai.StepCorrect || !strings.Contains(ready.Corrections[0].Why, "Marcos → Marcus") {
		t.Errorf("corrections = %+v", ready.Corrections)
	}
	steps2 := map[string]int{}
	for _, r := range reqs {
		steps2[r.Step]++
	}
	if fmt.Sprint(steps2) != "map[correct:2 listen:2 translate:1]" {
		t.Errorf("requests per step = %v\n%s", steps2, strings.Join(logs(j), "\n"))
	}
	all := strings.Join(corrects, "\n")
	if len(corrects) != 2 || !strings.Contains(all, "Marcos (2)") || !strings.Contains(all, "2|Thank you.|Maybe noise, not speech") {
		t.Errorf("correct prompts = %q", corrects)
	}
	if got := e.f.Transcriptions; len(got) != 2 || got[0].Format != "mp3" || got[0].Language != "en" {
		t.Errorf("transcriptions = %+v", got)
	}
	if j.Cost < 0.001 {
		t.Errorf("cost %v does not include the listen requests", j.Cost)
	}
}

func logs(j ai.Job) []string {
	var out []string
	for _, l := range j.Log {
		out = append(out, l.Msg)
	}
	return out
}

// waitStep waits for the listening goroutine of a job to leave step.
func waitStep(t *testing.T, e *env, id int64, step string) {
	t.Helper()
	for range 400 {
		if j, _ := e.svc.GetJob(context.Background(), id); j.Step != step || j.State != ai.JobRunning {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("still listening")
}

func TestAudioJobSameLanguageSkipsTranslation(t *testing.T) {
	t.Parallel()
	e, in, steps := audioEnv(t)
	ctx := context.Background()
	in.Work.TargetLang = "en"
	in.Audio.Outputs = []string{ai.OutputTarget}
	e.f.Reply = func(req ai.ChatRequest) aitest.Answer {
		return aitest.Answer{Text: `{"names": {}, "fix": [], "drop": []}`}
	}
	e.svc.OnJobReady = func(context.Context, ai.Job) (string, string, error) { return "d1", "", nil }
	j, err := e.svc.CreateJob(ctx, ai.NewJob{Title: "x", Mode: ai.ModeNow, Input: in, Steps: steps, Payload: 1})
	if err != nil {
		t.Fatal(err)
	}
	for range 20 {
		tick(t, e, 1)
		waitStep(t, e, j.ID, ai.StepListen)
		if cur, _ := e.svc.GetJob(ctx, j.ID); cur.State != ai.JobRunning {
			break
		}
	}
	j, reqs, _, _, _ := e.svc.JobDetail(ctx, j.ID)
	for _, r := range reqs {
		if r.Step == ai.StepTranslate || r.Step == ai.StepPrepare {
			t.Errorf("a %s request in a job with nothing to translate", r.Step)
		}
	}
	if j.State != ai.JobReady || len(j.Texts) != 3 {
		t.Errorf("job = %s %q, %d texts", j.State, j.Error, len(j.Texts))
	}
}

func TestAudioJobFailsWhenNothingIsHeard(t *testing.T) {
	t.Parallel()
	e, in, steps := audioEnv(t)
	ctx := context.Background()
	e.f.Transcribe = func(string, string, string, []byte) ai.Transcription { return ai.Transcription{} }
	j, err := e.svc.CreateJob(ctx, ai.NewJob{Title: "x", Mode: ai.ModeNow, Input: in, Steps: steps, Payload: 1})
	if err != nil {
		t.Fatal(err)
	}
	tick(t, e, 1)
	waitStep(t, e, j.ID, ai.StepListen)
	if j, _ = e.svc.GetJob(ctx, j.ID); j.State != ai.JobFailed || !strings.Contains(j.Error, "no speech") {
		t.Errorf("job = %s %q", j.State, j.Error)
	}
}
