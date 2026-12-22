package server

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/hardlink"
	"github.com/metadatarr/metadatarr/internal/plex"
)

// Files without a hard link (#287): two library folders in a temporary
// directory, one linked film, one copied, one with two files, one missing, and
// a library whose folder is not there.
func TestHardlinks(t *testing.T) {
	t.Parallel()
	e := configured(t)
	root := t.TempDir()
	films, series, gone := filepath.Join(root, "films"), filepath.Join(root, "series"), filepath.Join(root, "gone")
	torrents := filepath.Join(root, "torrents")
	for _, d := range []string{films, series, torrents} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path string, n int) {
		if err := os.WriteFile(path, make([]byte, n), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := func(path, name string) {
		if err := os.Link(path, filepath.Join(torrents, name)); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(films, "linked.mkv"), 10)
	link(filepath.Join(films, "linked.mkv"), "a")
	write(filepath.Join(films, "copied.mkv"), 30)
	write(filepath.Join(films, "two-2160p.mkv"), 50)
	write(filepath.Join(films, "two-1080p.mkv"), 20)
	link(filepath.Join(films, "two-1080p.mkv"), "b")
	write(filepath.Join(series, "e1.mkv"), 7)

	part := func(paths ...string) []plex.Media {
		var out []plex.Media
		for i, p := range paths {
			out = append(out, plex.Media{Part: []plex.Part{{ID: i + 1, File: p, Size: 1}}})
		}
		return out
	}
	movie := func(key, title string, paths ...string) plex.Metadata {
		return plex.Metadata{RatingKey: key, Type: "movie", Title: title, Media: part(paths...)}
	}
	section := func(key, typ, title, path string) plex.Section {
		return plex.Section{Key: key, Type: typ, Title: title, Location: []plex.Location{{Path: path}}}
	}
	e.pms.AddSection(section("1", "movie", "Films", films))
	e.pms.AddSection(section("2", "show", "Series", series))
	e.pms.AddSection(section("3", "movie", "Animation", gone))
	e.pms.SetItems("1",
		movie("101", "Linked", filepath.Join(films, "linked.mkv")),
		movie("102", "Copied", filepath.Join(films, "copied.mkv")),
		movie("103", "Two", filepath.Join(films, "two-2160p.mkv"), filepath.Join(films, "two-1080p.mkv")),
		movie("104", "Missing", filepath.Join(films, "moved.mkv")),
	)
	e.pms.SetItems("2", plex.Metadata{RatingKey: "201", Type: "show", Title: "Show"})
	e.pms.SetChildren("201", plex.Metadata{RatingKey: "202", Type: "season", Index: 1})
	e.pms.SetChildren("202", plex.Metadata{RatingKey: "203", Type: "episode", Index: 1, ParentIndex: 1, Media: part(filepath.Join(series, "e1.mkv"))})
	e.pms.SetItems("3", movie("301", "Elsewhere", filepath.Join(gone, "x.mkv")))
	e.scanAll()

	type list struct {
		Hardlinks map[string]hardlink.Summary `json:"hardlinks"`
	}
	items := func() map[string]hardlink.Summary {
		var l list
		e.do(http.MethodGet, "/api/items", "").decode(t, &l)
		return l.Hardlinks
	}
	state := func(want map[string]string) {
		t.Helper()
		got := items()
		for k, w := range want {
			if got[k].State != w {
				t.Errorf("item %s = %q, want %q (%+v)", k, got[k].State, w, got[k])
			}
		}
	}
	state(map[string]string{"101": "linked", "102": "unlinked", "103": "unlinked", "104": "missing", "203": "unlinked", "301": "unchecked"})
	if two := items()["103"]; two.Files != 2 || two.UnlinkedFiles != 1 || two.Size != 70 || two.UnlinkedSize != 50 {
		t.Errorf("two files = %+v", two)
	}

	var st hardlink.Status
	e.do(http.MethodGet, "/api/hardlinks", "").decode(t, &st)
	if !st.Active || st.Unlinked != 3 || st.CheckedAt == "" || len(st.Folders) != 3 {
		t.Fatalf("status = %+v", st)
	}
	for _, f := range st.Folders {
		if want := f.Path != gone; f.Found != want {
			t.Errorf("%s found = %v", f.Path, f.Found)
		}
		if f.Path == films && (f.Files != 5 || f.Unlinked != 2) {
			t.Errorf("films = %+v", f)
		}
	}

	// Linking a copied file, then "Check again".
	link(filepath.Join(films, "copied.mkv"), "c")
	if r := e.do(http.MethodPost, "/api/items/102/hardlinks/check", ""); r.Code != http.StatusOK {
		t.Fatalf("check again = %d %s", r.Code, r.Body)
	}
	state(map[string]string{"102": "linked"})

	// "No link needed" survives a check and ends when the file is replaced.
	var done struct {
		Rows []hardlink.Row `json:"rows"`
	}
	r := e.do(http.MethodPost, "/api/hardlinks/ignore", `{"keys":["103","201"],"ignore":true}`)
	r.decode(t, &done)
	if r.Code != http.StatusOK || len(done.Rows) != 2 {
		t.Fatalf("ignore = %d %s", r.Code, r.Body)
	}
	state(map[string]string{"103": "ignored", "203": "ignored"})
	check := func() {
		t.Helper()
		if r := e.do(http.MethodPost, "/api/hardlinks/check", ""); r.Code != http.StatusOK {
			t.Fatalf("check all = %d %s", r.Code, r.Body)
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			var st hardlink.Status
			e.do(http.MethodGet, "/api/hardlinks", "").decode(t, &st)
			if !st.Checking {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("the check did not end")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	check()
	state(map[string]string{"103": "ignored", "203": "ignored"})
	write(filepath.Join(series, "e1.mkv"), 9)
	check()
	state(map[string]string{"203": "unlinked"})
	if r := e.do(http.MethodPost, "/api/hardlinks/ignore", `{"rows":[{"rating_key":"103","path":"`+filepath.Join(films, "two-2160p.mkv")+`"}],"ignore":false}`); r.Code != http.StatusOK {
		t.Fatalf("flag again = %d %s", r.Code, r.Body)
	}
	state(map[string]string{"103": "unlinked"})
	if r := e.do(http.MethodPost, "/api/hardlinks/ignore", `{"keys":["103"],"ignore":false}`); r.Code != http.StatusBadRequest {
		t.Errorf("unignore by keys = %d, want 400", r.Code)
	}

	// Without the folders, nothing but the settings mentions it.
	for _, d := range []string{films, series} {
		if err := os.RemoveAll(d); err != nil {
			t.Fatal(err)
		}
	}
	if got := items(); got != nil {
		t.Errorf("hardlinks without the folders = %+v", got)
	}
	check()
	e.do(http.MethodGet, "/api/hardlinks", "").decode(t, &st)
	if st.Active || st.Unlinked != 0 {
		t.Errorf("status without the folders = %+v", st)
	}
	if n := len(e.pms.Writes()); n != 0 {
		t.Errorf("%d writes to Plex", n)
	}
}
