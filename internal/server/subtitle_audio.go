package server

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// Audio spot-check (#75): a subtitle without a reference is checked against a
// few clips of the film's audio, served by Plex's transcoder (audio only, the
// video copied). Run by the batch, a Re-check and after a save, never by the
// background measure, and not while Plex is playing something.

// errPlexBusy: Plex is playing something, the audio check waits.
var errPlexBusy = errors.New("plex is playing something")

// audioClips reads the item's spot-check clips, one at a time.
func (st *studio) audioClips(ctx context.Context) ([]subtitles.Clip, error) {
	m, err := st.pms.Item(ctx, st.item.RatingKey)
	if err != nil {
		return nil, err
	}
	dur := 0
	if len(m.Media) > 0 {
		dur = m.Media[0].Duration
	}
	offsets := subtitles.SpotOffsets(dur, rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())))
	if offsets == nil {
		return nil, errors.New("too short for an audio check")
	}
	clips := make([]subtitles.Clip, 0, len(offsets))
	for _, off := range offsets {
		if n, err := st.pms.Playing(ctx); err != nil {
			return nil, err
		} else if n > 0 {
			return nil, errPlexBusy
		}
		c, err := st.audioClip(ctx, off)
		if err != nil {
			return nil, err
		}
		clips = append(clips, c)
	}
	starts := make([]int, len(clips))
	for i, c := range clips {
		starts[i] = c.Start
	}
	slog.Info("audio clips", "item", st.item.RatingKey, "asked_ms", offsets, "got_ms", starts)
	return clips, nil
}

func (st *studio) audioClip(ctx context.Context, off int) (subtitles.Clip, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	body, err := st.pms.AudioClip(ctx, st.item.RatingKey, off)
	if err != nil {
		return subtitles.Clip{}, err
	}
	defer func() { _ = body.Close() }()
	c, err := subtitles.ReadAudio(ctx, body, subtitles.SpotLength)
	// shortcut: timestamps near 0 mean Plex restarted them at the offset (copyts ignored): the seek's
	// keyframe error then ends up in the shift; check on a real server which one Plex does.
	if err == nil && c.Start < off/2 {
		c.Start += off
	}
	return c, err
}

// audioScore is the spot-check confidence of cues, in % (-1: no clip had clear speech).
func audioScore(clips []subtitles.Clip, cues []subtitles.Cue) int {
	rs := make([]subtitles.SpotResult, 0, len(clips))
	for _, c := range clips {
		rs = append(rs, subtitles.Spot(c, cues))
	}
	score := subtitles.Confidence(rs)
	slog.Info("audio spot-check", "score", score, "clips", rs)
	return score
}

// waitAudioClips is audioClips for the batch: it waits while Plex plays something.
func (st *studio) waitAudioClips(ctx context.Context) ([]subtitles.Clip, error) {
	for {
		clips, err := st.audioClips(ctx)
		if !errors.Is(err, errPlexBusy) {
			return clips, err
		}
		if err := sleepCtx(ctx, time.Minute); err != nil {
			return nil, err
		}
	}
}

// audioSync scores c's track (no reference) on the audio: c becomes a check
// against the audio, or stays as it is when that can't be done.
func (s *Server) audioSync(ctx context.Context, st *studio, streams []subtitleStream, c *subtitles.SyncCheck) {
	data, apiErr := st.readTrackOf(ctx, streams, c.StreamID)
	if apiErr != nil {
		return
	}
	cues, err := subtitles.Parse(data)
	if err != nil {
		return
	}
	clips, err := st.audioClips(ctx)
	if err != nil {
		slog.Warn("audio spot-check", "item", st.item.RatingKey, "err", err)
		return
	}
	if score := audioScore(clips, cues); score >= 0 {
		c.Status, c.Fit, c.ReferenceKind, c.Score, c.AlignedScore = subtitles.SyncChecked, subtitles.FitAudio, subtitles.FitAudio, score, score
	}
}
