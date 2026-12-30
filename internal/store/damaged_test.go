package store

import (
	"bytes"
	"database/sql"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

// A file that is no database, and a database whose first page no longer
// holds together, are told as damaged from the error that opening them
// gives; an error of another kind is not.
func TestADamagedDatabaseIsTold(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	t.Run("no database", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "grimoire.db")
		if err := os.WriteFile(path, bytes.Repeat([]byte("no database "), 1024), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := Open(t.Context(), path, log)
		if err == nil || !Damaged(err) {
			t.Errorf("Open = %v; want an error told as damaged", err)
		}
	})
	t.Run("a page written over", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "grimoire.db")
		s, err := Open(t.Context(), path, log)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		// The header stays; what follows it on the first page, the root of
		// the schema, is written over.
		f, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteAt(bytes.Repeat([]byte{0xff}, 2048), 100); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		_, err = Open(t.Context(), path, log)
		if err == nil || !Damaged(err) {
			t.Errorf("Open = %v; want an error told as damaged", err)
		}
	})
	if Damaged(fs.ErrNotExist) || Damaged(nil) {
		t.Error("an error that isn't SQLite's is told as damaged")
	}
}

// A write SQLite has no room for is told as a full database; a damaged file
// isn't, nor is an error of another kind. The room is held here by a page
// limit, which SQLite answers as it answers a full drive.
func TestAFullDatabaseIsTold(t *testing.T) {
	db, err := sql.Open("sqlite", dsn(filepath.Join(t.TempDir(), "full.db"), false))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("CREATE TABLE t (b BLOB)"); err != nil {
		t.Fatal(err)
	}
	var pages int
	if err := db.QueryRow("PRAGMA max_page_count = 8").Scan(&pages); err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("INSERT INTO t VALUES (zeroblob(1 << 20))")
	if err == nil || !Full(err) || Damaged(err) {
		t.Errorf("a write past the page limit = %v; want an error told as full, not as damaged", err)
	}
	if Full(fs.ErrNotExist) || Full(nil) {
		t.Error("an error that isn't SQLite's is told as full")
	}
}
