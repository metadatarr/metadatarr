package subtitles

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// ImageLine is a line of an image subtitle track read by AI (#104).
type ImageLine struct {
	Start int    `json:"start"` // ms
	End   int    `json:"end"`
	Text  string `json:"text"`
	Sure  bool   `json:"sure"`  // the model is sure of every word
	Fixed bool   `json:"fixed"` // corrected by the user
}

// AIImageText is the text of an image track read by AI.
type AIImageText struct {
	Lang   string      `json:"lang"`
	Model  string      `json:"model"`
	Cost   float64     `json:"cost"`
	ReadAt string      `json:"read_at"`
	Lines  []ImageLine `json:"lines"`
}

// Cues are the lines with text, as a reference.
func (t AIImageText) Cues() []Cue {
	out := make([]Cue, 0, len(t.Lines))
	for _, l := range t.Lines {
		if l.Text != "" {
			out = append(out, Cue{Start: l.Start, End: l.End, Text: l.Text})
		}
	}
	return out
}

// ImageTextRead returns the text read from a part's image track (ok false when none).
func (s *Store) ImageTextRead(ctx context.Context, partKey string, index int) (AIImageText, bool, error) {
	var t AIImageText
	var lines string
	err := s.db.QueryRowContext(ctx, `SELECT lang, model, cost, lines, read_at FROM subtitle_image_text WHERE part_key = ? AND track_index = ?`,
		partKey, index).Scan(&t.Lang, &t.Model, &t.Cost, &lines, &t.ReadAt)
	if errors.Is(err, sql.ErrNoRows) {
		return t, false, nil
	} else if err != nil {
		return t, false, err
	}
	return t, true, json.Unmarshal([]byte(lines), &t.Lines)
}

// imageTextCostReads is how many of a model's latest reads calibrate the
// estimate of the next one.
const imageTextCostReads = 5

// ImageTextCost is the real cost per caption of the latest reads with model
// that reported a cost, and how many reads that is (0: none yet), #106.
func (s *Store) ImageTextCost(ctx context.Context, model string) (float64, int, error) {
	var (
		cost     float64
		captions int
		reads    int
	)
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(cost), 0), COALESCE(SUM(n), 0), COUNT(*) FROM (
		SELECT cost, json_array_length(lines) AS n FROM subtitle_image_text
		WHERE model = ? AND cost > 0 AND json_array_length(lines) > 0 ORDER BY read_at DESC LIMIT ?)`,
		model, imageTextCostReads).Scan(&cost, &captions, &reads)
	if err != nil || captions == 0 {
		return 0, 0, err
	}
	return cost / float64(captions), reads, nil
}

// HasImageText reports whether a part's image track was read.
func (s *Store) HasImageText(ctx context.Context, partKey string, index int) bool {
	var n int
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM subtitle_image_text WHERE part_key = ? AND track_index = ?`, partKey, index).Scan(&n)
	return n > 0
}

// SaveImageText stores the text read from a part's image track and its
// pictures (pngs[i] is line i's), replacing an earlier reading.
func (s *Store) SaveImageText(ctx context.Context, partKey string, index int, t AIImageText, pngs [][]byte) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `INSERT INTO subtitle_image_text (part_key, track_index, lang, model, cost, lines, read_at) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (part_key, track_index) DO UPDATE SET lang = excluded.lang, model = excluded.model, cost = excluded.cost,
		lines = excluded.lines, read_at = excluded.read_at`,
		partKey, index, t.Lang, t.Model, t.Cost, mustJSON(t.Lines), s.stamp()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM subtitle_image_pictures WHERE part_key = ? AND track_index = ?`, partKey, index); err != nil {
		return err
	}
	for n, p := range pngs {
		if _, err := tx.ExecContext(ctx, `INSERT INTO subtitle_image_pictures (part_key, track_index, n, png) VALUES (?, ?, ?, ?)`,
			partKey, index, n, p); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// FixImageLine replaces line n's text with the user's.
func (s *Store) FixImageLine(ctx context.Context, partKey string, index, n int, text string) (AIImageText, error) {
	t, ok, err := s.ImageTextRead(ctx, partKey, index)
	if err != nil {
		return t, err
	}
	if !ok || n < 0 || n >= len(t.Lines) {
		return t, sql.ErrNoRows
	}
	t.Lines[n].Text, t.Lines[n].Sure, t.Lines[n].Fixed = text, true, true
	_, err = s.db.ExecContext(ctx, `UPDATE subtitle_image_text SET lines = ? WHERE part_key = ? AND track_index = ?`,
		mustJSON(t.Lines), partKey, index)
	return t, err
}

// ImagePicture returns line n's caption picture (PNG).
func (s *Store) ImagePicture(ctx context.Context, partKey string, index, n int) ([]byte, error) {
	var p []byte
	err := s.db.QueryRowContext(ctx, `SELECT png FROM subtitle_image_pictures WHERE part_key = ? AND track_index = ? AND n = ?`,
		partKey, index, n).Scan(&p)
	return p, err
}
