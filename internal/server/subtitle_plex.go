package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"

	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// "Plex sync" (#114): a track re-timed by Plex from its voice-activity
// analysis, offered next to our alignment on the tracks Plex can re-time
// (canAutoSync: external tracks, once the analysis has run). It only reads.

// plexSync reads one of the item's tracks as is and re-timed by Plex.
func (st *studio) plexSync(ctx context.Context, id int) (orig, synced []byte, _ *apiError) {
	m, err := st.pms.Item(ctx, st.item.RatingKey)
	if err != nil {
		slog.Warn("subtitle streams", "item", st.item.RatingKey, "err", err)
		return nil, nil, &apiError{http.StatusBadGateway, "could not read the item from Plex"}
	}
	if !slices.ContainsFunc(m.Media, func(x plex.Media) bool { return x.HasVoiceActivity }) {
		return nil, nil, &apiError{http.StatusConflict, "Plex has not analysed this item's voice activity yet"}
	}
	if !slices.ContainsFunc(subtitleStreams(m), func(x subtitleStream) bool { return x.ID == id && x.CanAutoSync }) {
		return nil, nil, &apiError{http.StatusBadRequest, "Plex can't re-time this track (only external text tracks, once analysed)"}
	}
	if orig, err = st.pms.SubtitleText(ctx, id); err == nil {
		synced, err = st.pms.AutoSyncedSubtitle(ctx, id)
	}
	if err != nil {
		slog.Warn("plex sync subtitle", "item", st.item.RatingKey, "stream", id, "err", err)
		return nil, nil, &apiError{http.StatusBadGateway, "Plex could not serve the subtitle track"}
	}
	return orig, synced, nil
}

// plexSyncSmall is the largest shift (ms) Plex can make to a track that
// still counts as in sync: one of its 0.5 s steps.
const plexSyncSmall = 500

// plexSyncVerdict reads Plex's re-timing of track id when there is no
// reference (#73): Plex applies one constant shift, and returns a track it
// finds no match for unchanged (e.g. another film's). The track counts as in
// sync, and is validated, when Plex moved it by a small shift and its text
// names the film's characters.
func (s *Server) plexSyncVerdict(ctx context.Context, st *studio, lang string, id int, raw, synced []subtitles.Cue,
	changed bool) (names subtitles.NameMatch, shiftMS int, validated bool) {
	names = subtitles.CheckNames(s.characters(ctx, st.item), raw)
	if len(raw) > 0 && len(synced) == len(raw) {
		shiftMS = synced[0].Start - raw[0].Start
	}
	if changed && abs(shiftMS) <= plexSyncSmall && names.Verdict == subtitles.FilmRight {
		if err := s.subtitles.Validate(ctx, st.item.RatingKey, lang, id, "auto"); err != nil {
			slog.Error("validate subtitle", "item", st.item.RatingKey, "err", err)
		} else {
			validated = true
		}
	}
	return names, shiftMS, validated
}

func abs(n int) int { return max(n, -n) }

// handleValidateSubtitle marks the item's lang subtitle track as validated by
// hand (checked without a reference). Body: {"lang": "fr", "stream": 123}.
func (s *Server) handleValidateSubtitle(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var body struct {
		Lang   string `json:"lang"`
		Stream int    `json:"stream"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !langParam.MatchString(body.Lang) || body.Stream <= 0 {
		writeError(w, http.StatusBadRequest, `body must be {"lang": "fr", "stream": <stream id>}`)
		return
	}
	d, ok := s.editableItem(w, r)
	if !ok {
		return
	}
	if err := s.subtitles.Validate(r.Context(), d.RatingKey, body.Lang, body.Stream, "manual"); err != nil {
		slog.Error("validate subtitle", "item", d.RatingKey, "err", err)
		writeError(w, http.StatusInternalServerError, "could not store the validation")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"validated": body.Stream})
}

// handleAnalyseVoice asks Plex to run its voice-activity analysis on the item
// (a write, on the user's confirmed click; spec §8 "Plex sync"). Plex works in
// the background: the studio's refresh shows voice_activity once it is done.
func (s *Server) handleAnalyseVoice(w http.ResponseWriter, r *http.Request) {
	st, ok := s.openStudio(w, r)
	if !ok {
		return
	}
	if err := st.pms.AnalyseVoiceActivity(r.Context(), st.item.RatingKey); err != nil {
		slog.Warn("voice activity analysis", "item", st.item.RatingKey, "err", err)
		writeError(w, http.StatusBadGateway, "Plex refused to start the voice-activity analysis")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{})
}
