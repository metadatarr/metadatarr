package tmdb

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// Errors returned by the item functions.
var (
	ErrItemNotFound = errors.New("item not found")
	ErrNotLinkable  = errors.New("only movies, shows and collections can be matched manually")
)

// StatusPending is reported for items that were never linked (no TMDB token
// yet, or scanned before linking ran).
const StatusPending = "pending"

// LinkView is a link as returned by the API.
type LinkView struct {
	Link
	URL string `json:"url,omitempty"`
}

// ItemView is an item with its TMDB link.
type ItemView struct {
	RatingKey string   `json:"rating_key"`
	Type      string   `json:"type"`
	Title     string   `json:"title"`
	Year      int      `json:"year"`
	Link      LinkView `json:"link"`
}

// ItemFilter filters Items. Status is one of linked, suggested, unmatched,
// pending or "" (all).
type ItemFilter struct {
	Status string
	Query  string
	Limit  int
	Offset int
}

const itemColumns = `i.rating_key, i.type, i.title, i.year, COALESCE(t.status, ''), COALESCE(t.source, ''),
	COALESCE(t.tmdb_kind, ''), COALESCE(t.tmdb_id, 0), COALESCE(t.season_number, -1), COALESCE(t.candidates, '[]')`

func scanItem(sc interface{ Scan(...any) error }) (ItemView, error) {
	var v ItemView
	var cands string
	if err := sc.Scan(&v.RatingKey, &v.Type, &v.Title, &v.Year, &v.Link.Status, &v.Link.Source,
		&v.Link.Kind, &v.Link.ID, &v.Link.SeasonNumber, &cands); err != nil {
		return ItemView{}, err
	}
	if v.Link.Status == "" {
		v.Link.Status = StatusPending
	}
	if v.Link.Status == StatusSuggested {
		_ = json.Unmarshal([]byte(cands), &v.Link.Candidates)
	}
	if v.Link.Status == StatusLinked {
		v.Link.URL = URL(v.Link.Kind, v.Link.ID, v.Link.SeasonNumber)
	}
	return v, nil
}

// Items lists a library's movies, shows and collections with their links,
// sorted by title. It returns the page and the total matching count.
func (l *Linker) Items(ctx context.Context, libraryKey string, f ItemFilter) ([]ItemView, int, error) {
	where := `i.library_key = ? AND i.type IN ('movie', 'show', 'collection')`
	args := []any{libraryKey}
	switch f.Status {
	case "":
	case StatusPending:
		where += ` AND t.rating_key IS NULL`
	default:
		where += ` AND t.status = ?`
		args = append(args, f.Status)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		where += ` AND (i.title LIKE ? ESCAPE '\' OR i.original_title LIKE ? ESCAPE '\')`
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q) + "%"
		args = append(args, like, like)
	}
	from := ` FROM items i LEFT JOIN tmdb_links t ON t.rating_key = i.rating_key WHERE ` + where

	var total int
	if err := l.db.QueryRowContext(ctx, `SELECT COUNT(*)`+from, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := l.db.QueryContext(ctx, `SELECT `+itemColumns+from+
		` ORDER BY COALESCE(NULLIF(i.sort_title, ''), i.title) COLLATE NOCASE, i.rating_key LIMIT ? OFFSET ?`,
		append(args, limit, max(0, f.Offset))...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	out := []ItemView{}
	for rows.Next() {
		v, err := scanItem(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, v)
	}
	return out, total, rows.Err()
}

// StatusCounts returns the number of top-level items per link status.
func (l *Linker) StatusCounts(ctx context.Context, libraryKey string) (map[string]int, error) {
	rows, err := l.db.QueryContext(ctx, `SELECT COALESCE(t.status, 'pending'), COUNT(*)
		FROM items i LEFT JOIN tmdb_links t ON t.rating_key = i.rating_key
		WHERE i.library_key = ? AND i.type IN ('movie', 'show', 'collection')
		GROUP BY 1`, libraryKey)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int{}
	for rows.Next() {
		var s string
		var n int
		if err := rows.Scan(&s, &n); err != nil {
			return nil, err
		}
		out[s] = n
	}
	return out, rows.Err()
}

// Item returns one item with its link.
func (l *Linker) Item(ctx context.Context, ratingKey string) (ItemView, error) {
	v, err := scanItem(l.db.QueryRowContext(ctx, `SELECT `+itemColumns+`
		FROM items i LEFT JOIN tmdb_links t ON t.rating_key = i.rating_key WHERE i.rating_key = ?`, ratingKey))
	if errors.Is(err, sql.ErrNoRows) {
		return ItemView{}, ErrItemNotFound
	}
	return v, err
}

func (l *Linker) linkableKind(ctx context.Context, ratingKey string) (ItemView, string, error) {
	it, err := l.Item(ctx, ratingKey)
	if err != nil {
		return ItemView{}, "", err
	}
	kind, ok := KindFor(it.Type)
	if !ok {
		return ItemView{}, "", ErrNotLinkable
	}
	return it, kind, nil
}

// Search searches TMDB for candidates for an item. An empty query uses the
// item's title.
func (l *Linker) Search(ctx context.Context, ratingKey, query string, year int) ([]Result, error) {
	it, kind, err := l.linkableKind(ctx, ratingKey)
	if err != nil {
		return nil, err
	}
	c, err := l.Client(ctx)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(query) == "" {
		query, year = it.Title, it.Year
	}
	res, err := c.Search(ctx, kind, query, year)
	if err != nil {
		return nil, err
	}
	if len(res) > 20 {
		res = res[:20]
	}
	return res, nil
}

// SetManual links an item to a TMDB ID chosen by the user. The entity is
// fetched first, so an invalid ID is rejected (ErrNotFound). Manual links
// are never replaced by automatic linking.
func (l *Linker) SetManual(ctx context.Context, ratingKey string, tmdbID int64) (ItemView, error) {
	_, kind, err := l.linkableKind(ctx, ratingKey)
	if err != nil {
		return ItemView{}, err
	}
	c, err := l.Client(ctx)
	if err != nil {
		return ItemView{}, err
	}
	e, err := c.Fetch(ctx, kind, tmdbID, -1)
	if err != nil {
		return ItemView{}, err
	}
	if err := l.SaveEntity(ctx, e); err != nil {
		return ItemView{}, err
	}
	if err := l.saveLink(ctx, ratingKey, Link{Status: StatusLinked, Source: SourceManual, Kind: kind, ID: tmdbID, SeasonNumber: -1}); err != nil {
		return ItemView{}, err
	}
	return l.Item(ctx, ratingKey)
}

// ClearLink removes an item's link; the next scan links it automatically.
func (l *Linker) ClearLink(ctx context.Context, ratingKey string) (ItemView, error) {
	if _, _, err := l.linkableKind(ctx, ratingKey); err != nil {
		return ItemView{}, err
	}
	if _, err := l.db.ExecContext(ctx, `DELETE FROM tmdb_links WHERE rating_key = ?`, ratingKey); err != nil {
		return ItemView{}, err
	}
	return l.Item(ctx, ratingKey)
}
