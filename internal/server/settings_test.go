package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func do(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rec
}

type settingsResponse struct {
	Settings []struct {
		Key    string  `json:"key"`
		Value  *string `json:"value"`
		IsSet  bool    `json:"is_set"`
		Source string  `json:"source"`
	} `json:"settings"`
}

func TestSettingsAPI(t *testing.T) {
	h := newTestHandler(t)
	const token = "tmdb-secret-123"

	rec := do(t, h, http.MethodPut, "/api/settings", `{"tmdb_token":"`+token+`","log_level":"debug"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, body %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), token) {
		t.Fatal("PUT response leaks the token")
	}

	rec = do(t, h, http.MethodGet, "/api/settings", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), token) {
		t.Fatal("GET response leaks the token")
	}
	var resp settingsResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, s := range resp.Settings {
		switch s.Key {
		case "tmdb_token":
			if s.Value != nil || !s.IsSet || s.Source != "db" {
				t.Errorf("tmdb_token = %+v", s)
			}
		case "log_level":
			if s.Value != nil {
				got["log_level"] = *s.Value
			}
		}
	}
	if got["log_level"] != "debug" {
		t.Errorf("log_level = %q, want debug", got["log_level"])
	}
}

func TestSettingsAPIErrors(t *testing.T) {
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
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(t, newTestHandler(t), http.MethodPut, "/api/settings", tt.body)
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d (body %s)", rec.Code, tt.want, rec.Body)
			}
		})
	}
}
