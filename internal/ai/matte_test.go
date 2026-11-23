package ai

import (
	"image"
	"image/color"
	"testing"
)

func TestMatte(t *testing.T) {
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
	busy := image.NewNRGBA(image.Rect(0, 0, 9, 9))
	for i := range busy.Pix {
		busy.Pix[i] = uint8(i * 37)
	}
	for i := 3; i < len(busy.Pix); i += 4 {
		busy.Pix[i] = 255
	}
	if _, err := matte(busy); err == nil {
		t.Error("busy border: want an error")
	}
}

func TestAspectRatio(t *testing.T) {
	for _, tt := range []struct {
		w, h int
		want string
	}{{400, 100, "21:9"}, {320, 180, "16:9"}, {400, 300, "4:3"}, {100, 100, "1:1"}, {100, 300, "1:1"}} {
		if got := aspectRatio(tt.w, tt.h); got != tt.want {
			t.Errorf("aspectRatio(%d, %d) = %s, want %s", tt.w, tt.h, got, tt.want)
		}
	}
}
