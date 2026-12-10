package server

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/metadatarr/metadatarr/internal/plex"
)

// handleDeleteExternalSubtitles deletes the external subtitle tracks of the
// selected items from Plex (#115, storyboard 03b): a Plex write, only after the
// list's confirmation. Body: {"keys": [...], "lang": "fr" (empty: every
// language), "dry_run": true}. A dry run only counts what would go. Embedded
// tracks are part of the media file and never touched.
func (s *Server) handleDeleteExternalSubtitles(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var body struct {
		Keys   []string `json:"keys"`
		Lang   string   `json:"lang"`
		DryRun bool     `json:"dry_run"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Keys) == 0 || len(body.Keys) > 500 ||
		(body.Lang != "" && !langParam.MatchString(body.Lang)) {
		writeError(w, http.StatusBadRequest, `body must be {"keys": ["…"] (1 to 500), "lang": "fr" or "", "dry_run": bool}`)
		return
	}
	ctx := r.Context()
	type failure struct {
		Key   string `json:"key"`
		Error string `json:"error"`
	}
	out := struct {
		Tracks  int       `json:"tracks"`
		Items   int       `json:"items"`
		Deleted int       `json:"deleted"`
		Failed  []failure `json:"failed"`
	}{Failed: []failure{}}
	for _, key := range body.Keys {
		d, err := s.checks.Detail(ctx, key)
		if err != nil || (d.Type != "movie" && d.Type != "episode") {
			out.Failed = append(out.Failed, failure{key, "not a movie or an episode of the library"})
			continue
		}
		st, err := s.newStudio(ctx, d)
		if err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		streams, err := st.streams(ctx)
		if err != nil {
			slog.Warn("subtitle streams", "item", key, "err", err)
			out.Failed = append(out.Failed, failure{key, "could not read the item from Plex"})
			continue
		}
		var ids []int
		for _, x := range streams {
			if x.Kind == "external" && (body.Lang == "" || x.Language == body.Lang) {
				ids = append(ids, x.ID)
			}
		}
		if len(ids) == 0 {
			continue
		}
		out.Tracks += len(ids)
		out.Items++
		if body.DryRun {
			continue
		}
		deleted := 0
		for _, id := range ids {
			var he *plex.HTTPError
			if err := st.pms.DeleteStream(ctx, id); err != nil && (!errors.As(err, &he) || he.Status != http.StatusNotFound) {
				slog.Warn("delete subtitle stream", "item", key, "stream", id, "err", err)
				msg := "Plex refused the delete"
				if ae, ok := errors.AsType[*apiError](deleteStreamError(err)); ok {
					msg = ae.msg
				}
				out.Failed = append(out.Failed, failure{key, msg})
				break
			}
			deleted++
		}
		out.Deleted += deleted
		if deleted > 0 {
			if err := s.scanner.RefreshItem(ctx, key); err != nil {
				slog.Warn("refresh item after subtitle delete", "item", key, "err", err)
			}
			if err := s.checks.RecomputeItems(ctx, []string{key}); err != nil {
				slog.Error("recompute item checks", "item", key, "err", err)
			}
			after, err := st.streams(ctx)
			if err != nil {
				slog.Warn("re-read item after subtitle delete", "item", key, "err", err)
			}
			s.remeasureSync(ctx, st, after)
		}
	}
	writeJSON(w, http.StatusOK, out)
}
