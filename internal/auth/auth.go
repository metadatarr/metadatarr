// Package auth implements sign-in with plex.tv, UI sessions and the
// selection of the Plex Media Server.
//
// Access rule: until a server is selected ("setup mode") any Plex account may
// sign in. The account that selects the server becomes the admin; from then
// on only the admin may sign in.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/secret"
)

// Tunables.
const (
	SessionTTL      = 30 * 24 * time.Hour
	pinTTL          = 10 * time.Minute
	maxPendingLogin = 100
)

// Errors.
var (
	ErrForbidden      = errors.New("this Plex account is not allowed to use this Metadatarr instance")
	ErrLoginExpired   = errors.New("sign-in expired, start again")
	ErrTooManyLogins  = errors.New("too many sign-ins in progress, try again later")
	ErrServerNotFound = errors.New("server not found among the servers owned by this account")
	ErrNoServer       = errors.New("no Plex server selected yet")
)

// Config is the stored Plex configuration.
type Config struct {
	ClientID      string
	AdminUUID     string
	AdminUsername string
	ServerID      string
	ServerName    string
	ServerURL     string
	ServerToken   secret.String
	ServerVersion string
}

// Configured reports whether a server has been selected.
func (c Config) Configured() bool { return c.ServerID != "" }

// Session is a signed-in UI session.
type Session struct {
	UserUUID  string
	Username  string
	Thumb     string
	PlexToken secret.String
	ExpiresAt time.Time
}

type pendingLogin struct {
	pinID   int64
	expires time.Time
}

// Manager holds the auth state.
type Manager struct {
	db      *sql.DB
	newPlex func(clientID string) *plex.Client
	http    *http.Client // used for server connection tests
	now     func() time.Time

	mu      sync.Mutex
	pending map[string]pendingLogin
}

// NewManager returns a Manager. newPlex builds a plex.tv client for the
// instance's client identifier (inject a fake in tests).
func NewManager(db *sql.DB, newPlex func(clientID string) *plex.Client, hc *http.Client) *Manager {
	if hc == nil {
		hc = &http.Client{Transport: plex.Transport}
	}
	return &Manager{db: db, newPlex: newPlex, http: hc, now: time.Now, pending: map[string]pendingLogin{}}
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// Config returns the Plex configuration, creating the client identifier on
// first use.
func (m *Manager) Config(ctx context.Context) (Config, error) {
	var c Config
	var tok string
	err := m.db.QueryRowContext(ctx, `SELECT client_id, admin_uuid, admin_username, server_id,
		server_name, server_url, server_token, server_version FROM plex_config WHERE id = 1`).
		Scan(&c.ClientID, &c.AdminUUID, &c.AdminUsername, &c.ServerID, &c.ServerName, &c.ServerURL, &tok, &c.ServerVersion)
	if errors.Is(err, sql.ErrNoRows) {
		id, gerr := randomToken()
		if gerr != nil {
			return Config{}, gerr
		}
		if _, err := m.db.ExecContext(ctx, `INSERT OR IGNORE INTO plex_config (id, client_id) VALUES (1, ?)`, "metadatarr-"+id[:24]); err != nil {
			return Config{}, fmt.Errorf("init plex config: %w", err)
		}
		return m.Config(ctx)
	}
	if err != nil {
		return Config{}, fmt.Errorf("read plex config: %w", err)
	}
	c.ServerToken = secret.String(tok)
	return c, nil
}

func (m *Manager) plexClient(ctx context.Context) (*plex.Client, Config, error) {
	cfg, err := m.Config(ctx)
	if err != nil {
		return nil, Config{}, err
	}
	return m.newPlex(cfg.ClientID), cfg, nil
}

// StartLogin creates a plex.tv PIN. It returns an opaque login ID (to be kept
// in a short-lived cookie) and the plex.tv URL the user must open.
func (m *Manager) StartLogin(ctx context.Context) (loginID, authURL string, err error) {
	pc, _, err := m.plexClient(ctx)
	if err != nil {
		return "", "", err
	}

	m.mu.Lock()
	m.purgeLocked()
	full := len(m.pending) >= maxPendingLogin
	m.mu.Unlock()
	if full {
		return "", "", ErrTooManyLogins
	}

	pin, err := pc.CreatePin(ctx)
	if err != nil {
		return "", "", err
	}
	loginID, err = randomToken()
	if err != nil {
		return "", "", err
	}
	m.mu.Lock()
	m.pending[loginID] = pendingLogin{pinID: pin.ID, expires: m.now().Add(pinTTL)}
	m.mu.Unlock()
	return loginID, pc.AuthURL(pin.Code), nil
}

func (m *Manager) purgeLocked() {
	now := m.now()
	for k, p := range m.pending {
		if now.After(p.expires) {
			delete(m.pending, k)
		}
	}
}

// PollLogin checks the PIN behind loginID. It returns ("", nil) while the user
// has not approved yet, or a new session cookie value once signed in.
func (m *Manager) PollLogin(ctx context.Context, loginID string) (string, error) {
	m.mu.Lock()
	p, ok := m.pending[loginID]
	if ok && m.now().After(p.expires) {
		delete(m.pending, loginID)
		ok = false
	}
	m.mu.Unlock()
	if !ok {
		return "", ErrLoginExpired
	}

	pc, cfg, err := m.plexClient(ctx)
	if err != nil {
		return "", err
	}
	token, err := pc.CheckPin(ctx, p.pinID)
	if err != nil {
		return "", err
	}
	if !token.IsSet() {
		return "", nil
	}

	m.mu.Lock()
	delete(m.pending, loginID)
	m.mu.Unlock()

	user, err := pc.User(ctx, token)
	if err != nil {
		return "", err
	}
	if cfg.AdminUUID != "" && user.UUID != cfg.AdminUUID {
		return "", ErrForbidden
	}
	return m.createSession(ctx, user, token)
}

func (m *Manager) createSession(ctx context.Context, user plex.User, token secret.String) (string, error) {
	raw, err := randomToken()
	if err != nil {
		return "", err
	}
	now := m.now()
	username := user.Username
	if username == "" {
		username = user.Title
	}
	if _, err := m.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < ?`, now.Unix()); err != nil {
		return "", err
	}
	_, err = m.db.ExecContext(ctx, `INSERT INTO sessions (token_hash, user_uuid, username, thumb, plex_token, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		hashToken(raw), user.UUID, username, user.Thumb, token.Reveal(), now.Unix(), now.Add(SessionTTL).Unix())
	if err != nil {
		return "", fmt.Errorf("create session: %w", err)
	}
	return raw, nil
}

// Session returns the session for a cookie value, or nil if it is unknown,
// expired, or belongs to an account that is no longer allowed.
func (m *Manager) Session(ctx context.Context, raw string) (*Session, error) {
	if raw == "" {
		return nil, nil
	}
	var s Session
	var tok string
	var exp int64
	err := m.db.QueryRowContext(ctx, `SELECT user_uuid, username, thumb, plex_token, expires_at
		FROM sessions WHERE token_hash = ?`, hashToken(raw)).Scan(&s.UserUUID, &s.Username, &s.Thumb, &tok, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.PlexToken = secret.String(tok)
	s.ExpiresAt = time.Unix(exp, 0)
	if m.now().After(s.ExpiresAt) {
		_ = m.Logout(ctx, raw)
		return nil, nil
	}
	cfg, err := m.Config(ctx)
	if err != nil {
		return nil, err
	}
	if cfg.AdminUUID != "" && s.UserUUID != cfg.AdminUUID {
		return nil, nil
	}
	return &s, nil
}

// Logout deletes a session.
func (m *Manager) Logout(ctx context.Context, raw string) error {
	_, err := m.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hashToken(raw))
	return err
}

// ServerInfo describes a server the signed-in account owns.
type ServerInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Online      bool   `json:"online"`
	Connections int    `json:"connections"`
}

// OwnedServers lists the servers owned by the session's account.
func (m *Manager) OwnedServers(ctx context.Context, s *Session) ([]ServerInfo, error) {
	pc, _, err := m.plexClient(ctx)
	if err != nil {
		return nil, err
	}
	all, err := pc.Servers(ctx, s.PlexToken)
	if err != nil {
		return nil, err
	}
	out := []ServerInfo{}
	for _, r := range all {
		if !r.Owned {
			continue
		}
		out = append(out, ServerInfo{
			ID: r.ClientIdentifier, Name: r.Name, Version: r.ProductVersion,
			Online: r.Presence, Connections: len(r.Connections),
		})
	}
	return out, nil
}

// SelectServer picks one of the session account's owned servers, finds the
// best working connection and saves it. The session's account becomes the
// admin, and every other session is revoked.
func (m *Manager) SelectServer(ctx context.Context, s *Session, serverID string) (Config, error) {
	pc, cfg, err := m.plexClient(ctx)
	if err != nil {
		return Config{}, err
	}
	if cfg.AdminUUID != "" && cfg.AdminUUID != s.UserUUID {
		return Config{}, ErrForbidden
	}
	all, err := pc.Servers(ctx, s.PlexToken)
	if err != nil {
		return Config{}, err
	}
	var server *plex.Resource
	for i := range all {
		if all[i].Owned && all[i].ClientIdentifier == serverID {
			server = &all[i]
			break
		}
	}
	if server == nil {
		return Config{}, ErrServerNotFound
	}
	conn, ver, results, err := plex.BestConnection(ctx, m.http, cfg.ClientID, *server)
	for _, r := range results {
		if r.Err != nil {
			slog.Info("plex connection failed", "uri", r.Connection.URI, "local", r.Connection.Local, "err", r.Err)
		}
	}
	if err != nil {
		return Config{}, err
	}

	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return Config{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `UPDATE plex_config SET admin_uuid = ?, admin_username = ?, server_id = ?,
		server_name = ?, server_url = ?, server_token = ?, server_version = ?,
		updated_at = strftime('%Y-%m-%dT%H:%M:%SZ','now') WHERE id = 1`,
		s.UserUUID, s.Username, server.ClientIdentifier, server.Name, conn.URI, server.AccessToken, ver); err != nil {
		return Config{}, fmt.Errorf("save server: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_uuid != ?`, s.UserUUID); err != nil {
		return Config{}, err
	}
	if err := tx.Commit(); err != nil {
		return Config{}, err
	}
	return m.Config(ctx)
}

// ServerClient returns a client for the selected Plex server, or ErrNoServer.
func (m *Manager) ServerClient(ctx context.Context) (*plex.PMS, error) {
	cfg, err := m.Config(ctx)
	if err != nil {
		return nil, err
	}
	if !cfg.Configured() {
		return nil, ErrNoServer
	}
	return plex.NewPMS(cfg.ServerURL, cfg.ServerToken, cfg.ClientID), nil
}
