package server

import (
	"net/http"
	"strings"
	"testing"
)

type settingsResponse struct {
	Settings []struct {
		Key    string  `json:"key"`
		Value  *string `json:"value"`
		IsSet  bool    `json:"is_set"`
		Source string  `json:"source"`
	} `json:"settings"`
}

func TestSettingsRequireSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, m := range []string{http.MethodGet, http.MethodPut} {
		if r := e.do(m, "/api/settings", `{"log_level":"debug"}`); r.Code != http.StatusUnauthorized {
			t.Errorf("%s without session: status = %d, want 401", m, r.Code)
		}
	}
}

func TestSettingsAPI(t *testing.T) {
	t.Parallel()
	e := signedIn(t)
	const token = "tmdb-secret-123"

	r := e.do(http.MethodPut, "/api/settings", `{"tmdb_token":"`+token+`","log_level":"debug"}`)
	if r.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, body %s", r.Code, r.Body)
	}
	if strings.Contains(r.Body, token) {
		t.Fatal("PUT response leaks the token")
	}

	r = e.do(http.MethodGet, "/api/settings", "")
	if r.Code != http.StatusOK {
		t.Fatalf("GET status = %d", r.Code)
	}
	if strings.Contains(r.Body, token) {
		t.Fatal("GET response leaks the token")
	}
	var resp settingsResponse
	r.decode(t, &resp)
	for _, s := range resp.Settings {
		switch s.Key {
		case "tmdb_token":
			if s.Value != nil || !s.IsSet || s.Source != "db" {
				t.Errorf("tmdb_token = %+v", s)
			}
		case "log_level":
			if s.Value == nil || *s.Value != "debug" {
				t.Errorf("log_level = %v, want debug", s.Value)
			}
		}
	}
}

func TestSettingsAPIErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		body string
		want int
	}{
		{"not json", `nope`, http.StatusBadRequest},
		{"empty object", `{}`, http.StatusBadRequest},
		{"unknown key", `{"nope":"x"}`, http.StatusBadRequest},
		{"invalid value", `{"log_level":"loud"}`, http.StatusBadRequest},
		{"non-string value", `{"log_level":3}`, http.StatusBadRequest},
	}
	e := signedIn(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if r := e.do(http.MethodPut, "/api/settings", tt.body); r.Code != tt.want {
				t.Fatalf("status = %d, want %d (body %s)", r.Code, tt.want, r.Body)
			}
		})
	}
}
