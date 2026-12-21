package checks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"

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
)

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

// logoBuckets sorts the movies, shows and collections without a Plex logo by
// what the providers can offer, per rating key.
func (e *Engine) logoBuckets(ctx context.Context) (map[string]string, error) {
	rows, err := e.db.QueryContext(ctx, `SELECT i.rating_key, COALESCE(NULLIF(l.target_language, ''), l.language),
			COALESCE(t.status, '') = 'linked', en.tmdb_id IS NOT NULL,
			COALESCE((SELECT json_group_array(json(j.value)) FROM json_each(en.images) j
				WHERE json_extract(j.value, '$.type') = 'logo'), '[]'),
			CASE WHEN fe.found THEN fe.images ELSE '[]' END, i.plex_logos
		FROM items i JOIN libraries l ON l.key = i.library_key
		LEFT JOIN tmdb_links t ON t.rating_key = i.rating_key
		LEFT JOIN tmdb_entities en ON t.status = 'linked' AND en.kind = t.tmdb_kind
			AND en.tmdb_id = t.tmdb_id AND en.season_number = t.season_number
		LEFT JOIN fanart_links fl ON fl.rating_key = i.rating_key
		LEFT JOIN fanart_entities fe ON fe.kind = fl.kind AND fe.fanart_id = fl.fanart_id
		WHERE i.type IN ('movie', 'show', 'collection')
			AND NOT EXISTS (SELECT 1 FROM json_each(i.images) WHERE value = 'clearLogo')`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var key, lang, tmdbJSON, fanartJSON, plexJSON string
		var linked, hasEntity bool
		if err := rows.Scan(&key, &lang, &linked, &hasEntity, &tmdbJSON, &fanartJSON, &plexJSON); err != nil {
			return nil, err
		}
		var tmdbLogos []tmdb.Image
		var fanartImgs []fanart.Image
		_ = json.Unmarshal([]byte(tmdbJSON), &tmdbLogos)
		_ = json.Unmarshal([]byte(fanartJSON), &fanartImgs)
		logos := append(tmdbCandidates(tmdbLogos), fanartCandidates(fanartImgs, "logo")...)
		logos = append(logos, plexCandidates(key, plexJSON)...)
		out[key] = bucketOf(linked, hasEntity, logos, NormLang(lang))
	}
	return out, rows.Err()
}

// Image kinds served by the image proxy.
const (
	ImagePoster     = "poster"
	ImageBackground = "background"
	ImageLogo       = "logo"
	ImageSquare     = "square"
)

// ErrInvalidKind is returned for an unknown image kind.
var ErrInvalidKind = errors.New("invalid image kind")

// ErrNoImage is returned when an item has no image of the requested kind.
var ErrNoImage = errors.New("no image")

// ImagePath returns the Plex path of an item's poster, background or logo.
// It returns ErrItemNotFound, ErrNoImage, or ErrInvalidKind for an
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
		return "", fmt.Errorf("%w: image %q", ErrInvalidKind, kind)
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

// artworkChoices ranks the provider images of a kind (poster, background, logo)
// for the item's target language: TMDB's for posters and backgrounds; for logos,
// TMDB's, fanart.tv's and Plex's offers together.
func artworkChoices(d ItemDetail, kind string) []LogoCandidate {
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
	rankLogos(out, d.TargetLanguage)
	return out
}

// FindArtwork is the item's candidate image of kind that a write request names
// (its Plex id, fanart.tv URL or TMDB file path), nil when it is not one of them.
func FindArtwork(d ItemDetail, kind, source, ref string) *LogoCandidate {
	for _, c := range artworkChoices(d, kind) {
		if c.Source == source && ref != "" && ref == firstNonEmpty(c.ID, c.FilePath, c.URL) {
			return &c
		}
	}
	return nil
}

// TooSmall says whether an image of a known size is under the item's minimum
// for its kind (the default one when Plex's own image was not measured).
func TooSmall(d ItemDetail, kind string, width, height int) bool {
	low := defaultMinSizes[kind]
	if r, ok := d.Resolution[kind]; ok {
		low = plex.Size{Width: r.MinWidth, Height: r.MinHeight}
	}
	return width > 0 && !meets(plex.Size{Width: width, Height: height}, low)
}

// BestArtwork is the first of the item's artworkChoices, nil when there is none.
func BestArtwork(d ItemDetail, kind string) *LogoCandidate {
	if out := artworkChoices(d, kind); len(out) > 0 {
		return &out[0]
	}
	return nil
}
