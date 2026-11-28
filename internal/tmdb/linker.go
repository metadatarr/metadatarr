package tmdb

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/metadatarr/metadatarr/internal/secret"
)

// Link statuses and sources.
const (
	StatusLinked    = "linked"
	StatusSuggested = "suggested"
	StatusUnmatched = "unmatched"

	SourceGUID   = "guid"
	SourceFind   = "find"
	SourceSearch = "search"
	SourceParent = "parent"
	SourceManual = "manual"
)

// maxCandidates is the number of search results kept as suggestions.
const maxCandidates = 5

// TokenFunc returns the configured TMDB token (empty if none).
type TokenFunc func(ctx context.Context) (secret.String, error)

// Progress receives linking progress.
type Progress interface {
	SetTotal(n int64)
	Add(n int64)
}

// Linker links scanned Plex items to TMDB and caches TMDB entities.
type Linker struct {
	db        *sql.DB
	token     TokenFunc
	NewClient func(token secret.String) *Client

	// Workers is the number of items linked concurrently (the client
	// throttles requests globally).
	Workers int
	// MaxAge is how long a cached TMDB entity is considered fresh.
	MaxAge time.Duration
	now    func() time.Time
}

// NewLinker returns a Linker using the real TMDB API.
func NewLinker(db *sql.DB, token TokenFunc) *Linker {
	return &Linker{db: db, token: token, NewClient: NewClient, Workers: 4, MaxAge: 7 * 24 * time.Hour, now: time.Now}
}

// Client returns a client with the configured token, or ErrNoToken.
func (l *Linker) Client(ctx context.Context) (*Client, error) {
	tok, err := l.token(ctx)
	if err != nil {
		return nil, err
	}
	if !tok.IsSet() {
		return nil, ErrNoToken
	}
	return l.NewClient(tok), nil
}

// KindFor maps a Plex item type to a TMDB kind.
func KindFor(plexType string) (string, bool) {
	switch plexType {
	case "movie":
		return "movie", true
	case "show":
		return "tv", true
	case "collection":
		return "collection", true
	}
	return "", false
}

type item struct {
	RatingKey     string
	Type          string
	Title         string
	OriginalTitle string
	Year          int
	GUIDs         []string
	Source        string // existing link source, "" if none
	Kind          string // existing link kind
	TMDBID        int64
}

// Link is the stored link of one item.
type Link struct {
	Status       string `json:"status"`
	Source       string `json:"source"`
	Kind         string `json:"kind,omitempty"`
	ID           int64  `json:"id,omitempty"`
	SeasonNumber int    `json:"season_number"`
	// EpisodeNumber is the TMDB episode of kind "episode" (linked through
	// the season entity, which caches the episodes).
	EpisodeNumber int      `json:"episode_number,omitempty"`
	Candidates    []Result `json:"candidates,omitempty"`
}

// Link links every movie, show (with its seasons and episodes) and collection of the given
// libraries. Manual links are kept; only their cached entity is refreshed.
func (l *Linker) Link(ctx context.Context, libraryKeys []string, p Progress) error {
	c, err := l.Client(ctx)
	if err != nil {
		return err
	}
	where := `i.library_key IN (` + placeholders(len(libraryKeys)) + `)`
	items, err := l.loadItems(ctx, where, anys(libraryKeys))
	if err != nil {
		return err
	}
	var childCount int64
	ph := placeholders(len(libraryKeys))
	if err := l.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM items WHERE type IN ('season', 'episode')
		AND library_key IN (`+ph+`)`, anys(libraryKeys)...).Scan(&childCount); err != nil {
		return err
	}
	p.SetTotal(int64(len(items)) + childCount)

	if err := l.parallel(ctx, len(items), func(i int) error {
		err := l.linkItem(ctx, c, items[i])
		p.Add(1)
		return err
	}); err != nil {
		return err
	}
	if err := l.linkSeasons(ctx, c, `s.library_key IN (`+ph+`)`, anys(libraryKeys), p); err != nil {
		return err
	}
	return l.linkEpisodes(ctx, `e.library_key IN (`+ph+`)`, anys(libraryKeys), p)
}

// LinkItems links the given movies, shows (and their seasons) and
// collections, as Link does for whole libraries (after a Plex webhook).
func (l *Linker) LinkItems(ctx context.Context, ratingKeys []string) error {
	if len(ratingKeys) == 0 {
		return nil
	}
	c, err := l.Client(ctx)
	if err != nil {
		return err
	}
	ph := placeholders(len(ratingKeys))
	items, err := l.loadItems(ctx, `i.rating_key IN (`+ph+`)`, anys(ratingKeys))
	if err != nil {
		return err
	}
	if err := l.parallel(ctx, len(items), func(i int) error { return l.linkItem(ctx, c, items[i]) }); err != nil {
		return err
	}
	if err := l.linkSeasons(ctx, c, `s.parent_key IN (`+ph+`)`, anys(ratingKeys), noProgress{}); err != nil {
		return err
	}
	return l.linkEpisodes(ctx, `e.parent_key IN (SELECT rating_key FROM items WHERE parent_key IN (`+ph+`))`,
		anys(ratingKeys), noProgress{})
}

type noProgress struct{}

func (noProgress) SetTotal(int64) {}
func (noProgress) Add(int64)      {}

func placeholders(n int) string {
	if n == 0 {
		return "NULL"
	}
	return "?" + strings.Repeat(",?", n-1)
}

func anys(s []string) []any {
	out := make([]any, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}

// parallel runs fn(0..n-1) on l.Workers goroutines and stops at the first error.
func (l *Linker) parallel(ctx context.Context, n int, fn func(i int) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	jobs := make(chan int)
	var once sync.Once
	var firstErr error
	var wg sync.WaitGroup
	for range max(1, l.Workers) {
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

// loadItems returns the movies, shows and collections matching where (on items i).
func (l *Linker) loadItems(ctx context.Context, where string, args []any) ([]item, error) {
	rows, err := l.db.QueryContext(ctx, `SELECT i.rating_key, i.type, i.title, i.original_title, i.year, i.guids,
			COALESCE(t.source, ''), COALESCE(t.tmdb_kind, ''), COALESCE(t.tmdb_id, 0)
		FROM items i LEFT JOIN tmdb_links t ON t.rating_key = i.rating_key
		WHERE i.type IN ('movie', 'show', 'collection') AND `+where+`
		ORDER BY i.rating_key`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []item
	for rows.Next() {
		var it item
		var guids string
		if err := rows.Scan(&it.RatingKey, &it.Type, &it.Title, &it.OriginalTitle, &it.Year, &guids,
			&it.Source, &it.Kind, &it.TMDBID); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(guids), &it.GUIDs)
		out = append(out, it)
	}
	return out, rows.Err()
}

// guid returns the value of the first GUID with the given scheme
// ("tmdb", "imdb", "tvdb").
func guid(guids []string, scheme string) string {
	for _, g := range guids {
		if v, ok := strings.CutPrefix(g, scheme+"://"); ok && v != "" {
			return v
		}
	}
	return ""
}

func (l *Linker) linkItem(ctx context.Context, c *Client, it item) error {
	kind, ok := KindFor(it.Type)
	if !ok {
		return nil
	}
	if it.Source == SourceManual {
		_, err := l.ensureEntity(ctx, c, it.Kind, it.TMDBID, -1)
		if errors.Is(err, ErrNotFound) {
			return nil // keep the manual link; the user can fix it
		}
		return err
	}

	link, err := l.resolve(ctx, c, kind, it)
	if err != nil {
		return fmt.Errorf("link %q: %w", it.Title, err)
	}
	if link.Status == StatusLinked {
		if _, err := l.ensureEntity(ctx, c, link.Kind, link.ID, -1); errors.Is(err, ErrNotFound) {
			// The ID Plex has no longer exists on TMDB.
			link = Link{Status: StatusUnmatched, Source: link.Source, SeasonNumber: -1}
		} else if err != nil {
			return fmt.Errorf("fetch %q from TMDB: %w", it.Title, err)
		}
	}
	return l.saveLink(ctx, it.RatingKey, link)
}

// resolve computes the automatic link of one item.
func (l *Linker) resolve(ctx context.Context, c *Client, kind string, it item) (Link, error) {
	linked := func(source string, id int64) Link {
		return Link{Status: StatusLinked, Source: source, Kind: kind, ID: id, SeasonNumber: -1}
	}
	if v := guid(it.GUIDs, "tmdb"); v != "" {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil && id > 0 {
			return linked(SourceGUID, id), nil
		}
	}
	if kind != "collection" {
		for _, ext := range []struct{ scheme, source string }{{"imdb", "imdb_id"}, {"tvdb", "tvdb_id"}} {
			v := guid(it.GUIDs, ext.scheme)
			if v == "" {
				continue
			}
			movies, tv, err := c.Find(ctx, v, ext.source)
			if err != nil && !errors.Is(err, ErrNotFound) {
				return Link{}, err
			}
			res := movies
			if kind == "tv" {
				res = tv
			}
			if len(res) > 0 {
				return linked(SourceFind, res[0].ID), nil
			}
		}
	}

	// Search: title + year, then original title, then without year.
	type attempt struct {
		q    string
		year int
	}
	attempts := []attempt{{it.Title, it.Year}}
	if it.OriginalTitle != "" && it.OriginalTitle != it.Title {
		attempts = append(attempts, attempt{it.OriginalTitle, it.Year})
	}
	if it.Year > 0 {
		attempts = append(attempts, attempt{it.Title, 0})
	}
	for _, a := range attempts {
		if strings.TrimSpace(a.q) == "" {
			continue
		}
		res, err := c.Search(ctx, kind, a.q, a.year)
		if err != nil {
			return Link{}, err
		}
		if len(res) > 0 {
			if len(res) > maxCandidates {
				res = res[:maxCandidates]
			}
			return Link{Status: StatusSuggested, Source: SourceSearch, Kind: kind, SeasonNumber: -1, Candidates: res}, nil
		}
	}
	return Link{Status: StatusUnmatched, Source: SourceSearch, SeasonNumber: -1}, nil
}

// linkSeasons links each season matching where (on items s) to its show's TMDB season.
func (l *Linker) linkSeasons(ctx context.Context, c *Client, where string, args []any, p Progress) error {
	rows, err := l.db.QueryContext(ctx, `SELECT s.rating_key, s.season_index,
			COALESCE(t.status, ''), COALESCE(t.tmdb_kind, ''), COALESCE(t.tmdb_id, 0)
		FROM items s LEFT JOIN tmdb_links t ON t.rating_key = s.parent_key
		WHERE s.type = 'season' AND `+where+`
		ORDER BY s.rating_key`, args...)
	if err != nil {
		return err
	}
	type season struct {
		key          string
		index        int
		parentStatus string
		parentKind   string
		parentID     int64
	}
	var seasons []season
	for rows.Next() {
		var s season
		if err := rows.Scan(&s.key, &s.index, &s.parentStatus, &s.parentKind, &s.parentID); err != nil {
			_ = rows.Close()
			return err
		}
		seasons = append(seasons, s)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	return l.parallel(ctx, len(seasons), func(i int) error {
		s := seasons[i]
		defer p.Add(1)
		link := Link{Status: StatusUnmatched, Source: SourceParent, SeasonNumber: -1}
		if s.parentStatus == StatusLinked && s.parentKind == "tv" {
			_, err := l.ensureEntity(ctx, c, "season", s.parentID, s.index)
			switch {
			case err == nil:
				link = Link{Status: StatusLinked, Source: SourceParent, Kind: "season", ID: s.parentID, SeasonNumber: s.index}
			case !errors.Is(err, ErrNotFound):
				return err
			}
		}
		return l.saveLink(ctx, s.key, link)
	})
}

// linkEpisodes links each episode matching where (on items e) to the episode
// of its season's cached TMDB entity. It makes no request: the season fetch
// cached the episodes.
func (l *Linker) linkEpisodes(ctx context.Context, where string, args []any, p Progress) error {
	rows, err := l.db.QueryContext(ctx, `SELECT e.rating_key, e.episode_index, COALESCE(t.tmdb_id, 0),
			COALESCE(t.season_number, -1), COALESCE(en.episodes, '[]')
		FROM items e
		LEFT JOIN tmdb_links t ON t.rating_key = e.parent_key AND t.status = 'linked' AND t.tmdb_kind = 'season'
		LEFT JOIN tmdb_entities en ON en.kind = 'season' AND en.tmdb_id = t.tmdb_id AND en.season_number = t.season_number
		WHERE e.type = 'episode' AND `+where+`
		ORDER BY e.rating_key`, args...)
	if err != nil {
		return err
	}
	type episode struct {
		key    string
		number int
		tvID   int64
		season int
		known  map[int]bool // episode numbers TMDB has in the season
	}
	var eps []episode
	numbers := map[string]map[int]bool{} // episodes JSON -> episode numbers, parsed once per season
	for rows.Next() {
		var e episode
		var raw string
		if err := rows.Scan(&e.key, &e.number, &e.tvID, &e.season, &raw); err != nil {
			_ = rows.Close()
			return err
		}
		if _, ok := numbers[raw]; !ok {
			var list []Episode
			_ = json.Unmarshal([]byte(raw), &list)
			numbers[raw] = map[int]bool{}
			for _, x := range list {
				numbers[raw][x.Number] = true
			}
		}
		e.known = numbers[raw]
		eps = append(eps, e)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, e := range eps {
		link := Link{Status: StatusUnmatched, Source: SourceParent, SeasonNumber: -1}
		if e.tvID > 0 && e.number > 0 && e.known[e.number] {
			link = Link{Status: StatusLinked, Source: SourceParent, Kind: "episode", ID: e.tvID,
				SeasonNumber: e.season, EpisodeNumber: e.number}
		}
		if err := l.saveLink(ctx, e.key, link); err != nil {
			return err
		}
		p.Add(1)
	}
	return ctx.Err()
}

// seasonLanguages returns the languages to fetch a show's episodes in, besides
// English: the target language of every show library and the show's original
// language (ISO 639-1).
//
// shortcut: a language added later (a new target language) reaches cached
// seasons only when they expire (MaxAge); refresh on a language change if
// that turns out to matter.
func (l *Linker) seasonLanguages(ctx context.Context, tvID int64) ([]string, error) {
	rows, err := l.db.QueryContext(ctx, `SELECT COALESCE(NULLIF(target_language, ''), language) FROM libraries
			WHERE type = 'show'
		UNION SELECT original_language FROM tmdb_entities WHERE kind = 'tv' AND tmdb_id = ?`, tvID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var lang string
		if err := rows.Scan(&lang); err != nil {
			return nil, err
		}
		lang, _, _ = strings.Cut(strings.ToLower(strings.ReplaceAll(lang, "_", "-")), "-") // fr-FR -> fr
		if len(lang) == 2 && lang != "en" && !slices.Contains(out, lang) {
			out = append(out, lang)
		}
	}
	slices.Sort(out)
	return out, rows.Err()
}

// ensureEntity fetches and caches an entity unless a fresh copy exists.
func (l *Linker) ensureEntity(ctx context.Context, c *Client, kind string, id int64, season int) (bool, error) {
	var fetched string
	err := l.db.QueryRowContext(ctx, `SELECT fetched_at FROM tmdb_entities WHERE kind = ? AND tmdb_id = ? AND season_number = ?`,
		kind, id, season).Scan(&fetched)
	if err == nil {
		if t, perr := time.Parse(time.RFC3339, fetched); perr == nil && l.now().Sub(t) < l.MaxAge {
			return false, nil
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	var e Entity
	if kind == "season" {
		langs, lerr := l.seasonLanguages(ctx, id)
		if lerr != nil {
			return false, lerr
		}
		e, err = c.Season(ctx, id, season, langs...)
	} else {
		e, err = c.Fetch(ctx, kind, id, season)
	}
	if err != nil {
		return false, err
	}
	return true, l.SaveEntity(ctx, e)
}

// SaveEntity stores (or replaces) a cached entity.
func (l *Linker) SaveEntity(ctx context.Context, e Entity) error {
	imgs, _ := json.Marshal(e.Images)
	trs, _ := json.Marshal(e.Translations)
	eps := []byte("[]")
	if e.Episodes != nil {
		eps, _ = json.Marshal(e.Episodes)
	}
	chars := []byte("[]")
	if len(e.Characters) > 0 {
		chars, _ = json.Marshal(e.Characters)
	}
	_, err := l.db.ExecContext(ctx, `INSERT INTO tmdb_entities (kind, tmdb_id, season_number, title, original_title,
			original_language, year, images, translations, episodes, characters, fetched_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(kind, tmdb_id, season_number) DO UPDATE SET title = excluded.title,
			original_title = excluded.original_title, original_language = excluded.original_language,
			year = excluded.year, images = excluded.images, translations = excluded.translations,
			episodes = excluded.episodes, characters = excluded.characters, fetched_at = excluded.fetched_at`,
		e.Kind, e.ID, e.SeasonNumber, e.Title, e.OriginalTitle, e.OriginalLanguage, e.Year,
		string(imgs), string(trs), string(eps), string(chars), l.now().UTC().Format(time.RFC3339))
	return err
}

func (l *Linker) saveLink(ctx context.Context, ratingKey string, link Link) error {
	cands := link.Candidates
	if cands == nil {
		cands = []Result{}
	}
	cj, _ := json.Marshal(cands)
	_, err := l.db.ExecContext(ctx, `INSERT INTO tmdb_links (rating_key, status, source, tmdb_kind, tmdb_id,
			season_number, episode_number, candidates, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(rating_key) DO UPDATE SET status = excluded.status, source = excluded.source,
			tmdb_kind = excluded.tmdb_kind, tmdb_id = excluded.tmdb_id, season_number = excluded.season_number,
			episode_number = excluded.episode_number, candidates = excluded.candidates, updated_at = excluded.updated_at`,
		ratingKey, link.Status, link.Source, link.Kind, link.ID, link.SeasonNumber, link.EpisodeNumber, string(cj),
		l.now().UTC().Format(time.RFC3339))
	return err
}

// Characters returns the cached main character names of a movie or show
// (kind movie or tv), none when it isn't cached.
func (l *Linker) Characters(ctx context.Context, kind string, id int64) ([]string, error) {
	var raw string
	err := l.db.QueryRowContext(ctx, `SELECT characters FROM tmdb_entities WHERE kind = ? AND tmdb_id = ? AND season_number = -1`,
		kind, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	return out, json.Unmarshal([]byte(raw), &out)
}
