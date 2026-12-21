package server

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strconv"

	"github.com/metadatarr/metadatarr/internal/auth"
	"github.com/metadatarr/metadatarr/internal/checks"
	"github.com/metadatarr/metadatarr/internal/scanner"
)

func (s *Server) handleLibraries(w http.ResponseWriter, r *http.Request) {
	libs, err := s.scanner.Libraries(r.Context())
	if err != nil {
		slog.Error("list libraries", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read libraries")
		return
	}
	type failing struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	type health struct {
		AverageScore *float64  `json:"average_score"`
		TopFailing   []failing `json:"top_failing"` // up to 3, most frequent first
	}
	type view struct {
		scanner.Library
		TargetLanguage    string `json:"target_language"`    // the user's choice, "" if none
		EffectiveLanguage string `json:"effective_language"` // what the checks use
		Health            health `json:"health"`
	}
	out := make([]view, 0, len(libs))
	for _, l := range libs {
		v := view{Library: l, Health: health{TopFailing: []failing{}}}
		sum, err := s.checks.LibrarySummary(r.Context(), l.Key)
		if err != nil {
			slog.Error("library summary", "library", l.Key, "err", err)
		} else {
			v.TargetLanguage, v.EffectiveLanguage = sum.TargetLanguage, sum.EffectiveLanguage
			v.Health.AverageScore = sum.AverageScore
			for id, n := range sum.Failing {
				if c, ok := checks.ByID(id); ok {
					v.Health.TopFailing = append(v.Health.TopFailing, failing{ID: id, Name: c.Name, Count: n})
				}
			}
			sort.Slice(v.Health.TopFailing, func(i, j int) bool {
				a, b := v.Health.TopFailing[i], v.Health.TopFailing[j]
				return a.Count > b.Count || a.Count == b.Count && a.ID < b.ID
			})
			if len(v.Health.TopFailing) > 3 {
				v.Health.TopFailing = v.Health.TopFailing[:3]
			}
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"libraries": out})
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

// handleRescanItem reads one item from Plex again. A movie or a show is also
// looked up on TMDB and fanart.tv, a show with its seasons and episodes.
func (s *Server) handleRescanItem(w http.ResponseWriter, r *http.Request) {
	d, ok := s.editableItem(w, r)
	if !ok {
		return
	}
	var err error
	if d.Type == "movie" || d.Type == "show" {
		err = s.scanner.UpdateItem(r.Context(), d.LibraryKey, d.RatingKey)
	} else if err = s.scanner.RefreshItem(r.Context(), d.RatingKey); err == nil {
		s.recomputeItem(r, d.RatingKey)
	}
	switch {
	case errors.Is(err, scanner.ErrRunning):
		writeError(w, http.StatusConflict, "a scan is running: it will read this item too")
	case errors.Is(err, auth.ErrNoServer):
		writeError(w, http.StatusConflict, err.Error())
	case err != nil:
		slog.Warn("rescan item", "item", d.RatingKey, "err", err)
		writeError(w, http.StatusBadGateway, "could not read the item from Plex")
	default:
		s.handleItemDetail(w, r)
	}
}
