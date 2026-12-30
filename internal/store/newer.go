package store

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"io"
	"io/fs"
	"net/url"
	"path/filepath"

	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/version"
)

// writtenByKey names, in app_state, the version of the app that last opened
// the database, so an older build refusing it can say which.
const writtenByKey = "writtenBy"

// Newer says, writing nothing, whether the database at path was made by a
// newer build than this one, and which version of the app last opened it
// when it says (by is "" when it doesn't). A missing file isn't newer, nor is
// one that can't be read or isn't a database: Open says what is wrong with
// it, once the log can keep it.
func Newer(path string) (newer bool, by string, err error) {
	head, wal, err := schemaAt(path)
	if err != nil || head < 0 {
		return false, "", err
	}
	_, latest, err := schemas()
	if err != nil {
		return false, "", err
	}
	if head > latest {
		return true, writtenBy(path), nil
	}
	// A build stopped before its first checkpoint left its migration in the
	// WAL only. The version read immutable is the main file's, older than
	// that, so none is named.
	if wal > latest {
		return true, "", nil
	}
	return false, "", nil
}

// Older says, writing nothing, whether the database at path is at a schema
// from before the baseline, which this build can't move forward, and which
// version of the app last opened it when it says. A new database (schema 0)
// isn't older.
func Older(path string) (older bool, by string, err error) {
	head, wal, err := schemaAt(path)
	// A build stopped before its first checkpoint left its migration in the
	// WAL only: the database is at that schema.
	v := max(head, wal)
	if err != nil || v <= 0 {
		return false, "", err
	}
	base, _, err := schemas()
	if err != nil {
		return false, "", err
	}
	if v >= base {
		return false, "", nil
	}
	// The version read immutable is the main file's, older than the WAL's,
	// so then none is named.
	if wal > head {
		return true, "", nil
	}
	return true, writtenBy(path), nil
}

// schemas is the first schema this build knows, the baseline, and its newest.
func schemas() (base, latest int, err error) {
	migrations, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		return 0, 0, err
	}
	all, err := loadMigrations(migrations)
	if err != nil {
		return 0, 0, err
	}
	return all[0].version, all[len(all)-1].version, nil
}

// schemaAt reads, writing nothing, the schema the database at path is at:
// its header's user_version (sqlite.org/fileformat), and the one its WAL's
// last commit holds (-1 for none). head is -1 for a file that is missing,
// can't be read or isn't a database.
func schemaAt(path string) (head, wal int, err error) {
	f, err := fsx.OpenRead(path)
	if err != nil {
		return -1, -1, nil
	}
	b := make([]byte, 100)
	_, err = io.ReadFull(f, b)
	f.Close()
	if err != nil || string(b[:16]) != "SQLite format 3\x00" {
		return -1, -1, nil
	}
	wal = -1
	if w, ok := walUserVersion(path + "-wal"); ok {
		wal = w
	}
	return int(binary.BigEndian.Uint32(b[60:64])), wal, nil
}

// walUserVersion reads the user_version of the database's first page as the
// WAL's last commit holds it, if it holds one (sqlite.org/fileformat, "The
// WAL File Format"). Frames of an earlier generation carry other salts.
func walUserVersion(path string) (int, bool) {
	f, err := fsx.OpenRead(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	r := bufio.NewReader(f)
	head := make([]byte, 32)
	if _, err := io.ReadFull(r, head); err != nil {
		return 0, false
	}
	if magic := binary.BigEndian.Uint32(head[0:4]); magic&^1 != 0x377f0682 {
		return 0, false
	}
	size := int(binary.BigEndian.Uint32(head[8:12]))
	if size == 1 {
		size = 65536
	}
	if size < 512 || size > 65536 || size&(size-1) != 0 {
		return 0, false
	}
	frame := make([]byte, 24+size)
	pending, committed := -1, -1
	for {
		if _, err := io.ReadFull(r, frame); err != nil {
			break
		}
		if string(frame[8:16]) != string(head[16:24]) {
			break
		}
		if binary.BigEndian.Uint32(frame[0:4]) == 1 {
			pending = int(binary.BigEndian.Uint32(frame[24+60 : 24+64]))
		}
		if binary.BigEndian.Uint32(frame[4:8]) != 0 && pending >= 0 {
			committed = pending
		}
	}
	return committed, committed >= 0
}

// writtenBy reads the version that last opened the database, from the file
// alone: immutable, so SQLite makes no journal or shared-memory file beside it.
func writtenBy(path string) string {
	p := filepath.ToSlash(path)
	if p[0] != '/' {
		p = "/" + p
	}
	// Escaped as dsn does: a # or % in the path would cut it, or change it.
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: p, RawQuery: "mode=ro&immutable=1"}).String())
	if err != nil {
		return ""
	}
	defer db.Close()
	var raw, v string
	if db.QueryRowContext(context.Background(), "SELECT value FROM app_state WHERE key = ?", writtenByKey).Scan(&raw) != nil || json.Unmarshal([]byte(raw), &v) != nil {
		return ""
	}
	return v
}

// noteWriter records this build's version as the one that last opened the
// database.
func (s *Store) noteWriter(ctx context.Context) error {
	raw, _ := json.Marshal(version.Version)
	_, err := s.w.ExecContext(ctx, "INSERT INTO app_state (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value", writtenByKey, string(raw))
	return err
}
