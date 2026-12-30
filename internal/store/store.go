// Package store opens the app's SQLite database and keeps its schema current.
//
// It owns connections, migrations and transactions, not tables: each table has
// one owning package that writes it (docs/architecture.md, "Packages"). Only
// this package imports the SQLite driver.
//
// Writes go through one connection and begin with BEGIN IMMEDIATE, so writers
// queue instead of failing with "database is locked"; reads use their own
// read-only pool and never wait for the writer (WAL). A connection of its own
// copies the WAL into the database, so no write waits for that either.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Store is an open database.
type Store struct {
	path    string
	w       *sql.DB
	r       *sql.DB
	version int

	c     *sql.DB       // checkpoints
	wrote chan struct{} // a write committed since the last checkpoint
	stop  context.CancelFunc
	done  sync.WaitGroup
}

// ErrTooNew is returned when the database was made by a newer build.
var ErrTooNew = errors.New("database is newer than this build")

// ErrTooOld is returned when the database is at a schema from before the
// baseline, which this build can't move forward.
var ErrTooOld = errors.New("database is older than this build can move forward")

// BaselineRelease is the newest release that moves any database from v0.9.0
// on up to the baseline (migrations/0023_baseline.sql); one older is opened in
// it once first.
const BaselineRelease = "v0.12.6"

// Open opens (or creates) the database at path and migrates it to the newest
// schema. Before migrating an existing database it keeps a copy beside it.
func Open(ctx context.Context, path string, log *slog.Logger) (*Store, error) {
	migrations, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		return nil, err
	}
	s, err := open(ctx, path, migrations, log)
	if err != nil {
		return nil, err
	}
	if err := s.noteWriter(ctx); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func open(ctx context.Context, path string, migrations fs.FS, log *slog.Logger) (*Store, error) {
	if err := private(path); err != nil {
		return nil, fmt.Errorf("opening %s: %w", path, err)
	}
	w, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	w.SetMaxIdleConns(1)
	w.SetConnMaxLifetime(0)
	s := &Store{path: path, w: w}
	if err := w.PingContext(ctx); err != nil {
		w.Close()
		return nil, fmt.Errorf("opening %s: %w", path, err)
	}
	if err := s.migrate(ctx, migrations, log); err != nil {
		w.Close()
		return nil, err
	}
	r, err := sql.Open("sqlite", dsn(path, true))
	if err != nil {
		w.Close()
		return nil, err
	}
	r.SetMaxOpenConns(4)
	r.SetMaxIdleConns(4)
	s.r = r
	// Read-only too: a checkpoint changes no data, and this one can't.
	c, err := sql.Open("sqlite", dsn(path, true))
	if err != nil {
		r.Close()
		w.Close()
		return nil, err
	}
	c.SetMaxOpenConns(1)
	s.c = c
	s.wrote = make(chan struct{}, 1)
	s.wrote <- struct{}{} // what the migrations wrote
	cctx, stop := context.WithCancel(context.WithoutCancel(ctx))
	s.stop = stop
	s.done.Go(func() { s.checkpoints(cctx, log) })
	return s, nil
}

// private puts an empty file at path, the person's alone (mode 0600; Windows
// gives it the folder's access), when nothing is there: SQLite reads an empty
// file as a new database, fills one with VACUUM INTO, and gives a database's
// WAL and SHM its mode. A file that is there keeps its access.
func private(path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return f.Close()
}

// checkpointGap is the least time between two checkpoints, each a copy of
// what the WAL holds into the database and a sync of both files.
const checkpointGap = 100 * time.Millisecond

// checkpoints copies the WAL into the database a moment after writes, until
// ctx ends. SQLite's own checkpoint runs inside the commit that takes the WAL
// past 1,000 pages, holding the one writer while it copies 4 MB and syncs
// twice: on a busy disk, half a second and more that a one-row write waited.
// A PASSIVE checkpoint takes no lock a writer needs.
func (s *Store) checkpoints(ctx context.Context, log *slog.Logger) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.wrote:
		}
		if _, err := s.c.ExecContext(ctx, "PRAGMA wal_checkpoint(PASSIVE)"); err != nil && ctx.Err() == nil {
			log.Warn("couldn't copy the WAL into the database", "component", "store", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(checkpointGap):
		}
	}
}

// dsn builds a modernc.org/sqlite name. The path goes in a file: URI so that
// spaces and other characters in Windows paths survive.
func dsn(path string, readOnly bool) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // C:/x becomes /C:/x, as SQLite's URIs want on Windows
	}
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Add("_pragma", "foreign_keys(ON)")
	q.Add("_pragma", "temp_store(MEMORY)")
	// Page cache per connection, in KiB. The writer and the four readers must
	// stay inside the idle memory budget (docs/performance.md), and the
	// checkpoints' connection reads only the schema; the OS file cache holds the
	// rest.
	if readOnly {
		q.Add("_pragma", "cache_size(-4096)")
		q.Add("_pragma", "query_only(ON)")
	} else {
		q.Add("_pragma", "cache_size(-8192)")
		q.Add("_pragma", "wal_autocheckpoint(0)") // checkpoints does it
		q.Set("_txlock", "immediate")
	}
	return (&url.URL{Scheme: "file", Path: p, RawQuery: q.Encode()}).String()
}

// Read is the read-only pool, for queries.
func (s *Store) Read() *sql.DB { return s.r }

// Write runs fn in a write transaction, committed when fn returns nil. Keep it
// short: never wait on the network or on large file work inside one.
func (s *Store) Write(ctx context.Context, fn func(*sql.Tx) error) (err error) {
	tx, err := s.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if p := recover(); p != nil {
			tx.Rollback()
			panic(p)
		}
		if err != nil {
			tx.Rollback()
		}
	}()
	if err = fn(tx); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	select {
	case s.wrote <- struct{}{}:
	default:
	}
	return nil
}

// Close optimises and closes the database; the WAL is checkpointed into the
// main file so the folder can be copied as it is.
func (s *Store) Close() error {
	s.stopCheckpoints()
	errs := []error{s.c.Close()}
	if s.r != nil {
		errs = append(errs, s.r.Close())
	}
	ctx := context.Background()
	if _, err := s.w.ExecContext(ctx, "PRAGMA optimize"); err != nil {
		errs = append(errs, err)
	}
	if _, err := s.w.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		errs = append(errs, err)
	}
	errs = append(errs, s.w.Close())
	return errors.Join(errs...)
}

// stopCheckpoints stops checkpoints and waits for one under way.
func (s *Store) stopCheckpoints() {
	s.stop()
	s.done.Wait()
}

// CopyTo copies the database at path to dst as it is, what its WAL holds
// included, without migrating it: the copy a self-update puts back when the
// new build doesn't start (docs/architecture.md, "Migrations"). dst must not
// exist.
func CopyTo(ctx context.Context, path, dst string) error {
	// Not query_only, which refuses VACUUM INTO; it changes nothing here.
	db, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		return err
	}
	defer db.Close()
	if err := private(dst); err != nil {
		return fmt.Errorf("copying %s: %w", filepath.Base(path), err)
	}
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", dst); err != nil {
		return fmt.Errorf("copying %s: %w", filepath.Base(path), err)
	}
	return nil
}
