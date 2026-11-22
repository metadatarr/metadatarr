package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/vince5678/metadatarr/internal/plex"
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
	e := configured(t)
	seedLibrary(e)
	e.pms.SetItems("1",
		plex.Metadata{RatingKey: "101", Type: "movie", Title: "The Matrix", Year: 1999, Summary: "x",
			Guids: []plex.GUID{{ID: "tmdb://603"}}, Image: []plex.Image{{Type: "coverPoster"}, {Type: "clearLogo"}}},
		plex.Metadata{RatingKey: "102", Type: "movie", Title: "Heat", Year: 1995})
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

	for _, q := range []string{"type=episode", "failing=nope", "sort=random", "link=bogus"} {
		if r := e.do(http.MethodGet, "/api/items?"+q, ""); r.Code != http.StatusBadRequest {
			t.Errorf("items?%s = %d", q, r.Code)
		}
	}
}
