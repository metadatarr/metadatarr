// Package webhook receives Plex webhooks (#9): it keeps the secret of the
// webhook URL, parses Plex's multipart payloads, tells which item an event
// asks to rescan and rate-limits the endpoint.
package webhook

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"sync"
	"time"

	"github.com/metadatarr/metadatarr/internal/secret"
)

// Store keeps the webhook secret and the last event received.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// NewStore returns a Store backed by db.
func NewStore(db *sql.DB) *Store { return &Store{db: db, now: time.Now} }

func (s *Store) stamp() string { return s.now().UTC().Format(time.RFC3339) }

// Secret returns the webhook secret, creating it on first use.
func (s *Store) Secret(ctx context.Context) (secret.String, error) {
	if _, err := s.db.ExecContext(ctx, `INSERT INTO webhook_config (id, secret, created_at) VALUES (1, ?, ?)
		ON CONFLICT(id) DO NOTHING`, rand.Text(), s.stamp()); err != nil {
		return "", fmt.Errorf("create webhook secret: %w", err)
	}
	var v string
	if err := s.db.QueryRowContext(ctx, `SELECT secret FROM webhook_config WHERE id = 1`).Scan(&v); err != nil {
		return "", fmt.Errorf("read webhook secret: %w", err)
	}
	return secret.String(v), nil
}

// Rotate replaces the secret: the old webhook URL stops working.
func (s *Store) Rotate(ctx context.Context) (secret.String, error) {
	v := rand.Text()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO webhook_config (id, secret, created_at) VALUES (1, ?, ?)
		ON CONFLICT(id) DO UPDATE SET secret = excluded.secret, last_event = '', last_event_at = ''`,
		v, s.stamp()); err != nil {
		return "", fmt.Errorf("rotate webhook secret: %w", err)
	}
	return secret.String(v), nil
}

// Valid reports whether got is the webhook secret (in constant time).
func (s *Store) Valid(ctx context.Context, got string) (bool, error) {
	want, err := s.Secret(ctx)
	if err != nil {
		return false, err
	}
	return got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(want.Reveal())) == 1, nil
}

// Status is the last event received.
type Status struct {
	LastEvent   string `json:"last_event,omitempty"`
	LastEventAt string `json:"last_event_at,omitempty"`
}

// Record saves the name of an event received with the right secret.
func (s *Store) Record(ctx context.Context, event string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE webhook_config SET last_event = ?, last_event_at = ? WHERE id = 1`,
		event, s.stamp())
	return err
}

// Status returns the last event received.
func (s *Store) Status(ctx context.Context) (Status, error) {
	var st Status
	err := s.db.QueryRowContext(ctx, `SELECT last_event, last_event_at FROM webhook_config WHERE id = 1`).
		Scan(&st.LastEvent, &st.LastEventAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Status{}, nil
	}
	return st, err
}

// flexString decodes a JSON string or number (Plex sends some IDs as numbers).
type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	if bytes.Equal(b, []byte("null")) {
		*f = ""
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*f = flexString(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*f = flexString(n.String())
	return nil
}

// Event is the part of a Plex webhook payload Metadatarr uses.
type Event struct {
	Event  string `json:"event"`
	Server struct {
		Title string `json:"title"`
		UUID  string `json:"uuid"`
	} `json:"Server"`
	Metadata *struct {
		LibrarySectionType   string     `json:"librarySectionType"`
		LibrarySectionID     flexString `json:"librarySectionID"`
		RatingKey            flexString `json:"ratingKey"`
		ParentRatingKey      flexString `json:"parentRatingKey"`
		GrandparentRatingKey flexString `json:"grandparentRatingKey"`
		Type                 string     `json:"type"`
		Title                string     `json:"title"`
	} `json:"Metadata"`
}

// Rescan events: Plex sends library.new when an item is added (one per episode).
// Plex has no event for edited metadata, and play events change nothing Metadatarr audits.
var rescanEvents = map[string]bool{"library.new": true}

// Target returns the library and the top-level item (movie or show) an event
// asks to rescan. ok is false when the event changes nothing Metadatarr audits.
func (e Event) Target() (libraryKey, ratingKey string, ok bool) {
	md := e.Metadata
	if !rescanEvents[e.Event] || md == nil || md.LibrarySectionID == "" {
		return "", "", false
	}
	var key flexString
	switch md.Type {
	case "movie", "show":
		key = md.RatingKey
	case "season":
		key = md.ParentRatingKey
	case "episode":
		key = md.GrandparentRatingKey
	}
	if key == "" {
		return "", "", false
	}
	return string(md.LibrarySectionID), string(key), true
}

// Limits on the request body.
const (
	MaxBody    = 16 << 20 // Plex attaches a thumbnail to some events
	maxPayload = 1 << 20
)

// ErrBadPayload is returned by Parse for a request that is not a Plex webhook.
var ErrBadPayload = errors.New("not a Plex webhook: expected multipart/form-data with a payload field")

// Parse reads the JSON "payload" field of a Plex webhook. The body is read
// as a stream (thumbnails are discarded, never written to disk).
func Parse(r *http.Request) (Event, error) {
	mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" || params["boundary"] == "" {
		return Event{}, ErrBadPayload
	}
	mr := multipart.NewReader(r.Body, params["boundary"])
	var raw []byte
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Event{}, fmt.Errorf("%w: %v", ErrBadPayload, err)
		}
		if part.FormName() == "payload" && raw == nil {
			raw, err = io.ReadAll(io.LimitReader(part, maxPayload+1))
			if err != nil {
				return Event{}, fmt.Errorf("%w: %v", ErrBadPayload, err)
			}
			if len(raw) > maxPayload {
				return Event{}, fmt.Errorf("%w: payload too large", ErrBadPayload)
			}
		} else if _, err := io.Copy(io.Discard, part); err != nil {
			return Event{}, fmt.Errorf("%w: %v", ErrBadPayload, err)
		}
	}
	if raw == nil {
		return Event{}, ErrBadPayload
	}
	var e Event
	if err := json.Unmarshal(raw, &e); err != nil || e.Event == "" {
		return Event{}, fmt.Errorf("%w: invalid payload JSON", ErrBadPayload)
	}
	return e, nil
}

// Limiter is a token bucket: Burst requests at once, then Rate per second.
type Limiter struct {
	mu     sync.Mutex
	rate   float64
	burst  float64
	tokens float64
	last   time.Time
	now    func() time.Time
}

// NewLimiter returns a full bucket.
func NewLimiter(rate float64, burst int) *Limiter {
	return &Limiter{rate: rate, burst: float64(burst), tokens: float64(burst), now: time.Now}
}

// NewLimiterWithClock is NewLimiter reading time from now, so tests can freeze it.
func NewLimiterWithClock(rate float64, burst int, now func() time.Time) *Limiter {
	l := NewLimiter(rate, burst)
	l.now = now
	return l
}

// Allow takes one token, if there is one.
func (l *Limiter) Allow() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	t := l.now()
	if !l.last.IsZero() {
		l.tokens = min(l.burst, l.tokens+t.Sub(l.last).Seconds()*l.rate)
	}
	l.last = t
	if l.tokens < 1 {
		return false
	}
	l.tokens--
	return true
}
