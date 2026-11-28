package server

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/metadatarr/metadatarr/internal/fanart"
	"github.com/metadatarr/metadatarr/internal/secret"
)

// handleFanartTest checks a fanart.tv key: the one in the body if given, else
// the configured one. It always answers 200 with {ok, error}.
func (s *Server) handleFanartTest(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var body struct {
		APIKey string `json:"api_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, `body must be {"api_key": "..."} or empty`)
		return
	}
	if s.fanart == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "fanart.tv is not available"})
		return
	}
	var c *fanart.Client
	var err error
	if body.APIKey != "" {
		c = s.fanart.NewClient(secret.String(body.APIKey), "")
	} else {
		c, err = s.fanart.Client(r.Context())
	}
	if err == nil {
		err = c.Validate(r.Context())
	}
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case errors.Is(err, fanart.ErrNoKey):
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "no fanart.tv API key configured"})
	case errors.Is(err, fanart.ErrUnauthorized):
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "fanart.tv rejected the API key"})
	default:
		slog.Warn("fanart.tv key test", "err", err)
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "could not reach fanart.tv"})
	}
}
