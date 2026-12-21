package subtitles

import (
	"fmt"
	"testing"
)

func TestParseName(t *testing.T) {
	cases := []struct {
		name            string
		season, episode int
		pattern         string
		two             bool
		lang            string
	}{
		{"Show.S01E02.720p.HDTV.x264-GRP.en.srt", 1, 2, "sxxexx", false, "en"},
		{"show s1e2.srt", 1, 2, "sxxexx", false, ""},
		{"Show S01.E02.eng.srt", 1, 2, "sxxexx", false, "en"},
		{"Show.S01E02E03.srt", 1, 2, "sxxexx", true, ""},
		{"Show.S01E02-E03.srt", 1, 2, "sxxexx", true, ""},
		{"Show 1x02 Title.srt", 1, 2, "1x02", false, ""},
		{"Show Season 1 Episode 2.srt", 1, 2, "season episode", false, ""},
		{"Show Episode 2.srt", 0, 2, "episode", false, ""},
		{"Show Ep 02 [1A2B3C4D].srt", 0, 2, "episode", false, ""},
		{"Show.E02.French.srt", 0, 2, "episode", false, "fr"},
		{"Show #02.srt", 0, 2, "episode", false, ""},
		{"ショー 第2話.srt", 0, 2, "episode", false, ""},
		{"[GRP] Show - 02 [720p].srt", 0, 0, "bare", false, ""},
		{"Show - 02 - Title.srt", 0, 0, "bare", false, ""},
		{"Title only.srt", 0, 0, "", false, ""},
		{"Show Name 2005 - 03.srt", 0, 0, "bare", false, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			x := ParseName(c.name, "Show")
			if x.Season != c.season || x.Episode != c.episode || x.Pattern != c.pattern || x.Two != c.two || x.Lang != c.lang {
				t.Fatalf("got %+v", x)
			}
		})
	}
}

func TestResolveBare(t *testing.T) {
	var infos []NameInfo
	for i := 1; i <= 4; i++ {
		infos = append(infos, ParseName(fmt.Sprintf("Show 1 - %02d - Title.srt", i), "Show"))
	}
	ResolveBare(infos)
	for i, x := range infos {
		if x.Episode != i+1 {
			t.Fatalf("file %d: %+v", i, x)
		}
	}
}

func season(n, count, offset int) []Ep {
	var out []Ep
	for i := 1; i <= count; i++ {
		out = append(out, Ep{Key: fmt.Sprintf("k%d-%d", n, i), Season: n, Number: i, Abs: offset + i})
	}
	return out
}

func TestMatchAndNumbering(t *testing.T) {
	s1, s2 := season(1, 12, 0), season(2, 12, 12)
	all := append(append([]Ep{}, s1...), s2...)
	names := func(f string, a ...int) []NameInfo {
		var infos []NameInfo
		for _, n := range a {
			infos = append(infos, ParseName(fmt.Sprintf(f, n), "Show"))
		}
		ResolveBare(infos)
		return infos
	}

	// Season 1 by episode number.
	infos := names("Show - %02d.srt", 1, 2, 3)
	if m := SuggestNumbering(infos, s1, true); m != NumberEpisode {
		t.Fatalf("numbering %s", m)
	}
	got := MatchFiles(infos, s1, all, NumberEpisode, true)
	if got[2].Key != "k1-3" {
		t.Fatalf("%+v", got)
	}

	// Season 2 with absolute numbers 13, 14.
	infos = names("Show - %02d.srt", 13, 14)
	if m := SuggestNumbering(infos, s2, true); m != NumberAbsolute {
		t.Fatalf("numbering %s", m)
	}
	got = MatchFiles(infos, s2, all, NumberAbsolute, true)
	if got[0].Key != "k2-1" || got[1].Key != "k2-2" {
		t.Fatalf("%+v", got)
	}
	// The same files asked as season 2's episode numbers: nothing there.
	if got = MatchFiles(infos, s2, all, NumberEpisode, true); got[0].Key != "" {
		t.Fatalf("%+v", got)
	}

	// Show scope: bare numbers are absolute.
	infos = names("Show - %02d.srt", 1, 13)
	if m := SuggestNumbering(infos, all, false); m != NumberAbsolute {
		t.Fatalf("numbering %s", m)
	}
	got = MatchFiles(infos, all, all, NumberAbsolute, false)
	if got[1].Key != "k2-1" {
		t.Fatalf("%+v", got)
	}

	// An explicit SxxExx of another season is not in this season.
	infos = []NameInfo{ParseName("Show.S02E01.srt", "Show")}
	if got = MatchFiles(infos, s1, all, NumberEpisode, true); got[0].Key != "" || got[0].Reason == "" {
		t.Fatalf("%+v", got)
	}
	// No number: unmatched.
	infos = []NameInfo{ParseName("Title.srt", "Show")}
	if got = MatchFiles(infos, s1, all, NumberEpisode, true); got[0].Key != "" {
		t.Fatalf("%+v", got)
	}
}

func TestMatchByOrder(t *testing.T) {
	s1 := season(1, 3, 0)
	infos := []NameInfo{ParseName("b 10.srt", ""), ParseName("b 2.srt", ""), ParseName("b 3.srt", "")}
	// Plain numbers would match; order ignores them: 2, 3, 10.
	got := MatchFiles(infos, s1, s1, NumberOrder, true)
	if got[1].Key != "k1-1" || got[2].Key != "k1-2" || got[0].Key != "k1-3" || !got[0].Order {
		t.Fatalf("%+v", got)
	}
	// Order only applies when the counts are equal.
	if got = MatchFiles(infos[:2], s1, s1, NumberOrder, true); got[0].Key != "" {
		t.Fatalf("%+v", got)
	}
	if m := SuggestNumbering([]NameInfo{ParseName("alpha.srt", ""), ParseName("beta.srt", ""), ParseName("gamma.srt", "")}, s1, true); m != NumberOrder {
		t.Fatalf("numbering %s", m)
	}
}

func TestDetectLanguage(t *testing.T) {
	cue := func(s string) Cue { return Cue{Text: s} }
	en := []Cue{cue("What are you doing here? I don't know about that."), cue("You can't just leave, this is not what they said."),
		cue("We will have the money for all of them."), cue("It was just a thing that I didn't want to say."), cue("Do you know what the matter is with this?")}
	fr := []Cue{cue("Qu'est-ce que vous faites ici ? Je ne sais pas."), cue("C'est une très bonne idée, mais pas pour nous."),
		cue("Il est dans les bois avec tout le monde."), cue("Nous sommes bien dans cette maison, elle est belle."), cue("Je suis sûr que ce sont des gens bien.")}
	if l, ok := DetectLanguage(en); !ok || l != "en" {
		t.Fatalf("en: %s %v", l, ok)
	}
	if l, ok := DetectLanguage(fr); !ok || l != "fr" {
		t.Fatalf("fr: %s %v", l, ok)
	}
	if _, ok := DetectLanguage([]Cue{cue("Hi")}); ok {
		t.Fatal("too short must not detect")
	}
}
