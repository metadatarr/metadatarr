// Package settings provides typed, validated application settings.
//
// A setting's effective value comes from, in order of precedence:
//  1. its environment variable (if defined and set) — read-only in the UI,
//  2. the value saved in SQLite from the UI,
//  3. its default.
//
// Secret settings are write-only through the API: their value is never
// returned, logged or included in errors.
package settings

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/vince5678/metadatarr/internal/secret"
)

// Source tells where a setting's effective value comes from.
type Source string

// Possible setting sources.
const (
	SourceDefault Source = "default"
	SourceDB      Source = "db"
	SourceEnv     Source = "env"
)

// Definition describes one known setting.
type Definition struct {
	Key         string
	Env         string // environment variable that overrides the stored value ("" for none)
	Secret      bool
	Default     string
	Description string
	Validate    func(string) error // optional; called on non-empty values
}

// Key names, for use by other packages.
const (
	KeyTMDBToken       = "tmdb_token"
	KeyFanartAPIKey    = "fanart_api_key"
	KeyFanartClientKey = "fanart_client_key"
	KeyLogLevel        = "log_level"
)

// Definitions is the registry of every setting the application knows about.
var Definitions = []Definition{
	{
		Key:         KeyTMDBToken,
		Env:         "TMDB_TOKEN",
		Secret:      true,
		Description: "TMDB API Read Access Token (v4 bearer token).",
	},
	{
		Key:         KeyFanartAPIKey,
		Env:         "METADATARR_FANART_API_KEY",
		Secret:      true,
		Description: "fanart.tv project API key. Leave empty to use TMDB only.",
	},
	{
		Key:         KeyFanartClientKey,
		Env:         "METADATARR_FANART_CLIENT_KEY",
		Secret:      true,
		Description: "Optional fanart.tv personal API key: new artwork reaches you sooner.",
	},
	{
		Key:         KeyLogLevel,
		Env:         "METADATARR_LOG_LEVEL",
		Default:     "info",
		Description: "Log verbosity: debug, info, warn or error.",
		Validate:    oneOf("debug", "info", "warn", "error"),
	},
}

func oneOf(allowed ...string) func(string) error {
	return func(v string) error {
		if !slices.Contains(allowed, v) {
			return fmt.Errorf("must be one of %v", allowed)
		}
		return nil
	}
}

// Errors returned by Update.
var (
	ErrUnknownKey = errors.New("unknown setting")
	ErrReadOnly   = errors.New("setting is set by an environment variable and cannot be changed")
)

// FieldError wraps a validation failure for one key. Its message never
// contains the submitted value.
type FieldError struct {
	Key string
	Err error
}

func (e *FieldError) Error() string { return fmt.Sprintf("setting %q: %v", e.Key, e.Err) }
func (e *FieldError) Unwrap() error { return e.Err }

// View is the API representation of a setting. Value is nil for secrets.
type View struct {
	Key         string  `json:"key"`
	Description string  `json:"description"`
	Secret      bool    `json:"secret"`
	Value       *string `json:"value"`
	IsSet       bool    `json:"is_set"`
	Source      Source  `json:"source"`
	ReadOnly    bool    `json:"read_only"`
	Env         string  `json:"env,omitempty"`
}

// Service reads and writes settings.
type Service struct {
	db        *sql.DB
	lookupEnv func(string) (string, bool)
}

// New returns a Service backed by db that reads overrides from the process
// environment.
func New(db *sql.DB) *Service {
	return &Service{db: db, lookupEnv: os.LookupEnv}
}

// NewWithEnv is like New but with an injectable environment, for tests.
func NewWithEnv(db *sql.DB, lookupEnv func(string) (string, bool)) *Service {
	return &Service{db: db, lookupEnv: lookupEnv}
}

func lookup(key string) (Definition, bool) {
	for _, d := range Definitions {
		if d.Key == key {
			return d, true
		}
	}
	return Definition{}, false
}

func (s *Service) envValue(d Definition) (string, bool) {
	if d.Env == "" {
		return "", false
	}
	v, ok := s.lookupEnv(d.Env)
	if !ok || v == "" {
		return "", false
	}
	return v, true
}

func (s *Service) stored(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, value FROM settings`)
	if err != nil {
		return nil, fmt.Errorf("read settings: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

func (s *Service) resolve(d Definition, stored map[string]string) (string, Source) {
	if v, ok := s.envValue(d); ok {
		return v, SourceEnv
	}
	if v, ok := stored[d.Key]; ok {
		return v, SourceDB
	}
	return d.Default, SourceDefault
}

// Get returns the effective value of a non-secret setting.
func (s *Service) Get(ctx context.Context, key string) (string, error) {
	d, ok := lookup(key)
	if !ok {
		return "", fmt.Errorf("%w: %q", ErrUnknownKey, key)
	}
	if d.Secret {
		return "", fmt.Errorf("setting %q is secret: use GetSecret", key)
	}
	stored, err := s.stored(ctx)
	if err != nil {
		return "", err
	}
	v, _ := s.resolve(d, stored)
	return v, nil
}

// GetSecret returns the effective value of a secret setting, wrapped so that
// it cannot be logged or serialised by accident.
func (s *Service) GetSecret(ctx context.Context, key string) (secret.String, error) {
	d, ok := lookup(key)
	if !ok {
		return "", fmt.Errorf("%w: %q", ErrUnknownKey, key)
	}
	if !d.Secret {
		return "", fmt.Errorf("setting %q is not secret: use Get", key)
	}
	stored, err := s.stored(ctx)
	if err != nil {
		return "", err
	}
	v, _ := s.resolve(d, stored)
	return secret.String(v), nil
}

// List returns every known setting, with secret values redacted.
func (s *Service) List(ctx context.Context) ([]View, error) {
	stored, err := s.stored(ctx)
	if err != nil {
		return nil, err
	}
	views := make([]View, 0, len(Definitions))
	for _, d := range Definitions {
		v, src := s.resolve(d, stored)
		view := View{
			Key:         d.Key,
			Description: d.Description,
			Secret:      d.Secret,
			IsSet:       v != "",
			Source:      src,
			ReadOnly:    src == SourceEnv,
			Env:         d.Env,
		}
		if !d.Secret {
			val := v
			view.Value = &val
		}
		views = append(views, view)
	}
	return views, nil
}

// Update saves the given settings atomically. A nil or empty value removes the
// stored value so the setting falls back to its default. Either every change
// is applied or none is.
func (s *Service) Update(ctx context.Context, changes map[string]*string) error {
	// Validate everything first.
	for key, val := range changes {
		d, ok := lookup(key)
		if !ok {
			return &FieldError{Key: key, Err: ErrUnknownKey}
		}
		if _, env := s.envValue(d); env {
			return &FieldError{Key: key, Err: ErrReadOnly}
		}
		if val != nil && *val != "" && d.Validate != nil {
			if err := d.Validate(*val); err != nil {
				return &FieldError{Key: key, Err: err}
			}
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	for key, val := range changes {
		if val == nil || *val == "" {
			if _, err := tx.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, key); err != nil {
				return fmt.Errorf("clear setting %q: %w", key, err)
			}
			continue
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO settings (key, value) VALUES (?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value,
				updated_at = strftime('%Y-%m-%dT%H:%M:%SZ','now')`, key, *val); err != nil {
			return fmt.Errorf("save setting %q: %w", key, err)
		}
	}
	return tx.Commit()
}
