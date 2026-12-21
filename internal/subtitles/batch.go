package subtitles

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// Batch fix of missing subtitles (#38): states of the job and of its items.
const (
	BatchRunning = "running"
	BatchPaused  = "paused" // OpenSubtitles.com quota used up, until PausedUntil
	BatchDone    = "done"

	BatchPending = "pending"
	BatchReady   = "ready"   // a draft at or above the sync threshold
	BatchPoor    = "poor"    // the best draft is below it
	BatchSkipped = "skipped" // Reason says why
	BatchKept    = "kept"    // Plex search: the file Plex downloaded is in sync and stays on the item (#65)
	BatchWritten = "written" // Download with AI checks: scored AutoWriteScore or more, uploaded with no review (#94)
)

// Batch sources: where an item's candidates come from.
const (
	BatchFromOpenSubtitles = "opensubtitles"
	BatchFromPlex          = "plex"

	// Batch modes (#94): every file waits for review, or the AI checks decide.
	BatchManual   = "manual"
	BatchAIChecks = "ai_checks"
)

// BatchItem is one movie or episode of the batch, with its best draft.
type BatchItem struct {
	RatingKey string `json:"rating_key"`
	Lang      string `json:"lang"`
	Status    string `json:"status"`
	Reason    string `json:"reason"`
	DraftID   string `json:"draft_id"` // "" once rejected
	Release   string `json:"release"`
	Score     int    `json:"score"`
	Tried     int    `json:"tried"`
	// The AI check of the draft (AIScore -1: not checked), Download with AI checks only.
	AIScore   int    `json:"ai_score"`
	AIVerdict string `json:"ai_verdict"`
	AIReason  string `json:"ai_reason"`
	// SavedAt is when the draft was uploaded to Plex ("" = not yet).
	SavedAt string `json:"saved_at"`
	// Step says what the job is doing on the item now ("" when not running on it, #174).
	Step string `json:"step"`
	// Searched says where and how it was searched ("Plex: 9 · OpenSubtitles.com: 49, by the file name").
	Searched string `json:"searched"`
	// ResultCount is len(Results); GetBatch fills only it, BatchResults the list.
	ResultCount int           `json:"result_count"`
	Results     []BatchResult `json:"results,omitempty"`
	// From the scan.
	Type         string `json:"type"`
	Title        string `json:"title"`
	Year         int    `json:"year"`
	ShowTitle    string `json:"show_title,omitempty"`
	SeasonIndex  int    `json:"season_index,omitempty"`
	EpisodeIndex int    `json:"episode_index,omitempty"`
}

// Outcomes of a search result in a batch item (#174).
const (
	ResultNotTried = "not_tried" // Why says why (names another show, a good one was found first…)
	ResultFailed   = "failed"    // could not be downloaded or read
	ResultTried    = "tried"     // downloaded and re-timed, Score; not the best
	ResultRejected = "rejected"  // the AI check says it is for another film or episode
	ResultBest     = "best"      // the item's draft
	ResultKept     = "kept"      // Plex's copy in sync, kept on the item
	ResultWritten  = "written"   // uploaded to Plex by the AI checks
)

// BatchResult is one search result of a batch item and what happened to it.
type BatchResult struct {
	Source  string `json:"source"`
	ID      string `json:"id"`
	Release string `json:"release"`
	Outcome string `json:"outcome"`
	Why     string `json:"why,omitempty"`
	Score   int    `json:"score"` // sync %, once tried
}

// Batch is the current job ("" State: none).
type Batch struct {
	State       string      `json:"state"`
	Source      string      `json:"source"`
	Mode        string      `json:"mode"`
	AIFix       bool        `json:"ai_fix"` // fix each draft's doubtful lines with AI (#155)
	PausedUntil string      `json:"paused_until"`
	StartedAt   string      `json:"started_at"`
	Items       []BatchItem `json:"items"`
}

// StartBatch replaces the batch with items (RatingKey and Lang), all pending,
// searched on source (BatchFromOpenSubtitles or BatchFromPlex).
func (s *Store) StartBatch(ctx context.Context, items []BatchItem, source, mode string, aiFix bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM subtitle_batch_items`); err != nil {
		return err
	}
	for i, it := range items {
		if _, err := tx.ExecContext(ctx, `INSERT INTO subtitle_batch_items (rating_key, position, lang) VALUES (?, ?, ?)`,
			it.RatingKey, i, it.Lang); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO subtitle_batch (id, state, source, mode, ai_fix, started_at) VALUES (1, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET state = excluded.state, source = excluded.source, mode = excluded.mode,
			ai_fix = excluded.ai_fix, paused_until = '', started_at = excluded.started_at`,
		BatchRunning, source, cmp.Or(mode, BatchManual), aiFix, s.stamp()); err != nil {
		return err
	}
	return tx.Commit()
}

// GetBatch returns the job and its items in order.
func (s *Store) GetBatch(ctx context.Context) (Batch, error) {
	b := Batch{Items: []BatchItem{}}
	err := s.db.QueryRowContext(ctx, `SELECT state, source, mode, ai_fix, paused_until, started_at FROM subtitle_batch WHERE id = 1`).
		Scan(&b.State, &b.Source, &b.Mode, &b.AIFix, &b.PausedUntil, &b.StartedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return b, nil
	} else if err != nil {
		return b, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT b.rating_key, b.lang, b.status, b.reason, COALESCE(d.id, ''), b.release, b.score, b.tried,
			b.ai_score, b.ai_verdict, b.ai_reason, COALESCE(d.saved_at, ''), b.step, b.searched, json_array_length(b.results), i.type, i.title, i.year, COALESCE(gp.title, ''), i.season_index, i.episode_index
		FROM subtitle_batch_items b
		JOIN items i ON i.rating_key = b.rating_key
		LEFT JOIN items p ON i.type = 'episode' AND p.rating_key = i.parent_key
		LEFT JOIN items gp ON gp.rating_key = p.parent_key
		LEFT JOIN subtitle_drafts d ON d.id = b.draft_id
		ORDER BY b.position`)
	if err != nil {
		return b, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var it BatchItem
		if err := rows.Scan(&it.RatingKey, &it.Lang, &it.Status, &it.Reason, &it.DraftID, &it.Release, &it.Score, &it.Tried,
			&it.AIScore, &it.AIVerdict, &it.AIReason, &it.SavedAt, &it.Step, &it.Searched, &it.ResultCount, &it.Type, &it.Title, &it.Year, &it.ShowTitle, &it.SeasonIndex, &it.EpisodeIndex); err != nil {
			return b, err
		}
		b.Items = append(b.Items, it)
	}
	return b, rows.Err()
}

// SetBatchState sets the job's state (pausedUntil only for BatchPaused).
func (s *Store) SetBatchState(ctx context.Context, state, pausedUntil string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE subtitle_batch SET state = ?, paused_until = ? WHERE id = 1`, state, pausedUntil)
	return err
}

// NextBatchItem returns the first pending item (ok false when none is left).
func (s *Store) NextBatchItem(ctx context.Context) (BatchItem, bool, error) {
	var it BatchItem
	var results string
	err := s.db.QueryRowContext(ctx, `SELECT rating_key, lang, status, reason, draft_id, release, score, tried, ai_score, ai_verdict, ai_reason,
			searched, results
		FROM subtitle_batch_items WHERE status = ? ORDER BY position LIMIT 1`, BatchPending).
		Scan(&it.RatingKey, &it.Lang, &it.Status, &it.Reason, &it.DraftID, &it.Release, &it.Score, &it.Tried,
			&it.AIScore, &it.AIVerdict, &it.AIReason, &it.Searched, &results)
	if errors.Is(err, sql.ErrNoRows) {
		return it, false, nil
	} else if err != nil {
		return it, false, err
	}
	_ = json.Unmarshal([]byte(results), &it.Results) // kept across a pause; unreadable: searched again
	it.ResultCount = len(it.Results)
	return it, true, nil
}

// UpdateBatchItem stores an item's progress, its step and its results.
func (s *Store) UpdateBatchItem(ctx context.Context, it BatchItem) error {
	if it.Results == nil {
		it.Results = []BatchResult{}
	}
	results, err := json.Marshal(it.Results)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE subtitle_batch_items SET status = ?, reason = ?, draft_id = ?, release = ?, score = ?, tried = ?,
		ai_score = ?, ai_verdict = ?, ai_reason = ?, step = ?, searched = ?, results = ? WHERE rating_key = ?`,
		it.Status, it.Reason, it.DraftID, it.Release, it.Score, it.Tried, it.AIScore, it.AIVerdict, it.AIReason,
		it.Step, it.Searched, string(results), it.RatingKey)
	return err
}

// SetBatchStep stores what the job is doing on an item now.
func (s *Store) SetBatchStep(ctx context.Context, ratingKey, step string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE subtitle_batch_items SET step = ? WHERE rating_key = ?`, step, ratingKey)
	return err
}

// BatchResults returns an item's search results ("" status: not in the batch).
func (s *Store) BatchResults(ctx context.Context, ratingKey string) (BatchItem, error) {
	var it BatchItem
	var results string
	err := s.db.QueryRowContext(ctx, `SELECT rating_key, lang, status, searched, results FROM subtitle_batch_items WHERE rating_key = ?`, ratingKey).
		Scan(&it.RatingKey, &it.Lang, &it.Status, &it.Searched, &results)
	if errors.Is(err, sql.ErrNoRows) {
		return it, nil
	} else if err != nil {
		return it, err
	}
	it.Results = []BatchResult{}
	err = json.Unmarshal([]byte(results), &it.Results)
	it.ResultCount = len(it.Results)
	return it, err
}

// RetryBatchItems puts the skipped items among keys back in the queue; it
// returns how many. The caller sets the job running.
func (s *Store) RetryBatchItems(ctx context.Context, keys []string) (int, error) {
	n := 0
	for _, k := range keys {
		res, err := s.db.ExecContext(ctx, `UPDATE subtitle_batch_items SET status = ?, reason = '', tried = 0, ai_score = -1, ai_verdict = '', ai_reason = '',
			step = '', searched = '', results = '[]'
			WHERE rating_key = ? AND status = ?`, BatchPending, k, BatchSkipped)
		if err != nil {
			return n, err
		}
		if c, _ := res.RowsAffected(); c > 0 {
			n++
		}
	}
	return n, nil
}

// ClearBatch drops the job and its list (the drafts stay).
func (s *Store) ClearBatch(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM subtitle_batch`); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM subtitle_batch_items`)
	return err
}
