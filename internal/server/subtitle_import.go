package server

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/metadatarr/metadatarr/internal/checks"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// Importing a season's subtitle files (#253). The files come from the
// browser (several files, a folder or one zip), are matched to the season's
// episodes and kept as a preview. Nothing is sent to Plex before the upload
// route, the user's confirmation (spec §8 "Editing in Plex"); the preview
// only reads from Plex.

const (
	maxImportFiles = 200
	maxImportBytes = 30 << 20
)

var importExts = map[string]bool{".srt": true, ".ass": true, ".ssa": true, ".vtt": true}

type rawImportFile struct {
	name string
	data []byte
}

// importRunning holds the ids of the uploads running in this process.
var importRunning sync.Map

// readImportFiles reads the multipart body: files named "file", or one zip.
func readImportFiles(r *http.Request) (files []rawImportFile, ignored int, err error) {
	r.Body = http.MaxBytesReader(nil, r.Body, maxImportBytes+1<<20)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		return nil, 0, errors.New("send the subtitle files (multipart field \"file\"): at most 200 files and 30 MB")
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	headers := r.MultipartForm.File["file"]
	if len(headers) == 0 {
		return nil, 0, errors.New("send at least one subtitle file or one .zip")
	}
	total := 0
	add := func(name string, data []byte) {
		if len(files) >= maxImportFiles || total+len(data) > maxImportBytes {
			ignored++
			return
		}
		total += len(data)
		files = append(files, rawImportFile{name: name, data: data})
	}
	for _, h := range headers {
		f, err := h.Open()
		if err != nil {
			return nil, 0, errors.New("could not read an uploaded file")
		}
		data, err := io.ReadAll(io.LimitReader(f, maxImportBytes+1))
		_ = f.Close()
		if err != nil || len(data) > maxImportBytes {
			return nil, 0, errors.New("a file is too large (at most 30 MB in one import)")
		}
		ext := strings.ToLower(path.Ext(h.Filename))
		switch {
		case ext == ".zip":
			zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
			if err != nil {
				return nil, 0, errors.New("the zip could not be opened")
			}
			for _, zf := range zr.File {
				base := path.Base(zf.Name)
				if zf.FileInfo().IsDir() || strings.HasPrefix(zf.Name, "__MACOSX/") || strings.HasPrefix(base, ".") || !importExts[strings.ToLower(path.Ext(base))] {
					ignored++
					continue
				}
				if zf.UncompressedSize64 > maxSubtitleFile {
					files = append(files, rawImportFile{name: base})
					continue
				}
				rc, err := zf.Open()
				if err != nil {
					ignored++
					continue
				}
				b, _ := io.ReadAll(io.LimitReader(rc, maxSubtitleFile+1))
				_ = rc.Close()
				add(base, b)
			}
		case importExts[ext]:
			if len(data) > maxSubtitleFile {
				files = append(files, rawImportFile{name: path.Base(h.Filename)})
				continue
			}
			add(path.Base(h.Filename), data)
		default:
			ignored++
		}
	}
	if len(files) == 0 {
		return nil, 0, errors.New("no subtitle file found (.srt, .ass, .ssa or .vtt)")
	}
	return files, ignored, nil
}

// handleCreateImport reads the files, matches them to the show's or season's
// episodes and stores the preview. Read-only for Plex.
func (s *Server) handleCreateImport(w http.ResponseWriter, r *http.Request) {
	scope, ok := s.editableItem(w, r)
	if !ok {
		return
	}
	if scope.Type != "show" && scope.Type != "season" {
		writeError(w, http.StatusBadRequest, "import subtitle files into a show or a season")
		return
	}
	raw, ignored, err := readImportFiles(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	pms, err := s.auth.ServerClient(ctx)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	show := scope
	if scope.Type == "season" {
		if scope.Parent == nil {
			writeError(w, http.StatusConflict, "this season has no show")
			return
		}
		if show, err = s.checks.Detail(ctx, scope.Parent.RatingKey); err != nil {
			writeError(w, http.StatusInternalServerError, "could not read the show")
			return
		}
	}
	d := subtitles.ImportData{ScopeKey: scope.RatingKey, ScopeType: scope.Type, ShowTitle: show.Title, SeasonNo: scope.SeasonIndex,
		Eps: map[string]subtitles.ImportEp{}, Edits: map[string]subtitles.RowEdit{}, Sync: map[string]subtitles.SyncInfo{},
		Results: map[string]subtitles.RowResult{}, Ignored: ignored, TranslateTo: scope.TargetLanguage}
	// The show's regular episodes in order (for absolute numbers) and the targets.
	seasons := slices.Clone(show.Seasons)
	details := map[string]checks.ItemDetail{}
	abs := 0
	type seasonEps struct {
		no  int
		eps []checks.ListItem
		key string
	}
	var list []seasonEps
	for _, it := range seasons {
		sd, err := s.checks.Detail(ctx, it.RatingKey)
		if err != nil {
			continue
		}
		details[it.RatingKey] = sd
		list = append(list, seasonEps{no: sd.SeasonIndex, eps: sd.Episodes, key: it.RatingKey})
	}
	slices.SortFunc(list, func(a, b seasonEps) int { return cmp.Compare(a.no, b.no) })
	for _, se := range list {
		eps := slices.Clone(se.eps)
		slices.SortFunc(eps, func(a, b checks.ListItem) int { return cmp.Compare(a.EpisodeIndex, b.EpisodeIndex) })
		for _, e := range eps {
			ep := subtitles.Ep{Key: e.RatingKey, Season: se.no, Number: e.EpisodeIndex, Title: e.Title}
			if se.no > 0 {
				abs++
				ep.Abs = abs
				d.All = append(d.All, e.RatingKey)
			}
			inScope := scope.Type == "show" && se.no > 0 || scope.Type == "season" && se.key == scope.RatingKey
			if inScope {
				d.Targets = append(d.Targets, e.RatingKey)
			}
			d.Eps[e.RatingKey] = subtitles.ImportEp{Ep: ep, Tracks: []subtitles.ImportTrack{}}
		}
	}
	if len(d.Targets) == 0 {
		writeError(w, http.StatusConflict, "no episode to import subtitles into: scan the library first")
		return
	}
	// What Plex says about the targets: length and tracks. Read-only.
	for _, k := range d.Targets {
		m, err := pms.Item(ctx, k)
		if err != nil {
			slog.Warn("subtitle import: read episode", "item", k, "err", err)
			continue
		}
		e := d.Eps[k]
		for _, x := range m.Media {
			e.DurationMS = max(e.DurationMS, x.Duration)
		}
		for _, x := range subtitleStreams(m) {
			e.Tracks = append(e.Tracks, subtitles.ImportTrack{ID: x.ID, Lang: x.Language, Kind: x.Kind, Title: x.Title, Codec: x.Codec, Readable: x.Readable && !x.TimingOnly})
		}
		d.Eps[k] = e
	}
	for i, f := range raw {
		file := subtitles.ImportFile{ID: fmt.Sprint(i + 1), Name: f.name, Info: subtitles.ParseName(f.name, show.Title)}
		if len(f.data) == 0 {
			file.Err = "empty or over 2 MB"
		} else if cues, err := subtitles.Parse(f.data); err != nil || len(cues) == 0 {
			file.Err = "no readable lines"
		} else {
			file.Cues = cues
			file.TextLang, _ = subtitles.DetectLanguage(cues)
		}
		d.Files = append(d.Files, file)
	}
	infos := make([]subtitles.NameInfo, len(d.Files))
	for i, f := range d.Files {
		infos[i] = f.Info
	}
	subtitles.ResolveBare(infos)
	for i := range d.Files {
		d.Files[i].Info = infos[i]
	}
	d.Numbering = subtitles.SuggestNumbering(infos, importEps(d, d.Targets), scope.Type == "season")
	im, err := s.subtitles.Imports().Create(ctx, d)
	if err != nil {
		slog.Error("create subtitle import", "err", err)
		writeError(w, http.StatusInternalServerError, "could not store the import")
		return
	}
	s.importSync(ctx, im)
	s.writeImport(w, http.StatusCreated, im)
}

func importEps(d subtitles.ImportData, keys []string) []subtitles.Ep {
	out := make([]subtitles.Ep, 0, len(keys))
	for _, k := range keys {
		out = append(out, d.Eps[k].Ep)
	}
	return out
}

// importRow is the matching of one file, as the preview shows it.
type importRow struct {
	File     subtitles.ImportFile
	Key      string
	Reason   string
	Order    bool
	Two      bool
	Lang     string
	Existing []subtitles.ImportTrack
	Action   string
	Status   string // ready | held | conflict | unmatched | skipped | unreadable
	Warnings []string
	Fit      subtitles.LengthCheck
	Sync     *subtitles.SyncInfo
}

// importRows matches the files and applies the user's edits.
func importRows(d subtitles.ImportData) []importRow {
	infos := make([]subtitles.NameInfo, len(d.Files))
	for i, f := range d.Files {
		infos[i] = f.Info
		if f.Err != "" {
			infos[i].Pattern = ""
		}
	}
	targets, all := importEps(d, d.Targets), importEps(d, d.All)
	match := subtitles.MatchFiles(infos, targets, all, d.Numbering, d.ScopeType == "season")
	rows := make([]importRow, len(d.Files))
	used := map[string]int{}
	for i, f := range d.Files {
		a, e := match[i], d.Edits[f.ID]
		row := importRow{File: f, Key: a.Key, Reason: a.Reason, Order: a.Order, Two: a.Two, Warnings: []string{}, Existing: []subtitles.ImportTrack{}}
		switch {
		case f.Err != "":
			row.Status, row.Key, row.Reason = "unreadable", "", f.Err
			rows[i] = row
			continue
		case e.Episode == "skip":
			row.Key, row.Reason = "", "skipped by you"
		case e.Episode != "" && slices.Contains(d.Targets, e.Episode):
			row.Key, row.Reason, row.Order = e.Episode, "chosen by you", false
		}
		row.Lang = cmp.Or(e.Lang, d.Lang, f.Info.Lang, f.TextLang)
		if f.Info.Lang != "" && f.TextLang != "" && f.Info.Lang != f.TextLang {
			row.Warnings = append(row.Warnings, fmt.Sprintf("the name says %s, the text looks like %s", f.Info.Lang, f.TextLang))
		}
		if row.Two {
			row.Warnings = append(row.Warnings, "two episodes in one file: used for the first")
		}
		if row.Order {
			row.Warnings = append(row.Warnings, "matched by the order of the files")
		}
		held := false
		if len(f.Cues) < 20 {
			row.Warnings = append(row.Warnings, "very few lines for an episode")
			held = true
		}
		if row.Key != "" {
			ep := d.Eps[row.Key]
			for _, t := range ep.Tracks {
				if t.Lang == row.Lang && t.Kind != "image" {
					row.Existing = append(row.Existing, t)
				}
			}
			row.Fit = subtitles.CheckLength(f.Cues, ep.DurationMS)
			if !row.Fit.OK {
				row.Warnings = append(row.Warnings, row.Fit.Reason)
				held = true
			}
			if si, ok := d.Sync[f.ID+"|"+row.Key]; ok {
				row.Sync = &si
			}
		}
		row.Action = e.Action
		if row.Action == "" || (len(row.Existing) == 0 && row.Action != "skip") {
			row.Action = "upload"
			if len(row.Existing) > 0 {
				row.Action = "skip"
			}
		}
		if len(row.Existing) > 0 && row.Action == "upload" {
			row.Action = "alongside"
		}
		if row.Action == "replace" && !slices.ContainsFunc(row.Existing, func(t subtitles.ImportTrack) bool { return t.Kind == "external" }) {
			row.Action = "alongside"
		}
		switch {
		case e.Episode == "skip" || row.Action == "skip":
			row.Status = "skipped"
		case row.Key == "":
			row.Status = "unmatched"
		case row.Lang == "":
			row.Status, row.Reason = "held", cmp.Or(row.Reason, "language unknown")
			row.Warnings = append(row.Warnings, "choose the language")
		case held && !e.Checked:
			row.Status = "held"
		default:
			row.Status = "ready"
			used[row.Key]++
		}
		rows[i] = row
	}
	for i := range rows {
		if rows[i].Status == "ready" && used[rows[i].Key] > 1 {
			rows[i].Status = "conflict"
		}
	}
	return rows
}

// importSync scores the matched files against another text track of their
// episode (FR-11), once per file and episode; a fixed offset is kept to be
// applied before the upload. Read-only; bounded in time.
func (s *Server) importSync(ctx context.Context, im *subtitles.Import) {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	d := &im.Data
	type refTrack struct {
		cues    []subtitles.Cue
		against string
	}
	refs := map[string]*refTrack{}
	changed := false
	for _, row := range importRows(*d) {
		if row.Key == "" || row.Lang == "" || row.Status == "skipped" || ctx.Err() != nil {
			continue
		}
		ck := row.File.ID + "|" + row.Key
		if _, done := d.Sync[ck]; done {
			continue
		}
		ref, seen := refs[row.Key]
		if !seen {
			refs[row.Key] = nil
			det, err := s.checks.Detail(ctx, row.Key)
			if err != nil {
				continue
			}
			st, err := s.newStudio(ctx, det)
			if err != nil {
				continue
			}
			st.noWholeFile = true
			streams, err := st.streams(ctx)
			if err != nil {
				continue
			}
			id := pickReference(streams, st.prefs, row.Lang)
			if id == 0 {
				continue
			}
			data, apiErr := st.readTrackOf(ctx, streams, id)
			if apiErr != nil {
				continue
			}
			cues, err := subtitles.Parse(data)
			if err != nil || len(cues) == 0 {
				continue
			}
			i := slices.IndexFunc(streams, func(x subtitleStream) bool { return x.ID == id })
			ref = &refTrack{cues: cues, against: strings.TrimSpace(strings.ToUpper(streams[i].Language) + " · " + cmp.Or(streams[i].Title, streams[i].Codec))}
			refs[row.Key] = ref
		}
		if ref == nil {
			continue
		}
		raw := subtitles.Analyze(ref.cues, row.File.Cues).Score
		aligned, fit := subtitles.Align(ref.cues, row.File.Cues)
		si := subtitles.SyncInfo{Score: raw, Against: ref.against}
		if len(fit.Segments) == 1 && fit.Ratio == 1 && fit.Segments[0].Offset != 0 {
			if sc := subtitles.Analyze(ref.cues, aligned).Score; sc > raw {
				si.Score, si.OffsetMS = sc, fit.Segments[0].Offset
			}
		}
		d.Sync[ck] = si
		changed = true
	}
	if changed {
		if err := s.subtitles.Imports().Save(context.WithoutCancel(ctx), im); err != nil {
			slog.Warn("save subtitle import", "err", err)
		}
	}
}

// importView is the JSON the dialog shows.
func (s *Server) importView(im *subtitles.Import) map[string]any {
	d := im.Data
	rows := importRows(d)
	count := map[string]int{}
	langs := map[string]int{}
	views := make([]map[string]any, len(rows))
	for i, r := range rows {
		count[r.Status]++
		if r.Lang != "" {
			langs[r.Lang]++
		}
		ep := d.Eps[r.Key]
		var actions []string
		switch {
		case r.Status == "unreadable" || r.Key == "":
			actions = []string{}
		case len(r.Existing) > 0:
			actions = []string{"skip", "alongside"}
			if slices.ContainsFunc(r.Existing, func(t subtitles.ImportTrack) bool { return t.Kind == "external" }) {
				actions = append(actions, "replace")
			}
		default:
			actions = []string{"upload", "skip"}
		}
		views[i] = map[string]any{
			"id": r.File.ID, "name": r.File.Name, "cues": len(r.File.Cues), "episode": r.Key, "code": ep.Code(), "title": ep.Title,
			"reason": r.Reason, "lang": r.Lang, "name_lang": r.File.Info.Lang, "text_lang": r.File.TextLang, "status": r.Status,
			"warnings": r.Warnings, "action": r.Action, "actions": actions, "existing": r.Existing, "sync": r.Sync,
			"checked": d.Edits[r.File.ID].Checked, "result": d.Results[r.File.ID],
			"fit": map[string]any{"last_end": r.Fit.LastEnd, "film": r.Fit.Film, "ok": r.Fit.OK},
		}
	}
	eps := make([]map[string]any, 0, len(d.Targets))
	for _, k := range d.Targets {
		e := d.Eps[k]
		eps = append(eps, map[string]any{"key": k, "code": e.Code(), "title": e.Title})
	}
	lang := d.Lang
	best, bestN := "", 0
	for l, n := range langs {
		if n > bestN {
			best, bestN = l, n
		}
	}
	var results struct{ uploaded, failed, skipped int }
	var translate []map[string]any
	for i, r := range rows {
		switch d.Results[r.File.ID].Status {
		case "uploaded":
			results.uploaded++
			translate = append(translate, map[string]any{"rating_key": r.Key, "lang": d.TranslateTo, "label": d.Eps[r.Key].Code(), "idx": i})
		case "failed":
			results.failed++
		}
	}
	results.skipped = count["skipped"] + count["held"] + count["unmatched"] + count["unreadable"] + count["conflict"]
	return map[string]any{
		"id": im.ID, "state": im.State, "scope": d.ScopeType, "show_title": d.ShowTitle, "season": d.SeasonNo,
		"numbering": d.Numbering, "language": lang, "detected_lang": best, "detected_in": bestN, "files": len(rows), "ignored": d.Ignored,
		"rows": views, "episodes": eps, "counts": count,
		"can_upload": im.State == subtitles.ImportPreview && count["ready"] > 0 && count["conflict"] == 0 || im.State == subtitles.ImportDone && results.failed > 0,
		"uploaded":   results.uploaded, "failed": results.failed, "skipped": results.skipped,
		"translate_to": d.TranslateTo, "translate_items": translate, "episode_count": len(d.Targets),
	}
}

func (s *Server) writeImport(w http.ResponseWriter, status int, im *subtitles.Import) {
	writeJSON(w, status, s.importView(im))
}

func (s *Server) loadImport(w http.ResponseWriter, r *http.Request) (*subtitles.Import, bool) {
	im, err := s.subtitles.Imports().Get(r.Context(), r.PathValue("id"))
	if errors.Is(err, subtitles.ErrImportNotFound) {
		writeError(w, http.StatusNotFound, "this import is gone (kept for 24 hours): choose the files again")
		return nil, false
	} else if err != nil {
		slog.Error("read subtitle import", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the import")
		return nil, false
	}
	if _, running := importRunning.Load(im.ID); im.State == subtitles.ImportUploading && !running {
		// The upload may have ended since the read: only one that is still stored
		// as uploading was interrupted.
		if im, err = s.subtitles.Imports().Get(r.Context(), im.ID); err != nil {
			slog.Error("read subtitle import", "err", err)
			writeError(w, http.StatusInternalServerError, "could not read the import")
			return nil, false
		}
		if im.State != subtitles.ImportUploading {
			return im, true
		}
		im.State = subtitles.ImportDone // a restart interrupted it
		for id, res := range im.Data.Results {
			if res.Status == "pending" {
				res.Status, res.Error = "failed", "interrupted by a restart: retry"
				im.Data.Results[id] = res
			}
		}
		_ = s.subtitles.Imports().Save(r.Context(), im)
	}
	return im, true
}

func (s *Server) handleGetImport(w http.ResponseWriter, r *http.Request) {
	if im, ok := s.loadImport(w, r); ok {
		s.writeImport(w, http.StatusOK, im)
	}
}

func (s *Server) handleDeleteImport(w http.ResponseWriter, r *http.Request) {
	if _, running := importRunning.Load(r.PathValue("id")); running {
		writeError(w, http.StatusConflict, "the upload is running")
		return
	}
	_ = s.subtitles.Imports().Delete(r.Context(), r.PathValue("id"))
	w.WriteHeader(http.StatusNoContent)
}

// handlePatchImport changes the numbering, the language and the rows' choices,
// then answers with the rows matched and checked again.
func (s *Server) handlePatchImport(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	var body struct {
		Numbering *string `json:"numbering"`
		Language  *string `json:"language"`
		Rows      map[string]struct {
			Episode *string `json:"episode"`
			Action  *string `json:"action"`
			Lang    *string `json:"lang"`
			Checked *bool   `json:"checked"`
		} `json:"rows"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, `body must be {"numbering", "language", "rows": {id: {"episode", "action", "lang", "checked"}}}`)
		return
	}
	im, ok := s.loadImport(w, r)
	if !ok {
		return
	}
	if im.State != subtitles.ImportPreview {
		writeError(w, http.StatusConflict, "the upload already started")
		return
	}
	d := &im.Data
	if body.Numbering != nil {
		if !slices.Contains([]string{subtitles.NumberEpisode, subtitles.NumberAbsolute, subtitles.NumberOrder}, *body.Numbering) {
			writeError(w, http.StatusBadRequest, "numbering is episode, absolute or order")
			return
		}
		d.Numbering = *body.Numbering
		d.Edits = map[string]subtitles.RowEdit{} // another numbering starts the matching over
	}
	if body.Language != nil {
		if *body.Language != "" && !langParam.MatchString(*body.Language) {
			writeError(w, http.StatusBadRequest, "language is two letters, or empty")
			return
		}
		d.Lang = *body.Language
		for id, e := range d.Edits {
			e.Lang = ""
			d.Edits[id] = e
		}
	}
	for id, p := range body.Rows {
		if !slices.ContainsFunc(d.Files, func(f subtitles.ImportFile) bool { return f.ID == id }) {
			writeError(w, http.StatusBadRequest, "unknown file "+id)
			return
		}
		e := d.Edits[id]
		if p.Episode != nil {
			if *p.Episode != "" && *p.Episode != "skip" && !slices.Contains(d.Targets, *p.Episode) {
				writeError(w, http.StatusBadRequest, "not an episode of this import")
				return
			}
			e.Episode = *p.Episode
		}
		if p.Action != nil {
			if !slices.Contains([]string{"", "skip", "upload", "alongside", "replace"}, *p.Action) {
				writeError(w, http.StatusBadRequest, "action is skip, upload, alongside or replace")
				return
			}
			e.Action = *p.Action
		}
		if p.Lang != nil {
			if *p.Lang != "" && !langParam.MatchString(*p.Lang) {
				writeError(w, http.StatusBadRequest, "lang is two letters, or empty")
				return
			}
			e.Lang = *p.Lang
		}
		if p.Checked != nil {
			e.Checked = *p.Checked
		}
		d.Edits[id] = e
	}
	if err := s.subtitles.Imports().Save(r.Context(), im); err != nil {
		writeError(w, http.StatusInternalServerError, "could not store the import")
		return
	}
	s.importSync(r.Context(), im)
	s.writeImport(w, http.StatusOK, im)
}

// handleUploadImport starts the upload of the ready rows: the user's
// confirmation to write to Plex. Rows already uploaded are never sent twice.
func (s *Server) handleUploadImport(w http.ResponseWriter, r *http.Request) {
	im, ok := s.loadImport(w, r)
	if !ok {
		return
	}
	if im.State == subtitles.ImportUploading {
		writeError(w, http.StatusConflict, "the upload is already running")
		return
	}
	rows := importRows(im.Data)
	var todo []importRow
	for _, row := range rows {
		if row.Status == "conflict" {
			writeError(w, http.StatusConflict, "two files are on the same episode: fix or skip one")
			return
		}
		if row.Status == "ready" && im.Data.Results[row.File.ID].Status != "uploaded" {
			todo = append(todo, row)
		}
	}
	if len(todo) == 0 {
		writeError(w, http.StatusConflict, "nothing to upload")
		return
	}
	if _, err := s.auth.ServerClient(r.Context()); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	for _, row := range todo {
		im.Data.Results[row.File.ID] = subtitles.RowResult{Status: "pending"}
	}
	im.State = subtitles.ImportUploading
	importRunning.Store(im.ID, true) // before the state is stored: see loadImport
	if err := s.subtitles.Imports().Save(r.Context(), im); err != nil {
		importRunning.Delete(im.ID)
		writeError(w, http.StatusInternalServerError, "could not store the import")
		return
	}
	view := s.importView(im) // built first: the upload changes im
	s.bg.Go(func() { s.runImport(s.bg.Context(), im, todo) })
	writeJSON(w, http.StatusAccepted, view)
}

// runImport uploads the rows one episode at a time: each file becomes a draft
// (kept with its file name) uploaded through uploadDraft, which puts Plex's
// subtitle selection back.
func (s *Server) runImport(ctx context.Context, im *subtitles.Import, todo []importRow) {
	defer importRunning.Delete(im.ID)
	store := s.subtitles.Imports()
	slices.SortStableFunc(todo, func(a, b importRow) int { return cmp.Compare(im.Data.Eps[a.Key].Abs, im.Data.Eps[b.Key].Abs) })
	for _, row := range todo {
		res := subtitles.RowResult{Status: "uploaded"}
		if err := s.importOne(ctx, im, row, &res); err != nil {
			slog.Warn("subtitle import: upload", "item", row.Key, "file", row.File.Name, "err", err)
			res = subtitles.RowResult{Status: "failed", Error: cmp.Or(errMessage(err), "Plex refused the upload")}
		}
		im.Data.Results[row.File.ID] = res
		_ = store.Save(context.WithoutCancel(ctx), im)
	}
	im.State = subtitles.ImportDone
	_ = store.Save(context.WithoutCancel(ctx), im)
}

func errMessage(err error) string {
	if ae, ok := errors.AsType[*apiError](err); ok {
		return ae.msg
	}
	return ""
}

func (s *Server) importOne(ctx context.Context, im *subtitles.Import, row importRow, res *subtitles.RowResult) error {
	det, err := s.checks.Detail(ctx, row.Key)
	if err != nil {
		return err
	}
	st, err := s.newStudio(ctx, det)
	if err != nil {
		return err
	}
	cues := slices.Clone(row.File.Cues)
	if row.Sync != nil && row.Sync.OffsetMS != 0 {
		for i := range cues {
			cues[i].Start, cues[i].End = max(0, cues[i].Start+row.Sync.OffsetMS), max(0, cues[i].End+row.Sync.OffsetMS)
		}
	}
	if len(cues) == 0 {
		return &apiError{http.StatusBadRequest, "the file has no lines"}
	}
	d := subtitles.Draft{RatingKey: row.Key, Lang: row.Lang, Source: "Imported · " + row.File.Name, Reference: []subtitles.Cue{},
		Raw: row.File.Cues, Cues: cues, Fit: subtitles.Fit{Ratio: 1, Segments: []subtitles.Segment{}}, FilmMS: im.Data.Eps[row.Key].DurationMS}
	if err := s.subtitles.Create(ctx, &d); err != nil {
		return err
	}
	name := subtitleName(st.fileTitle(), row.Lang, false, false, false)
	if err := s.uploadDraft(ctx, st.pms, st, &d, name, false, subtitles.WrittenByYou, -1); err != nil {
		return err
	}
	res.StreamID = d.PlexStreamID
	switch row.Action {
	case "alongside":
		if d.PlexStreamID != 0 {
			if err := s.subtitles.Imports().SetReferencePref(ctx, row.Key, row.Lang, d.PlexStreamID); err != nil {
				slog.Warn("subtitle import: reference preference", "item", row.Key, "err", err)
			}
		}
	case "replace":
		for _, t := range row.Existing {
			if t.Kind == "external" {
				if err := st.pms.DeleteStream(ctx, t.ID); err != nil {
					res.Error = "uploaded, but the old track could not be deleted: " + errMessage(deleteStreamError(err))
				}
			}
		}
	}
	if err := s.scanner.RefreshItem(ctx, row.Key); err != nil {
		slog.Warn("subtitle import: refresh item", "item", row.Key, "err", err)
	}
	if err := s.checks.RecomputeItems(ctx, []string{row.Key}); err != nil {
		slog.Error("recompute item checks", "item", row.Key, "err", err)
	}
	return nil
}
