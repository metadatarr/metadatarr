package ai

import (
	"image"
	"image/color"
	"math/rand"
	"testing"
)

func TestMatte(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		bg        color.NRGBA
		px        color.NRGBA // the centre pixel
		wantAlpha [2]uint8    // inclusive range
		wantRGB   color.NRGBA // when opaque enough to matter (alpha > 0)
	}{
		{"background", color.NRGBA{3, 250, 6, 255}, color.NRGBA{8, 244, 0, 255}, [2]uint8{0, 0}, color.NRGBA{}},
		{"white logo", color.NRGBA{3, 250, 6, 255}, color.NRGBA{245, 245, 245, 255}, [2]uint8{255, 255}, color.NRGBA{245, 245, 245, 255}},
		{"half white, half green edge: no green fringe", color.NRGBA{3, 250, 6, 255}, color.NRGBA{124, 248, 126, 255}, [2]uint8{100, 150}, color.NRGBA{245, 245, 245, 0}},
		{"red on green", color.NRGBA{3, 250, 6, 255}, color.NRGBA{200, 30, 30, 255}, [2]uint8{255, 255}, color.NRGBA{200, 30, 30, 255}},
		{"green on magenta", color.NRGBA{255, 0, 255, 255}, color.NRGBA{0, 200, 0, 255}, [2]uint8{255, 255}, color.NRGBA{0, 200, 0, 255}},
		{"white background: colour distance", color.NRGBA{250, 250, 250, 255}, color.NRGBA{20, 20, 20, 255}, [2]uint8{255, 255}, color.NRGBA{20, 20, 20, 255}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			img := image.NewNRGBA(image.Rect(0, 0, 9, 9))
			for y := range 9 {
				for x := range 9 {
					img.SetNRGBA(x, y, tt.bg)
				}
			}
			img.SetNRGBA(4, 4, tt.px)
			out, err := matte(img)
			if err != nil {
				t.Fatal(err)
			}
			if c := out.NRGBAAt(0, 0); c.A != 0 {
				t.Errorf("background alpha = %d", c.A)
			}
			c := out.NRGBAAt(4, 4)
			if c.A < tt.wantAlpha[0] || c.A > tt.wantAlpha[1] {
				t.Errorf("alpha = %d, want %v", c.A, tt.wantAlpha)
			}
			if c.A > 0 {
				for k, v := range [3][2]uint8{{c.R, tt.wantRGB.R}, {c.G, tt.wantRGB.G}, {c.B, tt.wantRGB.B}} {
					if d := int(v[0]) - int(v[1]); d < -12 || d > 12 {
						t.Errorf("channel %d = %d, want ~%d (%v)", k, v[0], v[1], c)
					}
				}
			}
		})
	}
	// A busy border is refused.
	busy := image.NewNRGBA(image.Rect(0, 0, 60, 40))
	rng := rand.New(rand.NewSource(1))
	for i := range busy.Pix {
		busy.Pix[i] = uint8(rng.Intn(256))
	}
	for i := 3; i < len(busy.Pix); i += 4 {
		busy.Pix[i] = 255
	}
	if _, err := matte(busy); err == nil {
		t.Error("busy border: want an error")
	}
}

func TestAspectRatio(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		w, h int
		want string
	}{{400, 100, "21:9"}, {320, 180, "16:9"}, {400, 300, "4:3"}, {100, 100, "1:1"}, {100, 300, "1:1"}} {
		if got := aspectRatio(tt.w, tt.h); got != tt.want {
			t.Errorf("aspectRatio(%d, %d) = %s, want %s", tt.w, tt.h, got, tt.want)
		}
	}
}

func TestEnlarge(t *testing.T) {
	t.Parallel()
	// A white square with a transparent border: enlarging keeps the colour
	// (no dark fringe from the transparent pixels) and the size asked.
	img := image.NewNRGBA(image.Rect(0, 0, 10, 10))
	for y := 3; y < 7; y++ {
		for x := 3; x < 7; x++ {
			img.SetNRGBA(x, y, color.NRGBA{255, 255, 255, 255})
		}
	}
	out := enlarge(img, 25, 25)
	if out.Rect.Dx() != 25 || out.Rect.Dy() != 25 {
		t.Fatalf("size = %v", out.Rect)
	}
	for y := range 25 {
		for x := range 25 {
			c := out.NRGBAAt(x, y)
			if c.A > 0 && (c.R < 250 || c.G < 250 || c.B < 250) {
				t.Fatalf("pixel %d,%d = %v: darkened edge", x, y, c)
			}
		}
	}
	if c := out.NRGBAAt(12, 12); c.A != 255 {
		t.Errorf("centre = %v, want opaque", c)
	}
	if c := out.NRGBAAt(0, 0); c.A != 0 {
		t.Errorf("corner = %v, want transparent", c)
	}
}

// TestMatteBackgrounds: backgrounds a model returns instead of a flat key
// colour. A white "logo" with a hole (green, not connected to the border).
func TestMatteBackgrounds(t *testing.T) {
	t.Parallel()
	const w, h = 200, 80
	green := func(v float64) color.NRGBA { return color.NRGBA{0, uint8(v), 0, 255} }
	tests := []struct {
		name string
		bg   func(x, y int) color.NRGBA
	}{
		{"flat green", func(int, int) color.NRGBA { return green(250) }},
		{"black padding bars", func(x, _ int) color.NRGBA {
			if x < 25 || x >= w-25 {
				return color.NRGBA{10, 10, 10, 255}
			}
			return green(250)
		}},
		{"vignette", func(x, y int) color.NRGBA {
			dx, dy := float64(x-w/2)/float64(w/2), float64(y-h/2)/float64(h/2)
			return green(250 - 90*(dx*dx+dy*dy)/2)
		}},
		{"gradient", func(x, _ int) color.NRGBA { return green(160 + 90*float64(x)/w) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			img := image.NewNRGBA(image.Rect(0, 0, w, h))
			for y := range h {
				for x := range w {
					c := tt.bg(x, y)
					if x >= 60 && x < 140 && y >= 25 && y < 55 {
						c = color.NRGBA{255, 255, 255, 255}
						if x >= 90 && x < 110 && y >= 35 && y < 45 {
							c = green(245) // the hole of a letter
						}
					}
					img.SetNRGBA(x, y, c)
				}
			}
			out, err := matte(img)
			if err != nil {
				t.Fatal(err)
			}
			for _, pt := range [][2]int{{0, 0}, {5, 40}, {w - 3, 40}, {100, 5}, {100, 40}} {
				if a := out.NRGBAAt(pt[0], pt[1]).A; a != 0 {
					t.Errorf("background %v alpha = %d, want 0", pt, a)
				}
			}
			if c := out.NRGBAAt(70, 30); c != (color.NRGBA{255, 255, 255, 255}) {
				t.Errorf("logo = %v, want opaque white", c)
			}
		})
	}
}
