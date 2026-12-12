package server

import (
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/ai/aitest"
	"github.com/metadatarr/metadatarr/internal/plex"
)

// TestRetryJobs retries several jobs at once (#150): the failed one runs
// again, a ready one and an unknown one are skipped.
func TestRetryJobs(t *testing.T) {
	t.Parallel()
	e := configured(t)
	seedSubtitles(e)
	e.pms.SetItems("1", plex.Metadata{RatingKey: "101", Type: "movie", Title: "The Matrix", Year: 1999,
		Media: []plex.Media{{ID: 401, Part: []plex.Part{{ID: 501, Stream: []plex.Stream{
			{ID: 11, StreamType: 3, Codec: "srt", LanguageCode: "eng", Key: "/library/streams/11"},
		}}}}}})
	e.do(http.MethodPut, "/api/settings", `{"openrouter_api_key":"sk-or-key","ai_subtitle_mix":"custom"}`)
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}
	// A job that fails: the model answers nonsense.
	e.ai.Reply = func(ai.ChatRequest) aitest.Answer { return aitest.Answer{Text: "I can't."} }
	var started struct {
		Job ai.Job `json:"job"`
	}
	e.do(http.MethodPost, "/api/items/101/subtitles/translate", `{"lang":"fr","reference":11,"mode":"now"}`).decode(t, &started)
	job := func(id int64) ai.Job {
		var got struct {
			Job ai.Job `json:"job"`
		}
		e.do(http.MethodGet, fmt.Sprintf("/api/jobs/%d", id), "").decode(t, &got)
		return got.Job
	}
	waitState := func(id int64, want string) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if job(id).State == want {
				return
			}
		}
		t.Fatalf("job %d = %s, want %s", id, job(id).State, want)
	}
	failed := started.Job.ID
	waitState(failed, ai.JobFailed)

	for _, body := range []string{`{}`, `{"ids":[]}`, `nope`} {
		if r := e.do(http.MethodPost, "/api/jobs/retry", body); r.Code != http.StatusBadRequest {
			t.Errorf("retry %s = %d", body, r.Code)
		}
	}
	e.ai.Reply = fakeSubtitleModel
	ready, _ := e.translate(`{"lang":"fr","reference":11,"mode":"now"}`)
	var got struct {
		Retried []int64 `json:"retried"`
		Skipped []int64 `json:"skipped"`
	}
	r := e.do(http.MethodPost, "/api/jobs/retry", fmt.Sprintf(`{"ids":[%d,%d,%d,999]}`, failed, ready.ID, failed))
	r.decode(t, &got)
	if r.Code != http.StatusOK || !slices.Equal(got.Retried, []int64{failed}) || !slices.Equal(got.Skipped, []int64{ready.ID, 999}) {
		t.Fatalf("retry = %d %+v", r.Code, got)
	}
	waitState(failed, ai.JobReady)
	if j := job(ready.ID); j.State != ai.JobReady {
		t.Errorf("the ready job changed: %s", j.State)
	}
}
