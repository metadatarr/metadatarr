package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/metadatarr/metadatarr/internal/plex"
)

type healthItems struct {
	Items []struct {
		RatingKey string            `json:"rating_key"`
		Score     *float64          `json:"score"`
		Failing   []string          `json:"failing"`
		Results   map[string]string `json:"results"`
	} `json:"items"`
	Total int `json:"total"`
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
	var items healthItems
	e.do(http.MethodGet, "/api/items?library=1&sort=score", "").decode(t, &items)
	if items.Total != 2 || items.Items[0].RatingKey != "102" || items.Items[0].Score == nil {
		t.Fatalf("items = %+v", items)
	}
	e.do(http.MethodGet, "/api/items?failing=has_logo", "").decode(t, &items)
	if items.Total != 1 || items.Items[0].RatingKey != "102" {
		t.Fatalf("failing has_logo = %+v", items)
	}
	e.do(http.MethodGet, "/api/items?library=1&type=movie&sort=-score", "").decode(t, &items)
	if items.Total != 2 || items.Items[0].RatingKey != "101" || items.Items[0].Results["has_logo"] != "pass" {
		t.Fatalf("best first = %+v", items)
	}
	e.do(http.MethodGet, "/api/items?library=1&type=movie&sort=added", "").decode(t, &items)
	if items.Total != 2 || items.Items[0].RatingKey != "102" {
		t.Fatalf("newest added first = %+v", items)
	}
	e.do(http.MethodGet, "/api/items?library=1&type=movie&sort=-added", "").decode(t, &items)
	if items.Total != 2 || items.Items[0].RatingKey != "101" {
		t.Fatalf("oldest added first = %+v", items)
	}
	if r := e.do(http.MethodGet, "/api/items?score=bogus", ""); r.Code != http.StatusBadRequest {
		t.Errorf("invalid score bucket = %d", r.Code)
	}
	sum := e.summary("1").Summary
	if sum.EffectiveLanguage != "fr" || sum.Failing["has_logo"] != 1 || sum.AverageScore == nil {
		t.Fatalf("summary = %+v", sum)
	}

	// Disabling has_logo recomputes: nothing fails it any more.
	r := e.do(http.MethodPut, "/api/checks", `{"has_logo":{"enabled":false}}`)
	if r.Code != http.StatusOK || !strings.Contains(r.Body, `"id":"has_logo"`) {
		t.Fatalf("configure = %d %s", r.Code, r.Body)
	}
	e.do(http.MethodGet, "/api/items?failing=has_logo", "").decode(t, &items)
	if items.Total != 0 {
		t.Errorf("has_logo still failing after disabling: %+v", items)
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
	e.do(http.MethodGet, "/api/items?failing=tmdb_linked", "").decode(t, &items)
	if items.Total != 1 || items.Items[0].RatingKey != "102" {
		t.Fatalf("unlinked before manual match = %+v", items)
	}
	if r := e.do(http.MethodPut, "/api/items/102/tmdb", `{"tmdb_id":949}`); r.Code != http.StatusOK {
		t.Fatalf("manual link = %d %s", r.Code, r.Body)
	}
	e.do(http.MethodGet, "/api/items?failing=tmdb_linked", "").decode(t, &items)
	if items.Total != 0 {
		t.Errorf("tmdb_linked still failing after manual link: %+v", items)
	}

	for _, q := range []string{"type=trailer", "failing=nope", "sort=random", "link=bogus"} {
		if r := e.do(http.MethodGet, "/api/items?"+q, ""); r.Code != http.StatusBadRequest {
			t.Errorf("items?%s = %d", q, r.Code)
		}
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

	var items struct {
		Items []struct {
			Results    map[string]string `json:"results"`
			Resolution map[string]struct {
				Width    int  `json:"width"`
				MinWidth int  `json:"min_width"`
				Low      bool `json:"low"`
			} `json:"resolution"`
		} `json:"items"`
	}
	e.do(http.MethodGet, "/api/items?failing=poster_resolution", "").decode(t, &items)
	if len(items.Items) != 1 || !items.Items[0].Resolution["poster"].Low || items.Items[0].Resolution["poster"].Width != 680 {
		t.Fatalf("low-res items = %+v", items)
	}

	if r := e.do(http.MethodPut, "/api/checks", `{"poster_resolution":{"min_size":{"width":-5,"height":0}}}`); r.Code != http.StatusBadRequest {
		t.Errorf("negative min size = %d %s", r.Code, r.Body)
	}
	r := e.do(http.MethodPut, "/api/checks", `{"poster_resolution":{"min_size":{"width":600,"height":900}}}`)
	if r.Code != http.StatusOK || !strings.Contains(r.Body, `"min_size":{"width":600,"height":900}`) {
		t.Fatalf("configure = %d %s", r.Code, r.Body)
	}
	e.do(http.MethodGet, "/api/items?failing=poster_resolution", "").decode(t, &items)
	if len(items.Items) != 0 {
		t.Errorf("after lowering the minimum: %+v", items)
	}
}
