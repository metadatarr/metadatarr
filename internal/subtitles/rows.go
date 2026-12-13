package subtitles

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// IssueMissing marks a review row with a reference line and no draft line.
const IssueMissing = "missing"

// Row is one line of a download's review (#155): the reference lines and the
// draft's cues that say the same thing. Translators often put one reference
// line on two subtitle lines, or two on one: those share a row, so the
// pairing alone never makes a row doubtful.
type Row struct {
	Start  int      `json:"start"`
	Refs   []int    `json:"refs"`
	Cues   []int    `json:"cues"`
	Issues []string `json:"issues"`
	// Fix is the ID of the AI fix that covers this row (0: none), FixKind its kind.
	Fix     int    `json:"fix"`
	FixKind string `json:"fix_kind"`
	// Doubt: the row has issues and the AI fix didn't find it fine.
	Doubt bool `json:"doubt"`
}

// Rows groups ref and cues (both sorted by start) into review rows. rep is
// Analyze's report on them (with any "meaning" issues added); fixes are the
// draft's AI fixes. A cue joins its best-matching reference line and every
// other one it covers for at least half of that line; a reference line still
// alone joins the cue overlapping it most; one that no cue overlaps is its own
// "missing" row when it has letters.
func Rows(ref, cues []Cue, rep Report, fixes []Fix) []Row {
	n := len(cues)
	parent := make([]int, n+len(ref))
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	union := func(a, b int) { parent[find(a)] = find(b) }
	linked := make([]bool, len(ref))
	bestCue, bestOv := make([]int, len(ref)), make([]int, len(ref))
	lo := 0
	for i, c := range cues {
		if i < len(rep.Cues) && rep.Cues[i].Match >= 0 && rep.Cues[i].Match < len(ref) {
			m := rep.Cues[i].Match
			union(i, n+m)
			linked[m] = true
		}
		for lo < len(ref) && ref[lo].Start <= c.Start-60000 {
			lo++
		}
		for j := lo; j < len(ref) && ref[j].Start < c.End; j++ {
			ov := min(ref[j].End, c.End) - max(ref[j].Start, c.Start)
			if ov <= 0 {
				continue
			}
			if ov > bestOv[j] {
				bestCue[j], bestOv[j] = i, ov
			}
			if d := ref[j].End - ref[j].Start; d > 0 && 2*ov >= d {
				union(i, n+j)
				linked[j] = true
			}
		}
	}
	for j := range ref {
		if !linked[j] && bestOv[j] > 0 {
			union(bestCue[j], n+j)
			linked[j] = true
		}
	}
	groups := map[int]*Row{}
	var out []*Row
	get := func(root int) *Row {
		if r, ok := groups[root]; ok {
			return r
		}
		r := &Row{Refs: []int{}, Cues: []int{}, Issues: []string{}}
		groups[root] = r
		out = append(out, r)
		return r
	}
	for i := range cues {
		get(find(i)).Cues = append(get(find(i)).Cues, i)
	}
	for j, r := range ref {
		if !linked[j] && !hasLetter(r.Text) {
			continue
		}
		get(find(n + j)).Refs = append(get(find(n+j)).Refs, j)
	}
	byAfter := map[string]*Fix{}
	for k := range fixes {
		for _, c := range fixes[k].After {
			byAfter[cueKey(c)] = &fixes[k]
		}
	}
	rows := make([]Row, 0, len(out))
	for _, r := range out {
		if len(r.Cues) > 0 {
			r.Start = cues[r.Cues[0]].Start
		} else {
			r.Start = ref[r.Refs[0]].Start
			r.Issues = append(r.Issues, IssueMissing)
		}
		for _, i := range r.Cues {
			if i >= len(rep.Cues) {
				continue
			}
			for _, is := range rep.Cues[i].Issues {
				if is != IssueEmpty && !slices.Contains(r.Issues, is) {
					r.Issues = append(r.Issues, is)
				}
			}
			if f := byAfter[cueKey(cues[i])]; f != nil && r.Fix == 0 {
				r.Fix, r.FixKind = f.ID, f.Kind
			}
		}
		if r.Fix == 0 && len(r.Cues) == 0 {
			for k := range fixes {
				if len(fixes[k].After) == 0 && overlaps(fixes[k].Refs, r.Refs) {
					r.Fix, r.FixKind = fixes[k].ID, fixes[k].Kind
				}
			}
		}
		r.Doubt = len(r.Issues) > 0 && r.FixKind != FixOK
		rows = append(rows, *r)
	}
	slices.SortStableFunc(rows, func(a, b Row) int { return a.Start - b.Start })
	return rows
}

func hasLetter(s string) bool { return strings.IndexFunc(s, unicode.IsLetter) >= 0 }

func overlaps(a, b []int) bool {
	for _, x := range a {
		if slices.Contains(b, x) {
			return true
		}
	}
	return false
}

func cueKey(c Cue) string { return strconv.Itoa(c.Start) + "|" + strconv.Itoa(c.End) + "|" + c.Text }

// Kinds of an AI fix (#155).
const (
	FixOK      = "ok"      // fine as it is (a split or merged line, a free translation)
	FixRetime  = "retime"  // re-timed to the reference lines it translates
	FixRewrite = "rewrite" // reworded: it said something else
	FixAdd     = "add"     // written: the file had no line for a reference line
	FixWrong   = "wrong"   // still doubtful, with the AI's reason
)

// Fix is one change (or verdict) of the AI fix. Before and After are the
// draft's lines it replaced and put in their place (the same for ok and
// wrong), so it can be undone while those lines are unchanged.
type Fix struct {
	ID     int    `json:"id"`
	Kind   string `json:"kind"`
	Why    string `json:"why"`
	Refs   []int  `json:"refs"`
	Before []Cue  `json:"before"`
	After  []Cue  `json:"after"`
}

// FixLine is a line sent to the AI fix: "R<i>" a reference line, "F<i>" a
// draft line; Flag says why it is doubtful ("" for context lines).
type FixLine struct {
	ID    string
	Start int
	End   int
	Text  string
	Flag  string
}

// FixAnswer is the AI's answer for one doubtful row: the draft lines (F) and
// reference lines (R) concerned, what to do (a Fix kind) and the new text for
// a rewrite or an added line.
type FixAnswer struct {
	F    []string `json:"f"`
	R    []string `json:"r"`
	Do   string   `json:"do"`
	Text string   `json:"text"`
	Why  string   `json:"why"`
}

// Limits of the AI fix.
const (
	FixContext   = 2    // rows sent around each doubtful row
	FixPerBatch  = 40   // doubtful rows per request
	FixMaxDoubt  = 300  // above that the file is likely the wrong one
	FixMaxMoveMS = 3000 // a re-timing moving a line further is refused
)

var flagText = map[string]string{
	IssueSpeed: "too fast to read", IssueShort: "too short", IssueLong: "too long", IssueOverlap: "overlaps the previous line",
	IssueLines: "over 2 lines", IssueChars: "line too long", IssueUnmatched: "no reference line", IssueMissing: "no subtitle line",
	IssueMeaning: "may not say what the reference says",
}

// FixBatches cuts the doubtful rows not yet fixed into requests: each row
// with FixContext rows around it, windows that touch merged, at most
// FixPerBatch doubtful rows a request. It returns the batches (each a list
// of windows) and the number of doubtful rows sent.
func FixBatches(ref, cues []Cue, rows []Row) ([][][]FixLine, int) {
	var doubt []int
	for k, r := range rows {
		if r.Doubt && r.Fix == 0 {
			doubt = append(doubt, k)
		}
	}
	var batches [][][]FixLine
	var batch [][]FixLine
	inBatch := 0
	for a := 0; a < len(doubt); {
		lo, hi, b := max(0, doubt[a]-FixContext), doubt[a]+FixContext, a+1
		for b < len(doubt) && doubt[b]-FixContext <= hi+1 && inBatch+(b-a) < FixPerBatch {
			hi = doubt[b] + FixContext
			b++
		}
		hi = min(hi, len(rows)-1)
		var w []FixLine
		for k := lo; k <= hi; k++ {
			r := rows[k]
			flag := ""
			if r.Doubt && r.Fix == 0 {
				flag = strings.Join(mapSlice(r.Issues, func(s string) string { return cmp.Or(flagText[s], s) }), ", ")
			}
			for _, j := range r.Refs {
				f := ""
				if len(r.Cues) == 0 {
					f = flag
				}
				w = append(w, FixLine{ID: "R" + strconv.Itoa(j), Start: ref[j].Start, End: ref[j].End, Text: ref[j].Text, Flag: f})
			}
			for _, i := range r.Cues {
				w = append(w, FixLine{ID: "F" + strconv.Itoa(i), Start: cues[i].Start, End: cues[i].End, Text: cues[i].Text, Flag: flag})
			}
		}
		batch = append(batch, w)
		inBatch += b - a
		a = b
		if inBatch >= FixPerBatch {
			batches, batch, inBatch = append(batches, batch), nil, 0
		}
	}
	if len(batch) > 0 {
		batches = append(batches, batch)
	}
	return batches, len(doubt)
}

func mapSlice(in []string, f func(string) string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = f(s)
	}
	return out
}

// ApplyFixes applies the AI's answers to cues. Only lines sent (ids in sent)
// are touched, each at most once. Re-timings are computed: the draft lines
// take the span of the reference lines they translate, shared by their length
// in characters, kept between their neighbours; a move over FixMaxMoveMS is
// refused and the row stays doubtful. Fix IDs start after nextID.
func ApplyFixes(ref, cues []Cue, answers []FixAnswer, sent map[string]bool, nextID int) ([]Cue, []Fix) {
	out := slices.Clone(cues)
	used := map[string]bool{}
	var fixes []Fix
	var added []Cue
	parse := func(ids []string, prefix byte, n int) ([]int, bool) {
		var idx []int
		for _, id := range ids {
			id = strings.TrimSpace(id)
			if !sent[id] || used[id] || len(id) < 2 || id[0] != prefix {
				return nil, false
			}
			k, err := strconv.Atoi(id[1:])
			if err != nil || k < 0 || k >= n || slices.Contains(idx, k) {
				return nil, false
			}
			idx = append(idx, k)
		}
		slices.Sort(idx)
		return idx, true
	}
	for _, a := range answers {
		fs, ok1 := parse(a.F, 'F', len(cues))
		rs, ok2 := parse(a.R, 'R', len(ref))
		if !ok1 || !ok2 || len(fs)+len(rs) == 0 {
			continue
		}
		before := make([]Cue, len(fs))
		for k, i := range fs {
			before[k] = cues[i]
		}
		fix := Fix{Kind: a.Do, Why: oneLine(a.Why), Refs: rs, Before: before, After: slices.Clone(before)}
		text := strings.TrimSpace(strings.ReplaceAll(a.Text, " / ", "\n"))
		switch a.Do {
		case FixOK, FixWrong:
		case FixRetime:
			if len(fs) == 0 || len(rs) == 0 {
				continue
			}
			after, ok := retime(ref, out, fs, rs)
			if !ok {
				fix.Kind, fix.Why = FixWrong, "the re-timing the AI asked for moves a line over 3 s: left as it is"
				break
			}
			for k, i := range fs {
				out[i] = after[k]
			}
			fix.After = after
		case FixRewrite:
			if len(fs) != 1 || text == "" || text == cues[fs[0]].Text || utf8.RuneCountInString(text) > 200 {
				continue
			}
			out[fs[0]].Text = text
			fix.After = []Cue{out[fs[0]]}
		case FixAdd:
			if len(fs) != 0 || len(rs) == 0 || text == "" || utf8.RuneCountInString(text) > 200 {
				continue
			}
			c := Cue{Start: ref[rs[0]].Start, End: ref[rs[len(rs)-1]].End, Text: text}
			for _, x := range out { // kept between its neighbours
				if x.End > c.Start && x.Start <= c.Start {
					c.Start = x.End
				}
				if x.Start < c.End && x.Start > c.Start {
					c.End = x.Start
				}
			}
			if c.End-c.Start < MinDuration/2 {
				continue
			}
			added = append(added, c)
			fix.After = []Cue{c}
		default:
			continue
		}
		for _, id := range append(slices.Clone(a.F), a.R...) {
			used[strings.TrimSpace(id)] = true
		}
		nextID++
		fix.ID = nextID
		fixes = append(fixes, fix)
	}
	out = append(out, added...)
	slices.SortStableFunc(out, func(a, b Cue) int { return a.Start - b.Start })
	return out, fixes
}

// retime gives the cues fs (indexes into cues, sorted) the span of the
// reference lines rs, shared by their length, between their neighbours.
func retime(ref, cues []Cue, fs, rs []int) ([]Cue, bool) {
	start, end := ref[rs[0]].Start, ref[rs[len(rs)-1]].End
	for _, j := range rs {
		start, end = min(start, ref[j].Start), max(end, ref[j].End)
	}
	if fs[0] > 0 {
		start = max(start, cues[fs[0]-1].End)
	}
	if last := fs[len(fs)-1]; last+1 < len(cues) {
		end = min(end, cues[last+1].Start)
	}
	total := 0
	for _, i := range fs {
		total += max(1, utf8.RuneCountInString(cues[i].Text))
	}
	after := make([]Cue, len(fs))
	at, done := start, 0
	for k, i := range fs {
		done += max(1, utf8.RuneCountInString(cues[i].Text))
		next := start + (end-start)*done/total
		c := cues[i]
		c.Start, c.End = at, next
		if k < len(fs)-1 {
			c.End = max(at, next-80) // a short gap between the parts
		}
		if c.End-c.Start < MinDuration/2 || abs(c.Start-cues[i].Start) > FixMaxMoveMS || abs(c.End-cues[i].End) > FixMaxMoveMS {
			return nil, false
		}
		after[k] = c
		at = next
	}
	return after, true
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 160 {
		s = string(r[:160])
	}
	return s
}

// UndoFix puts back the lines a fix replaced. ok false when the draft's lines
// changed since (an edit): then nothing is undone.
func UndoFix(cues []Cue, f Fix) ([]Cue, bool) {
	out := slices.Clone(cues)
	for _, c := range f.After {
		k := slices.IndexFunc(out, func(x Cue) bool { return x == c })
		if k < 0 {
			return cues, false
		}
		out = slices.Delete(out, k, k+1)
	}
	out = append(out, f.Before...)
	slices.SortStableFunc(out, func(a, b Cue) int { return a.Start - b.Start })
	return out, true
}

// FixSummary counts a draft's fixes by kind, for the review card.
func FixSummary(fixes []Fix) map[string]int {
	out := map[string]int{}
	for _, f := range fixes {
		out[f.Kind]++
	}
	return out
}

// String formats a fix line for the prompt: "id start-end text [flag]".
func (l FixLine) String() string {
	s := fmt.Sprintf("%s %s-%s %s", l.ID, secs(l.Start), secs(l.End), strings.ReplaceAll(strings.TrimSpace(l.Text), "\n", " / "))
	if l.Flag != "" {
		s = "*" + s + " [" + l.Flag + "]"
	}
	return s
}

func secs(ms int) string { return strconv.FormatFloat(float64(ms)/1000, 'f', 1, 64) }
