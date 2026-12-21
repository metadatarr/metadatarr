package ai

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Subtitles from the audio (#239): an AI translation job whose source is the
// video's audio. Two steps come before the translation: Listen (speech to
// text, chunk by chunk) and ✦ Correct (names, then the doubtful lines, with
// the work's context). Their lines become the job's cues. Nothing here
// writes to Plex.

// The two steps of a job made from the audio.
const (
	StepListen  = "listen"
	StepCorrect = "correct"

	// SourceAudio is the job source of a job made from the audio.
	SourceAudio = "audio"
	// Outputs of such a job: the library's language, and what is said.
	OutputTarget = "target"
	OutputAudio  = "audio"

	// listenParallel is how many chunks are sent at once.
	listenParallel = 4
	// correctChunk is how many lines a lines request has.
	correctChunk = 150
	// DefaultCorrectModel corrects when a preset has none.
	DefaultCorrectModel = presetCheapModel
)

// AudioInput is what a job made from the audio works on.
type AudioInput struct {
	Stream  int      `json:"stream"`  // the audio stream (0: Plex's default)
	Media   int      `json:"media"`   // the version (media index)
	Lang    string   `json:"lang"`    // language of what is said, ISO 639-1
	Seconds float64  `json:"seconds"` // length of the audio, for the plan and the progress
	Outputs []string `json:"outputs"` // OutputTarget and/or OutputAudio
	// Names are the cast and bible names of the work, besides Work.Characters.
	Names []string `json:"names,omitempty"`
	// Heard are the lines after Listen, and after Correct the lines kept;
	// Dropped the lines Correct took out as not dialogue.
	Heard   []HeardCue `json:"heard,omitempty"`
	Dropped []HeardCue `json:"dropped,omitempty"`
	// Fixed names: heard -> written, as Correct made them.
	NameFixes map[string]string `json:"name_fixes,omitempty"`
}

// Wants says whether the job makes the output.
func (a *AudioInput) Wants(out string) bool { return a != nil && slices.Contains(a.Outputs, out) }

// AudioChunk is a stretch of a video's audio, as the server reads it.
type AudioChunk struct {
	Index    int
	Offset   float64 // where the audio starts, in seconds of the video
	From, To float64 // its own stretch: words that start in it are its own
	Format   string  // mp3 or aac
	Data     []byte
}

// AudioReader reads a job's audio chunk by chunk through fn, in order.
type AudioReader func(ctx context.Context, j Job, fn func(AudioChunk) error) error

// ErrNoAudioReader is returned when no server reads audio.
var ErrNoAudioReader = errors.New("this server cannot read a video's audio")

func isAudio(j Job) bool { return j.Input.Audio != nil }

// ---- the models ----

// listenModels is the transcription model list, cached in memory.
type listenModels struct {
	mu   sync.Mutex
	at   time.Time
	list []Model
}

// TranscriptionModels returns the speech-to-text models of the endpoint, with
// their price per second of audio in Pricing.Prompt.
func (s *Service) TranscriptionModels(ctx context.Context) ([]Model, error) {
	s.listen.mu.Lock()
	defer s.listen.mu.Unlock()
	if s.listen.list != nil && s.now().Sub(s.listen.at) < s.ModelsMaxAge {
		return s.listen.list, nil
	}
	c, _, err := s.Client(ctx)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Data []Model `json:"data"`
	}
	if err := c.do(ctx, "GET", "/models?output_modalities=transcription", nil, &resp); err != nil {
		return nil, err
	}
	out := foldBatch(resp.Data)
	slices.SortFunc(out, func(a, b Model) int { return strings.Compare(a.ID, b.ID) })
	s.listen.list, s.listen.at = out, s.now()
	return out, nil
}

// listenPrice is a speech-to-text model's price per second of audio, -1 when unknown.
func listenPrice(models []Model, id string) float64 {
	for _, m := range models {
		if m.ID == id {
			if v, err := strconv.ParseFloat(m.Pricing.Prompt, 64); err == nil {
				return v
			}
		}
	}
	if id == DefaultListenModel {
		return 0.0000075
	}
	return -1
}

// ---- the estimate ----

// Typical length of a spoken line, for an estimate made before listening.
const (
	linesPerMinute = 12
	charsPerLine   = 38
)

// AudioEstimate sizes a job made from the audio before anything is heard: the
// Listen cost by length, the Correct step by the doubtful share (all lines for
// that scope), and the translation on an expected line count.
type AudioEstimate struct {
	JobEstimate
	Lines   int     `json:"lines"`
	Minutes float64 `json:"minutes"`
	// Translated: the job translates what is said (its language is not the library's).
	Translated bool `json:"translated"`
}

// EstimateAudio sizes a job made from the audio, with no request.
func (s *Service) EstimateAudio(ctx context.Context, in JobInput, steps map[string]StepConfig) (AudioEstimate, error) {
	a := in.Audio
	if a == nil {
		return AudioEstimate{}, errors.New("not a job made from the audio")
	}
	models, _, _ := s.Models(ctx, false)
	stt, _ := s.TranscriptionModels(ctx)
	lines := max(1, int(a.Seconds/60*linesPerMinute))
	out := AudioEstimate{Lines: lines, Minutes: a.Seconds / 60}
	// Listen.
	ls := StepEstimate{Step: StepListen, Model: steps[StepListen].Model, Requests: int(a.Seconds/300) + 1}
	if p := listenPrice(stt, ls.Model); p >= 0 {
		ls.Cost = max(a.Seconds, 10) * p
		ls.BatchCost = ls.Cost
	} else {
		ls.Cost, ls.BatchCost = -1, -1
	}
	// Correct.
	cs := StepEstimate{Step: StepCorrect, Model: steps[StepCorrect].Model, Reasoning: steps[StepCorrect].Reasoning}
	if cs.Model != "" {
		doubtful := lines * doubtfulShare / 100
		if steps[StepCorrect].Scope == ReviewAll {
			doubtful = lines
		}
		ctxTokens := tokens(correctRules(in.Work)) + tokens(strings.Join(in.Work.Characters, ", "))
		cs.Requests = 1 + (doubtful+correctChunk-1)/correctChunk
		cs.InputTokens = cs.Requests*(ctxTokens+150) + lines*5 + doubtful*(charsPerLine/3*5+12)
		cs.OutputTokens = 200 + doubtful*30/100*(charsPerLine/3+12)
		cs.ReasoningTokens = (cs.Requests - 1) * reasoningTokens(StepReview, steps[StepCorrect].Reasoning, min(doubtful, correctChunk))
		cs.OutputTokens += cs.ReasoningTokens
		cs.Cost, cs.BatchCost = -1, -1
		for _, m := range models {
			if m.ID == cs.Model {
				per := cs.InputTokens / max(1, cs.Requests)
				u := Usage{PromptTokens: cs.InputTokens, CompletionTokens: cs.OutputTokens}
				cs.Cost = m.Pricing.At(per).Cost(u)
				cs.BatchCost = cs.Cost
			}
		}
	}
	out.Steps = []StepEstimate{ls}
	if cs.Model != "" {
		out.Steps = append(out.Steps, cs)
	}
	// Translate, on a placeholder source of the expected size.
	out.Translated = steps[StepTranslate].Model != "" && a.Wants(OutputTarget) && a.Lang != in.Work.TargetLang
	out.Cues, out.Sent = lines, lines
	if out.Translated {
		ph := in
		ph.Texts = make([]string, lines)
		ph.Durations = make([]int, lines)
		for i := range ph.Texts {
			ph.Texts[i] = strings.Repeat("word ", charsPerLine/5)
			ph.Durations[i] = 2500
		}
		ph.Audio = nil
		e, err := s.EstimateSteps(ctx, ph, steps, false)
		if err != nil {
			return out, err
		}
		out.Steps = append(out.Steps, e.Steps...)
	}
	for _, se := range out.Steps {
		if se.Cost < 0 || out.Cost < 0 {
			out.Cost, out.BatchCost = -1, -1
			continue
		}
		out.Cost += se.Cost
		out.BatchCost += se.BatchCost
	}
	return out, nil
}

// ---- Listen ----

// listenRow is a chunk's request row: its answer is the compact transcription.
type listenRow struct {
	id    int64
	state string
	text  string
}

// listenJob hears a job's audio, builds its lines, and moves the job to Correct.
// It runs in a goroutine of its own, one per job (a film takes minutes).
func (s *Service) listenJob(ctx context.Context, id int64) {
	defer func() {
		s.jobs.mu.Lock()
		delete(s.jobs.listening, id)
		s.jobs.mu.Unlock()
		s.wake()
	}()
	fail := func(j Job, msg string) {
		if ctx.Err() != nil {
			return // stopped: it resumes at the next start
		}
		cur, err := s.GetJob(context.WithoutCancel(ctx), id)
		if err != nil || cur.State != JobRunning {
			return
		}
		cur.State, cur.Error = JobFailed, "listen: "+msg
		cur.logf(s.now(), "failed: %s", cur.Error)
		if err := s.saveJob(context.WithoutCancel(ctx), &cur); err != nil {
			slog.Error("save job", "job", id, "err", err)
		}
	}
	j, err := s.GetJob(ctx, id)
	if err != nil || j.State != JobRunning || j.Step != StepListen {
		return
	}
	c, _, err := s.Client(ctx)
	if err != nil {
		fail(j, err.Error())
		return
	}
	if s.Audio == nil {
		fail(j, ErrNoAudioReader.Error())
		return
	}
	cfg := j.Steps[StepListen]
	prev, err := s.requests(ctx, `r.job_id = ? AND r.step = ?`, id, StepListen)
	if err != nil {
		fail(j, err.Error())
		return
	}
	done := map[int]string{} // chunk -> compact transcription
	attempts := map[int]int{}
	for _, r := range prev {
		attempts[r.Chunk] = max(attempts[r.Chunk], r.Attempt)
		if r.State == reqDone {
			done[r.Chunk] = r.Answer
		}
	}
	type result struct {
		t        Transcription
		offset   float64
		from, to float64
	}
	var mu sync.Mutex
	results := map[int]result{}
	var wg sync.WaitGroup
	sem := make(chan struct{}, listenParallel)
	var firstErr error
	stop := func(err error) {
		mu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		mu.Unlock()
	}
	failed := func() error { mu.Lock(); defer mu.Unlock(); return firstErr }
	lang := cmp.Or(j.Input.Audio.Lang, "")
	readErr := s.Audio(ctx, j, func(ch AudioChunk) error {
		if err := failed(); err != nil {
			return err
		}
		if raw, ok := done[ch.Index]; ok {
			t, err := parseCompact(raw)
			if err == nil {
				mu.Lock()
				results[ch.Index] = result{t, ch.Offset, ch.From, ch.To}
				mu.Unlock()
				return nil
			}
		}
		sem <- struct{}{}
		wg.Add(1)
		attempts[ch.Index]++ // the reader calls fn one chunk at a time
		attempt := attempts[ch.Index]
		go func() {
			defer func() { <-sem; wg.Done() }()
			nums, _ := json.Marshal([]int{int(ch.From), int(ch.To)})
			now := s.now().UTC().Format(time.RFC3339)
			res, err := s.db.ExecContext(ctx, `INSERT INTO ai_job_requests (job_id, step, chunk, attempt, nums, model, state, user, created_at)
				VALUES (?, ?, ?, ?, ?, ?, 'pending', '', ?)`, id, StepListen, ch.Index, attempt, string(nums), cfg.Model, now)
			if err != nil {
				stop(err)
				return
			}
			rowID, _ := res.LastInsertId()
			s.sending(rowID, true)
			t, terr := c.Transcribe(ctx, cfg.Model, ch.Format, lang, ch.Data)
			s.sending(rowID, false)
			if terr != nil {
				if ctx.Err() == nil {
					_, _ = s.db.ExecContext(context.WithoutCancel(ctx), `UPDATE ai_job_requests SET state = 'failed', error = ?, finished_at = ? WHERE id = ?`,
						terr.Error(), s.now().UTC().Format(time.RFC3339), rowID)
				}
				stop(terr)
				return
			}
			_, err = s.db.ExecContext(ctx, `UPDATE ai_job_requests SET state = 'done', answer = ?, cost = ?, est_cost = ?, finished_at = ? WHERE id = ?`,
				t.compact(), t.Usage.Cost, t.Usage.Cost, s.now().UTC().Format(time.RFC3339), rowID)
			if err != nil {
				stop(err)
				return
			}
			mu.Lock()
			results[ch.Index] = result{t, ch.Offset, ch.From, ch.To}
			mu.Unlock()
		}()
		return nil
	})
	wg.Wait()
	if err := cmp.Or(failed(), readErr); err != nil {
		fail(j, err.Error())
		return
	}
	var words []Word
	var segs []SpeechSegment
	for _, i := range slices.Sorted(maps.Keys(results)) {
		r := results[i]
		w, sg := ChunkSpeech(r.t, r.offset, r.from, cmp.Or(r.to, 1e9))
		words, segs = append(words, w...), append(segs, sg...)
	}
	cues := BuildLines(words, segs)
	cur, err := s.GetJob(context.WithoutCancel(ctx), id)
	if err != nil || cur.State != JobRunning || cur.Step != StepListen {
		return
	}
	if len(cues) == 0 {
		cur.State, cur.Error = JobFailed, "no speech was heard in this audio"
		cur.logf(s.now(), "failed: %s", cur.Error)
		_ = s.saveJob(context.WithoutCancel(ctx), &cur)
		return
	}
	cur.Input.Audio.Heard = cues
	if cur.Steps[StepCorrect].Model == "" { // no correction: what is heard is what is kept
		s.applyCorrect(&cur, nil)
	}
	flagged := len(Doubtful(cues))
	cur.logf(s.now(), "listen: %d lines from %d words (%s, %d chunk%s); %d doubtful", len(cues), len(words), cfg.Model, len(results), plural(len(results)), flagged)
	s.nextStep(&cur)
	if err := s.saveJob(context.WithoutCancel(ctx), &cur); err != nil {
		slog.Error("save job", "job", id, "err", err)
	}
}

// startListening starts the Listen of each running job at that step.
func (s *Service) startListening(ctx context.Context) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM ai_jobs WHERE state = ? AND step = ?`, JobRunning, StepListen)
	if err != nil {
		slog.Error("listening jobs", "err", err)
		return
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	_ = rows.Close()
	for _, id := range ids {
		s.jobs.mu.Lock()
		if s.jobs.listening == nil {
			s.jobs.listening = map[int64]bool{}
		}
		// One film is heard at a time: the transcode of the next waits (the Plex server's load).
		busy := len(s.jobs.listening) > 0
		if !busy {
			s.jobs.listening[id] = true
		}
		s.jobs.mu.Unlock()
		if !busy {
			go s.listenJob(ctx, id)
		}
	}
}

// ListenProgress is how many seconds of the audio are heard.
func (s *Service) listenProgress(ctx context.Context, j *Job) {
	var heard float64
	rows, err := s.db.QueryContext(ctx, `SELECT nums FROM ai_job_requests WHERE job_id = ? AND step = ? AND state = 'done'`, j.ID, StepListen)
	if err != nil {
		return
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var raw string
		var n []int
		if rows.Scan(&raw) == nil && json.Unmarshal([]byte(raw), &n) == nil && len(n) == 2 {
			heard += float64(n[1] - n[0])
		}
	}
	j.StepDone = int(min(heard, j.Input.Audio.Seconds) / 60)
	j.StepTotal = int(j.Input.Audio.Seconds/60 + 0.5)
}

// ---- Correct ----

func correctRules(w SubtitleWork) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You correct the transcript of a speech-to-text model for the %s ", cmp.Or(w.Type, "video"))
	if w.ShowTitle != "" {
		fmt.Fprintf(&b, "%q, season %d episode %d (%q)", w.ShowTitle, w.Season, w.Episode, w.Title)
	} else {
		fmt.Fprintf(&b, "%q (%d)", w.Title, w.Year)
	}
	fmt.Fprintf(&b, ". The speech is in %q. You cannot hear the audio: you only fix what the context settles.\n", cmp.Or(w.SourceLang, "its language"))
	if w.Synopsis != "" {
		fmt.Fprintf(&b, "Synopsis: %s\n", w.Synopsis)
	}
	if len(w.Characters) > 0 {
		fmt.Fprintf(&b, "Characters and cast: %s\n", strings.Join(w.Characters, ", "))
	}
	b.WriteString("Rules: keep the words as said (no rewording, no translation, no added punctuation style); fix only misheard names, " +
		"terms and clear mishearings; a line that is not dialogue (a filler invented over noise, music, credits text) may be dropped.\n")
	return b.String()
}

var midWord = regexp.MustCompile(`[\p{L}][\p{L}'’-]*`)

// capitalisedWords counts the capitalised words heard in the middle of a
// sentence (not the first word of a line): the candidates for misheard names.
func capitalisedWords(cues []HeardCue) map[string]int {
	counts := map[string]int{}
	for _, c := range cues {
		text := strings.ReplaceAll(c.Text, "\n", " ")
		sentenceStart := true
		for _, tok := range strings.Fields(text) {
			w := midWord.FindString(tok)
			r, _ := utf8.DecodeRuneInString(w)
			if !sentenceStart && w != "" && unicode.IsUpper(r) && utf8.RuneCountInString(w) > 1 && w != "I" && !strings.HasPrefix(w, "I'") {
				counts[strings.TrimRight(w, "'’-")]++
			}
			sentenceStart = endsSentence(tok)
		}
	}
	return counts
}

// workNames lists the names the context gives: characters, cast, bible.
func workNames(in JobInput) []string {
	names := slices.Clone(in.Work.Characters)
	if in.Audio != nil {
		names = append(names, in.Audio.Names...)
	}
	seen := map[string]bool{}
	var out []string
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

func correctNamesMessage(in JobInput, cues []HeardCue) string {
	counts := capitalisedWords(cues)
	words := slices.SortedFunc(maps.Keys(counts), func(a, b string) int { return cmp.Or(counts[b]-counts[a], strings.Compare(a, b)) })
	if len(words) > 150 {
		words = words[:150]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Names and terms of this work: %s\n\n", cmp.Or(strings.Join(workNames(in), ", "), "(none known)"))
	b.WriteString("Capitalised words the speech model heard in the middle of sentences, with how often:\n")
	for _, w := range words {
		fmt.Fprintf(&b, "%s (%d)\n", w, counts[w])
	}
	b.WriteString("\nWhich of these heard words are misheard names or terms of this work? Answer JSON only: " +
		`{"names": {"<heard>": "<correct spelling>"}} with only the words to change; {"names": {}} when none. ` +
		"Change a word only when the names above or the synopsis settle it.")
	return b.String()
}

func correctLinesMessage(in JobInput, cues []HeardCue, nums []int) string {
	var b strings.Builder
	b.WriteString("Doubtful lines of the transcript (n|line|why it is doubtful), each with the lines around it (marked with a dash).\n")
	shown := map[int]bool{}
	for _, n := range nums {
		for k := max(1, n-2); k <= min(len(cues), n+2); k++ {
			if shown[k] {
				continue
			}
			shown[k] = true
			if slices.Contains(nums, k) {
				why := strings.Join(cues[k-1].Flags, ", ")
				fmt.Fprintf(&b, "%d|%s|%s\n", k, encodeLine(cues[k-1].Text), cmp.Or(why, "check"))
			} else {
				fmt.Fprintf(&b, "-%d|%s\n", k, encodeLine(cues[k-1].Text))
			}
		}
	}
	b.WriteString("\nFix the numbered lines (not the dashed ones) with the rules above. Answer JSON only: " +
		`{"fix": [{"n": 0, "text": "<the line corrected>", "why": "<short reason>"}], "drop": [<n of lines that are not dialogue>]}. ` +
		"List only lines you change or drop.")
	return b.String()
}

// correctSpecs are the requests of the Correct step: the names (chunk 0),
// then the doubtful lines, or every line for that scope.
func correctSpecs(j Job) []spec {
	cues := j.Input.Audio.Heard
	specs := []spec{{chunk: 0, user: correctNamesMessage(j.Input, cues), maxTokens: 2000}}
	nums := Doubtful(cues)
	for i := range nums {
		nums[i]++
	}
	if j.Steps[StepCorrect].Scope == ReviewAll {
		nums = span(1, len(cues))
	}
	for lo := 0; lo < len(nums); lo += correctChunk {
		part := nums[lo:min(lo+correctChunk, len(nums))]
		specs = append(specs, spec{chunk: len(specs), nums: part, user: correctLinesMessage(j.Input, cues, part),
			maxTokens: 6000 + room(j.Steps[StepCorrect])})
	}
	return specs
}

// jsonObject cuts the first JSON object out of an answer (a model may fence it).
func jsonObject(s string) string {
	i, k := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if i < 0 || k < i {
		return ""
	}
	return s[i : k+1]
}

type namesAnswer struct {
	Names map[string]string `json:"names"`
}

type linesAnswer struct {
	Fix []struct {
		N    int    `json:"n"`
		Text string `json:"text"`
		Why  string `json:"why"`
	} `json:"fix"`
	Drop []int `json:"drop"`
}

// validateCorrect says why a Correct answer can't be used ("" when it can).
func validateCorrect(r JobRequest, text string) string {
	raw := jsonObject(text)
	if r.Chunk == 0 {
		var a namesAnswer
		if json.Unmarshal([]byte(raw), &a) != nil {
			return "the answer is not the JSON asked for"
		}
		return ""
	}
	var a linesAnswer
	if json.Unmarshal([]byte(raw), &a) != nil {
		return "the answer is not the JSON asked for"
	}
	return ""
}

// applyCorrect uses the Correct answers: names first, applied to every line,
// then the fixes and drops of the doubtful lines. The lines kept become the
// job's cues.
func (s *Service) applyCorrect(j *Job, rows []JobRequest) {
	a := j.Input.Audio
	cues := slices.Clone(a.Heard)
	set := func(i int, text, why string, changed bool) {
		if cues[i].Text == text {
			return
		}
		if cues[i].Heard == "" {
			cues[i].Heard = cues[i].Text
		}
		cues[i].Text, cues[i].Why = text, why
		cues[i].Changed = cues[i].Changed || changed
	}
	nameFixes := map[string]string{}
	for _, r := range rows {
		if r.Chunk != 0 {
			continue
		}
		var na namesAnswer
		_ = json.Unmarshal([]byte(jsonObject(r.Answer)), &na)
		for from, to := range na.Names {
			if from = strings.TrimSpace(from); from != "" && strings.TrimSpace(to) != "" && from != strings.TrimSpace(to) {
				nameFixes[from] = strings.TrimSpace(to)
			}
		}
	}
	for from, to := range nameFixes {
		re := regexp.MustCompile(`(^|[^\p{L}])` + regexp.QuoteMeta(from) + `($|[^\p{L}])`)
		for i := range cues {
			for re.MatchString(cues[i].Text) { // adjacent matches share a separator
				next := re.ReplaceAllString(cues[i].Text, "${1}"+strings.ReplaceAll(to, "$", "$$")+"${2}")
				if next == cues[i].Text {
					break
				}
				set(i, next, fmt.Sprintf("name: %s → %s", from, to), false)
			}
		}
	}
	a.NameFixes = nameFixes
	fixed, dropped := 0, map[int]bool{}
	for _, r := range rows {
		if r.Chunk == 0 {
			continue
		}
		var la linesAnswer
		_ = json.Unmarshal([]byte(jsonObject(r.Answer)), &la)
		for _, f := range la.Fix {
			if f.N >= 1 && f.N <= len(cues) && slices.Contains(r.Nums, f.N) {
				if text := strings.TrimSpace(f.Text); text != "" && text != cues[f.N-1].Text {
					set(f.N-1, decodeLine(text), cmp.Or(strings.TrimSpace(f.Why), "fixed"), true)
					fixed++
				}
			}
		}
		for _, n := range la.Drop {
			if n >= 1 && n <= len(cues) && slices.Contains(r.Nums, n) {
				dropped[n-1] = true
			}
		}
	}
	a.Heard, a.Dropped = nil, nil
	j.Input.Texts, j.Input.Durations, j.Corrections = nil, nil, nil
	for i, c := range cues {
		if dropped[i] {
			a.Dropped = append(a.Dropped, c)
			continue
		}
		a.Heard = append(a.Heard, c)
		j.Input.Texts = append(j.Input.Texts, c.Text)
		j.Input.Durations = append(j.Input.Durations, c.End-c.Start)
		if c.Heard != "" {
			j.Corrections = append(j.Corrections, Correction{N: len(a.Heard), Step: StepCorrect, Before: c.Heard, After: c.Text, Why: c.Why})
		}
	}
	j.Texts = slices.Clone(j.Input.Texts)
	j.logf(s.now(), "correct: %d name%s fixed everywhere, %d line%s fixed, %d dropped", len(nameFixes), plural(len(nameFixes)), fixed, plural(fixed), len(dropped))
}

// prepareAudioJob fills what a job made from the audio needs before it starts:
// the steps it will run, and the names the stored bibles of the season give.
func (s *Service) prepareAudioJob(ctx context.Context, nj *NewJob) {
	in := &nj.Input
	if !in.Audio.Wants(OutputTarget) || in.Audio.Lang == in.Work.TargetLang {
		steps := maps.Clone(nj.Steps)
		for _, st := range ModelSteps { // nothing to translate
			steps[st] = StepConfig{}
		}
		nj.Steps = steps
	}
	var raw string
	if err := s.db.QueryRowContext(ctx, `SELECT bible FROM ai_bibles WHERE key = ? LIMIT 1`, in.BibleKey).Scan(&raw); err == nil {
		var b Bible
		if json.Unmarshal([]byte(raw), &b) == nil {
			for _, c := range b.Characters {
				in.Audio.Names = append(in.Audio.Names, c.Name)
			}
		}
	}
}

// createAudioJob starts a job made from the audio: it first listens.
func (s *Service) createAudioJob(ctx context.Context, nj NewJob, steps map[string]StepConfig) (Job, error) {
	if nj.Input.Audio == nil || nj.Input.Audio.Seconds <= 0 {
		return Job{}, &SetupError{"the audio has no length"}
	}
	if !nj.Input.Audio.Wants(OutputTarget) && !nj.Input.Audio.Wants(OutputAudio) {
		return Job{}, &SetupError{"pick a subtitle to make"}
	}
	if steps[StepListen].Model == "" {
		return Job{}, &SetupError{"no speech-to-text model is set: pick one in Settings → AI → Presets"}
	}
	nj.Steps = steps
	s.prepareAudioJob(ctx, &nj)
	e, err := s.EstimateAudio(ctx, nj.Input, nj.Steps)
	if err != nil {
		return Job{}, err
	}
	w := nj.Input.Work
	j := Job{Kind: JobKindSubtitle, RatingKey: w.RatingKey, Lang: w.TargetLang, Mode: nj.Mode, State: JobRunning, Step: StepListen,
		Title: nj.Title, Batch: nj.Batch, Preset: nj.Preset, Steps: nj.Steps, Input: nj.Input, Estimate: e.Cost, Flags: []Flag{}, Corrections: []Correction{}}
	if nj.Mode == ModeBatch {
		j.Estimate = e.BatchCost
	}
	j.logf(s.now(), "job created from the audio: %.0f min of %s, estimate %s", nj.Input.Audio.Seconds/60, nj.Input.Audio.Lang, usd(j.Estimate))
	if j.Preset != "" {
		j.logf(s.now(), "preset: %s", j.Preset)
	}
	if j.Payload, err = json.Marshal(nj.Payload); err != nil {
		return Job{}, err
	}
	now := s.now().UTC().Format(time.RFC3339)
	j.CreatedAt, j.UpdatedAt = now, now
	in, _ := json.Marshal(j.Input)
	res, err := s.db.ExecContext(ctx, `INSERT INTO ai_jobs (kind, rating_key, reference_id, lang, mode, state, step, title, steps,
			input, payload, bible, texts, flags, corrections, log, estimate, created_at, updated_at, batch, preset)
		VALUES (?, ?, 0, ?, ?, ?, ?, ?, ?, ?, ?, '', '[]', '[]', '[]', ?, ?, ?, ?, ?, ?)`,
		j.Kind, j.RatingKey, j.Lang, j.Mode, j.State, j.Step, j.Title, plainJSON(j.Steps),
		string(in), string(j.Payload), plainJSON(j.Log), j.Estimate, now, now, j.Batch, j.Preset)
	if err != nil {
		return Job{}, err
	}
	j.ID, _ = res.LastInsertId()
	s.wake()
	return j, nil
}

// AudioSummary is what a job page shows of a job made from the audio.
type AudioSummary struct {
	Lang    string   `json:"lang"`
	Stream  int      `json:"stream"`
	Seconds float64  `json:"seconds"`
	Outputs []string `json:"outputs"`
	// Lines heard (kept after Correct), how many the speech checks doubted,
	// by check, and what Correct did.
	Lines     int               `json:"lines"`
	Doubtful  int               `json:"doubtful"`
	Flags     map[string]int    `json:"flags"`
	NameFixes map[string]string `json:"name_fixes"`
	Fixed     int               `json:"fixed"`
	Dropped   int               `json:"dropped"`
	Timing    int               `json:"timing"` // share of lines no check doubted and Correct left, %
}

func (a *AudioInput) summary(cs []Correction) *AudioSummary {
	if a == nil {
		return nil
	}
	out := &AudioSummary{Lang: a.Lang, Stream: a.Stream, Seconds: a.Seconds, Outputs: a.Outputs, Lines: len(a.Heard),
		Doubtful: len(Doubtful(a.Heard)), Flags: map[string]int{}, NameFixes: a.NameFixes, Dropped: len(a.Dropped), Timing: TimingShare(a.Heard)}
	for _, c := range a.Heard {
		for _, f := range c.Flags {
			out.Flags[f]++
		}
		if c.Changed {
			out.Fixed++
		}
	}
	if out.NameFixes == nil {
		out.NameFixes = map[string]string{}
	}
	return out
}
