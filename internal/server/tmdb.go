package server

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/vince5678/metadatarr/internal/secret"
	"github.com/vince5678/metadatarr/internal/tmdb"
)

// writeTMDBError maps TMDB/linking errors to HTTP responses.
func writeTMDBError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, tmdb.ErrNoToken):
		writeError(w, http.StatusConflict, "set your TMDB token in Settings first")
	case errors.Is(err, tmdb.ErrUnauthorized):
		writeError(w, http.StatusBadGateway, "TMDB rejected the token")
	case errors.Is(err, tmdb.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found on TMDB")
	case errors.Is(err, tmdb.ErrItemNotFound):
		writeError(w, http.StatusNotFound, "item not found")
	case errors.Is(err, tmdb.ErrNotLinkable):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		slog.Error("tmdb", "err", err)
		writeError(w, http.StatusBadGateway, "TMDB request failed")
	}
}

// handleTMDBTest checks a token: the one in the body if given, else the
// configured one. It always answers 200 with {ok, error}.
func (s *Server) handleTMDBTest(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var body struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, `body must be {"token": "..."} or empty`)
		return
	}
	var c *tmdb.Client
	var err error
	if body.Token != "" {
		c = s.tmdb.NewClient(secret.String(body.Token))
	} else {
		c, err = s.tmdb.Client(r.Context())
	}
	if err == nil {
		err = c.Validate(r.Context())
	}
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case errors.Is(err, tmdb.ErrNoToken):
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "no TMDB token configured"})
	case errors.Is(err, tmdb.ErrUnauthorized):
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "TMDB rejected the token"})
	default:
		slog.Warn("tmdb token test", "err", err)
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "could not reach TMDB"})
	}
}

func (s *Server) handleLibraryItems(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	status := q.Get("status")
	switch status {
	case "", tmdb.StatusLinked, tmdb.StatusSuggested, tmdb.StatusUnmatched, tmdb.StatusPending:
	default:
		writeError(w, http.StatusBadRequest, "status must be linked, suggested, unmatched or pending")
		return
	}
	key := r.PathValue("key")
	items, total, err := s.tmdb.Items(r.Context(), key, tmdb.ItemFilter{Status: status, Query: q.Get("q"), Limit: limit, Offset: offset})
	if err != nil {
		slog.Error("list items", "err", err)
		writeError(w, http.StatusInternalServerError, "could not list items")
		return
	}
	counts, err := s.tmdb.StatusCounts(r.Context(), key)
	if err != nil {
		slog.Error("count items", "err", err)
		writeError(w, http.StatusInternalServerError, "could not count items")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total, "counts": counts})
}

func (s *Server) handleItemSearch(w http.ResponseWriter, r *http.Request) {
	year, _ := strconv.Atoi(r.URL.Query().Get("year"))
	res, err := s.tmdb.Search(r.Context(), r.PathValue("key"), r.URL.Query().Get("q"), year)
	if err != nil {
		writeTMDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": res})
}

func (s *Server) handleSetLink(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var body struct {
		TMDBID int64 `json:"tmdb_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.TMDBID <= 0 {
		writeError(w, http.StatusBadRequest, `body must be {"tmdb_id": <positive number>}`)
		return
	}
	item, err := s.tmdb.SetManual(r.Context(), r.PathValue("key"), body.TMDBID)
	if err != nil {
		writeTMDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"item": item})
}

func (s *Server) handleClearLink(w http.ResponseWriter, r *http.Request) {
	item, err := s.tmdb.ClearLink(r.Context(), r.PathValue("key"))
	if err != nil {
		writeTMDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"item": item})
}
