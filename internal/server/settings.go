package server

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/metadatarr/metadatarr/internal/settings"
)

const maxSettingsBody = 64 << 10

func (s *Server) handleListSettings(w http.ResponseWriter, r *http.Request) {
	views, err := s.settings.List(r.Context())
	if err != nil {
		slog.Error("list settings", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read settings")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": views})
}

// handleUpdateSettings accepts a JSON object mapping keys to new values.
// A null or empty value resets the setting to its default.
func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxSettingsBody)
	var changes map[string]*string
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&changes); err != nil {
		writeError(w, http.StatusBadRequest, "body must be a JSON object of setting keys to string values")
		return
	}
	if len(changes) == 0 {
		writeError(w, http.StatusBadRequest, "no settings provided")
		return
	}

	if err := s.settings.Update(r.Context(), changes); err != nil {
		var fe *settings.FieldError
		switch {
		case errors.As(err, &fe) && errors.Is(err, settings.ErrReadOnly):
			writeJSON(w, http.StatusConflict, map[string]string{"error": fe.Error(), "key": fe.Key})
		case errors.As(err, &fe):
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": fe.Error(), "key": fe.Key})
		default:
			slog.Error("update settings", "err", err)
			writeError(w, http.StatusInternalServerError, "could not save settings")
		}
		return
	}
	s.handleListSettings(w, r)
}
