package server

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// Embedded tracks (#110): an indexed MKV is read with Range requests, an MKV
// whose Cues don't list subtitles with a background read of the whole file.
func TestEmbeddedSubtitles(t *testing.T) {
	t.Parallel()
	e := configured(t)
	mkv, err := os.ReadFile("../subtitles/testdata/subs.mkv")
	if err != nil {
		t.Fatal(err)
	}
	unindexed := bytes.ReplaceAll(mkv, []byte{0x1C, 0x53, 0xBB, 0x6B}, []byte{0x1C, 0x53, 0xBB, 0x6C})
	movie := func(key string, part int, size int) plex.Metadata {
		return plex.Metadata{RatingKey: key, Type: "movie", Title: "M" + key, Media: []plex.Media{{Part: []plex.Part{{
			ID: part, Key: "/library/parts/" + strconv.Itoa(part) + "/1/m.mkv", Container: "mkv", Size: int64(size), Stream: []plex.Stream{
				{ID: part*10 + 1, StreamType: 3, Codec: "srt", LanguageCode: "eng", Index: 1},
				{ID: part*10 + 2, StreamType: 3, Codec: "ass", LanguageTag: "fr", Index: 2},
			}}}}}}
	}
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1", movie("101", 60, len(mkv)), movie("102", 70, len(unindexed)))
	e.pms.SetPartData(60, mkv)
	e.pms.SetPartData(70, unindexed)
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}
	var info struct {
		ReferenceID int              `json:"reference_id"`
		Streams     []subtitleStream `json:"streams"`
	}
	e.do(http.MethodGet, "/api/items/101/subtitles", "").decode(t, &info)
	if info.ReferenceID != 601 || !info.Streams[0].Readable || info.Streams[0].Kind != "embedded" {
		t.Fatalf("subtitles = %+v", info)
	}

	// An embedded target-language track counts as 100 %: the check reads nothing.
	e.pms.SetPartData(60, nil)
	var c struct {
		Check subtitles.SyncCheck `json:"check"`
	}
	r := e.do(http.MethodPost, "/api/items/101/subtitles/sync", "")
	r.decode(t, &c)
	if r.Code != http.StatusOK || c.Check.Fit != subtitles.FitEmbedded || c.Check.StreamID != 602 || c.Check.Score != 100 {
		t.Fatalf("embedded check = %d %s", r.Code, r.Body)
	}
	e.pms.SetPartData(60, mkv)

	// A draft from the embedded track, scored against the embedded reference.
	draft := func(key, stream string) (int, string, draftResponse) {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("lang", "fr")
		_ = mw.WriteField("stream", stream)
		_ = mw.Close()
		req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/api/items/"+key+"/subtitles/drafts", &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		resp, err := e.c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		var d draftResponse
		_ = json.Unmarshal(body, &d)
		return resp.StatusCode, string(body), d
	}
	if code, body, d := draft("101", "602"); code != http.StatusCreated || d.Analysis.Score < 95 {
		t.Fatalf("indexed draft = %d %s", code, body)
	}
	// Cached: the file isn't read again.
	e.pms.SetPartData(60, nil)
	if code, body, _ := draft("101", "602"); code != http.StatusCreated {
		t.Fatalf("cached draft = %d %s", code, body)
	}

	// Not indexed: 409 with the progress while the whole file is read, then created.
	if code, body, _ := draft("102", "702"); code != http.StatusConflict || !strings.Contains(body, "whole file") {
		t.Fatalf("unindexed draft = %d %s", code, body)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		code, body, d := draft("102", "702")
		if code == http.StatusCreated {
			if d.Analysis.Score < 95 {
				t.Fatalf("draft after the full read = %+v", d.Analysis)
			}
			break
		}
		if code != http.StatusConflict || time.Now().After(deadline) {
			t.Fatalf("draft during the full read = %d %s", code, body)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// An item with two versions whose first one's file is gone (#108): the
// reference is read from the same track of the other version.
func TestEmbeddedReferenceFromOtherVersion(t *testing.T) {
	t.Parallel()
	e := configured(t)
	mkv, err := os.ReadFile("../subtitles/testdata/subs.mkv")
	if err != nil {
		t.Fatal(err)
	}
	part := func(id int) plex.Media {
		return plex.Media{Part: []plex.Part{{ID: id, Key: "/library/parts/" + strconv.Itoa(id) + "/1/m.mkv", Container: "mkv",
			Size: int64(len(mkv)), Stream: []plex.Stream{
				{ID: id*10 + 1, StreamType: 3, Codec: "srt", LanguageCode: "eng", Index: 1},
				{ID: id*10 + 2, StreamType: 3, Codec: "ass", LanguageTag: "fr", Index: 2},
			}}}}
	}
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1", plex.Metadata{RatingKey: "101", Type: "movie", Title: "Two versions", Media: []plex.Media{part(80), part(90)}})
	e.pms.SetPartData(90, mkv) // part 80 has no file any more
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}
	var info struct {
		ReferenceID int `json:"reference_id"`
	}
	e.do(http.MethodGet, "/api/items/101/subtitles", "").decode(t, &info)
	if info.ReferenceID != 801 {
		t.Fatalf("reference = %d, want the old version's track 801", info.ReferenceID)
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("lang", "fr")
	_ = mw.WriteField("stream", "902")
	_ = mw.Close()
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/api/items/101/subtitles/drafts", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := e.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	var d draftResponse
	_ = json.Unmarshal(body, &d)
	if resp.StatusCode != http.StatusCreated || d.Analysis.Score < 95 {
		t.Fatalf("draft with the reference on a missing file = %d %s", resp.StatusCode, body)
	}
}
