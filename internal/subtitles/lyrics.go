package subtitles

import "strings"

// lyricGap is the longest gap (ms) over which an unfinished lyric line goes
// on into the next cue.
const lyricGap = 2000

// isNote reports whether r marks song lyrics.
func isNote(r rune) bool { return r == '♪' || r == '♫' }

// Lyrics tells which cues are song lyrics, kept as they are rather than
// translated (#20): a cue with ♪ or ♫, and one that goes on with a lyric
// line wrapped over several cues (the cue before has words after its last
// note: "♪ WE GON' MAKE YOU BOUNCE AND"), unless more than lyricGap later.
func Lyrics(cues []Cue) []bool {
	out := make([]bool, len(cues))
	open := false
	for i, c := range cues {
		text := strings.TrimSpace(c.Text)
		if i > 0 && c.Start-cues[i-1].End > lyricGap {
			open = false
		}
		if last := strings.LastIndexFunc(text, isNote); last >= 0 {
			out[i] = true
			open = strings.TrimSpace(text[last+len("♪"):]) != "" // ♫ has the same length
		} else if open {
			out[i] = true
		}
	}
	return out
}
