package subtitles

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
)

// Sync check statuses.
const (
	SyncChecked     = "checked"      // scored against the reference
	SyncMissing     = "missing"      // no subtitle in the target language
	SyncNotExternal = "not_external" // only image, forced or unreadable tracks: not evaluated
	SyncNoReference = "no_reference" // no readable text track to compare with
	SyncError       = "error"        // Plex could not serve a track
)

// SyncCheck is the last sync check of an item's target-language subtitle.
type SyncCheck struct {
	Lang         string `json:"lang"`
	Status       string `json:"status"`
	StreamID     int    `json:"stream_id"`
	StreamTitle  string `json:"stream_title"`
	ReferenceID  int    `json:"reference_id"`
	Score        int    `json:"score"`
	AlignedScore int    `json:"aligned_score"`
	Fit          string `json:"fit"`
	CheckedAt    string `json:"checked_at"`
}

// SaveSync stores (replaces) an item's sync check and fills CheckedAt.
func (s *Store) SaveSync(ctx context.Context, ratingKey string, c *SyncCheck) error {
	c.CheckedAt = s.stamp()
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO subtitle_sync
		(rating_key, lang, status, stream_id, stream_title, reference_id, score, aligned_score, fit, checked_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, ratingKey, c.Lang, c.Status, c.StreamID, c.StreamTitle,
		c.ReferenceID, c.Score, c.AlignedScore, c.Fit, c.CheckedAt)
	return err
}

// ForgetSync drops an item's sync check (its subtitles changed).
func (s *Store) ForgetSync(ctx context.Context, ratingKey string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM subtitle_sync WHERE rating_key = ?`, ratingKey)
	return err
}

// OverviewRow is a movie in the Subtitles page: whether the scan saw a
// subtitle in its library's target language, and its last sync check.
type OverviewRow struct {
	RatingKey    string     `json:"rating_key"`
	Title        string     `json:"title"`
	Year         int        `json:"year"`
	LibraryKey   string     `json:"library_key"`
	LibraryTitle string     `json:"library_title"`
	Lang         string     `json:"lang"`
	HasLang      bool       `json:"has_lang"`
	ScannedAt    string     `json:"scanned_at"`
	Check        *SyncCheck `json:"check"`
}

// Overview lists the movies of every movie library. norm normalises a
// language code (checks.NormLang); movies whose library has no target
// language are left out. A check made for another language, one that found
// no subtitle while the scan now sees one, or one that found a subtitle the
// scan no longer sees, is dropped as stale.
func (s *Store) Overview(ctx context.Context, norm func(string) string) ([]OverviewRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT i.rating_key, i.title, i.year, i.library_key, l.title,
			l.language, l.target_language, i.subtitle_languages, COALESCE(i.scanned_at, ''),
			c.lang, c.status, c.stream_id, c.stream_title, c.reference_id, c.score, c.aligned_score, c.fit, c.checked_at
		FROM items i
		JOIN libraries l ON l.key = i.library_key
		LEFT JOIN subtitle_sync c ON c.rating_key = i.rating_key
		WHERE i.type = 'movie'
		ORDER BY i.sort_title COLLATE NOCASE, i.title COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []OverviewRow{}
	for rows.Next() {
		var r OverviewRow
		var libLang, target, subs string
		var cLang, cStatus, cTitle, cFit, cAt sql.NullString
		var cStream, cRef, cScore, cAligned sql.NullInt64
		if err := rows.Scan(&r.RatingKey, &r.Title, &r.Year, &r.LibraryKey, &r.LibraryTitle, &libLang, &target, &subs,
			&r.ScannedAt, &cLang, &cStatus, &cStream, &cTitle, &cRef, &cScore, &cAligned, &cFit, &cAt); err != nil {
			return nil, err
		}
		r.Lang = norm(target)
		if r.Lang == "" {
			r.Lang = norm(libLang)
		}
		if r.Lang == "" {
			continue
		}
		var langs []string
		_ = json.Unmarshal([]byte(subs), &langs)
		r.HasLang = slices.ContainsFunc(langs, func(l string) bool { return norm(l) == r.Lang })
		if cStatus.Valid && cLang.String == r.Lang && (cStatus.String == SyncMissing) != r.HasLang {
			r.Check = &SyncCheck{Lang: cLang.String, Status: cStatus.String, StreamID: int(cStream.Int64),
				StreamTitle: cTitle.String, ReferenceID: int(cRef.Int64), Score: int(cScore.Int64),
				AlignedScore: int(cAligned.Int64), Fit: cFit.String, CheckedAt: cAt.String}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
