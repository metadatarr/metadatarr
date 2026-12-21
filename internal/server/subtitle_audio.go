package server

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/checks"
	"github.com/metadatarr/metadatarr/internal/hls"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// Subtitles from the audio (#239, spec specs/239-subtitles-from-audio): one
// item at a time (a movie or an episode, never a list batch). The audio is
// read through Plex's transcoder (nothing in the library changes: the audio
// stream is a parameter of the transcode request, Plex's selection stays),
// heard by a speech-to-text model, corrected with the work's context, then
// translated by today's pipeline. The Plex write is the same as a translation
// started with auto_write: after the plan's Start, a subtitle scoring the
// minimum goes to Plex, the rest waits in review.

// aiAudioPrefix starts the source of a draft made from the audio.
const aiAudioPrefix = "AI from the audio"

// aiDraftSource says whether a draft's source is an AI one (named "(AI)" in Plex).
func aiDraftSource(src string) bool {
	return strings.HasPrefix(src, aiSourcePrefix) || strings.HasPrefix(src, aiAudioPrefix)
}

// audioTrack is an audio stream of an item's version, for the plan.
type audioTrack struct {
	ID       int    `json:"id"`
	Language string `json:"language"`
	Title    string `json:"title"`
	Codec    string `json:"codec"`
	Channels int    `json:"channels"`
	Selected bool   `json:"selected"`
	Default  bool   `json:"default"` // the one the plan picks
}

// audioOf lists the audio streams of the version (media index) of an item and
// its length in seconds.
func audioOf(m plex.Metadata, version int) (tracks []audioTrack, seconds float64, media plex.Media, ok bool) {
	if version < 0 || version >= len(m.Media) {
		return nil, 0, plex.Media{}, false
	}
	media = m.Media[version]
	for _, part := range media.Part {
		for _, x := range part.Stream {
			if x.StreamType != 2 {
				continue
			}
			lang := checks.NormLang(x.LanguageTag)
			if lang == "" {
				lang = checks.NormLang(x.LanguageCode)
			}
			tracks = append(tracks, audioTrack{ID: x.ID, Language: lang, Title: cmp.Or(x.DisplayTitle, x.Title), Codec: x.Codec,
				Channels: x.Channels, Selected: x.Selected})
		}
		break // the first part: the transcoder reads the item from its start
	}
	return tracks, float64(media.Duration) / 1000, media, len(tracks) > 0 && media.Duration > 0
}

// pickAudio marks the plan's audio track: the one in the work's original
// language, else the one Plex plays, else the first.
func pickAudio(tracks []audioTrack, original string, want int) int {
	for _, t := range tracks {
		if want != 0 && t.ID == want {
			return t.ID
		}
	}
	if want == 0 {
		for _, t := range tracks {
			if original != "" && t.Language == original {
				return t.ID
			}
		}
		for _, t := range tracks {
			if t.Selected {
				return t.ID
			}
		}
	}
	if len(tracks) > 0 && want == 0 {
		return tracks[0].ID
	}
	return 0
}

// audioQuery is what the plan and the start read from the request.
type audioQuery struct {
	version, stream int
	outputs         []string
	preset          int64
}

// handleAudioEstimate prices a job made from the audio, with no AI request:
// GET …/subtitles/translate?source=audio&audio_stream=&version=&outputs=target,audio&preset=.
func (s *Server) handleAudioEstimate(w http.ResponseWriter, r *http.Request, st *studio) {
	q := r.URL.Query()
	version, err1 := strconv.Atoi(cmp.Or(q.Get("version"), "0"))
	stream, err2 := strconv.Atoi(cmp.Or(q.Get("audio_stream"), "0"))
	presetID, _ := strconv.ParseInt(q.Get("preset"), 10, 64)
	lang := cmp.Or(q.Get("lang"), st.item.TargetLanguage)
	if err1 != nil || err2 != nil || !langParam.MatchString(lang) {
		writeError(w, http.StatusBadRequest, "version and audio_stream must be whole numbers, lang a language code")
		return
	}
	if st.item.Type != "movie" && st.item.Type != "episode" {
		writeError(w, http.StatusBadRequest, "only a movie or an episode has audio")
		return
	}
	ctx := r.Context()
	m, err := st.pms.Item(ctx, st.item.RatingKey)
	if err != nil {
		writeError(w, http.StatusBadGateway, "could not read the item from Plex")
		return
	}
	tracks, seconds, _, ok := audioOf(m, version)
	if !ok {
		writeError(w, http.StatusConflict, "this version has no audio track Metadatarr can listen to")
		return
	}
	original := ""
	if st.item.TMDB != nil {
		original = checks.NormLang(st.item.TMDB.OriginalLanguage)
	}
	chosen := pickAudio(tracks, original, stream)
	if chosen == 0 {
		writeError(w, http.StatusBadRequest, "no such audio track")
		return
	}
	var track audioTrack
	for i := range tracks {
		tracks[i].Default = tracks[i].ID == pickAudio(tracks, original, 0)
		if tracks[i].ID == chosen {
			track = tracks[i]
		}
	}
	ps, err := s.itemPreset(ctx, st, presetID)
	if err != nil {
		jobPresetError(w, err)
		return
	}
	outputs := audioOutputs(q.Get("outputs"), track.Language, lang)
	in := s.audioInput(ctx, st, track, version, seconds, outputs, lang)
	e, err := s.ai.EstimateAudio(ctx, in, ps.steps)
	if err != nil {
		aiError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"estimate": e, "audio": map[string]any{"tracks": tracks, "stream": chosen, "language": track.Language,
		"original_language": original, "seconds": seconds, "version": version}, "outputs": outputs, "lang": lang,
		"same_language": track.Language == lang, "mode": ps.preset.Mode(),
		"preset": map[string]any{"id": ps.preset.ID, "name": ps.preset.Name, "own": ps.own, "chosen": ps.chosen, "steps": ps.steps, "owner": ps.owner}})
}

// audioOutputs reads ?outputs=: the subtitles to make. By default the library's
// language, and what is said when it is another language.
func audioOutputs(raw, audioLang, target string) []string {
	var out []string
	for _, o := range strings.Split(raw, ",") {
		if (o == ai.OutputTarget || o == ai.OutputAudio) && !slices.Contains(out, o) {
			out = append(out, o)
		}
	}
	if len(out) == 0 {
		out = []string{ai.OutputTarget}
		if audioLang != target {
			out = append(out, ai.OutputAudio)
		}
	}
	if audioLang == target { // one subtitle: what is said is the library's
		out = []string{ai.OutputTarget}
	}
	return out
}

// audioInput is the job input of a job made from the audio.
func (s *Server) audioInput(ctx context.Context, st *studio, track audioTrack, version int, seconds float64, outputs []string, lang string) ai.JobInput {
	in := ai.JobInput{Work: s.subtitleWork(ctx, st.item, 0, track.Language, lang), BibleKey: "item:" + st.item.RatingKey,
		Audio: &ai.AudioInput{Stream: track.ID, Media: version, Lang: track.Language, Seconds: seconds, Outputs: outputs}}
	if st.item.Show != nil {
		in.BibleKey = fmt.Sprintf("show:%s:season:%d", st.item.Show.RatingKey, st.item.SeasonIndex)
	}
	return in
}

// handleAudioStart starts the job. POST …/subtitles/translate with
// {"source": "audio", "audio_stream": 3, "version": 0, "outputs": ["target","audio"],
// "lang": "fr", "mode": "now|batch", "auto_write": true, "preset": 0}.
func (s *Server) handleAudioStart(w http.ResponseWriter, r *http.Request, st *studio, body audioBody) {
	ctx := r.Context()
	if st.item.Type != "movie" && st.item.Type != "episode" {
		writeError(w, http.StatusBadRequest, "only a movie or an episode has audio")
		return
	}
	m, err := st.pms.Item(ctx, st.item.RatingKey)
	if err != nil {
		writeError(w, http.StatusBadGateway, "could not read the item from Plex")
		return
	}
	tracks, seconds, _, ok := audioOf(m, body.Version)
	if !ok {
		writeError(w, http.StatusConflict, "this version has no audio track Metadatarr can listen to")
		return
	}
	original := ""
	if st.item.TMDB != nil {
		original = checks.NormLang(st.item.TMDB.OriginalLanguage)
	}
	chosen := pickAudio(tracks, original, body.AudioStream)
	if chosen == 0 {
		writeError(w, http.StatusBadRequest, "no such audio track")
		return
	}
	var track audioTrack
	for _, t := range tracks {
		if t.ID == chosen {
			track = t
		}
	}
	ps, err := s.itemPreset(ctx, st, body.Preset)
	if err != nil {
		jobPresetError(w, err)
		return
	}
	mode := cmp.Or(body.Mode, ps.preset.Mode())
	outputs := audioOutputs(strings.Join(body.Outputs, ","), track.Language, body.Lang)
	in := s.audioInput(ctx, st, track, body.Version, seconds, outputs, body.Lang)
	j, err := s.ai.CreateJob(ctx, ai.NewJob{Title: jobTitle(st.item), Mode: mode, Batch: body.Batch, Steps: ps.steps, Preset: ps.preset.Name,
		Input: in, Payload: jobPayload{Source: ai.SourceAudio, AutoWrite: body.AutoWrite, FilmMS: int(seconds * 1000)}})
	if err != nil {
		aiError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"job": j})
}

// audioBody is the part of the translate request that starts a job made from the audio.
type audioBody struct {
	Lang        string   `json:"lang"`
	Mode        string   `json:"mode"`
	AutoWrite   bool     `json:"auto_write"`
	Batch       string   `json:"batch"`
	Preset      int64    `json:"preset"`
	AudioStream int      `json:"audio_stream"`
	Version     int      `json:"version"`
	Outputs     []string `json:"outputs"`
}

// ---- reading the audio ----

// plexSource serves a transcode session's files to the HLS reader.
type plexSource struct {
	pms    *plex.PMS
	master []byte
}

func (p plexSource) Master(context.Context) ([]byte, error) { return p.master, nil }

func (p plexSource) File(ctx context.Context, rel string) ([]byte, error) {
	var lastErr error
	for attempt := range 3 { // a segment Plex has not made yet may answer once with an error
		resp, err := p.pms.TranscodeFile(ctx, rel)
		if err == nil {
			data, rerr := io.ReadAll(io.LimitReader(resp.Body, 256<<20))
			_ = resp.Body.Close()
			if rerr == nil {
				return data, nil
			}
			err = rerr
		}
		lastErr = err
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Duration(attempt+1) * 2 * time.Second):
		}
	}
	return nil, lastErr
}

// readAudio reads a job's audio through Plex's transcoder, chunk by chunk
// (ai.Service.Audio). One transcode session, stopped at the end; the item's
// audio selection in Plex is not touched.
func (s *Server) readAudio(ctx context.Context, j ai.Job, fn func(ai.AudioChunk) error) error {
	pms, err := s.auth.ServerClient(ctx)
	if err != nil {
		return err
	}
	a := j.Input.Audio
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	session := "mdr-audio-" + hex.EncodeToString(b)
	defer stopClips(context.WithoutCancel(ctx), pms, []string{session})
	resp, err := pms.AudioPlaylist(ctx, j.RatingKey, a.Media, a.Stream, session)
	if he := (*plex.HTTPError)(nil); errors.As(err, &he) && he.Status == http.StatusBadRequest {
		// As Plex Web does: ask for the decision, then start again once.
		if derr := pms.ClipDecision(ctx, j.RatingKey, a.Media, 0, session); derr == nil {
			resp, err = pms.AudioPlaylist(ctx, j.RatingKey, a.Media, a.Stream, session)
		}
	}
	if err != nil {
		return fmt.Errorf("Plex could not stream the audio: %w", err)
	}
	master, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	if err != nil {
		return errors.New("Plex's stream stopped")
	}
	rd := &hls.Reader{Src: plexSource{pms: pms, master: master}}
	return rd.Read(ctx, func(c hls.Chunk) error {
		if len(c.Audio.Data) == 0 {
			return nil // an empty stretch: nothing to hear
		}
		if c.Audio.Format == "" {
			return errors.New("the audio is neither MP3 nor AAC")
		}
		return fn(ai.AudioChunk{Index: c.From / rd.Segs, Offset: c.Start, From: c.Start, To: c.End(rd.Segment),
			Format: string(c.Audio.Format), Data: c.Audio.Data})
	})
}

// ---- the drafts of a finished job ----

// audioDrafts makes the drafts of a finished job made from the audio: what is
// said (in the audio's language) and, when the job translated, the subtitle in
// the library's language. The job's own draft is the library-language one (what
// is said when both are the same language).
func (s *Server) audioDrafts(ctx context.Context, j ai.Job, p jobPayload) (string, string, error) {
	a := j.Input.Audio
	if len(a.Heard) == 0 {
		return "", "", fmt.Errorf("job %d heard nothing", j.ID)
	}
	heard := make([]subtitles.Cue, len(a.Heard))
	for i, c := range a.Heard {
		heard[i] = subtitles.Cue{Start: c.Start, End: c.End, Text: c.Text}
	}
	models := []string{j.Steps[ai.StepListen].Model}
	if m := j.Steps[ai.StepCorrect].Model; m != "" {
		models = append(models, m)
	}
	translated := a.Lang != j.Lang && a.Wants(ai.OutputTarget) && len(j.Texts) == len(heard)
	var notes []string
	var ids []string
	var main string
	mk := func(lang string, cues, ref []subtitles.Cue, extra []string) (subtitles.Draft, error) {
		src := fmt.Sprintf("%s (%s) of audio stream #%d, job #%d", aiAudioPrefix, strings.Join(append(slices.Clone(models), extra...), ", "), a.Stream, j.ID)
		d := subtitles.Draft{RatingKey: j.RatingKey, Lang: lang, Source: src, Reference: ref, Raw: slices.Clone(cues), Cues: slices.Clone(cues),
			FilmMS: p.FilmMS, Fit: subtitles.Fit{Ratio: 1, Segments: []subtitles.Segment{}}}
		err := s.subtitles.Create(ctx, &d)
		d.AIScore = -1
		return d, err
	}
	var drafts []subtitles.Draft
	if a.Wants(ai.OutputAudio) || (a.Wants(ai.OutputTarget) && !translated) {
		lang := a.Lang
		if !translated {
			lang = j.Lang // the same language: it is the library's subtitle
		}
		d, err := mk(lang, heard, nil, nil)
		if err != nil {
			return "", "", err
		}
		drafts = append(drafts, d)
	}
	if translated {
		out := slices.Clone(heard)
		for i := range out {
			out[i].Text = j.Texts[i]
		}
		var extra []string
		for _, st := range []string{ai.StepTranslate, ai.StepReview, ai.StepEscalate} {
			if m := j.Steps[st].Model; m != "" && !slices.Contains(models, m) && !slices.Contains(extra, m) {
				extra = append(extra, m)
			}
		}
		d, err := mk(j.Lang, out, heard, extra)
		if err != nil {
			return "", "", err
		}
		drafts = append(drafts, d)
	}
	for i := range drafts {
		d := &drafts[i]
		note := s.scoreAudioDraft(ctx, j, d)
		if p.AutoWrite {
			if n := s.autoWriteTranslation(ctx, j, d, note); n != "" {
				note = n
			}
		}
		notes = append(notes, fmt.Sprintf("%s: %s", d.Lang, note))
		ids = append(ids, d.ID)
		if d.Lang == j.Lang {
			main = d.ID
		}
	}
	return cmp.Or(main, ids[0]), strings.Join(notes, "; "), nil
}

// scoreAudioDraft gives a draft made from the audio its AI checks score
// (spec FR-008): the timing part is the share of lines no speech check
// flagged and the correction did not have to fix; the AI part is the AI
// check's confidence: whether the lines read as this work's dialogue (what
// is said) or say what the transcript says (the translation). One formula, as
// the other downloads and translations: their mean, "partial" capped below the minimum.
func (s *Server) scoreAudioDraft(ctx context.Context, j ai.Job, d *subtitles.Draft) string {
	if s.ai == nil {
		return ""
	}
	timing := ai.TimingShare(j.Input.Audio.Heard)
	var v ai.Verdict
	var err error
	if len(d.Reference) > 0 { // the translation, against what was said
		item, derr := s.checks.Detail(ctx, j.RatingKey)
		if derr != nil {
			return "AI checks: could not read the item"
		}
		st, serr := s.newStudio(ctx, item)
		if serr != nil {
			return "AI checks: could not read the item's subtitles"
		}
		v, err = s.aiCheckOf(ctx, st, *d)
	} else {
		v, err = s.ai.CheckDialogue(ctx, j.Input.Work, d.Lang, dialogueSample(d.Cues))
	}
	if err != nil {
		slog.Warn("AI checks of a subtitle from the audio", "item", j.RatingKey, "job", j.ID, "err", err)
		return "AI checks failed: " + err.Error()
	}
	score := subtitles.AIChecksScore(timing, v.Kind, v.Confidence)
	if err := s.subtitles.SetAIScore(ctx, d, score); err != nil {
		slog.Error("store AI score", "item", j.RatingKey, "err", err)
	}
	return fmt.Sprintf("AI checks %d (%s, timing %d %%)", score, v.Kind, timing)
}

// dialogueSample takes 10 consecutive lines with letters around 15 %, 50 % and
// 85 % of the subtitle, for the AI check.
func dialogueSample(cues []subtitles.Cue) []string {
	var idx []int
	for i, c := range cues {
		if strings.ContainsFunc(c.Text, func(r rune) bool { return r > 64 }) {
			idx = append(idx, i)
		}
	}
	var out []string
	seen := map[int]bool{}
	for _, f := range []float64{0.15, 0.5, 0.85} {
		from := max(0, min(int(float64(len(idx))*f)-5, len(idx)-10))
		for _, k := range idx[from:min(len(idx), from+10)] {
			if !seen[k] {
				seen[k] = true
				out = append(out, cues[k].Text)
			}
		}
	}
	return out
}

// audioReview is what the review of a draft made from the audio adds (storyboard
// 19d): each line as heard, as corrected and why, and the lines dropped.
type audioReview struct {
	Heard []audioHeard `json:"heard"`
	// Dropped are the lines the correction took out.
	Dropped []audioDropped `json:"dropped"`
	Model   string         `json:"listen_model"`
	Timing  int            `json:"timing"`
	// Lang is the language of what is said.
	Lang string `json:"lang"`
	// Flags are the speech checks that doubted a line (cue index, by the final cues).
	Flags []audioFlag `json:"flags"`
}

type audioHeard struct {
	Cue       int    `json:"cue"`
	Heard     string `json:"heard"`
	Corrected string `json:"corrected"`
	Why       string `json:"why"`
}

type audioDropped struct {
	Start int    `json:"start"`
	End   int    `json:"end"`
	Text  string `json:"text"`
}

type audioFlag struct {
	Cue    int      `json:"cue"`
	Issues []string `json:"issues"`
}

func reviewOfAudio(j ai.Job) *audioReview {
	a := j.Input.Audio
	if a == nil {
		return nil
	}
	out := &audioReview{Heard: []audioHeard{}, Dropped: []audioDropped{}, Flags: []audioFlag{}, Model: j.Steps[ai.StepListen].Model,
		Timing: ai.TimingShare(a.Heard), Lang: a.Lang}
	for i, c := range a.Heard {
		if c.Heard != "" {
			out.Heard = append(out.Heard, audioHeard{Cue: i, Heard: c.Heard, Corrected: c.Text, Why: c.Why})
		}
		if len(c.Flags) > 0 {
			out.Flags = append(out.Flags, audioFlag{Cue: i, Issues: c.Flags})
		}
	}
	for _, c := range a.Dropped {
		out.Dropped = append(out.Dropped, audioDropped{Start: c.Start, End: c.End, Text: c.Text})
	}
	return out
}

// handleListenModels lists the speech-to-text models of the endpoint with their
// price per hour of audio (the preset editor's Listen picker).
func (s *Server) handleListenModels(w http.ResponseWriter, r *http.Request) {
	if s.ai == nil {
		writeError(w, http.StatusConflict, "AI assist is not available")
		return
	}
	models, err := s.ai.TranscriptionModels(r.Context())
	if err != nil {
		aiError(w, err)
		return
	}
	type row struct {
		ID      string  `json:"id"`
		Name    string  `json:"name"`
		PerHour float64 `json:"per_hour"` // USD per hour of audio, -1 when not priced by the second
	}
	out := []row{}
	for _, m := range models {
		per := -1.0
		if v, err := strconv.ParseFloat(m.Pricing.Prompt, 64); err == nil {
			per = v * 3600
		}
		out = append(out, row{ID: m.ID, Name: m.Name, PerHour: per})
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": out})
}
