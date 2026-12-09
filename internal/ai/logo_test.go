package ai_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"strings"
	"testing"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/ai/aitest"
)

var (
	white       = color.NRGBA{255, 255, 255, 255}
	green       = color.NRGBA{0, 200, 0, 255}
	transparent = color.NRGBA{}
)

func decodePNG(t *testing.T, b []byte) image.Image {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func pngOf(img image.Image) []byte {
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

func source(img []byte) ai.LogoSource {
	return ai.LogoSource{RatingKey: "101", Type: "movie", Title: "Matrix", Year: 1999, Source: "plex", Image: img, MinWidth: 800}
}

func TestUpscale(t *testing.T) {
	t.Parallel()
	e := newService(t)
	e.cfg.Models[ai.CaseLogo] = "google/gemini-2.5-flash-image"
	e.f.Reply = aitest.Upscaler(5, 0.039)
	ctx := context.Background()

	l, err := e.svc.GenerateLogo(ctx, source(aitest.LogoPNG(200, 80, white, transparent)))
	if err != nil {
		t.Fatal(err)
	}
	// Bars from 10% to 90% of 1000 px, plus a small margin.
	if l.Width < 800 || l.Width > 830 || l.SourceWidth != 200 || l.Model != "google/gemini-2.5-flash-image" || l.Cost != 0.039 || l.ID == "" {
		t.Errorf("logo = %+v", l)
	}

	req := e.f.Chats()[0]
	if len(req.Modalities) != 2 || req.ImageConfig["aspect_ratio"] != "21:9" || !strings.Contains(req.Messages[0].Content, "pure green") {
		t.Errorf("request = %+v", req)
	}
	// The source was sent on the key colour (no transparency left).
	sent := aitest.RequestImage(req)
	if r, g, b, a := sent.At(0, 0).RGBA(); r != 0 || g != 0xffff || b != 0 || a != 0xffff {
		t.Errorf("sent background = %v", sent.At(0, 0))
	}

	data, err := e.svc.LogoPNG(ctx, "101", l.ID)
	if err != nil {
		t.Fatal(err)
	}
	img := decodePNG(t, data)
	if b := img.Bounds(); b.Dx() != l.Width || b.Dy() != l.Height {
		t.Errorf("stored %v, want %d×%d", b, l.Width, l.Height)
	}
	if _, _, _, a := img.At(0, 0).RGBA(); a != 0 {
		t.Errorf("corner alpha = %d, want transparent", a)
	}
	if r, g, b, a := img.At(l.Width/4, l.Height/2).RGBA(); r != 0xffff || g != 0xffff || b != 0xffff || a != 0xffff {
		t.Errorf("logo pixel = %v, want opaque white", img.At(l.Width/4, l.Height/2))
	}

	logos, err := e.svc.Logos(ctx, "101")
	if err != nil || len(logos) != 1 || logos[0].ID != l.ID {
		t.Fatalf("logos = %+v %v", logos, err)
	}
	if err := e.svc.DeleteLogo(ctx, "101", l.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.LogoPNG(ctx, "101", l.ID); !errors.Is(err, ai.ErrLogoNotFound) {
		t.Errorf("after delete = %v", err)
	}
	if err := e.svc.DeleteLogo(ctx, "101", l.ID); !errors.Is(err, ai.ErrLogoNotFound) {
		t.Errorf("delete twice = %v", err)
	}
}

func TestUpscaleKeyColour(t *testing.T) {
	t.Parallel()
	e := newService(t)
	e.cfg.Models[ai.CaseLogo] = "google/gemini-2.5-flash-image"
	e.f.Reply = aitest.Upscaler(5, 0)
	// A green logo: green can't be the background.
	l, err := e.svc.GenerateLogo(context.Background(), source(aitest.LogoPNG(200, 80, green, transparent)))
	if err != nil {
		t.Fatal(err)
	}
	if p := e.f.Chats()[0].Messages[0].Content; strings.Contains(p, "pure green") {
		t.Errorf("prompt = %q", p)
	}
	img := decodePNG(t, mustPNG(t, e, l.ID))
	if r, g, b, a := img.At(l.Width/4, l.Height/2).RGBA(); r>>8 != 0 || g>>8 != 200 || b>>8 != 0 || a != 0xffff {
		t.Errorf("logo pixel = %v, want opaque green", img.At(l.Width/4, l.Height/2))
	}
}

func mustPNG(t *testing.T, e *env, id string) []byte {
	t.Helper()
	b, err := e.svc.LogoPNG(context.Background(), "101", id)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func noise(w, h int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	rng := rand.New(rand.NewSource(1))
	for i := range img.Pix {
		img.Pix[i] = uint8(rng.Intn(256))
	}
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	return pngOf(img)
}

func TestUpscaleRejects(t *testing.T) {
	t.Parallel()
	src := aitest.LogoPNG(200, 80, white, transparent)
	tests := []struct {
		name  string
		reply func(ai.ChatRequest) aitest.Answer
		src   []byte
		want  string
	}{
		{"no image", func(ai.ChatRequest) aitest.Answer { return aitest.Answer{Text: "I can't draw."} }, src, "returned no image (asked 2 times) (finish reason: stop): I can't draw. Try again"},
		{"no flat background", func(ai.ChatRequest) aitest.Answer {
			return aitest.Answer{Images: []string{aitest.DataURL(noise(1000, 400))}}
		}, src, "flat background"},
		{"proportions changed", func(ai.ChatRequest) aitest.Answer {
			return aitest.Answer{Images: []string{aitest.DataURL(aitest.LogoPNG(1000, 1000, white, color.NRGBA{0, 255, 0, 255}))}}
		}, aitest.LogoPNG(200, 80, white, transparent), "changed proportions"},
		{"too small even enlarged 3×", func(ai.ChatRequest) aitest.Answer {
			return aitest.Answer{Images: []string{aitest.DataURL(aitest.LogoPNG(300, 120, white, color.NRGBA{0, 255, 0, 255}))}}
		}, src, "too small to enlarge"},
		{"bad data URL", func(ai.ChatRequest) aitest.Answer {
			return aitest.Answer{Images: []string{"data:image/png;base64,!!!"}}
		}, src, "could not be read"},
		{"unreadable source", aitest.Upscaler(5, 0), []byte("not an image"), "reference image could not be read"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newService(t)
			e.cfg.Models[ai.CaseLogo] = "google/gemini-2.5-flash-image"
			e.f.Reply = tt.reply
			_, err := e.svc.GenerateLogo(context.Background(), source(tt.src))
			var rej *ai.RejectedError
			if !errors.As(err, &rej) || !strings.Contains(rej.Msg, tt.want) {
				t.Fatalf("err = %v, want a rejection with %q", err, tt.want)
			}
			// When the model returned a usable image, the rejection shows it.
			wantPreview := tt.name == "no flat background" || tt.name == "proportions changed" || tt.name == "too small even enlarged 3×"
			if wantPreview {
				if p, err := png.Decode(bytes.NewReader(rej.Preview)); err != nil || p.Bounds().Dx() > 480 {
					t.Errorf("preview = %v (%d bytes)", err, len(rej.Preview))
				}
			} else if len(rej.Preview) != 0 {
				t.Errorf("unexpected preview (%d bytes)", len(rej.Preview))
			}
			if logos, _ := e.svc.Logos(context.Background(), "101"); len(logos) != 0 {
				t.Errorf("stored %d logos", len(logos))
			}
		})
	}
}

func TestUpscaleTransparentResultAndLimit(t *testing.T) {
	t.Parallel()
	e := newService(t)
	e.cfg.Models[ai.CaseLogo] = "google/gemini-2.5-flash-image"
	// A model that returns a transparent PNG directly: kept as it is (trimmed).
	e.f.Reply = func(ai.ChatRequest) aitest.Answer {
		return aitest.Answer{Images: []string{aitest.DataURL(aitest.LogoPNG(500, 200, white, transparent))}}
	}
	ctx := context.Background()
	small := source(aitest.LogoPNG(200, 80, white, transparent))
	small.MinWidth = 0 // any size larger than the source
	var ids []string
	for range 8 {
		l, err := e.svc.GenerateLogo(ctx, small)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, l.ID)
	}
	logos, _ := e.svc.Logos(ctx, "101")
	if len(logos) != 6 || logos[0].ID != ids[7] {
		t.Errorf("kept %d logos (newest %s), want the 6 newest", len(logos), logos[0].ID)
	}
}

func TestUpscaleSetup(t *testing.T) {
	t.Parallel()
	e := newService(t)
	ctx := context.Background()
	for _, m := range []string{"", ai.ModelOff} {
		e.cfg.Models[ai.CaseLogo] = m
		var se *ai.SetupError
		if _, err := e.svc.GenerateLogo(ctx, source(aitest.LogoPNG(200, 80, white, transparent))); !errors.As(err, &se) {
			t.Errorf("model %q: err = %v, want a setup error", m, err)
		}
	}
	e.cfg.Models[ai.CaseLogo] = "google/gemini-2.5-flash-image"
	e.cfg.APIKey = ""
	if _, err := e.svc.GenerateLogo(ctx, source(nil)); !errors.Is(err, ai.ErrNoKey) {
		t.Errorf("no key = %v", err)
	}
	if n := len(e.f.Chats()); n != 0 {
		t.Errorf("requests = %d, want 0", n)
	}
}

func TestMessageJSON(t *testing.T) {
	t.Parallel()
	f := aitest.New(t, key)
	f.Reply = func(req ai.ChatRequest) aitest.Answer {
		return aitest.Answer{Text: req.Messages[0].Content + "|" + strings.Join(req.Messages[0].Images, ",")}
	}
	res, err := f.Client("", key).Chat(context.Background(), ai.ChatRequest{Model: "google/gemini-3.1-flash-lite",
		Messages: []ai.Message{{Role: "user", Content: "hi", Images: []string{"data:image/png;base64,AA=="}}}})
	if err != nil || res.Text != "hi|data:image/png;base64,AA==" {
		t.Errorf("round trip = %q %v", res.Text, err)
	}
}

func TestLogoModes(t *testing.T) {
	t.Parallel()
	red := color.NRGBA{200, 30, 30, 255}
	tests := []struct {
		name       string
		src        ai.LogoSource
		reply      func(ai.ChatRequest) aitest.Answer
		wantPrompt []string
		wantAspect string
		wantErr    string
		sentOnKey  bool // the reference went on the key colour (logos) or as is (posters)
	}{
		{name: "translate an English logo into French",
			src: ai.LogoSource{Mode: ai.ModeTranslate, Source: "tmdb", SourceLang: "en", Text: "Les Évadés", Lang: "fr",
				Image: aitest.LogoPNG(300, 100, white, transparent), MinWidth: 800},
			// New text: other proportions are fine.
			reply: func(ai.ChatRequest) aitest.Answer {
				return aitest.Answer{Images: []string{aitest.DataURL(aitest.LogoPNG(1300, 300, white, color.NRGBA{0, 255, 0, 255}))}}
			},
			wantPrompt: []string{`"Les Évadés"`, `language "fr"`, `its "en" release`, "style reference", "letter for letter"},
			wantAspect: "21:9", sentOnKey: true},
		{name: "from the poster",
			src: ai.LogoSource{Mode: ai.ModePoster, Source: "plex", Text: "Matrix", Lang: "fr",
				Image: aitest.LogoPNG(200, 300, red, color.NRGBA{20, 20, 30, 255}), MinWidth: 800},
			reply: func(ai.ChatRequest) aitest.Answer {
				return aitest.Answer{Images: []string{aitest.DataURL(aitest.LogoPNG(1200, 500, red, color.NRGBA{0, 255, 0, 255}))}}
			},
			wantPrompt: []string{"poster of the film", `"Matrix"`, "style from the poster", "no picture"},
			wantAspect: "16:9"},
		{name: "poster logo taller than wide",
			src: ai.LogoSource{Mode: ai.ModePoster, Source: "plex", Text: "Matrix", Lang: "fr",
				Image: aitest.LogoPNG(200, 300, red, color.NRGBA{20, 20, 30, 255})},
			reply: func(ai.ChatRequest) aitest.Answer {
				return aitest.Answer{Images: []string{aitest.DataURL(aitest.LogoPNG(600, 1400, red, color.NRGBA{0, 255, 0, 255}))}}
			},
			wantErr: "taller than wide"},
		{name: "translate without text", src: ai.LogoSource{Mode: ai.ModeTranslate, Image: aitest.LogoPNG(300, 100, white, transparent)},
			wantErr: "logo text must be"},
		{name: "unknown mode", src: ai.LogoSource{Mode: "invent", Text: "x", Image: aitest.LogoPNG(300, 100, white, transparent)},
			wantErr: "unknown logo mode"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newService(t)
			e.cfg.Models[ai.CaseLogo] = "google/gemini-2.5-flash-image"
			e.f.Reply = tt.reply
			src := tt.src
			src.RatingKey, src.Type, src.Title, src.Year = "101", "movie", "The Matrix", 1999
			l, err := e.svc.GenerateLogo(context.Background(), src)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if l.Mode != src.Mode || l.Text != src.Text || l.Width < 800 {
				t.Errorf("logo = %+v", l)
			}
			req := e.f.Chats()[0]
			for _, w := range tt.wantPrompt {
				if !strings.Contains(req.Messages[0].Content, w) {
					t.Errorf("prompt lacks %q: %s", w, req.Messages[0].Content)
				}
			}
			if req.ImageConfig["aspect_ratio"] != tt.wantAspect {
				t.Errorf("aspect = %q, want %s", req.ImageConfig["aspect_ratio"], tt.wantAspect)
			}
			_, _, _, a := aitest.RequestImage(req).At(0, 0).RGBA()
			r, g, _, _ := aitest.RequestImage(req).At(0, 0).RGBA()
			onKey := a == 0xffff && r == 0 && g == 0xffff
			if onKey != tt.sentOnKey {
				t.Errorf("reference on the key colour = %v, want %v", onKey, tt.sentOnKey)
			}
			logos, _ := e.svc.Logos(context.Background(), "101")
			if len(logos) != 1 || logos[0].Mode != src.Mode || logos[0].Text != src.Text {
				t.Errorf("stored = %+v", logos)
			}
		})
	}
}

func TestEnlargeSmallLogo(t *testing.T) {
	t.Parallel()
	e := newService(t)
	e.cfg.Models[ai.CaseLogo] = "google/gemini-2.5-flash-image"
	// The model draws the logo 2× (326 px once cropped): under the 800 px minimum.
	e.f.Reply = aitest.Upscaler(2, 0)
	l, err := e.svc.GenerateLogo(context.Background(), source(aitest.LogoPNG(200, 80, white, transparent)))
	if err != nil {
		t.Fatal(err)
	}
	if l.Width < 800 || l.Width > 805 || l.Enlarged < 2.4 || l.Enlarged > 2.5 {
		t.Errorf("logo = %+v, want ~800 px wide, enlarged ~2.45×", l)
	}
	img := decodePNG(t, mustPNG(t, e, l.ID))
	if b := img.Bounds(); b.Dx() != l.Width || b.Dy() != l.Height {
		t.Errorf("stored %v, want %d×%d", b, l.Width, l.Height)
	}
	if _, _, _, a := img.At(0, 0).RGBA(); a != 0 {
		t.Errorf("corner alpha = %d, want transparent", a)
	}
	if r, g, b, a := img.At(l.Width/4, l.Height/2).RGBA(); r>>8 != 255 || g>>8 != 255 || b>>8 != 255 || a>>8 != 255 {
		t.Errorf("logo pixel = %v, want opaque white", img.At(l.Width/4, l.Height/2))
	}
	if logos, _ := e.svc.Logos(context.Background(), "101"); len(logos) != 1 || logos[0].Enlarged != l.Enlarged {
		t.Errorf("stored = %+v", logos)
	}
}
