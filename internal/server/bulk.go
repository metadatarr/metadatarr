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
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/auth"
	"github.com/metadatarr/metadatarr/internal/bulk"
	"github.com/metadatarr/metadatarr/internal/checks"
	"github.com/metadatarr/metadatarr/internal/tmdb"
)

// Batch actions from the lists (#59): the user selects rows and an action;
// a background job prepares each change (only reads, except the AI text
// actions, which ask the model) for the review page; on the user's "Apply"
// click it replays, in the background, the item's own write route for each
// checked row (artwork, fields, TMDB link), so every write
// goes through the same validation as a click on the item page.

// Bulk actions.
const (
	bulkMatch      = "match"      // confirm the suggested TMDB match
	bulkLogo       = "logo"       // apply the best logo
	bulkPoster     = "poster"     // apply the best poster
	bulkBackground = "background" // apply the best background
	bulkAIText     = "ai_text"    // an AI draft of a text field (Field)
	// The texts not in the library language, from TMDB or else AI (#285): one
	// row per text. The job's Field lists the sources the user allowed.
	bulkFixTexts = "fix_texts"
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
	bulkKept      = "kept"   // fix_texts: the user keeps the old text

	sourceTMDB = "tmdb"
)

// bulkItem and bulkJob are kept in SQLite (internal/bulk, #233): each row is
// written down as it is prepared and applied, so a restart resumes the job.
type (
	bulkItem = bulk.Item
	bulkJob  = bulk.Job
)

func stamp() string { return time.Now().UTC().Format(time.RFC3339) }

// bulkRunner holds the one bulk job: the copy served, kept in step with the store.
type bulkRunner struct {
	mu     sync.Mutex
	store  *bulk.Store
	job    *bulkJob
	cancel context.CancelFunc
}

// saveBulkLocked writes the job's state and the items at positions; with s.bulk.mu held.
func (s *Server) saveBulkLocked(job *bulkJob, positions ...int) {
	if err := s.bulk.store.Save(context.Background(), job, positions...); err != nil {
		slog.Error("save batch action", "err", err)
	}
}

// resumeBulk loads the stored job at start-up and carries on with it: a
// preparation with the rows not prepared yet, an apply (the user's confirmed
// "Write to Plex") with the checked rows not written yet. A row cut off in
// the middle is done again: its write route sets a value, so replaying it is safe.
func (s *Server) resumeBulk() {
	job, err := s.bulk.store.Load(context.Background())
	if err != nil {
		slog.Error("read batch action", "err", err)
		return
	}
	if job == nil {
		return
	}
	s.bulk.mu.Lock()
	defer s.bulk.mu.Unlock()
	s.bulk.job = job
	switch job.State {
	case bulkPreparing:
		if job.Action == bulkAIText && s.ai == nil {
			for i := range job.Items {
				if job.Items[i].Status == bulkPending {
					bulkSkip(&job.Items[i], "AI assist is not available")
				}
			}
			job.State, job.UpdatedAt = bulkReady, stamp()
			all := make([]int, len(job.Items))
			for i := range all {
				all[i] = i
			}
			s.saveBulkLocked(job, all...)
			return
		}
		ctx, cancel := context.WithCancel(s.bg.Context())
		s.bulk.cancel = cancel
		s.bg.Go(func() { s.prepareBulk(ctx, job) })
	case bulkApplying:
		var todo []int
		for i, it := range job.Items {
			if it.Queued && it.Status == bulkReady {
				todo = append(todo, i)
			}
		}
		slog.Info("resuming batch action", "action", job.Action, "rows", len(todo))
		s.bg.Go(func() { s.applyBulk(s.bg.Context(), job, todo) })
	}
}

func (s *Server) handleGetBulk(w http.ResponseWriter, _ *http.Request) {
	s.bulk.mu.Lock()
	defer s.bulk.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"job": s.bulk.job})
}

// handleStartBulk prepares a job. Body: {"action": "...", "field": "summary", "keys": ["…"]};
// fix_texts also takes {"tmdb": true, "ai": true}, the sources it may use.
// A job being applied can't be replaced; any other is.
func (s *Server) handleStartBulk(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	var body struct {
		Action string   `json:"action"`
		Field  string   `json:"field"`
		Keys   []string `json:"keys"`
		TMDB   bool     `json:"tmdb"`
		AI     bool     `json:"ai"`
	}
	valid := []string{bulkMatch, bulkLogo, bulkPoster, bulkBackground, bulkAIText, bulkFixTexts}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !slices.Contains(valid, body.Action) ||
		len(body.Keys) == 0 || len(body.Keys) > 1000 || (body.Action == bulkAIText) != ai.IsField(body.Field) {
		writeError(w, http.StatusBadRequest, `body must be {"action": "match|logo|poster|background|ai_text|fix_texts", "field": "summary|tagline|title" (ai_text only), "keys": ["…"] (1 to 1000)}`)
		return
	}
	if body.Action == bulkFixTexts && !body.TMDB && !body.AI {
		writeError(w, http.StatusBadRequest, "choose at least one source for the texts")
		return
	}
	if (body.Action == bulkAIText || body.AI && body.Action == bulkFixTexts) && s.ai == nil {
		writeError(w, http.StatusConflict, "AI assist is not available")
		return
	}
	rows := []bulkItem{}
	for _, k := range slices.Compact(body.Keys) {
		if body.Action != bulkFixTexts {
			rows = append(rows, bulkItem{Key: k, Title: k, Status: bulkPending})
			continue
		}
		d, err := s.checks.Detail(r.Context(), k)
		if err != nil {
			continue // gone since the list was read
		}
		for _, field := range checks.FailingTexts(d) {
			rows = append(rows, bulkItem{Key: k, Title: d.Title, Field: field, Status: bulkPending})
		}
	}
	if len(rows) == 0 {
		writeError(w, http.StatusBadRequest, "none of these items has a text to fix")
		return
	}
	if body.Action == bulkFixTexts {
		var sources []string
		if body.TMDB {
			sources = append(sources, sourceTMDB)
		}
		if body.AI {
			sources = append(sources, sourceAI)
		}
		body.Field = strings.Join(sources, ",")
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
	job := &bulkJob{ID: id, Action: body.Action, Field: body.Field, State: bulkPreparing, Items: rows, UpdatedAt: stamp()}
	if err := s.bulk.store.Replace(r.Context(), job); err != nil {
		slog.Error("store batch action", "err", err)
		writeError(w, http.StatusInternalServerError, "could not store the batch action")
		return
	}
	s.bulk.job = job
	ctx, cancel := context.WithCancel(s.bg.Context())
	s.bulk.cancel = cancel
	s.bg.Go(func() { s.prepareBulk(ctx, job) })
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

// handleClearBulk drops the job (and stops its preparation); not while it is applied.
func (s *Server) handleClearBulk(w http.ResponseWriter, r *http.Request) {
	s.bulk.mu.Lock()
	defer s.bulk.mu.Unlock()
	if s.bulk.job != nil && s.bulk.job.State == bulkApplying {
		writeError(w, http.StatusConflict, "a batch action is being applied: wait for it to finish")
		return
	}
	if s.bulk.cancel != nil {
		s.bulk.cancel()
	}
	if err := s.bulk.store.Clear(r.Context()); err != nil {
		slog.Error("clear batch action", "err", err)
		writeError(w, http.StatusInternalServerError, "could not clear the batch action")
		return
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
		if it.Status == bulkReady && slices.Contains(body.Keys, it.ID()) {
			todo = append(todo, i)
		}
	}
	if len(todo) == 0 {
		writeError(w, http.StatusBadRequest, "none of these rows has a change to apply")
		return
	}
	for _, i := range todo {
		job.Items[i].Queued = true
	}
	job.State, job.UpdatedAt = bulkApplying, stamp()
	s.saveBulkLocked(job, todo...)
	s.bg.Go(func() { s.applyBulk(s.bg.Context(), job, todo) })
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

// prepareBulk works out each row's change (one at a time; AI text asks the model).
func (s *Server) prepareBulk(ctx context.Context, job *bulkJob) {
	for i := range job.Items {
		if ctx.Err() != nil {
			return
		}
		s.bulk.mu.Lock()
		it := job.Items[i]
		s.bulk.mu.Unlock()
		if it.Status != bulkPending { // prepared before a restart
			continue
		}
		cost := s.prepareBulkItem(ctx, job, &it)
		s.bulk.mu.Lock()
		if ctx.Err() != nil { // stopped or replaced meanwhile: the row stays pending
			s.bulk.mu.Unlock()
			return
		}
		job.Items[i] = it
		job.Cost += cost
		job.UpdatedAt = stamp()
		s.saveBulkLocked(job, i)
		s.bulk.mu.Unlock()
	}
	s.bulk.mu.Lock()
	if ctx.Err() == nil {
		job.State, job.UpdatedAt = bulkReady, stamp()
		s.saveBulkLocked(job)
	}
	s.bulk.mu.Unlock()
}

func bulkSkip(it *bulkItem, reason string) {
	it.Status, it.Reason = bulkSkipped, reason
}

// prepareBulkItem fills one row's change; it returns what an AI draft cost.
func (s *Server) prepareBulkItem(ctx context.Context, job *bulkJob, it *bulkItem) float64 {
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
		it.Doubt = matchDoubt(d, c)
		it.Status, it.Reason = bulkReady, fmt.Sprintf("%s (%d)", c.Title, c.Year)
		if c.PosterPath != "" {
			it.Image, it.After = true, tmdb.ImageURL(c.PosterPath, "w185")
		}
		if d.HasPoster {
			it.Before = "/api/items/" + it.Key + "/image/poster?w=185"
		}
		setBulkRoute(it, http.MethodPut, "/api/items/"+it.Key+"/tmdb", map[string]any{"tmdb_id": c.ID})
	case bulkLogo, bulkPoster, bulkBackground:
		c := checks.BestArtwork(d, job.Action)
		if c == nil {
			bulkSkip(it, "no "+job.Action+" on TMDB, fanart.tv or Plex")
			return 0
		}
		setBulkImage(it, d, job.Action, c)
		if (job.Action == bulkLogo && d.HasLogo) || (job.Action == bulkPoster && d.HasPoster) || (job.Action == bulkBackground && d.HasBackground) {
			it.Before = "/api/items/" + it.Key + "/image/" + job.Action + "?w=185"
		}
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
		setBulkText(it, job.Field, draft.Text)
		return draft.Cost
	case bulkFixTexts:
		return s.prepareTextFix(ctx, job, it, d)
	}
	return 0
}

// prepareTextFix fills one "Fix texts" row: TMDB's text in the library
// language when allowed and there is one, else an AI draft when allowed.
func (s *Server) prepareTextFix(ctx context.Context, job *bulkJob, it *bulkItem, d checks.ItemDetail) float64 {
	it.Lang = d.TargetLanguage
	if d.Year != 0 && d.Type != "episode" {
		it.Title = fmt.Sprintf("%s (%d)", it.Title, d.Year)
	}
	if !slices.Contains(checks.FailingTexts(d), it.Field) {
		bulkSkip(it, "no longer needs a change")
		return 0
	}
	it.Before = map[string]string{"summary": d.Summary, "title": d.Title}[it.Field]
	sources := strings.Split(job.Field, ",")
	if slices.Contains(sources, sourceTMDB) {
		if text := tmdbText(d, it.Field); text != "" && text != it.Before {
			it.Source = sourceTMDB
			setBulkText(it, it.Field, text)
			return 0
		}
	}
	if !slices.Contains(sources, sourceAI) {
		bulkSkip(it, "TMDB has no "+it.Field+" in this language")
		return 0
	}
	if s.ai == nil {
		bulkSkip(it, "AI assist is not available")
		return 0
	}
	draft, err := s.ai.Draft(ctx, it.Field, draftItem(d, it.Field), ai.Options{})
	switch {
	case err != nil:
		bulkSkip(it, "AI draft failed: "+err.Error())
		return 0
	case draft.NotFound || draft.Text == "" || draft.Text == it.Before:
		bulkSkip(it, "AI found nothing to write")
	default:
		it.Source = sourceAI
		setBulkText(it, it.Field, draft.Text)
	}
	return draft.Cost
}

// tmdbText is TMDB's title or summary in the library language, "" if none.
func tmdbText(d checks.ItemDetail, field string) string {
	if d.TMDB == nil || d.TMDB.Target == nil {
		return ""
	}
	if field == "summary" {
		return strings.TrimSpace(d.TMDB.Target.Overview)
	}
	return strings.TrimSpace(d.TMDB.Target.Title)
}

// handleBulkTexts counts what "Fix N texts" would do with the selection, for
// its dialog. Body: {"keys": ["…"]}; answers {"texts": N, "tmdb": M}: M of the
// N texts are on TMDB in the library language.
func (s *Server) handleBulkTexts(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	var body struct {
		Keys []string `json:"keys"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Keys) == 0 || len(body.Keys) > 1000 {
		writeError(w, http.StatusBadRequest, `body must be {"keys": ["…"]} (1 to 1000)`)
		return
	}
	texts, onTMDB, lang := 0, 0, ""
	for _, k := range slices.Compact(body.Keys) {
		d, err := s.checks.Detail(r.Context(), k)
		if err != nil {
			continue
		}
		for _, field := range checks.FailingTexts(d) {
			texts++
			lang = d.TargetLanguage
			if tmdbText(d, field) != "" {
				onTMDB++
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"texts": texts, "tmdb": onTMDB, "lang": lang})
}

// setBulkImage makes c the row's change, unticked at first when it is in
// another language than the library's or too small.
func setBulkImage(it *bulkItem, d checks.ItemDetail, kind string, c *checks.LogoCandidate) {
	body := map[string]any{"kind": kind, "source": c.Source}
	switch c.Source {
	case checks.SourcePlex:
		body["id"] = c.ID
	case checks.SourceFanart:
		body["url"] = c.URL
	default:
		body["file_path"] = c.FilePath
	}
	it.Status, it.Reason, it.Image, it.After = bulkReady, "", true, c.PreviewURL
	it.Lang = cmp.Or(c.Language, "none")
	if c.LangUnknown {
		it.Lang = ""
	}
	it.Doubt = ""
	switch {
	case it.Lang != "" && it.Lang != "none" && d.TargetLanguage != "" && it.Lang != d.TargetLanguage:
		it.Doubt = "language"
	case checks.TooSmall(d, kind, c.Width, c.Height):
		it.Doubt = "small"
	}
	setBulkRoute(it, http.MethodPut, "/api/items/"+it.Key+"/artwork", body)
}

func setBulkText(it *bulkItem, field, text string) {
	it.Status, it.Reason, it.After = bulkReady, "", text
	setBulkRoute(it, http.MethodPatch, "/api/items/"+it.Key, map[string]any{"fields": map[string]string{field: text}})
}

// matchDoubt says what of a TMDB candidate differs from the item: its title,
// or its year by more than one ("" = nothing).
func matchDoubt(d checks.ItemDetail, c tmdb.Result) string {
	fold := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				return unicode.ToLower(r)
			}
			return -1
		}, s)
	}
	same := slices.ContainsFunc([]string{d.Title, d.OriginalTitle}, func(t string) bool {
		return t != "" && (fold(t) == fold(c.Title) || fold(t) == fold(c.OriginalName))
	})
	switch {
	case !same:
		return "title"
	case d.Year != 0 && c.Year != 0 && max(d.Year-c.Year, c.Year-d.Year) > 1:
		return "year"
	}
	return ""
}

// handleEditBulkItem changes one row of a prepared job: another image of the
// item, the text as the user wants it, or a match just made by hand on the
// item's page. Nothing is written to Plex. Body: {"id": <job id>} with
// {"source", "file_path" | "url" | "id"} in "image", or "text". A fix_texts row
// is named by ?field= too, and takes "keep": keep the old text, or not any more.
func (s *Server) handleEditBulkItem(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var body struct {
		ID    int64 `json:"id"`
		Image *struct {
			Source   string `json:"source"`
			FilePath string `json:"file_path"`
			URL      string `json:"url"`
			ID       string `json:"id"`
		} `json:"image"`
		Text *string `json:"text"`
		Keep *bool   `json:"keep"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, `body must be {"id": <job id>, "image": {...} or "text": "..."}`)
		return
	}
	d, err := s.checks.Detail(r.Context(), r.PathValue("key"))
	if err != nil {
		writeError(w, http.StatusNotFound, "item not found")
		return
	}
	s.bulk.mu.Lock()
	defer s.bulk.mu.Unlock()
	job := s.bulk.job
	if job == nil || job.ID != body.ID || job.State != bulkReady {
		writeError(w, http.StatusConflict, "this batch action can't be changed (any more)")
		return
	}
	field := r.URL.Query().Get("field")
	i := slices.IndexFunc(job.Items, func(it bulkItem) bool { return it.Key == d.RatingKey && it.Field == field })
	if i < 0 {
		writeError(w, http.StatusNotFound, "not a row of this batch action")
		return
	}
	it := job.Items[i]
	switch image := job.Action == bulkLogo || job.Action == bulkPoster || job.Action == bulkBackground; {
	case image && body.Image != nil && body.Image.Source == sourceAI:
		if job.Action != bulkLogo || s.ai == nil {
			writeError(w, http.StatusBadRequest, "not one of this item's AI logos")
			return
		}
		if _, err := s.ai.LogoPNG(r.Context(), d.RatingKey, body.Image.ID); err != nil {
			writeError(w, http.StatusBadRequest, "not one of this item's AI logos")
			return
		}
		it.Status, it.Reason, it.Image, it.Lang = bulkReady, "", true, d.TargetLanguage
		it.After = "/api/items/" + it.Key + "/ai/logos/" + url.PathEscape(body.Image.ID)
		setBulkRoute(&it, http.MethodPut, "/api/items/"+it.Key+"/artwork", map[string]any{"kind": job.Action, "source": sourceAI, "id": body.Image.ID})
	case image && body.Image != nil:
		c := checks.FindArtwork(d, job.Action, cmp.Or(body.Image.Source, checks.SourceTMDB), cmp.Or(body.Image.ID, body.Image.FilePath, body.Image.URL))
		if c == nil {
			writeError(w, http.StatusBadRequest, "not one of this item's images")
			return
		}
		setBulkImage(&it, d, job.Action, c)
	case job.Action == bulkAIText && body.Text != nil && strings.TrimSpace(*body.Text) != "":
		setBulkText(&it, job.Field, strings.TrimSpace(*body.Text))
	case job.Action == bulkFixTexts && it.Status == bulkReady && body.Text != nil && strings.TrimSpace(*body.Text) != "":
		setBulkText(&it, it.Field, strings.TrimSpace(*body.Text))
	case job.Action == bulkFixTexts && it.Status == bulkReady && body.Keep != nil && *body.Keep:
		if err := s.checks.Keep(r.Context(), it.Key, it.Field); err != nil {
			writeKeepError(w, err)
			return
		}
		it.Status = bulkKept
	case job.Action == bulkFixTexts && it.Status == bulkKept && body.Keep != nil && !*body.Keep:
		if err := s.checks.Unkeep(r.Context(), it.Key, it.Field); err != nil {
			writeKeepError(w, err)
			return
		}
		it.Status = bulkReady
	case job.Action == bulkMatch && d.Link.Status == "linked":
		it.Status, it.Reason = bulkApplied, "you chose its match"
	default:
		writeError(w, http.StatusBadRequest, "nothing to change on this row")
		return
	}
	it.Doubt = "" // the user's own choice
	job.Items[i], job.UpdatedAt = it, stamp()
	s.saveBulkLocked(job, i)
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

// setBulkRoute sets the write route a row replays on Apply.
func setBulkRoute(it *bulkItem, method, path string, body any) {
	b, _ := json.Marshal(body)
	it.Method, it.Path, it.Body = method, path, b
}

// bulkSession is the session the replayed write routes run under: the user's
// "Write to Plex" click (or, after a restart, the click it resumes) is the
// authorization. Only a request built in-process carries it in its context.
var bulkSession = &auth.Session{Username: "batch action"}

// applyBulk replays each row's write route through the server's own routes,
// one at a time. Stopped by a shutdown, it leaves the rows left queued: the
// next start carries on with them.
func (s *Server) applyBulk(ctx context.Context, job *bulkJob, todo []int) {
	for _, i := range todo {
		if ctx.Err() != nil {
			return // shutting down: the rows left stay unwritten
		}
		s.bulk.mu.Lock()
		it := job.Items[i]
		s.bulk.mu.Unlock()
		req := httptest.NewRequest(it.Method, it.Path, bytes.NewReader(it.Body))
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(context.WithValue(req.Context(), sessionKey, bulkSession))
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		s.bulk.mu.Lock()
		job.Items[i].Queued = false
		if rec.Code >= 200 && rec.Code < 300 {
			job.Items[i].Status = bulkApplied
		} else {
			var e struct {
				Error string `json:"error"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &e)
			job.Items[i].Status, job.Items[i].Reason = bulkFailed, cmp.Or(e.Error, http.StatusText(rec.Code))
		}
		job.UpdatedAt = stamp()
		s.saveBulkLocked(job, i)
		s.bulk.mu.Unlock()
	}
	s.bulk.mu.Lock()
	job.State, job.UpdatedAt = bulkDone, stamp()
	s.saveBulkLocked(job)
	s.bulk.mu.Unlock()
}
