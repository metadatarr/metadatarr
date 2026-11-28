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
