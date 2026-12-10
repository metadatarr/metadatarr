package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/metadatarr/metadatarr/internal/opensubtitles"
	"github.com/metadatarr/metadatarr/internal/opensubtitles/opensubtitlestest"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/plex/plextest"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

func (e *testEnv) postDraft(fields map[string]string) response {
	e.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		_ = mw.WriteField(k, v)
	}
	_ = mw.Close()
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/api/items/101/subtitles/drafts", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := e.c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return response{Code: resp.StatusCode, Body: string(b)}
}

type candidatesResponse struct {
	Candidates    []subtitles.Candidate `json:"candidates"`
	Errors        map[string]string     `json:"errors"`
	Release       string                `json:"release"`
	FPS           float64               `json:"fps"`
	OpenSubtitles bool                  `json:"opensubtitles"`
	Quota         *opensubtitles.Quota  `json:"quota"`
}

func TestSubtitleCandidates(t *testing.T) {
	t.Parallel()
	e := configured(t)
	file := make([]byte, 200000)
	for i := range file {
		file[i] = byte(i * 7)
	}
	hash := opensubtitles.Hash(int64(len(file)), file[:opensubtitles.HashChunk], file[len(file)-opensubtitles.HashChunk:])
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1", plex.Metadata{RatingKey: "101", Type: "movie", Title: "The Matrix", Year: 1999,
		Guids: []plex.GUID{{ID: "imdb://tt0133093"}, {ID: "tmdb://603"}},
		Media: []plex.Media{{ID: 401, Part: []plex.Part{{ID: 501, Key: "/library/parts/501/1700/file.mkv",
			File: "/movies/The.Matrix.1999.1080p.BluRay.x264-GROUP.mkv", Size: int64(len(file)), Stream: []plex.Stream{
				{ID: 9, StreamType: 1, FrameRate: 23.976},
				{ID: 11, StreamType: 3, Codec: "srt", LanguageCode: "eng", Key: "/library/streams/11"},
				{ID: 12, StreamType: 3, Codec: "srt", LanguageCode: "eng", Selected: true},
			}}}}}})
	e.pms.SetSubtitleText(11, string(subtitles.FormatSRT(track(1, 300, 0, "Hello"))))
	e.pms.SetPartData(501, file)
	plexKey := "/library/metadata/101/subtitles/os-123"
	e.pms.SetSearchResults("101", "fr", plextest.SearchResult{
		SubtitleResult: plex.SubtitleResult{Key: plexKey, ProviderTitle: "OpenSubtitles", Title: "The.Matrix.1999.720p", Score: 40},
		Text:           string(subtitles.FormatSRT(track(1, 300, 1500, "Bonjour"))),
	})
	e.opensubs.Add(
		opensubtitlestest.Sub{FileID: 8, FileName: "dvd.srt", Release: "Matrix.DVDRip", Language: "fr", Downloads: 5000, IMDbID: "133093",
			Text: string(subtitles.FormatSRT(track(99, 300, 0, "Faux")))},
		opensubtitlestest.Sub{FileID: 7, FileName: "matrix.fr.srt", Release: "The.Matrix.1999.1080p.BluRay.x264-GROUP", Language: "fr",
			Downloads: 10, FPS: 23.976, MovieHash: hash, Text: string(subtitles.FormatSRT(track(1, 300, -800, "Bonjour")))},
	)
	e.scanAll()

	// OpenSubtitles not configured: Plex's search only, nothing downloaded.
	var c candidatesResponse
	e.do(http.MethodGet, "/api/items/101/subtitles/candidates?lang=fr", "").decode(t, &c)
	if c.OpenSubtitles || len(c.Candidates) != 1 || c.Candidates[0].Source != "plex" || c.Candidates[0].Downloads != 40 ||
		c.Release != "The.Matrix.1999.1080p.BluRay.x264-GROUP" || c.FPS != 23.976 {
		t.Fatalf("candidates without OpenSubtitles = %+v", c)
	}
	if len(e.pms.Writes()) != 0 || len(e.opensubs.RequestsSoFar()) != 0 {
		t.Fatalf("listing wrote: %v %v", e.pms.Writes(), e.opensubs.RequestsSoFar())
	}

	if r := e.do(http.MethodPut, "/api/settings", `{"opensubtitles_api_key":"os-key","opensubtitles_username":"neo","opensubtitles_password":"zion"}`); r.Code != http.StatusOK {
		t.Fatalf("settings = %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodGet, "/api/settings", ""); strings.Contains(r.Body, "zion") || strings.Contains(r.Body, "os-key") {
		t.Fatalf("settings leak secrets: %s", r.Body)
	}
	e.do(http.MethodGet, "/api/items/101/subtitles/candidates?lang=fr", "").decode(t, &c)
	var order []string
	for _, x := range c.Candidates {
		order = append(order, x.Source+":"+x.ID)
	}
	if got := strings.Join(order, ","); got != "opensubtitles:7,plex:"+plexKey+",opensubtitles:8" ||
		!c.Candidates[0].HashMatch || c.Candidates[0].FPSMatch != 1 || c.Quota == nil || c.Quota.Remaining != 20 || len(c.Errors) != 0 {
		t.Fatalf("ranked candidates = %s, %+v", got, c)
	}
	reqs := strings.Join(e.opensubs.RequestsSoFar(), "\n")
	if !strings.Contains(reqs, "moviehash="+hash) || !strings.Contains(reqs, "imdb_id=133093") || strings.Contains(reqs, "/download") {
		t.Errorf("OpenSubtitles requests:\n%s", reqs)
	}

	// Try the best one: downloaded, aligned, quota left returned.
	r := e.postDraft(map[string]string{"lang": "fr", "candidate": "opensubtitles:7"})
	var d struct {
		draftResponse
		DownloadsLeft *int `json:"downloads_left"`
	}
	r.decode(t, &d)
	if r.Code != http.StatusCreated || d.Draft.Source != "OpenSubtitles: matrix.fr.srt" || d.Poor || d.DownloadsLeft == nil || *d.DownloadsLeft != 19 ||
		d.Draft.RawStreamID != 0 {
		t.Fatalf("draft from OpenSubtitles = %d %s", r.Code, r.Body[:min(len(r.Body), 300)])
	}

	// Plex's candidate: Plex downloads it asynchronously, and lists the stream
	// before its file can be read (#122); the selection comes back to 12.
	e.pms.DownloadReads, e.pms.DownloadFileReads = 2, 2
	r = e.postDraft(map[string]string{"lang": "fr", "candidate": "plex:" + plexKey})
	d.DownloadsLeft = nil
	r.decode(t, &d)
	if r.Code != http.StatusCreated || d.Draft.RawStreamID == 0 || d.Draft.Source != "Plex search: The.Matrix.1999.720p" || d.Poor ||
		d.DownloadsLeft != nil || d.Draft.Fit.Segments[0].Offset != -1500 {
		t.Fatalf("draft from Plex = %d %s", r.Code, r.Body[:min(len(r.Body), 300)])
	}
	// Plex deletes its transient download once deselected: the draft's track is our upload of it (#71).
	if got := e.pms.SubtitleText(d.Draft.RawStreamID); !strings.Contains(got, "Bonjour") {
		t.Errorf("raw track %d not kept in Plex: %q", d.Draft.RawStreamID, got)
	}
	writes := strings.Join(e.pms.Writes(), "\n")
	for _, want := range []string{"PUT /library/metadata/101/subtitles?key=%2Flibrary%2Fmetadata%2F101%2Fsubtitles%2Fos-123",
		"POST /library/metadata/101/subtitles?format=srt&title=The+Matrix.fr.srt",
		"PUT /library/parts/501?allParts=1&subtitleStreamID=12"} {
		if !strings.Contains(writes, want) {
			t.Errorf("writes lack %q:\n%s", want, writes)
		}
	}

	// Plex's own download fails: the stream disappears, the selection comes back.
	broken := "/library/metadata/101/subtitles/os-404"
	e.pms.SetSearchResults("101", "fr", plextest.SearchResult{
		SubtitleResult: plex.SubtitleResult{Key: plexKey, ProviderTitle: "OpenSubtitles", Title: "The.Matrix.1999.720p", Score: 40}, Text: "1"},
		plextest.SearchResult{SubtitleResult: plex.SubtitleResult{Key: broken, ProviderTitle: "OpenSubtitles", Title: "Gone", Score: 1}})
	before := len(e.pms.Writes())
	if r := e.postDraft(map[string]string{"lang": "fr", "candidate": "plex:" + broken}); r.Code != http.StatusFailedDependency ||
		!strings.Contains(r.Body, "could not download this subtitle") {
		t.Errorf("failed Plex download = %d %s", r.Code, r.Body)
	}
	if w := e.pms.Writes()[before:]; !slices.Contains(w, "PUT /library/parts/501?allParts=1&subtitleStreamID=12") {
		t.Errorf("selection not restored after a failed download: %v", w)
	}

	// Plex too slow: a clear timeout.
	e.pms.DownloadReads = 1000
	if r := e.postDraft(map[string]string{"lang": "fr", "candidate": "plex:" + plexKey}); r.Code != http.StatusFailedDependency ||
		!strings.Contains(r.Body, "has not added this subtitle yet") {
		t.Errorf("slow Plex download = %d %s", r.Code, r.Body)
	}
	// Listed but its file not served yet.
	e.pms.DownloadReads, e.pms.DownloadFileReads = 0, 1000
	if r := e.postDraft(map[string]string{"lang": "fr", "candidate": "plex:" + plexKey}); r.Code != http.StatusFailedDependency ||
		!strings.Contains(r.Body, "open its chip") {
		t.Errorf("slow Plex file = %d %s", r.Code, r.Body)
	}
	for _, bad := range []string{"plex:", "opensubtitles:abc", "napster:1"} {
		if r := e.postDraft(map[string]string{"lang": "fr", "candidate": bad}); r.Code != http.StatusBadRequest {
			t.Errorf("candidate %q = %d %s", bad, r.Code, r.Body)
		}
	}
	// Quota used up.
	e.opensubs.Remaining = 0
	if r := e.postDraft(map[string]string{"lang": "fr", "candidate": "opensubtitles:8"}); r.Code != http.StatusTooManyRequests {
		t.Errorf("over quota = %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodGet, "/api/items/101/subtitles/candidates?lang=f", ""); r.Code != http.StatusBadRequest {
		t.Errorf("bad lang = %d", r.Code)
	}
}

func TestPlexSearchError(t *testing.T) {
	t.Parallel()
	var typ *json.UnmarshalTypeError
	typErr := json.Unmarshal([]byte(`{"a":"x"}`), &struct {
		A int `json:"a"`
	}{})
	if !errors.As(typErr, &typ) {
		t.Fatal("no type error")
	}
	tests := []struct {
		err  error
		want string
	}{
		{plex.ErrUnauthorized, "refused the token"},
		{fmt.Errorf("x: %w", &plex.HTTPError{Path: "/library/metadata/1/subtitles", Status: 500}), "HTTP 500"},
		{fmt.Errorf("plex server request: %w", context.DeadlineExceeded), "did not answer in time"},
		{fmt.Errorf("decode /x: %w", typErr), "could not be read"},
		{errors.New("dial tcp: connection refused"), "could not reach Plex"},
	}
	for _, tt := range tests {
		if got := plexSearchError(tt.err); !strings.HasPrefix(got, "Plex's subtitle search failed: ") || !strings.Contains(got, tt.want) {
			t.Errorf("plexSearchError(%v) = %q, want %q", tt.err, got, tt.want)
		}
	}
}
