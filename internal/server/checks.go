package server

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/metadatarr/metadatarr/internal/checks"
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

// handleItems lists items with their TMDB link, score and failing checks.
// Query: library, type, link, failing (comma-separated), q, score (bucket),
// sort (title, score, -title, -score), limit, offset.
func (s *Server) handleItems(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := checks.Filter{
		Library: q.Get("library"), Type: q.Get("type"), Link: q.Get("link"),
		Query: q.Get("q"), Score: q.Get("score"), Sort: q.Get("sort"),
	}
	if v := q.Get("failing"); v != "" {
		f.Failing = strings.Split(v, ",")
	}
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	f.Offset, _ = strconv.Atoi(q.Get("offset"))
	items, total, err := s.checks.Items(r.Context(), f)
	switch {
	case errors.Is(err, checks.ErrInvalidFilter):
		writeError(w, http.StatusBadRequest, err.Error())
	case err != nil:
		slog.Error("list items", "err", err)
		writeError(w, http.StatusInternalServerError, "could not list items")
	default:
		writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
	}
}

func (s *Server) handleLibrarySummary(w http.ResponseWriter, r *http.Request) {
	sum, err := s.checks.LibrarySummary(r.Context(), r.PathValue("key"))
	switch {
	case errors.Is(err, checks.ErrLibraryNotFound):
		writeError(w, http.StatusNotFound, "library not found")
	case err != nil:
		slog.Error("library summary", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the library summary")
	default:
		writeJSON(w, http.StatusOK, map[string]any{"summary": sum})
	}
}

// handleTargetLanguage sets {"language": "fr"} ("" resets to the library's
// own language) and recomputes the library.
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
	s.handleLibrarySummary(w, r)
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
