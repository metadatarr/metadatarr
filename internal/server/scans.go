package server

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/vince5678/metadatarr/internal/auth"
	"github.com/vince5678/metadatarr/internal/scanner"
)

func (s *Server) handleLibraries(w http.ResponseWriter, r *http.Request) {
	libs, err := s.scanner.Libraries(r.Context())
	if err != nil {
		slog.Error("list libraries", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read libraries")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"libraries": libs})
}

// handleStartScan starts a scan of one library ({"library_key": "1"}) or of
// all libraries (empty body or empty key).
func (s *Server) handleStartScan(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var body struct {
		LibraryKey string `json:"library_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, `body must be {"library_key": "..."} or empty`)
		return
	}
	scan, err := s.scanner.Start(r.Context(), body.LibraryKey)
	switch {
	case errors.Is(err, scanner.ErrRunning), errors.Is(err, auth.ErrNoServer):
		writeError(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		slog.Error("start scan", "err", err)
		writeError(w, http.StatusInternalServerError, "could not start the scan")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"scan": scan})
}

func (s *Server) handleLatestScan(w http.ResponseWriter, r *http.Request) {
	scan, err := s.scanner.Latest(r.Context())
	switch {
	case errors.Is(err, scanner.ErrNotFound):
		writeJSON(w, http.StatusOK, map[string]any{"scan": nil})
	case err != nil:
		slog.Error("latest scan", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read scans")
	default:
		writeJSON(w, http.StatusOK, map[string]any{"scan": scan})
	}
}

func (s *Server) handleGetScan(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid scan id")
		return
	}
	scan, err := s.scanner.Get(r.Context(), id)
	switch {
	case errors.Is(err, scanner.ErrNotFound):
		writeError(w, http.StatusNotFound, "scan not found")
	case err != nil:
		slog.Error("get scan", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read scan")
	default:
		writeJSON(w, http.StatusOK, map[string]any{"scan": scan})
	}
}
