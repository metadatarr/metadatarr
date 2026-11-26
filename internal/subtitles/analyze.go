package subtitles

import (
	"math"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Issue codes of a cue.
const (
	IssueEmpty     = "empty"     // no text
	IssueOverlap   = "overlap"   // starts before the previous cue ends
	IssueShort     = "short"     // on screen less than MinDuration
	IssueLong      = "long"      // on screen more than MaxDuration
	IssueLines     = "lines"     // more than MaxLines lines
	IssueChars     = "chars"     // a line longer than MaxLineChars
	IssueSpeed     = "speed"     // more than MaxCPS characters per second
	IssueUnmatched = "unmatched" // overlaps no reference cue (an extra line)
)

// Subtitle conventions checked per cue.
const (
	MinDuration  = 800
	MaxDuration  = 7000
	MaxLines     = 2
	MaxLineChars = 42
	MaxCPS       = 21
)

// CueReport is the analysis of one proposed cue.
type CueReport struct {
	// Match is the index of the reference cue it overlaps most, -1 for none.
	Match  int      `json:"match"`
	Issues []string `json:"issues"`
}

// Report is the quality of proposed cues against the reference.
type Report struct {
	// Score (0–100) averages Coverage and Matched.
	Score int `json:"score"`
	// Coverage is the share of the reference's speech time the proposed cues cover.
	Coverage float64 `json:"coverage"`
	// Matched is the share of proposed cues that overlap a reference cue.
	Matched float64 `json:"matched"`
	// Cues has one entry per proposed cue.
	Cues []CueReport `json:"cues"`
	// RefMatched tells, per reference cue, whether a proposed cue overlaps it
	// (false: a missing line).
	RefMatched []bool `json:"ref_matched"`
	// Issues counts the cues with each issue code.
	Issues map[string]int `json:"issues"`
}

var tag = regexp.MustCompile(`<[^>]*>`)

// Analyze scores cues against ref and lists each cue's issues. Both must be
// sorted by start time.
func Analyze(ref, cues []Cue) Report {
	rep := Report{Cues: make([]CueReport, len(cues)), RefMatched: make([]bool, len(ref)), Issues: map[string]int{}}
	refU := union(ref)
	if total := spanTotal(refU); total > 0 {
		rep.Coverage = float64(overlap(refU, union(cues), 0)) / float64(total)
	}
	matched, lo := 0, 0
	for i, c := range cues {
		r := CueReport{Match: -1, Issues: []string{}}
		// shortcut: skips reference cues starting a minute before this one; a
		// longer reference cue would be missed (none are that long in practice).
		for lo < len(ref) && ref[lo].Start <= c.Start-60000 {
			lo++
		}
		best := 0
		for j := lo; j < len(ref) && ref[j].Start < c.End; j++ {
			if ov := min(ref[j].End, c.End) - max(ref[j].Start, c.Start); ov > 0 {
				rep.RefMatched[j] = true
				if ov > best {
					best, r.Match = ov, j
				}
			}
		}
		if r.Match >= 0 {
			matched++
		} else {
			r.Issues = append(r.Issues, IssueUnmatched)
		}
		r.Issues = append(r.Issues, cueIssues(cues, i)...)
		for _, is := range r.Issues {
			rep.Issues[is]++
		}
		rep.Cues[i] = r
	}
	if len(cues) > 0 {
		rep.Matched = float64(matched) / float64(len(cues))
	}
	rep.Score = int(math.Round(50 * (rep.Coverage + rep.Matched)))
	return rep
}

func cueIssues(cues []Cue, i int) []string {
	c := cues[i]
	var out []string
	plain := strings.TrimSpace(tag.ReplaceAllString(c.Text, ""))
	dur := c.End - c.Start
	if plain == "" {
		out = append(out, IssueEmpty)
	}
	if i > 0 && c.Start < cues[i-1].End {
		out = append(out, IssueOverlap)
	}
	if dur < MinDuration {
		out = append(out, IssueShort)
	}
	if dur > MaxDuration {
		out = append(out, IssueLong)
	}
	lines := strings.Split(plain, "\n")
	if len(lines) > MaxLines {
		out = append(out, IssueLines)
	}
	chars, longest := 0, 0
	for _, l := range lines {
		n := utf8.RuneCountInString(strings.TrimSpace(l))
		chars, longest = chars+n, max(longest, n)
	}
	if longest > MaxLineChars {
		out = append(out, IssueChars)
	}
	if dur > 0 && float64(chars)*1000/float64(dur) > MaxCPS {
		out = append(out, IssueSpeed)
	}
	return out
}

func spanTotal(sp []span) int {
	t := 0
	for _, x := range sp {
		t += x.e - x.s
	}
	return t
}
