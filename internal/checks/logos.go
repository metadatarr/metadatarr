package checks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/vince5678/metadatarr/internal/tmdb"
)

// Missing-logo buckets.
const (
	BucketInLanguage    = "in_language"    // TMDB has a logo in the target language (or a textless one)
	BucketOtherLanguage = "other_language" // TMDB has logos, none usable in the target language
	BucketNoneOnTMDB    = "none_on_tmdb"   // linked, TMDB has no logo
	BucketNotLinked     = "not_linked"     // not linked (or TMDB data missing): unknown
	BucketFixable       = "fixable"        // filter only: in_language + other_language
)

// MaxLogosPerItem bounds the logo candidates returned per item.
const MaxLogosPerItem = 12

// LogoItem is an item without a Plex logo, with TMDB's logo candidates.
type LogoItem struct {
	RatingKey      string        `json:"rating_key"`
	LibraryKey     string        `json:"library_key"`
	Type           string        `json:"type"`
	Title          string        `json:"title"`
	Year           int           `json:"year"`
	HasPoster      bool          `json:"has_poster"`
	TargetLanguage string        `json:"target_language"`
	Bucket         string        `json:"bucket"`
	Link           tmdb.LinkView `json:"link"`
	Logos          []tmdb.Image  `json:"logos"`      // best first, at most MaxLogosPerItem
	LogoCount      int           `json:"logo_count"` // all TMDB logos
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

// rankLogos orders logos: target language, then textless, then other
// languages; higher votes and wider images first.
func rankLogos(logos []tmdb.Image, target string) {
	rank := func(im tmdb.Image) int {
		switch {
		case target != "" && NormLang(im.Language) == target:
			return 0
		case im.Language == "":
			return 1
		default:
			return 2
		}
	}
	sort.SliceStable(logos, func(i, j int) bool {
		a, b := logos[i], logos[j]
		if ra, rb := rank(a), rank(b); ra != rb {
			return ra < rb
		}
		if a.Vote != b.Vote {
			return a.Vote > b.Vote
		}
		return a.Width > b.Width
	})
}

func bucketOf(linked, hasEntity bool, logos []tmdb.Image, target string) string {
	if !linked || !hasEntity {
		return BucketNotLinked
	}
	if len(logos) == 0 {
		return BucketNoneOnTMDB
	}
	for _, im := range logos {
		if im.Language == "" || (target != "" && NormLang(im.Language) == target) {
			return BucketInLanguage
		}
	}
	return BucketOtherLanguage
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
	// (needed for the per-library counts); TMDB logos only, extracted in SQL.
	rows, err = e.db.QueryContext(ctx, `SELECT i.rating_key, i.library_key, i.type, i.title, i.original_title, i.year,
			i.thumb != '' OR EXISTS (SELECT 1 FROM json_each(i.images) WHERE value = 'coverPoster'),
			COALESCE(t.status, ''), COALESCE(t.source, ''), COALESCE(t.tmdb_kind, ''), COALESCE(t.tmdb_id, 0),
			en.tmdb_id IS NOT NULL,
			COALESCE((SELECT json_group_array(json(j.value)) FROM json_each(en.images) j
				WHERE json_extract(j.value, '$.type') = 'logo'), '[]')
		FROM items i
		LEFT JOIN tmdb_links t ON t.rating_key = i.rating_key
		LEFT JOIN tmdb_entities en ON t.status = 'linked' AND en.kind = t.tmdb_kind
			AND en.tmdb_id = t.tmdb_id AND en.season_number = t.season_number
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
		var originalTitle, logosJSON string
		var hasEntity bool
		l := &it.Link
		if err := rows.Scan(&it.RatingKey, &it.LibraryKey, &it.Type, &it.Title, &originalTitle, &it.Year,
			&it.HasPoster, &l.Status, &l.Source, &l.Kind, &l.ID, &hasEntity, &logosJSON); err != nil {
			return LogoReport{}, err
		}
		var logos []tmdb.Image
		_ = json.Unmarshal([]byte(logosJSON), &logos)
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
			l.URL = tmdb.URL(l.Kind, l.ID, -1)
		}
		rankLogos(logos, it.TargetLanguage)
		it.LogoCount = len(logos)
		if len(logos) > MaxLogosPerItem {
			logos = logos[:MaxLogosPerItem]
		}
		it.Logos = append([]tmdb.Image{}, logos...)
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
	default:
		return "", fmt.Errorf("%w: image %q", ErrInvalidFilter, kind)
	}
	if path == "" {
		return "", ErrNoImage
	}
	return path, nil
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}
