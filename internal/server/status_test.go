package server

import (
	"net/http"
	"testing"

	"github.com/metadatarr/metadatarr/internal/plex"
)

// TestStatus: the counts of the side menu and the status bar (#260).
func TestStatus(t *testing.T) {
	t.Parallel()
	e := configured(t)
	status := func() (v statusView) {
		t.Helper()
		r := e.do(http.MethodGet, "/api/status", "")
		if r.Code != http.StatusOK {
			t.Fatalf("status = %d %s", r.Code, r.Body)
		}
		r.decode(t, &v)
		return v
	}
	if v := status(); v.Running != 0 || v.Review != 0 || v.Balance != nil {
		t.Fatalf("empty status = %+v", v)
	}

	seedSubtitles(e)
	e.pms.SetItems("1", plex.Metadata{RatingKey: "101", Type: "movie", Title: "The Matrix", Year: 1999,
		Media: []plex.Media{{ID: 401, Part: []plex.Part{{ID: 501, Stream: []plex.Stream{
			{ID: 11, StreamType: 3, Codec: "srt", LanguageCode: "eng", Key: "/library/streams/11"},
		}}}}}})
	e.do(http.MethodPut, "/api/settings", `{"openrouter_api_key":"sk-or-key","ai_subtitle_mix":"custom"}`)
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}
	e.ai.Reply = fakeSubtitleModel
	job, _ := e.translate(`{"lang":"fr","reference":11,"mode":"now"}`)

	v := status()
	if v.Review != 1 || v.Running != 0 || v.SpentMonth <= 0 || v.Scan == nil || v.Scan.Status != "completed" {
		t.Errorf("status with a draft waiting = %+v", v)
	}
	if len(v.Libraries) == 0 || v.Libraries[0].Title == "" || v.Libraries[0].Count != 1 {
		t.Errorf("libraries = %+v", v.Libraries)
	}
	if status(); e.ai.CreditReads() != 1 {
		t.Errorf("balance read %d times, want once (cached)", e.ai.CreditReads())
	}
	// The draft leaves the count as soon as it is rejected.
	e.do(http.MethodDelete, "/api/items/101/subtitles/drafts/"+job.DraftID, "")
	if v := status(); v.Review != 0 {
		t.Errorf("review after a reject = %d, want 0", v.Review)
	}
}
