package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// The Jobs page (#40): AI subtitle translations running now or through
// OpenRouter's Batch API, with every step, request, token and cost. These
// routes only read and steer jobs; nothing here talks to Plex.

func (s *Server) jobsAvailable(w http.ResponseWriter) bool {
	if s.ai == nil {
		writeError(w, http.StatusConflict, "AI assist is not available")
		return false
	}
	return true
}

func monthStart(now time.Time) time.Time {
	return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
}

// otherJob is background work listed on the Jobs page beside the AI
// translations (#59): the Find subtitles batch and the batch action from a list.
type otherJob struct {
	Kind      string `json:"kind"` // find_subtitles | bulk | ai_check | import_subtitles
	Title     string `json:"title"`
	State     string `json:"state"` // running | ready (finished, or waiting for a review)
	Step      string `json:"step"`
	Until     string `json:"until,omitempty"` // a quota pause ends then (RFC 3339)
	Href      string `json:"href"`            // its page
	UpdatedAt string `json:"updated_at"`
	Items     int    `json:"items"`
	Done      int    `json:"done"` // of Total, while it runs
	Total     int    `json:"total"`
	Waiting   bool   `json:"waiting,omitempty"` // finished, with something to review (#157)
}

// otherJobs lists them, with state (if set) as a filter.
func (s *Server) otherJobs(ctx context.Context, state string) []otherJob {
	out := []otherJob{}
	if b, err := s.subtitles.GetBatch(ctx); err == nil && b.State != "" {
		j := otherJob{Kind: "find_subtitles", Title: fmt.Sprintf("%d item%s", len(b.Items), plural(len(b.Items))),
			State: ai.JobRunning, Href: "/jobs/find", UpdatedAt: b.StartedAt, Items: len(b.Items)}
		if len(b.Items) == 1 {
			it := b.Items[0]
			j.Title = it.Title
			if it.Type == "episode" {
				j.Title = fmt.Sprintf("%s S%02dE%02d", it.ShowTitle, it.SeasonIndex, it.EpisodeIndex)
			}
		}
		done, drafts, skipped, inPlex := 0, 0, 0, 0
		for _, it := range b.Items {
			if it.Status != subtitles.BatchPending {
				done++
			}
			if it.DraftID != "" && it.SavedAt == "" {
				drafts++
			}
			switch {
			case it.Status == subtitles.BatchSkipped:
				skipped++
			case it.Status == subtitles.BatchKept || it.Status == subtitles.BatchWritten || it.SavedAt != "":
				inPlex++
			}
		}
		j.Done, j.Total = done, len(b.Items)
		switch b.State {
		case subtitles.BatchPaused:
			j.Step, j.Until = fmt.Sprintf("paused at %d / %d", done, len(b.Items)), b.PausedUntil
		case subtitles.BatchDone:
			var parts []string
			for _, p := range []struct {
				n    int
				what string
			}{{inPlex, "in Plex"}, {drafts, "to check"}, {skipped, "not found"}} {
				if p.n > 0 {
					parts = append(parts, fmt.Sprintf("%d %s", p.n, p.what))
				}
			}
			j.State, j.Step, j.Waiting = ai.JobReady, strings.Join(parts, ", "), drafts > 0
		default:
			j.Step = fmt.Sprintf("searching %d / %d", done, len(b.Items))
		}
		out = append(out, j)
	}
	s.checkRun.mu.Lock()
	if job := s.checkRun.job; job != nil {
		j := otherJob{Kind: "ai_check", Title: fmt.Sprintf("%d item%s", len(job.Items), plural(len(job.Items))),
			State: ai.JobRunning, Href: "/jobs/check", UpdatedAt: job.UpdatedAt, Items: len(job.Items)}
		count := map[string]int{}
		var scores []int
		for _, it := range job.Items {
			count[it.Status]++
			if it.Check != nil {
				scores = append(scores, it.Check.Score)
			}
		}
		if job.State == "running" {
			j.Done, j.Total = len(job.Items)-count[checkPending], len(job.Items)
			j.Step = fmt.Sprintf("checking %d / %d", j.Done, j.Total)
		} else {
			j.State, j.Step = ai.JobReady, fmt.Sprintf("%d scored", count[checkDone])
			if len(scores) > 0 {
				slices.Sort(scores)
				j.Step += fmt.Sprintf(", median score %d", scores[len(scores)/2])
			}
			if n := count[checkSkipped] + count[checkFailed]; n > 0 {
				j.Step += fmt.Sprintf(", %d not checked", n)
			}
		}
		if len(job.Items) == 1 {
			j.Title = job.Items[0].Title
		}
		out = append(out, j)
	}
	s.checkRun.mu.Unlock()
	s.bulk.mu.Lock()
	if job := s.bulk.job; job != nil {
		name := map[string]string{bulkMatch: "Confirm matches", bulkLogo: "Add logos", bulkPoster: "Add posters",
			bulkBackground: "Add backgrounds", bulkAIText: "Translate each " + job.Field}[job.Action]
		j := otherJob{Kind: "bulk", Title: fmt.Sprintf("%s, %d item%s", name, len(job.Items), plural(len(job.Items))),
			State: ai.JobRunning, Href: "/review/batch", UpdatedAt: job.UpdatedAt, Items: len(job.Items)}
		count, queued := map[string]int{}, 0
		for _, it := range job.Items {
			count[it.Status]++
			if it.Queued {
				queued++
			}
		}
		switch job.State {
		case bulkPreparing:
			j.Done, j.Total = len(job.Items)-count[bulkPending], len(job.Items)
			j.Step = fmt.Sprintf("preparing %d / %d", j.Done, j.Total)
		case bulkApplying:
			j.Done = count[bulkApplied] + count[bulkFailed]
			j.Total = j.Done + queued
			j.Step = fmt.Sprintf("applying %d / %d", j.Done, j.Total)
		case bulkReady:
			j.State, j.Step, j.Waiting = ai.JobReady, fmt.Sprintf("%d change%s to check", count[bulkReady], plural(count[bulkReady])), true
		default:
			j.State, j.Step = ai.JobReady, fmt.Sprintf("%d written, %d failed", count[bulkApplied], count[bulkFailed])
		}
		out = append(out, j)
	}
	s.bulk.mu.Unlock()
	if recent, err := s.subtitles.Imports().Recent(ctx); err == nil {
		for _, im := range recent {
			d := im.Data
			j := otherJob{Kind: "import_subtitles", Title: fmt.Sprintf("%s, %d file%s", d.ShowTitle, len(d.Results), plural(len(d.Results))), State: ai.JobReady,
				Href: "/library?import=" + im.ID, UpdatedAt: im.UpdatedAt, Items: len(d.Results)}
			done, failed := 0, 0
			for _, r := range d.Results {
				switch r.Status {
				case "uploaded":
					done++
				case "failed":
					failed++
				}
			}
			if im.State == subtitles.ImportUploading {
				j.State, j.Done, j.Total = ai.JobRunning, done+failed, len(d.Results)
				j.Step = fmt.Sprintf("uploading %d / %d", j.Done, j.Total)
			} else {
				j.Step = fmt.Sprintf("%d uploaded", done)
				if failed > 0 {
					j.Step += fmt.Sprintf(", %d failed", failed)
				}
			}
			out = append(out, j)
		}
	}
	return slices.DeleteFunc(out, func(j otherJob) bool { return state != "" && j.State != state })
}

// Outcomes of a finished AI translation (#138): where its subtitle is now,
// read from its draft (nothing more is stored).
const (
	outcomeUploaded  = "uploaded"  // written to Plex, by the AI checks or by you
	outcomeInReview  = "in_review" // the draft waits in review
	outcomeDiscarded = "discarded" // the draft was rejected: nothing written
)

// jobView is a job with what became of its draft.
type jobView struct {
	ai.Job
	Outcome   string `json:"outcome,omitempty"`
	WrittenBy string `json:"written_by,omitempty"` // subtitles.WrittenByYou or WrittenByAIChecks
	AIScore   int    `json:"ai_score,omitempty"`   // the AI checks score it was written with
	// Its AI checks score (#158, also in the list), and, detail only: started to be
	// written to Plex on its own, the minimum, and why it waits in review ("" = no reason).
	AutoWrite   bool   `json:"auto_write,omitempty"`
	ChecksScore *int   `json:"checks_score,omitempty"`
	ChecksMin   int    `json:"checks_min,omitempty"`
	Held        string `json:"held,omitempty"`
	// Where its OpenRouter requests are (#199): the Jobs list line.
	Calls *ai.CallSummary `json:"calls,omitempty"`
}

// jobViews adds the outcome of each finished translation.
func (s *Server) jobViews(ctx context.Context, jobs []ai.Job) ([]jobView, error) {
	var ids []string
	for _, j := range jobs {
		if j.Kind != ai.JobKindLab && j.State == ai.JobReady && j.DraftID != "" {
			ids = append(ids, j.DraftID)
		}
	}
	states, err := s.subtitles.DraftStates(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]jobView, len(jobs))
	for i, j := range jobs {
		v := jobView{Job: j}
		if j.Kind != ai.JobKindLab && j.State == ai.JobReady && j.DraftID != "" {
			switch st, ok := states[j.DraftID]; {
			case !ok:
				v.Outcome = outcomeDiscarded
			case st.SavedAt != "":
				v.Outcome, v.WrittenBy = outcomeUploaded, st.WrittenBy
				if st.WrittenBy == subtitles.WrittenByAIChecks {
					v.AIScore = st.AIScore
				}
			default:
				v.Outcome = outcomeInReview
			}
			if st, ok := states[j.DraftID]; ok && st.AIScore >= 0 {
				score := st.AIScore
				v.ChecksScore = &score
			}
		}
		out[i] = v
	}
	return out, nil
}

// heldNotes start the log lines of a translation written to Plex on its own
// that stayed in review (autoWriteTranslation).
var heldNotes = []string{"left for review:", "not written to Plex"}

// jobDetailView adds the detail page's AI checks fields.
func (s *Server) jobDetailView(ctx context.Context, j ai.Job) (jobView, error) {
	vs, err := s.jobViews(ctx, []ai.Job{j})
	if err != nil {
		return jobView{}, err
	}
	v := vs[0]
	var p jobPayload
	_ = json.Unmarshal(j.Payload, &p)
	v.AutoWrite = p.AutoWrite
	if j.Kind == ai.JobKindLab || j.State != ai.JobReady {
		return v, nil
	}
	v.ChecksMin = s.aiChecksMin(ctx)
	score := -1
	if j.DraftID != "" {
		if states, err := s.subtitles.DraftStates(ctx, []string{j.DraftID}); err == nil {
			if st, ok := states[j.DraftID]; ok && st.AIScore >= 0 {
				score = st.AIScore
				v.ChecksScore = &score
			}
		}
	}
	if v.AutoWrite && v.Outcome == outcomeInReview {
		for _, l := range slices.Backward(j.Log) {
			if slices.ContainsFunc(heldNotes, func(p string) bool { return strings.HasPrefix(l.Msg, p) }) {
				v.Held = l.Msg
				break
			}
		}
		if v.Held == "" && score >= 0 && score < v.ChecksMin {
			v.Held = fmt.Sprintf("left for review: AI checks %d < %d", score, v.ChecksMin)
		}
	}
	return v, nil
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func runningOthers(others []otherJob) int {
	n := 0
	for _, j := range others {
		if j.State == ai.JobRunning {
			n++
		}
	}
	return n
}

// handleJobs lists the jobs (?state=running|ready|failed|cancelled, or a
// finished translation's outcome: in_review|uploaded), with what jobs spent
// this month and the OpenRouter balance (null if unknown). "others" are the
// Find subtitles batch and the batch action, which need no AI; a finished one
// is listed under in_review.
func (s *Server) handleJobs(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	state, outcome := r.URL.Query().Get("state"), ""
	switch state {
	case "", ai.JobRunning, ai.JobReady, ai.JobFailed, ai.JobCancelled:
	case outcomeInReview, outcomeUploaded:
		state, outcome = ai.JobReady, state
	default:
		writeError(w, http.StatusBadRequest, "state must be running, ready, in_review, uploaded, failed or cancelled")
		return
	}
	others := []otherJob{}
	if outcome != outcomeUploaded {
		others = s.otherJobs(ctx, state)
	}
	if s.ai == nil {
		writeJSON(w, http.StatusOK, map[string]any{"jobs": []jobView{}, "others": others, "plans": []planViewOut{}, "running": runningOthers(s.otherJobs(ctx, "")),
			"spent_month": 0, "balance": nil})
		return
	}
	list, err := s.ai.Jobs(ctx, state, 500)
	if err != nil {
		slog.Error("list ai jobs", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the jobs")
		return
	}
	jobs, err := s.jobViews(ctx, list)
	if err != nil {
		slog.Error("read job drafts", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the jobs")
		return
	}
	if outcome != "" {
		jobs = slices.DeleteFunc(jobs, func(j jobView) bool { return j.Outcome != outcome })
	}
	if err := s.addCalls(ctx, jobs); err != nil {
		slog.Error("read job calls", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the jobs")
		return
	}
	running, spent, err := s.ai.JobCounts(ctx, monthStart(time.Now()))
	if err != nil {
		slog.Error("count ai jobs", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the jobs")
		return
	}
	var balance *float64
	if c, _, err := s.ai.Client(ctx); err == nil {
		if cr, err := c.Credits(ctx); err == nil {
			b := cr.Total - cr.Usage
			balance = &b
		}
	}
	running += runningOthers(s.otherJobs(ctx, ""))
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs, "others": others, "plans": s.planRows(ctx), "running": running, "spent_month": spent, "balance": balance})
}

func jobID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "job not found")
		return 0, false
	}
	return id, true
}

func jobError(w http.ResponseWriter, err error) {
	if errors.Is(err, ai.ErrJobNotFound) {
		writeError(w, http.StatusNotFound, "job not found")
		return
	}
	slog.Error("ai job", "err", err)
	writeError(w, http.StatusInternalServerError, "could not read the job")
}

// handleJob answers a job with its requests, batches, the shared prompt
// prefix and the source cues (to show the review's corrections).
func (s *Server) handleJob(w http.ResponseWriter, r *http.Request) {
	id, ok := jobID(w, r)
	if !ok || !s.jobsAvailable(w) {
		return
	}
	j, reqs, batches, prefix, err := s.ai.JobDetail(r.Context(), id)
	if err != nil {
		jobError(w, err)
		return
	}
	v, err := s.jobDetailView(r.Context(), j)
	if err != nil {
		jobError(w, err)
		return
	}
	calls, err := s.ai.CallsOfJob(r.Context(), id)
	if err != nil {
		jobError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": v, "requests": reqs, "batches": batches, "prefix": prefix, "calls": calls})
}

// addCalls sets the Jobs list line of each job (#199).
func (s *Server) addCalls(ctx context.Context, jobs []jobView) error {
	ids := make([]int64, len(jobs))
	for i, j := range jobs {
		ids[i] = j.ID
	}
	sums, err := s.ai.CallSummaries(ctx, ids)
	if err != nil {
		return err
	}
	for i := range jobs {
		if c, ok := sums[jobs[i].ID]; ok {
			jobs[i].Calls = &c
		}
	}
	return nil
}

// handleJobGroup answers the jobs one plan started (#157) with their
// OpenRouter calls (#199). Unlike the Jobs list it asks OpenRouter nothing (no
// balance), so its page can refresh it every few seconds.
func (s *Server) handleJobGroup(w http.ResponseWriter, r *http.Request) {
	if !s.jobsAvailable(w) {
		return
	}
	ctx := r.Context()
	batch := r.PathValue("batch")
	list, err := s.ai.JobsOfBatch(ctx, batch)
	if err != nil {
		jobError(w, err)
		return
	}
	jobs, err := s.jobViews(ctx, list)
	if err != nil {
		jobError(w, err)
		return
	}
	calls, err := s.ai.CallsOfJobs(ctx, batch, list)
	if err != nil {
		jobError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs, "calls": calls})
}

func (s *Server) handleCancelJob(w http.ResponseWriter, r *http.Request) {
	id, ok := jobID(w, r)
	if !ok || !s.jobsAvailable(w) {
		return
	}
	j, err := s.ai.CancelJob(r.Context(), id)
	if err != nil {
		jobError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": j})
}

func (s *Server) handleRetryJob(w http.ResponseWriter, r *http.Request) {
	id, ok := jobID(w, r)
	if !ok || !s.jobsAvailable(w) {
		return
	}
	j, err := s.ai.RetryJob(r.Context(), id)
	if err != nil {
		jobError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": j})
}

// maxRetryJobs caps one "retry several" call (#150).
const maxRetryJobs = 500

// handleRetryJobs retries several failed jobs at once (#150, storyboard 07),
// each as the job page's Retry does. A job that is not failed (or unknown)
// is skipped and named in "skipped".
func (s *Server) handleRetryJobs(w http.ResponseWriter, r *http.Request) {
	if !s.jobsAvailable(w) {
		return
	}
	var body struct {
		IDs []int64 `json:"ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.IDs) == 0 || len(body.IDs) > maxRetryJobs {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("ids must list 1 to %d jobs", maxRetryJobs))
		return
	}
	ctx := r.Context()
	retried, skipped := []int64{}, []int64{}
	for _, id := range slices.Compact(slices.Sorted(slices.Values(body.IDs))) {
		j, err := s.ai.GetJob(ctx, id)
		if errors.Is(err, ai.ErrJobNotFound) || (err == nil && j.State != ai.JobFailed) {
			skipped = append(skipped, id)
			continue
		}
		if err == nil {
			j, err = s.ai.RetryJob(ctx, id)
		}
		if err != nil {
			jobError(w, err)
			return
		}
		if j.State == ai.JobRunning {
			retried = append(retried, id)
		} else {
			skipped = append(skipped, id)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"retried": retried, "skipped": skipped})
}
