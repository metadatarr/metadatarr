package server

import (
	"net/http"
	"testing"

	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// seedPlexSync: movie 101 with an image track (13), an optional English
// sidecar reference (11) and a French sidecar 2.5 s late (14). With analysed,
// Plex has run its voice-activity analysis: 14 can be re-timed, back on time.
func seedPlexSync(t *testing.T, analysed, reference bool) *testEnv {
	e := configured(t)
	streams := []plex.Stream{{ID: 13, StreamType: 3, Codec: "pgs", LanguageCode: "eng"},
		{ID: 14, StreamType: 3, Codec: "srt", LanguageTag: "fr", Key: "/library/streams/14", CanAutoSync: analysed}}
	if reference {
		streams = append(streams, plex.Stream{ID: 11, StreamType: 3, Codec: "srt", LanguageCode: "eng", Key: "/library/streams/11"})
	}
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1", plex.Metadata{RatingKey: "101", Type: "movie", Title: "The Matrix", Year: 1999,
		Media: []plex.Media{{ID: 401, HasVoiceActivity: analysed, Part: []plex.Part{{ID: 501, Stream: streams}}}}})
	e.pms.SetSubtitleText(11, string(subtitles.FormatSRT(track(1, 300, 0, "Hello"))))
	e.pms.SetSubtitleText(14, string(subtitles.FormatSRT(track(1, 300, 2500, "Bonjour"))))
	if analysed {
		e.pms.SetAutoSynced(14, string(subtitles.FormatSRT(track(1, 300, 0, "Bonjour"))))
	}
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}
	return e
}

type plexSyncResponse struct {
	draftResponse
	PlexSync *struct {
		Plex    int  `json:"plex"`
		Ours    *int `json:"ours"`
		Changed bool `json:"changed"`
	} `json:"plex_sync"`
}

func TestSubtitlePlexSync(t *testing.T) {
	e := seedPlexSync(t, true, true)
	var info struct {
		Streams []subtitleStream `json:"streams"`
	}
	e.do(http.MethodGet, "/api/items/101/subtitles", "").decode(t, &info)
	if len(info.Streams) != 3 || !info.Streams[1].CanAutoSync || info.Streams[0].CanAutoSync {
		t.Fatalf("streams = %+v", info.Streams)
	}

	// Kept as Plex re-timed it, compared with our alignment.
	var d plexSyncResponse
	r := e.postDraft(map[string]string{"lang": "fr", "stream": "14", "plex_sync": "1"})
	r.decode(t, &d)
	if r.Code != http.StatusCreated || d.PlexSync == nil || !d.PlexSync.Changed || d.PlexSync.Plex < 95 ||
		d.PlexSync.Ours == nil || *d.PlexSync.Ours < 95 || d.Draft.Cues[0].Start != 3000 || d.Draft.Raw[0].Start != 5500 {
		t.Fatalf("plex sync = %d %s", r.Code, r.Body)
	}
	for _, tc := range []struct {
		fields map[string]string
		want   int
	}{
		{map[string]string{"lang": "fr", "plex_sync": "1"}, http.StatusBadRequest},                 // no stream
		{map[string]string{"lang": "fr", "stream": "13", "plex_sync": "1"}, http.StatusBadRequest}, // image
		{map[string]string{"lang": "fr", "stream": "11", "plex_sync": "1"}, http.StatusBadRequest}, // canAutoSync false
	} {
		if r := e.postDraft(tc.fields); r.Code != tc.want {
			t.Errorf("create %v = %d %s, want %d", tc.fields, r.Code, r.Body, tc.want)
		}
	}
}

// With image subtitles only, Plex sync is the only way: a draft with no reference.
func TestSubtitlePlexSyncWithoutReference(t *testing.T) {
	e := seedPlexSync(t, true, false)
	var d plexSyncResponse
	r := e.postDraft(map[string]string{"lang": "fr", "stream": "14", "plex_sync": "1"})
	r.decode(t, &d)
	if r.Code != http.StatusCreated || d.PlexSync == nil || d.PlexSync.Ours != nil || d.Draft.ReferenceID != 0 ||
		d.Draft.Reference == nil || d.Draft.Cues[0].Start != 3000 {
		t.Fatalf("plex sync = %d %s", r.Code, r.Body)
	}
	if r := e.postDraft(map[string]string{"lang": "fr", "stream": "14"}); r.Code != http.StatusConflict {
		t.Errorf("our alignment without reference = %d, want 409", r.Code)
	}
}

func TestSubtitlePlexSyncNotAnalysed(t *testing.T) {
	e := seedPlexSync(t, false, true)
	if r := e.postDraft(map[string]string{"lang": "fr", "stream": "14", "plex_sync": "1"}); r.Code != http.StatusConflict {
		t.Errorf("plex sync without analysis = %d %s, want 409", r.Code, r.Body)
	}
}
