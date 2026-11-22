package server

import (
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/vince5678/metadatarr/internal/auth"
	"github.com/vince5678/metadatarr/internal/checks"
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

// Poster sizes the proxy accepts (width; height is 1.5x).
const (
	minPosterWidth     = 60
	maxPosterWidth     = 600
	defaultPosterWidth = 160
)

// handlePoster streams an item's Plex poster through the server, so the
// browser never sees the Plex token. Only stored poster paths are fetched.
func (s *Server) handlePoster(w http.ResponseWriter, r *http.Request) {
	width, err := strconv.Atoi(r.URL.Query().Get("w"))
	if err != nil {
		width = defaultPosterWidth
	}
	width = min(max(width, minPosterWidth), maxPosterWidth)

	thumb, err := s.checks.Poster(r.Context(), r.PathValue("key"))
	switch {
	case errors.Is(err, sql.ErrNoRows) || err == nil && thumb == "":
		writeError(w, http.StatusNotFound, "no poster")
		return
	case err != nil:
		slog.Error("poster lookup", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the item")
		return
	}
	pms, err := s.auth.ServerClient(r.Context())
	if errors.Is(err, auth.ErrNoServer) {
		writeError(w, http.StatusConflict, err.Error())
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the server configuration")
		return
	}
	body, contentType, err := pms.Photo(r.Context(), thumb, width, width*3/2)
	if err != nil {
		slog.Warn("poster from plex", "item", r.PathValue("key"), "err", err)
		writeError(w, http.StatusBadGateway, "could not fetch the poster from Plex")
		return
	}
	defer func() { _ = body.Close() }()
	if contentType == "" {
		contentType = "image/jpeg"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = io.Copy(w, io.LimitReader(body, 10<<20))
}
