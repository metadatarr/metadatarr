package server

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/metadatarr/metadatarr/internal/plex"
)

type listItem struct {
	RatingKey string   `json:"rating_key"`
	Title     string   `json:"title"`
	Link      string   `json:"link"`
	Logo      string   `json:"logo"`
	AddedAt   int64    `json:"added_at"`
	Score     *float64 `json:"score"`
	Failing   []string `json:"failing"`
}

// list reads the library list.
func (e *testEnv) list() []listItem {
	e.t.Helper()
	r := e.do(http.MethodGet, "/api/items", "")
	if r.Code != http.StatusOK {
		e.t.Fatalf("items = %d %s", r.Code, r.Body)
	}
	var v struct {
		Items []listItem `json:"items"`
	}
	r.decode(e.t, &v)
	return v.Items
}

// failing lists the items failing a check.
func (e *testEnv) failing(check string) []string {
	e.t.Helper()
	keys := []string{}
	for _, it := range e.list() {
		if slices.Contains(it.Failing, check) {
			keys = append(keys, it.RatingKey)
		}
	}
	return keys
}

// logos is what can be found per item without a logo.
func (e *testEnv) logos() map[string]string {
	e.t.Helper()
	out := map[string]string{}
	for _, it := range e.list() {
		if it.Logo != "" {
			out[it.RatingKey] = it.Logo
		}
	}
	return out
}

// links counts the items per TMDB link status.
func (e *testEnv) links() map[string]int {
	e.t.Helper()
	out := map[string]int{}
	for _, it := range e.list() {
		out[it.Link]++
	}
	return out
}

func TestChecksFlowOverHTTP(t *testing.T) {
	t.Parallel()
	e := configured(t)
	seedLibrary(e)
	e.pms.SetItems("1",
		plex.Metadata{RatingKey: "101", Type: "movie", Title: "The Matrix", Year: 1999, AddedAt: 2000, Summary: "x",
			Guids: []plex.GUID{{ID: "tmdb://603"}}, Image: []plex.Image{{Type: "coverPoster"}, {Type: "clearLogo"}}},
		plex.Metadata{RatingKey: "102", Type: "movie", Title: "Heat", Year: 1995, AddedAt: 3000})
	e.do(http.MethodPut, "/api/settings", `{"tmdb_token":"tmdb-token"}`)
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}

	// Scores and failing checks are computed by the scan.
	items := e.list() // the newest first
	if len(items) != 2 || items[0].RatingKey != "102" || items[0].AddedAt != 3000 || items[0].Score == nil ||
		*items[0].Score >= *items[1].Score {
		t.Fatalf("items = %+v", items)
	}
	if got := e.failing("has_logo"); !slices.Equal(got, []string{"102"}) {
		t.Fatalf("failing has_logo = %v", got)
	}

	// Disabling has_logo recomputes: nothing fails it any more.
	r := e.do(http.MethodPut, "/api/checks", `{"has_logo":{"enabled":false}}`)
	if r.Code != http.StatusOK || !strings.Contains(r.Body, `"id":"has_logo"`) {
		t.Fatalf("configure = %d %s", r.Code, r.Body)
	}
	if got := e.failing("has_logo"); len(got) != 0 {
		t.Errorf("has_logo still failing after disabling: %v", got)
	}
	for _, body := range []string{`{"nope":{"enabled":true}}`, `{"has_logo":{"weight":99}}`, `{}`, `x`} {
		if r := e.do(http.MethodPut, "/api/checks", body); r.Code != http.StatusBadRequest {
			t.Errorf("configure %s = %d", body, r.Code)
		}
	}

	// Target language override.
	r = e.do(http.MethodPut, "/api/libraries/1/target-language", `{"language":"en-US"}`)
	if r.Code != http.StatusOK || !strings.Contains(r.Body, `"effective_language":"en"`) {
		t.Fatalf("target language = %d %s", r.Code, r.Body)
	}
	if r := e.do(http.MethodPut, "/api/libraries/1/target-language", `{"language":"klingon"}`); r.Code != http.StatusBadRequest {
		t.Errorf("invalid language = %d", r.Code)
	}
	if r := e.do(http.MethodPut, "/api/libraries/9/target-language", `{"language":"fr"}`); r.Code != http.StatusNotFound {
		t.Errorf("unknown library = %d", r.Code)
	}

	// A manual link immediately updates the item's checks.
	if got := e.failing("tmdb_linked"); !slices.Equal(got, []string{"102"}) {
		t.Fatalf("unlinked before manual match = %v", got)
	}
	if r := e.do(http.MethodPut, "/api/items/102/tmdb", `{"tmdb_id":949}`); r.Code != http.StatusOK {
		t.Fatalf("manual link = %d %s", r.Code, r.Body)
	}
	if got := e.failing("tmdb_linked"); len(got) != 0 {
		t.Errorf("tmdb_linked still failing after manual link: %v", got)
	}
}

// A scan measures the Plex poster; a low-resolution one fails its check
// until the minimum is lowered over the API.
func TestResolutionCheckOverHTTP(t *testing.T) {
	t.Parallel()
	e := configured(t)
	seedLibrary(e)
	e.pms.SetItems("1", plex.Metadata{RatingKey: "101", Type: "movie", Title: "The Matrix",
		Thumb: "/library/metadata/101/thumb/1", Image: []plex.Image{{Type: "coverPoster", URL: "/library/metadata/101/thumb/1"}}})
	e.pms.SetImage("/library/metadata/101/thumb/1", 680, 1000)
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}

	var d struct {
		Item struct {
			Resolution map[string]struct {
				Width int  `json:"width"`
				Low   bool `json:"low"`
			} `json:"resolution"`
		} `json:"item"`
	}
	e.do(http.MethodGet, "/api/items/101", "").decode(t, &d)
	if p := d.Item.Resolution["poster"]; !p.Low || p.Width != 680 || len(e.failing("poster_resolution")) != 1 {
		t.Fatalf("low-res poster = %+v", d.Item)
	}

	if r := e.do(http.MethodPut, "/api/checks", `{"poster_resolution":{"min_size":{"width":-5,"height":0}}}`); r.Code != http.StatusBadRequest {
		t.Errorf("negative min size = %d %s", r.Code, r.Body)
	}
	r := e.do(http.MethodPut, "/api/checks", `{"poster_resolution":{"min_size":{"width":600,"height":900}}}`)
	if r.Code != http.StatusOK || !strings.Contains(r.Body, `"min_size":{"width":600,"height":900}`) {
		t.Fatalf("configure = %d %s", r.Code, r.Body)
	}
	if got := e.failing("poster_resolution"); len(got) != 0 {
		t.Errorf("after lowering the minimum: %v", got)
	}
}
