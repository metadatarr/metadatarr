package server

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/tmdb"
	"github.com/metadatarr/metadatarr/internal/tmdb/tmdbtest"
)

type scanStatus struct {
	Scan struct {
		Status  string `json:"status"`
		Phase   string `json:"phase"`
		Message string `json:"message"`
		Error   string `json:"error"`
	} `json:"scan"`
}

// scanAll starts a full scan and waits for it.
func (e *testEnv) scanAll() scanStatus {
	e.t.Helper()
	var started struct {
		Scan struct {
			ID int64 `json:"id"`
		} `json:"scan"`
	}
	r := e.do(http.MethodPost, "/api/scans", "")
	if r.Code != http.StatusAccepted {
		e.t.Fatalf("start scan: %d %s", r.Code, r.Body)
	}
	r.decode(e.t, &started)
	var st scanStatus
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		e.do(http.MethodGet, fmt.Sprintf("/api/scans/%d", started.Scan.ID), "").decode(e.t, &st)
		if st.Scan.Status != "running" {
			return st
		}
	}
	e.t.Fatal("scan did not finish")
	return st
}

type itemsResponse struct {
	Items []struct {
		RatingKey string `json:"rating_key"`
		Title     string `json:"title"`
		Link      struct {
			Status     string `json:"status"`
			Source     string `json:"source"`
			ID         int64  `json:"id"`
			URL        string `json:"url"`
			Candidates []struct {
				ID int64 `json:"id"`
			} `json:"candidates"`
		} `json:"link"`
	} `json:"items"`
	Total int `json:"total"`
}

type summaryResponse struct {
	Summary struct {
		Links             map[string]int `json:"links"`
		Failing           map[string]int `json:"failing"`
		AverageScore      *float64       `json:"average_score"`
		EffectiveLanguage string         `json:"effective_language"`
		TargetLanguage    string         `json:"target_language"`
	} `json:"summary"`
}

func (e *testEnv) summary(lib string) summaryResponse {
	e.t.Helper()
	var s summaryResponse
	r := e.do(http.MethodGet, "/api/libraries/"+lib+"/summary", "")
	if r.Code != http.StatusOK {
		e.t.Fatalf("summary: %d %s", r.Code, r.Body)
	}
	r.decode(e.t, &s)
	return s
}

func seedLibrary(e *testEnv) {
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1",
		plex.Metadata{RatingKey: "101", Type: "movie", Title: "The Matrix", Year: 1999, Guids: []plex.GUID{{ID: "tmdb://603"}}},
		plex.Metadata{RatingKey: "102", Type: "movie", Title: "Heat", Year: 1995})
	e.tmdb.Add(tmdbtest.Entry{Kind: "movie", ID: 603, Title: "The Matrix", Year: 1999,
		Images: []tmdb.Image{{Type: "logo", FilePath: "/l.png", Language: "en"}}})
	e.tmdb.Add(tmdbtest.Entry{Kind: "movie", ID: 949, Title: "Heat", Year: 1995})
}

func TestScanWithoutTokenSkipsLinking(t *testing.T) {
	t.Parallel()
	e := configured(t)
	seedLibrary(e)
	st := e.scanAll()
	if st.Scan.Status != "completed" || !strings.Contains(st.Scan.Message, "no TMDB token") {
		t.Fatalf("scan = %+v", st.Scan)
	}
	var items itemsResponse
	e.do(http.MethodGet, "/api/items?library=1", "").decode(t, &items)
	if items.Total != 2 || e.summary("1").Summary.Links["pending"] != 2 {
		t.Fatalf("items = %+v", items)
	}
}

func TestTMDBTokenTest(t *testing.T) {
	t.Parallel()
	e := signedIn(t)
	tests := []struct{ body, want string }{
		{``, `"ok":false`},                      // nothing configured
		{`{"token":"wrong"}`, `TMDB rejected`},  // bad candidate token
		{`{"token":"tmdb-token"}`, `"ok":true`}, // good candidate token
	}
	for _, tt := range tests {
		r := e.do(http.MethodPost, "/api/tmdb/test", tt.body)
		if r.Code != http.StatusOK || !strings.Contains(r.Body, tt.want) {
			t.Errorf("test %q = %d %s, want %s", tt.body, r.Code, r.Body, tt.want)
		}
	}
	e.do(http.MethodPut, "/api/settings", `{"tmdb_token":"tmdb-token"}`)
	if r := e.do(http.MethodPost, "/api/tmdb/test", ``); !strings.Contains(r.Body, `"ok":true`) {
		t.Errorf("stored token test = %s", r.Body)
	}
}

func TestLinkingFlowOverHTTP(t *testing.T) {
	t.Parallel()
	e := configured(t)
	seedLibrary(e)
	e.do(http.MethodPut, "/api/settings", `{"tmdb_token":"tmdb-token"}`)
	st := e.scanAll()
	if st.Scan.Status != "completed" || st.Scan.Phase != "tmdb" || st.Scan.Message != "" {
		t.Fatalf("scan = %+v", st.Scan)
	}

	var items itemsResponse
	e.do(http.MethodGet, "/api/items?library=1", "").decode(t, &items)
	if links := e.summary("1").Summary.Links; links["linked"] != 1 || links["suggested"] != 1 {
		t.Fatalf("counts = %v", links)
	}
	var heat string
	for _, it := range items.Items {
		switch it.Title {
		case "The Matrix":
			if it.Link.URL != "https://www.themoviedb.org/movie/603" {
				t.Errorf("matrix link = %+v", it.Link)
			}
		case "Heat":
			heat = it.RatingKey
			if it.Link.Status != "suggested" || len(it.Link.Candidates) != 1 || it.Link.Candidates[0].ID != 949 {
				t.Errorf("heat link = %+v", it.Link)
			}
		}
	}

	e.do(http.MethodGet, "/api/items?library=1&link=suggested", "").decode(t, &items)
	if items.Total != 1 {
		t.Errorf("filtered total = %d", items.Total)
	}
	if r := e.do(http.MethodGet, "/api/items?library=1&link=bogus", ""); r.Code != http.StatusBadRequest {
		t.Errorf("bad status filter = %d", r.Code)
	}

	r := e.do(http.MethodGet, "/api/items/"+heat+"/tmdb/search?q=heat", "")
	if r.Code != http.StatusOK || !strings.Contains(r.Body, `"id":949`) {
		t.Fatalf("search = %d %s", r.Code, r.Body)
	}

	if r := e.do(http.MethodPut, "/api/items/"+heat+"/tmdb", `{"tmdb_id":123456}`); r.Code != http.StatusNotFound {
		t.Errorf("link to unknown tmdb id = %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodPut, "/api/items/"+heat+"/tmdb", `{"tmdb_id":0}`); r.Code != http.StatusBadRequest {
		t.Errorf("tmdb_id 0 = %d", r.Code)
	}
	r = e.do(http.MethodPut, "/api/items/"+heat+"/tmdb", `{"tmdb_id":949}`)
	if r.Code != http.StatusOK || !strings.Contains(r.Body, `"source":"manual"`) {
		t.Fatalf("manual link = %d %s", r.Code, r.Body)
	}
	r = e.do(http.MethodDelete, "/api/items/"+heat+"/tmdb", "")
	if r.Code != http.StatusOK || !strings.Contains(r.Body, `"status":"pending"`) {
		t.Fatalf("clear link = %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodPut, "/api/items/nope/tmdb", `{"tmdb_id":1}`); r.Code != http.StatusNotFound {
		t.Errorf("unknown item = %d", r.Code)
	}
	if strings.Contains(r.Body, "tmdb-token") {
		t.Error("token leaked")
	}
}

func TestTMDBRoutesRequireSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, rt := range []struct{ method, path string }{
		{http.MethodPost, "/api/tmdb/test"},
		{http.MethodGet, "/api/items"},
		{http.MethodGet, "/api/checks"},
		{http.MethodPut, "/api/checks"},
		{http.MethodGet, "/api/libraries/1/summary"},
		{http.MethodPut, "/api/libraries/1/target-language"},
		{http.MethodGet, "/api/items/1/tmdb/search"},
		{http.MethodPut, "/api/items/1/tmdb"},
		{http.MethodDelete, "/api/items/1/tmdb"},
	} {
		if r := e.do(rt.method, rt.path, ""); r.Code != http.StatusUnauthorized {
			t.Errorf("%s %s = %d, want 401", rt.method, rt.path, r.Code)
		}
	}
}
