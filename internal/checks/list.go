package checks

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/metadatarr/metadatarr/internal/tmdb"
)

// ListItem is one item of the library list. The list is sent whole, so that
// the browser filters, counts and sorts it at once: only what its columns and
// filters need.
type ListItem struct {
	RatingKey     string   `json:"rating_key"`
	LibraryKey    string   `json:"library_key"`
	ParentKey     string   `json:"parent_key,omitempty"` // a season's show, an episode's season
	Type          string   `json:"type"`
	Title         string   `json:"title"`
	OriginalTitle string   `json:"original_title,omitempty"` // when it differs from Title
	Year          int      `json:"year,omitempty"`
	SeasonIndex   int      `json:"season_index,omitempty"`
	EpisodeIndex  int      `json:"episode_index,omitempty"`
	ScannedAt     string   `json:"scanned_at"`                 // busts the cached thumbnail after an edit
	AddedAt       int64    `json:"added_at"`                   // Unix time, 0 = unknown
	UpdatedAt     int64    `json:"updated_at"`                 // last change in Plex
	Link          string   `json:"link"`                       // the TMDB link's status
	Score         *float64 `json:"score"`                      // nil: not computed or no applicable check
	Failing       []string `json:"failing"`                    // checks, in catalog order
	Missing       int      `json:"missing_episodes,omitempty"` // a season in a show's detail: aired episodes Plex doesn't have
	Logo          string   `json:"logo,omitempty"`             // without a Plex logo: what can be found (a Bucket constant)
	Kept          bool     `json:"kept,omitempty"`             // a text the user keeps out of its language (#285)
}

// List returns every item of every library, newest first.
func (e *Engine) List(ctx context.Context) ([]ListItem, error) {
	logos, err := e.logoBuckets(ctx)
	if err != nil {
		return nil, err
	}
	out, err := e.listItems(ctx, `ORDER BY i.plex_added_at DESC, COALESCE(NULLIF(i.sort_title, ''), i.title) COLLATE NOCASE, i.rating_key`)
	for i := range out {
		out[i].Logo = logos[out[i].RatingKey]
	}
	return out, err
}

// children lists a show's seasons or a season's episodes, in order.
func (e *Engine) children(ctx context.Context, parentKey string) ([]ListItem, error) {
	return e.listItems(ctx, `WHERE i.parent_key = ? ORDER BY i.season_index, i.episode_index, i.title, i.rating_key`, parentKey)
}

// listItems reads items; clause is the query's WHERE and ORDER BY.
func (e *Engine) listItems(ctx context.Context, clause string, args ...any) ([]ListItem, error) {
	rows, err := e.db.QueryContext(ctx, `SELECT i.rating_key, i.library_key, i.parent_key, i.type, i.title,
			CASE WHEN i.original_title = i.title THEN '' ELSE i.original_title END, i.year, i.season_index, i.episode_index,
			i.scanned_at, i.plex_added_at, i.plex_updated_at, COALESCE(t.status, '`+tmdb.StatusPending+`'), h.score,
			COALESCE((SELECT group_concat(c.check_id) FROM item_checks c
				WHERE c.rating_key = i.rating_key AND c.result = 'fail'), ''),
			EXISTS (SELECT 1 FROM kept_texts k WHERE k.rating_key = i.rating_key)
		FROM items i
		LEFT JOIN tmdb_links t ON t.rating_key = i.rating_key
		LEFT JOIN item_health h ON h.rating_key = i.rating_key `+clause, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []ListItem{}
	for rows.Next() {
		var it ListItem
		var score sql.NullFloat64
		var failing string
		if err := rows.Scan(&it.RatingKey, &it.LibraryKey, &it.ParentKey, &it.Type, &it.Title, &it.OriginalTitle, &it.Year,
			&it.SeasonIndex, &it.EpisodeIndex, &it.ScannedAt, &it.AddedAt, &it.UpdatedAt, &it.Link, &score, &failing, &it.Kept); err != nil {
			return nil, err
		}
		if score.Valid {
			it.Score = &score.Float64
		}
		it.Failing = inCatalogOrder(failing)
		out = append(out, it)
	}
	return out, rows.Err()
}

// inCatalogOrder reads "id,..." into check IDs in catalog order.
func inCatalogOrder(csv string) []string {
	failed := strings.Split(csv, ",")
	out := []string{}
	for _, c := range Catalog {
		if slices.Contains(failed, c.ID) {
			out = append(out, c.ID)
		}
	}
	return out
}
