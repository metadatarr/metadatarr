package subtitles

import (
	"context"
	"errors"
	"time"
)

// Ignore is a show or a movie the user ignores for subtitles (#195).
type Ignore struct {
	RatingKey string `json:"rating_key"`
	Title     string `json:"title"`
	Type      string `json:"type"`
	IgnoredAt string `json:"ignored_at"`
}

// Ignores maps each ignored show's or movie's rating key to its ignore.
func (s *Store) Ignores(ctx context.Context) (map[string]Ignore, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT rating_key, title, type, ignored_at FROM subtitle_ignores`)
	if err != nil {
		return nil, err
	}
	out := map[string]Ignore{}
	for rows.Next() {
		var g Ignore
		if err := rows.Scan(&g.RatingKey, &g.Title, &g.Type, &g.IgnoredAt); err != nil {
			_ = rows.Close()
			return nil, err
		}
		out[g.RatingKey] = g
	}
	return out, errors.Join(rows.Err(), rows.Close())
}

// SetIgnore ignores a show or a movie (on) or stops ignoring it. Ignoring one
// already ignored keeps its first date.
func (s *Store) SetIgnore(ctx context.Context, g Ignore, on bool) error {
	if !on {
		_, err := s.db.ExecContext(ctx, `DELETE FROM subtitle_ignores WHERE rating_key = ?`, g.RatingKey)
		return err
	}
	if g.IgnoredAt == "" {
		g.IgnoredAt = time.Now().UTC().Format(time.RFC3339)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO subtitle_ignores (rating_key, title, type, ignored_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (rating_key) DO UPDATE SET title = excluded.title, type = excluded.type`,
		g.RatingKey, g.Title, g.Type, g.IgnoredAt)
	return err
}
