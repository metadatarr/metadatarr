package ai

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"  // registers GIF for image.Decode
	_ "image/jpeg" // registers JPEG for image.Decode
	"image/png"
	"math"
	"strings"
	"time"
)

// Logo modes: every mode gives the model a reference image.
const (
	// ModeUpscale redraws a low-resolution logo identically, larger.
	ModeUpscale = "upscale"
	// ModeTranslate redraws a logo in the same style with other text (the
	// title in the library's language).
	ModeTranslate = "translate"
	// ModePoster designs a title logo in the style of the poster, for items
	// that have no logo at all.
	ModePoster = "poster"
)

// IsLogoMode reports whether m is a logo mode.
func IsLogoMode(m string) bool { return m == ModeUpscale || m == ModeTranslate || m == ModePoster }

// MaxLogoText bounds the text of a translated or poster logo.
const MaxLogoText = 80

// LogoSource is the reference image (a logo, or the poster in ModePoster) with
// what the model is told about the item. It never holds tokens, Plex URLs or
// file paths.
type LogoSource struct {
	RatingKey string
	Mode      string // ModeUpscale (default), ModeTranslate or ModePoster
	Type      string // movie | show | collection
	Title     string
	Year      int
	Source    string // where the reference comes from: plex | tmdb | fanart
	Image     []byte // PNG, JPEG or GIF
	// SourceLang is the reference logo's language, when known ("" = unknown
	// or no text).
	SourceLang string
	// Text is the logo's text (ModeTranslate, ModePoster), in Lang.
	Text string
	Lang string
	// MinWidth and MinHeight are the logo_resolution check's minimum: the
	// result must meet it (0 = any).
	MinWidth, MinHeight int
}

// Logo is a stored AI-redrawn logo (a transparent PNG).
type Logo struct {
	ID           string  `json:"id"`
	Mode         string  `json:"mode"`
	Text         string  `json:"text,omitempty"` // translated or poster logos
	Source       string  `json:"source"`
	SourceWidth  int     `json:"source_width"`
	SourceHeight int     `json:"source_height"`
	Width        int     `json:"width"`
	Height       int     `json:"height"`
	Model        string  `json:"model"`
	Cost         float64 `json:"cost"`
	CreatedAt    string  `json:"created_at"`
}

// RejectedError is a logo the model returned that cannot be used. Its message
// is meant for the user.
type RejectedError struct{ Msg string }

func (e *RejectedError) Error() string { return e.Msg }

// ErrLogoNotFound is returned for an unknown logo ID.
var ErrLogoNotFound = errors.New("AI logo not found")

// Limits.
const (
	maxSourceBytes = 8 << 20
	maxLogoBytes   = 10 << 20
	maxLogoPixels  = 4096 * 4096
	// keptLogos is how many redrawn logos are kept per item (newest first).
	keptLogos = 6
	// aspectTolerance is how far the result's proportions may drift from the
	// source's before it counts as a redesign.
	aspectTolerance = 0.3
)

func decodeImage(b []byte) (*image.NRGBA, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if cfg.Width*cfg.Height > maxLogoPixels {
		return nil, fmt.Errorf("image too large (%d×%d)", cfg.Width, cfg.Height)
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	return toNRGBA(img), nil
}

func encodePNG(img image.Image) ([]byte, error) {
	var b bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&b, img); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// decodeDataURL returns the bytes of a base64 data URL.
func decodeDataURL(u string) ([]byte, error) {
	meta, data, ok := strings.Cut(u, ",")
	if !ok || !strings.HasPrefix(meta, "data:image/") || !strings.HasSuffix(meta, ";base64") {
		return nil, errors.New("not a base64 image data URL")
	}
	if base64.StdEncoding.DecodedLen(len(data)) > maxLogoBytes*2 {
		return nil, errors.New("image too large")
	}
	return base64.StdEncoding.DecodeString(data)
}

func logoPrompt(src LogoSource, kc keyColor) string {
	kind := typeText[src.Type]
	if kind == "" {
		kind = "title"
	}
	about := fmt.Sprintf("the %s %q", kind, src.Title)
	if src.Year > 0 {
		about += fmt.Sprintf(" (%d)", src.Year)
	}
	render := " Make it sharp and clean, centred, filling about 90% of the image width. Keep the background a perfectly " +
		"flat, uniform " + kc.name + ", with no gradient, texture, shadow or vignette. Output only the image."
	switch src.Mode {
	case ModeTranslate:
		from := ""
		if src.SourceLang != "" {
			from = fmt.Sprintf(" (its %q release)", src.SourceLang)
		}
		return "This image is the title logo of " + about + from + ". Use it as the style reference and create the " +
			"same logo with the text " + strconvQuote(src.Text) + " (language " + strconvQuote(src.Lang) + "), spelled " +
			"exactly like that, letter for letter, with the same accents and punctuation. Keep the visual style " +
			"identical: typeface and letterforms, weight, colours, textures, effects, ornaments and layout. Change " +
			"only the words; add nothing else." + render
	case ModePoster:
		return "This image is the poster of " + about + ". Design its title logo with the text " + strconvQuote(src.Text) +
			" (language " + strconvQuote(src.Lang) + "), spelled exactly like that, letter for letter. Take the style " +
			"from the poster: reuse the lettering of the title if the poster shows it, otherwise match the poster's " +
			"typefaces, colours and mood. Only the title text and its ornaments: no picture, character, scenery, " +
			"tagline or credits." + render
	}
	return "This is the title logo of " + about + ", at a low resolution. Redraw this exact logo at a high " +
		"resolution. Keep it identical: the same words and spelling, letterforms, colours, layout, proportions and " +
		"details. Do not add, remove, translate or restyle anything, and add no effect, shadow, outline or frame." + render
}

func strconvQuote(s string) string { return fmt.Sprintf("%q", s) }

func newID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// GenerateLogo asks the logo model for a logo from a reference image (see the
// modes), removes the background, checks the result and stores it. Nothing
// is written to Plex.
func (s *Service) GenerateLogo(ctx context.Context, src LogoSource) (Logo, error) {
	c, cfg, err := s.Client(ctx)
	if err != nil {
		return Logo{}, err
	}
	model := cfg.Model(CaseLogo)
	if model == "" {
		return Logo{}, &SetupError{"AI logos are off: pick an image model in Settings"}
	}
	if src.Mode == "" {
		src.Mode = ModeUpscale
	}
	if !IsLogoMode(src.Mode) {
		return Logo{}, &SetupError{fmt.Sprintf("unknown logo mode %q", src.Mode)}
	}
	src.Text = strings.TrimSpace(src.Text)
	if src.Mode != ModeUpscale && (src.Text == "" || len([]rune(src.Text)) > MaxLogoText) {
		return Logo{}, &SetupError{fmt.Sprintf("the logo text must be 1 to %d characters", MaxLogoText)}
	}
	if src.Mode == ModeUpscale {
		src.Text = ""
	}
	if len(src.Image) == 0 || len(src.Image) > maxSourceBytes {
		return Logo{}, &RejectedError{"the reference image is empty or too large"}
	}
	orig, err := decodeImage(src.Image)
	if err != nil {
		return Logo{}, &RejectedError{"the reference image could not be read: " + err.Error()}
	}
	srcTrim, err := trim(orig)
	if err != nil {
		srcTrim = orig // fully opaque source: keep it whole
	}
	kc := pickKey(orig)
	ref := orig
	if src.Mode != ModePoster {
		ref = onKey(orig, kc) // a logo goes on the background the model must keep
	}
	onBG, err := encodePNG(ref)
	if err != nil {
		return Logo{}, err
	}
	aspect := aspectRatio(srcTrim.Rect.Dx(), srcTrim.Rect.Dy())
	if src.Mode == ModePoster {
		aspect = "16:9"
		if len([]rune(src.Text)) > 12 {
			aspect = "21:9"
		}
	}
	req := ChatRequest{
		Model: model,
		Messages: []Message{{Role: "user", Content: logoPrompt(src, kc),
			Images: []string{"data:image/png;base64," + base64.StdEncoding.EncodeToString(onBG)}}},
		Modalities:  []string{"image", "text"},
		ImageConfig: map[string]string{"aspect_ratio": aspect},
	}
	res, err := c.Chat(ctx, req)
	if err != nil {
		return Logo{}, err
	}
	if len(res.Images) == 0 {
		msg := "the model returned no image"
		if t := strings.TrimSpace(res.Text); t != "" {
			if len(t) > 200 {
				t = t[:200] + "…"
			}
			msg += ": " + t
		}
		return Logo{}, &RejectedError{msg + " (is it an image model?)"}
	}
	raw, err := decodeDataURL(res.Images[0])
	if err != nil {
		return Logo{}, &RejectedError{"the model's image could not be read: " + err.Error()}
	}
	gen, err := decodeImage(raw)
	if err != nil {
		return Logo{}, &RejectedError{"the model's image could not be read: " + err.Error()}
	}
	cut, err := matte(gen)
	if err == nil {
		cut, err = trim(cut)
	}
	if err != nil {
		return Logo{}, &RejectedError{"the model didn't keep a flat background (" + err.Error() + "); try again"}
	}
	w, h := cut.Rect.Dx(), cut.Rect.Dy()
	got := float64(w) / float64(max(h, 1))
	switch src.Mode {
	case ModeUpscale: // the same logo: same proportions, and larger than the source
		want := float64(srcTrim.Rect.Dx()) / float64(max(srcTrim.Rect.Dy(), 1))
		if math.Abs(got-want)/want > aspectTolerance {
			return Logo{}, &RejectedError{fmt.Sprintf("the redrawn logo changed proportions (%.2f:1 instead of %.2f:1); try again", got, want)}
		}
		if w <= srcTrim.Rect.Dx() {
			return Logo{}, &RejectedError{fmt.Sprintf("the redrawn logo (%d×%d) is not larger than the source", w, h)}
		}
	default: // new text: any proportions, but a logo is wider than tall
		if got < 1 {
			return Logo{}, &RejectedError{fmt.Sprintf("the result is taller than wide (%d×%d), not a title logo; try again", w, h)}
		}
	}
	if w < src.MinWidth || h < src.MinHeight {
		return Logo{}, &RejectedError{fmt.Sprintf("the logo is only %d×%d, under the minimum (%d×%d)", w, h, src.MinWidth, src.MinHeight)}
	}
	data, err := encodePNG(cut)
	if err != nil {
		return Logo{}, err
	}
	if len(data) > maxLogoBytes {
		return Logo{}, &RejectedError{"the redrawn logo is too large to store"}
	}
	l := Logo{ID: newID(), Mode: src.Mode, Text: src.Text, Source: src.Source, SourceWidth: orig.Rect.Dx(), SourceHeight: orig.Rect.Dy(),
		Width: w, Height: h, Model: res.Model, Cost: res.Cost, CreatedAt: s.now().UTC().Format(time.RFC3339Nano)}
	if err := s.saveLogo(ctx, src.RatingKey, l, data); err != nil {
		return Logo{}, err
	}
	return l, nil
}

func (s *Service) saveLogo(ctx context.Context, ratingKey string, l Logo, data []byte) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `INSERT INTO ai_logos
			(id, rating_key, mode, text, source, source_width, source_height, width, height, model, cost, png, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		l.ID, ratingKey, l.Mode, l.Text, l.Source, l.SourceWidth, l.SourceHeight, l.Width, l.Height, l.Model, l.Cost, data, l.CreatedAt); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM ai_logos WHERE rating_key = ? AND id NOT IN
		(SELECT id FROM ai_logos WHERE rating_key = ? ORDER BY created_at DESC LIMIT ?)`, ratingKey, ratingKey, keptLogos); err != nil {
		return err
	}
	return tx.Commit()
}

// Logos lists an item's redrawn logos, newest first.
func (s *Service) Logos(ctx context.Context, ratingKey string) ([]Logo, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, mode, text, source, source_width, source_height, width, height, model, cost, created_at
		FROM ai_logos WHERE rating_key = ? ORDER BY created_at DESC`, ratingKey)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Logo{}
	for rows.Next() {
		var l Logo
		if err := rows.Scan(&l.ID, &l.Mode, &l.Text, &l.Source, &l.SourceWidth, &l.SourceHeight, &l.Width, &l.Height, &l.Model, &l.Cost, &l.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// LogoPNG returns a stored logo of the item.
func (s *Service) LogoPNG(ctx context.Context, ratingKey, id string) ([]byte, error) {
	var data []byte
	err := s.db.QueryRowContext(ctx, `SELECT png FROM ai_logos WHERE rating_key = ? AND id = ?`, ratingKey, id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrLogoNotFound
	}
	return data, err
}

// DeleteLogo removes a stored logo of the item.
func (s *Service) DeleteLogo(ctx context.Context, ratingKey, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM ai_logos WHERE rating_key = ? AND id = ?`, ratingKey, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrLogoNotFound
	}
	return nil
}
