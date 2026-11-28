package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/metadatarr/metadatarr/internal/store"
)

func newService(t *testing.T, env map[string]string) *Service {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), store.FileName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return NewWithEnv(db, func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	})
}

func ptr(s string) *string { return &s }

func find(t *testing.T, views []View, key string) View {
	t.Helper()
	for _, v := range views {
		if v.Key == key {
			return v
		}
	}
	t.Fatalf("setting %q not listed", key)
	return View{}
}

func TestPrecedence(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name       string
		env        map[string]string
		stored     *string
		want       string
		wantSource Source
	}{
		{"default", nil, nil, "info", SourceDefault},
		{"stored overrides default", nil, ptr("debug"), "debug", SourceDB},
		{"env overrides stored", map[string]string{"METADATARR_LOG_LEVEL": "error"}, ptr("debug"), "error", SourceEnv},
		{"empty env is ignored", map[string]string{"METADATARR_LOG_LEVEL": ""}, ptr("warn"), "warn", SourceDB},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Store with a clean env first, so the env override doesn't block the write.
			s := newService(t, nil)
			if tt.stored != nil {
				if err := s.Update(ctx, map[string]*string{KeyLogLevel: tt.stored}); err != nil {
					t.Fatal(err)
				}
			}
			s.lookupEnv = func(k string) (string, bool) { v, ok := tt.env[k]; return v, ok }

			got, err := s.Get(ctx, KeyLogLevel)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("Get = %q, want %q", got, tt.want)
			}
			views, err := s.List(ctx)
			if err != nil {
				t.Fatal(err)
			}
			v := find(t, views, KeyLogLevel)
			if v.Source != tt.wantSource {
				t.Errorf("source = %q, want %q", v.Source, tt.wantSource)
			}
			if v.ReadOnly != (tt.wantSource == SourceEnv) {
				t.Errorf("read_only = %v for source %q", v.ReadOnly, v.Source)
			}
		})
	}
}

func TestUpdateErrors(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name    string
		env     map[string]string
		changes map[string]*string
		wantErr error
	}{
		{"unknown key", nil, map[string]*string{"nope": ptr("x")}, ErrUnknownKey},
		{"env locked", map[string]string{"TMDB_TOKEN": "from-env"}, map[string]*string{KeyTMDBToken: ptr("x")}, ErrReadOnly},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := newService(t, tt.env).Update(ctx, tt.changes)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
		})
	}

	t.Run("invalid value", func(t *testing.T) {
		var fe *FieldError
		err := newService(t, nil).Update(ctx, map[string]*string{KeyLogLevel: ptr("loud")})
		if !errors.As(err, &fe) || fe.Key != KeyLogLevel {
			t.Fatalf("err = %v, want FieldError for %s", err, KeyLogLevel)
		}
		if strings.Contains(err.Error(), "loud") {
			t.Errorf("error leaks the submitted value: %v", err)
		}
	})
}

func TestUpdateIsAtomic(t *testing.T) {
	ctx := context.Background()
	s := newService(t, nil)
	err := s.Update(ctx, map[string]*string{
		KeyTMDBToken: ptr("good-token"),
		KeyLogLevel:  ptr("invalid"),
	})
	if err == nil {
		t.Fatal("expected validation error")
	}
	tok, err := s.GetSecret(ctx, KeyTMDBToken)
	if err != nil {
		t.Fatal(err)
	}
	if tok.IsSet() {
		t.Error("token was saved even though another change was invalid")
	}
}

func TestClearFallsBackToDefault(t *testing.T) {
	ctx := context.Background()
	s := newService(t, nil)
	for _, v := range []*string{ptr("debug"), ptr("")} {
		if err := s.Update(ctx, map[string]*string{KeyLogLevel: v}); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := s.Get(ctx, KeyLogLevel)
	if got != "info" {
		t.Fatalf("after clear Get = %q, want default %q", got, "info")
	}
}

func TestSecretsAreNeverExposed(t *testing.T) {
	ctx := context.Background()
	const token = "super-secret-token-value"
	s := newService(t, nil)
	if err := s.Update(ctx, map[string]*string{KeyTMDBToken: ptr(token)}); err != nil {
		t.Fatal(err)
	}

	views, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	v := find(t, views, KeyTMDBToken)
	if v.Value != nil || !v.IsSet || v.Source != SourceDB {
		t.Errorf("secret view = %+v, want nil value, is_set, source db", v)
	}
	b, _ := json.Marshal(views)
	if strings.Contains(string(b), token) {
		t.Error("List JSON leaks the secret")
	}

	sec, err := s.GetSecret(ctx, KeyTMDBToken)
	if err != nil {
		t.Fatal(err)
	}
	if sec.Reveal() != token {
		t.Fatalf("Reveal = %q", sec.Reveal())
	}

	var logs bytes.Buffer
	slog.New(slog.NewTextHandler(&logs, nil)).Info("calling tmdb", "token", sec)
	jsonOut, _ := json.Marshal(map[string]any{"token": sec})
	for name, out := range map[string]string{
		"fmt %v":  fmt.Sprintf("%v", sec),
		"fmt %s":  fmt.Sprintf("token=%s", sec),
		"fmt %#v": fmt.Sprintf("%#v", sec),
		"slog":    logs.String(),
		"json":    string(jsonOut),
	} {
		if strings.Contains(out, token) {
			t.Errorf("%s leaks the secret: %s", name, out)
		}
	}

	if _, err := s.Get(ctx, KeyTMDBToken); err == nil {
		t.Error("Get on a secret setting should fail")
	}
}

func TestLangList(t *testing.T) {
	tests := []struct {
		v  string
		ok bool
	}{
		{"fr", true},
		{"fr,en,none", true},
		{"none", true},
		{"fr, en", false},
		{"FR", false},
		{"fr,", false},
		{"french", false},
	}
	for _, tt := range tests {
		if err := langList(tt.v); (err == nil) != tt.ok {
			t.Errorf("langList(%q) = %v, want ok=%v", tt.v, err, tt.ok)
		}
	}
}
