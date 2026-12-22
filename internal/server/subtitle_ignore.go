package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/metadatarr/metadatarr/internal/checks"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// Ignoring a show or a movie for subtitles (#195, storyboard 15): its rows get
// the state "ignored" and leave Subtitles to fix, the counts, Find subtitles,
// the AI check job, Re-check and the background sync measure. An episode
// follows its show. Metadatarr only: nothing is written to Plex.

// handleItemIgnore answers whether an item is ignored, and by which show or movie:
// {"ignored": bool, "ignored_at": "…", "by_show": bool, "owner": {rating_key, title, type}}.
func (s *Server) handleItemIgnore(w http.ResponseWriter, r *http.Request) {
	d, ok := s.ignoreItem(w, r)
	if !ok {
		return
	}
	s.writeItemIgnore(w, r.Context(), d)
}

// handleSetItemIgnore ignores (PUT) or stops ignoring (DELETE) a show or a movie.
func (s *Server) handleSetItemIgnore(w http.ResponseWriter, r *http.Request) {
	d, ok := s.ignoreItem(w, r)
	if !ok {
		return
	}
	if d.Type != "show" && d.Type != "movie" {
		writeError(w, http.StatusBadRequest, "only a show or a movie can be ignored: an episode follows its show")
		return
	}
	g := subtitles.Ignore{RatingKey: d.RatingKey, Title: d.Title, Type: d.Type}
	if err := s.subtitles.SetIgnore(r.Context(), g, r.Method == http.MethodPut); err != nil {
		slog.Error("set subtitle ignore", "err", err)
		writeError(w, http.StatusInternalServerError, "could not save the ignore")
		return
	}
	s.writeItemIgnore(w, r.Context(), d)
}

func (s *Server) ignoreItem(w http.ResponseWriter, r *http.Request) (checks.ItemDetail, bool) {
	d, err := s.checks.Detail(r.Context(), r.PathValue("key"))
	if errors.Is(err, checks.ErrItemNotFound) {
		writeError(w, http.StatusNotFound, "item not found")
		return d, false
	}
	if err != nil {
		slog.Error("subtitle ignore: item detail", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the item")
		return d, false
	}
	return d, true
}

func (s *Server) writeItemIgnore(w http.ResponseWriter, ctx context.Context, d checks.ItemDetail) {
	key, title, typ := presetOwner(d)
	ignores, err := s.subtitles.Ignores(ctx)
	if err != nil {
		slog.Error("subtitle ignores", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the ignores")
		return
	}
	g, ok := ignores[key]
	writeJSON(w, http.StatusOK, map[string]any{
		"ignored":    ok,
		"ignored_at": g.IgnoredAt,
		"by_show":    ok && key != d.RatingKey,
		"owner":      map[string]string{"rating_key": key, "title": title, "type": typ},
	})
}

// handleIgnoreSubtitles ignores, or stops ignoring, the shows and movies of the
// list's selection. Body: {"keys": ["…"], "ignore": true}; a key may be an
// episode or a season (its show is used). Answers {"changed": N}.
func (s *Server) handleIgnoreSubtitles(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	var body struct {
		Keys   []string `json:"keys"`
		Ignore *bool    `json:"ignore"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Keys) == 0 || len(body.Keys) > 5000 || body.Ignore == nil {
		writeError(w, http.StatusBadRequest, `body must be {"keys": ["…"], "ignore": true|false} (1 to 5000 keys)`)
		return
	}
	ctx := r.Context()
	done := map[string]bool{}
	for _, k := range body.Keys {
		d, err := s.checks.Detail(ctx, k)
		if err != nil {
			continue // gone since the list was read
		}
		key, title, typ := presetOwner(d)
		if done[key] || (typ != "show" && typ != "movie") {
			continue
		}
		done[key] = true
		if err := s.subtitles.SetIgnore(ctx, subtitles.Ignore{RatingKey: key, Title: title, Type: typ}, *body.Ignore); err != nil {
			slog.Error("set subtitle ignore", "err", err)
			writeError(w, http.StatusInternalServerError, "could not save the ignore")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"changed": len(done)})
}

// dropIgnored leaves out the keys of ignored rows (#195).
func (s *Server) dropIgnored(ctx context.Context, keys []string) []string {
	rows, _, err := s.subtitleOverview(ctx)
	if err != nil {
		return keys
	}
	ignored := map[string]bool{}
	for _, r := range rows {
		if r.State == subtitles.StateIgnored {
			ignored[r.RatingKey] = true
		}
	}
	out := keys[:0:0]
	for _, k := range keys {
		if !ignored[k] {
			out = append(out, k)
		}
	}
	return out
}
