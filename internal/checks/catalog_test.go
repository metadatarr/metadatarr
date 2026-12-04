package checks

import (
	"slices"
	"testing"

	"github.com/metadatarr/metadatarr/internal/tmdb"
)

// The cases of each check, of the score and of the text and language
// normalisation are in testdata/shared/checks.json, shared with the other
// implementations of the checks (see shared_fixtures_test.go).

func TestNormLangs(t *testing.T) {
	tests := map[string][]string{
		`["fre","fr","fra","eng","zh-Hant","zh","und"]`: {"fr", "en", "zh"},
		`[]`: {},
		``:   {},
	}
	for in, want := range tests {
		if got := normLangs(in); !slices.Equal(got, want) {
			t.Errorf("normLangs(%s) = %v, want %v", in, got, want)
		}
	}
}

// matrix is TMDB's data for an English film with a French translation (the
// fixtures' "the_matrix").
var matrix = &tmdb.Entity{
	OriginalTitle: "The Matrix", OriginalLanguage: "en",
	Translations: []tmdb.Translation{
		{Language: "en", Title: "The Matrix", Overview: "A hacker learns the truth."},
		{Language: "fr", Title: "Matrix", Overview: "Un pirate découvre la vérité."},
		{Language: "de", Overview: "Ein Hacker erfährt die Wahrheit."}, // no German title
	},
}

func TestCatalogIsConsistent(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range Catalog {
		if seen[c.ID] {
			t.Errorf("duplicate check %q", c.ID)
		}
		seen[c.ID] = true
		if c.Name == "" || c.Description == "" || len(c.AppliesTo) == 0 || c.eval == nil {
			t.Errorf("incomplete check %+v", c)
		}
		if c.DefaultWeight < 0 || c.DefaultWeight > MaxWeight {
			t.Errorf("%s default weight %d out of range", c.ID, c.DefaultWeight)
		}
	}
}
