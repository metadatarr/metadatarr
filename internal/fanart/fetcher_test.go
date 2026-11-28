package fanart_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/metadatarr/metadatarr/internal/fanart"
	"github.com/metadatarr/metadatarr/internal/fanart/fanarttest"
	"github.com/metadatarr/metadatarr/internal/secret"
	"github.com/metadatarr/metadatarr/internal/store"
)

type progress struct{ total, done atomic.Int64 }

func (p *progress) SetTotal(n int64) { p.total.Store(n) }
func (p *progress) Add(n int64)      { p.done.Add(n) }

type env struct {
	db   *sql.DB
	fake *fanarttest.Fake
	f    *fanart.Fetcher
	// tvdbCalls counts TMDB external-ID lookups.
	tvdbCalls atomic.Int64
}

func newEnv(t *testing.T, apiKey string) *env {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), store.FileName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	e := &env{db: db, fake: fanarttest.New(t, "key")}
	e.f = fanart.NewFetcher(db, func(context.Context) (secret.String, secret.String, error) {
		return secret.String(apiKey), "", nil
	})
	e.f.NewClient = e.fake.Client
	e.f.TVDB = func(context.Context) (fanart.TVDBFunc, error) {
		return func(_ context.Context, tmdbID int64) (string, error) {
			e.tvdbCalls.Add(1)
			if tmdbID == 1399 {
				return "121361", nil
			}
			return "", nil
		}, nil
	}
	e.exec(t, `INSERT INTO libraries (key, title, type) VALUES ('1', 'Films', 'movie'), ('2', 'Shows', 'show')`)
	return e
}

func (e *env) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := e.db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func (e *env) item(t *testing.T, key, lib, typ string, guids, images []string) {
	t.Helper()
	g, _ := json.Marshal(guids)
	im, _ := json.Marshal(images)
	e.exec(t, `INSERT INTO items (rating_key, library_key, type, title, guids, images, scan_id, scanned_at)
		VALUES (?, ?, ?, ?, ?, ?, 1, 'now')`, key, lib, typ, "Item "+key, string(g), string(im))
}

func (e *env) link(t *testing.T, key, kind string, id int64) {
	t.Helper()
	e.exec(t, `INSERT INTO tmdb_links (rating_key, status, source, tmdb_kind, tmdb_id, updated_at)
		VALUES (?, 'linked', 'guid', ?, ?, 'now')`, key, kind, id)
}

// links returns rating_key -> "kind/id".
func (e *env) links(t *testing.T) map[string]string {
	t.Helper()
	rows, err := e.db.Query(`SELECT rating_key, kind || '/' || fanart_id FROM fanart_links`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		_ = rows.Scan(&k, &v)
		out[k] = v
	}
	return out
}

func TestFetcherResolvesAndCaches(t *testing.T) {
	e := newEnv(t, "key")
	e.item(t, "1", "1", "movie", []string{"tmdb://550"}, nil)                                      // TMDB link
	e.item(t, "2", "1", "movie", []string{"imdb://tt0133093"}, nil)                                // IMDb GUID only
	e.item(t, "3", "1", "movie", []string{"tmdb://13"}, []string{"clearLogo", "backgroundSquare"}) // logo and square art: skipped
	e.item(t, "10", "1", "movie", []string{"tmdb://14"}, []string{"clearLogo"})                    // no square art
	e.item(t, "4", "1", "movie", nil, nil)                                                         // no ID at all
	e.item(t, "5", "2", "show", []string{"tvdb://81189", "tmdb://1396"}, nil)                      // TVDB GUID
	e.item(t, "6", "2", "show", []string{"tmdb://1399"}, nil)                                      // TVDB through TMDB
	e.item(t, "7", "1", "collection", nil, nil)                                                    // linked collection
	e.item(t, "9", "1", "collection", nil, nil)                                                    // not linked: skipped
	e.item(t, "8", "1", "movie", []string{"tmdb://404"}, nil)                                      // unknown on fanart.tv
	e.link(t, "1", "movie", 550)
	e.link(t, "6", "tv", 1399)
	e.link(t, "7", "collection", 263)
	e.fake.AddCollection("263", fanarttest.Logo{ID: "dk", Lang: "fr", HD: true})
	e.fake.AddMovie("550", fanarttest.Logo{ID: "a", Lang: "en", HD: true})
	e.fake.AddMovie("tt0133093", fanarttest.Logo{ID: "b", Lang: "fr"})
	e.fake.AddTV("81189", fanarttest.Logo{ID: "c"})
	e.fake.AddTV("121361", fanarttest.Logo{ID: "d", Lang: "de"})

	var p progress
	if err := e.f.Fetch(context.Background(), []string{"1", "2"}, &p); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"1": "movie/550", "2": "movie/tt0133093", "5": "tv/81189", "6": "tv/121361", "7": "collection/263", "8": "movie/404", "10": "movie/14"}
	if got := e.links(t); len(got) != len(want) {
		t.Errorf("links = %v, want %v", got, want)
	} else {
		for k, v := range want {
			if got[k] != v {
				t.Errorf("link %s = %q, want %q", k, got[k], v)
			}
		}
	}
	if p.total.Load() != 9 || p.done.Load() != 9 { // items 1, 2, 4, 5, 6, 7, 8, 9, 10
		t.Errorf("progress = %d/%d", p.done.Load(), p.total.Load())
	}
	var found int
	_ = e.db.QueryRow(`SELECT found FROM fanart_entities WHERE kind = 'movie' AND fanart_id = '404'`).Scan(&found)
	if found != 0 {
		t.Errorf("not found not cached as found = 0")
	}

	// Second fetch: everything is cached, and the TVDB ID resolved through
	// TMDB is reused.
	calls := e.tvdbCalls.Load()
	if err := e.f.Fetch(context.Background(), []string{"1", "2"}, &p); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/v3/movies/550", "/v3/movies/404", "/v3/tv/121361"} {
		if n := e.fake.Count(path); n != 1 {
			t.Errorf("%s requested %d times, want 1", path, n)
		}
	}
	if e.tvdbCalls.Load() != calls {
		t.Errorf("TVDB ID looked up again")
	}
}

func TestFetcherErrors(t *testing.T) {
	tests := []struct {
		name string
		key  string
		want error
	}{
		{"no key", "", fanart.ErrNoKey},
		{"rejected key", "wrong", fanart.ErrUnauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, tt.key)
			e.item(t, "1", "1", "movie", []string{"tmdb://550"}, nil)
			if err := e.f.Fetch(context.Background(), []string{"1"}, &progress{}); !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
		})
	}
}
