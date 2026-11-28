// Package plex talks to plex.tv (sign-in, server discovery) and to Plex
// Media Servers. Tokens are always carried as secret.String.
package plex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/metadatarr/metadatarr/internal/secret"
	"github.com/metadatarr/metadatarr/internal/version"
)

// Default endpoints.
const (
	DefaultPlexTVURL  = "https://plex.tv"
	DefaultAuthAppURL = "https://app.plex.tv/auth"
	product           = "Metadatarr"
)

// ErrUnauthorized is returned when plex.tv or a server rejects a token.
var ErrUnauthorized = errors.New("plex: unauthorized")

// Client calls plex.tv on behalf of this Metadatarr instance.
type Client struct {
	BaseURL    string // plex.tv base URL (overridable in tests)
	AuthAppURL string // app.plex.tv auth page (overridable in tests)
	ClientID   string // stable X-Plex-Client-Identifier for this instance
	HTTP       *http.Client
}

// NewClient returns a Client for the real plex.tv.
func NewClient(clientID string) *Client {
	return &Client{
		BaseURL:    DefaultPlexTVURL,
		AuthAppURL: DefaultAuthAppURL,
		ClientID:   clientID,
		HTTP:       &http.Client{Timeout: 15 * time.Second},
	}
}

// Pin is a plex.tv sign-in PIN.
type Pin struct {
	ID        int64  `json:"id"`
	Code      string `json:"code"`
	AuthToken string `json:"authToken"`
}

// User is the signed-in plex.tv account.
type User struct {
	ID       int64  `json:"id"`
	UUID     string `json:"uuid"`
	Username string `json:"username"`
	Title    string `json:"title"`
	Thumb    string `json:"thumb"`
}

// Connection is one way to reach a server.
type Connection struct {
	Protocol string `json:"protocol"`
	Address  string `json:"address"`
	Port     int    `json:"port"`
	URI      string `json:"uri"`
	Local    bool   `json:"local"`
	Relay    bool   `json:"relay"`
}

// Resource is a device on the account; servers have "server" in Provides.
type Resource struct {
	Name             string       `json:"name"`
	Product          string       `json:"product"`
	ProductVersion   string       `json:"productVersion"`
	ClientIdentifier string       `json:"clientIdentifier"`
	Provides         string       `json:"provides"`
	Owned            bool         `json:"owned"`
	Presence         bool         `json:"presence"`
	AccessToken      string       `json:"accessToken"`
	Connections      []Connection `json:"connections"`
}

// IsServer reports whether the resource is a Plex Media Server.
func (r Resource) IsServer() bool {
	for _, p := range strings.Split(r.Provides, ",") {
		if strings.TrimSpace(p) == "server" {
			return true
		}
	}
	return false
}

func (c *Client) newRequest(ctx context.Context, method, path string, token secret.String) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+path, nil)
	if err != nil {
		return nil, err
	}
	setPlexHeaders(req, c.ClientID, token)
	return req, nil
}

func setPlexHeaders(req *http.Request, clientID string, token secret.String) {
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Plex-Product", product)
	req.Header.Set("X-Plex-Version", version.Version)
	req.Header.Set("X-Plex-Client-Identifier", clientID)
	if token.IsSet() {
		req.Header.Set("X-Plex-Token", token.Reveal())
	}
}

func (c *Client) do(req *http.Request, out any) error {
	resp, err := c.HTTP.Do(req)
	if err != nil {
		// url.Error includes the URL, which never contains the token (headers only).
		return fmt.Errorf("plex.tv request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return ErrUnauthorized
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		return fmt.Errorf("plex.tv %s %s: HTTP %d", req.Method, req.URL.Path, resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out); err != nil {
		return fmt.Errorf("decode plex.tv response: %w", err)
	}
	return nil
}

// CreatePin starts a sign-in.
func (c *Client) CreatePin(ctx context.Context) (Pin, error) {
	req, err := c.newRequest(ctx, http.MethodPost, "/api/v2/pins?strong=true", "")
	if err != nil {
		return Pin{}, err
	}
	var p Pin
	if err := c.do(req, &p); err != nil {
		return Pin{}, err
	}
	if p.ID == 0 || p.Code == "" {
		return Pin{}, errors.New("plex.tv returned an empty PIN")
	}
	return p, nil
}

// CheckPin returns the account token once the user approved the PIN, or an
// empty secret while it is still pending.
func (c *Client) CheckPin(ctx context.Context, id int64) (secret.String, error) {
	req, err := c.newRequest(ctx, http.MethodGet, "/api/v2/pins/"+strconv.FormatInt(id, 10), "")
	if err != nil {
		return "", err
	}
	var p Pin
	if err := c.do(req, &p); err != nil {
		return "", err
	}
	return secret.String(p.AuthToken), nil
}

// AuthURL is the plex.tv page where the user approves the PIN.
func (c *Client) AuthURL(code string) string {
	v := url.Values{}
	v.Set("clientID", c.ClientID)
	v.Set("code", code)
	v.Set("context[device][product]", product)
	return c.AuthAppURL + "#?" + v.Encode()
}

// User returns the account the token belongs to.
func (c *Client) User(ctx context.Context, token secret.String) (User, error) {
	req, err := c.newRequest(ctx, http.MethodGet, "/api/v2/user", token)
	if err != nil {
		return User{}, err
	}
	var u User
	if err := c.do(req, &u); err != nil {
		return User{}, err
	}
	if u.UUID == "" {
		return User{}, errors.New("plex.tv returned a user without uuid")
	}
	return u, nil
}

// Servers returns the Plex Media Servers visible to the account.
func (c *Client) Servers(ctx context.Context, token secret.String) ([]Resource, error) {
	req, err := c.newRequest(ctx, http.MethodGet, "/api/v2/resources?includeHttps=1&includeRelay=1", token)
	if err != nil {
		return nil, err
	}
	var all []Resource
	if err := c.do(req, &all); err != nil {
		return nil, err
	}
	servers := all[:0]
	for _, r := range all {
		if r.IsServer() {
			servers = append(servers, r)
		}
	}
	return servers, nil
}
