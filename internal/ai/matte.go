package ai

import (
	"errors"
	"image"
	"image/color"
	"math"
	"slices"
)

// Image models rarely return a transparent background, so the logo is sent
// on a flat key colour that does not appear in it, the model is asked to keep
// that background, and the colour is removed from the result (chroma key).

// keyColor is a flat background colour for the model.
type keyColor struct {
	c    color.NRGBA
	name string
}

var keyColors = []keyColor{
	{color.NRGBA{0, 255, 0, 255}, "pure green (#00FF00)"},
	{color.NRGBA{255, 0, 255, 255}, "pure magenta (#FF00FF)"},
	{color.NRGBA{0, 0, 255, 255}, "pure blue (#0000FF)"},
}

func dist(r1, g1, b1, r2, g2, b2 uint8) float64 {
	dr, dg, db := float64(r1)-float64(r2), float64(g1)-float64(g2), float64(b1)-float64(b2)
	return math.Sqrt(dr*dr + dg*dg + db*db)
}

func toNRGBA(img image.Image) *image.NRGBA {
	if n, ok := img.(*image.NRGBA); ok && n.Rect.Min == (image.Point{}) {
		return n
	}
	b := img.Bounds()
	n := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			n.Set(x, y, img.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return n
}

// pickKey returns the key colour farthest from the logo's own colours: the
// one with the fewest visible logo pixels close to it.
func pickKey(img *image.NRGBA) keyColor {
	counts := make([]int, len(keyColors))
	p := img.Pix
	for i := 0; i+3 < len(p); i += 4 {
		if p[i+3] < 128 {
			continue
		}
		for k, kc := range keyColors {
			if dist(p[i], p[i+1], p[i+2], kc.c.R, kc.c.G, kc.c.B) < 160 {
				counts[k]++
			}
		}
	}
	best := 0
	for k := range counts {
		if counts[k] < counts[best] {
			best = k
		}
	}
	return keyColors[best]
}

// onKey composites the logo over the key colour (an opaque image).
func onKey(img *image.NRGBA, kc keyColor) *image.NRGBA {
	out := image.NewNRGBA(img.Rect)
	p, o := img.Pix, out.Pix
	for i := 0; i+3 < len(p); i += 4 {
		a := float64(p[i+3]) / 255
		o[i] = uint8(math.Round(a*float64(p[i]) + (1-a)*float64(kc.c.R)))
		o[i+1] = uint8(math.Round(a*float64(p[i+1]) + (1-a)*float64(kc.c.G)))
		o[i+2] = uint8(math.Round(a*float64(p[i+2]) + (1-a)*float64(kc.c.B)))
		o[i+3] = 255
	}
	return out
}

// Matte errors: the model did not keep a usable background.
var (
	errBackground = errors.New("the image has no flat background to remove")
	errEmpty      = errors.New("the image is empty once the background is removed")
)

// Key distances (0-441): closer to the background than keyLo is fully
// transparent, farther than keyHi fully opaque, in between a soft edge.
const (
	keyLo      = 40.0
	keyHi      = 110.0
	borderTol  = 60.0
	borderNeed = 0.6 // share of the border that must be background
	// Flood fill: largest colour step between neighbours, and largest drift
	// from the seed colour (a vignette or gradient stays within it).
	fillStep  = 24.0
	fillDrift = 120.0
	// Keyness relative to the background's: from keyBG up it is background
	// (noise tolerance), up to keyFG it is fully the logo.
	keyBG = 0.85
	keyFG = 0.05
)

// matte makes the image's background transparent. An image that already
// has a transparent border is kept as it is. Otherwise the background is what
// a flood fill reaches from the border through gradual colour changes, so a
// gradient, a vignette or padding bars of another flat colour (when the model
// extends its canvas) go too. Inside the logo (holes of letters) and on its
// edges, pixels are keyed by colour against the background's median.
func matte(img *image.NRGBA) (*image.NRGBA, error) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if w < 3 || h < 3 {
		return nil, errEmpty
	}
	var border []int // pixel offsets
	for x := 0; x < w; x++ {
		border = append(border, img.PixOffset(x, 0), img.PixOffset(x, h-1))
	}
	for y := 1; y < h-1; y++ {
		border = append(border, img.PixOffset(0, y), img.PixOffset(w-1, y))
	}
	p := img.Pix
	transparent := 0
	for _, o := range border {
		if p[o+3] < 250 {
			transparent++
		}
	}
	if transparent*2 > len(border) {
		return img, nil // already transparent
	}

	mask, br, bg, bb, ok := backgroundMask(img, border)
	if !ok {
		return nil, errBackground
	}

	out := image.NewNRGBA(img.Rect)
	q := out.Pix
	// A saturated background (the key colour) is removed by "keyness": how
	// much a pixel leans towards it (key channels minus the others), so an
	// edge pixel half logo, half background gets half alpha. Any other flat
	// background falls back to the colour distance.
	bgc := [3]uint8{br, bg, bb}
	keyed := func(c [3]uint8) float64 {
		lo, hi := 255.0, 0.0
		for k := range 3 {
			if bgc[k] >= 128 {
				lo = math.Min(lo, float64(c[k]))
			} else {
				hi = math.Max(hi, float64(c[k]))
			}
		}
		return lo - hi
	}
	bgKey := keyed(bgc)
	useKey := bgKey >= 100 && (br >= 128 || bg >= 128 || bb >= 128) && (br < 128 || bg < 128 || bb < 128)
	for i := 0; i+3 < len(p); i += 4 {
		if mask[i/4] {
			continue // reached from the border: background
		}
		var a float64
		if useKey {
			r := keyed([3]uint8{p[i], p[i+1], p[i+2]}) / bgKey
			a = (keyBG - r) / (keyBG - keyFG)
		} else {
			d := dist(p[i], p[i+1], p[i+2], br, bg, bb)
			a = (d - keyLo) / (keyHi - keyLo)
		}
		switch {
		case a <= 0:
			continue // transparent
		case a >= 1:
			copy(q[i:i+3], p[i:i+3])
			q[i+3] = p[i+3]
			continue
		}
		// Soft edge: remove the background's share of the colour (unmix).
		un := func(c, b uint8) uint8 {
			v := (float64(c) - (1-a)*float64(b)) / a
			return uint8(math.Round(math.Min(255, math.Max(0, v))))
		}
		q[i], q[i+1], q[i+2] = un(p[i], br), un(p[i+1], bg), un(p[i+2], bb)
		q[i+3] = uint8(math.Round(a * float64(p[i+3])))
	}
	return out, nil
}

// backgroundMask flood-fills the background from the border. Seeds are the
// border pixels close to a background candidate (the border's median colour
// or a corner's colour); the fill moves to a neighbour when the step is small
// (fillStep) and the colour stays close to its seed's (fillDrift). It reports
// the background's median colour, and false when the background is too small
// or not reached from most of the border.
func backgroundMask(img *image.NRGBA, border []int) (mask []bool, r, g, b uint8, ok bool) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	p := img.Pix
	median := func(offs []int, c int) uint8 {
		v := make([]uint8, len(offs))
		for i, o := range offs {
			v[i] = p[o+c]
		}
		slices.Sort(v)
		return v[len(v)/2]
	}
	cands := [][3]uint8{{median(border, 0), median(border, 1), median(border, 2)}}
	for _, o := range []int{img.PixOffset(0, 0), img.PixOffset(w-1, 0), img.PixOffset(0, h-1), img.PixOffset(w-1, h-1)} {
		cands = append(cands, [3]uint8{p[o], p[o+1], p[o+2]})
	}

	mask = make([]bool, w*h)
	seed := make([]int32, w*h) // the seed pixel each background pixel was reached from
	queue := make([]int, 0, len(border))
	for _, o := range border {
		for _, c := range cands {
			if dist(p[o], p[o+1], p[o+2], c[0], c[1], c[2]) < borderTol {
				i := o / 4
				if !mask[i] {
					mask[i], seed[i] = true, int32(i)
					queue = append(queue, i)
				}
				break
			}
		}
	}
	if float64(len(queue)) < borderNeed*float64(len(border)) {
		return nil, 0, 0, 0, false
	}
	for len(queue) > 0 {
		i := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		x, y := i%w, i/w
		so := int(seed[i]) * 4
		for _, n := range [4][2]int{{x - 1, y}, {x + 1, y}, {x, y - 1}, {x, y + 1}} {
			if n[0] < 0 || n[1] < 0 || n[0] >= w || n[1] >= h {
				continue
			}
			j := n[1]*w + n[0]
			if mask[j] {
				continue
			}
			a, b := i*4, j*4
			if dist(p[a], p[a+1], p[a+2], p[b], p[b+1], p[b+2]) < fillStep &&
				dist(p[so], p[so+1], p[so+2], p[b], p[b+1], p[b+2]) < fillDrift {
				mask[j], seed[j] = true, seed[i]
				queue = append(queue, j)
			}
		}
	}
	var bgPix []int
	for i, m := range mask {
		if m && i%7 == 0 { // a sample is enough for the median
			bgPix = append(bgPix, i*4)
		}
	}
	if len(bgPix)*7 < w*h/5 { // under 20 % of the image
		return nil, 0, 0, 0, false
	}
	return mask, median(bgPix, 0), median(bgPix, 1), median(bgPix, 2), true
}

// trim crops to the visible pixels, with a small margin.
func trim(img *image.NRGBA) (*image.NRGBA, error) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	minX, minY, maxX, maxY := w, h, -1, -1
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if img.Pix[img.PixOffset(x, y)+3] > 8 {
				minX, maxX = min(minX, x), max(maxX, x)
				minY, maxY = min(minY, y), max(maxY, y)
			}
		}
	}
	if maxX < 0 {
		return nil, errEmpty
	}
	pad := max(2, (maxX-minX+1)/100)
	r := image.Rect(max(0, minX-pad), max(0, minY-pad), min(w, maxX+1+pad), min(h, maxY+1+pad))
	out := image.NewNRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	for y := 0; y < r.Dy(); y++ {
		copy(out.Pix[out.PixOffset(0, y):out.PixOffset(r.Dx(), y)], img.Pix[img.PixOffset(r.Min.X, r.Min.Y+y):img.PixOffset(r.Max.X, r.Min.Y+y)])
	}
	return out, nil
}

// aspectRatio picks the closest output shape image models support.
func aspectRatio(w, h int) string {
	r := float64(w) / float64(max(h, 1))
	switch {
	case r >= 2.0:
		return "21:9"
	case r >= 1.5:
		return "16:9"
	case r >= 1.2:
		return "4:3"
	}
	return "1:1"
}

// catmullRom is the bicubic kernel (a = -0.5): sharp, without the blur of
// bilinear scaling.
func catmullRom(x float64) float64 {
	x = math.Abs(x)
	switch {
	case x < 1:
		return 1.5*x*x*x - 2.5*x*x + 1
	case x < 2:
		return -0.5*x*x*x + 2.5*x*x - 4*x + 2
	}
	return 0
}

// taps are the source pixels and weights of each output pixel along one axis.
func taps(src, dst int) [][]struct {
	i int
	w float64
} {
	out := make([][]struct {
		i int
		w float64
	}, dst)
	scale := float64(src) / float64(dst)
	for o := range dst {
		c := (float64(o)+0.5)*scale - 0.5
		var sum float64
		for k := int(math.Floor(c)) - 1; k <= int(math.Floor(c))+2; k++ {
			w := catmullRom(c - float64(k))
			if w == 0 {
				continue
			}
			out[o] = append(out[o], struct {
				i int
				w float64
			}{min(max(k, 0), src-1), w})
			sum += w
		}
		for t := range out[o] {
			out[o][t].w /= sum
		}
	}
	return out
}

// enlarge resizes img to w×h with a bicubic filter, on premultiplied alpha so
// transparent edges don't darken.
func enlarge(img *image.NRGBA, w, h int) *image.NRGBA {
	sw, sh := img.Rect.Dx(), img.Rect.Dy()
	pre := make([]float64, sw*sh*4)
	for i := range sw * sh {
		a := float64(img.Pix[i*4+3]) / 255
		pre[i*4] = float64(img.Pix[i*4]) * a
		pre[i*4+1] = float64(img.Pix[i*4+1]) * a
		pre[i*4+2] = float64(img.Pix[i*4+2]) * a
		pre[i*4+3] = float64(img.Pix[i*4+3])
	}
	tx, ty := taps(sw, w), taps(sh, h)
	rows := make([]float64, w*sh*4) // horizontal pass
	for y := range sh {
		for x := range w {
			o := (y*w + x) * 4
			for _, t := range tx[x] {
				s := (y*sw + t.i) * 4
				for c := range 4 {
					rows[o+c] += pre[s+c] * t.w
				}
			}
		}
	}
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	clamp := func(v float64) float64 { return math.Min(255, math.Max(0, v)) }
	for y := range h {
		for x := range w {
			var v [4]float64
			for _, t := range ty[y] {
				s := (t.i*w + x) * 4
				for c := range 4 {
					v[c] += rows[s+c] * t.w
				}
			}
			a := clamp(v[3])
			o := out.PixOffset(x, y)
			out.Pix[o+3] = uint8(math.Round(a))
			if a > 0 {
				for c := range 3 {
					out.Pix[o+c] = uint8(math.Round(clamp(v[c] / a * 255)))
				}
			}
		}
	}
	return out
}
