package plex_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/plex/plextest"
	"github.com/metadatarr/metadatarr/internal/secret"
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

func TestReadRange(t *testing.T) {
	pms := plextest.NewPMS(t, "m", "tok")
	pms.SetPartData(5, []byte("0123456789"))
	c := plex.NewPMS(pms.URL, secret.String("tok"), "c")
	ctx := context.Background()
	for _, tc := range []struct {
		key     string
		off, n  int64
		want    string
		wantErr bool
	}{
		{"/library/parts/5/1/f.mkv", 0, 4, "0123", false},
		{"/library/parts/5/1/f.mkv", 6, 4, "6789", false},
		{"/library/parts/6/1/f.mkv", 0, 4, "", true}, // 404
		{"/elsewhere", 0, 4, "", true},
	} {
		got, err := c.ReadRange(ctx, tc.key, tc.off, tc.n)
		if string(got) != tc.want || (err != nil) != tc.wantErr {
			t.Errorf("ReadRange(%s, %d, %d) = %q, %v", tc.key, tc.off, tc.n, got, err)
		}
	}
	// A server that ignores Range (200) is refused, not streamed.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("whole file")) }))
	defer srv.Close()
	if _, err := plex.NewPMS(srv.URL, "tok", "c").ReadRange(ctx, "/library/parts/1/1/f", 0, 4); err == nil {
		t.Error("200 answer accepted")
	}
}

// A busy Plex fails a ranged read now and then: the read is tried again, and a
// permanent refusal is not.
func TestReadRangeRetries(t *testing.T) {
	plex.RangeRetryWait = time.Millisecond
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) < 3 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte("abcd"))
	}))
	defer srv.Close()
	c := plex.NewPMS(srv.URL, "tok", "c")
	got, err := c.ReadRange(context.Background(), "/library/parts/1/1/f", 0, 4)
	if err != nil || string(got) != "abcd" || calls.Load() != 3 {
		t.Fatalf("ReadRange = %q, %v after %d calls", got, err, calls.Load())
	}

	calls.Store(0)
	gone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer gone.Close()
	if _, err := plex.NewPMS(gone.URL, "tok", "c").ReadRange(context.Background(), "/library/parts/1/1/f", 0, 4); err == nil || calls.Load() != 1 {
		t.Errorf("404: err %v after %d calls, want an error after 1", err, calls.Load())
	}
}
