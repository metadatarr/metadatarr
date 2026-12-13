package subtitles

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"unicode"
)

// Candidate sources.
const (
	SourcePlex          = "plex"
	SourceOpenSubtitles = "opensubtitles"
)

// Candidate is a subtitle the studio can try: from Plex's own search or
// OpenSubtitles.com.
type Candidate struct {
	Source string `json:"source"`
	// ID picks it: the key Plex downloads, or the OpenSubtitles file id.
	ID              string  `json:"id"`
	Release         string  `json:"release"`
	FileName        string  `json:"file_name,omitempty"` // OpenSubtitles: the file's own name
	Provider        string  `json:"provider,omitempty"`
	HashMatch       bool    `json:"hash_match"`
	FPS             float64 `json:"fps,omitempty"`
	FPSMatch        int     `json:"fps_match"` // 1 same as the movie, -1 different, 0 unknown
	Downloads       int     `json:"downloads"` // Plex: its score
	HearingImpaired bool    `json:"hearing_impaired"`
	MachineMade     bool    `json:"machine_made"`
	// Similarity of Release to the movie's file name, 0–1.
	Similarity float64 `json:"similarity"`
	// NameCheck is what the names say about the item (CheckReleaseNames): NameSame,
	// NameOther or NameUnknown, with NameSays the reason ("S03E05").
	NameCheck string `json:"name_check,omitempty"`
	NameSays  string `json:"name_says,omitempty"`
	// ByID: OpenSubtitles.com found it under the item's or its show's ids
	// (not a free-text query), so its name is not checked for the show.
	ByID bool `json:"by_id,omitempty"`
}

var mediaExt = map[string]bool{"srt": true, "ass": true, "ssa": true, "vtt": true, "sub": true,
	"mkv": true, "mp4": true, "avi": true, "m4v": true, "mov": true, "ts": true}

func tokens(s string) map[string]bool {
	out := map[string]bool{}
	for _, t := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if !mediaExt[t] {
			out[t] = true
		}
	}
	return out
}

// ReleaseSimilarity is the Jaccard index of the words of two release names
// ("The.Matrix.1999.1080p.BluRay.x264-GROUP"), file extensions left out.
func ReleaseSimilarity(a, b string) float64 {
	ta, tb := tokens(a), tokens(b)
	if len(ta) == 0 || len(tb) == 0 {
		return 0
	}
	inter := 0
	for t := range ta {
		if tb[t] {
			inter++
		}
	}
	return float64(inter) / float64(len(ta)+len(tb)-inter)
}

// Rank fills Similarity and FPSMatch against the movie's file name and
// frame rate (0: unknown) and sorts best first: hash match, then a name
// that doesn't name another episode or film (CheckReleaseNames, when run), release-name
// similarity (in tenths, so close names tie), frame rate, then downloads.
func Rank(cands []Candidate, release string, fps float64) {
	for i := range cands {
		c := &cands[i]
		c.Similarity = math.Round(ReleaseSimilarity(c.Release, release)*100) / 100
		c.FPSMatch = 0
		if c.FPS > 0 && fps > 0 {
			c.FPSMatch = -1
			if math.Abs(c.FPS-fps) < 0.01 {
				c.FPSMatch = 1
			}
		}
	}
	b2i := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(cands, func(a, b Candidate) int {
		return cmp.Or(
			cmp.Compare(b2i(b.HashMatch), b2i(a.HashMatch)),
			cmp.Compare(b2i(a.NameCheck == NameOther), b2i(b.NameCheck == NameOther)),
			cmp.Compare(math.Round(b.Similarity*10), math.Round(a.Similarity*10)),
			cmp.Compare(b.FPSMatch, a.FPSMatch),
			cmp.Compare(b.Downloads, a.Downloads))
	})
}
