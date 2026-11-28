// Package fanart talks to the fanart.tv API (v3) and caches the logos it
// offers for Plex items, as a second artwork source next to TMDB.
package fanart

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/metadatarr/metadatarr/internal/secret"
)

// DefaultBaseURL is the fanart.tv API root.
const DefaultBaseURL = "https://webservice.fanart.tv"

// Errors.
var (
	ErrNoKey        = errors.New("no fanart.tv API key configured")
	ErrUnauthorized = errors.New("fanart.tv rejected the API key")
	ErrNotFound     = errors.New("not found on fanart.tv")
)

// Entity kinds: fanart.tv looks movies up by TMDB (or IMDb) ID, shows by
// TVDB ID, and collections by TMDB collection ID on its movie endpoint.
const (
	KindMovie      = "movie"
	KindTV         = "tv"
	KindCollection = "collection"
)

// Image is one fanart.tv artwork. Only logos are kept for now.
type Image struct {
	Type     string `json:"type"` // logo | square
	ID       string `json:"id"`
	URL      string `json:"url"`
	Language string `json:"lang"` // ISO 639-1, "" = no text
	Likes    int    `json:"likes"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
}

// Entity is the artwork fanart.tv has for one movie or show.
type Entity struct {
	Kind   string  `json:"kind"` // movie | tv | collection
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Images []Image `json:"images"`
}

// Client is a throttled fanart.tv client. It is safe for concurrent use.
type Client struct {
	BaseURL string
	// APIKey is the project key; ClientKey is the user's optional personal
	// key (newer images reach it sooner).
	APIKey    secret.String
	ClientKey secret.String
	HTTP      *http.Client

	// Interval is the minimum delay between two requests (throttle).
	Interval time.Duration
	// MaxAttempts bounds retries on 429 and 5xx.
	MaxAttempts int
	// Backoff is the first retry delay; it doubles on each attempt.
	Backoff time.Duration

	mu   sync.Mutex
	next time.Time
}

// NewClient returns a client for the real fanart.tv API.
func NewClient(apiKey, clientKey secret.String) *Client {
	return &Client{
		BaseURL:     DefaultBaseURL,
		APIKey:      apiKey,
		ClientKey:   clientKey,
		HTTP:        &http.Client{Timeout: 20 * time.Second},
		Interval:    100 * time.Millisecond, // 10 requests/s
		MaxAttempts: 5,
		Backoff:     500 * time.Millisecond,
	}
}

func (c *Client) wait(ctx context.Context) error {
	c.mu.Lock()
	now := time.Now()
	at := c.next
	if at.Before(now) {
		at = now
	}
	c.next = at.Add(c.Interval)
	c.mu.Unlock()
	return sleep(ctx, time.Until(at))
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// get fetches path. The keys travel in headers, never in the URL, so they
// cannot leak through an error message.
func (c *Client) get(ctx context.Context, path string, out any) error {
	if !c.APIKey.IsSet() {
		return ErrNoKey
	}
	u := strings.TrimRight(c.BaseURL, "/") + path
	backoff := c.Backoff
	for attempt := 1; ; attempt++ {
		if err := c.wait(ctx); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return err
		}
		req.Header.Set("api-key", c.APIKey.Reveal())
		if c.ClientKey.IsSet() {
			req.Header.Set("client-key", c.ClientKey.Reveal())
		}
		req.Header.Set("Accept", "application/json")

		resp, err := c.HTTP.Do(req)
		if err != nil {
			if attempt >= c.MaxAttempts || ctx.Err() != nil {
				return fmt.Errorf("fanart.tv %s: %w", path, err)
			}
		} else {
			retry, err := handle(resp, path, out)
			if !retry || attempt >= c.MaxAttempts {
				return err
			}
			if ra := resp.Header.Get("Retry-After"); ra != "" {
				if s, perr := strconv.Atoi(ra); perr == nil && time.Duration(s)*time.Second > backoff {
					backoff = time.Duration(s) * time.Second
				}
			}
		}
		if err := sleep(ctx, backoff); err != nil {
			return err
		}
		backoff *= 2
	}
}

// handle consumes a response. It reports whether the request should be retried.
func handle(resp *http.Response, path string, out any) (bool, error) {
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusOK:
		if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out); err != nil {
			return false, fmt.Errorf("decode fanart.tv %s: %w", path, err)
		}
		return false, nil
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return false, ErrUnauthorized
	case resp.StatusCode == http.StatusNotFound:
		return false, ErrNotFound
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		return true, fmt.Errorf("fanart.tv %s: HTTP %d", path, resp.StatusCode)
	default:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		return false, fmt.Errorf("fanart.tv %s: HTTP %d", path, resp.StatusCode)
	}
}

type rawImage struct {
	ID    string `json:"id"`
	URL   string `json:"url"`
	Lang  string `json:"lang"`
	Likes string `json:"likes"`
}

// Image fields per kind: HD logos (800x310) first, then the older SD
// (400x155) ones, then square art (1000x1000).
var imageFields = map[string][]struct {
	typ, name     string
	width, height int
}{
	KindMovie:      {{"logo", "hdmovielogo", 800, 310}, {"logo", "movielogo", 400, 155}, {"square", "moviesquare", 1000, 1000}},
	KindCollection: {{"logo", "hdmovielogo", 800, 310}, {"logo", "movielogo", 400, 155}, {"square", "moviesquare", 1000, 1000}},
	KindTV:         {{"logo", "hdtvlogo", 800, 310}, {"logo", "clearlogo", 400, 155}, {"square", "tvsquare", 1000, 1000}},
}

// normLang maps fanart.tv's "no language" markers ("00", "") to "".
func normLang(l string) string {
	l = strings.ToLower(strings.TrimSpace(l))
	if l == "00" {
		return ""
	}
	return l
}

func parse(kind, id string, raw map[string]json.RawMessage) Entity {
	e := Entity{Kind: kind, ID: id, Images: []Image{}}
	if n, ok := raw["name"]; ok {
		_ = json.Unmarshal(n, &e.Name)
	}
	for _, f := range imageFields[kind] {
		var list []rawImage
		if err := json.Unmarshal(raw[f.name], &list); err != nil {
			continue
		}
		for _, im := range list {
			if !strings.HasPrefix(im.URL, "https://") {
				continue
			}
			likes, _ := strconv.Atoi(im.Likes)
			e.Images = append(e.Images, Image{Type: f.typ, ID: im.ID, URL: im.URL, Language: normLang(im.Lang),
				Likes: likes, Width: f.width, Height: f.height})
		}
	}
	// Most liked first, HD before SD on ties (stable on field order).
	sort.SliceStable(e.Images, func(i, j int) bool { return e.Images[i].Likes > e.Images[j].Likes })
	return e
}

// Fetch returns the logos and square art of a movie (id: TMDB or IMDb ID), a show (id: TVDB
// ID) or a collection (id: TMDB collection ID).
//
// Collections share the movie endpoint, and a TMDB collection ID can also be
// a TMDB movie ID. A collection lookup is therefore accepted only when the
// entry has no IMDb ID: collections never have one, movies almost always do.
// Otherwise it returns ErrNotFound.
func (c *Client) Fetch(ctx context.Context, kind, id string) (Entity, error) {
	var seg string
	switch kind {
	case KindMovie, KindCollection:
		seg = "movies"
	case KindTV:
		seg = "tv"
	default:
		return Entity{}, fmt.Errorf("unknown fanart.tv kind %q", kind)
	}
	var raw map[string]json.RawMessage
	if err := c.get(ctx, "/v3/"+seg+"/"+url.PathEscape(id), &raw); err != nil {
		return Entity{}, err
	}
	if kind == KindCollection {
		var imdb string
		_ = json.Unmarshal(raw["imdb_id"], &imdb)
		if strings.TrimSpace(imdb) != "" {
			return Entity{}, ErrNotFound // a movie with the same ID, not the collection
		}
	}
	return parse(kind, id, raw), nil
}

// testMovieID is a well-known movie (Fight Club) used to check a key.
const testMovieID = "550"

// Validate checks that the API key is accepted.
func (c *Client) Validate(ctx context.Context) error {
	_, err := c.Fetch(ctx, KindMovie, testMovieID)
	if errors.Is(err, ErrNotFound) {
		return nil // the key works; the movie is just unknown
	}
	return err
}

// PreviewURL returns fanart.tv's small preview of a full-size image URL.
func PreviewURL(full string) string {
	return strings.Replace(full, "assets.fanart.tv/fanart/", "assets.fanart.tv/preview/", 1)
}

// PageURL is the public fanart.tv page of an entity.
func PageURL(kind, id string) string {
	if kind == KindTV {
		return "https://fanart.tv/series/" + url.PathEscape(id)
	}
	return "https://fanart.tv/movie/" + url.PathEscape(id)
}
