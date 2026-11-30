package ai_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/ai/aitest"
)

// TestLogoWithoutImage: answers without an image, and images in other places.
func TestLogoWithoutImage(t *testing.T) {
	t.Parallel()
	src := aitest.LogoPNG(200, 80, white, transparent)
	tests := []struct {
		name      string
		replies   []aitest.Answer // one per request; the last repeats
		wantCalls int
		wantErr   string // "" = a logo
	}{
		{"a stray backtick, then an image", []aitest.Answer{{Text: "`"}, {}}, 2, ""},
		{"no image twice", []aitest.Answer{{Text: "`"}}, 2, "returned no image (asked 2 times) (finish reason: stop). Try again"},
		{"safety stop: not retried", []aitest.Answer{{NativeFinishReason: "IMAGE_SAFETY"}}, 1,
			"refused to draw this logo (finish reason: IMAGE_SAFETY). Try again, or pick another image model"},
		{"image in the content parts", []aitest.Answer{{ImagesInContent: true}}, 1, ""},
		{"image written into the text", []aitest.Answer{{Text: "Here: ![logo](IMAGE)"}}, 1, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newService(t)
			e.cfg.Models[ai.CaseLogo] = "google/gemini-2.5-flash-image"
			up := aitest.Upscaler(5, 0.01)
			calls := 0
			e.f.Reply = func(req ai.ChatRequest) aitest.Answer {
				a := tt.replies[min(calls, len(tt.replies)-1)]
				calls++
				img := up(req).Images[0]
				switch {
				case strings.Contains(a.Text, "IMAGE"):
					a.Text = strings.Replace(a.Text, "IMAGE", img, 1)
				case a.Text == "" && a.NativeFinishReason == "":
					a.Images = []string{img}
				}
				a.Cost = 0.01
				return a
			}
			l, err := e.svc.GenerateLogo(context.Background(), source(src))
			if calls != tt.wantCalls {
				t.Errorf("requests = %d, want %d", calls, tt.wantCalls)
			}
			if tt.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
				if l.Width < 800 || l.Cost != 0.01*float64(tt.wantCalls) {
					t.Errorf("logo = %+v (cost of every request summed)", l)
				}
				return
			}
			var rej *ai.RejectedError
			if !errors.As(err, &rej) || !strings.Contains(rej.Msg, tt.wantErr) {
				t.Errorf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
}
