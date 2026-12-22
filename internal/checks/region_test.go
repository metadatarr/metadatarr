package checks

import (
	"testing"

	"github.com/metadatarr/metadatarr/internal/tmdb"
)

func TestTargetOf(t *testing.T) {
	for _, c := range []struct{ override, library, lang, region string }{
		{"", "fr-FR", "fr", "FR"},
		{"fr", "fr-CA", "fr", "CA"},
		{"en", "fr-FR", "en", ""},
		{"", "fr", "fr", ""},
		{"", "es-419", "es", ""},
		{"", "", "", ""},
	} {
		if lang, region := targetOf(c.override, c.library); lang != c.lang || region != c.region {
			t.Errorf("targetOf(%q, %q) = %q, %q, want %q, %q", c.override, c.library, lang, region, c.lang, c.region)
		}
	}
}

// The fix the item page offers ("Use it") is the library's region's text, and
// the original title of a work in the library's language.
func TestTMDBSideTarget(t *testing.T) {
	regions := []tmdb.Translation{{Language: "fr", Region: "CA", Title: "Le port perdu"}, {Language: "fr", Region: "FR", Overview: "Un port."}}
	english := []tmdb.Translation{{Language: "en", Title: "The Tide"}}
	for _, c := range []struct {
		name, kind, original, origLang, region string
		trs                                    []tmdb.Translation
		none                                   bool
		title, overview                        string
	}{
		{"library's region", "movie", "Lost Harbour", "en", "FR", regions, false, "", "Un port."},
		{"other region", "movie", "Lost Harbour", "en", "CA", regions, false, "Le port perdu", ""},
		{"region unknown", "movie", "Lost Harbour", "en", "", regions, false, "Le port perdu", ""},
		{"french film", "movie", "La marée", "fr", "FR", english, false, "La marée", ""},
		{"no french text", "movie", "The Tide", "en", "FR", english, true, "", ""},
		{"collection", "collection", "La marée - Saga", "", "FR", regions, false, "La marée - Saga", "Un port."},
	} {
		t.Run(c.name, func(t *testing.T) {
			link := tmdb.LinkView{}
			link.Kind = c.kind
			got := tmdbSide(&link, "", c.original, c.origLang, 0, "[]", js(c.trs), "", "fr", c.region).Target
			if (got == nil) != c.none || got != nil && (got.Title != c.title || got.Overview != c.overview) {
				t.Errorf("target = %+v", got)
			}
		})
	}
}
