package server

import (
	"net/http"
	"strings"
	"testing"
)

func TestOpenSubtitlesKeyTest(t *testing.T) {
	t.Parallel()
	e := configured(t)
	var res struct {
		OK       bool   `json:"ok"`
		Error    string `json:"error"`
		LoggedIn bool   `json:"logged_in"`
		Quota    *struct {
			Remaining int `json:"remaining"`
		} `json:"quota"`
	}
	tests := []struct {
		settings     string
		ok, loggedIn bool
	}{
		{"", false, false},
		{`{"opensubtitles_api_key":"nope"}`, false, false},
		{`{"opensubtitles_api_key":"os-key"}`, true, false},
		{`{"opensubtitles_username":"neo","opensubtitles_password":"wrong"}`, false, false},
		{`{"opensubtitles_password":"zion"}`, true, true},
	}
	for _, tt := range tests {
		if tt.settings != "" {
			e.do(http.MethodPut, "/api/settings", tt.settings)
		}
		res.Quota = nil
		r := e.do(http.MethodPost, "/api/opensubtitles/test", "")
		r.decode(t, &res)
		if r.Code != http.StatusOK || res.OK != tt.ok || res.LoggedIn != tt.loggedIn || (tt.loggedIn && res.Quota == nil) {
			t.Errorf("settings %s = %d %s", tt.settings, r.Code, r.Body)
		}
		if strings.Contains(r.Body, "os-key") || strings.Contains(r.Body, "zion") {
			t.Errorf("response leaks a secret: %s", r.Body)
		}
	}
	if r := newEnv(t).do(http.MethodPost, "/api/opensubtitles/test", ""); r.Code != http.StatusUnauthorized {
		t.Errorf("without a session = %d", r.Code)
	}
}
