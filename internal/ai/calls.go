package ai

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"
)

// The state of a job's OpenRouter calls (#199, storyboard 16): what waits,
// what is out (sent directly or in an OpenRouter batch), what came back, per
// step and per batch. Everything here reads SQLite and the worker's memory:
// no OpenRouter call. The worker's once-a-minute batch poll stores what
// OpenRouter says of each batch (noteBatch).

// SlowAfter is how long a batch may go without a new answer before the job
// pages say the provider is slow.
const SlowAfter = 30 * time.Minute

// CallCounts counts a job's requests (each attempt is one request).
type CallCounts struct {
	Waiting int `json:"waiting"`  // to send, not sent yet
	Sending int `json:"sending"`  // sent directly, waiting for the answer
	InBatch int `json:"in_batch"` // in an OpenRouter batch, not answered yet
	Done    int `json:"done"`
	Failed  int `json:"failed"`
	Retried int `json:"retried"` // failed ones tried again
}

// StepCalls is one step of the pipeline in the calls panel.
type StepCalls struct {
	Step  string `json:"step"`
	Model string `json:"model,omitempty"`
	// How: direct | batch | reused (a bible made before, no call) | off (not in the
	// preset) | "" (not started).
	How string `json:"how"`
	CallCounts
	StartedAt string `json:"started_at,omitempty"`
	EndedAt   string `json:"ended_at,omitempty"` // set once nothing of the step is open
}

// BatchCalls is an OpenRouter batch holding some of the jobs' requests.
type BatchCalls struct {
	JobBatch
	Mine       int    `json:"mine"` // requests of these jobs in it
	Done       int    `json:"done"` // answered so far, by OpenRouter's count
	Failed     int    `json:"failed"`
	CheckedAt  string `json:"checked_at,omitempty"`
	ProgressAt string `json:"progress_at"` // the last new answer, or when it was sent
	ExpiresAt  string `json:"expires_at,omitempty"`
	Slow       bool   `json:"slow,omitempty"`
}

// InFlight is a request sent directly and not answered yet.
type InFlight struct {
	JobID   int64  `json:"job_id"`
	Step    string `json:"step"`
	Chunk   int    `json:"chunk"`
	Attempt int    `json:"attempt"`
	SentAt  string `json:"sent_at"`
	// Why the previous attempt failed (a retry only).
	Retry string `json:"retry,omitempty"`
}

// JobCalls is the calls panel of a job, or of the jobs one plan started.
type JobCalls struct {
	CallCounts
	Requests     int          `json:"requests"`
	Steps        []StepCalls  `json:"steps"`
	Batches      []BatchCalls `json:"batches"`
	InFlight     []InFlight   `json:"in_flight"`
	StartedAt    string       `json:"started_at"`
	EndedAt      string       `json:"ended_at,omitempty"` // no job running any more
	LastAnswerAt string       `json:"last_answer_at,omitempty"`
	Now          string       `json:"now"` // the server's clock, for the ages
}

// CallSummary is a job's line on the Jobs list.
type CallSummary struct {
	CallCounts
	Requests     int         `json:"requests"`
	LastAnswerAt string      `json:"last_answer_at,omitempty"`
	Open         []OpenBatch `json:"open,omitempty"`
}

// OpenBatch is a batch not finished yet that holds some of a job's requests.
type OpenBatch struct {
	ID         string `json:"id"`
	Provider   string `json:"provider"`
	ProgressAt string `json:"progress_at"`
	Slow       bool   `json:"slow,omitempty"`
}

// sending records a direct request as sent (on) or answered (off).
func (s *Service) sending(id int64, on bool) {
	s.jobs.mu.Lock()
	defer s.jobs.mu.Unlock()
	if s.jobs.inFlight == nil {
		s.jobs.inFlight = map[int64]time.Time{}
	}
	if on {
		s.jobs.inFlight[id] = s.now()
	} else {
		delete(s.jobs.inFlight, id)
	}
}

func (s *Service) flights() map[int64]time.Time {
	s.jobs.mu.Lock()
	defer s.jobs.mu.Unlock()
	out := make(map[int64]time.Time, len(s.jobs.inFlight))
	for id, at := range s.jobs.inFlight {
		out[id] = at
	}
	return out
}

// noteBatch stores what OpenRouter said of a batch at this poll.
func (s *Service) noteBatch(ctx context.Context, id string, info BatchInfo) error {
	now := s.now().UTC().Format(time.RFC3339)
	expires := ""
	if info.ExpiresAt > 0 {
		expires = time.Unix(info.ExpiresAt, 0).UTC().Format(time.RFC3339)
	}
	_, err := s.db.ExecContext(ctx, `UPDATE ai_batches SET checked_at = ?,
			progress_at = CASE WHEN ? > done_requests THEN ? ELSE progress_at END,
			done_requests = ?, failed_requests = ?, expires_at = CASE WHEN ? <> '' THEN ? ELSE expires_at END
		WHERE id = ?`,
		now, info.RequestCounts.Completed, now, info.RequestCounts.Completed, info.RequestCounts.Failed, expires, expires, id)
	return err
}

// slow reports whether an open batch has had no new answer for SlowAfter.
func (s *Service) slow(state, submitted, progress string) bool {
	if BatchFinal(state) {
		return false
	}
	t, err := time.Parse(time.RFC3339, max(submitted, progress))
	return err == nil && s.now().Sub(t) >= SlowAfter
}

// callRow is a request without its texts.
type callRow struct {
	id, job               int64
	step, model, state    string
	batch, err            string
	chunk, attempt        int
	createdAt, finishedAt string
}

func (s *Service) callRows(ctx context.Context, where string, args ...any) ([]callRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, job_id, step, chunk, attempt, model, state, batch_id, error, created_at, finished_at
		FROM ai_job_requests WHERE `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []callRow
	for rows.Next() {
		var r callRow
		if err := rows.Scan(&r.id, &r.job, &r.step, &r.chunk, &r.attempt, &r.model, &r.state, &r.batch, &r.err, &r.createdAt, &r.finishedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// count sorts the rows into counts; retried marks failed rows tried again.
func count(rows []callRow, flying map[int64]time.Time) (CallCounts, map[int64]bool) {
	var c CallCounts
	type key struct {
		job   int64
		step  string
		chunk int
	}
	latest := map[key]int{}
	for _, r := range rows {
		k := key{r.job, r.step, r.chunk}
		latest[k] = max(latest[k], r.attempt)
	}
	retried := map[int64]bool{}
	for _, r := range rows {
		switch r.state {
		case reqPending:
			if _, ok := flying[r.id]; ok {
				c.Sending++
			} else {
				c.Waiting++
			}
		case reqSubmitted:
			if _, ok := flying[r.id]; ok {
				c.Sending++
			} else {
				c.InBatch++
			}
		case reqDone:
			c.Done++
		case reqFailed:
			c.Failed++
			if latest[key{r.job, r.step, r.chunk}] > r.attempt {
				c.Retried++
				retried[r.id] = true
			}
		}
	}
	return c, retried
}

// CallsOfJob returns the calls panel of one job.
func (s *Service) CallsOfJob(ctx context.Context, id int64) (JobCalls, error) {
	j, err := s.GetJob(ctx, id)
	if err != nil {
		return JobCalls{}, err
	}
	return s.calls(ctx, []Job{j}, `job_id = ?`, id)
}

// CallsOfJobs returns the calls panel of the jobs one plan started (jobs, all
// of the same batch).
func (s *Service) CallsOfJobs(ctx context.Context, batch string, jobs []Job) (JobCalls, error) {
	return s.calls(ctx, jobs, `job_id IN (SELECT id FROM ai_jobs WHERE batch = ?)`, batch)
}

var callSteps = []string{StepListen, StepCorrect, StepPrepare, StepTranslate, StepReview, StepEscalate}

func stepIndex(step string) int {
	if step == StepReady {
		return len(callSteps)
	}
	return slices.Index(callSteps, step)
}

func (s *Service) calls(ctx context.Context, jobs []Job, where string, arg any) (JobCalls, error) {
	out := JobCalls{Steps: []StepCalls{}, Batches: []BatchCalls{}, InFlight: []InFlight{}, Now: s.now().UTC().Format(time.RFC3339)}
	rows, err := s.callRows(ctx, where, arg)
	if err != nil {
		return out, err
	}
	flying := s.flights()
	var retried map[int64]bool
	out.CallCounts, retried = count(rows, flying)
	out.Requests = len(rows)
	running := false
	for _, j := range jobs {
		if out.StartedAt == "" || j.CreatedAt < out.StartedAt {
			out.StartedAt = j.CreatedAt
		}
		running = running || j.State == JobRunning
		out.EndedAt = max(out.EndedAt, j.UpdatedAt)
	}
	if running {
		out.EndedAt = ""
	}
	batchMode := map[int64]bool{}
	for _, j := range jobs {
		batchMode[j.ID] = j.Mode == ModeBatch
	}
	byStep := map[string][]callRow{}
	for _, r := range rows {
		byStep[r.step] = append(byStep[r.step], r)
		if r.state == reqDone {
			out.LastAnswerAt = max(out.LastAnswerAt, r.finishedAt)
		}
	}
	for _, step := range callSteps {
		st := StepCalls{Step: step}
		rs := byStep[step]
		if len(rs) == 0 && (step == StepListen || step == StepCorrect) && !slices.ContainsFunc(jobs, func(j Job) bool { return j.Steps[step].Model != "" }) {
			continue // a job from a track has neither
		}
		st.CallCounts, _ = count(rs, flying)
		models := map[string]int{}
		open := false
		for _, r := range rs {
			models[r.model]++
			if st.StartedAt == "" || r.createdAt < st.StartedAt {
				st.StartedAt = r.createdAt
			}
			st.EndedAt = max(st.EndedAt, r.finishedAt)
			if r.batch != "" || (step != StepPrepare && batchMode[r.job]) {
				st.How = "batch" // the bible is always sent directly (#197)
			} else if st.How == "" {
				st.How = "direct"
			}
			open = open || r.state == reqPending || r.state == reqSubmitted
		}
		if open {
			st.EndedAt = ""
		}
		configured, passed := false, true
		for _, j := range jobs {
			if c, ok := j.Steps[step]; ok && c.Model != "" {
				configured = true
				if st.Model == "" {
					st.Model = c.Model
				}
			}
			if stepIndex(j.Step) <= stepIndex(step) && j.State == JobRunning {
				passed = false
			}
		}
		if len(models) > 0 {
			st.Model = ""
			for m, n := range models {
				if st.Model == "" || n > models[st.Model] || (n == models[st.Model] && m < st.Model) {
					st.Model = m
				}
			}
		}
		switch {
		case len(rs) > 0:
		case !configured:
			st.How = "off"
		case step == StepPrepare && passed:
			st.How = "reused"
		}
		out.Steps = append(out.Steps, st)
	}
	// The batches, with how many of these requests each holds.
	brows, err := s.db.QueryContext(ctx, `SELECT b.id, b.model, b.state, b.provider, b.requests, b.cost, b.submitted_at, b.finished_at,
			b.checked_at, b.progress_at, b.done_requests, b.failed_requests, b.expires_at, COUNT(r.id)
		FROM ai_batches b JOIN ai_job_requests r ON r.batch_id = b.id WHERE r.`+where+`
		GROUP BY b.id ORDER BY b.submitted_at, b.id`, arg)
	if err != nil {
		return out, err
	}
	defer func() { _ = brows.Close() }()
	for brows.Next() {
		var b BatchCalls
		if err := brows.Scan(&b.ID, &b.Model, &b.State, &b.Provider, &b.Requests, &b.Cost, &b.SubmittedAt, &b.FinishedAt,
			&b.CheckedAt, &b.ProgressAt, &b.Done, &b.Failed, &b.ExpiresAt, &b.Mine); err != nil {
			return out, err
		}
		b.ProgressAt = max(b.SubmittedAt, b.ProgressAt)
		b.Slow = s.slow(b.State, b.SubmittedAt, b.ProgressAt)
		out.Batches = append(out.Batches, b)
	}
	if err := brows.Err(); err != nil {
		return out, err
	}
	// The requests in flight, with why a retry is one.
	failed := map[[3]any]string{}
	for _, r := range rows {
		if r.state == reqFailed && retried[r.id] {
			failed[[3]any{r.job, r.step, r.chunk}] = r.err
		}
	}
	for _, r := range rows {
		at, ok := flying[r.id]
		if !ok {
			continue
		}
		f := InFlight{JobID: r.job, Step: r.step, Chunk: r.chunk, Attempt: r.attempt, SentAt: at.UTC().Format(time.RFC3339)}
		if r.attempt > 1 {
			f.Retry = shortReason(failed[[3]any{r.job, r.step, r.chunk}])
		}
		out.InFlight = append(out.InFlight, f)
	}
	slices.SortFunc(out.InFlight, func(a, b InFlight) int { return cmp.Compare(a.SentAt, b.SentAt) })
	if len(out.InFlight) > 20 {
		out.InFlight = out.InFlight[:20]
	}
	return out, nil
}

// shortReason keeps the first line of an error, cut to 120 characters.
func shortReason(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	if r := []rune(s); len(r) > 120 {
		s = string(r[:119]) + "…"
	}
	return s
}

// CallSummaries returns the Jobs list line of each job of ids.
func (s *Service) CallSummaries(ctx context.Context, ids []int64) (map[int64]CallSummary, error) {
	out := map[int64]CallSummary{}
	if len(ids) == 0 {
		return out, nil
	}
	in := strings.Repeat("?,", len(ids))
	in = in[:len(in)-1]
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.callRows(ctx, `job_id IN (`+in+`)`, args...)
	if err != nil {
		return nil, err
	}
	flying := s.flights()
	byJob := map[int64][]callRow{}
	for _, r := range rows {
		byJob[r.job] = append(byJob[r.job], r)
	}
	for id, rs := range byJob {
		sum := CallSummary{Requests: len(rs)}
		sum.CallCounts, _ = count(rs, flying)
		for _, r := range rs {
			if r.state == reqDone {
				sum.LastAnswerAt = max(sum.LastAnswerAt, r.finishedAt)
			}
		}
		out[id] = sum
	}
	brows, err := s.db.QueryContext(ctx, `SELECT DISTINCT r.job_id, b.id, b.provider, b.state, b.submitted_at, b.progress_at
		FROM ai_batches b JOIN ai_job_requests r ON r.batch_id = b.id
		WHERE r.state = 'submitted' AND b.state NOT IN ('completed', 'failed', 'expired', 'cancelled') AND r.job_id IN (`+in+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = brows.Close() }()
	for brows.Next() {
		var id int64
		var b OpenBatch
		var state, submitted string
		if err := brows.Scan(&id, &b.ID, &b.Provider, &state, &submitted, &b.ProgressAt); err != nil {
			return nil, err
		}
		b.ProgressAt = max(submitted, b.ProgressAt)
		b.Slow = s.slow(state, submitted, b.ProgressAt)
		sum := out[id]
		sum.Open = append(sum.Open, b)
		out[id] = sum
	}
	return out, brows.Err()
}
