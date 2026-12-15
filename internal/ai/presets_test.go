package ai_test

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/metadatarr/metadatarr/internal/ai"
)

func TestPresets(t *testing.T) {
	t.Parallel()
	e := jobEnv(t)
	ctx := context.Background()

	// The starting presets: Balanced (the default) holds today's settings.
	ps, err := e.svc.Presets(ctx)
	if err != nil || len(ps) != 3 {
		t.Fatalf("presets = %+v, %v", ps, err)
	}
	low, balanced, best := ps[0], ps[1], ps[2]
	if low.Name != ai.PresetLowCost || balanced.Name != ai.PresetBalanced || best.Name != ai.PresetBestQuality ||
		!balanced.IsDefault || low.IsDefault || best.IsDefault {
		t.Fatalf("presets = %+v", ps)
	}
	if got := balanced.Steps[ai.StepTranslate]; got.Model != "google/gemini-3.1-flash-lite" || got.Reasoning != "none" {
		t.Errorf("balanced translate = %+v", got)
	}
	if got := balanced.Steps[ai.StepReview]; got.Model != "anthropic/claude-haiku-5.5" || got.Reasoning != "medium" || got.Scope != ai.ReviewFlagged {
		t.Errorf("balanced review = %+v", got)
	}
	if low.Steps[ai.StepReview].Model != "" || low.Steps[ai.StepEscalate].Model != "" || !low.Batch {
		t.Errorf("low cost = %+v", low)
	}
	if best.Steps[ai.StepReview].Scope != ai.ReviewAll {
		t.Errorf("best quality = %+v", best)
	}
	// A second call doesn't seed again.
	if ps, _ := e.svc.Presets(ctx); len(ps) != 3 {
		t.Fatalf("presets after a second call = %d", len(ps))
	}

	// The steps a preset runs with: an off step has no model.
	steps, err := e.svc.PresetSteps(ctx, low)
	if err != nil || steps[ai.StepReview].Model != "" || steps[ai.StepTranslate].Model != "deepseek/deepseek-v4.1-flash-1214" {
		t.Fatalf("low cost steps = %+v, %v", steps, err)
	}
	est, err := e.svc.EstimatePreset(ctx, best)
	if err != nil || est.Bible < 0 {
		t.Fatalf("estimate = %+v, %v", est, err)
	}

	// Validation.
	for _, bad := range []ai.Preset{
		{Name: "", Steps: low.Steps},
		{Name: "No translate", Steps: map[string]ai.StepConfig{ai.StepPrepare: {Model: "x"}}},
		{Name: "Bad reasoning", Steps: map[string]ai.StepConfig{ai.StepTranslate: {Model: "x", Reasoning: "max"}}},
		{Name: "Bad scope", Steps: map[string]ai.StepConfig{ai.StepTranslate: {Model: "x"}, ai.StepReview: {Model: "y", Scope: "some"}}},
		{Name: ai.PresetLowCost, Steps: low.Steps},
	} {
		var se *ai.SetupError
		if _, err := e.svc.CreatePreset(ctx, bad); !errors.As(err, &se) {
			t.Errorf("create %q = %v, want a setup error", bad.Name, err)
		}
	}

	// A new default; the old one stays.
	mine, err := e.svc.CreatePreset(ctx, ai.Preset{Name: "Mine", IsDefault: true, Batch: false,
		Steps: map[string]ai.StepConfig{ai.StepTranslate: {Model: "anthropic/claude-haiku-5.5", Reasoning: "default"},
			ai.StepReview: {Model: "off"}, ai.StepEscalate: {Model: "anthropic/claude-haiku-5.5"}}})
	if err != nil || !mine.IsDefault || mine.Steps[ai.StepTranslate].Reasoning != "" || mine.Steps[ai.StepReview].Model != "" {
		t.Fatalf("mine = %+v, %v", mine, err)
	}
	if p, _ := e.svc.Preset(ctx, balanced.ID); p.IsDefault {
		t.Error("balanced is still the default")
	}
	if mine.Mode() != ai.ModeNow || best.Mode() != ai.ModeBatch {
		t.Errorf("modes = %s %s", mine.Mode(), best.Mode())
	}

	// A show with a preset; another uses the default.
	if err := e.svc.SetItemPreset(ctx, ai.PresetUse{RatingKey: "500", Title: "Some Show", Type: "show", PresetID: best.ID}); err != nil {
		t.Fatal(err)
	}
	if p, own, err := e.svc.ItemPreset(ctx, "500"); err != nil || !own || p.ID != best.ID {
		t.Errorf("show 500 = %+v %v %v", p, own, err)
	}
	if p, own, err := e.svc.ItemPreset(ctx, "501"); err != nil || own || p.ID != mine.ID {
		t.Errorf("show 501 = %+v %v %v", p, own, err)
	}
	if ps, _ := e.svc.Presets(ctx); len(ps[2].UsedBy) != 1 || ps[2].UsedBy[0].Title != "Some Show" {
		t.Errorf("used by = %+v", ps[2].UsedBy)
	}
	if err := e.svc.SetItemPreset(ctx, ai.PresetUse{RatingKey: "500", PresetID: 999}); !errors.Is(err, ai.ErrNoPreset) {
		t.Errorf("unknown preset = %v", err)
	}

	// The default can't go; another can, and its shows go back to the default.
	var se *ai.SetupError
	if err := e.svc.DeletePreset(ctx, mine.ID); !errors.As(err, &se) {
		t.Errorf("delete the default = %v", err)
	}
	if err := e.svc.DeletePreset(ctx, best.ID); err != nil {
		t.Fatal(err)
	}
	if p, own, _ := e.svc.ItemPreset(ctx, "500"); own || p.ID != mine.ID {
		t.Errorf("show 500 after delete = %+v %v", p, own)
	}

	// A job keeps the preset's name and steps.
	j, err := e.svc.CreateJob(ctx, ai.NewJob{Mode: ai.ModeNow, Input: film(), Steps: steps, Preset: low.Name})
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.GetJob(ctx, j.ID)
	if err != nil || got.Preset != ai.PresetLowCost || got.Steps[ai.StepReview].Model != "" {
		t.Errorf("job = %+v, %v", got, err)
	}
}

// TestReviewReasoningMigration: migration 0039 (#184) moves a Balanced preset
// seeded with review/escalate at low to none, unless it was edited since or
// the setting was chosen.
func TestReviewReasoningMigration(t *testing.T) {
	t.Parallel()
	migration, err := os.ReadFile("../store/migrations/0039_review_reasoning_none.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, setting    string
		edited           bool
		review, escalate string
	}{
		{"seeded, not edited", "", false, "none", "none"},
		{"edited since", "", true, "low", "low"},
		{"review chosen in settings", "ai_reasoning_subtitle_review", false, "low", "none"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := jobEnv(t)
			ctx := context.Background()
			e.cfg.Reasoning = map[string]string{ai.StepReview: "low", ai.StepEscalate: "low"}
			e.cfg.Models[ai.CaseSubtitleEscalate] = "anthropic/claude-haiku-5.5"
			if _, err := e.svc.Presets(ctx); err != nil {
				t.Fatal(err)
			}
			if tc.edited {
				if _, err := e.db.ExecContext(ctx, `UPDATE ai_presets SET updated_at = 'later' WHERE name = 'Balanced'`); err != nil {
					t.Fatal(err)
				}
			}
			if tc.setting != "" {
				if _, err := e.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, 'low')`, tc.setting); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := e.db.ExecContext(ctx, string(migration)); err != nil {
				t.Fatal(err)
			}
			ps, err := e.svc.Presets(ctx)
			if err != nil {
				t.Fatal(err)
			}
			b := ps[1]
			if b.Name != ai.PresetBalanced || b.Steps[ai.StepReview].Reasoning != tc.review || b.Steps[ai.StepEscalate].Reasoning != tc.escalate {
				t.Errorf("balanced = %+v", b.Steps)
			}
			if b.Steps[ai.StepReview].Model != "anthropic/claude-haiku-5.5" || ps[2].Steps[ai.StepReview].Reasoning != "medium" {
				t.Errorf("other values changed: %+v / %+v", b.Steps, ps[2].Steps)
			}
		})
	}
}
