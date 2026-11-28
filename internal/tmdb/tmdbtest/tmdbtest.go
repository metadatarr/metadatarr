// Package tmdbtest provides a fake TMDB API for tests. Nothing here talks to
// the real TMDB.
package tmdbtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/secret"
	"github.com/metadatarr/metadatarr/internal/tmdb"
)

// Entry is a fake TMDB movie, show or collection.
type Entry struct {
	Kind         string // movie | tv | collection
	ID           int64
	Title        string
	Year         int
	Language     string
	Images       []tmdb.Image
	Translations []tmdb.Translation
	TVDBID       int64    // shows: answered by /3/tv/{id}/external_ids (0: none)
	Characters   []string // served as credits (movies) or aggregate_credits (shows)
}

// Fake is a fake TMDB API.
type Fake struct {
	*httptest.Server
	Token string

	mu      sync.Mutex
	entries map[string]Entry          // "kind/id"
	seasons map[string][]tmdb.Image   // "tvID/n" -> images
	eps     map[string][]tmdb.Episode // "tvID/n" -> episodes, text per language
	finds   map[string]string         // external id -> "kind/id"
	limit   int                       // answer 429 to the next N requests
	// Requests counts requests per path (without query).
	Requests map[string]int
}

// New starts a fake TMDB accepting token; it is closed when the test ends.
func New(t *testing.T, token string) *Fake {
	t.Helper()
	f := &Fake{Token: token, entries: map[string]Entry{}, seasons: map[string][]tmdb.Image{}, eps: map[string][]tmdb.Episode{},
		finds: map[string]string{}, Requests: map[string]int{}}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

// Client returns a tmdb.Client pointed at the fake, without throttling.
func (f *Fake) Client(token secret.String) *tmdb.Client {
	c := tmdb.NewClient(token)
	c.BaseURL = f.URL
	c.Interval = 0
	c.Backoff = time.Millisecond
	return c
}

// Add registers an entry.
func (f *Fake) Add(e Entry) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entries[fmt.Sprintf("%s/%d", e.Kind, e.ID)] = e
}

// AddSeason registers a season of a show.
func (f *Fake) AddSeason(tvID int64, n int, images ...tmdb.Image) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seasons[fmt.Sprintf("%d/%d", tvID, n)] = images
}

// AddEpisodes sets the episodes of a registered season. Each translation is
// served for its language ("en" without a language parameter); a missing one
// answers TMDB's placeholder title ("Episode N") and no overview.
func (f *Fake) AddEpisodes(tvID int64, n int, eps ...tmdb.Episode) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.eps[fmt.Sprintf("%d/%d", tvID, n)] = eps
}

// AddFind maps an external ID (IMDb "tt…" or TVDB number) to an entry.
func (f *Fake) AddFind(externalID, kind string, id int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.finds[externalID] = fmt.Sprintf("%s/%d", kind, id)
}

// RateLimitNext makes the next n requests answer 429.
func (f *Fake) RateLimitNext(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.limit = n
}

// Count returns the number of requests made to path.
func (f *Fake) Count(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Requests[path]
}

func write(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func date(year int) string {
	if year == 0 {
		return ""
	}
	return fmt.Sprintf("%04d-01-01", year)
}

func summary(e Entry) map[string]any {
	m := map[string]any{"id": e.ID, "popularity": 1.0, "poster_path": "/p.jpg"}
	if e.Kind == "movie" {
		m["title"], m["original_title"], m["release_date"] = e.Title, e.Title, date(e.Year)
	} else {
		m["name"], m["original_name"], m["first_air_date"] = e.Title, e.Title, date(e.Year)
	}
	return m
}

func rawImages(imgs []tmdb.Image) map[string]any {
	out := map[string]any{"posters": []any{}, "backdrops": []any{}, "logos": []any{}}
	key := map[string]string{"poster": "posters", "backdrop": "backdrops", "logo": "logos"}
	for _, im := range imgs {
		var lang any
		if im.Language != "" {
			lang = im.Language
		}
		k := key[im.Type]
		out[k] = append(out[k].([]any), map[string]any{"file_path": im.FilePath, "iso_639_1": lang,
			"width": im.Width, "height": im.Height, "vote_average": im.Vote})
	}
	return out
}

func rawTranslations(trs []tmdb.Translation) map[string]any {
	list := []any{}
	for _, t := range trs {
		list = append(list, map[string]any{"iso_639_1": t.Language, "iso_3166_1": t.Region,
			"data": map[string]any{"title": t.Title, "name": t.Title, "overview": t.Overview, "tagline": t.Tagline}})
	}
	return map[string]any{"translations": list}
}

func (f *Fake) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Requests[r.URL.Path]++
	if r.Header.Get("Authorization") != "Bearer "+f.Token {
		w.WriteHeader(http.StatusUnauthorized)
		write(w, map[string]any{"success": false, "status_message": "Invalid API key"})
		return
	}
	if f.limit > 0 {
		f.limit--
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/3/"), "/"), "/")
	q := r.URL.Query()
	switch {
	case parts[0] == "authentication":
		write(w, map[string]any{"success": true})
	case parts[0] == "find" && len(parts) == 2:
		res := map[string]any{"movie_results": []any{}, "tv_results": []any{}}
		if key, ok := f.finds[parts[1]]; ok {
			e := f.entries[key]
			res[e.Kind+"_results"] = []any{summary(e)}
		}
		write(w, res)
	case parts[0] == "search" && len(parts) == 2:
		year, _ := strconv.Atoi(q.Get("year") + q.Get("first_air_date_year"))
		query := strings.ToLower(q.Get("query"))
		results := []any{}
		for _, e := range f.entries {
			if e.Kind == parts[1] && strings.Contains(strings.ToLower(e.Title), query) && (year == 0 || e.Year == year) {
				results = append(results, summary(e))
			}
		}
		write(w, map[string]any{"results": results})
	case len(parts) == 4 && parts[0] == "tv" && parts[2] == "season":
		imgs, ok := f.seasons[parts[1]+"/"+parts[3]]
		if !ok {
			http.NotFound(w, r)
			return
		}
		lang := q.Get("language")
		if lang == "" {
			lang = "en"
		}
		episodes := []any{}
		for _, ep := range f.eps[parts[1]+"/"+parts[3]] {
			name, overview := fmt.Sprintf("Episode %d", ep.Number), ""
			for _, t := range ep.Translations {
				if t.Language == lang {
					name, overview = t.Title, t.Overview
				}
			}
			episodes = append(episodes, map[string]any{"episode_number": ep.Number, "name": name,
				"overview": overview, "air_date": ep.AirDate, "still_path": ep.StillPath})
		}
		write(w, map[string]any{"name": "Season " + parts[3], "air_date": "2020-01-01", "images": rawImages(imgs),
			"episodes": episodes})
	case len(parts) >= 2:
		e, ok := f.entries[parts[0]+"/"+parts[1]]
		if !ok {
			http.NotFound(w, r)
			return
		}
		switch {
		case len(parts) == 3 && parts[2] == "images":
			write(w, rawImages(e.Images))
		case len(parts) == 3 && parts[2] == "external_ids":
			var tvdb any
			if e.TVDBID > 0 {
				tvdb = e.TVDBID
			}
			write(w, map[string]any{"id": e.ID, "tvdb_id": tvdb})
		case len(parts) == 3 && parts[2] == "translations":
			write(w, rawTranslations(e.Translations))
		case len(parts) == 2:
			out := summary(e)
			out["original_language"] = e.Language
			if strings.Contains(q.Get("append_to_response"), "images") {
				out["images"] = rawImages(e.Images)
				out["translations"] = rawTranslations(e.Translations)
			}
			cast := []any{}
			for _, c := range e.Characters {
				if e.Kind == "tv" {
					cast = append(cast, map[string]any{"roles": []any{map[string]any{"character": c}}})
				} else {
					cast = append(cast, map[string]any{"character": c})
				}
			}
			for _, a := range []string{"credits", "aggregate_credits"} {
				if slices.Contains(strings.Split(q.Get("append_to_response"), ","), a) {
					out[a] = map[string]any{"cast": cast}
				}
			}
			write(w, out)
		default:
			http.NotFound(w, r)
		}
	default:
		http.NotFound(w, r)
	}
}
