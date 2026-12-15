package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/plex/plextest"
	"github.com/metadatarr/metadatarr/internal/secret"
)

type meResponse struct {
	Authenticated bool `json:"authenticated"`
	SetupRequired bool `json:"setup_required"`
	User          *struct {
		Username string `json:"username"`
	} `json:"user"`
	Server *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		URL  string `json:"url"`
	} `json:"server"`
}

func TestFullSignInAndServerSelection(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	pms := plextest.NewServer(t, "machine-1", "server-token")
	e.tv.AddUser("tok-alice", plex.User{UUID: "alice", Username: "alice"},
		plextest.ServerResource("Home", "machine-1", "server-token", pms.URL))
	e.tv.AddUser("tok-bob", plex.User{UUID: "bob", Username: "bob"})

	// Anonymous: setup required, not authenticated.
	var me meResponse
	e.do(http.MethodGet, "/api/auth/me", "").decode(t, &me)
	if me.Authenticated || !me.SetupRequired {
		t.Fatalf("anonymous me = %+v", me)
	}

	// start returns the plex.tv auth URL and sets a login cookie.
	r := e.do(http.MethodPost, "/api/auth/plex/start", "")
	if !strings.Contains(r.Body, "auth_url") || !strings.Contains(r.Body, "code=CODE") {
		t.Fatalf("start body = %s", r.Body)
	}
	e.tv.ApproveLastPin("tok-alice")
	if r := e.do(http.MethodPost, "/api/auth/plex/poll", ""); r.Code != http.StatusOK {
		t.Fatalf("poll = %d %s", r.Code, r.Body)
	}

	e.do(http.MethodGet, "/api/auth/me", "").decode(t, &me)
	if !me.Authenticated || me.User == nil || me.User.Username != "alice" || me.Server != nil {
		t.Fatalf("signed-in me = %+v", me)
	}

	r = e.do(http.MethodGet, "/api/plex/servers", "")
	if r.Code != http.StatusOK || !strings.Contains(r.Body, `"machine-1"`) {
		t.Fatalf("servers = %d %s", r.Code, r.Body)
	}
	if strings.Contains(r.Body, "server-token") || strings.Contains(r.Body, "tok-alice") {
		t.Fatal("servers response leaks a token")
	}

	if r := e.do(http.MethodPut, "/api/plex/server", `{"server_id":"unknown"}`); r.Code != http.StatusNotFound {
		t.Fatalf("select unknown = %d %s", r.Code, r.Body)
	}
	r = e.do(http.MethodPut, "/api/plex/server", `{"server_id":"machine-1"}`)
	if r.Code != http.StatusOK || !strings.Contains(r.Body, pms.URL) || strings.Contains(r.Body, "server-token") {
		t.Fatalf("select = %d %s", r.Code, r.Body)
	}

	e.do(http.MethodGet, "/api/auth/me", "").decode(t, &me)
	if me.SetupRequired || me.Server == nil || me.Server.Name != "Home" {
		t.Fatalf("after setup me = %+v", me)
	}

	// Another account is now refused.
	bob := newBrowser()
	if r := e.signIn(bob, "tok-bob"); r.Code != http.StatusForbidden {
		t.Fatalf("bob sign-in = %d %s, want 403", r.Code, r.Body)
	}
	if r := e.doWith(bob, http.MethodGet, "/api/settings", ""); r.Code != http.StatusUnauthorized {
		t.Fatalf("bob settings = %d, want 401", r.Code)
	}

	// Logout.
	if r := e.do(http.MethodPost, "/api/auth/logout", ""); r.Code != http.StatusNoContent {
		t.Fatalf("logout = %d", r.Code)
	}
	if r := e.do(http.MethodGet, "/api/plex/server", ""); r.Code != http.StatusUnauthorized {
		t.Fatalf("after logout = %d, want 401", r.Code)
	}
}

func TestPollWithoutStartIsGone(t *testing.T) {
	t.Parallel()
	if r := newEnv(t).do(http.MethodPost, "/api/auth/plex/poll", ""); r.Code != http.StatusGone {
		t.Fatalf("status = %d, want 410", r.Code)
	}
}

func TestProtectedRoutesRequireSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, rt := range []struct{ method, path string }{
		{http.MethodGet, "/api/plex/servers"},
		{http.MethodGet, "/api/plex/server"},
		{http.MethodPut, "/api/plex/server"},
		{http.MethodGet, "/api/settings"},
		{http.MethodPut, "/api/settings"},
		{http.MethodGet, "/api/release-notes"},
	} {
		if r := e.do(rt.method, rt.path, "{}"); r.Code != http.StatusUnauthorized {
			t.Errorf("%s %s = %d, want 401", rt.method, rt.path, r.Code)
		}
	}
}

func TestSessionCookieAttributes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.tv.AddUser("tok", plex.User{UUID: "u"})
	c := &http.Client{} // no jar: inspect raw Set-Cookie
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/api/auth/plex/start", nil)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	var login *http.Cookie
	for _, ck := range resp.Cookies() {
		if ck.Name == loginCookie {
			login = ck
		}
	}
	if login == nil || !login.HttpOnly || login.SameSite != http.SameSiteLaxMode {
		t.Fatalf("login cookie = %+v", login)
	}

	e.tv.ApproveLastPin("tok")
	req, _ = http.NewRequest(http.MethodPost, e.srv.URL+"/api/auth/plex/poll", nil)
	req.AddCookie(login)
	req.Header.Set("X-Forwarded-Proto", "https")
	resp, err = c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	var sess *http.Cookie
	for _, ck := range resp.Cookies() {
		if ck.Name == sessionCookie {
			sess = ck
		}
	}
	if sess == nil || !sess.HttpOnly || !sess.Secure || sess.SameSite != http.SameSiteLaxMode || sess.MaxAge <= 0 {
		t.Fatalf("session cookie = %+v", sess)
	}
}

// TestAPIToken: METADATARR_API_TOKEN (#187) reads the API without a session,
// GET and HEAD only; a wrong or missing token is a 401 as before.
func TestAPIToken(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	const token = "0123456789abcdef0123456789abcdef"
	d := e.deps
	d.APIToken = secret.String(token)
	srv := httptest.NewServer(New(testUI(), d))
	t.Cleanup(srv.Close)
	for _, tc := range []struct {
		name, method, path, auth string
		want                     int
	}{
		{"read with the token", http.MethodGet, "/api/settings", "Bearer " + token, http.StatusOK},
		{"head with the token", http.MethodHead, "/api/release-notes", "Bearer " + token, http.StatusOK},
		{"write with the token", http.MethodPut, "/api/settings", "Bearer " + token, http.StatusForbidden},
		{"delete with the token", http.MethodDelete, "/api/subtitles/batch", "Bearer " + token, http.StatusForbidden},
		{"wrong token", http.MethodGet, "/api/settings", "Bearer " + strings.Repeat("x", len(token)), http.StatusUnauthorized},
		{"not bearer", http.MethodGet, "/api/settings", token, http.StatusUnauthorized},
		{"no token", http.MethodGet, "/api/settings", "", http.StatusUnauthorized},
	} {
		req, err := http.NewRequest(tc.method, srv.URL+tc.path, strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		if tc.auth != "" {
			req.Header.Set("Authorization", tc.auth)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Errorf("%s: %s %s = %d, want %d", tc.name, tc.method, tc.path, resp.StatusCode, tc.want)
		}
	}
	// Off when unset: the same token is refused by a server without one.
	req, _ := http.NewRequest(http.MethodGet, e.srv.URL+"/api/settings", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("no token configured: %d, want 401", resp.StatusCode)
	}
}
