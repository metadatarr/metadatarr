// Package scanner takes a snapshot of Plex libraries (movies, shows with
// their seasons and episodes, collections) into SQLite. Scans run in the background, one
// at a time, and report progress.
package scanner

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/metadatarr/metadatarr/internal/fanart"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/tmdb"
)

// Scan statuses.
const (
	StatusRunning   = "running"
	StatusCompleted = "completed"
	StatusFailed    = "failed"
	StatusCancelled = "cancelled"
)

// Errors.
var (
	ErrRunning  = errors.New("a scan is already running")
	ErrNotFound = errors.New("not found")
)

// Scan is a scan job.
type Scan struct {
	ID         int64      `json:"id"`
	LibraryKey string     `json:"library_key"`
	Status     string     `json:"status"`
	Phase      string     `json:"phase"` // plex, then tmdb, then fanart
	Total      int64      `json:"total"`
	Done       int64      `json:"done"`
	Error      string     `json:"error,omitempty"`
	Message    string     `json:"message,omitempty"` // e.g. why TMDB linking or fanart.tv was skipped
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// ServerFunc returns a client for the selected Plex server. Its error is
// returned as-is by Start (e.g. auth.ErrNoServer).
type ServerFunc func(ctx context.Context) (*plex.PMS, error)

type run struct {
	id     int64
	cancel context.CancelFunc
	total  atomic.Int64
	done   atomic.Int64
	phase  atomic.Value // string
	msg    string       // set by the scan goroutine only
}

// note appends an informational message (several phases may add one).
func (r *run) note(msg string) {
	if r.msg != "" {
		r.msg += "; "
	}
	r.msg += msg
}

// SetTotal implements tmdb.Progress.
func (r *run) SetTotal(n int64) { r.total.Store(n) }

// Add implements tmdb.Progress.
func (r *run) Add(n int64) { r.done.Add(n) }

func (r *run) currentPhase() string {
	if p, ok := r.phase.Load().(string); ok {
		return p
	}
	return PhasePlex
}

// Scan phases.
const (
	PhasePlex   = "plex"
	PhaseTMDB   = "tmdb"
	PhaseFanart = "fanart"
)

// Linker links scanned items to TMDB (implemented by tmdb.Linker). A
// tmdb.ErrNoToken error skips linking without failing the scan.
type Linker interface {
	Link(ctx context.Context, libraryKeys []string, p tmdb.Progress) error
	// LinkItems links the given items (and a show's seasons), for incremental rescans.
	LinkItems(ctx context.Context, ratingKeys []string) error
}

// ArtFetcher fetches logos from a second provider (implemented by
// fanart.Fetcher). A fanart.ErrNoKey error skips the phase; any other error is
// reported in the scan message without failing the scan.
type ArtFetcher interface {
	Fetch(ctx context.Context, libraryKeys []string, p fanart.Progress) error
	// FetchItems looks up the given items, for incremental rescans.
	FetchItems(ctx context.Context, ratingKeys []string) error
}

// Checker recomputes the health checks of scanned libraries (implemented by
// checks.Engine).
type Checker interface {
	Recompute(ctx context.Context, libraryKeys []string) error
	// RecomputeItems evaluates the given items and their children.
	RecomputeItems(ctx context.Context, ratingKeys []string) error
}

// FileChecker checks the media files' hard links (implemented by
// hardlink.Checker). It only reads; its failures never fail a scan.
type FileChecker interface {
	Check(ctx context.Context, libraryKeys []string) error
	CheckItems(ctx context.Context, ratingKeys []string) error
}

// Manager starts scans and reports on them.
type Manager struct {
	db     *sql.DB
	server ServerFunc

	// Workers is the number of concurrent item-detail requests to Plex.
	Workers int
	// PageSize is the number of items requested per page.
	PageSize int
	// Linker, if set, runs after the Plex phase of every successful scan.
	Linker Linker
	// Fanart, if set, runs after the TMDB phase of every successful scan.
	Fanart ArtFetcher
	// Checker, if set, recomputes the checks at the end of every successful scan.
	Checker Checker
	// Files, if set, checks the files' hard links at the end of every
	// successful scan and rescan.
	Files FileChecker
	// Debounce is how long an incremental rescan waits for more events on the
	// same item; MaxDebounce caps that wait. MaxQueued bounds the queue.
	Debounce, MaxDebounce time.Duration
	MaxQueued             int

	baseCtx context.Context
	stop    context.CancelFunc
	wg      sync.WaitGroup

	mu      sync.Mutex
	current *run
	queue   queue // incremental rescans

	// itemMu is held by an incremental rescan and by a running full scan, so
	// the two never overlap.
	itemMu sync.Mutex
}

// NewManager returns a Manager. Scans left "running" by a previous process
// are marked failed.
func NewManager(ctx context.Context, db *sql.DB, server ServerFunc) (*Manager, error) {
	if _, err := db.ExecContext(ctx, `UPDATE scans SET status = ?, error = 'interrupted by a restart',
		finished_at = ? WHERE status = ?`, StatusFailed, now(), StatusRunning); err != nil {
		return nil, fmt.Errorf("reset interrupted scans: %w", err)
	}
	base, stop := context.WithCancel(context.Background())
	return &Manager{db: db, server: server, Workers: 4, PageSize: 200, Debounce: DefaultDebounce,
		MaxDebounce: DefaultMaxDebounce, MaxQueued: DefaultMaxQueued, baseCtx: base, stop: stop}, nil
}

// Close cancels a running scan and waits for it to stop.
func (m *Manager) Close() {
	m.stop()
	m.wg.Wait()
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

// Start launches a scan of one library (libraryKey) or of all of them ("").
func (m *Manager) Start(ctx context.Context, libraryKey string) (Scan, error) {
	id, err := m.start(ctx, libraryKey)
	if err != nil {
		return Scan{}, err
	}
	return m.Get(ctx, id) // Get takes m.mu: call it after start released it
}

func (m *Manager) start(ctx context.Context, libraryKey string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current != nil {
		return 0, ErrRunning
	}
	pms, err := m.server(ctx)
	if err != nil {
		return 0, err
	}
	res, err := m.db.ExecContext(ctx, `INSERT INTO scans (library_key, status, started_at) VALUES (?, ?, ?)`,
		libraryKey, StatusRunning, now())
	if err != nil {
		return 0, fmt.Errorf("create scan: %w", err)
	}
	id, _ := res.LastInsertId()

	runCtx, cancel := context.WithCancel(m.baseCtx)
	r := &run{id: id, cancel: cancel}
	m.current = r
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer cancel()
		m.execute(runCtx, r, libraryKey, pms)
	}()
	return id, nil
}

// Get returns a scan, with live progress if it is running.
func (m *Manager) Get(ctx context.Context, id int64) (Scan, error) {
	var s Scan
	var started string
	var finished sql.NullString
	err := m.db.QueryRowContext(ctx, `SELECT id, library_key, status, phase, total, done, error, message,
		started_at, finished_at FROM scans WHERE id = ?`, id).Scan(&s.ID, &s.LibraryKey, &s.Status, &s.Phase,
		&s.Total, &s.Done, &s.Error, &s.Message, &started, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return Scan{}, ErrNotFound
	}
	if err != nil {
		return Scan{}, err
	}
	s.StartedAt, _ = time.Parse(time.RFC3339, started)
	if finished.Valid {
		t, _ := time.Parse(time.RFC3339, finished.String)
		s.FinishedAt = &t
	}
	m.mu.Lock()
	if m.current != nil && m.current.id == id && s.Status == StatusRunning {
		s.Total, s.Done, s.Phase = m.current.total.Load(), m.current.done.Load(), m.current.currentPhase()
	}
	m.mu.Unlock()
	return s, nil
}

// Latest returns the most recent scan, or ErrNotFound.
func (m *Manager) Latest(ctx context.Context) (Scan, error) {
	var id int64
	err := m.db.QueryRowContext(ctx, `SELECT id FROM scans ORDER BY id DESC LIMIT 1`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return Scan{}, ErrNotFound
	}
	if err != nil {
		return Scan{}, err
	}
	return m.Get(ctx, id)
}

func (m *Manager) execute(ctx context.Context, r *run, libraryKey string, pms *plex.PMS) {
	// Let an incremental rescan in progress finish first (a few requests).
	m.itemMu.Lock()
	defer m.itemMu.Unlock()
	// Persist progress every second so it survives restarts and shows in Latest.
	flushDone := make(chan struct{})
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-flushDone:
				return
			case <-t.C:
				_, _ = m.db.Exec(`UPDATE scans SET total = ?, done = ? WHERE id = ?`, r.total.Load(), r.done.Load(), r.id)
			}
		}
	}()

	err := m.scan(ctx, r, libraryKey, pms)
	close(flushDone)

	status, msg := StatusCompleted, ""
	switch {
	case errors.Is(err, context.Canceled):
		status, msg = StatusCancelled, "cancelled"
	case err != nil:
		status, msg = StatusFailed, err.Error()
	}
	// Record the final status and release the "running" slot atomically
	// with respect to Start, so a scan that reads as finished can be
	// followed immediately by a new one.
	m.mu.Lock()
	if _, uerr := m.db.Exec(`UPDATE scans SET status = ?, error = ?, message = ?, phase = ?, total = ?, done = ?,
		finished_at = ? WHERE id = ?`,
		status, msg, r.msg, r.currentPhase(), r.total.Load(), r.done.Load(), now(), r.id); uerr != nil {
		slog.Error("finish scan", "scan", r.id, "err", uerr)
	}
	m.current = nil
	m.mu.Unlock()
	if err != nil {
		slog.Warn("scan ended", "scan", r.id, "status", status, "err", err)
	} else {
		slog.Info("scan completed", "scan", r.id, "items", r.done.Load())
	}
}

func scanType(sectionType string) (int, bool) {
	switch sectionType {
	case "movie":
		return plex.TypeMovie, true
	case "show":
		return plex.TypeShow, true
	}
	return 0, false
}

func (m *Manager) scan(ctx context.Context, r *run, libraryKey string, pms *plex.PMS) error {
	sections, err := pms.Sections(ctx)
	if err != nil {
		return err
	}
	var libs []plex.Section
	for _, s := range sections {
		if _, ok := scanType(s.Type); !ok {
			continue
		}
		if libraryKey == "" || s.Key == libraryKey {
			libs = append(libs, s)
		}
	}
	if libraryKey != "" && len(libs) == 0 {
		return fmt.Errorf("library %q not found on the Plex server (or not a movie/show library)", libraryKey)
	}

	// Totals first, for a meaningful progress bar.
	for _, lib := range libs {
		typ, _ := scanType(lib.Type)
		_, n, err := pms.Items(ctx, lib.Key, typ, 0, 0)
		if err != nil {
			return err
		}
		_, c, err := pms.Collections(ctx, lib.Key, 0, 0)
		if err != nil {
			return err
		}
		r.total.Add(int64(n + c))
	}

	if err := m.upsertLibraries(ctx, libs); err != nil {
		return err
	}
	for _, lib := range libs {
		if err := m.scanLibrary(ctx, r, lib, pms); err != nil {
			return fmt.Errorf("library %q: %w", lib.Title, err)
		}
	}
	if err := m.finish(ctx, r.id, libs, libraryKey == ""); err != nil {
		return err
	}
	keys := make([]string, len(libs))
	for i, l := range libs {
		keys[i] = l.Key
	}
	if m.Linker != nil {
		if err := m.link(ctx, r, keys); err != nil {
			return err
		}
	}
	if m.Fanart != nil {
		if err := m.fetchFanart(ctx, r, keys); err != nil {
			return err
		}
	}
	if m.Checker != nil {
		if err := m.Checker.Recompute(ctx, keys); err != nil {
			return fmt.Errorf("checks: %w", err)
		}
	}
	if m.Files != nil {
		if err := m.Files.Check(ctx, keys); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			slog.Warn("hard link check", "scan", r.id, "err", err)
		}
	}
	return nil
}

// link runs phase 2: link to TMDB. Plex data is already committed.
func (m *Manager) link(ctx context.Context, r *run, keys []string) error {
	plexTotal, plexDone := r.total.Load(), r.done.Load()
	r.phase.Store(PhaseTMDB)
	r.total.Store(0)
	r.done.Store(0)
	_, _ = m.db.ExecContext(ctx, `UPDATE scans SET phase = ?, total = 0, done = 0 WHERE id = ?`, PhaseTMDB, r.id)
	err := m.Linker.Link(ctx, keys, r)
	if errors.Is(err, tmdb.ErrNoToken) {
		// Nothing was linked: report the Plex phase as the final state.
		r.phase.Store(PhasePlex)
		r.total.Store(plexTotal)
		r.done.Store(plexDone)
		r.note("TMDB linking skipped: no TMDB token configured (Settings)")
		return nil
	}
	if err != nil {
		return fmt.Errorf("tmdb: %w", err)
	}
	return nil
}

// fetchFanart runs phase 3: fetch fanart.tv logos. It never fails the scan,
// except when the scan is cancelled.
func (m *Manager) fetchFanart(ctx context.Context, r *run, keys []string) error {
	prevPhase, prevTotal, prevDone := r.currentPhase(), r.total.Load(), r.done.Load()
	restore := func() {
		r.phase.Store(prevPhase)
		r.total.Store(prevTotal)
		r.done.Store(prevDone)
	}
	r.phase.Store(PhaseFanart)
	r.total.Store(0)
	r.done.Store(0)
	_, _ = m.db.ExecContext(ctx, `UPDATE scans SET phase = ?, total = 0, done = 0 WHERE id = ?`, PhaseFanart, r.id)
	err := m.Fanart.Fetch(ctx, keys, r)
	switch {
	case err == nil:
		return nil
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, fanart.ErrNoKey):
		restore() // quietly: fanart.tv is optional
		return nil
	case errors.Is(err, fanart.ErrUnauthorized):
		r.note("fanart.tv skipped: it rejected the API key (Settings)")
	default:
		slog.Warn("fanart.tv phase", "scan", r.id, "err", err)
		r.note("fanart.tv logos incomplete: " + err.Error())
	}
	return nil
}

func (m *Manager) upsertLibraries(ctx context.Context, libs []plex.Section) error {
	for _, l := range libs {
		if _, err := m.db.ExecContext(ctx, `INSERT INTO libraries (key, uuid, title, type, language, agent)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET uuid = excluded.uuid, title = excluded.title, type = excluded.type,
				language = excluded.language, agent = excluded.agent`,
			l.Key, l.UUID, l.Title, l.Type, l.Language, l.Agent); err != nil {
			return fmt.Errorf("save library: %w", err)
		}
	}
	return nil
}

// fetchFunc turns one listed item into rows to store.
type fetchFunc func(ctx context.Context, listed plex.Metadata) ([]row, error)

func (m *Manager) scanLibrary(ctx context.Context, r *run, lib plex.Section, pms *plex.PMS) error {
	typ, _ := scanType(lib.Type)
	prev, err := m.storedSizes(ctx, `library_key = ?`, lib.Key)
	if err != nil {
		return err
	}
	toMeasuredRow := func(ctx context.Context, md plex.Metadata, parentKey string) row {
		rw := toRow(md, lib.Key, parentKey)
		rw.ImageSizes = measure(ctx, pms, rw, prev[rw.RatingKey])
		rw.PlexLogos = plexLogos(ctx, pms, rw)
		return rw
	}
	items := func(ctx context.Context, start, size int) ([]plex.Metadata, int, error) {
		return pms.Items(ctx, lib.Key, typ, start, size)
	}
	fetchItem := func(ctx context.Context, listed plex.Metadata) ([]row, error) {
		full, err := pms.Item(ctx, listed.RatingKey)
		if err != nil {
			return nil, err
		}
		rows := []row{toMeasuredRow(ctx, full, "")}
		if full.Type == "show" {
			seasons, err := pms.Children(ctx, full.RatingKey)
			if err != nil {
				return nil, err
			}
			for _, s := range seasons {
				if s.Type == "season" {
					rows = append(rows, toMeasuredRow(ctx, s, full.RatingKey))
					eps, err := episodeRows(ctx, pms, lib.Key, s.RatingKey)
					if err != nil {
						return nil, err
					}
					rows = append(rows, eps...)
				}
			}
		}
		return rows, nil
	}
	if err := m.paged(ctx, r, lib.Key, items, fetchItem); err != nil {
		return err
	}

	collections := func(ctx context.Context, start, size int) ([]plex.Metadata, int, error) {
		return pms.Collections(ctx, lib.Key, start, size)
	}
	fetchCollection := func(ctx context.Context, listed plex.Metadata) ([]row, error) {
		full, err := pms.Item(ctx, listed.RatingKey)
		if err != nil {
			return nil, err
		}
		full.Type = "collection"
		return []row{toMeasuredRow(ctx, full, "")}, nil
	}
	return m.paged(ctx, r, lib.Key, collections, fetchCollection)
}

// episodeRows reads a season's episodes, each with its full record (the
// listing has no streams). Episode images are not measured: no check uses
// their size.
func episodeRows(ctx context.Context, pms *plex.PMS, libKey, seasonKey string) ([]row, error) {
	eps, err := pms.Children(ctx, seasonKey)
	if err != nil {
		return nil, err
	}
	var rows []row
	for _, ep := range eps {
		if ep.Type != "episode" {
			continue
		}
		full, err := pms.Item(ctx, ep.RatingKey)
		if err != nil {
			return nil, err
		}
		rows = append(rows, toRow(full, libKey, seasonKey))
	}
	return rows, nil
}

// storedSizes returns the measured image sizes of the items matching where,
// per rating key.
func (m *Manager) storedSizes(ctx context.Context, where string, args ...any) (map[string]map[string]plex.MeasuredImage, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT rating_key, image_sizes FROM items WHERE `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("read image sizes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]map[string]plex.MeasuredImage{}
	for rows.Next() {
		var key, raw string
		if err := rows.Scan(&key, &raw); err != nil {
			return nil, err
		}
		sizes := map[string]plex.MeasuredImage{}
		_ = json.Unmarshal([]byte(raw), &sizes)
		out[key] = sizes
	}
	return out, rows.Err()
}

// measure returns the size of the item's poster, background and logo. Sizes
// of images whose path did not change are reused; the others are read from
// Plex (the image header only). An image that cannot be measured is left out:
// its resolution check is n/a, and the next scan tries again.
func measure(ctx context.Context, pms *plex.PMS, r row, prev map[string]plex.MeasuredImage) map[string]plex.MeasuredImage {
	out := map[string]plex.MeasuredImage{}
	for kind, path := range plex.ArtworkPaths(r.Thumb, r.Art, r.ImageURLs) {
		if p, ok := prev[kind]; ok && p.Path == path && p.Width > 0 {
			out[kind] = p
			continue
		}
		if ctx.Err() != nil {
			return out
		}
		size, err := pms.ImageSize(ctx, path)
		if err != nil {
			slog.Debug("measure plex image", "item", r.RatingKey, "kind", kind, "err", err)
			continue
		}
		out[kind] = plex.MeasuredImage{Path: path, Size: size}
	}
	return out
}

// plexLogos lists the logos Plex offers for a movie, show or collection that
// has none (GET .../clearLogos, read-only). Items with a logo, seasons and
// errors (e.g. an old server without the route) give an empty list.
func plexLogos(ctx context.Context, pms *plex.PMS, r row) []plex.ArtworkOption {
	if r.ParentKey != "" || slices.Contains(r.Images, "clearLogo") ||
		(r.Type != "movie" && r.Type != "show" && r.Type != "collection") || ctx.Err() != nil {
		return nil
	}
	opts, err := pms.ArtworkOptions(ctx, r.RatingKey, "logo")
	if err != nil {
		slog.Debug("list plex logos", "item", r.RatingKey, "err", err)
		return nil
	}
	return opts
}

// paged walks every page, fetches details with bounded concurrency and stores
// each page in one transaction.
func (m *Manager) paged(ctx context.Context, r *run, libKey string,
	list func(ctx context.Context, start, size int) ([]plex.Metadata, int, error), fetch fetchFunc) error {
	for start := 0; ; {
		listed, total, err := list(ctx, start, m.PageSize)
		if err != nil {
			return err
		}
		if len(listed) == 0 {
			return nil
		}

		results := make([][]row, len(listed))
		errs := make([]error, len(listed))
		sem := make(chan struct{}, max(1, m.Workers))
		var wg sync.WaitGroup
		for i, it := range listed {
			if ctx.Err() != nil {
				break
			}
			sem <- struct{}{}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() { <-sem }()
				results[i], errs[i] = fetch(ctx, it)
			}()
		}
		wg.Wait()
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := errors.Join(errs...); err != nil {
			return err
		}
		if err := m.saveRows(ctx, r.id, slices.Concat(results...)); err != nil {
			return err
		}
		r.done.Add(int64(len(listed)))

		start += len(listed)
		if start >= total {
			return nil
		}
	}
}

// finish removes items that disappeared from Plex and marks libraries as
// scanned. It only runs after every library scanned successfully.
func (m *Manager) finish(ctx context.Context, scanID int64, libs []plex.Section, all bool) error {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	ts := now()
	keys := make([]any, 0, len(libs))
	for _, l := range libs {
		keys = append(keys, l.Key)
		if _, err := tx.ExecContext(ctx, `DELETE FROM items WHERE library_key = ? AND scan_id != ?`, l.Key, scanID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE libraries SET scanned_at = ? WHERE key = ?`, ts, l.Key); err != nil {
			return err
		}
	}
	if all {
		// Libraries removed from Plex (or no longer movie/show) disappear too.
		q := `DELETE FROM libraries`
		if len(keys) > 0 {
			q += ` WHERE key NOT IN (?` + strings.Repeat(",?", len(keys)-1) + `)`
		}
		if _, err := tx.ExecContext(ctx, q, keys...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// row is one item to store.
type row struct {
	RatingKey, LibraryKey, ParentKey, Type, GUID             string
	Title, OriginalTitle, SortTitle, Summary, Tagline        string
	Year                                                     int
	OriginallyAvailable, ContentRating, Studio               string
	SeasonIndex, EpisodeIndex                                int // an episode's season number in SeasonIndex
	Thumb, Art                                               string
	Genres, GUIDs, Images, AudioLanguages, SubtitleLanguages []string
	SubtitleEmbedded, SubtitleExternal                       []string                      // full (not forced) tracks by kind
	Versions                                                 []Version                     // only when Plex holds 2 files or more (#117)
	ImageURLs                                                map[string]string             // type -> Plex URL
	ImageSizes                                               map[string]plex.MeasuredImage // poster|background|logo
	PlexLogos                                                []plex.ArtworkOption          // logos Plex offers (items without one)
	AddedAt, UpdatedAt                                       int64
}

// Version is one file of an item that Plex holds more than once (#117).
type Version struct {
	Resolution string   `json:"resolution"` // "2160p", "1080p", "720p", "SD", "" when unknown
	External   []string `json:"external"`   // full external subtitle tracks' languages, once per track
	Embedded   []string `json:"embedded"`   // full embedded ones, once per language
}

// ResolutionLabel turns Plex's videoResolution into what a person reads.
func ResolutionLabel(v string) string {
	switch strings.ToLower(v) {
	case "":
		return ""
	case "4k":
		return "2160p"
	case "sd":
		return "SD"
	}
	if _, err := strconv.Atoi(v); err == nil {
		return v + "p"
	}
	return v
}

func uniqueSorted(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

func toRow(md plex.Metadata, libKey, parentKey string) row {
	r := row{
		RatingKey: md.RatingKey, LibraryKey: libKey, ParentKey: parentKey, Type: md.Type, GUID: md.GUID,
		Title: md.Title, OriginalTitle: md.OriginalTitle, SortTitle: md.TitleSort, Summary: md.Summary,
		Tagline: md.Tagline, Year: md.Year, OriginallyAvailable: md.OriginallyAvailableAt,
		ContentRating: md.ContentRating, Studio: md.Studio, Thumb: md.Thumb, Art: md.Art,
		AddedAt: md.AddedAt, UpdatedAt: md.UpdatedAt,
	}
	switch md.Type {
	case "season":
		r.SeasonIndex = md.Index
	case "episode":
		r.SeasonIndex, r.EpisodeIndex = md.ParentIndex, md.Index
	}
	var genres, guids, images, audio, subs, embedded, external []string
	for _, g := range md.Genre {
		genres = append(genres, g.Tag)
	}
	for _, g := range md.Guids {
		guids = append(guids, g.ID)
	}
	r.ImageURLs = map[string]string{}
	for _, im := range md.Image {
		images = append(images, im.Type)
		if im.URL != "" {
			if _, seen := r.ImageURLs[im.Type]; !seen {
				r.ImageURLs[im.Type] = im.URL
			}
		}
	}
	for _, media := range md.Media {
		v := Version{Resolution: ResolutionLabel(media.VideoResolution), External: []string{}}
		var vEmbedded []string
		for _, part := range media.Part {
			for _, st := range part.Stream {
				lang := st.LanguageTag
				if lang == "" {
					lang = st.LanguageCode
				}
				switch st.StreamType {
				case 2:
					audio = append(audio, lang)
				case 3:
					subs = append(subs, lang)
					switch {
					case st.Forced:
					case st.Key != "": // sidecar or downloaded
						external = append(external, lang)
						v.External = append(v.External, lang)
					default:
						embedded = append(embedded, lang)
						vEmbedded = append(vEmbedded, lang)
					}
				}
			}
		}
		sort.Strings(v.External)
		v.Embedded = uniqueSorted(vEmbedded)
		r.Versions = append(r.Versions, v)
	}
	if len(r.Versions) < 2 {
		r.Versions = nil
	}
	r.Genres, r.GUIDs, r.Images = uniqueSorted(genres), uniqueSorted(guids), uniqueSorted(images)
	r.AudioLanguages, r.SubtitleLanguages = uniqueSorted(audio), uniqueSorted(subs)
	r.SubtitleEmbedded, r.SubtitleExternal = uniqueSorted(embedded), uniqueSorted(external)
	return r
}

func toJSONMap(m map[string]string) string {
	if m == nil {
		return "{}"
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func sizesJSON(m map[string]plex.MeasuredImage) string {
	if m == nil {
		return "{}"
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func optionsJSON(v []plex.ArtworkOption) string {
	if v == nil {
		return "[]"
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func versionsJSON(v []Version) string {
	if v == nil {
		return "[]"
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func toJSON(v []string) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func (m *Manager) saveRows(ctx context.Context, scanID int64, rows []row) error {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO items (rating_key, library_key, parent_key, type, guid, title,
		original_title, sort_title, summary, tagline, year, originally_available, content_rating, studio,
		season_index, episode_index, thumb, art, genres, guids, images, image_urls, image_sizes, plex_logos, audio_languages, subtitle_languages,
		subtitle_embedded, subtitle_external, versions, plex_added_at, plex_updated_at, scan_id, scanned_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(rating_key) DO UPDATE SET library_key = excluded.library_key, parent_key = excluded.parent_key,
			type = excluded.type, guid = excluded.guid, title = excluded.title, original_title = excluded.original_title,
			sort_title = excluded.sort_title, summary = excluded.summary, tagline = excluded.tagline, year = excluded.year,
			originally_available = excluded.originally_available, content_rating = excluded.content_rating,
			studio = excluded.studio, season_index = excluded.season_index,
			episode_index = excluded.episode_index, thumb = excluded.thumb, art = excluded.art,
			genres = excluded.genres, guids = excluded.guids, images = excluded.images, image_urls = excluded.image_urls,
			image_sizes = excluded.image_sizes, plex_logos = excluded.plex_logos,
			audio_languages = excluded.audio_languages, subtitle_languages = excluded.subtitle_languages,
			subtitle_embedded = excluded.subtitle_embedded, subtitle_external = excluded.subtitle_external, versions = excluded.versions,
			plex_added_at = excluded.plex_added_at, plex_updated_at = excluded.plex_updated_at,
			scan_id = excluded.scan_id, scanned_at = excluded.scanned_at`)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	ts := now()
	for _, r := range rows {
		if _, err := stmt.ExecContext(ctx, r.RatingKey, r.LibraryKey, r.ParentKey, r.Type, r.GUID, r.Title,
			r.OriginalTitle, r.SortTitle, r.Summary, r.Tagline, r.Year, r.OriginallyAvailable, r.ContentRating,
			r.Studio, r.SeasonIndex, r.EpisodeIndex, r.Thumb, r.Art, toJSON(r.Genres), toJSON(r.GUIDs), toJSON(r.Images), toJSONMap(r.ImageURLs), sizesJSON(r.ImageSizes), optionsJSON(r.PlexLogos),
			toJSON(r.AudioLanguages), toJSON(r.SubtitleLanguages),
			toJSON(r.SubtitleEmbedded), toJSON(r.SubtitleExternal), versionsJSON(r.Versions), r.AddedAt, r.UpdatedAt, scanID, ts); err != nil {
			return fmt.Errorf("save item %s: %w", r.RatingKey, err)
		}
	}
	return tx.Commit()
}

// Library is the API view of a scanned library.
type Library struct {
	Key       string         `json:"key"`
	Title     string         `json:"title"`
	Type      string         `json:"type"`
	Language  string         `json:"language"`
	ScannedAt *string        `json:"scanned_at"`
	Counts    map[string]int `json:"counts"`
}

// Libraries lists the scanned libraries with item counts per type.
func (m *Manager) Libraries(ctx context.Context) ([]Library, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT key, title, type, language, scanned_at FROM libraries ORDER BY title`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	libs := []Library{}
	idx := map[string]int{}
	for rows.Next() {
		var l Library
		var scanned sql.NullString
		if err := rows.Scan(&l.Key, &l.Title, &l.Type, &l.Language, &scanned); err != nil {
			return nil, err
		}
		if scanned.Valid {
			l.ScannedAt = &scanned.String
		}
		l.Counts = map[string]int{}
		idx[l.Key] = len(libs)
		libs = append(libs, l)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	counts, err := m.db.QueryContext(ctx, `SELECT library_key, type, COUNT(*) FROM items GROUP BY library_key, type`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = counts.Close() }()
	for counts.Next() {
		var key, typ string
		var n int
		if err := counts.Scan(&key, &typ, &n); err != nil {
			return nil, err
		}
		if i, ok := idx[key]; ok {
			libs[i].Counts[typ] = n
		}
	}
	return libs, counts.Err()
}

// RefreshItem re-reads one scanned item from Plex (after an edit) and saves
// it under its last scan.
func (m *Manager) RefreshItem(ctx context.Context, ratingKey string) error {
	var libKey, parentKey, typ string
	var scanID int64
	if err := m.db.QueryRowContext(ctx, `SELECT library_key, parent_key, type, scan_id FROM items WHERE rating_key = ?`,
		ratingKey).Scan(&libKey, &parentKey, &typ, &scanID); err != nil {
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
	full.Type = typ // Plex reports collections with their own type names
	prev, err := m.storedSizes(ctx, `rating_key = ?`, ratingKey)
	if err != nil {
		return err
	}
	rw := toRow(full, libKey, parentKey)
	rw.ImageSizes = measure(ctx, pms, rw, prev[ratingKey])
	rw.PlexLogos = plexLogos(ctx, pms, rw)
	if err := m.saveRows(ctx, scanID, []row{rw}); err != nil {
		return err
	}
	m.checkFiles(ctx, []string{ratingKey})
	return nil
}

// checkFiles checks the hard links of the files of rescanned items.
func (m *Manager) checkFiles(ctx context.Context, ratingKeys []string) {
	if m.Files == nil {
		return
	}
	if err := m.Files.CheckItems(ctx, ratingKeys); err != nil && ctx.Err() == nil {
		slog.Warn("hard link check", "items", ratingKeys, "err", err)
	}
}
