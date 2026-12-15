package ai_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/ai/aitest"
)

func work() ai.SubtitleWork {
	return ai.SubtitleWork{RatingKey: "101", ReferenceID: 11, Type: "movie", Title: "Matrix", Year: 1999,
		Synopsis: "A hacker learns the truth.", Characters: []string{"Neo", "Trinity"}, SourceLang: "en", TargetLang: "fr"}
}

func TestMatchSubtitle(t *testing.T) {
	t.Parallel()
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

// #203: a model that thinks anyway and is cut off before answering gets room
// on the second try; the check itself asks for no reasoning.
func TestCheckSubtitleCutOff(t *testing.T) {
	t.Parallel()
	e := newService(t)
	calls := 0
	e.f.Reply = func(req ai.ChatRequest) aitest.Answer {
		calls++
		if calls == 1 {
			return aitest.Answer{FinishReason: "length", ReasoningTokens: 150, CompletionTokens: 150}
		}
		return aitest.Answer{Text: `{"verdict":"match","confidence":0.97,"reason":"ok","bad":[]}`}
	}
	pairs := []ai.CheckPair{{Reference: "Hello", Line: "Bonjour", HasLine: true}}
	v, err := e.svc.CheckSubtitle(context.Background(), "en", "fr", pairs)
	if err != nil || v.Kind != ai.VerdictMatch || v.Confidence != 0.97 {
		t.Fatalf("verdict = %+v, %v", v, err)
	}
	chats := e.f.Chats()
	if len(chats) != 2 || chats[0].MaxTokens != 150 || chats[1].MaxTokens != 4000 ||
		chats[0].Reasoning == nil || chats[0].Reasoning.Effort != "none" {
		t.Errorf("requests = %+v", chats)
	}
}
