package checks

import (
	"slices"
	"testing"

	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/tmdb"
)

func TestNormLang(t *testing.T) {
	tests := map[string]string{
		"fr": "fr", "FR": "fr", "fr-FR": "fr", "pt_BR": "pt", "fra": "fr", "fre": "fr", "eng": "en",
		"ger": "de", "deu": "de", "zh-Hant": "zh", "und": "", "": "", "xn": "", "klingon": "", "zzz": "",
	}
	for in, want := range tests {
		if got := NormLang(in); got != want {
			t.Errorf("NormLang(%q) = %q, want %q", in, got, want)
		}
	}
}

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

func TestNormText(t *testing.T) {
	tests := map[string]string{
		"The Matrix": "the matrix", "  Amélie!! ": "amélie", "Spider-Man: Far From Home": "spider man far from home",
		"": "", "…": "",
	}
	for in, want := range tests {
		if got := normText(in); got != want {
			t.Errorf("normText(%q) = %q, want %q", in, got, want)
		}
	}
}

func run(t *testing.T, id string, tests []struct {
	name string
	in   Input
	want Result
}) {
	t.Helper()
	c, ok := ByID(id)
	if !ok {
		t.Fatalf("check %q not in catalog", id)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := c.Evaluate(tt.in); got != tt.want {
				t.Errorf("%s(%+v) = %s, want %s", id, tt.in, got, tt.want)
			}
		})
	}
}

type cases = []struct {
	name string
	in   Input
	want Result
}

// matrix is TMDB's data for an English film with a French translation.
var matrix = &tmdb.Entity{
	OriginalTitle: "The Matrix", OriginalLanguage: "en",
	Translations: []tmdb.Translation{
		{Language: "en", Title: "The Matrix", Overview: "A hacker learns the truth."},
		{Language: "fr", Title: "Matrix", Overview: "Un pirate découvre la vérité."},
		{Language: "de", Overview: "Ein Hacker erfährt die Wahrheit."}, // no German title
	},
}

func TestTMDBLinked(t *testing.T) {
	run(t, "tmdb_linked", cases{
		{"linked", Input{Type: "movie", Linked: true}, Pass},
		{"not linked", Input{Type: "movie"}, Fail},
		{"season", Input{Type: "season", Linked: true}, Pass},
	})
}

func TestHasPoster(t *testing.T) {
	run(t, "has_poster", cases{
		{"image type", Input{Type: "movie", Images: []string{"coverPoster"}}, Pass},
		{"thumb only (older servers)", Input{Type: "season", Thumb: "/t"}, Pass},
		{"nothing", Input{Type: "collection", Images: []string{"background"}}, Fail},
	})
}

func TestHasBackground(t *testing.T) {
	run(t, "has_background", cases{
		{"image type", Input{Type: "show", Images: []string{"background"}}, Pass},
		{"art only", Input{Type: "movie", Art: "/a"}, Pass},
		{"nothing", Input{Type: "movie"}, Fail},
		{"season n/a", Input{Type: "season"}, NA},
	})
}

func TestHasLogo(t *testing.T) {
	run(t, "has_logo", cases{
		{"logo", Input{Type: "movie", Images: []string{"coverPoster", "clearLogo"}}, Pass},
		{"no logo", Input{Type: "show", Images: []string{"coverPoster"}}, Fail},
		{"collection without logo", Input{Type: "collection"}, Fail},
		{"season n/a", Input{Type: "season"}, NA},
	})
}

func TestHasSquareArt(t *testing.T) {
	run(t, "has_square_art", cases{
		{"square art", Input{Type: "movie", Images: []string{"background", "backgroundSquare"}}, Pass},
		{"background only", Input{Type: "show", Images: []string{"background"}}, Fail},
		{"collection without square art", Input{Type: "collection"}, Fail},
		{"season n/a", Input{Type: "season"}, NA},
	})
}

func TestResolution(t *testing.T) {
	sized := func(typ, kind string, w, h int) Input {
		return Input{Type: typ, ImageSizes: map[string]plex.Size{kind: {Width: w, Height: h}}}
	}
	run(t, "poster_resolution", cases{
		{"2000x3000", sized("movie", "poster", 2000, 3000), Pass},
		{"exactly the minimum", sized("movie", "poster", 1000, 1500), Pass},
		{"680x1000 is too small", sized("movie", "poster", 680, 1000), Fail},
		{"wide enough, too short", sized("show", "poster", 1000, 1400), Fail},
		{"season poster", sized("season", "poster", 500, 750), Fail},
		{"not measured", Input{Type: "movie", Images: []string{"coverPoster"}}, NA},
		{"zero size", sized("movie", "poster", 0, 0), NA},
		{"configured minimum", Input{Type: "movie", ImageSizes: map[string]plex.Size{"poster": {Width: 680, Height: 1000}},
			MinSizes: map[string]plex.Size{"poster": {Width: 600, Height: 900}}}, Pass},
	})
	run(t, "background_resolution", cases{
		{"4K", sized("movie", "background", 3840, 2160), Pass},
		{"720p", sized("collection", "background", 1280, 720), Fail},
		{"height ignored when 0", Input{Type: "movie", ImageSizes: map[string]plex.Size{"background": {Width: 1920, Height: 800}},
			MinSizes: map[string]plex.Size{"background": {Width: 1920}}}, Pass},
		{"season n/a", sized("season", "background", 100, 100), NA},
	})
	run(t, "logo_resolution", cases{
		{"HD logo", sized("show", "logo", 800, 310), Pass},
		{"SD logo", sized("movie", "logo", 400, 155), Fail},
		{"another image's size does not count", sized("movie", "poster", 400, 155), NA},
	})
}

func TestHasSummaryAndTagline(t *testing.T) {
	run(t, "has_summary", cases{
		{"summary", Input{Type: "movie", Summary: "A film."}, Pass},
		{"blank", Input{Type: "show", Summary: "  \n "}, Fail},
		{"season n/a", Input{Type: "season"}, NA},
	})
	run(t, "has_tagline", cases{
		{"tagline", Input{Type: "movie", Tagline: "Free your mind."}, Pass},
		{"missing", Input{Type: "movie"}, Fail},
		{"show n/a", Input{Type: "show"}, NA},
	})
}

func TestTitleInTargetLang(t *testing.T) {
	run(t, "title_in_target_lang", cases{
		{"french title in french library", Input{Type: "movie", Title: "Matrix", TargetLanguage: "fr", Entity: matrix}, Pass},
		{"english title in french library", Input{Type: "movie", Title: "The Matrix", TargetLanguage: "fr", Entity: matrix}, Fail},
		{"punctuation/case ignored", Input{Type: "movie", Title: "MATRIX!", TargetLanguage: "fr", Entity: matrix}, Pass},
		{"custom title passes", Input{Type: "movie", Title: "Matrix (Director's Cut)", TargetLanguage: "fr", Entity: matrix}, Pass},
		{"english library", Input{Type: "movie", Title: "The Matrix", TargetLanguage: "en", Entity: matrix}, Pass},
		{"french title in english (original-language) library", Input{Type: "movie", Title: "Matrix", TargetLanguage: "en", Entity: matrix}, Fail},
		{"no TMDB title in target language", Input{Type: "movie", Title: "The Matrix", TargetLanguage: "de", Entity: matrix}, NA},
		{"not linked", Input{Type: "movie", Title: "The Matrix", TargetLanguage: "fr"}, NA},
		{"no target language", Input{Type: "movie", Title: "The Matrix", Entity: matrix}, NA},
		{"season n/a", Input{Type: "season", Title: "Season 1", TargetLanguage: "fr", Entity: matrix}, NA},
	})
}

func TestSummaryInTargetLang(t *testing.T) {
	run(t, "summary_in_target_lang", cases{
		{"french summary", Input{Type: "movie", Summary: "Un pirate découvre la vérité.", TargetLanguage: "fr", Entity: matrix}, Pass},
		{"english summary in french library", Input{Type: "movie", Summary: "A hacker learns the truth.", TargetLanguage: "fr", Entity: matrix}, Fail},
		{"german summary in french library", Input{Type: "movie", Summary: "Ein Hacker erfährt die Wahrheit.", TargetLanguage: "fr", Entity: matrix}, Fail},
		{"custom summary passes", Input{Type: "movie", Summary: "Mon résumé.", TargetLanguage: "fr", Entity: matrix}, Pass},
		{"empty summary is has_summary's job", Input{Type: "movie", TargetLanguage: "fr", Entity: matrix}, NA},
		{"no TMDB summary in target", Input{Type: "movie", Summary: "A hacker learns the truth.", TargetLanguage: "it", Entity: matrix}, NA},
	})
}

func TestAudioAndSubtitleLanguages(t *testing.T) {
	run(t, "audio_target_lang", cases{
		{"has french audio", Input{Type: "movie", TargetLanguage: "fr", AudioLanguages: []string{"en", "fr"}}, Pass},
		{"english only", Input{Type: "movie", TargetLanguage: "fr", AudioLanguages: []string{"en"}}, Fail},
		{"audio unknown", Input{Type: "movie", TargetLanguage: "fr"}, NA},
		{"no target", Input{Type: "movie", AudioLanguages: []string{"en"}}, NA},
		{"show n/a (its episodes have the tracks)", Input{Type: "show", TargetLanguage: "fr", AudioLanguages: []string{"en"}}, NA},
		{"episode", Input{Type: "episode", TargetLanguage: "fr", AudioLanguages: []string{"en"}}, Fail},
	})
	run(t, "audio_original_lang", cases{
		{"original audio", Input{Type: "movie", AudioLanguages: []string{"fr", "en"}, Entity: matrix}, Pass},
		{"dubbed only", Input{Type: "movie", AudioLanguages: []string{"fr"}, Entity: matrix}, Fail},
		{"not linked", Input{Type: "movie", AudioLanguages: []string{"fr"}}, NA},
	})
	run(t, "subtitle_target_lang", cases{
		{"french subtitles", Input{Type: "movie", TargetLanguage: "fr", SubtitleLanguages: []string{"fr"}}, Pass},
		{"no subtitles", Input{Type: "movie", TargetLanguage: "fr"}, Fail},
		{"no target", Input{Type: "movie"}, NA},
	})
}

func TestEpisodeChecks(t *testing.T) {
	// An episode's entity holds the TMDB episode's translations.
	ep := &tmdb.Entity{Translations: []tmdb.Translation{
		{Language: "en", Title: "Secrets", Overview: "A boy vanishes."},
		{Language: "fr", Title: "Les Secrets", Overview: "Un garçon disparaît."},
	}}
	enOnly := &tmdb.Entity{Translations: []tmdb.Translation{{Language: "en", Title: "Secrets"}}}
	run(t, "has_thumb", cases{
		{"thumbnail", Input{Type: "episode", Thumb: "/library/metadata/1/thumb/1"}, Pass},
		{"none", Input{Type: "episode"}, Fail},
		{"movie n/a", Input{Type: "movie"}, NA},
	})
	run(t, "generic_title", cases{
		{"real title", Input{Type: "episode", Title: "Secrets", TargetLanguage: "fr"}, Pass},
		{"placeholder, TMDB has one", Input{Type: "episode", Title: "Épisode 1", TargetLanguage: "fr", Entity: ep}, Fail},
		{"placeholder, TMDB has none in target", Input{Type: "episode", Title: "Épisode 1", TargetLanguage: "fr", Entity: enOnly}, NA},
		{"placeholder, not linked", Input{Type: "episode", Title: "Episode 1", TargetLanguage: "en"}, NA},
		{"movie n/a", Input{Type: "movie", Title: "9"}, NA},
	})
	run(t, "title_in_target_lang", cases{
		{"english title in a french library", Input{Type: "episode", Title: "Secrets!", TargetLanguage: "fr", Entity: ep}, Fail},
		{"french title", Input{Type: "episode", Title: "Les secrets", TargetLanguage: "fr", Entity: ep}, Pass},
	})
	run(t, "summary_in_target_lang", cases{
		{"english summary", Input{Type: "episode", Summary: "A boy vanishes.", TargetLanguage: "fr", Entity: ep}, Fail},
	})
	run(t, "has_summary", cases{{"empty", Input{Type: "episode"}, Fail}})
	run(t, "tmdb_linked", cases{{"through its season", Input{Type: "episode", Linked: true}, Pass}})
	run(t, "has_poster", cases{{"episodes have thumbnails instead", Input{Type: "episode"}, NA}})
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

func TestEvaluateScore(t *testing.T) {
	enabled := []CheckView{
		{Check: mustCheck("tmdb_linked"), Enabled: true, Weight: 3},
		{Check: mustCheck("has_logo"), Enabled: true, Weight: 1},
		{Check: mustCheck("has_tagline"), Enabled: true, Weight: 2}, // n/a for shows
	}
	ev := evaluate("k", Input{Type: "show", Linked: true}, enabled)
	if ev.score == nil || *ev.score != 75 || ev.failed != 1 || len(ev.results) != 2 {
		t.Fatalf("show = %+v (score %v)", ev, ev.score)
	}
	ev = evaluate("k", Input{Type: "season"}, []CheckView{{Check: mustCheck("has_logo"), Enabled: true, Weight: 1}})
	if ev.score != nil {
		t.Errorf("no applicable check: score = %v, want nil", *ev.score)
	}
	ev = evaluate("k", Input{Type: "movie"}, []CheckView{{Check: mustCheck("has_logo"), Enabled: true, Weight: 0}})
	if ev.score != nil || ev.failed != 1 {
		t.Errorf("weight 0 only: %+v", ev)
	}
}

func mustCheck(id string) Check {
	c, ok := ByID(id)
	if !ok {
		panic(id)
	}
	return c
}
