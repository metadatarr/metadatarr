package server

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/vince5678/metadatarr/internal/auth"
	"github.com/vince5678/metadatarr/internal/checks"
	"github.com/vince5678/metadatarr/internal/plex"
)

// tmdbImageBase is where Plex downloads TMDB artwork from.
const tmdbImageBase = "https://image.tmdb.org/t/p/original"

// API kind -> TMDB image type.
var artworkTMDBType = map[string]string{"poster": "poster", "background": "backdrop", "logo": "logo"}

// API field -> Plex field.
var editableFields = map[string]string{"title": "title", "original_title": "originalTitle",
	"sort_title": "titleSort", "summary": "summary", "tagline": "tagline", "year": "year"}

// handleSetArtwork applies one of the item's TMDB images to Plex.
// Body: {"kind": "poster|background|logo", "file_path": "/abc.jpg"}.
func (s *Server) handleSetArtwork(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var body struct {
		Kind     string `json:"kind"`
		FilePath string `json:"file_path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || artworkTMDBType[body.Kind] == "" {
		writeError(w, http.StatusBadRequest, `body must be {"kind": "poster|background|logo", "file_path": "..."}`)
		return
	}
	d, ok := s.editableItem(w, r)
	if !ok {
		return
	}
	// Only images TMDB listed for this item: Plex must not fetch arbitrary URLs.
	found := false
	if d.TMDB != nil {
		for _, im := range d.TMDB.Images[artworkTMDBType[body.Kind]] {
			found = found || im.FilePath == body.FilePath
		}
	}
	if !found {
		writeError(w, http.StatusBadRequest, "not one of this item's TMDB images")
		return
	}
	s.writeToPlex(w, r, func(pms *plex.PMS) error {
		return pms.SetArtwork(r.Context(), d.RatingKey, body.Kind, tmdbImageBase+body.FilePath)
	})
}

// handleEditFields sets text fields in Plex.
// Body: {"fields": {"title": "...", "summary": "...", "year": "1999"}}.
func (s *Server) handleEditFields(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var body struct {
		Fields map[string]string `json:"fields"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Fields) == 0 {
		writeError(w, http.StatusBadRequest, `body must be {"fields": {"title": "...", ...}}`)
		return
	}
	fields := map[string]string{}
	for k, v := range body.Fields {
		name, ok := editableFields[k]
		if !ok {
			writeError(w, http.StatusBadRequest, "field "+strconv.Quote(k)+" cannot be edited")
			return
		}
		if k == "year" && v != "" {
			if y, err := strconv.Atoi(v); err != nil || y < 1800 || y > 3000 {
				writeError(w, http.StatusBadRequest, "year must be a number")
				return
			}
		}
		fields[name] = v
	}
	d, ok := s.editableItem(w, r)
	if !ok {
		return
	}
	s.writeToPlex(w, r, func(pms *plex.PMS) error { return pms.EditFields(r.Context(), d.RatingKey, fields) })
}

func (s *Server) editableItem(w http.ResponseWriter, r *http.Request) (checks.ItemDetail, bool) {
	d, err := s.checks.Detail(r.Context(), r.PathValue("key"))
	switch {
	case errors.Is(err, checks.ErrItemNotFound):
		writeError(w, http.StatusNotFound, "item not found")
		return d, false
	case err != nil:
		slog.Error("item detail", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the item")
		return d, false
	}
	return d, true
}

// writeToPlex runs one write, re-reads the item from Plex, recomputes its
// checks and answers with the updated detail.
func (s *Server) writeToPlex(w http.ResponseWriter, r *http.Request, write func(*plex.PMS) error) {
	key := r.PathValue("key")
	pms, err := s.auth.ServerClient(r.Context())
	if errors.Is(err, auth.ErrNoServer) {
		writeError(w, http.StatusConflict, err.Error())
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the server configuration")
		return
	}
	if err := write(pms); err != nil {
		slog.Warn("write to plex", "item", key, "err", err)
		writeError(w, http.StatusBadGateway, "Plex refused the change")
		return
	}
	if err := s.scanner.RefreshItem(r.Context(), key); err != nil {
		slog.Warn("refresh item after edit", "item", key, "err", err)
	}
	s.recomputeItem(r, key)
	s.handleItemDetail(w, r)
}
