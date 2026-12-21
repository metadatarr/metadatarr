package checks

import (
	"context"
	"database/sql"
	"errors"
)

// Summary describes the health of one library.
type Summary struct {
	TargetLanguage    string         // override, "" if none
	EffectiveLanguage string         // what checks use
	AverageScore      *float64       // over scored movies, shows and collections
	Failing           map[string]int // items (seasons and episodes included) failing each check
}

// LibrarySummary returns a library's health summary.
func (e *Engine) LibrarySummary(ctx context.Context, libraryKey string) (Summary, error) {
	s := Summary{Failing: map[string]int{}}
	var language string
	err := e.db.QueryRowContext(ctx, `SELECT language, target_language FROM libraries WHERE key = ?`, libraryKey).
		Scan(&language, &s.TargetLanguage)
	if errors.Is(err, sql.ErrNoRows) {
		return Summary{}, ErrLibraryNotFound
	}
	if err != nil {
		return Summary{}, err
	}
	s.EffectiveLanguage = s.TargetLanguage
	if s.EffectiveLanguage == "" {
		s.EffectiveLanguage = NormLang(language)
	}

	var avg sql.NullFloat64
	if err := e.db.QueryRowContext(ctx, `SELECT AVG(h.score) FROM items i
		JOIN item_health h ON h.rating_key = i.rating_key
		WHERE i.library_key = ? AND i.type IN ('movie', 'show', 'collection')`, libraryKey).Scan(&avg); err != nil {
		return Summary{}, err
	}
	if avg.Valid {
		a := float64(int(avg.Float64*10+0.5)) / 10
		s.AverageScore = &a
	}

	rows, err := e.db.QueryContext(ctx, `SELECT c.check_id, COUNT(*) FROM item_checks c
		JOIN items i ON i.rating_key = c.rating_key
		WHERE i.library_key = ? AND c.result = 'fail' GROUP BY c.check_id`, libraryKey)
	if err != nil {
		return Summary{}, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return Summary{}, err
		}
		s.Failing[id] = n
	}
	return s, rows.Err()
}
