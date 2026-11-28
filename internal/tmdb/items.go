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

const itemColumns = `i.rating_key, i.type, i.title, i.year, COALESCE(t.status, ''), COALESCE(t.source, ''),
	COALESCE(t.tmdb_kind, ''), COALESCE(t.tmdb_id, 0), COALESCE(t.season_number, -1), COALESCE(t.episode_number, 0), COALESCE(t.candidates, '[]')`

func scanItem(sc interface{ Scan(...any) error }) (ItemView, error) {
	var v ItemView
	var cands string
	if err := sc.Scan(&v.RatingKey, &v.Type, &v.Title, &v.Year, &v.Link.Status, &v.Link.Source,
		&v.Link.Kind, &v.Link.ID, &v.Link.SeasonNumber, &v.Link.EpisodeNumber, &cands); err != nil {
		return ItemView{}, err
	}
	if v.Link.Status == "" {
		v.Link.Status = StatusPending
	}
	if v.Link.Status == StatusSuggested {
		_ = json.Unmarshal([]byte(cands), &v.Link.Candidates)
	}
	if v.Link.Status == StatusLinked {
		v.Link.URL = URL(v.Link.Kind, v.Link.ID, v.Link.SeasonNumber, v.Link.EpisodeNumber)
	}
	return v, nil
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
