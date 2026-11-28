package server

import (
	"cmp"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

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
	// A movie's characters, or the show's (an episode or season links to the show's TMDB id).
	if d.Link.Status == "linked" && d.Link.Kind != "collection" && s.tmdb != nil {
		kind := "tv"
		if d.Link.Kind == "movie" {
			kind = "movie"
		}
		chars, err := s.tmdb.Characters(ctx, kind, d.Link.ID)
		if err != nil {
			slog.Warn("tmdb characters", "item", d.RatingKey, "err", err)
		}
		wk.Characters = chars
	}
	return wk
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

// translationSource reads the reference to translate (?reference= or the
// preferred one) and its language, and merges roll-up captions.
func (st *studio) translationSource(ctx context.Context, refID int, lang string) (translationSrc, *apiError) {
	ref, refID, apiErr := st.readReference(ctx, refID, lang)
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

// handleSubtitleTranslateEstimate answers the expected cost of translating
// the reference (?lang=, ?reference=), with no AI request.
func (s *Server) handleSubtitleTranslateEstimate(w http.ResponseWriter, r *http.Request) {
	st, ok := s.aiStudio(w, r)
	if !ok {
		return
	}
	lang := cmp.Or(r.URL.Query().Get("lang"), st.item.TargetLanguage)
	refID, err := strconv.Atoi(cmp.Or(r.URL.Query().Get("reference"), "0"))
	if !langParam.MatchString(lang) || err != nil {
		writeError(w, http.StatusBadRequest, "lang must be a two-letter language code and reference a stream id")
		return
	}
	src, apiErr := st.translationSource(r.Context(), refID, lang)
	if apiErr != nil {
		writeError(w, apiErr.status, apiErr.msg)
		return
	}
	e, err := s.ai.EstimateSubtitle(r.Context(), s.subtitleWork(r.Context(), st.item, src.refID, src.refLang, lang), src.toTranslate())
	if err != nil {
		aiError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"estimate": e, "reference_id": src.refID, "reference_lang": src.refLang,
		"merged_from": src.mergedFrom, "lyrics": src.lyricCount()})
}

// handleSubtitleTranslate translates the reference into lang and starts a
// draft from it, with the reference's timing. Body: {"lang": "fr",
// "reference": 11, "regenerate": false}. Nothing is written to Plex.
func (s *Server) handleSubtitleTranslate(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var body struct {
		Lang       string `json:"lang"`
		Reference  int    `json:"reference"`
		Regenerate bool   `json:"regenerate"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !langParam.MatchString(body.Lang) {
		writeError(w, http.StatusBadRequest, `body must be {"lang": "fr", "reference": 11, "regenerate": false}`)
		return
	}
	st, ok := s.aiStudio(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	src, apiErr := st.translationSource(ctx, body.Reference, body.Lang)
	if apiErr != nil {
		writeError(w, apiErr.status, apiErr.msg)
		return
	}
	t, err := s.ai.TranslateSubtitle(ctx, s.subtitleWork(ctx, st.item, src.refID, src.refLang, body.Lang), src.toTranslate(), body.Regenerate)
	if err != nil {
		aiError(w, err)
		return
	}
	cues := slices.Clone(src.cues)
	next := t.Texts
	for i := range cues {
		if src.lyrics[i] {
			continue // lyrics stay as they are
		}
		cues[i].Text, next = next[0], next[1:]
	}
	d := subtitles.Draft{RatingKey: st.item.RatingKey, Lang: body.Lang, ReferenceID: src.refID, Reference: src.ref,
		Source: aiSourcePrefix + " (" + t.Model + ") of track #" + strconv.Itoa(src.refID),
		Raw:    cues, Cues: slices.Clone(cues), Fit: subtitles.Fit{Ratio: 1, Segments: []subtitles.Segment{}}}
	if err := s.subtitles.Create(ctx, &d); err != nil {
		slog.Error("create subtitle draft", "err", err)
		writeError(w, http.StatusInternalServerError, "could not store the draft")
		return
	}
	v := st.view(d)
	v["ai"], v["merged_from"], v["lyrics"] = t, src.mergedFrom, src.lyricCount()
	writeJSON(w, http.StatusCreated, v)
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

// handleSubtitleTranslateProgress answers how far a running translation of
// the item's reference (?reference=, ?lang=) is: {"running", "done", "total"}
// in lines. It reads memory only (no Plex request), for a progress bar.
func (s *Server) handleSubtitleTranslateProgress(w http.ResponseWriter, r *http.Request) {
	if s.ai == nil {
		writeError(w, http.StatusConflict, "AI assist is not available")
		return
	}
	lang := r.URL.Query().Get("lang")
	refID, err := strconv.Atoi(r.URL.Query().Get("reference"))
	if !langParam.MatchString(lang) || err != nil {
		writeError(w, http.StatusBadRequest, "lang must be a two-letter language code and reference a stream id")
		return
	}
	done, total, running := s.ai.RunningSubtitle(r.PathValue("key"), refID, lang)
	writeJSON(w, http.StatusOK, map[string]any{"running": running, "done": done, "total": total})
}
