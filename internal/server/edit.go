package server

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/auth"
	"github.com/metadatarr/metadatarr/internal/checks"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/tmdb"
)

// sourceAI is the artwork source of a logo redrawn by AI.
const sourceAI = "ai"

// API kind -> TMDB image type ("" for square art: only fanart.tv has it).
var artworkTMDBType = map[string]string{"poster": "poster", "background": "backdrop", "logo": "logo", "square": ""}

// API field -> Plex field.
var editableFields = map[string]string{"title": "title", "original_title": "originalTitle",
	"sort_title": "titleSort", "summary": "summary", "tagline": "tagline", "year": "year"}

// handleSetArtwork applies one of the item's provider images to Plex.
// Body: {"kind": "poster|background|logo", "file_path": "/abc.jpg"} for TMDB,
// {"kind": "logo|square", "source": "fanart", "url": "https://assets.fanart.tv/..."},
// {"kind": "logo", "source": "ai", "id": "..."} for a redrawn logo, which is
// uploaded to Plex (it has no public URL), or {"kind": "logo", "source":
// "plex", "id": "<ratingKey>"} to select one of the logos Plex offers.
func (s *Server) handleSetArtwork(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var body struct {
		Kind     string `json:"kind"`
		Source   string `json:"source"`
		FilePath string `json:"file_path"`
		URL      string `json:"url"`
		ID       string `json:"id"`
	}
	err := json.NewDecoder(r.Body).Decode(&body)
	if _, known := artworkTMDBType[body.Kind]; err != nil || !known ||
		(body.Source != "" && body.Source != checks.SourceTMDB && body.Source != checks.SourceFanart &&
			body.Source != checks.SourcePlex && body.Source != sourceAI) {
		writeError(w, http.StatusBadRequest,
			`body must be {"kind": "poster|background|logo", "file_path": "..."}, {"kind": "logo|square", "source": "fanart", "url": "..."} or {"kind": "logo", "source": "plex|ai", "id": "..."}`)
		return
	}
	d, ok := s.editableItem(w, r)
	if !ok {
		return
	}
	if body.Source == sourceAI {
		var data []byte
		var err error
		if body.Kind == "logo" && s.ai != nil && body.ID != "" {
			data, err = s.ai.LogoPNG(r.Context(), d.RatingKey, body.ID)
		}
		if data == nil || err != nil {
			if err != nil && !errors.Is(err, ai.ErrLogoNotFound) {
				slog.Error("ai logo", "err", err)
			}
			writeError(w, http.StatusBadRequest, "not one of this item's AI logos")
			return
		}
		s.writeToPlex(w, r, func(pms *plex.PMS) error {
			return pms.UploadArtwork(r.Context(), d.RatingKey, "logo", data, "image/png")
		})
		return
	}
	if body.Source == checks.SourcePlex {
		// Only an option Plex listed for this item (and not the current logo).
		id := ""
		if body.Kind == "logo" {
			for _, c := range d.PlexLogos {
				if c.ID == body.ID {
					id = c.ID
				}
			}
		}
		if id == "" {
			writeError(w, http.StatusBadRequest, "not one of the logos Plex offers for this item")
			return
		}
		s.writeToPlex(w, r, func(pms *plex.PMS) error {
			return pms.SelectArtwork(r.Context(), d.RatingKey, "logo", id)
		})
		return
	}
	// Only images a provider listed for this item: Plex must not fetch arbitrary URLs.
	imageURL := ""
	if body.Source == checks.SourceFanart {
		if d.Fanart != nil {
			for _, c := range map[string][]checks.LogoCandidate{"logo": d.Fanart.Logos, "square": d.Fanart.Squares}[body.Kind] {
				if c.URL == body.URL {
					imageURL = c.URL
				}
			}
		}
		if imageURL == "" {
			writeError(w, http.StatusBadRequest, "not one of this item's fanart.tv images")
			return
		}
	} else {
		if d.TMDB != nil {
			for _, im := range d.TMDB.Images[artworkTMDBType[body.Kind]] {
				if im.FilePath == body.FilePath {
					imageURL = tmdb.ImageURL(im.FilePath, "original")
				}
			}
		}
		if imageURL == "" {
			writeError(w, http.StatusBadRequest, "not one of this item's TMDB images")
			return
		}
	}
	s.writeToPlex(w, r, func(pms *plex.PMS) error {
		return pms.SetArtwork(r.Context(), d.RatingKey, body.Kind, imageURL)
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
		if ae, ok := errors.AsType[*apiError](err); ok {
			writeError(w, ae.status, ae.msg)
		} else {
			writeError(w, http.StatusBadGateway, "Plex refused the change")
		}
		return
	}
	if err := s.scanner.RefreshItem(r.Context(), key); err != nil {
		slog.Warn("refresh item after edit", "item", key, "err", err)
	}
	s.recomputeItem(r, key)
	s.handleItemDetail(w, r)
}
