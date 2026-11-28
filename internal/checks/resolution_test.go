package checks

import (
	"errors"
	"testing"

	"github.com/metadatarr/metadatarr/internal/fanart"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/tmdb"
)

// resolutionEnv: movie 101 has a small poster (680x1000) and an HD
// background; TMDB has a small French poster, a large English one and a large
// French one; fanart.tv has an HD logo for the SD Plex logo.
func resolutionEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	e.seed(t)
	e.exec(t, `UPDATE items SET image_sizes = ? WHERE rating_key = '101'`, js(map[string]plex.MeasuredImage{
		"poster":     {Path: "/p", Size: plex.Size{Width: 680, Height: 1000}},
		"background": {Path: "/b", Size: plex.Size{Width: 1920, Height: 1080}},
		"logo":       {Path: "/l", Size: plex.Size{Width: 400, Height: 155}},
	}))
	e.exec(t, `UPDATE tmdb_entities SET images = ? WHERE kind = 'movie' AND tmdb_id = 603`, js([]tmdb.Image{
		{Type: "poster", FilePath: "/fr-small.jpg", Language: "fr", Width: 500, Height: 750, Vote: 9},
		{Type: "poster", FilePath: "/en-big.jpg", Language: "en", Width: 2000, Height: 3000, Vote: 8},
		{Type: "poster", FilePath: "/fr-big.jpg", Language: "fr", Width: 1400, Height: 2100, Vote: 2},
		{Type: "logo", FilePath: "/logo-sd.png", Language: "fr", Width: 300, Height: 100},
	}))
	e.exec(t, `INSERT INTO fanart_links (rating_key, kind, fanart_id, updated_at) VALUES ('101', 'movie', '603', 'now')`)
	e.exec(t, `INSERT INTO fanart_entities (kind, fanart_id, images, fetched_at) VALUES ('movie', '603', ?, 'now')`,
		js([]fanart.Image{{Type: "logo", URL: "https://assets.fanart.tv/fanart/movies/603/hdmovielogo/x.png",
			Language: "fr", Width: 800, Height: 310, Likes: 3}}))
	if err := e.e.Recompute(e.ctx, nil); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestResolutionChecksEndToEnd(t *testing.T) {
	e := resolutionEnv(t)
	r := e.results(t, "101")
	if r["poster_resolution"] != "fail" || r["background_resolution"] != "pass" || r["logo_resolution"] != "fail" {
		t.Fatalf("results = %v", r)
	}
	if _, ok := e.results(t, "102")["poster_resolution"]; ok {
		t.Errorf("unmeasured poster: want n/a")
	}

	// The list describes the low-resolution images and counts sharper ones.
	items, _, err := e.e.Items(e.ctx, Filter{Library: "1", Failing: []string{"poster_resolution"}})
	if err != nil || len(items) != 1 || items[0].RatingKey != "101" {
		t.Fatalf("items = %+v, %v", items, err)
	}
	res := items[0].Resolution
	if p := res["poster"]; !p.Low || p.Width != 680 || p.MinWidth != 1000 || p.MinHeight != 1500 || p.Sharper != 2 || p.Suggestion != nil {
		t.Errorf("poster = %+v", p)
	}
	if l := res["logo"]; !l.Low || l.Sharper != 1 {
		t.Errorf("logo = %+v", l)
	}
	if _, ok := res["background"]; ok {
		t.Errorf("a sharp background is not listed: %+v", res)
	}

	// The detail suggests the best sharp image for the target language (fr).
	d, err := e.e.Detail(e.ctx, "101")
	if err != nil {
		t.Fatal(err)
	}
	if d.ImageSizes["poster"] != (plex.Size{Width: 680, Height: 1000}) {
		t.Errorf("image sizes = %v", d.ImageSizes)
	}
	if s := d.Resolution["poster"].Suggestion; s == nil || s.FilePath != "/fr-big.jpg" {
		t.Errorf("poster suggestion = %+v, want the large French poster", s)
	}
	if s := d.Resolution["logo"].Suggestion; s == nil || s.Source != SourceFanart || s.Width != 800 {
		t.Errorf("logo suggestion = %+v, want the fanart.tv HD logo", s)
	}
	if b := d.Resolution["background"]; b.Low || b.Suggestion != nil {
		t.Errorf("background = %+v", b)
	}
	for _, c := range d.Checks {
		if c.ID == "poster_resolution" && (c.Severity != SeverityWarning || c.Result != Fail) {
			t.Errorf("poster check = %+v", c)
		}
	}
}

func TestConfigureMinSize(t *testing.T) {
	e := resolutionEnv(t)
	views, _ := e.e.Checks(e.ctx)
	for _, v := range views {
		if (v.ImageKind != "") != (v.MinSize != nil) {
			t.Errorf("%s: image kind %q, min size %v", v.ID, v.ImageKind, v.MinSize)
		}
	}

	// A lower poster minimum makes the 680x1000 poster pass.
	if err := e.e.Configure(e.ctx, map[string]Update{"poster_resolution": {MinSize: &plex.Size{Width: 600, Height: 900}}}); err != nil {
		t.Fatal(err)
	}
	if r := e.results(t, "101")["poster_resolution"]; r != "pass" {
		t.Errorf("after lowering the minimum: %s", r)
	}
	views, _ = e.e.Checks(e.ctx)
	for _, v := range views {
		if v.ID == "poster_resolution" && (*v.MinSize != plex.Size{Width: 600, Height: 900} || !v.Enabled || v.Weight != 1) {
			t.Errorf("stored config = %+v", v)
		}
	}
	// Changing only the weight keeps the minimum.
	two := 2
	if err := e.e.Configure(e.ctx, map[string]Update{"poster_resolution": {Weight: &two}}); err != nil {
		t.Fatal(err)
	}
	views, _ = e.e.Checks(e.ctx)
	for _, v := range views {
		if v.ID == "poster_resolution" && *v.MinSize != (plex.Size{Width: 600, Height: 900}) {
			t.Errorf("min size lost: %+v", v.MinSize)
		}
	}

	for _, bad := range []map[string]Update{
		{"poster_resolution": {MinSize: &plex.Size{Width: -1}}},
		{"poster_resolution": {MinSize: &plex.Size{Height: MaxImageDimension + 1}}},
		{"has_logo": {MinSize: &plex.Size{Width: 100}}},
	} {
		if err := e.e.Configure(e.ctx, bad); !errors.Is(err, ErrInvalidMinSize) {
			t.Errorf("Configure(%v) err = %v", bad, err)
		}
	}
}
