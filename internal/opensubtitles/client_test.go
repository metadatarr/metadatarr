package opensubtitles_test

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/opensubtitles"
	"github.com/metadatarr/metadatarr/internal/opensubtitles/opensubtitlestest"
	"github.com/metadatarr/metadatarr/internal/store/storetest"
)

func TestHash(t *testing.T) {
	words := func(ws ...uint64) []byte {
		b := make([]byte, opensubtitles.HashChunk)
		for i, w := range ws {
			binary.LittleEndian.PutUint64(b[i*8:], w)
		}
		return b
	}
	for _, tc := range []struct {
		name       string
		size       int64
		head, tail []byte
		want       string
	}{
		{"zeros", 1 << 20, words(), words(), "0000000000100000"},
		{"words add up", 200000, words(1, 2), words(3), fmt.Sprintf("%016x", 200000+6)},
		{"wraps at 2^64", 0, words(^uint64(0)), words(2), "0000000000000001"},
	} {
		if got := opensubtitles.Hash(tc.size, tc.head, tc.tail); got != tc.want {
			t.Errorf("%s: Hash = %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestQueryValues(t *testing.T) {
	for _, tc := range []struct {
		q    opensubtitles.Query
		want string
	}{
		{opensubtitles.Query{MovieHash: "8E245D9679D31E12", IMDbID: "tt0133093", TMDBID: "603", Language: "fr", Text: "ignored"},
			"imdb_id=133093&languages=fr&moviehash=8e245d9679d31e12&tmdb_id=603"},
		{opensubtitles.Query{Language: "fr", Text: "The Matrix"}, "languages=fr&query=the+matrix"},
		{opensubtitles.Query{Language: "fr", Text: "Law and the City", Season: 1, Episode: 6},
			"episode_number=6&languages=fr&query=law+and+the+city&season_number=1"},
		{opensubtitles.Query{ParentIMDbID: "tt9335498", ParentTMDBID: "85937", Season: 4, Episode: 1, Language: "fr", Text: "ignored"},
			"episode_number=1&languages=fr&parent_imdb_id=9335498&parent_tmdb_id=85937&season_number=4"},
	} {
		if got := tc.q.Values().Encode(); got != tc.want {
			t.Errorf("Values(%+v) = %s, want %s", tc.q, got, tc.want)
		}
	}
}

var cfg = opensubtitles.Config{APIKey: "os-key", Username: "neo", Password: "zion"}

func seed(f *opensubtitlestest.Fake) {
	f.Add(opensubtitlestest.Sub{FileID: 1, FileName: "matrix.fr.srt", Release: "The.Matrix.1999.1080p.BluRay", Language: "fr",
		Downloads: 900, FPS: 23.976, MovieHash: "00000000000a0000", IMDbID: "133093", Text: "1\n00:00:01,000 --> 00:00:02,000\nSalut\n"},
		opensubtitlestest.Sub{FileID: 2, FileName: "other.srt", Release: "The.Matrix.DVDRip", Language: "fr", Downloads: 50, IMDbID: "133093"},
		opensubtitlestest.Sub{FileID: 3, Release: "The.Matrix", Language: "en", IMDbID: "133093"})
}

func TestClientSearchDownloadQuota(t *testing.T) {
	f := opensubtitlestest.New(t, "os-key", "neo", "zion")
	seed(f)
	c := f.Client(cfg)
	ctx := context.Background()

	subs, err := c.Search(ctx, opensubtitles.Query{MovieHash: "00000000000a0000", IMDbID: "tt0133093", Language: "fr"})
	if err != nil || len(subs) != 2 || !subs[0].HashMatch || subs[1].HashMatch || subs[0].FPS != 23.976 || subs[0].Downloads != 900 {
		t.Fatalf("Search = %+v, %v", subs, err)
	}
	q, err := c.Quota(ctx)
	if err != nil || q.Remaining != 20 || q.Allowed != 20 {
		t.Fatalf("Quota = %+v, %v", q, err)
	}
	data, name, left, err := c.Download(ctx, 1)
	if err != nil || name != "matrix.fr.srt" || left != 19 || !strings.Contains(string(data), "Salut") {
		t.Fatalf("Download = %q %q %d %v", data, name, left, err)
	}
	logins := 0
	for _, r := range f.RequestsSoFar() {
		if strings.HasPrefix(r, "POST /login") {
			logins++
		}
	}
	if logins != 1 {
		t.Errorf("logins = %d, want 1 (token reused):\n%v", logins, f.RequestsSoFar())
	}

	f.Remaining = 0
	if _, _, _, err := c.Download(ctx, 1); !errors.Is(err, opensubtitles.ErrQuota) {
		t.Errorf("Download over quota = %v", err)
	}
	if _, err := f.Client(opensubtitles.Config{APIKey: "wrong"}).Search(ctx, opensubtitles.Query{Language: "fr"}); !errors.Is(err, opensubtitles.ErrUnauthorized) {
		t.Errorf("bad key = %v", err)
	}
	if _, err := f.Client(opensubtitles.Config{}).Search(ctx, opensubtitles.Query{}); !errors.Is(err, opensubtitles.ErrNoKey) {
		t.Errorf("no key = %v", err)
	}
	if q, err := f.Client(opensubtitles.Config{APIKey: "os-key"}).Quota(ctx); q != nil || err != nil {
		t.Errorf("quota without login = %+v, %v", q, err)
	}
}

func TestClientRetriesAndThrottles(t *testing.T) {
	f := opensubtitlestest.New(t, "os-key", "", "")
	seed(f)
	c := f.Client(opensubtitles.Config{APIKey: "os-key"})
	f.Fail429 = 2
	if subs, err := c.Search(context.Background(), opensubtitles.Query{IMDbID: "133093"}); err != nil || len(subs) != 3 {
		t.Fatalf("Search after 429s = %d, %v", len(subs), err)
	}
	if n := len(f.RequestsSoFar()); n != 3 {
		t.Errorf("requests = %d, want 3 (2 retried)", n)
	}
	f.Fail429 = 10
	if _, err := c.Search(context.Background(), opensubtitles.Query{IMDbID: "133093"}); err == nil || !strings.Contains(err.Error(), "429") {
		t.Errorf("Search past MaxAttempts = %v", err)
	}

	f.Fail429 = 0
	c.Interval = 40 * time.Millisecond
	start := time.Now()
	for range 3 {
		if _, err := c.Search(context.Background(), opensubtitles.Query{IMDbID: "133093"}); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 80*time.Millisecond {
		t.Errorf("3 throttled requests took %v, want ≥ 80ms", d)
	}
}

func TestServiceCachesSearches(t *testing.T) {
	db := storetest.Open(t)
	f := opensubtitlestest.New(t, "os-key", "neo", "zion")
	seed(f)
	key := cfg
	svc := opensubtitles.NewService(db, func(context.Context) (opensubtitles.Config, error) { return key, nil }, "test")
	svc.NewClient = f.Client
	ctx := context.Background()
	c, err := svc.Client(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := svc.Client(ctx); again != c {
		t.Error("Client not reused for the same settings")
	}
	q := opensubtitles.Query{IMDbID: "133093", Language: "fr"}
	for range 2 {
		if subs, err := svc.Search(ctx, c, q); err != nil || len(subs) != 2 {
			t.Fatalf("Search = %d, %v", len(subs), err)
		}
	}
	if n := len(f.RequestsSoFar()); n != 1 {
		t.Errorf("API requests = %d, want 1 (second search cached)", n)
	}
	svc.MaxAge = 0
	if _, err := svc.Search(ctx, c, q); err != nil || len(f.RequestsSoFar()) != 2 {
		t.Errorf("stale cache not refreshed: %v, %d requests", err, len(f.RequestsSoFar()))
	}
	key = opensubtitles.Config{}
	if _, err := svc.Client(ctx); !errors.Is(err, opensubtitles.ErrNoKey) {
		t.Errorf("Client without key = %v", err)
	}
}
