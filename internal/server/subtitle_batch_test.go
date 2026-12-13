package server

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/opensubtitles/opensubtitlestest"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/plex/plextest"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

type batchResponse struct {
	Batch     subtitles.Batch `json:"batch"`
	Threshold int             `json:"threshold"`
}

// waitBatch polls the batch until it is no longer running.
func (e *testEnv) waitBatch() batchResponse {
	e.t.Helper()
	var b batchResponse
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		e.do(http.MethodGet, "/api/subtitles/batch", "").decode(e.t, &b)
		if b.Batch.State != subtitles.BatchRunning {
			return b
		}
	}
	e.t.Fatalf("batch still running: %+v", b)
	return b
}

func batchItem(t *testing.T, b batchResponse, key string) subtitles.BatchItem {
	t.Helper()
	for _, it := range b.Batch.Items {
		if it.RatingKey == key {
			return it
		}
	}
	t.Fatalf("no batch item %s in %+v", key, b.Batch.Items)
	return subtitles.BatchItem{}
}

func TestSubtitleBatch(t *testing.T) {
	t.Parallel()
	e := configured(t)
	ref := string(subtitles.FormatSRT(track(1, 300, 0, "Hello")))
	good := string(subtitles.FormatSRT(track(1, 300, -800, "Bonjour")))
	bad := string(subtitles.FormatSRT(track(99, 300, 0, "Faux")))
	movie := func(key, imdb string, streams ...plex.Stream) plex.Metadata {
		n, _ := strconv.Atoi(key)
		return plex.Metadata{RatingKey: key, Type: "movie", Title: "Movie " + key, Year: 2000, Guids: []plex.GUID{{ID: "imdb://tt" + imdb}},
			Media: []plex.Media{{ID: 300 + n, Part: []plex.Part{{ID: 400 + n, File: "/movies/Movie." + key + ".1080p.BluRay.mkv", Stream: streams}}}}}
	}
	sidecar := func(id int) plex.Stream {
		return plex.Stream{ID: id, StreamType: 3, Codec: "srt", LanguageCode: "eng", Key: "/library/streams/" + strconv.Itoa(id)}
	}
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1",
		movie("101", "101", sidecar(11)), // poor first candidate, then a good one
		movie("102", "102", plex.Stream{ID: 21, StreamType: 3, Codec: "pgs", LanguageCode: "eng"}), // no readable reference
		movie("103", "103", sidecar(31)), // no candidate
		movie("104", "104", sidecar(41)), // every candidate poor
		movie("105", "105", sidecar(51)), // the quota runs out here
		movie("106", "106", sidecar(61), plex.Stream{ID: 62, StreamType: 3, Codec: "srt", LanguageCode: "fre", Key: "/library/streams/62"}),
	)
	for _, id := range []int{11, 31, 41, 51, 61} {
		e.pms.SetSubtitleText(id, ref)
	}
	e.opensubs.Add(
		opensubtitlestest.Sub{FileID: 1, FileName: "a.srt", Release: "Movie.101.1080p.BluRay", Language: "fr", IMDbID: "101", Text: bad},
		opensubtitlestest.Sub{FileID: 2, FileName: "b.srt", Release: "Other.DVDRip", Language: "fr", IMDbID: "101", Text: good},
		opensubtitlestest.Sub{FileID: 3, FileName: "c.srt", Release: "Movie.102", Language: "fr", IMDbID: "102", Text: good},
		opensubtitlestest.Sub{FileID: 41, FileName: "d1.srt", Release: "x1", Language: "fr", IMDbID: "104", Text: bad},
		opensubtitlestest.Sub{FileID: 42, FileName: "d2.srt", Release: "x2", Language: "fr", IMDbID: "104", Text: bad},
		opensubtitlestest.Sub{FileID: 43, FileName: "d3.srt", Release: "x3", Language: "fr", IMDbID: "104", Text: bad},
		opensubtitlestest.Sub{FileID: 44, FileName: "d4.srt", Release: "x4", Language: "fr", IMDbID: "104", Text: bad},
		opensubtitlestest.Sub{FileID: 5, FileName: "e.srt", Release: "Movie.105", Language: "fr", IMDbID: "105", Text: good},
	)
	e.scanAll()
	keys := `{"keys":["101","102","103","104","105","106"]}`

	if r := e.do(http.MethodPost, "/api/subtitles/batch", keys); r.Code != http.StatusConflict || !strings.Contains(r.Body, "not configured") {
		t.Fatalf("start without OpenSubtitles = %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodPut, "/api/settings", `{"opensubtitles_api_key":"os-key","opensubtitles_username":"neo","opensubtitles_password":"zion"}`); r.Code != http.StatusOK {
		t.Fatalf("settings = %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodPost, "/api/subtitles/batch", `{"keys":["106"]}`); r.Code != http.StatusBadRequest {
		t.Fatalf("start with only an item that has its subtitle = %d %s", r.Code, r.Body)
	}
	// 101 takes 2 downloads, 104 three: the quota runs out at 105.
	e.opensubs.SetQuota(5, "2099-01-01T06:30:00.000Z")
	if r := e.do(http.MethodPost, "/api/subtitles/batch", keys); r.Code != http.StatusOK {
		t.Fatalf("start = %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodPost, "/api/subtitles/batch", keys); r.Code != http.StatusConflict {
		t.Errorf("second start while running = %d %s", r.Code, r.Body)
	}
	b := e.waitBatch()
	if b.Batch.State != subtitles.BatchPaused || b.Batch.PausedUntil != "2099-01-01T06:30:00Z" || len(b.Batch.Items) != 5 {
		t.Fatalf("after the quota ran out: %+v", b.Batch)
	}
	if it := batchItem(t, b, "101"); it.Status != subtitles.BatchReady || it.Tried != 2 || it.Release != "Other.DVDRip" || it.Score < 80 || it.DraftID == "" {
		t.Errorf("101 = %+v", it)
	}
	if it := batchItem(t, b, "102"); it.Status != subtitles.BatchSkipped || !strings.Contains(it.Reason, "can't verify the sync") {
		t.Errorf("102 = %+v", it)
	}
	if it := batchItem(t, b, "103"); it.Status != subtitles.BatchSkipped || !strings.Contains(it.Reason, "no candidate") {
		t.Errorf("103 = %+v", it)
	}
	if it := batchItem(t, b, "104"); it.Status != subtitles.BatchPoor || it.Tried != 3 || it.DraftID == "" || !strings.Contains(it.Reason, "below 80 %") {
		t.Errorf("104 = %+v", it)
	}
	if it := batchItem(t, b, "105"); it.Status != subtitles.BatchPending {
		t.Errorf("105 = %+v", it)
	}
	// The Jobs page lists the paused batch as running, with when it resumes, and counts it.
	var jobs struct {
		Others  []otherJob `json:"others"`
		Running int        `json:"running"`
	}
	e.do(http.MethodGet, "/api/jobs?state=running", "").decode(t, &jobs)
	if len(jobs.Others) != 1 || jobs.Others[0].Kind != "find_subtitles" || jobs.Others[0].Until != "2099-01-01T06:30:00Z" || jobs.Running != 1 {
		t.Errorf("jobs = %+v", jobs)
	}
	// The overview shows each row's batch result: ready drafts with their score, skips, the search to come.
	var o struct {
		Items []struct {
			RatingKey string          `json:"rating_key"`
			State     string          `json:"state"`
			Work      *subtitles.Work `json:"work"`
			AppliedAt string          `json:"applied_at"`
		} `json:"items"`
	}
	row := func(key string) (string, subtitles.Work, string) {
		for _, it := range o.Items {
			if it.RatingKey == key {
				if it.Work == nil {
					return it.State, subtitles.Work{}, it.AppliedAt
				}
				return it.State, *it.Work, it.AppliedAt
			}
		}
		t.Fatalf("no overview row %s", key)
		return "", subtitles.Work{}, ""
	}
	e.do(http.MethodGet, "/api/subtitles", "").decode(t, &o)
	if s, w, _ := row("101"); s != subtitles.StateReady || w.Kind != subtitles.WorkBatch || w.DraftID != batchItem(t, b, "101").DraftID || w.Score < 80 {
		t.Errorf("101 overview = %s %+v", s, w)
	}
	if s, w, _ := row("104"); s != subtitles.StateReady || w.Score >= 80 {
		t.Errorf("104 overview = %s %+v", s, w)
	}
	if s, w, _ := row("103"); s != subtitles.StateMissing || w.State != subtitles.WorkSkipped || !strings.Contains(w.Reason, "no candidate") {
		t.Errorf("103 overview = %s %+v", s, w)
	}
	if s, w, _ := row("105"); s != subtitles.StateInProgress || w.Kind != subtitles.WorkBatch || w.Until != "2099-01-01T06:30:00Z" {
		t.Errorf("105 overview = %s %+v", s, w)
	}

	// Only the best draft of each item is kept.
	var list struct{ Drafts []subtitles.Draft }
	e.do(http.MethodGet, "/api/items/104/subtitles?lang=fr", "").decode(t, &list)
	if len(list.Drafts) != 1 || list.Drafts[0].ID != batchItem(t, b, "104").DraftID {
		t.Errorf("104 drafts = %+v", list.Drafts)
	}
	if w := e.pms.Writes(); len(w) != 0 {
		t.Fatalf("the prepare phase wrote to Plex: %v", w)
	}

	// A restart: the new server finds the paused job, and resumes it on a click.
	srv := httptest.NewServer(New(testUI(), e.deps))
	t.Cleanup(srv.Close)
	e.srv = srv
	if b := e.waitBatch(); b.Batch.State != subtitles.BatchPaused || batchItem(t, b, "101").Status != subtitles.BatchReady {
		t.Fatalf("after a restart: %+v", b.Batch)
	}
	e.opensubs.SetQuota(10, "2099-01-01T06:30:00.000Z")
	if r := e.do(http.MethodPost, "/api/subtitles/batch/resume", ""); r.Code != http.StatusOK {
		t.Fatalf("resume = %d %s", r.Code, r.Body)
	}
	b = e.waitBatch()
	if it := batchItem(t, b, "105"); b.Batch.State != subtitles.BatchDone || it.Status != subtitles.BatchReady || it.SavedAt != "" {
		t.Fatalf("after resume: %+v", b.Batch)
	}
	if r := e.do(http.MethodPost, "/api/subtitles/batch/resume", ""); r.Code != http.StatusConflict {
		t.Errorf("resume when done = %d", r.Code)
	}
	// Retry: a candidate appeared for 103 since; the skipped rows are searched again (an empty
	// answer is not read back from the cache).
	e.opensubs.Add(opensubtitlestest.Sub{FileID: 8, FileName: "c2.srt", Release: "Movie.103", Language: "fr", IMDbID: "103", Text: good})
	if r := e.do(http.MethodPost, "/api/subtitles/batch/retry", `{"keys":["101","103"]}`); r.Code != http.StatusOK {
		t.Fatalf("retry = %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodPost, "/api/subtitles/batch/retry", `{"keys":["103"]}`); r.Code != http.StatusConflict && r.Code != http.StatusBadRequest {
		t.Errorf("retry while running or with nothing skipped = %d", r.Code)
	}
	b = e.waitBatch()
	if it := batchItem(t, b, "103"); it.Status != subtitles.BatchReady || b.Batch.State != subtitles.BatchDone {
		t.Errorf("103 after retry = %+v (%s)", it, b.Batch.State)
	}
	if it := batchItem(t, b, "101"); it.Status != subtitles.BatchReady || it.Tried != 2 {
		t.Errorf("101 (not skipped) changed on retry: %+v", it)
	}
	if w := e.pms.Writes(); len(w) != 0 {
		t.Fatalf("the prepare phase wrote to Plex: %v", w)
	}

	// Apply: the studio's save route, on the user's click.
	it := batchItem(t, b, "105")
	if r := e.do(http.MethodPost, "/api/items/105/subtitles/drafts/"+it.DraftID+"/save", `{}`); r.Code != http.StatusOK {
		t.Fatalf("apply = %d %s", r.Code, r.Body)
	}
	if w := strings.Join(e.pms.Writes(), "\n"); !strings.Contains(w, "POST /library/metadata/105/subtitles") {
		t.Errorf("apply writes = %s", w)
	}
	e.do(http.MethodGet, "/api/subtitles/batch", "").decode(t, &b)
	if batchItem(t, b, "105").SavedAt == "" {
		t.Errorf("105 not shown as applied: %+v", batchItem(t, b, "105"))
	}
	o.Items = nil
	e.do(http.MethodGet, "/api/subtitles", "").decode(t, &o)
	if s, w, at := row("105"); s != subtitles.StateSynced || w.Kind != "" || at == "" {
		t.Errorf("105 overview after apply = %s %+v %q", s, w, at)
	}

	// The other ready drafts are applied from the review queue, through the same save route
	// (#136): the batch action no longer takes subtitle drafts.
	if r := e.do(http.MethodPost, "/api/bulk", `{"action":"subtitles","keys":["101"]}`); r.Code != http.StatusBadRequest {
		t.Errorf("bulk subtitles = %d, want 400", r.Code)
	}
	for _, key := range []string{"101", "104"} {
		it := batchItem(t, b, key)
		if r := e.do(http.MethodPost, "/api/items/"+key+"/subtitles/drafts/"+it.DraftID+"/save", `{"select":true,"override":true}`); r.Code != http.StatusOK {
			t.Fatalf("apply %s = %d %s", key, r.Code, r.Body)
		}
	}
	if w := strings.Join(e.pms.Writes(), "\n"); !strings.Contains(w, "POST /library/metadata/101/subtitles") ||
		!strings.Contains(w, "POST /library/metadata/104/subtitles") {
		t.Errorf("review subtitle writes = %s", w)
	}

	if r := e.do(http.MethodDelete, "/api/subtitles/batch", ""); r.Code != http.StatusNoContent {
		t.Fatalf("clear = %d", r.Code)
	}
	if e.do(http.MethodGet, "/api/subtitles/batch", "").decode(t, &b); b.Batch.State != "" || len(b.Batch.Items) != 0 {
		t.Errorf("after clear: %+v", b.Batch)
	}

	// A subtitle that is out of sync or can't be measured can be replaced the same way (#59):
	// 106's French track can't be read, so its measure fails.
	e.opensubs.Add(opensubtitlestest.Sub{FileID: 6, FileName: "f.srt", Release: "Movie.106", Language: "fr", IMDbID: "106", Text: good})
	e.do(http.MethodPost, "/api/items/106/subtitles/sync", "")
	if r := e.do(http.MethodPost, "/api/subtitles/batch", `{"keys":["106"]}`); r.Code != http.StatusOK {
		t.Fatalf("start on a subtitle that failed to measure = %d %s", r.Code, r.Body)
	}
	b = e.waitBatch()
	if it := batchItem(t, b, "106"); it.Status != subtitles.BatchReady || it.Score < 80 {
		t.Fatalf("106 replacement = %+v", it)
	}
	// Validated in Review: it replaces the out-of-sync track and becomes the one Plex plays.
	if r := e.do(http.MethodPost, "/api/items/106/subtitles/drafts/"+batchItem(t, b, "106").DraftID+"/save", `{"select":true,"override":true}`); r.Code != http.StatusOK {
		t.Fatalf("apply 106 = %d %s", r.Code, r.Body)
	}
	if w := strings.Join(e.pms.Writes(), "\n"); !strings.Contains(w, "POST /library/metadata/106/subtitles") {
		t.Errorf("106 not uploaded: %s", w)
	}
}

func TestSubtitleBatchRequiresSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, r := range []response{e.do(http.MethodGet, "/api/subtitles/batch", ""), e.do(http.MethodPost, "/api/subtitles/batch", `{"keys":["1"]}`),
		e.do(http.MethodPost, "/api/subtitles/batch/resume", ""), e.do(http.MethodDelete, "/api/subtitles/batch", "")} {
		if r.Code != http.StatusUnauthorized {
			t.Errorf("without a session = %d %s", r.Code, r.Body)
		}
	}
}

// TestSubtitleBatchPlexSearch: Plex's own search, no OpenSubtitles.com key (#65).
// A file in sync as Plex downloads it stays on the item; any other is deleted again.
func TestSubtitleBatchPlexSearch(t *testing.T) {
	e := configured(t)
	ref := string(subtitles.FormatSRT(track(1, 300, 0, "Hello")))
	movie := func(key string) plex.Metadata {
		n, _ := strconv.Atoi(key)
		return plex.Metadata{RatingKey: key, Type: "movie", Title: "Movie " + key, Year: 2000,
			Media: []plex.Media{{ID: 300 + n, Part: []plex.Part{{ID: 400 + n, File: "/movies/Movie." + key + ".mkv",
				Stream: []plex.Stream{{ID: n, StreamType: 3, Codec: "srt", LanguageCode: "eng", Key: "/library/streams/" + key}}}}}}}
	}
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1", movie("201"), movie("202"), movie("203"), movie("204"))
	e.pms.RenumberDownloads = true // the real Plex: the id first seen is gone when deleting
	result := func(key, text string) plextest.SearchResult {
		return plextest.SearchResult{SubtitleResult: plex.SubtitleResult{Key: "/library/metadata/" + key + "/subtitles/os-" + key,
			ProviderTitle: "OpenSubtitles", Title: "Movie." + key}, Text: text}
	}
	for _, k := range []string{"201", "202", "203", "204"} {
		n, _ := strconv.Atoi(k)
		e.pms.SetSubtitleText(n, ref)
	}
	e.pms.SetSearchResults("201", "fr", result("201", string(subtitles.FormatSRT(track(1, 300, 0, "Bonjour")))))     // in sync: kept
	e.pms.SetSearchResults("202", "fr", result("202", string(subtitles.FormatSRT(track(1, 300, -4000, "Bonjour"))))) // shifted: draft
	e.pms.SetSearchResults("203", "fr", result("203", string(subtitles.FormatSRT(track(99, 300, 0, "Faux")))))       // poor
	e.pms.SetSearchResults("204", "fr", result("204", string(subtitles.FormatSRT(track(99, 300, 0, "Faux")))))
	e.scanAll()

	if r := e.do(http.MethodPost, "/api/subtitles/batch", `{"keys":["201"],"source":"x"}`); r.Code != http.StatusBadRequest {
		t.Fatalf("unknown source = %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodPost, "/api/subtitles/batch", `{"keys":["201","202","203"],"source":"plex"}`); r.Code != http.StatusOK {
		t.Fatalf("start = %d %s", r.Code, r.Body)
	}
	b := e.waitBatch()
	if b.Batch.State != subtitles.BatchDone || b.Batch.Source != subtitles.BatchFromPlex {
		t.Fatalf("batch = %+v", b.Batch)
	}
	if it := batchItem(t, b, "201"); it.Status != subtitles.BatchKept || it.DraftID != "" || it.Score < 80 {
		t.Errorf("201 = %+v", it)
	}
	if it := batchItem(t, b, "202"); it.Status != subtitles.BatchReady || it.DraftID == "" || it.Score < 80 {
		t.Errorf("202 = %+v", it)
	}
	if it := batchItem(t, b, "203"); it.Status != subtitles.BatchPoor || it.DraftID == "" {
		t.Errorf("203 = %+v", it)
	}
	// Plex drops its transient downloads itself; the one in sync is uploaded as 201's own track (#71).
	w := strings.Join(e.pms.Writes(), "\n")
	if strings.Contains(w, "DELETE /library/streams/") || !strings.Contains(w, "PUT /library/metadata/201/subtitles") ||
		strings.Count(w, "POST /library/metadata/") != 1 || !strings.Contains(w, "POST /library/metadata/201/subtitles") {
		t.Errorf("writes = %s", w)
	}
	streams := func(key string) int {
		var d struct {
			Streams []subtitleStream `json:"streams"`
		}
		e.do(http.MethodGet, "/api/items/"+key+"/subtitles", "").decode(t, &d)
		return len(d.Streams)
	}
	if n := streams("201"); n != 2 {
		t.Errorf("201 has %d subtitle tracks, want the reference and the kept one", n)
	}
	if n := streams("202"); n != 1 {
		t.Errorf("202 has %d subtitle tracks, want the download deleted", n)
	}

	// A server that persists downloads: an out-of-sync one is deleted, and
	// when Plex refuses ("Allow media deletion" off) the item is skipped, saying why.
	e.pms.PersistDownloads = true
	e.pms.SetDeleteStatus(http.StatusForbidden)
	if r := e.do(http.MethodPost, "/api/subtitles/batch", `{"keys":["204"],"source":"plex"}`); r.Code != http.StatusOK {
		t.Fatalf("start = %d %s", r.Code, r.Body)
	}
	if it := batchItem(t, e.waitBatch(), "204"); it.Status != subtitles.BatchSkipped || !strings.Contains(it.Reason, "Allow media deletion") {
		t.Errorf("204 = %+v", it)
	}
}

// #88: Plex's search hanging (its quota used up) gives way to OpenSubtitles.com,
// and a result whose name says another film is never downloaded.
func TestSubtitleBatchReleaseNamesAndPlexFallback(t *testing.T) {
	e := configured(t)
	ref := string(subtitles.FormatSRT(track(1, 300, 0, "Hello")))
	good := string(subtitles.FormatSRT(track(1, 300, -800, "Bonjour")))
	movie := func(key string) plex.Metadata {
		n, _ := strconv.Atoi(key)
		return plex.Metadata{RatingKey: key, Type: "movie", Title: "Movie " + key, Year: 2000, Guids: []plex.GUID{{ID: "imdb://tt" + key}},
			Media: []plex.Media{{ID: 300 + n, Part: []plex.Part{{ID: 400 + n, File: "/movies/Movie." + key + ".mkv",
				Stream: []plex.Stream{{ID: n, StreamType: 3, Codec: "srt", LanguageCode: "eng", Key: "/library/streams/" + key}}}}}}}
	}
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1", movie("301"), movie("302"), movie("303"))
	for _, n := range []int{301, 302, 303} {
		e.pms.SetSubtitleText(n, ref)
	}
	e.opensubs.Add(
		// Ranked first on its name's likeness, but it names another year: never downloaded.
		opensubtitlestest.Sub{FileID: 1, FileName: "Movie.301.1984.srt", Release: "Movie.301.1984", Language: "fr", IMDbID: "301", Text: good, Downloads: 900},
		opensubtitlestest.Sub{FileID: 2, FileName: "fr.srt", Release: "Movie.301.2000.DVDRip", Language: "fr", IMDbID: "301", Text: good},
		opensubtitlestest.Sub{FileID: 3, FileName: "Movie.302.1984.srt", Release: "Movie.302.1984", Language: "fr", IMDbID: "302", Text: good},
		opensubtitlestest.Sub{FileID: 4, FileName: "Movie.302.S01E02.srt", Release: "Movie.302.S01E02", Language: "fr", IMDbID: "302", Text: good},
		opensubtitlestest.Sub{FileID: 5, FileName: "Movie.303.2000.srt", Release: "Movie.303.2000.WEB", Language: "fr", IMDbID: "303", Text: good},
	)
	e.scanAll()
	e.pms.SearchHangs = true

	// Without OpenSubtitles.com, the item is skipped once Plex's search times out.
	if r := e.do(http.MethodPost, "/api/subtitles/batch", `{"keys":["301"],"source":"plex"}`); r.Code != http.StatusOK {
		t.Fatalf("start = %d %s", r.Code, r.Body)
	}
	if it := batchItem(t, e.waitBatch(), "301"); it.Status != subtitles.BatchSkipped || !strings.Contains(it.Reason, "did not answer in time") {
		t.Errorf("301 without OpenSubtitles = %+v", it)
	}

	if r := e.do(http.MethodPut, "/api/settings", `{"opensubtitles_api_key":"os-key","opensubtitles_username":"neo","opensubtitles_password":"zion"}`); r.Code != http.StatusOK {
		t.Fatalf("settings = %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodPost, "/api/subtitles/batch", `{"keys":["301","302"],"source":"plex"}`); r.Code != http.StatusOK {
		t.Fatalf("start = %d %s", r.Code, r.Body)
	}
	b := e.waitBatch()
	if it := batchItem(t, b, "301"); it.Status != subtitles.BatchReady || it.Tried != 1 || it.Release != "Movie.301.2000.DVDRip" {
		t.Errorf("301 = %+v", it)
	}
	if it := batchItem(t, b, "302"); it.Status != subtitles.BatchSkipped || !strings.HasSuffix(it.Reason, "every result names another episode, show or film (1984, S01E02)") {
		t.Errorf("302 = %+v", it)
	}
	if w := e.pms.Writes(); len(w) != 0 {
		t.Errorf("writes to Plex = %v", w)
	}

	// Each row keeps its search results and what happened to each (#174).
	if it := batchItem(t, b, "301"); it.ResultCount != 2 || !strings.Contains(it.Searched, "OpenSubtitles.com: 2, by ids") ||
		!strings.Contains(it.Searched, "Plex: ") || it.Step != "" {
		t.Errorf("301 search = %+v", it)
	}
	var res struct {
		Searched string                  `json:"searched"`
		Results  []subtitles.BatchResult `json:"results"`
	}
	e.do(http.MethodGet, "/api/subtitles/batch/items/301/results", "").decode(t, &res)
	want := map[string]string{"2": subtitles.ResultBest, "1": subtitles.ResultNotTried}
	for _, r := range res.Results {
		if want[r.ID] != r.Outcome {
			t.Errorf("301 result %s = %+v", r.ID, r)
		}
		if r.ID == "1" && r.Why != "names another year (1984)" {
			t.Errorf("301 result 1 why = %q", r.Why)
		}
		if r.ID == "2" && (r.Score < 80 || !strings.Contains(r.Why, "% in sync")) {
			t.Errorf("301 best = %+v", r)
		}
	}
	e.do(http.MethodGet, "/api/subtitles/batch/items/302/results", "").decode(t, &res)
	if len(res.Results) != 2 || res.Results[0].Outcome != subtitles.ResultNotTried || res.Results[1].Why == "" {
		t.Errorf("302 results = %+v", res)
	}
	if r := e.do(http.MethodGet, "/api/subtitles/batch/items/999/results", ""); r.Code != http.StatusNotFound {
		t.Errorf("results of an item not in the job = %d", r.Code)
	}

	// The studio's list keeps them, last, saying what their name says.
	var c struct {
		Candidates []subtitles.Candidate `json:"candidates"`
		Errors     map[string]string     `json:"errors"`
	}
	e.do(http.MethodGet, "/api/items/301/subtitles/candidates?lang=fr", "").decode(t, &c)
	if len(c.Candidates) != 2 || c.Candidates[0].ID != "2" || c.Candidates[0].NameCheck != subtitles.NameSame ||
		c.Candidates[1].NameCheck != subtitles.NameOther || c.Candidates[1].NameSays != "1984" || c.Errors["plex"] == "" {
		t.Errorf("candidates = %+v", c)
	}
	// Search by hand (#174): the words typed, on OpenSubtitles.com only.
	c.Candidates, c.Errors = nil, nil
	e.do(http.MethodGet, "/api/items/301/subtitles/candidates?lang=fr&q=movie.302", "").decode(t, &c)
	if len(c.Candidates) != 2 || c.Candidates[0].Source != subtitles.SourceOpenSubtitles || c.Candidates[0].ByID || len(c.Errors) != 0 {
		t.Errorf("search by hand = %+v", c)
	}
	if r := e.do(http.MethodGet, "/api/items/301/subtitles/candidates?lang=fr&q=x&season=-1", ""); r.Code != http.StatusBadRequest {
		t.Errorf("bad season = %d", r.Code)
	}

	// Auto download (#115): Plex answering with no result also gives way to OpenSubtitles.com.
	e.pms.SearchHangs = false
	if r := e.do(http.MethodPost, "/api/subtitles/batch", `{"keys":["303"],"source":"plex"}`); r.Code != http.StatusOK {
		t.Fatalf("start = %d %s", r.Code, r.Body)
	}
	if it := batchItem(t, e.waitBatch(), "303"); it.Status != subtitles.BatchReady || it.Release != "Movie.303.2000.WEB" {
		t.Errorf("303 with no Plex result = %+v", it)
	}
}
