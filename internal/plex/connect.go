package plex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/metadatarr/metadatarr/internal/secret"
)

// ConnectTimeout bounds each connection test.
var ConnectTimeout = 5 * time.Second

type identity struct {
	MediaContainer struct {
		MachineIdentifier string `json:"machineIdentifier"`
		Version           string `json:"version"`
	} `json:"MediaContainer"`
}

// connectionRank orders connections: local before remote, direct before
// relay, https before http.
func connectionRank(c Connection) int {
	r := 0
	if !c.Local {
		r += 4
	}
	if c.Relay {
		r += 8
	}
	if c.Protocol != "https" {
		r++
	}
	return r
}

// ConnectionResult is the outcome of testing one connection.
type ConnectionResult struct {
	Connection Connection
	Version    string
	Err        error
}

// BestConnection tests every connection of the server concurrently and
// returns the best reachable one whose machine identifier matches.
func BestConnection(ctx context.Context, hc *http.Client, clientID string, server Resource) (Connection, string, []ConnectionResult, error) {
	conns := append([]Connection(nil), server.Connections...)
	sort.SliceStable(conns, func(i, j int) bool { return connectionRank(conns[i]) < connectionRank(conns[j]) })

	results := make([]ConnectionResult, len(conns))
	var wg sync.WaitGroup
	for i, c := range conns {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := TestConnection(ctx, hc, clientID, c.URI, secret.String(server.AccessToken), server.ClientIdentifier)
			results[i] = ConnectionResult{Connection: c, Version: v, Err: err}
		}()
	}
	wg.Wait()

	for _, r := range results {
		if r.Err == nil {
			return r.Connection, r.Version, results, nil
		}
	}
	return Connection{}, "", results, fmt.Errorf("no reachable connection to server %q", server.Name)
}

// TestConnection checks that the server at uri answers with the expected
// machine identifier. It returns the server version.
func TestConnection(ctx context.Context, hc *http.Client, clientID, uri string, token secret.String, machineID string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, ConnectTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(uri, "/")+"/identity", nil)
	if err != nil {
		return "", err
	}
	setPlexHeaders(req, clientID, token)
	resp, err := hc.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized {
		return "", ErrUnauthorized
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var id identity
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&id); err != nil {
		return "", fmt.Errorf("decode identity: %w", err)
	}
	if id.MediaContainer.MachineIdentifier != machineID {
		return "", errors.New("machine identifier mismatch")
	}
	return id.MediaContainer.Version, nil
}
