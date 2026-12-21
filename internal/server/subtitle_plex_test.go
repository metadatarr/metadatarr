package server

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/subtitles"
	"github.com/metadatarr/metadatarr/internal/tmdb/tmdbtest"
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
		Media: []plex.Media{{ID: 401, HasVoiceActivity: analysed, Duration: filmMS(14), Part: []plex.Part{{ID: 501, File: `D:\Films\The.Matrix.1999.mkv`, Stream: streams}}}}})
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

// filmMS: the fixture film lasts 5 min past track 14's last line.
func filmMS(int) int { c := track(1, 300, 2500, ""); return c[len(c)-1].End + 300_000 }

type plexSyncResponse struct {
	draftResponse
	PlexSync *struct {
		Plex    *int `json:"plex"`
		Ours    *int `json:"ours"`
		Changed bool `json:"changed"`
	} `json:"plex_sync"`
}

func TestSubtitlePlexSync(t *testing.T) {
	t.Parallel()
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
	if r.Code != http.StatusCreated || d.PlexSync == nil || !d.PlexSync.Changed || d.PlexSync.Plex == nil || *d.PlexSync.Plex < 95 ||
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
	t.Parallel()
	e := seedPlexSync(t, true, false)
	var d plexSyncResponse
	r := e.postDraft(map[string]string{"lang": "fr", "stream": "14", "plex_sync": "1"})
	r.decode(t, &d)
	if r.Code != http.StatusCreated || d.PlexSync == nil || d.PlexSync.Ours != nil || d.PlexSync.Plex != nil ||
		d.Draft.ReferenceID != 0 || d.Draft.Reference == nil || d.Draft.Cues[0].Start != 3000 {
		t.Fatalf("plex sync = %d %s", r.Code, r.Body)
	}
	// Not scored against nothing: judged on the film's length, so it saves without the override.
	var pv struct {
		Poor   bool                   `json:"poor"`
		Length *subtitles.LengthCheck `json:"length"`
	}
	r.decode(t, &pv)
	if pv.Length == nil || !pv.Length.OK || pv.Poor {
		t.Errorf("plex sync length check = %s", r.Body)
	}
	if r := e.do(http.MethodPost, "/api/items/101/subtitles/drafts/"+d.Draft.ID+"/save", `{}`); r.Code != http.StatusOK {
		t.Errorf("save plex sync without reference = %d %s", r.Code, r.Body)
	}
	// Without Plex sync, nothing to align against: the track is kept as is.
	r = e.postDraft(map[string]string{"lang": "fr", "stream": "14"})
	r.decode(t, &d)
	if r.Code != http.StatusCreated || d.Draft.ReferenceID != 0 || len(d.Draft.Fit.Segments) != 0 ||
		!slices.Equal(d.Draft.Cues, d.Draft.Raw) {
		t.Errorf("draft without reference = %d %s", r.Code, r.Body)
	}
	// It is judged on the film's length instead of a sync score.
	var lv struct {
		Poor   bool                   `json:"poor"`
		Length *subtitles.LengthCheck `json:"length"`
		Draft  subtitles.Draft        `json:"draft"`
	}
	r.decode(t, &lv)
	if lv.Length == nil || !lv.Length.OK || lv.Poor || lv.Length.Film != filmMS(14) {
		t.Errorf("length check = %s", r.Body)
	}
	// A film far longer than the subtitle: poor, and saving needs the override.
	e.pms.SetItems("1", plex.Metadata{RatingKey: "101", Type: "movie", Title: "The Matrix", Year: 1999,
		Media: []plex.Media{{ID: 401, Duration: 3 * filmMS(14), Part: []plex.Part{{ID: 501, File: `D:\Films\The.Matrix.1999.mkv`,
			Stream: []plex.Stream{{ID: 14, StreamType: 3, Codec: "srt", LanguageTag: "fr", Key: "/library/streams/14"}}}}}}})
	r = e.postDraft(map[string]string{"lang": "fr", "stream": "14"})
	r.decode(t, &lv)
	if lv.Length == nil || lv.Length.OK || !lv.Poor {
		t.Fatalf("short subtitle = %s", r.Body)
	}
	if r := e.do(http.MethodPost, "/api/items/101/subtitles/drafts/"+lv.Draft.ID+"/save", `{}`); r.Code != http.StatusConflict ||
		!strings.Contains(r.Body, "length check") {
		t.Errorf("save without override = %d %s", r.Code, r.Body)
	}
}

// The studio's chips: each external French track scored against the
// reference; an external track can be deleted from Plex, never an image or
// embedded one.
func TestSubtitleScoresAndDeleteStream(t *testing.T) {
	t.Parallel()
	e := seedPlexSync(t, false, true)
	var sc struct {
		ReferenceID int            `json:"reference_id"`
		Scores      map[string]int `json:"scores"`
		Drift       map[string]struct {
			Aligned int                    `json:"aligned"`
			Points  []subtitles.DriftPoint `json:"points"`
		} `json:"drift"`
	}
	r := e.do(http.MethodGet, "/api/items/101/subtitles/scores?lang=fr", "")
	r.decode(t, &sc)
	if r.Code != http.StatusOK || sc.ReferenceID != 11 || len(sc.Scores) != 1 || sc.Scores["14"] <= 0 || sc.Scores["14"] >= 95 {
		t.Errorf("scores = %d %s", r.Code, r.Body)
	}
	if d := sc.Drift["14"]; d.Aligned <= sc.Scores["14"] || len(d.Points) < 2 || d.Points[0].Late == 0 {
		t.Errorf("drift = %+v", d)
	}
	// The lines of a text track, to read them; not those of an image one.
	if r := e.do(http.MethodGet, "/api/items/101/subtitles/streams/11", ""); r.Code != http.StatusOK || !strings.Contains(r.Body, `"text"`) {
		t.Errorf("lines = %d %s", r.Code, r.Body)
	}
	for _, id := range []string{"13", "x"} {
		if r := e.do(http.MethodGet, "/api/items/101/subtitles/streams/"+id, ""); r.Code != http.StatusBadRequest {
			t.Errorf("lines of %s = %d %s", id, r.Code, r.Body)
		}
	}

	// Plex refusing: the reason, not a bare "refused".
	for status, want := range map[int]string{http.StatusForbidden: "Allow media deletion", http.StatusInternalServerError: "delete the file on disk"} {
		e.pms.SetDeleteStatus(status)
		if r := e.do(http.MethodDelete, "/api/items/101/subtitles/streams/14", ""); r.Code < 400 || !strings.Contains(r.Body, want) {
			t.Errorf("Plex answering %d = %d %s", status, r.Code, r.Body)
		}
	}
	e.pms.SetDeleteStatus(0)
	for _, tc := range []struct {
		id   string
		want int
	}{
		{"x", http.StatusBadRequest},
		{"13", http.StatusBadRequest}, // image, part of the file
		{"999", http.StatusNotFound},
		{"14", http.StatusOK},
		{"14", http.StatusNotFound}, // gone
	} {
		if r := e.do(http.MethodDelete, "/api/items/101/subtitles/streams/"+tc.id, ""); r.Code != tc.want {
			t.Errorf("delete %s = %d %s, want %d", tc.id, r.Code, r.Body, tc.want)
		}
	}
	if w := strings.Join(e.pms.Writes(), "\n"); w != strings.Repeat("DELETE /library/streams/14\n", 2)+"DELETE /library/streams/14" { // two refused, one done
		t.Errorf("writes = %q", w)
	}
	var info struct {
		Streams []subtitleStream `json:"streams"`
		Files   []string         `json:"files"`
	}
	e.do(http.MethodGet, "/api/items/101/subtitles", "").decode(t, &info)
	if len(info.Streams) != 2 || slices.ContainsFunc(info.Streams, func(x subtitleStream) bool { return x.ID == 14 }) {
		t.Errorf("streams after delete = %+v", info.Streams)
	}
	if !slices.Equal(info.Files, []string{"The.Matrix.1999.mkv"}) {
		t.Errorf("files = %q, want the name only", info.Files)
	}
	if r := newEnv(t).do(http.MethodDelete, "/api/items/101/subtitles/streams/14", ""); r.Code != http.StatusUnauthorized {
		t.Errorf("delete without a session = %d, want 401", r.Code)
	}
}

func TestSubtitlePlexSyncNotAnalysed(t *testing.T) {
	t.Parallel()
	e := seedPlexSync(t, false, true)
	if r := e.postDraft(map[string]string{"lang": "fr", "stream": "14", "plex_sync": "1"}); r.Code != http.StatusConflict {
		t.Errorf("plex sync without analysis = %d %s, want 409", r.Code, r.Body)
	}
	voice := func() bool {
		var v struct {
			VoiceActivity bool `json:"voice_activity"`
		}
		r := e.do(http.MethodGet, "/api/items/101/subtitles?lang=fr", "")
		r.decode(t, &v)
		return v.VoiceActivity
	}
	if voice() {
		t.Fatal("voice_activity before the analysis")
	}
	// No route asks Plex to analyse the voice any more (#121): nothing to click.
	if r := e.do(http.MethodPost, "/api/items/101/subtitles/voice-activity", ""); r.Code < 400 {
		t.Errorf("analyse = %d %s", r.Code, r.Body)
	}
	if w := e.pms.Writes(); len(w) != 0 {
		t.Errorf("writes = %v", w)
	}
}

// Write it by hand: the reference's timing with empty lines; only written lines reach Plex.
func TestSubtitleBlankDraft(t *testing.T) {
	t.Parallel()
	e := seedPlexSync(t, false, true)
	var d draftResponse
	r := e.postDraft(map[string]string{"lang": "fr", "blank": "1"})
	r.decode(t, &d)
	if r.Code != http.StatusCreated || d.Draft.ReferenceID != 11 || len(d.Draft.Cues) != len(d.Draft.Reference) ||
		d.Draft.Cues[0].Start != d.Draft.Reference[0].Start || d.Draft.Cues[0].Text != "" {
		t.Fatalf("blank draft = %d %.300s", r.Code, r.Body)
	}
	cues := d.Draft.Cues
	cues[0].Text = "Bonjour"
	body, _ := json.Marshal(map[string]any{"cues": cues})
	base := "/api/items/101/subtitles/drafts/" + d.Draft.ID
	if r := e.do(http.MethodPatch, base, string(body)); r.Code != http.StatusOK {
		t.Fatalf("edit = %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodGet, base+"/file", ""); r.Code != http.StatusOK || strings.Count(r.Body, "-->") != 1 || !strings.Contains(r.Body, "Bonjour") {
		t.Errorf("file = %d %q", r.Code, r.Body)
	}
	// Without a reference there is no timing to start from.
	e = seedPlexSync(t, false, false)
	if r := e.postDraft(map[string]string{"lang": "fr", "blank": "1"}); r.Code != http.StatusConflict {
		t.Errorf("blank without reference = %d %s", r.Code, r.Body)
	}
}

// Without a reference (#73): a small Plex shift on a track that names the
// film's characters validates it; a new file resets that; a track Plex leaves
// unchanged is not validated; "Mark as validated" sets it by hand.
func TestSubtitleValidatedWithoutReference(t *testing.T) {
	t.Parallel()
	e := configured(t)
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	item := func(id int) {
		e.pms.SetItems("1", plex.Metadata{RatingKey: "101", Type: "movie", Title: "The Matrix", Year: 1999, Guids: []plex.GUID{{ID: "tmdb://603"}},
			Media: []plex.Media{{ID: 401, HasVoiceActivity: true, Duration: filmMS(14), Part: []plex.Part{{ID: 501, Stream: []plex.Stream{
				{ID: 13, StreamType: 3, Codec: "pgs", LanguageCode: "eng"},
				{ID: id, StreamType: 3, Codec: "srt", LanguageTag: "fr", Key: "/library/streams/" + strconv.Itoa(id), CanAutoSync: true}}}}}}})
	}
	item(14)
	e.pms.SetSubtitleText(14, string(subtitles.FormatSRT(track(1, 300, 500, "Bonjour Neo"))))
	e.pms.SetAutoSynced(14, string(subtitles.FormatSRT(track(1, 300, 0, "Bonjour Neo")))) // Plex: −0.5 s
	e.tmdb.Add(tmdbtest.Entry{Kind: "movie", ID: 603, Title: "The Matrix", Year: 1999, Language: "en",
		Characters: []string{"Neo", "Trinity", "Morpheus"}})
	e.do(http.MethodPut, "/api/settings", `{"tmdb_token":"tmdb-token"}`)
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}
	state := func() (string, string) {
		e.do(http.MethodPost, "/api/items/101/subtitles/sync", "")
		var o struct{ Items []subtitles.OverviewRow }
		e.do(http.MethodGet, "/api/subtitles", "").decode(t, &o)
		return o.Items[0].State, o.Items[0].Validated
	}
	type syncResult struct {
		PlexSync struct {
			Changed   bool                `json:"changed"`
			ShiftMS   int                 `json:"shift_ms"`
			Validated bool                `json:"validated"`
			Names     subtitles.NameMatch `json:"names"`
		} `json:"plex_sync"`
	}
	if s, _ := state(); s != subtitles.StateNoReference {
		t.Fatalf("before = %s", s)
	}
	var d syncResult
	e.postDraft(map[string]string{"lang": "fr", "stream": "14", "plex_sync": "1"}).decode(t, &d)
	if p := d.PlexSync; !p.Changed || p.ShiftMS != -500 || !p.Validated || p.Names.Verdict != subtitles.FilmRight {
		t.Fatalf("plex sync = %+v", p)
	}
	if s, v := state(); s != subtitles.StateValidated || v != "auto" {
		t.Errorf("after plex sync = %s %q", s, v)
	}

	// Another file (a new stream): no longer validated. Plex finds no match for it.
	item(15)
	e.pms.SetSubtitleText(15, string(subtitles.FormatSRT(track(1, 300, 500, "Bonjour"))))
	e.pms.SetAutoSynced(15, string(subtitles.FormatSRT(track(1, 300, 500, "Bonjour"))))
	if s, _ := state(); s != subtitles.StateNoReference {
		t.Errorf("new file = %s", s)
	}
	d = syncResult{}
	e.postDraft(map[string]string{"lang": "fr", "stream": "15", "plex_sync": "1"}).decode(t, &d)
	if p := d.PlexSync; p.Changed || p.Validated || p.Names.Verdict != subtitles.FilmWrong {
		t.Errorf("unchanged = %+v", p)
	}
	if s, _ := state(); s != subtitles.StateNoReference {
		t.Errorf("after unchanged plex sync = %s", s)
	}

	// By hand.
	if r := e.do(http.MethodPost, "/api/items/101/subtitles/validated", `{"lang":"fr","stream":0}`); r.Code != http.StatusBadRequest {
		t.Errorf("no stream = %d", r.Code)
	}
	if r := e.do(http.MethodPost, "/api/items/101/subtitles/validated", `{"lang":"fr","stream":15}`); r.Code != http.StatusOK {
		t.Fatalf("validate = %d %s", r.Code, r.Body)
	}
	if s, v := state(); s != subtitles.StateValidated || v != "manual" {
		t.Errorf("after manual = %s %q", s, v)
	}
	var info struct {
		Validated int `json:"validated"`
	}
	if e.do(http.MethodGet, "/api/items/101/subtitles?lang=fr", "").decode(t, &info); info.Validated != 15 {
		t.Errorf("studio validated = %d", info.Validated)
	}
}
