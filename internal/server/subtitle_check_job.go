package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// The ✦ AI check job (#157, storyboard 10f): for each item, the sync of the
// subtitle Plex has (as it is, free), then the AI reads about 30 of its lines
// against the reference (AI checks, #84), then the final score is saved
// (AIChecksScore: the same formula as downloads and translations, #158). It only
// reads from Plex and writes nothing there. One job at a time; from an item
// page it is a batch of 1.

const (
	checkPending = "pending"
	checkDone    = "done"
	checkSkipped = "skipped"
	checkFailed  = "failed"
)

type checkItem struct {
	RatingKey string             `json:"rating_key"`
	Lang      string             `json:"lang"`
	Title     string             `json:"title"`
	Status    string             `json:"status"` // pending | done | skipped | failed
	Step      string             `json:"step,omitempty"`
	Reason    string             `json:"reason,omitempty"`
	Check     *subtitles.AICheck `json:"check,omitempty"`
}

type checkJob struct {
	ID        int         `json:"id"`
	State     string      `json:"state"` // running | done
	StartedAt string      `json:"started_at"`
	UpdatedAt string      `json:"updated_at"`
	Items     []checkItem `json:"items"`
}

type checkRunner struct {
	mu     sync.Mutex
	job    *checkJob
	cancel context.CancelFunc
}

func (s *Server) handleGetCheckJob(w http.ResponseWriter, _ *http.Request) {
	s.checkRun.mu.Lock()
	defer s.checkRun.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"job": s.checkRun.job, "checks_min": s.aiChecksMin(context.Background())})
}

// handleStartCheckJob starts an AI check of the items. Body: {"keys": ["…"]}.
func (s *Server) handleStartCheckJob(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var body struct {
		Keys []string `json:"keys"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Keys) == 0 || len(body.Keys) > 5000 {
		writeError(w, http.StatusBadRequest, `body must be {"keys": ["…"]} (1 to 5000 items)`)
		return
	}
	if body.Keys = s.dropIgnored(r.Context(), body.Keys); len(body.Keys) == 0 {
		writeError(w, http.StatusBadRequest, "every one of these items is ignored")
		return
	}
	if !s.aiReady(r.Context()) {
		writeError(w, http.StatusConflict, "AI is not set up for subtitles: add an OpenRouter key and a subtitle model in Settings")
		return
	}
	s.checkRun.mu.Lock()
	defer s.checkRun.mu.Unlock()
	if s.checkRun.job != nil && s.checkRun.job.State == "running" {
		writeError(w, http.StatusConflict, "an AI check is already running")
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	job := &checkJob{ID: 1, State: "running", StartedAt: now, UpdatedAt: now}
	if s.checkRun.job != nil {
		job.ID = s.checkRun.job.ID + 1
	}
	seen := map[string]bool{}
	for _, k := range body.Keys {
		if seen[k] {
			continue
		}
		seen[k] = true
		it := checkItem{RatingKey: k, Status: checkPending, Title: k}
		if d, err := s.checks.Detail(r.Context(), k); err == nil {
			it.Title, it.Lang = jobTitle(d), d.TargetLanguage
		}
		job.Items = append(job.Items, it)
	}
	s.checkRun.job = job
	ctx, cancel := context.WithCancel(s.bg.Context())
	s.checkRun.cancel = cancel
	s.bg.Go(func() { s.runCheckJob(ctx, job) })
	writeJSON(w, http.StatusAccepted, map[string]any{"job": job})
}

// handleClearCheckJob stops the job and forgets it (the scores stay).
func (s *Server) handleClearCheckJob(w http.ResponseWriter, _ *http.Request) {
	s.checkRun.mu.Lock()
	defer s.checkRun.mu.Unlock()
	if s.checkRun.cancel != nil {
		s.checkRun.cancel()
	}
	s.checkRun.job, s.checkRun.cancel = nil, nil
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) runCheckJob(ctx context.Context, job *checkJob) {
	for i := range job.Items {
		if ctx.Err() != nil {
			return
		}
		it := job.Items[i]
		s.setCheckItem(job, i, func(x *checkItem) { x.Step = "measure" })
		c, reason, err := s.aiCheckItem(ctx, it.RatingKey, func(step string) { s.setCheckItem(job, i, func(x *checkItem) { x.Step = step }) })
		s.setCheckItem(job, i, func(x *checkItem) {
			x.Step = ""
			switch {
			case err != nil:
				x.Status, x.Reason = checkFailed, err.Error()
			case c == nil:
				x.Status, x.Reason = checkSkipped, reason
			default:
				x.Status, x.Check, x.Lang = checkDone, &c.AICheck, cmpOr(x.Lang, c.Lang)
			}
		})
	}
	s.checkRun.mu.Lock()
	job.State, job.UpdatedAt = "done", time.Now().UTC().Format(time.RFC3339)
	s.checkRun.mu.Unlock()
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (s *Server) setCheckItem(job *checkJob, i int, f func(*checkItem)) {
	s.checkRun.mu.Lock()
	defer s.checkRun.mu.Unlock()
	f(&job.Items[i])
	job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
}

// checkedAI is an AI check with the language it was made in.
type checkedAI struct {
	subtitles.AICheck
	Lang string `json:"-"`
}

// aiCheckItem measures the item's subtitle as Plex plays it, has the AI read its
// lines against the reference and stores the final score. A nil result with a
// reason: nothing to check.
func (s *Server) aiCheckItem(ctx context.Context, key string, step func(string)) (*checkedAI, string, error) {
	d, err := s.checks.Detail(ctx, key)
	if err != nil {
		return nil, "", errors.New("not in the library any more")
	}
	if d.TargetLanguage == "" {
		return nil, "the library has no language", nil
	}
	st, err := s.newStudio(ctx, d)
	if err != nil {
		return nil, "", err
	}
	streams, err := st.streams(ctx)
	if err != nil {
		return nil, "", err
	}
	c, apiErr := s.measureSync(ctx, st, streams)
	if apiErr != nil {
		return nil, "", errors.New(apiErr.msg)
	}
	switch {
	case c.StreamID == 0:
		return nil, "no subtitle in the library language", nil
	case c.Status == subtitles.SyncChecked || c.Fit == subtitles.FitEmbedded:
	default:
		return nil, "no reference to check it against", nil
	}
	if err := s.subtitles.SaveSync(ctx, key, &c); err != nil {
		slog.Error("save subtitle sync check", "err", err)
	}
	ref := c.ReferenceID
	if ref == 0 {
		ref = pickReference(streams, st.prefs, c.Lang)
	}
	i := slices.IndexFunc(streams, func(x subtitleStream) bool { return x.ID == ref })
	if ref == 0 || i < 0 {
		return nil, "no reference to check it against", nil
	}
	if streams[i].TimingOnly && !streams[i].AIText {
		return nil, "the reference is a picture subtitle (PGS): read its text first", nil
	}
	if t := slices.IndexFunc(streams, func(x subtitleStream) bool { return x.ID == c.StreamID }); t < 0 || !streams[t].Readable {
		return nil, "its subtitle is a picture or can't be read (embedded in sync by design)", nil
	}
	refData, apiErr := st.readTrackOf(ctx, streams, ref)
	if apiErr != nil {
		return nil, "", errors.New(apiErr.msg)
	}
	data, apiErr := st.readTrackOf(ctx, streams, c.StreamID)
	if apiErr != nil {
		return nil, "", errors.New(apiErr.msg)
	}
	refCues, err1 := subtitles.Parse(refData)
	cues, err2 := subtitles.Parse(data)
	if err1 != nil || err2 != nil {
		return nil, "", errors.New("a subtitle could not be read")
	}
	aligned, _ := subtitles.Align(refCues, cues)
	step("ai")
	v, err := s.aiCheckOf(ctx, st, subtitles.Draft{Lang: c.Lang, ReferenceID: ref, Reference: refCues, Cues: aligned})
	if err != nil {
		return nil, "", err
	}
	sync := c.Score // as Plex plays it (embedded: 100)
	out := &checkedAI{Lang: c.Lang, AICheck: subtitles.AICheck{StreamID: c.StreamID, Sync: sync, Verdict: v.Kind,
		Confidence: v.Confidence, Reason: v.Reason, Score: subtitles.AIChecksScore(sync, v.Kind, v.Confidence),
		Lines: len(checkPairs(subtitles.Draft{Reference: refCues, Cues: aligned}, subtitles.Analyze(refCues, aligned))),
		Bad:   len(v.Bad), Cost: v.Cost, Model: v.Model}}
	step("score")
	if err := s.subtitles.SaveAICheck(ctx, key, c.Lang, &out.AICheck); err != nil {
		return nil, "", err
	}
	return out, "", nil
}
