package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// The AI fix of a download's doubtful lines (#155, storyboard 08a–08c): only
// the doubtful rows and the rows around them go to the subtitle model, which
// says which are fine and how to fix the others. Changes go to the draft only,
// each with an undo; nothing is written to Plex here.

// reviewRows groups a draft's lines into review rows (spec #155 FR-001).
func reviewRows(d subtitles.Draft, rep subtitles.Report) []subtitles.Row {
	return subtitles.Rows(d.Reference, d.Cues, rep, d.AIFixes)
}

// fixPlan says whether the AI fix can run on d, and what it would send.
// reason is why not ("" when it can).
func (st *studio) fixPlan(d subtitles.Draft) (batches [][][]string, sent map[string]bool, rows int, reason string) {
	switch {
	case strings.HasPrefix(d.Source, "AI translation"):
		return nil, nil, 0, "an AI translation has its own review"
	case d.ReferenceID == 0 || len(d.Reference) == 0:
		return nil, nil, 0, "no reference track to compare with"
	case subtitles.TimingOnly(d.Reference):
		return nil, nil, 0, "the reference track has no text"
	}
	rep := subtitles.Analyze(d.Reference, d.Cues)
	if rep.Score < st.threshold {
		return nil, nil, 0, "the timing drifts: fix it first"
	}
	flagMismatches(d, &rep)
	lines, n := subtitles.FixBatches(d.Reference, d.Cues, reviewRows(d, rep))
	switch {
	case n == 0:
		return nil, nil, 0, "no doubtful line left"
	case n > subtitles.FixMaxDoubt:
		return nil, nil, n, "too many doubtful lines: it is likely the wrong file"
	}
	sent = map[string]bool{}
	for _, b := range lines {
		var bb [][]string
		for _, w := range b {
			var ww []string
			for _, l := range w {
				ww = append(ww, l.String())
				sent[l.ID] = true
			}
			bb = append(bb, ww)
		}
		batches = append(batches, bb)
	}
	return batches, sent, n, ""
}

// refLanguage is the language of the draft's reference track ("" if unknown).
func (st *studio) refLanguage(ctx context.Context, d subtitles.Draft) string {
	if streams, err := st.streams(ctx); err == nil {
		for _, x := range streams {
			if x.ID == d.ReferenceID {
				return x.Language
			}
		}
	}
	return ""
}

var errNoFix = errors.New("nothing to fix")

// runFix sends the doubtful rows to the model and applies its answers to d,
// stored with their cost. errNoFix (wrapped with the reason) when it can't run.
func (s *Server) runFix(ctx context.Context, st *studio, d *subtitles.Draft) (ai.FixResult, error) {
	batches, sent, _, reason := st.fixPlan(*d)
	if reason != "" {
		return ai.FixResult{}, errors.Join(errNoFix, errors.New(reason))
	}
	res, err := s.ai.FixLines(ctx, langLabel(st.refLanguage(ctx, *d)), langLabel(d.Lang), batches)
	if err != nil {
		return res, err
	}
	answers := make([]subtitles.FixAnswer, len(res.Answers))
	for i, a := range res.Answers {
		answers[i] = subtitles.FixAnswer(a)
	}
	last := 0
	for _, f := range d.AIFixes {
		last = max(last, f.ID)
	}
	cues, fixes := subtitles.ApplyFixes(d.Reference, d.Cues, answers, sent, last)
	d.Cues, d.AIFixes = cues, append(d.AIFixes, fixes...)
	d.AIFixCost += res.Cost
	d.AIFixModel = res.Model
	return res, s.subtitles.SaveFixes(ctx, d)
}

// langLabel names a language code for the prompt ("fr" -> "French").
func langLabel(code string) string {
	if n, ok := langNames[strings.ToLower(code)]; ok {
		return n
	}
	return code
}

var langNames = map[string]string{"en": "English", "fr": "French", "de": "German", "es": "Spanish", "it": "Italian",
	"pt": "Portuguese", "nl": "Dutch", "sv": "Swedish", "da": "Danish", "no": "Norwegian", "fi": "Finnish", "pl": "Polish",
	"ja": "Japanese", "ko": "Korean", "zh": "Chinese", "ru": "Russian", "tr": "Turkish", "ar": "Arabic", "he": "Hebrew"}

// handleSubtitleFixEstimate tells whether the AI fix is offered for the
// draft and its estimated cost: {offered, reason, rows, requests, model, cost}.
func (s *Server) handleSubtitleFixEstimate(w http.ResponseWriter, r *http.Request) {
	st, d, ok := s.draft(w, r)
	if !ok {
		return
	}
	out := map[string]any{"offered": false, "reason": "", "rows": 0, "requests": 0, "model": "", "cost": -1.0}
	if s.ai == nil || !s.aiReady(r.Context()) {
		out["reason"] = "AI is not set up for subtitles"
		writeJSON(w, http.StatusOK, out)
		return
	}
	batches, _, n, reason := st.fixPlan(d)
	out["rows"], out["reason"] = n, reason
	if reason == "" {
		e, err := s.ai.EstimateFix(r.Context(), langLabel(st.refLanguage(r.Context(), d)), langLabel(d.Lang), batches, n)
		if err != nil {
			aiError(w, err)
			return
		}
		out["offered"], out["requests"], out["model"], out["cost"] = true, e.Requests, e.Model, e.Cost
	}
	writeJSON(w, http.StatusOK, out)
}

// handleSubtitleFix runs the AI fix on the draft and answers its view, with
// "fix": {checked, fixed, ok, wrong, failed, cost, model}.
func (s *Server) handleSubtitleFix(w http.ResponseWriter, r *http.Request) {
	if s.ai == nil {
		writeError(w, http.StatusConflict, "AI assist is not available")
		return
	}
	st, d, ok := s.draft(w, r)
	if !ok {
		return
	}
	before := len(d.AIFixes)
	res, err := s.runFix(r.Context(), st, &d)
	if errors.Is(err, errNoFix) {
		writeError(w, http.StatusConflict, strings.TrimPrefix(err.Error(), errNoFix.Error()+"\n"))
		return
	} else if err != nil {
		aiError(w, err)
		return
	}
	v := st.view(d)
	sum := subtitles.FixSummary(d.AIFixes[before:])
	v["fix"] = map[string]any{"fixed": sum[subtitles.FixRetime] + sum[subtitles.FixRewrite] + sum[subtitles.FixAdd],
		"ok": sum[subtitles.FixOK], "wrong": sum[subtitles.FixWrong], "failed": res.Failed, "cost": res.Cost, "model": res.Model}
	writeJSON(w, http.StatusOK, v)
}

// handleSubtitleFixUndo undoes one AI fix ({"id": n}) or all of them (id 0).
// 409 when the lines changed since (edited by hand).
func (s *Server) handleSubtitleFixUndo(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var body struct {
		ID int `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, `body must be {"id": <fix id, 0 for all>}`)
		return
	}
	st, d, ok := s.draft(w, r)
	if !ok {
		return
	}
	var keep []subtitles.Fix
	cues := d.Cues
	for k := len(d.AIFixes) - 1; k >= 0; k-- { // newest first
		f := d.AIFixes[k]
		if body.ID != 0 && f.ID != body.ID {
			keep = append([]subtitles.Fix{f}, keep...)
			continue
		}
		c, ok := subtitles.UndoFix(cues, f)
		if !ok {
			writeError(w, http.StatusConflict, "these lines were edited since the AI fix: undo it by hand")
			return
		}
		cues = c
	}
	if body.ID != 0 && len(keep) == len(d.AIFixes) {
		writeError(w, http.StatusNotFound, "no such AI fix")
		return
	}
	d.Cues, d.AIFixes = cues, keep
	if err := s.subtitles.SaveFixes(r.Context(), &d); err != nil {
		slog.Error("undo subtitle AI fix", "err", err)
		writeError(w, http.StatusInternalServerError, "could not store the draft")
		return
	}
	writeJSON(w, http.StatusOK, st.view(d))
}
