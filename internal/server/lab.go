package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// Translation lab (#42): variants of the AI translation tried on a sample of
// an item's reference, compared side by side. It reads Plex (the reference
// and an optional human subtitle) and calls the AI on "Run" only; it never
// writes to Plex nor changes Settings.

// labSample is the default sample: this many cues from the middle.
const labSample = 100

// labBody is what the estimate and run routes take.
type labBody struct {
	Reference int `json:"reference"`
	// Lang is the target language; From and To the sample, 1-based in the
	// cues sent (both 0: labSample cues from the middle); Whole takes them all.
	Lang     string          `json:"lang"`
	From     int             `json:"from"`
	To       int             `json:"to"`
	Whole    bool            `json:"whole"`
	Human    int             `json:"human"` // a target-language track to score against (0: none)
	NewBible bool            `json:"new_bible"`
	Mode     string          `json:"mode"`
	Variants []ai.LabVariant `json:"variants"`
}

// labSource reads the body and the item's reference, and cuts the sample.
func (s *Server) labSource(w http.ResponseWriter, r *http.Request) (*studio, labBody, translationSrc, ai.JobInput, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var b labBody
	err := json.NewDecoder(r.Body).Decode(&b)
	b.Mode = cmp.Or(b.Mode, ai.ModeBatch)
	if err != nil || !langParam.MatchString(b.Lang) || (b.Mode != ai.ModeNow && b.Mode != ai.ModeBatch) {
		writeError(w, http.StatusBadRequest, `body must be {"lang": "fr", "reference": 11, "from": 1, "to": 100, "whole": false, `+
			`"human": 0, "new_bible": false, "mode": "now|batch", "variants": [{"name": "A", "steps": {"translate": {"model": "…", "reasoning": "none"}}}]}`)
		return nil, b, translationSrc{}, ai.JobInput{}, false
	}
	for i := range b.Variants { // "off" (as Settings writes it) is no model
		for st, c := range b.Variants[i].Steps {
			if c.Model == ai.ModelOff {
				c.Model = ""
				b.Variants[i].Steps[st] = c
			}
		}
	}
	if err := ai.CheckLabVariants(b.Variants); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return nil, b, translationSrc{}, ai.JobInput{}, false
	}
	st, ok := s.aiStudio(w, r)
	if !ok {
		return nil, b, translationSrc{}, ai.JobInput{}, false
	}
	src, apiErr := st.translationSource(r.Context(), b.Reference, b.Lang)
	if apiErr != nil {
		writeError(w, apiErr.status, apiErr.msg)
		return nil, b, src, ai.JobInput{}, false
	}
	in := s.jobInput(r.Context(), st, src, b.Lang)
	total := len(in.Texts)
	switch {
	case b.Whole:
		b.From, b.To = 1, total
	case b.From == 0 && b.To == 0:
		b.From = max(1, total/2-labSample/2+1)
		b.To = min(total, b.From+labSample-1)
	}
	if total == 0 || b.From < 1 || b.To > total || b.From > b.To {
		writeError(w, http.StatusBadRequest, "the sample must be cues 1 to "+strconv.Itoa(total))
		return nil, b, src, in, false
	}
	in.Texts, in.Durations = in.Texts[b.From-1:b.To], in.Durations[b.From-1:b.To]
	b.Reference = src.refID
	return st, b, src, in, true
}

// handleLabEstimate answers the sample and each variant's estimate, with no
// AI request; with a human subtitle, how many sample cues it has a line for
// (read and aligned now, so a score that would mean little shows before running).
func (s *Server) handleLabEstimate(w http.ResponseWriter, r *http.Request) {
	st, b, src, in, ok := s.labSource(w, r)
	if !ok {
		return
	}
	humanLines := -1
	if b.Human != 0 {
		human, apiErr := st.humanTexts(r.Context(), src, b.Human, b.From, b.To)
		if apiErr != nil {
			writeError(w, apiErr.status, apiErr.msg)
			return
		}
		humanLines = 0
		for _, t := range human {
			if t != "" {
				humanLines++
			}
		}
	}
	ests := make([]ai.JobEstimate, len(b.Variants))
	for i, v := range b.Variants {
		e, err := s.ai.EstimateSteps(r.Context(), in, v.Steps, b.NewBible)
		if err != nil {
			aiError(w, err)
			return
		}
		ests[i] = e
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": b.From, "to": b.To, "total": len(src.toTranslate()),
		"reference_id": src.refID, "reference_lang": src.refLang, "human_lines": humanLines, "estimates": ests})
}

// handleLabRun starts a lab run: one job per variant on the sample.
func (s *Server) handleLabRun(w http.ResponseWriter, r *http.Request) {
	st, b, src, in, ok := s.labSource(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	var human []string
	if b.Human != 0 {
		var apiErr *apiError
		if human, apiErr = st.humanTexts(ctx, src, b.Human, b.From, b.To); apiErr != nil {
			writeError(w, apiErr.status, apiErr.msg)
			return
		}
	}
	run, err := s.ai.CreateLabRun(ctx, ai.NewLabRun{Title: jobTitle(st.item), Mode: b.Mode, NewBible: b.NewBible, Input: in,
		From: b.From, To: b.To, Total: len(src.toTranslate()), HumanID: b.Human, Human: human, Variants: b.Variants})
	if err != nil {
		aiError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"run": run})
}

// humanTexts reads a target-language track, aligns it with the reference
// (as the studio does) and answers, per cue of the sample (from..to in the
// cues sent), the human text that overlaps it ("" when none does).
func (st *studio) humanTexts(ctx context.Context, src translationSrc, id, from, to int) ([]string, *apiError) {
	data, apiErr := st.readTrack(ctx, id)
	if apiErr != nil {
		return nil, apiErr
	}
	cues, err := subtitles.Parse(data)
	if err != nil {
		return nil, &apiError{http.StatusBadGateway, "the human subtitle has no readable cues"}
	}
	aligned, _ := subtitles.Align(src.cues, cues)
	byCue := humanByCue(src.cues, aligned)
	var sent []string // the cues sent, as toTranslate: lyrics left out
	for i := range src.cues {
		if !src.lyrics[i] {
			sent = append(sent, byCue[i])
		}
	}
	return sent[from-1 : to], nil
}

// humanByCue gives each reference cue the text of the human cues that
// overlap it most, in order.
func humanByCue(ref, human []subtitles.Cue) []string {
	out := make([]string, len(ref))
	for i, c := range subtitles.Analyze(ref, human).Cues {
		if c.Match >= 0 {
			out[c.Match] = strings.TrimSpace(out[c.Match] + "\n" + human[i].Text)
		}
	}
	return out
}

// handleLabRuns lists the lab runs.
func (s *Server) handleLabRuns(w http.ResponseWriter, r *http.Request) {
	if !s.jobsAvailable(w) {
		return
	}
	runs, err := s.ai.LabRuns(r.Context(), 100)
	if err != nil {
		slog.Error("list lab runs", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the lab runs")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

// handleLabRunDetail answers a run, its sample and every variant's result.
func (s *Server) handleLabRunDetail(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || !s.jobsAvailable(w) {
		if err != nil {
			writeError(w, http.StatusNotFound, "lab run not found")
		}
		return
	}
	d, err := s.ai.LabRunDetail(r.Context(), id)
	if errors.Is(err, ai.ErrLabRunNotFound) {
		writeError(w, http.StatusNotFound, "lab run not found")
		return
	} else if err != nil {
		slog.Error("lab run", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the lab run")
		return
	}
	writeJSON(w, http.StatusOK, d)
}
