package subtitles

import (
	"cmp"
	"fmt"
	"math"
	"math/cmplx"
	"slices"
)

// Fit is how a candidate's timing was mapped onto the reference: every time
// is multiplied by Ratio, then each segment adds its Offset (several
// segments when the releases have different cuts).
type Fit struct {
	Ratio float64 `json:"ratio"`
	// FPS is "25 → 23.976" when Ratio corrects a frame-rate difference ("" for 1).
	FPS      string    `json:"fps"`
	Segments []Segment `json:"segments"`
}

// Segment applies Offset (ms) to the candidate's original cues from index
// From (to the next segment's From). At is the aligned start of its first cue.
type Segment struct {
	From   int `json:"from"`
	At     int `json:"at"`
	Offset int `json:"offset"`
}

// frame-rate ratios tried: candidate fps / reference fps.
var ratios = []struct {
	cand, ref string
	r         float64
}{
	{"", "", 1},
	{"25", "23.976", 25 / 23.976}, {"23.976", "25", 23.976 / 25},
	{"24", "23.976", 24 / 23.976}, {"23.976", "24", 23.976 / 24},
	{"25", "24", 25.0 / 24}, {"24", "25", 24.0 / 25},
}

const (
	coarseBin   = 100  // ms per bin of the FFT cross-correlation
	splitCost   = 4000 // ms of overlap a split must win to be worth it
	maxSegments = 8    // offsets considered by the split fit
)

// Align re-times cand against ref: the best frame-rate ratio and offset by
// FFT cross-correlation of speech activity, refined to 10 ms, then a split fit
// (dynamic programming over the strongest offsets, each change penalised) for
// releases with extra or missing scenes. cand is not modified.
func Align(ref, cand []Cue) ([]Cue, Fit) {
	if len(ref) == 0 || len(cand) == 0 {
		return slices.Clone(cand), Fit{Ratio: 1, Segments: []Segment{{}}}
	}
	refU := union(ref)
	best, bestScore := 0, -1.0
	var bestCorr []float64
	for i, r := range ratios {
		corr := xcorr(refU, union(scaled(cand, r.r, 0)))
		if m := slices.Max(corr); m > bestScore {
			best, bestScore, bestCorr = i, m, corr
		}
	}
	r := ratios[best]
	sc := scaled(cand, r.r, 0)
	offsets := peaks(bestCorr, maxSegments)
	for i, o := range offsets {
		offsets[i] = refine(refU, union(sc), o)
	}
	perCue := splitFit(refU, sc, offsets)

	fit := Fit{Ratio: r.r}
	if r.cand != "" {
		fit.FPS = r.cand + " → " + r.ref
	}
	out := make([]Cue, len(sc))
	for i, c := range sc {
		o := perCue[i]
		// Lines moved before the start are kept at 0 (flagged too short) for the user to fix.
		out[i] = Cue{Start: max(0, c.Start+o), End: max(0, c.End+o), Text: c.Text}
		if i == 0 || o != perCue[i-1] {
			fit.Segments = append(fit.Segments, Segment{From: i, At: out[i].Start, Offset: o})
		}
	}
	// Segments with different offsets can overlap: keep the result in time order.
	slices.SortStableFunc(out, func(a, b Cue) int { return a.Start - b.Start })
	return out, fit
}

// DriftPoint says how late the subtitle is at a moment of the film (ms; below 0: early).
type DriftPoint struct {
	At   int `json:"at"`
	Late int `json:"late"`
}

// Drift is how late cand, the subtitle f was made for, is over the film: the
// first and the last line of each segment, straight lines between them.
func (f Fit) Drift(cand []Cue) []DriftPoint {
	var out []DriftPoint
	for i, seg := range f.Segments {
		last := len(cand) - 1
		if i+1 < len(f.Segments) {
			last = f.Segments[i+1].From - 1
		}
		for k := seg.From; k <= last; k += max(1, last-seg.From) {
			due := int(math.Round(float64(cand[k].Start)*f.Ratio)) + seg.Offset
			out = append(out, DriftPoint{At: due, Late: cand[k].Start - due})
		}
	}
	return out
}

// Label describes a fit for people, e.g. "×1.043 (25 → 23.976 fps), +2.4 s, cut at 41:12 (+30.0 s)".
func (f Fit) Label() string {
	s := ""
	if f.FPS != "" {
		s = fmt.Sprintf("×%.3f (%s fps), ", f.Ratio, f.FPS)
	}
	for i, seg := range f.Segments {
		if i == 0 {
			s += fmt.Sprintf("%+.1f s", float64(seg.Offset)/1000)
		} else {
			s += fmt.Sprintf(", cut at %d:%02d (%+.1f s)", seg.At/60000, seg.At/1000%60, float64(seg.Offset)/1000)
		}
	}
	return s
}

func scaled(cues []Cue, r float64, off int) []Cue {
	out := make([]Cue, len(cues))
	for i, c := range cues {
		out[i] = Cue{Start: int(math.Round(float64(c.Start)*r)) + off, End: int(math.Round(float64(c.End)*r)) + off, Text: c.Text}
	}
	return out
}

// span is a [start, end) time range in ms.
type span struct{ s, e int }

// union merges cues into sorted, disjoint speech spans.
func union(cues []Cue) []span {
	sp := make([]span, 0, len(cues))
	for _, c := range cues {
		if c.End > c.Start {
			sp = append(sp, span{c.Start, c.End})
		}
	}
	slices.SortFunc(sp, func(a, b span) int { return cmp.Compare(a.s, b.s) })
	out := sp[:0]
	for _, x := range sp {
		if n := len(out); n > 0 && x.s <= out[n-1].e {
			out[n-1].e = max(out[n-1].e, x.e)
		} else {
			out = append(out, x)
		}
	}
	return out
}

// overlap is the total time (ms) spans a and b (both sorted, disjoint) share,
// with b shifted by off.
func overlap(a, b []span, off int) int {
	total, i, j := 0, 0, 0
	for i < len(a) && j < len(b) {
		bs, be := b[j].s+off, b[j].e+off
		if lo, hi := max(a[i].s, bs), min(a[i].e, be); hi > lo {
			total += hi - lo
		}
		if a[i].e < be {
			i++
		} else {
			j++
		}
	}
	return total
}

// bins samples spans as speech activity, one value per coarseBin ms.
func bins(sp []span, n int) []complex128 {
	out := make([]complex128, n)
	for _, x := range sp {
		for t := x.s; t < x.e; t += coarseBin {
			if k := t / coarseBin; k >= 0 && k < n {
				out[k] += complex(float64(min(coarseBin, x.e-t))/coarseBin, 0)
			}
		}
	}
	return out
}

// xcorr returns the cross-correlation of the two speech signals: index k is
// the overlap when b is shifted by k bins (k ≥ n/2 means a negative shift).
func xcorr(a, b []span) []float64 {
	end := 0
	for _, sp := range [][]span{a, b} {
		if len(sp) > 0 {
			end = max(end, sp[len(sp)-1].e)
		}
	}
	n := 1
	for n < 2*(end/coarseBin+1) {
		n <<= 1
	}
	fa, fb := bins(a, n), bins(b, n)
	fft(fa, false)
	fft(fb, false)
	for i := range fa {
		fa[i] *= cmplx.Conj(fb[i])
	}
	fft(fa, true)
	out := make([]float64, n)
	for i, v := range fa {
		out[i] = real(v)
	}
	return out
}

// fft is an in-place iterative radix-2 FFT (len(x) a power of two); inverse
// also divides by n.
func fft(x []complex128, inverse bool) {
	n := len(x)
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			x[i], x[j] = x[j], x[i]
		}
	}
	sign := -1.0
	if inverse {
		sign = 1
	}
	for size := 2; size <= n; size <<= 1 {
		w := cmplx.Exp(complex(0, sign*2*math.Pi/float64(size)))
		for start := 0; start < n; start += size {
			wk := complex(1, 0)
			for k := 0; k < size/2; k++ {
				u, v := x[start+k], x[start+k+size/2]*wk
				x[start+k], x[start+k+size/2] = u+v, u-v
				wk *= w
			}
		}
	}
	if inverse {
		for i := range x {
			x[i] /= complex(float64(n), 0)
		}
	}
}

// peaks returns the offsets (ms) of the k strongest local maxima of a
// correlation, at least 2 s apart and at least 10 % of the best one.
func peaks(corr []float64, k int) []int {
	n := len(corr)
	idx := make([]int, n)
	for i := range idx {
		idx[i] = i
	}
	slices.SortFunc(idx, func(a, b int) int { return cmp.Compare(corr[b], corr[a]) })
	top := corr[idx[0]]
	var out []int
	for _, i := range idx {
		if len(out) == k || corr[i] < top/10 {
			break
		}
		off := i
		if i >= n/2 {
			off = i - n
		}
		off *= coarseBin
		if !slices.ContainsFunc(out, func(o int) bool { return abs(o-off) < 2000 }) {
			out = append(out, off)
		}
	}
	return out
}

// refine finds the best offset within one coarse bin of off, to 10 ms.
func refine(a, b []span, off int) int {
	best, bestV := off, -1
	for d := -coarseBin; d <= coarseBin; d += 10 {
		if v := overlap(a, b, off+d); v > bestV {
			best, bestV = off+d, v
		}
	}
	return best
}

// splitFit picks one of offsets for each cue (cues in time order), maximising
// the speech overlap with ref minus splitCost per change of offset.
func splitFit(ref []span, cues []Cue, offsets []int) []int {
	n, k := len(cues), len(offsets)
	score := make([][]float64, n)
	from := make([][]int, n)
	for i, c := range cues {
		score[i], from[i] = make([]float64, k), make([]int, k)
		one := []span{{c.Start, max(c.End, c.Start)}}
		bestPrev := 0
		if i > 0 {
			for j := range k {
				if score[i-1][j] > score[i-1][bestPrev] {
					bestPrev = j
				}
			}
		}
		for j, o := range offsets {
			gain := float64(overlap(ref, one, o))
			if i == 0 {
				score[i][j], from[i][j] = gain, j
				continue
			}
			stay, jump := score[i-1][j], score[i-1][bestPrev]-splitCost
			if stay >= jump {
				score[i][j], from[i][j] = stay+gain, j
			} else {
				score[i][j], from[i][j] = jump+gain, bestPrev
			}
		}
	}
	out := make([]int, n)
	j := 0
	for x := range k {
		if score[n-1][x] > score[n-1][j] {
			j = x
		}
	}
	for i := n - 1; i >= 0; i-- {
		out[i] = offsets[j]
		j = from[i][j]
	}
	return out
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
