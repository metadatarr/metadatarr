package ai

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Subtitle translation jobs (#40). A job goes through the pipeline's steps;
// each step is one or more requests (rows of ai_job_requests). In "now" mode
// the worker sends them at once; in "batch" mode it groups the pending
// requests of every batch job by model into one OpenRouter batch, polls it
// and stores the answers as they come. Everything lives in SQLite, so a
// restart picks up where it stopped. Nothing here writes to Plex: a finished
// job hands its texts to OnJobReady (the studio makes a draft of them).

// Job modes and states.
const (
	JobKindSubtitle = "subtitle_translation"
	// JobKindLab is a translation lab test (#42): its steps come from the
	// variant, it makes no draft, fills no translation cache and saves no bible.
	JobKindLab = "subtitle_lab"

	ModeNow   = "now"
	ModeBatch = "batch"

	JobRunning   = "running"
	JobReady     = "ready"
	JobFailed    = "failed"
	JobCancelled = "cancelled"

	reqPending   = "pending"
	reqSubmitted = "submitted"
	reqDone      = "done"
	reqFailed    = "failed"

	// maxAttempts is how many times a request is tried before its job fails
	// (one more when the last try reasoned until the limit: see lastTry).
	maxAttempts = 2
	// reasoningRoom is the output tokens added for a request that reasons.
	reasoningRoom = 16000
	// batchMax is the most requests one OpenRouter batch takes.
	batchMax = 5000
	// nowParallel is how many requests a "now" job sends at once.
	nowParallel = 4
)

// JobInput is what a translation job works on. Texts are the cues to
// translate (lyrics already left out by the caller); Durations their display
// time in ms, for the reading-speed check (never sent).
type JobInput struct {
	Work      SubtitleWork `json:"work"`
	Texts     []string     `json:"texts"`
	Durations []int        `json:"durations"`
	// BibleKey names the bible this job shares: "show:<key>:season:<n>" for
	// the episodes of a season (#90), "item:<key>" for a film.
	BibleKey string `json:"bible_key"`
	// Audio is set for a job made from the video's audio (#239): its Texts
	// are heard and corrected first, by the steps Listen and ✦ Correct.
	Audio *AudioInput `json:"audio,omitempty"`
}

// LogLine is one event of a job.
type LogLine struct {
	At  string `json:"at"`
	Msg string `json:"msg"`
}

// Correction is a cue a review or escalate step changed.
type Correction struct {
	N      int    `json:"n"`
	Step   string `json:"step"`
	Before string `json:"before"`
	After  string `json:"after"`
	Why    string `json:"why"`
}

// Job is a translation job.
type Job struct {
	ID          int64                 `json:"id"`
	Kind        string                `json:"kind"`
	RatingKey   string                `json:"rating_key"`
	ReferenceID int                   `json:"reference_id"`
	Lang        string                `json:"lang"`
	Mode        string                `json:"mode"`
	State       string                `json:"state"`
	Step        string                `json:"step"`
	Title       string                `json:"title"`
	Steps       map[string]StepConfig `json:"steps"`
	Estimate    float64               `json:"estimate"`
	Cost        float64               `json:"cost"`     // spent: reported or batch cost shared out
	EstCost     float64               `json:"est_cost"` // the same requests at the listed prices
	Error       string                `json:"error"`
	DraftID     string                `json:"draft_id"`
	Batch       string                `json:"batch,omitempty"`  // jobs started together from one plan (#157)
	Preset      string                `json:"preset,omitempty"` // the preset it ran with (#180); Steps holds its values at Start
	CreatedAt   string                `json:"created_at"`
	UpdatedAt   string                `json:"updated_at"`
	// StepDone and StepTotal count the current step's requests.
	StepDone  int `json:"step_done"`
	StepTotal int `json:"step_total"`

	// Audio summarises a job made from the audio (#239), detail only.
	Audio *AudioSummary `json:"audio,omitempty"`

	// Detail only.
	Input       JobInput        `json:"-"`
	Payload     json.RawMessage `json:"-"`
	Bible       string          `json:"bible,omitempty"`
	Texts       []string        `json:"-"`
	Flags       []Flag          `json:"flags"`
	Corrections []Correction    `json:"corrections"`
	Log         []LogLine       `json:"log"`
}

// JobRequest is one model request of a job.
type JobRequest struct {
	ID               int64   `json:"id"`
	Step             string  `json:"step"`
	Chunk            int     `json:"chunk"`
	Attempt          int     `json:"attempt"`
	Nums             []int   `json:"nums"`
	Model            string  `json:"model"`
	Reasoning        string  `json:"reasoning"`
	MaxTokens        int     `json:"max_tokens"`
	State            string  `json:"state"`
	BatchID          string  `json:"batch_id"`
	Provider         string  `json:"provider"`
	User             string  `json:"user"`
	Answer           string  `json:"answer"`
	PromptTokens     int     `json:"prompt_tokens"`
	CachedTokens     int     `json:"cached_tokens"`
	CacheWriteTokens int     `json:"cache_write_tokens"`
	OutputTokens     int     `json:"output_tokens"`
	ReasoningTokens  int     `json:"reasoning_tokens"`
	EstCost          float64 `json:"est_cost"`
	Cost             float64 `json:"cost"`
	Error            string  `json:"error"`
	CreatedAt        string  `json:"created_at"`
	FinishedAt       string  `json:"finished_at"`

	jobID int64
}

// JobBatch is an OpenRouter batch a job's requests went in.
type JobBatch struct {
	ID          string  `json:"id"`
	Model       string  `json:"model"`
	State       string  `json:"state"`
	Provider    string  `json:"provider"`
	Requests    int     `json:"requests"`
	Cost        float64 `json:"cost"`
	SubmittedAt string  `json:"submitted_at"`
	FinishedAt  string  `json:"finished_at"`
}

// NewJob is a job to create.
type NewJob struct {
	Title      string
	Mode       string
	Input      JobInput
	Payload    any // kept for OnJobReady
	Regenerate bool
	// Kind is JobKindSubtitle ("" too) or JobKindLab.
	Kind string
	// Steps overrides the configured models (nil: Settings).
	Steps map[string]StepConfig
	// NewBible makes a new bible even when one is stored.
	NewBible bool
	// Batch groups the jobs started together from one plan (#157); "" = alone.
	Batch string
	// Preset names the preset Steps come from (#180), shown on the job.
	Preset string
}

// jobWorker wakes the background worker.
type jobWorker struct {
	once sync.Once
	wake chan struct{}
	// inFlight holds the direct requests sent and not answered yet, with when
	// they were sent (#199). They stay pending in the database, so a restart
	// sends them again.
	mu       sync.Mutex
	inFlight map[int64]time.Time
	// listening holds the jobs being heard (#239), one film at a time.
	listening map[int64]bool
}

// steps returns the configured model and reasoning of each step.
func (c Config) steps() map[string]StepConfig {
	out := map[string]StepConfig{}
	for _, st := range ModelSteps {
		out[st] = StepConfig{Model: c.Model(subtitleCase(st)), Reasoning: c.Reasoning[st]}
	}
	if r := out[StepReview]; r.Model != "" {
		r.Scope = cmp.Or(c.ReviewScope, ReviewFlagged)
		out[StepReview] = r
	}
	return out
}

// modelsKey names a set of step models for the translation cache.
func modelsKey(steps map[string]StepConfig) string {
	var parts []string
	for _, st := range ModelSteps {
		k := st + "=" + steps[st].Model + "/" + steps[st].Reasoning
		if sc := steps[st].Scope; sc != "" && sc != ReviewAll { // a full review keeps its key from before #90
			k += "/" + sc
		}
		parts = append(parts, k)
	}
	return strings.Join(parts, ";")
}

func (s *Service) wake() {
	select {
	case s.jobs.wake <- struct{}{}:
	default:
	}
}

// bibleLabel names a bible key in the job log: "123", "show 45 season 2".
func bibleLabel(key string) string {
	key = strings.TrimPrefix(key, "item:")
	if k, ok := strings.CutPrefix(key, "show:"); ok {
		show, season, _ := strings.Cut(k, ":season:")
		if season != "" {
			return "show " + show + " season " + season
		}
		return "show " + show
	}
	return key
}

// bibleFor returns a stored bible for a job's key, language and model ("" if none).
func (s *Service) bibleFor(ctx context.Context, in JobInput, model string) (string, error) {
	var b string
	err := s.db.QueryRowContext(ctx, `SELECT bible FROM ai_bibles WHERE key = ? AND lang = ? AND model = ?`,
		in.BibleKey, in.Work.TargetLang, model).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return b, err
}

// EstimateJob sizes a translation of in with the configured models, with no
// model request (only the cached model list, for prices).
func (s *Service) EstimateJob(ctx context.Context, in JobInput) (JobEstimate, error) {
	_, cfg, err := s.Client(ctx)
	if err != nil {
		return JobEstimate{}, err
	}
	return s.EstimateSteps(ctx, in, cfg.steps(), false)
}

// EstimateSteps is EstimateJob with given step models (a lab variant);
// newBible counts a prepare request even when a bible is stored.
func (s *Service) EstimateSteps(ctx context.Context, in JobInput, steps map[string]StepConfig, newBible bool) (JobEstimate, error) {
	if steps[StepTranslate].Model == "" {
		return JobEstimate{}, &SetupError{"no AI model is set for subtitles: pick one in Settings"}
	}
	bible, err := "", error(nil)
	if !newBible {
		bible, err = s.bibleFor(ctx, in, steps[StepPrepare].Model)
	}
	if err != nil {
		return JobEstimate{}, err
	}
	models, _, _ := s.Models(ctx, false) // no list: no prices
	cal, err := s.calibrate(ctx)
	if err != nil {
		slog.Warn("calibrate the estimate", "err", err) // the raw estimate still works
	}
	e := estimate(in, steps, bible, models, cal)
	cached, err := s.cachedTranslation(ctx, in.Work, modelsKey(steps), len(in.Texts))
	e.Cached = cached != nil
	return e, err
}

// calibrationJobs is how many recent cleanly finished jobs calibrate the
// estimate; a step and model needs calibrationMin of them (one odd job
// shouldn't move every estimate).
const (
	calibrationJobs = 10
	calibrationMin  = 3
)

// calibrate compares the real tokens of recent finished jobs with what the
// estimate said for them, per step and model (retries and reasoning included).
func (s *Service) calibrate(ctx context.Context) (map[string]calibration, error) {
	// Jobs with a failed or retried request count too: retries are part of
	// what a step and model really cost.
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM ai_jobs WHERE state = ? ORDER BY id DESC LIMIT ?`,
		JobReady, calibrationJobs)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	type sums struct{ estIn, estOut, in, out, jobs int }
	acc := map[string]*sums{}
	for _, id := range ids {
		j, err := s.GetJob(ctx, id)
		if err != nil {
			return nil, err
		}
		reqs, err := s.requests(ctx, "r.job_id = ? AND r.prompt_tokens > 0", id)
		if err != nil {
			return nil, err
		}
		real := map[string][2]int{}
		for _, r := range reqs {
			k := r.Step + "/" + r.Model
			real[k] = [2]int{real[k][0] + r.PromptTokens, real[k][1] + r.OutputTokens}
		}
		// The prepare step from scratch; the others with the bible the job really had.
		est := append(estimate(j.Input, j.Steps, "", nil, nil).Steps[:1], estimate(j.Input, j.Steps, j.Bible, nil, nil).Steps[1:]...)
		for _, se := range est {
			k := se.Step + "/" + se.Model
			if r, ok := real[k]; ok && se.InputTokens > 0 && se.OutputTokens > 0 {
				a := acc[k]
				if a == nil {
					a = &sums{}
					acc[k] = a
				}
				a.estIn, a.estOut, a.in, a.out, a.jobs = a.estIn+se.InputTokens, a.estOut+se.OutputTokens, a.in+r[0], a.out+r[1], a.jobs+1
			}
		}
	}
	cal := map[string]calibration{}
	for k, a := range acc {
		if a.jobs < calibrationMin {
			continue
		}
		clamp := func(f float64) float64 { return min(max(f, 0.5), 5) } // one odd job doesn't make a wild estimate
		cal[k] = calibration{In: clamp(float64(a.in) / float64(a.estIn)), Out: clamp(float64(a.out) / float64(a.estOut)), Jobs: a.jobs}
	}
	return cal, nil
}

// CreateJob starts a translation job. A translation made before by the
// same models is reused (unless Regenerate), and so is the show's bible.
func (s *Service) CreateJob(ctx context.Context, nj NewJob) (Job, error) {
	if nj.Mode != ModeNow && nj.Mode != ModeBatch {
		return Job{}, &SetupError{"mode must be now or batch"}
	}
	if nj.Input.Work.TargetLang == "" {
		return Job{}, &SetupError{"the library has no target language"}
	}
	_, cfg, err := s.Client(ctx)
	if err != nil {
		return Job{}, err
	}
	steps := nj.Steps
	if steps == nil {
		steps = cfg.steps()
	}
	if nj.Input.Audio != nil {
		return s.createAudioJob(ctx, nj, steps)
	}
	if steps[StepListen].Model != "" || steps[StepCorrect].Model != "" { // a job from a track doesn't listen
		steps = maps.Clone(steps)
		delete(steps, StepListen)
		delete(steps, StepCorrect)
	}
	e, err := s.EstimateSteps(ctx, nj.Input, steps, nj.NewBible)
	if err != nil {
		return Job{}, err
	}
	w := nj.Input.Work
	j := Job{Kind: cmp.Or(nj.Kind, JobKindSubtitle), RatingKey: w.RatingKey, ReferenceID: w.ReferenceID, Lang: w.TargetLang, Mode: nj.Mode,
		State: JobRunning, Title: nj.Title, Batch: nj.Batch, Preset: nj.Preset, Steps: steps, Input: nj.Input, Estimate: e.Cost,
		Texts: slices.Clone(nj.Input.Texts), Flags: []Flag{}, Corrections: []Correction{}}
	if nj.Mode == ModeBatch {
		j.Estimate = e.BatchCost
	}
	j.logf(s.now(), "job created: %d cues, %d sent to the model, %d without words kept as they are; estimate %s",
		e.Cues, e.Sent, e.Wordless, usd(j.Estimate))
	if j.Preset != "" {
		j.logf(s.now(), "preset: %s", j.Preset)
	}
	if j.Payload, err = json.Marshal(nj.Payload); err != nil {
		return Job{}, err
	}
	j.Step = StepPrepare
	if !nj.NewBible || j.Steps[StepPrepare].Model == "" {
		j.Step = s.firstStep(ctx, &j)
	}
	if j.Step != StepPrepare {
		j.uncapitalize(s.now()) // no bible to come: now, with what is known
	}
	if j.Kind == JobKindLab { // a test always runs
	} else if cached, err := s.cachedTranslation(ctx, w, modelsKey(steps), len(j.Texts)); err != nil {
		return Job{}, err
	} else if cached != nil && !nj.Regenerate {
		j.Texts, j.Step = cached, StepReady
		j.logf(s.now(), "reused the translation these models made before: no cost")
	}
	if len(units(j.Texts)) == 0 && j.Step != StepReady {
		j.Step = StepReady
		j.logf(s.now(), "nothing to translate")
	}
	now := s.now().UTC().Format(time.RFC3339)
	j.CreatedAt, j.UpdatedAt = now, now
	in, _ := json.Marshal(j.Input)
	res, err := s.db.ExecContext(ctx, `INSERT INTO ai_jobs (kind, rating_key, reference_id, lang, mode, state, step, title, steps,
			input, payload, bible, texts, flags, corrections, log, estimate, created_at, updated_at, batch, preset)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '[]', '[]', ?, ?, ?, ?, ?, ?)`,
		j.Kind, j.RatingKey, j.ReferenceID, j.Lang, j.Mode, j.State, j.Step, j.Title, plainJSON(j.Steps),
		string(in), string(j.Payload), j.Bible, plainJSON(j.Texts), plainJSON(j.Log), j.Estimate, now, now, j.Batch, j.Preset)
	if err != nil {
		return Job{}, err
	}
	j.ID, _ = res.LastInsertId()
	s.wake()
	return j, nil
}

// firstStep is prepare, or translate when the bible is reused or prepare is off.
func (s *Service) firstStep(ctx context.Context, j *Job) string {
	m := j.Steps[StepPrepare].Model
	if m == "" {
		return StepTranslate
	}
	if b, err := s.bibleFor(ctx, j.Input, m); err == nil && b != "" {
		j.Bible = b
		j.logf(s.now(), "prepare: names and tone known from %s, no request", bibleLabel(j.Input.BibleKey))
		return StepTranslate
	}
	return StepPrepare
}

func (j *Job) logf(at time.Time, format string, args ...any) {
	j.Log = append(j.Log, LogLine{At: at.UTC().Format(time.RFC3339), Msg: fmt.Sprintf(format, args...)})
}

func usd(v float64) string {
	if v < 0 {
		return "unknown"
	}
	return fmt.Sprintf("$%.4f", v)
}

const jobColumns = `id, kind, rating_key, reference_id, lang, mode, state, step, title, steps, estimate, error, draft_id,
	created_at, updated_at, batch, preset,
	(SELECT COALESCE(SUM(cost), 0) FROM ai_job_requests r WHERE r.job_id = ai_jobs.id),
	(SELECT COALESCE(SUM(est_cost), 0) FROM ai_job_requests r WHERE r.job_id = ai_jobs.id)`

func scanJob(sc interface{ Scan(...any) error }, extra ...any) (Job, error) {
	var j Job
	var steps string
	err := sc.Scan(append([]any{&j.ID, &j.Kind, &j.RatingKey, &j.ReferenceID, &j.Lang, &j.Mode, &j.State, &j.Step, &j.Title,
		&steps, &j.Estimate, &j.Error, &j.DraftID, &j.CreatedAt, &j.UpdatedAt, &j.Batch, &j.Preset, &j.Cost, &j.EstCost}, extra...)...)
	_ = json.Unmarshal([]byte(steps), &j.Steps)
	return j, err
}

// Jobs lists the jobs, newest first (state "" = all, "active" = running).
func (s *Service) Jobs(ctx context.Context, state string, limit int) ([]Job, error) {
	q := `SELECT ` + jobColumns + ` FROM ai_jobs`
	var args []any
	if state != "" {
		q += ` WHERE state = ?`
		args = append(args, state)
	}
	return s.listJobs(ctx, q+` ORDER BY id DESC LIMIT ?`, append(args, limit)...)
}

// JobsOfBatch lists the jobs one plan started (#157), oldest first.
func (s *Service) JobsOfBatch(ctx context.Context, batch string) ([]Job, error) {
	if batch == "" {
		return []Job{}, nil
	}
	return s.listJobs(ctx, `SELECT `+jobColumns+` FROM ai_jobs WHERE batch = ? ORDER BY id`, batch)
}

// JobsOfItem lists an item's jobs, newest first.
func (s *Service) JobsOfItem(ctx context.Context, ratingKey string) ([]Job, error) {
	return s.listJobs(ctx, `SELECT `+jobColumns+` FROM ai_jobs WHERE rating_key = ? ORDER BY id DESC`, ratingKey)
}

func (s *Service) listJobs(ctx context.Context, q string, args ...any) ([]Job, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Job{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if err := s.stepProgress(ctx, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Service) stepProgress(ctx context.Context, j *Job) error {
	if j.Step == StepListen && j.Input.Audio != nil {
		s.listenProgress(ctx, j)
		return nil
	}
	return s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(state = 'done'), 0), COUNT(*) FROM ai_job_requests
		WHERE id IN (SELECT MAX(id) FROM ai_job_requests WHERE job_id = ? AND step = ? GROUP BY chunk)`,
		j.ID, j.Step).Scan(&j.StepDone, &j.StepTotal)
}

// JobCounts counts the running jobs and what jobs spent since since.
func (s *Service) JobCounts(ctx context.Context, since time.Time) (running int, spent float64, err error) {
	if err = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_jobs WHERE state = 'running'`).Scan(&running); err != nil {
		return
	}
	err = s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(cost), 0) FROM ai_job_requests WHERE created_at >= ?`,
		since.UTC().Format(time.RFC3339)).Scan(&spent)
	return
}

// ErrJobNotFound is a job id that doesn't exist.
var ErrJobNotFound = errors.New("job not found")

// GetJob reads a job with everything it holds.
func (s *Service) GetJob(ctx context.Context, id int64) (Job, error) {
	var in, payload, bible, texts, flags, corrections, logs string
	j, err := scanJob(s.db.QueryRowContext(ctx, `SELECT `+jobColumns+`, input, payload, bible, texts, flags, corrections, log
		FROM ai_jobs WHERE id = ?`, id), &in, &payload, &bible, &texts, &flags, &corrections, &logs)
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, ErrJobNotFound
	} else if err != nil {
		return Job{}, err
	}
	j.Bible = bible
	j.Payload = json.RawMessage(payload)
	if err := errors.Join(json.Unmarshal([]byte(in), &j.Input), json.Unmarshal([]byte(texts), &j.Texts),
		json.Unmarshal([]byte(flags), &j.Flags), json.Unmarshal([]byte(corrections), &j.Corrections),
		json.Unmarshal([]byte(logs), &j.Log)); err != nil {
		return Job{}, fmt.Errorf("job %d: %w", id, err)
	}
	j.Audio = j.Input.Audio.summary(j.Corrections)
	return j, s.stepProgress(ctx, &j)
}

// AddJobLog adds a line to a finished job's log (the server's later passes on
// its draft).
func (s *Service) AddJobLog(ctx context.Context, id int64, msg string) error {
	j, err := s.GetJob(ctx, id)
	if err != nil {
		return err
	}
	j.logf(s.now(), "%s", msg)
	return s.saveJob(ctx, &j)
}

// saveJob writes what the worker changes in a job.
func (s *Service) saveJob(ctx context.Context, j *Job) error {
	j.UpdatedAt = s.now().UTC().Format(time.RFC3339)
	in, err := json.Marshal(j.Input)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE ai_jobs SET state = ?, step = ?, input = ?, bible = ?, texts = ?, flags = ?,
		corrections = ?, log = ?, error = ?, draft_id = ?, updated_at = ? WHERE id = ?`,
		j.State, j.Step, string(in), j.Bible, plainJSON(j.Texts), plainJSON(j.Flags), plainJSON(j.Corrections), plainJSON(j.Log),
		j.Error, j.DraftID, j.UpdatedAt, j.ID)
	return err
}

// uncapitalize writes a source in capital letters (broadcast captions) in
// sentence case before it is translated: models don't do it reliably. Names
// come from TMDB and the bible (written by the model in normal case).
func (j *Job) uncapitalize(now time.Time) {
	if !allCaps(j.Input.Texts, units(j.Input.Texts)) {
		return
	}
	names := slices.Clone(j.Input.Work.Characters)
	var terms []string
	var b Bible
	_ = json.Unmarshal([]byte(j.Bible), &b)
	for _, c := range b.Characters {
		names = append(names, c.Name)
	}
	for _, g := range b.Glossary {
		terms = append(terms, g.Source)
	}
	j.Input.Texts = sentenceCase(j.Input.Texts, j.Input.Work.SourceLang, names, terms)
	j.logf(now, "the source is in capital letters: written in sentence case before translating (%d names, %d terms kept)", len(names), len(terms))
}

// JobDetail returns a job, its requests (oldest first), its batches and the
// prefix every request starts with.
func (s *Service) JobDetail(ctx context.Context, id int64) (Job, []JobRequest, []JobBatch, string, error) {
	j, err := s.GetJob(ctx, id)
	if err != nil {
		return j, nil, nil, "", err
	}
	reqs, err := s.requests(ctx, `job_id = ?`, id)
	if err != nil {
		return j, nil, nil, "", err
	}
	batches := []JobBatch{}
	rows, err := s.db.QueryContext(ctx, `SELECT id, model, state, provider, requests, cost, submitted_at, finished_at FROM ai_batches
		WHERE id IN (SELECT batch_id FROM ai_job_requests WHERE job_id = ?) ORDER BY submitted_at`, id)
	if err != nil {
		return j, nil, nil, "", err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var b JobBatch
		if err := rows.Scan(&b.ID, &b.Model, &b.State, &b.Provider, &b.Requests, &b.Cost, &b.SubmittedAt, &b.FinishedAt); err != nil {
			return j, nil, nil, "", err
		}
		batches = append(batches, b)
	}
	return j, reqs, batches, subtitlePrefix(j.Input.Work, j.Input.Texts, units(j.Input.Texts)), rows.Err()
}

func (s *Service) requests(ctx context.Context, where string, args ...any) ([]JobRequest, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.id, r.job_id, r.step, r.chunk, r.attempt, r.nums, r.model, r.reasoning,
			r.max_tokens, r.state, r.batch_id, COALESCE(b.provider, ''), r.user, r.answer, r.prompt_tokens, r.cached_tokens,
			r.cache_write_tokens, r.output_tokens, r.reasoning_tokens, r.est_cost, r.cost, r.error, r.created_at, r.finished_at
		FROM ai_job_requests r LEFT JOIN ai_batches b ON b.id = r.batch_id WHERE `+where+` ORDER BY r.id`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []JobRequest{}
	for rows.Next() {
		var r JobRequest
		var nums string
		if err := rows.Scan(&r.ID, &r.jobID, &r.Step, &r.Chunk, &r.Attempt, &nums, &r.Model, &r.Reasoning, &r.MaxTokens, &r.State,
			&r.BatchID, &r.Provider, &r.User, &r.Answer, &r.PromptTokens, &r.CachedTokens, &r.CacheWriteTokens, &r.OutputTokens,
			&r.ReasoningTokens, &r.EstCost, &r.Cost, &r.Error, &r.CreatedAt, &r.FinishedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(nums), &r.Nums)
		out = append(out, r)
	}
	return out, rows.Err()
}

// CancelJob stops a running job: answers still due are recorded, not used.
// OpenRouter batches can't be cancelled.
func (s *Service) CancelJob(ctx context.Context, id int64) (Job, error) {
	j, err := s.GetJob(ctx, id)
	if err != nil || j.State != JobRunning {
		return j, err
	}
	j.State = JobCancelled
	j.logf(s.now(), "cancelled")
	return j, s.saveJob(ctx, &j)
}

// RetryJob restarts a failed job at the step it failed: its failed requests
// are tried again, and pending ones (a batch refused for the balance) resent.
func (s *Service) RetryJob(ctx context.Context, id int64) (Job, error) {
	j, err := s.GetJob(ctx, id)
	if err != nil || j.State != JobFailed {
		return j, err
	}
	latest, err := s.latest(ctx, j)
	if err != nil {
		return j, err
	}
	specs := map[int]spec{}
	for _, sp := range s.buildStep(j) {
		specs[sp.chunk] = sp
	}
	for _, r := range latest {
		if r.State == reqFailed && j.Step != StepListen { // a chunk not heard is heard again by the worker
			if err := s.insertRequest(ctx, j, specs[r.Chunk], 1); err != nil {
				return j, err
			}
		}
	}
	j.State, j.Error = JobRunning, ""
	j.logf(s.now(), "retried")
	if err := s.saveJob(ctx, &j); err != nil {
		return j, err
	}
	s.wake()
	return j, nil
}

// spec is a request to make for a step.
type spec struct {
	chunk     int
	nums      []int
	user      string
	maxTokens int
	reasoning string // overrides the step's (a retry thinks more)
}

// unitTexts returns the job's source cues sent, their translations so far and durations.
func (j Job) unitTexts() (src, out []string, dur []int) {
	for _, i := range units(j.Input.Texts) {
		src = append(src, j.Input.Texts[i])
		out = append(out, j.Texts[i])
		d := 0
		if i < len(j.Input.Durations) {
			d = j.Input.Durations[i]
		}
		dur = append(dur, d)
	}
	return src, out, dur
}

func span(lo, hi int) []int {
	out := make([]int, 0, hi-lo+1)
	for n := lo; n <= hi; n++ {
		out = append(out, n)
	}
	return out
}

// room is the output a step's reasoning gets on top of its answer: its
// reasoning tokens count in max_tokens (a review with reasoning medium spent
// all of 16,000 thinking and answered nothing). "" is the model's default,
// which may reason.
func room(c StepConfig) int {
	if c.Reasoning == "none" {
		return 0
	}
	return reasoningRoom
}

// retrySpec is how a failed request is tried again (note says what changed,
// for the job's log).
func retrySpec(step string, c StepConfig, r JobRequest, sp spec) (spec, string) {
	switch {
	case step == StepTranslate && c.Reasoning == "none" && r.Reasoning == "none":
		// A model that went wrong without thinking gets to think, with room for it
		// (a real retry spent 12k reasoning tokens and had none left to answer).
		// A retry that then thought until the limit is tried without (below).
		sp.reasoning = "low"
		sp.maxTokens = min(64000, sp.maxTokens+reasoningRoom)
		return sp, ", reasoning low"
	case strings.HasPrefix(r.Error, errCutOffEmpty):
		// It thought until the limit and wrote nothing: thinking as hard again
		// would likely burn the same budget (a real review at "low" spent all
		// 32k, then 24k on its identical retry), so it thinks one step less,
		// with more room in case the provider doesn't hold to the effort.
		sp.reasoning = lowerEffort(r.Reasoning)
		sp.maxTokens = min(64000, sp.maxTokens+reasoningRoom)
		return sp, fmt.Sprintf(", reasoning %s, %d max tokens", sp.reasoning, sp.maxTokens)
	case strings.HasPrefix(r.Error, errCutOff):
		sp.maxTokens = min(64000, sp.maxTokens+reasoningRoom) // cut off mid-answer: more room
		return sp, fmt.Sprintf(", %d max tokens", sp.maxTokens)
	}
	return sp, ""
}

// lastTry says whether a failed request is not tried again, failing its job.
// A request that reasoned until max_tokens and wrote nothing on its last try
// gets one more, one effort lower (#201: 3 of 62 translate retries at "low"
// spent all 20k tokens thinking and failed their jobs).
func lastTry(r JobRequest) bool {
	if r.Attempt == maxAttempts && strings.HasPrefix(r.Error, errCutOffEmpty) && r.Reasoning != "none" {
		return false
	}
	return r.Attempt >= maxAttempts
}

// lowerEffort is the reasoning effort one step below e ("" is the model's
// default, which may reason: it becomes low).
func lowerEffort(e string) string {
	switch e {
	case "high":
		return "medium"
	case "medium", "":
		return "low"
	}
	return "none"
}

// buildStep returns the requests of the job's current step (none: skip it).
func (s *Service) buildStep(j Job) []spec {
	src, out, _ := j.unitTexts()
	n := len(src)
	var specs []spec
	switch j.Step {
	case StepCorrect:
		specs = correctSpecs(j)
	case StepPrepare:
		specs = append(specs, spec{user: prepareMessage(j.Input.Work), maxTokens: 16000 + room(j.Steps[StepPrepare])})
	case StepTranslate:
		for lo := 1; lo <= n; lo += translateChunk {
			hi := min(lo+translateChunk-1, n)
			want := 0
			for _, t := range src[lo-1 : hi] {
				want += tokens(t)*6/5 + 3
			}
			// The stop sequence cuts a run-on answer; reasoning gets room of its own.
			mt := want*2 + 1000 + room(j.Steps[StepTranslate])
			specs = append(specs, spec{chunk: len(specs), nums: span(lo, hi), user: translateMessage(j.Input.Work, j.Bible, src, lo, hi),
				maxTokens: min(64000, mt)})
		}
	case StepReview:
		scope := j.Steps[StepReview].Scope
		nums := reviewNums(n, j.Flags, scope)
		for lo := 0; lo < len(nums); lo += reviewChunk {
			part := nums[lo:min(lo+reviewChunk, len(nums))]
			user := reviewMessage(j.Bible, part, out, j.Flags)
			if scope != ReviewAll {
				user = reviewPairsMessage(j.Input.Work, j.Bible, part, src, out, j.Flags, scope)
			}
			specs = append(specs, spec{chunk: len(specs), nums: part, user: user, maxTokens: 16000 + room(j.Steps[StepReview])})
		}
	case StepEscalate:
		if hard := hardFlags(j.Flags); len(hard) > 0 {
			var nums []int
			for _, f := range hard {
				nums = append(nums, f.N)
			}
			specs = append(specs, spec{nums: nums, user: escalateMessage(j.Input.Work, j.Bible, src, out, hard),
				maxTokens: min(64000, 60*len(nums)+4000+room(j.Steps[StepEscalate]))})
		}
	}
	return specs
}

func (s *Service) insertRequest(ctx context.Context, j Job, sp spec, attempt int) error {
	c := j.Steps[j.Step]
	nums, _ := json.Marshal(sp.nums)
	if sp.nums == nil {
		nums = []byte("[]")
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO ai_job_requests (job_id, step, chunk, attempt, nums, model, reasoning, max_tokens,
			state, user, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'pending', ?, ?)`,
		j.ID, j.Step, sp.chunk, attempt, string(nums), c.Model, cmp.Or(sp.reasoning, c.Reasoning), sp.maxTokens, sp.user,
		s.now().UTC().Format(time.RFC3339))
	return err
}

// latest returns the last try of each chunk of the job's current step.
func (s *Service) latest(ctx context.Context, j Job) ([]JobRequest, error) {
	return s.requests(ctx, `r.id IN (SELECT MAX(id) FROM ai_job_requests WHERE job_id = ? AND step = ? GROUP BY chunk)`, j.ID, j.Step)
}

// StartJobs runs the job worker until ctx ends: it works whenever a job is
// created and every PollInterval (OpenRouter batches are polled, not called back).
func (s *Service) StartJobs(ctx context.Context) {
	go s.RunJobs(ctx)
}

// RunJobs is StartJobs' worker, run in the caller's goroutine so it can wait
// for it: it returns once ctx ends and the tick in flight has stopped (the
// requests it left are pending in the database and resume at the next start).
// Only the first call runs; later ones return at once.
func (s *Service) RunJobs(ctx context.Context) {
	first := false
	s.jobs.once.Do(func() { first = true })
	if !first {
		return
	}
	for {
		if err := s.TickJobs(ctx); err != nil && ctx.Err() == nil {
			slog.Error("ai jobs", "err", err)
		}
		t := time.NewTimer(s.PollInterval)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-s.jobs.wake:
		case <-t.C:
		}
		t.Stop()
	}
}

// TickJobs moves every running job as far as it can now: it makes each
// step's requests, sends "now" requests, polls and submits batches, and
// finishes jobs.
func (s *Service) TickJobs(ctx context.Context) error {
	c, _, err := s.Client(ctx)
	if errors.Is(err, ErrNoKey) {
		return nil
	} else if err != nil {
		return err
	}
	s.startListening(ctx)
	for range 50 { // a "now" job goes through its steps in one tick
		moved, err := s.advanceJobs(ctx)
		if err != nil {
			return err
		}
		ran, err := s.runNow(ctx, c)
		if err != nil {
			return err
		}
		if !moved && !ran {
			break
		}
	}
	if err := s.pollBatches(ctx, c); err != nil {
		return err
	}
	for range 10 { // answers in: apply the step, make the next one's requests
		if moved, err := s.advanceJobs(ctx); err != nil || !moved {
			if err != nil {
				return err
			}
			break
		}
	}
	return s.submitBatches(ctx, c)
}

// advanceJobs makes the requests of each running job's step, retries failed
// ones, and applies a step once all its requests are answered.
func (s *Service) advanceJobs(ctx context.Context) (bool, error) {
	running, err := s.Jobs(ctx, JobRunning, 1000)
	if err != nil {
		return false, err
	}
	moved := false
	for _, x := range running {
		j, err := s.GetJob(ctx, x.ID)
		if err != nil {
			return moved, err
		}
		m, err := s.advance(ctx, &j)
		if err != nil {
			return moved, err
		}
		moved = moved || m
	}
	return moved, nil
}

func (s *Service) advance(ctx context.Context, j *Job) (bool, error) {
	if j.Step == StepReady {
		return true, s.finish(ctx, j)
	}
	if j.Step == StepListen {
		return false, nil // heard in a goroutine of its own (listenJob)
	}
	latest, err := s.latest(ctx, *j)
	if err != nil {
		return false, err
	}
	if len(latest) == 0 && j.Step == StepPrepare && j.Kind != JobKindLab {
		// One bible per show and season (#90): a job created before its siblings'
		// bible existed reuses it now, or waits for the first of them to make it.
		if b, err := s.bibleFor(ctx, j.Input, j.Steps[StepPrepare].Model); err != nil {
			return false, err
		} else if b != "" {
			j.Bible, j.Step = b, StepTranslate
			j.logf(s.now(), "prepare: names and tone known from %s, no request", bibleLabel(j.Input.BibleKey))
			j.uncapitalize(s.now())
			return true, s.saveJob(ctx, j)
		}
		if wait, err := s.waitsForBible(ctx, j); err != nil || wait {
			return false, err
		}
	}
	if len(latest) == 0 {
		specs := s.buildStep(*j)
		if len(specs) == 0 {
			s.nextStep(j)
			return true, s.saveJob(ctx, j)
		}
		for _, sp := range specs {
			if err := s.insertRequest(ctx, *j, sp, 1); err != nil {
				return false, err
			}
		}
		c := j.Steps[j.Step]
		j.logf(s.now(), "%s: %d request%s to %s%s", j.Step, len(specs), plural(len(specs)), c.Model, reasoningNote(c.Reasoning))
		return true, s.saveJob(ctx, j)
	}
	done := true
	for _, r := range latest {
		switch r.State {
		case reqPending, reqSubmitted:
			done = false
		case reqFailed:
			if lastTry(r) {
				j.State, j.Error = JobFailed, fmt.Sprintf("%s, request %d: %s", j.Step, r.Chunk+1, r.Error)
				j.logf(s.now(), "failed: %s", j.Error)
				return true, s.saveJob(ctx, j)
			}
			specs := s.buildStep(*j)
			sp := spec{}
			for _, x := range specs {
				if x.chunk == r.Chunk {
					sp = x
				}
			}
			sp.user += "\n\nYour previous answer could not be used (" + r.Error + "). Answer again, exactly in the format asked."
			sp, note := retrySpec(j.Step, j.Steps[j.Step], r, sp)
			if err := s.insertRequest(ctx, *j, sp, r.Attempt+1); err != nil {
				return false, err
			}
			j.logf(s.now(), "%s: request %d retried%s (%s)", j.Step, r.Chunk+1, note, r.Error)
			if err := s.saveJob(ctx, j); err != nil {
				return false, err
			}
			done = false
		}
	}
	if !done {
		return false, nil
	}
	s.apply(ctx, j, latest)
	s.nextStep(j)
	return true, s.saveJob(ctx, j)
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func reasoningNote(r string) string {
	if r == "" {
		return ""
	}
	return ", reasoning " + r
}

// waitsForBible says whether another running job with a lower id is still to
// make the bible this job needs (same key, language and prepare model): the
// lowest one prepares, the others wait for its bible. If it fails or is
// stopped it no longer runs and the next one takes over.
func (s *Service) waitsForBible(ctx context.Context, j *Job) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_jobs WHERE state = ? AND step = ? AND kind != ? AND id < ? AND lang = ?
		AND json_extract(input, '$.bible_key') = ? AND json_extract(steps, '$.prepare.model') = ?`,
		JobRunning, StepPrepare, JobKindLab, j.ID, j.Lang, j.Input.BibleKey, j.Steps[StepPrepare].Model).Scan(&n)
	return n > 0, err
}

// nextStep moves past the current step to the next one with a model.
func (s *Service) nextStep(j *Job) {
	order := []string{StepListen, StepCorrect, StepPrepare, StepTranslate, StepReview, StepEscalate, StepReady}
	for _, st := range order[slices.Index(order, j.Step)+1:] {
		if st == StepReady || j.Steps[st].Model != "" {
			j.Step = st
			return
		}
	}
}

// apply uses a step's answers.
func (s *Service) apply(ctx context.Context, j *Job, rows []JobRequest) {
	us := units(j.Input.Texts)
	set := func(n int, t string) { j.Texts[us[n-1]] = t }
	_, out, _ := j.unitTexts()
	switch j.Step {
	case StepCorrect:
		s.applyCorrect(j, rows)
	case StepPrepare:
		j.Bible, _ = parseBible(rows[0].Answer)
		if j.Kind == JobKindLab { // a test's bible (often of a sample) stays in the test
		} else if _, err := s.db.ExecContext(ctx, `INSERT INTO ai_bibles (key, lang, model, bible, job_id, created_at) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(key, lang, model) DO NOTHING`, // the first bible stays: every episode of a season uses the same
			j.Input.BibleKey, j.Lang, j.Steps[StepPrepare].Model, j.Bible, j.ID, s.now().UTC().Format(time.RFC3339)); err != nil {
			slog.Warn("save translation bible", "job", j.ID, "err", err) // the job goes on: the next episode makes its own
		} else if b, err := s.bibleFor(ctx, j.Input, j.Steps[StepPrepare].Model); err == nil && b != "" {
			j.Bible = b
		}
		var b Bible
		_ = json.Unmarshal([]byte(j.Bible), &b)
		j.logf(s.now(), "prepare: %d characters, %d rules for who says tu or vous, %d words to keep the same", len(b.Characters), len(b.Address), len(b.Glossary))
		j.uncapitalize(s.now())
	case StepTranslate:
		missing := 0
		for _, r := range rows {
			got := parseLines(r.Answer)
			for _, n := range r.Nums {
				set(n, decodeLine(got[n]))
				if strings.TrimSpace(got[n]) == "" {
					missing++
				}
			}
		}
		j.logf(s.now(), "translate: %d cues translated, %d left empty", len(out)-missing, missing)
		s.check(j)
	case StepReview, StepEscalate:
		n0 := len(j.Corrections)
		for _, r := range rows {
			for n, line := range parseLines(r.Answer) {
				if !slices.Contains(r.Nums, n) {
					continue
				}
				text, why := line, ""
				if j.Step == StepReview {
					if i := strings.LastIndex(line, "|"); i >= 0 {
						text, why = line[:i], strings.TrimSpace(line[i+1:])
					}
				} else {
					for _, f := range j.Flags {
						if f.N == n {
							why = strings.Join(f.Issues, ", ")
						}
					}
				}
				text = decodeLine(text)
				if before := out[n-1]; text != "" && text != before {
					j.Corrections = append(j.Corrections, Correction{N: n, Step: j.Step, Before: before, After: text, Why: why})
					set(n, text)
					out[n-1] = text
				}
			}
		}
		j.logf(s.now(), "%s: %d corrections", j.Step, len(j.Corrections)-n0)
		s.check(j)
	}
}

// check runs the Go checks on the translation (the "checks" step).
func (s *Service) check(j *Job) {
	src, out, dur := j.unitTexts()
	j.Flags = checkCues(src, out, dur, j.Bible)
	counts := map[string]int{}
	for _, f := range j.Flags {
		for _, i := range f.Issues {
			switch {
			case strings.HasPrefix(i, issueSpeed):
				i = issueSpeed
			case strings.HasPrefix(i, issueGlossary):
				i = issueGlossary
			}
			counts[i]++
		}
	}
	msg := fmt.Sprintf("checks: %d of %d cues flagged", len(j.Flags), len(out))
	if len(counts) > 0 {
		var parts []string
		for _, k := range slices.Sorted(maps.Keys(counts)) {
			parts = append(parts, fmt.Sprintf("%s %d", k, counts[k]))
		}
		msg += " (" + strings.Join(parts, ", ") + ")"
	}
	j.logf(s.now(), "%s", msg)
}

// finish hands a translated job to OnJobReady and caches the translation
// (not a lab test: it only shows its result).
func (s *Service) finish(ctx context.Context, j *Job) error {
	if j.Kind == JobKindLab {
		j.State = JobReady
		j.logf(s.now(), "ready: %s spent", usd(j.Cost))
		return s.saveJob(ctx, j)
	}
	note := ""
	if s.OnJobReady != nil {
		id, n, err := s.OnJobReady(ctx, *j)
		if err != nil {
			j.State, j.Error = JobFailed, "could not make the draft: "+err.Error()
			j.logf(s.now(), "failed: %s", j.Error)
			return s.saveJob(ctx, j)
		}
		j.DraftID, note = id, n
	}
	j.State = JobReady
	j.logf(s.now(), "ready: %s spent", usd(j.Cost))
	if note != "" {
		j.logf(s.now(), "%s", note)
	}
	if j.Input.Audio == nil { // what is heard is this film's only: nothing to reuse
		if err := s.saveTranslation(ctx, j.Input.Work, modelsKey(j.Steps), j.Texts, j.Cost); err != nil {
			return err
		}
	}
	return s.saveJob(ctx, j)
}

// chatRequest is the request a job row sends: the shared prefix (cached),
// then its own message. structured asks for the step's JSON schema (a model
// that takes one); the answer is read as the text format would be.
func chatRequest(prefix string, r JobRequest, structured bool) ChatRequest {
	req := ChatRequest{Model: r.Model, Temperature: ptr(0.2), MaxTokens: r.MaxTokens, Messages: []Message{
		{Role: "system", Content: prefix, Cache: strings.HasPrefix(r.Model, "anthropic/")},
		{Role: "user", Content: r.User}}}
	if r.Step == StepEscalate || r.Step == StepReview && strings.Contains(r.User, reviewPairsHeader) {
		req.Messages = req.Messages[1:] // its message is the whole prompt: no script
	}
	if r.Reasoning != "" {
		req.Reasoning = &Reasoning{Effort: r.Reasoning}
	}
	if structured {
		req.ResponseFormat = responseFormat(r.Step)
	}
	if r.Step == StepTranslate && len(r.Nums) > 0 && req.ResponseFormat == nil {
		req.Stop = []string{stopAfter(slices.Max(r.Nums))}
	}
	return req
}

// pendingRows returns the pending requests of running jobs in mode, with
// each job's prefix.
//
// A batch job's prepare request (the bible) is sent directly, like a "now"
// one (#197): its siblings of the same film or season wait for that bible, so
// one slow OpenRouter batch would hold the whole plan. One that a server
// before #197 put in a batch is sent directly too; its batch answer, if it
// ever comes, is ignored (only submitted requests take one).
func (s *Service) pendingRows(ctx context.Context, mode string) ([]JobRequest, map[int64]string, error) {
	// The bible and the correction of a transcript are sent directly in a batch job too;
	// a chunk to hear (listen) is the job worker's own.
	where := `r.state = 'pending' AND r.step NOT IN (?, ?, ?) AND r.job_id IN (SELECT id FROM ai_jobs WHERE state = 'running' AND mode = ?)`
	if mode == ModeNow {
		where = `r.job_id IN (SELECT id FROM ai_jobs WHERE state = 'running' AND (mode = ? OR mode = ?)) AND r.step != '` + StepListen + `' AND
			((r.state = 'pending' AND (r.step IN (?, ?) OR r.job_id IN (SELECT id FROM ai_jobs WHERE mode = ?)))
			OR (r.state = 'submitted' AND r.step IN (?, ?)))`
	}
	args := []any{StepPrepare, StepCorrect, StepListen, ModeBatch}
	if mode == ModeNow {
		args = []any{ModeNow, ModeBatch, StepPrepare, StepCorrect, ModeNow, StepPrepare, StepCorrect}
	}
	rows, err := s.requests(ctx, where, args...)
	if err != nil {
		return nil, nil, err
	}
	prefixes := map[int64]string{}
	for _, r := range rows {
		if _, ok := prefixes[r.jobID]; !ok {
			j, err := s.GetJob(ctx, r.jobID)
			if err != nil {
				return nil, nil, err
			}
			prefixes[r.jobID] = subtitlePrefix(j.Input.Work, j.Input.Texts, units(j.Input.Texts))
			if r.Step == StepCorrect {
				prefixes[r.jobID] = correctRules(j.Input.Work)
			}
		}
	}
	return rows, prefixes, nil
}

// runNow sends the pending requests of "now" jobs, a few at a time.
func (s *Service) runNow(ctx context.Context, c *Client) (bool, error) {
	rows, prefixes, err := s.pendingRows(ctx, ModeNow)
	if err != nil || len(rows) == 0 {
		return false, err
	}
	models, _, _ := s.Models(ctx, false)
	var wg sync.WaitGroup
	sem := make(chan struct{}, nowParallel)
	errs := make([]error, len(rows))
	for i, r := range rows {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			s.sending(r.ID, true)
			res, err := c.Chat(ctx, chatRequest(prefixes[r.jobID], r, structuredOutput(models, r.Model)))
			s.sending(r.ID, false)
			msg := ""
			if err != nil {
				if ctx.Err() != nil {
					return // stopped: the row stays pending
				}
				msg = err.Error()
			}
			errs[i] = s.answer(ctx, r, res, msg, price(models, r.Model, false), res.Usage.Cost)
		}()
	}
	wg.Wait()
	return true, errors.Join(errs...)
}

// price returns a model's listed price (its batch price when batch is set
// and listed), the zero Pricing when the model isn't listed.
func price(models []Model, id string, batch bool) Pricing {
	for _, m := range models {
		if m.ID == id {
			if batch && m.Batch != nil {
				return *m.Batch
			}
			return m.Pricing
		}
	}
	return Pricing{}
}

// answer stores a request's answer (or its error) and whether it can be used.
func (s *Service) answer(ctx context.Context, r JobRequest, res ChatResult, errMsg string, p Pricing, cost float64) error {
	u := res.Usage
	est := p.Cost(u)
	if cost == 0 {
		cost = est
	}
	if errMsg == "" {
		var src []string
		if r.Step == StepTranslate {
			j, err := s.GetJob(ctx, r.jobID)
			if err != nil {
				return err
			}
			src, _, _ = j.unitTexts()
		}
		errMsg = validate(r, res, src)
	}
	state := reqDone
	if errMsg != "" {
		state = reqFailed
	}
	_, err := s.db.ExecContext(ctx, `UPDATE ai_job_requests SET state = ?, answer = ?, prompt_tokens = ?, cached_tokens = ?,
			cache_write_tokens = ?, output_tokens = ?, reasoning_tokens = ?, est_cost = ?, cost = ?, error = ?, finished_at = ?
		WHERE id = ?`, state, res.Text, u.PromptTokens, u.CachedTokens, u.CacheWriteTokens, u.CompletionTokens, u.ReasoningTokens,
		est, cost, errMsg, s.now().UTC().Format(time.RFC3339), r.ID)
	return err
}

// errCutOff starts the error of an answer stopped by max_tokens;
// errCutOffEmpty, of one stopped before any text (all of it reasoning).
const (
	errCutOff      = "the answer was cut off"
	errCutOffEmpty = errCutOff + " before any text"
)

// validate says why an answer can't be used ("" when it can). src is the
// job's source cues sent (translate step only: for the shifted-lines check).
func validate(r JobRequest, res ChatResult, src []string) string {
	text := strings.TrimSpace(res.Text)
	if text == "" {
		// "length" (OpenAI-style) or the provider's own reason (Anthropic: "max_tokens").
		if res.FinishReason == "length" || res.FinishReason == "max_tokens" {
			return errCutOffEmpty + " (reasoning used the token budget?)"
		}
		return "empty answer"
	}
	switch r.Step {
	case StepCorrect:
		return validateCorrect(r, text)
	case StepPrepare:
		if _, err := parseBible(text); err != nil {
			return err.Error()
		}
	case StepTranslate, StepEscalate:
		got := parseLines(text)
		var missing []int
		for _, n := range r.Nums {
			if strings.TrimSpace(got[n]) == "" {
				missing = append(missing, n)
			}
		}
		allowed := 0
		if r.Attempt >= maxAttempts {
			allowed = maxLeftOut(len(r.Nums))
			if r.Step == StepEscalate {
				allowed = len(r.Nums) // the cue keeps its reviewed text
			}
		}
		if len(missing) > allowed {
			return fmt.Sprintf("%d of %d cues missing (%s)", len(missing), len(r.Nums), numList(missing))
		}
		if r.Step == StepTranslate && r.Attempt < maxAttempts && len(src) > 0 {
			out := make([]string, len(src))
			for n, t := range got {
				if n >= 1 && n <= len(src) {
					out[n-1] = decodeLine(t)
				}
			}
			// On the last try the shifted lines are kept: the review realigns them.
			if lo, hi := shifted(src, out, r.Nums); lo > 0 {
				return fmt.Sprintf("the translations of cues %d–%d don't line up with their source cues (shifted): "+
					"each number must hold the translation of that same cue", lo, hi)
			}
		}
	}
	return ""
}

func numList(nums []int) string {
	parts := make([]string, 0, min(len(nums), 10))
	for _, n := range nums[:min(len(nums), 10)] {
		parts = append(parts, strconv.Itoa(n))
	}
	if len(nums) > 10 {
		parts = append(parts, "…")
	}
	return strings.Join(parts, ", ")
}

// customID names a request in a batch.
func customID(r JobRequest) string { return fmt.Sprintf("job-%d-req-%d", r.jobID, r.ID) }

// submitBatches sends the pending requests of batch jobs, one batch per model.
func (s *Service) submitBatches(ctx context.Context, c *Client) error {
	rows, prefixes, err := s.pendingRows(ctx, ModeBatch)
	if err != nil {
		return err
	}
	models, _, _ := s.Models(ctx, false)
	byModel := map[string][]JobRequest{}
	for _, r := range rows {
		byModel[r.Model] = append(byModel[r.Model], r)
	}
	for _, model := range slices.Sorted(maps.Keys(byModel)) {
		group := byModel[model]
		for len(group) > 0 {
			part := group[:min(batchMax, len(group))]
			group = group[len(part):]
			reqs := make([]BatchRequest, len(part))
			for i, r := range part {
				reqs[i] = BatchRequest{CustomID: customID(r), Body: chatRequest(prefixes[r.jobID], r, structuredOutput(models, model))}
			}
			info, err := c.CreateBatch(ctx, model, reqs)
			if err != nil {
				msg := "OpenRouter refused the batch: " + err.Error()
				if errors.Is(err, ErrNoCredits) {
					msg = "the OpenRouter balance is too low for this batch: add credits, then retry"
				}
				if err := s.failJobs(ctx, part, msg); err != nil {
					return err
				}
				continue
			}
			now := s.now().UTC().Format(time.RFC3339)
			tx, err := s.db.BeginTx(ctx, nil)
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO ai_batches (id, model, state, provider, requests, submitted_at) VALUES (?, ?, ?, ?, ?, ?)`,
				info.ID, model, cmp.Or(info.Status, BatchValidating), info.Provider, len(part), now)
			for _, r := range part {
				if err == nil {
					_, err = tx.ExecContext(ctx, `UPDATE ai_job_requests SET state = 'submitted', batch_id = ? WHERE id = ?`, info.ID, r.ID)
				}
			}
			if err == nil {
				err = tx.Commit()
			} else {
				_ = tx.Rollback()
			}
			if err != nil {
				return err
			}
			if err := s.logJobs(ctx, part, fmt.Sprintf("%%s: %%d request%%s added to batch %s (%s)", info.ID, model)); err != nil {
				return err
			}
		}
	}
	return nil
}

// logJobs adds a line to each job of rows: format gets the step, the job's
// request count and its plural.
func (s *Service) logJobs(ctx context.Context, rows []JobRequest, format string) error {
	count := map[int64]int{}
	step := map[int64]string{}
	for _, r := range rows {
		count[r.jobID]++
		step[r.jobID] = r.Step
	}
	for id, n := range count {
		j, err := s.GetJob(ctx, id)
		if err != nil {
			return err
		}
		j.logf(s.now(), format, step[id], n, plural(n))
		if err := s.saveJob(ctx, &j); err != nil {
			return err
		}
	}
	return nil
}

// failJobs fails the jobs of rows (their requests stay pending, for a retry).
func (s *Service) failJobs(ctx context.Context, rows []JobRequest, msg string) error {
	seen := map[int64]bool{}
	for _, r := range rows {
		if seen[r.jobID] {
			continue
		}
		seen[r.jobID] = true
		j, err := s.GetJob(ctx, r.jobID)
		if err != nil {
			return err
		}
		j.State, j.Error = JobFailed, msg
		j.logf(s.now(), "failed: %s", msg)
		if err := s.saveJob(ctx, &j); err != nil {
			return err
		}
	}
	return nil
}

// pollBatches reads the batches not finished yet, and stores the answers of
// those that are. A batch's real cost is shared out over its requests in
// proportion to their cost at the listed prices.
func (s *Service) pollBatches(ctx context.Context, c *Client) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id, model FROM ai_batches WHERE state NOT IN ('completed', 'failed', 'expired', 'cancelled')`)
	if err != nil {
		return err
	}
	type open struct{ id, model string }
	var batches []open
	for rows.Next() {
		var b open
		if err := rows.Scan(&b.id, &b.model); err != nil {
			_ = rows.Close()
			return err
		}
		batches = append(batches, b)
	}
	_ = rows.Close()
	if len(batches) == 0 {
		return nil
	}
	models, _, _ := s.Models(ctx, false)
	for _, b := range batches {
		info, err := c.GetBatch(ctx, b.id)
		if err != nil {
			slog.Warn("ai batch status", "batch", b.id, "err", err)
			continue
		}
		if err := s.noteBatch(ctx, b.id, info); err != nil {
			return err
		}
		if !BatchFinal(info.Status) {
			if _, err := s.db.ExecContext(ctx, `UPDATE ai_batches SET state = ?, provider = ? WHERE id = ?`, info.Status, info.Provider, b.id); err != nil {
				return err
			}
			continue
		}
		reqs, err := s.requests(ctx, `r.batch_id = ? AND r.state = 'submitted'`, b.id)
		if err != nil {
			return err
		}
		results := map[string]BatchResult{}
		if info.Status == BatchCompleted {
			list, err := c.BatchResults(ctx, b.id)
			if err != nil {
				slog.Warn("ai batch results", "batch", b.id, "err", err)
				continue
			}
			for _, x := range list {
				results[x.CustomID] = x
			}
		}
		p := price(models, b.model, true)
		sum := 0.0
		for _, r := range reqs {
			sum += p.Cost(results[customID(r)].Result.Usage)
		}
		for _, r := range reqs {
			x, ok := results[customID(r)]
			msg := x.Err
			if !ok {
				msg = "the batch " + info.Status + " without an answer for it"
				if info.Error != nil && info.Error.Message != "" {
					msg += ": " + info.Error.Message // the provider's reason, e.g. a setting the model refuses
				}
			}
			est := p.Cost(x.Result.Usage)
			cost := est
			if sum > 0 && info.Usage.Cost > 0 {
				cost = info.Usage.Cost * est / sum
			}
			if err := s.answer(ctx, r, x.Result, msg, p, cost); err != nil {
				return err
			}
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE ai_batches SET state = ?, provider = ?, cost = ?, finished_at = ? WHERE id = ?`,
			info.Status, info.Provider, info.Usage.Cost, s.now().UTC().Format(time.RFC3339), b.id); err != nil {
			return err
		}
		if err := s.logJobs(ctx, reqs, fmt.Sprintf("%%s: %%d answer%%s from batch %s (%s, %s, batch cost %s)",
			b.id, info.Status, cmp.Or(info.Provider, "provider unknown"), usd(info.Usage.Cost))); err != nil {
			return err
		}
	}
	return nil
}
