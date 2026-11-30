package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/metadatarr/metadatarr/internal/fanart/fanarttest"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/tmdb"
	"github.com/metadatarr/metadatarr/internal/tmdb/tmdbtest"
)

// seedFanart: a French movie library with a movie TMDB has only an English
// logo for (fanart.tv has a French one), and a show Plex knows by its TVDB ID
// only (not linked to TMDB).
func seedFanart(e *testEnv) {
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1",
		plex.Metadata{RatingKey: "101", Type: "movie", Title: "Matrix", Guids: []plex.GUID{{ID: "tmdb://603"}}})
	e.pms.AddSection(plex.Section{Key: "2", Type: "show", Title: "Séries", Language: "fr-FR"})
	e.pms.SetItems("2",
		plex.Metadata{RatingKey: "201", Type: "show", Title: "Kaamelott", Guids: []plex.GUID{{ID: "tvdb://79175"}}})
	e.tmdb.Add(tmdbtest.Entry{Kind: "movie", ID: 603, Title: "Matrix",
		Images: []tmdb.Image{{Type: "logo", FilePath: "/en.png", Language: "en"}}})
	e.fanart.AddMovie("603", fanarttest.Logo{ID: "fr1", Lang: "fr", Likes: 3, HD: true},
		fanarttest.Logo{ID: "sq1", Lang: "en", Likes: 2, Square: true})
	e.fanart.AddTV("79175", fanarttest.Logo{ID: "k1", Lang: "", Likes: 1, HD: true})
}

func TestFanartLogos(t *testing.T) {
	t.Parallel()
	e := configured(t)
	seedFanart(e)
	e.do(http.MethodPut, "/api/settings", `{"tmdb_token":"tmdb-token","fanart_api_key":"fanart-key"}`)
	if st := e.scanAll(); st.Scan.Status != "completed" || st.Scan.Phase != "fanart" || st.Scan.Message != "" {
		t.Fatalf("scan = %+v", st.Scan)
	}

	var rep struct {
		Items []struct {
			RatingKey string `json:"rating_key"`
			Bucket    string `json:"bucket"`
			Fanart    *struct {
				URL string `json:"url"`
			} `json:"fanart"`
			Logos []struct {
				Source string `json:"source"`
				Lang   string `json:"lang"`
				URL    string `json:"url"`
			} `json:"logos"`
		} `json:"items"`
	}
	e.do(http.MethodGet, "/api/logos", "").decode(t, &rep)
	if len(rep.Items) != 2 {
		t.Fatalf("items = %+v", rep.Items)
	}
	for _, it := range rep.Items {
		if it.Bucket != "in_language" || it.Fanart == nil || it.Logos[0].Source != "fanart" {
			t.Errorf("item %s = %+v", it.RatingKey, it)
		}
	}
	matrix := rep.Items[1] // sorted by title: Kaamelott, Matrix
	if matrix.RatingKey != "101" || len(matrix.Logos) != 2 || matrix.Logos[0].Lang != "fr" || matrix.Logos[1].Source != "tmdb" {
		t.Fatalf("matrix = %+v", matrix)
	}

	// Apply the fanart.tv logo; arbitrary URLs are refused.
	for _, body := range []string{
		`{"kind":"logo","source":"fanart","url":"https://evil.example/x.png"}`,
		`{"kind":"poster","source":"fanart","url":"` + matrix.Logos[0].URL + `"}`,
		`{"kind":"logo","source":"other","url":"` + matrix.Logos[0].URL + `"}`,
	} {
		if r := e.do(http.MethodPut, "/api/items/101/artwork", body); r.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", body, r.Code)
		}
	}
	r := e.do(http.MethodPut, "/api/items/101/artwork", `{"kind":"logo","source":"fanart","url":"`+matrix.Logos[0].URL+`"}`)
	if r.Code != http.StatusOK {
		t.Fatalf("apply = %d %s", r.Code, r.Body)
	}
	var d struct {
		Item struct {
			HasLogo bool `json:"has_logo"`
			Fanart  *struct {
				Logos []struct {
					URL string `json:"url"`
				} `json:"logos"`
			} `json:"fanart"`
		} `json:"item"`
	}
	r.decode(t, &d)
	if !d.Item.HasLogo || d.Item.Fanart == nil || len(d.Item.Fanart.Logos) != 1 {
		t.Errorf("detail after apply = %+v", d.Item)
	}
	writes := strings.Join(e.pms.Writes(), "\n")
	if !strings.Contains(writes, "POST /library/metadata/101/clearLogos?url=https%3A%2F%2Fassets.fanart.tv%2Ffanart%2Fmovies%2F603%2Flogo-fr1.png") {
		t.Errorf("writes = %s", writes)
	}
}

// Square art comes from fanart.tv only and is applied through Plex's squareArts.
func TestFanartSquareArt(t *testing.T) {
	t.Parallel()
	e := configured(t)
	seedFanart(e)
	e.do(http.MethodPut, "/api/settings", `{"tmdb_token":"tmdb-token","fanart_api_key":"fanart-key"}`)
	e.scanAll()

	type detail struct {
		Item struct {
			HasSquareArt bool `json:"has_square_art"`
			Fanart       *struct {
				Logos   []struct{ URL string } `json:"logos"`
				Squares []struct {
					URL   string `json:"url"`
					Width int    `json:"width"`
				} `json:"squares"`
			} `json:"fanart"`
		} `json:"item"`
	}
	var d detail
	e.do(http.MethodGet, "/api/items/101", "").decode(t, &d)
	if d.Item.HasSquareArt || d.Item.Fanart == nil || len(d.Item.Fanart.Logos) != 1 ||
		len(d.Item.Fanart.Squares) != 1 || d.Item.Fanart.Squares[0].Width != 1000 {
		t.Fatalf("detail = %+v", d.Item)
	}
	sq := d.Item.Fanart.Squares[0].URL
	for _, body := range []string{
		`{"kind":"square","source":"fanart","url":"` + d.Item.Fanart.Logos[0].URL + `"}`, // a logo is not square art
		`{"kind":"square","file_path":"/en.png"}`,                                        // TMDB has no square art
	} {
		if r := e.do(http.MethodPut, "/api/items/101/artwork", body); r.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", body, r.Code)
		}
	}
	r := e.do(http.MethodPut, "/api/items/101/artwork", `{"kind":"square","source":"fanart","url":"`+sq+`"}`)
	if r.Code != http.StatusOK {
		t.Fatalf("apply = %d %s", r.Code, r.Body)
	}
	r.decode(t, &d)
	if !d.Item.HasSquareArt {
		t.Errorf("has_square_art after apply = false")
	}
	writes := strings.Join(e.pms.Writes(), "\n")
	if !strings.Contains(writes, "POST /library/metadata/101/squareArts?url=") || !strings.Contains(writes, "squareArt.locked=1") {
		t.Errorf("writes = %s", writes)
	}
}

func TestFanartScanMessages(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, settings, phase, message string
	}{
		{"no key: skipped quietly", `{"tmdb_token":"tmdb-token"}`, "tmdb", ""},
		{"rejected key", `{"tmdb_token":"tmdb-token","fanart_api_key":"wrong"}`, "fanart", "fanart.tv skipped: it rejected the API key (Settings)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := configured(t)
			seedFanart(e)
			e.do(http.MethodPut, "/api/settings", tt.settings)
			st := e.scanAll()
			if st.Scan.Status != "completed" || st.Scan.Phase != tt.phase || st.Scan.Message != tt.message {
				t.Errorf("scan = %+v", st.Scan)
			}
		})
	}
}

func TestFanartKeyTest(t *testing.T) {
	t.Parallel()
	e := configured(t)
	var res struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	tests := []struct {
		body, settings string
		ok             bool
	}{
		{`{}`, "", false},
		{`{"api_key":"fanart-key"}`, "", true},
		{`{"api_key":"nope"}`, "", false},
		{`{}`, `{"fanart_api_key":"fanart-key"}`, true},
	}
	for _, tt := range tests {
		if tt.settings != "" {
			e.do(http.MethodPut, "/api/settings", tt.settings)
		}
		r := e.do(http.MethodPost, "/api/fanart/test", tt.body)
		r.decode(t, &res)
		if r.Code != http.StatusOK || res.OK != tt.ok {
			t.Errorf("test %s (settings %s) = %d %+v", tt.body, tt.settings, r.Code, res)
		}
		if strings.Contains(r.Body, "fanart-key") {
			t.Errorf("response leaks the key: %s", r.Body)
		}
	}
	// The key is write-only through the settings API.
	if r := e.do(http.MethodGet, "/api/settings", ""); strings.Contains(r.Body, "fanart-key") {
		t.Errorf("settings leak the key: %s", r.Body)
	}
	if r := newEnv(t).do(http.MethodPost, "/api/fanart/test", `{}`); r.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated test = %d", r.Code)
	}
}

func TestFanartCollectionLogos(t *testing.T) {
	t.Parallel()
	e := configured(t)
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetCollections("1", plex.Metadata{RatingKey: "901", Type: "collection", Title: "The Dark Knight - Saga"})
	e.tmdb.Add(tmdbtest.Entry{Kind: "collection", ID: 263, Title: "The Dark Knight Collection"})
	e.fanart.AddCollection("263", fanarttest.Logo{ID: "dk", Lang: "fr", Likes: 4, HD: true})
	e.do(http.MethodPut, "/api/settings", `{"tmdb_token":"tmdb-token","fanart_api_key":"fanart-key"}`)
	e.scanAll()
	// Collections are matched by hand (as in the bug report), then rescanned.
	if r := e.do(http.MethodPut, "/api/items/901/tmdb", `{"tmdb_id":263}`); r.Code != http.StatusOK {
		t.Fatalf("link = %d %s", r.Code, r.Body)
	}
	if st := e.scanAll(); st.Scan.Status != "completed" || st.Scan.Message != "" {
		t.Fatalf("scan = %+v", st.Scan)
	}

	var d struct {
		Item struct {
			Fanart *struct {
				Kind  string `json:"kind"`
				URL   string `json:"url"`
				Logos []struct {
					Lang string `json:"lang"`
				} `json:"logos"`
			} `json:"fanart"`
		} `json:"item"`
	}
	e.do(http.MethodGet, "/api/items/901", "").decode(t, &d)
	if fa := d.Item.Fanart; fa == nil || fa.Kind != "collection" || fa.URL != "https://fanart.tv/movie/263" ||
		len(fa.Logos) != 1 || fa.Logos[0].Lang != "fr" {
		t.Fatalf("fanart = %+v", d.Item.Fanart)
	}
	var rep struct {
		Items []struct {
			Bucket string `json:"bucket"`
		} `json:"items"`
	}
	e.do(http.MethodGet, "/api/logos?type=collection", "").decode(t, &rep)
	if len(rep.Items) != 1 || rep.Items[0].Bucket != "in_language" {
		t.Errorf("missing logos = %+v", rep.Items)
	}
}
