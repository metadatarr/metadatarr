package releasenotes

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const body0140 = "## [0.14.0](https://github.com/metadatarr/metadatarr/compare/v0.13.1...v0.14.0) (2026-11-22)\n\n" +
	"### Features\n\n" +
	"* **checks:** warn about low-resolution artwork ([#60](https://github.com/metadatarr/metadatarr/issues/60)) ([ee835e2](https://github.com/metadatarr/metadatarr/commit/ee835e2fc71e)), closes [#59](https://github.com/metadatarr/metadatarr/issues/59)\n\n" +
	"### Bug Fixes\n\n" +
	"* look up fanart.tv logos for collections ([#56](https://github.com/metadatarr/metadatarr/issues/56)) ([d75f1c0](https://github.com/metadatarr/metadatarr/commit/d75f1c0))\n"

func TestParseChange(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want Change
	}{
		{
			name: "scope, PR, commit and closes",
			in:   "**ui:** open items on their full page ([#63](u/63)) ([6955109](u/c)), closes [#62](u/62) [#61](u/61) [#62](u/62) [#63](u/63)",
			want: Change{Scope: "ui", Text: "open items on their full page", Links: []Link{
				{"#63", "u/63", "pr"}, {"6955109", "u/c", "commit"}, {"#62", "u/62", "issue"}, {"#61", "u/61", "issue"},
			}},
		},
		{
			name: "no scope, commit only",
			in:   "bump deps ([abcdef1](u/c))",
			want: Change{Text: "bump deps", Links: []Link{{"abcdef1", "u/c", "commit"}}},
		},
		{
			name: "plain text with inline markdown",
			in:   "support `TMDB_TOKEN` and [docs](u/d)",
			want: Change{Text: "support TMDB_TOKEN and docs"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseChange(tt.in, false); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("parseChange() =\n%+v\nwant\n%+v", got, tt.want)
			}
		})
	}
}

func TestParseBody(t *testing.T) {
	got := parseBody(body0140)
	if len(got) != 2 || got[0].Title != "Features" || got[1].Title != "Bug Fixes" {
		t.Fatalf("sections = %+v", got)
	}
	if c := got[0].Changes[0]; c.Scope != "checks" || c.Text != "warn about low-resolution artwork" || len(c.Links) != 3 {
		t.Errorf("feature = %+v", c)
	}
	if c := got[1].Changes[0]; c.Scope != "" || c.Text != "look up fanart.tv logos for collections" {
		t.Errorf("fix = %+v", c)
	}
	breaking := parseBody("### ⚠ BREAKING CHANGES\n\n* settings moved\n### Empty\n")
	if len(breaking) != 1 || !breaking[0].Changes[0].Breaking {
		t.Errorf("breaking = %+v", breaking)
	}
}

func line(t *testing.T, r ghRelease) string {
	t.Helper()
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestParseFileAndBetween(t *testing.T) {
	data := strings.Join([]string{
		line(t, ghRelease{TagName: "v0.13.0", PublishedAt: "2026-11-21T10:00:00Z", Body: "### Features\n* a"}),
		line(t, ghRelease{TagName: "v0.14.0", HTMLURL: "u/0.14.0", PublishedAt: "2026-11-22T20:38:29Z", Body: body0140}),
		"",
		"not json",
		line(t, ghRelease{TagName: "v0.15.0", Draft: true}),
		line(t, ghRelease{TagName: "v0.9.0", Body: "### Bug Fixes\n* b"}),
		line(t, ghRelease{TagName: "v0.13.1", Body: "### Bug Fixes\n* c"}),
	}, "\n")
	all := parseFile([]byte(data))
	versions := func(rs []Release) []string {
		out := []string{}
		for _, r := range rs {
			out = append(out, r.Version)
		}
		return out
	}
	if got := versions(all); !reflect.DeepEqual(got, []string{"0.14.0", "0.13.1", "0.13.0", "0.9.0"}) {
		t.Fatalf("all = %v", got)
	}
	if all[0].Date != "2026-11-22" || all[0].URL != "u/0.14.0" {
		t.Errorf("release = %+v", all[0])
	}

	tests := []struct {
		since, current string
		want           []string
	}{
		{"0.13.0", "0.14.0", []string{"0.14.0", "0.13.1"}},
		{"v0.13.1", "0.14.0", []string{"0.14.0"}},
		{"0.14.0", "0.14.0", []string{}},
		{"", "0.13.1", []string{"0.13.1", "0.13.0", "0.9.0"}},
		{"garbage", "0.13.0", []string{"0.13.0", "0.9.0"}},
		{"0.13.0", "dev", []string{}},
		{"0.10.0", "0.13.0-rc.1", []string{"0.13.0"}},
	}
	for _, tt := range tests {
		if got := versions(Between(all, tt.since, tt.current)); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("Between(%q, %q) = %v, want %v", tt.since, tt.current, got, tt.want)
		}
	}
}

func TestEmbeddedFileParses(t *testing.T) {
	if All() == nil {
		t.Fatal("All() returned nil")
	}
}
