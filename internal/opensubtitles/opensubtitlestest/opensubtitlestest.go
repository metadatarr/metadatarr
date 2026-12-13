// Package opensubtitlestest is a fake OpenSubtitles.com API for tests.
// Nothing here talks to the real service.
package opensubtitlestest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/opensubtitles"
)

// Fake is a fake OpenSubtitles.com accepting one API key and one login.
type Fake struct {
	*httptest.Server
	APIKey, Username, Password string

	mu   sync.Mutex
	subs []Sub
	// Remaining is the logged-in user's quota left (Allowed a day).
	Remaining, Allowed int
	// ResetTime is when the quota resets (reset_time_utc).
	ResetTime string
	// Fail429 makes the next n API requests answer 429.
	Fail429 int
	// Requests lists the API requests as "METHOD /path?query".
	Requests []string
	token    string
}

// Sub is a subtitle the fake knows: matched by any of its ids or hash.
type Sub struct {
	FileID         int64
	FileName       string
	Release        string
	Language       string
	Downloads      int
	FPS            float64
	MovieHash      string
	IMDbID, TMDBID string // without "tt"
	// An episode filed under its show: the show's ids and the numbers.
	ParentIMDbID    string
	Season, Episode int
	HearingImpaired bool
	Text            string
}

// New starts a fake; it is closed when the test ends.
func New(t *testing.T, apiKey, username, password string) *Fake {
	t.Helper()
	f := &Fake{APIKey: apiKey, Username: username, Password: password, Remaining: 20, Allowed: 20, ResetTime: "2026-11-27T00:00:00.000Z"}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/login", f.api(f.login))
	mux.HandleFunc("GET /api/v1/subtitles", f.api(f.search))
	mux.HandleFunc("POST /api/v1/download", f.api(f.download))
	mux.HandleFunc("GET /api/v1/infos/user", f.api(f.user))
	mux.HandleFunc("GET /api/v1/infos/formats", f.api(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"output_formats": []string{"srt"}}})
	}))
	mux.HandleFunc("GET /files/{id}", f.file)
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

// Client returns a client for cfg pointed at this fake, without throttle delays.
func (f *Fake) Client(cfg opensubtitles.Config) *opensubtitles.Client {
	c := opensubtitles.NewClient(cfg, "Metadatarr test")
	c.BaseURL = f.URL + "/api/v1"
	c.Interval, c.Backoff = 0, time.Millisecond
	return c
}

// Add registers subtitles.
func (f *Fake) Add(s ...Sub) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.subs = append(f.subs, s...)
}

// SetQuota sets Remaining and ResetTime while requests may run.
func (f *Fake) SetQuota(remaining int, reset string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Remaining, f.ResetTime = remaining, reset
}

// RequestsSoFar returns Requests.
func (f *Fake) RequestsSoFar() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.Requests...)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *Fake) api(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.Requests = append(f.Requests, r.Method+" "+strings.TrimPrefix(r.URL.Path, "/api/v1")+"?"+r.URL.RawQuery)
		fail := f.Fail429 > 0
		if fail {
			f.Fail429--
		}
		f.mu.Unlock()
		switch {
		case r.Header.Get("Api-Key") != f.APIKey:
			writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "bad key"})
		case r.Header.Get("User-Agent") == "":
			writeJSON(w, http.StatusForbidden, map[string]string{"message": "no user agent"})
		case fail:
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"message": "slow down"})
		default:
			h(w, r)
		}
	}
}

func (f *Fake) authed(r *http.Request) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.token != "" && r.Header.Get("Authorization") == "Bearer "+f.token
}

func (f *Fake) login(w http.ResponseWriter, r *http.Request) {
	var body struct{ Username, Password string }
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.Username != f.Username || body.Password != f.Password {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "bad login"})
		return
	}
	f.mu.Lock()
	f.token = "tok-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	tok := f.token
	f.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"token": tok, "base_url": "", "status": 200})
}

func (f *Fake) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	// Sorted keys and lower-case values, as the real API wants; percent-escapes may be either case.
	raw, _ := url.QueryUnescape(r.URL.RawQuery)
	if want, _ := url.QueryUnescape(q.Encode()); raw != want || raw != strings.ToLower(raw) {
		http.Redirect(w, r, r.URL.Path+"?"+strings.ToLower(q.Encode()), http.StatusMovedPermanently)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	data := []any{}
	for _, s := range f.subs {
		if q.Get("languages") != "" && s.Language != q.Get("languages") {
			continue
		}
		hash := q.Get("moviehash") != "" && q.Get("moviehash") == s.MovieHash
		id := (q.Get("imdb_id") != "" && q.Get("imdb_id") == s.IMDbID) || (q.Get("tmdb_id") != "" && q.Get("tmdb_id") == s.TMDBID) ||
			(q.Get("parent_imdb_id") != "" && q.Get("parent_imdb_id") == s.ParentIMDbID &&
				q.Get("season_number") == strconv.Itoa(s.Season) && q.Get("episode_number") == strconv.Itoa(s.Episode)) ||
			(q.Get("query") != "" && strings.Contains(strings.ToLower(s.Release), q.Get("query")))
		if !hash && !id {
			continue
		}
		data = append(data, map[string]any{"id": strconv.FormatInt(s.FileID, 10), "type": "subtitle", "attributes": map[string]any{
			"language": s.Language, "download_count": s.Downloads, "hearing_impaired": s.HearingImpaired, "fps": s.FPS,
			"release": s.Release, "moviehash_match": hash, "ai_translated": false, "machine_translated": false,
			"files": []map[string]any{{"file_id": s.FileID, "file_name": s.FileName}},
		}})
	}
	writeJSON(w, http.StatusOK, map[string]any{"total_count": len(data), "page": 1, "data": data})
}

func (f *Fake) download(w http.ResponseWriter, r *http.Request) {
	var body struct {
		FileID int64 `json:"file_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if f.Username != "" && !f.authed(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "login first"})
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Remaining <= 0 {
		writeJSON(w, http.StatusNotAcceptable, map[string]any{"message": "quota reached", "remaining": 0})
		return
	}
	for _, s := range f.subs {
		if s.FileID == body.FileID {
			f.Remaining--
			writeJSON(w, http.StatusOK, map[string]any{"link": f.URL + "/files/" + strconv.FormatInt(s.FileID, 10),
				"file_name": s.FileName, "requests": f.Allowed - f.Remaining, "remaining": f.Remaining})
			return
		}
	}
	writeJSON(w, http.StatusNotFound, map[string]string{"message": "no such file"})
}

func (f *Fake) user(w http.ResponseWriter, r *http.Request) {
	if !f.authed(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "login first"})
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"allowed_downloads": f.Allowed,
		"remaining_downloads": f.Remaining, "reset_time_utc": f.ResetTime}})
}

func (f *Fake) file(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.subs {
		if s.FileID == id {
			_, _ = w.Write([]byte(s.Text))
			return
		}
	}
	http.NotFound(w, r)
}
