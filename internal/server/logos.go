package server

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/metadatarr/metadatarr/internal/auth"
	"github.com/metadatarr/metadatarr/internal/checks"
)

// handleMissingLogos lists items without a Plex logo and TMDB's candidates.
// Query: library, type, bucket, q, limit, offset.
func (s *Server) handleMissingLogos(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := checks.LogoFilter{Library: q.Get("library"), Type: q.Get("type"), Bucket: q.Get("bucket"), Query: q.Get("q")}
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	f.Offset, _ = strconv.Atoi(q.Get("offset"))
	report, err := s.checks.MissingLogos(r.Context(), f)
	switch {
	case errors.Is(err, checks.ErrInvalidFilter):
		writeError(w, http.StatusBadRequest, err.Error())
	case err != nil:
		slog.Error("missing logos", "err", err)
		writeError(w, http.StatusInternalServerError, "could not build the missing-logo report")
	default:
		writeJSON(w, http.StatusOK, report)
	}
}

// Image proxy widths (heights follow each kind's aspect ratio).
const (
	minImageWidth     = 60
	maxImageWidth     = 1280
	defaultImageWidth = 300
)

// handleImage streams an item's Plex poster, background or logo through the
// server, so the browser never sees the Plex token. Only stored image paths
// are fetched. Logos are requested as PNG to keep their transparency.
func (s *Server) handleImage(w http.ResponseWriter, r *http.Request) {
	width, err := strconv.Atoi(r.URL.Query().Get("w"))
	if err != nil {
		width = defaultImageWidth
	}
	width = min(max(width, minImageWidth), maxImageWidth)

	kind := r.PathValue("kind")
	path, err := s.checks.ImagePath(r.Context(), r.PathValue("key"), kind)
	switch {
	case errors.Is(err, checks.ErrInvalidFilter):
		writeError(w, http.StatusBadRequest, "image must be poster, background, logo or square")
		return
	case errors.Is(err, checks.ErrItemNotFound), errors.Is(err, checks.ErrNoImage):
		writeError(w, http.StatusNotFound, "no such image")
		return
	case err != nil:
		slog.Error("image lookup", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the item")
		return
	}
	height, format := width*3/2, ""
	switch kind {
	case checks.ImageBackground:
		height = width * 9 / 16
	case checks.ImageLogo:
		height, format = width/2, "png"
	case checks.ImageSquare:
		height = width
	}
	s.proxyPlexImage(w, r, path, width, height, format)
}

// handlePlexLogoImage streams one of the logos Plex offers for an item
// (?id=<its ratingKey>&w=) through the photo transcoder, as PNG. Only options
// the last scan stored for the item are fetched.
func (s *Server) handlePlexLogoImage(w http.ResponseWriter, r *http.Request) {
	width, err := strconv.Atoi(r.URL.Query().Get("w"))
	if err != nil {
		width = defaultImageWidth
	}
	width = min(max(width, minImageWidth), maxImageWidth)
	opt, err := s.checks.PlexLogo(r.Context(), r.PathValue("key"), r.URL.Query().Get("id"))
	switch {
	case errors.Is(err, checks.ErrItemNotFound), errors.Is(err, checks.ErrNoImage):
		writeError(w, http.StatusNotFound, "no such image")
		return
	case err != nil:
		slog.Error("plex logo lookup", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the item")
		return
	}
	path := opt.Key // the full image; the thumb is too small for the preview
	if path == "" {
		path = opt.Thumb
	}
	s.proxyPlexImage(w, r, path, width, width/2, "png")
}

// proxyPlexImage streams an image through the Plex photo transcoder, so the
// browser never sees the Plex token.
func (s *Server) proxyPlexImage(w http.ResponseWriter, r *http.Request, path string, width, height int, format string) {
	pms, err := s.auth.ServerClient(r.Context())
	if errors.Is(err, auth.ErrNoServer) {
		writeError(w, http.StatusConflict, err.Error())
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the server configuration")
		return
	}
	body, contentType, err := pms.Photo(r.Context(), path, width, height, format)
	if err != nil {
		slog.Warn("image from plex", "item", r.PathValue("key"), "err", err)
		writeError(w, http.StatusBadGateway, "could not fetch the image from Plex")
		return
	}
	defer func() { _ = body.Close() }()
	if contentType == "" {
		contentType = "image/jpeg"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = io.Copy(w, io.LimitReader(body, 20<<20))
}
