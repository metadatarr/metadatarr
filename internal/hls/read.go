package hls

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
)

// Source is a transcode session's files, by path under
// /video/:/transcode/universal/ ("" is the master playlist).
type Source interface {
	Master(ctx context.Context) ([]byte, error)
	File(ctx context.Context, rel string) ([]byte, error)
}

const universal = "/video/:/transcode/universal/"

// resolve turns a playlist URI into a path under the transcoder's root, base
// being the path of the playlist that wrote it.
func resolve(base, uri string) string {
	uri, _, _ = strings.Cut(uri, "?")
	if rest, ok := strings.CutPrefix(uri, universal); ok {
		return rest
	}
	return path.Join(path.Dir(base), uri)
}

// Chunk is a stretch of the audio: whole segments From to To (exclusive)
// followed by Tail more segments of overlap, so a word the cut falls in is
// heard whole. Start is where segment From begins, in seconds of the video.
type Chunk struct {
	From, To int
	Start    float64
	Tail     float64 // seconds of overlap after the chunk's own end
	Audio    Audio
}

// End is the end of the chunk's own stretch, in seconds of the video.
func (c Chunk) End(seg float64) float64 { return float64(c.To) * seg }

// Reader cuts a session's audio into chunks of Segs segments.
type Reader struct {
	Src  Source
	Segs int // segments per chunk (default 37: about 5 minutes of 8 s)
	// Total is set once Read has the playlist: the seconds of audio and the
	// seconds one segment lasts.
	Total, Segment float64
}

// Read fetches the segments one after the other and calls fn with each chunk
// as soon as its segments are read; fn may keep the chunk. Total and Segment
// are set before the first call.
func (r *Reader) Read(ctx context.Context, fn func(Chunk) error) error {
	if r.Segs <= 0 {
		r.Segs = 37
	}
	master, err := r.Src.Master(ctx)
	if err != nil {
		return err
	}
	mpl := ParsePlaylist(master)
	rel := "start.m3u8"
	body := master
	if len(mpl.Variants) > 0 {
		rel = resolve("start.m3u8", mpl.Variants[0])
		if body, err = r.Src.File(ctx, rel); err != nil {
			return err
		}
	}
	pl := ParsePlaylist(body)
	if len(pl.Segments) == 0 {
		return errors.New("the Plex stream has no segments")
	}
	r.Segment = pl.Target
	if r.Segment <= 0 {
		r.Segment = pl.Segments[0].Duration
	}
	r.Total = r.Segment * float64(len(pl.Segments))
	n := len(pl.Segments)
	audio := make([]Audio, n)
	read := func(i int) error {
		data, err := r.Src.File(ctx, resolve(rel, pl.Segments[i].URI))
		if err != nil {
			return fmt.Errorf("segment %d: %w", i+1, err)
		}
		a, err := DemuxAudio(data)
		if err != nil {
			return fmt.Errorf("segment %d: %w", i+1, err)
		}
		audio[i] = a
		return nil
	}
	for from := 0; from < n; from += r.Segs {
		to := min(from+r.Segs, n)
		tail := min(to+1, n)
		for i := max(from, 0); i < tail; i++ {
			if audio[i].Data == nil {
				if err := read(i); err != nil {
					return err
				}
			}
		}
		var buf bytes.Buffer
		var format Format
		for i := from; i < tail; i++ {
			if audio[i].Format != "" {
				format = audio[i].Format
			}
			buf.Write(audio[i].Data)
		}
		c := Chunk{From: from, To: to, Start: float64(from) * r.Segment, Tail: float64(tail-to) * r.Segment,
			Audio: Audio{Format: format, Data: buf.Bytes()}}
		for i := from; i < to; i++ { // the tail segment is the next chunk's first: kept
			audio[i] = Audio{}
		}
		if err := fn(c); err != nil {
			return err
		}
	}
	return nil
}
