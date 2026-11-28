package subtitles

import "time"

// LengthCheck is how a subtitle with no reference to time against is judged:
// its last line must end within the film, and not long before its end.
type LengthCheck struct {
	LastEnd int    `json:"last_end"` // ms
	Film    int    `json:"film"`     // ms, 0 = unknown
	OK      bool   `json:"ok"`
	Reason  string `json:"reason,omitempty"`
}

// Bounds of CheckLength: end credits can take the last 30 % of a short
// animated film; a minute past the end covers rounding and trailing credits.
const (
	minLastEndShare = 0.70
	maxOverrun      = time.Minute
)

// CheckLength compares cues with the film's length (ms).
func CheckLength(cues []Cue, film int) LengthCheck {
	c := LengthCheck{Film: film}
	for _, x := range cues {
		c.LastEnd = max(c.LastEnd, x.End)
	}
	switch {
	case film <= 0:
		c.Reason = "the film's length is unknown"
	case len(cues) == 0:
		c.Reason = "no lines"
	case c.LastEnd > film+int(maxOverrun/time.Millisecond):
		c.Reason = "it ends after the film: another cut or frame rate"
	case float64(c.LastEnd) < minLastEndShare*float64(film):
		c.Reason = "it ends long before the film: another cut, or only part of it"
	default:
		c.OK = true
	}
	return c
}
