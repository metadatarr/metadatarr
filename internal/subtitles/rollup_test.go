package subtitles

import (
	"fmt"
	"strings"
	"testing"
)

// cues 2000–2024 of a concert's embedded English track (#20): one cue per word.
func rollUpSample() []Cue {
	rows := []struct {
		s, e int
		t    string
	}{
		{1557596, 1558456, "RIGHT VIBE ♪\n♪ SMOOTH LIKE BUTTER ♪"},
		{1558456, 1558489, "♪ SMOOTH LIKE BUTTER ♪\n♪"},
		{1558489, 1558526, "♪ SMOOTH LIKE BUTTER ♪\n♪ HATE"},
		{1558526, 1558555, "♪ SMOOTH LIKE BUTTER ♪\n♪ HATE US"},
		{1558555, 1558596, "♪ SMOOTH LIKE BUTTER ♪\n♪ HATE US LOVE"},
		{1558596, 1558631, "♪ SMOOTH LIKE BUTTER ♪\n♪ HATE US LOVE US"},
		{1558631, 1559498, "♪ SMOOTH LIKE BUTTER ♪\n♪ HATE US LOVE US ♪"},
		{1559498, 1559531, "♪ HATE US LOVE US ♪\n♪"},
		{1559531, 1559569, "♪ HATE US LOVE US ♪\n♪ FRESH"},
		{1559569, 1559603, "♪ HATE US LOVE US ♪\n♪ FRESH BOY"},
		{1559603, 1559637, "♪ HATE US LOVE US ♪\n♪ FRESH BOY PULL"},
		{1559637, 1559669, "♪ HATE US LOVE US ♪\n♪ FRESH BOY PULL UP"},
		{1559669, 1559705, "♪ HATE US LOVE US ♪\n♪ FRESH BOY PULL UP AND"},
		{1559705, 1559740, "♪ HATE US LOVE US ♪\n♪ FRESH BOY PULL UP AND WE"},
		{1559740, 1560546, "♪ HATE US LOVE US ♪\n♪ FRESH BOY PULL UP AND WE LAY"},
		{1560546, 1560578, "♪ FRESH BOY PULL UP AND WE LAY\nLOW"},
		{1560578, 1561586, "♪ FRESH BOY PULL UP AND WE LAY\nLOW ♪"},
		{1561586, 1561622, "LOW ♪\n♪"},
		{1561622, 1561657, "LOW ♪\n♪ ALL"},
		{1561657, 1561692, "LOW ♪\n♪ ALL THE"},
		{1561692, 1561725, "LOW ♪\n♪ ALL THE PLAYAS"},
		{1561725, 1561757, "LOW ♪\n♪ ALL THE PLAYAS GET"},
		{1561757, 1561792, "LOW ♪\n♪ ALL THE PLAYAS GET MOVIN'"},
		{1561792, 1562592, "LOW ♪\n♪ ALL THE PLAYAS GET MOVIN' WHEN"},
		{1562592, 1562627, "♪ ALL THE PLAYAS GET MOVIN' WHEN\nTHE"},
	}
	out := make([]Cue, len(rows))
	for i, r := range rows {
		out[i] = Cue{Start: r.s, End: r.e, Text: r.t}
	}
	return out
}

func TestMergeRollUp(t *testing.T) {
	t.Parallel()
	got, ok := MergeRollUp(rollUpSample())
	var lines []string
	for _, c := range got {
		lines = append(lines, fmt.Sprintf("%d-%d %s", c.Start, c.End, strings.ReplaceAll(c.Text, "\n", " / ")))
	}
	want := []string{
		"1557596-1558456 RIGHT VIBE ♪ / ♪ SMOOTH LIKE BUTTER ♪", // the first screen: nothing shown before
		"1558456-1559498 ♪ HATE US LOVE US ♪",                   // from its first word to the end of the screen
		"1559498-1560546 ♪ FRESH BOY PULL UP AND WE LAY",
		"1560546-1561586 LOW ♪",
		"1561586-1562592 ♪ ALL THE PLAYAS GET MOVIN' WHEN",
		"1562592-1562627 THE", // the track's last cue (cut short here)
	}
	if !ok || strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("merged (%v):\n%s\nwant:\n%s", ok, strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}

	// Ordinary subtitles, even with a repeated line, are left alone.
	plain := make([]Cue, 300)
	for i := range plain {
		plain[i] = Cue{Start: i * 3000, End: i*3000 + 2000, Text: fmt.Sprintf("Line %d", i)}
	}
	plain[10].Text, plain[11].Text = "Run!", "Run! Now!"
	if out, ok := MergeRollUp(plain); ok || len(out) != 300 {
		t.Errorf("plain track merged: %v, %d cues", ok, len(out))
	}
	// The same line over and over (a chant) is not roll-up.
	for i := range plain {
		plain[i].Text = "Hello"
	}
	if out, ok := MergeRollUp(plain); ok || len(out) != 300 {
		t.Errorf("repeated line merged: %v, %d cues", ok, len(out))
	}
}
