package scanner

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/tmdb"
)

// syncChecker records RecomputeItems calls from the update loop.
type syncChecker struct {
	stubChecker
	mu    sync.Mutex
	items [][]string
}

func (s *syncChecker) RecomputeItems(_ context.Context, keys []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items = append(s.items, keys)
	return nil
}

func (s *syncChecker) calls() [][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.items)
}

func TestUpdateItem(t *testing.T) {
	e := newEnv(t)
	e.seed()
	if s := e.scanAndWait(t, ""); s.Status != StatusCompleted {
		t.Fatalf("scan = %+v", s)
	}
	var lastScan int64
	_ = e.db.QueryRow(`SELECT MAX(id) FROM scans`).Scan(&lastScan)

	// New on Plex since the scan: a movie, and a third season of Dark.
	e.pms.SetItems("1",
		movie("101", "The Matrix"), movie("102", "Amélie"), movie("103", "No Metadata"),
		movie("104", "Inception", withImages("coverPoster"), withGuids("tmdb://27205")))
	e.pms.SetItems("2", plex.Metadata{RatingKey: "201", Type: "show", Title: "Dark",
		Guids: []plex.GUID{{ID: "tmdb://70523"}}, Image: []plex.Image{{Type: "clearLogo"}}})
	e.pms.SetChildren("201",
		plex.Metadata{RatingKey: "2011", Type: "season", Title: "Season 1", Index: 1},
		plex.Metadata{RatingKey: "2012", Type: "season", Title: "Season 2", Index: 2},
		plex.Metadata{RatingKey: "2013", Type: "season", Title: "Season 3", Index: 3},
	)
	e.pms.SetChildren("2013", plex.Metadata{RatingKey: "20131", Type: "episode", Title: "Deja-vu", Index: 1, ParentIndex: 3})
	linker, fan, checker := &stubLinker{}, &stubFanart{}, &stubChecker{}
	e.m.Linker, e.m.Fanart, e.m.Checker = linker, fan, checker

	tests := []struct {
		name, lib, key string
		wantErr        bool
		wantSaved      []string // rows that must exist afterwards
		wantChecked    bool
	}{
		{"new movie", "1", "104", false, []string{"104"}, true},
		{"show with a new season", "2", "201", false, []string{"201", "2013", "20131"}, true},
		{"item of another type is skipped", "1", "201", false, nil, false},
		{"unknown library is skipped", "9", "104", false, nil, false},
		{"item gone from Plex", "1", "999", true, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checker.keys, linker.keys = nil, nil
			err := e.m.UpdateItem(e.ctx, tt.lib, tt.key)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			for _, k := range tt.wantSaved {
				if n := e.count(t, "rating_key = ? AND scan_id = ?", k, lastScan); n != 1 {
					t.Errorf("item %s not saved under the last scan", k)
				}
			}
			if tt.wantChecked != (len(checker.keys) == 1) {
				t.Errorf("checks recomputed for %v", checker.keys)
			}
			if tt.wantChecked && (!reflect.DeepEqual(checker.keys[0], []string{tt.key}) ||
				!reflect.DeepEqual(linker.keys, []string{tt.key})) {
				t.Errorf("checks %v, linked %v; want [%s]", checker.keys, linker.keys, tt.key)
			}
		})
	}
	if n := e.count(t, "rating_key = '104' AND library_key = '1' AND title = 'Inception'"); n != 1 {
		t.Error("Inception row missing")
	}
	// The next full scan keeps the items added by webhook (they exist on Plex).
	if s := e.scanAndWait(t, ""); s.Status != StatusCompleted || e.count(t, "rating_key IN ('104', '2013')") != 2 {
		t.Fatalf("rescan dropped incremental items: %+v", s)
	}
}

func TestUpdateItemBeforeFirstScan(t *testing.T) {
	e := newEnv(t)
	e.seed()
	if err := e.m.UpdateItem(e.ctx, "1", "101"); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, "1 = 1"); n != 0 {
		t.Fatalf("%d items saved before the library was scanned", n)
	}
}

func TestUpdateItemErrors(t *testing.T) {
	e := newEnv(t)
	e.seed()
	e.scanAndWait(t, "")
	e.m.Linker = &stubLinker{err: errors.New("tmdb down")}
	e.m.Fanart = &stubFanart{err: errors.New("fanart down")} // optional: only logged
	if err := e.m.UpdateItem(e.ctx, "1", "101"); err == nil || err.Error() != "tmdb: tmdb down" {
		t.Fatalf("err = %v", err)
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestEnqueueDebounces(t *testing.T) {
	e := newEnv(t)
	e.seed()
	e.scanAndWait(t, "")
	c := &syncChecker{}
	e.m.Checker = c
	e.m.Debounce, e.m.MaxDebounce = 100*time.Millisecond, time.Minute
	before := e.pms.ItemRequestsSoFar()

	// Plex sends one library.new per episode of a new season.
	for i := range 5 {
		added, err := e.m.Enqueue("2", "201")
		if err != nil || added != (i == 0) {
			t.Fatalf("event %d: added = %v, %v", i, added, err)
		}
	}
	if _, err := e.m.Enqueue("1", "102"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "two rescans", func() bool { return len(c.calls()) == 2 && e.m.Queued() == 0 })
	time.Sleep(3 * e.m.Debounce) // nothing else may run
	got := c.calls()
	if len(got) != 2 || e.pms.ItemRequestsSoFar()-before != 2 {
		t.Fatalf("rescans = %v (%d item requests), want one per item", got, e.pms.ItemRequestsSoFar()-before)
	}
}

func TestEnqueueMaxDebounce(t *testing.T) {
	e := newEnv(t)
	e.seed()
	e.scanAndWait(t, "")
	c := &syncChecker{}
	e.m.Checker = c
	e.m.Debounce, e.m.MaxDebounce = time.Hour, 50*time.Millisecond
	if _, err := e.m.Enqueue("1", "101"); err != nil {
		t.Fatal(err)
	}
	_, _ = e.m.Enqueue("1", "101") // caps the due time at first + MaxDebounce
	waitFor(t, "the capped rescan", func() bool { return len(c.calls()) == 1 })
}

func TestEnqueueQueueFull(t *testing.T) {
	e := newEnv(t)
	e.m.Debounce, e.m.MaxQueued = time.Hour, 2
	for _, k := range []string{"1", "2"} {
		if _, err := e.m.Enqueue("1", k); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.m.Enqueue("1", "1"); err != nil {
		t.Errorf("merging into a full queue: %v", err)
	}
	if _, err := e.m.Enqueue("1", "3"); !errors.Is(err, ErrQueueFull) {
		t.Errorf("err = %v, want ErrQueueFull", err)
	}
	if e.m.Queued() != 2 {
		t.Errorf("queued = %d", e.m.Queued())
	}
}

func TestUpdateItemWaitsForFullScan(t *testing.T) {
	e := newEnv(t)
	e.seed()
	e.scanAndWait(t, "")
	block := make(chan struct{})
	e.m.Linker = &blockingLinker{release: block}
	c := &syncChecker{}
	e.m.Checker = c
	e.m.Debounce = 20 * time.Millisecond
	s, err := e.m.Start(e.ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.m.UpdateItem(e.ctx, "1", "101"); !errors.Is(err, ErrRunning) {
		t.Fatalf("UpdateItem during a scan: %v, want ErrRunning", err)
	}
	if _, err := e.m.Enqueue("1", "101"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * e.m.Debounce)
	if n := len(c.calls()); n != 0 {
		t.Fatalf("%d incremental rescans ran during the full scan", n)
	}
	close(block)
	if s := e.wait(t, s.ID); s.Status != StatusCompleted {
		t.Fatalf("scan = %+v", s)
	}
	waitFor(t, "the deferred rescan", func() bool { return len(c.calls()) == 1 })
}

// blockingLinker holds the full scan in its TMDB phase until release is closed.
type blockingLinker struct{ release chan struct{} }

func (b *blockingLinker) Link(ctx context.Context, _ []string, _ tmdb.Progress) error {
	select {
	case <-b.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (b *blockingLinker) LinkItems(context.Context, []string) error { return nil }
