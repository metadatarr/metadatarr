package checks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/tmdb"
)

// MaxWeight bounds check weights.
const MaxWeight = 10

// Errors.
var (
	ErrUnknownCheck    = errors.New("unknown check")
	ErrInvalidWeight   = fmt.Errorf("weight must be between 0 and %d", MaxWeight)
	ErrInvalidLanguage = errors.New("language must be a 2-letter (ISO 639-1) or 3-letter (ISO 639-2) code")
	ErrLibraryNotFound = errors.New("library not found")
	ErrItemNotFound    = errors.New("item not found")
)

// Engine evaluates checks and stores results and scores.
type Engine struct {
	db  *sql.DB
	now func() time.Time
	mu  sync.Mutex // serialises recomputations
}

// NewEngine returns an Engine.
func NewEngine(db *sql.DB) *Engine {
	return &Engine{db: db, now: time.Now}
}

// CheckView is a catalog entry with its current configuration.
type CheckView struct {
	Check
	Enabled bool       `json:"enabled"`
	Weight  int        `json:"weight"`
	MinSize *plex.Size `json:"min_size,omitempty"` // resolution checks only
}

// Checks returns the catalog with the effective configuration.
func (e *Engine) Checks(ctx context.Context) ([]CheckView, error) {
	rows, err := e.db.QueryContext(ctx, `SELECT check_id, enabled, weight, min_width, min_height FROM check_config`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	type cfg struct {
		enabled bool
		weight  int
		minW    sql.NullInt64
		minH    sql.NullInt64
	}
	stored := map[string]cfg{}
	for rows.Next() {
		var id string
		var c cfg
		if err := rows.Scan(&id, &c.enabled, &c.weight, &c.minW, &c.minH); err != nil {
			return nil, err
		}
		stored[id] = c
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]CheckView, 0, len(Catalog))
	for _, c := range Catalog {
		v := CheckView{Check: c, Enabled: c.DefaultEnabled, Weight: c.DefaultWeight}
		if c.DefaultMinSize != nil {
			min := *c.DefaultMinSize
			v.MinSize = &min
		}
		if s, ok := stored[c.ID]; ok {
			v.Enabled, v.Weight = s.enabled, s.weight
			if v.MinSize != nil && s.minW.Valid && s.minH.Valid {
				v.MinSize = &plex.Size{Width: int(s.minW.Int64), Height: int(s.minH.Int64)}
			}
		}
		out = append(out, v)
	}
	return out, nil
}

// Update changes some checks' configuration. Nil fields are left as they are.
type Update struct {
	Enabled *bool      `json:"enabled"`
	Weight  *int       `json:"weight"`
	MinSize *plex.Size `json:"min_size"` // resolution checks only
}

// Configure validates and saves configuration changes, then recomputes every
// item. Either every change is applied or none is.
func (e *Engine) Configure(ctx context.Context, changes map[string]Update) error {
	current, err := e.Checks(ctx)
	if err != nil {
		return err
	}
	byID := map[string]CheckView{}
	for _, c := range current {
		byID[c.ID] = c
	}
	for id, u := range changes {
		c, ok := byID[id]
		if !ok {
			return fmt.Errorf("%w: %q", ErrUnknownCheck, id)
		}
		if u.Enabled != nil {
			c.Enabled = *u.Enabled
		}
		if u.Weight != nil {
			if *u.Weight < 0 || *u.Weight > MaxWeight {
				return fmt.Errorf("%q: %w", id, ErrInvalidWeight)
			}
			c.Weight = *u.Weight
		}
		if u.MinSize != nil {
			m := *u.MinSize
			if c.ImageKind == "" || m.Width < 0 || m.Height < 0 || m.Width > MaxImageDimension || m.Height > MaxImageDimension {
				return fmt.Errorf("%q: %w", id, ErrInvalidMinSize)
			}
			c.MinSize = &m
		}
		byID[id] = c
	}

	tx, err := e.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for id := range changes {
		c := byID[id]
		var minW, minH sql.NullInt64
		if c.MinSize != nil {
			minW = sql.NullInt64{Int64: int64(c.MinSize.Width), Valid: true}
			minH = sql.NullInt64{Int64: int64(c.MinSize.Height), Valid: true}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO check_config (check_id, enabled, weight, min_width, min_height)
			VALUES (?, ?, ?, ?, ?) ON CONFLICT(check_id) DO UPDATE SET enabled = excluded.enabled,
			weight = excluded.weight, min_width = excluded.min_width, min_height = excluded.min_height`,
			id, c.Enabled, c.Weight, minW, minH); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return e.Recompute(ctx, nil)
}

// SetTargetLanguage overrides a library's target language ("" resets it to
// the library's own language) and recomputes the library.
func (e *Engine) SetTargetLanguage(ctx context.Context, libraryKey, lang string) error {
	norm := ""
	if strings.TrimSpace(lang) != "" {
		if norm = NormLang(lang); norm == "" {
			return ErrInvalidLanguage
		}
	}
	res, err := e.db.ExecContext(ctx, `UPDATE libraries SET target_language = ? WHERE key = ?`, norm, libraryKey)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrLibraryNotFound
	}
	return e.Recompute(ctx, []string{libraryKey})
}

// Recompute evaluates every item of the given libraries (nil: all libraries).
func (e *Engine) Recompute(ctx context.Context, libraryKeys []string) error {
	if libraryKeys == nil {
		return e.recompute(ctx, "1 = 1", nil)
	}
	if len(libraryKeys) == 0 {
		return nil
	}
	return e.recompute(ctx, `i.library_key IN (?`+strings.Repeat(",?", len(libraryKeys)-1)+`)`, toAny(libraryKeys))
}

// RecomputeItems evaluates the given items and their descendants (a show's
// seasons and episodes).
func (e *Engine) RecomputeItems(ctx context.Context, ratingKeys []string) error {
	if len(ratingKeys) == 0 {
		return nil
	}
	ph := `(?` + strings.Repeat(",?", len(ratingKeys)-1) + `)`
	args := slices.Concat(toAny(ratingKeys), toAny(ratingKeys), toAny(ratingKeys))
	return e.recompute(ctx, `(i.rating_key IN `+ph+` OR i.parent_key IN `+ph+
		` OR i.parent_key IN (SELECT rating_key FROM items WHERE parent_key IN `+ph+`))`, args)
}

// entityJoin joins the cached TMDB entity of link t: an episode's is its
// season's (which caches the episodes).
const entityJoin = `LEFT JOIN tmdb_entities en ON t.status = 'linked'
	AND en.kind = CASE t.tmdb_kind WHEN 'episode' THEN 'season' ELSE t.tmdb_kind END
	AND en.tmdb_id = t.tmdb_id AND en.season_number = t.season_number`

// episodeTranslations returns the translations of one episode of a season's
// cached episodes (JSON), or nil.
func episodeTranslations(episodesJSON string, number int) []tmdb.Translation {
	var eps []tmdb.Episode
	_ = json.Unmarshal([]byte(episodesJSON), &eps)
	for _, ep := range eps {
		if ep.Number == number {
			return ep.Translations
		}
	}
	return nil
}

func toAny(s []string) []any {
	out := make([]any, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}

type evaluated struct {
	key     string
	results map[string]Result
	score   *float64
	failed  int
}

func (e *Engine) recompute(ctx context.Context, where string, args []any) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	checks, err := e.Checks(ctx)
	if err != nil {
		return err
	}
	var enabled []CheckView
	for _, c := range checks {
		if c.Enabled {
			enabled = append(enabled, c)
		}
	}
	minSizes := enabledMinSizes(checks)
	kept, err := e.allKept(ctx)
	if err != nil {
		return err
	}
	var ended []keptKey

	rows, err := e.db.QueryContext(ctx, `SELECT i.rating_key, i.type, i.title, i.original_title, i.summary, i.tagline,
			i.thumb, i.art, i.images, i.image_sizes, i.audio_languages, i.subtitle_languages, l.language, l.target_language,
			COALESCE(t.status, ''), COALESCE(t.episode_number, 0), en.original_title, en.original_language,
			en.translations, en.episodes
		FROM items i
		JOIN libraries l ON l.key = i.library_key
		LEFT JOIN tmdb_links t ON t.rating_key = i.rating_key
		`+entityJoin+`
		WHERE `+where, args...)
	if err != nil {
		return err
	}
	var out []evaluated
	for rows.Next() {
		var in Input
		var key, images, sizes, audio, subs, libLang, target, status string
		var episode int
		var eTitle, eLang, eTrans, eEpisodes sql.NullString
		if err := rows.Scan(&key, &in.Type, &in.Title, &in.OriginalTitle, &in.Summary, &in.Tagline, &in.Thumb,
			&in.Art, &images, &sizes, &audio, &subs, &libLang, &target, &status, &episode, &eTitle, &eLang,
			&eTrans, &eEpisodes); err != nil {
			_ = rows.Close()
			return err
		}
		_ = json.Unmarshal([]byte(images), &in.Images)
		in.ImageSizes = parseSizes(sizes)
		in.MinSizes = minSizes
		in.AudioLanguages = normLangs(audio)
		in.SubtitleLanguages = normLangs(subs)
		in.TargetLanguage, in.TargetRegion = targetOf(target, libLang)
		in.Linked = status == tmdb.StatusLinked
		switch {
		case in.Linked && eTitle.Valid && in.Type == "episode":
			in.Entity = &tmdb.Entity{Translations: episodeTranslations(eEpisodes.String, episode)}
		case in.Linked && eTitle.Valid:
			ent := &tmdb.Entity{OriginalTitle: eTitle.String, OriginalLanguage: eLang.String}
			_ = json.Unmarshal([]byte(eTrans.String), &ent.Translations)
			in.Entity = ent
		}
		applicable, stale := applyKept(kept, key, in, enabled)
		ended = append(ended, stale...)
		out = append(out, evaluate(key, in, applicable))
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, k := range ended {
		if _, err := e.db.ExecContext(ctx, `DELETE FROM kept_texts WHERE rating_key = ? AND field = ?`, k.ratingKey, k.field); err != nil {
			return err
		}
	}
	return e.save(ctx, out)
}

// normLangs normalises stored language codes, each once: Plex can report one
// language as "fre", "fra" and "fr".
func normLangs(raw string) []string {
	var langs []string
	_ = json.Unmarshal([]byte(raw), &langs)
	out := make([]string, 0, len(langs))
	for _, l := range langs {
		if n := NormLang(l); n != "" && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// evaluate runs the enabled checks and computes the weighted score.
func evaluate(key string, in Input, enabled []CheckView) evaluated {
	ev := evaluated{key: key, results: map[string]Result{}}
	var total, passed int
	for _, c := range enabled {
		r := c.Evaluate(in)
		if r == NA {
			continue
		}
		ev.results[c.ID] = r
		total += c.Weight
		if r == Pass {
			passed += c.Weight
		} else {
			ev.failed++
		}
	}
	if total > 0 {
		s := math.Round(1000*float64(passed)/float64(total)) / 10 // one decimal
		ev.score = &s
	}
	return ev
}

func (e *Engine) save(ctx context.Context, items []evaluated) error {
	tx, err := e.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	del, err := tx.PrepareContext(ctx, `DELETE FROM item_checks WHERE rating_key = ?`)
	if err != nil {
		return err
	}
	ins, err := tx.PrepareContext(ctx, `INSERT INTO item_checks (rating_key, check_id, result) VALUES (?, ?, ?)`)
	if err != nil {
		return err
	}
	health, err := tx.PrepareContext(ctx, `INSERT INTO item_health (rating_key, score, failed, computed_at)
		VALUES (?, ?, ?, ?) ON CONFLICT(rating_key) DO UPDATE SET score = excluded.score,
		failed = excluded.failed, computed_at = excluded.computed_at`)
	if err != nil {
		return err
	}
	ts := e.now().UTC().Format(time.RFC3339)
	for _, it := range items {
		if _, err := del.ExecContext(ctx, it.key); err != nil {
			return err
		}
		for id, r := range it.results {
			if _, err := ins.ExecContext(ctx, it.key, id, string(r)); err != nil {
				return err
			}
		}
		if _, err := health.ExecContext(ctx, it.key, it.score, it.failed, ts); err != nil {
			return err
		}
	}
	return tx.Commit()
}
