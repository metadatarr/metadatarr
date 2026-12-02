package subtitles

import (
	"slices"
	"strings"
	"testing"
)

func TestCheckNames(t *testing.T) {
	t.Parallel()
	lines := func(texts ...string) []Cue {
		var out []Cue
		for i, s := range texts {
			out = append(out, Cue{Start: i * 2000, End: i*2000 + 1500, Text: s})
		}
		return out
	}
	times := func(n int, s string) []string { return slices.Repeat([]string{s}, n) }
	mademoiselle := []string{"Lady Hideko", "Sook-hee", "Count Fujiwara", "Uncle Kouzuki", "Ms. Sasaki", "Young Hideko",
		"Hideko's Aunt", "Maid #2", "Bok-soon", "Gu-gai"}
	beautyInside := []string{"Woo-jin", "Yi-soo"}
	mademoiselleSub := lines(append(append(times(8, "Mademoiselle Hideko, le comte Fujiwara est là."),
		times(4, "Sook-hee, viens ici.")...), "Oncle Kouzuki dort.", "Où est Mme Sasaki ?")...)
	beautySub := lines(append(times(12, "Woo-jin, c'est moi."), "Je me réveille chaque jour dans un autre corps.")...)

	tests := []struct {
		name       string
		characters []string
		cues       []Cue
		verdict    string
		found      []string
	}{
		{"right film", mademoiselle, mademoiselleSub, FilmRight, []string{"hideko", "sookhee", "fujiwara", "kouzuki", "sasaki"}},
		{"right film, one main name", beautyInside, beautySub, FilmRight, []string{"woojin"}},
		{"wrong film", mademoiselle, beautySub, FilmWrong, []string{}},
		{"wrong film, two names", beautyInside, mademoiselleSub, FilmWrong, []string{}},
		{"no names in the cast", []string{"Himself", "Narrator", "Self - Host", "Guard #1"}, mademoiselleSub, FilmUnknown, []string{}},
		{"no cast", nil, beautySub, FilmUnknown, []string{}},
		{"few mentions", mademoiselle, lines("Hideko ?", "Fujiwara !", "Kouzuki.", "Rien."), FilmUnknown, []string{"hideko", "fujiwara", "kouzuki"}},
		{"hyphen, space or neither", beautyInside, lines(append(append(times(4, "woo-jin"), times(4, "WOO JIN")...), times(4, "Woojin")...)...),
			FilmRight, []string{"woojin"}},
		{"accents", []string{"Hélène Dupré", "Zoë"}, lines(times(10, "Helene ? DUPRÉ ? zoe ?")...), FilmRight, []string{"helene", "dupre", "zoe"}},
		{"whole words only", []string{"Ann-Marie", "Tom Hanson"}, lines(times(12, "Tomorrow, Annmariel and Hansons.")...), FilmWrong, []string{}},
	}
	for _, tt := range tests {
		m := CheckNames(tt.characters, tt.cues)
		if m.Verdict != tt.verdict || !slices.Equal(m.Found, tt.found) {
			t.Errorf("%s: got %s, found %s (%d mentions of %s); want %s, found %s", tt.name, m.Verdict,
				strings.Join(m.Found, ","), m.Mentions, strings.Join(m.Names, ","), tt.verdict, strings.Join(tt.found, ","))
		}
	}
}
