package subtitles

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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
	// ReferenceLang, ReferenceKind ("embedded" or "external") and
	// ReferenceCodec (Plex's: "srt", "pgs", ...) describe the reference track;
	// empty for checks stored before they were recorded.
	ReferenceLang  string `json:"reference_lang"`
	ReferenceKind  string `json:"reference_kind"`
	ReferenceCodec string `json:"reference_codec"`
	Score          int    `json:"score"`
	AlignedScore   int    `json:"aligned_score"`
	Fit            string `json:"fit"`
	CheckedAt      string `json:"checked_at"`
}

// SaveSync stores (replaces) an item's sync check and fills CheckedAt.
func (s *Store) SaveSync(ctx context.Context, ratingKey string, c *SyncCheck) error {
	c.CheckedAt = s.stamp()
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO subtitle_sync
		(rating_key, lang, status, stream_id, stream_title, reference_id, reference_lang, reference_kind, reference_codec,
			score, aligned_score, fit, checked_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, ratingKey, c.Lang, c.Status, c.StreamID, c.StreamTitle,
		c.ReferenceID, c.ReferenceLang, c.ReferenceKind, c.ReferenceCodec, c.Score, c.AlignedScore, c.Fit, c.CheckedAt)
	return err
}

// ForgetSync drops an item's sync check (its subtitles changed).
func (s *Store) ForgetSync(ctx context.Context, ratingKey string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM subtitle_sync WHERE rating_key = ?`, ratingKey)
	return err
}

// Validate records that the item's lang subtitle, track streamID, was
// validated without a reference (source "auto" or "manual").
func (s *Store) Validate(ctx context.Context, ratingKey, lang string, streamID int, source string) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO subtitle_validated (rating_key, lang, stream_id, source, validated_at)
		VALUES (?, ?, ?, ?, ?)`, ratingKey, lang, streamID, source, s.stamp())
	return err
}

// Validated returns the item's validated track in lang (0: none) and how it was validated.
func (s *Store) Validated(ctx context.Context, ratingKey, lang string) (int, string, error) {
	var id int
	var source string
	err := s.db.QueryRowContext(ctx, `SELECT stream_id, source FROM subtitle_validated WHERE rating_key = ? AND lang = ?`,
		ratingKey, lang).Scan(&id, &source)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", nil
	}
	return id, source, err
}

// OverviewRow is a movie or an episode in the Subtitles page: whether the
// scan saw a subtitle in its library's target language, and its last sync check.
type OverviewRow struct {
	RatingKey string `json:"rating_key"`
	Type      string `json:"type"` // "movie" or "episode"
	Title     string `json:"title"`
	Year      int    `json:"year"`
	// An episode's show and season ("" and 0 for movies).
	ShowKey      string   `json:"show_key,omitempty"`
	ShowTitle    string   `json:"show_title,omitempty"`
	SeasonKey    string   `json:"season_key,omitempty"`
	SeasonIndex  int      `json:"season_index,omitempty"`
	EpisodeIndex int      `json:"episode_index,omitempty"`
	LibraryKey   string   `json:"library_key"`
	LibraryTitle string   `json:"library_title"`
	Lang         string   `json:"lang"`
	HasLang      bool     `json:"has_lang"`
	Audio        []string `json:"audio"`    // languages of the audio tracks
	Embedded     []string `json:"embedded"` // languages of the full embedded subtitle tracks
	External     []string `json:"external"` // and of the full external ones
	// Versions: one entry per file when Plex holds the item more than once (#117).
	Versions []Version `json:"versions,omitempty"`
	// Source is the kind of the track Check was scored on: "embedded",
	// "external", or "" when there is no score.
	Source    string     `json:"source"`
	ScannedAt string     `json:"scanned_at"`
	Check     *SyncCheck `json:"check"`
	// AppliedAt is when Metadatarr last uploaded a subtitle for the item ("" = never).
	AppliedAt string `json:"applied_at,omitempty"`
	// Validated is how the subtitle was validated without a reference ("auto",
	// "manual", "audio"; "" = not validated): only while the checked track is the one validated.
	Validated string `json:"validated,omitempty"`
	// IgnoredAt is when the user ignored the row's show or movie (#195; "": not ignored).
	IgnoredAt string `json:"ignored_at,omitempty"`
	// State is the row's status (a State… constant), set by SetState.
	State string `json:"state"`
	// Work is what Metadatarr is doing, or has ready, for the row (nil: nothing).
	Work *Work `json:"work,omitempty"`
	// AICheck is the ✦ AI check's final score of the checked track (#157; nil: none,
	// or made on another track).
	AICheck *AICheck `json:"ai_check,omitempty"`
}

// Row states. StateInProgress and StateReady come from Work.
const (
	StateMissing      = "missing"
	StateSkippedAudio = "skipped_audio"  // the audio is in the library language and the user skips such videos (#145)
	StateIgnored      = "ignored"        // the user ignores its show or movie for subtitles (#195)
	StateMissingAudio = "missing_audio"  // no subtitle, but the audio is in the language: a warning
	StateMissingNoRef = "missing_no_ref" // no subtitle, and no readable text track to time one against
	StateDesync       = "desync"
	StateUnchecked    = "unchecked"
	StateSynced       = "synced"
	StateNoReference  = "no_reference"
	StateValidated    = "validated" // no reference, but validated (Plex sync + character names, by hand, or made from the audio)
	StateForcedOnly   = "forced_only"
	StateError        = "error"
	StateInProgress   = "in_progress" // an AI translation or a batch-fix search is running
	StateReady        = "ready"       // a draft waits to be reviewed and applied
)

// AudioSourcePrefix starts the source of a draft made from the audio (#239).
// Its times are those of the audio, so the track uploaded from it needs no
// reference: it counts as validated (ValidatedAudio).
const AudioSourcePrefix = "AI from the audio"

// ValidatedAudio is OverviewRow.Validated for such a track.
const ValidatedAudio = "audio"

// Work kinds and states.
const (
	WorkAI      = "ai"    // an AI translation job
	WorkBatch   = "batch" // the batch fix of missing subtitles
	WorkRunning = "running"
	WorkReady   = "ready"
	WorkSkipped = "skipped" // the batch fix found nothing usable (Reason)
)

// Work is an AI job or a batch-fix result for a row.
type Work struct {
	Kind  string `json:"kind"`
	State string `json:"state"`
	JobID int64  `json:"job_id,omitempty"`
	// Step, Done and Total: a running AI job's step and its requests done.
	Step  string `json:"step,omitempty"`
	Done  int    `json:"done,omitempty"`
	Total int    `json:"total,omitempty"`
	// DraftID and Score (sync quality, -1 = unknown): a ready draft.
	DraftID string `json:"draft_id,omitempty"`
	Score   int    `json:"score"`
	// AIScore is a ready draft's AI checks score (-1 = not scored).
	AIScore int    `json:"ai_score"`
	Reason  string `json:"reason,omitempty"`
	// Until is when a batch fix paused on the download quota resumes (RFC 3339).
	Until string `json:"until,omitempty"`
	// CreatedAt is when the work started: a ready draft older than the item's
	// last applied subtitle is superseded (another draft was applied since).
	CreatedAt string `json:"created_at,omitempty"`
}

// SetState sets the row's State from its work, else from the scan and its sync check.
func (r *OverviewRow) SetState(threshold int) {
	if r.Work != nil && r.Work.State == WorkRunning {
		r.State = StateInProgress
		return
	}
	if r.Work != nil && r.Work.State == WorkReady {
		r.State = StateReady
		return
	}
	c := r.Check
	missing := StateMissing
	switch {
	case c != nil && c.Status == SyncMissing && c.Fit == FitNoReference:
		missing = StateMissingNoRef // nothing to time or check a new subtitle against
	case slices.Contains(r.Audio, r.Lang):
		missing = StateMissingAudio
	}
	switch {
	case !r.HasLang && (c == nil || c.Status == SyncMissing):
		r.State = missing
	case c == nil:
		r.State = StateUnchecked
	case c.Status == SyncChecked && c.Score < threshold:
		r.State = StateDesync
	case c.Status == SyncChecked:
		r.State = StateSynced
	case c.Status == SyncMissing:
		r.State = missing
	case c.Status == SyncError:
		r.State = StateError
	case c.Status == SyncNoReference && r.Validated != "":
		r.State = StateValidated
	case c.Status == SyncNoReference:
		r.State = StateNoReference
	default:
		r.State = StateForcedOnly
	}
}

// SkipAudio marks the row skipped when its audio is in the library language
// and it would otherwise be on the To do list (no subtitle, out of sync, not
// measured, or measure failed). A subtitle already in sync, validated or
// forced-only keeps its state, and so does a row with work in flight or a
// draft waiting (#145).
func (r *OverviewRow) SkipAudio() {
	switch r.State {
	case StateMissing, StateMissingAudio, StateMissingNoRef, StateDesync, StateUnchecked, StateError:
		if slices.Contains(r.Audio, r.Lang) {
			r.State = StateSkippedAudio
		}
	}
}

// Owner is the rating key an ignore is set on: an episode's show, else the item itself.
func (r *OverviewRow) Owner() string {
	if r.ShowKey != "" {
		return r.ShowKey
	}
	return r.RatingKey
}

// Ignore marks the row ignored (#195), whatever its subtitle state, except
// work in flight: a running job or a draft waiting for review keeps its state.
func (r *OverviewRow) Ignore(at string) {
	r.IgnoredAt = at
	if r.State != StateInProgress && r.State != StateReady {
		r.State = StateIgnored
	}
}

// NeedsMeasure tells whether the background sync measure should read the row:
// a subtitle never measured, or none and not yet known whether a new one has a reference.
func (r *OverviewRow) NeedsMeasure() bool {
	missing := r.State == StateMissing || r.State == StateMissingAudio
	return r.State == StateUnchecked ||
		(missing && (r.Check == nil || (r.Check.ReferenceKind == "" && r.Check.Fit != FitNoReference)))
}

// UnsavedDrafts lists the ids of the drafts not uploaded to Plex yet.
func (s *Store) UnsavedDrafts(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM subtitle_drafts WHERE saved_at = ''`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// Overview lists the movies and episodes of every library, episodes by show,
// season and number. norm normalises a
// language code (checks.NormLang); items whose library has no target
// language are left out. A check made for another language, one that found
// no subtitle while the scan now sees one, or one that found a subtitle the
// scan no longer sees, is dropped as stale.
func (s *Store) Overview(ctx context.Context, norm func(string) string) ([]OverviewRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT i.rating_key, i.type, i.title, i.year, i.library_key, l.title,
			COALESCE(gp.rating_key, ''), COALESCE(gp.title, ''), COALESCE(p.rating_key, ''), i.season_index, i.episode_index,
			l.language, l.target_language, i.subtitle_languages, i.audio_languages, i.subtitle_embedded, i.subtitle_external, i.versions, COALESCE(i.scanned_at, ''),
			c.lang, c.status, c.stream_id, c.stream_title, c.reference_id, c.reference_lang, c.reference_kind, c.reference_codec, c.score, c.aligned_score, c.fit, c.checked_at,
			(SELECT COALESCE(MAX(d.saved_at), '') FROM subtitle_drafts d WHERE d.rating_key = i.rating_key),
			COALESCE(v.lang, ''), COALESCE(v.stream_id, 0), COALESCE(v.source, ''),
			EXISTS (SELECT 1 FROM subtitle_drafts d WHERE d.rating_key = i.rating_key AND d.lang = c.lang
				AND c.stream_id > 0 AND d.plex_stream_id = c.stream_id AND d.saved_at != '' AND instr(d.source, ?) = 1)
		FROM items i
		JOIN libraries l ON l.key = i.library_key
		LEFT JOIN items p ON i.type = 'episode' AND p.rating_key = i.parent_key
		LEFT JOIN items gp ON gp.rating_key = p.parent_key
		LEFT JOIN subtitle_sync c ON c.rating_key = i.rating_key
		LEFT JOIN subtitle_validated v ON v.rating_key = i.rating_key
		WHERE i.type IN ('movie', 'episode')
		ORDER BY COALESCE(gp.sort_title, i.sort_title) COLLATE NOCASE, COALESCE(gp.title, i.title) COLLATE NOCASE,
			i.season_index, i.episode_index, i.title COLLATE NOCASE`, AudioSourcePrefix)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []OverviewRow{}
	for rows.Next() {
		var r OverviewRow
		var libLang, target, subs, audio, embedded, external, versions, vLang, vSource string
		var vStream int
		var fromAudio bool
		var cLang, cStatus, cTitle, cFit, cAt, cRefLang, cRefKind, cRefCodec sql.NullString
		var cStream, cRef, cScore, cAligned sql.NullInt64
		if err := rows.Scan(&r.RatingKey, &r.Type, &r.Title, &r.Year, &r.LibraryKey, &r.LibraryTitle,
			&r.ShowKey, &r.ShowTitle, &r.SeasonKey, &r.SeasonIndex, &r.EpisodeIndex, &libLang, &target, &subs, &audio, &embedded, &external, &versions,
			&r.ScannedAt, &cLang, &cStatus, &cStream, &cTitle, &cRef, &cRefLang, &cRefKind, &cRefCodec, &cScore, &cAligned, &cFit, &cAt, &r.AppliedAt,
			&vLang, &vStream, &vSource, &fromAudio); err != nil {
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
		if versions != "" && versions != "[]" {
			_ = json.Unmarshal([]byte(versions), &r.Versions)
			for i := range r.Versions {
				for j, l := range r.Versions[i].External {
					r.Versions[i].External[j] = norm(l)
				}
				r.Versions[i].Embedded = normList(toJSONList(r.Versions[i].Embedded), norm)
			}
		}
		if cStatus.Valid && cLang.String == r.Lang && (cStatus.String == SyncMissing) != r.HasLang {
			r.Check = &SyncCheck{Lang: cLang.String, Status: cStatus.String, StreamID: int(cStream.Int64),
				StreamTitle: cTitle.String, ReferenceID: int(cRef.Int64),
				ReferenceLang: cRefLang.String, ReferenceKind: cRefKind.String, ReferenceCodec: cRefCodec.String, Score: int(cScore.Int64),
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
		if r.Check != nil && r.Check.Status == SyncNoReference && vLang == r.Lang && vStream == r.Check.StreamID {
			r.Validated = vSource
		}
		if r.Check != nil && r.Check.Status == SyncNoReference && r.Validated == "" && fromAudio {
			r.Validated = ValidatedAudio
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

// Version is one file of an item Plex holds more than once (#117), as the scan records it.
type Version struct {
	Resolution string   `json:"resolution"`
	External   []string `json:"external"` // languages, once per external track
	Embedded   []string `json:"embedded"`
}

func toJSONList(l []string) string {
	b, _ := json.Marshal(l)
	return string(b)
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
