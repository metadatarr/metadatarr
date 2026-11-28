package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/auth"
	"github.com/metadatarr/metadatarr/internal/checks"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/tmdb"
)

// maxSourceLogo bounds a downloaded source logo.
const maxSourceLogo = 8 << 20

// FetchImageFunc downloads a provider image (TMDB or fanart.tv).
type FetchImageFunc func(ctx context.Context, url string) ([]byte, error)

var imageHTTP = &http.Client{Timeout: 30 * time.Second}

// fetchProviderImage downloads an https image, up to maxSourceLogo bytes.
func fetchProviderImage(ctx context.Context, u string) ([]byte, error) {
	if !strings.HasPrefix(u, "https://") {
		return nil, errors.New("not an https URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := imageHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return readImage(resp.Body)
}

func readImage(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxSourceLogo+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxSourceLogo {
		return nil, errors.New("image too large")
	}
	return b, nil
}

// errSourceLogo is a reference image that is not one of the item's.
var errSourceLogo = errors.New("not one of this item's images")

// plexImage reads one of the item's Plex images through the photo
// transcoder: a PNG for logos (keeps transparency), a JPEG for posters.
func (s *Server) plexImage(ctx context.Context, d checks.ItemDetail, kind string) ([]byte, error) {
	path, err := s.checks.ImagePath(ctx, d.RatingKey, kind)
	if err != nil {
		return nil, err
	}
	pms, err := s.auth.ServerClient(ctx)
	if err != nil {
		return nil, err
	}
	w, h, format := 780, 1170, "" // a poster is a style reference: no need for full size
	if kind == checks.ImageLogo {
		w, h, format = 1000, 1000, "png"
		if sz, ok := d.ImageSizes[plex.ArtLogo]; ok && sz.Width > 0 && sz.Height > 0 {
			w, h = sz.Width, sz.Height // the logo's own size
		}
	}
	body, _, err := pms.Photo(ctx, path, w, h, format)
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	return readImage(body)
}

// referenceImage returns the image a logo is made from, and its language
// when known: for logo modes the item's Plex logo or one of its cached TMDB
// or fanart.tv logos; for the poster mode its Plex poster or one of its
// TMDB posters. Never an arbitrary URL.
func (s *Server) referenceImage(ctx context.Context, d checks.ItemDetail, mode, source, filePath, imageURL string) ([]byte, string, error) {
	if mode == ai.ModePoster {
		switch source {
		case "plex":
			b, err := s.plexImage(ctx, d, checks.ImagePoster)
			return b, "", err
		case checks.SourceTMDB:
			if d.TMDB != nil {
				for _, im := range d.TMDB.Images["poster"] {
					if im.FilePath == filePath && filePath != "" {
						b, err := s.fetchImage(ctx, tmdb.ImageURL(im.FilePath, "w780"))
						return b, im.Language, err
					}
				}
			}
		}
		return nil, "", errSourceLogo
	}
	switch source {
	case "plex":
		b, err := s.plexImage(ctx, d, checks.ImageLogo)
		return b, "", err // Plex doesn't say which language its logo is in
	case checks.SourceTMDB:
		if d.TMDB != nil {
			for _, im := range d.TMDB.Images["logo"] {
				if im.FilePath == filePath && filePath != "" {
					b, err := s.fetchImage(ctx, tmdb.ImageURL(im.FilePath, "original"))
					return b, im.Language, err
				}
			}
		}
	case checks.SourceFanart:
		if d.Fanart != nil {
			for _, c := range d.Fanart.Logos {
				if c.URL == imageURL && imageURL != "" {
					b, err := s.fetchImage(ctx, c.URL)
					return b, c.Language, err
				}
			}
		}
	}
	return nil, "", errSourceLogo
}

// logoText is the default text of a translated or poster logo: the title in
// the library's language (TMDB's translation, else the Plex title).
func logoText(d checks.ItemDetail) string {
	if d.TMDB != nil && d.TMDB.Target != nil && strings.TrimSpace(d.TMDB.Target.Title) != "" {
		return strings.TrimSpace(d.TMDB.Target.Title)
	}
	return strings.TrimSpace(d.Title)
}

// logoMinSize is the logo_resolution check's minimum size (0×0 if unknown).
func (s *Server) logoMinSize(ctx context.Context) plex.Size {
	views, err := s.checks.Checks(ctx)
	if err != nil {
		return plex.Size{}
	}
	for _, v := range views {
		if v.ID == "logo_resolution" && v.MinSize != nil {
			return *v.MinSize
		}
	}
	return plex.Size{}
}

// handleAILogo makes a logo with the logo model from a reference image and
// stores the result. Nothing is written to Plex. Body:
//
//	{"mode": "upscale", "source": "plex"}  redraw a logo larger (plex | tmdb + file_path | fanart + url)
//	{"mode": "translate", "source": "tmdb", "file_path": "/en.png", "text": "..."}  same style, other text
//	{"mode": "poster", "source": "plex", "text": "..."}  in the poster's style (plex | tmdb + file_path)
//
// text defaults to the title in the library's language.
func (s *Server) handleAILogo(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var body struct {
		Mode     string `json:"mode"`
		Source   string `json:"source"`
		FilePath string `json:"file_path"`
		URL      string `json:"url"`
		Text     string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, `body must be {"mode": "upscale|translate|poster", "source": "plex|tmdb|fanart", "file_path": "...", "url": "...", "text": "..."}`)
		return
	}
	if body.Mode == "" {
		body.Mode = ai.ModeUpscale
	}
	if !ai.IsLogoMode(body.Mode) {
		writeError(w, http.StatusBadRequest, "mode must be upscale, translate or poster")
		return
	}
	if s.ai == nil {
		writeError(w, http.StatusConflict, "AI assist is not available")
		return
	}
	d, ok := s.editableItem(w, r)
	if !ok {
		return
	}
	if d.Type == "season" || d.Type == "episode" {
		writeError(w, http.StatusBadRequest, "seasons and episodes have no logo")
		return
	}
	if body.Source == "" {
		body.Source = "plex"
	}
	text := strings.TrimSpace(body.Text)
	if text == "" && body.Mode != ai.ModeUpscale {
		text = logoText(d)
	}
	img, lang, err := s.referenceImage(r.Context(), d, body.Mode, body.Source, body.FilePath, body.URL)
	switch {
	case errors.Is(err, errSourceLogo):
		writeError(w, http.StatusBadRequest, err.Error())
		return
	case errors.Is(err, checks.ErrNoImage):
		writeError(w, http.StatusNotFound, "the item has no such Plex image")
		return
	case errors.Is(err, auth.ErrNoServer):
		writeError(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		slog.Warn("reference image", "item", d.RatingKey, "source", body.Source, "err", err)
		writeError(w, http.StatusBadGateway, "could not download the reference image")
		return
	}
	minSize := s.logoMinSize(r.Context())
	logo, err := s.ai.GenerateLogo(r.Context(), ai.LogoSource{RatingKey: d.RatingKey, Mode: body.Mode, Type: d.Type,
		Title: d.Title, Year: d.Year, Source: body.Source, Image: img, SourceLang: lang, Text: text,
		Lang: d.TargetLanguage, MinWidth: minSize.Width, MinHeight: minSize.Height})
	var rej *ai.RejectedError
	if errors.As(err, &rej) {
		out := map[string]string{"error": rej.Msg}
		if len(rej.Preview) > 0 { // what the model returned, so the user sees why
			out["preview"] = "data:image/png;base64," + base64.StdEncoding.EncodeToString(rej.Preview)
		}
		writeJSON(w, http.StatusUnprocessableEntity, out)
		return
	}
	if err != nil {
		aiError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, logo)
}

// handleAILogos lists an item's redrawn logos, newest first.
func (s *Server) handleAILogos(w http.ResponseWriter, r *http.Request) {
	if s.ai == nil {
		writeJSON(w, http.StatusOK, map[string]any{"logos": []ai.Logo{}})
		return
	}
	logos, err := s.ai.Logos(r.Context(), r.PathValue("key"))
	if err != nil {
		slog.Error("ai logos", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the AI logos")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logos": logos})
}

// handleAILogoImage serves a redrawn logo (PNG).
func (s *Server) handleAILogoImage(w http.ResponseWriter, r *http.Request) {
	if s.ai == nil {
		writeError(w, http.StatusNotFound, "no such logo")
		return
	}
	data, err := s.ai.LogoPNG(r.Context(), r.PathValue("key"), r.PathValue("id"))
	if errors.Is(err, ai.ErrLogoNotFound) {
		writeError(w, http.StatusNotFound, "no such logo")
		return
	} else if err != nil {
		slog.Error("ai logo", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the logo")
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable") // an ID never changes content
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}

// handleDeleteAILogo removes a redrawn logo.
func (s *Server) handleDeleteAILogo(w http.ResponseWriter, r *http.Request) {
	if s.ai == nil {
		writeError(w, http.StatusNotFound, "no such logo")
		return
	}
	err := s.ai.DeleteLogo(r.Context(), r.PathValue("key"), r.PathValue("id"))
	if errors.Is(err, ai.ErrLogoNotFound) {
		writeError(w, http.StatusNotFound, "no such logo")
		return
	} else if err != nil {
		slog.Error("delete ai logo", "err", err)
		writeError(w, http.StatusInternalServerError, "could not delete the logo")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
