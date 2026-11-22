package plex

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/gif"  // registers GIF for image.DecodeConfig
	_ "image/jpeg" // registers JPEG for image.DecodeConfig
	_ "image/png"  // registers PNG for image.DecodeConfig
	"io"
	"net/http"
	"strings"
)

// Size is an image's dimensions in pixels.
type Size struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Artwork kinds, as used by the image proxy and the resolution checks.
const (
	ArtPoster     = "poster"
	ArtBackground = "background"
	ArtLogo       = "logo"
)

// ArtworkPaths returns the Plex path of an item's poster, background and logo
// (absent when the item has none), from its stored thumb, art and
// per-type image URLs (Image entries: coverPoster, background, clearLogo).
func ArtworkPaths(thumb, art string, urls map[string]string) map[string]string {
	out := map[string]string{}
	set := func(kind string, candidates ...string) {
		for _, c := range candidates {
			if c != "" {
				out[kind] = c
				return
			}
		}
	}
	set(ArtPoster, urls["coverPoster"], thumb)
	set(ArtBackground, urls["background"], art)
	set(ArtLogo, urls["clearLogo"])
	return out
}

// ErrUnknownImageFormat is returned when an image's size cannot be read.
var ErrUnknownImageFormat = errors.New("unknown image format")

// maxImageHeader bounds how much of an image is read to find its size
// (JPEG metadata can come before the frame header).
const maxImageHeader = 8 << 20

// ImageSize returns the dimensions of an image served by the server at path
// (e.g. "/library/metadata/1/thumb/1700000000"). Only the start of the file
// is read. Absolute URLs are refused so the token never leaves the server.
func (p *PMS) ImageSize(ctx context.Context, path string) (Size, error) {
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return Size{}, fmt.Errorf("plex image %q: not a server path", path)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(p.BaseURL, "/")+path, nil)
	if err != nil {
		return Size{}, err
	}
	setPlexHeaders(req, p.ClientID, p.Token)
	req.Header.Set("Accept", "image/*")
	resp, err := p.HTTP.Do(req)
	if err != nil {
		return Size{}, fmt.Errorf("plex image: %w", err)
	}
	defer func() { _ = resp.Body.Close() }() // closing early stops the download
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return Size{}, ErrUnauthorized
	case resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent:
		return Size{}, fmt.Errorf("plex image: HTTP %d", resp.StatusCode)
	}
	return DecodeSize(io.LimitReader(resp.Body, maxImageHeader))
}

// DecodeSize reads the dimensions of a JPEG, PNG, GIF or WebP image from its
// header, without decoding the pixels.
func DecodeSize(r io.Reader) (Size, error) {
	br := bufio.NewReaderSize(r, 64)
	head, _ := br.Peek(30)
	if len(head) >= 12 && bytes.Equal(head[0:4], []byte("RIFF")) && bytes.Equal(head[8:12], []byte("WEBP")) {
		return webpSize(head)
	}
	cfg, _, err := image.DecodeConfig(br)
	if errors.Is(err, image.ErrFormat) {
		return Size{}, ErrUnknownImageFormat
	}
	if err != nil {
		return Size{}, fmt.Errorf("read image header: %w", err)
	}
	return Size{Width: cfg.Width, Height: cfg.Height}, nil
}

// webpSize parses the first chunk of a WebP file (lossy VP8, lossless VP8L or
// extended VP8X). head holds at least the first 30 bytes when available.
func webpSize(head []byte) (Size, error) {
	if len(head) < 30 {
		return Size{}, fmt.Errorf("read image header: %w", io.ErrUnexpectedEOF)
	}
	chunk, data := string(head[12:16]), head[20:]
	switch chunk {
	case "VP8 ": // frame tag (3), start code 9d 01 2a, then 14-bit width and height
		if data[3] != 0x9d || data[4] != 0x01 || data[5] != 0x2a {
			return Size{}, ErrUnknownImageFormat
		}
		return Size{Width: int(binary.LittleEndian.Uint16(data[6:8]) & 0x3fff),
			Height: int(binary.LittleEndian.Uint16(data[8:10]) & 0x3fff)}, nil
	case "VP8L": // signature 0x2f, then 14-bit width-1 and height-1
		if data[0] != 0x2f {
			return Size{}, ErrUnknownImageFormat
		}
		bits := binary.LittleEndian.Uint32(data[1:5])
		return Size{Width: int(bits&0x3fff) + 1, Height: int((bits>>14)&0x3fff) + 1}, nil
	case "VP8X": // flags (4), then 24-bit canvas width-1 and height-1
		w := int(data[4]) | int(data[5])<<8 | int(data[6])<<16
		h := int(data[7]) | int(data[8])<<8 | int(data[9])<<16
		return Size{Width: w + 1, Height: h + 1}, nil
	}
	return Size{}, ErrUnknownImageFormat
}

// MeasuredImage is the size of the image at Path, as stored by the scanner
// per artwork kind.
type MeasuredImage struct {
	Path string `json:"path"`
	Size
}
