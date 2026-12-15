package server

import (
	"bytes"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/ai/aitest"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// Reading a PGS track's text with AI (#104): an estimate first, then on a
// click the pictures are cut out of the MKV and read; the track then serves
// as a text reference, so it can be translated.
func TestPGSText(t *testing.T) {
	t.Parallel()
	e := configured(t)
	mkv, err := os.ReadFile("../subtitles/testdata/pgs.mkv")
	if err != nil {
		t.Fatal(err)
	}
	movie := func(key string, part int) plex.Metadata {
		return plex.Metadata{RatingKey: key, Type: "movie", Title: "M" + key, Media: []plex.Media{{Part: []plex.Part{{
			ID: part, Key: "/library/parts/" + strconv.Itoa(part) + "/1/m.mkv", Container: "mkv", Size: int64(len(mkv)), Stream: []plex.Stream{
				{ID: part*10 + 1, StreamType: 3, Codec: "pgs", LanguageCode: "eng", Index: 0},
			}}}}}}
	}
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1", movie("101", 60), movie("102", 70))
	e.pms.SetPartData(60, mkv)
	e.pms.SetPartData(70, mkv)
	e.do(http.MethodPut, "/api/settings", `{"openrouter_api_key":"sk-or-key","ai_subtitle_mix":"custom"}`)
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}
	unsure := 0 // the second picture's data URL length: answered as unsure
	e.ai.Reply = func(req ai.ChatRequest) aitest.Answer {
		if strings.HasPrefix(req.Messages[0].Content, "Subtitle pictures.") {
			return aitest.CaptionReader(unsure)(req)
		}
		return fakeSubtitleModel(req)
	}
	type pgsView struct {
		State    string                 `json:"state"`
		Estimate *ai.ImageTextEstimate  `json:"estimate"`
		Text     *subtitles.AIImageText `json:"text"`
		Unsure   int                    `json:"unsure"`
		Progress *imageRead             `json:"progress"`
	}
	var v pgsView
	r := e.do(http.MethodGet, "/api/items/101/subtitles/pgs/601", "")
	r.decode(t, &v)
	if r.Code != http.StatusOK || v.State != "none" || v.Estimate == nil || v.Estimate.Captions != 3 || v.Estimate.Cost <= 0 {
		t.Fatalf("before = %d %s", r.Code, r.Body)
	}
	if n := len(e.ai.Chats()); n != 0 {
		t.Fatalf("the estimate asked the model %d times", n)
	}
	// The translation estimate says what reading the text would cost.
	r = e.do(http.MethodGet, "/api/items/101/subtitles/translate?lang=fr", "")
	if r.Code != http.StatusConflict || !strings.Contains(r.Body, `"pgs":{`) || !strings.Contains(r.Body, `"stream":601`) {
		t.Fatalf("translate estimate = %d %s", r.Code, r.Body)
	}

	// The pictures, as the model gets them: the second one is the unsure one.
	caps, err := subtitles.ReadPGSCaptions(t.Context(), bytes.NewReader(mkv), 0)
	if err != nil || len(caps) != 3 {
		t.Fatalf("captions = %d, %v", len(caps), err)
	}
	unsure = len("data:image/png;base64,") + (len(caps[1].PNG)+2)/3*4

	wait := func(key, stream string) pgsView {
		t.Helper()
		var v pgsView
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			v = pgsView{}
			e.do(http.MethodGet, "/api/items/"+key+"/subtitles/pgs/"+stream, "").decode(t, &v)
			// "none" until the background read has started (#199: a race on a busy runner).
			if v.State != "reading" && v.State != "none" {
				break
			}
		}
		return v
	}
	if r := e.do(http.MethodPost, "/api/items/101/subtitles/pgs/601", ""); r.Code != http.StatusAccepted {
		t.Fatalf("read = %d %s", r.Code, r.Body)
	}
	v = wait("101", "601")
	if v.State != "ready" || v.Text == nil || len(v.Text.Lines) != 3 || v.Unsure != 1 || v.Text.Lines[1].Sure ||
		v.Text.Lines[0].Start != 1000 || v.Text.Lines[0].End != 3000 || !strings.HasPrefix(v.Text.Lines[0].Text, "Caption ") {
		t.Fatalf("after = %+v %+v", v, v.Text)
	}
	readCost := v.Text.Cost
	if r := e.do(http.MethodPost, "/api/items/101/subtitles/pgs/601", ""); r.Code != http.StatusConflict {
		t.Errorf("read again without again = %d", r.Code)
	}
	// Its pictures, and a fix.
	r = e.do(http.MethodGet, "/api/items/101/subtitles/pgs/601/pictures/1", "")
	if img, err := png.Decode(strings.NewReader(r.Body)); r.Code != http.StatusOK || err != nil || img.Bounds().Dx() != 60 {
		t.Errorf("picture = %d %v", r.Code, err)
	}
	if r := e.do(http.MethodPatch, "/api/items/101/subtitles/pgs/601/lines/1", `{"text":"Then ring it."}`); r.Code != http.StatusOK ||
		!strings.Contains(r.Body, `"fixed":true`) {
		t.Errorf("fix = %d %s", r.Code, r.Body)
	}

	// The track is now a text reference: picked, readable, translatable.
	var info struct {
		ReferenceID int              `json:"reference_id"`
		Streams     []subtitleStream `json:"streams"`
	}
	e.do(http.MethodGet, "/api/items/101/subtitles?lang=fr", "").decode(t, &info)
	if info.ReferenceID != 601 || !info.Streams[0].AIText || info.Streams[0].TimingOnly {
		t.Fatalf("streams = %+v", info)
	}
	var est estimateResponse
	r = e.do(http.MethodGet, "/api/items/101/subtitles/translate?lang=fr", "")
	r.decode(t, &est)
	if r.Code != http.StatusOK || est.ReferenceID != 601 || est.Estimate.Cues != 3 {
		t.Errorf("translate estimate after reading = %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodPost, "/api/items/101/subtitles/translate", `{"lang":"fr","mode":"now"}`); r.Code != http.StatusAccepted ||
		!strings.Contains(r.Body, `"job"`) {
		t.Fatalf("translate = %d %s", r.Code, r.Body)
	}

	// The next estimate is the real cost per caption of that read (#106).
	r = e.do(http.MethodGet, "/api/items/102/subtitles/pgs/701", "")
	v = pgsView{}
	r.decode(t, &v)
	if v.State != "none" || v.Estimate == nil || v.Estimate.Calibrated != 1 {
		t.Fatalf("calibrated estimate = %d %s", r.Code, r.Body)
	}
	if readCost <= 0 || math.Abs(v.Estimate.Cost-readCost) > 1e-9 { // the same 3 captions
		t.Errorf("calibrated cost = %v, the read cost %v", v.Estimate.Cost, readCost)
	}

	// The plan's Start on a PGS-only item reads first, then translates.
	r = e.do(http.MethodPost, "/api/items/102/subtitles/translate", `{"lang":"fr","mode":"now","read_images":true}`)
	if r.Code != http.StatusAccepted || !strings.Contains(r.Body, `"reading_stream":701`) {
		t.Fatalf("translate with read_images = %d %s", r.Code, r.Body)
	}
	if v := wait("102", "701"); v.State != "ready" {
		t.Fatalf("read before translating = %+v", v)
	}
	var jobs struct {
		Jobs []ai.Job `json:"jobs"`
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && len(jobs.Jobs) < 2; time.Sleep(20 * time.Millisecond) {
		e.do(http.MethodGet, "/api/jobs", "").decode(t, &jobs)
	}
	if len(jobs.Jobs) != 2 {
		t.Errorf("jobs = %+v", jobs.Jobs)
	}
}

// A PGS reference's caption pictures (#170): cut out of the file for the
// moment asked, without AI, as the film draws them (transparent PNG).
func TestPGSCaptionPicture(t *testing.T) {
	t.Parallel()
	e := configured(t)
	mkv, err := os.ReadFile("../subtitles/testdata/pgs.mkv")
	if err != nil {
		t.Fatal(err)
	}
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1", plex.Metadata{RatingKey: "101", Type: "movie", Title: "M", Media: []plex.Media{{Part: []plex.Part{{
		ID: 60, Key: "/library/parts/60/1/m.mkv", Container: "mkv", Size: int64(len(mkv)), Stream: []plex.Stream{
			{ID: 601, StreamType: 3, Codec: "pgs", LanguageCode: "eng", Index: 0},
			{ID: 602, StreamType: 3, Codec: "srt", LanguageCode: "eng", Index: 1},
		}}}}}})
	e.pms.SetPartData(60, mkv)
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}
	caps, err := subtitles.ReadPGSCaptions(t.Context(), bytes.NewReader(mkv), 0)
	if err != nil || len(caps) != 3 {
		t.Fatalf("captions = %d, %v", len(caps), err)
	}
	for _, c := range []struct {
		at    int
		code  int
		width int
	}{
		{caps[0].Start, http.StatusOK, 0},
		{(caps[1].Start + caps[1].End) / 2, http.StatusOK, 1},
		{caps[0].Start, http.StatusOK, 0}, // from memory
		{caps[2].End + 60_000, http.StatusNotFound, -1},
	} {
		r := e.do(http.MethodGet, "/api/items/101/subtitles/pgs/601/caption?at="+strconv.Itoa(c.at), "")
		if r.Code != c.code {
			t.Fatalf("at %d = %d %s", c.at, r.Code, r.Body)
		}
		if c.width < 0 {
			continue
		}
		img, err := png.Decode(strings.NewReader(r.Body))
		if err != nil {
			t.Fatalf("at %d: %v", c.at, err)
		}
		want, _ := png.Decode(bytes.NewReader(caps[c.width].PNG))
		if img.Bounds() != want.Bounds() {
			t.Errorf("at %d: %v, want %v", c.at, img.Bounds(), want.Bounds())
		}
		if img.ColorModel() != color.NRGBAModel {
			t.Errorf("at %d: %T, want the film's colours with alpha", c.at, img)
		}
	}
	for _, c := range []struct{ path, want string }{
		{"/api/items/101/subtitles/pgs/602/caption?at=1000", "not one of this item's PGS"},
		{"/api/items/101/subtitles/pgs/601/caption?at=x", "milliseconds"},
	} {
		if r := e.do(http.MethodGet, c.path, ""); r.Code != http.StatusBadRequest || !strings.Contains(r.Body, c.want) {
			t.Errorf("%s = %d %s", c.path, r.Code, r.Body)
		}
	}
	if n := len(e.ai.Chats()); n != 0 {
		t.Errorf("asked the model %d times", n)
	}
}
