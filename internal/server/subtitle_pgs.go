package server

import (
	"context"
	"database/sql"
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

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// Reading the text of a PGS track with AI (#104, spec §8): on the user's
// click, the caption pictures are cut out of the Matroska file (read through
// Plex, nothing written), a vision model reads them, and the text is kept per
// part and track. From then on the track is a text reference. Never during a scan.

// imageReads runs the readings, one per part and track.
type imageReads struct {
	mu   sync.Mutex
	jobs map[string]*imageRead
}

type imageRead struct {
	Stage string  `json:"stage"` // "pictures", then "text"
	Done  int     `json:"done"`
	Total int     `json:"total"`
	Cost  float64 `json:"cost"`
	Error string  `json:"error,omitempty"`
}

func imageReadKey(partKey string, index int) string { return partKey + "|" + strconv.Itoa(index) }

func (r *imageReads) get(key string) (imageRead, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	j, ok := r.jobs[key]
	if !ok {
		return imageRead{}, false
	}
	return *j, true
}

func (r *imageReads) update(key string, fn func(j *imageRead)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if j, ok := r.jobs[key]; ok {
		fn(j)
	}
}

// pgsStream finds the item's PGS track {stream}, readable out of its Matroska file.
func (st *studio) pgsStream(ctx context.Context, id string) (subtitleStream, *apiError) {
	n, err := strconv.Atoi(id)
	if err != nil {
		return subtitleStream{}, &apiError{http.StatusBadRequest, "stream must be a number"}
	}
	streams, err := st.streams(ctx)
	if err != nil {
		slog.Warn("subtitle streams", "item", st.item.RatingKey, "err", err)
		return subtitleStream{}, &apiError{http.StatusBadGateway, "could not read the item from Plex"}
	}
	i := slices.IndexFunc(streams, func(s subtitleStream) bool { return s.ID == n && isPGS(s) && s.Readable })
	if i < 0 {
		return subtitleStream{}, &apiError{http.StatusBadRequest, "not one of this item's PGS subtitle tracks in an MKV"}
	}
	return streams[i], nil
}

func isPGS(s subtitleStream) bool { return strings.EqualFold(s.Codec, "pgs") && s.Kind == "embedded" }

// handlePGSText answers a PGS track's reading: its text when read, else
// the running reading's progress, else the estimate of reading it.
func (s *Server) handlePGSText(w http.ResponseWriter, r *http.Request) {
	st, ok := s.openStudio(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	x, apiErr := st.pgsStream(ctx, r.PathValue("stream"))
	if apiErr != nil {
		writeError(w, apiErr.status, apiErr.msg)
		return
	}
	out := map[string]any{"stream": x, "state": "none"}
	key := imageReadKey(x.partKey, x.index)
	t, read, err := s.subtitles.ImageTextRead(ctx, x.partKey, x.index)
	if err != nil {
		slog.Error("read image subtitle text", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the stored text")
		return
	}
	if j, ok := s.imageReads.get(key); ok {
		out["state"], out["progress"] = "reading", j
		if j.Error != "" {
			out["state"] = "failed"
		}
	}
	if read {
		unsure := 0
		for _, l := range t.Lines {
			if !l.Sure {
				unsure++
			}
		}
		out["state"], out["text"], out["unsure"] = "ready", t, unsure
	}
	if out["state"] == "none" || out["state"] == "failed" {
		// The estimate: as many pictures as the track's captions (its timing, cached).
		timing, ok, _ := s.subtitles.Embedded(ctx, x.partKey, x.index)
		if !ok {
			if _, apiErr := st.readEmbedded(ctx, x); apiErr != nil {
				writeError(w, apiErr.status, apiErr.msg)
				return
			}
			timing, _, _ = s.subtitles.Embedded(ctx, x.partKey, x.index)
		}
		if e, err := s.estimateImageText(ctx, len(timing)); err != nil {
			_, msg := aiErrorMessage(err)
			out["ai_error"] = msg
		} else {
			out["estimate"] = e
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// handlePGSRead starts reading a PGS track's text (the user's click is the
// confirmation of its cost). 202 with the progress; 409 when already read.
func (s *Server) handlePGSRead(w http.ResponseWriter, r *http.Request) {
	st, ok := s.openStudio(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	x, apiErr := st.pgsStream(ctx, r.PathValue("stream"))
	if apiErr != nil {
		writeError(w, apiErr.status, apiErr.msg)
		return
	}
	if _, err := s.ai.EstimateImageText(ctx, 1); err != nil {
		aiError(w, err)
		return
	}
	var body struct {
		Again bool `json:"again"` // read a track again that was read before
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body)
	if apiErr := s.startPGSRead(st, x, body.Again, nil); apiErr != nil {
		writeError(w, apiErr.status, apiErr.msg)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"state": "reading", "progress": imageRead{Stage: "pictures"}})
}

// startPGSRead starts reading x's text in the background; then, when set,
// runs once the text is stored. again reads a track that was read before.
func (s *Server) startPGSRead(st *studio, x subtitleStream, again bool, then func(context.Context)) *apiError {
	if s.subtitles.HasImageText(context.Background(), x.partKey, x.index) && !again {
		return &apiError{http.StatusConflict, "this track's text was already read"}
	}
	key := imageReadKey(x.partKey, x.index)
	s.imageReads.mu.Lock()
	defer s.imageReads.mu.Unlock()
	if j, ok := s.imageReads.jobs[key]; ok && j.Error == "" {
		return &apiError{http.StatusConflict, "this track's text is being read"}
	}
	s.imageReads.jobs[key] = &imageRead{Stage: "pictures"}
	s.bg.Go(func() { s.readPGSText(st, x, key, then) })
	return nil
}

// readPGSText cuts the pictures out of the file, has them read, and keeps the text.
func (s *Server) readPGSText(st *studio, x subtitleStream, key string, then func(context.Context)) {
	ctx, cancel := context.WithTimeout(s.bg.Context(), time.Hour)
	defer cancel()
	fail := func(msg string, err error) {
		slog.Warn("read PGS text", "item", st.item.RatingKey, "stream", x.ID, "err", err)
		s.imageReads.update(key, func(j *imageRead) { j.Error = msg })
	}
	caps, err := subtitles.ReadPGSCaptions(ctx, st.pms.PartReader(ctx, x.partKey, x.partSize), x.index)
	if errors.Is(err, subtitles.ErrNotIndexed) {
		fail("this file's index doesn't list the PGS captions, so their pictures can't be read", err)
		return
	} else if err != nil || len(caps) == 0 {
		fail("could not read the caption pictures out of the file", cmpErr(err, errors.New("no caption")))
		return
	}
	pngs := make([][]byte, len(caps))
	for i, c := range caps {
		pngs[i] = c.PNG
	}
	s.imageReads.update(key, func(j *imageRead) { j.Stage, j.Total = "text", len(caps) })
	texts, cost, err := s.ai.ReadImageText(ctx, x.Language, pngs, func(done int) {
		s.imageReads.update(key, func(j *imageRead) { j.Done = done })
	})
	if err != nil {
		_, msg := aiErrorMessage(err)
		s.imageReads.update(key, func(j *imageRead) { j.Cost = cost })
		fail(msg, err)
		return
	}
	t := subtitles.AIImageText{Lang: x.Language, Model: s.imageTextModel(ctx), Cost: cost, Lines: make([]subtitles.ImageLine, len(caps))}
	for i, c := range caps {
		t.Lines[i] = subtitles.ImageLine{Start: c.Start, End: c.End, Text: texts[i].Text, Sure: texts[i].Sure}
	}
	if err := s.subtitles.SaveImageText(ctx, x.partKey, x.index, t, pngs); err != nil {
		fail("could not store the text read", err)
		return
	}
	s.imageReads.mu.Lock()
	delete(s.imageReads.jobs, key)
	s.imageReads.mu.Unlock()
	if then != nil {
		then(ctx)
	}
}

// estimateImageText is what reading n captions would cost, calibrated by the
// real cost of past reads with the same model when there are any (#106).
func (s *Server) estimateImageText(ctx context.Context, n int) (ai.ImageTextEstimate, error) {
	e, err := s.ai.EstimateImageText(ctx, n)
	if err != nil {
		return e, err
	}
	if per, reads, err := s.subtitles.ImageTextCost(ctx, e.Model); err != nil {
		slog.Warn("calibrate the PGS reading estimate", "err", err) // the raw estimate still works
	} else {
		e.Calibrate(per, reads)
	}
	return e, nil
}

func (s *Server) imageTextModel(ctx context.Context) string {
	if e, err := s.ai.EstimateImageText(ctx, 0); err == nil {
		return e.Model
	}
	return ""
}

// handlePGSPicture serves line {n}'s caption picture.
func (s *Server) handlePGSPicture(w http.ResponseWriter, r *http.Request) {
	st, ok := s.openStudio(w, r)
	if !ok {
		return
	}
	x, apiErr := st.pgsStream(r.Context(), r.PathValue("stream"))
	if apiErr != nil {
		writeError(w, apiErr.status, apiErr.msg)
		return
	}
	n, _ := strconv.Atoi(r.PathValue("n"))
	p, err := s.subtitles.ImagePicture(r.Context(), x.partKey, x.index, n)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "no such picture")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the picture")
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	_, _ = w.Write(p)
}

// handlePGSFix replaces line {n}'s text with the user's: {"text": "..."}.
func (s *Server) handlePGSFix(w http.ResponseWriter, r *http.Request) {
	st, ok := s.openStudio(w, r)
	if !ok {
		return
	}
	x, apiErr := st.pgsStream(r.Context(), r.PathValue("stream"))
	if apiErr != nil {
		writeError(w, apiErr.status, apiErr.msg)
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body) != nil {
		writeError(w, http.StatusBadRequest, `body must be {"text": "..."}`)
		return
	}
	t, err := s.subtitles.FixImageLine(r.Context(), x.partKey, x.index, n, strings.TrimSpace(body.Text))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "no such line")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "could not save the line")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"line": t.Lines[n]})
}

// cmpErr is the first non-nil error.
func cmpErr(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return fmt.Errorf("unknown error")
}
