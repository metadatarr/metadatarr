package server

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/metadatarr/metadatarr/internal/checks"
	"github.com/metadatarr/metadatarr/internal/hardlink"
)

func (s *Server) handleListChecks(w http.ResponseWriter, r *http.Request) {
	list, err := s.checks.Checks(r.Context())
	if err != nil {
		slog.Error("list checks", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read checks")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"checks": list})
}

// handleConfigureChecks accepts {"<check id>": {"enabled": bool, "weight": int,
// "min_size": {"width": int, "height": int}}} (min_size: resolution checks
// only) and recomputes every item.
func (s *Server) handleConfigureChecks(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var changes map[string]checks.Update
	if err := json.NewDecoder(r.Body).Decode(&changes); err != nil || len(changes) == 0 {
		writeError(w, http.StatusBadRequest, `body must be {"<check id>": {"enabled": true, "weight": 2}, ...}`)
		return
	}
	if err := s.checks.Configure(r.Context(), changes); err != nil {
		if errors.Is(err, checks.ErrUnknownCheck) || errors.Is(err, checks.ErrInvalidWeight) ||
			errors.Is(err, checks.ErrInvalidMinSize) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		slog.Error("configure checks", "err", err)
		writeError(w, http.StatusInternalServerError, "could not save the checks")
		return
	}
	s.handleListChecks(w, r)
}

// handleItems lists every item of every library, for the Library page.
func (s *Server) handleItems(w http.ResponseWriter, r *http.Request) {
	items, err := s.checks.List(r.Context())
	if err != nil {
		slog.Error("list items", "err", err)
		writeError(w, http.StatusInternalServerError, "could not list items")
		return
	}
	// The files' hard links, only with the media folders in the container (#287).
	var links map[string]hardlink.Summary
	active, err := s.hardlinks.Active(r.Context())
	if err == nil && active {
		links, err = s.hardlinks.Summaries(r.Context())
	}
	if err != nil {
		slog.Error("list hard links", "err", err)
		writeError(w, http.StatusInternalServerError, "could not list items")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "hardlinks": links})
}

// handleTargetLanguage sets {"language": "fr"} ("" resets to the library's
// own language), recomputes the library and answers with the libraries.
func (s *Server) handleTargetLanguage(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<10)
	var body struct {
		Language *string `json:"language"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Language == nil {
		writeError(w, http.StatusBadRequest, `body must be {"language": "fr"} (or "" to reset)`)
		return
	}
	key := r.PathValue("key")
	err := s.checks.SetTargetLanguage(r.Context(), key, *body.Language)
	switch {
	case errors.Is(err, checks.ErrInvalidLanguage):
		writeError(w, http.StatusBadRequest, err.Error())
		return
	case errors.Is(err, checks.ErrLibraryNotFound):
		writeError(w, http.StatusNotFound, "library not found")
		return
	case err != nil:
		slog.Error("set target language", "err", err)
		writeError(w, http.StatusInternalServerError, "could not save the language")
		return
	}
	s.handleLibraries(w, r)
}

// recomputeItem refreshes the checks of an item (and its seasons) after a
// manual link change. Failures are logged: the link itself was saved.
func (s *Server) recomputeItem(r *http.Request, ratingKey string) {
	if err := s.checks.RecomputeItems(r.Context(), []string{ratingKey}); err != nil {
		slog.Error("recompute item checks", "item", ratingKey, "err", err)
	}
}

func (s *Server) handleItemDetail(w http.ResponseWriter, r *http.Request) {
	d, err := s.checks.Detail(r.Context(), r.PathValue("key"))
	switch {
	case errors.Is(err, checks.ErrItemNotFound):
		writeError(w, http.StatusNotFound, "item not found")
	case err != nil:
		slog.Error("item detail", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the item")
	default:
		writeJSON(w, http.StatusOK, map[string]any{"item": d})
	}
}
