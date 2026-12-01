package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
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
	Kind      string `json:"kind"` // find_subtitles | bulk
	Title     string `json:"title"`
	State     string `json:"state"` // running | ready (finished, or waiting for a review)
	Step      string `json:"step"`
	Until     string `json:"until,omitempty"` // a quota pause ends then (RFC 3339)
	Href      string `json:"href"`            // its page
	UpdatedAt string `json:"updated_at"`
}

// otherJobs lists them, with state (if set) as a filter.
func (s *Server) otherJobs(ctx context.Context, state string) []otherJob {
	var out []otherJob
	if b, err := s.subtitles.GetBatch(ctx); err == nil && b.State != "" {
		j := otherJob{Kind: "find_subtitles", Title: fmt.Sprintf("Find subtitles · %d item%s", len(b.Items), plural(len(b.Items))),
			State: ai.JobRunning, Href: "/subtitles/batch", UpdatedAt: b.StartedAt}
		done, drafts, skipped, kept := 0, 0, 0, 0
		for _, it := range b.Items {
			if it.Status != subtitles.BatchPending {
				done++
			}
			if it.DraftID != "" && it.SavedAt == "" {
				drafts++
			}
			switch it.Status {
			case subtitles.BatchSkipped:
				skipped++
			case subtitles.BatchKept:
				kept++
			}
		}
		switch b.State {
		case subtitles.BatchPaused:
			j.Step, j.Until = fmt.Sprintf("waiting for the download quota (%d / %d)", done, len(b.Items)), b.PausedUntil
		case subtitles.BatchDone:
			j.State, j.Step = ai.JobReady, fmt.Sprintf("%d draft%s to apply, %d skipped", drafts, plural(drafts), skipped)
			if kept > 0 {
				j.Step = fmt.Sprintf("%d kept in Plex, ", kept) + j.Step
			}
		default:
			j.Step = fmt.Sprintf("searching %d / %d", done, len(b.Items))
		}
		out = append(out, j)
	}
	s.bulk.mu.Lock()
	if job := s.bulk.job; job != nil {
		name := map[string]string{bulkMatch: "Confirm TMDB matches", bulkLogo: "Best logo", bulkPoster: "Best poster",
			bulkBackground: "Best backdrop", bulkAIText: "AI " + job.Field, bulkSubtitles: "Apply subtitle drafts"}[job.Action]
		j := otherJob{Kind: "bulk", Title: fmt.Sprintf("%s · %d item%s", name, len(job.Items), plural(len(job.Items))),
			State: ai.JobRunning, Href: "/bulk", UpdatedAt: job.UpdatedAt}
		count := map[string]int{}
		for _, it := range job.Items {
			count[it.Status]++
		}
		switch job.State {
		case bulkPreparing:
			j.Step = fmt.Sprintf("preparing %d / %d", len(job.Items)-count[bulkPending], len(job.Items))
		case bulkApplying:
			j.Step = fmt.Sprintf("applying %d / %d", count[bulkApplied]+count[bulkFailed], count[bulkApplied]+count[bulkFailed]+count[bulkReady])
		case bulkReady:
			j.State, j.Step = ai.JobReady, fmt.Sprintf("%d change%s to review", count[bulkReady], plural(count[bulkReady]))
		default:
			j.State, j.Step = ai.JobReady, fmt.Sprintf("%d applied, %d failed", count[bulkApplied], count[bulkFailed])
		}
		out = append(out, j)
	}
	s.bulk.mu.Unlock()
	return slices.DeleteFunc(out, func(j otherJob) bool { return state != "" && j.State != state })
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

// handleJobs lists the jobs (?state=running|ready|failed|cancelled), with
// what jobs spent this month and the OpenRouter balance (null if unknown).
// "others" are the Find subtitles batch and the batch action, which need no AI.
func (s *Server) handleJobs(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	state := r.URL.Query().Get("state")
	switch state {
	case "", ai.JobRunning, ai.JobReady, ai.JobFailed, ai.JobCancelled:
	default:
		writeError(w, http.StatusBadRequest, "state must be running, ready, failed or cancelled")
		return
	}
	others := s.otherJobs(ctx, state)
	if s.ai == nil {
		writeJSON(w, http.StatusOK, map[string]any{"jobs": []ai.Job{}, "others": others, "running": runningOthers(s.otherJobs(ctx, "")),
			"spent_month": 0, "balance": nil})
		return
	}
	jobs, err := s.ai.Jobs(ctx, state, 500)
	if err != nil {
		slog.Error("list ai jobs", "err", err)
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
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs, "others": others, "running": running, "spent_month": spent, "balance": balance})
}

// handleActiveJobs counts the running jobs (the nav bar's badge).
func (s *Server) handleActiveJobs(w http.ResponseWriter, r *http.Request) {
	running := runningOthers(s.otherJobs(r.Context(), ""))
	if s.ai != nil {
		n, _, err := s.ai.JobCounts(r.Context(), time.Now())
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not read the jobs")
			return
		}
		running += n
	}
	writeJSON(w, http.StatusOK, map[string]int{"running": running})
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
	writeJSON(w, http.StatusOK, map[string]any{"job": j, "requests": reqs, "batches": batches, "prefix": prefix})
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
