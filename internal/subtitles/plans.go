package subtitles

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// The AI translation plan kept on the server (#222) and the reference reads
// it prices from. The server package decides what a price is; this file only
// keeps what it writes down.

// Plan states.
const (
	PlanPricing  = "pricing"
	PlanPriced   = "priced"
	PlanStarting = "starting"
	PlanStarted  = "started"
)

// Plan item statuses.
const (
	ItemPending = "pending"
	ItemPriced  = "priced"
	ItemPGS     = "pgs"
	ItemSkipped = "skipped"
	ItemStarted = "started"
	ItemFailed  = "failed"
)

// PlanStart is the Start a plan was given.
type PlanStart struct {
	ReviewAll bool    `json:"review_all"`
	ReadPGS   bool    `json:"read_pgs"`
	Limit     float64 `json:"limit"`          // start when priced, if the total stays at or under it (0: no limit)
	Over      float64 `json:"over,omitempty"` // the total that went over the limit: the plan waits for a new Start
}

// Plan is one AI translation plan.
type Plan struct {
	ID        string
	Lang      string
	Sig       string
	State     string
	Overrides map[string]int64
	Start     *PlanStart
	CreatedAt string
	UpdatedAt string
	PricedAt  string
	StartedAt string
}

// PlanItem is one item of a plan with what became of it.
type PlanItem struct {
	RatingKey string
	Label     string
	Status    string
	Result    json.RawMessage
	Error     string
}

// RefRead returns the kept reference cues of an item for a target language
// when they were read from that stream, less than 30 days ago.
func (s *Store) RefRead(ctx context.Context, key, lang string, streamID int) ([]Cue, bool, error) {
	var cues string
	err := s.db.QueryRowContext(ctx, `SELECT cues FROM ref_reads WHERE rating_key = ? AND lang = ? AND stream_id = ? AND read_at >= ?`,
		key, lang, streamID, s.now().UTC().Add(-30*24*time.Hour).Format(time.RFC3339)).Scan(&cues)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	} else if err != nil {
		return nil, false, err
	}
	var c []Cue
	return c, true, json.Unmarshal([]byte(cues), &c)
}

// SaveRefRead keeps the reference cues read for an item and language.
func (s *Store) SaveRefRead(ctx context.Context, key, lang string, streamID int, cues []Cue) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO ref_reads (rating_key, lang, stream_id, cues, read_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (rating_key, lang) DO UPDATE SET stream_id = excluded.stream_id, cues = excluded.cues, read_at = excluded.read_at`,
		key, lang, streamID, mustJSON(cues), s.stamp())
	return err
}

// PruneRefReads drops the reads older than 30 days.
func (s *Store) PruneRefReads(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM ref_reads WHERE read_at < ?`, s.now().UTC().Add(-30*24*time.Hour).Format(time.RFC3339))
	return err
}

// CreatePlan stores a pricing plan with its items (all pending).
func (s *Store) CreatePlan(ctx context.Context, p Plan, items []PlanItem) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := s.stamp()
	if _, err := tx.ExecContext(ctx, `INSERT INTO translate_plans (id, lang, sig, state, overrides, created_at, updated_at) VALUES (?, ?, ?, ?, '{}', ?, ?)`,
		p.ID, p.Lang, p.Sig, PlanPricing, now, now); err != nil {
		return err
	}
	for i, it := range items {
		if _, err := tx.ExecContext(ctx, `INSERT INTO translate_plan_items (plan_id, rating_key, pos, label) VALUES (?, ?, ?, ?)`,
			p.ID, it.RatingKey, i, it.Label); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const planCols = `id, lang, sig, state, overrides, start_opts, created_at, updated_at, priced_at, started_at`

func scanPlan(row interface{ Scan(...any) error }) (Plan, error) {
	var p Plan
	var over, start string
	if err := row.Scan(&p.ID, &p.Lang, &p.Sig, &p.State, &over, &start, &p.CreatedAt, &p.UpdatedAt, &p.PricedAt, &p.StartedAt); err != nil {
		return p, err
	}
	p.Overrides = map[string]int64{}
	_ = json.Unmarshal([]byte(over), &p.Overrides)
	if start != "" {
		p.Start = &PlanStart{}
		if json.Unmarshal([]byte(start), p.Start) != nil {
			p.Start = nil
		}
	}
	return p, nil
}

// ErrPlanNotFound is the answer for an unknown plan.
var ErrPlanNotFound = errors.New("plan not found")

// Plan returns a plan.
func (s *Store) Plan(ctx context.Context, id string) (Plan, error) {
	p, err := scanPlan(s.db.QueryRowContext(ctx, `SELECT `+planCols+` FROM translate_plans WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrPlanNotFound
	}
	return p, err
}

// FindPlan returns the open (not started) plan of a selection, if any.
func (s *Store) FindPlan(ctx context.Context, sig string) (Plan, bool, error) {
	p, err := scanPlan(s.db.QueryRowContext(ctx, `SELECT `+planCols+` FROM translate_plans WHERE sig = ? AND state IN (?, ?, ?) ORDER BY created_at DESC LIMIT 1`,
		sig, PlanPricing, PlanPriced, PlanStarting))
	if errors.Is(err, sql.ErrNoRows) {
		return p, false, nil
	}
	return p, err == nil, err
}

// Plans lists the plans in the given states, oldest first.
func (s *Store) Plans(ctx context.Context, states ...string) ([]Plan, error) {
	out := []Plan{}
	for _, st := range states {
		rows, err := s.db.QueryContext(ctx, `SELECT `+planCols+` FROM translate_plans WHERE state = ? ORDER BY created_at, id`, st)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			p, err := scanPlan(rows)
			if err != nil {
				_ = rows.Close()
				return nil, err
			}
			out = append(out, p)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}

// PlanItems lists a plan's items in their order.
func (s *Store) PlanItems(ctx context.Context, id string) ([]PlanItem, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT rating_key, label, status, result, error FROM translate_plan_items WHERE plan_id = ? ORDER BY pos`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []PlanItem{}
	for rows.Next() {
		var it PlanItem
		var res string
		if err := rows.Scan(&it.RatingKey, &it.Label, &it.Status, &res, &it.Error); err != nil {
			return nil, err
		}
		it.Result = json.RawMessage(res)
		out = append(out, it)
	}
	return out, rows.Err()
}

// SetPlanItem records what became of an item: its status and result (the
// price, or why it is left out), leaving a failure's error as is.
func (s *Store) SetPlanItem(ctx context.Context, id, key, status string, result any) error {
	res := ""
	if result != nil {
		res = mustJSON(result)
	}
	_, err := s.db.ExecContext(ctx, `UPDATE translate_plan_items SET status = ?, result = ? WHERE plan_id = ? AND rating_key = ?`, status, res, id, key)
	return err
}

// SetPlanItemStatus changes an item's status and error, keeping its price.
func (s *Store) SetPlanItemStatus(ctx context.Context, id, key, status, errText string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE translate_plan_items SET status = ?, error = ? WHERE plan_id = ? AND rating_key = ?`, status, errText, id, key)
	return err
}

// SetPlanState moves a plan from one state to another; false when it was not in from.
func (s *Store) SetPlanState(ctx context.Context, id, from, to string) (bool, error) {
	now := s.stamp()
	res, err := s.db.ExecContext(ctx, `UPDATE translate_plans SET state = ?, updated_at = ?,
		priced_at = CASE WHEN ? = 'priced' THEN ? ELSE priced_at END,
		started_at = CASE WHEN ? = 'started' THEN ? ELSE started_at END WHERE id = ? AND state = ?`,
		to, now, to, now, to, now, id, from)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// SetPlanOverrides stores the presets picked for this job (show or film key -> preset id).
func (s *Store) SetPlanOverrides(ctx context.Context, id string, o map[string]int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE translate_plans SET overrides = ?, updated_at = ? WHERE id = ?`, mustJSON(o), s.stamp(), id)
	return err
}

// FinishPricing moves a pricing plan to next (priced or starting) and stores its
// Start in the same statement, so a reader never sees the new state with the
// old Start (an incomplete decision). False when the plan was not pricing.
func (s *Store) FinishPricing(ctx context.Context, id, next string, st *PlanStart) (bool, error) {
	v := ""
	if st != nil {
		v = mustJSON(st)
	}
	now := s.stamp()
	res, err := s.db.ExecContext(ctx, `UPDATE translate_plans SET state = ?, start_opts = ?, updated_at = ?,
		priced_at = CASE WHEN ? = 'priced' THEN ? ELSE priced_at END WHERE id = ? AND state = ?`,
		next, v, now, next, now, id, PlanPricing)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// SetPlanStart stores the Start a plan was given (nil: none).
func (s *Store) SetPlanStart(ctx context.Context, id string, st *PlanStart) error {
	v := ""
	if st != nil {
		v = mustJSON(st)
	}
	_, err := s.db.ExecContext(ctx, `UPDATE translate_plans SET start_opts = ?, updated_at = ? WHERE id = ?`, v, s.stamp(), id)
	return err
}

// DeletePlan forgets a plan and its items.
func (s *Store) DeletePlan(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM translate_plan_items WHERE plan_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM translate_plans WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// ExpirePlans forgets the plans not started 7 days after they were made, and
// the started ones 30 days after; it answers how many.
func (s *Store) ExpirePlans(ctx context.Context) (int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM translate_plans WHERE (state != ? AND created_at < ?) OR (state = ? AND started_at < ?)`,
		PlanStarted, s.now().UTC().Add(-7*24*time.Hour).Format(time.RFC3339), PlanStarted, s.now().UTC().Add(-30*24*time.Hour).Format(time.RFC3339))
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	_ = rows.Close()
	for _, id := range ids {
		if err := s.DeletePlan(ctx, id); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}
