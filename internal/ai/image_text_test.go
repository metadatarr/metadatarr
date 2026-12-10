package ai_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/ai/aitest"
)

func TestReadImageText(t *testing.T) {
	t.Parallel()
	e := newService(t)
	ctx := context.Background()
	e.cfg.Models[ai.CaseImageText] = "google/gemini-3.1-flash-lite"
	pngs := make([][]byte, 45)
	for i := range pngs {
		pngs[i] = []byte(strings.Repeat("x", 30+i*3)) // each a different length
	}
	unsureLen := len("data:image/png;base64,") + (len(pngs[7])+2)/3*4
	e.f.Reply = aitest.CaptionReader(unsureLen)

	est, err := e.svc.EstimateImageText(ctx, len(pngs))
	if err != nil || est.Requests != 3 || est.Cost <= 0 || est.Model != "google/gemini-3.1-flash-lite" {
		t.Fatalf("estimate = %+v, %v", est, err)
	}
	var progress []int
	texts, cost, err := e.svc.ReadImageText(ctx, "en", pngs, func(n int) { progress = append(progress, n) })
	if err != nil || len(texts) != 45 || cost <= 0.002 {
		t.Fatalf("read = %d texts, $%v, %v", len(texts), cost, err)
	}
	for i, tx := range texts {
		want := fmt.Sprintf("Caption %d", len("data:image/png;base64,")+(len(pngs[i])+2)/3*4)
		if tx.Text != want || tx.Sure != (i != 7) {
			t.Errorf("caption %d = %+v, want %q", i, tx, want)
		}
	}
	if len(progress) != 3 || progress[2] != 45 {
		t.Errorf("progress = %v", progress)
	}
	if n := len(e.f.Requests); n != 3 || len(e.f.Requests[0].Messages[0].Images) == 0 ||
		!strings.HasPrefix(e.f.Requests[0].Messages[0].Content, "Subtitle pictures.") {
		t.Errorf("requests = %d", n)
	}

	// An invalid answer is retried once, then reported.
	e.f.Reply = func(ai.ChatRequest) aitest.Answer { return aitest.Answer{Text: "I can't read these."} }
	if _, _, err := e.svc.ReadImageText(ctx, "en", pngs[:3], nil); err == nil || !strings.Contains(err.Error(), "invalid twice") {
		t.Errorf("invalid answer = %v", err)
	}
	// Off: a setup error.
	e.cfg.Models[ai.CaseImageText] = ai.ModelOff
	if _, err := e.svc.EstimateImageText(ctx, 3); err == nil {
		t.Error("off: no error")
	}
}
