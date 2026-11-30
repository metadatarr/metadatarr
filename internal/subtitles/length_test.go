package subtitles

import "testing"

func TestCheckLength(t *testing.T) {
	t.Parallel()
	const min = 60_000
	cues := func(lastEnd int) []Cue { return []Cue{{Start: 1000, End: 3000}, {Start: lastEnd - 2000, End: lastEnd}} }
	tests := []struct {
		name string
		cues []Cue
		film int
		ok   bool
	}{
		{"ends before the credits", cues(82 * min), 91 * min, true},
		{"ends at 70 %", cues(70 * min), 100 * min, true},
		{"ends a little after the film", cues(91*min + 30_000), 91 * min, true},
		{"ends long before the film", cues(40 * min), 91 * min, false},
		{"ends after the film", cues(96 * min), 91 * min, false},
		{"unknown length", cues(82 * min), 0, false},
		{"no lines", nil, 91 * min, false},
	}
	for _, tt := range tests {
		c := CheckLength(tt.cues, tt.film)
		if c.OK != tt.ok || (!c.OK && c.Reason == "") {
			t.Errorf("%s: %+v", tt.name, c)
		}
	}
}
