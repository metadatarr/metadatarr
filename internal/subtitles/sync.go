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

// FitNoReference is the Fit of a SyncMissing check when the item has no
// readable track to time a new subtitle against (e.g. only image subtitles).
// A SyncMissing check with a reference has ReferenceLang and ReferenceKind set.
const FitNoReference = "no_reference"

// FitEmbedded is the Fit of a check on an embedded target-language subtitle:
// it is muxed with the video, so it counts as 100 % in sync without a read.
const FitEmbedded = "embedded"

// EmbeddedCheck is the check of an item whose target-language subtitle is embedded.
func EmbeddedCheck(lang string, streamID int, title string) SyncCheck {
	return SyncCheck{Lang: lang, Status: SyncChecked, StreamID: streamID, StreamTitle: title,
		Score: 100, AlignedScore: 100, Fit: FitEmbedded}
}

// SyncCheck is the last sync check of an item's target-language subtitle.
type SyncCheck struct {
	Lang        string `json:"lang"`
	Status      string `json:"status"`
	StreamID    int    `json:"stream_id"`
	StreamTitle string `json:"stream_title"`
	ReferenceID int    `json:"reference_id"`
	// ReferenceLang and ReferenceKind ("embedded" or "external") describe the
	// reference track; empty for checks stored before they were recorded.
	ReferenceLang string `json:"reference_lang"`
	ReferenceKind string `json:"reference_kind"`
	Score         int    `json:"score"`
	AlignedScore  int    `json:"aligned_score"`
	Fit           string `json:"fit"`
	CheckedAt     string `json:"checked_at"`
}

// SaveSync stores (replaces) an item's sync check and fills CheckedAt.
func (s *Store) SaveSync(ctx context.Context, ratingKey string, c *SyncCheck) error {
	c.CheckedAt = s.stamp()
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO subtitle_sync
		(rating_key, lang, status, stream_id, stream_title, reference_id, reference_lang, reference_kind,
			score, aligned_score, fit, checked_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, ratingKey, c.Lang, c.Status, c.StreamID, c.StreamTitle,
		c.ReferenceID, c.ReferenceLang, c.ReferenceKind, c.Score, c.AlignedScore, c.Fit, c.CheckedAt)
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
	RatingKey    string   `json:"rating_key"`
	Title        string   `json:"title"`
	Year         int      `json:"year"`
	LibraryKey   string   `json:"library_key"`
	LibraryTitle string   `json:"library_title"`
	Lang         string   `json:"lang"`
	HasLang      bool     `json:"has_lang"`
	Audio        []string `json:"audio"`    // languages of the audio tracks
	Embedded     []string `json:"embedded"` // languages of the full embedded subtitle tracks
	External     []string `json:"external"` // and of the full external ones
	// Source is the kind of the track Check was scored on: "embedded",
	// "external", or "" when there is no score.
	Source    string     `json:"source"`
	ScannedAt string     `json:"scanned_at"`
	Check     *SyncCheck `json:"check"`
}

// Overview lists the movies of every movie library. norm normalises a
// language code (checks.NormLang); movies whose library has no target
// language are left out. A check made for another language, one that found
// no subtitle while the scan now sees one, or one that found a subtitle the
// scan no longer sees, is dropped as stale.
func (s *Store) Overview(ctx context.Context, norm func(string) string) ([]OverviewRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT i.rating_key, i.title, i.year, i.library_key, l.title,
			l.language, l.target_language, i.subtitle_languages, i.audio_languages, i.subtitle_embedded, i.subtitle_external, COALESCE(i.scanned_at, ''),
			c.lang, c.status, c.stream_id, c.stream_title, c.reference_id, c.reference_lang, c.reference_kind, c.score, c.aligned_score, c.fit, c.checked_at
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
		var libLang, target, subs, audio, embedded, external string
		var cLang, cStatus, cTitle, cFit, cAt, cRefLang, cRefKind sql.NullString
		var cStream, cRef, cScore, cAligned sql.NullInt64
		if err := rows.Scan(&r.RatingKey, &r.Title, &r.Year, &r.LibraryKey, &r.LibraryTitle, &libLang, &target, &subs, &audio, &embedded, &external,
			&r.ScannedAt, &cLang, &cStatus, &cStream, &cTitle, &cRef, &cRefLang, &cRefKind, &cScore, &cAligned, &cFit, &cAt); err != nil {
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
		r.Audio, r.Embedded, r.External = normList(audio, norm), normList(embedded, norm), normList(external, norm)
		if cStatus.Valid && cLang.String == r.Lang && (cStatus.String == SyncMissing) != r.HasLang {
			r.Check = &SyncCheck{Lang: cLang.String, Status: cStatus.String, StreamID: int(cStream.Int64),
				StreamTitle: cTitle.String, ReferenceID: int(cRef.Int64),
				ReferenceLang: cRefLang.String, ReferenceKind: cRefKind.String, Score: int(cScore.Int64),
				AlignedScore: int(cAligned.Int64), Fit: cFit.String, CheckedAt: cAt.String}
		}
		// The scan's track kinds win over a stored check: an embedded track
		// scores 100 % unchecked, and an embedded check it no longer sees is stale
		// (items scanned before the kinds were recorded have none: keep their check).
		switch embedded := slices.Contains(r.Embedded, r.Lang); {
		case embedded && (r.Check == nil || r.Check.Fit != FitEmbedded):
			c := EmbeddedCheck(r.Lang, 0, "")
			r.Check = &c
		case !embedded && r.Check != nil && r.Check.Fit == FitEmbedded && len(r.Embedded)+len(r.External) > 0:
			r.Check = nil
		}
		if r.Check != nil && r.Check.Status == SyncChecked {
			r.Source = "external"
			if r.Check.Fit == FitEmbedded {
				r.Source = "embedded"
			}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// normList decodes a JSON list of language codes, normalised, deduplicated and sorted.
func normList(raw string, norm func(string) string) []string {
	var in []string
	_ = json.Unmarshal([]byte(raw), &in)
	out := []string{}
	for _, l := range in {
		if l = norm(l); l != "" && !slices.Contains(out, l) {
			out = append(out, l)
		}
	}
	slices.Sort(out)
	return out
}
