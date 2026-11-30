package scanner

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/fanart"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/plex/plextest"
	"github.com/metadatarr/metadatarr/internal/store/storetest"
	"github.com/metadatarr/metadatarr/internal/tmdb"
)

type env struct {
	ctx context.Context
	db  *sql.DB
	pms *plextest.PMS
	m   *Manager
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	db := storetest.Open(t)
	pms := plextest.NewPMS(t, "machine-1", "stok")
	m, err := NewManager(ctx, db, func(context.Context) (*plex.PMS, error) {
		return plex.NewPMS(pms.URL, "stok", "client"), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	m.PageSize = 2 // force pagination in tests
	return &env{ctx: ctx, db: db, pms: pms, m: m}
}

func movie(key, title string, opts ...func(*plex.Metadata)) plex.Metadata {
	m := plex.Metadata{RatingKey: key, Type: "movie", Title: title, Year: 1999}
	for _, o := range opts {
		o(&m)
	}
	return m
}

func withImages(types ...string) func(*plex.Metadata) {
	return func(m *plex.Metadata) {
		for _, t := range types {
			m.Image = append(m.Image, plex.Image{Type: t, URL: "/x/" + t})
		}
	}
}

func withGuids(ids ...string) func(*plex.Metadata) {
	return func(m *plex.Metadata) {
		for _, id := range ids {
			m.Guids = append(m.Guids, plex.GUID{ID: id})
		}
	}
}

func withStreams(streams ...plex.Stream) func(*plex.Metadata) {
	return func(m *plex.Metadata) {
		m.Media = []plex.Media{{Part: []plex.Part{{Stream: streams}}}}
	}
}

// seed builds a movie library (3 movies, 1 collection) and a show library
// (1 show with 2 seasons).
func (e *env) seed() {
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.AddSection(plex.Section{Key: "2", Type: "show", Title: "Séries", Language: "en-US"})
	e.pms.AddSection(plex.Section{Key: "3", Type: "artist", Title: "Music"})
	e.pms.SetItems("1",
		movie("101", "The Matrix",
			withImages("coverPoster", "background", "clearLogo"),
			withGuids("tmdb://603", "imdb://tt0133093"),
			withStreams(
				plex.Stream{StreamType: 1},
				plex.Stream{StreamType: 2, LanguageTag: "en", LanguageCode: "eng"},
				plex.Stream{StreamType: 2, LanguageTag: "fr", LanguageCode: "fra"},
				plex.Stream{StreamType: 3, LanguageCode: "fra"}, // no tag: falls back to code
			)),
		movie("102", "Amélie", withImages("coverPoster"), withGuids("tmdb://194")),
		movie("103", "No Metadata"),
	)
	e.pms.SetCollections("1", plex.Metadata{RatingKey: "900", Type: "collection", Title: "Matrix Collection",
		Image: []plex.Image{{Type: "coverPoster"}}})
	e.pms.SetItems("2", plex.Metadata{RatingKey: "201", Type: "show", Title: "Dark",
		Guids: []plex.GUID{{ID: "tmdb://70523"}}, Image: []plex.Image{{Type: "clearLogo"}}})
	e.pms.SetChildren("201",
		plex.Metadata{RatingKey: "2011", Type: "season", Title: "Season 1", Index: 1, Thumb: "/s1"},
		plex.Metadata{RatingKey: "2012", Type: "season", Title: "Season 2", Index: 2},
	)
}

func (e *env) wait(t *testing.T, id int64) Scan {
	t.Helper()
	// Only catches a hung scan: shared CI runners with -race and coverage ran
	// TestLargeLibrary in over 60 s.
	deadline := time.Now().Add(5 * time.Minute)
	for time.Now().Before(deadline) {
		s, err := e.m.Get(e.ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if s.Status != StatusRunning {
			return s
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("scan did not finish")
	return Scan{}
}

func (e *env) scanAndWait(t *testing.T, libraryKey string) Scan {
	t.Helper()
	s, err := e.m.Start(e.ctx, libraryKey)
	if err != nil {
		t.Fatal(err)
	}
	return e.wait(t, s.ID)
}

func (e *env) jsonCol(t *testing.T, ratingKey, col string) []string {
	t.Helper()
	var raw string
	if err := e.db.QueryRowContext(e.ctx, `SELECT `+col+` FROM items WHERE rating_key = ?`, ratingKey).Scan(&raw); err != nil {
		t.Fatalf("%s.%s: %v", ratingKey, col, err)
	}
	var out []string
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

func (e *env) count(t *testing.T, where string, args ...any) int {
	t.Helper()
	var n int
	if err := e.db.QueryRowContext(e.ctx, `SELECT COUNT(*) FROM items WHERE `+where, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestFullScan(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.seed()
	s := e.scanAndWait(t, "")
	if s.Status != StatusCompleted || s.Error != "" {
		t.Fatalf("scan = %+v", s)
	}
	// 3 movies + 1 collection + 1 show (seasons are not counted in progress).
	if s.Total != 5 || s.Done != 5 {
		t.Errorf("progress = %d/%d, want 5/5", s.Done, s.Total)
	}

	if got := e.jsonCol(t, "101", "images"); !reflect.DeepEqual(got, []string{"background", "clearLogo", "coverPoster"}) {
		t.Errorf("images = %v", got)
	}
	if got := e.jsonCol(t, "101", "guids"); !reflect.DeepEqual(got, []string{"imdb://tt0133093", "tmdb://603"}) {
		t.Errorf("guids = %v", got)
	}
	if got := e.jsonCol(t, "101", "audio_languages"); !reflect.DeepEqual(got, []string{"en", "fr"}) {
		t.Errorf("audio = %v", got)
	}
	if got := e.jsonCol(t, "101", "subtitle_languages"); !reflect.DeepEqual(got, []string{"fra"}) {
		t.Errorf("subtitles = %v", got)
	}
	if got := e.jsonCol(t, "103", "images"); len(got) != 0 {
		t.Errorf("item without artwork has images %v", got)
	}

	if n := e.count(t, "type = 'season' AND parent_key = '201'"); n != 2 {
		t.Errorf("seasons = %d, want 2", n)
	}
	var idx int
	_ = e.db.QueryRow(`SELECT season_index FROM items WHERE rating_key = '2012'`).Scan(&idx)
	if idx != 2 {
		t.Errorf("season index = %d", idx)
	}
	if n := e.count(t, "type = 'collection' AND library_key = '1'"); n != 1 {
		t.Errorf("collections = %d, want 1", n)
	}

	libs, err := e.m.Libraries(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(libs) != 2 {
		t.Fatalf("libraries = %+v (music must be skipped)", libs)
	}
	for _, l := range libs {
		if l.ScannedAt == nil {
			t.Errorf("library %s not marked scanned", l.Key)
		}
		if l.Key == "1" && (l.Language != "fr-FR" || l.Counts["movie"] != 3 || l.Counts["collection"] != 1) {
			t.Errorf("films library = %+v", l)
		}
		if l.Key == "2" && (l.Counts["show"] != 1 || l.Counts["season"] != 2) {
			t.Errorf("series library = %+v", l)
		}
	}
}

func TestEpisodes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.seed()
	ep := func(key string, n int, title string) plex.Metadata {
		return plex.Metadata{RatingKey: key, Type: "episode", Title: title, Index: n, ParentIndex: 1,
			Summary: "S", Thumb: "/library/metadata/" + key + "/thumb/1", OriginallyAvailableAt: "2017-12-01",
			Media: []plex.Media{{Part: []plex.Part{{Stream: []plex.Stream{
				{StreamType: 2, LanguageTag: "de"}, {StreamType: 3, LanguageTag: "en", Key: "/library/streams/9"}}}}}}}
	}
	e.pms.SetChildren("2011", ep("20111", 1, "Secrets"), ep("20112", 2, "Lies"))
	if s := e.scanAndWait(t, "2"); s.Status != StatusCompleted {
		t.Fatalf("scan = %+v", s)
	}
	var parent, title, aired, thumb string
	var season, episode int
	if err := e.db.QueryRow(`SELECT parent_key, title, season_index, episode_index, originally_available, thumb
		FROM items WHERE rating_key = '20112' AND type = 'episode'`).Scan(&parent, &title, &season, &episode, &aired, &thumb); err != nil {
		t.Fatal(err)
	}
	if parent != "2011" || title != "Lies" || season != 1 || episode != 2 || aired != "2017-12-01" || thumb == "" {
		t.Errorf("episode = %s %q S%dE%d %s %s", parent, title, season, episode, aired, thumb)
	}
	// Streams come from each episode's full record.
	if got := e.jsonCol(t, "20111", "audio_languages"); !reflect.DeepEqual(got, []string{"de"}) {
		t.Errorf("audio = %v", got)
	}
	if got := e.jsonCol(t, "20111", "subtitle_external"); !reflect.DeepEqual(got, []string{"en"}) {
		t.Errorf("external subtitles = %v", got)
	}

	// A failed scan wipes nothing; a successful one removes deleted episodes.
	e.pms.SetChildren("2011", ep("20111", 1, "Secrets"))
	e.pms.FailItem("20111")
	if s := e.scanAndWait(t, "2"); s.Status != StatusFailed {
		t.Fatalf("scan = %+v, want failed", s)
	}
	if n := e.count(t, "type = 'episode'"); n != 2 {
		t.Errorf("episodes after failed scan = %d, want 2", n)
	}
	e.pms.FailItem("")
	if s := e.scanAndWait(t, "2"); s.Status != StatusCompleted {
		t.Fatalf("scan = %+v", s)
	}
	if n := e.count(t, "type = 'episode'"); n != 1 {
		t.Errorf("episodes after rescan = %d, want 1", n)
	}
}

func TestRescanUpdatesAndRemoves(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.seed()
	e.scanAndWait(t, "")

	// Amélie gets a logo, "No Metadata" is deleted from Plex.
	e.pms.SetItems("1",
		movie("101", "The Matrix", withImages("coverPoster")),
		movie("102", "Amélie", withImages("coverPoster", "clearLogo")),
	)
	if s := e.scanAndWait(t, "1"); s.Status != StatusCompleted {
		t.Fatalf("rescan = %+v", s)
	}
	if got := e.jsonCol(t, "102", "images"); !reflect.DeepEqual(got, []string{"clearLogo", "coverPoster"}) {
		t.Errorf("updated images = %v", got)
	}
	if n := e.count(t, "rating_key = '103'"); n != 0 {
		t.Error("deleted item still stored")
	}
	// The other library was not part of this scan and is untouched.
	if n := e.count(t, "library_key = '2'"); n != 3 {
		t.Errorf("show library rows = %d, want 3", n)
	}
}

func TestFailedScanKeepsExistingData(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.seed()
	e.scanAndWait(t, "")
	before := e.count(t, "1 = 1")

	e.pms.SetItems("1", movie("101", "The Matrix")) // would delete 102 and 103...
	e.pms.FailItem("101")                           // ...but the scan fails
	s := e.scanAndWait(t, "1")
	if s.Status != StatusFailed || s.Error == "" {
		t.Fatalf("scan = %+v, want failed", s)
	}
	if after := e.count(t, "1 = 1"); after != before {
		t.Errorf("rows after failed scan = %d, want %d", after, before)
	}
}

func TestUnknownLibrary(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.seed()
	if s := e.scanAndWait(t, "3"); s.Status != StatusFailed {
		t.Errorf("music library scan = %+v, want failed", s)
	}
	if s := e.scanAndWait(t, "42"); s.Status != StatusFailed {
		t.Errorf("unknown library scan = %+v, want failed", s)
	}
}

func TestOnlyOneScanAtATime(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.seed()
	first, err := e.m.Start(e.ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.Start(e.ctx, ""); !errors.Is(err, ErrRunning) {
		t.Errorf("second start: err = %v, want ErrRunning", err)
	}
	e.wait(t, first.ID)
	if _, err := e.m.Start(e.ctx, ""); err != nil {
		t.Errorf("start after finish: %v", err)
	}
}

func TestNotConfigured(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	errNoServer := errors.New("no server")
	e.m.server = func(context.Context) (*plex.PMS, error) { return nil, errNoServer }
	if _, err := e.m.Start(e.ctx, ""); !errors.Is(err, errNoServer) {
		t.Fatalf("err = %v", err)
	}
}

func TestInterruptedScansAreMarkedFailed(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if _, err := e.db.Exec(`INSERT INTO scans (status, started_at) VALUES ('running', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := NewManager(e.ctx, e.db, nil); err != nil {
		t.Fatal(err)
	}
	s, err := e.m.Latest(e.ctx)
	if err != nil || s.Status != StatusFailed {
		t.Fatalf("latest = %+v, %v", s, err)
	}
}

func TestLargeLibrary(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.m.PageSize = 200
	e.m.Workers = 8
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Big"})
	items := make([]plex.Metadata, 1050)
	for i := range items {
		items[i] = movie(fmt.Sprint(10000+i), fmt.Sprint("Movie ", i), withImages("coverPoster"))
	}
	e.pms.SetItems("1", items...)
	start := time.Now()
	s := e.scanAndWait(t, "")
	if s.Status != StatusCompleted || s.Done != 1050 {
		t.Fatalf("scan = %+v", s)
	}
	if n := e.count(t, "type = 'movie'"); n != 1050 {
		t.Fatalf("stored %d movies", n)
	}
	t.Logf("1050 items scanned in %s", time.Since(start))
}

type stubLinker struct {
	err   error
	keys  []string
	items int64
}

func (s *stubLinker) Link(_ context.Context, keys []string, p tmdb.Progress) error {
	s.keys = keys
	if s.err != nil {
		return s.err
	}
	p.SetTotal(s.items)
	p.Add(s.items)
	return nil
}

func (s *stubLinker) LinkItems(_ context.Context, keys []string) error {
	s.keys = keys
	return s.err
}

func TestTMDBPhase(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name                  string
		linker                *stubLinker
		wantStatus, wantPhase string
		wantDone              int64
		wantMessage           bool
	}{
		{"linked", &stubLinker{items: 7}, StatusCompleted, PhaseTMDB, 7, false},
		{"no token", &stubLinker{err: tmdb.ErrNoToken}, StatusCompleted, PhasePlex, 5, true},
		{"tmdb error", &stubLinker{err: errors.New("boom")}, StatusFailed, PhaseTMDB, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			e.seed()
			e.m.Linker = tt.linker
			s := e.scanAndWait(t, "")
			if s.Status != tt.wantStatus || s.Phase != tt.wantPhase || s.Done != tt.wantDone || (s.Message != "") != tt.wantMessage {
				t.Fatalf("scan = %+v", s)
			}
			if !reflect.DeepEqual(tt.linker.keys, []string{"1", "2"}) {
				t.Errorf("linker got libraries %v", tt.linker.keys)
			}
			// Plex data is committed even when linking fails.
			if n := e.count(t, "1 = 1"); n != 7 { // 3 movies, 1 collection, 1 show, 2 seasons
				t.Errorf("rows = %d, want 7", n)
			}
		})
	}
}

type stubFanart struct {
	err   error
	items int64
}

func (s *stubFanart) Fetch(_ context.Context, _ []string, p fanart.Progress) error {
	if s.err != nil {
		return s.err
	}
	p.SetTotal(s.items)
	p.Add(s.items)
	return nil
}

func (s *stubFanart) FetchItems(context.Context, []string) error { return s.err }

func TestFanartPhase(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		fanart      *stubFanart
		wantPhase   string
		wantDone    int64
		wantMessage string
	}{
		{"fetched", &stubFanart{items: 3}, PhaseFanart, 3, ""},
		{"no key: TMDB phase stays final", &stubFanart{err: fanart.ErrNoKey}, PhaseTMDB, 7, ""},
		{"rejected key", &stubFanart{err: fanart.ErrUnauthorized}, PhaseFanart, 0, "fanart.tv skipped: it rejected the API key (Settings)"},
		{"error does not fail the scan", &stubFanart{err: errors.New("boom")}, PhaseFanart, 0, "fanart.tv logos incomplete: boom"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			e.seed()
			e.m.Linker = &stubLinker{items: 7}
			e.m.Fanart = tt.fanart
			s := e.scanAndWait(t, "")
			if s.Status != StatusCompleted || s.Phase != tt.wantPhase || s.Done != tt.wantDone || s.Message != tt.wantMessage {
				t.Fatalf("scan = %+v", s)
			}
		})
	}
}

type stubChecker struct {
	keys [][]string
	err  error
}

func (s *stubChecker) Recompute(_ context.Context, keys []string) error {
	s.keys = append(s.keys, keys)
	return s.err
}

func (s *stubChecker) RecomputeItems(_ context.Context, keys []string) error {
	s.keys = append(s.keys, keys)
	return s.err
}

func TestChecksRecomputedAfterScan(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.seed()
	c := &stubChecker{}
	e.m.Checker = c
	if s := e.scanAndWait(t, "1"); s.Status != StatusCompleted {
		t.Fatalf("scan = %+v", s)
	}
	if !reflect.DeepEqual(c.keys, [][]string{{"1"}}) {
		t.Errorf("recomputed %v, want [[1]]", c.keys)
	}
	c.err = errors.New("boom")
	if s := e.scanAndWait(t, ""); s.Status != StatusFailed || s.Error != "checks: boom" {
		t.Errorf("scan with failing checker = %+v", s)
	}
}

func TestImageURLsStored(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.seed()
	e.scanAndWait(t, "")
	var raw string
	if err := e.db.QueryRow(`SELECT image_urls FROM items WHERE rating_key = '101'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var urls map[string]string
	_ = json.Unmarshal([]byte(raw), &urls)
	if urls["clearLogo"] != "/x/clearLogo" || urls["coverPoster"] != "/x/coverPoster" || len(urls) != 3 {
		t.Errorf("image_urls = %s", raw)
	}
	if err := e.db.QueryRow(`SELECT image_urls FROM items WHERE rating_key = '103'`).Scan(&raw); err != nil || raw != "{}" {
		t.Errorf("item without images: %q, %v", raw, err)
	}
}

func TestImageSizesMeasuredAndCached(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films"})
	img := func(m *plex.Metadata) {
		m.Thumb = "/library/metadata/101/thumb/1"
		m.Image = []plex.Image{
			{Type: "coverPoster", URL: "/library/metadata/101/thumb/1"},
			{Type: "background", URL: "/library/metadata/101/art/1"},
			{Type: "clearLogo", URL: "/library/metadata/101/clearLogo/1"}, // not served: unknown size
		}
	}
	e.pms.SetItems("1", movie("101", "The Matrix", img))
	e.pms.SetImage("/library/metadata/101/thumb/1", 680, 1000)
	e.pms.SetImage("/library/metadata/101/art/1", 3840, 2160)

	sizes := func() map[string]plex.MeasuredImage {
		t.Helper()
		var raw string
		if err := e.db.QueryRow(`SELECT image_sizes FROM items WHERE rating_key = '101'`).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		out := map[string]plex.MeasuredImage{}
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	if s := e.scanAndWait(t, ""); s.Status != StatusCompleted {
		t.Fatalf("scan: %+v", s)
	}
	want := map[string]plex.MeasuredImage{
		"poster":     {Path: "/library/metadata/101/thumb/1", Size: plex.Size{Width: 680, Height: 1000}},
		"background": {Path: "/library/metadata/101/art/1", Size: plex.Size{Width: 3840, Height: 2160}},
	}
	if got := sizes(); !reflect.DeepEqual(got, want) {
		t.Fatalf("image_sizes = %+v, want %+v", got, want)
	}
	if n := e.pms.ImageRequests; n != 3 {
		t.Errorf("first scan: %d image requests, want 3", n)
	}

	// Rescan: known sizes are reused, the unknown logo is tried again.
	e.pms.ImageRequests = 0
	e.scanAndWait(t, "")
	if n := e.pms.ImageRequests; n != 1 {
		t.Errorf("rescan: %d image requests, want 1 (the logo)", n)
	}

	// A new poster (new path) is measured again.
	e.pms.SetItems("1", movie("101", "The Matrix", img, func(m *plex.Metadata) {
		m.Thumb = "/library/metadata/101/thumb/2"
		m.Image[0].URL = "/library/metadata/101/thumb/2"
	}))
	e.pms.SetImage("/library/metadata/101/thumb/2", 2000, 3000)
	e.scanAndWait(t, "")
	if got := sizes()["poster"]; got.Size != (plex.Size{Width: 2000, Height: 3000}) {
		t.Errorf("new poster = %+v", got)
	}
}

func TestPlexLogosStored(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.seed()
	opt := func(id string) plex.ArtworkOption {
		return plex.ArtworkOption{Key: "/library/metadata/x/file?url=" + id, RatingKey: "metadata://clearLogos/" + id}
	}
	e.pms.SetArtworkOptions("101", "clearLogos", opt("a")) // has a logo: not listed
	e.pms.SetArtworkOptions("102", "clearLogos", opt("b"), opt("c"))
	e.pms.SetArtworkOptions("900", "clearLogos", opt("d"))
	e.pms.SetArtworkOptions("2011", "clearLogos", opt("e")) // season: not listed
	e.scanAndWait(t, "")

	tests := []struct {
		key  string
		want []string
	}{
		{"101", nil},
		{"102", []string{"metadata://clearLogos/b", "metadata://clearLogos/c"}},
		{"103", nil}, // no logo, nothing offered
		{"900", []string{"metadata://clearLogos/d"}},
		{"2011", nil},
	}
	for _, tc := range tests {
		var raw string
		if err := e.db.QueryRow(`SELECT plex_logos FROM items WHERE rating_key = ?`, tc.key).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var opts []plex.ArtworkOption
		_ = json.Unmarshal([]byte(raw), &opts)
		var got []string
		for _, o := range opts {
			got = append(got, o.RatingKey)
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: plex_logos = %s, want %q", tc.key, raw, tc.want)
		}
	}
	for _, w := range e.pms.Writes() {
		t.Errorf("the scan wrote to Plex: %s", w)
	}
}
