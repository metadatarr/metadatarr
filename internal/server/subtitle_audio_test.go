package server

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/ai/aitest"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/plex/plextest"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// audioModel plays speech-to-text (see seedAudio), the correction (names: none to
// fix), the AI checks and the translation pipeline.
func audioModel(req ai.ChatRequest) aitest.Answer {
	user := req.Messages[len(req.Messages)-1].Content
	switch {
	case strings.Contains(user, "made by speech recognition"):
		return aitest.Answer{Text: `{"verdict":"match","confidence":0.95,"reason":"reads as dialogue"}`, Cost: 0.001}
	case strings.Contains(user, "misheard names"):
		return aitest.Answer{Text: `{"names": {"Numbr": "Number"}}`, Cost: 0.0001}
	}
	return fakeSubtitleModel(req)
}

// seedAudio: The Matrix (101) with an English and a French audio track, 20
// transcoded segments of 4 s, and a French library: nothing to translate from.
func seedAudio(t *testing.T) *testEnv {
	t.Helper()
	e := configured(t)
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1", plex.Metadata{RatingKey: "101", Type: "movie", Title: "The Matrix", Year: 1999,
		Media: []plex.Media{{ID: 401, Duration: 80000, Part: []plex.Part{{ID: 501, Stream: []plex.Stream{
			{ID: 10, StreamType: 2, LanguageCode: "eng", Codec: "ac3", Channels: 6, Selected: true},
			{ID: 20, StreamType: 2, LanguageCode: "fra", Codec: "ac3", Channels: 2},
		}}}}}})
	e.pms.Segments = 20
	e.pms.SegmentTS = plextest.AudioTS([]byte("audio"))
	e.do(http.MethodPut, "/api/settings", `{"openrouter_api_key":"sk-or-key","ai_subtitle_mix":"custom"}`)
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}
	e.ai.STTModels = []ai.Model{{ID: ai.DefaultListenModel, Name: "Whisper", Pricing: ai.Pricing{Prompt: "0.0000075", Completion: "0"}}}
	e.ai.Transcribe = func(_, _, _ string, _ []byte) ai.Transcription {
		var tr ai.Transcription
		tr.Usage.Cost = 0.0004
		for k := range 20 {
			for i, w := range strings.Fields(fmt.Sprintf("Where is Numbr %d going?", k)) {
				at := float64(k)*3 + 0.5 + float64(i)*0.3
				tr.Words = append(tr.Words, ai.Word{Word: w, Start: at, End: at + 0.25})
			}
		}
		return tr
	}
	e.ai.Reply = audioModel
	return e
}

func TestSubtitlesFromAudio(t *testing.T) {
	t.Parallel()
	e := seedAudio(t)

	// The plan: the audio tracks, the one in the original language, the cost; no AI request.
	var plan struct {
		Estimate struct {
			Cost    float64 `json:"cost"`
			Minutes float64 `json:"Minutes"`
			Steps   []struct {
				Step string  `json:"step"`
				Cost float64 `json:"cost"`
			} `json:"steps"`
		} `json:"estimate"`
		Audio struct {
			Tracks   []audioTrack `json:"tracks"`
			Stream   int          `json:"stream"`
			Language string       `json:"language"`
		} `json:"audio"`
		Outputs []string `json:"outputs"`
	}
	r := e.do(http.MethodGet, "/api/items/101/subtitles/translate?source=audio&lang=fr", "")
	r.decode(t, &plan)
	if r.Code != http.StatusOK || len(plan.Audio.Tracks) != 2 || plan.Audio.Stream != 10 || plan.Audio.Language != "en" ||
		len(plan.Estimate.Steps) < 3 || plan.Estimate.Steps[0].Step != "listen" || plan.Estimate.Cost <= 0 || len(e.ai.Chats()) != 0 {
		t.Fatalf("plan = %d %+v (%s)", r.Code, plan, r.Body)
	}
	if fmt.Sprint(plan.Outputs) != "[target audio]" {
		t.Errorf("outputs = %v", plan.Outputs)
	}
	if got := e.do(http.MethodGet, "/api/items/101/subtitles/translate?source=audio&audio_stream=99", "").Code; got != http.StatusBadRequest {
		t.Errorf("unknown track = %d", got)
	}

	// Start: listens (the French track asked for), corrects, translates, writes both subtitles.
	job, tr := e.translate(`{"lang":"fr","source":"audio","audio_stream":10,"mode":"now","auto_write":true}`)
	if tr.Draft.Lang != "fr" || len(tr.Draft.Cues) != 20 || tr.Draft.Cues[0].Text != "FR Where is Number 0 going?" ||
		tr.Draft.SavedAt == "" || tr.Draft.WrittenBy != subtitles.WrittenByAIChecks || tr.Draft.AIScore < 85 {
		t.Fatalf("draft = %+v", tr.Draft)
	}
	if got := e.pms.AudioStreams; len(got) != 1 || got[0] != "10" {
		t.Errorf("audio stream asked of Plex = %q", got)
	}
	if len(e.pms.ClipStops) != 1 {
		t.Errorf("the transcode session is stopped: %v", e.pms.ClipStopsSoFar())
	}
	posts := 0
	for _, w := range e.pms.Writes() {
		if strings.HasPrefix(w, "POST /library/metadata/101/subtitles") {
			posts++
		}
	}
	if posts != 2 {
		t.Errorf("uploads = %d, want 2 (what is said, and French): %v", posts, e.pms.Writes())
	}
	if !strings.HasPrefix(tr.Draft.Source, aiAudioPrefix) || job.Step != ai.StepReady && job.State != ai.JobReady {
		t.Errorf("source %q", tr.Draft.Source)
	}

	// The review: what was heard and corrected, and the job.
	var rv struct {
		Audio struct {
			Heard []audioHeard `json:"heard"`
			Lang  string       `json:"lang"`
		} `json:"audio"`
	}
	e.do(http.MethodGet, "/api/items/101/subtitles/drafts/"+tr.Draft.ID+"/ai", "").decode(t, &rv)
	if rv.Audio.Lang != "en" || len(rv.Audio.Heard) != 20 || rv.Audio.Heard[3].Heard != "Where is Numbr 3 going?" || !strings.Contains(rv.Audio.Heard[3].Why, "Numbr → Number") {
		t.Errorf("review = %+v", rv.Audio)
	}
}

func TestSubtitlesFromAudioSameLanguageInReview(t *testing.T) {
	t.Parallel()
	e := seedAudio(t)
	// Without auto_write, nothing goes to Plex: both subtitles wait in review.
	_, tr := e.translate(`{"lang":"fr","source":"audio","audio_stream":20,"mode":"now"}`)
	if tr.Draft.SavedAt != "" || len(e.pms.Writes()) != 0 {
		t.Errorf("written without auto_write: %+v %v", tr.Draft.SavedAt, e.pms.Writes())
	}
	// The French track: what is said is the library's language, one subtitle, no translation.
	if tr.Draft.Lang != "fr" || len(tr.Draft.Reference) != 0 || tr.Draft.Cues[0].Text != "Where is Number 0 going?" {
		t.Errorf("draft = lang %q reference %d cue %q", tr.Draft.Lang, len(tr.Draft.Reference), tr.Draft.Cues[0].Text)
	}

	// Written from Review: it has nothing to be compared with, but its times are the audio's.
	if r := e.do(http.MethodPost, "/api/items/101/subtitles/drafts/"+tr.Draft.ID+"/save", `{}`); r.Code != http.StatusOK {
		t.Fatalf("save = %d %s", r.Code, r.Body)
	}
	var o struct {
		Items []subtitles.OverviewRow `json:"items"`
	}
	e.do(http.MethodGet, "/api/subtitles", "").decode(t, &o)
	if len(o.Items) != 1 || o.Items[0].State != subtitles.StateValidated || o.Items[0].Validated != subtitles.ValidatedAudio {
		t.Errorf("row = %+v", o.Items)
	}
}

func TestSubtitlesFromAudioNeedsAnAudioTrack(t *testing.T) {
	t.Parallel()
	e := configured(t)
	seedSubtitles(e) // its Plex item has no media duration
	e.do(http.MethodPut, "/api/settings", `{"openrouter_api_key":"sk-or-key","ai_subtitle_mix":"custom"}`)
	e.scanAll()
	r := e.do(http.MethodGet, "/api/items/101/subtitles/translate?source=audio", "")
	if r.Code != http.StatusConflict {
		t.Errorf("no audio = %d %s", r.Code, r.Body)
	}
}
