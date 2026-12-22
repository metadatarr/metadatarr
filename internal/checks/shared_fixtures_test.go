package checks

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/tmdb"
)

// sharedFixtures is testdata/shared/checks.json: the check and score cases
// every implementation of the checks runs (this one, the iOS app, ...), so
// that they give the same results (#77). A rule change updates this file.
const sharedFixtures = "testdata/shared/checks.json"

// fixtureCatalogEntry is the rule part of a catalog entry (names and
// descriptions are UI text, left out).
type fixtureCatalogEntry struct {
	ID             string     `json:"id"`
	AppliesTo      []string   `json:"applies_to"`
	DefaultEnabled bool       `json:"default_enabled"`
	DefaultWeight  int        `json:"default_weight"`
	Severity       string     `json:"severity,omitempty"`
	ImageKind      string     `json:"image_kind,omitempty"`
	DefaultMinSize *plex.Size `json:"default_min_size,omitempty"`
}

type fixtureInput struct {
	Type              string               `json:"type"`
	Title             string               `json:"title"`
	OriginalTitle     string               `json:"original_title"`
	Summary           string               `json:"summary"`
	Tagline           string               `json:"tagline"`
	Thumb             string               `json:"thumb"`
	Art               string               `json:"art"`
	Images            []string             `json:"images"`
	AudioLanguages    []string             `json:"audio_languages"`
	SubtitleLanguages []string             `json:"subtitle_languages"`
	TargetLanguage    string               `json:"target_language"`
	TargetRegion      string               `json:"target_region"`
	ImageSizes        map[string]plex.Size `json:"image_sizes"`
	MinSizes          map[string]plex.Size `json:"min_sizes"`
	Linked            bool                 `json:"linked"`
	Entity            string               `json:"entity"` // a key of entities
}

type fixtureEntity struct {
	OriginalTitle    string             `json:"original_title"`
	OriginalLanguage string             `json:"original_language"`
	Translations     []tmdb.Translation `json:"translations"`
}

type fixtureWeight struct {
	ID     string `json:"id"`
	Weight int    `json:"weight"`
}

type fixtures struct {
	Version  int                      `json:"version"`
	Catalog  []fixtureCatalogEntry    `json:"catalog"`
	Entities map[string]fixtureEntity `json:"entities"`
	Cases    []struct {
		Check string       `json:"check"`
		Name  string       `json:"name"`
		Input fixtureInput `json:"input"`
		Want  Result       `json:"want"`
	} `json:"cases"`
	Scores []struct {
		Name   string          `json:"name"`
		Input  fixtureInput    `json:"input"`
		Checks json.RawMessage `json:"checks"` // [{"id", "weight"}] (the enabled checks) or "defaults"
		Want   struct {
			Score   *float64          `json:"score"`
			Failed  int               `json:"failed"`
			Results map[string]Result `json:"results"`
		} `json:"want"`
	} `json:"scores"`
	NormLang     map[string]string `json:"norm_lang"`
	NormText     map[string]string `json:"norm_text"`
	GenericTitle map[string]bool   `json:"generic_title"`
}

func loadFixtures(t *testing.T) fixtures {
	t.Helper()
	raw, err := os.ReadFile(sharedFixtures)
	if err != nil {
		t.Fatal(err)
	}
	var f fixtures
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("%s: %v", sharedFixtures, err)
	}
	if f.Version != 1 {
		t.Fatalf("%s: version %d, want 1", sharedFixtures, f.Version)
	}
	return f
}

func (f fixtures) input(t *testing.T, in fixtureInput) Input {
	t.Helper()
	out := Input{
		Type: in.Type, Title: in.Title, OriginalTitle: in.OriginalTitle, Summary: in.Summary,
		Tagline: in.Tagline, Thumb: in.Thumb, Art: in.Art, Images: in.Images,
		AudioLanguages: in.AudioLanguages, SubtitleLanguages: in.SubtitleLanguages,
		TargetLanguage: in.TargetLanguage, TargetRegion: in.TargetRegion, ImageSizes: in.ImageSizes, MinSizes: in.MinSizes, Linked: in.Linked,
	}
	if in.Entity != "" {
		e, ok := f.Entities[in.Entity]
		if !ok {
			t.Fatalf("unknown entity %q", in.Entity)
		}
		out.Entity = &tmdb.Entity{OriginalTitle: e.OriginalTitle, OriginalLanguage: e.OriginalLanguage, Translations: e.Translations}
	}
	return out
}

func TestSharedFixtures(t *testing.T) {
	f := loadFixtures(t)

	t.Run("catalog", func(t *testing.T) {
		var want []fixtureCatalogEntry
		for _, c := range Catalog {
			want = append(want, fixtureCatalogEntry{c.ID, c.AppliesTo, c.DefaultEnabled, c.DefaultWeight,
				c.Severity, c.ImageKind, c.DefaultMinSize})
		}
		got, _ := json.Marshal(f.Catalog)
		exp, _ := json.Marshal(want)
		if string(got) != string(exp) {
			t.Errorf("%s catalog differs from checks.Catalog; it should be:\n%s", sharedFixtures, exp)
		}
	})

	t.Run("cases", func(t *testing.T) {
		covered := map[string]map[Result]bool{}
		for _, tc := range f.Cases {
			c, ok := ByID(tc.Check)
			if !ok {
				t.Errorf("case %q: unknown check %q", tc.Name, tc.Check)
				continue
			}
			if covered[c.ID] == nil {
				covered[c.ID] = map[Result]bool{}
			}
			covered[c.ID][tc.Want] = true
			if got := c.Evaluate(f.input(t, tc.Input)); got != tc.Want {
				t.Errorf("%s / %s = %s, want %s", tc.Check, tc.Name, got, tc.Want)
			}
		}
		// Every check has at least a passing and a failing case.
		for _, c := range Catalog {
			if !covered[c.ID][Pass] || !covered[c.ID][Fail] {
				t.Errorf("%s: %s needs at least one pass and one fail case", sharedFixtures, c.ID)
			}
		}
	})

	t.Run("scores", func(t *testing.T) {
		for _, sc := range f.Scores {
			var enabled []CheckView
			var weights []fixtureWeight
			if string(sc.Checks) == `"defaults"` {
				for _, c := range Catalog {
					if c.DefaultEnabled {
						enabled = append(enabled, CheckView{Check: c, Enabled: true, Weight: c.DefaultWeight})
					}
				}
			} else if err := json.Unmarshal(sc.Checks, &weights); err != nil {
				t.Fatalf("score %q: checks: %v", sc.Name, err)
			}
			for _, w := range weights {
				c, ok := ByID(w.ID)
				if !ok {
					t.Fatalf("score %q: unknown check %q", sc.Name, w.ID)
				}
				enabled = append(enabled, CheckView{Check: c, Enabled: true, Weight: w.Weight})
			}
			ev := evaluate("k", f.input(t, sc.Input), enabled)
			okScore := (ev.score == nil) == (sc.Want.Score == nil) && (ev.score == nil || *ev.score == *sc.Want.Score)
			okResults := len(ev.results) == len(sc.Want.Results)
			for id, r := range sc.Want.Results {
				okResults = okResults && ev.results[id] == r
			}
			if !okScore || !okResults || ev.failed != sc.Want.Failed {
				t.Errorf("score %q = %v (failed %d, results %v), want %v (failed %d, results %v)",
					sc.Name, fmtScore(ev.score), ev.failed, ev.results, fmtScore(sc.Want.Score), sc.Want.Failed, sc.Want.Results)
			}
		}
	})

	t.Run("normalisation", func(t *testing.T) {
		for in, want := range f.NormLang {
			if got := NormLang(in); got != want {
				t.Errorf("NormLang(%q) = %q, want %q", in, got, want)
			}
		}
		for in, want := range f.NormText {
			if got := normText(in); got != want {
				t.Errorf("normText(%q) = %q, want %q", in, got, want)
			}
		}
		for in, want := range f.GenericTitle {
			if got := tmdb.GenericTitle(in); got != want {
				t.Errorf("GenericTitle(%q) = %v, want %v", in, got, want)
			}
		}
	})
}

func fmtScore(s *float64) any {
	if s == nil {
		return "none"
	}
	return *s
}

// The fixtures name every catalog check type in applies_to.
func TestSharedFixturesTypes(t *testing.T) {
	f := loadFixtures(t)
	for _, tc := range f.Cases {
		if !slices.Contains(linkable, tc.Input.Type) {
			t.Errorf("case %q: unknown item type %q", tc.Name, tc.Input.Type)
		}
	}
}
