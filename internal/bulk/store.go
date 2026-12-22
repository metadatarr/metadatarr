// Package bulk keeps the batch action from the lists (#59) in SQLite, one row
// per item, so a restart finds the job as it was and resumes it (#233). The
// server package decides what a row's change is and applies it; this package
// only writes down what it did.
package bulk

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// Item is one row of a job: the change and how it is applied.
type Item struct {
	Key    string `json:"rating_key"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
	// Before and After describe the change: text, or image URLs (Image).
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
	Image  bool   `json:"image,omitempty"`
	// Lang is an image's language: ISO 639-1, "none" (no text), "" (unknown).
	Lang string `json:"lang,omitempty"`
	// Doubt is why the row starts unticked: "" (it does not), or language,
	// small, title, year.
	Doubt string `json:"doubt,omitempty"`
	// Field is the text a "Fix texts" row is for (title, summary), Source where
	// the proposed text comes from (tmdb, ai).
	Field  string `json:"field,omitempty"`
	Source string `json:"source,omitempty"`
	// The write route replayed on Apply.
	Method string          `json:"-"`
	Path   string          `json:"-"`
	Body   json.RawMessage `json:"-"`
	// Queued: the user's "Write to Plex" checked this row and it is not
	// written yet (an interrupted apply carries on with it).
	Queued bool `json:"queued,omitempty"`
}

// ID names a row in the job: the item, and the field when an item has several.
func (it Item) ID() string {
	if it.Field == "" {
		return it.Key
	}
	return it.Key + "/" + it.Field
}

// Job is the one batch action.
type Job struct {
	ID     int64   `json:"id"`
	Action string  `json:"action"`
	Field  string  `json:"field,omitempty"`
	State  string  `json:"state"`
	Cost   float64 `json:"cost"` // AI text: what the drafts cost
	Items  []Item  `json:"items"`
	// UpdatedAt is when it last moved (RFC 3339): the Jobs page lists it.
	UpdatedAt string `json:"updated_at"`
}

// Store keeps the job on a database migrated by internal/store.
type Store struct{ db *sql.DB }

// NewStore returns a store on db.
func NewStore(db *sql.DB) *Store { return &Store{db: db} }

// Replace drops any job and stores j with its items.
func (s *Store) Replace(ctx context.Context, j *Job) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM bulk_jobs`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO bulk_jobs (id, action, field, state, cost, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		j.ID, j.Action, j.Field, j.State, j.Cost, j.UpdatedAt); err != nil {
		return err
	}
	for i := range j.Items {
		if err := saveItem(ctx, tx, j.ID, i, j.Items[i]); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func saveItem(ctx context.Context, db execer, jobID int64, pos int, it Item) error {
	_, err := db.ExecContext(ctx, `INSERT INTO bulk_items (job_id, pos, rating_key, title, status, reason, before, after, image, lang, doubt, method, path, body, queued, field, source)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (job_id, pos) DO UPDATE SET rating_key = excluded.rating_key, title = excluded.title, status = excluded.status,
			reason = excluded.reason, before = excluded.before, after = excluded.after, image = excluded.image, lang = excluded.lang, doubt = excluded.doubt,
			method = excluded.method, path = excluded.path, body = excluded.body, queued = excluded.queued,
			field = excluded.field, source = excluded.source`,
		jobID, pos, it.Key, it.Title, it.Status, it.Reason, it.Before, it.After, it.Image, it.Lang, it.Doubt, it.Method, it.Path, string(it.Body), it.Queued, it.Field, it.Source)
	return err
}

// Save writes the job's state, cost and time, and the items at the given
// positions, in one transaction.
func (s *Store) Save(ctx context.Context, j *Job, positions ...int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `UPDATE bulk_jobs SET state = ?, cost = ?, updated_at = ? WHERE id = ?`,
		j.State, j.Cost, j.UpdatedAt, j.ID); err != nil {
		return err
	}
	for _, i := range positions {
		if err := saveItem(ctx, tx, j.ID, i, j.Items[i]); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Clear drops the job.
func (s *Store) Clear(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM bulk_jobs`)
	return err
}

// Load returns the stored job, or nil when there is none.
func (s *Store) Load(ctx context.Context) (*Job, error) {
	j := &Job{Items: []Item{}}
	err := s.db.QueryRowContext(ctx, `SELECT id, action, field, state, cost, updated_at FROM bulk_jobs ORDER BY id DESC LIMIT 1`).
		Scan(&j.ID, &j.Action, &j.Field, &j.State, &j.Cost, &j.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT rating_key, title, status, reason, before, after, image, lang, doubt, method, path, body, queued, field, source
		FROM bulk_items WHERE job_id = ? ORDER BY pos`, j.ID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var it Item
		var body string
		if err := rows.Scan(&it.Key, &it.Title, &it.Status, &it.Reason, &it.Before, &it.After, &it.Image, &it.Lang, &it.Doubt, &it.Method, &it.Path, &body, &it.Queued, &it.Field, &it.Source); err != nil {
			return nil, err
		}
		if body != "" {
			it.Body = json.RawMessage(body)
		}
		j.Items = append(j.Items, it)
	}
	return j, rows.Err()
}
