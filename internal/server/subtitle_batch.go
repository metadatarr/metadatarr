package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/metadatarr/metadatarr/internal/checks"
	"github.com/metadatarr/metadatarr/internal/opensubtitles"
	"github.com/metadatarr/metadatarr/internal/settings"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// Batch fix of missing subtitles (#38). The prepare phase runs in the
// background, one item at a time, and only reads from Plex: OpenSubtitles.com
// candidates are downloaded, aligned against the reference track and kept as
// studio drafts. Plex's own search is not used here: Plex only hands over a
// result's file by attaching it to the item (a write). Drafts reach Plex only
// through the studio's save route, on the user's click in the review list.

// batchTries is how many candidates an item downloads at most.
const batchTries = 3

// batchRunner is the background worker (one at a time).
type batchRunner struct {
	mu     sync.Mutex
	cancel context.CancelFunc // nil: no worker
	wake   chan struct{}      // ends a pause early (resume click)
	// refWait is how long to wait for a whole-file read of an embedded reference.
	refWait time.Duration
}

// startBatchWorker replaces the worker; the caller holds s.batch.mu.
func (s *Server) startBatchWorkerLocked() {
	if s.batch.cancel != nil {
		s.batch.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.batch.cancel = cancel
	go s.runBatch(ctx)
}

// resumeBatch restarts the worker of a job left running or paused (after a restart).
func (s *Server) resumeBatch() {
	b, err := s.subtitles.GetBatch(context.Background())
	if err != nil {
		slog.Error("read subtitle batch", "err", err)
		return
	}
	if b.State == subtitles.BatchRunning || b.State == subtitles.BatchPaused {
		s.batch.mu.Lock()
		s.startBatchWorkerLocked()
		s.batch.mu.Unlock()
	}
}

func (s *Server) runBatch(ctx context.Context) {
	for ctx.Err() == nil {
		b, err := s.subtitles.GetBatch(ctx)
		if err != nil {
			slog.Error("read subtitle batch", "err", err)
			return
		}
		if b.State == subtitles.BatchPaused {
			until, _ := time.Parse(time.RFC3339, b.PausedUntil)
			t := time.NewTimer(time.Until(until))
			select {
			case <-ctx.Done():
			case <-s.batch.wake:
			case <-t.C:
				if err := s.subtitles.SetBatchState(ctx, subtitles.BatchRunning, ""); err != nil {
					slog.Error("resume subtitle batch", "err", err)
				}
			}
			t.Stop()
			continue
		}
		it, ok, err := s.subtitles.NextBatchItem(ctx)
		if err != nil {
			slog.Error("next subtitle batch item", "err", err)
			return
		}
		if !ok {
			s.batch.mu.Lock()
			if ctx.Err() == nil { // not replaced by a new job meanwhile
				if err := s.subtitles.SetBatchState(ctx, subtitles.BatchDone, ""); err != nil {
					slog.Error("finish subtitle batch", "err", err)
				}
				s.batch.cancel = nil
			}
			s.batch.mu.Unlock()
			return
		}
		pause := s.prepareBatchItem(ctx, &it)
		if ctx.Err() != nil {
			return
		}
		if err := s.subtitles.UpdateBatchItem(ctx, it); err != nil {
			slog.Error("update subtitle batch item", "err", err)
			return
		}
		if !pause.IsZero() {
			if err := s.subtitles.SetBatchState(ctx, subtitles.BatchPaused, pause.UTC().Format(time.RFC3339)); err != nil {
				slog.Error("pause subtitle batch", "err", err)
				return
			}
		}
	}
}

func skip(it *subtitles.BatchItem, reason string) time.Time {
	it.Status, it.Reason = subtitles.BatchSkipped, reason
	return time.Time{}
}

// prepareBatchItem finds, downloads and aligns up to batchTries candidates
// for one item and keeps the best as a draft. It returns when the
// OpenSubtitles.com quota resets if it ran out (the item stays pending).
func (s *Server) prepareBatchItem(ctx context.Context, it *subtitles.BatchItem) time.Time {
	d, err := s.checks.Detail(ctx, it.RatingKey)
	if errors.Is(err, checks.ErrItemNotFound) {
		return skip(it, "no longer in the library")
	} else if err != nil {
		slog.Error("item detail", "item", it.RatingKey, "err", err)
		return skip(it, "could not read the item")
	}
	st, err := s.newStudio(ctx, d)
	if err != nil {
		return skip(it, "no Plex server selected")
	}
	m, err := st.pms.Item(ctx, it.RatingKey)
	if err != nil {
		slog.Warn("subtitle batch: read item", "item", it.RatingKey, "err", err)
		return skip(it, "could not read the item from Plex")
	}
	// An external subtitle in the language may be replaced (out of sync); an embedded one is in sync by design.
	for _, x := range subtitleStreams(m) {
		if x.Language == it.Lang && x.Kind != "external" && !x.Forced {
			return skip(it, "already has an embedded subtitle in this language")
		}
	}
	ref, refID, apiErr := st.readReference(ctx, 0, it.Lang)
	for wait := time.Duration(0); apiErr != nil && apiErr.status == http.StatusConflict && apiErr != errNoReference; {
		// A whole-file read of an embedded reference is running: wait for it.
		if wait >= s.batch.refWait || sleepCtx(ctx, 5*time.Second) != nil {
			break
		}
		wait += 5 * time.Second
		ref, refID, apiErr = st.readReference(ctx, 0, it.Lang)
	}
	if apiErr == errNoReference {
		return skip(it, "no readable reference subtitle: can't verify the sync")
	} else if apiErr != nil {
		return skip(it, "reference: "+apiErr.msg)
	}
	c, err := s.opensubs.Client(ctx)
	if err != nil {
		return skip(it, "OpenSubtitles.com is not configured")
	}
	file := fileOf(m)
	cands, err := s.searchOpenSubtitles(ctx, st, c, m, file, it.Lang)
	if err != nil {
		slog.Warn("subtitle batch: opensubtitles search", "item", it.RatingKey, "err", err)
		return skip(it, openSubtitlesError(err))
	}
	subtitles.Rank(cands, file.release, file.fps)
	if len(cands) == 0 {
		return skip(it, "no candidate on OpenSubtitles.com")
	}
	for i := it.Tried; i < min(batchTries, len(cands)) && it.Score < st.threshold; i++ {
		fileID, _ := strconv.ParseInt(cands[i].ID, 10, 64)
		data, name, _, err := c.Download(ctx, fileID)
		if errors.Is(err, opensubtitles.ErrQuota) {
			return quotaReset(ctx, c)
		}
		it.Tried++
		if err != nil {
			slog.Warn("subtitle batch: opensubtitles download", "file", fileID, "err", err)
			continue
		}
		raw, err := subtitles.Parse(data)
		if err != nil {
			continue
		}
		cues, fit := subtitles.Align(ref, raw)
		score := subtitles.Analyze(ref, cues).Score
		if it.DraftID != "" && score <= it.Score {
			continue
		}
		draft := subtitles.Draft{RatingKey: it.RatingKey, Lang: it.Lang, Source: "OpenSubtitles: " + name, ReferenceID: refID,
			Reference: ref, Raw: raw, Cues: cues, Fit: fit}
		if err := s.subtitles.Create(ctx, &draft); err != nil {
			slog.Error("create subtitle draft", "err", err)
			return skip(it, "could not store the draft")
		}
		if it.DraftID != "" {
			_ = s.subtitles.Delete(ctx, it.RatingKey, it.DraftID) // the worse one
		}
		it.DraftID, it.Score, it.Release = draft.ID, score, cands[i].Release
		if err := s.subtitles.UpdateBatchItem(ctx, *it); err != nil { // kept across a pause or a restart
			slog.Error("update subtitle batch item", "err", err)
		}
	}
	switch {
	case it.DraftID == "":
		return skip(it, "no candidate could be downloaded and read")
	case it.Score >= st.threshold:
		it.Status, it.Reason = subtitles.BatchReady, ""
	default:
		it.Status = subtitles.BatchPoor
		it.Reason = "best of " + strconv.Itoa(it.Tried) + " candidates scores " + strconv.Itoa(it.Score) + " %, below " + strconv.Itoa(st.threshold) + " %"
	}
	return time.Time{}
}

// quotaReset is when the download quota comes back: the account's reset
// time, else the next midnight UTC.
func quotaReset(ctx context.Context, c *opensubtitles.Client) time.Time {
	now := time.Now()
	if q, err := c.Quota(ctx); err == nil && q != nil {
		if t, err := time.Parse(time.RFC3339, q.ResetTime); err == nil && t.After(now) {
			return t
		}
	}
	return now.UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (s *Server) syncThreshold(ctx context.Context) int {
	if v, err := s.settings.Get(ctx, settings.KeySubtitleSyncThreshold); err == nil {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return 80
}

// handleSubtitleBatch returns the batch job and its items, with the threshold.
func (s *Server) handleSubtitleBatch(w http.ResponseWriter, r *http.Request) {
	b, err := s.subtitles.GetBatch(r.Context())
	if err != nil {
		slog.Error("read subtitle batch", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the batch")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"batch": b, "threshold": s.syncThreshold(r.Context())})
}

// handleStartSubtitleBatch starts the prepare phase for the given items
// (body {"keys": [...]}, those still without a subtitle in their library's
// language), replacing a finished batch. Nothing is written to Plex.
func (s *Server) handleStartSubtitleBatch(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var body struct {
		Keys []string `json:"keys"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Keys) == 0 {
		writeError(w, http.StatusBadRequest, `body must be {"keys": ["<rating key>", ...]}`)
		return
	}
	ctx := r.Context()
	if s.opensubs == nil {
		writeError(w, http.StatusConflict, "OpenSubtitles.com is not configured: add its API key in the settings")
		return
	}
	if _, err := s.opensubs.Client(ctx); errors.Is(err, opensubtitles.ErrNoKey) {
		writeError(w, http.StatusConflict, "OpenSubtitles.com is not configured: add its API key in the settings")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the OpenSubtitles.com settings")
		return
	}
	// Checked first: the rows of a running batch show as in progress, not as missing.
	s.batch.mu.Lock()
	defer s.batch.mu.Unlock()
	if b, err := s.subtitles.GetBatch(ctx); err != nil {
		slog.Error("read subtitle batch", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the batch")
		return
	} else if b.State == subtitles.BatchRunning || b.State == subtitles.BatchPaused {
		writeError(w, http.StatusConflict, "a batch is already running")
		return
	}
	rows, _, err := s.subtitleOverview(ctx)
	if err != nil {
		slog.Error("subtitle overview", "err", err)
		writeError(w, http.StatusInternalServerError, "could not list the items")
		return
	}
	// Rows without a subtitle, or whose subtitle is out of sync or couldn't be measured (#59).
	missing := map[string]string{}
	for _, x := range rows {
		if slices.Contains([]string{subtitles.StateMissing, subtitles.StateMissingAudio, subtitles.StateDesync, subtitles.StateError}, x.State) {
			missing[x.RatingKey] = x.Lang
		}
	}
	var items []subtitles.BatchItem
	for _, k := range body.Keys {
		if lang, ok := missing[k]; ok {
			items = append(items, subtitles.BatchItem{RatingKey: k, Lang: lang})
			delete(missing, k) // once each
		}
	}
	if len(items) == 0 {
		writeError(w, http.StatusBadRequest, "none of these items lacks a subtitle or has one out of sync")
		return
	}
	if err := s.subtitles.StartBatch(ctx, items); err != nil {
		slog.Error("start subtitle batch", "err", err)
		writeError(w, http.StatusInternalServerError, "could not start the batch")
		return
	}
	s.startBatchWorkerLocked()
	s.handleSubtitleBatch(w, r)
}

// handleRetrySubtitleBatch searches again for the skipped items among keys
// (all skipped ones when keys is empty), in the background. Body: {"keys": [...]}.
func (s *Server) handleRetrySubtitleBatch(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var body struct {
		Keys []string `json:"keys"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, `body must be {"keys": ["<rating key>", ...]}`)
		return
	}
	ctx := r.Context()
	s.batch.mu.Lock()
	defer s.batch.mu.Unlock()
	b, err := s.subtitles.GetBatch(ctx)
	if err != nil {
		slog.Error("read subtitle batch", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the batch")
		return
	}
	if b.State != subtitles.BatchDone {
		writeError(w, http.StatusConflict, "the batch is still running: retry when it is done")
		return
	}
	if len(body.Keys) == 0 {
		for _, it := range b.Items {
			body.Keys = append(body.Keys, it.RatingKey)
		}
	}
	n, err := s.subtitles.RetryBatchItems(ctx, body.Keys)
	if err == nil && n > 0 {
		err = s.subtitles.SetBatchState(ctx, subtitles.BatchRunning, "")
	}
	if err != nil {
		slog.Error("retry subtitle batch", "err", err)
		writeError(w, http.StatusInternalServerError, "could not retry")
		return
	}
	if n == 0 {
		writeError(w, http.StatusBadRequest, "none of these items was skipped")
		return
	}
	s.startBatchWorkerLocked()
	s.handleSubtitleBatch(w, r)
}

// handleResumeSubtitleBatch ends a quota pause now (a click: the quota may
// have been raised, or reset early).
func (s *Server) handleResumeSubtitleBatch(w http.ResponseWriter, r *http.Request) {
	s.batch.mu.Lock()
	defer s.batch.mu.Unlock()
	if b, err := s.subtitles.GetBatch(r.Context()); err != nil || b.State != subtitles.BatchPaused {
		writeError(w, http.StatusConflict, "the batch is not paused")
		return
	}
	if err := s.subtitles.SetBatchState(r.Context(), subtitles.BatchRunning, ""); err != nil {
		slog.Error("resume subtitle batch", "err", err)
		writeError(w, http.StatusInternalServerError, "could not resume the batch")
		return
	}
	select {
	case s.batch.wake <- struct{}{}:
	default:
	}
	if s.batch.cancel == nil {
		s.startBatchWorkerLocked()
	}
	s.handleSubtitleBatch(w, r)
}

// handleClearSubtitleBatch stops the job and drops its list; drafts stay in the studio.
func (s *Server) handleClearSubtitleBatch(w http.ResponseWriter, r *http.Request) {
	s.batch.mu.Lock()
	defer s.batch.mu.Unlock()
	if s.batch.cancel != nil {
		s.batch.cancel()
		s.batch.cancel = nil
	}
	if err := s.subtitles.ClearBatch(r.Context()); err != nil {
		slog.Error("clear subtitle batch", "err", err)
		writeError(w, http.StatusInternalServerError, "could not clear the batch")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
