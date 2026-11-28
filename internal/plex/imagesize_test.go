package plex_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"testing"

	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/plex/plextest"
	"github.com/metadatarr/metadatarr/internal/secret"
)

func webp(chunk string, payload []byte) []byte {
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(4+8+len(payload)))
	b.WriteString("WEBP" + chunk)
	_ = binary.Write(&b, binary.LittleEndian, uint32(len(payload)))
	b.Write(payload)
	return b.Bytes()
}

func TestDecodeSize(t *testing.T) {
	var jpg, gf bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 64, 96)), nil); err != nil {
		t.Fatal(err)
	}
	if err := gif.Encode(&gf, image.NewPaletted(image.Rect(0, 0, 30, 20), color.Palette{color.Black, color.White}), nil); err != nil {
		t.Fatal(err)
	}
	vp8 := []byte{0, 0, 0, 0x9d, 0x01, 0x2a, 0, 0, 0, 0, 0, 0}
	binary.LittleEndian.PutUint16(vp8[6:], 1920)
	binary.LittleEndian.PutUint16(vp8[8:], 1080)
	vp8l := make([]byte, 10)
	vp8l[0] = 0x2f
	binary.LittleEndian.PutUint32(vp8l[1:], uint32(800-1)|uint32(310-1)<<14)
	vp8x := make([]byte, 10)
	vp8x[4], vp8x[5], vp8x[6] = 0xcf, 0x07, 0 // 1999 = 2000-1
	vp8x[7], vp8x[8], vp8x[9] = 0xb7, 0x0b, 0 // 2999 = 3000-1

	tests := []struct {
		name string
		data []byte
		want plex.Size
		err  error
	}{
		{"png", plextest.PNGHeader(1000, 1500), plex.Size{Width: 1000, Height: 1500}, nil},
		{"jpeg", jpg.Bytes(), plex.Size{Width: 64, Height: 96}, nil},
		{"gif", gf.Bytes(), plex.Size{Width: 30, Height: 20}, nil},
		{"webp lossy", webp("VP8 ", vp8), plex.Size{Width: 1920, Height: 1080}, nil},
		{"webp lossless", webp("VP8L", vp8l), plex.Size{Width: 800, Height: 310}, nil},
		{"webp extended", webp("VP8X", vp8x), plex.Size{Width: 2000, Height: 3000}, nil},
		{"svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"/>`), plex.Size{}, plex.ErrUnknownImageFormat},
		{"empty", nil, plex.Size{}, plex.ErrUnknownImageFormat},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := plex.DecodeSize(bytes.NewReader(tt.data))
			if tt.err != nil {
				if !errors.Is(err, tt.err) {
					t.Fatalf("err = %v, want %v", err, tt.err)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("DecodeSize = %+v, %v; want %+v", got, err, tt.want)
			}
		})
	}
}

func TestImageSize(t *testing.T) {
	ctx := context.Background()
	srv := plextest.NewPMS(t, "m1", "tok")
	srv.SetImage("/library/metadata/1/thumb/1", 680, 1000)
	pms := plex.NewPMS(srv.URL, secret.String("tok"), "c1")

	got, err := pms.ImageSize(ctx, "/library/metadata/1/thumb/1")
	if err != nil || got != (plex.Size{Width: 680, Height: 1000}) {
		t.Fatalf("ImageSize = %+v, %v", got, err)
	}
	if _, err := pms.ImageSize(ctx, "/library/metadata/1/thumb/2"); err == nil {
		t.Error("missing image: want an error")
	}
	for _, p := range []string{"https://image.tmdb.org/t/p/original/x.jpg", "//evil.example/x.png", "x.png"} {
		if _, err := pms.ImageSize(ctx, p); err == nil {
			t.Errorf("ImageSize(%q): want an error (the token must not leave the server)", p)
		}
	}
	if n := srv.ImageRequests; n != 2 {
		t.Errorf("image requests = %d, want 2", n)
	}
	{
		bad := plex.NewPMS(srv.URL, secret.String("wrong"), "c1")
		if _, err := bad.ImageSize(ctx, "/library/metadata/1/thumb/1"); !errors.Is(err, plex.ErrUnauthorized) {
			t.Errorf("bad token: err = %v", err)
		}
	}
}

func TestArtworkPaths(t *testing.T) {
	got := plex.ArtworkPaths("/thumb", "", map[string]string{"background": "/bg", "clearLogo": "/logo"})
	want := map[string]string{"poster": "/thumb", "background": "/bg", "logo": "/logo"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}
