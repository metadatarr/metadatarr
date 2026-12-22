package server

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/metadatarr/metadatarr/internal/checks"
)

// Keeping a text out of the library language on purpose (#285, storyboard 24):
// Metadatarr only, nothing is written to Plex.

// handleKeepText keeps (PUT) the item's current title or summary, or checks it
// again (DELETE), and answers with the item.
func (s *Server) handleKeepText(w http.ResponseWriter, r *http.Request) {
	key, field := r.PathValue("key"), r.PathValue("field")
	if _, ok := checks.KeptFields[field]; !ok {
		writeError(w, http.StatusBadRequest, "only a title or a summary can be kept")
		return
	}
	var err error
	if r.Method == http.MethodPut {
		err = s.checks.Keep(r.Context(), key, field)
	} else {
		err = s.checks.Unkeep(r.Context(), key, field)
	}
	if err != nil {
		writeKeepError(w, err)
		return
	}
	s.handleItemDetail(w, r)
}

func writeKeepError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, checks.ErrItemNotFound):
		writeError(w, http.StatusNotFound, "item not found")
	case errors.Is(err, checks.ErrNotFailing):
		writeError(w, http.StatusConflict, err.Error())
	default:
		slog.Error("keep text", "err", err)
		writeError(w, http.StatusInternalServerError, "could not save the choice")
	}
}

type keptRow struct {
	Key   string `json:"rating_key"`
	Field string `json:"field"`
}

// handleKeepTexts is the list's "Keep these texts as they are…". Body:
// {"keys": ["…"]} keeps every failing title and summary of those items and
// answers {"rows": [{"rating_key", "field"}]}; {"rows": […]} undoes it.
func (s *Server) handleKeepTexts(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	var body struct {
		Keys []string  `json:"keys"`
		Rows []keptRow `json:"rows"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || (len(body.Keys) == 0) == (len(body.Rows) == 0) ||
		len(body.Keys) > 1000 || len(body.Rows) > 2000 {
		writeError(w, http.StatusBadRequest, `body must be {"keys": ["…"]} (1 to 1000) or {"rows": [{"rating_key", "field"}]}`)
		return
	}
	ctx := r.Context()
	for _, row := range body.Rows {
		if err := s.checks.Unkeep(ctx, row.Key, row.Field); err != nil {
			writeKeepError(w, err)
			return
		}
	}
	done := []keptRow{}
	for _, k := range body.Keys {
		d, err := s.checks.Detail(ctx, k)
		if err != nil {
			continue // gone since the list was read
		}
		for _, field := range checks.FailingTexts(d) {
			if err := s.checks.Keep(ctx, k, field); err != nil {
				writeKeepError(w, err)
				return
			}
			done = append(done, keptRow{k, field})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"rows": done})
}
