package server

import (
	"net/http"
	"strings"
	"testing"
)

func TestWriteBackToPlex(t *testing.T) {
	t.Parallel()
	e := configured(t)
	seedLibrary(e)
	e.do(http.MethodPut, "/api/settings", `{"tmdb_token":"tmdb-token"}`)
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}
	type detail struct {
		Item struct {
			Title   string `json:"title"`
			Year    int    `json:"year"`
			HasLogo bool   `json:"has_logo"`
		} `json:"item"`
	}

	r := e.do(http.MethodPut, "/api/items/101/artwork", `{"kind":"logo","file_path":"/l.png"}`)
	if r.Code != http.StatusOK {
		t.Fatalf("set logo = %d %s", r.Code, r.Body)
	}
	var d detail
	r.decode(t, &d)
	if !d.Item.HasLogo {
		t.Errorf("logo not refreshed: %+v", d.Item)
	}
	r = e.do(http.MethodPatch, "/api/items/101", `{"fields":{"title":"Matrix","year":"2000"}}`)
	if r.Code != http.StatusOK {
		t.Fatalf("edit = %d %s", r.Code, r.Body)
	}
	r.decode(t, &d)
	if d.Item.Title != "Matrix" || d.Item.Year != 2000 {
		t.Errorf("fields not refreshed: %+v", d.Item)
	}
	writes := strings.Join(e.pms.Writes(), "\n")
	for _, want := range []string{
		"POST /library/metadata/101/clearLogos?url=https%3A%2F%2Fimage.tmdb.org%2Ft%2Fp%2Foriginal%2Fl.png",
		"PUT /library/metadata/101?clearLogo.locked=1",
		"title.locked=1", "title.value=Matrix", "year.value=2000",
	} {
		if !strings.Contains(writes, want) {
			t.Errorf("writes lack %q:\n%s", want, writes)
		}
	}

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPut, "/api/items/101/artwork", `{"kind":"logo","file_path":"/not-on-tmdb.png"}`},
		{http.MethodPut, "/api/items/101/artwork", `{"kind":"poster","file_path":"/l.png"}`}, // a logo, not a poster
		{http.MethodPut, "/api/items/101/artwork", `{"kind":"theme","file_path":"/l.png"}`},
		{http.MethodPatch, "/api/items/101", `{"fields":{"guid":"x"}}`},
		{http.MethodPatch, "/api/items/101", `{"fields":{"year":"soon"}}`},
		{http.MethodPatch, "/api/items/101", `{}`},
	} {
		if r := e.do(tc.method, tc.path, tc.body); r.Code != http.StatusBadRequest {
			t.Errorf("%s %s %s = %d, want 400", tc.method, tc.path, tc.body, r.Code)
		}
	}
	if r := e.do(http.MethodPatch, "/api/items/999", `{"fields":{"title":"x"}}`); r.Code != http.StatusNotFound {
		t.Errorf("unknown item = %d, want 404", r.Code)
	}
	if n := len(e.pms.Writes()); n != 3 { // logo upload, logo lock, field edit
		t.Errorf("rejected requests reached Plex: %d writes", n)
	}
}

func TestWriteBackRequiresSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if r := e.do(http.MethodPatch, "/api/items/1", `{"fields":{"title":"x"}}`); r.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", r.Code)
	}
	if r := e.do(http.MethodPut, "/api/items/1/artwork", `{}`); r.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", r.Code)
	}
}
