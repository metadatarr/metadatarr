package server

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// The translation lab (#42): an estimate per variant on a sample, then a run
// scored against a French track already in Plex. Nothing is written to Plex
// and Settings stay as they are.
func TestTranslationLab(t *testing.T) {
	t.Parallel()
	e := configured(t)
	seedSubtitles(e)                      // The Matrix (101): English sidecar 11 with 300 cues, French library
	human := track(1, 300, 0, "FR Hello") // the same timing, what the fake model answers
	human[150].Text = "Salut toi"
	e.pms.SetItems("1", plex.Metadata{RatingKey: "101", Type: "movie", Title: "The Matrix", Year: 1999,
		Media: []plex.Media{{ID: 401, Part: []plex.Part{{ID: 501, Stream: []plex.Stream{
			{ID: 11, StreamType: 3, Codec: "srt", LanguageCode: "eng", Key: "/library/streams/11"},
			{ID: 14, StreamType: 3, Codec: "srt", LanguageCode: "fra", Key: "/library/streams/14"},
		}}}}}})
	e.pms.SetSubtitleText(14, string(subtitles.FormatSRT(human)))
	e.do(http.MethodPut, "/api/settings", `{"openrouter_api_key":"sk-or-key","ai_subtitle_mix":"custom"}`)
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}
	e.ai.Reply = fakeSubtitleModel
	variants := `[{"name":"A","steps":{"translate":{"model":"google/gemini-3.1-flash-lite","reasoning":"none"},"review":{"model":"google/gemini-3.1-flash-lite"}}},` +
		`{"name":"B","steps":{"translate":{"model":"google/gemini-3.1-flash-lite","reasoning":"low"},"review":{"model":"off"}}}]`

	// Estimate: the default sample is 100 cues from the middle; no model call.
	var est struct {
		From, To, Total int
		Estimates       []ai.JobEstimate
	}
	r := e.do(http.MethodPost, "/api/items/101/lab/estimate", `{"lang":"fr","reference":11,"variants":`+variants+`}`)
	r.decode(t, &est)
	if r.Code != http.StatusOK || est.From != 101 || est.To != 200 || est.Total != 300 || len(est.Estimates) != 2 ||
		est.Estimates[0].Sent != 100 || len(est.Estimates[1].Steps) != 1 || len(e.ai.Chats()) != 0 {
		t.Fatalf("estimate = %d %s, chats %d", r.Code, r.Body, len(e.ai.Chats()))
	}
	for _, bad := range []string{
		`{"lang":"fr","variants":[]}`,
		`{"lang":"fr","from":250,"to":400,"variants":` + variants + `}`,
		`{"lang":"fr","variants":[{"name":"A","steps":{"review":{"model":"x/y"}}}]}`,
	} {
		if r := e.do(http.MethodPost, "/api/items/101/lab/estimate", bad); r.Code != http.StatusBadRequest {
			t.Errorf("%s = %d %s", bad, r.Code, r.Body)
		}
	}

	var withHuman struct {
		HumanLines int `json:"human_lines"`
	}
	e.do(http.MethodPost, "/api/items/101/lab/estimate", `{"lang":"fr","reference":11,"human":14,"variants":`+variants+`}`).decode(t, &withHuman)
	if withHuman.HumanLines != 100 {
		t.Errorf("human lines in the sample = %d", withHuman.HumanLines)
	}

	// Run, scored against the French track 14.
	var started struct {
		Run ai.LabRun `json:"run"`
	}
	r = e.do(http.MethodPost, "/api/items/101/lab/runs", `{"lang":"fr","reference":11,"from":141,"to":160,"human":14,"mode":"now","variants":`+variants+`}`)
	r.decode(t, &started)
	if r.Code != http.StatusAccepted || len(started.Run.Variants) != 2 || started.Run.HumanID != 14 {
		t.Fatalf("run = %d %s", r.Code, r.Body)
	}
	var d ai.LabRunDetail
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		e.do(http.MethodGet, fmt.Sprintf("/api/lab/runs/%d", started.Run.ID), "").decode(t, &d)
		if len(d.Results) == 2 && d.Results[0].Job.State != ai.JobRunning && d.Results[1].Job.State != ai.JobRunning {
			break
		}
	}
	a := d.Results[0]
	if a.Job.State != ai.JobReady || a.Job.Kind != ai.JobKindLab || a.Job.DraftID != "" || len(a.Texts) != 20 ||
		d.Human[10] != "Salut toi" || d.Human[0] != "FR Hello" || a.ChrF <= 50 || a.ChrF >= 100 {
		t.Fatalf("result A = %s %s draft %q texts %d chrF %.1f human %q", a.Job.State, a.Job.Kind, a.Job.DraftID, len(a.Texts), a.ChrF, d.Human)
	}
	if b := d.Results[1]; len(b.Steps) != 1 || b.Steps[0].Reasoning != "low" {
		t.Errorf("result B steps = %+v", b.Steps)
	}
	var runs struct {
		Runs []ai.LabRun `json:"runs"`
	}
	e.do(http.MethodGet, "/api/lab/runs", "").decode(t, &runs)
	if len(runs.Runs) != 1 || strings.Join(runs.Runs[0].States, ",") != "ready,ready" {
		t.Errorf("runs = %+v", runs.Runs)
	}
	if r := e.do(http.MethodGet, "/api/lab/runs/9", ""); r.Code != http.StatusNotFound {
		t.Errorf("missing run = %d", r.Code)
	}
	if w := e.pms.Writes(); len(w) != 0 {
		t.Errorf("the lab wrote to Plex: %v", w)
	}
	var set struct {
		Settings []struct {
			Key   string  `json:"key"`
			Value *string `json:"value"`
		} `json:"settings"`
	}
	e.do(http.MethodGet, "/api/settings", "").decode(t, &set)
	for _, s := range set.Settings {
		if strings.HasPrefix(s.Key, "ai_model_subtitle_") && s.Value != nil && *s.Value != "" {
			t.Errorf("the lab changed %s to %q", s.Key, *s.Value)
		}
	}
}
