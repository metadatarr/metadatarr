package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"time"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/checks"
	"github.com/metadatarr/metadatarr/internal/subtitles"
	"github.com/metadatarr/metadatarr/internal/tmdb"
)

// Batch actions from the lists (#59): the user selects rows and an action;
// a background job prepares each change (only reads, except the AI text
// actions, which ask the model) for the review page; on the user's "Apply"
// click it replays, in the background, the item's own write route for each
// checked row (artwork, fields, TMDB link, subtitle save), so every write
// goes through the same validation as a click on the item page.

// Bulk actions.
const (
	bulkMatch      = "match"      // confirm the suggested TMDB match
	bulkLogo       = "logo"       // apply the best logo
	bulkPoster     = "poster"     // apply the best poster
	bulkBackground = "background" // apply the best background
	bulkAIText     = "ai_text"    // an AI draft of a text field (Field)
	bulkSubtitles  = "subtitles"  // apply the subtitle drafts ready to apply
)

// Bulk job and item states.
const (
	bulkPreparing = "preparing"
	bulkReady     = "ready" // job: prepared, waiting for Apply; item: has a change to apply
	bulkApplying  = "applying"
	bulkDone      = "done"
	bulkPending   = "pending"
	bulkSkipped   = "skipped" // nothing to apply (Reason)
	bulkApplied   = "applied"
	bulkFailed    = "failed" // Reason
)

// bulkItem is one row of a bulk job: the change and how it is applied.
type bulkItem struct {
	Key    string `json:"rating_key"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
	// Before and After describe the change: text, or image URLs (Image).
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
	Image  bool   `json:"image,omitempty"`
	// Doubtful rows start unchecked in the review (a subtitle below the sync threshold, or unscored).
	Doubtful bool `json:"doubtful,omitempty"`
	// The write route replayed on Apply.
	method, path string
	body         any
}

type bulkJob struct {
	ID     int64      `json:"id"`
	Action string     `json:"action"`
	Field  string     `json:"field,omitempty"`
	State  string     `json:"state"`
	Cost   float64    `json:"cost"` // AI text: what the drafts cost
	Items  []bulkItem `json:"items"`
	// UpdatedAt is when it last moved (RFC 3339): the Jobs page lists it.
	UpdatedAt string `json:"updated_at"`
}

func stamp() string { return time.Now().UTC().Format(time.RFC3339) }

// bulkRunner holds the one bulk job (in memory: a restart drops it).
type bulkRunner struct {
	mu     sync.Mutex
	job    *bulkJob
	cancel context.CancelFunc
}

func (s *Server) handleGetBulk(w http.ResponseWriter, _ *http.Request) {
	s.bulk.mu.Lock()
	defer s.bulk.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"job": s.bulk.job})
}

// handleStartBulk prepares a job. Body: {"action": "...", "field": "summary", "keys": ["…"]}.
// A job being applied can't be replaced; any other is.
func (s *Server) handleStartBulk(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	var body struct {
		Action string   `json:"action"`
		Field  string   `json:"field"`
		Keys   []string `json:"keys"`
	}
	valid := []string{bulkMatch, bulkLogo, bulkPoster, bulkBackground, bulkAIText, bulkSubtitles}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !slices.Contains(valid, body.Action) ||
		len(body.Keys) == 0 || len(body.Keys) > 1000 || (body.Action == bulkAIText) != ai.IsField(body.Field) {
		writeError(w, http.StatusBadRequest, `body must be {"action": "match|logo|poster|background|ai_text|subtitles", "field": "summary|tagline|title" (ai_text only), "keys": ["…"] (1 to 1000)}`)
		return
	}
	if body.Action == bulkAIText && s.ai == nil {
		writeError(w, http.StatusConflict, "AI assist is not available")
		return
	}
	s.bulk.mu.Lock()
	defer s.bulk.mu.Unlock()
	if s.bulk.job != nil && s.bulk.job.State == bulkApplying {
		writeError(w, http.StatusConflict, "a batch action is being applied: wait for it to finish")
		return
	}
	if s.bulk.cancel != nil {
		s.bulk.cancel()
	}
	var id int64 = 1
	if s.bulk.job != nil {
		id = s.bulk.job.ID + 1
	}
	job := &bulkJob{ID: id, Action: body.Action, Field: body.Field, State: bulkPreparing, Items: []bulkItem{}, UpdatedAt: stamp()}
	for _, k := range slices.Compact(body.Keys) {
		job.Items = append(job.Items, bulkItem{Key: k, Title: k, Status: bulkPending})
	}
	s.bulk.job = job
	ctx, cancel := context.WithCancel(context.Background())
	s.bulk.cancel = cancel
	go s.prepareBulk(ctx, job)
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

// handleClearBulk drops the job (and stops its preparation); not while it is applied.
func (s *Server) handleClearBulk(w http.ResponseWriter, _ *http.Request) {
	s.bulk.mu.Lock()
	defer s.bulk.mu.Unlock()
	if s.bulk.job != nil && s.bulk.job.State == bulkApplying {
		writeError(w, http.StatusConflict, "a batch action is being applied: wait for it to finish")
		return
	}
	if s.bulk.cancel != nil {
		s.bulk.cancel()
	}
	s.bulk.job, s.bulk.cancel = nil, nil
	w.WriteHeader(http.StatusNoContent)
}

// handleApplyBulk applies the prepared changes of the given rows, in the
// background. Body: {"id": <job id>, "keys": ["…"]}. This is the user's
// explicit click: the only bulk step that writes to Plex.
func (s *Server) handleApplyBulk(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	var body struct {
		ID   int64    `json:"id"`
		Keys []string `json:"keys"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Keys) == 0 {
		writeError(w, http.StatusBadRequest, `body must be {"id": <job id>, "keys": ["…"]}`)
		return
	}
	s.bulk.mu.Lock()
	defer s.bulk.mu.Unlock()
	job := s.bulk.job
	if job == nil || job.ID != body.ID || job.State != bulkReady {
		writeError(w, http.StatusConflict, "this batch action is not ready to apply (any more)")
		return
	}
	var todo []int
	for i, it := range job.Items {
		if it.Status == bulkReady && slices.Contains(body.Keys, it.Key) {
			todo = append(todo, i)
		}
	}
	if len(todo) == 0 {
		writeError(w, http.StatusBadRequest, "none of these rows has a change to apply")
		return
	}
	job.State, job.UpdatedAt = bulkApplying, stamp()
	// The replayed requests carry the session of the user who clicked Apply.
	cookies := r.Cookies()
	go s.applyBulk(job, todo, cookies)
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

// prepareBulk works out each row's change (one at a time; AI text asks the model).
func (s *Server) prepareBulk(ctx context.Context, job *bulkJob) {
	var work map[string]subtitles.OverviewRow
	threshold := 0
	if job.Action == bulkSubtitles {
		var rows []subtitles.OverviewRow
		var err error
		rows, threshold, err = s.subtitleOverview(ctx)
		if err != nil {
			slog.Error("bulk: subtitle overview", "err", err)
		}
		work = map[string]subtitles.OverviewRow{}
		for _, r := range rows {
			work[r.RatingKey] = r
		}
	}
	for i := range job.Items {
		if ctx.Err() != nil {
			return
		}
		s.bulk.mu.Lock()
		it := job.Items[i]
		s.bulk.mu.Unlock()
		cost := s.prepareBulkItem(ctx, job, &it, work, threshold)
		s.bulk.mu.Lock()
		job.Items[i] = it
		job.Cost += cost
		job.UpdatedAt = stamp()
		s.bulk.mu.Unlock()
	}
	s.bulk.mu.Lock()
	if ctx.Err() == nil {
		job.State, job.UpdatedAt = bulkReady, stamp()
	}
	s.bulk.mu.Unlock()
}

func bulkSkip(it *bulkItem, reason string) {
	it.Status, it.Reason = bulkSkipped, reason
}

// prepareBulkItem fills one row's change; it returns what an AI draft cost.
func (s *Server) prepareBulkItem(ctx context.Context, job *bulkJob, it *bulkItem, work map[string]subtitles.OverviewRow, threshold int) float64 {
	if job.Action == bulkSubtitles {
		r, ok := work[it.Key]
		if !ok {
			bulkSkip(it, "not in the subtitle studio")
			return 0
		}
		it.Title = r.Title
		if r.ShowTitle != "" {
			it.Title = fmt.Sprintf("%s S%02dE%02d · %s", r.ShowTitle, r.SeasonIndex, r.EpisodeIndex, r.Title)
		}
		if r.Work == nil || r.Work.State != subtitles.WorkReady || r.Work.DraftID == "" {
			bulkSkip(it, "no draft ready to apply")
			return 0
		}
		it.Status, it.After = bulkReady, map[string]string{subtitles.WorkAI: "AI translation", subtitles.WorkBatch: "OpenSubtitles.com (batch fix)"}[r.Work.Kind]
		if r.Work.Score >= 0 {
			it.After += fmt.Sprintf(", %d %% in sync", r.Work.Score)
		}
		it.Doubtful = r.Work.Score < threshold
		if r.HasLang {
			it.After += ", replaces the subtitle Plex plays"
		}
		it.method, it.path, it.body = http.MethodPost, "/api/items/"+it.Key+"/subtitles/drafts/"+r.Work.DraftID+"/save",
			// The review shows the score: Apply confirms a draft below the threshold. A draft
			// replacing an out-of-sync subtitle becomes the one Plex plays.
			map[string]any{"override": true, "select": r.HasLang}
		return 0
	}
	d, err := s.checks.Detail(ctx, it.Key)
	if err != nil {
		bulkSkip(it, "not found (removed from Plex since the last scan?)")
		return 0
	}
	it.Title = d.Title
	if d.Parent != nil {
		it.Title = d.Parent.Title + " · " + d.Title
	}
	switch job.Action {
	case bulkMatch:
		if d.Link.Status != "suggested" || len(d.Link.Candidates) == 0 {
			bulkSkip(it, "no TMDB match to confirm")
			return 0
		}
		// The search's best result, shown with its poster next to Plex's.
		c := d.Link.Candidates[0]
		it.Status, it.Reason = bulkReady, fmt.Sprintf("%s (%d), TMDB #%d", c.Title, c.Year, c.ID)
		if c.PosterPath != "" {
			it.Image, it.After = true, tmdb.ImageURL(c.PosterPath, "w185")
		}
		if d.HasPoster {
			it.Before = "/api/items/" + it.Key + "/image/poster?w=185"
		}
		it.method, it.path, it.body = http.MethodPut, "/api/items/"+it.Key+"/tmdb", map[string]any{"tmdb_id": c.ID}
	case bulkLogo, bulkPoster, bulkBackground:
		c := checks.BestArtwork(d, job.Action)
		if c == nil {
			bulkSkip(it, "no "+job.Action+" on TMDB, fanart.tv or Plex")
			return 0
		}
		body := map[string]any{"kind": job.Action, "source": c.Source}
		switch c.Source {
		case checks.SourcePlex:
			body["id"] = c.ID
		case checks.SourceFanart:
			body["url"] = c.URL
		default:
			body["file_path"] = c.FilePath
		}
		it.Status, it.Image, it.After = bulkReady, true, c.PreviewURL
		if (job.Action == bulkLogo && d.HasLogo) || (job.Action == bulkPoster && d.HasPoster) || (job.Action == bulkBackground && d.HasBackground) {
			it.Before = "/api/items/" + it.Key + "/image/" + job.Action + "?w=185"
		}
		it.method, it.path, it.body = http.MethodPut, "/api/items/"+it.Key+"/artwork", body
	case bulkAIText:
		draft, err := s.ai.Draft(ctx, job.Field, draftItem(d, job.Field), ai.Options{})
		if err != nil {
			bulkSkip(it, "AI draft failed: "+err.Error())
			return 0
		}
		if draft.NotFound || draft.Text == "" {
			bulkSkip(it, "the model found nothing to write")
			return draft.Cost
		}
		it.Before = map[string]string{"summary": d.Summary, "tagline": d.Tagline, "title": d.Title}[job.Field]
		if draft.Text == it.Before {
			bulkSkip(it, "already says that")
			return draft.Cost
		}
		it.Status, it.After = bulkReady, draft.Text
		it.method, it.path, it.body = http.MethodPatch, "/api/items/"+it.Key, map[string]any{"fields": map[string]string{job.Field: draft.Text}}
		return draft.Cost
	}
	return 0
}

// applyBulk replays each row's write route through the server's own routes,
// one at a time, with the clicking user's session.
func (s *Server) applyBulk(job *bulkJob, todo []int, cookies []*http.Cookie) {
	for _, i := range todo {
		s.bulk.mu.Lock()
		it := job.Items[i]
		s.bulk.mu.Unlock()
		b, _ := json.Marshal(it.body)
		req := httptest.NewRequest(it.method, it.path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		s.bulk.mu.Lock()
		if rec.Code >= 200 && rec.Code < 300 {
			job.Items[i].Status = bulkApplied
			job.UpdatedAt = stamp()
		} else {
			var e struct {
				Error string `json:"error"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &e)
			job.Items[i].Status, job.Items[i].Reason = bulkFailed, cmp.Or(e.Error, http.StatusText(rec.Code))
		}
		s.bulk.mu.Unlock()
	}
	s.bulk.mu.Lock()
	job.State, job.UpdatedAt = bulkDone, stamp()
	s.bulk.mu.Unlock()
}
