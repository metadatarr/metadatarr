package server

import (
	"net/http"
	"testing"

	"github.com/metadatarr/metadatarr/internal/plex"
)

func TestItemDetailAndDashboardOverHTTP(t *testing.T) {
	t.Parallel()
	e := configured(t)
	seedLibrary(e)
	e.pms.SetItems("1",
		plex.Metadata{RatingKey: "101", Type: "movie", Title: "The Matrix", Year: 1999, Summary: "x",
			Guids: []plex.GUID{{ID: "tmdb://603"}}, Image: []plex.Image{{Type: "coverPoster", URL: "/library/metadata/101/thumb/1"}}},
		plex.Metadata{RatingKey: "102", Type: "movie", Title: "Heat", Year: 1995})
	e.do(http.MethodPut, "/api/settings", `{"tmdb_token":"tmdb-token"}`)
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}

	var detail struct {
		Item struct {
			RatingKey    string `json:"rating_key"`
			LibraryTitle string `json:"library_title"`
			HasPoster    bool   `json:"has_poster"`
			TMDB         *struct {
				Title       string         `json:"title"`
				ImageCounts map[string]int `json:"image_counts"`
			} `json:"tmdb"`
			Checks []struct {
				ID     string `json:"id"`
				Result string `json:"result"`
			} `json:"checks"`
		} `json:"item"`
	}
	r := e.do(http.MethodGet, "/api/items/101", "")
	if r.Code != http.StatusOK {
		t.Fatalf("detail = %d %s", r.Code, r.Body)
	}
	r.decode(t, &detail)
	if d := detail.Item; d.LibraryTitle != "Films" || !d.HasPoster || d.TMDB == nil || d.TMDB.Title != "The Matrix" ||
		d.TMDB.ImageCounts["logo"] != 1 || len(d.Checks) == 0 {
		t.Fatalf("detail = %+v", d)
	}
	if r := e.do(http.MethodGet, "/api/items/999", ""); r.Code != http.StatusNotFound {
		t.Errorf("unknown item = %d", r.Code)
	}

	var libs struct {
		Libraries []struct {
			Key    string `json:"key"`
			Health struct {
				AverageScore *float64 `json:"average_score"`
				TopFailing   []struct {
					ID    string `json:"id"`
					Name  string `json:"name"`
					Count int    `json:"count"`
				} `json:"top_failing"`
			} `json:"health"`
		} `json:"libraries"`
	}
	e.do(http.MethodGet, "/api/libraries", "").decode(t, &libs)
	h := libs.Libraries[0].Health
	if h.AverageScore == nil || len(h.TopFailing) == 0 || len(h.TopFailing) > 3 || h.TopFailing[0].Name == "" {
		t.Fatalf("health = %+v", h)
	}
	for i := 1; i < len(h.TopFailing); i++ {
		if h.TopFailing[i].Count > h.TopFailing[i-1].Count {
			t.Errorf("top failing not sorted: %+v", h.TopFailing)
		}
	}
}

func TestItemDetailRequiresSession(t *testing.T) {
	t.Parallel()
	if r := newEnv(t).do(http.MethodGet, "/api/items/1", ""); r.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", r.Code)
	}
}
