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
	// 1,120 prompt tokens a picture (Gemini 3's default image resolution) and
	// 20 answer tokens a caption, plus the prompt of each request (#106).
	if lo, hi := 45*(1120*0.0000003+20*0.0000025), 45*(1120*0.0000003+20*0.0000025)+3*300*0.0000003; est.Cost < lo || est.Cost > hi || est.Calibrated != 0 {
		t.Errorf("estimate cost = %v, want %v..%v", est.Cost, lo, hi)
	}
	// Past reads with the model set the cost per caption; the batch price keeps its ratio.
	cal := ai.ImageTextEstimate{Captions: 100, Cost: 0.04, BatchCost: 0.02}
	cal.Calibrate(0.0003, 2)
	if cal.Cost != 0.03 || cal.BatchCost != 0.015 || cal.Calibrated != 2 {
		t.Errorf("calibrated = %+v", cal)
	}
	noPrice := ai.ImageTextEstimate{Captions: 100, Cost: -1, BatchCost: -1}
	if noPrice.Calibrate(0.0003, 2); noPrice.Cost != -1 {
		t.Errorf("calibrated without a price = %+v", noPrice)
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
