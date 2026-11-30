package opensubtitles

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/metadatarr/metadatarr/internal/settings"
)

// ConfigFunc returns the configured key and login.
type ConfigFunc func(ctx context.Context) (Config, error)

// Service keeps one client per configuration (so the throttle and the login
// token outlive a request) and caches searches in SQLite.
type Service struct {
	db        *sql.DB
	config    ConfigFunc
	NewClient func(Config) *Client
	// MaxAge is how long a cached search stays fresh.
	MaxAge time.Duration
	now    func() time.Time

	mu     sync.Mutex
	client *Client
}

// NewService returns a service using the real API with userAgent.
func NewService(db *sql.DB, config ConfigFunc, userAgent string) *Service {
	return &Service{db: db, config: config, MaxAge: 24 * time.Hour, now: time.Now,
		NewClient: func(c Config) *Client { return NewClient(c, userAgent) }}
}

// Client returns the client for the current settings, or ErrNoKey.
func (s *Service) Client(ctx context.Context) (*Client, error) {
	cfg, err := s.config(ctx)
	if err != nil {
		return nil, err
	}
	if !cfg.APIKey.IsSet() {
		return nil, ErrNoKey
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client == nil || s.client.Config != cfg {
		s.client = s.NewClient(cfg)
	}
	return s.client, nil
}

// Search is Client.Search through the cache (keyed by the encoded query).
func (s *Service) Search(ctx context.Context, c *Client, q Query) ([]Subtitle, error) {
	key := q.Values().Encode()
	var raw, at string
	err := s.db.QueryRowContext(ctx, `SELECT results, fetched_at FROM opensubtitles_searches WHERE query = ?`, key).Scan(&raw, &at)
	if err == nil {
		if t, perr := time.Parse(time.RFC3339, at); perr == nil && s.now().Sub(t) < s.MaxAge {
			// An empty answer is asked again: subtitles get added, and a retry must not read "none" back.
			var out []Subtitle
			if json.Unmarshal([]byte(raw), &out) == nil && len(out) > 0 {
				return out, nil
			}
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	out, err := c.Search(ctx, q)
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(out)
	_, err = s.db.ExecContext(ctx, `INSERT INTO opensubtitles_searches (query, results, fetched_at) VALUES (?, ?, ?)
		ON CONFLICT (query) DO UPDATE SET results = excluded.results, fetched_at = excluded.fetched_at`,
		key, string(b), s.now().UTC().Format(time.RFC3339))
	return out, err
}

// SettingsConfig reads the key and login from the settings.
func SettingsConfig(st *settings.Service) ConfigFunc {
	return func(ctx context.Context) (Config, error) {
		var cfg Config
		var err1, err2, err3 error
		cfg.APIKey, err1 = st.GetSecret(ctx, settings.KeyOpenSubtitlesAPIKey)
		cfg.Username, err2 = st.GetSecret(ctx, settings.KeyOpenSubtitlesUsername)
		cfg.Password, err3 = st.GetSecret(ctx, settings.KeyOpenSubtitlesPassword)
		return cfg, errors.Join(err1, err2, err3)
	}
}
