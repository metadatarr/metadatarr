// Package checks evaluates the metadata health of scanned items: a catalog of
// configurable, weighted checks and a 0–100 % score per item.
package checks

import (
	"slices"
	"strings"

	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/tmdb"
)

// Result of one check on one item.
type Result string

// Check results. NA means the check does not apply (wrong item type,
// missing data to decide); it does not count in the score.
const (
	Pass Result = "pass"
	Fail Result = "fail"
	NA   Result = "na"
)

// Input is everything a check may look at for one item.
type Input struct {
	Type              string // movie | show | season | collection | episode
	Title             string
	OriginalTitle     string
	Summary           string
	Tagline           string
	Thumb             string
	Art               string
	Images            []string // Plex image types, e.g. coverPoster, background, clearLogo
	AudioLanguages    []string // normalised ISO 639-1
	SubtitleLanguages []string // normalised ISO 639-1
	TargetLanguage    string   // ISO 639-1, "" if unknown
	TargetRegion      string   // ISO 3166-1 region of TargetLanguage ("FR" in fr-FR), "" if unknown

	ImageSizes map[string]plex.Size // measured Plex poster, background, logo; absent: unknown
	MinSizes   map[string]plex.Size // configured minimum size per image kind; absent: default

	Linked bool // TMDB link status == linked
	// Entity is the cached TMDB entity, nil if not linked or not cached. For an
	// episode: its translations only (from the season's cached episodes).
	Entity *tmdb.Entity
}

// Check is one entry of the catalog.
type Check struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	AppliesTo      []string `json:"applies_to"`
	DefaultEnabled bool     `json:"default_enabled"`
	DefaultWeight  int      `json:"default_weight"`
	Severity       string   `json:"severity,omitempty"` // "" or SeverityWarning
	// Resolution checks: the image kind (poster, background, logo) and its
	// default minimum size (0 = any).
	ImageKind      string     `json:"image_kind,omitempty"`
	DefaultMinSize *plex.Size `json:"default_min_size,omitempty"`

	eval func(Input) Result
}

// Evaluate runs the check, returning NA for item types it does not cover.
func (c Check) Evaluate(in Input) Result {
	if !slices.Contains(c.AppliesTo, in.Type) {
		return NA
	}
	return c.eval(in)
}

var (
	allTypes    = []string{"movie", "show", "season", "collection"}
	topLevel    = []string{"movie", "show", "collection"}
	movieOnly   = []string{"movie"}
	linkable    = []string{"movie", "show", "season", "collection", "episode"}
	textual     = []string{"movie", "show", "collection", "episode"} // title and summary
	playable    = []string{"movie", "episode"}                       // audio and subtitle tracks
	episodeOnly = []string{"episode"}
)

func passIf(ok bool) Result {
	if ok {
		return Pass
	}
	return Fail
}

// Catalog is the list of every check, in display order.
var Catalog = []Check{
	{
		ID: "tmdb_linked", Name: "Linked to TMDB",
		Description: "The item is linked to a TMDB entry (automatically or manually; episodes through their season).",
		AppliesTo:   linkable, DefaultEnabled: true, DefaultWeight: 3,
		eval: func(in Input) Result { return passIf(in.Linked) },
	},
	{
		ID: "has_poster", Name: "Has a poster",
		Description: "Plex has a poster for the item.",
		AppliesTo:   allTypes, DefaultEnabled: true, DefaultWeight: 3,
		eval: func(in Input) Result { return passIf(slices.Contains(in.Images, "coverPoster") || in.Thumb != "") },
	},
	{
		ID: "has_background", Name: "Has a background",
		Description: "Plex has a background (fan art) for the item.",
		AppliesTo:   topLevel, DefaultEnabled: true, DefaultWeight: 2,
		eval: func(in Input) Result { return passIf(slices.Contains(in.Images, "background") || in.Art != "") },
	},
	{
		ID: "has_logo", Name: "Has a logo",
		Description: "Plex has a clear logo for the item.",
		AppliesTo:   topLevel, DefaultEnabled: true, DefaultWeight: 2,
		eval: func(in Input) Result { return passIf(slices.Contains(in.Images, "clearLogo")) },
	},
	{
		ID: "has_square_art", Name: "Has square art",
		Description: "Plex has a square background for the item, used by the mobile apps (Plex Media Server 1.43.0 or later).",
		AppliesTo:   topLevel, DefaultEnabled: false, DefaultWeight: 1,
		eval: func(in Input) Result { return passIf(slices.Contains(in.Images, "backgroundSquare")) },
	},
	{
		ID: "poster_resolution", Name: "Sharp poster",
		Description: "The Plex poster is at least the minimum size, so it does not look pixelated. " +
			"N/a until a scan has measured it.",
		AppliesTo: allTypes, DefaultEnabled: true, DefaultWeight: 1, Severity: SeverityWarning,
		ImageKind: plex.ArtPoster, DefaultMinSize: defaultMinSize(plex.ArtPoster),
		eval: resolutionCheck(plex.ArtPoster),
	},
	{
		ID: "background_resolution", Name: "Sharp background",
		Description: "The Plex background is at least the minimum size, so it does not look pixelated. " +
			"N/a until a scan has measured it.",
		AppliesTo: topLevel, DefaultEnabled: true, DefaultWeight: 1, Severity: SeverityWarning,
		ImageKind: plex.ArtBackground, DefaultMinSize: defaultMinSize(plex.ArtBackground),
		eval: resolutionCheck(plex.ArtBackground),
	},
	{
		ID: "logo_resolution", Name: "Sharp logo",
		Description: "The Plex logo is at least the minimum size, so it does not look pixelated. " +
			"N/a until a scan has measured it.",
		AppliesTo: topLevel, DefaultEnabled: true, DefaultWeight: 1, Severity: SeverityWarning,
		ImageKind: plex.ArtLogo, DefaultMinSize: defaultMinSize(plex.ArtLogo),
		eval: resolutionCheck(plex.ArtLogo),
	},
	{
		ID: "has_summary", Name: "Has a summary",
		Description: "The summary is not empty.",
		AppliesTo:   textual, DefaultEnabled: true, DefaultWeight: 2,
		eval: func(in Input) Result { return passIf(normText(in.Summary) != "") },
	},
	{
		ID: "has_thumb", Name: "Has a thumbnail",
		Description: "Plex has a thumbnail (still) for the episode.",
		AppliesTo:   episodeOnly, DefaultEnabled: true, DefaultWeight: 1,
		eval: func(in Input) Result { return passIf(in.Thumb != "") },
	},
	{
		ID: "generic_title", Name: "Real episode title",
		Description: "Fails when the episode title is a placeholder such as \"Episode 5\" while TMDB has a real " +
			"title in the library language. Needs a TMDB link.",
		AppliesTo: episodeOnly, DefaultEnabled: true, DefaultWeight: 2,
		eval: genericEpisodeTitle,
	},
	{
		ID: "has_tagline", Name: "Has a tagline",
		Description: "The tagline is not empty.",
		AppliesTo:   movieOnly, DefaultEnabled: true, DefaultWeight: 1,
		eval: func(in Input) Result { return passIf(normText(in.Tagline) != "") },
	},
	{
		ID: "title_in_target_lang", Name: "Title in the library language",
		Description: "Fails when the Plex title is TMDB's title in another language instead of the " +
			"library language. Needs a TMDB link.",
		AppliesTo: textual, DefaultEnabled: true, DefaultWeight: 2,
		eval: titleInTargetLang,
	},
	{
		ID: "summary_in_target_lang", Name: "Summary in the library language",
		Description: "Fails when the Plex summary is TMDB's summary in another language instead of the " +
			"library language. Needs a TMDB link.",
		AppliesTo: textual, DefaultEnabled: true, DefaultWeight: 2,
		eval: summaryInTargetLang,
	},
	{
		ID: "audio_target_lang", Name: "Audio in the library language",
		Description: "At least one audio track is in the library language.",
		AppliesTo:   playable, DefaultEnabled: true, DefaultWeight: 2,
		eval: func(in Input) Result {
			if in.TargetLanguage == "" || len(in.AudioLanguages) == 0 {
				return NA
			}
			return passIf(slices.Contains(in.AudioLanguages, in.TargetLanguage))
		},
	},
	{
		ID: "audio_original_lang", Name: "Audio in the original language",
		Description: "At least one audio track is in the original language (from TMDB). Needs a TMDB link.",
		AppliesTo:   movieOnly, DefaultEnabled: false, DefaultWeight: 1,
		eval: func(in Input) Result {
			if in.Entity == nil || NormLang(in.Entity.OriginalLanguage) == "" || len(in.AudioLanguages) == 0 {
				return NA
			}
			return passIf(slices.Contains(in.AudioLanguages, NormLang(in.Entity.OriginalLanguage)))
		},
	},
	{
		ID: "subtitle_target_lang", Name: "Subtitles in the library language",
		Description: "At least one subtitle track is in the library language, unless the audio already is.",
		AppliesTo:   playable, DefaultEnabled: false, DefaultWeight: 1,
		eval: func(in Input) Result {
			if in.TargetLanguage == "" {
				return NA
			}
			// Audio in the library language needs no subtitles: the problem
			// is having neither (#82).
			return passIf(slices.Contains(in.SubtitleLanguages, in.TargetLanguage) ||
				slices.Contains(in.AudioLanguages, in.TargetLanguage))
		},
	},
}

// ByID returns a catalog entry.
func ByID(id string) (Check, bool) {
	for _, c := range Catalog {
		if c.ID == id {
			return c, true
		}
	}
	return Check{}, false
}

// texts collects TMDB's version of a field per language. The original title
// counts as the original language's title.
func texts(e *tmdb.Entity, field func(tmdb.Translation) string, original string) map[string]string {
	out := map[string]string{}
	for _, t := range e.Translations {
		if v := normText(field(t)); v != "" {
			if _, seen := out[NormLang(t.Language)]; !seen {
				out[NormLang(t.Language)] = v
			}
		}
	}
	if o := normText(original); o != "" && NormLang(e.OriginalLanguage) != "" {
		if _, seen := out[NormLang(e.OriginalLanguage)]; !seen {
			out[NormLang(e.OriginalLanguage)] = o
		}
	}
	return out
}

// inTargetLang implements the "text in target language" heuristic: fail only
// when TMDB knows the text in the target language, the Plex text differs from
// it, and the Plex text equals TMDB's text in another language. Custom texts
// pass. When TMDB has no target-language text (it often omits a translated
// title identical to the original), the check cannot decide: NA.
func inTargetLang(in Input, plex string, byLang map[string]string) Result {
	p := normText(plex)
	target := byLang[in.TargetLanguage]
	if in.TargetLanguage == "" || in.Entity == nil || p == "" || target == "" {
		return NA
	}
	if target == p {
		return Pass
	}
	for lang, v := range byLang {
		if lang != in.TargetLanguage && v == p {
			return Fail
		}
	}
	return Pass
}

// titleInTargetLang adds two rules to inTargetLang. The title may be the target
// language's in any region, or the original one when the work is in that
// language. And a work often keeps its original title in one region only
// (Jurassic Park is "Le Parc jurassique" in fr-CA, untranslated in fr-FR): the
// original title fails only when the library's own region has another one.
func titleInTargetLang(in Input) Result {
	if in.Entity == nil || in.TargetLanguage == "" {
		return NA
	}
	p, original := normText(in.Title), normText(in.Entity.OriginalTitle)
	originalInTarget := NormLang(in.Entity.OriginalLanguage) == in.TargetLanguage
	if p != "" && p == original && originalInTarget {
		return Pass
	}
	for _, t := range in.Entity.Translations {
		if p != "" && NormLang(t.Language) == in.TargetLanguage && normText(t.Title) == p {
			return Pass
		}
	}
	if p != "" && p == original && !regionHasTitle(in) {
		return NA
	}
	return inTargetLang(in, in.Title, texts(in.Entity, func(t tmdb.Translation) string { return t.Title }, in.Entity.OriginalTitle))
}

// regionHasTitle reports whether TMDB translates the title for the library's
// region. When the region is not known, one region without a title is enough
// to say that the original title may be right.
func regionHasTitle(in Input) bool {
	has := false
	for _, t := range in.Entity.Translations {
		if NormLang(t.Language) != in.TargetLanguage ||
			(in.TargetRegion != "" && t.Region != "" && !strings.EqualFold(t.Region, in.TargetRegion)) {
			continue
		}
		if normText(t.Title) == "" {
			return false
		}
		has = true
	}
	return has
}

func summaryInTargetLang(in Input) Result {
	if in.Entity == nil {
		return NA
	}
	return inTargetLang(in, in.Summary, texts(in.Entity, func(t tmdb.Translation) string { return t.Overview }, ""))
}

// genericEpisodeTitle fails a placeholder title ("Episode 5") when TMDB has a
// real title in the target language; without one it cannot decide.
func genericEpisodeTitle(in Input) Result {
	if !tmdb.GenericTitle(in.Title) {
		return Pass
	}
	if in.Entity == nil || in.TargetLanguage == "" {
		return NA
	}
	for _, t := range in.Entity.Translations {
		if NormLang(t.Language) == in.TargetLanguage && normText(t.Title) != "" && !tmdb.GenericTitle(t.Title) {
			return Fail
		}
	}
	return NA
}
