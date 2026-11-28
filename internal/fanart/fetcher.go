package fanart

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/metadatarr/metadatarr/internal/secret"
)

// KeysFunc returns the configured API key and optional personal client key.
type KeysFunc func(ctx context.Context) (apiKey, clientKey secret.String, err error)

// TVDBFunc returns the TVDB ID of a TMDB show ("" if TMDB has none).
type TVDBFunc func(ctx context.Context, tmdbID int64) (string, error)

// TVDBSource returns the TVDBFunc for one fetch (so it can share one
// throttled TMDB client), or nil when TMDB is not configured.
type TVDBSource func(ctx context.Context) (TVDBFunc, error)

// Progress receives fetch progress.
type Progress interface {
	SetTotal(n int64)
	Add(n int64)
}

// Fetcher finds the fanart.tv entity of every item that has no Plex logo or
// square art and caches its images in SQLite.
type Fetcher struct {
	db        *sql.DB
	keys      KeysFunc
	NewClient func(apiKey, clientKey secret.String) *Client
	// TVDB, if set, resolves shows that Plex knows only by their TMDB ID.
	TVDB TVDBSource

	// Workers is the number of items fetched concurrently (the client
	// throttles requests globally).
	Workers int
	// MaxAge is how long a cached entity (or a "not found") stays fresh.
	MaxAge time.Duration
	now    func() time.Time
}

// NewFetcher returns a Fetcher using the real fanart.tv API.
func NewFetcher(db *sql.DB, keys KeysFunc) *Fetcher {
	return &Fetcher{db: db, keys: keys, NewClient: NewClient, Workers: 4, MaxAge: 7 * 24 * time.Hour, now: time.Now}
}

// Client returns a client with the configured keys, or ErrNoKey.
func (f *Fetcher) Client(ctx context.Context) (*Client, error) {
	api, client, err := f.keys(ctx)
	if err != nil {
		return nil, err
	}
	if !api.IsSet() {
		return nil, ErrNoKey
	}
	return f.NewClient(api, client), nil
}

type item struct {
	ratingKey  string
	typ        string
	guids      []string
	linkStatus string
	linkKind   string
	tmdbID     int64
	// Existing fanart link, to reuse a TVDB ID resolved through TMDB.
	prevKind, prevID string
	prevViaTMDB      int64
}

func guid(guids []string, scheme string) string {
	for _, g := range guids {
		if v, ok := strings.CutPrefix(g, scheme+"://"); ok && v != "" {
			return v
		}
	}
	return ""
}

// Fetch looks up every movie, show and collection without a Plex logo or square art in the
// given libraries. Collections are looked up only when linked to TMDB.
func (f *Fetcher) Fetch(ctx context.Context, libraryKeys []string, p Progress) error {
	c, err := f.Client(ctx)
	if err != nil {
		return err
	}
	if len(libraryKeys) == 0 {
		return nil
	}
	items, err := f.load(ctx, `i.library_key IN (?`+strings.Repeat(",?", len(libraryKeys)-1)+`)`, toAny(libraryKeys))
	if err != nil {
		return err
	}
	var tvdb TVDBFunc
	if f.TVDB != nil {
		if tvdb, err = f.TVDB(ctx); err != nil {
			return err
		}
	}
	p.SetTotal(int64(len(items)))
	return parallel(ctx, f.Workers, len(items), func(i int) error {
		defer p.Add(1)
		return f.fetchItem(ctx, c, tvdb, items[i])
	})
}

// FetchItems looks up the given items, as Fetch does for whole libraries
// (after a Plex webhook).
func (f *Fetcher) FetchItems(ctx context.Context, ratingKeys []string) error {
	if len(ratingKeys) == 0 {
		return nil
	}
	c, err := f.Client(ctx)
	if err != nil {
		return err
	}
	items, err := f.load(ctx, `i.rating_key IN (?`+strings.Repeat(",?", len(ratingKeys)-1)+`)`, toAny(ratingKeys))
	if err != nil || len(items) == 0 {
		return err
	}
	var tvdb TVDBFunc
	if f.TVDB != nil {
		if tvdb, err = f.TVDB(ctx); err != nil {
			return err
		}
	}
	return parallel(ctx, f.Workers, len(items), func(i int) error {
		return f.fetchItem(ctx, c, tvdb, items[i])
	})
}

func toAny(s []string) []any {
	out := make([]any, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}

// load returns the items matching where (on items i) that miss a logo or square art.
func (f *Fetcher) load(ctx context.Context, where string, args []any) ([]item, error) {
	rows, err := f.db.QueryContext(ctx, `SELECT i.rating_key, i.type, i.guids,
			COALESCE(t.status, ''), COALESCE(t.tmdb_kind, ''), COALESCE(t.tmdb_id, 0),
			COALESCE(fl.kind, ''), COALESCE(fl.fanart_id, ''), COALESCE(fl.via_tmdb_id, 0)
		FROM items i
		LEFT JOIN tmdb_links t ON t.rating_key = i.rating_key
		LEFT JOIN fanart_links fl ON fl.rating_key = i.rating_key
		WHERE i.type IN ('movie', 'show', 'collection') AND `+where+`
			AND (SELECT COUNT(*) FROM json_each(i.images) WHERE value IN ('clearLogo', 'backgroundSquare')) < 2
		ORDER BY i.rating_key`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []item
	for rows.Next() {
		var it item
		var guids string
		if err := rows.Scan(&it.ratingKey, &it.typ, &guids, &it.linkStatus, &it.linkKind, &it.tmdbID,
			&it.prevKind, &it.prevID, &it.prevViaTMDB); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(guids), &it.guids)
		out = append(out, it)
	}
	return out, rows.Err()
}

// resolve returns the fanart.tv kind and ID of an item ("" when unknown) and
// the TMDB show ID the TVDB ID was resolved through (0 if none).
func resolve(ctx context.Context, tvdb TVDBFunc, it item) (kind, id string, viaTMDB int64, err error) {
	linked := it.linkStatus == "linked"
	switch it.typ {
	case "movie":
		if linked && it.linkKind == "movie" && it.tmdbID > 0 {
			return KindMovie, strconv.FormatInt(it.tmdbID, 10), 0, nil
		}
		if v := guid(it.guids, "tmdb"); v != "" {
			return KindMovie, v, 0, nil
		}
		if v := guid(it.guids, "imdb"); v != "" {
			return KindMovie, v, 0, nil
		}
	case "collection":
		if linked && it.linkKind == "collection" && it.tmdbID > 0 {
			return KindCollection, strconv.FormatInt(it.tmdbID, 10), 0, nil
		}
	case "show":
		if v := guid(it.guids, "tvdb"); v != "" {
			return KindTV, v, 0, nil
		}
		if linked && it.linkKind == "tv" && it.tmdbID > 0 {
			if it.prevKind == KindTV && it.prevViaTMDB == it.tmdbID && it.prevID != "" {
				return KindTV, it.prevID, it.tmdbID, nil
			}
			if tvdb == nil {
				return "", "", 0, nil
			}
			v, err := tvdb(ctx, it.tmdbID)
			if err != nil || v == "" {
				return "", "", 0, err
			}
			return KindTV, v, it.tmdbID, nil
		}
	}
	return "", "", 0, nil
}

func (f *Fetcher) fetchItem(ctx context.Context, c *Client, tvdb TVDBFunc, it item) error {
	kind, id, via, err := resolve(ctx, tvdb, it)
	if err != nil {
		return err
	}
	if kind == "" {
		_, err := f.db.ExecContext(ctx, `DELETE FROM fanart_links WHERE rating_key = ?`, it.ratingKey)
		return err
	}
	if err := f.ensureEntity(ctx, c, kind, id); err != nil {
		return err
	}
	_, err = f.db.ExecContext(ctx, `INSERT INTO fanart_links (rating_key, kind, fanart_id, via_tmdb_id, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(rating_key) DO UPDATE SET kind = excluded.kind, fanart_id = excluded.fanart_id,
			via_tmdb_id = excluded.via_tmdb_id, updated_at = excluded.updated_at`,
		it.ratingKey, kind, id, via, f.stamp())
	return err
}

func (f *Fetcher) stamp() string { return f.now().UTC().Format(time.RFC3339) }

// ensureEntity fetches and caches an entity unless a fresh copy (or a fresh
// "not found") exists.
func (f *Fetcher) ensureEntity(ctx context.Context, c *Client, kind, id string) error {
	var fetched string
	err := f.db.QueryRowContext(ctx, `SELECT fetched_at FROM fanart_entities WHERE kind = ? AND fanart_id = ?`,
		kind, id).Scan(&fetched)
	if err == nil {
		if t, perr := time.Parse(time.RFC3339, fetched); perr == nil && f.now().Sub(t) < f.MaxAge {
			return nil
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	e, err := c.Fetch(ctx, kind, id)
	found := true
	if errors.Is(err, ErrNotFound) {
		e, found = Entity{Kind: kind, ID: id, Images: []Image{}}, false
	} else if err != nil {
		return err
	}
	imgs, _ := json.Marshal(e.Images)
	_, err = f.db.ExecContext(ctx, `INSERT INTO fanart_entities (kind, fanart_id, found, name, images, fetched_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(kind, fanart_id) DO UPDATE SET found = excluded.found, name = excluded.name,
			images = excluded.images, fetched_at = excluded.fetched_at`,
		kind, id, found, e.Name, string(imgs), f.stamp())
	return err
}

// parallel runs fn(0..n-1) on workers goroutines and stops at the first error.
func parallel(ctx context.Context, workers, n int, fn func(i int) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	jobs := make(chan int)
	var once sync.Once
	var firstErr error
	var wg sync.WaitGroup
	for range max(1, workers) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				if err := fn(i); err != nil {
					once.Do(func() { firstErr = err; cancel() })
				}
			}
		}()
	}
feed:
	for i := range n {
		select {
		case jobs <- i:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	return ctx.Err()
}
