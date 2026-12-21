package subtitles

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// ErrDraftNotFound is returned for an unknown draft (or one of another item).
var ErrDraftNotFound = errors.New("subtitle draft not found")

// Draft is a subtitle being aligned and edited in the studio.
type Draft struct {
	ID           string `json:"id"`
	RatingKey    string `json:"rating_key"`
	Lang         string `json:"lang"`
	Source       string `json:"source"`
	ReferenceID  int    `json:"reference_id"`
	Reference    []Cue  `json:"reference"`
	Raw          []Cue  `json:"raw"`
	Cues         []Cue  `json:"cues"`
	Fit          Fit    `json:"fit"`
	PlexStreamID int    `json:"plex_stream_id"`
	// RawStreamID is the stream Plex downloaded for a draft from its own
	// subtitle search (0 otherwise); it stays in Plex until deleted (#113).
	RawStreamID int `json:"raw_stream_id"`
	// FilmMS is the film's length (ms) for a draft with no reference: it is
	// checked against it instead (CheckLength); 0 = unknown.
	FilmMS int `json:"film_ms"`
	// AIMismatches are the cue texts the AI match check said don't mean what
	// the reference says (#20); AICheckedAt is when it ran ("" = never).
	AIMismatches []string `json:"ai_mismatches"`
	AICheckedAt  string   `json:"ai_checked_at"`
	SavedAt      string   `json:"saved_at"`
	// Origin (#100): who wrote it to Plex (WrittenByYou, WrittenByAIChecks),
	// its AI checks score (-1: none) and when you marked it checked.
	WrittenBy string `json:"written_by"`
	AIScore   int    `json:"ai_score"`
	CheckedAt string `json:"checked_at"`
	// The AI fix of the doubtful lines (#155): its changes, cost and model
	// ("" = never run).
	AIFixes    []Fix   `json:"ai_fixes"`
	AIFixCost  float64 `json:"ai_fix_cost"`
	AIFixModel string  `json:"ai_fix_model"`
	CreatedAt  string  `json:"created_at"`
	UpdatedAt  string  `json:"updated_at"`
}

// Store keeps drafts in SQLite.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// NewStore returns a draft store on db (migrated by internal/store).
func NewStore(db *sql.DB) *Store { return &Store{db: db, now: time.Now} }

func (s *Store) stamp() string { return s.now().UTC().Format(time.RFC3339) }

// Create stores a new draft and fills its ID and timestamps.
func (s *Store) Create(ctx context.Context, d *Draft) error {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	d.ID, d.CreatedAt, d.UpdatedAt = hex.EncodeToString(b), s.stamp(), s.stamp()
	if d.AIMismatches == nil {
		d.AIMismatches = []string{}
	}
	if d.AIFixes == nil {
		d.AIFixes = []Fix{}
	}
	ref, raw, cues, fit := mustJSON(d.Reference), mustJSON(d.Raw), mustJSON(d.Cues), mustJSON(d.Fit)
	_, err := s.db.ExecContext(ctx, `INSERT INTO subtitle_drafts
		(id, rating_key, lang, source, reference_id, reference, raw, cues, fit, raw_stream_id, film_ms, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.ID, d.RatingKey, d.Lang, d.Source, d.ReferenceID, ref, raw, cues, fit, d.RawStreamID, d.FilmMS, d.CreatedAt, d.UpdatedAt)
	return err
}

const draftCols = `id, rating_key, lang, source, reference_id, reference, raw, cues, fit, plex_stream_id, raw_stream_id, film_ms,
	ai_mismatches, ai_checked_at, saved_at, created_at, updated_at, written_by, ai_score, checked_at, ai_fixes, ai_fix_cost, ai_fix_model`

func scanDraft(row interface{ Scan(...any) error }, withCues bool) (Draft, error) {
	var d Draft
	var ref, raw, cues, fit, mismatches, fixes string
	if err := row.Scan(&d.ID, &d.RatingKey, &d.Lang, &d.Source, &d.ReferenceID, &ref, &raw, &cues, &fit,
		&d.PlexStreamID, &d.RawStreamID, &d.FilmMS, &mismatches, &d.AICheckedAt, &d.SavedAt, &d.CreatedAt, &d.UpdatedAt,
		&d.WrittenBy, &d.AIScore, &d.CheckedAt, &fixes, &d.AIFixCost, &d.AIFixModel); err != nil {
		return d, err
	}
	err := errors.Join(json.Unmarshal([]byte(fit), &d.Fit), json.Unmarshal([]byte(mismatches), &d.AIMismatches),
		json.Unmarshal([]byte(fixes), &d.AIFixes))
	if withCues {
		err = errors.Join(err, json.Unmarshal([]byte(ref), &d.Reference), json.Unmarshal([]byte(raw), &d.Raw),
			json.Unmarshal([]byte(cues), &d.Cues))
	}
	return d, err
}

// Get returns one of an item's drafts.
func (s *Store) Get(ctx context.Context, ratingKey, id string) (Draft, error) {
	d, err := scanDraft(s.db.QueryRowContext(ctx,
		`SELECT `+draftCols+` FROM subtitle_drafts WHERE id = ? AND rating_key = ?`, id, ratingKey), true)
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrDraftNotFound
	}
	return d, err
}

// List returns an item's drafts for a language ("" = all), newest first, without cues.
func (s *Store) List(ctx context.Context, ratingKey, lang string) ([]Draft, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+draftCols+` FROM subtitle_drafts
		WHERE rating_key = ? AND ? IN ('', lang) ORDER BY updated_at DESC, id`, ratingKey, lang)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Draft{}
	for rows.Next() {
		d, err := scanDraft(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Update saves a draft's reference, cues and fit.
func (s *Store) Update(ctx context.Context, d *Draft) error {
	d.UpdatedAt = s.stamp()
	res, err := s.db.ExecContext(ctx, `UPDATE subtitle_drafts SET reference_id = ?, reference = ?, cues = ?, fit = ?, updated_at = ?
		WHERE id = ? AND rating_key = ?`, d.ReferenceID, mustJSON(d.Reference), mustJSON(d.Cues), mustJSON(d.Fit), d.UpdatedAt, d.ID, d.RatingKey)
	return affected(res, err)
}

// SaveFixes stores the draft's cues with its AI fixes, their cost and model (#155).
func (s *Store) SaveFixes(ctx context.Context, d *Draft) error {
	d.UpdatedAt = s.stamp()
	if d.AIFixes == nil {
		d.AIFixes = []Fix{}
	}
	res, err := s.db.ExecContext(ctx, `UPDATE subtitle_drafts SET cues = ?, ai_fixes = ?, ai_fix_cost = ?, ai_fix_model = ?, updated_at = ?
		WHERE id = ? AND rating_key = ?`, mustJSON(d.Cues), mustJSON(d.AIFixes), d.AIFixCost, d.AIFixModel, d.UpdatedAt, d.ID, d.RatingKey)
	return affected(res, err)
}

// SaveMatch records the AI match check's mismatched cue texts.
func (s *Store) SaveMatch(ctx context.Context, d *Draft, mismatches []string) error {
	d.AIMismatches, d.AICheckedAt = mismatches, s.stamp()
	res, err := s.db.ExecContext(ctx, `UPDATE subtitle_drafts SET ai_mismatches = ?, ai_checked_at = ? WHERE id = ? AND rating_key = ?`,
		mustJSON(mismatches), d.AICheckedAt, d.ID, d.RatingKey)
	return affected(res, err)
}

// Who wrote a draft to Plex (#100).
const (
	WrittenByYou      = "you"
	WrittenByAIChecks = "ai_checks"
)

// MarkSaved records the Plex stream a draft was uploaded as, who wrote it and
// its AI checks score (-1: none). A draft you save counts as checked by you.
func (s *Store) MarkSaved(ctx context.Context, d *Draft, streamID int, by string, aiScore int) error {
	d.PlexStreamID, d.SavedAt, d.WrittenBy, d.AIScore, d.CheckedAt = streamID, s.stamp(), by, aiScore, ""
	if by == WrittenByYou {
		d.CheckedAt = d.SavedAt
	}
	res, err := s.db.ExecContext(ctx, `UPDATE subtitle_drafts SET plex_stream_id = ?, saved_at = ?, written_by = ?, ai_score = ?, checked_at = ?
		WHERE id = ? AND rating_key = ?`, streamID, d.SavedAt, by, aiScore, d.CheckedAt, d.ID, d.RatingKey)
	return affected(res, err)
}

// SetAIScore stores a draft's AI checks score (-1: none) before it is written (#158).
func (s *Store) SetAIScore(ctx context.Context, d *Draft, score int) error {
	d.AIScore = score
	res, err := s.db.ExecContext(ctx, `UPDATE subtitle_drafts SET ai_score = ? WHERE id = ? AND rating_key = ?`, score, d.ID, d.RatingKey)
	return affected(res, err)
}

// MarkChecked records that you kept a track written without a review.
func (s *Store) MarkChecked(ctx context.Context, d *Draft) error {
	d.CheckedAt = s.stamp()
	res, err := s.db.ExecContext(ctx, `UPDATE subtitle_drafts SET checked_at = ? WHERE id = ? AND rating_key = ?`, d.CheckedAt, d.ID, d.RatingKey)
	return affected(res, err)
}

// Delete discards a draft.
func (s *Store) Delete(ctx context.Context, ratingKey, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM subtitle_drafts WHERE id = ? AND rating_key = ?`, id, ratingKey)
	return affected(res, err)
}

func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrDraftNotFound
	}
	return nil
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v) // cues and fits always marshal
	return string(b)
}

// Embedded returns the cached cues of a track read out of a media part
// (ok false when it was never read, or the part's file changed).
func (s *Store) Embedded(ctx context.Context, partKey string, index int) ([]Cue, bool, error) {
	var cues string
	err := s.db.QueryRowContext(ctx, `SELECT cues FROM embedded_subtitles WHERE part_key = ? AND track_index = ?`,
		partKey, index).Scan(&cues)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	} else if err != nil {
		return nil, false, err
	}
	var c []Cue
	return c, true, json.Unmarshal([]byte(cues), &c)
}

// SaveEmbedded caches the cues read out of a media part's track.
func (s *Store) SaveEmbedded(ctx context.Context, partKey string, index int, cues []Cue) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO embedded_subtitles (part_key, track_index, cues, read_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (part_key, track_index) DO UPDATE SET cues = excluded.cues, read_at = excluded.read_at`,
		partKey, index, mustJSON(cues), s.stamp())
	return err
}

// DraftState is what became of a draft: written to Plex (SavedAt set, by
// WrittenBy with AIScore) or still waiting for a review.
type DraftState struct {
	SavedAt   string
	WrittenBy string
	AIScore   int
}

// DraftStates answers the state of each draft among ids that still exists
// (a missing id was discarded).
func (s *Store) DraftStates(ctx context.Context, ids []string) (map[string]DraftState, error) {
	out := map[string]DraftState{}
	for len(ids) > 0 {
		n := min(len(ids), 500)
		args := make([]any, n)
		for i, id := range ids[:n] {
			args[i] = id
		}
		rows, err := s.db.QueryContext(ctx, `SELECT id, saved_at, written_by, ai_score FROM subtitle_drafts WHERE id IN (?`+
			strings.Repeat(", ?", n-1)+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			var st DraftState
			if err := rows.Scan(&id, &st.SavedAt, &st.WrittenBy, &st.AIScore); err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[id] = st
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return nil, err
		}
		ids = ids[n:]
	}
	return out, nil
}
