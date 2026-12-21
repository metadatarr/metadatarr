package store

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
)

func TestOpenCreatesDatabaseAndMigrates(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), FileName)

	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM settings`).Scan(&n); err != nil {
		t.Fatalf("settings table missing: %v", err)
	}
}

func TestMigrateIsIdempotent(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), FileName)

	for i := range 3 {
		db, err := Open(ctx, dbPath)
		if err != nil {
			t.Fatalf("Open #%d: %v", i, err)
		}
		if err := Migrate(ctx, db); err != nil {
			t.Fatalf("Migrate #%d: %v", i, err)
		}
		_ = db.Close()
	}

	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	migrations, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	var applied int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&applied); err != nil {
		t.Fatal(err)
	}
	if applied != len(migrations) {
		t.Fatalf("applied %d migrations, want %d", applied, len(migrations))
	}
}

func TestOpenFailsOnUnwritableDir(t *testing.T) {
	_, err := Open(context.Background(), filepath.Join(t.TempDir(), "missing", "dir", FileName))
	if err == nil {
		t.Fatal("expected an error for a non-existent directory")
	}
}

// Transactions that read and then write wait for one another (#266).
func TestConcurrentReadThenWrite(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), FileName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(ctx, `CREATE TABLE n (v INTEGER); INSERT INTO n VALUES (0)`); err != nil {
		t.Fatal(err)
	}
	add := func() error {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		var v int
		if err := tx.QueryRowContext(ctx, `SELECT v FROM n`).Scan(&v); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE n SET v = ?`, v+1); err != nil {
			return err
		}
		return tx.Commit()
	}
	const workers, each = 4, 25
	errs := make(chan error, workers*each)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for range each {
				errs <- add()
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	var v int
	if err := db.QueryRowContext(ctx, `SELECT v FROM n`).Scan(&v); err != nil || v != workers*each {
		t.Fatalf("v = %d, %v, want %d", v, err, workers*each)
	}
}
