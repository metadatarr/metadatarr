package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/metadatarr/metadatarr/internal/opensubtitles"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// Subtitle studio sources (#108): Plex's own subtitle search and
// OpenSubtitles.com. Listing only reads; a download happens only when the
// user picks a candidate (handleCreateSubtitleDraft).

// movieFile is what identifies the item's release: the first part's file
// name, key and size, and the video frame rate.
type movieFile struct {
	release string
	partKey string
	size    int64
	fps     float64
}

func fileOf(m plex.Metadata) movieFile {
	var f movieFile
	for _, media := range m.Media {
		for _, part := range media.Part {
			if f.partKey == "" {
				f.release, f.partKey, f.size = strings.TrimSuffix(path.Base(part.File), path.Ext(part.File)), part.Key, part.Size
			}
			for _, st := range part.Stream {
				if st.StreamType == 1 && f.fps == 0 {
					f.fps = st.FrameRate
				}
			}
		}
	}
	if f.release == "." {
		f.release = ""
	}
	return f
}

// guidIn is guidOf for a stored item's GUIDs.
func guidIn(guids []string, scheme string) string {
	for _, g := range guids {
		if v, ok := strings.CutPrefix(g, scheme+"://"); ok {
			return v
		}
	}
	return ""
}

func guidOf(m plex.Metadata, scheme string) string {
	for _, g := range m.Guids {
		if v, ok := strings.CutPrefix(g.ID, scheme+"://"); ok {
			return v
		}
	}
	return ""
}

// searchPlexSubtitles is Plex's subtitle search, given up after
// plexSearchTimeout: with its quota used up Plex answers very late (#88).
func (s *Server) searchPlexSubtitles(ctx context.Context, st *studio, lang string) ([]subtitles.Candidate, error) {
	ctx, cancel := context.WithTimeout(ctx, s.plexSearchTimeout)
	defer cancel()
	res, err := st.pms.SearchSubtitles(ctx, st.item.RatingKey, lang)
	if err != nil {
		return nil, err
	}
	var cands []subtitles.Candidate
	for _, x := range res {
		if id := cmp.Or(x.Key, x.SourceKey); id != "" {
			cands = append(cands, subtitles.Candidate{Source: subtitles.SourcePlex, ID: id, Release: cmp.Or(x.Title, x.DisplayTitle),
				Provider: x.ProviderTitle, Downloads: int(x.Score), HearingImpaired: x.HearingImpaired})
		}
	}
	return cands, nil
}

// releaseWork is what the release-name check compares candidates with:
// for an episode, its numbers and its show's titles.
func (s *Server) releaseWork(ctx context.Context, st *studio, m plex.Metadata) subtitles.ReleaseWork {
	if m.Type == "episode" {
		w := subtitles.ReleaseWork{Episode: true, Season: m.ParentIndex, Number: m.Index, Title: m.Title}
		if st.item.Show != nil {
			w.ShowTitles = append(w.ShowTitles, st.item.Show.Title)
			if show, err := s.checks.Detail(ctx, st.item.Show.RatingKey); err == nil {
				w.ShowTitles = append(w.ShowTitles, show.Title, show.OriginalTitle, show.SortTitle)
			}
		}
		return w
	}
	return subtitles.ReleaseWork{Title: m.Title, OriginalTitle: m.OriginalTitle, Year: m.Year}
}

// handleSubtitleCandidates lists subtitles to try for ?lang=, from both
// sources, ranked. A failing source is reported in "errors", not fatal.
func (s *Server) handleSubtitleCandidates(w http.ResponseWriter, r *http.Request) {
	st, ok := s.openStudio(w, r)
	if !ok {
		return
	}
	lang := r.URL.Query().Get("lang")
	if !langParam.MatchString(lang) {
		writeError(w, http.StatusBadRequest, "lang must be a two-letter language code")
		return
	}
	ctx := r.Context()
	m, err := st.pms.Item(ctx, st.item.RatingKey)
	if err != nil {
		slog.Warn("subtitle candidates: read item", "item", st.item.RatingKey, "err", err)
		writeError(w, http.StatusBadGateway, "could not read the item from Plex")
		return
	}
	file := fileOf(m)
	cands := []subtitles.Candidate{}
	errs := map[string]string{}
	if q := strings.TrimSpace(r.URL.Query().Get("q")); q != "" {
		s.searchByHand(w, r, st, m, file, lang, q)
		return
	}

	if found, err := s.searchPlexSubtitles(ctx, st, lang); err != nil {
		slog.Warn("plex subtitle search", "item", st.item.RatingKey, "err", err)
		errs[subtitles.SourcePlex] = plexSearchError(err)
	} else {
		cands = append(cands, found...)
	}

	var quota *opensubtitles.Quota
	configured := false
	if s.opensubs != nil {
		c, err := s.opensubs.Client(ctx)
		switch {
		case errors.Is(err, opensubtitles.ErrNoKey):
		case err != nil:
			slog.Error("opensubtitles settings", "err", err)
			errs[subtitles.SourceOpenSubtitles] = "could not read the OpenSubtitles.com settings"
		default:
			configured = true
			found, err := s.searchOpenSubtitles(ctx, st, c, m, file, lang)
			if err != nil {
				slog.Warn("opensubtitles search", "item", st.item.RatingKey, "err", err)
				errs[subtitles.SourceOpenSubtitles] = openSubtitlesError(err)
			} else if quota, err = c.Quota(ctx); err != nil {
				slog.Warn("opensubtitles quota", "err", err)
			}
			cands = append(cands, found...)
		}
	}
	subtitles.CheckReleaseNames(cands, s.releaseWork(ctx, st, m))
	subtitles.Rank(cands, file.release, file.fps)
	writeJSON(w, http.StatusOK, map[string]any{"candidates": cands, "errors": errs, "release": file.release, "fps": file.fps,
		"opensubtitles": configured, "quota": quota})
}

// searchByHand is the candidates list for words the user typed (#174,
// storyboard 13c), with season= and episode= for an episode: OpenSubtitles.com
// only, as Plex's search takes no words. Results naming something else stay
// listed, ranked last.
func (s *Server) searchByHand(w http.ResponseWriter, r *http.Request, st *studio, m plex.Metadata, file movieFile, lang, q string) {
	ctx := r.Context()
	if len(q) > 200 {
		writeError(w, http.StatusBadRequest, "the search is too long")
		return
	}
	season, _ := strconv.Atoi(r.URL.Query().Get("season"))
	episode, _ := strconv.Atoi(r.URL.Query().Get("episode"))
	if season < 0 || season > 999 || episode < 0 || episode > 9999 {
		writeError(w, http.StatusBadRequest, "season and episode must be numbers")
		return
	}
	cands := []subtitles.Candidate{}
	errs := map[string]string{}
	var quota *opensubtitles.Quota
	configured := false
	if s.opensubs != nil {
		c, err := s.opensubs.Client(ctx)
		switch {
		case errors.Is(err, opensubtitles.ErrNoKey):
		case err != nil:
			slog.Error("opensubtitles settings", "err", err)
			errs[subtitles.SourceOpenSubtitles] = "could not read the OpenSubtitles.com settings"
		default:
			configured = true
			subs, err := s.opensubs.Search(ctx, c, opensubtitles.Query{Text: q, Language: lang, Season: season, Episode: episode})
			if err != nil {
				slog.Warn("opensubtitles search by hand", "item", st.item.RatingKey, "err", err)
				errs[subtitles.SourceOpenSubtitles] = openSubtitlesError(err)
			} else if quota, err = c.Quota(ctx); err != nil {
				slog.Warn("opensubtitles quota", "err", err)
			}
			for _, x := range subs {
				cands = append(cands, subtitles.Candidate{Source: subtitles.SourceOpenSubtitles, ID: strconv.FormatInt(x.FileID, 10),
					Release: cmp.Or(x.Release, x.FileName), FileName: x.FileName, FPS: x.FPS, Downloads: x.Downloads,
					HearingImpaired: x.HearingImpaired, MachineMade: x.MachineMade})
			}
		}
	}
	subtitles.CheckReleaseNames(cands, s.releaseWork(ctx, st, m))
	subtitles.Rank(cands, file.release, file.fps)
	writeJSON(w, http.StatusOK, map[string]any{"candidates": cands, "errors": errs, "release": file.release, "fps": file.fps,
		"opensubtitles": configured, "quota": quota, "query": q})
}

// searchOpenSubtitles searches by movie hash (two 64 KB Range reads through
// Plex), IMDb/TMDB id and language.
func (s *Server) searchOpenSubtitles(ctx context.Context, st *studio, c *opensubtitles.Client, m plex.Metadata,
	file movieFile, lang string) ([]subtitles.Candidate, error) {
	q := opensubtitles.Query{IMDbID: guidOf(m, "imdb"), TMDBID: guidOf(m, "tmdb"), Language: lang, Text: cmp.Or(file.release, m.Title)}
	if file.partKey != "" && file.size >= opensubtitles.HashChunk {
		head, err1 := st.pms.ReadRange(ctx, file.partKey, 0, opensubtitles.HashChunk)
		tail, err2 := st.pms.ReadRange(ctx, file.partKey, file.size-opensubtitles.HashChunk, opensubtitles.HashChunk)
		if err := errors.Join(err1, err2); err != nil {
			slog.Warn("movie hash through plex", "item", st.item.RatingKey, "err", err) // search without it
		} else {
			q.MovieHash = opensubtitles.Hash(file.size, head, tail)
		}
	}
	// An episode by its show's ids, with the season and episode numbers:
	// OpenSubtitles files many episodes under the show.
	var pq opensubtitles.Query
	if st.item.Type == "episode" && st.item.Show != nil {
		if show, err := s.checks.Detail(ctx, st.item.Show.RatingKey); err == nil {
			pq = opensubtitles.Query{ParentIMDbID: guidIn(show.GUIDs, "imdb"), ParentTMDBID: guidIn(show.GUIDs, "tmdb"),
				Season: st.item.SeasonIndex, Episode: st.item.EpisodeIndex, Language: lang, MovieHash: q.MovieHash}
		}
	}
	byParent := pq.ParentIMDbID != "" || pq.ParentTMDBID != ""
	byID := q.IMDbID != "" || q.TMDBID != ""
	var subs []opensubtitles.Subtitle
	var err error
	switch {
	case byID:
		if subs, err = s.opensubs.Search(ctx, c, q); err != nil {
			return nil, err
		}
		if len(subs) == 0 && byParent { // nothing under the episode's own ids
			if subs, err = s.opensubs.Search(ctx, c, pq); err != nil {
				return nil, err
			}
		}
	case byParent:
		// An episode without ids of its own (#172): a free-text query on its file
		// name finds the same episode number of any show, so the show's ids come first.
		byID = true
		if subs, err = s.opensubs.Search(ctx, c, pq); err != nil {
			return nil, err
		}
		if len(subs) == 0 {
			byID = false
			if subs, err = s.opensubs.Search(ctx, c, q); err != nil {
				return nil, err
			}
		}
	default:
		if subs, err = s.opensubs.Search(ctx, c, q); err != nil {
			return nil, err
		}
	}
	out := make([]subtitles.Candidate, 0, len(subs))
	for _, x := range subs {
		out = append(out, subtitles.Candidate{Source: subtitles.SourceOpenSubtitles, ID: strconv.FormatInt(x.FileID, 10),
			Release: cmp.Or(x.Release, x.FileName), FileName: x.FileName, HashMatch: x.HashMatch, FPS: x.FPS, Downloads: x.Downloads,
			HearingImpaired: x.HearingImpaired, MachineMade: x.MachineMade, ByID: byID || x.HashMatch})
	}
	return out, nil
}

// plexSearchError says why Plex's subtitle search failed, without the token.
func plexSearchError(err error) string {
	var he *plex.HTTPError
	var syn *json.SyntaxError
	var typ *json.UnmarshalTypeError
	switch {
	case errors.Is(err, plex.ErrUnauthorized):
		return "Plex's subtitle search failed: Plex refused the token"
	case errors.As(err, &he):
		return "Plex's subtitle search failed: Plex answered HTTP " + strconv.Itoa(he.Status)
	case errors.Is(err, context.DeadlineExceeded), os.IsTimeout(err):
		return "Plex's subtitle search failed: Plex did not answer in time"
	case errors.As(err, &syn), errors.As(err, &typ):
		return "Plex's subtitle search failed: Plex's answer could not be read"
	}
	return "Plex's subtitle search failed: could not reach Plex"
}

func openSubtitlesError(err error) string {
	switch {
	case errors.Is(err, opensubtitles.ErrUnauthorized):
		return "OpenSubtitles.com rejected the API key or the login"
	case errors.Is(err, opensubtitles.ErrQuota):
		return "the OpenSubtitles.com daily download quota is used up"
	default:
		return "could not reach OpenSubtitles.com"
	}
}

// selection is a snapshot of an item's subtitle streams: the selected one
// per part (0: none, every part listed) and every known stream id.
type selection struct {
	selected map[int]int
	known    map[int]bool
}

func selectionOf(m plex.Metadata) selection {
	sel := selection{selected: map[int]int{}, known: map[int]bool{}}
	// Every part, even one without subtitles: Plex may attach a new stream there.
	for _, media := range m.Media {
		for _, p := range media.Part {
			sel.selected[p.ID] = 0
		}
	}
	for _, x := range subtitleStreams(m) {
		sel.known[x.ID] = true
		if x.Selected {
			sel.selected[x.PartID] = x.ID
		}
	}
	return sel
}

// restore puts the selection back (Plex selects what it uploads or downloads);
// failures are only logged, the write before it has happened.
func (sel selection) restore(ctx context.Context, pms *plex.PMS, ratingKey string) {
	for part, id := range sel.selected {
		if err := pms.SelectSubtitle(ctx, part, id); err != nil {
			slog.Warn("restore subtitle selection", "item", ratingKey, "part", part, "err", err)
		}
	}
}

// newStream returns the first readable subtitle stream not in the snapshot.
func (sel selection) newStream(m plex.Metadata) *subtitleStream {
	for _, x := range subtitleStreams(m) {
		if !sel.known[x.ID] && x.Readable {
			return &x
		}
	}
	return nil
}

// keepPlexDownload uploads a transient download as the item's own track:
// Plex deletes a transient one as soon as the selection is restored (#71).
// It returns the uploaded stream's id, 0 if the upload failed (the download
// then goes with the restore; the draft keeps its text).
func (s *Server) keepPlexDownload(ctx context.Context, st *studio, sel selection, got subtitleStream, data []byte) int {
	rk := st.item.RatingKey
	name := subtitleName(st.fileTitle(), got.Language, got.Forced, got.HearingImpaired, false)
	if err := st.pms.UploadSubtitle(ctx, rk, name, data); err != nil {
		slog.Warn("upload plex download as own track", "item", rk, "err", err)
		return 0
	}
	m, err := st.pms.Item(ctx, rk)
	if err != nil {
		slog.Warn("re-read item after subtitle upload", "item", rk, "err", err)
		return 0
	}
	for _, x := range subtitleStreams(m) {
		if !sel.known[x.ID] && x.ID != got.ID && !x.transient {
			return x.ID
		}
	}
	return 0
}

// fetchCandidate gets a candidate's file ("plex:<key>" or
// "opensubtitles:<file id>"): the source name for the draft, the stream Plex
// downloaded (0 for OpenSubtitles), and OpenSubtitles' quota left (-1: n/a).
func (s *Server) fetchCandidate(ctx context.Context, st *studio, candidate string) ([]byte, string, int, int, *apiError) {
	source, id, _ := strings.Cut(candidate, ":")
	switch source {
	case subtitles.SourcePlex:
		if id == "" || len(id) > 2048 {
			break
		}
		data, name, streamID, apiErr := s.downloadFromPlex(ctx, st, id, nil)
		return data, name, streamID, -1, apiErr
	case subtitles.SourceOpenSubtitles:
		fileID, err := strconv.ParseInt(id, 10, 64)
		if err != nil || fileID <= 0 || s.opensubs == nil {
			break
		}
		c, err := s.opensubs.Client(ctx)
		if errors.Is(err, opensubtitles.ErrNoKey) {
			return nil, "", 0, -1, &apiError{http.StatusConflict, "OpenSubtitles.com is not configured"}
		} else if err != nil {
			return nil, "", 0, -1, &apiError{http.StatusInternalServerError, "could not read the OpenSubtitles.com settings"}
		}
		data, name, left, err := c.Download(ctx, fileID)
		switch {
		case errors.Is(err, opensubtitles.ErrQuota):
			return nil, "", 0, 0, &apiError{http.StatusTooManyRequests, openSubtitlesError(err)}
		case err != nil:
			slog.Warn("opensubtitles download", "file", fileID, "err", err)
			return nil, "", 0, -1, &apiError{http.StatusBadGateway, openSubtitlesError(err)}
		}
		return data, "OpenSubtitles: " + cmp.Or(name, "file #"+id), 0, left, nil
	}
	return nil, "", 0, -1, &apiError{http.StatusBadRequest, `candidate must be "plex:<key>" or "opensubtitles:<file id>"`}
}

// downloadFromPlex makes Plex download one of its search results (a Plex
// write, on the user's click), waits until the new stream's file can be read
// (Plex lists the stream before it has fetched the file: 404 until then), then
// puts the subtitle selection back. A transient download (#71) is kept as
// the item's own track when keep is nil or says so.
func (s *Server) downloadFromPlex(ctx context.Context, st *studio, key string, keep func([]byte) bool) ([]byte, string, int, *apiError) {
	rk := st.item.RatingKey
	before, err := st.pms.Item(ctx, rk)
	if err != nil {
		slog.Warn("subtitle streams", "item", rk, "err", err)
		return nil, "", 0, &apiError{http.StatusBadGateway, "could not read the item from Plex"}
	}
	sel := selectionOf(before)
	dctx, cancel := context.WithTimeout(ctx, s.plexSearchTimeout)
	err = st.pms.DownloadSubtitle(dctx, rk, key)
	cancel()
	if err != nil {
		slog.Warn("plex subtitle download", "item", rk, "err", err)
		return nil, "", 0, &apiError{http.StatusBadGateway, "Plex could not download the subtitle"}
	}
	// Restored once Plex is done or has failed, also on timeout or cancel.
	defer func() {
		ctx := context.WithoutCancel(ctx)
		sel.restore(ctx, st.pms, rk)
		if err := s.scanner.RefreshItem(ctx, rk); err != nil {
			slog.Warn("refresh item after subtitle download", "item", rk, "err", err)
		}
		if err := s.checks.RecomputeItems(ctx, []string{rk}); err != nil {
			slog.Error("recompute item checks", "item", rk, "err", err)
		}
	}()
	deadline := time.Now().Add(s.plexDownloadWait)
	poll := min(time.Second, s.plexDownloadWait/20)
	var got *subtitleStream
	for {
		if m, err := st.pms.Item(ctx, rk); err != nil {
			slog.Warn("re-read item after subtitle download", "item", rk, "err", err)
		} else if got == nil {
			got = sel.newStream(m)
		} else if !slices.ContainsFunc(subtitleStreams(m), func(x subtitleStream) bool { return x.ID == got.ID }) {
			// Plex drops the stream when its own download fails.
			slog.Warn("downloaded subtitle disappeared", "item", rk, "stream", got.ID)
			return nil, "", 0, &apiError{http.StatusBadGateway, "Plex could not download this subtitle: try another one"}
		}
		if got != nil {
			data, err := st.pms.SubtitleText(ctx, got.ID)
			if err == nil {
				name, id := "Plex search: "+cmp.Or(got.Title, "stream #"+strconv.Itoa(got.ID)), got.ID
				if got.transient && (keep == nil || keep(data)) {
					id = s.keepPlexDownload(ctx, st, sel, *got, data)
				}
				return data, name, id, nil
			}
			slog.Debug("downloaded subtitle not readable yet", "item", rk, "stream", got.ID, "err", err)
		}
		if time.Now().After(deadline) {
			if got == nil {
				// Plex lists the stream only once downloaded and reports no failure: slow or failed look the same.
				return nil, "", 0, &apiError{http.StatusGatewayTimeout,
					"Plex has not added this subtitle yet: its download may have failed. Try another one, or reload later: if Plex adds it, it shows as a chip at the top"}
			}
			return nil, "", 0, &apiError{http.StatusGatewayTimeout,
				"Plex has not finished downloading the subtitle: reload in a moment and open its chip at the top"}
		}
		t := time.NewTimer(poll)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil, "", 0, &apiError{http.StatusGatewayTimeout, "cancelled"}
		case <-t.C:
		}
	}
}
