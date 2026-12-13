package subtitles

import (
	"slices"
	"strings"
	"testing"
)

func cue(s, e int, t string) Cue { return Cue{Start: s, End: e, Text: t} }

func TestRows(t *testing.T) {
	ref := []Cue{
		cue(1000, 3000, "Not even your family?"),
		cue(4000, 6000, "He's off the rails, is what he is."), // split in 2 French lines
		cue(8000, 9000, "Who's running this?"),                // merged with the next one
		cue(9100, 11000, "Name of Marsden."),
		cue(13000, 15000, "I'll not have it said."), // nothing in French
		cue(16000, 16500, "♪"),                      // no letters, nothing in French: no row
	}
	cues := []Cue{
		cue(1000, 3000, "Pas même votre famille ?"),
		cue(4000, 4900, "Il déraille,"),
		cue(5000, 6000, "c'est ça, la vérité."),
		cue(8200, 10500, "- Qui dirige cette foire ?\n- Un certain Marston, il paraît."),
		cue(20000, 21000, "Une ligne en trop"),
	}
	rep := Analyze(ref, cues)
	rows := Rows(ref, cues, rep, nil)
	type got struct {
		refs, cues []int
		doubt      bool
	}
	var g []got
	for _, r := range rows {
		g = append(g, got{r.Refs, r.Cues, r.Doubt})
	}
	want := []got{
		{[]int{0}, []int{0}, false},
		{[]int{1}, []int{1, 2}, false},
		{[]int{2, 3}, []int{3}, true}, // too fast to read, not "no line here"
		{[]int{4}, []int{}, true},     // missing
		{[]int{}, []int{4}, true},     // no reference line
	}
	if len(g) != len(want) {
		t.Fatalf("rows = %+v", g)
	}
	for i := range want {
		if !slices.Equal(g[i].refs, want[i].refs) || !slices.Equal(g[i].cues, want[i].cues) || g[i].doubt != want[i].doubt {
			t.Errorf("row %d = %+v, want %+v (issues %v)", i, g[i], want[i], rows[i].Issues)
		}
	}
	if !slices.Contains(rows[2].Issues, IssueSpeed) || !slices.Equal(rows[3].Issues, []string{IssueMissing}) {
		t.Errorf("issues = %v / %v", rows[2].Issues, rows[3].Issues)
	}

	// The windows sent: the 3 doubtful rows with 2 rows around, in one request.
	batches, n := FixBatches(ref, cues, rows)
	if n != 3 || len(batches) != 1 || len(batches[0]) != 1 {
		t.Fatalf("batches = %d %+v", n, batches)
	}
	var lines []string
	for _, l := range batches[0][0] {
		lines = append(lines, l.String())
	}
	joined := strings.Join(lines, "\n")
	for _, s := range []string{"R0 1.0-3.0 Not even", "*F3 8.2-10.5 - Qui dirige cette foire ? / - Un certain Marston, il paraît. [too fast to read]",
		"*R4 13.0-15.0 I'll not have it said. [no subtitle line]", "*F4 20.0-21.0"} {
		if !strings.Contains(joined, s) {
			t.Errorf("prompt lines lack %q:\n%s", s, joined)
		}
	}
	sent := map[string]bool{}
	for _, l := range batches[0][0] {
		sent[l.ID] = true
	}

	// The answers: re-time the merged line, add the missing one, F4 is fine,
	// one re-timing too far and an unknown id are refused.
	answers := []FixAnswer{
		{F: []string{"F3"}, R: []string{"R2", "R3"}, Do: FixRetime, Why: "two lines in one"},
		{R: []string{"R4"}, Do: FixAdd, Text: "Je ne veux pas / qu'on dise ça.", Why: "missing"},
		{F: []string{"F4"}, Do: FixOK, Why: "a sound"},
		{F: []string{"F1"}, R: []string{"R0"}, Do: FixRetime},
		{F: []string{"F9"}, Do: FixOK},
		{F: []string{"F3"}, Do: FixOK}, // used already
	}
	out, fixes := ApplyFixes(ref, cues, answers, sent, 0)
	if len(fixes) != 4 || fixes[0].ID != 1 || fixes[3].Kind != FixWrong {
		t.Fatalf("fixes = %+v", fixes)
	}
	if len(out) != 6 || out[3] != cue(8000, 11000, cues[3].Text) || out[4] != cue(13000, 15000, "Je ne veux pas\nqu'on dise ça.") {
		t.Fatalf("cues = %+v", out)
	}
	rows = Rows(ref, out, Analyze(ref, out), fixes)
	doubt := 0
	for _, r := range rows {
		if r.Doubt {
			doubt++
		}
	}
	if doubt != 0 {
		t.Errorf("still doubtful: %+v", rows)
	}
	if b, n := FixBatches(ref, out, rows); n != 0 || len(b) != 0 {
		t.Errorf("fixed rows sent again: %d", n)
	}

	// Undo the added line, then the re-timing.
	back, ok := UndoFix(out, fixes[1])
	if !ok || len(back) != 5 {
		t.Fatalf("undo add = %v %+v", ok, back)
	}
	back, ok = UndoFix(back, fixes[0])
	if !ok || !slices.Equal(back, cues) {
		t.Fatalf("undo retime = %v %+v", ok, back)
	}
	// An edited line can't be undone.
	edited := slices.Clone(out)
	edited[3].Text = "changed"
	if _, ok := UndoFix(edited, fixes[0]); ok {
		t.Error("undo of an edited line worked")
	}
}

func TestRetimeSplit(t *testing.T) {
	ref := []Cue{cue(10000, 14000, "One long English line said in one go.")}
	cues := []Cue{cue(9000, 10500, "Une ligne,"), cue(10600, 12000, "puis une autre bien plus longue.")}
	after, ok := retime(ref, cues, []int{0, 1}, []int{0})
	if !ok || after[0].Start != 10000 || after[1].End != 14000 || after[0].End >= after[1].Start {
		t.Fatalf("split = %v %+v", ok, after)
	}
	// Shared by length: the longer line gets more time.
	if after[0].End-after[0].Start >= after[1].End-after[1].Start {
		t.Errorf("not shared by length: %+v", after)
	}
}
