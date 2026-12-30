//go:build !windows

package store

import (
	"database/sql"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func modeOf(t *testing.T, p string) fs.FileMode {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

// A database the app makes, its WAL and SHM, and each copy of it (the one
// kept before a migration, the one a self-update takes) are the person's
// alone: mode 0600.
func TestANewDatabaseAndItsCopiesArePrivate(t *testing.T) {
	ctx := t.Context()
	log := slog.New(slog.DiscardHandler)
	path := filepath.Join(t.TempDir(), "grimoire.db")
	v1 := fstest.MapFS{"0001_a.sql": {Data: []byte("CREATE TABLE a (x INTEGER) STRICT;")}}
	s, err := open(ctx, path, v1, log)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO a VALUES (1)`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		if m := modeOf(t, p); m != 0o600 {
			t.Errorf("%s is made %o", filepath.Base(p), m)
		}
	}
	s.Close()

	v2 := fstest.MapFS{"0001_a.sql": v1["0001_a.sql"], "0002_b.sql": {Data: []byte("CREATE TABLE b (y TEXT) STRICT;")}}
	if s, err = open(ctx, path, v2, log); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if m := modeOf(t, path+".bak-1-2"); m != 0o600 {
		t.Errorf("the copy before a migration is made %o", m)
	}
	copied := filepath.Join(filepath.Dir(path), "copy.db")
	if err := CopyTo(ctx, path, copied); err != nil {
		t.Fatal(err)
	}
	if m := modeOf(t, copied); m != 0o600 {
		t.Errorf("a copy is made %o", m)
	}
}

// A database that is there keeps the access the person gave it.
func TestAnExistingDatabaseKeepsItsMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "grimoire.db")
	s, err := Open(t.Context(), path, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(t.Context(), path, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if m := modeOf(t, path); m != 0o640 {
		t.Errorf("the database was given %o", m)
	}
}
