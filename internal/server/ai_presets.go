package server

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/checks"
)

// AI translation presets (#180, storyboard page 14): listed and edited in
// Settings, given to a show or a film on its page, used by its translations.
// Nothing here calls the AI endpoint or writes to Plex.

// presetOut is a preset with what it costs for a typical episode.
type presetOut struct {
	ai.Preset
	Estimate *ai.PresetEstimate `json:"estimate,omitempty"`
}

func (s *Server) presetsReady(w http.ResponseWriter) bool {
	if s.ai == nil {
		writeError(w, http.StatusConflict, "AI assist is not available")
		return false
	}
	return true
}

func (s *Server) handlePresets(w http.ResponseWriter, r *http.Request) {
	if !s.presetsReady(w) {
		return
	}
	ps, err := s.ai.Presets(r.Context())
	if err != nil {
		aiError(w, err)
		return
	}
	out := make([]presetOut, len(ps))
	for i, p := range ps {
		out[i].Preset = p
		if e, err := s.ai.EstimatePreset(r.Context(), p); err == nil {
			out[i].Estimate = &e
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"presets": out})
}

// decodePreset reads a preset body (name, is_default, steps, batch).
func decodePreset(w http.ResponseWriter, r *http.Request) (ai.Preset, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var p ai.Preset
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeError(w, http.StatusBadRequest, `body must be {"name": "…", "is_default": false, "steps": {"translate": {"model": "…", "reasoning": "none"}}, "batch": true}`)
		return p, false
	}
	return p, true
}

// jobPresetError answers an error resolving a translation's preset.
func jobPresetError(w http.ResponseWriter, err error) {
	if errors.Is(err, ai.ErrNoPreset) {
		writeError(w, http.StatusNotFound, "preset not found")
		return
	}
	aiError(w, err)
}

func presetError(w http.ResponseWriter, err error) {
	var se *ai.SetupError
	switch {
	case errors.Is(err, ai.ErrNoPreset):
		writeError(w, http.StatusNotFound, "preset not found")
	case errors.As(err, &se):
		writeError(w, http.StatusBadRequest, se.Msg)
	default:
		slog.Error("ai preset", "err", err)
		writeError(w, http.StatusInternalServerError, "could not save the preset")
	}
}

func (s *Server) handlePresetCreate(w http.ResponseWriter, r *http.Request) {
	if !s.presetsReady(w) {
		return
	}
	p, ok := decodePreset(w, r)
	if !ok {
		return
	}
	if err := s.ai.EnsurePresets(r.Context()); err != nil {
		aiError(w, err)
		return
	}
	p, err := s.ai.CreatePreset(r.Context(), p)
	if err != nil {
		presetError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"preset": p})
}

func presetID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "bad preset id")
		return 0, false
	}
	return id, true
}

func (s *Server) handlePresetUpdate(w http.ResponseWriter, r *http.Request) {
	if !s.presetsReady(w) {
		return
	}
	id, ok := presetID(w, r)
	if !ok {
		return
	}
	p, ok := decodePreset(w, r)
	if !ok {
		return
	}
	p.ID = id
	p, err := s.ai.UpdatePreset(r.Context(), p)
	if err != nil {
		presetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"preset": p})
}

func (s *Server) handlePresetDelete(w http.ResponseWriter, r *http.Request) {
	if !s.presetsReady(w) {
		return
	}
	id, ok := presetID(w, r)
	if !ok {
		return
	}
	if err := s.ai.DeletePreset(r.Context(), id); err != nil {
		presetError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// presetOwner is the item whose preset an item uses: an episode's or a
// season's show, else the item itself (a show or a film).
func presetOwner(d checks.ItemDetail) (key, title, typ string) {
	switch {
	case d.Show != nil:
		return d.Show.RatingKey, d.Show.Title, "show"
	case d.Type == "season" && d.Parent != nil:
		return d.Parent.RatingKey, d.Parent.Title, "show"
	}
	return d.RatingKey, d.Title, d.Type
}

// handleItemPreset answers the preset an item's translations use: its show's
// or its own, else the default (own_preset_id 0).
func (s *Server) handleItemPreset(w http.ResponseWriter, r *http.Request) {
	if !s.presetsReady(w) {
		return
	}
	d, err := s.checks.Detail(r.Context(), r.PathValue("key"))
	if errors.Is(err, checks.ErrItemNotFound) {
		writeError(w, http.StatusNotFound, "item not found")
		return
	}
	if err != nil {
		slog.Error("item preset: item detail", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the item")
		return
	}
	key, title, typ := presetOwner(d)
	p, own, err := s.ai.ItemPreset(r.Context(), key)
	if err != nil {
		aiError(w, err)
		return
	}
	out := map[string]any{"preset": p, "own_preset_id": 0, "owner": map[string]string{"rating_key": key, "title": title, "type": typ}}
	if own {
		out["own_preset_id"] = p.ID
	}
	if e, err := s.ai.EstimatePreset(r.Context(), p); err == nil {
		out["estimate"] = e
	}
	writeJSON(w, http.StatusOK, out)
}

// handleSetItemPreset gives a show or a film a preset: {"preset_id": 3}, 0 =
// back to the default.
func (s *Server) handleSetItemPreset(w http.ResponseWriter, r *http.Request) {
	if !s.presetsReady(w) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<10)
	var body struct {
		PresetID int64 `json:"preset_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.PresetID < 0 {
		writeError(w, http.StatusBadRequest, `body must be {"preset_id": 3}`)
		return
	}
	d, err := s.checks.Detail(r.Context(), r.PathValue("key"))
	if errors.Is(err, checks.ErrItemNotFound) {
		writeError(w, http.StatusNotFound, "item not found")
		return
	}
	if err != nil {
		slog.Error("set item preset: item detail", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the item")
		return
	}
	if d.Type != "show" && d.Type != "movie" {
		writeError(w, http.StatusBadRequest, "only a show or a film has a preset: an episode uses its show's")
		return
	}
	if err := s.ai.SetItemPreset(r.Context(), ai.PresetUse{RatingKey: d.RatingKey, Title: d.Title, Type: d.Type, PresetID: body.PresetID}); err != nil {
		presetError(w, err)
		return
	}
	s.handleItemPreset(w, r)
}
