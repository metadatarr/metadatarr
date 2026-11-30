package server

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/plex/plextest"
)

type scanResponse struct {
	Scan *struct {
		ID     int64  `json:"id"`
		Status string `json:"status"`
		Total  int64  `json:"total"`
		Done   int64  `json:"done"`
		Error  string `json:"error"`
	} `json:"scan"`
}

// configured returns an env signed in as alice with the fake server selected.
func configured(t *testing.T) *testEnv {
	t.Helper()
	e := newEnv(t)
	e.tv.AddUser("tok-alice", plex.User{UUID: "alice", Username: "alice"},
		plextest.ServerResource("Home", "machine-1", "server-token", e.pms.URL))
	if r := e.signIn(e.c, "tok-alice"); r.Code != http.StatusOK {
		t.Fatalf("sign-in: %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodPut, "/api/plex/server", `{"server_id":"machine-1"}`); r.Code != http.StatusOK {
		t.Fatalf("select: %d %s", r.Code, r.Body)
	}
	return e
}

func TestScanRequiresServer(t *testing.T) {
	t.Parallel()
	e := signedIn(t)
	if r := e.do(http.MethodPost, "/api/scans", ""); r.Code != http.StatusConflict {
		t.Fatalf("scan without server = %d %s, want 409", r.Code, r.Body)
	}
	var latest scanResponse
	e.do(http.MethodGet, "/api/scans/latest", "").decode(t, &latest)
	if latest.Scan != nil {
		t.Fatalf("latest = %+v, want null", latest.Scan)
	}
}

func TestScanAPI(t *testing.T) {
	t.Parallel()
	e := configured(t)
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1",
		plex.Metadata{RatingKey: "101", Type: "movie", Title: "A"},
		plex.Metadata{RatingKey: "102", Type: "movie", Title: "B"})

	r := e.do(http.MethodPost, "/api/scans", `{}`)
	if r.Code != http.StatusAccepted {
		t.Fatalf("start = %d %s", r.Code, r.Body)
	}
	var started scanResponse
	r.decode(t, &started)

	var got scanResponse
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		e.do(http.MethodGet, fmt.Sprintf("/api/scans/%d", started.Scan.ID), "").decode(t, &got)
		if got.Scan.Status != "running" {
			break
		}
	}
	if got.Scan.Status != "completed" || got.Scan.Done != 2 || got.Scan.Total != 2 {
		t.Fatalf("scan = %+v", got.Scan)
	}

	var libs struct {
		Libraries []struct {
			Key    string         `json:"key"`
			Title  string         `json:"title"`
			Counts map[string]int `json:"counts"`
		} `json:"libraries"`
	}
	e.do(http.MethodGet, "/api/libraries", "").decode(t, &libs)
	if len(libs.Libraries) != 1 || libs.Libraries[0].Counts["movie"] != 2 {
		t.Fatalf("libraries = %+v", libs)
	}

	if r := e.do(http.MethodGet, "/api/scans/999", ""); r.Code != http.StatusNotFound {
		t.Errorf("unknown scan = %d", r.Code)
	}
	if r := e.do(http.MethodGet, "/api/scans/abc", ""); r.Code != http.StatusBadRequest {
		t.Errorf("bad scan id = %d", r.Code)
	}
	if r := e.do(http.MethodPost, "/api/scans", `nope`); r.Code != http.StatusBadRequest {
		t.Errorf("bad body = %d", r.Code)
	}
}

func TestScanRoutesRequireSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, rt := range []struct{ method, path string }{
		{http.MethodGet, "/api/libraries"},
		{http.MethodPost, "/api/scans"},
		{http.MethodGet, "/api/scans/latest"},
		{http.MethodGet, "/api/scans/1"},
	} {
		if r := e.do(rt.method, rt.path, ""); r.Code != http.StatusUnauthorized {
			t.Errorf("%s %s = %d, want 401", rt.method, rt.path, r.Code)
		}
	}
}
