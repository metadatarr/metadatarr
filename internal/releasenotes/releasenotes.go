// Package releasenotes serves the GitHub release notes embedded in the binary.
//
// The release workflow writes releases.jsonl (one GitHub release object per
// line, from `gh api repos/{repo}/releases`) before the image is built, so
// the app never calls GitHub at runtime. Local builds embed an empty file.
package releasenotes

import (
	"bufio"
	"bytes"
	_ "embed"
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// RepoURL is the project's GitHub repository.
const RepoURL = "https://github.com/metadatarr/metadatarr"

//go:embed releases.jsonl
var embedded []byte

// Release is one published version, newest sections first as GitHub lists them.
type Release struct {
	Version  string    `json:"version"`
	Date     string    `json:"date"`
	URL      string    `json:"url"`
	Sections []Section `json:"sections"`
}

// Section groups changes of one kind ("Features", "Bug Fixes", ...).
type Section struct {
	Title   string   `json:"title"`
	Changes []Change `json:"changes"`
}

// Change is one bullet of the release notes.
type Change struct {
	Scope    string `json:"scope,omitempty"`
	Text     string `json:"text"`
	Breaking bool   `json:"breaking,omitempty"`
	Links    []Link `json:"links,omitempty"`
}

// Link is a reference attached to a change: a PR, a closed issue or a commit.
type Link struct {
	Label string `json:"label"`
	URL   string `json:"url"`
	Kind  string `json:"kind"` // "pr", "issue" or "commit"
}

type ghRelease struct {
	TagName     string `json:"tag_name"`
	HTMLURL     string `json:"html_url"`
	PublishedAt string `json:"published_at"`
	Body        string `json:"body"`
	Draft       bool   `json:"draft"`
	Prerelease  bool   `json:"prerelease"`
}

// All returns the embedded releases, newest first.
func All() []Release { return parseFile(embedded) }

// Between returns the releases newer than since and not newer than current,
// newest first. An empty or unparsable since means "everything up to current".
// A current that is not a version (a dev build) returns nothing.
func Between(all []Release, since, current string) []Release {
	cur, ok := parseVersion(current)
	if !ok {
		return []Release{}
	}
	from, hasFrom := parseVersion(since)
	out := []Release{}
	for _, r := range all {
		v, ok := parseVersion(r.Version)
		if !ok || compare(v, cur) > 0 || (hasFrom && compare(v, from) <= 0) {
			continue
		}
		out = append(out, r)
	}
	return out
}

func parseFile(data []byte) []Release {
	out := []Release{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var gr ghRelease
		if json.Unmarshal(line, &gr) != nil || gr.Draft || gr.Prerelease {
			continue
		}
		v := strings.TrimPrefix(gr.TagName, "v")
		if _, ok := parseVersion(v); !ok {
			continue
		}
		date := gr.PublishedAt
		if len(date) >= 10 {
			date = date[:10]
		}
		out = append(out, Release{Version: v, Date: date, URL: gr.HTMLURL, Sections: parseBody(gr.Body)})
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, _ := parseVersion(out[i].Version)
		b, _ := parseVersion(out[j].Version)
		return compare(a, b) > 0
	})
	return out
}

var (
	// [label](url)
	mdLink = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)\)`)
	// trailing "([#60](url))", "([ee835e2](url))" and ", closes [#59](url) [#58](url)"
	refGroup = regexp.MustCompile(`\s*\(\[[^\]]+\]\([^)\s]+\)\)`)
	closes   = regexp.MustCompile(`(?i),?\s*closes\s+((?:\[[^\]]+\]\([^)\s]+\)[\s,]*)+)$`)
	scopeRe  = regexp.MustCompile(`^\*\*([^*]+?):\*\*\s*`)
	shaRe    = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
)

// parseBody turns conventional-changelog markdown into sections. The "## "
// version heading is skipped: the release carries its own version and date.
func parseBody(body string) []Section {
	sections := []Section{}
	var cur *Section
	for _, raw := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case strings.HasPrefix(line, "### "):
			sections = append(sections, Section{Title: strings.TrimSpace(strings.TrimPrefix(line, "### ")), Changes: []Change{}})
			cur = &sections[len(sections)-1]
		case strings.HasPrefix(line, "* ") || strings.HasPrefix(line, "- "):
			if cur == nil {
				sections = append(sections, Section{Title: "Changes", Changes: []Change{}})
				cur = &sections[len(sections)-1]
			}
			cur.Changes = append(cur.Changes, parseChange(line[2:], strings.Contains(strings.ToLower(cur.Title), "breaking")))
		}
	}
	// Drop empty sections (a heading with no bullets).
	out := sections[:0]
	for _, s := range sections {
		if len(s.Changes) > 0 {
			out = append(out, s)
		}
	}
	return out
}

func parseChange(s string, breaking bool) Change {
	c := Change{Breaking: breaking}
	if m := closes.FindStringSubmatch(s); m != nil {
		s = strings.TrimSpace(s[:len(s)-len(m[0])])
		for _, l := range mdLink.FindAllStringSubmatch(m[1], -1) {
			c.Links = append(c.Links, Link{Label: l[1], URL: l[2], Kind: "issue"})
		}
	}
	// Peel the trailing "([x](url))" groups: the PR then the commit.
	var refs []Link
	for {
		loc := refGroup.FindAllStringIndex(s, -1)
		if len(loc) == 0 || loc[len(loc)-1][1] != len(s) {
			break
		}
		last := loc[len(loc)-1]
		l := mdLink.FindStringSubmatch(s[last[0]:last[1]])
		kind := "pr"
		if shaRe.MatchString(l[1]) {
			kind = "commit"
		}
		refs = append([]Link{{Label: l[1], URL: l[2], Kind: kind}}, refs...)
		s = strings.TrimSpace(s[:last[0]])
	}
	// Changelogs often repeat an issue, or list the PR again under "closes".
	seen := map[string]bool{}
	links := []Link{}
	for _, l := range append(refs, c.Links...) {
		if !seen[l.Label] {
			seen[l.Label] = true
			links = append(links, l)
		}
	}
	if len(links) > 0 {
		c.Links = links
	} else {
		c.Links = nil
	}
	if m := scopeRe.FindStringSubmatch(s); m != nil {
		c.Scope = m[1]
		s = s[len(m[0]):]
	}
	// Any remaining inline link keeps only its text; markdown emphasis is dropped.
	s = mdLink.ReplaceAllString(s, "$1")
	s = strings.NewReplacer("**", "", "`", "").Replace(s)
	c.Text = strings.TrimSpace(s)
	return c
}

type semver [3]int

func parseVersion(s string) (semver, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return semver{}, false
	}
	var v semver
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return semver{}, false
		}
		v[i] = n
	}
	return v, true
}

func compare(a, b semver) int {
	for i := range a {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}
