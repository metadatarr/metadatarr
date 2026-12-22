package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/ai/aitest"
	"github.com/metadatarr/metadatarr/internal/auth"
	"github.com/metadatarr/metadatarr/internal/bulk"
	"github.com/metadatarr/metadatarr/internal/checks"
	"github.com/metadatarr/metadatarr/internal/fanart"
	"github.com/metadatarr/metadatarr/internal/fanart/fanarttest"
	"github.com/metadatarr/metadatarr/internal/hardlink"
	"github.com/metadatarr/metadatarr/internal/opensubtitles"
	"github.com/metadatarr/metadatarr/internal/opensubtitles/opensubtitlestest"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/plex/plextest"
	"github.com/metadatarr/metadatarr/internal/scanner"
	"github.com/metadatarr/metadatarr/internal/secret"
	"github.com/metadatarr/metadatarr/internal/settings"
	"github.com/metadatarr/metadatarr/internal/store/storetest"
	"github.com/metadatarr/metadatarr/internal/subtitles"
	"github.com/metadatarr/metadatarr/internal/tmdb"
	"github.com/metadatarr/metadatarr/internal/tmdb/tmdbtest"
	"github.com/metadatarr/metadatarr/internal/webhook"
)

func testUI() fstest.MapFS {
	return fstest.MapFS{
		"index.html":   {Data: []byte("<html>app</html>")},
		"_app/main.js": {Data: []byte("console.log(1)")},
	}
}

// testEnv is a running Metadatarr API backed by a fake plex.tv. Its client
// keeps cookies like a browser.
type testEnv struct {
	t   *testing.T
	srv *httptest.Server
	tv  *plextest.PlexTV
	pms *plextest.PMS // a fake Plex Media Server "machine-1" with token "server-token"
	// tmdb is a fake TMDB accepting the token "tmdb-token".
	tmdb *tmdbtest.Fake
	// fanart is a fake fanart.tv accepting the API key "fanart-key".
	fanart *fanarttest.Fake
	// ai is a fake OpenRouter accepting the key "sk-or-key".
	ai *aitest.Fake
	// opensubs is a fake OpenSubtitles.com accepting the key "os-key" and the login neo / zion.
	opensubs *opensubtitlestest.Fake
	// images are the provider images (TMDB, fanart.tv) by URL; fetched lists
	// the URLs downloaded.
	images  map[string][]byte
	fetched []string
	c       *http.Client
	sm      *scanner.Manager
	deps    Deps // to start a second server on the same database (a restart)
	db      *sql.DB
}

func newEnv(t *testing.T) *testEnv {
	t.Helper()
	db := storetest.Open(t)
	tv := plextest.NewPlexTV(t)
	pms := plextest.NewPMS(t, "machine-1", "server-token")
	st := settings.NewWithEnv(db, func(string) (string, bool) { return "", false })
	am := auth.NewManager(db, tv.Client, nil)
	sm, err := scanner.NewManager(context.Background(), db, am.ServerClient)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sm.Close)
	links := hardlink.New(db, am.ServerClient)
	sm.Files = links
	fakeTMDB := tmdbtest.New(t, "tmdb-token")
	linker := tmdb.NewLinker(db, func(ctx context.Context) (secret.String, error) {
		return st.GetSecret(ctx, settings.KeyTMDBToken)
	})
	linker.NewClient = fakeTMDB.Client
	sm.Linker = linker
	fakeFanart := fanarttest.New(t, "fanart-key")
	fetcher := fanart.NewFetcher(db, func(ctx context.Context) (secret.String, secret.String, error) {
		api, err := st.GetSecret(ctx, settings.KeyFanartAPIKey)
		if err != nil {
			return "", "", err
		}
		client, err := st.GetSecret(ctx, settings.KeyFanartClientKey)
		return api, client, err
	})
	fetcher.NewClient = fakeFanart.Client
	sm.Fanart = fetcher
	engine := checks.NewEngine(db)
	sm.Checker = engine
	fakeAI := aitest.New(t, "sk-or-key")
	aiSvc := ai.NewService(db, ai.SettingsConfig(st))
	aiSvc.NewClient = fakeAI.Client
	fakeOS := opensubtitlestest.New(t, "os-key", "neo", "zion")
	osSvc := opensubtitles.NewService(db, opensubtitles.SettingsConfig(st), "test")
	osSvc.NewClient = fakeOS.Client
	e := &testEnv{t: t, tv: tv, pms: pms, tmdb: fakeTMDB, fanart: fakeFanart, ai: fakeAI, opensubs: fakeOS, c: newBrowser(), images: map[string][]byte{}, sm: sm, db: db}
	var mu sync.Mutex
	fetch := func(_ context.Context, u string) ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		e.fetched = append(e.fetched, u)
		if b, ok := e.images[u]; ok {
			return b, nil
		}
		return nil, errors.New("HTTP 404")
	}
	// Frozen clock: the webhook buckets never refill during a test, so the
	// rate-limit tests don't depend on how fast the machine runs.
	frozen := func() time.Time { return time.Unix(1_700_000_000, 0) }
	e.deps = Deps{WebhookLimit: webhook.NewLimiterWithClock(10, 100, frozen), BadWebhookLimit: webhook.NewLimiterWithClock(1, 10, frozen), Settings: st, Auth: am, Scanner: sm, TMDB: linker, Fanart: fetcher,
		Checks: engine, Hardlinks: links, AI: aiSvc, FetchImage: fetch, Webhooks: webhook.NewStore(db), Subtitles: subtitles.NewStore(db), Bulk: bulk.NewStore(db),
		OpenSubtitles: osSvc, PlexDownloadWait: time.Second, PlexSearchTimeout: 300 * time.Millisecond}
	e.srv = httptest.NewServer(New(testUI(), e.deps))
	t.Cleanup(e.srv.Close)
	return e
}

func newBrowser() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar}
}

type response struct {
	Code int
	Body string
}

func (r response) decode(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(r.Body), v); err != nil {
		t.Fatalf("decode %q: %v", r.Body, err)
	}
}

func (e *testEnv) doWith(c *http.Client, method, path, body string) response {
	e.t.Helper()
	req, err := http.NewRequest(method, e.srv.URL+path, strings.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	resp, err := c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return response{Code: resp.StatusCode, Body: string(b)}
}

func (e *testEnv) do(method, path, body string) response {
	e.t.Helper()
	return e.doWith(e.c, method, path, body)
}

// signIn runs the PIN flow in client c for the account behind token and
// returns the final poll response.
func (e *testEnv) signIn(c *http.Client, token string) response {
	e.t.Helper()
	if r := e.doWith(c, http.MethodPost, "/api/auth/plex/start", ""); r.Code != http.StatusOK {
		e.t.Fatalf("start: %d %s", r.Code, r.Body)
	}
	if r := e.doWith(c, http.MethodPost, "/api/auth/plex/poll", ""); r.Code != http.StatusAccepted {
		e.t.Fatalf("poll before approval: %d %s", r.Code, r.Body)
	}
	e.tv.ApproveLastPin(token)
	return e.doWith(c, http.MethodPost, "/api/auth/plex/poll", "")
}

// signedIn returns an env whose default client is signed in as "alice".
func signedIn(t *testing.T) *testEnv {
	t.Helper()
	e := newEnv(t)
	e.tv.AddUser("tok-alice", plex.User{UUID: "alice", Username: "alice"})
	if r := e.signIn(e.c, "tok-alice"); r.Code != http.StatusOK {
		t.Fatalf("sign-in: %d %s", r.Code, r.Body)
	}
	return e
}

func TestHealth(t *testing.T) {
	t.Parallel()
	r := newEnv(t).do(http.MethodGet, "/api/health", "")
	var body map[string]string
	r.decode(t, &body)
	if r.Code != http.StatusOK || body["status"] != "ok" {
		t.Fatalf("health = %d %s", r.Code, r.Body)
	}
}

func TestUnknownAPIRouteIs404(t *testing.T) {
	t.Parallel()
	if r := newEnv(t).do(http.MethodGet, "/api/nope", ""); r.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", r.Code)
	}
}

func TestSPAFallback(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, p := range []string{"/", "/libraries/1", "/_app/main.js"} {
		if r := e.do(http.MethodGet, p, ""); r.Code != http.StatusOK {
			t.Errorf("%s: status = %d, want 200", p, r.Code)
		}
	}
}

func TestReleaseNotesDevBuild(t *testing.T) {
	t.Parallel()
	r := signedIn(t).do(http.MethodGet, "/api/release-notes?since=0.1.0", "")
	var body struct {
		Current  string            `json:"current"`
		RepoURL  string            `json:"repo_url"`
		Releases []json.RawMessage `json:"releases"`
	}
	r.decode(t, &body)
	// Tests run as a "dev" build: no notes, but a valid, non-null list.
	if r.Code != http.StatusOK || body.Current != "dev" || body.RepoURL == "" || body.Releases == nil || len(body.Releases) != 0 {
		t.Fatalf("release-notes = %d %s", r.Code, r.Body)
	}
}
