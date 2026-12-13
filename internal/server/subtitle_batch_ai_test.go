package server

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/ai/aitest"
	"github.com/metadatarr/metadatarr/internal/opensubtitles/opensubtitlestest"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// fakeAICheck answers the AI check (#94) from the subtitle lines it is sent:
// "Wrong" lines are another film, "Partiel" lines a partial match.
func fakeAICheck(req ai.ChatRequest) aitest.Answer {
	text := req.Messages[0].Content
	switch {
	case !strings.HasPrefix(text, "Subtitle check."):
		return aitest.Answer{Text: "draft"}
	case strings.Contains(text, "|Wrong|"):
		return aitest.Answer{Text: `{"verdict":"wrong_file","confidence":0.95,"reason":"Another film.","bad":[0,1]}`, Cost: 0.001}
	case strings.Contains(text, "|Partiel|"):
		return aitest.Answer{Text: "```json\n" + `{"verdict":"partial","confidence":0.9,"reason":"Some lines differ.","bad":[3]}` + "\n```", Cost: 0.001}
	}
	return aitest.Answer{Text: `{"verdict":"match","confidence":0.9,"reason":"Same lines.","bad":[]}`, Cost: 0.001}
}

func TestSubtitleBatchAIChecks(t *testing.T) {
	t.Parallel()
	e := configured(t)
	ref := string(subtitles.FormatSRT(track(1, 300, 0, "Hello")))
	file := func(text string) string { return string(subtitles.FormatSRT(track(1, 300, -800, text))) }
	movie := func(key string) plex.Metadata {
		n, _ := strconv.Atoi(key)
		return plex.Metadata{RatingKey: key, Type: "movie", Title: "Movie " + key, Year: 2000, Guids: []plex.GUID{{ID: "imdb://tt" + key}},
			Media: []plex.Media{{ID: 300 + n, Part: []plex.Part{{ID: 400 + n, File: "/movies/Movie." + key + ".1080p.BluRay.mkv",
				Stream: []plex.Stream{{ID: n, StreamType: 3, Codec: "srt", LanguageCode: "eng", Key: "/library/streams/" + key}}}}}}}
	}
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1", movie("201"), movie("202"), movie("203"), movie("204"))
	for _, id := range []int{201, 202, 203, 204} {
		e.pms.SetSubtitleText(id, ref)
	}
	e.opensubs.Add(
		opensubtitlestest.Sub{FileID: 1, FileName: "a.srt", Release: "Movie.201.1080p.BluRay", Language: "fr", IMDbID: "201", Text: file("Bonjour")},
		opensubtitlestest.Sub{FileID: 2, FileName: "b.srt", Release: "Movie.202.1080p.BluRay", Language: "fr", IMDbID: "202", Text: file("Partiel")},
		opensubtitlestest.Sub{FileID: 3, FileName: "c1.srt", Release: "Movie.203.1080p.BluRay", Language: "fr", IMDbID: "203", Text: file("Wrong")},
		opensubtitlestest.Sub{FileID: 4, FileName: "c2.srt", Release: "Movie.203.WEB", Language: "fr", IMDbID: "203", Text: file("Bonjour")},
		opensubtitlestest.Sub{FileID: 5, FileName: "d.srt", Release: "Movie.204.1080p.BluRay", Language: "fr", IMDbID: "204", Text: file("Wrong")},
	)
	e.do(http.MethodPut, "/api/settings", `{"opensubtitles_api_key":"os-key","opensubtitles_username":"neo","opensubtitles_password":"zion"}`)
	e.scanAll()
	keys := `{"keys":["201","202","203","204"],"mode":"ai_checks","ai_fix":true}`

	if r := e.do(http.MethodPost, "/api/subtitles/batch", `{"keys":["201"],"mode":"auto"}`); r.Code != http.StatusBadRequest {
		t.Errorf("unknown mode = %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodPost, "/api/subtitles/batch", keys); r.Code != http.StatusConflict || !strings.Contains(r.Body, "AI is not set up") {
		t.Fatalf("AI checks without AI = %d %s", r.Code, r.Body)
	}
	e.do(http.MethodPut, "/api/settings", `{"openrouter_api_key":"sk-or-key"}`)
	e.ai.Reply = fakeAICheck
	if r := e.do(http.MethodPost, "/api/subtitles/batch", keys); r.Code != http.StatusOK {
		t.Fatalf("start = %d %s", r.Code, r.Body)
	}
	b := e.waitBatch()
	if b.Batch.State != subtitles.BatchDone || b.Batch.Mode != subtitles.BatchAIChecks || !b.Batch.AIFix {
		t.Fatalf("batch = %+v", b.Batch)
	}
	// 201: in sync and a match at 0.9: written to Plex with no review.
	if it := batchItem(t, b, "201"); it.Status != subtitles.BatchWritten || it.AIScore < subtitles.AutoWriteScore ||
		it.AIVerdict != "match" || it.SavedAt == "" {
		t.Errorf("201 = %+v", it)
	}
	// 202: partial: capped at 84, waits for review.
	if it := batchItem(t, b, "202"); it.Status != subtitles.BatchReady || it.AIScore != 84 || it.AIVerdict != "partial" ||
		it.AIReason != "Some lines differ." || it.SavedAt != "" {
		t.Errorf("202 = %+v", it)
	}
	// 203: the first file is another film, the next one is written.
	if it := batchItem(t, b, "203"); it.Status != subtitles.BatchWritten || it.Tried != 2 || it.Release != "Movie.203.WEB" {
		t.Errorf("203 = %+v", it)
	}
	// 204: its only file is another film.
	if it := batchItem(t, b, "204"); it.Status != subtitles.BatchSkipped || it.DraftID != "" || !strings.Contains(it.Reason, "another film") {
		t.Errorf("204 = %+v", it)
	}
	// Written: the French track is on the item in Plex, the English one still selected.
	for key, want := range map[string]int{"201": 1, "202": 0, "203": 1, "204": 0} {
		n := 0
		var info struct {
			Streams []struct {
				Kind, Language string
				Selected       bool
			} `json:"streams"`
		}
		e.do(http.MethodGet, "/api/items/"+key+"/subtitles?lang=fr", "").decode(t, &info)
		for _, x := range info.Streams {
			if x.Language == "fr" && x.Kind == "external" {
				n++
				if x.Selected {
					t.Errorf("%s: the written track was left selected", key)
				}
			}
		}
		if n != want {
			t.Errorf("%s: %d French tracks on Plex, want %d (%+v)", key, n, want, info.Streams)
		}
	}
	// Origin (#100): the draft says the AI checks wrote it, not checked yet; Keep marks it.
	var info struct {
		Drafts []subtitles.Draft `json:"drafts"`
	}
	e.do(http.MethodGet, "/api/items/201/subtitles?lang=fr", "").decode(t, &info)
	if len(info.Drafts) != 1 || info.Drafts[0].WrittenBy != subtitles.WrittenByAIChecks || info.Drafts[0].AIScore < subtitles.AutoWriteScore ||
		info.Drafts[0].CheckedAt != "" || info.Drafts[0].PlexStreamID == 0 {
		t.Fatalf("201 drafts = %+v", info.Drafts)
	}
	var kept draftResponse
	if r := e.do(http.MethodPost, "/api/items/201/subtitles/drafts/"+info.Drafts[0].ID+"/keep", ""); r.Code != http.StatusOK {
		t.Fatalf("keep = %d %s", r.Code, r.Body)
	} else if r.decode(t, &kept); kept.Draft.CheckedAt == "" {
		t.Errorf("kept = %+v", kept.Draft)
	}
	// A draft never written can't be kept.
	b = e.waitBatch()
	if r := e.do(http.MethodPost, "/api/items/202/subtitles/drafts/"+batchItem(t, b, "202").DraftID+"/keep", ""); r.Code != http.StatusConflict {
		t.Errorf("keep an unsaved draft = %d %s", r.Code, r.Body)
	}
}

// The threshold is a setting (#102): at 96 a file scoring 95 waits for review.
func TestSubtitleBatchAIChecksMin(t *testing.T) {
	t.Parallel()
	e := configured(t)
	n := 301
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1", plex.Metadata{RatingKey: "301", Type: "movie", Title: "Movie 301", Year: 2000, Guids: []plex.GUID{{ID: "imdb://tt301"}},
		Media: []plex.Media{{ID: n, Part: []plex.Part{{ID: 400 + n, File: "/movies/Movie.301.1080p.BluRay.mkv",
			Stream: []plex.Stream{{ID: n, StreamType: 3, Codec: "srt", LanguageCode: "eng", Key: "/library/streams/301"}}}}}}})
	e.pms.SetSubtitleText(n, string(subtitles.FormatSRT(track(1, 300, 0, "Hello"))))
	e.opensubs.Add(opensubtitlestest.Sub{FileID: 1, FileName: "a.srt", Release: "Movie.301.1080p.BluRay", Language: "fr", IMDbID: "301",
		Text: string(subtitles.FormatSRT(track(1, 300, -800, "Bonjour")))})
	e.do(http.MethodPut, "/api/settings", `{"opensubtitles_api_key":"os-key","opensubtitles_username":"neo","opensubtitles_password":"zion",`+
		`"openrouter_api_key":"sk-or-key","subtitle_ai_checks_min":"96"}`)
	if r := e.do(http.MethodPut, "/api/settings", `{"subtitle_ai_checks_min":"60"}`); r.Code != http.StatusBadRequest {
		t.Errorf("threshold 60 = %d %s", r.Code, r.Body)
	}
	e.scanAll()
	e.ai.Reply = fakeAICheck
	if r := e.do(http.MethodPost, "/api/subtitles/batch", `{"keys":["301"],"mode":"ai_checks"}`); r.Code != http.StatusOK {
		t.Fatalf("start = %d %s", r.Code, r.Body)
	}
	if it := batchItem(t, e.waitBatch(), "301"); it.Status != subtitles.BatchReady || it.AIScore != 95 {
		t.Errorf("301 = %+v", it)
	}
}
