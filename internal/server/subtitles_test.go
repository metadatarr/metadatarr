package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/opensubtitles/opensubtitlestest"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// track makes n cues with irregular gaps, shifted by off ms.
func track(seed uint64, n, off int, text string) []subtitles.Cue {
	rng := rand.New(rand.NewPCG(seed, 3))
	out := make([]subtitles.Cue, n)
	t := 3000
	for i := range out {
		d := 1000 + rng.IntN(2500)
		out[i] = subtitles.Cue{Start: t + off, End: t + d + off, Text: text}
		t += d + 300 + rng.IntN(5000)
	}
	return out
}

// seedSubtitles: a French library with a movie that has an English sidecar
// (11), an embedded English track (12, selected) and a PGS track (13).
func seedSubtitles(e *testEnv) {
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1", plex.Metadata{RatingKey: "101", Type: "movie", Title: "The Matrix", Year: 1999,
		Media: []plex.Media{{ID: 401, Part: []plex.Part{{ID: 501, Stream: []plex.Stream{
			{ID: 10, StreamType: 2, LanguageCode: "eng"},
			{ID: 11, StreamType: 3, Codec: "srt", LanguageCode: "eng", Key: "/library/streams/11"},
			{ID: 12, StreamType: 3, Codec: "srt", LanguageCode: "eng", Selected: true},
			{ID: 13, StreamType: 3, Codec: "pgs", LanguageCode: "eng"},
		}}}}}})
	e.pms.SetSubtitleText(11, string(subtitles.FormatSRT(track(1, 300, 0, "Hello"))))
}

func (e *testEnv) uploadDraft(file []byte, fields map[string]string) response {
	e.t.Helper()
	return e.uploadDraftTo("101", file, fields)
}

func (e *testEnv) uploadDraftTo(key string, file []byte, fields map[string]string) response {
	e.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		_ = mw.WriteField(k, v)
	}
	fw, _ := mw.CreateFormFile("file", "matrix.fr.srt")
	_, _ = fw.Write(file)
	_ = mw.Close()
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/api/items/"+key+"/subtitles/drafts", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := e.c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return response{Code: resp.StatusCode, Body: string(b)}
}

type draftResponse struct {
	Draft    subtitles.Draft  `json:"draft"`
	Analysis subtitles.Report `json:"analysis"`
	Poor     bool             `json:"poor"`
}

func TestSubtitleStudio(t *testing.T) {
	t.Parallel()
	e := configured(t)
	seedSubtitles(e)
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}

	var info struct {
		Lang        string           `json:"lang"`
		ReferenceID int              `json:"reference_id"`
		HasLang     bool             `json:"has_lang"`
		Streams     []subtitleStream `json:"streams"`
	}
	e.do(http.MethodGet, "/api/items/101/subtitles", "").decode(t, &info)
	if info.Lang != "fr" || info.ReferenceID != 11 || info.HasLang || len(info.Streams) != 3 ||
		info.Streams[0].Kind != "external" || info.Streams[1].Kind != "embedded" || info.Streams[2].Kind != "image" {
		t.Fatalf("subtitles = %+v", info)
	}

	// A French file 2.5 s late: aligned back, good score.
	r := e.uploadDraft(subtitles.FormatSRT(track(1, 300, 2500, "Bonjour")), map[string]string{"lang": "fr"})
	if r.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", r.Code, r.Body)
	}
	var d draftResponse
	r.decode(t, &d)
	if d.Poor || d.Analysis.Score < 95 || d.Draft.ReferenceID != 11 || len(d.Draft.Fit.Segments) != 1 ||
		d.Draft.Fit.Segments[0].Offset != -2500 || d.Draft.Raw[0].Start != 5500 || d.Draft.Cues[0].Start != 3000 {
		t.Fatalf("draft = score %d poor %v fit %+v", d.Analysis.Score, d.Poor, d.Draft.Fit)
	}
	base := "/api/items/101/subtitles/drafts/" + d.Draft.ID

	// Edit: the client sends the whole list; the server sorts it.
	cues := append([]subtitles.Cue{}, d.Draft.Cues...)
	cues[0].Text = "Salut"
	cues[0], cues[1] = cues[1], cues[0]
	body, _ := json.Marshal(map[string]any{"cues": cues})
	r = e.do(http.MethodPatch, base, string(body))
	r.decode(t, &d)
	if r.Code != http.StatusOK || d.Draft.Cues[0].Text != "Salut" {
		t.Fatalf("edit = %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodGet, base+"/file", ""); r.Code != http.StatusOK || !strings.HasPrefix(r.Body, "1\r\n00:00:03,000 --> ") {
		t.Fatalf("file = %d %q", r.Code, r.Body[:min(len(r.Body), 60)])
	}

	// Save: uploaded as "The Matrix.fr.srt", the selection restored to 12.
	r = e.do(http.MethodPost, base+"/save", `{}`)
	if r.Code != http.StatusOK {
		t.Fatalf("save = %d %s", r.Code, r.Body)
	}
	var detail struct {
		Item struct {
			SubtitleLanguages []string `json:"subtitle_languages"`
		} `json:"item"`
	}
	r.decode(t, &detail)
	var saved draftResponse
	e.do(http.MethodGet, base, "").decode(t, &saved)
	if saved.Draft.WrittenBy != subtitles.WrittenByYou || saved.Draft.CheckedAt == "" || saved.Draft.AIScore != -1 {
		t.Errorf("saved draft origin = %q %q %d", saved.Draft.WrittenBy, saved.Draft.CheckedAt, saved.Draft.AIScore)
	}
	if !strings.Contains(strings.Join(detail.Item.SubtitleLanguages, ","), "fr") {
		t.Errorf("subtitle languages = %v", detail.Item.SubtitleLanguages)
	}
	writes := strings.Join(e.pms.Writes(), "\n")
	for _, want := range []string{"POST /library/metadata/101/subtitles?format=srt&title=The+Matrix.fr.srt",
		"PUT /library/parts/501?allParts=1&subtitleStreamID=12"} {
		if !strings.Contains(writes, want) {
			t.Errorf("writes lack %q:\n%s", want, writes)
		}
	}
	e.do(http.MethodGet, base, "").decode(t, &d)
	if d.Draft.PlexStreamID == 0 || d.Draft.SavedAt == "" ||
		e.pms.SubtitleText(d.Draft.PlexStreamID) != string(subtitles.FormatSRT(d.Draft.Cues)) {
		t.Errorf("saved draft = stream %d at %q", d.Draft.PlexStreamID, d.Draft.SavedAt)
	}

	// Saved again as forced and SDH: the flags go before the language, which
	// Plex reads from the last tag (".sdh" would be Southern Kurdish, #128).
	if r := e.do(http.MethodPost, base+"/save", `{"forced":true,"hearing_impaired":true}`); r.Code != http.StatusOK {
		t.Fatalf("save forced SDH = %d %s", r.Code, r.Body)
	}
	if w := strings.Join(e.pms.Writes(), "\n"); !strings.Contains(w, "title=The+Matrix+%28forced%2C+SDH%29.fr.srt") {
		t.Errorf("no forced SDH upload in:\n%s", w)
	}
	var listed struct{ Streams []subtitleStream }
	e.do(http.MethodGet, base, "").decode(t, &d)
	e.do(http.MethodGet, "/api/items/101/subtitles?lang=fr", "").decode(t, &listed)
	if i := slices.IndexFunc(listed.Streams, func(x subtitleStream) bool { return x.ID == d.Draft.PlexStreamID }); i < 0 || listed.Streams[i].Language != "fr" {
		t.Errorf("forced SDH stream %d not in French: %+v", d.Draft.PlexStreamID, listed.Streams)
	}

	// Another film's subtitle: poor sync, saved only with override.
	r = e.uploadDraft(subtitles.FormatSRT(track(9, 300, 0, "Autre")), map[string]string{"lang": "fr", "reference": "11"})
	r.decode(t, &d)
	if !d.Poor {
		t.Fatalf("wrong film not poor: score %d", d.Analysis.Score)
	}
	poor := "/api/items/101/subtitles/drafts/" + d.Draft.ID
	if r := e.do(http.MethodPost, poor+"/save", `{}`); r.Code != http.StatusConflict {
		t.Errorf("poor save = %d %s, want 409", r.Code, r.Body)
	}
	if r := e.do(http.MethodPost, poor+"/align", `{"reference_id":11}`); r.Code != http.StatusOK {
		t.Errorf("realign = %d %s", r.Code, r.Body)
	}

	for _, tc := range []struct {
		fields map[string]string
		file   string
		want   int
	}{
		{map[string]string{"lang": "fr", "reference": "12"}, "1\n00:00:01,000 --> 00:00:02,000\nx\n", http.StatusBadRequest}, // embedded
		{map[string]string{"lang": "fr", "reference": "13"}, "1\n00:00:01,000 --> 00:00:02,000\nx\n", http.StatusBadRequest}, // image
		{map[string]string{"lang": "french"}, "1\n00:00:01,000 --> 00:00:02,000\nx\n", http.StatusBadRequest},
		{map[string]string{"lang": "fr"}, "not a subtitle", http.StatusBadRequest},
	} {
		if r := e.uploadDraft([]byte(tc.file), tc.fields); r.Code != tc.want {
			t.Errorf("create %v = %d %s, want %d", tc.fields, r.Code, r.Body, tc.want)
		}
	}
	if r := e.do(http.MethodPatch, poor, `{"cues":[{"start":5,"end":1,"text":"x"}]}`); r.Code != http.StatusBadRequest {
		t.Errorf("bad cue = %d", r.Code)
	}
	if r := e.do(http.MethodDelete, poor, ""); r.Code != http.StatusNoContent {
		t.Errorf("delete = %d", r.Code)
	}
	if r := e.do(http.MethodGet, poor, ""); r.Code != http.StatusNotFound {
		t.Errorf("deleted draft = %d", r.Code)
	}
}

func TestSubtitleStudioRequiresSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, p := range []string{"/api/items/101/subtitles", "/api/items/101/subtitles/drafts/x"} {
		if r := e.do(http.MethodGet, p, ""); r.Code != http.StatusUnauthorized {
			t.Errorf("%s = %d, want 401", p, r.Code)
		}
	}
}

func TestSubtitleSyncOverview(t *testing.T) {
	t.Parallel()
	e := configured(t)
	en := func(id int, key string) plex.Stream {
		return plex.Stream{ID: id, StreamType: 3, Codec: "srt", LanguageCode: "eng", Key: key}
	}
	fr := func(id int, key string, forced bool) plex.Stream {
		return plex.Stream{ID: id, StreamType: 3, Codec: "srt", LanguageTag: "fr", Key: key, Forced: forced}
	}
	movie := func(key, title string, streams ...plex.Stream) plex.Metadata {
		return plex.Metadata{RatingKey: key, Type: "movie", Title: title,
			Media: []plex.Media{{Part: []plex.Part{{ID: 500, Stream: streams}}}}}
	}
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1",
		movie("101", "A desync", plex.Stream{ID: 1, StreamType: 2, LanguageCode: "eng"}, en(11, "/library/streams/11"), fr(21, "/library/streams/21", false), fr(22, "/library/streams/22", true)),
		movie("102", "B missing", en(12, "/library/streams/12")),
		movie("103", "C embedded", en(13, "/library/streams/13"), fr(23, "", false)),
		movie("104", "D in sync", en(14, "/library/streams/14"), fr(24, "/library/streams/24", false)),
		movie("105", "E no reference", fr(25, "/library/streams/25", false)),
		movie("106", "F images only", plex.Stream{ID: 16, StreamType: 3, Codec: "pgs", LanguageCode: "eng"}))
	ref := track(1, 300, 0, "Hello")
	for _, id := range []int{11, 12, 13, 14} {
		e.pms.SetSubtitleText(id, string(subtitles.FormatSRT(ref)))
	}
	e.pms.SetSubtitleText(21, string(subtitles.FormatSRT(track(1, 300, 4000, "Bonjour"))))
	e.pms.SetSubtitleText(24, string(subtitles.FormatSRT(track(1, 300, 0, "Bonjour"))))
	e.pms.SetSubtitleText(25, string(subtitles.FormatSRT(track(1, 300, 0, "Bonjour"))))
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}

	type overview struct {
		Items []struct {
			RatingKey string               `json:"rating_key"`
			Lang      string               `json:"lang"`
			HasLang   bool                 `json:"has_lang"`
			Audio     []string             `json:"audio"`
			Embedded  []string             `json:"embedded"`
			External  []string             `json:"external"`
			Source    string               `json:"source"`
			Check     *subtitles.SyncCheck `json:"check"`
			State     string               `json:"state"`
		} `json:"items"`
		Threshold int `json:"threshold"`
	}
	var o overview
	e.do(http.MethodGet, "/api/subtitles", "").decode(t, &o)
	if len(o.Items) != 6 || o.Threshold != 80 || o.Items[1].HasLang || !o.Items[0].HasLang || o.Items[0].Check != nil {
		t.Fatalf("overview before checks = %+v", o)
	}
	// The forced track 22 is not listed; the embedded fr track of 103 scores 100 % unread.
	if a, c := o.Items[0], o.Items[2]; fmt.Sprint(a.Audio, a.Embedded, a.External) != "[en] [] [en fr]" ||
		fmt.Sprint(c.Embedded, c.External) != "[fr] [en]" || c.Source != "embedded" || c.Check == nil || c.Check.Score != 100 {
		t.Errorf("track kinds = %+v / %+v", a, c)
	}
	states := func() string {
		var s []string
		for _, it := range o.Items {
			s = append(s, it.State)
		}
		return strings.Join(s, " ")
	}
	if got := states(); got != "unchecked missing synced unchecked unchecked missing" {
		t.Errorf("states before checks = %s", got)
	}

	// A re-check of selected rows runs in the background; the overview lists those still waiting.
	if r := e.do(http.MethodPost, "/api/subtitles/recheck", `{"keys":["101","104"]}`); r.Code != http.StatusAccepted {
		t.Fatalf("recheck = %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodPost, "/api/subtitles/recheck", `{"keys":[]}`); r.Code != http.StatusBadRequest {
		t.Errorf("recheck nothing = %d", r.Code)
	}
	if r := e.do(http.MethodGet, "/api/subtitles", ""); !strings.Contains(r.Body, `"measuring":[`) {
		t.Errorf("measuring is not a list: %.200s", r.Body)
	}
	var m struct {
		Measuring []string `json:"measuring"`
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		m.Measuring = nil
		e.do(http.MethodGet, "/api/subtitles", "").decode(t, &m)
		if len(m.Measuring) == 0 || time.Now().After(deadline) {
			break
		}
	}
	o.Items = nil
	e.do(http.MethodGet, "/api/subtitles", "").decode(t, &o)
	if got := states(); len(m.Measuring) != 0 || got != "desync missing synced synced unchecked missing" {
		t.Errorf("after re-checking 101 and 104: %s (still measuring %v)", got, m.Measuring)
	}

	// The background measure reads them all, without a click.
	bg := e.deps
	bg.SyncMeasureIdle = time.Hour
	bgSrv := httptest.NewServer(New(testUI(), bg))
	t.Cleanup(bgSrv.Close)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		e.do(http.MethodGet, "/api/subtitles", "").decode(t, &o)
		if o.Items[1].Check != nil && o.Items[5].Check != nil && !strings.Contains(states(), "unchecked") || time.Now().After(deadline) {
			break
		}
	}
	if got := states(); got != "desync missing synced synced no_reference missing_no_ref" {
		t.Errorf("states after the background measure = %s", got)
	}
	if n := len(e.pms.Writes()); n != 0 {
		t.Errorf("the background measure wrote to Plex: %v", e.pms.Writes())
	}

	want := map[string]struct {
		status       string
		stream       int
		lowScore     bool // as-is score below 80
		alignedAbove bool // aligned score at least 95
	}{
		"101": {subtitles.SyncChecked, 21, true, true}, // the forced track 22 is skipped
		"102": {subtitles.SyncMissing, 0, true, false},
		"103": {subtitles.SyncChecked, 23, false, true}, // embedded: 100 %, not read
		"104": {subtitles.SyncChecked, 24, false, true},
		"105": {subtitles.SyncNoReference, 25, true, false},
		"106": {subtitles.SyncMissing, 0, true, false},
	}
	for key, w := range want {
		var res struct {
			Check subtitles.SyncCheck `json:"check"`
		}
		r := e.do(http.MethodPost, "/api/items/"+key+"/subtitles/sync", "")
		r.decode(t, &res)
		c := res.Check
		if r.Code != http.StatusOK || c.Status != w.status || c.StreamID != w.stream ||
			(c.Score < 80) != w.lowScore || (c.AlignedScore >= 95) != w.alignedAbove {
			t.Errorf("check %s = %d %+v", key, r.Code, c)
		}
	}
	e.do(http.MethodGet, "/api/subtitles", "").decode(t, &o)
	// 102 has no fr subtitle but an English text track to time a new one against.
	if c := o.Items[1].Check; c == nil || c.Status != subtitles.SyncMissing || c.ReferenceLang != "en" || c.Fit != "" {
		t.Errorf("missing check: %+v", c)
	}
	if c := o.Items[5].Check; c == nil || c.Status != subtitles.SyncMissing || c.Fit != subtitles.FitNoReference {
		t.Errorf("missing check, image subtitles only: %+v", c)
	}
	if o.Items[0].Check == nil || o.Items[0].Check.Fit != "-4.0 s" || o.Items[0].Source != "external" ||
		o.Items[0].Check.ReferenceLang != "en" || o.Items[0].Check.ReferenceKind != "external" ||
		o.Items[2].Check == nil || o.Items[2].Check.StreamID != 23 || o.Items[2].Source != "embedded" {
		t.Errorf("overview after checks: %+v", o.Items[0].Check)
	}
	if n := len(e.pms.Writes()); n != 0 {
		t.Errorf("sync checks wrote to Plex: %v", e.pms.Writes())
	}

	// Fix the desynced track: a draft from the Plex track, aligned.
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("lang", "fr")
	_ = mw.WriteField("stream", "21")
	_ = mw.Close()
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/api/items/101/subtitles/drafts", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := e.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var d draftResponse
	_ = json.NewDecoder(resp.Body).Decode(&d)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || d.Draft.Source != "Plex track #21" || d.Analysis.Score < 95 {
		t.Fatalf("draft from track = %d %+v", resp.StatusCode, d.Draft.Source)
	}
	// Saving it measures the sync again, on the new (newest) track.
	if r := e.do(http.MethodPost, "/api/items/101/subtitles/drafts/"+d.Draft.ID+"/save", `{}`); r.Code != http.StatusOK {
		t.Fatalf("save = %d %s", r.Code, r.Body)
	}
	e.do(http.MethodGet, "/api/subtitles", "").decode(t, &o)
	if c := o.Items[0].Check; c == nil || c.StreamID <= 22 || c.Score < 95 || o.Items[0].Source != "external" {
		t.Errorf("check after save: %+v", c)
	}

	// A movie that had no subtitle: saving one measures it at once.
	buf.Reset()
	mw = multipart.NewWriter(&buf)
	_ = mw.WriteField("lang", "fr")
	fw, _ := mw.CreateFormFile("file", "b.srt")
	_, _ = fw.Write(subtitles.FormatSRT(track(1, 300, 0, "Bonjour")))
	_ = mw.Close()
	req, _ = http.NewRequest(http.MethodPost, e.srv.URL+"/api/items/102/subtitles/drafts", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if resp, err = e.c.Do(req); err != nil {
		t.Fatal(err)
	}
	_ = json.NewDecoder(resp.Body).Decode(&d)
	_ = resp.Body.Close()
	if r := e.do(http.MethodPost, "/api/items/102/subtitles/drafts/"+d.Draft.ID+"/save", `{}`); r.Code != http.StatusOK {
		t.Fatalf("save on 102 = %d %s", r.Code, r.Body)
	}
	e.do(http.MethodGet, "/api/subtitles", "").decode(t, &o)
	if c := o.Items[1].Check; c == nil || c.Status != subtitles.SyncChecked || c.Score < 95 {
		t.Errorf("check after saving on a movie with no subtitle: %+v", c)
	}
}

// The upload lands on the first part, which had no subtitle: the selection
// Plex gives it is undone too.
func TestSubtitleSaveRestoresPartWithoutSubtitles(t *testing.T) {
	t.Parallel()
	e := configured(t)
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1", plex.Metadata{RatingKey: "101", Type: "movie", Title: "Two versions",
		Media: []plex.Media{
			{ID: 401, Part: []plex.Part{{ID: 501, Stream: []plex.Stream{{ID: 10, StreamType: 2, LanguageCode: "eng"}}}}},
			{ID: 402, Part: []plex.Part{{ID: 502, Stream: []plex.Stream{
				{ID: 11, StreamType: 3, Codec: "srt", LanguageCode: "eng", Key: "/library/streams/11"}}}}},
		}})
	e.pms.SetSubtitleText(11, string(subtitles.FormatSRT(track(1, 200, 0, "Hello"))))
	e.scanAll()
	r := e.uploadDraft(subtitles.FormatSRT(track(1, 200, 1000, "Bonjour")), map[string]string{"lang": "fr"})
	var d draftResponse
	r.decode(t, &d)
	if r := e.do(http.MethodPost, "/api/items/101/subtitles/drafts/"+d.Draft.ID+"/save", `{}`); r.Code != http.StatusOK {
		t.Fatalf("save = %d %s", r.Code, r.Body)
	}
	if w := strings.Join(e.pms.Writes(), "\n"); !strings.Contains(w, "PUT /library/parts/501?allParts=1&subtitleStreamID=0") {
		t.Errorf("selection on part 501 not undone:\n%s", w)
	}
}

// Episodes (#21): listed by show and season, sync-checked, and saved like movies.
func TestSubtitleStudioEpisodes(t *testing.T) {
	t.Parallel()
	e := configured(t)
	en := func(id int) plex.Stream {
		return plex.Stream{ID: id, StreamType: 3, Codec: "srt", LanguageCode: "eng", Key: fmt.Sprintf("/library/streams/%d", id)}
	}
	episode := func(key, title string, index int, streams ...plex.Stream) plex.Metadata {
		return plex.Metadata{RatingKey: key, Type: "episode", Title: title, Index: index, ParentIndex: 1,
			Media: []plex.Media{{Part: []plex.Part{{ID: 600 + index, Stream: streams}}}}}
	}
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1", plex.Metadata{RatingKey: "101", Type: "movie", Title: "Zodiac"})
	e.pms.AddSection(plex.Section{Key: "2", Type: "show", Title: "Séries", Language: "fr-FR"})
	e.pms.SetItems("2", plex.Metadata{RatingKey: "201", Type: "show", Title: "Dark", Guids: []plex.GUID{{ID: "imdb://tt5753856"}}})
	e.pms.SetChildren("201", plex.Metadata{RatingKey: "2011", Type: "season", Title: "Season 1", Index: 1})
	e.pms.SetChildren("2011",
		episode("20112", "Lies", 2, en(12)),
		episode("20111", "Secrets", 1, en(11), plex.Stream{ID: 21, StreamType: 3, Codec: "srt", LanguageTag: "fr", Key: "/library/streams/21"}))
	ref := track(1, 300, 0, "Hello")
	e.pms.SetSubtitleText(11, string(subtitles.FormatSRT(ref)))
	e.pms.SetSubtitleText(12, string(subtitles.FormatSRT(ref)))
	e.pms.SetSubtitleText(21, string(subtitles.FormatSRT(track(1, 300, 4000, "Bonjour"))))
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}

	var o struct {
		Items []subtitles.OverviewRow `json:"items"`
	}
	e.do(http.MethodGet, "/api/subtitles", "").decode(t, &o)
	var got []string
	for _, r := range o.Items {
		got = append(got, fmt.Sprintf("%s %s %s/%s S%dE%d %v", r.RatingKey, r.Type, r.ShowKey, r.SeasonKey, r.SeasonIndex, r.EpisodeIndex, r.HasLang))
	}
	// By show (or title), then season and episode number.
	if want := "[20111 episode 201/2011 S1E1 true 20112 episode 201/2011 S1E2 false 101 movie / S0E0 false]"; fmt.Sprint(got) != want {
		t.Fatalf("overview = %v, want %s", got, want)
	}
	if o.Items[0].ShowTitle != "Dark" {
		t.Errorf("show title = %q", o.Items[0].ShowTitle)
	}

	var res struct {
		Check subtitles.SyncCheck `json:"check"`
	}
	r := e.do(http.MethodPost, "/api/items/20111/subtitles/sync", "")
	r.decode(t, &res)
	if r.Code != http.StatusOK || res.Check.Status != subtitles.SyncChecked || res.Check.StreamID != 21 ||
		res.Check.Score >= 80 || res.Check.AlignedScore < 95 {
		t.Fatalf("episode sync check = %d %+v", r.Code, res.Check)
	}

	var detail struct {
		Item struct {
			Parent *struct {
				RatingKey string `json:"rating_key"`
			} `json:"parent"`
			Show *struct{ RatingKey, Title string } `json:"show"`
		} `json:"item"`
	}
	e.do(http.MethodGet, "/api/items/20112", "").decode(t, &detail)
	if detail.Item.Parent == nil || detail.Item.Parent.RatingKey != "2011" || detail.Item.Show == nil || detail.Item.Show.Title != "Dark" {
		t.Errorf("episode detail parent/show = %+v", detail.Item)
	}

	// Studio on the episode with no French subtitle: draft, then save, named after the show.
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("lang", "fr")
	fw, _ := mw.CreateFormFile("file", "dark.srt")
	_, _ = fw.Write(subtitles.FormatSRT(track(1, 300, 2500, "Bonjour")))
	_ = mw.Close()
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/api/items/20112/subtitles/drafts", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := e.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var d draftResponse
	_ = json.NewDecoder(resp.Body).Decode(&d)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || d.Draft.ReferenceID != 12 || d.Analysis.Score < 95 {
		t.Fatalf("episode draft = %d ref %d score %d", resp.StatusCode, d.Draft.ReferenceID, d.Analysis.Score)
	}
	if r := e.do(http.MethodPost, "/api/items/20112/subtitles/drafts/"+d.Draft.ID+"/save", `{}`); r.Code != http.StatusOK {
		t.Fatalf("episode save = %d %s", r.Code, r.Body)
	}
	if w := strings.Join(e.pms.Writes(), "\n"); !strings.Contains(w, "POST /library/metadata/20112/subtitles?format=srt&title=Dark+S01E02.fr.srt") {
		t.Errorf("episode upload:\n%s", w)
	}
	e.do(http.MethodGet, "/api/subtitles", "").decode(t, &o)
	if c := o.Items[1].Check; c == nil || c.Status != subtitles.SyncChecked || c.Score < 95 {
		t.Errorf("episode check after save: %+v", c)
	}

	// OpenSubtitles files this episode under its show: found by the show's id and its numbers.
	e.opensubs.Add(opensubtitlestest.Sub{FileID: 7, FileName: "dark.s01e02.srt", Release: "Dark.S01E02.WEB", Language: "fr",
		ParentIMDbID: "5753856", Season: 1, Episode: 2, Text: string(subtitles.FormatSRT(ref))})
	e.do(http.MethodPut, "/api/settings", `{"opensubtitles_api_key":"os-key","opensubtitles_username":"neo","opensubtitles_password":"zion"}`)
	if r := e.do(http.MethodGet, "/api/items/20112/subtitles/candidates?lang=fr", ""); !strings.Contains(r.Body, "Dark.S01E02.WEB") {
		t.Errorf("episode candidates by the show's id = %d %s", r.Code, r.Body)
	}
	// Without ids of its own, the episode is searched by its show's ids first, never
	// by a free-text query on its file name, which finds any show's S01E02 (#172).
	for _, q := range e.opensubs.RequestsSoFar() {
		if strings.HasPrefix(q, "GET /subtitles?") && strings.Contains(q, "query=") {
			t.Errorf("free-text search before the show's ids: %s", q)
		}
	}
}
