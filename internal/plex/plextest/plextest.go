// Package plextest provides fake plex.tv and Plex Media Server endpoints for
// tests. Nothing here talks to the real Plex services.
package plextest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/vince5678/metadatarr/internal/plex"
)

// PlexTV is a fake plex.tv.
type PlexTV struct {
	*httptest.Server

	mu        sync.Mutex
	nextPin   int64
	pins      map[int64]string // pin id -> approved token ("" = pending)
	users     map[string]plex.User
	resources map[string][]plex.Resource
	// ClientIDs records the X-Plex-Client-Identifier of every request.
	ClientIDs []string
}

// NewPlexTV starts a fake plex.tv; it is closed when the test ends.
func NewPlexTV(t *testing.T) *PlexTV {
	t.Helper()
	f := &PlexTV{pins: map[int64]string{}, users: map[string]plex.User{}, resources: map[string][]plex.Resource{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v2/pins", f.createPin)
	mux.HandleFunc("GET /api/v2/pins/{id}", f.getPin)
	mux.HandleFunc("GET /api/v2/user", f.user)
	mux.HandleFunc("GET /api/v2/resources", f.listResources)
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

// Client returns a plex.Client pointed at this fake.
func (f *PlexTV) Client(clientID string) *plex.Client {
	c := plex.NewClient(clientID)
	c.BaseURL = f.URL
	c.AuthAppURL = f.URL + "/auth"
	return c
}

// AddUser registers an account reachable with token.
func (f *PlexTV) AddUser(token string, u plex.User, resources ...plex.Resource) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.users[token] = u
	f.resources[token] = resources
}

// ApproveLastPin simulates the user approving the most recent PIN with the
// account identified by token. It returns false if there is no PIN.
func (f *PlexTV) ApproveLastPin(token string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.nextPin == 0 {
		return false
	}
	f.pins[f.nextPin] = token
	return true
}

func (f *PlexTV) record(r *http.Request) {
	f.mu.Lock()
	f.ClientIDs = append(f.ClientIDs, r.Header.Get("X-Plex-Client-Identifier"))
	f.mu.Unlock()
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (f *PlexTV) createPin(w http.ResponseWriter, r *http.Request) {
	f.record(r)
	f.mu.Lock()
	f.nextPin++
	id := f.nextPin
	f.pins[id] = ""
	f.mu.Unlock()
	writeJSON(w, plex.Pin{ID: id, Code: "CODE" + strconv.FormatInt(id, 10)})
}

func (f *PlexTV) getPin(w http.ResponseWriter, r *http.Request) {
	f.record(r)
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	f.mu.Lock()
	tok, ok := f.pins[id]
	f.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, plex.Pin{ID: id, Code: "CODE" + strconv.FormatInt(id, 10), AuthToken: tok})
}

func (f *PlexTV) tokenUser(r *http.Request) (string, bool) {
	tok := r.Header.Get("X-Plex-Token")
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.users[tok]
	return tok, ok
}

func (f *PlexTV) user(w http.ResponseWriter, r *http.Request) {
	f.record(r)
	tok, ok := f.tokenUser(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	f.mu.Lock()
	u := f.users[tok]
	f.mu.Unlock()
	writeJSON(w, u)
}

func (f *PlexTV) listResources(w http.ResponseWriter, r *http.Request) {
	f.record(r)
	tok, ok := f.tokenUser(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	f.mu.Lock()
	res := f.resources[tok]
	f.mu.Unlock()
	if res == nil {
		res = []plex.Resource{}
	}
	writeJSON(w, res)
}

// NewServer starts a fake Plex Media Server that answers /identity with
// machineID when called with token.
func NewServer(t *testing.T, machineID, token string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /identity", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Plex-Token") != token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		writeJSON(w, map[string]any{"MediaContainer": map[string]any{
			"machineIdentifier": machineID, "version": "1.41.0",
		}})
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

// ServerResource builds an owned server resource with the given connections.
func ServerResource(name, machineID, token string, uris ...string) plex.Resource {
	r := plex.Resource{
		Name: name, Product: "Plex Media Server", ProductVersion: "1.41.0",
		ClientIdentifier: machineID, Provides: "server", Owned: true, Presence: true,
		AccessToken: token,
	}
	for _, u := range uris {
		r.Connections = append(r.Connections, plex.Connection{
			Protocol: strings.SplitN(u, ":", 2)[0], URI: u, Local: true,
		})
	}
	return r
}
