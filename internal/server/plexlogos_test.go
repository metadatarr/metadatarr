package server

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/metadatarr/metadatarr/internal/plex"
)

func TestPlexLogos(t *testing.T) {
	t.Parallel()
	e := configured(t)
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1", plex.Metadata{RatingKey: "102", Type: "movie", Title: "Heat"},
		plex.Metadata{RatingKey: "103", Type: "movie", Title: "Nothing"})
	agent := plex.ArtworkOption{Key: "/library/metadata/102/file?url=metadata%3A%2F%2FclearLogos%2Fa",
		RatingKey: "metadata://clearLogos/a", Provider: "tv.plex.agents.movie"}
	remote := plex.ArtworkOption{Key: "https://image.tmdb.org/t/p/original/l.png", RatingKey: "https://image.tmdb.org/t/p/original/l.png"}
	e.pms.SetArtworkOptions("102", "clearLogos", agent, remote)
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}

	var rep struct {
		Items []struct {
			RatingKey string `json:"rating_key"`
			Bucket    string `json:"bucket"`
			Logos     []struct {
				Source      string `json:"source"`
				ID          string `json:"id"`
				PreviewURL  string `json:"preview_url"`
				LangUnknown bool   `json:"lang_unknown"`
			} `json:"logos"`
		} `json:"items"`
	}
	e.do(http.MethodGet, "/api/logos?bucket=fixable", "").decode(t, &rep)
	if len(rep.Items) != 1 || rep.Items[0].RatingKey != "102" || len(rep.Items[0].Logos) != 2 {
		t.Fatalf("report = %+v", rep)
	}
	c := rep.Items[0].Logos[0]
	if c.Source != "plex" || c.ID != agent.RatingKey || !c.LangUnknown || rep.Items[0].Bucket != "other_language" {
		t.Errorf("plex candidate = %+v (bucket %s)", c, rep.Items[0].Bucket)
	}

	// Image proxy: only the item's own options, through the transcoder as PNG.
	r := e.do(http.MethodGet, c.PreviewURL, "")
	if r.Code != http.StatusOK || r.Body != "fake-png:"+agent.Key+":300" {
		t.Errorf("preview = %d %q", r.Code, r.Body)
	}
	for _, p := range []string{
		"/api/items/102/plex-logos/image?id=metadata%3A%2F%2Fother",
		"/api/items/102/plex-logos/image",
		"/api/items/103/plex-logos/image?id=metadata%3A%2F%2FclearLogos%2Fa",
		"/api/items/999/plex-logos/image?id=x",
	} {
		if r := e.do(http.MethodGet, p, ""); r.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", p, r.Code)
		}
	}

	// Apply: only an option Plex listed for the item.
	for _, body := range []string{
		`{"kind":"logo","source":"plex","id":"metadata://other"}`,
		`{"kind":"logo","source":"plex"}`,
		`{"kind":"poster","source":"plex","id":"metadata://clearLogos/a"}`,
	} {
		if r := e.do(http.MethodPut, "/api/items/102/artwork", body); r.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", body, r.Code)
		}
	}
	if w := e.pms.Writes(); len(w) != 0 {
		t.Fatalf("rejected requests reached Plex: %q", w)
	}
	r = e.do(http.MethodPut, "/api/items/102/artwork", `{"kind":"logo","source":"plex","id":"metadata://clearLogos/a"}`)
	if r.Code != http.StatusOK {
		t.Fatalf("apply = %d %s", r.Code, r.Body)
	}
	var d struct {
		Item struct {
			HasLogo   bool  `json:"has_logo"`
			PlexLogos []any `json:"plex_logos"`
		} `json:"item"`
	}
	r.decode(t, &d)
	if !d.Item.HasLogo || len(d.Item.PlexLogos) != 0 {
		t.Errorf("after apply: %+v", d.Item)
	}
	want := []string{
		"PUT /library/metadata/102/clearLogo?url=metadata%3A%2F%2FclearLogos%2Fa",
		"PUT /library/metadata/102?clearLogo.locked=1",
	}
	if got := e.pms.Writes(); !slices.Equal(got, want) {
		t.Errorf("writes = %q, want %q", got, want)
	}
	if strings.Contains(r.Body, "server-token") {
		t.Error("detail leaks the token")
	}
}

func TestPlexLogoImageRequiresSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if r := e.do(http.MethodGet, "/api/items/1/plex-logos/image?id=x", ""); r.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", r.Code)
	}
}
