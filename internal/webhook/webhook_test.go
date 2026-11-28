package webhook

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/store"
	"github.com/metadatarr/metadatarr/internal/webhook/webhooktest"
)

func request(t *testing.T, payload, thumb []byte) *http.Request {
	body, ct := webhooktest.Body(t, payload, thumb)
	r := httptest.NewRequest(http.MethodPost, "/api/webhooks/plex/x", body)
	r.Header.Set("Content-Type", ct)
	return r
}

func TestParseRecordedPayloads(t *testing.T) {
	tests := []struct {
		file             string
		event            string
		wantLib, wantKey string
		wantOK           bool
	}{
		{"library_new_movie", "library.new", "1", "104", true},            // librarySectionID as a number
		{"library_new_episode", "library.new", "2", "201", true},          // the episode's show; ID as a string
		{"library_new_season", "library.new", "2", "201", true},           // the season's show
		{"library_new_track", "library.new", "", "", false},               // music: not audited
		{"media_play_episode", "media.play", "", "", false},               // playback changes nothing
		{"admin_database_backup", "admin.database.backup", "", "", false}, // no Metadata
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			e, err := Parse(request(t, webhooktest.Payload(t, tt.file), []byte("\xff\xd8 jpeg")))
			if err != nil {
				t.Fatal(err)
			}
			if e.Event != tt.event || e.Server.UUID != "machine-1" {
				t.Errorf("event = %q from %q", e.Event, e.Server.UUID)
			}
			lib, key, ok := e.Target()
			if lib != tt.wantLib || key != tt.wantKey || ok != tt.wantOK {
				t.Errorf("Target() = %q, %q, %v; want %q, %q, %v", lib, key, ok, tt.wantLib, tt.wantKey, tt.wantOK)
			}
		})
	}
}

func TestParseRejects(t *testing.T) {
	tests := []struct {
		name string
		req  func(t *testing.T) *http.Request
	}{
		{"json body", func(t *testing.T) *http.Request {
			r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"event":"library.new"}`))
			r.Header.Set("Content-Type", "application/json")
			return r
		}},
		{"no payload field", func(t *testing.T) *http.Request {
			body, ct := webhooktest.Body(t, []byte("x"), nil)
			r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(strings.ReplaceAll(body.String(), `name="payload"`, `name="other"`)))
			r.Header.Set("Content-Type", ct)
			return r
		}},
		{"invalid JSON", func(t *testing.T) *http.Request { return request(t, []byte(`{nope`), nil) }},
		{"no event", func(t *testing.T) *http.Request { return request(t, []byte(`{"Metadata":{}}`), nil) }},
		{"payload too large", func(t *testing.T) *http.Request {
			return request(t, []byte(`{"event":"x","pad":"`+strings.Repeat("a", maxPayload)+`"}`), nil)
		}},
		{"truncated body", func(t *testing.T) *http.Request {
			body, ct := webhooktest.Body(t, webhooktest.Payload(t, "library_new_movie"), nil)
			r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body.String()[:body.Len()/2]))
			r.Header.Set("Content-Type", ct)
			return r
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Parse(tt.req(t)); !errors.Is(err, ErrBadPayload) {
				t.Fatalf("err = %v, want ErrBadPayload", err)
			}
		})
	}
}

func TestLimiter(t *testing.T) {
	clock := time.Unix(1_700_000_000, 0)
	l := NewLimiter(2, 3)
	l.now = func() time.Time { return clock }
	allowed := func(n int) (got int) {
		for range n {
			if l.Allow() {
				got++
			}
		}
		return got
	}
	if got := allowed(5); got != 3 {
		t.Fatalf("burst: %d allowed, want 3", got)
	}
	clock = clock.Add(time.Second) // 2 tokens back
	if got := allowed(5); got != 2 {
		t.Fatalf("after 1s: %d allowed, want 2", got)
	}
	clock = clock.Add(time.Hour) // never more than the burst
	if got := allowed(5); got != 3 {
		t.Fatalf("after 1h: %d allowed, want 3", got)
	}
}

func TestStore(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), store.FileName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s := NewStore(db)

	if st, err := s.Status(ctx); err != nil || st != (Status{}) {
		t.Fatalf("status before any secret = %+v, %v", st, err)
	}
	first, err := s.Secret(ctx)
	if err != nil || len(first.Reveal()) < 20 {
		t.Fatalf("secret = %d chars, %v", len(first.Reveal()), err)
	}
	if again, _ := s.Secret(ctx); again != first {
		t.Fatal("secret changed between reads")
	}
	for _, tt := range []struct {
		got  string
		want bool
	}{{first.Reveal(), true}, {"", false}, {"nope", false}, {first.Reveal() + "x", false}} {
		if ok, err := s.Valid(ctx, tt.got); err != nil || ok != tt.want {
			t.Errorf("Valid(%d chars) = %v, %v; want %v", len(tt.got), ok, err, tt.want)
		}
	}

	if err := s.Record(ctx, "library.new"); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.Status(ctx); st.LastEvent != "library.new" || st.LastEventAt == "" {
		t.Fatalf("status = %+v", st)
	}

	rotated, err := s.Rotate(ctx)
	if err != nil || rotated == first {
		t.Fatalf("rotate: %v (same secret: %v)", err, rotated == first)
	}
	if ok, _ := s.Valid(ctx, first.Reveal()); ok {
		t.Error("old secret still valid after rotation")
	}
	if st, _ := s.Status(ctx); st != (Status{}) {
		t.Errorf("status after rotation = %+v, want empty", st)
	}
}
