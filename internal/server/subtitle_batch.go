package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/checks"
	"github.com/metadatarr/metadatarr/internal/opensubtitles"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/settings"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// Batch fix of missing subtitles (#38). The prepare phase runs in the
// background, one item at a time: candidates are downloaded, aligned against
// the reference track and kept as studio drafts. Drafts reach Plex only
// through the studio's save route, on the user's click in the review list.
// From OpenSubtitles.com it only reads from Plex. From Plex's own search
// (#65, its own start click, confirmed) it writes: Plex only hands over a
// result's file by attaching it to the item, so a file in sync as it is stays
// there (kept), any other is deleted again and only its aligned draft is kept.

// batchTries is how many candidates an item downloads at most.
const batchTries = 3

// batchRunner is the background worker (one at a time).
type batchRunner struct {
	mu     sync.Mutex
	cancel context.CancelFunc // nil: no worker
	wake   chan struct{}      // ends a pause early (resume click)
	// refWait is how long to wait for a whole-file read of an embedded reference.
	refWait time.Duration
	// settle is how long Plex gets before the item is re-read after a delete.
	settle time.Duration
}

// startBatchWorker replaces the worker; the caller holds s.batch.mu.
func (s *Server) startBatchWorkerLocked() {
	if s.batch.cancel != nil {
		s.batch.cancel()
	}
	ctx, cancel := context.WithCancel(s.bg.Context())
	s.batch.cancel = cancel
	s.bg.Go(func() { s.runBatch(ctx) })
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
		pause := s.prepareBatchItem(ctx, &it, b.Source, b.Mode, b.AIFix)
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
func (s *Server) prepareBatchItem(ctx context.Context, it *subtitles.BatchItem, source, mode string, aiFix bool) time.Time {
	step := func(what string) { // shown on the job page while it runs (#174)
		it.Step = what
		if err := s.subtitles.SetBatchStep(ctx, it.RatingKey, what); err != nil {
			slog.Warn("subtitle batch: step", "item", it.RatingKey, "err", err)
		}
	}
	defer func() { it.Step = "" }()
	step("Reading the reference subtitle")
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
	file := fileOf(m)
	var cands []subtitles.Candidate
	plexFailed := "" // why Plex's search was given up for OpenSubtitles.com
	var fetch func(subtitles.Candidate) ([]byte, string, int, time.Time, error)
	if source == subtitles.BatchFromPlex {
		var err error
		step("Searching Plex")
		if cands, err = s.searchPlexSubtitles(ctx, st, it.Lang); err != nil {
			slog.Warn("subtitle batch: plex search", "item", it.RatingKey, "err", err)
			if !s.openSubtitlesConfigured(ctx) {
				return skip(it, plexSearchError(err))
			}
			// Go on with OpenSubtitles.com (#88): Plex's search fails or hangs once its quota is used up.
			source, plexFailed = subtitles.BatchFromOpenSubtitles, plexSearchError(err)
		} else if len(cands) == 0 && s.openSubtitlesConfigured(ctx) {
			// Auto download (#115): Plex first, OpenSubtitles.com when Plex has nothing.
			source, plexFailed = subtitles.BatchFromOpenSubtitles, "no result in Plex's subtitle search"
		}
	}
	var c *opensubtitles.Client
	useOpenSubtitles := func() bool { // false: the item is skipped
		var err error
		step("Searching OpenSubtitles.com")
		if c, err = s.opensubs.Client(ctx); err != nil {
			skip(it, "OpenSubtitles.com is not configured")
			return false
		}
		if cands, err = s.searchOpenSubtitles(ctx, st, c, m, file, it.Lang); err != nil {
			slog.Warn("subtitle batch: opensubtitles search", "item", it.RatingKey, "err", err)
			skip(it, withPlexFailure(plexFailed, openSubtitlesError(err)))
			return false
		}
		return true
	}
	if source != subtitles.BatchFromPlex {
		if !useOpenSubtitles() {
			return time.Time{}
		}
	}
	// A result whose name says another episode, show or film is not downloaded (#88, #172),
	// unless it matches the file's hash.
	work := s.releaseWork(ctx, st, m)
	var found int
	var others []string
	before := it.Results // outcomes kept across a pause (quota)
	it.Results, it.Searched = nil, ""
	keepSame := func() {
		subtitles.CheckReleaseNames(cands, work)
		subtitles.Rank(cands, file.release, file.fps)
		found = len(cands)
		it.Searched = joinNonEmpty(" · ", it.Searched, searchedOn(source, cands))
		for _, c := range cands {
			r := subtitles.BatchResult{Source: c.Source, ID: c.ID, Release: cmp.Or(c.Release, c.FileName), Outcome: subtitles.ResultNotTried}
			if c.NameCheck == subtitles.NameOther && !c.HashMatch {
				r.Why = nameSaysWhy(c.NameSays)
			}
			if i := slices.IndexFunc(before, func(b subtitles.BatchResult) bool { return b.Source == r.Source && b.ID == r.ID }); i >= 0 &&
				before[i].Outcome != subtitles.ResultNotTried {
				r = before[i]
			}
			it.Results = append(it.Results, r)
		}
		cands = slices.DeleteFunc(cands, func(c subtitles.Candidate) bool {
			if c.NameCheck == subtitles.NameOther && !c.HashMatch {
				if !slices.Contains(others, c.NameSays) {
					others = append(others, c.NameSays)
				}
				return true
			}
			return false
		})
	}
	keepSame()
	if source == subtitles.BatchFromPlex && found > 0 && len(cands) == 0 && s.openSubtitlesConfigured(ctx) {
		// Every Plex result names something else (#172): go on with OpenSubtitles.com, as when Plex finds nothing.
		source, plexFailed = subtitles.BatchFromOpenSubtitles, "every Plex result names another episode, show or film"
		if !useOpenSubtitles() {
			return time.Time{}
		}
		others = nil
		keepSame()
	}
	if source == subtitles.BatchFromPlex {
		fetch = func(cand subtitles.Candidate) ([]byte, string, int, time.Time, error) {
			inSync := func(data []byte) bool { // kept in Plex, below
				raw, err := subtitles.Parse(data)
				return err == nil && subtitles.Analyze(ref, raw).Score >= st.threshold
			}
			data, name, streamID, apiErr := s.downloadFromPlex(ctx, st, cand.ID, inSync)
			if apiErr != nil {
				return nil, "", 0, time.Time{}, errors.New(apiErr.msg)
			}
			return data, name, streamID, time.Time{}, nil
		}
	} else {
		fetch = func(cand subtitles.Candidate) ([]byte, string, int, time.Time, error) {
			fileID, _ := strconv.ParseInt(cand.ID, 10, 64)
			data, name, _, err := c.Download(ctx, fileID)
			if errors.Is(err, opensubtitles.ErrQuota) {
				return nil, "", 0, quotaReset(ctx, c), err
			}
			return data, "OpenSubtitles: " + name, 0, time.Time{}, err
		}
	}
	if plexFailed != "" {
		it.Searched = joinNonEmpty(" · ", "Plex: "+plexFailed, it.Searched)
	}
	if len(cands) == 0 {
		switch {
		case found > 0:
			if len(others) > 3 {
				others = append(others[:3], "…")
			}
			return skip(it, withPlexFailure(plexFailed, "every result names another episode, show or film ("+strings.Join(others, ", ")+")"))
		case source == subtitles.BatchFromPlex:
			return skip(it, "no result in Plex's subtitle search")
		}
		return skip(it, withPlexFailure(plexFailed, "no candidate on OpenSubtitles.com"))
	}
	known := map[int]bool{} // the item's streams before Plex downloads anything
	for _, x := range subtitleStreams(m) {
		known[x.ID] = true
	}
	downloaded := false // by Plex: the item is refreshed and measured again after the loop
	defer func() {
		if downloaded {
			s.afterBatchPlexWrite(context.WithoutCancel(ctx), st)
		}
	}()
	rejected := 0 // files the AI check found to be for another film or episode
	mark := func(c subtitles.Candidate, outcome, why string, score int) {
		for j := range it.Results {
			if r := &it.Results[j]; r.Source == c.Source && r.ID == c.ID {
				r.Outcome, r.Why, r.Score = outcome, why, score
			}
		}
	}
	markBest := func(outcome, why string) {
		for j := range it.Results {
			if r := &it.Results[j]; r.Outcome == subtitles.ResultBest {
				r.Outcome, r.Why = outcome, cmp.Or(why, r.Why)
			}
		}
	}
	defer func() { // what was not tried, and why
		good := it.Status == subtitles.BatchKept || it.Status == subtitles.BatchWritten || it.Score >= st.threshold
		for j := range it.Results {
			if r := &it.Results[j]; r.Outcome == subtitles.ResultNotTried && r.Why == "" {
				r.Why = "only the " + strconv.Itoa(batchTries) + " best-ranked results are tried"
				if good {
					r.Why = "a good one was found first"
				}
			}
		}
	}()
retry:
	for i := it.Tried; i < min(batchTries, len(cands)) && it.Score < st.threshold; i++ {
		step("Downloading result " + strconv.Itoa(i+1) + " of " + strconv.Itoa(min(batchTries, len(cands))))
		data, name, streamID, pause, err := fetch(cands[i])
		if !pause.IsZero() {
			return pause
		}
		it.Tried++
		if source == subtitles.BatchFromPlex {
			downloaded = true // also a failed one: Plex may add it late
		}
		raw, perr := subtitles.Parse(data)
		if err == nil && streamID != 0 && perr == nil {
			// Plex's file in sync as it is stays on the item (#65).
			if score := subtitles.Analyze(ref, raw).Score; score >= st.threshold {
				if it.DraftID != "" {
					_ = s.subtitles.Delete(ctx, it.RatingKey, it.DraftID) // not needed any more
				}
				it.Status, it.Reason, it.DraftID, it.Score, it.Release = subtitles.BatchKept, "", "", score, name
				markBest(subtitles.ResultTried, "a better one was found")
				mark(cands[i], subtitles.ResultKept, "in sync as Plex downloaded it: kept in Plex", score)
				return time.Time{}
			}
		}
		if source == subtitles.BatchFromPlex {
			if derr := s.dropPlexDownloads(ctx, st, known); derr != nil {
				slog.Warn("subtitle batch: delete plex download", "item", it.RatingKey, "err", derr)
				msg := "Plex refused the delete"
				if ae, ok := errors.AsType[*apiError](deleteStreamError(derr)); ok {
					msg = ae.msg
				}
				mark(cands[i], subtitles.ResultFailed, "out of sync, and Plex refused to delete it", 0)
				return skip(it, "a subtitle Plex downloaded is out of sync and could not be deleted: "+msg)
			}
		}
		if err != nil {
			slog.Warn("subtitle batch: download", "item", it.RatingKey, "candidate", cands[i].ID, "err", err)
			mark(cands[i], subtitles.ResultFailed, "the download failed", 0)
			continue
		}
		if perr != nil {
			mark(cands[i], subtitles.ResultFailed, "the file could not be read as a subtitle", 0)
			continue
		}
		cues, fit := subtitles.Align(ref, raw)
		score := subtitles.Analyze(ref, cues).Score
		if it.DraftID != "" && score <= it.Score {
			mark(cands[i], subtitles.ResultTried, "re-timed: "+strconv.Itoa(score)+" % in sync, not better than the best", score)
			continue
		}
		draft := subtitles.Draft{RatingKey: it.RatingKey, Lang: it.Lang, Source: name, ReferenceID: refID,
			Reference: ref, Raw: raw, Cues: cues, Fit: fit}
		if err := s.subtitles.Create(ctx, &draft); err != nil {
			slog.Error("create subtitle draft", "err", err)
			return skip(it, "could not store the draft")
		}
		if it.DraftID != "" {
			_ = s.subtitles.Delete(ctx, it.RatingKey, it.DraftID) // the worse one
		}
		it.DraftID, it.Score, it.Release = draft.ID, score, cands[i].Release
		it.AIScore, it.AIVerdict, it.AIReason = -1, "", ""
		markBest(subtitles.ResultTried, "a better one was found")
		mark(cands[i], subtitles.ResultBest, "re-timed: "+strconv.Itoa(score)+" % in sync", score)
		if err := s.subtitles.UpdateBatchItem(ctx, *it); err != nil { // kept across a pause or a restart
			slog.Error("update subtitle batch item", "err", err)
		}
	}
	if mode == subtitles.BatchAIChecks && it.DraftID != "" && it.AIScore < 0 {
		step("AI check")
		v, err := s.aiCheckDraft(ctx, st, it)
		switch {
		case err != nil:
			slog.Warn("subtitle batch: AI check", "item", it.RatingKey, "err", err)
			it.AIReason = "the AI check failed: " + err.Error()
		case v.Kind == ai.VerdictWrongFile:
			// Rejected: the next search result is tried (spec §8 "AI checks score").
			_ = s.subtitles.Delete(ctx, it.RatingKey, it.DraftID)
			it.DraftID, it.Score, it.Release = "", 0, ""
			markBest(subtitles.ResultRejected, "AI check: "+v.Reason)
			rejected++
			if it.Tried < min(batchTries, len(cands)) {
				goto retry
			}
			return skip(it, "the AI check says every file found is for another film or episode ("+v.Reason+")")
		default:
			if aiFix { // the score is counted on the fixed file (#155)
				step("AI fix of doubtful lines")
				s.batchFix(ctx, st, it)
			}
			it.AIScore, it.AIVerdict, it.AIReason = subtitles.AIChecksScore(it.Score, v.Kind, v.Confidence), v.Kind, v.Reason
		}
		if it.AIScore >= s.aiChecksMin(ctx) && it.Score >= st.threshold {
			if err := s.writeCheckedDraft(ctx, st, it); err != nil {
				slog.Warn("subtitle batch: write checked subtitle", "item", it.RatingKey, "err", err)
				it.AIReason = "scored " + strconv.Itoa(it.AIScore) + " but Plex refused the upload: review it"
			} else {
				it.Status, it.Reason = subtitles.BatchWritten, ""
				markBest(subtitles.ResultWritten, "")
				return time.Time{}
			}
		}
	}
	if aiFix && mode != subtitles.BatchAIChecks && it.DraftID != "" {
		step("AI fix of doubtful lines")
		s.batchFix(ctx, st, it)
	}
	switch {
	case it.DraftID == "" && rejected > 0:
		return skip(it, "the AI check says every file found is for another film or episode")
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

// searchedOn says where an item was searched and how many results came back.
func searchedOn(source string, cands []subtitles.Candidate) string {
	if source == subtitles.BatchFromPlex {
		return "Plex: " + strconv.Itoa(len(cands))
	}
	how := "by words: no id matched"
	switch {
	case len(cands) == 0:
		how = ""
	case slices.ContainsFunc(cands, func(c subtitles.Candidate) bool { return c.ByID && !c.HashMatch }):
		how = "by ids"
	case slices.ContainsFunc(cands, func(c subtitles.Candidate) bool { return c.HashMatch }):
		how = "by file hash"
	}
	return joinNonEmpty(", ", "OpenSubtitles.com: "+strconv.Itoa(len(cands)), how)
}

// nameSaysWhy turns a release-name verdict's reason into why a result was not tried.
func nameSaysWhy(says string) string {
	switch {
	case strings.HasPrefix(says, "S") && strings.Contains(says, "E") && len(says) >= 6 && says[1] >= '0' && says[1] <= '9':
		return "names another episode (" + says + ")"
	case strings.HasPrefix(says, "season "):
		return "names another " + says
	case len(says) == 4 && strings.Trim(says, "0123456789") == "":
		return "names another year (" + says + ")"
	}
	return "names another show (" + says + ")"
}

func joinNonEmpty(sep string, parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == "" }), sep)
}

// withPlexFailure puts why Plex's search was given up in front of reason.
func withPlexFailure(plexFailed, reason string) string {
	if plexFailed == "" {
		return reason
	}
	return plexFailed + "; " + reason
}

// openSubtitlesConfigured reports whether OpenSubtitles.com has a key.
func (s *Server) openSubtitlesConfigured(ctx context.Context) bool {
	if s.opensubs == nil {
		return false
	}
	_, err := s.opensubs.Client(ctx)
	return err == nil
}

// dropPlexDownloads deletes the external subtitles Plex added to the item
// since known. They are found by re-reading the item, not by the id first
// seen: Plex gives a downloaded stream a new id once it has landed (#65).
func (s *Server) dropPlexDownloads(ctx context.Context, st *studio, known map[int]bool) error {
	for try := 0; ; try++ {
		m, err := st.pms.Item(ctx, st.item.RatingKey)
		if err != nil {
			return err
		}
		var added []int
		for _, x := range subtitleStreams(m) {
			if !known[x.ID] && x.Kind == "external" {
				added = append(added, x.ID)
			}
		}
		if len(added) == 0 {
			return nil
		}
		if try == 3 {
			return fmt.Errorf("plex still lists the downloaded subtitles %v", added)
		}
		for _, id := range added {
			var he *plex.HTTPError
			if err := st.pms.DeleteStream(ctx, id); err != nil && (!errors.As(err, &he) || he.Status != http.StatusNotFound) {
				return err // a 404: renumbered meanwhile, found again on the next read
			}
		}
		if err := sleepCtx(ctx, s.batch.settle); err != nil {
			return err
		}
	}
}

// afterBatchPlexWrite refreshes the item after Plex downloads (and the
// deletes of those out of sync), and measures its sync again.
func (s *Server) afterBatchPlexWrite(ctx context.Context, st *studio) {
	rk := st.item.RatingKey
	if err := s.scanner.RefreshItem(ctx, rk); err != nil {
		slog.Warn("refresh item after subtitle batch", "item", rk, "err", err)
	}
	if err := s.checks.RecomputeItems(ctx, []string{rk}); err != nil {
		slog.Error("recompute item checks", "item", rk, "err", err)
	}
	streams, err := st.streams(ctx)
	if err != nil {
		slog.Warn("re-read item after subtitle batch", "item", rk, "err", err)
	}
	s.remeasureSync(ctx, st, streams)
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
// (body {"keys": [...], "source": "opensubtitles"|"plex"}, those still without a
// subtitle in their library's language), replacing a finished batch. Only the
// "plex" source writes to Plex (see above).
// handleSubtitleBatchResults lists an item's search results in the job,
// with what happened to each (#174, storyboard 13b).
func (s *Server) handleSubtitleBatchResults(w http.ResponseWriter, r *http.Request) {
	it, err := s.subtitles.BatchResults(r.Context(), r.PathValue("key"))
	if err != nil {
		slog.Error("subtitle batch results", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the results")
		return
	}
	if it.Status == "" {
		writeError(w, http.StatusNotFound, "this item is not in the Find subtitles job")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"searched": it.Searched, "results": it.Results})
}

func (s *Server) handleStartSubtitleBatch(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var body struct {
		Keys   []string `json:"keys"`
		Source string   `json:"source"`
		Mode   string   `json:"mode"`
		AIFix  bool     `json:"ai_fix"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Keys) == 0 {
		writeError(w, http.StatusBadRequest, `body must be {"keys": ["<rating key>", ...]}`)
		return
	}
	body.Source = cmp.Or(body.Source, subtitles.BatchFromOpenSubtitles)
	if body.Source != subtitles.BatchFromOpenSubtitles && body.Source != subtitles.BatchFromPlex {
		writeError(w, http.StatusBadRequest, `source must be "opensubtitles" or "plex"`)
		return
	}
	body.Mode = cmp.Or(body.Mode, subtitles.BatchManual)
	if body.Mode != subtitles.BatchManual && body.Mode != subtitles.BatchAIChecks {
		writeError(w, http.StatusBadRequest, `mode must be "manual" or "ai_checks"`)
		return
	}
	ctx := r.Context()
	if (body.Mode == subtitles.BatchAIChecks || body.AIFix) && !s.aiReady(ctx) {
		writeError(w, http.StatusConflict, "AI is not set up for subtitles: add an OpenRouter key and a subtitle model in Settings")
		return
	}
	if body.Source == subtitles.BatchFromOpenSubtitles { // Plex's search needs no key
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
	if err := s.subtitles.StartBatch(ctx, items, body.Source, body.Mode, body.AIFix); err != nil {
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

// aiChecksMin is the AI checks score from which Download with AI checks
// writes without a review (setting subtitle_ai_checks_min, #102).
func (s *Server) aiChecksMin(ctx context.Context) int {
	if v, err := s.settings.Get(ctx, settings.KeySubtitleAIChecksMin); err == nil {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return subtitles.AutoWriteScore
}

// aiReady reports whether the AI check can run: a key and a subtitle model.
func (s *Server) aiReady(ctx context.Context) bool {
	if s.ai == nil {
		return false
	}
	_, cfg, err := s.ai.Client(ctx)
	return err == nil && cfg.Model(ai.CaseSubtitle) != ""
}

// aiCheckDraft runs the AI check (spec §8 "AI checks score") on the item's
// draft: about 30 line pairs from the start, middle and end of the reference.
func (s *Server) aiCheckDraft(ctx context.Context, st *studio, it *subtitles.BatchItem) (ai.Verdict, error) {
	d, err := s.subtitles.Get(ctx, it.RatingKey, it.DraftID)
	if err != nil {
		return ai.Verdict{}, err
	}
	return s.aiCheckOf(ctx, st, d)
}

// aiCheckOf asks the model whether a sample of the draft's lines are the
// same film or episode as its reference (spec §8 "AI checks score").
func (s *Server) aiCheckOf(ctx context.Context, st *studio, d subtitles.Draft) (ai.Verdict, error) {
	pairs := checkPairs(d, subtitles.Analyze(d.Reference, d.Cues))
	if len(pairs) < 5 {
		return ai.Verdict{}, errors.New("too few lines line up with the reference")
	}
	from := ""
	if streams, err := st.streams(ctx); err == nil {
		for _, x := range streams {
			if x.ID == d.ReferenceID {
				from = x.Language
			}
		}
	}
	return s.ai.CheckSubtitle(ctx, from, d.Lang, pairs)
}

// checkPairs takes 10 consecutive reference lines (with letters) around 15 %,
// 50 % and 85 % of the reference, each with the draft line aligned with it.
func checkPairs(d subtitles.Draft, rep subtitles.Report) []ai.CheckPair {
	line := map[int]int{} // reference index -> first cue matched with it
	for i, c := range rep.Cues {
		if _, ok := line[c.Match]; c.Match >= 0 && !ok {
			line[c.Match] = i
		}
	}
	var refs []int
	for i, c := range d.Reference {
		if strings.ContainsFunc(c.Text, unicode.IsLetter) {
			refs = append(refs, i)
		}
	}
	const perPart = 10
	var out []ai.CheckPair
	seen := map[int]bool{}
	for _, f := range []float64{0.15, 0.5, 0.85} {
		mid := int(float64(len(refs)) * f)
		from := max(0, min(mid-perPart/2, len(refs)-perPart))
		for _, ri := range refs[from:min(len(refs), from+perPart)] {
			if seen[ri] {
				continue
			}
			seen[ri] = true
			p := ai.CheckPair{Reference: d.Reference[ri].Text}
			if ci, ok := line[ri]; ok {
				p.Line, p.GapMS, p.HasLine = d.Cues[ci].Text, d.Cues[ci].Start-d.Reference[ri].Start, true
			}
			out = append(out, p)
		}
	}
	return out
}

// batchFix runs the AI fix (#155) on the item's draft once (not again after a
// restart), and updates its sync score. A failure leaves the draft as it was.
func (s *Server) batchFix(ctx context.Context, st *studio, it *subtitles.BatchItem) {
	d, err := s.subtitles.Get(ctx, it.RatingKey, it.DraftID)
	if err != nil || d.AIFixModel != "" {
		return
	}
	if _, err := s.runFix(ctx, st, &d); err != nil {
		if !errors.Is(err, errNoFix) {
			slog.Warn("subtitle batch: AI fix", "item", it.RatingKey, "err", err)
		}
		return
	}
	it.Score = subtitles.Analyze(d.Reference, d.Cues).Score
}

// writeCheckedDraft uploads a draft that scored AutoWriteScore or more, with
// no review (Download with AI checks, #94: the plan's Start was the
// confirmation), then refreshes the item and its checks.
func (s *Server) writeCheckedDraft(ctx context.Context, st *studio, it *subtitles.BatchItem) error {
	d, err := s.subtitles.Get(ctx, it.RatingKey, it.DraftID)
	if err != nil {
		return err
	}
	name := subtitleName(st.fileTitle(), d.Lang, false, false, false)
	if err := s.uploadDraft(ctx, st.pms, st, &d, name, false, subtitles.WrittenByAIChecks, it.AIScore); err != nil {
		return err
	}
	if err := s.scanner.RefreshItem(ctx, it.RatingKey); err != nil {
		slog.Warn("refresh item after AI-checked subtitle", "item", it.RatingKey, "err", err)
	}
	if err := s.checks.RecomputeItems(ctx, []string{it.RatingKey}); err != nil {
		slog.Error("recompute item checks", "item", it.RatingKey, "err", err)
	}
	return nil
}
