package subtitles

import (
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		in   []byte
		want []Cue
	}{
		{"srt", []byte("1\r\n00:00:01,000 --> 00:00:02,500\r\n<i>Bonjour</i>\r\nà vous\r\n\r\n2\r\n00:01:00,000 --> 00:01:01,000\r\nSalut\r\n"),
			[]Cue{{1000, 2500, "<i>Bonjour</i>\nà vous"}, {60000, 61000, "Salut"}}},
		{"vtt", []byte("WEBVTT\n\nNOTE hi\n\n00:01.000 --> 00:02.000 align:start\nHello\n\nid\n01:00:00.5 --> 01:00:01.000\nBye\n"),
			[]Cue{{1000, 2000, "Hello"}, {3600500, 3601000, "Bye"}}},
		{"ass", []byte("[Script Info]\nTitle: x\n\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n" +
			"Dialogue: 0,0:00:03.50,0:00:05.00,Default,,0,0,0,,{\\i1}Oui,{\\i0} non\\Nfin\n" +
			"Dialogue: 0,0:00:01.00,0:00:02.00,Default,,0,0,0,,{\\pos(1,2)}Avant\n"),
			[]Cue{{1000, 2000, "Avant"}, {3500, 5000, "<i>Oui,</i> non\nfin"}}},
		{"windows-1252", []byte("1\n00:00:01,000 --> 00:00:02,000\nD\xe9j\xe0 vu \x85 \x80\n"),
			[]Cue{{1000, 2000, "Déjà vu … €"}}},
		{"utf-8 bom", []byte("\xef\xbb\xbf1\n00:00:01,000 --> 00:00:02,000\nÉté\n"),
			[]Cue{{1000, 2000, "Été"}}},
		{"utf-16le", utf16le("1\n00:00:01,000 --> 00:00:02,000\nÇa\n"),
			[]Cue{{1000, 2000, "Ça"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse(tt.in)
			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("Parse = %+v, %v; want %+v", got, err, tt.want)
			}
		})
	}
	if _, err := Parse([]byte("not a subtitle")); err != ErrNoCues {
		t.Errorf("garbage: err = %v", err)
	}
}

func utf16le(s string) []byte {
	b := []byte{0xFF, 0xFE}
	for _, r := range s {
		b = append(b, byte(r), byte(r>>8))
	}
	return b
}

func TestFormatSRTRoundTrip(t *testing.T) {
	t.Parallel()
	in := []Cue{{0, 1500, "a\nb"}, {3723004, 3724000, "c"}}
	if !strings.Contains(string(FormatSRT(in)), "01:02:03,004 --> 01:02:04,000") {
		t.Errorf("stamp: %q", FormatSRT(in))
	}
	got, err := Parse(FormatSRT(in))
	if err != nil || !reflect.DeepEqual(got, in) {
		t.Fatalf("round trip = %+v, %v", got, err)
	}
}

// film makes a synthetic reference track: n cues of 1–4 s with gaps of 0.2–6 s.
func film(seed uint64, n int) []Cue {
	rng := rand.New(rand.NewPCG(seed, 1))
	cues := make([]Cue, n)
	t := 5000
	for i := range cues {
		d := 1000 + rng.IntN(3000)
		cues[i] = Cue{Start: t, End: t + d, Text: "line"}
		t += d + 200 + rng.IntN(5800)
	}
	return cues
}

// translate makes a "translation" of ref: jittered timing, a few lines merged
// or dropped, then f applied to each start/end.
func translate(ref []Cue, f func(i, ms int) int) []Cue {
	rng := rand.New(rand.NewPCG(7, 7))
	var out []Cue
	for i := 0; i < len(ref); i++ {
		c := ref[i]
		switch rng.IntN(20) {
		case 0:
			continue // dropped
		case 1:
			if i+1 < len(ref) {
				c.End = ref[i+1].End // merged with the next one
				i++
			}
		}
		j := rng.IntN(161) - 80
		out = append(out, Cue{Start: f(i, c.Start+j), End: f(i, c.End+j), Text: "ligne"})
	}
	return out
}

func TestAlign(t *testing.T) {
	t.Parallel()
	ref := film(1, 900) // about 1 h 15 min
	tests := []struct {
		name     string
		cand     []Cue
		ratio    float64
		segments []int // expected offsets per segment, ±60 ms
		good     bool  // score ≥ 80
	}{
		{"in sync", translate(ref, func(_, ms int) int { return ms }), 1, []int{0}, true},
		{"shifted +2.4 s", translate(ref, func(_, ms int) int { return ms + 2400 }), 1, []int{-2400}, true},
		{"shifted -31 s", translate(ref, func(_, ms int) int { return ms - 31000 }), 1, []int{31000}, true},
		{"25 fps release", translate(ref, func(_, ms int) int { return int(float64(ms)*23.976/25) + 1200 }), 25 / 23.976, []int{-1251}, true},
		{"extra scene in the reference at cue 450", translate(ref, func(i, ms int) int {
			if i >= 450 {
				return ms - 45000
			}
			return ms + 500
		}), 1, []int{-500, 45000}, true},
		{"wrong film", film(2, 900), 0, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			out, fit := Align(ref, tt.cand)
			rep := Analyze(ref, out)
			if got := rep.Score >= 80; got != tt.good {
				t.Fatalf("score = %d (coverage %.2f, matched %.2f), fit %s", rep.Score, rep.Coverage, rep.Matched, fit.Label())
			}
			if tt.segments == nil {
				return
			}
			if diff := fit.Ratio - tt.ratio; diff > 1e-9 || diff < -1e-9 {
				t.Errorf("ratio = %v, want %v", fit.Ratio, tt.ratio)
			}
			if len(fit.Segments) != len(tt.segments) {
				t.Fatalf("segments = %s, want offsets %v", fit.Label(), tt.segments)
			}
			for i, s := range fit.Segments {
				if d := s.Offset - tt.segments[i]; d > 60 || d < -60 {
					t.Errorf("segment %d offset = %d, want %d (%s)", i, s.Offset, tt.segments[i], fit.Label())
				}
			}
		})
	}
}

func TestAnalyzeIssues(t *testing.T) {
	t.Parallel()
	ref := []Cue{{0, 2000, "a"}, {5000, 7000, "b"}}
	cues := []Cue{
		{0, 2000, "Bonjour"},
		{1500, 2000, ""},
		{10000, 18000, "1\n2\n3"},
		{20000, 21000, strings.Repeat("x", 43)},
	}
	rep := Analyze(ref, cues)
	want := [][]string{
		{},
		{IssueEmpty, IssueOverlap, IssueShort},
		{IssueUnmatched, IssueLong, IssueLines},
		{IssueUnmatched, IssueChars, IssueSpeed},
	}
	for i, w := range want {
		if !reflect.DeepEqual(rep.Cues[i].Issues, w) {
			t.Errorf("cue %d issues = %v, want %v", i, rep.Cues[i].Issues, w)
		}
	}
	if rep.Cues[0].Match != 0 || rep.Cues[2].Match != -1 || !rep.RefMatched[0] || rep.RefMatched[1] {
		t.Errorf("matches = %+v %v", rep.Cues, rep.RefMatched)
	}
	if rep.Coverage != 0.5 || rep.Matched != 0.5 || rep.Score != 50 {
		t.Errorf("score = %d %.2f %.2f", rep.Score, rep.Coverage, rep.Matched)
	}
}

func TestAnalyzeSoundDescriptions(t *testing.T) {
	t.Parallel()
	ref := []Cue{{0, 2000, "Hello"}}
	cues := []Cue{
		{0, 2000, "Bonjour"},
		{3000, 5000, "<i>Musique de tension</i>"},
		{6000, 8000, "[door slams]"},
		{9000, 11000, "(Il tousse.)\n- <i>Sirènes</i>"},
		{12000, 14000, "♪ La la la ♪"},
		{14500, 14900, "<i>Elle lâche son arme,\nil l'écarte.</i>"},
		{15000, 17000, "Chut."},                       // dialogue: still flagged
		{18000, 20000, "<i>Cri</i> Non !"},            // mixed: still flagged
		{21000, 23000, "<i>Cri</i> et <i>pleurs</i>"}, // not one span
	}
	rep := Analyze(ref, cues)
	for i, want := range []bool{false, false, false, false, false, false, true, true, true} {
		if got := slices.Contains(rep.Cues[i].Issues, IssueUnmatched); got != want {
			t.Errorf("cue %d %q unmatched = %v, want %v", i, cues[i].Text, got, want)
		}
	}
	if rep.Matched != 0.25 || rep.Issues[IssueUnmatched] != 3 { // 1 matched of the 4 that aren't sounds
		t.Errorf("matched = %.2f, unmatched = %d", rep.Matched, rep.Issues[IssueUnmatched])
	}
}

func TestAlignOutputIsSortedAndNonNegative(t *testing.T) {
	t.Parallel()
	ref := film(3, 600)
	// Late by 6 s with an early first line, and a scene missing from the
	// reference at cue 300 (later lines move back over earlier ones).
	cand := translate(ref, func(i, ms int) int {
		if i >= 300 {
			return ms + 6000 + 40000
		}
		return ms + 6000
	})
	cand = append([]Cue{{Start: 1000, End: 2500, Text: "début"}}, cand...)
	// Lines of the extra scene, in the 40 s gap: whichever offset they get,
	// some land over the neighbouring segment.
	gap := ref[300].Start + 6000
	for t := gap + 2000; t < gap+38000; t += 2500 {
		cand = append(cand, Cue{Start: t, End: t + 2000, Text: "scène"})
	}
	slices.SortFunc(cand, func(a, b Cue) int { return a.Start - b.Start })
	out, fit := Align(ref, cand)
	if len(fit.Segments) < 2 {
		t.Fatalf("no cut found: %s", fit.Label())
	}
	for i, c := range out {
		if c.Start < 0 || c.End < c.Start {
			t.Fatalf("cue %d = %+v", i, c)
		}
		if i > 0 && c.Start < out[i-1].Start {
			t.Fatalf("cue %d starts before cue %d: %+v %+v", i, i-1, out[i-1], c)
		}
	}
}

func TestParseDropsAbsurdTimes(t *testing.T) {
	t.Parallel()
	got, err := Parse([]byte("1\n00:00:01,000 --> 00:00:02,000\nok\n\n2\n9999:00:00,000 --> 9999:00:01,000\nno\n"))
	if err != nil || len(got) != 1 || got[0].Text != "ok" {
		t.Fatalf("Parse = %+v, %v", got, err)
	}
	if _, err := Parse([]byte("1\n9999:00:00,000 --> 9999:00:01,000\nno\n")); err != ErrNoCues {
		t.Errorf("only absurd cues: err = %v", err)
	}
}

// A line not written yet (a hand-made draft) is left out, and numbering stays continuous.
func TestFormatSRTSkipsEmptyLines(t *testing.T) {
	t.Parallel()
	got := string(FormatSRT([]Cue{{Start: 0, End: 1000, Text: "Un"}, {Start: 2000, End: 3000, Text: "  "}, {Start: 4000, End: 5000, Text: "Deux"}}))
	want := "1\r\n00:00:00,000 --> 00:00:01,000\r\nUn\r\n\r\n2\r\n00:00:04,000 --> 00:00:05,000\r\nDeux\r\n\r\n"
	if got != want {
		t.Errorf("FormatSRT = %q", got)
	}
}

// A file made for 25 fps played at 23.976: later and later over the film.
func TestDrift(t *testing.T) {
	t.Parallel()
	var cand []Cue
	for i := range 3 {
		cand = append(cand, Cue{Start: i * 60_000, End: i*60_000 + 1000, Text: "x"})
	}
	got := Fit{Ratio: 0.96, Segments: []Segment{{Offset: -500}}}.Drift(cand)
	if want := []DriftPoint{{At: -500, Late: 500}, {At: 114_700, Late: 5300}}; !slices.Equal(got, want) {
		t.Errorf("drift = %v, want %v", got, want)
	}
	// Two parts with their own shift, the second of one line.
	got = Fit{Ratio: 1, Segments: []Segment{{Offset: -1000}, {From: 2, Offset: 2000}}}.Drift(cand)
	if want := []DriftPoint{{At: -1000, Late: 1000}, {At: 59_000, Late: 1000}, {At: 122_000, Late: -2000}}; !slices.Equal(got, want) {
		t.Errorf("drift = %v, want %v", got, want)
	}
}
