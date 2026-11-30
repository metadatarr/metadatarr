// Package storetest opens migrated SQLite databases for tests.
package storetest

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/metadatarr/metadatarr/internal/store"
)

var (
	once     sync.Once
	template []byte
	tmplErr  error
)

// Open returns a fresh, fully migrated database in t.TempDir(), closed at the
// end of the test. Migrations run once per test binary (they are slow under
// -race); each call copies the resulting file.
func Open(t testing.TB) *sql.DB {
	t.Helper()
	once.Do(func() {
		dir, err := os.MkdirTemp("", "storetest")
		if err != nil {
			tmplErr = err
			return
		}
		defer func() { _ = os.RemoveAll(dir) }()
		path := filepath.Join(dir, store.FileName)
		db, err := store.Open(context.Background(), path)
		if err != nil {
			tmplErr = err
			return
		}
		if tmplErr = db.Close(); tmplErr != nil { // checkpoints the WAL into the file
			return
		}
		template, tmplErr = os.ReadFile(path)
	})
	if tmplErr != nil {
		t.Fatal(tmplErr)
	}
	path := filepath.Join(t.TempDir(), store.FileName)
	if err := os.WriteFile(path, template, 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(context.Background(), path) // nothing left to migrate
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}
