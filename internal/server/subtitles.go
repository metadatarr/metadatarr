package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/metadatarr/metadatarr/internal/auth"
	"github.com/metadatarr/metadatarr/internal/checks"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/scanner"
	"github.com/metadatarr/metadatarr/internal/settings"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// Subtitle studio (#105). Reads go through Plex's stream route, or the part
// route for tracks embedded in the file (embedded.go); the writes
// are the upload from handleSaveSubtitle and Plex downloading a picked search
// result (subtitle_sources.go), each restoring the subtitle selection Plex
// changes, and deleting an external track (handleDeleteSubtitleStream), each
// on an explicit click.

const maxSubtitleFile = 2 << 20

var langParam = regexp.MustCompile(`^[a-z]{2}$`)

// Subtitle codecs Plex can serve as text; of the image ones only PGS in
// Matroska can be a reference, for its timing (#67).
var textCodecs = map[string]bool{"srt": true, "subrip": true, "ass": true, "ssa": true, "vtt": true, "webvtt": true,
	"mov_text": true, "tx3g": true, "smi": true, "sami": true}

// subtitleStream is a subtitle track of the item, as the studio shows it.
type subtitleStream struct {
	ID              int    `json:"id"`
	PartID          int    `json:"part_id"`
	Language        string `json:"language"`
	Title           string `json:"title"`
	Codec           string `json:"codec"`
	Forced          bool   `json:"forced"`
	HearingImpaired bool   `json:"hearing_impaired"`
	Selected        bool   `json:"selected"`
	CanAutoSync     bool   `json:"can_auto_sync"`
	// Kind is "external" (sidecar, downloaded or uploaded), "embedded" (text
	// inside the media file: readable in MKV and MP4) or "image" (never readable).
	Kind     string `json:"kind"`
	Readable bool   `json:"readable"`
	// TimingOnly: a readable image track (PGS), a reference for timing but not text.
	TimingOnly bool `json:"timing_only,omitempty"`
	// AIText: a PGS track whose text was read by AI (#104): a text reference.
	AIText bool `json:"ai_text,omitempty"`
	// Reading is the progress (%) of the whole-file read of an embedded track, while it runs.
	Reading *int `json:"reading,omitempty"`

	transient          bool // downloaded by Plex: deleted once deselected (#71)
	partKey, container string
	partSize           int64
	index              int
}

func subtitleStreams(m plex.Metadata) []subtitleStream {
	out := []subtitleStream{}
	for _, media := range m.Media {
		for _, part := range media.Part {
			for _, st := range part.Stream {
				if st.StreamType != plex.StreamSubtitle {
					continue
				}
				lang := checks.NormLang(st.LanguageTag)
				if lang == "" {
					lang = checks.NormLang(st.LanguageCode)
				}
				v := subtitleStream{ID: st.ID, PartID: part.ID, Language: lang, Title: cmp.Or(st.DisplayTitle, st.Title),
					Codec: st.Codec, Forced: st.Forced, HearingImpaired: st.HearingImpaired, Selected: st.Selected, CanAutoSync: st.CanAutoSync, Kind: "embedded", transient: st.Transient == "1",
					partKey: part.Key, container: strings.ToLower(part.Container), partSize: part.Size, index: st.Index}
				inFile := part.Size > 0 && strings.HasPrefix(part.Key, "/library/parts/")
				switch codec := strings.ToLower(st.Codec); {
				case codec == "pgs" && st.Key == "" && (v.container == "mkv" || v.container == "webm"):
					v.Readable, v.TimingOnly = inFile, true
				case !textCodecs[codec]:
					v.Kind = "image"
				case st.Key != "":
					v.Kind, v.Readable = "external", true
				default:
					v.Readable = demuxable[v.container] && inFile
				}
				out = append(out, v)
			}
		}
	}
	return out
}

// pickReference returns the preferred readable reference stream (0 if none):
// languages in the order of prefs, full before forced, then SDH, external
// before embedded (cheaper to read); image tracks (timing only) after every text one.
func pickReference(streams []subtitleStream, prefs []string, target string) int {
	rank := func(s subtitleStream) int {
		i := slices.Index(prefs, s.Language)
		if i < 0 {
			i = len(prefs)
		}
		r := i * 8
		if s.Forced {
			r += 4
		}
		if s.HearingImpaired {
			r += 2
		}
		if s.Kind == "embedded" {
			r++
		}
		if s.TimingOnly {
			r += 1 << 20
		}
		return r
	}
	best, bestRank := 0, 1<<30
	for _, s := range streams {
		if s.Readable && s.Language != target && rank(s) < bestRank {
			best, bestRank = s.ID, rank(s)
		}
	}
	return best
}

// studio holds what every studio route needs: the item, a Plex client and settings.
type studio struct {
	srv       *Server
	item      checks.ItemDetail
	pms       *plex.PMS
	threshold int
	prefs     []string
	// noWholeFile: an embedded track the file's index doesn't list is not read
	// (a 409), instead of reading the whole file (the background sync measure).
	noWholeFile bool
	// memo: the item's streams are read from Plex once for this studio (a plan
	// pricing or starting reads nothing it changes, #222).
	memo        bool
	memoStreams []subtitleStream
}

func (s *Server) openStudio(w http.ResponseWriter, r *http.Request) (*studio, bool) {
	d, ok := s.editableItem(w, r)
	if !ok {
		return nil, false
	}
	st, err := s.newStudio(r.Context(), d)
	if errors.Is(err, auth.ErrNoServer) {
		writeError(w, http.StatusConflict, err.Error())
		return nil, false
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the server configuration")
		return nil, false
	}
	return st, true
}

// newStudio is openStudio without a request (the batch job uses it too).
func (s *Server) newStudio(ctx context.Context, d checks.ItemDetail) (*studio, error) {
	pms, err := s.auth.ServerClient(ctx)
	if err != nil {
		return nil, err
	}
	st := &studio{srv: s, item: d, pms: pms, threshold: 80, prefs: []string{"en"}}
	if v, err := s.settings.Get(ctx, settings.KeySubtitleSyncThreshold); err == nil {
		if n, err := strconv.Atoi(v); err == nil {
			st.threshold = n
		}
	}
	if v, err := s.settings.Get(ctx, settings.KeySubtitleReferenceLangs); err == nil && v != "" {
		st.prefs = strings.Split(v, ",")
	}
	return st, nil
}

func (st *studio) streams(ctx context.Context) ([]subtitleStream, error) {
	if st.memo && st.memoStreams != nil {
		return st.memoStreams, nil
	}
	m, err := st.pms.Item(ctx, st.item.RatingKey)
	if err != nil {
		return nil, err
	}
	out := st.withAIText(ctx, subtitleStreams(m))
	if st.memo {
		st.memoStreams = out
	}
	return out, nil
}

// withAIText marks the PGS tracks whose text was read by AI (#104): text references.
func (st *studio) withAIText(ctx context.Context, streams []subtitleStream) []subtitleStream {
	for i, s := range streams {
		if s.TimingOnly && st.srv.subtitles.HasImageText(ctx, s.partKey, s.index) {
			streams[i].TimingOnly, streams[i].AIText = false, true
		}
	}
	return streams
}

// apiError is an answer a helper leaves to its handler.
type apiError struct {
	status int
	msg    string
}

// Error lets a write closure hand writeToPlex a message for the user.
func (e *apiError) Error() string { return e.msg }

var errNoReference = &apiError{http.StatusConflict, "this item has no subtitle to use as the reference (a text one, or PGS in an MKV for its timing)"}

// errTimingOnly answers the routes that need the reference's words.
var errTimingOnly = &apiError{http.StatusConflict, "the reference is an image subtitle (PGS): it gives the timing only, no text to translate or compare"}

// readReference reads one of the item's readable subtitle streams as cues
// (id 0: the preferred one not in lang).
func (st *studio) readReference(ctx context.Context, id int, lang string) ([]subtitles.Cue, int, *apiError) {
	streams, err := st.streams(ctx)
	if err != nil {
		slog.Warn("subtitle streams", "item", st.item.RatingKey, "err", err)
		return nil, 0, &apiError{http.StatusBadGateway, "could not read the item from Plex"}
	}
	if id == 0 {
		id = st.pickRef(streams, lang)
	}
	if id == 0 {
		return nil, 0, errNoReference
	}
	data, apiErr := st.readTrackOf(ctx, streams, id)
	if apiErr != nil {
		return nil, 0, apiErr
	}
	cues, err := subtitles.Parse(data)
	if err != nil {
		return nil, 0, &apiError{http.StatusBadGateway, "the reference subtitle has no readable cues"}
	}
	return cues, id, nil
}

// readTrack reads one of the item's readable text subtitle tracks.
func (st *studio) readTrack(ctx context.Context, id int) ([]byte, *apiError) {
	streams, err := st.streams(ctx)
	if err != nil {
		slog.Warn("subtitle streams", "item", st.item.RatingKey, "err", err)
		return nil, &apiError{http.StatusBadGateway, "could not read the item from Plex"}
	}
	if slices.ContainsFunc(streams, func(s subtitleStream) bool { return s.ID == id && s.TimingOnly }) {
		return nil, errTimingOnly
	}
	return st.readTrackOf(ctx, streams, id)
}

func (st *studio) readTrackOf(ctx context.Context, streams []subtitleStream, id int) ([]byte, *apiError) {
	i := slices.IndexFunc(streams, func(s subtitleStream) bool { return s.ID == id && s.Readable })
	if i < 0 {
		return nil, &apiError{http.StatusBadRequest, "not one of this item's readable subtitle tracks"}
	}
	if streams[i].Kind == "embedded" {
		data, apiErr := st.readEmbedded(ctx, streams[i])
		if apiErr == nil || apiErr.status == http.StatusConflict { // 409: a whole-file read is under way
			return data, apiErr
		}
		// An item with two versions (#108): the old one's file is often gone
		// while Plex still lists it. The same track of another version will do.
		for _, twin := range twinTracks(streams, streams[i]) {
			if d, err := st.readEmbedded(ctx, twin); err == nil {
				slog.Info("read the same track from another version", "item", st.item.RatingKey, "stream", id, "from", twin.ID)
				return d, nil
			}
		}
		return nil, apiErr
	}
	data, err := st.pms.SubtitleText(ctx, id)
	if err != nil {
		slog.Warn("read subtitle track", "item", st.item.RatingKey, "stream", id, "err", err)
		return nil, &apiError{http.StatusBadGateway, "Plex could not serve the subtitle track"}
	}
	return data, nil
}

// twinTracks are the embedded tracks of the item's other versions that look
// like x: same language, codec, title, forced and SDH flags.
func twinTracks(streams []subtitleStream, x subtitleStream) []subtitleStream {
	var out []subtitleStream
	for _, y := range streams {
		if y.PartID != x.PartID && y.Kind == "embedded" && y.Readable && y.Language == x.Language &&
			strings.EqualFold(y.Codec, x.Codec) && y.Title == x.Title && y.Forced == x.Forced && y.HearingImpaired == x.HearingImpaired {
			out = append(out, y)
		}
	}
	return out
}

// view is a draft as the API returns it, with its live analysis.
func (st *studio) view(d subtitles.Draft) map[string]any {
	rep := subtitles.Analyze(d.Reference, d.Cues)
	flagMismatches(d, &rep)
	v := map[string]any{"draft": d, "analysis": rep, "rows": reviewRows(d, rep), "fit_label": d.Fit.Label(),
		"threshold": st.threshold, "poor": rep.Score < st.threshold}
	if d.ReferenceID == 0 { // nothing to time against: judged on the film's length
		lc := subtitles.CheckLength(d.Cues, d.FilmMS)
		v["length"], v["poor"] = lc, !lc.OK
	}
	return v
}

// filmLength is the item's longest version (ms), 0 when Plex can't say.
func (st *studio) filmLength(ctx context.Context) int {
	m, err := st.pms.Item(ctx, st.item.RatingKey)
	if err != nil {
		slog.Warn("film length", "item", st.item.RatingKey, "err", err)
		return 0
	}
	ms := 0
	for _, x := range m.Media {
		ms = max(ms, x.Duration)
	}
	return ms
}

// handleSubtitles lists the item's subtitle tracks, the default reference,
// whether the language (?lang=, default the library's) exists, and its drafts.
func (s *Server) handleSubtitles(w http.ResponseWriter, r *http.Request) {
	st, ok := s.openStudio(w, r)
	if !ok {
		return
	}
	lang := cmp.Or(r.URL.Query().Get("lang"), st.item.TargetLanguage)
	if !langParam.MatchString(lang) {
		writeError(w, http.StatusBadRequest, "lang must be a two-letter language code")
		return
	}
	m, err := st.pms.Item(r.Context(), st.item.RatingKey)
	if err != nil {
		slog.Warn("subtitle streams", "item", st.item.RatingKey, "err", err)
		writeError(w, http.StatusBadGateway, "could not read the item from Plex")
		return
	}
	streams := st.withAIText(r.Context(), subtitleStreams(m))
	for i, x := range streams {
		if p := s.reads.percent(x.partKey); x.Kind == "embedded" && p >= 0 {
			streams[i].Reading = &p
		}
	}
	drafts, err := s.subtitles.List(r.Context(), st.item.RatingKey, lang)
	if err != nil {
		slog.Error("list subtitle drafts", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the drafts")
		return
	}
	validated, _, err := s.subtitles.Validated(r.Context(), st.item.RatingKey, lang)
	if err != nil {
		slog.Error("read subtitle validation", "err", err)
	}
	// The media files' names (not their paths), one per version.
	files := []string{}
	for _, media := range m.Media {
		for _, p := range media.Part {
			if name := p.File[strings.LastIndexAny(p.File, `/\`)+1:]; name != "" && !slices.Contains(files, name) {
				files = append(files, name)
			}
		}
	}
	// An item Plex holds more than once (#121): each file, for the studio's version switch.
	type version struct {
		Resolution string `json:"resolution"`
		File       string `json:"file"`
		PartIDs    []int  `json:"part_ids"`
	}
	versions := []version{}
	if len(m.Media) > 1 {
		for _, media := range m.Media {
			v := version{Resolution: scanner.ResolutionLabel(media.VideoResolution), PartIDs: []int{}}
			for _, p := range media.Part {
				v.PartIDs = append(v.PartIDs, p.ID)
				if v.File == "" {
					v.File = p.File[strings.LastIndexAny(p.File, `/\`)+1:]
				}
			}
			versions = append(versions, v)
		}
	}
	// The ✦ AI check of a track still in Plex (#157): its final score, shown on its chip.
	var aiCheck *subtitles.AICheck
	if all, err := s.subtitles.AIChecks(r.Context()); err == nil {
		if c, ok := all[st.item.RatingKey+"/"+lang]; ok && slices.ContainsFunc(streams, func(x subtitleStream) bool { return x.ID == c.StreamID }) {
			aiCheck = &c
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"lang": lang, "target_language": st.item.TargetLanguage, "streams": streams, "files": files, "versions": versions,
		"ai_check":     aiCheck,
		"reference_id": st.pickRef(streams, lang),
		"has_lang":     slices.ContainsFunc(streams, func(x subtitleStream) bool { return x.Language == lang }),
		"drafts":       drafts, "threshold": st.threshold,
		"validated":      validated,
		"voice_activity": slices.ContainsFunc(m.Media, func(x plex.Media) bool { return x.HasVoiceActivity }),
	})
}

// handleCreateSubtitleDraft starts a draft from an uploaded file, one of the
// item's external tracks or a search candidate (multipart: file, stream =
// stream id or candidate = "plex:<key>" / "opensubtitles:<file id>"; lang;
// reference = stream id, optional; plex_sync = 1 with stream: the track
// re-timed by Plex from its voice-activity data, kept as is and compared with
// our alignment, possible without a reference): it is parsed, the reference read through
// Plex, and the subtitle aligned against it. A candidate is downloaded here,
// on the user's click.
func (s *Server) handleCreateSubtitleDraft(w http.ResponseWriter, r *http.Request) {
	const fields = "fields: file, stream (stream id) or candidate (source:id), lang (two letters), reference (stream id, optional)"
	r.Body = http.MaxBytesReader(w, r.Body, maxSubtitleFile+64<<10)
	if err := r.ParseMultipartForm(maxSubtitleFile + 64<<10); err != nil {
		writeError(w, http.StatusBadRequest, "send a subtitle file (multipart field \"file\", at most 2 MB)")
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	lang, candidate := r.FormValue("lang"), r.FormValue("candidate")
	refID, refErr := strconv.Atoi(cmp.Or(r.FormValue("reference"), "0"))
	streamID, streamErr := strconv.Atoi(cmp.Or(r.FormValue("stream"), "0"))
	plexSync, blank := r.FormValue("plex_sync") == "1", r.FormValue("blank") == "1"
	if !langParam.MatchString(lang) || refErr != nil || streamErr != nil || (plexSync && streamID == 0) {
		writeError(w, http.StatusBadRequest, fields)
		return
	}
	if blank {
		s.createBlankDraft(w, r, lang, refID)
		return
	}
	var data []byte
	source := ""
	if streamID == 0 && candidate == "" {
		f, hdr, err := r.FormFile("file")
		if err != nil {
			writeError(w, http.StatusBadRequest, fields)
			return
		}
		defer func() { _ = f.Close() }()
		data, err = io.ReadAll(io.LimitReader(f, maxSubtitleFile+1))
		if err != nil || len(data) > maxSubtitleFile {
			writeError(w, http.StatusBadRequest, "the subtitle file must be at most 2 MB")
			return
		}
		source = hdr.Filename
	}
	st, ok := s.openStudio(w, r)
	if !ok {
		return
	}
	// The reference first (#108): a Plex download made before a reference
	// that can't be read would stay on the item for nothing.
	ref, refID, apiErr := st.readReference(r.Context(), refID, lang)
	noRef := apiErr == errNoReference
	if noRef {
		ref, apiErr = []subtitles.Cue{}, nil // nothing to time against: kept as is
	}
	if apiErr != nil {
		writeError(w, apiErr.status, apiErr.msg)
		return
	}
	rawStreamID, quotaLeft := 0, -1
	var synced []byte
	switch {
	case plexSync:
		data, synced, apiErr = st.plexSync(r.Context(), streamID)
		source = "Plex sync of track #" + strconv.Itoa(streamID)
	case streamID != 0:
		data, apiErr = st.readTrack(r.Context(), streamID)
		source = "Plex track #" + strconv.Itoa(streamID)
	case candidate != "":
		data, source, rawStreamID, quotaLeft, apiErr = s.fetchCandidate(r.Context(), st, candidate)
	}
	if apiErr != nil {
		writeError(w, apiErr.status, apiErr.msg)
		return
	}
	raw, err := subtitles.Parse(data)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var cues []subtitles.Cue
	var fit subtitles.Fit
	var compare map[string]any
	if synced != nil {
		if cues, err = subtitles.Parse(synced); err != nil {
			writeError(w, http.StatusBadGateway, "Plex's re-timed subtitle has no readable cues")
			return
		}
		// The original stays the draft's raw file: "Reset to auto-alignment" gives ours.
		fit = subtitles.Fit{Ratio: 1, Segments: []subtitles.Segment{}}
		// Without a reference Plex's timing is judged on the characters' names and the film's length (view).
		changed := !slices.Equal(cues, raw)
		compare = map[string]any{"changed": changed}
		if noRef {
			compare["names"], compare["shift_ms"], compare["validated"] = s.plexSyncVerdict(r.Context(), st, lang, streamID, raw, cues, changed)
		} else {
			compare["plex"] = subtitles.Analyze(ref, cues).Score
			ours, _ := subtitles.Align(ref, raw)
			compare["ours"] = subtitles.Analyze(ref, ours).Score
		}
	} else if noRef {
		cues, fit = slices.Clone(raw), subtitles.Fit{Ratio: 1, Segments: []subtitles.Segment{}}
	} else {
		cues, fit = subtitles.Align(ref, raw)
	}
	d := subtitles.Draft{RatingKey: st.item.RatingKey, Lang: lang, Source: source, ReferenceID: refID,
		Reference: ref, Raw: raw, Cues: cues, Fit: fit, RawStreamID: rawStreamID}
	if noRef {
		d.FilmMS = st.filmLength(r.Context())
	}
	if err := s.subtitles.Create(r.Context(), &d); err != nil {
		slog.Error("create subtitle draft", "err", err)
		writeError(w, http.StatusInternalServerError, "could not store the draft")
		return
	}
	v := st.view(d)
	if quotaLeft >= 0 {
		v["downloads_left"] = quotaLeft
	}
	if compare != nil {
		v["plex_sync"] = compare
	}
	writeJSON(w, http.StatusCreated, v)
}

// createBlankDraft starts a draft to write by hand (blank=1): the reference's
// timing with empty lines, filled in the studio; empty ones are never saved.
func (s *Server) createBlankDraft(w http.ResponseWriter, r *http.Request, lang string, refID int) {
	st, ok := s.openStudio(w, r)
	if !ok {
		return
	}
	ref, refID, apiErr := st.readReference(r.Context(), refID, lang)
	if apiErr != nil {
		writeError(w, apiErr.status, apiErr.msg)
		return
	}
	cues := make([]subtitles.Cue, len(ref))
	for i, c := range ref {
		cues[i] = subtitles.Cue{Start: c.Start, End: c.End}
	}
	d := subtitles.Draft{RatingKey: st.item.RatingKey, Lang: lang, Source: "Written by hand", ReferenceID: refID,
		Reference: ref, Raw: cues, Cues: slices.Clone(cues), Fit: subtitles.Fit{Ratio: 1, Segments: []subtitles.Segment{}}}
	if err := s.subtitles.Create(r.Context(), &d); err != nil {
		slog.Error("create subtitle draft", "err", err)
		writeError(w, http.StatusInternalServerError, "could not store the draft")
		return
	}
	writeJSON(w, http.StatusCreated, st.view(d))
}

// draft loads the draft named in the path, answering 404 itself.
func (s *Server) draft(w http.ResponseWriter, r *http.Request) (*studio, subtitles.Draft, bool) {
	st, ok := s.openStudio(w, r)
	if !ok {
		return nil, subtitles.Draft{}, false
	}
	d, err := s.subtitles.Get(r.Context(), st.item.RatingKey, r.PathValue("id"))
	if errors.Is(err, subtitles.ErrDraftNotFound) {
		writeError(w, http.StatusNotFound, "draft not found")
		return nil, d, false
	} else if err != nil {
		slog.Error("read subtitle draft", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the draft")
		return nil, d, false
	}
	if d.ReferenceID == 0 && d.FilmMS == 0 {
		// shortcut: not stored back, so drafts made before film_ms cost one Plex read per request; fine while they are few.
		d.FilmMS = st.filmLength(r.Context())
	}
	return st, d, true
}

func (s *Server) handleGetSubtitleDraft(w http.ResponseWriter, r *http.Request) {
	if st, d, ok := s.draft(w, r); ok {
		writeJSON(w, http.StatusOK, st.view(d))
	}
}

// handleEditSubtitleDraft replaces the draft's cues (the studio edits them
// locally, with undo/redo, and saves the whole list). Body: {"cues": [...]}.
func (s *Server) handleEditSubtitleDraft(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<20)
	var body struct {
		Cues []subtitles.Cue `json:"cues"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Cues == nil || len(body.Cues) > 20000 {
		writeError(w, http.StatusBadRequest, `body must be {"cues": [{"start": ms, "end": ms, "text": "..."}]}`)
		return
	}
	for _, c := range body.Cues {
		if c.Start < 0 || c.End < c.Start || c.End > subtitles.MaxTime || len(c.Text) > 2000 {
			writeError(w, http.StatusBadRequest, "each cue needs 0 ≤ start ≤ end (ms) and at most 2000 bytes of text")
			return
		}
	}
	st, d, ok := s.draft(w, r)
	if !ok {
		return
	}
	d.Cues = body.Cues
	slices.SortStableFunc(d.Cues, func(a, b subtitles.Cue) int { return a.Start - b.Start })
	s.updateDraft(w, r, st, d)
}

// handleAlignSubtitleDraft re-aligns the draft's original file, against
// another reference track if given. Manual edits are replaced.
// Body: {"reference_id": 12} (optional).
func (s *Server) handleAlignSubtitleDraft(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var body struct {
		ReferenceID int `json:"reference_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, `body must be {"reference_id": <stream id>}`)
		return
	}
	st, d, ok := s.draft(w, r)
	if !ok {
		return
	}
	ref, refID, apiErr := st.readReference(r.Context(), cmp.Or(body.ReferenceID, d.ReferenceID), d.Lang)
	if apiErr != nil {
		writeError(w, apiErr.status, apiErr.msg)
		return
	}
	d.Reference, d.ReferenceID = ref, refID
	d.Cues, d.Fit = subtitles.Align(ref, d.Raw)
	s.updateDraft(w, r, st, d)
}

func (s *Server) updateDraft(w http.ResponseWriter, r *http.Request, st *studio, d subtitles.Draft) {
	if err := s.subtitles.Update(r.Context(), &d); err != nil {
		slog.Error("update subtitle draft", "err", err)
		writeError(w, http.StatusInternalServerError, "could not store the draft")
		return
	}
	writeJSON(w, http.StatusOK, st.view(d))
}

func (s *Server) handleDeleteSubtitleDraft(w http.ResponseWriter, r *http.Request) {
	err := s.subtitles.Delete(r.Context(), r.PathValue("key"), r.PathValue("id"))
	if errors.Is(err, subtitles.ErrDraftNotFound) {
		writeError(w, http.StatusNotFound, "draft not found")
		return
	} else if err != nil {
		slog.Error("delete subtitle draft", "err", err)
		writeError(w, http.StatusInternalServerError, "could not delete the draft")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

var unsafeName = regexp.MustCompile(`[^\pL\pN _'()&,!-]+`)

// subtitleName is the file name sent to Plex, which takes the last tag before
// ".srt" as the language: the flags go in the name ("The Matrix (forced,
// SDH).fr.srt"), since a ".sdh" tag would read as Southern Kurdish (#128).
func subtitleName(title, lang string, forced, sdh, aiMade bool) string {
	name := cmp.Or(strings.TrimSpace(unsafeName.ReplaceAllString(title, " ")), "Subtitle")
	var flags []string
	if forced {
		flags = append(flags, "forced")
	}
	if sdh {
		flags = append(flags, "SDH")
	}
	if aiMade {
		flags = append(flags, "AI")
	}
	if len(flags) > 0 {
		name += " (" + strings.Join(flags, ", ") + ")"
	}
	return name + "." + lang + ".srt"
}

// fileTitle names the subtitle file: the title, or "Show S01E05" for an episode.
func (st *studio) fileTitle() string {
	if st.item.Type == "episode" && st.item.Show != nil {
		return fmt.Sprintf("%s S%02dE%02d", st.item.Show.Title, st.item.SeasonIndex, st.item.EpisodeIndex)
	}
	return st.item.Title
}

// handleSubtitleFile downloads the draft as SRT.
func (s *Server) handleSubtitleFile(w http.ResponseWriter, r *http.Request) {
	st, d, ok := s.draft(w, r)
	if !ok {
		return
	}
	name := subtitleName(st.fileTitle(), d.Lang, false, false, aiDraftSource(d.Source))
	w.Header().Set("Content-Type", "application/x-subrip; charset=utf-8")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	_, _ = w.Write(subtitles.FormatSRT(d.Cues))
}

// handleSaveSubtitle uploads the draft to Plex. Plex selects the new stream;
// the previous selection is restored unless "select" is true. A draft below
// the sync threshold needs "override".
// Body: {"forced": false, "hearing_impaired": false, "select": false, "override": false}.
func (s *Server) handleSaveSubtitle(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var body struct {
		Forced          bool `json:"forced"`
		HearingImpaired bool `json:"hearing_impaired"`
		Select          bool `json:"select"`
		Override        bool `json:"override"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, `body must be {"forced", "hearing_impaired", "select", "override": true|false}`)
		return
	}
	st, d, ok := s.draft(w, r)
	if !ok {
		return
	}
	if len(d.Cues) == 0 {
		writeError(w, http.StatusBadRequest, "the draft has no cues")
		return
	}
	if d.ReferenceID == 0 {
		if lc := subtitles.CheckLength(d.Cues, d.FilmMS); !lc.OK && !body.Override {
			writeError(w, http.StatusConflict, "length check failed: "+lc.Reason+": confirm to save anyway")
			return
		}
	} else if rep := subtitles.Analyze(d.Reference, d.Cues); rep.Score < st.threshold && !body.Override {
		writeError(w, http.StatusConflict, "sync quality "+strconv.Itoa(rep.Score)+" % is below "+strconv.Itoa(st.threshold)+" %: confirm to save anyway")
		return
	}
	name := subtitleName(st.fileTitle(), d.Lang, body.Forced, body.HearingImpaired, aiDraftSource(d.Source))
	s.writeToPlex(w, r, func(pms *plex.PMS) error {
		return s.uploadDraft(r.Context(), pms, st, &d, name, body.Select, subtitles.WrittenByYou, d.AIScore)
	})
}

// uploadDraft uploads the draft to Plex as the item's own track named name,
// puts Plex's subtitle selection back unless sel, marks the draft saved and
// measures the sync again. Shared by the save route and Download with AI checks (#94).
func (s *Server) uploadDraft(ctx context.Context, pms *plex.PMS, st *studio, d *subtitles.Draft, name string, sel bool, by string, aiScore int) error {
	before, err := pms.Item(ctx, d.RatingKey)
	if err != nil {
		return err
	}
	// Every part, even one without subtitles: Plex may attach the upload there.
	prev, known := map[int]int{}, map[int]bool{}
	for _, m := range before.Media {
		for _, p := range m.Part {
			prev[p.ID] = 0
		}
	}
	for _, x := range subtitleStreams(before) {
		known[x.ID] = true
		if x.Selected {
			prev[x.PartID] = x.ID
		}
	}
	if err := pms.UploadSubtitle(ctx, d.RatingKey, name, subtitles.FormatSRT(d.Cues)); err != nil {
		return err
	}
	// Uploaded: from here on failures are logged, not reported as a refusal
	// (a retry would upload a second copy).
	if !sel {
		for part, id := range prev {
			if err := pms.SelectSubtitle(ctx, part, id); err != nil {
				slog.Warn("restore subtitle selection", "item", d.RatingKey, "part", part, "err", err)
			}
		}
	}
	newID := 0
	var streams []subtitleStream
	if after, err := pms.Item(ctx, d.RatingKey); err != nil {
		slog.Warn("re-read item after subtitle upload", "item", d.RatingKey, "err", err)
	} else {
		streams = subtitleStreams(after)
		for _, x := range streams {
			if !known[x.ID] && newID == 0 {
				newID = x.ID
			}
		}
	}
	if err := s.subtitles.MarkSaved(ctx, d, newID, by, aiScore); err != nil {
		slog.Error("mark subtitle draft saved", "err", err)
	}
	s.remeasureSync(ctx, st, streams)
	return nil
}

// handleKeepSubtitle marks a track written without a review (Download with
// AI checks) as checked by you (#100). Local only: nothing is sent to Plex.
func (s *Server) handleKeepSubtitle(w http.ResponseWriter, r *http.Request) {
	st, d, ok := s.draft(w, r)
	if !ok {
		return
	}
	if d.SavedAt == "" {
		writeError(w, http.StatusConflict, "this draft was not written to Plex")
		return
	}
	if err := s.subtitles.MarkChecked(r.Context(), &d); err != nil {
		slog.Error("mark subtitle checked", "err", err)
		writeError(w, http.StatusInternalServerError, "could not store it")
		return
	}
	writeJSON(w, http.StatusOK, st.view(d))
}

// remeasureSync measures the sync again after the item's subtitles changed
// (only reads). If that can't be done now (streams nil: the item could not be
// re-read), the stale check is dropped (the item shows as not measured).
func (s *Server) remeasureSync(ctx context.Context, st *studio, streams []subtitleStream) {
	key := st.item.RatingKey
	if c, apiErr := s.measureSync(ctx, st, streams); streams != nil && apiErr == nil && c.Status != subtitles.SyncError {
		if err := s.subtitles.SaveSync(ctx, key, &c); err != nil {
			slog.Error("save subtitle sync check", "err", err)
		}
	} else if err := s.subtitles.ForgetSync(ctx, key); err != nil {
		slog.Error("forget subtitle sync check", "err", err)
	}
}

// handleDeleteSubtitleStream deletes one of the item's external subtitle
// tracks from Plex (DELETE /library/streams/{id}), on an explicit click.
// Embedded tracks are part of the media file and are refused.
func (s *Server) handleDeleteSubtitleStream(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "stream id must be a number")
		return
	}
	st, ok := s.openStudio(w, r)
	if !ok {
		return
	}
	streams, err := st.streams(r.Context())
	if err != nil {
		slog.Warn("subtitle streams", "item", st.item.RatingKey, "err", err)
		writeError(w, http.StatusBadGateway, "could not read the item from Plex")
		return
	}
	i := slices.IndexFunc(streams, func(x subtitleStream) bool { return x.ID == id })
	if i < 0 {
		writeError(w, http.StatusNotFound, "not one of this item's subtitle tracks")
		return
	}
	if streams[i].Kind != "external" {
		writeError(w, http.StatusBadRequest, "only external subtitles can be deleted: an embedded track is part of the media file")
		return
	}
	s.writeToPlex(w, r, func(pms *plex.PMS) error {
		ctx := r.Context()
		if err := pms.DeleteStream(ctx, id); err != nil {
			slog.Warn("delete subtitle stream", "item", st.item.RatingKey, "stream", id, "err", err)
			return deleteStreamError(err)
		}
		after, err := st.streams(ctx)
		if err != nil {
			slog.Warn("re-read item after subtitle delete", "item", st.item.RatingKey, "err", err)
		}
		s.remeasureSync(ctx, st, after)
		return nil
	})
}

// deleteStreamError explains why Plex would not delete a subtitle: it only
// deletes them with "Allow media deletion" on (403 otherwise), and a .srt next
// to the media file also needs write access to its folder (500 otherwise).
func deleteStreamError(err error) error {
	var he *plex.HTTPError
	switch {
	case errors.Is(err, plex.ErrUnauthorized):
		return &apiError{http.StatusConflict, `Plex only deletes subtitles when "Allow media deletion" is on: turn it on in Plex (Settings › Library), then try again`}
	case errors.As(err, &he) && he.Status >= 500:
		return &apiError{http.StatusBadGateway, `Plex could not delete this subtitle. A .srt file next to the media file needs "Allow media deletion" on in Plex and write access to its folder: otherwise delete the file on disk, then scan the library`}
	}
	return err
}

// handleSubtitleScores scores each external subtitle in ?lang= against the
// reference (?reference=, default the preferred one), as is: the studio's
// chips show it. It only reads; 409 when there is no readable reference.
func (s *Server) handleSubtitleScores(w http.ResponseWriter, r *http.Request) {
	st, ok := s.openStudio(w, r)
	if !ok {
		return
	}
	lang := cmp.Or(r.URL.Query().Get("lang"), st.item.TargetLanguage)
	refID, err := strconv.Atoi(cmp.Or(r.URL.Query().Get("reference"), "0"))
	if !langParam.MatchString(lang) || err != nil {
		writeError(w, http.StatusBadRequest, "lang must be a two-letter language code, reference a stream id")
		return
	}
	ctx := r.Context()
	streams, err := st.streams(ctx)
	if err != nil {
		slog.Warn("subtitle streams", "item", st.item.RatingKey, "err", err)
		writeError(w, http.StatusBadGateway, "could not read the item from Plex")
		return
	}
	if refID == 0 {
		refID = st.pickRef(streams, lang)
	}
	if refID == 0 {
		writeError(w, errNoReference.status, errNoReference.msg)
		return
	}
	refData, apiErr := st.readTrackOf(ctx, streams, refID)
	if apiErr != nil {
		writeError(w, apiErr.status, apiErr.msg)
		return
	}
	ref, err := subtitles.Parse(refData)
	if err != nil {
		writeError(w, http.StatusBadGateway, "the reference subtitle has no readable cues")
		return
	}
	scores, drifts := map[string]int{}, map[string]trackDrift{}
	for _, x := range streams {
		if x.Kind != "external" || x.Language != lang {
			continue
		}
		data, apiErr := st.readTrackOf(ctx, streams, x.ID)
		if apiErr != nil {
			continue // left out: the studio shows "—"
		}
		if cand, err := subtitles.Parse(data); err == nil {
			id := strconv.Itoa(x.ID)
			aligned, fit := subtitles.Align(ref, cand)
			scores[id] = subtitles.Analyze(ref, cand).Score
			drifts[id] = trackDrift{Aligned: subtitles.Analyze(ref, aligned).Score, Points: fit.Drift(cand)}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"reference_id": refID, "scores": scores, "drift": drifts})
}

// trackDrift is how late a track is over the film, and the score it would have
// once re-timed.
type trackDrift struct {
	Aligned int                    `json:"aligned"`
	Points  []subtitles.DriftPoint `json:"points"`
}

// handleSubtitleLines returns the lines of one of the item's text tracks, to read them.
func (s *Server) handleSubtitleLines(w http.ResponseWriter, r *http.Request) {
	st, ok := s.openStudio(w, r)
	if !ok {
		return
	}
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "not a subtitle track id")
		return
	}
	data, apiErr := st.readTrack(r.Context(), id)
	if apiErr != nil {
		writeError(w, apiErr.status, apiErr.msg)
		return
	}
	cues, err := subtitles.Parse(data)
	if err != nil {
		writeError(w, http.StatusBadGateway, "the subtitle has no readable lines")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cues": cues})
}

// handleSubtitleOverview lists every movie and episode with whether it has a subtitle in
// its library's language and the last sync check of that subtitle.
func (s *Server) handleSubtitleOverview(w http.ResponseWriter, r *http.Request) {
	rows, threshold, err := s.subtitleOverview(r.Context())
	if err != nil {
		slog.Error("subtitle overview", "err", err)
		writeError(w, http.StatusInternalServerError, "could not list the items")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": rows, "threshold": threshold, "measuring": s.recheck.measuring()})
}

// handleCheckSubtitleSync scores a movie's or an episode's external target-language subtitle
// against its reference track, as is and after auto-alignment, and stores
// the result. Forced tracks are skipped (they cover little speech by design);
// the selected track is preferred, else the newest. A full embedded target-language track
// counts as 100 % without a read. It only reads from Plex.
func (s *Server) handleCheckSubtitleSync(w http.ResponseWriter, r *http.Request) {
	st, ok := s.openStudio(w, r)
	if !ok {
		return
	}
	if (st.item.Type != "movie" && st.item.Type != "episode") || st.item.TargetLanguage == "" {
		writeError(w, http.StatusBadRequest, "only movies and episodes in a library with a target language are checked")
		return
	}
	ctx := r.Context()
	streams, err := st.streams(ctx)
	if err != nil {
		slog.Warn("subtitle streams", "item", st.item.RatingKey, "err", err)
		writeError(w, http.StatusBadGateway, "could not read the item from Plex")
		return
	}
	c, apiErr := s.measureSync(ctx, st, streams)
	if apiErr != nil && apiErr.status == http.StatusConflict {
		writeError(w, apiErr.status, apiErr.msg) // a whole-file read is running: nothing to store yet
		return
	}
	if err := s.subtitles.SaveSync(ctx, st.item.RatingKey, &c); err != nil {
		slog.Error("save subtitle sync check", "err", err)
		writeError(w, http.StatusInternalServerError, "could not store the check")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"check": c})
}

// measureSync measures the sync of the target-language subtitle among streams
// (see handleCheckSubtitleSync). A 409 apiError means a whole-file read of an
// embedded reference is running: the check is not final.
func (s *Server) measureSync(ctx context.Context, st *studio, streams []subtitleStream) (subtitles.SyncCheck, *apiError) {
	c := subtitles.SyncCheck{Lang: st.item.TargetLanguage, Status: subtitles.SyncMissing}
	var target *subtitleStream
	for i, x := range streams {
		if x.Language != c.Lang {
			continue
		}
		if c.Status == subtitles.SyncMissing {
			c.Status = subtitles.SyncNotExternal
		}
		if !x.Forced && x.Kind != "external" && c.Fit == "" {
			c = subtitles.EmbeddedCheck(c.Lang, x.ID, x.Title)
		}
		// The selected track first (Plex plays it), else the newest (a just-saved fix).
		if x.Kind == "external" && !x.Forced && (target == nil || (x.Selected && !target.Selected) ||
			(x.Selected == target.Selected && x.ID > target.ID)) {
			target = &streams[i]
		}
	}
	if c.Fit == subtitles.FitEmbedded {
		target = nil
	}
	if c.Status == subtitles.SyncMissing { // can a new subtitle be timed?
		c.Fit = subtitles.FitNoReference
		ref := st.pickRef(streams, c.Lang)
		for _, x := range streams {
			if ref != 0 && x.ID == ref {
				c.ReferenceID, c.ReferenceLang, c.ReferenceKind, c.ReferenceCodec, c.Fit = x.ID, x.Language, x.Kind, x.Codec, ""
			}
		}
	}
	if target != nil {
		c.StreamID, c.StreamTitle = target.ID, target.Title
		c.Status = subtitles.SyncNoReference
		if c.ReferenceID = st.pickRef(streams, c.Lang); c.ReferenceID != 0 {
			for _, x := range streams {
				if x.ID == c.ReferenceID {
					c.ReferenceLang, c.ReferenceKind, c.ReferenceCodec = x.Language, x.Kind, x.Codec
				}
			}
			return c, s.scoreSync(ctx, st, streams, &c)
		}
	}
	return c, nil
}

func (s *Server) scoreSync(ctx context.Context, st *studio, streams []subtitleStream, c *subtitles.SyncCheck) *apiError {
	c.Status = subtitles.SyncError
	refData, apiErr := st.readTrackOf(ctx, streams, c.ReferenceID)
	if apiErr != nil {
		return apiErr
	}
	data, apiErr := st.readTrackOf(ctx, streams, c.StreamID)
	if apiErr != nil {
		return apiErr
	}
	ref, err1 := subtitles.Parse(refData)
	cand, err2 := subtitles.Parse(data)
	if err1 != nil || err2 != nil {
		return nil
	}
	aligned, fit := subtitles.Align(ref, cand)
	c.Status, c.Fit = subtitles.SyncChecked, fit.Label()
	c.Score = subtitles.Analyze(ref, cand).Score
	c.AlignedScore = subtitles.Analyze(ref, aligned).Score
	return nil
}

// pickRef is pickReference with the imported track the user chose as the
// item's reference ("Add alongside", #253) tried first.
func (st *studio) pickRef(streams []subtitleStream, target string) int {
	for lang, id := range st.srv.subtitles.Imports().ReferencePrefs(context.Background(), st.item.RatingKey) {
		if lang == target {
			continue
		}
		if i := slices.IndexFunc(streams, func(x subtitleStream) bool { return x.ID == id }); i >= 0 && streams[i].Readable && !streams[i].TimingOnly {
			return id
		}
	}
	return pickReference(streams, st.prefs, target)
}
