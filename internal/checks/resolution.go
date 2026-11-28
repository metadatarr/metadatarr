package checks

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/tmdb"
)

// MaxImageDimension bounds the minimum sizes of the resolution checks.
const MaxImageDimension = 10000

// ErrInvalidMinSize is returned for a minimum size out of range, or for a
// check that has none.
var ErrInvalidMinSize = fmt.Errorf("min_size must be {\"width\": 0-%d, \"height\": 0-%d} on a resolution check",
	MaxImageDimension, MaxImageDimension)

// Severities. A warning check counts in the score like any other; the UI
// shows its failure as a warning (the item has the data, but it may look bad).
const SeverityWarning = "warning"

// meets reports whether size is at least min on both sides (0 = any).
func meets(size, min plex.Size) bool {
	return size.Width >= min.Width && size.Height >= min.Height
}

// resolutionCheck is the evaluator of a resolution check: n/a without a
// measured image, fail when it is smaller than the minimum size.
func resolutionCheck(kind string) func(Input) Result {
	return func(in Input) Result {
		size, ok := in.ImageSizes[kind]
		if !ok || size.Width <= 0 || size.Height <= 0 {
			return NA
		}
		return passIf(meets(size, in.minSize(kind)))
	}
}

// minSize returns the configured minimum size of an image kind, else the
// catalog default.
func (in Input) minSize(kind string) plex.Size {
	if s, ok := in.MinSizes[kind]; ok {
		return s
	}
	return defaultMinSizes[kind]
}

// defaultMinSizes are the default minimum sizes of the resolution checks: a
// poster and a background that fill a 1080p screen, a logo as wide as
// fanart.tv's HD logos.
var defaultMinSizes = map[string]plex.Size{
	plex.ArtPoster:     {Width: 1000, Height: 1500},
	plex.ArtBackground: {Width: 1920, Height: 1080},
	plex.ArtLogo:       {Width: 800},
}

func defaultMinSize(kind string) *plex.Size {
	s := defaultMinSizes[kind]
	return &s
}

// tmdbImageType maps an artwork kind to TMDB's image type.
var tmdbImageType = map[string]string{
	plex.ArtPoster: "poster", plex.ArtBackground: "backdrop", plex.ArtLogo: "logo",
}

// Resolution describes one Plex image against its resolution check.
type Resolution struct {
	plex.Size
	MinWidth  int  `json:"min_width"`
	MinHeight int  `json:"min_height"`
	Low       bool `json:"low"`     // smaller than the minimum size: may look pixelated
	Sharper   int  `json:"sharper"` // TMDB / fanart.tv images that meet the minimum size
	// Suggestion is the best-ranked image that meets the minimum size (item
	// detail only, when Low).
	Suggestion *LogoCandidate `json:"suggestion,omitempty"`
}

// imageCandidates returns the provider images of a kind, best first for the
// target language: TMDB for every kind, plus the fanart.tv logos for logos.
func imageCandidates(kind string, tmdbImgs []tmdb.Image, fanartLogos []LogoCandidate, target string) []LogoCandidate {
	var list []tmdb.Image
	for _, im := range tmdbImgs {
		if im.Type == tmdbImageType[kind] {
			list = append(list, im)
		}
	}
	out := tmdbCandidates(list)
	if kind == plex.ArtLogo {
		out = append(out, fanartLogos...)
	}
	rankLogos(out, target)
	return out
}

// resolutions describes the item's measured images for the enabled
// resolution checks. With suggest, a low-resolution image gets the best
// sharper candidate.
func resolutions(sizes map[string]plex.Size, minSizes map[string]plex.Size, tmdbImgs []tmdb.Image,
	fanartLogos []LogoCandidate, target string, suggest bool) map[string]Resolution {
	out := map[string]Resolution{}
	for kind, min := range minSizes {
		size, ok := sizes[kind]
		if !ok || size.Width <= 0 || size.Height <= 0 {
			continue
		}
		r := Resolution{Size: size, MinWidth: min.Width, MinHeight: min.Height, Low: !meets(size, min)}
		for _, c := range imageCandidates(kind, tmdbImgs, fanartLogos, target) {
			if !meets(plex.Size{Width: c.Width, Height: c.Height}, min) {
				continue
			}
			r.Sharper++
			if suggest && r.Low && r.Suggestion == nil {
				c := c
				r.Suggestion = &c
			}
		}
		out[kind] = r
	}
	return out
}

// parseSizes reads the scanner's image_sizes column into sizes per kind.
func parseSizes(raw string) map[string]plex.Size {
	stored := map[string]plex.MeasuredImage{}
	_ = json.Unmarshal([]byte(raw), &stored)
	out := make(map[string]plex.Size, len(stored))
	for kind, m := range stored {
		out[kind] = m.Size
	}
	return out
}

// applicableMinSizes is enabledMinSizes restricted to the checks that apply
// to an item type.
func applicableMinSizes(views []CheckView, typ string) map[string]plex.Size {
	var applicable []CheckView
	for _, v := range views {
		if slices.Contains(v.AppliesTo, typ) {
			applicable = append(applicable, v)
		}
	}
	return enabledMinSizes(applicable)
}

// enabledMinSizes returns the minimum size per image kind of the enabled
// resolution checks.
func enabledMinSizes(views []CheckView) map[string]plex.Size {
	out := map[string]plex.Size{}
	for _, v := range views {
		if v.Enabled && v.ImageKind != "" && v.MinSize != nil {
			out[v.ImageKind] = *v.MinSize
		}
	}
	return out
}
