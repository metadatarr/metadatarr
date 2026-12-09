package subtitles

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Release-name check (#88, as metadatarr-ios#51): before anything is
// downloaded, the numbers in a candidate's name tell whether it is for this
// episode or film. Only a name that clearly says something else is "other".

// Name check verdicts.
const (
	NameSame    = "same"  // names this episode ("S03E02") or this film's year
	NameOther   = "other" // names another episode, season, or a film year more than a year apart
	NameUnknown = ""      // no number to go by
)

// ReleaseWork is what the name check compares a release name with.
type ReleaseWork struct {
	Episode       bool
	Season        int // an episode's season number
	Number        int // an episode's number
	Title         string
	OriginalTitle string
	Year          int // a film's year (0: unknown)
}

var (
	nameTwoEpisodes = regexp.MustCompile(`(e\d{1,3})-(\d{2})([^0-9a-z]|$)`) // "E01-02" is a two-episode file
	nameXForm       = regexp.MustCompile(`^(\d{1,2})x(\d{2,3})$`)           // 3x02
	nameSForm       = regexp.MustCompile(`^s(\d{1,2})((?:e\d{1,3})*)$`)     // s03, s03e02, s03e01e02
	nameEForm       = regexp.MustCompile(`^(?:e\d{1,3})+$`)                 // e02 after "s03."
	nameYear        = regexp.MustCompile(`^(19|20)\d\d$`)
)

func releaseWords(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

func episodeNumbers(s string) []int {
	var out []int
	for _, p := range strings.Split(s, "e") {
		if n, err := strconv.Atoi(p); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// nameNumbers reads the season, and the episode range when the name gives
// one: "S03E02", "S03.E02", "3x02", "S03E01E02", "Season 3 Episode 2",
// "Season 3 Complete". ok is false without a season.
func nameNumbers(name string) (season, first, last int, ok bool) {
	name = nameTwoEpisodes.ReplaceAllString(strings.ToLower(name), "$1 e$2$3")
	w := releaseWords(name)
	word := func(i int) string {
		if i < len(w) {
			return w[i]
		}
		return ""
	}
	season = -1
	for i, x := range w {
		if m := nameXForm.FindStringSubmatch(x); m != nil {
			s, _ := strconv.Atoi(m[1])
			e, _ := strconv.Atoi(m[2])
			return s, e, e, true
		}
		if m := nameSForm.FindStringSubmatch(x); m != nil {
			s, _ := strconv.Atoi(m[1])
			found := episodeNumbers(m[2])
			for j := i + 1; nameEForm.MatchString(word(j)); j++ {
				found = append(found, episodeNumbers(word(j))...)
			}
			if len(found) > 0 {
				return s, slices.Min(found), slices.Max(found), true
			}
			if len(m[1]) == 2 && season < 0 {
				season = s
			}
		}
		if x == "season" || x == "saison" {
			if s, err := strconv.Atoi(word(i + 1)); err == nil && s < 100 {
				if n := word(i + 2); n == "episode" || n == "épisode" {
					if e, err := strconv.Atoi(word(i + 3)); err == nil {
						return s, e, e, true
					}
				}
				if season < 0 {
					season = s
				}
			}
		}
	}
	return season, 0, 0, season >= 0
}

func episodeCode(season, first, last int) string {
	c := fmt.Sprintf("S%02dE%02d", season, first)
	if last > first {
		c += fmt.Sprintf("E%02d", last)
	}
	return c
}

// CheckReleaseName tells what the names of a candidate (the most precise first: the
// file's, then the release's) say about w, and why ("S03E05", "season 2",
// "1984").
func CheckReleaseName(names []string, w ReleaseWork) (verdict, what string) {
	type nums struct{ season, first, last int }
	var all []nums
	var withEpisode *nums
	for _, n := range names {
		if s, a, b, ok := nameNumbers(n); ok {
			all = append(all, nums{s, a, b})
			if a > 0 && withEpisode == nil {
				withEpisode = &all[len(all)-1]
			}
		}
	}
	if w.Episode {
		if n := withEpisode; n != nil {
			if n.season != w.Season {
				return NameOther, fmt.Sprintf("season %d", n.season)
			}
			if w.Number >= n.first && w.Number <= n.last {
				return NameSame, episodeCode(w.Season, w.Number, w.Number)
			}
			return NameOther, episodeCode(n.season, n.first, n.last)
		}
		if len(all) > 0 && all[0].season != w.Season {
			return NameOther, fmt.Sprintf("season %d", all[0].season)
		}
		return NameUnknown, ""
	}
	if n := withEpisode; n != nil {
		return NameOther, episodeCode(n.season, n.first, n.last)
	}
	// "1917" or "Blade Runner 2049": a year in the title says nothing.
	title := map[string]bool{}
	for _, x := range append(releaseWords(w.Title), releaseWords(w.OriginalTitle)...) {
		title[x] = true
	}
	var years []int
	for _, n := range names {
		for _, x := range releaseWords(n) {
			if nameYear.MatchString(x) && !title[x] {
				y, _ := strconv.Atoi(x)
				years = append(years, y)
			}
		}
	}
	if w.Year == 0 || len(years) == 0 {
		return NameUnknown, ""
	}
	for _, y := range years { // a year apart: release dates differ between countries
		if y >= w.Year-1 && y <= w.Year+1 {
			return NameSame, strconv.Itoa(w.Year)
		}
	}
	return NameOther, strconv.Itoa(years[0])
}

// CheckReleaseNames fills each candidate's NameCheck and NameSays.
func CheckReleaseNames(cands []Candidate, w ReleaseWork) {
	for i := range cands {
		c := &cands[i]
		c.NameCheck, c.NameSays = CheckReleaseName([]string{c.FileName, c.Release}, w)
	}
}
