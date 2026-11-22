package plex_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/vince5678/metadatarr/internal/plex"
	"github.com/vince5678/metadatarr/internal/plex/plextest"
	"github.com/vince5678/metadatarr/internal/secret"
)

func TestPinFlowAndUser(t *testing.T) {
	ctx := context.Background()
	tv := plextest.NewPlexTV(t)
	tv.AddUser("tok-alice", plex.User{UUID: "alice", Username: "alice"})
	c := tv.Client("client-1")

	pin, err := c.CreatePin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if u := c.AuthURL(pin.Code); !strings.Contains(u, "code="+pin.Code) || !strings.Contains(u, "clientID=client-1") {
		t.Errorf("AuthURL = %s", u)
	}

	tok, err := c.CheckPin(ctx, pin.ID)
	if err != nil || tok.IsSet() {
		t.Fatalf("pending pin: tok set=%v err=%v", tok.IsSet(), err)
	}
	tv.ApproveLastPin("tok-alice")
	tok, err = c.CheckPin(ctx, pin.ID)
	if err != nil || tok.Reveal() != "tok-alice" {
		t.Fatalf("approved pin: err=%v", err)
	}

	u, err := c.User(ctx, tok)
	if err != nil || u.UUID != "alice" {
		t.Fatalf("User = %+v, %v", u, err)
	}
	if _, err := c.User(ctx, secret.String("wrong")); !errors.Is(err, plex.ErrUnauthorized) {
		t.Fatalf("bad token err = %v, want ErrUnauthorized", err)
	}
	for _, id := range tv.ClientIDs {
		if id != "client-1" {
			t.Fatalf("request sent client id %q", id)
		}
	}
}

func TestServersFiltersNonServers(t *testing.T) {
	tv := plextest.NewPlexTV(t)
	player := plex.Resource{Name: "TV", Provides: "client,player"}
	srv := plextest.ServerResource("Home", "m1", "stok", "http://x")
	tv.AddUser("tok", plex.User{UUID: "u"}, player, srv)

	got, err := tv.Client("c").Servers(context.Background(), "tok")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ClientIdentifier != "m1" {
		t.Fatalf("Servers = %+v", got)
	}
}

func TestBestConnection(t *testing.T) {
	ctx := context.Background()
	good := plextest.NewServer(t, "m1", "stok")
	other := plextest.NewServer(t, "someone-else", "stok")

	res := plextest.ServerResource("Home", "m1", "stok",
		"http://127.0.0.1:1", // unreachable
		other.URL,            // wrong machine id
		good.URL,             // good
	)
	// Make the unreachable one rank first (local https) to prove fallback.
	res.Connections[0].Protocol = "https"

	conn, ver, results, err := plex.BestConnection(ctx, http.DefaultClient, "c", res)
	if err != nil {
		t.Fatalf("BestConnection: %v (results %+v)", err, results)
	}
	if conn.URI != good.URL || ver != "1.41.0" {
		t.Fatalf("picked %s (version %s), want %s", conn.URI, ver, good.URL)
	}

	res.Connections = res.Connections[:2]
	if _, _, _, err := plex.BestConnection(ctx, http.DefaultClient, "c", res); err == nil {
		t.Fatal("expected an error when no connection matches")
	}
}

func TestConnectionRankPrefersLocalDirectHTTPS(t *testing.T) {
	ctx := context.Background()
	local := plextest.NewServer(t, "m1", "stok")
	remote := plextest.NewServer(t, "m1", "stok")
	res := plextest.ServerResource("Home", "m1", "stok", remote.URL, local.URL)
	res.Connections[0].Local = false // remote listed first
	conn, _, _, err := plex.BestConnection(ctx, http.DefaultClient, "c", res)
	if err != nil {
		t.Fatal(err)
	}
	if conn.URI != local.URL {
		t.Fatalf("picked %s, want local %s", conn.URI, local.URL)
	}
}
