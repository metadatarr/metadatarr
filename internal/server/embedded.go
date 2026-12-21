package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// Text subtitle tracks embedded in the media file (#110), read through
// Plex's part route: MP4 and indexed Matroska with Range reads, Matroska
// whose Cues don't list subtitles with one background read of the whole
// file. The cues are cached per part key (it holds the changestamp) and
// track position. It only reads.

// demuxable lists the containers whose text tracks can be read out.
var demuxable = map[string]bool{"mkv": true, "webm": true, "mp4": true, "m4v": true, "mov": true}

// fullReads runs the whole-file reads, one at a time.
type fullReads struct {
	mu   sync.Mutex
	jobs map[string]*fullRead // by part key
	one  chan struct{}
	bg   *Lifecycle
}

type fullRead struct {
	size int64
	done atomic.Int64
	err  error // set when it failed (under fullReads.mu)
}

func newFullReads(bg *Lifecycle) *fullReads {
	return &fullReads{jobs: map[string]*fullRead{}, one: make(chan struct{}, 1), bg: bg}
}

// percent is the progress of a running read of the part (-1: none).
func (f *fullReads) percent(partKey string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	if j, ok := f.jobs[partKey]; ok && j.err == nil && j.size > 0 {
		return int(j.done.Load() * 100 / j.size)
	}
	return -1
}

// start starts (or reports) the background read of a Matroska part; its
// cues land in the cache. A failed read is reported once, then retried.
func (f *fullReads) start(pms *plex.PMS, store *subtitles.Store, partKey string, size int64) *apiError {
	f.mu.Lock()
	defer f.mu.Unlock()
	if j, ok := f.jobs[partKey]; ok {
		if j.err != nil {
			delete(f.jobs, partKey)
			return &apiError{http.StatusBadGateway, "reading the whole file through Plex failed: try again"}
		}
		return pendingRead(j.done.Load(), size)
	}
	j := &fullRead{size: size}
	f.jobs[partKey] = j
	f.bg.Go(func() {
		select {
		case f.one <- struct{}{}:
		case <-f.bg.Context().Done():
			return
		}
		defer func() { <-f.one }()
		err := readWholePart(f.bg.Context(), pms, store, partKey, &j.done)
		f.mu.Lock()
		defer f.mu.Unlock()
		if err != nil {
			slog.Warn("read embedded subtitles from the whole file", "part", partKey, "err", err)
			j.err = err
		} else {
			delete(f.jobs, partKey)
		}
	})
	return pendingRead(0, size)
}

func readWholePart(ctx context.Context, pms *plex.PMS, store *subtitles.Store, partKey string, done *atomic.Int64) error {
	body, err := pms.OpenPart(ctx, partKey)
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	tracks, err := subtitles.ScanMKV(ctx, body, done.Store)
	if err != nil {
		return err
	}
	for index, cues := range tracks {
		if err := store.SaveEmbedded(ctx, partKey, index, cues); err != nil {
			return err
		}
	}
	return nil
}

func pendingRead(done, size int64) *apiError {
	return &apiError{http.StatusConflict, fmt.Sprintf("this file's index doesn't list its subtitles, so Plex is sending the whole file "+
		"(%.1f GB) to read them, in the background: %d %% done. Try again when it's finished.",
		float64(size)/1e9, done*100/max(size, 1))}
}

// readEmbedded returns an embedded text track as SRT.
func (st *studio) readEmbedded(ctx context.Context, x subtitleStream) ([]byte, *apiError) {
	store := st.srv.subtitles
	if isPGS(x) { // its text read by AI (#104), when it was
		if t, ok, err := store.ImageTextRead(ctx, x.partKey, x.index); err == nil && ok {
			return subtitles.FormatSRT(t.Cues()), nil
		}
	}
	cues, ok, err := store.Embedded(ctx, x.partKey, x.index)
	if err != nil {
		slog.Error("read embedded subtitle cache", "err", err)
	}
	if !ok {
		r := st.pms.PartReader(ctx, x.partKey, x.partSize)
		switch x.container {
		case "mkv", "webm":
			cues, err = subtitles.ReadMKV(ctx, r, x.index)
			if errors.Is(err, subtitles.ErrNotIndexed) && st.noWholeFile {
				return nil, &apiError{http.StatusConflict, "this file's index doesn't list its subtitles: reading them needs the whole file"}
			}
			if errors.Is(err, subtitles.ErrNotIndexed) {
				slog.Info("matroska cues don't index the subtitle track: reading the whole file", "part", x.partKey, "track", x.index)
				return nil, st.srv.reads.start(st.pms, store, x.partKey, x.partSize)
			}
		default:
			cues, err = subtitles.ReadMP4(ctx, r, x.partSize, x.index)
		}
		if err != nil {
			slog.Warn("read embedded subtitle track", "item", st.item.RatingKey, "part", x.partKey, "track", x.index, "err", err)
			return nil, &apiError{http.StatusBadGateway, "could not read the embedded subtitle track out of the file"}
		}
		if err := store.SaveEmbedded(ctx, x.partKey, x.index, cues); err != nil {
			slog.Error("cache embedded subtitle track", "err", err)
		}
	}
	if len(cues) == 0 {
		return nil, &apiError{http.StatusBadGateway, "the embedded subtitle track has no cues"}
	}
	return subtitles.FormatSRT(cues), nil
}
