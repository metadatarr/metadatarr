package subtitles

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"
)

// ErrImportNotFound is returned for an unknown or expired import.
var ErrImportNotFound = errors.New("subtitle import not found")

// States of an import.
const (
	ImportPreview   = "preview"
	ImportUploading = "uploading"
	ImportDone      = "done"
)

// ImportTrack is a subtitle track an episode already has.
type ImportTrack struct {
	ID       int    `json:"id"`
	Lang     string `json:"lang"`
	Kind     string `json:"kind"` // external | embedded | image
	Title    string `json:"title"`
	Codec    string `json:"codec"`
	Readable bool   `json:"readable"`
}

// ImportEp is an episode of the import with what Plex says about it.
type ImportEp struct {
	Ep
	Tracks []ImportTrack `json:"tracks"`
}

// ImportFile is one parsed file of an import.
type ImportFile struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Cues     []Cue    `json:"cues"`
	Info     NameInfo `json:"info"`
	TextLang string   `json:"text_lang"`
	Err      string   `json:"err,omitempty"` // unreadable
}

// RowEdit is what the user changed on a row.
type RowEdit struct {
	Episode string `json:"episode,omitempty"` // "" automatic, "skip", or an episode key
	Action  string `json:"action,omitempty"`  // "" default, skip, upload, alongside, replace
	Lang    string `json:"lang,omitempty"`
	Checked bool   `json:"checked,omitempty"` // keep a row whose length does not fit
}

// SyncInfo is a file scored against another track of its episode.
type SyncInfo struct {
	Score    int    `json:"score"`
	OffsetMS int    `json:"offset_ms"` // applied before the upload (0: none)
	Against  string `json:"against"`
}

// RowResult is the outcome of one row's upload.
type RowResult struct {
	Status   string `json:"status"` // pending | uploaded | failed | skipped
	Error    string `json:"error,omitempty"`
	StreamID int    `json:"stream_id,omitempty"`
}

// ImportData is everything kept for an import.
type ImportData struct {
	ScopeKey    string               `json:"scope_key"`
	ScopeType   string               `json:"scope_type"` // show | season
	ShowTitle   string               `json:"show_title"`
	SeasonNo    int                  `json:"season_no"`
	Targets     []string             `json:"targets"` // episode keys files may go to
	Eps         map[string]ImportEp  `json:"eps"`
	All         []string             `json:"all"` // the show's regular episodes in order
	Numbering   string               `json:"numbering"`
	Lang        string               `json:"lang"` // "" per file
	Files       []ImportFile         `json:"files"`
	Ignored     int                  `json:"ignored"` // files of another kind left out
	Edits       map[string]RowEdit   `json:"edits"`
	Sync        map[string]SyncInfo  `json:"sync"` // fileID|episode key
	Results     map[string]RowResult `json:"results"`
	TranslateTo string               `json:"translate_to,omitempty"`
}

// Import is a stored import.
type Import struct {
	ID        string
	State     string
	UpdatedAt string
	Data      ImportData
}

// ImportStore keeps imports in SQLite.
type ImportStore struct {
	db  *sql.DB
	now func() time.Time
}

// NewImportStore returns the import store on db.
func NewImportStore(db *sql.DB) *ImportStore { return &ImportStore{db: db, now: time.Now} }

func (s *ImportStore) stamp() string { return s.now().UTC().Format(time.RFC3339) }

// Create stores a new preview and drops the imports older than 24 h.
func (s *ImportStore) Create(ctx context.Context, d ImportData) (*Import, error) {
	_, _ = s.db.ExecContext(ctx, `DELETE FROM subtitle_imports WHERE updated_at < ?`, s.now().Add(-24*time.Hour).UTC().Format(time.RFC3339))
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	im := &Import{ID: hex.EncodeToString(b), State: ImportPreview, Data: d}
	return im, s.save(ctx, im, true)
}

func (s *ImportStore) save(ctx context.Context, im *Import, create bool) error {
	raw, err := json.Marshal(im.Data)
	if err != nil {
		return err
	}
	im.UpdatedAt = s.stamp()
	if create {
		_, err = s.db.ExecContext(ctx, `INSERT INTO subtitle_imports (id, scope_key, state, data, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
			im.ID, im.Data.ScopeKey, im.State, string(raw), im.UpdatedAt, im.UpdatedAt)
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE subtitle_imports SET state = ?, data = ?, updated_at = ? WHERE id = ?`, im.State, string(raw), im.UpdatedAt, im.ID)
	return err
}

// Save writes an import's state and data back.
func (s *ImportStore) Save(ctx context.Context, im *Import) error { return s.save(ctx, im, false) }

// Get reads an import.
func (s *ImportStore) Get(ctx context.Context, id string) (*Import, error) {
	im := &Import{ID: id}
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT state, data, updated_at FROM subtitle_imports WHERE id = ?`, id).Scan(&im.State, &raw, &im.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrImportNotFound
	} else if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(raw), &im.Data); err != nil {
		return nil, err
	}
	return im, nil
}

// Delete drops an import.
func (s *ImportStore) Delete(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM subtitle_imports WHERE id = ?`, id)
	return err
}

// Running lists the imports uploading or finished in the last day (id, state, files, scope title).
func (s *ImportStore) Recent(ctx context.Context) ([]*Import, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM subtitle_imports WHERE state IN ('uploading','done') ORDER BY updated_at DESC LIMIT 5`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	_ = rows.Close()
	var out []*Import
	for _, id := range ids {
		if im, err := s.Get(ctx, id); err == nil {
			out = append(out, im)
		}
	}
	return out, nil
}

// SetReferencePref makes streamID the episode's reference in lang.
func (s *ImportStore) SetReferencePref(ctx context.Context, ratingKey, lang string, streamID int) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO subtitle_reference_prefs (rating_key, lang, stream_id) VALUES (?, ?, ?)
		ON CONFLICT (rating_key, lang) DO UPDATE SET stream_id = excluded.stream_id`, ratingKey, lang, streamID)
	return err
}

// ReferencePrefs returns the episode's preferred reference streams by language.
func (s *ImportStore) ReferencePrefs(ctx context.Context, ratingKey string) map[string]int {
	out := map[string]int{}
	rows, err := s.db.QueryContext(ctx, `SELECT lang, stream_id FROM subtitle_reference_prefs WHERE rating_key = ?`, ratingKey)
	if err != nil {
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var l string
		var id int
		if rows.Scan(&l, &id) == nil {
			out[l] = id
		}
	}
	return out
}

// Imports returns the import store on the same database.
func (s *Store) Imports() *ImportStore { return &ImportStore{db: s.db, now: s.now} }
