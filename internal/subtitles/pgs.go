package subtitles

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
)

// PGS image subtitles as a timing-only reference (#67): alignment and the
// sync score only use when lines are shown, and each PGS display set says
// that: its composition (PCS) either shows objects or clears the screen.
// No OCR: the cues carry ImageText.

// ImageText is the text of every cue read from an image subtitle track.
const ImageText = "[image subtitle]"

// TimingOnly tells whether cues come from an image track (no text to translate or compare).
func TimingOnly(cues []Cue) bool { return len(cues) > 0 && cues[0].Text == ImageText }

const (
	pgsCodec    = "S_HDMV/PGS"
	maxImageCue = 10_000 // ms: a caption never cleared ends there
	pgsHead     = 64     // bytes of a block enough for its PCS
)

type pgsEvent struct {
	at   int // ms
	show bool
}

// pgsShows reads a display set's first segment, its PCS: segment type 0x16,
// size (2), width, height (2+2), frame rate (1), composition number (2),
// state (1), palette update and id (1+1), then the number of objects.
func pgsShows(payload []byte) (show, ok bool) {
	if len(payload) < 14 || payload[0] != 0x16 {
		return false, false
	}
	return payload[13] > 0, true
}

// pgsCues turns show/clear events into cues: each shown caption lasts until
// the next event of its track (a clear or the next caption).
func pgsCues(ev []pgsEvent) []Cue {
	slices.SortStableFunc(ev, func(a, b pgsEvent) int { return a.at - b.at })
	ev = slices.Compact(ev)
	cues := []Cue{}
	for i, e := range ev {
		if !e.show {
			continue
		}
		end := e.at + maxImageCue
		if i+1 < len(ev) {
			end = min(end, ev[i+1].at)
		}
		if e.at >= 0 && end > e.at && end <= MaxTime {
			cues = append(cues, Cue{Start: e.at, End: end, Text: ImageText})
		}
	}
	return cues
}

// readPGS reads the indexed display sets of a PGS track: only the first
// bytes of each block (all of it when compressed), a few at a time.
func readPGS(ctx context.Context, r io.ReaderAt, seg int64, t mkvTrack, timescale int64, entries []cueEntry) ([]Cue, error) {
	var (
		mu       sync.Mutex
		firstErr error
		wg       sync.WaitGroup
		sem      = make(chan struct{}, 8)
		clusters = map[int64]bool{}
		ev       []pgsEvent
	)
	add := func(e []pgsEvent, err error) {
		mu.Lock()
		defer mu.Unlock()
		ev = append(ev, e...)
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	for _, e := range entries {
		if e.rel < 0 {
			if clusters[e.cluster] {
				continue
			}
			clusters[e.cluster] = true
		}
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			add(pgsEventAt(r, seg, t, timescale, e))
		}()
	}
	wg.Wait()
	if err := cmpErr(ctx.Err(), firstErr); err != nil {
		return nil, err
	}
	return pgsCues(ev), nil
}

func pgsEventAt(r io.ReaderAt, seg int64, t mkvTrack, timescale int64, e cueEntry) ([]pgsEvent, error) {
	cid, _, n, err := headerAt(r, seg+e.cluster)
	if err != nil || cid != idCluster {
		return nil, cmpErr(err, errors.New("mkv: Cue doesn't point at a Cluster"))
	}
	if e.rel < 0 { // no relative position: scan the whole cluster
		_, data, err := elementAt(r, seg+e.cluster)
		if err != nil {
			return nil, err
		}
		s := newScan(bytes.NewReader(data), nil)
		s.timescale, s.tracks = timescale, []mkvTrack{t}
		if err := s.run(context.Background()); err != nil {
			return nil, err
		}
		return s.pgs[t.number], nil
	}
	off := seg + e.cluster + int64(n) + e.rel
	id, size, hn, err := headerAt(r, off)
	if err != nil {
		return nil, err
	}
	off += int64(hn)
	if id == idBlockGroup { // its Block comes first
		if id, size, hn, err = headerAt(r, off); err != nil {
			return nil, err
		}
		off += int64(hn)
	}
	if id != idSimpleBlock && id != idBlock || size <= 0 || size > maxElement {
		return nil, fmt.Errorf("mkv: Cue points at element %x, not a block", id)
	}
	if !t.zlib && t.strip == nil {
		size = min(size, pgsHead) // a compressed block is decoded whole
	}
	data := make([]byte, size)
	if _, err := r.ReadAt(data, off); err != nil {
		return nil, err
	}
	_, _, payload, ok := block(data)
	if !ok {
		return nil, nil
	}
	if payload, err = t.decode(payload); err != nil {
		return nil, err
	}
	show, ok := pgsShows(payload)
	if !ok {
		return nil, nil
	}
	return []pgsEvent{{at: int(e.time * timescale / 1e6), show: show}}, nil // CueTime is the block's absolute timestamp
}
