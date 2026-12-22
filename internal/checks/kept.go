package checks

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"
)

// Texts the user keeps (#285): a title or summary that is not in the library
// language on purpose. Its check does not apply, so it leaves the score and the
// counts, as long as both the text and the library's language stay the same.

// KeptFields are the texts that can be kept, with the check each one answers.
var KeptFields = map[string]string{"title": "title_in_target_lang", "summary": "summary_in_target_lang"}

// ErrNotFailing: only a text that fails its language check can be kept.
var ErrNotFailing = errors.New("this text does not fail its language check")

// Kept is one text the user keeps.
type Kept struct {
	Field  string `json:"field"`
	Text   string `json:"text"`
	KeptAt string `json:"kept_at"`
}

// Keep records that the item's current text of field is kept, and recomputes it.
func (e *Engine) Keep(ctx context.Context, ratingKey, field string) error {
	check, ok := KeptFields[field]
	if !ok {
		return ErrNotFailing
	}
	var title, summary, libLang, target, result string
	err := e.db.QueryRowContext(ctx, `SELECT i.title, i.summary, l.language, l.target_language,
			COALESCE((SELECT c.result FROM item_checks c WHERE c.rating_key = i.rating_key AND c.check_id = ?), '')
		FROM items i JOIN libraries l ON l.key = i.library_key WHERE i.rating_key = ?`, check, ratingKey).
		Scan(&title, &summary, &libLang, &target, &result)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrItemNotFound
	}
	if err != nil {
		return err
	}
	if result != string(Fail) {
		return ErrNotFailing
	}
	text := title
	if field == "summary" {
		text = summary
	}
	lang, _ := targetOf(target, libLang)
	if _, err := e.db.ExecContext(ctx, `INSERT INTO kept_texts (rating_key, field, text, lang, kept_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (rating_key, field) DO UPDATE SET text = excluded.text, lang = excluded.lang, kept_at = excluded.kept_at`,
		ratingKey, field, text, lang, e.now().UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	return e.RecomputeItems(ctx, []string{ratingKey})
}

// Unkeep drops a kept text, so it is checked again.
func (e *Engine) Unkeep(ctx context.Context, ratingKey, field string) error {
	if _, err := e.db.ExecContext(ctx, `DELETE FROM kept_texts WHERE rating_key = ? AND field = ?`, ratingKey, field); err != nil {
		return err
	}
	return e.RecomputeItems(ctx, []string{ratingKey})
}

// FailingTexts lists the texts of an item that fail their language check, as
// field names ("title", "summary").
func FailingTexts(d ItemDetail) []string {
	var out []string
	for _, field := range []string{"title", "summary"} {
		if slices.ContainsFunc(d.Checks, func(c CheckResult) bool { return c.ID == KeptFields[field] && c.Result == Fail }) {
			out = append(out, field)
		}
	}
	return out
}

// keptOf are an item's kept texts.
func (e *Engine) keptOf(ctx context.Context, ratingKey string) ([]Kept, error) {
	rows, err := e.db.QueryContext(ctx, `SELECT field, text, kept_at FROM kept_texts WHERE rating_key = ? ORDER BY field DESC`, ratingKey)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Kept
	for rows.Next() {
		var k Kept
		if err := rows.Scan(&k.Field, &k.Text, &k.KeptAt); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

type keptKey struct{ ratingKey, field string }

type keptValue struct{ text, lang string }

func (e *Engine) allKept(ctx context.Context) (map[keptKey]keptValue, error) {
	rows, err := e.db.QueryContext(ctx, `SELECT rating_key, field, text, lang FROM kept_texts`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[keptKey]keptValue{}
	for rows.Next() {
		var k keptKey
		var v keptValue
		if err := rows.Scan(&k.ratingKey, &k.field, &v.text, &v.lang); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// applyKept makes the checks of kept texts not apply, and returns the choices
// whose text or language changed: they end.
func applyKept(kept map[keptKey]keptValue, key string, in Input, enabled []CheckView) ([]CheckView, []keptKey) {
	var stale []keptKey
	for field, check := range KeptFields {
		k := keptKey{key, field}
		v, ok := kept[k]
		if !ok {
			continue
		}
		text := in.Title
		if field == "summary" {
			text = in.Summary
		}
		if v.text != text || v.lang != in.TargetLanguage {
			stale = append(stale, k)
			continue
		}
		enabled = slices.DeleteFunc(slices.Clone(enabled), func(c CheckView) bool { return c.ID == check })
	}
	return enabled, stale
}
