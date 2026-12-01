package server

import (
	"context"
	"log/slog"
	"net/http"
	"slices"

	"github.com/metadatarr/metadatarr/internal/plex"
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
