package ai_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/ai/aitest"
)

// translator answers a batch request as a model would: {"n": "FR <text>"}.
// broken lists the first cue numbers of batches whose first answer drops a cue.
func translator(broken ...int) func(ai.ChatRequest) aitest.Answer {
	var mu sync.Mutex
	seen := map[int]bool{}
	return func(req ai.ChatRequest) aitest.Answer {
		user := req.Messages[1].Content
		var body struct {
			Translate []struct {
				N    int    `json:"n"`
				Text string `json:"text"`
			} `json:"translate"`
		}
		_ = json.Unmarshal([]byte(user[strings.Index(user, "{"):]), &body)
		out := map[string]string{}
		for _, c := range body.Translate {
			out[fmt.Sprint(c.N)] = "FR " + c.Text
		}
		first := body.Translate[0].N
		mu.Lock()
		defer mu.Unlock()
		for _, b := range broken {
			if b == first && !seen[first] {
				seen[first] = true
				delete(out, fmt.Sprint(first+1))
			}
		}
		b, _ := json.Marshal(out)
		return aitest.Answer{Text: "```json\n" + string(b) + "\n```", Cost: 0.01}
	}
}

func work() ai.SubtitleWork {
	return ai.SubtitleWork{RatingKey: "101", ReferenceID: 11, Type: "movie", Title: "Matrix", Year: 1999,
		Synopsis: "A hacker learns the truth.", Characters: []string{"Neo", "Trinity"}, SourceLang: "en", TargetLang: "fr"}
}

func TestTranslateSubtitle(t *testing.T) {
	e := newService(t)
	ctx := context.Background()
	texts := make([]string, 120)
	for i := range texts {
		texts[i] = fmt.Sprintf("line %d", i+1)
	}
	e.f.Reply = translator(51) // the 2nd batch's first answer misses cue 52: retried once

	tr, err := e.svc.TranslateSubtitle(ctx, work(), texts, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Texts) != 120 || tr.Texts[0] != "FR line 1" || tr.Texts[51] != "FR line 52" || tr.Texts[119] != "FR line 120" ||
		tr.Cached || tr.Model != "google/gemini-2.5-flash" || fmt.Sprintf("%.2f", tr.Cost) != "0.04" {
		t.Fatalf("translation = %d texts, %+v", len(tr.Texts), tr)
	}
	chats := e.f.Chats()
	if len(chats) != 4 { // 3 batches of ≤ 50, one retried
		t.Fatalf("chats = %d, want 4", len(chats))
	}
	for _, c := range chats {
		sys, user := c.Messages[0].Content, c.Messages[1].Content
		for _, want := range []string{`"en"`, `"fr"`, "42 characters", "no-break space", `The film "Matrix" (1999)`,
			"Synopsis: A hacker learns the truth.", "Main characters: Neo, Trinity"} {
			if !strings.Contains(sys, want) {
				t.Errorf("system prompt lacks %q:\n%s", want, sys)
			}
		}
		// Only texts and numbers are sent: never timing.
		if strings.Contains(user, "start") || strings.Contains(user, "-->") {
			t.Errorf("timing sent: %s", user)
		}
		if strings.Contains(user, `"n":51,`) && !strings.Contains(user, `"context":[{"n":48`) {
			t.Errorf("2nd batch has no context cues: %s", user)
		}
	}

	// Cached per item, reference, language and model: no request.
	again, err := e.svc.TranslateSubtitle(ctx, work(), texts, false)
	if err != nil || !again.Cached || again.Texts[5] != "FR line 6" || len(e.f.Chats()) != 4 {
		t.Fatalf("cached = %+v %v, chats %d", again.Cached, err, len(e.f.Chats()))
	}
	// Another model is another translation.
	e.cfg.Models[ai.CaseSubtitle] = "openai/gpt-4.1-mini"
	if tr, err := e.svc.TranslateSubtitle(ctx, work(), texts, false); err != nil || tr.Cached || tr.Model != "openai/gpt-4.1-mini" {
		t.Fatalf("other model = %+v %v", tr.Model, err)
	}
}

func TestTranslateSubtitleBadAnswerTwice(t *testing.T) {
	e := newService(t)
	e.f.Reply = func(ai.ChatRequest) aitest.Answer {
		return aitest.Answer{Text: "Désolé, je ne peux pas.", Cost: 0.001}
	}
	_, err := e.svc.TranslateSubtitle(context.Background(), work(), []string{"Hello", "Bye"}, false)
	var ae *ai.AnswerError
	var pe *ai.PartialError
	if !errors.As(err, &ae) || !strings.Contains(ae.Msg, "cues 1–2 was invalid twice") || len(e.f.Chats()) != 2 ||
		!errors.As(err, &pe) || pe.Done != 0 || pe.Total != 2 || pe.Spent != 0.002 {
		t.Fatalf("err = %v, chats %d", err, len(e.f.Chats()))
	}
}

func TestEstimateSubtitle(t *testing.T) {
	e := newService(t)
	ctx := context.Background()
	texts := make([]string, 75)
	for i := range texts {
		texts[i] = "Where is the white rabbit?"
	}
	est, err := e.svc.EstimateSubtitle(ctx, work(), texts)
	if err != nil {
		t.Fatal(err)
	}
	// Gemini 2.5 Flash: $0.30 / M input, $2.50 / M output.
	want := float64(est.InputTokens)*0.0000003 + float64(est.OutputTokens)*0.0000025
	if est.Batches != 2 || est.Cues != 75 || est.InputTokens < 75*7 || est.OutputTokens < 75*8 || est.Cost != want || est.Cached {
		t.Fatalf("estimate = %+v", est)
	}
	if len(e.f.Chats()) != 0 {
		t.Errorf("an estimate called the model")
	}
	e.f.Reply = translator()
	if _, err := e.svc.TranslateSubtitle(ctx, work(), texts, false); err != nil {
		t.Fatal(err)
	}
	if est, _ := e.svc.EstimateSubtitle(ctx, work(), texts); !est.Cached {
		t.Errorf("estimate after a translation = %+v, want cached", est)
	}

	e.cfg.Models[ai.CaseTranslate], e.cfg.Models[ai.CaseSubtitle] = "", ""
	var se *ai.SetupError
	if _, err := e.svc.EstimateSubtitle(ctx, work(), texts); !errors.As(err, &se) {
		t.Errorf("no model = %v, want a SetupError", err)
	}
}

func TestMatchSubtitle(t *testing.T) {
	e := newService(t)
	e.f.Reply = func(req ai.ChatRequest) aitest.Answer {
		return aitest.Answer{Text: `{"mismatch": [2, 9]}`, Cost: 0.002} // 9 is out of range: dropped
	}
	pairs := []ai.MatchPair{{"Hello", "Bonjour"}, {"Run!", "Le gâteau est prêt."}, {"Bye", "Au revoir"}}
	r, err := e.svc.MatchSubtitle(context.Background(), work(), pairs)
	if err != nil || r.Checked != 3 || fmt.Sprint(r.Mismatches) != "[1]" || r.Cost != 0.002 {
		t.Fatalf("match = %+v %v", r, err)
	}
	if user := e.f.Chats()[0].Messages[1].Content; !strings.Contains(user, `"subtitle":"Le gâteau est prêt."`) {
		t.Errorf("pairs not sent: %s", user)
	}
}
