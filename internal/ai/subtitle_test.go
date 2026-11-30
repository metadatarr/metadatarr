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
