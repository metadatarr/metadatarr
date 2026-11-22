package checks

import (
	"errors"
	"reflect"
	"testing"

	"github.com/vince5678/metadatarr/internal/tmdb"
)

func (e *env) entityImages(t *testing.T, kind string, id int64, imgs []tmdb.Image) {
	t.Helper()
	e.exec(t, `INSERT INTO tmdb_entities (kind, tmdb_id, season_number, images, fetched_at) VALUES (?, ?, -1, ?, 'now')`,
		kind, id, js(imgs))
}

func lg(lang string, vote float64) tmdb.Image {
	return tmdb.Image{Type: "logo", FilePath: "/" + lang + ".png", Language: lang, Width: 500, Height: 200, Vote: vote}
}

// seedLogos: a French movie library where
//   - 301 has a Plex logo (excluded),
//   - 302 TMDB has fr + en logos       -> in_language
//   - 303 TMDB has a textless logo     -> in_language
//   - 304 TMDB has en/de logos only    -> other_language
//   - 305 linked, TMDB has no logo     -> none_on_tmdb
//   - 306 not linked                   -> not_linked
//
// and an English show library with one show whose TMDB logo is English.
func seedLogos(t *testing.T, e *env) {
	t.Helper()
	e.item(t, row{key: "301", lib: "1", typ: "movie", title: "Has Logo", images: []string{"clearLogo"}})
	e.item(t, row{key: "302", lib: "1", typ: "movie", title: "Amélie", images: []string{"coverPoster"}})
	e.item(t, row{key: "303", lib: "1", typ: "movie", title: "Blade Runner"})
	e.item(t, row{key: "304", lib: "1", typ: "movie", title: "Casablanca"})
	e.item(t, row{key: "305", lib: "1", typ: "collection", title: "Dune Collection"})
	e.item(t, row{key: "306", lib: "1", typ: "movie", title: "Eraserhead"})
	e.item(t, row{key: "401", lib: "2", typ: "show", title: "Fargo"})
	e.item(t, row{key: "4011", lib: "2", parent: "401", typ: "season", title: "Season 1"}) // seasons excluded
	for key, id := range map[string]int64{"301": 1, "302": 2, "303": 3, "304": 4} {
		e.link(t, key, "movie", id, -1, nil)
	}
	e.link(t, "305", "collection", 5, -1, nil)
	e.link(t, "401", "tv", 6, -1, nil)
	e.entityImages(t, "movie", 2, []tmdb.Image{lg("en", 9), {Type: "poster", FilePath: "/p.jpg"}, lg("fr", 5), lg("", 1)})
	e.entityImages(t, "movie", 3, []tmdb.Image{lg("", 4)})
	e.entityImages(t, "movie", 4, []tmdb.Image{lg("en", 3), lg("de", 8)})
	e.entityImages(t, "collection", 5, []tmdb.Image{{Type: "poster", FilePath: "/c.jpg"}})
	e.entityImages(t, "tv", 6, []tmdb.Image{lg("en", 2)})
}

func TestMissingLogosBuckets(t *testing.T) {
	e := newEnv(t)
	seedLogos(t, e)
	r, err := e.e.MissingLogos(e.ctx, LogoFilter{Library: "1"})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, it := range r.Items {
		got[it.RatingKey] = it.Bucket
	}
	want := map[string]string{"302": BucketInLanguage, "303": BucketInLanguage, "304": BucketOtherLanguage,
		"305": BucketNoneOnTMDB, "306": BucketNotLinked}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("buckets = %v, want %v", got, want)
	}
	if want := map[string]int{BucketInLanguage: 2, BucketOtherLanguage: 1, BucketNoneOnTMDB: 1, BucketNotLinked: 1}; !reflect.DeepEqual(r.Counts, want) {
		t.Errorf("counts = %v, want %v", r.Counts, want)
	}

	// Logos: French first, then textless, then other languages by votes; posters dropped.
	amelie := r.Items[0]
	if amelie.RatingKey != "302" || amelie.LogoCount != 3 || !amelie.HasPoster || amelie.TargetLanguage != "fr" {
		t.Fatalf("amelie = %+v", amelie)
	}
	var order []string
	for _, l := range amelie.Logos {
		order = append(order, l.Language)
	}
	if !reflect.DeepEqual(order, []string{"fr", "", "en"}) {
		t.Errorf("logo order = %q", order)
	}
	if amelie.Link.URL != "https://www.themoviedb.org/movie/2" {
		t.Errorf("url = %q", amelie.Link.URL)
	}

	// Per-library counts ignore the library filter.
	libs := map[string]LogoLibrary{}
	for _, l := range r.Libraries {
		libs[l.Key] = l
	}
	if libs["1"].Missing != 5 || libs["1"].Fixable != 3 || libs["2"].Missing != 1 || libs["2"].Fixable != 1 {
		t.Errorf("libraries = %+v", r.Libraries)
	}
}

func TestMissingLogosFilters(t *testing.T) {
	e := newEnv(t)
	seedLogos(t, e)
	keys := func(r LogoReport) []string {
		out := []string{}
		for _, it := range r.Items {
			out = append(out, it.RatingKey)
		}
		return out
	}
	tests := []struct {
		name  string
		f     LogoFilter
		want  []string
		total int
	}{
		{"all libraries", LogoFilter{}, []string{"302", "303", "304", "305", "306", "401"}, 6},
		{"fixable", LogoFilter{Bucket: BucketFixable}, []string{"302", "303", "304", "401"}, 4},
		{"other language", LogoFilter{Bucket: BucketOtherLanguage}, []string{"304"}, 1},
		{"show library: english logo is in its language", LogoFilter{Library: "2", Bucket: BucketInLanguage}, []string{"401"}, 1},
		{"type", LogoFilter{Type: "collection"}, []string{"305"}, 1},
		{"title query, accents ignored case", LogoFilter{Query: "AMÉLIE"}, []string{"302"}, 1},
		{"paging", LogoFilter{Limit: 2, Offset: 2}, []string{"304", "305"}, 6},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := e.e.MissingLogos(e.ctx, tt.f)
			if err != nil {
				t.Fatal(err)
			}
			if got := keys(r); !reflect.DeepEqual(got, tt.want) || r.Total != tt.total {
				t.Errorf("got %v (total %d), want %v (total %d)", got, r.Total, tt.want, tt.total)
			}
		})
	}
	for _, f := range []LogoFilter{{Bucket: "nope"}, {Type: "season"}} {
		if _, err := e.e.MissingLogos(e.ctx, f); !errors.Is(err, ErrInvalidFilter) {
			t.Errorf("MissingLogos(%+v) err = %v", f, err)
		}
	}
}

func TestMissingLogosFollowTargetLanguage(t *testing.T) {
	e := newEnv(t)
	seedLogos(t, e)
	if err := e.e.SetTargetLanguage(e.ctx, "1", "de"); err != nil {
		t.Fatal(err)
	}
	r, _ := e.e.MissingLogos(e.ctx, LogoFilter{Library: "1", Bucket: BucketInLanguage})
	// 302 (textless) and 303 (textless) still fit; 304 now has a German logo.
	got := map[string]bool{}
	for _, it := range r.Items {
		got[it.RatingKey] = true
	}
	if !got["304"] || !got["302"] || !got["303"] || r.Items[0].TargetLanguage != "de" {
		t.Errorf("in-language with target de = %+v", r.Items)
	}
}

func TestImagePath(t *testing.T) {
	e := newEnv(t)
	e.exec(t, `INSERT INTO items (rating_key, library_key, type, thumb, art, image_urls, scan_id, scanned_at) VALUES
		('9', '1', 'movie', '/thumb', '/art', '{"clearLogo":"/logo","coverPoster":"/poster"}', 1, 'now'),
		('8', '1', 'movie', '/thumb8', '', '{}', 1, 'now')`)
	tests := []struct {
		key, kind, want string
		err             error
	}{
		{"9", ImagePoster, "/poster", nil},
		{"9", ImageBackground, "/art", nil},
		{"9", ImageLogo, "/logo", nil},
		{"8", ImagePoster, "/thumb8", nil}, // scanned before image URLs were stored
		{"8", ImageBackground, "", ErrNoImage},
		{"8", ImageLogo, "", ErrNoImage},
		{"nope", ImagePoster, "", ErrItemNotFound},
		{"9", "banner", "", ErrInvalidFilter},
	}
	for _, tt := range tests {
		got, err := e.e.ImagePath(e.ctx, tt.key, tt.kind)
		if got != tt.want || !errors.Is(err, tt.err) {
			t.Errorf("ImagePath(%s, %s) = %q, %v; want %q, %v", tt.key, tt.kind, got, err, tt.want, tt.err)
		}
	}
}
