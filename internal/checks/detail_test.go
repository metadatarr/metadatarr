package checks

import (
	"errors"
	"reflect"
	"testing"

	"github.com/metadatarr/metadatarr/internal/tmdb"
)

func TestDetail(t *testing.T) {
	e := newEnv(t)
	e.seed(t)
	e.exec(t, `UPDATE items SET tagline = 'Libérez votre esprit', genres = '["Action","Sci-Fi"]',
		guids = '["tmdb://603"]', image_urls = '{"clearLogo":"/l"}' WHERE rating_key = '101'`)
	e.exec(t, `UPDATE tmdb_entities SET title = 'The Matrix', year = 1999,
		images = ? WHERE kind = 'movie' AND tmdb_id = 603`, js([]tmdb.Image{
		{Type: "poster", FilePath: "/p-en.jpg", Language: "en", Vote: 9},
		{Type: "poster", FilePath: "/p-fr.jpg", Language: "fr", Vote: 1},
		{Type: "logo", FilePath: "/l.png"},
	}))
	if err := e.e.Recompute(e.ctx, nil); err != nil {
		t.Fatal(err)
	}

	d, err := e.e.Detail(e.ctx, "101")
	if err != nil {
		t.Fatal(err)
	}
	if d.LibraryTitle != "Films" || d.TargetLanguage != "fr" || !d.HasPoster || !d.HasLogo || !d.LogoPreview || !d.HasBackground {
		t.Errorf("plex side = %+v", d)
	}
	if !reflect.DeepEqual(d.AudioLanguages, []string{"fr", "en"}) || !reflect.DeepEqual(d.Genres, []string{"Action", "Sci-Fi"}) {
		t.Errorf("languages/genres = %v %v", d.AudioLanguages, d.Genres)
	}
	if d.TMDB == nil || d.TMDB.Title != "The Matrix" || d.TMDB.Target == nil || d.TMDB.Target.Title != "Matrix" {
		t.Fatalf("tmdb side = %+v", d.TMDB)
	}
	if got := d.TMDB.Images["poster"][0].FilePath; got != "/p-fr.jpg" {
		t.Errorf("best poster = %s, want the French one first", got)
	}
	if d.TMDB.ImageCounts["poster"] != 2 || d.TMDB.ImageCounts["logo"] != 1 || d.TMDB.ImageCounts["backdrop"] != 0 {
		t.Errorf("counts = %v", d.TMDB.ImageCounts)
	}
	if !reflect.DeepEqual(d.TMDB.Languages, []string{"de", "en", "fr"}) {
		t.Errorf("tmdb languages = %v", d.TMDB.Languages)
	}
	if d.Score == nil || len(d.Checks) != 14 {
		t.Fatalf("score %v, %d checks", d.Score, len(d.Checks))
	}
	results := map[string]Result{}
	for _, c := range d.Checks {
		results[c.ID] = c.Result
	}
	if results["has_logo"] != Pass || results["has_tagline"] != Pass || results["title_in_target_lang"] != Pass {
		t.Errorf("results = %v", results)
	}

	// A show lists its seasons; a season points to its show.
	show, err := e.e.Detail(e.ctx, "201")
	if err != nil {
		t.Fatal(err)
	}
	if len(show.Seasons) != 1 || show.Seasons[0].RatingKey != "2011" || show.TMDB != nil || show.Link.Status != "pending" {
		t.Errorf("show = %+v", show)
	}
	season, _ := e.e.Detail(e.ctx, "2011")
	if season.Parent == nil || season.Parent.Title != "Dark" || len(season.Seasons) != 0 {
		t.Errorf("season = %+v", season)
	}
	// n/a results are reported for checks that don't apply.
	for _, c := range season.Checks {
		if c.ID == "has_logo" && c.Result != NA {
			t.Errorf("season has_logo = %s, want na", c.Result)
		}
	}

	if _, err := e.e.Detail(e.ctx, "nope"); !errors.Is(err, ErrItemNotFound) {
		t.Errorf("unknown item err = %v", err)
	}
}

// An item scanned before image URLs were stored has a logo (as the has_logo
// check says) that the proxy cannot serve yet.
func TestDetailLogoWithoutURL(t *testing.T) {
	e := newEnv(t)
	e.seed(t)
	if err := e.e.Recompute(e.ctx, nil); err != nil {
		t.Fatal(err)
	}
	d, err := e.e.Detail(e.ctx, "101")
	if err != nil {
		t.Fatal(err)
	}
	if !d.HasLogo || d.LogoPreview || e.results(t, "101")["has_logo"] != "pass" {
		t.Errorf("has_logo = %v, logo_preview = %v, check = %s", d.HasLogo, d.LogoPreview, e.results(t, "101")["has_logo"])
	}
}
