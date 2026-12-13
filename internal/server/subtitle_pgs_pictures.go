package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// A PGS reference's caption pictures (#170): the studio's Reference column
// and the clip player show the caption as the film draws it, cut out of the
// file on demand (free, no AI, read-only for Plex). Only the stretch asked
// for is read, through the file's index; the pictures stay in memory.

const (
	pgsPictureAhead = 30_000 // ms read past the moment asked for: the clip player's next lines
	pgsPictureFiles = 8      // tracks kept in memory
)

type pgsPictureTrack struct {
	mu    sync.Mutex // one read at a time per track
	track *subtitles.PGSTrack
	err   error                  // the file can't give pictures
	caps  []subtitles.PGSCaption // sorted by start
	read  [][2]int               // the stretches read (ms)
	used  time.Time
}

type pgsPictures struct {
	mu     sync.Mutex
	tracks map[string]*pgsPictureTrack
}

// entry is the cache entry of a track, the least recently used one dropped
// past pgsPictureFiles.
func (p *pgsPictures) entry(key string) *pgsPictureTrack {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.tracks == nil {
		p.tracks = map[string]*pgsPictureTrack{}
	}
	t := p.tracks[key]
	if t == nil {
		if len(p.tracks) >= pgsPictureFiles {
			var old string
			for k, v := range p.tracks {
				if old == "" || v.used.Before(p.tracks[old].used) {
					old = k
				}
			}
			delete(p.tracks, old)
		}
		t = &pgsPictureTrack{}
		p.tracks[key] = t
	}
	t.used = time.Now()
	return t
}

// at answers the caption showing at ms, reading the stretch from there when
// it wasn't read yet. ok is false when no caption shows then.
func (t *pgsPictureTrack) at(ctx context.Context, st *studio, x subtitleStream, ms int) (subtitles.PGSCaption, bool, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	find := func() (subtitles.PGSCaption, bool) {
		i := slices.IndexFunc(t.caps, func(c subtitles.PGSCaption) bool { return c.Start <= ms && ms < c.End })
		if i < 0 {
			return subtitles.PGSCaption{}, false
		}
		return t.caps[i], true
	}
	if c, ok := find(); ok {
		return c, true, nil
	}
	if slices.ContainsFunc(t.read, func(r [2]int) bool { return r[0] <= ms && ms <= r[1] }) {
		return subtitles.PGSCaption{}, false, nil
	}
	r := st.pms.PartReader(ctx, x.partKey, x.partSize)
	if t.err != nil {
		return subtitles.PGSCaption{}, false, t.err
	}
	if t.track == nil {
		tr, err := subtitles.OpenPGS(r, x.index)
		if errors.Is(err, subtitles.ErrNotIndexed) || errors.Is(err, subtitles.ErrNotText) {
			t.err = err // the file won't change: kept
		}
		if err != nil {
			return subtitles.PGSCaption{}, false, err
		}
		t.track = tr
	}
	caps, err := t.track.Pictures(ctx, r, ms, ms+pgsPictureAhead)
	if err != nil {
		return subtitles.PGSCaption{}, false, err
	}
	for _, c := range caps {
		if !slices.ContainsFunc(t.caps, func(o subtitles.PGSCaption) bool { return o.Start == c.Start }) {
			t.caps = append(t.caps, c)
		}
	}
	slices.SortFunc(t.caps, func(a, b subtitles.PGSCaption) int { return a.Start - b.Start })
	t.read = append(t.read, [2]int{ms, ms + pgsPictureAhead})
	c, ok := find()
	return c, ok, nil
}

// handlePGSCaption serves the picture of the PGS caption showing at ?at= (ms)
// on track {stream}, as the film draws it (transparent PNG).
func (s *Server) handlePGSCaption(w http.ResponseWriter, r *http.Request) {
	st, ok := s.openStudio(w, r)
	if !ok {
		return
	}
	x, apiErr := st.pgsStream(r.Context(), r.PathValue("stream"))
	if apiErr != nil {
		writeError(w, apiErr.status, apiErr.msg)
		return
	}
	ms, err := strconv.Atoi(r.URL.Query().Get("at"))
	if err != nil || ms < 0 {
		writeError(w, http.StatusBadRequest, "at must be a time in milliseconds")
		return
	}
	c, ok, err := s.pgsPictures.entry(imageReadKey(x.partKey, x.index)).at(r.Context(), st, x, ms)
	switch {
	case errors.Is(err, subtitles.ErrNotIndexed):
		writeError(w, http.StatusUnprocessableEntity, "this file's index doesn't list the PGS captions, so their pictures can't be shown")
		return
	case err != nil:
		slog.Warn("PGS caption picture", "item", st.item.RatingKey, "stream", x.ID, "err", err)
		writeError(w, http.StatusBadGateway, "could not read the caption picture out of the file")
		return
	case !ok:
		writeError(w, http.StatusNotFound, "no caption shows at this time")
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	_, _ = w.Write(c.PNG)
}
