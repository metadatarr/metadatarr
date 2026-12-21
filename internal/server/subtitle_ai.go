package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/checks"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// AI in the subtitle studio (#20): a reference track translated into the
// target language (an estimate first, then the translation on a click), and
// a match check of a draft. Both only call the AI endpoint, on a click.

// aiSourcePrefix starts the source of an AI-translated draft; such a draft is
// labelled "(AI)" in the name it is saved to Plex with.
const aiSourcePrefix = "AI translation"

// aiStudio opens the studio for an AI route: 409 when AI assist is off.
func (s *Server) aiStudio(w http.ResponseWriter, r *http.Request) (*studio, bool) {
	if s.ai == nil {
		writeError(w, http.StatusConflict, "AI assist is not available")
		return nil, false
	}
	return s.openStudio(w, r)
}

// subtitleWork is what the model is told about the item: no token, no Plex URL.
func (s *Server) subtitleWork(ctx context.Context, d checks.ItemDetail, refID int, refLang, lang string) ai.SubtitleWork {
	wk := ai.SubtitleWork{RatingKey: d.RatingKey, ReferenceID: refID, Type: d.Type, Title: d.Title, Year: d.Year,
		Season: d.SeasonIndex, Episode: d.EpisodeIndex, Synopsis: d.Summary, SourceLang: refLang, TargetLang: lang}
	if d.Show != nil {
		wk.ShowTitle = d.Show.Title
	}
	if d.TMDB != nil {
		wk.Year = cmp.Or(wk.Year, d.TMDB.Year)
		for _, tr := range d.TMDB.Translations { // no Plex summary: TMDB's, English first
			if d.Summary == "" && tr.Overview != "" && (wk.Synopsis == "" || tr.Language == "en") {
				wk.Synopsis = tr.Overview
			}
		}
	}
	wk.Characters = s.characters(ctx, d)
	return wk
}

// characters returns a movie's main character names, or the show's (an
// episode or season links to the show's TMDB id); none when it isn't linked.
func (s *Server) characters(ctx context.Context, d checks.ItemDetail) []string {
	if d.Link.Status != "linked" || d.Link.Kind == "collection" || s.tmdb == nil {
		return nil
	}
	kind := "tv"
	if d.Link.Kind == "movie" {
		kind = "movie"
	}
	chars, err := s.tmdb.Characters(ctx, kind, d.Link.ID)
	if err != nil {
		slog.Warn("tmdb characters", "item", d.RatingKey, "err", err)
	}
	return chars
}

// translationSrc is what an AI translation starts from.
type translationSrc struct {
	ref     []subtitles.Cue // the reference track
	cues    []subtitles.Cue // what is translated: ref, or its whole lines for roll-up captions
	refID   int
	refLang string
	// mergedFrom is the reference's cue count when it was roll-up captions
	// merged into whole lines, else 0.
	mergedFrom int
	lyrics     []bool // per cue: song lyrics (♪), kept as they are
}

// toTranslate returns the texts sent to the model: every cue but lyrics.
func (src translationSrc) toTranslate() []string {
	var out []string
	for i, c := range src.cues {
		if !src.lyrics[i] {
			out = append(out, c.Text)
		}
	}
	return out
}

// lyricCount is how many cues are kept as they are.
func (src translationSrc) lyricCount() int {
	n := 0
	for _, l := range src.lyrics {
		if l {
			n++
		}
	}
	return n
}

// keptReference is readReference with the read kept (#222): the reference of
// an item and language is read from Plex once, and again only when its stream
// changed or after 30 days. The kept cues are what the plan priced.
func (st *studio) keptReference(ctx context.Context, refID int, lang string) ([]subtitles.Cue, int, *apiError) {
	s := st.srv
	if s.subtitles == nil {
		return st.readReference(ctx, refID, lang)
	}
	id := refID
	if id == 0 {
		if streams, err := st.streams(ctx); err == nil {
			id = pickReference(streams, st.prefs, lang)
		}
	}
	if id != 0 {
		if cues, ok, err := s.subtitles.RefRead(ctx, st.item.RatingKey, lang, id); err == nil && ok {
			return cues, id, nil
		}
	}
	cues, id, apiErr := st.readReference(ctx, id, lang)
	if apiErr == nil && !subtitles.TimingOnly(cues) { // a PGS track's text may be read later (#104)
		if err := s.subtitles.SaveRefRead(ctx, st.item.RatingKey, lang, id, cues); err != nil {
			slog.Warn("keep the reference read", "item", st.item.RatingKey, "err", err)
		}
	}
	return cues, id, apiErr
}

// translationSource reads the reference to translate (?reference= or the
// preferred one) and its language, and merges roll-up captions.
func (st *studio) translationSource(ctx context.Context, refID int, lang string) (translationSrc, *apiError) {
	ref, refID, apiErr := st.keptReference(ctx, refID, lang)
	if apiErr == nil && subtitles.TimingOnly(ref) {
		return translationSrc{refID: refID}, errTimingOnly // refID: the PGS track whose text could be read (#104)
	}
	if apiErr != nil {
		return translationSrc{}, apiErr
	}
	src := translationSrc{ref: ref, refID: refID}
	var rollUp bool
	if src.cues, rollUp = subtitles.MergeRollUp(ref); rollUp {
		src.mergedFrom = len(ref)
	}
	src.lyrics = subtitles.Lyrics(src.cues)
	if streams, err := st.streams(ctx); err == nil {
		for _, x := range streams {
			if x.ID == refID {
				src.refLang = x.Language
			}
		}
	}
	if src.refLang == lang {
		return src, &apiError{http.StatusBadRequest, "the reference is already in " + lang + ": pick a track in another language"}
	}
	return src, nil
}

// jobInput is what a translation job of src gets: the texts to translate (no
// lyrics), their durations for the reading-speed check, and the bible key
// (shared by a show's episodes).
func (s *Server) jobInput(ctx context.Context, st *studio, src translationSrc, lang string) ai.JobInput {
	in := ai.JobInput{Work: s.subtitleWork(ctx, st.item, src.refID, src.refLang, lang), Texts: src.toTranslate(),
		BibleKey: "item:" + st.item.RatingKey}
	for i, c := range src.cues {
		if !src.lyrics[i] {
			in.Durations = append(in.Durations, c.End-c.Start)
		}
	}
	if st.item.Show != nil { // one bible per season (#90): characters and terms change between seasons
		in.BibleKey = fmt.Sprintf("show:%s:season:%d", st.item.Show.RatingKey, st.item.SeasonIndex)
	}
	return in
}

// handleSubtitleTranslateEstimate answers the expected cost of translating
// the reference (?lang=, ?reference=), step by step, with no AI request.
func (s *Server) handleSubtitleTranslateEstimate(w http.ResponseWriter, r *http.Request) {
	st, ok := s.aiStudio(w, r)
	if !ok {
		return
	}
	if r.URL.Query().Get("source") == ai.SourceAudio {
		s.handleAudioEstimate(w, r, st)
		return
	}
	lang := cmp.Or(r.URL.Query().Get("lang"), st.item.TargetLanguage)
	refID, err := strconv.Atoi(cmp.Or(r.URL.Query().Get("reference"), "0"))
	if !langParam.MatchString(lang) || err != nil {
		writeError(w, http.StatusBadRequest, "lang must be a two-letter language code and reference a stream id")
		return
	}
	src, apiErr := st.translationSource(r.Context(), refID, lang)
	if apiErr == errTimingOnly { // what reading its text would cost (#104): the plan offers it
		out := map[string]any{"error": apiErr.msg}
		if x, xErr := st.pgsStream(r.Context(), strconv.Itoa(src.refID)); xErr == nil {
			if timing, ok, _ := s.subtitles.Embedded(r.Context(), x.partKey, x.index); ok {
				if e, err := s.estimateImageText(r.Context(), len(timing)); err == nil {
					out["pgs"] = map[string]any{"stream": x.ID, "language": x.Language, "estimate": e}
				}
			}
		}
		writeJSON(w, apiErr.status, out)
		return
	}
	if apiErr != nil {
		writeError(w, apiErr.status, apiErr.msg)
		return
	}
	presetID, _ := strconv.ParseInt(r.URL.Query().Get("preset"), 10, 64)
	ps, err := s.itemPreset(r.Context(), st, presetID)
	if err != nil {
		jobPresetError(w, err)
		return
	}
	e, err := s.ai.EstimateSteps(r.Context(), s.jobInput(r.Context(), st, src, lang), ps.steps, false)
	if err != nil {
		aiError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"estimate": e, "reference_id": src.refID, "reference_lang": src.refLang,
		"merged_from": src.mergedFrom, "lyrics": src.lyricCount(), "mode": ps.preset.Mode(),
		"preset": map[string]any{"id": ps.preset.ID, "name": ps.preset.Name, "own": ps.own, "chosen": ps.chosen,
			"steps": ps.steps, "owner": ps.owner}})
}

// jobPreset is the preset an item's translation runs with, and its steps today.
type jobPreset struct {
	preset ai.Preset
	steps  map[string]ai.StepConfig
	own    bool              // the show's or film's own (not the default)
	chosen bool              // picked for this job (the plan's override)
	owner  map[string]string // the show or film whose preset it is
}

// itemPreset resolves the preset of an item's translation (#180): id > 0 is
// the plan's choice for this job, else the show's or film's, else the default.
func (s *Server) itemPreset(ctx context.Context, st *studio, id int64) (jobPreset, error) {
	key, title, typ := presetOwner(st.item)
	out := jobPreset{owner: map[string]string{"rating_key": key, "title": title, "type": typ}}
	var err error
	if id > 0 {
		out.preset, err = s.ai.Preset(ctx, id)
		out.chosen = true
	} else {
		out.preset, out.own, err = s.ai.ItemPreset(ctx, key)
	}
	if err != nil {
		return out, err
	}
	out.steps, err = s.ai.PresetSteps(ctx, out.preset)
	return out, err
}

// jobPayload is what a translation job keeps to make its draft.
type jobPayload struct {
	Reference  []subtitles.Cue `json:"reference"`
	Cues       []subtitles.Cue `json:"cues"`
	Lyrics     []bool          `json:"lyrics"`
	MergedFrom int             `json:"merged_from"`
	// AutoWrite (#119): the finished translation goes to Plex on its own when
	// its AI checks score (scoreTranslation, #158) reaches aiChecksMin.
	AutoWrite bool `json:"auto_write,omitempty"`
	// Source is "audio" for a job made from the video's audio (#239): its
	// drafts are made from the job's heard lines, not from Reference and Cues.
	Source string `json:"source,omitempty"`
	FilmMS int    `json:"film_ms,omitempty"`
}

// handleSubtitleTranslate starts a translation job of the reference into
// lang (#40). Body: {"lang": "fr", "reference": 11, "mode": "now|batch",
// "regenerate": false, "auto_write": false}; no mode = the ai_subtitle_batch
// setting. The finished job makes a draft; with auto_write (the list's plan,
// #119) a draft passing the AI checks is then written to Plex, the plan's Start
// being the confirmation; otherwise nothing is written to Plex.
func (s *Server) handleSubtitleTranslate(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var body struct {
		Lang       string `json:"lang"`
		Reference  int    `json:"reference"`
		Mode       string `json:"mode"`
		Regenerate bool   `json:"regenerate"`
		// ReadImages: when the reference is a PGS track (timing only), read
		// its text with AI first, then start the job (#104; the plan's Start).
		ReadImages bool `json:"read_images"`
		AutoWrite  bool `json:"auto_write"`
		// Batch groups the jobs one plan starts (#157): one job on the Jobs page.
		Batch string `json:"batch"`
		// Preset picked in the plan for this job (#180); 0 = the item's.
		Preset int64 `json:"preset"`
		// Source "audio" (#239): a job made from the video's audio.
		Source      string   `json:"source"`
		AudioStream int      `json:"audio_stream"`
		Version     int      `json:"version"`
		Outputs     []string `json:"outputs"`
	}
	err := json.NewDecoder(r.Body).Decode(&body)
	modeGiven := body.Mode != ""
	body.Mode = cmp.Or(body.Mode, ai.ModeBatch) // checked here; "" is the preset's below
	if err != nil || !langParam.MatchString(body.Lang) || (body.Mode != ai.ModeNow && body.Mode != ai.ModeBatch) || !batchParam.MatchString(body.Batch) {
		writeError(w, http.StatusBadRequest, `body must be {"lang": "fr", "reference": 11, "mode": "now|batch", "regenerate": false, "batch": ""}`)
		return
	}
	st, ok := s.aiStudio(w, r)
	if !ok {
		return
	}
	if body.Source == ai.SourceAudio {
		mode := ""
		if modeGiven {
			mode = body.Mode
		}
		s.handleAudioStart(w, r, st, audioBody{Lang: body.Lang, Mode: mode, AutoWrite: body.AutoWrite, Batch: body.Batch,
			Preset: body.Preset, AudioStream: body.AudioStream, Version: body.Version, Outputs: body.Outputs})
		return
	}
	ctx := r.Context()
	ps, err := s.itemPreset(ctx, st, body.Preset)
	if err != nil {
		jobPresetError(w, err)
		return
	}
	if !modeGiven {
		body.Mode = ps.preset.Mode()
	}
	src, apiErr := st.translationSource(ctx, body.Reference, body.Lang)
	if apiErr == errTimingOnly && body.ReadImages {
		x, apiErr := st.pgsStream(ctx, strconv.Itoa(src.refID))
		if apiErr == nil {
			apiErr = s.startPGSRead(st, x, false, func(ctx context.Context) {
				if _, err := s.translateJob(ctx, st, src.refID, body.Lang, body.Mode, body.Regenerate, body.AutoWrite, body.Batch, ps); err != nil {
					slog.Warn("translate after reading PGS text", "item", st.item.RatingKey, "err", err)
				}
			})
		}
		if apiErr != nil {
			writeError(w, apiErr.status, apiErr.msg)
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"reading_stream": x.ID})
		return
	}
	if apiErr != nil {
		writeError(w, apiErr.status, apiErr.msg)
		return
	}
	j, err := s.createTranslateJob(ctx, st, src, body.Lang, body.Mode, body.Regenerate, body.AutoWrite, body.Batch, ps)
	if err != nil {
		aiError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"job": j})
}

// translateJob starts the translation of the reference refID into lang.
func (s *Server) translateJob(ctx context.Context, st *studio, refID int, lang, mode string, regenerate, autoWrite bool, batch string, ps jobPreset) (ai.Job, error) {
	src, apiErr := st.translationSource(ctx, refID, lang)
	if apiErr != nil {
		return ai.Job{}, apiErr
	}
	return s.createTranslateJob(ctx, st, src, lang, mode, regenerate, autoWrite, batch, ps)
}

// batchParam is a plan's batch id (#157): empty, or up to 64 letters, digits and dashes.
var batchParam = regexp.MustCompile(`^[A-Za-z0-9-]{0,64}$`)

func (s *Server) createTranslateJob(ctx context.Context, st *studio, src translationSrc, lang, mode string, regenerate, autoWrite bool, batch string, ps jobPreset) (ai.Job, error) {
	return s.ai.CreateJob(ctx, ai.NewJob{Title: jobTitle(st.item), Mode: mode, Regenerate: regenerate, Batch: batch,
		Steps: ps.steps, Preset: ps.preset.Name,
		Input:   s.jobInput(ctx, st, src, lang),
		Payload: jobPayload{Reference: src.ref, Cues: src.cues, Lyrics: src.lyrics, MergedFrom: src.mergedFrom, AutoWrite: autoWrite}})
}

// jobTitle names an item in the jobs list.
func jobTitle(d checks.ItemDetail) string {
	if d.Show != nil {
		return fmt.Sprintf("%s — S%02dE%02d %q", d.Show.Title, d.SeasonIndex, d.EpisodeIndex, d.Title)
	}
	if d.Year > 0 {
		return fmt.Sprintf("%s (%d)", d.Title, d.Year)
	}
	return d.Title
}

// jobDraft makes the studio draft of a finished translation job: its texts
// on the reference's timing, lyrics kept as they are (ai.Service.OnJobReady).
func (s *Server) jobDraft(ctx context.Context, j ai.Job) (string, string, error) {
	var p jobPayload
	if err := json.Unmarshal(j.Payload, &p); err == nil && p.Source == ai.SourceAudio && j.Input.Audio != nil {
		return s.audioDrafts(ctx, j, p)
	}
	if err := json.Unmarshal(j.Payload, &p); err != nil || len(p.Lyrics) != len(p.Cues) {
		return "", "", fmt.Errorf("job %d has no source cues", j.ID)
	}
	cues := slices.Clone(p.Cues)
	next := j.Texts
	for i := range cues {
		if p.Lyrics[i] || len(next) == 0 {
			continue // lyrics stay as they are
		}
		cues[i].Text, next = next[0], next[1:]
	}
	models := []string{}
	for _, st := range ai.ModelSteps {
		if m := j.Steps[st].Model; m != "" && !slices.Contains(models, m) {
			models = append(models, m)
		}
	}
	d := subtitles.Draft{RatingKey: j.RatingKey, Lang: j.Lang, ReferenceID: j.ReferenceID, Reference: p.Reference,
		Source: fmt.Sprintf("%s (%s) of track #%d, job #%d", aiSourcePrefix, strings.Join(models, ", "), j.ReferenceID, j.ID),
		Raw:    cues, Cues: slices.Clone(cues), Fit: subtitles.Fit{Ratio: 1, Segments: []subtitles.Segment{}}}
	if err := s.subtitles.Create(ctx, &d); err != nil {
		return "", "", err
	}
	d.AIScore = -1 // not checked yet (the column's default)
	note := s.scoreTranslation(ctx, j, &d)
	if p.AutoWrite {
		if n := s.autoWriteTranslation(ctx, j, &d, note); n != "" {
			note = n
		}
	}
	return d.ID, note, nil
}

// scoreTranslation gives a finished translation's draft the AI checks score
// of a download (#158, spec §8 "AI checks score"): its sync against the
// reference and the AI's confidence that its lines say what the reference
// says, by subtitles.AIChecksScore. It answers a job log line when the check
// could not run (no AI, no reference lines): the draft then keeps -1.
func (s *Server) scoreTranslation(ctx context.Context, j ai.Job, d *subtitles.Draft) string {
	if s.ai == nil || len(d.Reference) == 0 {
		return ""
	}
	item, err := s.checks.Detail(ctx, j.RatingKey)
	if err != nil {
		slog.Warn("AI translation score: read item", "item", j.RatingKey, "err", err)
		return "AI checks: could not read the item"
	}
	st, err := s.newStudio(ctx, item)
	if err != nil {
		slog.Warn("AI translation score: studio", "item", j.RatingKey, "err", err)
		return "AI checks: could not read the item's subtitles"
	}
	v, err := s.aiCheckOf(ctx, st, *d)
	if err != nil {
		slog.Warn("AI translation score: AI check", "item", j.RatingKey, "job", j.ID, "err", err)
		return "AI checks failed: " + err.Error()
	}
	score := subtitles.AIChecksScore(subtitles.Analyze(d.Reference, d.Cues).Score, v.Kind, v.Confidence)
	if err := s.subtitles.SetAIScore(ctx, d, score); err != nil {
		slog.Error("store AI translation score", "item", j.RatingKey, "err", err)
	}
	return fmt.Sprintf("AI checks %d (%s)", score, v.Kind)
}

// autoWriteTranslation uploads the draft of a translation started with
// auto_write when its AI checks score (scoreTranslation) reaches the minimum;
// otherwise, or when Plex refuses, the draft waits in Review as usual. It
// answers the job log's line on it.
// why is scoreTranslation's line when the check could not run.
func (s *Server) autoWriteTranslation(ctx context.Context, j ai.Job, d *subtitles.Draft, why string) string {
	score, need := d.AIScore, s.aiChecksMin(ctx)
	if score < 0 {
		slog.Info("AI translation left for review: no AI checks score", "item", j.RatingKey, "job", j.ID, "why", why)
		if why != "" {
			return "left for review: no AI checks score (" + why + ")"
		}
		return "left for review: no AI checks score"
	}
	if score < need {
		slog.Info("AI translation left for review", "item", j.RatingKey, "job", j.ID, "score", score, "min", need)
		return fmt.Sprintf("left for review: AI checks %d < %d", score, need)
	}
	const notWritten = "not written to Plex (%s): it waits in review"
	item, err := s.checks.Detail(ctx, j.RatingKey)
	if err != nil {
		slog.Warn("AI translation auto write: read item", "item", j.RatingKey, "err", err)
		return fmt.Sprintf(notWritten, "could not read the item")
	}
	st, err := s.newStudio(ctx, item)
	if err != nil {
		slog.Warn("AI translation auto write: studio", "item", j.RatingKey, "err", err)
		return fmt.Sprintf(notWritten, "could not read the item's subtitles")
	}
	name := subtitleName(st.fileTitle(), d.Lang, false, false, true)
	if err := s.uploadDraft(ctx, st.pms, st, d, name, false, subtitles.WrittenByAIChecks, score); err != nil {
		slog.Warn("AI translation auto write: upload", "item", j.RatingKey, "job", j.ID, "err", err)
		return fmt.Sprintf(notWritten, "Plex refused the upload")
	}
	if err := s.scanner.RefreshItem(ctx, j.RatingKey); err != nil {
		slog.Warn("refresh item after AI translation", "item", j.RatingKey, "err", err)
	}
	if err := s.checks.RecomputeItems(ctx, []string{j.RatingKey}); err != nil {
		slog.Error("recompute item checks", "item", j.RatingKey, "err", err)
	}
	slog.Info("AI translation written to Plex", "item", j.RatingKey, "job", j.ID, "score", score)
	return fmt.Sprintf("written to Plex: AI checks %d ≥ %d", score, need)
}

// failedCheckNote is the log line of a translation held back before #203: its
// AI check had not answered (a model that thinks by default spent its 150
// tokens thinking), but the line read as a score of 0.
const failedCheckNote = "left for review: AI checks 0 < "

// heldByFailedCheck lists the finished auto_write translations held back that
// way, their draft still unwritten and unscored.
func (s *Server) heldByFailedCheck(ctx context.Context) []ai.Job {
	jobs, err := s.ai.Jobs(ctx, ai.JobReady, 5000)
	if err != nil {
		slog.Warn("held AI translations: list jobs", "err", err)
		return nil
	}
	var out []ai.Job
	for _, j := range jobs {
		if j.Kind == ai.JobKindLab || j.DraftID == "" {
			continue
		}
		full, err := s.ai.GetJob(ctx, j.ID)
		if err != nil || len(full.Log) == 0 || !strings.HasPrefix(full.Log[len(full.Log)-1].Msg, failedCheckNote) {
			continue
		}
		var p jobPayload
		if json.Unmarshal(full.Payload, &p) != nil || !p.AutoWrite {
			continue
		}
		if d, err := s.subtitles.Get(ctx, j.RatingKey, j.DraftID); err != nil || d.SavedAt != "" || d.AIScore >= 0 {
			continue
		}
		out = append(out, full)
	}
	return out
}

// recheckHeld runs the AI check of each held translation again, once, and
// writes those that reach the minimum to Plex as their plan's Start asked
// (#203; the job log says what became of it).
func (s *Server) recheckHeld(ctx context.Context, jobs []ai.Job) {
	slog.Info("AI translations held by a failed AI check: checking again", "jobs", len(jobs))
	written := 0
	for _, j := range jobs {
		d, err := s.subtitles.Get(ctx, j.RatingKey, j.DraftID)
		if err != nil || d.SavedAt != "" {
			continue
		}
		note := s.scoreTranslation(ctx, j, &d)
		n := s.autoWriteTranslation(ctx, j, &d, note)
		if strings.HasPrefix(n, "written to Plex") {
			written++
		}
		if err := s.ai.AddJobLog(ctx, j.ID, "checked again (#203): "+n); err != nil {
			slog.Error("held AI translation: log", "job", j.ID, "err", err)
		}
	}
	slog.Info("AI translations held by a failed AI check: done", "jobs", len(jobs), "written", written)
}

// matchPairs picks up to ai.MatchSample cues aligned with a reference cue,
// evenly spread over the subtitle (indexes into d.Cues).
func matchPairs(d subtitles.Draft, rep subtitles.Report) ([]ai.MatchPair, []int) {
	var idx []int
	for i, c := range rep.Cues {
		if c.Match >= 0 && strings.TrimSpace(d.Cues[i].Text) != "" && strings.TrimSpace(d.Reference[c.Match].Text) != "" {
			idx = append(idx, i)
		}
	}
	if len(idx) > ai.MatchSample {
		picked := make([]int, ai.MatchSample)
		for k := range picked {
			picked[k] = idx[k*len(idx)/ai.MatchSample]
		}
		idx = picked
	}
	pairs := make([]ai.MatchPair, len(idx))
	for k, i := range idx {
		pairs[k] = ai.MatchPair{Reference: d.Reference[rep.Cues[i].Match].Text, Subtitle: d.Cues[i].Text}
	}
	return pairs, idx
}

// handleSubtitleMatch asks the model whether a sample of the draft's lines
// mean what their reference lines say (a wrong film or release shows up as
// many mismatches). The flagged lines get the "meaning" issue.
func (s *Server) handleSubtitleMatch(w http.ResponseWriter, r *http.Request) {
	if s.ai == nil {
		writeError(w, http.StatusConflict, "AI assist is not available")
		return
	}
	st, d, ok := s.draft(w, r)
	if !ok {
		return
	}
	if subtitles.TimingOnly(d.Reference) {
		writeError(w, errTimingOnly.status, errTimingOnly.msg)
		return
	}
	pairs, idx := matchPairs(d, subtitles.Analyze(d.Reference, d.Cues))
	if len(pairs) < 5 {
		writeError(w, http.StatusConflict, "too few lines line up with the reference to check what they say")
		return
	}
	ctx := r.Context()
	refLang := ""
	if streams, err := st.streams(ctx); err == nil {
		for _, x := range streams {
			if x.ID == d.ReferenceID {
				refLang = x.Language
			}
		}
	}
	res, err := s.ai.MatchSubtitle(ctx, s.subtitleWork(ctx, st.item, d.ReferenceID, refLang, d.Lang), pairs)
	if err != nil {
		aiError(w, err)
		return
	}
	bad := []string{}
	for _, k := range res.Mismatches {
		bad = append(bad, d.Cues[idx[k]].Text)
	}
	if err := s.subtitles.SaveMatch(ctx, &d, bad); err != nil {
		slog.Error("save subtitle match check", "err", err)
		writeError(w, http.StatusInternalServerError, "could not store the check")
		return
	}
	v := st.view(d)
	v["match"] = map[string]any{"checked": res.Checked, "mismatches": len(res.Mismatches), "model": res.Model, "cost": res.Cost}
	writeJSON(w, http.StatusOK, v)
}

// flagMismatches adds the "meaning" issue to the cues the AI match check
// flagged (by text: an edited line is no longer flagged).
func flagMismatches(d subtitles.Draft, rep *subtitles.Report) {
	for i, c := range d.Cues {
		if i < len(rep.Cues) && slices.Contains(d.AIMismatches, c.Text) {
			rep.Cues[i].Issues = append(rep.Cues[i].Issues, subtitles.IssueMeaning)
			rep.Issues[subtitles.IssueMeaning]++
		}
	}
}

// jobOfDraft reads the job number from an AI draft's source ("…, job #12").
var jobOfDraft = regexp.MustCompile(`job #(\d+)$`)

// handleSubtitleDraftReview gives what the review of an AI translation shows
// (#98, storyboard 01d): the job's bible, cost and models, and its remaining
// flags and the review's corrections mapped onto the draft's cue indexes
// (the job numbers the lines sent, lyrics left out).
func (s *Server) handleSubtitleDraftReview(w http.ResponseWriter, r *http.Request) {
	_, d, ok := s.draft(w, r)
	if !ok {
		return
	}
	m := jobOfDraft.FindStringSubmatch(d.Source)
	if s.ai == nil || m == nil {
		writeError(w, http.StatusNotFound, "this draft is not an AI translation")
		return
	}
	id, _ := strconv.ParseInt(m[1], 10, 64)
	j, err := s.ai.GetJob(r.Context(), id)
	if errors.Is(err, ai.ErrJobNotFound) || (err == nil && j.RatingKey != d.RatingKey) {
		writeError(w, http.StatusNotFound, "the translation job is gone")
		return
	} else if err != nil {
		slog.Error("read job", "job", id, "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the job")
		return
	}
	var p jobPayload
	_ = json.Unmarshal(j.Payload, &p)
	if p.Source == ai.SourceAudio { // the lines of the job are the draft's cues, one for one
		p.Cues, p.Lyrics = make([]subtitles.Cue, len(j.Input.Texts)), make([]bool, len(j.Input.Texts))
		for i, t := range j.Input.Texts {
			p.Lyrics[i] = !strings.ContainsFunc(t, unicode.IsLetter) // lines with no word are not sent to the model
		}
	}
	cueOf := []int{} // sent line n (1-based) -> cue index
	for i := range p.Cues {
		if i >= len(p.Lyrics) || !p.Lyrics[i] {
			cueOf = append(cueOf, i)
		}
	}
	at := func(n int) int {
		if n >= 1 && n <= len(cueOf) {
			return cueOf[n-1]
		}
		return -1
	}
	type flag struct {
		Cue    int      `json:"cue"`
		Issues []string `json:"issues"`
	}
	type fix struct {
		Cue    int    `json:"cue"`
		Step   string `json:"step"`
		Before string `json:"before"`
		After  string `json:"after"`
		Why    string `json:"why"`
	}
	flags, fixes := []flag{}, []fix{}
	for _, f := range j.Flags {
		if c := at(f.N); c >= 0 {
			flags = append(flags, flag{c, f.Issues})
		}
	}
	for _, c := range j.Corrections {
		if i := at(c.N); i >= 0 {
			fixes = append(fixes, fix{i, c.Step, c.Before, c.After, c.Why})
		}
	}
	models := map[string]string{}
	for st, c := range j.Steps {
		if c.Model != "" {
			models[st] = c.Model
		}
	}
	lyrics := 0
	for _, l := range p.Lyrics {
		if l {
			lyrics++
		}
	}
	out := map[string]any{"job_id": j.ID, "cost": j.Cost, "models": models, "bible": j.Bible,
		"bible_key": j.Input.BibleKey, "flags": flags, "corrections": fixes, "lyrics": lyrics}
	if ar := reviewOfAudio(j); ar != nil {
		out["audio"] = ar
		// Fixes of the Correct step belong to what is said, not to the translation's lines: they are in audio.heard.
		out["corrections"] = slices.DeleteFunc(fixes, func(f fix) bool { return f.Step == ai.StepCorrect })
	}
	writeJSON(w, http.StatusOK, out)
}
