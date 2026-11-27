package server

import (
	"bytes"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vince5678/metadatarr/internal/plex"
	"github.com/vince5678/metadatarr/internal/subtitles"
)

// Embedded tracks (#110): an indexed MKV is read with Range requests, an MKV
// whose Cues don't list subtitles with a background read of the whole file.
func TestEmbeddedSubtitles(t *testing.T) {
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

	check := func(key string) (response, subtitles.SyncCheck) {
		var c struct {
			Check subtitles.SyncCheck `json:"check"`
		}
		r := e.do(http.MethodPost, "/api/items/"+key+"/subtitles/sync", "")
		if r.Code == http.StatusOK {
			r.decode(t, &c)
		}
		return r, c.Check
	}
	r, c := check("101")
	if r.Code != http.StatusOK || c.Status != subtitles.SyncChecked || c.StreamID != 602 || c.ReferenceID != 601 || c.Score < 95 {
		t.Fatalf("indexed check = %d %s", r.Code, r.Body)
	}
	// Cached: the file isn't read again.
	e.pms.SetPartData(60, nil)
	if r, c := check("101"); r.Code != http.StatusOK || c.Status != subtitles.SyncChecked {
		t.Fatalf("cached check = %d %s", r.Code, r.Body)
	}

	// Not indexed: 409 with the progress while the whole file is read, then checked.
	if r, _ := check("102"); r.Code != http.StatusConflict || !strings.Contains(r.Body, "whole file") {
		t.Fatalf("unindexed check = %d %s", r.Code, r.Body)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		r, c := check("102")
		if r.Code == http.StatusOK {
			if c.Status != subtitles.SyncChecked || c.Score < 95 {
				t.Fatalf("check after the full read = %+v", c)
			}
			break
		}
		if r.Code != http.StatusConflict || time.Now().After(deadline) {
			t.Fatalf("check during the full read = %d %s", r.Code, r.Body)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
