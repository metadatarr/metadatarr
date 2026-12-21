package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/metadatarr/metadatarr/internal/auth"
	"github.com/metadatarr/metadatarr/internal/plex"
)

const (
	sessionCookie = "metadatarr_session"
	loginCookie   = "metadatarr_login"
)

type ctxKey int

const sessionKey ctxKey = 0

func sessionFrom(ctx context.Context) *auth.Session {
	s, _ := ctx.Value(sessionKey).(*auth.Session)
	return s
}

// isSecure reports whether the browser reached us over HTTPS (directly or via
// a reverse proxy), so cookies can be marked Secure.
func isSecure(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

func setCookie(w http.ResponseWriter, r *http.Request, name, value string, maxAge time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		MaxAge:   int(maxAge.Seconds()),
		HttpOnly: true,
		Secure:   isSecure(r),
		SameSite: http.SameSiteLaxMode,
	})
}

func clearCookie(w http.ResponseWriter, r *http.Request, name string) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: isSecure(r), SameSite: http.SameSiteLaxMode,
	})
}

func cookieValue(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	return c.Value
}

// requireSession rejects requests without a valid session.
func (s *Server) requireSession(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if sessionFrom(r.Context()) == bulkSession { // a batch action replaying a write route, in-process
			next(w, r)
			return
		}
		if cookieValue(r, sessionCookie) == "" && r.Header.Get("Authorization") != "" {
			s.tokenSession(w, r, next)
			return
		}
		sess, err := s.auth.Session(r.Context(), cookieValue(r, sessionCookie))
		if err != nil {
			slog.Error("session lookup", "err", err)
			writeError(w, http.StatusInternalServerError, "session lookup failed")
			return
		}
		if sess == nil {
			writeError(w, http.StatusUnauthorized, "sign in with Plex first")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), sessionKey, sess)))
	}
}

func (s *Server) handleLoginStart(w http.ResponseWriter, r *http.Request) {
	loginID, authURL, err := s.auth.StartLogin(r.Context())
	switch {
	case errors.Is(err, auth.ErrTooManyLogins):
		writeError(w, http.StatusTooManyRequests, err.Error())
		return
	case err != nil:
		slog.Error("start plex login", "err", err)
		writeError(w, http.StatusBadGateway, "could not reach plex.tv")
		return
	}
	setCookie(w, r, loginCookie, loginID, 10*time.Minute)
	writeJSON(w, http.StatusOK, map[string]string{"auth_url": authURL})
}

func (s *Server) handleLoginPoll(w http.ResponseWriter, r *http.Request) {
	raw, err := s.auth.PollLogin(r.Context(), cookieValue(r, loginCookie))
	switch {
	case errors.Is(err, auth.ErrLoginExpired):
		clearCookie(w, r, loginCookie)
		writeJSON(w, http.StatusGone, map[string]string{"status": "expired", "error": err.Error()})
	case errors.Is(err, auth.ErrForbidden):
		clearCookie(w, r, loginCookie)
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "forbidden", "error": err.Error()})
	case err != nil:
		slog.Error("poll plex login", "err", err)
		writeError(w, http.StatusBadGateway, "could not reach plex.tv")
	case raw == "":
		writeJSON(w, http.StatusAccepted, map[string]string{"status": "pending"})
	default:
		clearCookie(w, r, loginCookie)
		setCookie(w, r, sessionCookie, raw, auth.SessionTTL)
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if raw := cookieValue(r, sessionCookie); raw != "" {
		if err := s.auth.Logout(r.Context(), raw); err != nil {
			slog.Error("logout", "err", err)
		}
	}
	clearCookie(w, r, sessionCookie)
	w.WriteHeader(http.StatusNoContent)
}

type serverView struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	URL     string `json:"url"`
	Version string `json:"version"`
}

func viewServer(c auth.Config) *serverView {
	if !c.Configured() {
		return nil
	}
	return &serverView{ID: c.ServerID, Name: c.ServerName, URL: c.ServerURL, Version: c.ServerVersion}
}

// handleMe tells the UI who is signed in and whether setup is needed. It never
// fails for anonymous users.
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.auth.Config(r.Context())
	if err != nil {
		slog.Error("read config", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read configuration")
		return
	}
	resp := map[string]any{
		"authenticated":  false,
		"setup_required": !cfg.Configured(),
	}
	sess, err := s.auth.Session(r.Context(), cookieValue(r, sessionCookie))
	if err != nil {
		slog.Error("session lookup", "err", err)
	}
	if sess != nil {
		resp["authenticated"] = true
		resp["user"] = map[string]string{"username": sess.Username, "thumb": sess.Thumb}
		resp["server"] = viewServer(cfg)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleListServers(w http.ResponseWriter, r *http.Request) {
	servers, err := s.auth.OwnedServers(r.Context(), sessionFrom(r.Context()))
	if err != nil {
		slog.Error("list plex servers", "err", err)
		writeError(w, http.StatusBadGateway, "could not list servers from plex.tv")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"servers": servers})
}

func (s *Server) handleGetServer(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.auth.Config(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read configuration")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"server": viewServer(cfg)})
}

func (s *Server) handleSelectServer(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var body struct {
		ServerID string `json:"server_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.ServerID == "" {
		writeError(w, http.StatusBadRequest, `body must be {"server_id": "..."}`)
		return
	}
	cfg, err := s.auth.SelectServer(r.Context(), sessionFrom(r.Context()), body.ServerID)
	switch {
	case errors.Is(err, auth.ErrForbidden):
		writeError(w, http.StatusForbidden, err.Error())
		return
	case errors.Is(err, auth.ErrServerNotFound):
		writeError(w, http.StatusNotFound, err.Error())
		return
	case errors.Is(err, plex.ErrUnauthorized):
		writeError(w, http.StatusBadGateway, "plex.tv rejected the account token, sign in again")
		return
	case err != nil:
		slog.Error("select plex server", "err", err)
		writeError(w, http.StatusBadGateway, "could not connect to the server: "+err.Error())
		return
	}
	slog.Info("plex server selected", "server", cfg.ServerName, "url", cfg.ServerURL, "admin", cfg.AdminUsername)
	writeJSON(w, http.StatusOK, map[string]any{"server": viewServer(cfg)})
}

// apiTokenSession stands for a request made with the API token (#187): it
// has no Plex account, so routes that need one (choosing the server) fail.
var apiTokenSession = &auth.Session{Username: "API token"}

// tokenSession serves a request that carries "Authorization: Bearer <token>"
// and no session cookie: with the right METADATARR_API_TOKEN a GET or HEAD
// runs, any other method is refused (the token only reads).
func (s *Server) tokenSession(w http.ResponseWriter, r *http.Request, next http.HandlerFunc) {
	want := s.apiToken.Reveal()
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if want == "" || !ok || subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
		writeError(w, http.StatusUnauthorized, "sign in with Plex first")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusForbidden, "the API token only reads (GET)")
		return
	}
	next(w, r.WithContext(context.WithValue(r.Context(), sessionKey, apiTokenSession)))
}
