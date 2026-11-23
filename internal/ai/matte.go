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
	borderNeed = 0.9 // share of the border that must be background
	// Keyness relative to the background's: from keyBG up it is background
	// (noise tolerance), up to keyFG it is fully the logo.
	keyBG = 0.85
	keyFG = 0.05
)

// matte makes the image's background transparent. An image that already
// has a transparent border is kept as it is. Otherwise the background is the
// median colour of the border, which must be uniform.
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

	median := func(c int) uint8 {
		v := make([]uint8, len(border))
		for i, o := range border {
			v[i] = p[o+c]
		}
		slices.Sort(v)
		return v[len(v)/2]
	}
	br, bg, bb := median(0), median(1), median(2)
	near := 0
	for _, o := range border {
		if dist(p[o], p[o+1], p[o+2], br, bg, bb) < borderTol {
			near++
		}
	}
	if float64(near) < borderNeed*float64(len(border)) {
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
