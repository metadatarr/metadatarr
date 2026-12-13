package server

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// The ✦ AI check job (#157): it scores the subtitle Plex has (sync as it is and
// the AI's confidence), stores the score for the list, and writes nothing to Plex.
func TestAICheckJob(t *testing.T) {
	t.Parallel()
	e := configured(t)
	ref := string(subtitles.FormatSRT(track(1, 300, 0, "Hello")))
	fr := func(text string) string { return string(subtitles.FormatSRT(track(1, 300, 0, text))) }
	movie := func(key string, external bool) plex.Metadata {
		n, _ := strconv.Atoi(key)
		streams := []plex.Stream{{ID: n, StreamType: 3, Codec: "srt", LanguageCode: "eng", Key: "/library/streams/" + key}}
		if external {
			streams = append(streams, plex.Stream{ID: n + 1000, StreamType: 3, Codec: "srt", LanguageCode: "fra", Key: "/library/streams/" + strconv.Itoa(n+1000)})
		}
		return plex.Metadata{RatingKey: key, Type: "movie", Title: "Movie " + key, Year: 2000, Guids: []plex.GUID{{ID: "imdb://tt" + key}},
			Media: []plex.Media{{ID: 300 + n, Part: []plex.Part{{ID: 400 + n, File: "/movies/Movie." + key + ".mkv", Stream: streams}}}}}
	}
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1", movie("501", true), movie("502", true), movie("503", false))
	for _, id := range []int{501, 502, 503} {
		e.pms.SetSubtitleText(id, ref)
	}
	e.pms.SetSubtitleText(1501, fr("Bonjour"))
	e.pms.SetSubtitleText(1502, fr("Partiel"))
	e.scanAll()

	if r := e.do(http.MethodPost, "/api/subtitles/check", `{"keys":["501"]}`); r.Code != http.StatusConflict {
		t.Fatalf("without AI = %d %s", r.Code, r.Body)
	}
	e.do(http.MethodPut, "/api/settings", `{"openrouter_api_key":"sk-or-key"}`)
	e.ai.Reply = fakeAICheck
	if r := e.do(http.MethodPost, "/api/subtitles/check", `{"keys":[]}`); r.Code != http.StatusBadRequest {
		t.Errorf("no keys = %d", r.Code)
	}
	writes := len(e.pms.Writes())
	if r := e.do(http.MethodPost, "/api/subtitles/check", `{"keys":["501","502","503"]}`); r.Code != http.StatusAccepted {
		t.Fatalf("start = %d %s", r.Code, r.Body)
	}
	var job checkJob
	for deadline := time.Now().Add(10 * time.Second); ; {
		var body struct{ Job checkJob }
		_ = json.Unmarshal([]byte(e.do(http.MethodGet, "/api/subtitles/check", "").Body), &body)
		if job = body.Job; job.State == "done" || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if job.State != "done" || len(job.Items) != 3 {
		t.Fatalf("job = %+v", job)
	}
	got := map[string]string{}
	for _, it := range job.Items {
		got[it.RatingKey] = it.Status
		if it.Check != nil {
			got[it.RatingKey] += " " + it.Check.Verdict + " " + strconv.Itoa(it.Check.Score)
		}
	}
	// 501: in sync (100) and a match at 0.9 → 95; 502: partial, capped at 84; 503: no French subtitle.
	if got["501"] != "done match 95" || got["502"] != "done partial 84" || got["503"] != "skipped" {
		t.Errorf("items = %v", got)
	}
	if n := len(e.pms.Writes()); n != writes {
		t.Errorf("Plex writes = %d, want %d: the AI check only reads", n, writes)
	}
	// The score shows on the list, for the track it was made on.
	var ov struct{ Items []subtitles.OverviewRow }
	_ = json.Unmarshal([]byte(e.do(http.MethodGet, "/api/subtitles", "").Body), &ov)
	for _, r := range ov.Items {
		if r.RatingKey == "501" && (r.AICheck == nil || r.AICheck.Score != 95) {
			t.Errorf("list row 501 ai_check = %+v", r.AICheck)
		}
	}
	// One job at a time; it is listed on the Jobs page.
	jobs := e.do(http.MethodGet, "/api/jobs", "").Body
	if !strings.Contains(jobs, `"kind":"ai_check"`) || !strings.Contains(jobs, "median score") {
		t.Errorf("jobs = %s", jobs)
	}
}
