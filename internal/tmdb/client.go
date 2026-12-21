// Package tmdb talks to The Movie Database (API v3 with a v4 bearer token)
// and links Plex items to TMDB entities.
package tmdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/metadatarr/metadatarr/internal/secret"
)

// DefaultBaseURL is the TMDB API root.
const DefaultBaseURL = "https://api.themoviedb.org"

// Errors.
var (
	ErrNoToken      = errors.New("no TMDB token configured")
	ErrUnauthorized = errors.New("TMDB rejected the token")
	ErrNotFound     = errors.New("not found on TMDB")
)

// Client is a throttled TMDB client. It is safe for concurrent use.
type Client struct {
	BaseURL string
	Token   secret.String
	HTTP    *http.Client

	// Interval is the minimum delay between two requests (throttle).
	Interval time.Duration
	// MaxAttempts bounds retries on 429 and 5xx.
	MaxAttempts int
	// Backoff is the first retry delay; it doubles on each attempt.
	Backoff time.Duration

	mu   sync.Mutex
	next time.Time
}

// NewClient returns a client for the real TMDB API.
func NewClient(token secret.String) *Client {
	return &Client{
		BaseURL:     DefaultBaseURL,
		Token:       token,
		HTTP:        &http.Client{Timeout: 20 * time.Second},
		Interval:    50 * time.Millisecond, // 20 requests/s, well under TMDB's limit
		MaxAttempts: 5,
		Backoff:     500 * time.Millisecond,
	}
}

// wait blocks until the throttle allows another request.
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

func (c *Client) get(ctx context.Context, path string, q url.Values, out any) error {
	if !c.Token.IsSet() {
		return ErrNoToken
	}
	u := strings.TrimRight(c.BaseURL, "/") + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	backoff := c.Backoff
	for attempt := 1; ; attempt++ {
		if err := c.wait(ctx); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+c.Token.Reveal())
		req.Header.Set("Accept", "application/json")

		resp, err := c.HTTP.Do(req)
		if err != nil {
			if attempt >= c.MaxAttempts || ctx.Err() != nil {
				return fmt.Errorf("tmdb %s: %w", path, err)
			}
		} else {
			retry, err := c.handle(resp, path, out)
			if !retry {
				return err
			}
			if attempt >= c.MaxAttempts {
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
func (c *Client) handle(resp *http.Response, path string, out any) (bool, error) {
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusOK:
		if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out); err != nil {
			return false, fmt.Errorf("decode tmdb %s: %w", path, err)
		}
		return false, nil
	case resp.StatusCode == http.StatusUnauthorized:
		return false, ErrUnauthorized
	case resp.StatusCode == http.StatusNotFound:
		return false, ErrNotFound
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		return true, fmt.Errorf("tmdb %s: HTTP %d", path, resp.StatusCode)
	default:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		return false, fmt.Errorf("tmdb %s: HTTP %d", path, resp.StatusCode)
	}
}

// Validate checks that the token is accepted.
func (c *Client) Validate(ctx context.Context) error {
	var out struct {
		Success bool `json:"success"`
	}
	if err := c.get(ctx, "/3/authentication", nil, &out); err != nil {
		return err
	}
	if !out.Success {
		return ErrUnauthorized
	}
	return nil
}

// Result is a search or find result.
type Result struct {
	ID           int64   `json:"id"`
	Title        string  `json:"title"`
	OriginalName string  `json:"original_title"`
	Year         int     `json:"year"`
	PosterPath   string  `json:"poster_path"`
	Popularity   float64 `json:"popularity"`
	Overview     string  `json:"overview,omitempty"`
}

type rawResult struct {
	ID            int64   `json:"id"`
	Title         string  `json:"title"`
	Name          string  `json:"name"`
	OriginalTitle string  `json:"original_title"`
	OriginalName  string  `json:"original_name"`
	ReleaseDate   string  `json:"release_date"`
	FirstAirDate  string  `json:"first_air_date"`
	PosterPath    string  `json:"poster_path"`
	Popularity    float64 `json:"popularity"`
	Overview      string  `json:"overview"`
}

func yearOf(date string) int {
	if len(date) < 4 {
		return 0
	}
	y, _ := strconv.Atoi(date[:4])
	return y
}

func (r rawResult) result() Result {
	return Result{
		ID:           r.ID,
		Title:        firstNonEmpty(r.Title, r.Name),
		OriginalName: firstNonEmpty(r.OriginalTitle, r.OriginalName),
		Year:         yearOf(firstNonEmpty(r.ReleaseDate, r.FirstAirDate)),
		PosterPath:   r.PosterPath,
		Popularity:   r.Popularity,
		Overview:     r.Overview,
	}
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

func results(raw []rawResult) []Result {
	out := make([]Result, 0, len(raw))
	for _, r := range raw {
		out = append(out, r.result())
	}
	return out
}

// Find resolves an external ID (source: "imdb_id" or "tvdb_id") and returns
// the movie and TV results.
func (c *Client) Find(ctx context.Context, externalID, source string) (movies, tv []Result, err error) {
	var out struct {
		Movie []rawResult `json:"movie_results"`
		TV    []rawResult `json:"tv_results"`
	}
	q := url.Values{"external_source": {source}}
	if err := c.get(ctx, "/3/find/"+url.PathEscape(externalID), q, &out); err != nil {
		return nil, nil, err
	}
	return results(out.Movie), results(out.TV), nil
}

// Search searches movies, TV shows or collections (kind: "movie", "tv",
// "collection"). year is ignored when 0.
func (c *Client) Search(ctx context.Context, kind, query string, year int) ([]Result, error) {
	q := url.Values{"query": {query}, "include_adult": {"false"}}
	if year > 0 {
		switch kind {
		case "movie":
			q.Set("year", strconv.Itoa(year))
		case "tv":
			q.Set("first_air_date_year", strconv.Itoa(year))
		}
	}
	var out struct {
		Results []rawResult `json:"results"`
	}
	if err := c.get(ctx, "/3/search/"+kind, q, &out); err != nil {
		return nil, err
	}
	return results(out.Results), nil
}

// Image is one TMDB artwork.
type Image struct {
	Type     string  `json:"type"` // poster | backdrop | logo
	FilePath string  `json:"file_path"`
	Language string  `json:"lang"` // ISO 639-1, "" = no text
	Width    int     `json:"width"`
	Height   int     `json:"height"`
	Vote     float64 `json:"vote"`
}

// Translation holds localised text for one language.
type Translation struct {
	Language string `json:"lang"`
	Region   string `json:"region"`
	Title    string `json:"title,omitempty"`
	Overview string `json:"overview,omitempty"`
	Tagline  string `json:"tagline,omitempty"`
}

// Entity is a TMDB movie, show, season or collection with its artwork and
// translations.
type Entity struct {
	Kind             string        `json:"kind"` // movie | tv | season | collection
	ID               int64         `json:"id"`
	SeasonNumber     int           `json:"season_number"` // -1 unless Kind == season
	Title            string        `json:"title"`
	OriginalTitle    string        `json:"original_title"`
	OriginalLanguage string        `json:"original_language"`
	Year             int           `json:"year"`
	Images           []Image       `json:"images"`
	Translations     []Translation `json:"translations"`
	Episodes         []Episode     `json:"episodes,omitempty"` // seasons only
	// Characters are the main characters' names, top-billed first (movies and
	// shows; for AI subtitle translation, #20).
	Characters []string `json:"characters,omitempty"`
}

// maxCharacters is how many top-billed character names are kept.
const maxCharacters = 15

type rawCredits struct {
	Cast []struct {
		Character string `json:"character"`
		Roles     []struct {
			Character string `json:"character"`
		} `json:"roles"` // aggregate_credits (shows)
	} `json:"cast"`
}

// characters returns the distinct character names of the top-billed cast.
func (rc rawCredits) characters() []string {
	out := []string{}
	for _, c := range rc.Cast {
		name := c.Character
		if name == "" && len(c.Roles) > 0 {
			name = c.Roles[0].Character
		}
		// "Jonas Kahnwald (young)" / "Himself": keep the name, drop the note.
		name, _, _ = strings.Cut(name, " (")
		if name = strings.TrimSpace(name); name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
		if len(out) == maxCharacters {
			break
		}
	}
	return out
}

// Episode is one episode of a TMDB season, with its title and overview in
// each fetched language.
type Episode struct {
	Number       int           `json:"number"`
	AirDate      string        `json:"air_date"` // YYYY-MM-DD, "" if unknown
	StillPath    string        `json:"still_path"`
	Translations []Translation `json:"translations"`
}

// genericTitle matches placeholder episode titles: "Episode 5", "Épisode 5",
// "Ep. 05", "5", "S01E05", "第5話".
var genericTitle = regexp.MustCompile(`(?i)^\s*(?:(?:\p{L}+\.?\s*)?\d+|s\d+\s*e\d+|第\s*\d+\s*[話话集回])\s*$`)

// GenericTitle reports whether an episode title is a placeholder that only
// carries the episode number.
func GenericTitle(s string) bool { return genericTitle.MatchString(s) }

type rawImage struct {
	FilePath    string  `json:"file_path"`
	ISO6391     *string `json:"iso_639_1"`
	Width       int     `json:"width"`
	Height      int     `json:"height"`
	VoteAverage float64 `json:"vote_average"`
}

type rawImages struct {
	Posters   []rawImage `json:"posters"`
	Backdrops []rawImage `json:"backdrops"`
	Logos     []rawImage `json:"logos"`
}

func (ri rawImages) images() []Image {
	out := []Image{}
	add := func(kind string, list []rawImage) {
		for _, im := range list {
			lang := ""
			if im.ISO6391 != nil {
				lang = *im.ISO6391
			}
			out = append(out, Image{Type: kind, FilePath: im.FilePath, Language: lang,
				Width: im.Width, Height: im.Height, Vote: im.VoteAverage})
		}
	}
	add("poster", ri.Posters)
	add("backdrop", ri.Backdrops)
	add("logo", ri.Logos)
	return out
}

type rawTranslations struct {
	Translations []struct {
		ISO31661 string `json:"iso_3166_1"`
		ISO6391  string `json:"iso_639_1"`
		Data     struct {
			Title    string `json:"title"`
			Name     string `json:"name"`
			Overview string `json:"overview"`
			Tagline  string `json:"tagline"`
		} `json:"data"`
	} `json:"translations"`
}

func (rt rawTranslations) translations() []Translation {
	out := []Translation{}
	for _, t := range rt.Translations {
		tr := Translation{Language: t.ISO6391, Region: t.ISO31661,
			Title: firstNonEmpty(t.Data.Title, t.Data.Name), Overview: t.Data.Overview, Tagline: t.Data.Tagline}
		if tr.Title != "" || tr.Overview != "" || tr.Tagline != "" {
			out = append(out, tr)
		}
	}
	return out
}

// Movie fetches a movie with its images and translations.
func (c *Client) Movie(ctx context.Context, id int64) (Entity, error) {
	return c.withAppends(ctx, "movie", id)
}

// TV fetches a show with its images and translations.
func (c *Client) TV(ctx context.Context, id int64) (Entity, error) {
	return c.withAppends(ctx, "tv", id)
}

func (c *Client) withAppends(ctx context.Context, kind string, id int64) (Entity, error) {
	var out struct {
		rawResult
		OriginalLanguage string          `json:"original_language"`
		Images           rawImages       `json:"images"`
		Translations     rawTranslations `json:"translations"`
		Credits          rawCredits      `json:"credits"`
		AggregateCredits rawCredits      `json:"aggregate_credits"`
	}
	credits := "credits"
	if kind == "tv" {
		credits = "aggregate_credits" // every season's cast, not only the last one's
	}
	q := url.Values{"append_to_response": {"images,translations," + credits}}
	if err := c.get(ctx, fmt.Sprintf("/3/%s/%d", kind, id), q, &out); err != nil {
		return Entity{}, err
	}
	r := out.result()
	return Entity{Kind: kind, ID: id, SeasonNumber: -1, Title: r.Title, OriginalTitle: r.OriginalName,
		OriginalLanguage: out.OriginalLanguage, Year: r.Year,
		Images: out.Images.images(), Translations: out.Translations.translations(),
		Characters: append(out.Credits.characters(), out.AggregateCredits.characters()...)}, nil
}

// Collection fetches a collection with its images and translations
// (collections do not support append_to_response).
func (c *Client) Collection(ctx context.Context, id int64) (Entity, error) {
	var details rawResult
	if err := c.get(ctx, fmt.Sprintf("/3/collection/%d", id), nil, &details); err != nil {
		return Entity{}, err
	}
	var imgs rawImages
	if err := c.get(ctx, fmt.Sprintf("/3/collection/%d/images", id), nil, &imgs); err != nil {
		return Entity{}, err
	}
	var trs rawTranslations
	if err := c.get(ctx, fmt.Sprintf("/3/collection/%d/translations", id), nil, &trs); err != nil {
		return Entity{}, err
	}
	r := details.result()
	return Entity{Kind: "collection", ID: id, SeasonNumber: -1, Title: r.Title, OriginalTitle: r.OriginalName,
		Images: imgs.images(), Translations: trs.translations()}, nil
}

type rawSeason struct {
	Name     string    `json:"name"`
	AirDate  string    `json:"air_date"`
	Images   rawImages `json:"images"`
	Episodes []struct {
		EpisodeNumber int    `json:"episode_number"`
		Name          string `json:"name"`
		Overview      string `json:"overview"`
		AirDate       string `json:"air_date"`
		StillPath     string `json:"still_path"`
	} `json:"episodes"`
}

// Season fetches a show season with its images and episodes. The episodes'
// titles and overviews are read in English (TMDB's default) and in each of
// langs (ISO 639-1), one request per language. TMDB answers a missing
// translation with a placeholder title ("Episode 5") and no overview: those
// are left out.
func (c *Client) Season(ctx context.Context, tvID int64, number int, langs ...string) (Entity, error) {
	path := fmt.Sprintf("/3/tv/%d/season/%d", tvID, number)
	var out rawSeason
	if err := c.get(ctx, path, url.Values{"append_to_response": {"images"}}, &out); err != nil {
		return Entity{}, err
	}
	e := Entity{Kind: "season", ID: tvID, SeasonNumber: number, Title: out.Name, Year: yearOf(out.AirDate),
		Images: out.Images.images(), Translations: []Translation{}, Episodes: []Episode{}}
	pos := map[int]int{}
	add := func(lang string, s rawSeason) {
		for _, ep := range s.Episodes {
			i, ok := pos[ep.EpisodeNumber]
			if !ok {
				i, pos[ep.EpisodeNumber] = len(e.Episodes), len(e.Episodes)
				e.Episodes = append(e.Episodes, Episode{Number: ep.EpisodeNumber, AirDate: ep.AirDate,
					StillPath: ep.StillPath, Translations: []Translation{}})
			}
			tr := Translation{Language: lang, Overview: strings.TrimSpace(ep.Overview)}
			if !GenericTitle(ep.Name) {
				tr.Title = strings.TrimSpace(ep.Name)
			}
			if tr.Title != "" || tr.Overview != "" {
				e.Episodes[i].Translations = append(e.Episodes[i].Translations, tr)
			}
		}
	}
	add("en", out)
	for _, lang := range langs {
		if lang == "en" {
			continue
		}
		var tr rawSeason
		if err := c.get(ctx, path, url.Values{"language": {lang}}, &tr); err != nil {
			return Entity{}, err
		}
		add(lang, tr)
	}
	return e, nil
}

// Fetch fetches any entity kind.
func (c *Client) Fetch(ctx context.Context, kind string, id int64, season int) (Entity, error) {
	switch kind {
	case "movie":
		return c.Movie(ctx, id)
	case "tv":
		return c.TV(ctx, id)
	case "collection":
		return c.Collection(ctx, id)
	case "season":
		return c.Season(ctx, id, season)
	}
	return Entity{}, fmt.Errorf("unknown TMDB kind %q", kind)
}

// TVDBID returns the TVDB ID of a TMDB show ("" if TMDB has none).
func (c *Client) TVDBID(ctx context.Context, tvID int64) (string, error) {
	var out struct {
		TVDBID *int64 `json:"tvdb_id"`
	}
	if err := c.get(ctx, fmt.Sprintf("/3/tv/%d/external_ids", tvID), nil, &out); err != nil {
		return "", err
	}
	if out.TVDBID == nil || *out.TVDBID <= 0 {
		return "", nil
	}
	return strconv.FormatInt(*out.TVDBID, 10), nil
}

// ImageBase is where TMDB serves artwork; append a size and the file path.
const ImageBase = "https://image.tmdb.org/t/p/"

// ImageURL returns the URL of a TMDB image at a size ("w185", "original"…).
func ImageURL(filePath, size string) string {
	if filePath == "" {
		return ""
	}
	return ImageBase + size + filePath
}

// URL is the public TMDB page of an entity (season and episode numbers only
// count for those kinds).
func URL(kind string, id int64, season, episode int) string {
	switch kind {
	case "episode":
		return fmt.Sprintf("https://www.themoviedb.org/tv/%d/season/%d/episode/%d", id, season, episode)
	case "season":
		return fmt.Sprintf("https://www.themoviedb.org/tv/%d/season/%d", id, season)
	default:
		return fmt.Sprintf("https://www.themoviedb.org/%s/%d", kind, id)
	}
}
