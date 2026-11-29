package server

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/metadatarr/metadatarr/internal/ai"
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

// handleJobs lists the jobs (?state=running|ready|failed|cancelled), with
// what jobs spent this month and the OpenRouter balance (null if unknown).
func (s *Server) handleJobs(w http.ResponseWriter, r *http.Request) {
	if !s.jobsAvailable(w) {
		return
	}
	ctx := r.Context()
	state := r.URL.Query().Get("state")
	switch state {
	case "", ai.JobRunning, ai.JobReady, ai.JobFailed, ai.JobCancelled:
	default:
		writeError(w, http.StatusBadRequest, "state must be running, ready, failed or cancelled")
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
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs, "running": running, "spent_month": spent, "balance": balance})
}

// handleActiveJobs counts the running jobs (the nav bar's badge).
func (s *Server) handleActiveJobs(w http.ResponseWriter, r *http.Request) {
	if s.ai == nil {
		writeJSON(w, http.StatusOK, map[string]int{"running": 0})
		return
	}
	running, _, err := s.ai.JobCounts(r.Context(), time.Now())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the jobs")
		return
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
