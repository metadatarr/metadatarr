package server

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/metadatarr/metadatarr/internal/opensubtitles"
)

// handleOpenSubtitlesTest checks the saved OpenSubtitles.com key (and login).
func (s *Server) handleOpenSubtitlesTest(w http.ResponseWriter, r *http.Request) {
	fail := func(msg string) { writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": msg}) }
	if s.opensubs == nil {
		fail("OpenSubtitles.com is not available")
		return
	}
	c, err := s.opensubs.Client(r.Context())
	var q *opensubtitles.Quota
	if err == nil {
		q, err = c.Validate(r.Context())
	}
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "logged_in": c.LoggedIn(), "quota": q})
	case errors.Is(err, opensubtitles.ErrNoKey):
		fail("no OpenSubtitles.com API key saved")
	case errors.Is(err, opensubtitles.ErrUnauthorized):
		fail("OpenSubtitles.com rejected the API key or the login")
	default:
		slog.Warn("opensubtitles key test", "err", err)
		fail("could not reach OpenSubtitles.com")
	}
}
