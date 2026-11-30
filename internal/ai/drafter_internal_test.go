package ai

import "testing"

func TestPlan(t *testing.T) {
	t.Parallel()
	cfg := Config{Models: map[string]string{CaseTranslate: "m/translate", CaseWeb: "m/web"}}
	src := []Source{{Lang: "de", Text: "Ein Hacker"}, {Lang: "en", Text: "A hacker"}, {Lang: "ja", Text: "ハッカー"}, {Lang: "fr", Text: ""}}
	tests := []struct {
		name      string
		sources   []Source
		original  string
		web       bool
		wantBasis string
		wantModel string
		wantLang  string
	}{
		{"original language first", src, "ja", true, BasisTranslation, "m/translate", "ja"},
		{"then English", src, "it", true, BasisTranslation, "m/translate", "en"},
		{"then by code", []Source{{Lang: "es", Text: "x"}, {Lang: "de", Text: "y"}}, "it", false, BasisTranslation, "m/translate", "de"},
		{"target language and empty texts are ignored", []Source{{Lang: "fr", Text: "déjà"}, {Lang: "en", Text: " "}}, "en", true, BasisWeb, "m/web", ""},
		{"web search", nil, "en", true, BasisWeb, "m/web", ""},
		{"metadata only: same model as translation", nil, "en", false, BasisMetadata, "m/translate", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := plan(cfg, Item{Sources: tt.sources, OriginalLanguage: tt.original, TargetLanguage: "fr"}, tt.web)
			if p.Basis != tt.wantBasis || p.Model != tt.wantModel || p.Source.Lang != tt.wantLang {
				t.Errorf("plan = %+v, want %s %s %s", p, tt.wantBasis, tt.wantModel, tt.wantLang)
			}
		})
	}
	cfg.Models[CaseDraft] = "m/draft"
	if p := plan(cfg, Item{TargetLanguage: "fr"}, false); p.Model != "m/draft" {
		t.Errorf("draft model = %q, want m/draft", p.Model)
	}
}

func TestClean(t *testing.T) {
	t.Parallel()
	tests := []struct{ in, field, want string }{
		{"  Un hacker découvre la vérité.  ", FieldSummary, "Un hacker découvre la vérité."},
		{`"Matrix"`, FieldTitle, "Matrix"},
		{"« Bienvenue dans le réel »", FieldTagline, "Bienvenue dans le réel"},
		{"Tagline: Le futur, c'est maintenant\nNote: translated", FieldTagline, "Le futur, c'est maintenant"},
		{"**Summary:** first line\nsecond line", FieldSummary, "first line\nsecond line"},
		{`""`, FieldTitle, `""`},
	}
	for _, tt := range tests {
		if got := clean(tt.in, tt.field); got != tt.want {
			t.Errorf("clean(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestModelFits(t *testing.T) {
	t.Parallel()
	text := Model{Architecture: Architecture{OutputModalities: []string{"text"}}}
	image := Model{Architecture: Architecture{OutputModalities: []string{"image"}}}
	unknown := Model{}
	for _, c := range []string{CaseTranslate, CaseWeb, CaseDraft} {
		if !text.Fits(c) || image.Fits(c) || !unknown.Fits(c) {
			t.Errorf("case %s: text %v image %v unknown %v", c, text.Fits(c), image.Fits(c), unknown.Fits(c))
		}
	}
	imageEdit := Model{Architecture: Architecture{InputModalities: []string{"text", "image"}, OutputModalities: []string{"image", "text"}}}
	if text.Fits(CaseLogo) || image.Fits(CaseLogo) || unknown.Fits(CaseLogo) || !imageEdit.Fits(CaseLogo) {
		t.Error("logo: only image-in/image-out models fit")
	}
	if text.Fits("nope") {
		t.Error("unknown case should fit nothing")
	}
}
