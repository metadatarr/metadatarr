package subtitles

import (
	"context"
	"errors"
)

// AICheck is the ✦ AI check of the subtitle Plex has for an item (#157): its
// sync as it is, the AI's verdict on the lines sent, and the final score
// (AIChecksScore). Only stored: nothing is written to Plex.
type AICheck struct {
	StreamID   int     `json:"stream_id"`
	Sync       int     `json:"sync"`
	Verdict    string  `json:"verdict"`
	Confidence float64 `json:"confidence"`
	Reason     string  `json:"reason,omitempty"`
	Score      int     `json:"score"`
	Lines      int     `json:"lines"` // the lines the AI read
	Bad        int     `json:"bad"`   // and those it doubted
	Cost       float64 `json:"cost"`
	Model      string  `json:"model,omitempty"`
	CheckedAt  string  `json:"checked_at"`
}

// SaveAICheck stores (replaces) an item's AI check in lang and fills CheckedAt.
func (s *Store) SaveAICheck(ctx context.Context, ratingKey, lang string, c *AICheck) error {
	c.CheckedAt = s.stamp()
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO subtitle_ai_checks
		(rating_key, lang, stream_id, sync, verdict, confidence, reason, score, lines, bad, cost, model, checked_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, ratingKey, lang, c.StreamID, c.Sync, c.Verdict, c.Confidence,
		c.Reason, c.Score, c.Lines, c.Bad, c.Cost, c.Model, c.CheckedAt)
	return err
}

// AIChecks maps "ratingKey/lang" to its AI check.
func (s *Store) AIChecks(ctx context.Context) (map[string]AICheck, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT rating_key, lang, stream_id, sync, verdict, confidence, reason, score,
		lines, bad, cost, model, checked_at FROM subtitle_ai_checks`)
	if err != nil {
		return nil, err
	}
	out := map[string]AICheck{}
	for rows.Next() {
		var key, lang string
		var c AICheck
		if err := rows.Scan(&key, &lang, &c.StreamID, &c.Sync, &c.Verdict, &c.Confidence, &c.Reason, &c.Score,
			&c.Lines, &c.Bad, &c.Cost, &c.Model, &c.CheckedAt); err != nil {
			_ = rows.Close()
			return nil, err
		}
		out[key+"/"+lang] = c
	}
	return out, errors.Join(rows.Err(), rows.Close())
}
