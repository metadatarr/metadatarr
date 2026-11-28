package auth

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/plex/plextest"
	"github.com/metadatarr/metadatarr/internal/store"
)

type env struct {
	m   *Manager
	tv  *plextest.PlexTV
	ctx context.Context
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), store.FileName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	tv := plextest.NewPlexTV(t)
	return &env{m: NewManager(db, tv.Client, nil), tv: tv, ctx: context.Background()}
}

// login runs the whole PIN flow for the account behind token.
func (e *env) login(t *testing.T, token string) (string, error) {
	t.Helper()
	loginID, _, err := e.m.StartLogin(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := e.m.PollLogin(e.ctx, loginID); raw != "" || err != nil {
		t.Fatalf("before approval: raw=%q err=%v", raw, err)
	}
	e.tv.ApproveLastPin(token)
	return e.m.PollLogin(e.ctx, loginID)
}

func TestClientIDIsStable(t *testing.T) {
	e := newEnv(t)
	a, err := e.m.Config(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := e.m.Config(e.ctx)
	if a.ClientID == "" || a.ClientID != b.ClientID {
		t.Fatalf("client id not stable: %q vs %q", a.ClientID, b.ClientID)
	}
}

func TestSetupThenOnlyAdminCanSignIn(t *testing.T) {
	e := newEnv(t)
	pms := plextest.NewServer(t, "machine-1", "server-token")
	e.tv.AddUser("tok-alice", plex.User{UUID: "alice", Username: "alice"},
		plextest.ServerResource("Home", "machine-1", "server-token", pms.URL))
	e.tv.AddUser("tok-bob", plex.User{UUID: "bob", Username: "bob"})

	// Setup mode: anyone may sign in.
	aliceRaw, err := e.login(t, "tok-alice")
	if err != nil || aliceRaw == "" {
		t.Fatalf("alice login: %v", err)
	}
	bobRaw, err := e.login(t, "tok-bob")
	if err != nil || bobRaw == "" {
		t.Fatalf("bob login during setup: %v", err)
	}

	alice, _ := e.m.Session(e.ctx, aliceRaw)
	servers, err := e.m.OwnedServers(e.ctx, alice)
	if err != nil || len(servers) != 1 || servers[0].ID != "machine-1" {
		t.Fatalf("OwnedServers = %+v, %v", servers, err)
	}
	cfg, err := e.m.SelectServer(e.ctx, alice, "machine-1")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AdminUUID != "alice" || cfg.ServerURL != pms.URL || cfg.ServerToken.Reveal() != "server-token" || cfg.ServerVersion != "1.41.0" {
		t.Fatalf("config = %+v", cfg)
	}

	// Bob's setup-time session is revoked, and he can no longer sign in.
	if s, _ := e.m.Session(e.ctx, bobRaw); s != nil {
		t.Error("bob's session survived server selection")
	}
	if _, err := e.login(t, "tok-bob"); !errors.Is(err, ErrForbidden) {
		t.Errorf("bob login after setup: err = %v, want ErrForbidden", err)
	}
	// Alice still can.
	if s, _ := e.m.Session(e.ctx, aliceRaw); s == nil {
		t.Error("alice's session was revoked")
	}
	if raw, err := e.login(t, "tok-alice"); err != nil || raw == "" {
		t.Errorf("alice re-login: %v", err)
	}
}

func TestSelectServerRules(t *testing.T) {
	e := newEnv(t)
	shared := plextest.ServerResource("Friend", "machine-2", "t2", "http://127.0.0.1:1")
	shared.Owned = false
	e.tv.AddUser("tok-alice", plex.User{UUID: "alice"}, shared)
	raw, _ := e.login(t, "tok-alice")
	s, _ := e.m.Session(e.ctx, raw)

	if _, err := e.m.SelectServer(e.ctx, s, "machine-2"); !errors.Is(err, ErrServerNotFound) {
		t.Errorf("shared server: err = %v, want ErrServerNotFound", err)
	}
	if _, err := e.m.SelectServer(e.ctx, s, "nope"); !errors.Is(err, ErrServerNotFound) {
		t.Errorf("unknown server: err = %v, want ErrServerNotFound", err)
	}
}

func TestLoginExpiry(t *testing.T) {
	e := newEnv(t)
	if _, err := e.m.PollLogin(e.ctx, "never-started"); !errors.Is(err, ErrLoginExpired) {
		t.Fatalf("unknown login: %v", err)
	}
	loginID, _, err := e.m.StartLogin(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	e.m.now = func() time.Time { return time.Now().Add(pinTTL + time.Minute) }
	if _, err := e.m.PollLogin(e.ctx, loginID); !errors.Is(err, ErrLoginExpired) {
		t.Fatalf("expired login: %v", err)
	}
}

func TestSessionExpiryAndLogout(t *testing.T) {
	e := newEnv(t)
	e.tv.AddUser("tok", plex.User{UUID: "u", Username: "u"})
	raw, err := e.login(t, "tok")
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := e.m.Session(e.ctx, raw); s == nil || s.PlexToken.Reveal() != "tok" {
		t.Fatal("session not found")
	}
	if s, _ := e.m.Session(e.ctx, "forged"); s != nil {
		t.Fatal("forged cookie accepted")
	}

	e.m.now = func() time.Time { return time.Now().Add(SessionTTL + time.Hour) }
	if s, _ := e.m.Session(e.ctx, raw); s != nil {
		t.Fatal("expired session accepted")
	}

	e.m.now = time.Now
	raw, _ = e.login(t, "tok")
	if err := e.m.Logout(e.ctx, raw); err != nil {
		t.Fatal(err)
	}
	if s, _ := e.m.Session(e.ctx, raw); s != nil {
		t.Fatal("session survived logout")
	}
}

func TestSessionTokenIsHashedAtRest(t *testing.T) {
	e := newEnv(t)
	e.tv.AddUser("tok", plex.User{UUID: "u"})
	raw, _ := e.login(t, "tok")
	var n int
	if err := e.m.db.QueryRowContext(e.ctx, `SELECT COUNT(*) FROM sessions WHERE token_hash = ?`, raw).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatal("raw session token stored in the database")
	}
}

func TestTooManyPendingLogins(t *testing.T) {
	e := newEnv(t)
	for range maxPendingLogin {
		if _, _, err := e.m.StartLogin(e.ctx); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := e.m.StartLogin(e.ctx); !errors.Is(err, ErrTooManyLogins) {
		t.Fatalf("err = %v, want ErrTooManyLogins", err)
	}
}
