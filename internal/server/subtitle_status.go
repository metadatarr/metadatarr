package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/checks"
	"github.com/metadatarr/metadatarr/internal/settings"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// Subtitle studio statuses (#57): each overview row's status includes the
// work in flight (AI translations, the batch fix) and the drafts waiting to
// be applied; sync is measured in the background, not from a click.

// recentJobs bounds the AI jobs looked at for the overview (newest first).
const recentJobs = 500

// subtitleOverview lists the overview rows with their work and state.
func (s *Server) subtitleOverview(ctx context.Context) ([]subtitles.OverviewRow, int, error) {
	rows, err := s.subtitles.Overview(ctx, checks.NormLang)
	if err != nil {
		return nil, 0, err
	}
	threshold := 80
	if v, err := s.settings.Get(ctx, settings.KeySubtitleSyncThreshold); err == nil {
		threshold, _ = strconv.Atoi(v)
	}
	skipAudio := false
	if v, err := s.settings.Get(ctx, settings.KeySubtitleSkipAudio); err == nil {
		skipAudio = v == "on"
	}
	work, err := s.rowWork(ctx, true)
	if err != nil {
		return nil, 0, err
	}
	aiChecks, err := s.subtitles.AIChecks(ctx)
	if err != nil {
		return nil, 0, err
	}
	ignores, err := s.subtitles.Ignores(ctx)
	if err != nil {
		return nil, 0, err
	}
	for i := range rows {
		if c, ok := aiChecks[rows[i].RatingKey+"/"+rows[i].Lang]; ok && rows[i].Check != nil && rows[i].Check.StreamID == c.StreamID {
			rows[i].AICheck = &c
		}
		w := work[rows[i].RatingKey+"/"+rows[i].Lang]
		if w != nil && w.State == subtitles.WorkReady && rows[i].AppliedAt > w.CreatedAt {
			w = nil // superseded: a subtitle was applied since this draft was made
		}
		rows[i].Work = w
		rows[i].SetState(threshold)
		if skipAudio {
			rows[i].SkipAudio()
		}
		if g, ok := ignores[rows[i].Owner()]; ok {
			rows[i].Ignore(g.IgnoredAt)
		}
	}
	return rows, threshold, nil
}

// rowWork maps "ratingKey/lang" to its work: a running AI job or batch
// search first, else a draft not applied yet (the newest), else a batch skip.
// scores false leaves the AI drafts' scores out (it reads each draft).
func (s *Server) rowWork(ctx context.Context, scores bool) (map[string]*subtitles.Work, error) {
	out := map[string]*subtitles.Work{}
	set := func(key string, w *subtitles.Work) {
		if old := out[key]; old == nil || (w.State == subtitles.WorkRunning && old.State != subtitles.WorkRunning) ||
			(w.State == subtitles.WorkReady && old.State == subtitles.WorkSkipped) {
			out[key] = w
		}
	}
	unsaved, err := s.subtitles.UnsavedDrafts(ctx)
	if err != nil {
		return nil, err
	}
	if s.ai != nil {
		for _, state := range []string{"running", "ready"} {
			jobs, err := s.ai.Jobs(ctx, state, recentJobs)
			if err != nil {
				return nil, err
			}
			newest := map[string]bool{} // only the newest ready job of a row counts (jobs come newest first)
			for _, j := range jobs {
				if j.Kind != ai.JobKindSubtitle {
					continue
				}
				key := j.RatingKey + "/" + j.Lang
				if j.State == "ready" {
					if newest[key] {
						continue // an older translation: superseded by the newer one
					}
					newest[key] = true
				}
				if j.State == "running" {
					set(key, &subtitles.Work{Kind: subtitles.WorkAI, State: subtitles.WorkRunning, JobID: j.ID,
						Step: j.Step, Done: j.StepDone, Total: j.StepTotal, Score: -1})
				} else if unsaved[j.DraftID] {
					score, aiScore := -1, -1
					if scores {
						score, aiScore = s.draftScores(ctx, j.RatingKey, j.DraftID)
					}
					set(key, &subtitles.Work{Kind: subtitles.WorkAI, State: subtitles.WorkReady, JobID: j.ID,
						DraftID: j.DraftID, Score: score, AIScore: aiScore, CreatedAt: j.CreatedAt})
				}
			}
		}
	}
	b, err := s.subtitles.GetBatch(ctx)
	if err != nil {
		return nil, err
	}
	for _, it := range b.Items {
		key := it.RatingKey + "/" + it.Lang
		switch {
		case it.Status == subtitles.BatchPending && b.State != subtitles.BatchDone:
			w := &subtitles.Work{Kind: subtitles.WorkBatch, State: subtitles.WorkRunning, Score: -1}
			if b.State == subtitles.BatchPaused {
				w.Until = b.PausedUntil // waiting for the quota, not searching
			}
			set(key, w)
		case (it.Status == subtitles.BatchReady || it.Status == subtitles.BatchPoor) && unsaved[it.DraftID]:
			set(key, &subtitles.Work{Kind: subtitles.WorkBatch, State: subtitles.WorkReady, DraftID: it.DraftID, Score: it.Score, AIScore: it.AIScore, CreatedAt: b.StartedAt})
		case it.Status == subtitles.BatchSkipped:
			set(key, &subtitles.Work{Kind: subtitles.WorkBatch, State: subtitles.WorkSkipped, Reason: it.Reason, Score: -1})
		}
	}
	return out, nil
}

// draftScores are a draft's sync quality against its reference (-1: no
// reference, or unreadable) and its AI checks score (-1: not scored).
func (s *Server) draftScores(ctx context.Context, ratingKey, id string) (sync, ai int) {
	d, err := s.subtitles.Get(ctx, ratingKey, id)
	if err != nil {
		return -1, -1
	}
	if len(d.Reference) == 0 {
		return -1, d.AIScore
	}
	return subtitles.Analyze(d.Reference, d.Cues).Score, d.AIScore
}

// measureSyncLoop measures, one item at a time, the sync of the overview rows
// that need it (only reads from Plex). A row whose measure needs a whole-file
// read, or failed, waits for its next scan or a Re-check click; rows Plex
// couldn't be reached for are tried again on the next pass. Idle, it looks
// again every idle.
func (s *Server) measureSyncLoop(ctx context.Context, idle time.Duration) {
	tried := map[string]string{} // rating key -> scanned_at when last tried
	for ctx.Err() == nil {
		if s.measurePending(ctx, tried) == 0 {
			select {
			case <-ctx.Done():
			case <-time.After(idle):
			}
		}
	}
}

// measurePending measures the rows not tried since their last scan; it returns how many it read.
func (s *Server) measurePending(ctx context.Context, tried map[string]string) int {
	rows, _, err := s.subtitleOverview(ctx)
	if err != nil {
		slog.Error("background sync measure: overview", "err", err)
		return 0
	}
	n, failed := 0, 0
	for _, r := range rows {
		if ctx.Err() != nil || !r.NeedsMeasure() || tried[r.RatingKey] == r.ScannedAt {
			continue
		}
		if failed >= 3 {
			return n // Plex unreachable: the rows left are tried again later
		}
		d, err := s.checks.Detail(ctx, r.RatingKey)
		if err != nil {
			continue
		}
		st, err := s.newStudio(ctx, d)
		if err != nil {
			return n // no Plex server selected (not signed in): try again later
		}
		st.noWholeFile = true
		streams, err := st.streams(ctx)
		if err != nil {
			slog.Warn("background sync measure: read item", "item", r.RatingKey, "err", err)
			failed++
			continue
		}
		failed = 0
		tried[r.RatingKey] = r.ScannedAt
		n++
		// A failed read is not stored as "Measure failed" (it may be a Plex blip); a
		// whole-file read is left to a Re-check click.
		if c, apiErr := s.measureSync(ctx, st, streams); apiErr == nil && c.Status != subtitles.SyncError {
			if err := s.subtitles.SaveSync(ctx, r.RatingKey, &c); err != nil {
				slog.Error("save subtitle sync check", "err", err)
			}
		}
	}
	return n
}

// recheckQueue holds the rows the user asked to measure again (#59), measured
// in the background, one at a time (only reads from Plex).
type recheckQueue struct {
	mu      sync.Mutex
	keys    []string // waiting or being measured, in order
	running bool
}

// measuring lists the rows waiting for, or in, a re-check.
func (q *recheckQueue) measuring() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]string{}, q.keys...) // never nil: the UI reads its length
}

// handleRecheckSubtitles queues the given rows for a sync measure. Body:
// {"keys": ["…"]} (1 to 2000). Unlike a single Re-check, a file whose index
// doesn't list its subtitles is not read whole: that row keeps its result.
func (s *Server) handleRecheckSubtitles(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	var body struct {
		Keys []string `json:"keys"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Keys) == 0 || len(body.Keys) > 2000 {
		writeError(w, http.StatusBadRequest, `body must be {"keys": ["…"]} (1 to 2000)`)
		return
	}
	body.Keys = s.dropIgnored(r.Context(), body.Keys)
	q := &s.recheck
	q.mu.Lock()
	for _, k := range body.Keys {
		if !slices.Contains(q.keys, k) {
			q.keys = append(q.keys, k)
		}
	}
	if !q.running {
		q.running = true
		s.bg.Go(s.runRecheck)
	}
	q.mu.Unlock()
	writeJSON(w, http.StatusAccepted, map[string]any{"measuring": q.measuring()})
}

func (s *Server) runRecheck() {
	ctx := s.bg.Context()
	q := &s.recheck
	for {
		q.mu.Lock()
		if len(q.keys) == 0 || ctx.Err() != nil {
			q.keys = nil
			q.running = false
			q.mu.Unlock()
			return
		}
		key := q.keys[0]
		q.mu.Unlock()
		s.recheckOne(ctx, key)
		q.mu.Lock()
		q.keys = slices.DeleteFunc(q.keys, func(k string) bool { return k == key })
		q.mu.Unlock()
	}
}

// recheckOne measures one row and stores the result, a failed read included
// (the user asked); a whole-file read is left to the row's own Re-check.
func (s *Server) recheckOne(ctx context.Context, key string) {
	d, err := s.checks.Detail(ctx, key)
	if err != nil || (d.Type != "movie" && d.Type != "episode") || d.TargetLanguage == "" {
		return
	}
	st, err := s.newStudio(ctx, d)
	if err != nil {
		return
	}
	st.noWholeFile = true
	streams, err := st.streams(ctx)
	if err != nil {
		slog.Warn("re-check: read item", "item", key, "err", err)
		return
	}
	c, apiErr := s.measureSync(ctx, st, streams)
	if apiErr != nil && apiErr.status == http.StatusConflict {
		return
	}
	if err := s.subtitles.SaveSync(ctx, key, &c); err != nil {
		slog.Error("save subtitle sync check", "err", err)
	}
}
