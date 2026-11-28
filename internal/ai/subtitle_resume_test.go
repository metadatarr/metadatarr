package ai_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/ai/aitest"
)

func lines(n int) []string {
	texts := make([]string, n)
	for i := range texts {
		texts[i] = fmt.Sprintf("line %d", i+1)
	}
	return texts
}

// A batch that fails twice doesn't lose the others: they are kept, and the
// next try sends only the missing batch. Extra numbers in an answer are dropped.
func TestTranslateSubtitleResume(t *testing.T) {
	e := newService(t)
	ctx := context.Background()
	texts := lines(120)
	ok := translator()
	broken := true
	e.f.Reply = func(req ai.ChatRequest) aitest.Answer {
		a := ok(req)
		var m map[string]string
		_ = json.Unmarshal([]byte(a.Text[strings.Index(a.Text, "{"):strings.LastIndex(a.Text, "}")+1]), &m)
		if _, second := m["51"]; second && broken {
			for n := 52; n <= 61; n++ { // the 2nd batch always misses 10 cues: too many to keep it
				delete(m, fmt.Sprint(n))
			}
		}
		m["121"], m["0"] = "extra", "extra" // numbers outside the batch: dropped
		b, _ := json.Marshal(m)
		a.Text = string(b)
		return a
	}
	_, err := e.svc.TranslateSubtitle(ctx, work(), texts, false)
	var pe *ai.PartialError
	if !errors.As(err, &pe) || pe.Done != 70 || pe.Total != 120 || fmt.Sprintf("%.2f", pe.Spent) != "0.04" ||
		!strings.Contains(err.Error(), "cues 51–100 was invalid twice (cues 52, 53, 54, 55, 56, 57, 58, 59, 60, 61 missing): "+
			"try again or pick another model. 70 of 120 lines are translated and kept") {
		t.Fatalf("err = %v", err)
	}
	if len(e.f.Chats()) != 4 { // batches 1 and 3, batch 2 twice
		t.Fatalf("chats = %d", len(e.f.Chats()))
	}
	est, err := e.svc.EstimateSubtitle(ctx, work(), texts)
	if err != nil || est.Done != 70 || est.Batches != 1 || est.Cached {
		t.Fatalf("estimate after a failure = %+v %v", est, err)
	}

	broken = false
	tr, err := e.svc.TranslateSubtitle(ctx, work(), texts, false)
	if err != nil || tr.Cached || tr.Texts[0] != "FR line 1" || tr.Texts[51] != "FR line 52" || tr.Texts[119] != "FR line 120" ||
		fmt.Sprintf("%.2f", tr.Cost) != "0.01" || len(e.f.Chats()) != 5 {
		t.Fatalf("resumed = %+v %v, chats %d", tr, err, len(e.f.Chats()))
	}
	if user := e.f.Chats()[4].Messages[1].Content; !strings.Contains(user, "numbers 51 to 100") {
		t.Errorf("resume sent %.80s", user)
	}
	if est, _ := e.svc.EstimateSubtitle(ctx, work(), texts); !est.Cached || est.Done != 120 {
		t.Errorf("estimate when done = %+v", est)
	}
	// Done: a new request reads it all from the cache.
	if tr, err := e.svc.TranslateSubtitle(ctx, work(), texts, false); err != nil || !tr.Cached || tr.Cost != 0 || len(e.f.Chats()) != 5 {
		t.Errorf("cached = %+v %v", tr, err)
	}
}

// A request cancelled midway (the page closed) keeps the batches it paid for.
func TestTranslateSubtitleCancelledKeepsBatches(t *testing.T) {
	e := newService(t)
	texts := lines(60)
	ctx, cancel := context.WithCancel(context.Background())
	ok := translator()
	e.f.Reply = func(req ai.ChatRequest) aitest.Answer {
		if strings.Contains(req.Messages[1].Content, "numbers 51 to 60") {
			time.Sleep(200 * time.Millisecond) // the first batch (run alongside) has its answer
			cancel()                           // then the second one is cut off,
			time.Sleep(time.Second)            // and never answers before the client gives up
		}
		return ok(req)
	}
	if _, err := e.svc.TranslateSubtitle(ctx, work(), texts, false); err == nil {
		t.Fatal("no error after cancel")
	}
	if est, _ := e.svc.EstimateSubtitle(context.Background(), work(), texts); est.Done != 50 {
		t.Errorf("kept after cancel = %d lines, want 50", est.Done)
	}
}

// A sentence split over two cues tends to come back on one: the retry names
// the cues left out, and a few still missing after it are kept empty.
func TestTranslateSubtitleLeftOutCues(t *testing.T) {
	e := newService(t)
	texts := lines(50)
	ok := translator()
	answers, fixAfterRetry := 0, true
	e.f.Reply = func(req ai.ChatRequest) aitest.Answer {
		a := ok(req)
		answers++
		if !fixAfterRetry || len(req.Messages) == 2 { // the first answer (and, here, the retry too) drops cue 2
			var m map[string]string
			_ = json.Unmarshal([]byte(a.Text[strings.Index(a.Text, "{"):strings.LastIndex(a.Text, "}")+1]), &m)
			m["1"] = "FR line 1 line 2"
			delete(m, "2")
			b, _ := json.Marshal(m)
			a.Text = string(b)
		}
		return a
	}
	tr, err := e.svc.TranslateSubtitle(context.Background(), work(), texts, false)
	if err != nil || tr.Texts[1] != "FR line 2" || answers != 2 {
		t.Fatalf("recovered = %v %v, answers %d", tr.Texts[:3], err, answers)
	}
	retry := e.f.Chats()[1].Messages
	if len(retry) != 4 || retry[2].Role != "assistant" || !strings.Contains(retry[3].Content, "You left out cue 2.") {
		t.Fatalf("retry = %+v", retry)
	}

	fixAfterRetry = false
	tr, err = e.svc.TranslateSubtitle(context.Background(), work(), texts, true)
	if err != nil || tr.Texts[0] != "FR line 1 line 2" || tr.Texts[1] != "" || tr.Texts[2] != "FR line 3" {
		t.Fatalf("kept empty = %q %v", tr.Texts[:3], err)
	}
}

// A running translation reports its progress in lines.
func TestTranslateSubtitleProgress(t *testing.T) {
	e := newService(t)
	ok := translator()
	var seen []string
	e.f.Reply = func(r ai.ChatRequest) aitest.Answer { // one batch is enough here
		done, total, running := e.svc.RunningSubtitle("101", 11, "fr")
		seen = append(seen, fmt.Sprint(running, " ", done, "/", total))
		return ok(r)
	}
	if _, err := e.svc.TranslateSubtitle(context.Background(), work(), lines(30), false); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(seen) != "[true 0/30]" {
		t.Errorf("progress seen = %v", seen)
	}
	if _, _, running := e.svc.RunningSubtitle("101", 11, "fr"); running {
		t.Error("still running after the end")
	}
}
