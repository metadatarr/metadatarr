package scanner

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/metadatarr/metadatarr/internal/fanart"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/tmdb"
)

// Incremental updates (Plex webhooks, #9). An event queues one top-level item
// (a movie or a show). Events for the same item are debounced:
// the item is rescanned once no new event came for Debounce (at the latest
// MaxDebounce after the first one). Items are rescanned one at a time, never
// while a full scan runs (they wait for it to end).

// Default debounce settings and queue size.
const (
	DefaultDebounce    = 30 * time.Second
	DefaultMaxDebounce = 5 * time.Minute
	DefaultMaxQueued   = 1000
)

// ErrQueueFull is returned by Enqueue when too many items are waiting.
var ErrQueueFull = errors.New("too many items waiting for a rescan: run a full scan")

type pending struct {
	libraryKey string
	first, due time.Time
}

// queue holds the items waiting for an incremental rescan. Its fields are
// guarded by Manager.mu.
type queue struct {
	items   map[string]*pending // by rating key
	wake    chan struct{}
	started bool
}

// Enqueue schedules an incremental rescan of one top-level item of a library.
// It returns false when the item was already waiting (the event is merged).
func (m *Manager) Enqueue(libraryKey, ratingKey string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	q := &m.queue
	if q.items == nil {
		q.items = map[string]*pending{}
		q.wake = make(chan struct{}, 1)
	}
	t := time.Now()
	if p, ok := q.items[ratingKey]; ok {
		p.libraryKey = libraryKey
		p.due = t.Add(m.Debounce)
		if limit := p.first.Add(m.MaxDebounce); limit.Before(p.due) {
			p.due = limit
		}
		m.signal()
		return false, nil
	}
	if len(q.items) >= max(1, m.MaxQueued) {
		return false, ErrQueueFull
	}
	q.items[ratingKey] = &pending{libraryKey: libraryKey, first: t, due: t.Add(m.Debounce)}
	if !q.started {
		q.started = true
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			m.updateLoop(m.baseCtx)
		}()
	}
	m.signal()
	return true, nil
}

// Queued returns the number of items waiting for an incremental rescan.
func (m *Manager) Queued() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.queue.items)
}

// signal wakes the update loop. m.mu must be held.
func (m *Manager) signal() {
	select {
	case m.queue.wake <- struct{}{}:
	default:
	}
}

// next pops an item that is due, or returns how long to wait for one.
func (m *Manager) next() (ratingKey, libraryKey string, wait time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := time.Now()
	wait = time.Hour
	for key, p := range m.queue.items {
		if d := p.due.Sub(t); d > 0 {
			wait = min(wait, d)
			continue
		}
		if m.current != nil {
			// A full scan is running: try again after it.
			p.due = t.Add(m.Debounce)
			wait = min(wait, m.Debounce)
			continue
		}
		delete(m.queue.items, key)
		return key, p.libraryKey, 0
	}
	return "", "", wait
}

func (m *Manager) updateLoop(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		key, lib, wait := m.next()
		if key != "" {
			if err := m.UpdateItem(ctx, lib, key); errors.Is(err, ErrRunning) {
				_, _ = m.Enqueue(lib, key) // a scan started meanwhile
			} else if err != nil && ctx.Err() == nil {
				slog.Warn("incremental rescan", "item", key, "err", err)
			}
			continue
		}
		timer.Reset(wait)
		select {
		case <-ctx.Done():
			return
		case <-m.queue.wake:
		case <-timer.C:
		}
	}
}

// UpdateItem rescans one top-level item of a library (with a show's seasons
// and episodes),
// links it to TMDB, looks it up on fanart.tv and recomputes its checks. The
// library must have been scanned once. It returns ErrRunning while a full scan
// runs.
func (m *Manager) UpdateItem(ctx context.Context, libraryKey, ratingKey string) error {
	m.mu.Lock()
	if m.current != nil {
		m.mu.Unlock()
		return ErrRunning
	}
	// A full scan that starts now waits for this update (see execute), so
	// that its clean-up never deletes a row saved here.
	m.itemMu.Lock()
	m.mu.Unlock()
	defer m.itemMu.Unlock()

	var libType string
	var scanID int64
	err := m.db.QueryRowContext(ctx, `SELECT l.type, COALESCE((SELECT MAX(s.id) FROM scans s
			WHERE s.status = ? AND (s.library_key = '' OR s.library_key = l.key)), 0)
		FROM libraries l WHERE l.key = ? AND l.scanned_at IS NOT NULL`, StatusCompleted, libraryKey).Scan(&libType, &scanID)
	if errors.Is(err, sql.ErrNoRows) || scanID == 0 {
		slog.Debug("incremental rescan skipped: library not scanned yet", "library", libraryKey)
		return nil
	}
	if err != nil {
		return err
	}
	pms, err := m.server(ctx)
	if err != nil {
		return err
	}
	full, err := pms.Item(ctx, ratingKey)
	if err != nil {
		return err
	}
	if full.Type != libType {
		slog.Debug("incremental rescan skipped: not a movie or show of the library", "item", ratingKey, "type", full.Type)
		return nil
	}
	prev, err := m.storedSizes(ctx, `rating_key = ? OR parent_key = ?`, ratingKey, ratingKey)
	if err != nil {
		return err
	}
	toMeasuredRow := func(md plex.Metadata, parentKey string) row {
		rw := toRow(md, libraryKey, parentKey)
		rw.ImageSizes = measure(ctx, pms, rw, prev[rw.RatingKey])
		return rw
	}
	rows := []row{toMeasuredRow(full, "")}
	if full.Type == "show" {
		seasons, err := pms.Children(ctx, full.RatingKey)
		if err != nil {
			return err
		}
		for _, s := range seasons {
			if s.Type == "season" {
				rows = append(rows, toMeasuredRow(s, full.RatingKey))
				eps, err := episodeRows(ctx, pms, libraryKey, s.RatingKey)
				if err != nil {
					return err
				}
				rows = append(rows, eps...)
			}
		}
	}
	if err := m.saveRows(ctx, scanID, rows); err != nil {
		return err
	}

	keys := []string{ratingKey}
	if m.Linker != nil {
		if err := m.Linker.LinkItems(ctx, keys); err != nil && !errors.Is(err, tmdb.ErrNoToken) {
			return fmt.Errorf("tmdb: %w", err)
		}
	}
	if m.Fanart != nil {
		if err := m.Fanart.FetchItems(ctx, keys); err != nil && !errors.Is(err, fanart.ErrNoKey) {
			slog.Warn("incremental rescan: fanart.tv", "item", ratingKey, "err", err) // optional: keep going
		}
	}
	if m.Checker != nil {
		if err := m.Checker.RecomputeItems(ctx, keys); err != nil {
			return fmt.Errorf("checks: %w", err)
		}
	}
	m.checkFiles(ctx, keys)
	slog.Info("incremental rescan", "item", ratingKey, "title", full.Title)
	return nil
}
