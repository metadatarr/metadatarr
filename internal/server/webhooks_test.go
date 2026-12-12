package server

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/tmdb/tmdbtest"
	"github.com/metadatarr/metadatarr/internal/webhook/webhooktest"
)

type webhookInfo struct {
	Path        string `json:"path"`
	LastEvent   string `json:"last_event"`
	LastEventAt string `json:"last_event_at"`
	Queued      int    `json:"queued"`
}

func (e *testEnv) webhookInfo() webhookInfo {
	e.t.Helper()
	var info webhookInfo
	r := e.do(http.MethodGet, "/api/webhooks/plex", "")
	if r.Code != http.StatusOK {
		e.t.Fatalf("webhook info = %d %s", r.Code, r.Body)
	}
	r.decode(e.t, &info)
	return info
}

// postWebhook sends a recorded payload (internal/webhook/testdata) as Plex
// does, with a thumbnail, from a client without cookies.
func (e *testEnv) postWebhook(path, payload string) response {
	e.t.Helper()
	body, ct := webhooktest.Body(e.t, webhooktest.Payload(e.t, payload), []byte("\xff\xd8 jpeg"))
	req, err := http.NewRequest(http.MethodPost, e.srv.URL+path, body)
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Content-Type", ct)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return response{Code: resp.StatusCode, Body: string(b)}
}

func TestWebhookInfoRequiresSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, req := range [][2]string{{http.MethodGet, "/api/webhooks/plex"}, {http.MethodPost, "/api/webhooks/plex/rotate"}} {
		if r := e.do(req[0], req[1], ""); r.Code != http.StatusUnauthorized {
			t.Errorf("%s %s = %d, want 401", req[0], req[1], r.Code)
		}
	}
}

func TestWebhookSecret(t *testing.T) {
	t.Parallel()
	e := configured(t)
	info := e.webhookInfo()
	if !strings.HasPrefix(info.Path, "/api/webhooks/plex/") || len(info.Path) < len("/api/webhooks/plex/")+20 {
		t.Fatalf("path = %q", info.Path)
	}
	if again := e.webhookInfo(); again.Path != info.Path {
		t.Fatal("the webhook URL changed between reads")
	}
	for _, p := range []string{"/api/webhooks/plex/wrong", info.Path + "x"} {
		if r := e.postWebhook(p, "media_play_episode"); r.Code != http.StatusUnauthorized {
			t.Errorf("POST %s = %d %s, want 401", p, r.Code, r.Body)
		}
	}
	if r := e.postWebhook(info.Path, "media_play_episode"); r.Code != http.StatusOK || !strings.Contains(r.Body, `"ignored"`) {
		t.Fatalf("play event = %d %s", r.Code, r.Body)
	}
	if got := e.webhookInfo(); got.LastEvent != "media.play" || got.LastEventAt == "" {
		t.Errorf("info after an event = %+v", got)
	}

	var rotated webhookInfo
	r := e.do(http.MethodPost, "/api/webhooks/plex/rotate", "")
	r.decode(t, &rotated)
	if r.Code != http.StatusOK || rotated.Path == info.Path || rotated.LastEvent != "" {
		t.Fatalf("rotate = %d %s", r.Code, r.Body)
	}
	if r := e.postWebhook(info.Path, "media_play_episode"); r.Code != http.StatusUnauthorized {
		t.Errorf("old URL after rotation = %d, want 401", r.Code)
	}
	if r := e.postWebhook(rotated.Path, "media_play_episode"); r.Code != http.StatusOK {
		t.Errorf("new URL = %d %s", r.Code, r.Body)
	}
}

func TestWebhookRejectsBadPayload(t *testing.T) {
	t.Parallel()
	e := configured(t)
	path := e.webhookInfo().Path
	r := e.doWith(http.DefaultClient, http.MethodPost, path, `{"event":"library.new"}`)
	if r.Code != http.StatusBadRequest {
		t.Fatalf("JSON body = %d %s, want 400", r.Code, r.Body)
	}
}

func TestWebhookRateLimited(t *testing.T) {
	t.Parallel()
	e := configured(t)
	path := e.webhookInfo().Path
	codes := map[int]int{}
	for range 120 {
		codes[e.postWebhook(path, "admin_database_backup").Code]++
	}
	if codes[http.StatusOK] != 100 || codes[http.StatusTooManyRequests] != 20 {
		t.Errorf("status codes = %v, want a burst of 100 then 429", codes)
	}
	// Wrong secrets have their own, stricter bucket: they don't block Plex.
	e2 := configured(t)
	good := e2.webhookInfo().Path
	bad := map[int]int{}
	for range 20 {
		bad[e2.postWebhook("/api/webhooks/plex/guess", "admin_database_backup").Code]++
	}
	if bad[http.StatusUnauthorized] != 10 || bad[http.StatusTooManyRequests] != 10 {
		t.Errorf("wrong secrets = %v, want 10 × 401 then 429", bad)
	}
	if r := e2.postWebhook(good, "admin_database_backup"); r.Code != http.StatusOK {
		t.Errorf("valid webhook after guesses = %d", r.Code)
	}
}

func TestWebhookIgnoresOtherServer(t *testing.T) {
	t.Parallel()
	e := configured(t)
	path := e.webhookInfo().Path
	body, ct := webhooktest.Body(t, []byte(strings.Replace(string(webhooktest.Payload(t, "library_new_movie")),
		`"uuid": "machine-1"`, `"uuid": "machine-2"`, 1)), nil)
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+path, body)
	req.Header.Set("Content-Type", ct)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || e.webhookInfo().Queued != 0 {
		t.Fatalf("event from another server = %d, queued %d", resp.StatusCode, e.webhookInfo().Queued)
	}
}

// TestWebhookRescansNewItem: Plex adds a movie and an episode after a full
// scan; their webhooks rescan the movie and the show, link them to TMDB and
// compute their checks.
func TestWebhookRescansNewItem(t *testing.T) {
	t.Parallel()
	e := configured(t)
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.AddSection(plex.Section{Key: "2", Type: "show", Title: "Séries", Language: "en-US"})
	e.pms.SetItems("1", plex.Metadata{RatingKey: "101", Type: "movie", Title: "The Matrix", Year: 1999})
	e.pms.SetItems("2", plex.Metadata{RatingKey: "201", Type: "show", Title: "Dark"})
	e.pms.SetChildren("201", plex.Metadata{RatingKey: "2011", Type: "season", Title: "Season 1", Index: 1})
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}
	if r := e.do(http.MethodPut, "/api/settings", `{"tmdb_token":"tmdb-token"}`); r.Code != http.StatusOK {
		t.Fatalf("settings = %d %s", r.Code, r.Body)
	}
	e.tmdb.Add(tmdbtest.Entry{Kind: "movie", ID: 27205, Title: "Inception", Year: 2010})

	e.pms.SetItems("1",
		plex.Metadata{RatingKey: "101", Type: "movie", Title: "The Matrix", Year: 1999},
		plex.Metadata{RatingKey: "104", Type: "movie", Title: "Inception", Year: 2010,
			Guids: []plex.GUID{{ID: "tmdb://27205"}}})
	e.pms.SetChildren("201",
		plex.Metadata{RatingKey: "2011", Type: "season", Title: "Season 1", Index: 1},
		plex.Metadata{RatingKey: "2013", Type: "season", Title: "Season 3", Index: 3})
	e.sm.Debounce = 50 * time.Millisecond

	path := e.webhookInfo().Path
	for _, tt := range []struct{ payload, status string }{
		{"library_new_movie", "queued"},
		{"library_new_episode", "queued"},
		{"library_new_season", "merged"}, // same show: debounced
	} {
		if r := e.postWebhook(path, tt.payload); r.Code != http.StatusOK || !strings.Contains(r.Body, tt.status) {
			t.Fatalf("%s = %d %s, want %s", tt.payload, r.Code, r.Body, tt.status)
		}
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		movie := e.do(http.MethodGet, "/api/items/104", "")
		season := e.do(http.MethodGet, "/api/items/2013", "")
		if movie.Code == http.StatusOK && season.Code == http.StatusOK && e.webhookInfo().Queued == 0 {
			var d struct {
				Item struct {
					Link struct {
						Status string `json:"status"`
					} `json:"link"`
					Score *float64 `json:"score"`
				} `json:"item"`
			}
			movie.decode(t, &d)
			if d.Item.Link.Status == "linked" && d.Item.Score != nil {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("items not rescanned: movie %d %s; season %d", movie.Code, movie.Body, season.Code)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
