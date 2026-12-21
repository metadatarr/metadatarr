package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

type importOut struct {
	ID        string `json:"id"`
	State     string `json:"state"`
	Numbering string `json:"numbering"`
	Rows      []struct {
		ID      string   `json:"id"`
		Name    string   `json:"name"`
		Episode string   `json:"episode"`
		Code    string   `json:"code"`
		Reason  string   `json:"reason"`
		Lang    string   `json:"lang"`
		Status  string   `json:"status"`
		Action  string   `json:"action"`
		Warn    []string `json:"warnings"`
		Sync    *struct {
			Score    int `json:"score"`
			OffsetMS int `json:"offset_ms"`
		} `json:"sync"`
		Result struct{ Status string } `json:"result"`
	} `json:"rows"`
	Counts    map[string]int `json:"counts"`
	CanUpload bool           `json:"can_upload"`
	Uploaded  int            `json:"uploaded"`
}

func (e *testEnv) postImport(key string, files map[string][]byte, order []string) response {
	e.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for _, n := range order {
		fw, _ := mw.CreateFormFile("file", n)
		_, _ = fw.Write(files[n])
	}
	_ = mw.Close()
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/api/items/"+key+"/subtitles/import", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := e.c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var b bytes.Buffer
	_, _ = b.ReadFrom(resp.Body)
	return response{Code: resp.StatusCode, Body: b.String()}
}

// Importing a season's English files (#253): matched by episode number, an
// episode that has English already is skipped by default, nothing is written
// before the upload, and the files go up as English tracks.
func TestSubtitleImport(t *testing.T) {
	t.Parallel()
	e := configured(t)
	en := func(id int) plex.Stream {
		return plex.Stream{ID: id, StreamType: 3, Codec: "srt", LanguageCode: "eng", Key: fmt.Sprintf("/library/streams/%d", id)}
	}
	episode := func(key, title string, index int, streams ...plex.Stream) plex.Metadata {
		return plex.Metadata{RatingKey: key, Type: "episode", Title: title, Index: index, ParentIndex: 1,
			Media: []plex.Media{{Duration: 3100000, Part: []plex.Part{{ID: 600 + index, Stream: streams}}}}}
	}
	e.pms.AddSection(plex.Section{Key: "2", Type: "show", Title: "Séries", Language: "fr-FR"})
	e.pms.SetItems("2", plex.Metadata{RatingKey: "201", Type: "show", Title: "Dark"})
	e.pms.SetChildren("201", plex.Metadata{RatingKey: "2011", Type: "season", Title: "Season 1", Index: 1})
	e.pms.SetChildren("2011", episode("20111", "Secrets", 1, en(11)), episode("20112", "Lies", 2), episode("20113", "Past", 3))
	e.pms.SetSubtitleText(11, string(subtitles.FormatSRT(track(1, 300, 0, "Hello"))))
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}
	// 800 cues over ~50 minutes so the files fit the 3000 s episodes.
	srt := func(seed uint64, off int) []byte {
		return subtitles.FormatSRT(track(seed, 600, off, "What are you doing here? I don't know about that, you can't leave."))
	}
	files := map[string][]byte{
		"Dark.E01.720p.HDTV.x264-GRP.en.srt":     srt(1, 0),
		"Dark.E02.720p.HDTV.x264-GRP.en.srt":     srt(2, 0),
		"Dark.E02.720p.HDTV.x264-GRP.en.srt.bak": []byte("x"),
		"Dark.E03.720p.HDTV.x264-GRP.en.srt":     srt(3, 0),
		"notes.txt":                              []byte("x"),
	}
	order := []string{"Dark.E03.720p.HDTV.x264-GRP.en.srt", "Dark.E01.720p.HDTV.x264-GRP.en.srt", "Dark.E02.720p.HDTV.x264-GRP.en.srt", "notes.txt"}
	before := len(e.pms.Writes())
	r := e.postImport("2011", files, order)
	var im importOut
	r.decode(t, &im)
	if r.Code != http.StatusCreated || im.Numbering != "episode" || len(im.Rows) != 3 {
		t.Fatalf("import = %d %s", r.Code, r.Body)
	}
	got := map[string]string{}
	for _, row := range im.Rows {
		got[row.Code] = row.Status + "/" + row.Action + "/" + row.Lang
	}
	// E01 has English already: skipped by default; the others are ready.
	if got["S01E01"] != "skipped/skip/en" || got["S01E02"] != "ready/upload/en" || got["S01E03"] != "ready/upload/en" {
		t.Fatalf("rows = %v", got)
	}
	if len(e.pms.Writes()) != before {
		t.Fatalf("the preview wrote to Plex: %v", e.pms.Writes()[before:])
	}
	if !im.CanUpload {
		t.Fatalf("cannot upload: %s", r.Body)
	}

	// Two files on one episode is a conflict that blocks the upload.
	var e3 string
	for _, row := range im.Rows {
		if row.Code == "S01E03" {
			e3 = row.ID
		}
	}
	patch := func(body string) importOut {
		t.Helper()
		var out importOut
		r := e.do(http.MethodPut, "/api/subtitle-imports/"+im.ID, body)
		r.decode(t, &out)
		if r.Code != http.StatusOK {
			t.Fatalf("patch = %d %s", r.Code, r.Body)
		}
		return out
	}
	out := patch(fmt.Sprintf(`{"rows":{%q:{"episode":"20112"}}}`, e3))
	if out.Counts["conflict"] != 2 || out.CanUpload {
		t.Fatalf("conflict = %+v", out.Counts)
	}
	if r := e.do(http.MethodPost, "/api/subtitle-imports/"+im.ID+"/upload", ""); r.Code != http.StatusConflict {
		t.Fatalf("upload with a conflict = %d %s", r.Code, r.Body)
	}
	patch(fmt.Sprintf(`{"rows":{%q:{"episode":"20113"}}}`, e3))

	if r := e.do(http.MethodPost, "/api/subtitle-imports/"+im.ID+"/upload", ""); r.Code != http.StatusAccepted {
		t.Fatalf("upload = %d %s", r.Code, r.Body)
	}
	var done importOut
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		e.do(http.MethodGet, "/api/subtitle-imports/"+im.ID, "").decode(t, &done)
		if done.State == "done" {
			break
		}
	}
	if done.State != "done" || done.Uploaded != 2 {
		t.Fatalf("done = %+v", done)
	}
	w := strings.Join(e.pms.Writes(), "\n")
	for _, want := range []string{"POST /library/metadata/20112/subtitles?format=srt&title=Dark+S01E02.en.srt", "POST /library/metadata/20113/subtitles?format=srt&title=Dark+S01E03.en.srt"} {
		if !strings.Contains(w, want) {
			t.Errorf("missing upload %q in:\n%s", want, w)
		}
	}
	if strings.Contains(w, "20111/subtitles") {
		t.Errorf("the skipped episode was written:\n%s", w)
	}
	// Again: nothing left to send.
	if r := e.do(http.MethodPost, "/api/subtitle-imports/"+im.ID+"/upload", ""); r.Code != http.StatusConflict {
		t.Fatalf("second upload = %d %s", r.Code, r.Body)
	}
	// Show and movie scopes: a movie is refused, an unknown import is a 404.
	if r := e.postImport("20111", files, order); r.Code != http.StatusBadRequest {
		t.Fatalf("episode scope = %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodGet, "/api/subtitle-imports/nope", ""); r.Code != http.StatusNotFound {
		t.Fatalf("unknown = %d", r.Code)
	}
	_ = json.Valid
}
