package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/metadatarr/metadatarr/internal/auth"
	"github.com/metadatarr/metadatarr/internal/hardlink"
)

// Files without a hard link (#287, storyboard 25). Metadatarr only reads the
// files' information; nothing is written to the disk or to Plex.

// handleHardlinks says which library folders are in the container, with their
// counts. It reads the folders from Plex when the server answers.
func (s *Server) handleHardlinks(w http.ResponseWriter, r *http.Request) {
	if !s.hardlinks.Checking() {
		if err := s.hardlinks.Refresh(r.Context()); err != nil && !errors.Is(err, auth.ErrNoServer) {
			slog.Warn("media folders", "err", err) // the ones known from before are shown
		}
	}
	s.writeHardlinks(w, r)
}

func (s *Server) writeHardlinks(w http.ResponseWriter, r *http.Request) {
	st, err := s.hardlinks.Status(r.Context())
	if err != nil {
		slog.Error("hard link status", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the media files")
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// handleCheckHardlinks looks for the folders again and checks every file in
// the background.
func (s *Server) handleCheckHardlinks(w http.ResponseWriter, r *http.Request) {
	if err := s.hardlinks.Refresh(r.Context()); err != nil {
		if errors.Is(err, auth.ErrNoServer) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		slog.Warn("media folders", "err", err)
		writeError(w, http.StatusBadGateway, "could not read the libraries from Plex")
		return
	}
	s.hardlinks.Start(s.bg.Context(), s.bg.Go)
	s.writeHardlinks(w, r)
}

// handleCheckItemHardlinks checks one item's files again and answers with them.
func (s *Server) handleCheckItemHardlinks(w http.ResponseWriter, r *http.Request) {
	if err := s.hardlinks.CheckItems(r.Context(), []string{r.PathValue("key")}); err != nil {
		slog.Warn("check item files", "err", err)
		writeError(w, http.StatusBadGateway, "could not read the item from Plex")
		return
	}
	files, err := s.itemLinks(r.Context(), r.PathValue("key"))
	if err != nil {
		slog.Error("item files", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the files")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"links": files})
}

// itemLinks are a movie's or an episode's checked files.
func (s *Server) itemLinks(ctx context.Context, key string) ([]hardlink.File, error) {
	files, err := s.hardlinks.Files(ctx, key)
	if err != nil {
		return nil, err
	}
	return files, s.hardlinks.MissingFolders(ctx, files)
}

// handleIgnoreHardlinks is "No link needed" and its undo. Body:
// {"keys": ["…"]} takes every file without a hard link of those items and
// answers {"rows": [{"rating_key", "path"}]}; {"rows": […], "ignore": false}
// flags those again.
func (s *Server) handleIgnoreHardlinks(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	var body struct {
		Keys   []string       `json:"keys"`
		Rows   []hardlink.Row `json:"rows"`
		Ignore bool           `json:"ignore"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || (len(body.Keys) == 0) == (len(body.Rows) == 0) ||
		(len(body.Keys) > 0 && !body.Ignore) || len(body.Keys) > 10000 || len(body.Rows) > 20000 {
		writeError(w, http.StatusBadRequest, `body must be {"keys": ["…"], "ignore": true} or {"rows": [{"rating_key", "path"}], "ignore": false}`)
		return
	}
	ctx := r.Context()
	rows := body.Rows
	var err error
	if len(body.Keys) > 0 {
		rows, err = s.hardlinks.Rows(ctx, body.Keys)
	}
	if err == nil {
		err = s.hardlinks.Ignore(ctx, rows, body.Ignore)
	}
	if err != nil {
		slog.Error("no link needed", "err", err)
		writeError(w, http.StatusInternalServerError, "could not save the choice")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rows": rows})
}
