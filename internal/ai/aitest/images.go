package aitest

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"

	"github.com/metadatarr/metadatarr/internal/ai"
)

// LogoPNG draws a fake logo: two fg bars ("words") of a w×h image, on a
// transparent background, or on bg when bg is opaque.
func LogoPNG(w, h int, fg, bg color.NRGBA) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := bg
			inY := y >= h/4 && y < h*3/4
			if inY && ((x >= w/10 && x < w*45/100) || (x >= w*55/100 && x < w*9/10)) {
				c = fg
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

// DataURL returns b as a PNG data URL.
func DataURL(b []byte) string { return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b) }

// RequestImage decodes the first image of a chat request (nil if none).
func RequestImage(req ai.ChatRequest) image.Image {
	for _, m := range req.Messages {
		if len(m.Images) == 0 {
			continue
		}
		_, data, _ := strings.Cut(m.Images[0], ",")
		b, err := base64.StdEncoding.DecodeString(data)
		if err != nil {
			return nil
		}
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			return nil
		}
		return img
	}
	return nil
}

// Upscaler is a Reply that "redraws" the request's image factor times larger
// (nearest neighbour), keeping its background, like a well-behaved model.
func Upscaler(factor int, cost float64) func(ai.ChatRequest) Answer {
	return func(req ai.ChatRequest) Answer {
		src := RequestImage(req)
		if src == nil {
			return Answer{Text: "no image"}
		}
		b := src.Bounds()
		out := image.NewNRGBA(image.Rect(0, 0, b.Dx()*factor, b.Dy()*factor))
		for y := 0; y < out.Rect.Dy(); y++ {
			for x := 0; x < out.Rect.Dx(); x++ {
				out.Set(x, y, src.At(b.Min.X+x/factor, b.Min.Y+y/factor))
			}
		}
		var buf bytes.Buffer
		_ = png.Encode(&buf, out)
		return Answer{Images: []string{DataURL(buf.Bytes())}, Cost: cost}
	}
}
