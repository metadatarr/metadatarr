package subtitles

import (
	"slices"
	"strings"
)

// Roll-up captions (live TV, concerts): a new cue for every word, each
// repeating the screen so far ("♪ FRESH", "♪ FRESH BOY", "♪ FRESH BOY PULL"),
// with the previous line scrolling up as the top line. Translating them cue
// by cue sends every word many times and gives fragments (#20), so they are
// merged into whole lines first.

// rollUpShare is the share of cues that must grow into the next one for a
// track to count as roll-up captions; ordinary subtitles have almost none.
const rollUpShare = 0.5

// rollUpGap is the longest gap (ms) between a roll-up cue and the next.
const rollUpGap = 1000

// screen returns a cue's non-empty lines, spaces collapsed.
func screen(text string) []string {
	var lines []string
	for l := range strings.SplitSeq(text, "\n") {
		if l = strings.Join(strings.Fields(l), " "); l != "" {
			lines = append(lines, l)
		}
	}
	return lines
}

// MergeRollUp merges roll-up captions into one cue per new line: the cues
// that only add words to the screen become the screen they grow into, timed
// from the first word to the end of that screen, minus the lines already
// shown by the screen before (the line that scrolled up). It reports whether
// the track was roll-up captions; other tracks are returned as they are.
func MergeRollUp(cues []Cue) ([]Cue, bool) {
	// Cue i grows into the next: right after it, the same lines with more
	// words on the last one (a new line below is a new cue: the one above is done).
	grows := func(i int) bool {
		if i+1 >= len(cues) || cues[i+1].Start-cues[i].End > rollUpGap {
			return false
		}
		a, b := screen(cues[i].Text), screen(cues[i+1].Text)
		if len(a) == 0 || len(a) != len(b) || !slices.Equal(a[:len(a)-1], b[:len(b)-1]) {
			return false
		}
		last, next := a[len(a)-1], b[len(b)-1]
		return len(next) > len(last) && strings.HasPrefix(next, last)
	}
	n := 0
	for i := range cues {
		if grows(i) {
			n++
		}
	}
	if len(cues) < 20 || float64(n) < rollUpShare*float64(len(cues)) {
		return cues, false
	}
	var out []Cue
	var shown map[string]bool // the lines of the previous screen
	start := 0
	for i := range cues {
		if grows(i) {
			continue
		}
		lines := screen(cues[i].Text)
		next := map[string]bool{}
		for _, l := range lines {
			next[l] = true
		}
		k := 0
		for k < len(lines) && shown[lines[k]] { // the scrolled-up line, shown already
			k++
		}
		switch {
		case k < len(lines):
			out = append(out, Cue{Start: cues[start].Start, End: cues[i].End, Text: strings.Join(lines[k:], "\n")})
		case len(out) > 0: // nothing new on this screen: the last line stays up longer
			out[len(out)-1].End = max(out[len(out)-1].End, cues[i].End)
		}
		shown, start = next, i+1
	}
	return out, true
}
