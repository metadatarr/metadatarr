package server

import (
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// #125: Plex's HLS stream of a clip goes through Metadatarr, its token never
// in what the browser gets, and only for the sessions this server started.
func TestClipProxy(t *testing.T) {
	t.Parallel()
	e := seedPlexSync(t, false, true)
	for _, q := range []string{"", "?at=x", "?at=-1", "?at=10&version=x"} {
		if r := e.do(http.MethodGet, "/api/items/101/clip/start.m3u8"+q, ""); r.Code != http.StatusBadRequest {
			t.Errorf("start%s = %d %s", q, r.Code, r.Body)
		}
	}
	r := e.do(http.MethodGet, "/api/items/101/clip/start.m3u8?at=1260", "")
	if r.Code != http.StatusOK || !strings.Contains(r.Body, "#EXTM3U") || !slices.Equal(e.pms.ClipsSoFar(), []string{"1260"}) {
		t.Fatalf("start = %d %s, clips %v", r.Code, r.Body, e.pms.ClipsSoFar())
	}
	variant := regexp.MustCompile(`(?m)^session/\S+$`).FindString(r.Body)
	if variant == "" {
		t.Fatalf("no variant in %s", r.Body)
	}
	r = e.do(http.MethodGet, "/api/items/101/clip/"+variant, "")
	if r.Code != http.StatusOK || strings.Contains(r.Body, "X-Plex-Token") || strings.Contains(r.Body, "/video/:/") ||
		!strings.Contains(r.Body, "\n00000.ts\n") || !strings.Contains(r.Body, "\n/api/items/101/clip/session/") {
		t.Fatalf("variant = %d %s", r.Code, r.Body)
	}
	seg := strings.TrimSuffix(variant, "index.m3u8") + "00000.ts"
	if r := e.do(http.MethodGet, "/api/items/101/clip/"+seg, ""); r.Code != http.StatusOK || r.Body != "TS segment" {
		t.Errorf("segment = %d %s", r.Code, r.Body)
	}
	// Another item's route, a session never started, a path out of the session: refused.
	for _, path := range []string{"/api/items/102/clip/" + seg, "/api/items/101/clip/session/mdr-000000000000000000000000/base/00000.ts",
		"/api/items/101/clip/" + strings.TrimSuffix(variant, "base/index.m3u8") + "../x"} {
		if r := e.do(http.MethodGet, path, ""); r.Code != http.StatusNotFound {
			t.Errorf("%s = %d %s", path, r.Code, r.Body)
		}
	}
	if w := e.pms.Writes(); len(w) != 0 {
		t.Errorf("writes = %v", w)
	}
	if r := newEnv(t).do(http.MethodGet, "/api/items/101/clip/start.m3u8?at=1", ""); r.Code != http.StatusUnauthorized {
		t.Errorf("without a session = %d", r.Code)
	}
}
