// Package fanarttest provides a fake fanart.tv API for tests. Nothing here
// talks to the real fanart.tv.
package fanarttest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/fanart"
	"github.com/metadatarr/metadatarr/internal/secret"
)

// Logo is a fake logo. HD selects the hd* field, Lang "" is sent as "00".
type Logo struct {
	ID    string
	Lang  string
	Likes int
	HD    bool
	// Square makes it square art (moviesquare, tvsquare) instead of a logo.
	Square bool
}

// Fake is a fake fanart.tv API.
type Fake struct {
	*httptest.Server
	APIKey string

	mu       sync.Mutex
	entries  map[string][]Logo // "movies/550", "tv/81189"
	imdb     map[string]string // entry key -> IMDb ID (movies only)
	limit    int
	requests map[string]int
	// ClientKeys records the client-key header of each request.
	ClientKeys []string
}

// New starts a fake fanart.tv accepting apiKey; it is closed when the test ends.
func New(t *testing.T, apiKey string) *Fake {
	t.Helper()
	f := &Fake{APIKey: apiKey, entries: map[string][]Logo{}, imdb: map[string]string{}, requests: map[string]int{}}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

// Client returns a fanart.Client pointed at the fake, without throttling.
func (f *Fake) Client(apiKey, clientKey secret.String) *fanart.Client {
	c := fanart.NewClient(apiKey, clientKey)
	c.BaseURL = f.URL
	c.Interval = 0
	c.Backoff = time.Millisecond
	return c
}

// AddMovie registers a movie by TMDB or IMDb ID. Like on fanart.tv, the
// entry has an IMDb ID.
func (f *Fake) AddMovie(id string, logos ...Logo) {
	f.add("movies/"+id, logos)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.imdb["movies/"+id] = "tt" + id
}

// AddCollection registers a collection by TMDB collection ID (on the movie
// endpoint, without an IMDb ID, like on fanart.tv).
func (f *Fake) AddCollection(id string, logos ...Logo) { f.add("movies/"+id, logos) }

// AddTV registers a show by TVDB ID.
func (f *Fake) AddTV(tvdbID string, logos ...Logo) { f.add("tv/"+tvdbID, logos) }

func (f *Fake) add(key string, logos []Logo) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entries[key] = logos
}

// RateLimitNext makes the next n requests answer 429.
func (f *Fake) RateLimitNext(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.limit = n
}

// Count returns the number of requests made to path (e.g. "/v3/movies/550").
func (f *Fake) Count(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests[path]
}

// LogoURL is the asset URL the fake gives a logo.
func LogoURL(key, id string) string {
	return "https://assets.fanart.tv/fanart/" + key + "/logo-" + id + ".png"
}

func (f *Fake) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests[r.URL.Path]++
	f.ClientKeys = append(f.ClientKeys, r.Header.Get("client-key"))
	w.Header().Set("Content-Type", "application/json")
	if r.Header.Get("api-key") != f.APIKey || r.URL.Query().Has("api_key") {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "error", "error message": "Invalid API key"})
		return
	}
	if f.limit > 0 {
		f.limit--
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	key := strings.TrimPrefix(r.URL.Path, "/v3/")
	logos, ok := f.entries[key]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "error", "error message": "Not found"})
		return
	}
	hd, sd, sq := "hdmovielogo", "movielogo", "moviesquare"
	if strings.HasPrefix(key, "tv/") {
		hd, sd, sq = "hdtvlogo", "clearlogo", "tvsquare"
	}
	out := map[string]any{"name": "Fake " + key, hd: []any{}, sd: []any{}, sq: []any{}}
	if strings.HasPrefix(key, "movies/") {
		out["imdb_id"] = f.imdb[key] // "" for collections
	}
	for _, l := range logos {
		lang := l.Lang
		if lang == "" {
			lang = "00"
		}
		field := sd
		if l.Square {
			field = sq
		} else if l.HD {
			field = hd
		}
		out[field] = append(out[field].([]any), map[string]string{"id": l.ID, "url": LogoURL(key, l.ID),
			"lang": lang, "likes": strconv.Itoa(l.Likes)})
	}
	_ = json.NewEncoder(w).Encode(out)
}
