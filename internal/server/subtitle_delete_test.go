package server

import (
	"net/http"
	"strings"
	"testing"
)

// The list's "Delete external subtitles…": a dry run only counts, the delete
// removes external tracks of the chosen language and never an embedded one.
func TestDeleteExternalSubtitles(t *testing.T) {
	t.Parallel()
	e := seedPlexSync(t, false, true) // 13 PGS eng (embedded), 14 srt fr, 11 srt eng (external)
	type result struct {
		Tracks  int `json:"tracks"`
		Items   int `json:"items"`
		Deleted int `json:"deleted"`
		Failed  []struct {
			Key   string `json:"key"`
			Error string `json:"error"`
		} `json:"failed"`
	}
	for _, body := range []string{`{}`, `{"keys":[]}`, `{"keys":["101"],"lang":"french!"}`, `nope`} {
		if r := e.do(http.MethodPost, "/api/subtitles/delete-external", body); r.Code != http.StatusBadRequest {
			t.Errorf("%s = %d %s", body, r.Code, r.Body)
		}
	}

	var dry result
	r := e.do(http.MethodPost, "/api/subtitles/delete-external", `{"keys":["101","999"],"dry_run":true}`)
	r.decode(t, &dry)
	if r.Code != http.StatusOK || dry.Tracks != 2 || dry.Items != 1 || dry.Deleted != 0 || len(dry.Failed) != 1 || dry.Failed[0].Key != "999" {
		t.Errorf("dry run = %d %s", r.Code, r.Body)
	}
	if w := e.pms.Writes(); len(w) != 0 {
		t.Fatalf("dry run wrote %v", w)
	}

	var fr result
	r = e.do(http.MethodPost, "/api/subtitles/delete-external", `{"keys":["101"],"lang":"fr"}`)
	r.decode(t, &fr)
	if r.Code != http.StatusOK || fr.Tracks != 1 || fr.Deleted != 1 || len(fr.Failed) != 0 {
		t.Errorf("French only = %d %s", r.Code, r.Body)
	}
	if w := strings.Join(e.pms.Writes(), "\n"); w != "DELETE /library/streams/14" {
		t.Errorf("writes = %q", w)
	}

	// Plex refusing: the reason, per item.
	e.pms.SetDeleteStatus(http.StatusForbidden)
	var refused result
	e.do(http.MethodPost, "/api/subtitles/delete-external", `{"keys":["101"]}`).decode(t, &refused)
	if refused.Deleted != 0 || len(refused.Failed) != 1 || !strings.Contains(refused.Failed[0].Error, "Allow media deletion") {
		t.Errorf("refused = %+v", refused)
	}

	if r := newEnv(t).do(http.MethodPost, "/api/subtitles/delete-external", `{"keys":["101"]}`); r.Code != http.StatusUnauthorized {
		t.Errorf("without a session = %d", r.Code)
	}
}
