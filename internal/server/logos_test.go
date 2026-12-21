package server

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/tmdb"
	"github.com/metadatarr/metadatarr/internal/tmdb/tmdbtest"
)

func TestMissingLogosOverHTTP(t *testing.T) {
	t.Parallel()
	e := configured(t)
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1",
		plex.Metadata{RatingKey: "101", Type: "movie", Title: "With Logo", Guids: []plex.GUID{{ID: "tmdb://1"}},
			Image: []plex.Image{{Type: "clearLogo", URL: "/library/metadata/101/clearLogo/1"}}},
		plex.Metadata{RatingKey: "102", Type: "movie", Title: "Fixable", Guids: []plex.GUID{{ID: "tmdb://2"}},
			Thumb: "/library/metadata/102/thumb/1", Image: []plex.Image{{Type: "coverPoster"}}},
		plex.Metadata{RatingKey: "103", Type: "movie", Title: "Nothing", Guids: []plex.GUID{{ID: "tmdb://3"}}})
	e.tmdb.Add(tmdbtest.Entry{Kind: "movie", ID: 1, Title: "With Logo"})
	e.tmdb.Add(tmdbtest.Entry{Kind: "movie", ID: 2, Title: "Fixable", Images: []tmdb.Image{
		{Type: "logo", FilePath: "/en.png", Language: "en"}, {Type: "logo", FilePath: "/fr.png", Language: "fr"}}})
	e.tmdb.Add(tmdbtest.Entry{Kind: "movie", ID: 3, Title: "Nothing"})
	e.do(http.MethodPut, "/api/settings", `{"tmdb_token":"tmdb-token"}`)
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}

	if got := e.logos(); !reflect.DeepEqual(got, map[string]string{"102": "in_language", "103": "none_on_tmdb"}) {
		t.Errorf("logos = %v", got)
	}

	// Image proxy: fetched from Plex with the server token, never exposed.
	r := e.do(http.MethodGet, "/api/items/102/image/poster?w=100", "")
	if r.Code != http.StatusOK || r.Body != "fake-jpeg:/library/metadata/102/thumb/1:100" {
		t.Fatalf("poster = %d %q", r.Code, r.Body)
	}
	if strings.Contains(r.Body, "server-token") {
		t.Error("image leaks the token")
	}
	if r := e.do(http.MethodGet, "/api/items/102/image/poster?w=99999", ""); !strings.HasSuffix(r.Body, ":1280") {
		t.Errorf("width not clamped: %q", r.Body)
	}
	if r := e.do(http.MethodGet, "/api/items/101/image/logo?w=200", ""); r.Code != http.StatusOK ||
		r.Body != "fake-png:/library/metadata/101/clearLogo/1:200" {
		t.Errorf("logo = %d %q", r.Code, r.Body)
	}
	for path, want := range map[string]int{
		"/api/items/103/image/poster": http.StatusNotFound, // no poster
		"/api/items/999/image/poster": http.StatusNotFound, // unknown item
		"/api/items/102/image/banner": http.StatusBadRequest,
	} {
		if r := e.do(http.MethodGet, path, ""); r.Code != want {
			t.Errorf("%s = %d, want %d", path, r.Code, want)
		}
	}
}

func TestImageRouteRequiresSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if r := e.do(http.MethodGet, "/api/items/1/image/poster", ""); r.Code != http.StatusUnauthorized {
		t.Errorf("image without a session = %d, want 401", r.Code)
	}
}
