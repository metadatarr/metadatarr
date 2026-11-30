package server

import (
	"bytes"
	"image/color"
	"image/png"
	"net/http"
	"strings"
	"testing"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/ai/aitest"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/tmdb"
	"github.com/metadatarr/metadatarr/internal/tmdb/tmdbtest"
)

const plexLogo = "/library/metadata/101/clearLogo/1"

// seedLogo: a movie with a small Plex logo (200×80) and a small TMDB logo.
func seedLogo(e *testEnv) {
	white, clear := color.NRGBA{255, 255, 255, 255}, color.NRGBA{}
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1", plex.Metadata{RatingKey: "101", Type: "movie", Title: "Matrix", Year: 1999,
		Guids: []plex.GUID{{ID: "tmdb://603"}}, Image: []plex.Image{{Type: "clearLogo", URL: plexLogo}}})
	e.pms.SetImage(plexLogo, 200, 80)
	e.pms.SetPhoto(plexLogo, aitest.LogoPNG(200, 80, white, clear))
	e.tmdb.Add(tmdbtest.Entry{Kind: "movie", ID: 603, Title: "Matrix",
		Images: []tmdb.Image{{Type: "logo", FilePath: "/small.png", Language: "fr", Width: 300, Height: 100}}})
	e.images[tmdb.ImageURL("/small.png", "original")] = aitest.LogoPNG(300, 100, white, clear)
}

func TestAILogo(t *testing.T) {
	t.Parallel()
	e := configured(t)
	seedLogo(e)
	e.do(http.MethodPut, "/api/settings", `{"tmdb_token":"tmdb-token","openrouter_api_key":"sk-or-key"}`)
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}
	e.ai.Reply = aitest.Upscaler(5, 0.04)

	var l ai.Logo
	r := e.do(http.MethodPost, "/api/items/101/ai/logo", ``)
	r.decode(t, &l)
	if r.Code != http.StatusOK || l.Source != "plex" || l.Width < 800 || l.SourceWidth != 200 || l.Cost != 0.04 {
		t.Fatalf("plex logo = %d %s", r.Code, r.Body)
	}
	if req := e.ai.Chats()[0]; req.Model != "google/gemini-2.5-flash-image" || !strings.Contains(req.Messages[0].Content, `"Matrix" (1999)`) {
		t.Errorf("request = %s %q", req.Model, req.Messages[0].Content)
	}

	// From a TMDB candidate; arbitrary images are refused.
	var l2 ai.Logo
	r = e.do(http.MethodPost, "/api/items/101/ai/logo", `{"source":"tmdb","file_path":"/small.png"}`)
	r.decode(t, &l2)
	if r.Code != http.StatusOK || l2.Source != "tmdb" || l2.SourceWidth != 300 {
		t.Fatalf("tmdb logo = %d %s", r.Code, r.Body)
	}
	for _, body := range []string{`{"source":"tmdb","file_path":"/other.png"}`, `{"source":"fanart","url":"https://evil.example/x.png"}`,
		`{"source":"web","url":"https://evil.example/x.png"}`} {
		if r := e.do(http.MethodPost, "/api/items/101/ai/logo", body); r.Code != http.StatusBadRequest {
			t.Errorf("%s = %d %s, want 400", body, r.Code, r.Body)
		}
	}
	if len(e.fetched) != 1 {
		t.Errorf("downloads = %v, want only the TMDB logo", e.fetched)
	}

	var list struct {
		Logos []ai.Logo `json:"logos"`
	}
	e.do(http.MethodGet, "/api/items/101/ai/logos", "").decode(t, &list)
	if len(list.Logos) != 2 || list.Logos[0].ID != l2.ID {
		t.Fatalf("logos = %+v", list.Logos)
	}
	req, _ := http.NewRequest(http.MethodGet, e.srv.URL+"/api/items/101/ai/logos/"+l.ID, nil)
	resp, err := e.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(resp.Body)
	_ = resp.Body.Close()
	if err != nil || resp.Header.Get("Content-Type") != "image/png" || img.Bounds().Dx() != l.Width {
		t.Fatalf("image = %v %s", err, resp.Header.Get("Content-Type"))
	}
	if r := e.do(http.MethodGet, "/api/items/102/ai/logos/"+l.ID, ""); r.Code != http.StatusNotFound {
		t.Errorf("logo through another item = %d, want 404", r.Code)
	}

	// Apply: the PNG is uploaded to Plex and the logo locked.
	for _, body := range []string{`{"kind":"logo","source":"ai","id":"nope"}`, `{"kind":"poster","source":"ai","id":"` + l.ID + `"}`} {
		if r := e.do(http.MethodPut, "/api/items/101/artwork", body); r.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", body, r.Code)
		}
	}
	if r := e.do(http.MethodPut, "/api/items/101/artwork", `{"kind":"logo","source":"ai","id":"`+l.ID+`"}`); r.Code != http.StatusOK {
		t.Fatalf("apply = %d %s", r.Code, r.Body)
	}
	ups := e.pms.UploadsSoFar()
	stored, _ := png.Decode(bytes.NewReader(ups[0].Body))
	if len(ups) != 1 || ups[0].Path != "/library/metadata/101/clearLogos" || ups[0].ContentType != "image/png" || stored == nil ||
		stored.Bounds().Dx() != l.Width {
		t.Fatalf("uploads = %d %+v", len(ups), ups[0].Path)
	}
	if w := e.pms.Writes(); !strings.Contains(strings.Join(w, "\n"), "clearLogo.locked=1") {
		t.Errorf("writes = %v", w)
	}

	if r := e.do(http.MethodDelete, "/api/items/101/ai/logos/"+l.ID, ""); r.Code != http.StatusNoContent {
		t.Errorf("delete = %d", r.Code)
	}
	if r := e.do(http.MethodDelete, "/api/items/101/ai/logos/"+l.ID, ""); r.Code != http.StatusNotFound {
		t.Errorf("delete twice = %d", r.Code)
	}

	// A model answer that can't be used, then AI logos turned off.
	e.ai.Reply = func(ai.ChatRequest) aitest.Answer { return aitest.Answer{Text: "sorry"} }
	if r := e.do(http.MethodPost, "/api/items/101/ai/logo", ``); r.Code != http.StatusUnprocessableEntity || !strings.Contains(r.Body, "no image") {
		t.Errorf("no image = %d %s", r.Code, r.Body)
	}
	// An image without a removable background: refused, with a preview of it.
	e.ai.Reply = func(ai.ChatRequest) aitest.Answer {
		return aitest.Answer{Images: []string{aitest.DataURL(aitest.LogoPNG(1000, 400, color.NRGBA{255, 255, 255, 255}, color.NRGBA{255, 255, 255, 255}))}}
	}
	var rej struct {
		Error   string `json:"error"`
		Preview string `json:"preview"`
	}
	r = e.do(http.MethodPost, "/api/items/101/ai/logo", ``)
	r.decode(t, &rej)
	if r.Code != http.StatusUnprocessableEntity || !strings.HasPrefix(rej.Preview, "data:image/png;base64,") {
		t.Errorf("rejected with preview = %d %.120s", r.Code, r.Body)
	}
	e.do(http.MethodPut, "/api/settings", `{"ai_model_logo":"off"}`)
	if r := e.do(http.MethodPost, "/api/items/101/ai/logo", ``); r.Code != http.StatusConflict || !strings.Contains(r.Body, "AI logos are off") {
		t.Errorf("off = %d %s", r.Code, r.Body)
	}
	var st struct {
		Models map[string]string `json:"models"`
	}
	e.do(http.MethodGet, "/api/ai/status", "").decode(t, &st)
	if st.Models["logo"] != "" {
		t.Errorf("status logo model = %q, want empty when off", st.Models["logo"])
	}
}

func TestAILogoTranslateAndPoster(t *testing.T) {
	t.Parallel()
	e := configured(t)
	red, dark, clear := color.NRGBA{200, 30, 30, 255}, color.NRGBA{20, 20, 30, 255}, color.NRGBA{}
	const poster = "/library/metadata/102/coverPoster/1"
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1", plex.Metadata{RatingKey: "102", Type: "movie", Title: "The Shawshank Redemption", Year: 1994,
		Guids: []plex.GUID{{ID: "tmdb://278"}}, Image: []plex.Image{{Type: "coverPoster", URL: poster}}})
	e.pms.SetPhoto(poster, aitest.LogoPNG(200, 300, red, dark))
	e.tmdb.Add(tmdbtest.Entry{Kind: "movie", ID: 278, Title: "The Shawshank Redemption",
		Images: []tmdb.Image{{Type: "logo", FilePath: "/en.png", Language: "en", Width: 1000, Height: 300},
			{Type: "poster", FilePath: "/p.jpg", Language: "en", Width: 1000, Height: 1500}},
		Translations: []tmdb.Translation{{Language: "fr", Region: "FR", Title: "Les Évadés"}}})
	e.images[tmdb.ImageURL("/en.png", "original")] = aitest.LogoPNG(1000, 300, color.NRGBA{255, 255, 255, 255}, clear)
	e.images[tmdb.ImageURL("/p.jpg", "w780")] = aitest.LogoPNG(200, 300, red, dark)
	e.do(http.MethodPut, "/api/settings", `{"tmdb_token":"tmdb-token","openrouter_api_key":"sk-or-key"}`)
	if st := e.scanAll(); st.Scan.Status != "completed" {
		t.Fatalf("scan = %+v", st.Scan)
	}
	e.ai.Reply = func(ai.ChatRequest) aitest.Answer {
		return aitest.Answer{Images: []string{aitest.DataURL(aitest.LogoPNG(1300, 300, red, color.NRGBA{0, 255, 0, 255}))}}
	}

	// Translate TMDB's English logo: the text defaults to TMDB's French title.
	var l ai.Logo
	r := e.do(http.MethodPost, "/api/items/102/ai/logo", `{"mode":"translate","source":"tmdb","file_path":"/en.png"}`)
	r.decode(t, &l)
	if r.Code != http.StatusOK || l.Mode != "translate" || l.Text != "Les Évadés" || l.Source != "tmdb" {
		t.Fatalf("translate = %d %s", r.Code, r.Body)
	}
	if p := e.ai.Chats()[0].Messages[0].Content; !strings.Contains(p, `"Les Évadés"`) || !strings.Contains(p, `its "en" release`) {
		t.Errorf("translate prompt = %q", p)
	}

	// From the Plex poster (the item has no logo), with a custom text; then a TMDB poster.
	r = e.do(http.MethodPost, "/api/items/102/ai/logo", `{"mode":"poster","text":"Les évadés"}`)
	r.decode(t, &l)
	if r.Code != http.StatusOK || l.Mode != "poster" || l.Text != "Les évadés" || l.Source != "plex" {
		t.Fatalf("poster = %d %s", r.Code, r.Body)
	}
	if p := e.ai.Chats()[1].Messages[0].Content; !strings.Contains(p, "poster of the film") {
		t.Errorf("poster prompt = %q", p)
	}
	if r := e.do(http.MethodPost, "/api/items/102/ai/logo", `{"mode":"poster","source":"tmdb","file_path":"/p.jpg"}`); r.Code != http.StatusOK {
		t.Errorf("tmdb poster = %d %s", r.Code, r.Body)
	}

	for _, tt := range []struct {
		body string
		code int
	}{
		{`{"mode":"invent"}`, http.StatusBadRequest},
		{`{"mode":"poster","source":"tmdb","file_path":"/en.png"}`, http.StatusBadRequest}, // a logo is not a poster
		{`{"mode":"translate","source":"tmdb","file_path":"/p.jpg"}`, http.StatusBadRequest},
		{`{"mode":"upscale"}`, http.StatusNotFound}, // no Plex logo
		{`{"mode":"poster","text":"` + strings.Repeat("x", 81) + `"}`, http.StatusConflict},
	} {
		if r := e.do(http.MethodPost, "/api/items/102/ai/logo", tt.body); r.Code != tt.code {
			t.Errorf("%s = %d %s, want %d", tt.body, r.Code, r.Body, tt.code)
		}
	}
}
