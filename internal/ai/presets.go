package ai

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/metadatarr/metadatarr/internal/settings"
)

// AI translation presets (#180, storyboard page 14): a named set of step
// models and reasoning, review scope and Batch API. One is the default; a show
// or a film can be given another, and its episodes use the show's. A job keeps
// the steps it started with (Job.Steps) and the preset's name (Job.Preset).

// Preset is a saved translation recipe.
type Preset struct {
	ID        int64                 `json:"id"`
	Name      string                `json:"name"`
	IsDefault bool                  `json:"is_default"`
	Steps     map[string]StepConfig `json:"steps"` // a step with no model is off
	Batch     bool                  `json:"batch"` // run through the Batch API
	UsedBy    []PresetUse           `json:"used_by"`
}

// PresetUse is a show or film given a preset.
type PresetUse struct {
	RatingKey string `json:"rating_key"`
	Title     string `json:"title"`
	Type      string `json:"type"`
	PresetID  int64  `json:"preset_id"`
}

// Mode is the job mode the preset runs in.
func (p Preset) Mode() string {
	if p.Batch {
		return ModeBatch
	}
	return ModeNow
}

// Starting presets (#180): Low cost and Best quality next to Balanced, which
// is the settings as they were.
const (
	PresetLowCost     = "Low cost"
	PresetBalanced    = "Balanced"
	PresetBestQuality = "Best quality"

	// presetCheapModel runs every step of Low cost.
	presetCheapModel = "deepseek/deepseek-v4.1-flash-1214"
)

var reasoningLevels = []string{"", "none", "low", "medium", "high"}

// validate checks a preset's name and steps, and tidies them.
func (p *Preset) validate() error {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" || len(p.Name) > 40 {
		return &SetupError{"a preset needs a name of 1 to 40 characters"}
	}
	steps := map[string]StepConfig{}
	for _, st := range ModelSteps {
		c := p.Steps[st]
		c.Model = strings.TrimSpace(c.Model)
		if c.Model == ModelOff {
			c.Model = ""
		}
		if c.Reasoning == "default" {
			c.Reasoning = ""
		}
		if !slices.Contains(reasoningLevels, c.Reasoning) {
			return &SetupError{fmt.Sprintf("%s: reasoning must be default, none, low, medium or high", st)}
		}
		c.Scope = ""
		if st == StepReview && c.Model != "" {
			c.Scope = p.Steps[st].Scope
			if c.Scope == "" {
				c.Scope = ReviewDoubtful
			}
			if !slices.Contains([]string{ReviewDoubtful, ReviewFlagged, ReviewAll}, c.Scope) {
				return &SetupError{"the review reads doubtful, flagged or all lines"}
			}
		}
		if c.Model == "" {
			c.Reasoning = ""
		}
		steps[st] = c
	}
	if steps[StepTranslate].Model == "" {
		return &SetupError{"the translate step needs a model"}
	}
	// Subtitles from the audio (#239): the speech-to-text model, and the correction.
	// A preset that doesn't name them gets the defaults (audioDefaults) when it is read.
	if l, ok := p.Steps[StepListen]; ok {
		steps[StepListen] = StepConfig{Model: strings.TrimSpace(l.Model)}
	}
	if c, ok := p.Steps[StepCorrect]; ok {
		c.Model = strings.TrimSpace(c.Model)
		if c.Model == ModelOff {
			c.Model = ""
		}
		if c.Reasoning == "default" {
			c.Reasoning = ""
		}
		if !slices.Contains(reasoningLevels, c.Reasoning) {
			return &SetupError{"correct: reasoning must be default, none, low, medium or high"}
		}
		if c.Scope = cmp.Or(c.Scope, ReviewDoubtful); c.Scope != ReviewDoubtful && c.Scope != ReviewAll {
			return &SetupError{"the correction reads the doubtful lines or all lines"}
		}
		if c.Model == "" {
			c.Reasoning = ""
		}
		steps[StepCorrect] = c
	}
	p.Steps = steps
	return nil
}

// audioDefaults gives a preset saved before #239 its Listen and Correct steps:
// Whisper large v3, and a correction of the names and the doubtful lines
// (Best quality: Scribe v2, and every line).
func (p *Preset) audioDefaults() {
	if _, ok := p.Steps[StepListen]; !ok || p.Steps[StepListen].Model == "" {
		model := DefaultListenModel
		if p.Name == PresetBestQuality {
			model = "elevenlabs/scribe-v2"
		}
		p.Steps[StepListen] = StepConfig{Model: model}
	}
	if _, ok := p.Steps[StepCorrect]; !ok {
		c := StepConfig{Model: presetCheapModel, Reasoning: "low", Scope: ReviewDoubtful}
		if p.Name == PresetBestQuality {
			c = StepConfig{Model: settings.DefaultAIModelSubtitleStrong, Reasoning: "low", Scope: ReviewAll}
		}
		p.Steps[StepCorrect] = c
	}
}

// EnsurePresets creates the starting presets when there are none: Balanced
// (the default) holds the steps the settings give today, so nothing changes
// until a show is given another preset.
func (s *Service) EnsurePresets(ctx context.Context) error {
	s.presetsMu.Lock()
	defer s.presetsMu.Unlock()
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_presets`).Scan(&n); err != nil || n > 0 {
		return err
	}
	cfg, err := s.Config(ctx)
	if err != nil {
		return err
	}
	strong := settings.DefaultAIModelSubtitleStrong
	all := func(model string, reasoning [4]string, scope string) map[string]StepConfig {
		out := map[string]StepConfig{}
		for i, st := range ModelSteps {
			out[st] = StepConfig{Model: model, Reasoning: reasoning[i]}
		}
		if scope == "" {
			out[StepReview] = StepConfig{}
		} else {
			r := out[StepReview]
			r.Scope = scope
			out[StepReview] = r
		}
		return out
	}
	low := all(presetCheapModel, [4]string{"none", "none", "none", "none"}, "")
	low[StepEscalate] = StepConfig{}
	balanced := Preset{Name: PresetBalanced, IsDefault: true, Steps: cfg.steps(), Batch: cfg.Batch}
	if balanced.Steps[StepTranslate].Model == "" { // no subtitle model at all: the Saver mix's
		balanced.Steps = all(strong, [4]string{"low", "none", "none", "none"}, ReviewDoubtful)
		balanced.Steps[StepTranslate] = StepConfig{Model: settings.DefaultAIModelSubtitleCheap, Reasoning: "none"}
	}
	for _, p := range []Preset{
		{Name: PresetLowCost, Steps: low, Batch: true},
		balanced,
		{Name: PresetBestQuality, Steps: all(strong, [4]string{"medium", "low", "medium", "medium"}, ReviewAll), Batch: true},
	} {
		if _, err := s.CreatePreset(ctx, p); err != nil {
			return err
		}
	}
	return nil
}

// Presets lists the presets, in the order they were made, each with the
// shows and films that use it.
func (s *Service) Presets(ctx context.Context) ([]Preset, error) {
	if err := s.EnsurePresets(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, is_default, steps, batch FROM ai_presets ORDER BY id`)
	if err != nil {
		return nil, err
	}
	out := []Preset{}
	for rows.Next() {
		p, err := scanPreset(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		out = append(out, p)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	uses, err := s.PresetUses(ctx)
	if err != nil {
		return nil, err
	}
	for i := range out {
		for _, u := range uses {
			if u.PresetID == out[i].ID {
				out[i].UsedBy = append(out[i].UsedBy, u)
			}
		}
	}
	return out, nil
}

// PresetUses lists the shows and films given a preset, by title.
func (s *Service) PresetUses(ctx context.Context) ([]PresetUse, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT rating_key, title, type, preset_id FROM ai_item_presets ORDER BY title COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	out := []PresetUse{}
	for rows.Next() {
		var u PresetUse
		if err := rows.Scan(&u.RatingKey, &u.Title, &u.Type, &u.PresetID); err != nil {
			_ = rows.Close()
			return nil, err
		}
		out = append(out, u)
	}
	return out, errors.Join(rows.Err(), rows.Close())
}

func scanPreset(sc interface{ Scan(...any) error }) (Preset, error) {
	var p Preset
	var steps string
	if err := sc.Scan(&p.ID, &p.Name, &p.IsDefault, &steps, &p.Batch); err != nil {
		return p, err
	}
	p.UsedBy = []PresetUse{}
	err := json.Unmarshal([]byte(steps), &p.Steps)
	if p.Steps == nil {
		p.Steps = map[string]StepConfig{}
	}
	p.audioDefaults()
	return p, err
}

// Preset returns one preset (ErrNoPreset when there is none with that id).
func (s *Service) Preset(ctx context.Context, id int64) (Preset, error) {
	if err := s.EnsurePresets(ctx); err != nil {
		return Preset{}, err
	}
	p, err := scanPreset(s.db.QueryRowContext(ctx, `SELECT id, name, is_default, steps, batch FROM ai_presets WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNoPreset
	}
	return p, err
}

// ErrNoPreset is a preset id that doesn't exist.
var ErrNoPreset = errors.New("no such preset")

// CreatePreset saves a new preset; the first one, or one marked default,
// becomes the default.
func (s *Service) CreatePreset(ctx context.Context, p Preset) (Preset, error) {
	if err := p.validate(); err != nil {
		return p, err
	}
	now := s.now().UTC().Format(time.RFC3339)
	err := s.presetTx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_presets WHERE is_default = 1`).Scan(&n); err != nil {
			return err
		}
		p.IsDefault = p.IsDefault || n == 0
		if p.IsDefault {
			if _, err := tx.ExecContext(ctx, `UPDATE ai_presets SET is_default = 0`); err != nil {
				return err
			}
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO ai_presets (name, is_default, steps, batch, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
			p.Name, p.IsDefault, plainJSON(p.Steps), p.Batch, now, now)
		if err != nil {
			return presetNameErr(err)
		}
		p.ID, err = res.LastInsertId()
		return err
	})
	p.UsedBy = []PresetUse{}
	return p, err
}

// UpdatePreset saves a preset's name, steps and Batch API, and makes it the
// default when IsDefault is set (a default stays one until another is made default).
func (s *Service) UpdatePreset(ctx context.Context, p Preset) (Preset, error) {
	if err := p.validate(); err != nil {
		return p, err
	}
	err := s.presetTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE ai_presets SET name = ?, steps = ?, batch = ?, updated_at = ? WHERE id = ?`,
			p.Name, plainJSON(p.Steps), p.Batch, s.now().UTC().Format(time.RFC3339), p.ID)
		if err != nil {
			return presetNameErr(err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNoPreset
		}
		if p.IsDefault {
			_, err = tx.ExecContext(ctx, `UPDATE ai_presets SET is_default = (id = ?)`, p.ID)
		}
		return err
	})
	if err != nil {
		return p, err
	}
	return s.Preset(ctx, p.ID)
}

// DeletePreset removes a preset that isn't the default; the shows and films
// that used it go back to the default.
func (s *Service) DeletePreset(ctx context.Context, id int64) error {
	p, err := s.Preset(ctx, id)
	if err != nil {
		return err
	}
	if p.IsDefault {
		return &SetupError{"the default preset can't be deleted: make another one the default first"}
	}
	return s.presetTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM ai_item_presets WHERE preset_id = ?`, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM ai_presets WHERE id = ?`, id)
		return err
	})
}

func (s *Service) presetTx(ctx context.Context, f func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := f(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func presetNameErr(err error) error {
	if strings.Contains(err.Error(), "UNIQUE") {
		return &SetupError{"another preset has that name"}
	}
	return err
}

// SetItemPreset gives a show or a film a preset (id 0: back to the default).
func (s *Service) SetItemPreset(ctx context.Context, u PresetUse) error {
	if u.PresetID == 0 {
		_, err := s.db.ExecContext(ctx, `DELETE FROM ai_item_presets WHERE rating_key = ?`, u.RatingKey)
		return err
	}
	if _, err := s.Preset(ctx, u.PresetID); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO ai_item_presets (rating_key, preset_id, title, type) VALUES (?, ?, ?, ?)
		ON CONFLICT (rating_key) DO UPDATE SET preset_id = excluded.preset_id, title = excluded.title, type = excluded.type`,
		u.RatingKey, u.PresetID, u.Title, u.Type)
	return err
}

// ItemPreset returns the preset a show or film (by its rating key) is given,
// or the default; own says whether it has one of its own.
func (s *Service) ItemPreset(ctx context.Context, ratingKey string) (p Preset, own bool, err error) {
	if err := s.EnsurePresets(ctx); err != nil {
		return p, false, err
	}
	var id int64
	err = s.db.QueryRowContext(ctx, `SELECT preset_id FROM ai_item_presets WHERE rating_key = ?`, ratingKey).Scan(&id)
	if err == nil {
		p, err = s.Preset(ctx, id)
		return p, true, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return p, false, err
	}
	p, err = scanPreset(s.db.QueryRowContext(ctx, `SELECT id, name, is_default, steps, batch FROM ai_presets WHERE is_default = 1`))
	return p, false, err
}

// PresetSteps returns the steps a preset runs with today: a model the
// endpoint no longer lists is replaced as for the settings (#81). ErrNoKey
// without an API key.
func (s *Service) PresetSteps(ctx context.Context, p Preset) (map[string]StepConfig, error) {
	_, cfg, err := s.Client(ctx) // no key: no translation either
	if err != nil {
		return nil, err
	}
	cfg.Saver, cfg.Replaced = nil, nil
	cfg.Models, cfg.Reasoning = maps.Clone(cfg.Models), map[string]string{}
	for _, st := range ModelSteps {
		c := p.Steps[st]
		cfg.Models[subtitleCase(st)] = c.Model
		if c.Model == "" {
			cfg.Models[subtitleCase(st)] = ModelOff
		}
		cfg.Reasoning[st] = c.Reasoning
	}
	cfg.ReviewScope = p.Steps[StepReview].Scope
	s.fallback(ctx, &cfg)
	out := cfg.steps()
	out[StepListen] = p.Steps[StepListen]
	cor := p.Steps[StepCorrect]
	if models, _, err := s.Models(ctx, false); err == nil && cor.Model != "" && !slices.ContainsFunc(models, func(m Model) bool { return m.ID == cor.Model }) {
		cor.Model = out[StepTranslate].Model // a model the endpoint no longer lists
	}
	out[StepCorrect] = cor
	return out, nil
}

// PresetEstimate is what a preset costs for a typical episode (#180).
type PresetEstimate struct {
	Cost       float64 `json:"cost"`       // an episode whose season bible is made
	BatchCost  float64 `json:"batch_cost"` // the same in batch
	Bible      float64 `json:"bible"`      // added for the first episode of a season (at once)
	BibleBatch float64 `json:"bible_batch"`
}

// typicalCues is the size of the episode a preset is priced on.
const typicalCues = 600

// EstimatePreset prices a preset on a typical episode (600 cues of an
// average line), with the calibration of real jobs. No model request.
func (s *Service) EstimatePreset(ctx context.Context, p Preset) (PresetEstimate, error) {
	steps, err := s.PresetSteps(ctx, p)
	if err != nil {
		return PresetEstimate{}, err
	}
	in := JobInput{Work: SubtitleWork{Type: "episode", Title: "Episode", ShowTitle: "Show", SourceLang: "en", TargetLang: "fr"}}
	for i := range typicalCues {
		in.Texts = append(in.Texts, fmt.Sprintf("This is a line of an average length, number %d.", i))
		in.Durations = append(in.Durations, 2500)
	}
	models, _, _ := s.Models(ctx, false)
	cal, _ := s.calibrate(ctx)
	first := estimate(in, steps, "", models, cal)
	next := estimate(in, steps, strings.Repeat("bible ", bibleTokens), models, cal)
	return PresetEstimate{Cost: next.Cost, BatchCost: next.BatchCost,
		Bible: max(first.Cost-next.Cost, 0), BibleBatch: max(first.BatchCost-next.BatchCost, 0)}, nil
}
