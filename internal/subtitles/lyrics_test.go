package subtitles

import (
	"fmt"
	"testing"
)

func TestLyrics(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		texts []string
		want  string
	}{
		{"notes on both ends", []string{"♪ HATE US LOVE US ♪", "Thank you!"}, "[true false]"},
		{"a lyric wrapped over cues", []string{"♪ WE GON' MAKE YOU BOUNCE AND", "YOU SAY", "(YEAH) ♪", "So good."}, "[true true true false]"},
		{"♫ too", []string{"♫ la la la", "la ♫", "Hello"}, "[true true false]"},
		{"dialogue only", []string{"AND IT HAS BEEN SUCH A LONG", "TIME."}, "[false false]"},
		{"a lone note line", []string{"♪", "Hi"}, "[true false]"},
	}
	for _, tt := range tests {
		cues := make([]Cue, len(tt.texts))
		for i, x := range tt.texts {
			cues[i] = Cue{Start: i * 1000, End: i*1000 + 900, Text: x}
		}
		if got := fmt.Sprint(Lyrics(cues)); got != tt.want {
			t.Errorf("%s: %s, want %s", tt.name, got, tt.want)
		}
	}
	// An unfinished lyric doesn't reach dialogue more than 2 s later.
	cues := []Cue{{Start: 0, End: 1000, Text: "♪ INTRO"}, {Start: 5000, End: 6000, Text: "Welcome everyone"}}
	if got := fmt.Sprint(Lyrics(cues)); got != "[true false]" {
		t.Errorf("after a gap: %s", got)
	}
}
