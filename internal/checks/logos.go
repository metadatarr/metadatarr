package checks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/metadatarr/metadatarr/internal/fanart"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/tmdb"
)

// Missing-logo buckets.
const (
	BucketInLanguage    = "in_language"    // a provider has a logo in the target language (or a textless one)
	BucketOtherLanguage = "other_language" // providers have logos, none usable in the target language
	BucketNoneOnTMDB    = "none_on_tmdb"   // linked to TMDB, and neither TMDB nor fanart.tv has a logo
	BucketNotLinked     = "not_linked"     // no logo found, and not linked (or TMDB data missing): unknown
	BucketFixable       = "fixable"        // filter only: in_language + other_language
)

// MaxLogosPerItem bounds the logo candidates returned per item.
const MaxLogosPerItem = 12

// Logo sources.
const (
	SourceTMDB   = "tmdb"
	SourceFanart = "fanart"
	SourcePlex   = "plex" // offered by Plex's own agents (GET .../clearLogos)
)

// LogoCandidate is a logo a provider offers for an item.
type LogoCandidate struct {
	Source     string `json:"source"`              // tmdb | fanart | plex
	FilePath   string `json:"file_path,omitempty"` // TMDB only: what the apply route takes
	ID         string `json:"id,omitempty"`        // Plex only: the option's ratingKey, what the apply route takes
	Provider   string `json:"provider,omitempty"`  // Plex only: the agent that offered it, if Plex says
	URL        string `json:"url"`                 // full size (what Plex downloads; for Plex, the image proxy)
	PreviewURL string `json:"preview_url"`         // small, for lists
	Language   string `json:"lang"`                // ISO 639-1, "" = no text (or unknown, see LangUnknown)
	// LangUnknown: the provider does not say (Plex never does).
	LangUnknown bool    `json:"lang_unknown,omitempty"`
	Width       int     `json:"width"` // 0 = unknown (Plex)
	Height      int     `json:"height"`
	Vote        float64 `json:"vote"`  // TMDB vote average
	Likes       int     `json:"likes"` // fanart.tv likes
}

// FanartRef is the fanart.tv entity of an item.
type FanartRef struct {
	Kind string `json:"kind"` // movie | tv | collection
	ID   string `json:"id"`
	URL  string `json:"url"`
}

func tmdbCandidates(imgs []tmdb.Image) []LogoCandidate {
	out := make([]LogoCandidate, 0, len(imgs))
	for _, im := range imgs {
		out = append(out, LogoCandidate{Source: SourceTMDB, FilePath: im.FilePath,
			URL: tmdb.ImageURL(im.FilePath, "original"), PreviewURL: tmdb.ImageURL(im.FilePath, "w185"),
			Language: im.Language, Width: im.Width, Height: im.Height, Vote: im.Vote})
	}
	return out
}

// fanartCandidates returns the fanart.tv images of one type (logo or square).
func fanartCandidates(imgs []fanart.Image, typ string) []LogoCandidate {
	out := make([]LogoCandidate, 0, len(imgs))
	for _, im := range imgs {
		if im.Type != typ {
			continue
		}
		out = append(out, LogoCandidate{Source: SourceFanart, URL: im.URL, PreviewURL: fanart.PreviewURL(im.URL),
			Language: im.Language, Width: im.Width, Height: im.Height, Likes: im.Likes})
	}
	return out
}

// PlexLogoURL is the image-proxy URL of one of the logos Plex offers for an
// item, at width w.
func PlexLogoURL(ratingKey, id string, w int) string {
	return fmt.Sprintf("/api/items/%s/plex-logos/image?id=%s&w=%d", url.PathEscape(ratingKey), url.QueryEscape(id), w)
}

// plexCandidates turns the stored Plex options into candidates. The selected
// one is the item's current logo, so it is left out.
func plexCandidates(ratingKey, raw string) []LogoCandidate {
	var opts []plex.ArtworkOption
	_ = json.Unmarshal([]byte(raw), &opts)
	out := make([]LogoCandidate, 0, len(opts))
	for _, o := range opts {
		if o.Selected || o.RatingKey == "" {
			continue
		}
		out = append(out, LogoCandidate{Source: SourcePlex, ID: o.RatingKey, Provider: o.Provider,
			URL: PlexLogoURL(ratingKey, o.RatingKey, 1280), PreviewURL: PlexLogoURL(ratingKey, o.RatingKey, 300),
			LangUnknown: true})
	}
	return out
}

// LogoItem is an item without a Plex logo, with the logo candidates of every
// provider.
type LogoItem struct {
	RatingKey      string          `json:"rating_key"`
	LibraryKey     string          `json:"library_key"`
	Type           string          `json:"type"`
	Title          string          `json:"title"`
	Year           int             `json:"year"`
	ScannedAt      string          `json:"scanned_at"` // busts the cached thumbnail after an edit
	HasPoster      bool            `json:"has_poster"`
	TargetLanguage string          `json:"target_language"`
	Bucket         string          `json:"bucket"`
	Link           tmdb.LinkView   `json:"link"`
	Fanart         *FanartRef      `json:"fanart"`     // nil when fanart.tv has nothing for the item
	Logos          []LogoCandidate `json:"logos"`      // best first, at most MaxLogosPerItem
	LogoCount      int             `json:"logo_count"` // all logos, every provider
}

// LogoFilter selects items in the missing-logo view. Bucket is one of the
// Bucket* constants or "" (all).
type LogoFilter struct {
	Library string
	Type    string // "", movie, show or collection
	Bucket  string
	Query   string
	Limit   int
	Offset  int
}

// LogoLibrary is a library with its number of items missing a logo.
type LogoLibrary struct {
	Key     string `json:"key"`
	Title   string `json:"title"`
	Missing int    `json:"missing"`
	Fixable int    `json:"fixable"`
}

// LogoReport is the missing-logo view.
type LogoReport struct {
	Items     []LogoItem     `json:"items"`
	Total     int            `json:"total"`  // items matching the whole filter
	Counts    map[string]int `json:"counts"` // per bucket, for the library/type/query filter
	Libraries []LogoLibrary  `json:"libraries"`
}

// langRank orders languages: target, then textless, then the others.
func langRank(lang, target string) int {
	switch {
	case target != "" && NormLang(lang) == target:
		return 0
	case lang == "":
		return 1
	default:
		return 2
	}
}

// rankImages orders TMDB images: target language, then textless, then other
// languages; higher votes and wider images first.
func rankImages(imgs []tmdb.Image, target string) {
	sort.SliceStable(imgs, func(i, j int) bool {
		a, b := imgs[i], imgs[j]
		if ra, rb := langRank(a.Language, target), langRank(b.Language, target); ra != rb {
			return ra < rb
		}
		if a.Vote != b.Vote {
			return a.Vote > b.Vote
		}
		return a.Width > b.Width
	})
}

// candRank orders a candidate's language: target, textless, unknown (Plex),
// then the others.
func candRank(c LogoCandidate, target string) int {
	if c.LangUnknown {
		return 2
	}
	if r := langRank(c.Language, target); r < 2 {
		return r
	}
	return 3
}

// rankLogos orders logo candidates by language (target, textless, unknown,
// others), then TMDB before fanart.tv before Plex (their scores are not
// comparable), then by votes or likes and width.
func rankLogos(logos []LogoCandidate, target string) {
	src := map[string]int{SourceTMDB: 0, SourceFanart: 1, SourcePlex: 2}
	sort.SliceStable(logos, func(i, j int) bool {
		a, b := logos[i], logos[j]
		if ra, rb := candRank(a, target), candRank(b, target); ra != rb {
			return ra < rb
		}
		if sa, sb := src[a.Source], src[b.Source]; sa != sb {
			return sa < sb
		}
		if a.Vote != b.Vote {
			return a.Vote > b.Vote
		}
		if a.Likes != b.Likes {
			return a.Likes > b.Likes
		}
		return a.Width > b.Width
	})
}

// bucketOf sorts an item by what the providers can offer. Any logo makes it
// fixable, even when the item is not linked to TMDB (fanart.tv finds shows by
// their TVDB ID, Plex offers its agents' logos). A logo of unknown language
// (Plex) counts as "other languages".
func bucketOf(linked, hasEntity bool, logos []LogoCandidate, target string) string {
	for _, c := range logos {
		if candRank(c, target) < 2 {
			return BucketInLanguage
		}
	}
	switch {
	case len(logos) > 0:
		return BucketOtherLanguage
	case !linked || !hasEntity:
		return BucketNotLinked
	}
	return BucketNoneOnTMDB
}

func matchesBucket(bucket, filter string) bool {
	switch filter {
	case "":
		return true
	case BucketFixable:
		return bucket == BucketInLanguage || bucket == BucketOtherLanguage
	}
	return bucket == filter
}

// MissingLogos lists movies, shows and collections that have no Plex logo,
// bucketed by what TMDB can offer.
func (e *Engine) MissingLogos(ctx context.Context, f LogoFilter) (LogoReport, error) {
	switch f.Bucket {
	case "", BucketInLanguage, BucketOtherLanguage, BucketNoneOnTMDB, BucketNotLinked, BucketFixable:
	default:
		return LogoReport{}, fmt.Errorf("%w: bucket %q", ErrInvalidFilter, f.Bucket)
	}
	switch f.Type {
	case "", "movie", "show", "collection":
	default:
		return LogoReport{}, fmt.Errorf("%w: type %q", ErrInvalidFilter, f.Type)
	}

	// Every library's effective target language.
	targets := map[string]string{}
	titles := map[string]string{}
	var libOrder []string
	rows, err := e.db.QueryContext(ctx, `SELECT key, title, language, target_language FROM libraries ORDER BY title`)
	if err != nil {
		return LogoReport{}, err
	}
	for rows.Next() {
		var key, title, lang, target string
		if err := rows.Scan(&key, &title, &lang, &target); err != nil {
			_ = rows.Close()
			return LogoReport{}, err
		}
		if target == "" {
			target = NormLang(lang)
		}
		targets[key], titles[key] = target, title
		libOrder = append(libOrder, key)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return LogoReport{}, err
	}

	// Candidates: every top-level item without a clearLogo, all libraries
	// (needed for the per-library counts); TMDB logos extracted in SQL, plus
	// the cached fanart.tv logos.
	rows, err = e.db.QueryContext(ctx, `SELECT i.rating_key, i.library_key, i.type, i.title, i.original_title, i.year, i.scanned_at,
			i.thumb != '' OR EXISTS (SELECT 1 FROM json_each(i.images) WHERE value = 'coverPoster'),
			COALESCE(t.status, ''), COALESCE(t.source, ''), COALESCE(t.tmdb_kind, ''), COALESCE(t.tmdb_id, 0),
			en.tmdb_id IS NOT NULL,
			COALESCE((SELECT json_group_array(json(j.value)) FROM json_each(en.images) j
				WHERE json_extract(j.value, '$.type') = 'logo'), '[]'),
			COALESCE(fl.kind, ''), COALESCE(fl.fanart_id, ''), COALESCE(fe.found, 0), COALESCE(fe.images, '[]'),
			i.plex_logos
		FROM items i
		LEFT JOIN tmdb_links t ON t.rating_key = i.rating_key
		LEFT JOIN tmdb_entities en ON t.status = 'linked' AND en.kind = t.tmdb_kind
			AND en.tmdb_id = t.tmdb_id AND en.season_number = t.season_number
		LEFT JOIN fanart_links fl ON fl.rating_key = i.rating_key
		LEFT JOIN fanart_entities fe ON fe.kind = fl.kind AND fe.fanart_id = fl.fanart_id
		WHERE i.type IN ('movie', 'show', 'collection')
			AND NOT EXISTS (SELECT 1 FROM json_each(i.images) WHERE value = 'clearLogo')
		ORDER BY COALESCE(NULLIF(i.sort_title, ''), i.title) COLLATE NOCASE, i.rating_key`)
	if err != nil {
		return LogoReport{}, err
	}
	defer func() { _ = rows.Close() }()

	report := LogoReport{Items: []LogoItem{}, Counts: map[string]int{
		BucketInLanguage: 0, BucketOtherLanguage: 0, BucketNoneOnTMDB: 0, BucketNotLinked: 0,
	}}
	perLib := map[string]*LogoLibrary{}
	query := normText(f.Query)
	limit := f.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	matched := 0
	for rows.Next() {
		var it LogoItem
		var originalTitle, logosJSON, fanartKind, fanartID, fanartJSON, plexJSON string
		var hasEntity, fanartFound bool
		l := &it.Link
		if err := rows.Scan(&it.RatingKey, &it.LibraryKey, &it.Type, &it.Title, &originalTitle, &it.Year, &it.ScannedAt,
			&it.HasPoster, &l.Status, &l.Source, &l.Kind, &l.ID, &hasEntity, &logosJSON,
			&fanartKind, &fanartID, &fanartFound, &fanartJSON, &plexJSON); err != nil {
			return LogoReport{}, err
		}
		var tmdbLogos []tmdb.Image
		_ = json.Unmarshal([]byte(logosJSON), &tmdbLogos)
		logos := tmdbCandidates(tmdbLogos)
		if fanartFound {
			var fa []fanart.Image
			_ = json.Unmarshal([]byte(fanartJSON), &fa)
			logos = append(logos, fanartCandidates(fa, "logo")...)
		}
		logos = append(logos, plexCandidates(it.RatingKey, plexJSON)...)
		it.TargetLanguage = targets[it.LibraryKey]
		linked := l.Status == tmdb.StatusLinked
		it.Bucket = bucketOf(linked, hasEntity, logos, it.TargetLanguage)

		lib := perLib[it.LibraryKey]
		if lib == nil {
			lib = &LogoLibrary{Key: it.LibraryKey, Title: titles[it.LibraryKey]}
			perLib[it.LibraryKey] = lib
		}
		lib.Missing++
		if matchesBucket(it.Bucket, BucketFixable) {
			lib.Fixable++
		}

		// Library, type and title filters apply to counts and items; the
		// bucket filter only to items.
		if f.Library != "" && it.LibraryKey != f.Library || f.Type != "" && it.Type != f.Type {
			continue
		}
		if query != "" && !strings.Contains(normText(it.Title), query) && !strings.Contains(normText(originalTitle), query) {
			continue
		}
		report.Counts[it.Bucket]++
		if !matchesBucket(it.Bucket, f.Bucket) {
			continue
		}
		matched++
		if matched <= max(0, f.Offset) || len(report.Items) >= limit {
			continue
		}
		if l.Status == "" {
			l.Status = tmdb.StatusPending
		}
		if linked {
			l.URL = tmdb.URL(l.Kind, l.ID, -1, 0)
		}
		if fanartFound {
			it.Fanart = &FanartRef{Kind: fanartKind, ID: fanartID, URL: fanart.PageURL(fanartKind, fanartID)}
		}
		rankLogos(logos, it.TargetLanguage)
		it.LogoCount = len(logos)
		if len(logos) > MaxLogosPerItem {
			logos = logos[:MaxLogosPerItem]
		}
		it.Logos = append([]LogoCandidate{}, logos...)
		report.Items = append(report.Items, it)
	}
	if err := rows.Err(); err != nil {
		return LogoReport{}, err
	}
	report.Total = matched
	report.Libraries = []LogoLibrary{}
	for _, key := range libOrder {
		if lib := perLib[key]; lib != nil {
			report.Libraries = append(report.Libraries, *lib)
		}
	}
	return report, nil
}

// Image kinds served by the image proxy.
const (
	ImagePoster     = "poster"
	ImageBackground = "background"
	ImageLogo       = "logo"
	ImageSquare     = "square"
)

// ErrNoImage is returned when an item has no image of the requested kind.
var ErrNoImage = errors.New("no image")

// ImagePath returns the Plex path of an item's poster, background or logo.
// It returns ErrItemNotFound, ErrNoImage, or ErrInvalidFilter for an
// unknown kind.
func (e *Engine) ImagePath(ctx context.Context, ratingKey, kind string) (string, error) {
	var thumb, art, raw string
	err := e.db.QueryRowContext(ctx, `SELECT thumb, art, image_urls FROM items WHERE rating_key = ?`, ratingKey).
		Scan(&thumb, &art, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrItemNotFound
	}
	if err != nil {
		return "", err
	}
	urls := map[string]string{}
	_ = json.Unmarshal([]byte(raw), &urls)
	var path string
	switch kind {
	case ImagePoster:
		path = firstNonEmpty(urls["coverPoster"], thumb)
	case ImageBackground:
		path = firstNonEmpty(urls["background"], art)
	case ImageLogo:
		path = urls["clearLogo"]
	case ImageSquare:
		path = urls["backgroundSquare"]
	default:
		return "", fmt.Errorf("%w: image %q", ErrInvalidFilter, kind)
	}
	if path == "" {
		return "", ErrNoImage
	}
	return path, nil
}

// PlexLogo returns one of the logos Plex offers for an item (as stored by the
// last scan), by its ratingKey. It returns ErrItemNotFound or ErrNoImage.
func (e *Engine) PlexLogo(ctx context.Context, ratingKey, id string) (plex.ArtworkOption, error) {
	var raw string
	err := e.db.QueryRowContext(ctx, `SELECT plex_logos FROM items WHERE rating_key = ?`, ratingKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return plex.ArtworkOption{}, ErrItemNotFound
	}
	if err != nil {
		return plex.ArtworkOption{}, err
	}
	var opts []plex.ArtworkOption
	_ = json.Unmarshal([]byte(raw), &opts)
	for _, o := range opts {
		if id != "" && o.RatingKey == id {
			return o, nil
		}
	}
	return plex.ArtworkOption{}, ErrNoImage
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

// BestArtwork is the best provider image of a kind (poster, background, logo)
// for the item's target language, nil when there is none: TMDB's best for
// posters and backgrounds; for logos, TMDB, fanart.tv and Plex's offers ranked together.
func BestArtwork(d ItemDetail, kind string) *LogoCandidate {
	var out []LogoCandidate
	if d.TMDB != nil {
		out = tmdbCandidates(d.TMDB.Images[map[string]string{"poster": "poster", "background": "backdrop", "logo": "logo"}[kind]])
	}
	if kind == plex.ArtLogo {
		if d.Fanart != nil {
			out = append(out, d.Fanart.Logos...)
		}
		out = append(out, d.PlexLogos...)
	}
	if len(out) == 0 {
		return nil
	}
	rankLogos(out, d.TargetLanguage)
	return &out[0]
}
