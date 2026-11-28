package tmdb_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/secret"
	"github.com/metadatarr/metadatarr/internal/store"
	"github.com/metadatarr/metadatarr/internal/tmdb"
	"github.com/metadatarr/metadatarr/internal/tmdb/tmdbtest"
)

const token = "tmdb-token"

type progress struct{ total, done atomic.Int64 }

func (p *progress) SetTotal(n int64) { p.total.Store(n) }
func (p *progress) Add(n int64)      { p.done.Add(n) }

type env struct {
	ctx  context.Context
	db   *sql.DB
	fake *tmdbtest.Fake
	l    *tmdb.Linker
	tok  secret.String
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), store.FileName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	e := &env{ctx: ctx, db: db, fake: tmdbtest.New(t, token), tok: token}
	e.l = tmdb.NewLinker(db, func(context.Context) (secret.String, error) { return e.tok, nil })
	e.l.NewClient = e.fake.Client
	if _, err := db.Exec(`INSERT INTO libraries (key, title, type) VALUES ('1', 'Films', 'movie'), ('2', 'Séries', 'show')`); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) item(t *testing.T, key, lib, typ, title string, year int, guids ...string) {
	t.Helper()
	gj, _ := json.Marshal(append([]string{}, guids...))
	if _, err := e.db.Exec(`INSERT INTO items (rating_key, library_key, type, title, year, guids, scan_id, scanned_at)
		VALUES (?, ?, ?, ?, ?, ?, 1, 'now')`, key, lib, typ, title, year, string(gj)); err != nil {
		t.Fatal(err)
	}
}

func (e *env) season(t *testing.T, key, show string, n int) {
	t.Helper()
	if _, err := e.db.Exec(`INSERT INTO items (rating_key, library_key, parent_key, type, season_index, scan_id, scanned_at)
		VALUES (?, '2', ?, 'season', ?, 1, 'now')`, key, show, n); err != nil {
		t.Fatal(err)
	}
}

func (e *env) link(t *testing.T) *progress {
	t.Helper()
	p := &progress{}
	if err := e.l.Link(e.ctx, []string{"1", "2"}, p); err != nil {
		t.Fatalf("Link: %v", err)
	}
	return p
}

func (e *env) get(t *testing.T, key string) tmdb.ItemView {
	t.Helper()
	v, err := e.l.Item(e.ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func logo(lang string) tmdb.Image {
	return tmdb.Image{Type: "logo", FilePath: "/logo-" + lang + ".png", Language: lang, Width: 500, Height: 200}
}

func TestLinkingStrategies(t *testing.T) {
	e := newEnv(t)
	e.fake.Add(tmdbtest.Entry{Kind: "movie", ID: 603, Title: "The Matrix", Year: 1999, Language: "en",
		Images:       []tmdb.Image{logo("en"), logo("fr"), {Type: "poster", FilePath: "/p.jpg"}},
		Translations: []tmdb.Translation{{Language: "fr", Region: "FR", Title: "Matrix", Overview: "Un pirate…"}}})
	e.fake.Add(tmdbtest.Entry{Kind: "movie", ID: 194, Title: "Amélie", Year: 2001})
	e.fake.Add(tmdbtest.Entry{Kind: "movie", ID: 1, Title: "Heat", Year: 1995})
	e.fake.Add(tmdbtest.Entry{Kind: "movie", ID: 2, Title: "Heat Wave", Year: 1995})
	e.fake.Add(tmdbtest.Entry{Kind: "tv", ID: 70523, Title: "Dark", Year: 2017})
	e.fake.Add(tmdbtest.Entry{Kind: "collection", ID: 2344, Title: "The Matrix Collection", Images: []tmdb.Image{logo("")}})
	e.fake.AddFind("tt0211915", "movie", 194)
	e.fake.AddFind("334824", "tv", 70523)
	e.fake.AddSeason(70523, 1, tmdb.Image{Type: "poster", FilePath: "/s1.jpg", Language: "en"})

	e.item(t, "101", "1", "movie", "The Matrix", 1999, "tmdb://603", "imdb://tt0133093") // guid
	e.item(t, "102", "1", "movie", "Amélie", 2001, "imdb://tt0211915")                   // find imdb
	e.item(t, "103", "1", "movie", "Heat", 1995)                                         // search -> suggested
	e.item(t, "104", "1", "movie", "Nothing Like This", 1990)                            // unmatched
	e.item(t, "900", "1", "collection", "The Matrix Collection", 0)                      // collection search
	e.item(t, "201", "2", "show", "Dark", 2017, "tvdb://334824")                         // find tvdb
	e.season(t, "2011", "201", 1)
	e.season(t, "2012", "201", 2) // not on TMDB

	p := e.link(t)
	if p.total.Load() != 8 || p.done.Load() != 8 {
		t.Errorf("progress = %d/%d, want 8/8", p.done.Load(), p.total.Load())
	}

	tests := []struct {
		key, status, source, kind string
		id                        int64
	}{
		{"101", "linked", "guid", "movie", 603},
		{"102", "linked", "find", "movie", 194},
		{"103", "suggested", "search", "movie", 0},
		{"104", "unmatched", "search", "", 0},
		{"900", "suggested", "search", "collection", 0},
		{"201", "linked", "find", "tv", 70523},
		{"2011", "linked", "parent", "season", 70523},
		{"2012", "unmatched", "parent", "", 0},
	}
	for _, tt := range tests {
		v := e.get(t, tt.key)
		if v.Link.Status != tt.status || v.Link.Source != tt.source || v.Link.Kind != tt.kind || v.Link.ID != tt.id {
			t.Errorf("%s link = %+v, want %s/%s/%s/%d", tt.key, v.Link, tt.status, tt.source, tt.kind, tt.id)
		}
	}

	if v := e.get(t, "101"); v.Link.URL != "https://www.themoviedb.org/movie/603" {
		t.Errorf("url = %q", v.Link.URL)
	}
	if v := e.get(t, "103"); len(v.Link.Candidates) != 2 || v.Link.Candidates[0].Year != 1995 {
		t.Errorf("candidates = %+v", v.Link.Candidates)
	}

	// The linked movie's images and translations are cached.
	var imgs, trs string
	if err := e.db.QueryRow(`SELECT images, translations FROM tmdb_entities WHERE kind = 'movie' AND tmdb_id = 603`).Scan(&imgs, &trs); err != nil {
		t.Fatal(err)
	}
	var images []tmdb.Image
	_ = json.Unmarshal([]byte(imgs), &images)
	langs := map[string]bool{}
	for _, im := range images {
		if im.Type == "logo" {
			langs[im.Language] = true
		}
	}
	if len(images) != 3 || !langs["en"] || !langs["fr"] {
		t.Errorf("cached images = %s", imgs)
	}
	if trs == "[]" {
		t.Error("translations not cached")
	}
	var n int
	_ = e.db.QueryRow(`SELECT COUNT(*) FROM tmdb_entities WHERE kind = 'season' AND tmdb_id = 70523 AND season_number = 1`).Scan(&n)
	if n != 1 {
		t.Error("season not cached")
	}
}

func TestManualLinkIsKeptAndCacheIsReused(t *testing.T) {
	e := newEnv(t)
	e.fake.Add(tmdbtest.Entry{Kind: "movie", ID: 1, Title: "Heat", Year: 1995})
	e.fake.Add(tmdbtest.Entry{Kind: "movie", ID: 2, Title: "Heat Wave", Year: 1995})
	e.item(t, "103", "1", "movie", "Heat", 1995)
	e.link(t)

	if _, err := e.l.SetManual(e.ctx, "103", 999); !errors.Is(err, tmdb.ErrNotFound) {
		t.Fatalf("manual link to unknown id: err = %v, want ErrNotFound", err)
	}
	v, err := e.l.SetManual(e.ctx, "103", 1)
	if err != nil {
		t.Fatal(err)
	}
	if v.Link.Status != "linked" || v.Link.Source != "manual" || v.Link.ID != 1 {
		t.Fatalf("manual = %+v", v.Link)
	}

	before := e.fake.Count("/3/movie/1")
	e.link(t)
	if v := e.get(t, "103"); v.Link.Source != "manual" || v.Link.ID != 1 {
		t.Errorf("manual link overwritten: %+v", v.Link)
	}
	if after := e.fake.Count("/3/movie/1"); after != before {
		t.Errorf("fresh cached entity fetched again (%d -> %d)", before, after)
	}

	if v, err := e.l.ClearLink(e.ctx, "103"); err != nil || v.Link.Status != tmdb.StatusPending {
		t.Fatalf("clear = %+v, %v", v.Link, err)
	}
	e.link(t)
	if v := e.get(t, "103"); v.Link.Status != "suggested" {
		t.Errorf("after clear + relink = %+v", v.Link)
	}
}

func TestDeletedTMDBIDBecomesUnmatched(t *testing.T) {
	e := newEnv(t)
	e.item(t, "101", "1", "movie", "Ghost", 2000, "tmdb://424242")
	e.link(t)
	if v := e.get(t, "101"); v.Link.Status != "unmatched" {
		t.Errorf("link = %+v", v.Link)
	}
}

func TestNoTokenAndBadToken(t *testing.T) {
	e := newEnv(t)
	e.item(t, "101", "1", "movie", "X", 2000)
	e.tok = ""
	if err := e.l.Link(e.ctx, []string{"1"}, &progress{}); !errors.Is(err, tmdb.ErrNoToken) {
		t.Errorf("no token: err = %v", err)
	}
	e.tok = "wrong"
	if err := e.l.Link(e.ctx, []string{"1"}, &progress{}); !errors.Is(err, tmdb.ErrUnauthorized) {
		t.Errorf("bad token: err = %v", err)
	}
	if err := e.fake.Client("wrong").Validate(e.ctx); !errors.Is(err, tmdb.ErrUnauthorized) {
		t.Errorf("Validate(bad) = %v", err)
	}
	if err := e.fake.Client(token).Validate(e.ctx); err != nil {
		t.Errorf("Validate(good) = %v", err)
	}
}

func TestRetriesOnRateLimit(t *testing.T) {
	e := newEnv(t)
	c := e.fake.Client(token)
	e.fake.RateLimitNext(3)
	if err := c.Validate(e.ctx); err != nil {
		t.Fatalf("after 3x 429: %v", err)
	}
	if n := e.fake.Count("/3/authentication"); n != 4 {
		t.Errorf("requests = %d, want 4", n)
	}
	e.fake.RateLimitNext(10)
	if err := c.Validate(e.ctx); err == nil {
		t.Error("expected failure after MaxAttempts")
	}
}

func TestThrottle(t *testing.T) {
	e := newEnv(t)
	c := e.fake.Client(token)
	c.Interval = 20 * time.Millisecond
	start := time.Now()
	for range 5 {
		if err := c.Validate(e.ctx); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 80*time.Millisecond {
		t.Errorf("5 requests took %s, throttle not applied", d)
	}
}

func TestSearchAndSeasonsNotLinkable(t *testing.T) {
	e := newEnv(t)
	e.fake.Add(tmdbtest.Entry{Kind: "tv", ID: 1, Title: "Dark", Year: 2017})
	e.item(t, "201", "2", "show", "Dark", 2017)
	e.season(t, "2011", "201", 1)
	res, err := e.l.Search(e.ctx, "201", "", 0)
	if err != nil || len(res) != 1 || res[0].ID != 1 {
		t.Fatalf("search = %+v, %v", res, err)
	}
	if _, err := e.l.SetManual(e.ctx, "2011", 1); !errors.Is(err, tmdb.ErrNotLinkable) {
		t.Errorf("manual on season err = %v", err)
	}
}

func TestTVDBID(t *testing.T) {
	e := newEnv(t)
	e.fake.Add(tmdbtest.Entry{Kind: "tv", ID: 1399, Title: "GoT", TVDBID: 121361})
	e.fake.Add(tmdbtest.Entry{Kind: "tv", ID: 2, Title: "No TVDB"})
	c := e.fake.Client(token)
	tests := []struct {
		id      int64
		want    string
		wantErr error
	}{
		{1399, "121361", nil},
		{2, "", nil},
		{3, "", tmdb.ErrNotFound},
	}
	for _, tt := range tests {
		got, err := c.TVDBID(e.ctx, tt.id)
		if got != tt.want || !errors.Is(err, tt.wantErr) {
			t.Errorf("TVDBID(%d) = %q, %v; want %q, %v", tt.id, got, err, tt.want, tt.wantErr)
		}
	}
}

func TestEpisodesLinkedThroughSeason(t *testing.T) {
	e := newEnv(t)
	if _, err := e.db.Exec(`UPDATE libraries SET language = 'fr-FR' WHERE key = '2'`); err != nil {
		t.Fatal(err)
	}
	e.fake.Add(tmdbtest.Entry{Kind: "tv", ID: 70523, Title: "Dark", Year: 2017, Language: "de"})
	e.fake.AddSeason(70523, 1)
	e.fake.AddEpisodes(70523, 1,
		tmdb.Episode{Number: 1, AirDate: "2017-12-01", Translations: []tmdb.Translation{
			{Language: "en", Title: "Secrets", Overview: "A boy vanishes."},
			{Language: "de", Title: "Geheimnisse", Overview: "Ein Junge verschwindet."},
			{Language: "fr", Title: "Secrets", Overview: "Un garçon disparaît."}}},
		tmdb.Episode{Number: 2, Translations: []tmdb.Translation{{Language: "en", Title: "Lies"}}}, // no fr/de: placeholders
	)
	e.item(t, "201", "2", "show", "Dark", 2017, "tmdb://70523")
	e.season(t, "2011", "201", 1)
	for key, n := range map[string]int{"20111": 1, "20112": 2, "20113": 3} {
		if _, err := e.db.Exec(`INSERT INTO items (rating_key, library_key, parent_key, type, season_index, episode_index,
			scan_id, scanned_at) VALUES (?, '2', '2011', 'episode', 1, ?, 1, 'now')`, key, n); err != nil {
			t.Fatal(err)
		}
	}
	p := e.link(t)
	if p.total.Load() != 5 || p.done.Load() != 5 {
		t.Errorf("progress = %d/%d, want 5/5", p.done.Load(), p.total.Load())
	}
	if v := e.get(t, "20112"); v.Link.Status != "linked" || v.Link.Kind != "episode" || v.Link.EpisodeNumber != 2 ||
		v.Link.URL != "https://www.themoviedb.org/tv/70523/season/1/episode/2" {
		t.Errorf("episode 2 link = %+v", v.Link)
	}
	if v := e.get(t, "20113"); v.Link.Status != "unmatched" {
		t.Errorf("episode 3 (not on TMDB) link = %+v", v.Link)
	}

	// The season caches its episodes in English, the library language (fr)
	// and the show's original language (de), without TMDB's placeholders.
	var raw string
	if err := e.db.QueryRow(`SELECT episodes FROM tmdb_entities WHERE kind = 'season' AND tmdb_id = 70523`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var eps []tmdb.Episode
	_ = json.Unmarshal([]byte(raw), &eps)
	if len(eps) != 2 || len(eps[0].Translations) != 3 || eps[0].AirDate != "2017-12-01" || len(eps[1].Translations) != 1 {
		t.Errorf("cached episodes = %s", raw)
	}
	if n := e.fake.Count("/3/tv/70523/season/1"); n != 3 {
		t.Errorf("season requests = %d, want 3 (en, de, fr)", n)
	}
}

func TestGenericTitle(t *testing.T) {
	for s, want := range map[string]bool{
		"Episode 5": true, "Épisode 12": true, "Ep. 05": true, "Folge 3": true, "7": true, "S01E05": true, "第5話": true,
		"Pilot": false, "Episode 5: The Return": false, "Chapter One: The Vanishing": false, "": false, "2001": true,
	} {
		if got := tmdb.GenericTitle(s); got != want {
			t.Errorf("GenericTitle(%q) = %v, want %v", s, got, want)
		}
	}
}

// Main characters (#20): movie credits and a show's aggregate credits, with
// notes dropped, duplicates removed and cached with the entity.
func TestCharacters(t *testing.T) {
	e := newEnv(t)
	e.fake.Add(tmdbtest.Entry{Kind: "movie", ID: 603, Title: "The Matrix", Characters: []string{"Neo", "Morpheus (voice)", "Neo", ""}})
	e.fake.Add(tmdbtest.Entry{Kind: "tv", ID: 70523, Title: "Dark", Characters: []string{"Jonas Kahnwald", "Martha Nielsen"}})
	c := e.fake.Client(token)
	for _, tt := range []struct {
		kind string
		id   int64
		want string
	}{{"movie", 603, "[Neo Morpheus]"}, {"tv", 70523, "[Jonas Kahnwald Martha Nielsen]"}} {
		ent, err := c.Fetch(e.ctx, tt.kind, tt.id, -1)
		if err != nil || fmt.Sprint(ent.Characters) != tt.want {
			t.Errorf("%s %d characters = %v, %v; want %s", tt.kind, tt.id, ent.Characters, err, tt.want)
		}
		l := e.l
		if err := l.SaveEntity(e.ctx, ent); err != nil {
			t.Fatal(err)
		}
		if got, err := l.Characters(e.ctx, tt.kind, tt.id); err != nil || fmt.Sprint(got) != tt.want {
			t.Errorf("cached %s %d = %v, %v", tt.kind, tt.id, got, err)
		}
	}
}
