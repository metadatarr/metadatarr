// Package opensubtitles talks to the OpenSubtitles.com REST API (v1): search
// by movie hash, IMDb/TMDB id and language, download on an explicit click,
// and the daily download quota. Searches are cached in SQLite (see Service).
package opensubtitles

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/metadatarr/metadatarr/internal/secret"
)

// DefaultBaseURL is the OpenSubtitles.com API root.
const DefaultBaseURL = "https://api.opensubtitles.com/api/v1"

// Errors.
var (
	ErrNoKey        = errors.New("no OpenSubtitles.com API key configured")
	ErrUnauthorized = errors.New("OpenSubtitles.com rejected the API key or the login")
	ErrQuota        = errors.New("OpenSubtitles.com daily download quota reached")
)

// MaxFile bounds a downloaded subtitle file.
const MaxFile = 2 << 20

// Config is what a client needs; it is comparable, so a Service can tell
// when the settings changed.
type Config struct {
	APIKey   secret.String
	Username secret.String
	Password secret.String
}

// Subtitle is one search result (one file of an OpenSubtitles subtitle).
type Subtitle struct {
	FileID          int64   `json:"file_id"`
	FileName        string  `json:"file_name"`
	Release         string  `json:"release"`
	Language        string  `json:"language"`
	Downloads       int     `json:"downloads"`
	FPS             float64 `json:"fps"`
	HashMatch       bool    `json:"hash_match"`
	HearingImpaired bool    `json:"hearing_impaired"`
	MachineMade     bool    `json:"machine_made"` // AI or machine translated
}

// Query is a search. Empty fields are left out.
type Query struct {
	MovieHash string // 16 hex digits, see Hash
	IMDbID    string // "tt0133093" or "133093"
	TMDBID    string
	Language  string // ISO 639-1
	Text      string // title or release name, used when there is no id
	// An episode by its show's ids and its numbers: OpenSubtitles files many
	// episodes under the show rather than under the episode's own ids.
	ParentIMDbID, ParentTMDBID string
	Season, Episode            int
}

// Values encodes the query as OpenSubtitles wants it: lower case, keys
// sorted (url.Values.Encode sorts), ids without "tt" and leading zeros.
// Anything else costs a redirect.
func (q Query) Values() url.Values {
	v := url.Values{}
	set := func(k, s string) {
		if s = strings.ToLower(strings.TrimSpace(s)); s != "" {
			v.Set(k, s)
		}
	}
	set("moviehash", q.MovieHash)
	set("imdb_id", strings.TrimLeft(strings.TrimPrefix(strings.ToLower(q.IMDbID), "tt"), "0"))
	set("tmdb_id", strings.TrimLeft(q.TMDBID, "0"))
	set("languages", q.Language)
	set("parent_imdb_id", strings.TrimLeft(strings.TrimPrefix(strings.ToLower(q.ParentIMDbID), "tt"), "0"))
	set("parent_tmdb_id", strings.TrimLeft(q.ParentTMDBID, "0"))
	if v.Get("parent_imdb_id") != "" || v.Get("parent_tmdb_id") != "" {
		set("season_number", strconv.Itoa(q.Season))
		set("episode_number", strconv.Itoa(q.Episode))
	}
	if v.Get("imdb_id") == "" && v.Get("tmdb_id") == "" && v.Get("parent_imdb_id") == "" && v.Get("parent_tmdb_id") == "" {
		set("query", q.Text)
		if v.Get("query") != "" && q.Season > 0 { // a search by hand for an episode (#174)
			set("season_number", strconv.Itoa(q.Season))
			if q.Episode > 0 {
				set("episode_number", strconv.Itoa(q.Episode))
			}
		}
	}
	return v
}

// Quota is the user's daily download allowance.
type Quota struct {
	Allowed   int    `json:"allowed"`
	Remaining int    `json:"remaining"`
	ResetTime string `json:"reset_time,omitempty"`
}

// Client is a throttled OpenSubtitles.com client; it keeps its login token.
// It is safe for concurrent use.
type Client struct {
	BaseURL   string
	Config    Config
	UserAgent string // required by OpenSubtitles, e.g. "Metadatarr v1.2.3"
	HTTP      *http.Client

	// Interval is the minimum delay between two requests (OpenSubtitles
	// allows 5 per second).
	Interval time.Duration
	// MaxAttempts bounds retries on 429 and 5xx; Backoff is the first delay.
	MaxAttempts int
	Backoff     time.Duration

	mu      sync.Mutex
	next    time.Time
	token   secret.String
	tokenAt time.Time
}

// NewClient returns a client for the real API.
func NewClient(cfg Config, userAgent string) *Client {
	return &Client{BaseURL: DefaultBaseURL, Config: cfg, UserAgent: userAgent,
		HTTP:     &http.Client{Timeout: 30 * time.Second},
		Interval: 250 * time.Millisecond, MaxAttempts: 4, Backoff: time.Second}
}

func (c *Client) wait(ctx context.Context) error {
	c.mu.Lock()
	at := c.next
	if now := time.Now(); at.Before(now) {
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

// do sends one API call (body: JSON, or nil) with throttle and retries, and
// decodes the answer into out. The key and token travel in headers only, so
// they can't leak through an error message.
func (c *Client) do(ctx context.Context, method, path string, q url.Values, body, out any, auth bool) error {
	if !c.Config.APIKey.IsSet() {
		return ErrNoKey
	}
	u := strings.TrimRight(c.BaseURL, "/") + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var payload []byte
	if body != nil {
		payload, _ = json.Marshal(body)
	}
	backoff := c.Backoff
	for attempt := 1; ; attempt++ {
		if err := c.wait(ctx); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("Api-Key", c.Config.APIKey.Reveal())
		req.Header.Set("User-Agent", c.UserAgent)
		req.Header.Set("Accept", "application/json")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if auth {
			c.mu.Lock()
			tok := c.token
			c.mu.Unlock()
			if tok.IsSet() {
				req.Header.Set("Authorization", "Bearer "+tok.Reveal())
			}
		}
		resp, err := c.HTTP.Do(req)
		if err != nil {
			if attempt >= c.MaxAttempts || ctx.Err() != nil {
				return fmt.Errorf("opensubtitles %s: %w", path, err)
			}
		} else {
			retry, err := handle(resp, path, out)
			if !retry || attempt >= c.MaxAttempts {
				return err
			}
			if s, perr := strconv.Atoi(resp.Header.Get("Retry-After")); perr == nil && time.Duration(s)*time.Second > backoff {
				backoff = time.Duration(s) * time.Second
			}
		}
		if err := sleep(ctx, backoff); err != nil {
			return err
		}
		backoff *= 2
	}
}

// handle consumes a response and reports whether to retry it.
func handle(resp *http.Response, path string, out any) (bool, error) {
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated:
		if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out); err != nil {
			return false, fmt.Errorf("decode opensubtitles %s: %w", path, err)
		}
		return false, nil
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return false, ErrUnauthorized
	case resp.StatusCode == http.StatusNotAcceptable && path == "/download":
		return false, ErrQuota // 406: quota reached
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		return true, fmt.Errorf("opensubtitles %s: HTTP %d", path, resp.StatusCode)
	default:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		return false, fmt.Errorf("opensubtitles %s: HTTP %d", path, resp.StatusCode)
	}
}

// LoggedIn reports whether the client has a username and password.
func (c *Client) LoggedIn() bool { return c.Config.Username.IsSet() && c.Config.Password.IsSet() }

// login gets a token when credentials are set and the token is missing or
// older than a day (OpenSubtitles tokens last 24 h).
func (c *Client) login(ctx context.Context, force bool) error {
	if !c.LoggedIn() {
		return nil
	}
	c.mu.Lock()
	fresh := c.token.IsSet() && time.Since(c.tokenAt) < 23*time.Hour
	c.mu.Unlock()
	if fresh && !force {
		return nil
	}
	var res struct {
		Token   string `json:"token"`
		BaseURL string `json:"base_url"`
	}
	err := c.do(ctx, http.MethodPost, "/login", nil,
		map[string]string{"username": c.Config.Username.Reveal(), "password": c.Config.Password.Reveal()}, &res, false)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.token, c.tokenAt = secret.String(res.Token), time.Now()
	// VIP accounts get their own host; only an opensubtitles.com one is followed.
	if h := strings.ToLower(res.BaseURL); h != "" && (h == "api.opensubtitles.com" || strings.HasSuffix(h, ".opensubtitles.com")) &&
		c.BaseURL == DefaultBaseURL {
		c.BaseURL = "https://" + h + "/api/v1"
	}
	c.mu.Unlock()
	return nil
}

// authed runs an authenticated call, logging in again once on a 401.
func (c *Client) authed(ctx context.Context, method, path string, body, out any) error {
	if err := c.login(ctx, false); err != nil {
		return err
	}
	err := c.do(ctx, method, path, nil, body, out, true)
	if errors.Is(err, ErrUnauthorized) && c.LoggedIn() {
		if err := c.login(ctx, true); err != nil {
			return err
		}
		err = c.do(ctx, method, path, nil, body, out, true)
	}
	return err
}

type searchResponse struct {
	Data []struct {
		Attributes struct {
			Language        string  `json:"language"`
			DownloadCount   int     `json:"download_count"`
			HearingImpaired bool    `json:"hearing_impaired"`
			FPS             float64 `json:"fps"`
			Release         string  `json:"release"`
			MovieHashMatch  bool    `json:"moviehash_match"`
			AITranslated    bool    `json:"ai_translated"`
			MachineTrans    bool    `json:"machine_translated"`
			Files           []struct {
				FileID   int64  `json:"file_id"`
				FileName string `json:"file_name"`
			} `json:"files"`
		} `json:"attributes"`
	} `json:"data"`
}

// Search lists the first page of subtitles for a query, one entry per file.
func (c *Client) Search(ctx context.Context, q Query) ([]Subtitle, error) {
	var res searchResponse
	if err := c.do(ctx, http.MethodGet, "/subtitles", q.Values(), nil, &res, false); err != nil {
		return nil, err
	}
	out := []Subtitle{}
	for _, d := range res.Data {
		a := d.Attributes
		for _, f := range a.Files {
			out = append(out, Subtitle{FileID: f.FileID, FileName: f.FileName, Release: a.Release, Language: a.Language,
				Downloads: a.DownloadCount, FPS: a.FPS, HashMatch: a.MovieHashMatch, HearingImpaired: a.HearingImpaired,
				MachineMade: a.AITranslated || a.MachineTrans})
		}
	}
	return out, nil
}

// Download fetches one file. It costs one download of the daily quota, so
// it runs only on an explicit click. It returns the file and the quota left.
func (c *Client) Download(ctx context.Context, fileID int64) ([]byte, string, int, error) {
	var res struct {
		Link      string `json:"link"`
		FileName  string `json:"file_name"`
		Remaining int    `json:"remaining"`
	}
	if err := c.authed(ctx, http.MethodPost, "/download", map[string]int64{"file_id": fileID}, &res); err != nil {
		return nil, "", 0, err
	}
	link, err := url.Parse(res.Link)
	if err != nil || (link.Scheme != "https" && link.Scheme != "http") {
		return nil, "", 0, errors.New("opensubtitles download: no link")
	}
	if err := c.wait(ctx); err != nil {
		return nil, "", 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link.String(), nil)
	if err != nil {
		return nil, "", 0, err
	}
	req.Header.Set("User-Agent", c.UserAgent)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, "", 0, fmt.Errorf("opensubtitles file: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, "", 0, fmt.Errorf("opensubtitles file: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxFile+1))
	if err == nil && len(data) > MaxFile {
		err = errors.New("opensubtitles file: larger than 2 MB")
	}
	return data, res.FileName, res.Remaining, err
}

// Quota returns the logged-in user's download allowance (nil without a login).
func (c *Client) Quota(ctx context.Context) (*Quota, error) {
	if !c.LoggedIn() {
		return nil, nil
	}
	var res struct {
		Data struct {
			Allowed   int    `json:"allowed_downloads"`
			Remaining int    `json:"remaining_downloads"`
			ResetTime string `json:"reset_time_utc"`
		} `json:"data"`
	}
	if err := c.authed(ctx, http.MethodGet, "/infos/user", nil, &res); err != nil {
		return nil, err
	}
	return &Quota{Allowed: res.Data.Allowed, Remaining: res.Data.Remaining, ResetTime: res.Data.ResetTime}, nil
}

// Validate checks the API key, and the login when one is set (then it
// returns the quota).
func (c *Client) Validate(ctx context.Context) (*Quota, error) {
	if c.LoggedIn() {
		return c.Quota(ctx)
	}
	var out struct{}
	return nil, c.do(ctx, http.MethodGet, "/infos/formats", nil, nil, &out, false)
}

// HashChunk is how much of each end of the file the hash reads.
const HashChunk = 64 << 10

// Hash is the OpenSubtitles movie hash: the file size plus the 64-bit
// little-endian sums of its first and last 64 KB, as 16 hex digits. head and
// tail are those chunks (the whole file twice when it is smaller).
func Hash(size int64, head, tail []byte) string {
	h := uint64(size)
	for _, b := range [][]byte{head, tail} {
		for i := 0; i+8 <= len(b); i += 8 {
			h += binary.LittleEndian.Uint64(b[i:])
		}
	}
	return fmt.Sprintf("%016x", h)
}
