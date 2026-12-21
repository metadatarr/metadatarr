package subtitles

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Matching the files of a subtitle import to episodes (#253). Names are read
// without any number a release adds (resolution, codec, year, group tags);
// the strongest pattern wins and is kept as the row's reason.

// Numbering modes of an import.
const (
	NumberEpisode  = "episode"  // the number is the episode's number in its season
	NumberAbsolute = "absolute" // the number counts the episodes of the show
	NumberOrder    = "order"    // the files' order, one per episode
)

// NameInfo is what a file name says.
type NameInfo struct {
	Name string `json:"name"`
	// Season is 0 when the name has none; Episode 0 when it has no number.
	Season  int `json:"season"`
	Episode int `json:"episode"`
	// Pattern is the strongest pattern that matched: sxxexx, 1x02, episode, bare ("" none).
	Pattern string `json:"pattern"`
	// Two: "S01E02E03", two episodes in one file (the first is used).
	Two bool `json:"two"`
	// Numbers are the bare numbers of the name, in order (pattern bare).
	Numbers []int `json:"numbers"`
	// Lang is the two-letter language of the name's tag ("" none).
	Lang string `json:"lang"`
}

var (
	reExt       = regexp.MustCompile(`(?i)\.(srt|ass|ssa|vtt)$`)
	reLangTag   = regexp.MustCompile(`(?i)[ ._-](en|eng|english|fr|fre|fra|french|es|spa|spanish|de|ger|deu|german|it|ita|italian|pt|por|portuguese|nl|dut|nld|dutch|ja|jpn|japanese)$`)
	reBrackets  = regexp.MustCompile(`\[[^\]]*\]|\([^)]*\)|\{[^}]*\}`)
	reRes       = regexp.MustCompile(`(?i)\b\d{3,4}[pi]\b|\b\d{3,4}x\d{3,4}\b`)
	reTech      = regexp.MustCompile(`(?i)\b(x264|x265|h\.?264|h\.?265|hevc|avc|aac\d?|ac3|dts|flac|bluray|blu-ray|bdrip|brrip|web-?dl|webrip|hdtv|dvdrip|10bit|8bit|hi10p|repack|proper|multi|sub|subs)\b`)
	reYear      = regexp.MustCompile(`\b(19|20)\d{2}\b`)
	reSxxExx    = regexp.MustCompile(`(?i)\bs(\d{1,2})[ ._-]*e(\d{1,3})(?:[ ._-]*(?:e|-e?)(\d{1,3}))?\b`)
	reNxNN      = regexp.MustCompile(`(?i)\b(\d{1,2})x(\d{1,3})\b`)
	reSeasonEp  = regexp.MustCompile(`(?i)\bseason[ ._-]*(\d{1,2})[ ._-]*(?:episode|ep)[ ._-]*(\d{1,3})\b`)
	reEpisode   = regexp.MustCompile(`(?i)(?:\b(?:episode|ep)[ ._-]*\.?|\be|#|第)[ ]*(\d{1,3})(?:話|\b)`)
	reBare      = regexp.MustCompile(`\b\d{1,3}\b`)
	reSeparator = regexp.MustCompile(`[._]+`)
)

var langTags = map[string]string{
	"en": "en", "eng": "en", "english": "en", "fr": "fr", "fre": "fr", "fra": "fr", "french": "fr",
	"es": "es", "spa": "es", "spanish": "es", "de": "de", "ger": "de", "deu": "de", "german": "de",
	"it": "it", "ita": "it", "italian": "it", "pt": "pt", "por": "pt", "portuguese": "pt",
	"nl": "nl", "dut": "nl", "nld": "nl", "dutch": "nl", "ja": "ja", "jpn": "ja", "japanese": "ja",
}

// cleanName strips the extension, the language tag (returned) and what is
// no episode number.
func cleanName(name, show string) (string, string) {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	s := reExt.ReplaceAllString(name, "")
	lang := ""
	if m := reLangTag.FindStringSubmatch(s); m != nil {
		lang = langTags[strings.ToLower(m[1])]
		s = s[:len(s)-len(m[0])]
	}
	s = reBrackets.ReplaceAllString(s, " ")
	s = reSeparator.ReplaceAllString(s, " ")
	if show != "" {
		if t := strings.TrimSpace(reSeparator.ReplaceAllString(show, " ")); t != "" {
			s = regexp.MustCompile(`(?i)`+regexp.QuoteMeta(t)).ReplaceAllString(s, " ")
		}
	}
	s = reRes.ReplaceAllString(s, " ")
	s = reTech.ReplaceAllString(s, " ")
	return strings.TrimSpace(s), lang
}

// ParseName reads one file name; show is the show's title, ignored in the name.
func ParseName(name, show string) NameInfo {
	info := NameInfo{Name: name, Numbers: []int{}}
	s, lang := cleanName(name, show)
	info.Lang = lang
	num := func(x string) int { n, _ := strconv.Atoi(x); return n }
	if m := reSxxExx.FindStringSubmatch(s); m != nil {
		info.Season, info.Episode, info.Pattern = num(m[1]), num(m[2]), "sxxexx"
		info.Two = m[3] != ""
		return info
	}
	if m := reSeasonEp.FindStringSubmatch(s); m != nil {
		info.Season, info.Episode, info.Pattern = num(m[1]), num(m[2]), "season episode"
		return info
	}
	if m := reNxNN.FindStringSubmatch(s); m != nil {
		info.Season, info.Episode, info.Pattern = num(m[1]), num(m[2]), "1x02"
		return info
	}
	if m := reEpisode.FindStringSubmatch(s); m != nil {
		info.Episode, info.Pattern = num(m[1]), "episode"
		return info
	}
	s = reYear.ReplaceAllString(s, " ")
	for _, x := range reBare.FindAllString(s, -1) {
		info.Numbers = append(info.Numbers, num(x))
	}
	if len(info.Numbers) > 0 {
		info.Pattern = "bare"
	}
	return info
}

// ResolveBare gives each bare-number file its episode: when a name has several
// numbers, the position whose value changes from file to file is the episode
// (a season "1" or leftover stays the same across the set).
func ResolveBare(infos []NameInfo) {
	var bare []int
	for i, x := range infos {
		if x.Pattern == "bare" {
			bare = append(bare, i)
		}
	}
	if len(bare) == 0 {
		return
	}
	width := 0
	for _, i := range bare {
		width = max(width, len(infos[i].Numbers))
	}
	best, bestN := 0, -1
	for p := range width {
		seen := map[int]bool{}
		for _, i := range bare {
			if p < len(infos[i].Numbers) {
				seen[infos[i].Numbers[p]] = true
			}
		}
		if len(seen) > bestN {
			best, bestN = p, len(seen)
		}
	}
	for _, i := range bare {
		if best < len(infos[i].Numbers) {
			infos[i].Episode = infos[i].Numbers[best]
		} else {
			infos[i].Pattern = ""
		}
	}
}

// Ep is an episode of the import's scope.
type Ep struct {
	Key    string `json:"key"`
	Season int    `json:"season"`
	Number int    `json:"number"`
	Abs    int    `json:"abs"` // 1-based over the show's regular seasons (0: a special)
	Title  string `json:"title"`
	// DurationMS and Tracks come from Plex when the import is read.
	DurationMS int `json:"duration_ms"`
}

// Code is "S01E05".
func (e Ep) Code() string { return fmt.Sprintf("S%02dE%02d", e.Season, e.Number) }

// Assignment is the episode a file is matched to.
type Assignment struct {
	Key    string `json:"key"` // "" unmatched
	Reason string `json:"reason"`
	// Order: matched by the files' order (shown amber).
	Order bool `json:"order"`
	Two   bool `json:"two"`
}

// SuggestNumbering picks the numbering to start with. targets are the
// episodes files can go to; all are the show's episodes (with Abs).
func SuggestNumbering(infos []NameInfo, targets []Ep, season bool) string {
	maxNum, numbered, bareCount := 0, 0, 0
	for _, x := range infos {
		if x.Pattern == "" {
			continue
		}
		numbered++
		if x.Pattern == "bare" || x.Pattern == "episode" {
			bareCount++
			maxNum = max(maxNum, x.Episode)
		}
	}
	if numbered == 0 && len(infos) == len(targets) {
		return NumberOrder
	}
	if bareCount == 0 {
		return NumberEpisode
	}
	if !season {
		return NumberAbsolute
	}
	last := 0
	for _, t := range targets {
		last = max(last, t.Number)
	}
	if maxNum > last && len(targets) > 0 && targets[0].Abs > 0 {
		return NumberAbsolute
	}
	return NumberEpisode
}

// NaturalLess compares names with the numbers inside them as numbers.
func NaturalLess(a, b string) bool { return naturalCompare(a, b) < 0 }

func naturalCompare(a, b string) int {
	ra, rb := []rune(strings.ToLower(a)), []rune(strings.ToLower(b))
	i, j := 0, 0
	for i < len(ra) && j < len(rb) {
		if unicode.IsDigit(ra[i]) && unicode.IsDigit(rb[j]) {
			si, sj := i, j
			for i < len(ra) && unicode.IsDigit(ra[i]) {
				i++
			}
			for j < len(rb) && unicode.IsDigit(rb[j]) {
				j++
			}
			na, _ := strconv.Atoi(string(ra[si:i]))
			nb, _ := strconv.Atoi(string(rb[sj:j]))
			if c := cmp.Compare(na, nb); c != 0 {
				return c
			}
			continue
		}
		if c := cmp.Compare(ra[i], rb[j]); c != 0 {
			return c
		}
		i++
		j++
	}
	return cmp.Compare(len(ra)-i, len(rb)-j)
}

// MatchFiles assigns each file (infos, resolved with ResolveBare) to an
// episode. all is every regular episode of the show, targets those the files
// may go to (a season's, or all); seasonScope says a bare number belongs to
// targets' season.
func MatchFiles(infos []NameInfo, targets, all []Ep, mode string, seasonScope bool) []Assignment {
	out := make([]Assignment, len(infos))
	find := func(list []Ep, ok func(Ep) bool) (Ep, bool) {
		i := slices.IndexFunc(list, ok)
		if i < 0 {
			return Ep{}, false
		}
		return list[i], true
	}
	inTargets := func(e Ep) bool { return slices.ContainsFunc(targets, func(t Ep) bool { return t.Key == e.Key }) }
	if mode == NumberOrder {
		if len(infos) != len(targets) {
			for i := range out {
				out[i].Reason = "the number of files differs from the number of episodes"
			}
			return out
		}
		idx := make([]int, len(infos))
		for i := range idx {
			idx[i] = i
		}
		slices.SortStableFunc(idx, func(a, b int) int { return naturalCompare(infos[a].Name, infos[b].Name) })
		sorted := slices.Clone(targets)
		slices.SortStableFunc(sorted, func(a, b Ep) int { return cmp.Or(cmp.Compare(a.Season, b.Season), cmp.Compare(a.Number, b.Number)) })
		for pos, i := range idx {
			out[i] = Assignment{Key: sorted[pos].Key, Reason: "order of the files", Order: true}
		}
		return out
	}
	for i, x := range infos {
		a := &out[i]
		a.Two = x.Two
		if x.Pattern == "" || x.Episode == 0 {
			a.Reason = "no episode number in the name"
			continue
		}
		var e Ep
		var found bool
		switch {
		case x.Season > 0:
			e, found = find(all, func(e Ep) bool { return e.Season == x.Season && e.Number == x.Episode })
			a.Reason = fmt.Sprintf("%s in the name", map[string]string{"sxxexx": fmt.Sprintf("S%02dE%02d", x.Season, x.Episode), "1x02": fmt.Sprintf("%dx%02d", x.Season, x.Episode)}[x.Pattern])
			if x.Pattern == "season episode" {
				a.Reason = fmt.Sprintf("Season %d Episode %d in the name", x.Season, x.Episode)
			}
		case mode == NumberAbsolute || !seasonScope:
			e, found = find(all, func(e Ep) bool { return e.Abs == x.Episode && e.Abs > 0 })
			if found {
				a.Reason = fmt.Sprintf("absolute number %d → %s", x.Episode, e.Code())
			}
		default:
			e, found = find(targets, func(e Ep) bool { return e.Number == x.Episode })
			if found {
				a.Reason = fmt.Sprintf("episode number %d", x.Episode)
			}
		}
		switch {
		case !found:
			a.Reason = fmt.Sprintf("no episode %d here", x.Episode)
		case !inTargets(e):
			a.Reason = fmt.Sprintf("%s is not in this season", e.Code())
		default:
			a.Key = e.Key
			if a.Two {
				a.Reason += " · two episodes in one file"
			}
		}
	}
	return out
}
