// Package hardlink finds the films' and episodes' files that have no hard link
// (#287): a file imported from a torrent should share its data with the
// torrent client's copy. It only reads each file's information (size and link
// count), never its content, and never writes: not to the disk, not to Plex.
//
// The feature is on when a folder of the Plex libraries is there, at the same
// path as in Plex.
package hardlink

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/metadatarr/metadatarr/internal/plex"
)

// States of a file. An item's state is the first of these that one of its
// files has, in the order of priority.
const (
	Unlinked  = "unlinked"  // the link count is 1
	Missing   = "missing"   // its folder is there, the file is not
	Unchecked = "unchecked" // its folder is not there, or the file could not be read
	Ignored   = "ignored"   // unlinked, and the user said no link is needed
	Linked    = "linked"    // the link count is 2 or more
)

var priority = []string{Unlinked, Missing, Unchecked, Ignored, Linked}

const pageSize = 500

// ErrOff is returned when no library folder is in the container.
var ErrOff = errors.New("the media folders are not in the container")

// ServerFunc returns a client for the selected Plex server.
type ServerFunc func(ctx context.Context) (*plex.PMS, error)

// Checker checks the files' hard links and keeps the results.
type Checker struct {
	db     *sql.DB
	server ServerFunc

	run     sync.Mutex // one check at a time, one file at a time
	mu      sync.Mutex
	running bool
}

// New returns a Checker.
func New(db *sql.DB, server ServerFunc) *Checker {
	return &Checker{db: db, server: server}
}

// Folder is a folder of a Plex library.
type Folder struct {
	LibraryKey string `json:"-"`
	Library    string `json:"library"`
	Path       string `json:"path"`
	Found      bool   `json:"found"`
	Files      int    `json:"files"`
	Unlinked   int    `json:"unlinked"`
	checkedAt  string
}

// found says whether a folder is there. An empty one (a disk that is not
// mounted leaves its mount point empty) is not.
func found(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	names, err := f.Readdirnames(1)
	return len(names) > 0 && (err == nil || errors.Is(err, io.EOF))
}

// File is one file of a movie or an episode.
type File struct {
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	Links uint64 `json:"links"`
	State string `json:"state"`
	// IgnoredAt: when the user said no link is needed.
	IgnoredAt string `json:"ignored_at,omitempty"`
	// Folder: the library folder that is not in the container (unchecked).
	Folder string `json:"folder,omitempty"`
}

// Summary is what a movie or an episode has.
type Summary struct {
	State         string   `json:"state"`
	Files         int      `json:"files"`
	UnlinkedFiles int      `json:"unlinked_files"`
	Size          int64    `json:"size"`
	UnlinkedSize  int64    `json:"unlinked_size"`
	Paths         []string `json:"paths,omitempty"` // the files without a hard link
}

// Status is what the settings show.
type Status struct {
	Active    bool     `json:"active"`
	Checking  bool     `json:"checking"`
	CheckedAt string   `json:"checked_at,omitempty"`
	Folders   []Folder `json:"folders"`
	Unlinked  int      `json:"unlinked"` // movies and episodes with a file without a hard link
}

// Folders returns the library folders known from the last check, with whether
// each is there now.
func (c *Checker) Folders(ctx context.Context) ([]Folder, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT library_key, library, path, checked_at FROM media_folders
		ORDER BY library COLLATE NOCASE, path`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Folder{}
	for rows.Next() {
		var f Folder
		if err := rows.Scan(&f.LibraryKey, &f.Library, &f.Path, &f.checkedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Found = found(out[i].Path)
	}
	return out, nil
}

// Active says whether one of the library folders is there.
func (c *Checker) Active(ctx context.Context) (bool, error) {
	folders, err := c.Folders(ctx)
	return slices.ContainsFunc(folders, func(f Folder) bool { return f.Found }), err
}

// Refresh reads the libraries' folders from Plex and keeps them.
func (c *Checker) Refresh(ctx context.Context) error {
	pms, err := c.server(ctx)
	if err != nil {
		return err
	}
	_, err = c.refresh(ctx, pms)
	return err
}

func (c *Checker) refresh(ctx context.Context, pms *plex.PMS) ([]plex.Section, error) {
	all, err := pms.Sections(ctx)
	if err != nil {
		return nil, err
	}
	sections := slices.DeleteFunc(all, func(s plex.Section) bool { return s.Type != "movie" && s.Type != "show" })
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	checked := map[[2]string]string{}
	rows, err := tx.QueryContext(ctx, `SELECT library_key, path, checked_at FROM media_folders`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var key, path, at string
		if err := rows.Scan(&key, &path, &at); err != nil {
			_ = rows.Close()
			return nil, err
		}
		checked[[2]string{key, path}] = at
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM media_folders`); err != nil {
		return nil, err
	}
	for _, s := range sections {
		for _, l := range s.Location {
			path := filepath.Clean(l.Path)
			if !filepath.IsAbs(path) || path == "/" {
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO media_folders (library_key, library, path, checked_at)
				VALUES (?, ?, ?, ?)`, s.Key, s.Title, path, checked[[2]string{s.Key, path}]); err != nil {
				return nil, err
			}
		}
	}
	return sections, tx.Commit()
}

// Status returns the folders and their counts.
func (c *Checker) Status(ctx context.Context) (Status, error) {
	folders, err := c.Folders(ctx)
	if err != nil {
		return Status{}, err
	}
	// Two libraries may read the same folder: it is listed once.
	slices.SortStableFunc(folders, func(a, b Folder) int { return strings.Compare(a.Path, b.Path) })
	folders = slices.CompactFunc(folders, func(a, b Folder) bool { return a.Path == b.Path })
	st := Status{Folders: folders, Checking: c.Checking()}
	for _, f := range folders {
		st.Active = st.Active || f.Found
		st.CheckedAt = max(st.CheckedAt, f.checkedAt)
	}
	rows, err := c.db.QueryContext(ctx, `SELECT f.rating_key, f.path, f.state = ? AND i.rating_key IS NULL
		FROM file_links f LEFT JOIN link_ignored i ON i.rating_key = f.rating_key AND i.path = f.path AND i.size = f.size`, Unlinked)
	if err != nil {
		return Status{}, err
	}
	defer func() { _ = rows.Close() }()
	items := map[string]bool{}
	seen := map[string]bool{}
	for rows.Next() {
		var key, path string
		var unlinked bool
		if err := rows.Scan(&key, &path, &unlinked); err != nil {
			return Status{}, err
		}
		if unlinked {
			items[key] = true
		}
		counted := seen[path] // two items may hold the same file (a multi-episode file)
		seen[path] = true
		for i := range st.Folders {
			f := &st.Folders[i]
			if !counted && under(path, f.Path) {
				f.Files++
				if unlinked {
					f.Unlinked++
				}
			}
		}
	}
	st.Unlinked = len(items)
	return st, rows.Err()
}

func under(path, folder string) bool {
	return strings.HasPrefix(filepath.Clean(path), folder+string(filepath.Separator))
}

// Checking says whether a check started by Start is running.
func (c *Checker) Checking() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.running
}

// Start checks every file in the background, on go (which tracks the worker).
// It does nothing when such a check is already running.
func (c *Checker) Start(ctx context.Context, spawn func(func())) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running {
		return
	}
	c.running = true
	spawn(func() {
		defer func() {
			c.mu.Lock()
			c.running = false
			c.mu.Unlock()
		}()
		if err := c.Check(ctx, nil); err != nil && ctx.Err() == nil {
			slog.Warn("hard link check", "err", err)
		}
	})
}

// stat reads one file's information.
func stat(path string, size int64, folders []Folder) File {
	f := File{Path: path, Size: size, State: Unchecked}
	clean := filepath.Clean(path)
	in := slices.ContainsFunc(folders, func(d Folder) bool { return d.Found && under(clean, d.Path) })
	if !in {
		return f
	}
	info, err := os.Stat(clean)
	switch {
	case errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR):
		f.State = Missing
	case err != nil || !info.Mode().IsRegular():
	default:
		f.Size, f.Links = info.Size(), linkCount(info)
		switch {
		case f.Links == 1:
			f.State = Unlinked
		case f.Links > 1:
			f.State = Linked
		}
	}
	return f
}

// filesOf checks the files of one listed movie or episode.
func filesOf(md plex.Metadata, folders []Folder) []File {
	var out []File
	for _, m := range md.Media {
		for _, p := range m.Part {
			if p.File != "" && !slices.ContainsFunc(out, func(f File) bool { return f.Path == p.File }) {
				out = append(out, stat(p.File, p.Size, folders))
			}
		}
	}
	return out
}

// Check checks every file of the movies and episodes of the given libraries
// (nil: all of them). With no folder in the container, it reads no file and
// forgets the former results.
func (c *Checker) Check(ctx context.Context, libraryKeys []string) error {
	c.run.Lock()
	defer c.run.Unlock()
	pms, err := c.server(ctx)
	if err != nil {
		return err
	}
	sections, err := c.refresh(ctx, pms)
	if err != nil {
		return err
	}
	folders, err := c.Folders(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(folders, func(f Folder) bool { return f.Found }) {
		_, err := c.db.ExecContext(ctx, `DELETE FROM file_links`)
		return err
	}
	for _, s := range sections {
		if libraryKeys != nil && !slices.Contains(libraryKeys, s.Key) {
			continue
		}
		typ := plex.TypeMovie
		if s.Type == "show" {
			typ = plex.TypeEpisode
		}
		files := map[string][]File{}
		for start := 0; ; {
			page, total, err := pms.Items(ctx, s.Key, typ, start, pageSize)
			if err != nil {
				return err
			}
			for _, md := range page {
				if err := ctx.Err(); err != nil {
					return err
				}
				files[md.RatingKey] = filesOf(md, folders)
			}
			start += len(page)
			if len(page) == 0 || start >= total {
				break
			}
		}
		if err := c.save(ctx, s.Key, nil, files); err != nil {
			return fmt.Errorf("library %q: %w", s.Title, err)
		}
		if _, err := c.db.ExecContext(ctx, `UPDATE media_folders SET checked_at = ? WHERE library_key = ?`,
			time.Now().UTC().Format(time.RFC3339), s.Key); err != nil {
			return err
		}
	}
	return nil
}

// CheckItems checks the files of the given items: a movie, an episode, or the
// episodes of a show or season.
func (c *Checker) CheckItems(ctx context.Context, ratingKeys []string) error {
	c.run.Lock()
	defer c.run.Unlock()
	folders, err := c.Folders(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(folders, func(f Folder) bool { return f.Found }) {
		return nil
	}
	pms, err := c.server(ctx)
	if err != nil {
		return err
	}
	for _, key := range ratingKeys {
		var typ string
		err := c.db.QueryRowContext(ctx, `SELECT type FROM items WHERE rating_key = ?`, key).Scan(&typ)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		var list []plex.Metadata
		switch typ {
		case "movie", "episode":
			md, err := pms.Item(ctx, key)
			if err != nil {
				return err
			}
			list = []plex.Metadata{md}
		case "show":
			list, err = pms.AllLeaves(ctx, key)
		case "season":
			list, err = pms.Children(ctx, key)
		default:
			continue
		}
		if err != nil {
			return err
		}
		files := map[string][]File{}
		for _, md := range list {
			files[md.RatingKey] = filesOf(md, folders)
		}
		keys := make([]string, 0, len(files))
		for k := range files {
			keys = append(keys, k)
		}
		if err := c.save(ctx, "", keys, files); err != nil {
			return err
		}
	}
	return nil
}

// save replaces the results of a library's items, or of the given items. Files
// of items Metadatarr has not scanned are left out.
func (c *Checker) save(ctx context.Context, libraryKey string, ratingKeys []string, files map[string][]File) error {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if libraryKey != "" {
		if _, err := tx.ExecContext(ctx, `DELETE FROM file_links WHERE rating_key IN
			(SELECT rating_key FROM items WHERE library_key = ?)`, libraryKey); err != nil {
			return err
		}
	}
	for _, k := range ratingKeys {
		if _, err := tx.ExecContext(ctx, `DELETE FROM file_links WHERE rating_key = ?`, k); err != nil {
			return err
		}
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO file_links (rating_key, path, size, links, state)
		SELECT ?, ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM items WHERE rating_key = ?)`)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for key, list := range files {
		for _, f := range list {
			if _, err := stmt.ExecContext(ctx, key, f.Path, f.Size, int64(f.Links), f.State, key); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// Files returns the checked files of a movie or an episode.
func (c *Checker) Files(ctx context.Context, ratingKey string) ([]File, error) {
	byItem, err := c.files(ctx, `WHERE f.rating_key = ?`, ratingKey)
	return byItem[ratingKey], err
}

func (c *Checker) files(ctx context.Context, where string, args ...any) (map[string][]File, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT f.rating_key, f.path, f.size, f.links,
			CASE WHEN f.state = '`+Unlinked+`' AND i.rating_key IS NOT NULL THEN '`+Ignored+`' ELSE f.state END,
			CASE WHEN f.state = '`+Unlinked+`' THEN COALESCE(i.ignored_at, '') ELSE '' END
		FROM file_links f LEFT JOIN link_ignored i ON i.rating_key = f.rating_key AND i.path = f.path AND i.size = f.size
		`+where+` ORDER BY f.rating_key, f.size DESC, f.path`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string][]File{}
	for rows.Next() {
		var key string
		var f File
		if err := rows.Scan(&key, &f.Path, &f.Size, &f.Links, &f.State, &f.IgnoredAt); err != nil {
			return nil, err
		}
		out[key] = append(out[key], f)
	}
	return out, rows.Err()
}

// MissingFolders sets, on each unchecked file, the library folder it is in
// that is not in the container.
func (c *Checker) MissingFolders(ctx context.Context, files []File) error {
	folders, err := c.Folders(ctx)
	if err != nil {
		return err
	}
	for i := range files {
		for _, d := range folders {
			if files[i].State == Unchecked && !d.Found && under(files[i].Path, d.Path) {
				files[i].Folder = d.Path
			}
		}
	}
	return nil
}

// Summaries returns every checked movie and episode, by rating key.
func (c *Checker) Summaries(ctx context.Context) (map[string]Summary, error) {
	byItem, err := c.files(ctx, "")
	if err != nil {
		return nil, err
	}
	out := make(map[string]Summary, len(byItem))
	for key, files := range byItem {
		s := Summary{Files: len(files), State: Linked}
		best := len(priority) - 1
		for _, f := range files {
			s.Size += f.Size
			best = min(best, slices.Index(priority, f.State))
			if f.State == Unlinked {
				s.UnlinkedFiles++
				s.UnlinkedSize += f.Size
				s.Paths = append(s.Paths, f.Path)
			}
		}
		s.State = priority[max(best, 0)]
		out[key] = s
	}
	return out, nil
}

// Row names one file of an item.
type Row struct {
	Key  string `json:"rating_key"`
	Path string `json:"path"`
}

// Rows are the files without a hard link of the given items (a show's or a
// season's are its episodes').
func (c *Checker) Rows(ctx context.Context, ratingKeys []string) ([]Row, error) {
	out := []Row{}
	seen := map[Row]bool{}
	for _, key := range ratingKeys {
		byItem, err := c.files(ctx, `WHERE f.rating_key IN (SELECT rating_key FROM items
			WHERE rating_key = ?1 OR parent_key = ?1 OR parent_key IN (SELECT rating_key FROM items WHERE parent_key = ?1))`, key)
		if err != nil {
			return nil, err
		}
		for k, files := range byItem {
			for _, f := range files {
				r := Row{k, f.Path}
				if f.State == Unlinked && !seen[r] {
					seen[r] = true
					out = append(out, r)
				}
			}
		}
	}
	slices.SortFunc(out, func(a, b Row) int {
		return strings.Compare(a.Key+"\x00"+a.Path, b.Key+"\x00"+b.Path)
	})
	return out, nil
}

// Ignore says that no link is needed for these files (on), or flags them
// again. Kept for the file as it is now: once replaced, it is checked again.
func (c *Checker) Ignore(ctx context.Context, rows []Row, on bool) error {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, r := range rows {
		if on {
			_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO link_ignored (rating_key, path, size, ignored_at)
				SELECT rating_key, path, size, ? FROM file_links WHERE rating_key = ? AND path = ?`,
				time.Now().UTC().Format(time.RFC3339), r.Key, r.Path)
		} else {
			_, err = tx.ExecContext(ctx, `DELETE FROM link_ignored WHERE rating_key = ? AND path = ?`, r.Key, r.Path)
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}
