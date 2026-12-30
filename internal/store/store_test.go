package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"testing/synctest"
	"time"
)

func openTest(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(t.Context(), path, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestOpenCreatesTheNewestSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "with space", "grimoire.db")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	s := openTest(t, path)
	defer s.Close()
	all, err := loadMigrations(mustSub(t))
	if err != nil {
		t.Fatal(err)
	}
	if latest := all[len(all)-1].version; s.version != latest {
		t.Fatalf("version = %d, want %d", s.version, latest)
	}
	var mode string
	if err := s.Read().QueryRowContext(t.Context(), "PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode = %q, %v", mode, err)
	}
	var fk int
	if err := s.Read().QueryRowContext(t.Context(), "PRAGMA foreign_keys").Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys = %d, %v", fk, err)
	}
	var favourites string
	if err := s.Read().QueryRowContext(t.Context(), "SELECT name FROM collections WHERE builtin = 'favourites'").Scan(&favourites); err != nil {
		t.Fatalf("Favourites missing: %v", err)
	}
}

func mustSub(t *testing.T) fstest.MapFS {
	t.Helper()
	out := fstest.MapFS{}
	entries, err := migrationFiles.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		b, err := migrationFiles.ReadFile("migrations/" + e.Name())
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = &fstest.MapFile{Data: b}
	}
	return out
}

func TestReopenIsANoOp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "grimoire.db")
	openTest(t, path).Close()
	s := openTest(t, path)
	defer s.Close()
	if matches, _ := filepath.Glob(path + ".bak-*"); len(matches) != 0 {
		t.Fatalf("no migration ran, so no copy should exist: %v", matches)
	}
}

func TestReadPoolCannotWrite(t *testing.T) {
	s := openTest(t, filepath.Join(t.TempDir(), "grimoire.db"))
	defer s.Close()
	_, err := s.Read().ExecContext(t.Context(), "INSERT INTO app_state (key, value) VALUES ('a', '1')")
	if err == nil {
		t.Fatal("the read pool accepted a write")
	}
}

func TestWriteCommitsAndRollsBack(t *testing.T) {
	ctx := t.Context()
	s := openTest(t, filepath.Join(t.TempDir(), "grimoire.db"))
	defer s.Close()
	err := s.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO app_state (key, value) VALUES ('kept', '1')")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	err = s.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO app_state (key, value) VALUES ('dropped', '1')"); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	var n int
	if err := s.Read().QueryRowContext(ctx, "SELECT count(*) FROM app_state WHERE key <> 'writtenBy'").Scan(&n); err != nil || n != 1 {
		t.Fatalf("rows = %d, %v; want only the committed one", n, err)
	}
}

// A write leaves copying the WAL into the database to the checkpoints'
// connection: SQLite's own checkpoint, in the commit that took the WAL past
// 1,000 pages, held the writer for two syncs, which a slow disk made half a
// second and more. The database file grows only when the WAL is copied in.
func TestAWriteLeavesTheCheckpointToItsOwnConnection(t *testing.T) {
	big := func(t *testing.T, s *Store) {
		t.Helper()
		// The bubble's own context, inside one.
		ctx := t.Context()
		err := s.Write(ctx, func(tx *sql.Tx) error { // 8 MB, 2,000 pages
			_, err := tx.ExecContext(ctx, `CREATE TABLE big (b BLOB);
				WITH n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 2000)
				INSERT INTO big SELECT randomblob(4000) FROM n`)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	size := func(t *testing.T, path string) int64 {
		t.Helper()
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return fi.Size()
	}
	t.Run("not the writer", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "grimoire.db")
		s := openTest(t, path)
		defer s.Close()
		s.stopCheckpoints()
		was := size(t, path)
		big(t, s)
		if now := size(t, path); now != was {
			t.Fatalf("the write copied the WAL into the database: %d bytes, then %d", was, now)
		}
	})
	t.Run("but soon after it", func(t *testing.T) {
		// In a bubble: the checkpoint's wait is the bubble's clock, and Wait
		// returns once the goroutine has copied and waits again.
		synctest.Test(t, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "grimoire.db")
			s := openTest(t, path)
			defer s.Close()
			time.Sleep(checkpointGap) // what opening left in the WAL goes in first
			synctest.Wait()
			was := size(t, path)
			big(t, s)
			time.Sleep(checkpointGap)
			synctest.Wait()
			if now := size(t, path); now < was+8_000_000 {
				t.Fatalf("the WAL wasn't copied into the database: %d bytes, then %d", was, now)
			}
		})
	})
}

func TestSchemaChecksHold(t *testing.T) {
	ctx := t.Context()
	s := openTest(t, filepath.Join(t.TempDir(), "grimoire.db"))
	defer s.Close()
	good := []string{
		"INSERT INTO roots (id, path, label, main, position, added_ms) VALUES ('r0000000a', '/models', 'models', 1, 0, 0)",
		"INSERT INTO models (root_id, rel_path, name, size, mtime_ms, added_ms, seen_ms) VALUES ('r0000000a', 'a', 'a', 1, 0, 0, 0)",
	}
	for _, q := range good {
		if err := s.Write(ctx, func(tx *sql.Tx) error { _, err := tx.ExecContext(ctx, q); return err }); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	bad := []string{
		"INSERT INTO app_state (key, value) VALUES ('x', 'not json')",
		"INSERT INTO roots (id, path, label, position, added_ms) VALUES ('root2', '/other', 'other', 1, 0)",
		"INSERT INTO roots (id, path, label, main, position, added_ms) VALUES ('r0000000b', '/other', 'other', 1, 1, 0)",
		"INSERT INTO roots (id, path, label, position, added_ms) VALUES ('r0000000b', '/other', 'MODELS', 1, 0)",
		"INSERT INTO models (root_id, rel_path, name, size, mtime_ms, added_ms, seen_ms) VALUES ('r0000000c', 'a', 'a', 1, 0, 0, 0)",
		"INSERT INTO models (root_id, rel_path, name, size, mtime_ms, added_ms, seen_ms, state) VALUES ('r0000000a', 'b', 'b', 1, 0, 0, 0, 'gone')",
		"INSERT INTO models (root_id, rel_path, name, size, mtime_ms, added_ms, seen_ms) VALUES ('r0000000a', 'b', 'b', 'big', 0, 0, 0)",
		"INSERT INTO models (root_id, rel_path, name, size, mtime_ms, added_ms, seen_ms) VALUES ('r0000000a', 'A', 'A', 1, 0, 0, 0)",
		"INSERT INTO collections (name, created_ms) VALUES ('favourites', 0)",
		"INSERT INTO collection_models (collection_id, model_id, added_ms) VALUES (1, 999, 0)",
	}
	for _, q := range bad {
		err := s.Write(ctx, func(tx *sql.Tx) error { _, err := tx.ExecContext(ctx, q); return err })
		if err == nil {
			t.Errorf("accepted: %s", q)
		}
	}
}

func TestOneUnfinishedDownloadPerIdentity(t *testing.T) {
	ctx := t.Context()
	s := openTest(t, filepath.Join(t.TempDir(), "grimoire.db"))
	defer s.Close()
	insert := func(state string) error {
		return s.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `INSERT INTO downloads (state, position, identity, source, url, file_name, created_ms)
				VALUES (?, 1, '{"direct":"https://x/y"}', 'direct', 'https://x/y', 'y', 0)`, state)
			return err
		})
	}
	if err := insert("done"); err != nil {
		t.Fatal(err)
	}
	if err := insert("queued"); err != nil {
		t.Fatal(err)
	}
	if err := insert("downloading"); err == nil {
		t.Fatal("a second unfinished download of the same identity was accepted")
	}
	if err := s.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE downloads SET state = 'failed' WHERE state = 'queued'")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// A failed download still retries, so it still holds its identity.
	if err := insert("queued"); err == nil {
		t.Fatal("a download was queued beside a failed one of the same identity")
	}
}

func TestRemovingARootRemovesItsModels(t *testing.T) {
	ctx := t.Context()
	s := openTest(t, filepath.Join(t.TempDir(), "grimoire.db"))
	defer s.Close()
	err := s.Write(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{
			"INSERT INTO roots (id, path, label, position, added_ms) VALUES ('r0000000a', '/models', 'models', 0, 0)",
			"INSERT INTO models (root_id, rel_path, name, size, mtime_ms, added_ms, seen_ms) VALUES ('r0000000a', 'a', 'a', 1, 0, 0, 0)",
			`INSERT INTO downloads (state, position, identity, source, url, file_name, dest_root, created_ms)
				VALUES ('queued', 1, '{"direct":"https://x/y"}', 'direct', 'https://x/y', 'y', 'r0000000a', 0)`,
			"DELETE FROM roots",
		} {
			if _, err := tx.ExecContext(ctx, q); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var models int
	var dest sql.NullString
	if err := s.Read().QueryRowContext(ctx, "SELECT (SELECT count(*) FROM models), (SELECT dest_root FROM downloads)").Scan(&models, &dest); err != nil {
		t.Fatal(err)
	}
	if models != 0 || dest.Valid {
		t.Fatalf("models = %d, dest_root = %v; want 0 and NULL (the download needs a folder again)", models, dest)
	}
}

func TestMigratingKeepsACopy(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "grimoire.db")
	v1 := fstest.MapFS{"0001_a.sql": {Data: []byte("CREATE TABLE a (x INTEGER) STRICT;")}}
	s, err := open(ctx, path, v1, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	v2 := fstest.MapFS{
		"0001_a.sql": v1["0001_a.sql"],
		"0002_b.sql": {Data: []byte("CREATE TABLE b (y TEXT) STRICT; INSERT INTO a VALUES (1);")},
	}
	s, err = open(ctx, path, v2, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.version != 2 {
		t.Fatalf("version = %d", s.version)
	}
	if _, err := os.Stat(path + ".bak-1-2"); err != nil {
		t.Fatalf("no copy before migrating: %v", err)
	}
	var n int
	if err := s.Read().QueryRowContext(ctx, "SELECT count(*) FROM a").Scan(&n); err != nil || n != 1 {
		t.Fatalf("both statements of a migration should run: %d, %v", n, err)
	}
}

func TestBackupsArePrunedInAnyFolderName(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "Grimoire[1]")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "grimoire.db")
	steps := fstest.MapFS{}
	for i := 1; i <= 4; i++ {
		steps[fmt.Sprintf("%04d_t%d.sql", i, i)] = &fstest.MapFile{Data: []byte(fmt.Sprintf("CREATE TABLE t%d (x INTEGER) STRICT;", i))}
		fsys := fstest.MapFS{}
		maps.Copy(fsys, steps)
		s, err := open(ctx, path, fsys, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		s.Close()
	}
	entries, _ := os.ReadDir(dir)
	var backups []string
	for _, e := range entries {
		if strings.Contains(e.Name(), ".bak-") {
			backups = append(backups, e.Name())
		}
	}
	if want := []string{"grimoire.db.bak-2-3", "grimoire.db.bak-3-4"}; !slices.Equal(backups, want) {
		t.Fatalf("backups = %v, want %v", backups, want)
	}
}

func TestBadMigrationNamesAreRefused(t *testing.T) {
	for _, fsys := range []fstest.MapFS{
		{"0001_a.sql": {}, "0003_c.sql": {}},
		{"1_a.sql": {}},
		{"0001_A.sql": {}},
	} {
		if _, err := loadMigrations(fsys); err == nil {
			t.Errorf("accepted %v", fsys)
		}
	}
}

func TestDSNEscapesThePath(t *testing.T) {
	got := dsn(`C:\Users\Jo Smith\Model Grimoire\grimoire.db`, false)
	if !strings.HasPrefix(got, "file:///C:") || strings.Contains(got, " ") {
		t.Fatalf("dsn = %s", got)
	}
}

// A copy holds what the database's WAL held, and the database is left as it
// was: not migrated, not changed.
func TestCopyToHoldsWhatTheWALHolds(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "grimoire.db")
	s, err := Open(t.Context(), path, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO collections (name, created_ms) VALUES ('In the WAL', 1)`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "copy.db")
	if err := CopyTo(t.Context(), path, dst); err != nil {
		t.Fatal(err)
	}
	s.Close()
	c, err := sql.Open("sqlite", dsn(dst, true))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var n int
	if err := c.QueryRow(`SELECT count(*) FROM collections WHERE name = 'In the WAL'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("the copy holds %d rows: %v", n, err)
	}
	if err := CopyTo(t.Context(), path, dst); err == nil {
		t.Fatal("a copy was written over")
	}
}

// openSteps opens path with the migrations steps hold, failing the test on
// an error.
func openSteps(t *testing.T, path string, steps fstest.MapFS) *Store {
	t.Helper()
	s, err := open(t.Context(), path, steps, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// A parent and its child, as models and model_details are.
var family = fstest.MapFS{"0001_family.sql": {Data: []byte(`
CREATE TABLE p (id INTEGER PRIMARY KEY, kind TEXT NOT NULL CHECK (kind IN ('a', 'b'))) STRICT;
CREATE TABLE c (p_id INTEGER NOT NULL REFERENCES p (id) ON DELETE CASCADE, x TEXT) STRICT;
CREATE INDEX c_p ON c (p_id);
INSERT INTO p VALUES (1, 'a'), (2, 'b');
INSERT INTO c VALUES (1, 'one'), (2, 'two'), (2, 'three');`)}}

// rebuild widens p's check the way SQLite changes one: a new table, copied,
// the old one dropped, the new one renamed.
const rebuild = `
CREATE TABLE p_new (id INTEGER PRIMARY KEY, kind TEXT NOT NULL CHECK (kind IN ('a', 'b', 'c'))) STRICT;
INSERT INTO p_new SELECT * FROM p;
DROP TABLE p;
ALTER TABLE p_new RENAME TO p;`

// A rebuild of a table others refer to, run with foreign keys off as it
// asks, keeps its children: with them on, dropping the old table would
// cascade them away and commit without an error (#133).
func TestARebuildWithForeignKeysOffKeepsItsChildren(t *testing.T) {
	path := filepath.Join(t.TempDir(), "grimoire.db")
	openSteps(t, path, family).Close()
	steps := maps.Clone(family)
	steps["0002_rebuild.sql"] = &fstest.MapFile{Data: []byte("-- migrate: foreign_keys off\n" + rebuild)}
	s := openSteps(t, path, steps)
	defer s.Close()
	var n int
	if err := s.Read().QueryRow("SELECT count(*) FROM c").Scan(&n); err != nil || n != 3 {
		t.Fatalf("children after the rebuild: %d, %v; want 3", n, err)
	}
	if err := s.Write(t.Context(), func(tx *sql.Tx) error {
		if err := tx.QueryRow("PRAGMA foreign_keys").Scan(&n); err != nil {
			return err
		}
		_, err := tx.Exec("INSERT INTO p VALUES (3, 'c')")
		return err
	}); err != nil || n != 1 {
		t.Fatalf("the writer's foreign keys after the migration: %d, %v; want them back on", n, err)
	}
	if err := s.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO c VALUES (99, 'nobody')")
		return err
	}); err == nil {
		t.Fatal("a child of no parent was written: foreign keys are off")
	}
}

// One that leaves a reference broken is refused, and the database is as it
// was before it.
func TestAMigrationThatBreaksAReferenceIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "grimoire.db")
	openSteps(t, path, family).Close()
	steps := maps.Clone(family)
	steps["0002_orphan.sql"] = &fstest.MapFile{Data: []byte("-- migrate: foreign_keys off\nDELETE FROM p WHERE id = 2;")}
	_, err := open(t.Context(), path, steps, slog.New(slog.DiscardHandler))
	if err == nil || !strings.Contains(err.Error(), "references broken") {
		t.Fatalf("err = %v, want the broken references named", err)
	}
	s := openSteps(t, path, family)
	defer s.Close()
	var n int
	if err := s.Read().QueryRow("SELECT count(*) FROM p").Scan(&n); err != nil || n != 2 || s.version != 1 {
		t.Fatalf("after the refused migration: %d parents at schema %d, %v; want 2 at 1", n, s.version, err)
	}
}

func TestAnUnknownDirectiveIsRefused(t *testing.T) {
	steps := maps.Clone(family)
	steps["0002_typo.sql"] = &fstest.MapFile{Data: []byte("-- migrate: foreign keys off\n" + rebuild)}
	if _, err := loadMigrations(steps); err == nil {
		t.Fatal("a misspelt directive was taken as none")
	}
}

// A migration that frees much space asks for a VACUUM, run once it is in.
func TestAMigrationCanAskForTheSpaceBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "grimoire.db")
	big := fstest.MapFS{"0001_big.sql": {Data: []byte(`CREATE TABLE b (x TEXT) STRICT;
		WITH RECURSIVE n (i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 200)
		INSERT INTO b SELECT printf('%.*c', 20000, 'x') FROM n;`)}}
	openSteps(t, path, big).Close()
	for _, vacuum := range []bool{false, true} {
		steps := maps.Clone(big)
		steps["0002_clear.sql"] = &fstest.MapFile{Data: []byte("UPDATE b SET x = NULL;")}
		if vacuum {
			steps["0002_clear.sql"] = &fstest.MapFile{Data: []byte("-- migrate: vacuum\nUPDATE b SET x = NULL;")}
		}
		p := filepath.Join(t.TempDir(), "grimoire.db")
		if err := CopyTo(t.Context(), path, p); err != nil {
			t.Fatal(err)
		}
		s := openSteps(t, p, steps)
		var free int
		if err := s.Read().QueryRow("PRAGMA freelist_count").Scan(&free); err != nil {
			t.Fatal(err)
		}
		s.Close()
		if vacuum != (free == 0) {
			t.Errorf("vacuum %t: %d free pages", vacuum, free)
		}
	}
}

// baselineRows is a database at the baseline with rows in the tables that
// refer to each other, and download history with its services' answers.
const baselineRows = `
WITH RECURSIVE n (i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 3)
INSERT INTO roots (id, path, label, main, position, added_ms) SELECT printf('r%08x', i), '/models/' || i, 'root ' || i, i = 1, i, 1 FROM n;
INSERT INTO hidden_folders VALUES ('r00000001', 'old');
INSERT INTO destinations VALUES ('lora', '', 'r00000001', 'loras');
WITH RECURSIVE n (i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 600)
INSERT INTO models (id, root_id, rel_path, name, size, mtime_ms, state, kind, base, sha256, identity, source,
	used_count, last_used_ms, note, mark, added_ms, seen_ms)
SELECT i, printf('r%08x', i % 3 + 1), 'loras/m' || i || '.safetensors', 'm' || i || '.safetensors', i * 1000, i,
	CASE WHEN i % 50 = 0 THEN 'missing' ELSE 'present' END, CASE i % 3 WHEN 0 THEN 'lora' WHEN 1 THEN 'checkpoint' ELSE 'vae' END,
	CASE i % 2 WHEN 0 THEN 'SDXL' ELSE 'Flux.1' END, printf('%064x', i), json_object('url', 'https://example.com/' || i), 'direct',
	i % 5, CASE WHEN i % 5 > 0 THEN i END, CASE WHEN i % 7 = 0 THEN 'a note' ELSE '' END, CASE WHEN i % 11 = 0 THEN 'keep' ELSE '' END, i, i
FROM n;
INSERT INTO model_details (model_id, header, meta) SELECT id, '{"tensors":10}', '{"about":"text"}' FROM models WHERE id % 2 = 0;
INSERT INTO collections (id, name, created_ms) VALUES (10, 'Portraits', 1);
INSERT INTO collection_models SELECT 10, id, 1 FROM models WHERE id % 4 = 0;
INSERT INTO collection_models SELECT 1, id, 1 FROM models WHERE id % 9 = 0;
INSERT INTO views (name, query, saved, tab_position, created_ms) VALUES ('LoRAs', 'kind:lora', 1, 0, 1);
WITH RECURSIVE n (i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 400)
INSERT INTO downloads (state, position, identity, source, url, title, file_name, dest_root, dest_path, size, model_id,
	created_ms, finished_ms, removed_ms, kind, base, local)
SELECT CASE WHEN i <= 10 THEN 'queued' WHEN i <= 15 THEN 'failed' WHEN i <= 30 THEN 'cancelled' ELSE 'done' END, i,
	json_object('url', 'https://example.com/d/' || i), 'civitai', 'https://example.com/d/' || i, 'Download ' || i, 'd' || i || '.safetensors',
	'r00000001', 'loras', 1000, CASE WHEN i > 30 AND i <= 600 THEN i END, i, CASE WHEN i > 15 THEN i END, CASE WHEN i > 200 THEN i END, 'lora', 'SDXL', 0
FROM n;
INSERT INTO jobs (kind, lane, state, title, by_person, created_ms) VALUES ('scan', 'disk', 'done', 'Scanning', 0, 1);
INSERT INTO activity (time_ms, kind, text) VALUES (1, 'download.done', 'Downloaded it.');
INSERT INTO former_names (model_id, root_id, rel_path, name, left_ms) SELECT id, root_id, 'old/' || name, name, 1 FROM models WHERE id % 13 = 0;
INSERT INTO identified (model_id, identity, wrote_record, was, identified_ms) SELECT id, identity, 1, '{}', 1 FROM models WHERE id % 17 = 0;
INSERT INTO tend_kept (kind, key, kept_ms) VALUES ('space', '12', 1);
INSERT INTO tend_space (model_id, reason, first, of_id, why, note, fixes, frees, safe, lname)
	SELECT id, 'duplicate', 1, id + 1, 'the same bytes', '', 'delete', size, 1, name FROM models WHERE id % 19 = 0;
WITH RECURSIVE n (i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 300)
INSERT INTO outputs (id, path, size, mtime_ms, names) SELECT i, '/out/' || i || '.png', 1, i, '[{"n":"m1.safetensors"}]' FROM n;
INSERT INTO output_uses (model_id, output_id, mtime_ms) SELECT m.id, o.id, o.mtime_ms FROM models m JOIN outputs o ON o.id % 100 = m.id % 100 WHERE m.id <= 300;
`

// A database at the baseline, as v0.12.0 to v0.12.6 left it, moves forward
// to the newest schema with every row kept and nothing broken.
func TestABaselineDatabaseMovesForward(t *testing.T) {
	path := filepath.Join(t.TempDir(), "grimoire.db")
	steps := mustSub(t)
	all, err := loadMigrations(steps)
	if err != nil {
		t.Fatal(err)
	}
	base, latest := all[0], all[len(all)-1].version
	s := openSteps(t, path, fstest.MapFS{base.name: steps[base.name]})
	if err := s.Write(t.Context(), func(tx *sql.Tx) error { _, err := tx.Exec(baselineRows); return err }); err != nil {
		t.Fatal(err)
	}
	counts := func(s *Store) map[string]int {
		rows, err := s.Read().Query(`SELECT name FROM sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
		if err != nil {
			t.Fatal(err)
		}
		var tables []string
		for rows.Next() {
			var name string
			rows.Scan(&name)
			tables = append(tables, name)
		}
		rows.Close()
		out := map[string]int{}
		for _, name := range tables {
			var n int
			if err := s.Read().QueryRow(`SELECT count(*) FROM "` + name + `"`).Scan(&n); err != nil {
				t.Fatal(err)
			}
			out[name] = n
		}
		return out
	}
	before := counts(s)
	if before["models"] != 600 || before["downloads"] != 400 || before["output_uses"] == 0 || before["collection_models"] == 0 {
		t.Fatalf("the baseline database isn't populated: %v", before)
	}
	s.Close()

	s = openTest(t, path)
	defer s.Close()
	if s.version != latest {
		t.Fatalf("at schema %d, want %d", s.version, latest)
	}
	after := counts(s)
	after["app_state"]-- // the version that opened it last
	for name, n := range after {
		// A table made since starts empty: no row of before is in it.
		if _, was := before[name]; !was && n == 0 {
			delete(after, name)
		}
	}
	if !maps.Equal(after, before) {
		t.Errorf("rows before and after:\n%v\n%v", before, after)
	}
	var ok string
	if err := s.Read().QueryRow(`PRAGMA integrity_check`).Scan(&ok); err != nil || ok != "ok" {
		t.Errorf("integrity_check: %q, %v", ok, err)
	}
	if rows, err := s.Read().Query(`PRAGMA foreign_key_check`); err != nil {
		t.Fatal(err)
	} else {
		if rows.Next() {
			t.Error("foreign_key_check found a broken reference")
		}
		rows.Close()
	}
	if latest > base.version {
		if _, err := os.Stat(fmt.Sprintf("%s.bak-%d-%d", path, base.version, latest)); err != nil {
			t.Errorf("no copy before migrating: %v", err)
		}
	}
}

// A database from before the baseline is refused untouched: this build can't
// move it forward, and says which release can.
func TestADatabaseOlderThanTheBaselineIsRefused(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "grimoire.db")
	if older, _, err := Older(path); older || err != nil {
		t.Fatalf("no file: older %v, %v", older, err)
	}
	s := openTest(t, path)
	if older, _, _ := Older(path); older {
		t.Fatal("this build's own database is older")
	}
	if err := s.Write(t.Context(), func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE app_state SET value = '"0.9.0"' WHERE key = 'writtenBy'`); err != nil {
			return err
		}
		_, err := tx.Exec("PRAGMA user_version = 14")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	older, by, err := Older(path)
	if !older || by != "0.9.0" || err != nil {
		t.Errorf("Older = %v, %q, %v; want true, 0.9.0", older, by, err)
	}
	if newer, _, _ := Newer(path); newer {
		t.Error("an older database is newer too")
	}
	before, _ := os.ReadFile(path)
	if _, err := Open(t.Context(), path, slog.New(slog.DiscardHandler)); !errors.Is(err, ErrTooOld) || !strings.Contains(err.Error(), BaselineRelease) {
		t.Errorf("Open = %v, want ErrTooOld naming %s", err, BaselineRelease)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(after, before) {
		t.Error("Open changed a database it refused")
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".bak-") {
			t.Errorf("Open kept a copy of a database it refused: %s", e.Name())
		}
	}
}

// The steps start at the baseline's number: a new database takes them all,
// one at a step since moves on from there.
func TestStepsStartAtTheBaseline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "grimoire.db")
	v5 := fstest.MapFS{"0005_baseline.sql": {Data: []byte("CREATE TABLE a (x INTEGER) STRICT;")}}
	s := openSteps(t, path, v5)
	if s.version != 5 {
		t.Fatalf("a new database is at %d, want 5", s.version)
	}
	s.Close()
	v7 := fstest.MapFS{
		"0005_baseline.sql": v5["0005_baseline.sql"],
		"0006_b.sql":        {Data: []byte("CREATE TABLE b (y TEXT) STRICT; INSERT INTO a VALUES (1);")},
		"0007_c.sql":        {Data: []byte("INSERT INTO a VALUES (2);")},
	}
	s = openSteps(t, path, v7)
	defer s.Close()
	var n int
	if err := s.Read().QueryRow("SELECT count(*) FROM a").Scan(&n); err != nil || s.version != 7 || n != 2 {
		t.Fatalf("at %d with %d rows, %v; want 7 and 2", s.version, n, err)
	}
}

// A database from a newer build is told apart, with the version that last
// opened it, and telling writes nothing beside it.
func TestNewerSaysWhoWroteIt(t *testing.T) {
	// A name a URI reads otherwise: # starts a fragment, % an escape.
	parent := t.TempDir()
	dir := filepath.Join(parent, "AI#2 50%41")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "grimoire.db")
	if newer, _, err := Newer(path); newer || err != nil {
		t.Fatalf("no file: newer %v, %v", newer, err)
	}
	s, err := Open(t.Context(), path, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if newer, _, _ := Newer(path); newer {
		t.Fatal("this build's own database is newer")
	}
	if err := s.Write(t.Context(), func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE app_state SET value = '"0.99.0"' WHERE key = 'writtenBy'`); err != nil {
			return err
		}
		_, err := tx.Exec("PRAGMA user_version = 9999")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadDir(dir)
	beside, _ := os.ReadDir(parent)
	newer, by, err := Newer(path)
	if !newer || by != "0.99.0" || err != nil {
		t.Errorf("Newer = %v, %q, %v; want true, 0.99.0", newer, by, err)
	}
	if after, _ := os.ReadDir(dir); len(after) != len(before) {
		t.Errorf("Newer left files beside the database: %v, before %v", after, before)
	}
	if after, _ := os.ReadDir(parent); len(after) != len(beside) {
		t.Errorf("Newer made a file beside the data folder: %v, before %v", after, beside)
	}
	if _, err := Open(t.Context(), path, slog.New(slog.DiscardHandler)); !errors.Is(err, ErrTooNew) {
		t.Errorf("Open = %v, want ErrTooNew", err)
	}
}

// A newer build stopped before its first checkpoint leaves its schema in the
// WAL alone: Newer reads it there too, and names no version, as the main
// file's is this build's own.
func TestNewerReadsTheWAL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "grimoire.db")
	s, err := Open(t.Context(), path, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec("PRAGMA user_version = 9999")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// The files as a newer build killed now leaves them.
	copyDir := t.TempDir()
	for _, name := range []string{"grimoire.db", "grimoire.db-wal"} {
		b, err := os.ReadFile(filepath.Join(filepath.Dir(path), name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(copyDir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	newer, by, err := Newer(filepath.Join(copyDir, "grimoire.db"))
	if !newer || by != "" || err != nil {
		t.Errorf("Newer = %v, %q, %v; want true, \"\", nil", newer, by, err)
	}
}

// A build stopped before its first checkpoint leaves its schema in the WAL
// alone: Older reads it there too. A database an older build had moved up
// to the baseline isn't older; one still before it names no version, as the
// main file's is from before that build.
func TestOlderReadsTheWAL(t *testing.T) {
	for _, c := range []struct {
		wal   int
		older bool
	}{{23, false}, {21, true}} {
		dir := t.TempDir()
		path := filepath.Join(dir, "grimoire.db")
		s := openTest(t, path)
		if err := s.Write(t.Context(), func(tx *sql.Tx) error {
			_, err := tx.Exec("PRAGMA user_version = 14")
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		// The older build's migration, left in the WAL.
		db, err := sql.Open("sqlite", dsn(path, false))
		if err != nil {
			t.Fatal(err)
		}
		db.SetMaxOpenConns(1)
		for _, q := range []string{"PRAGMA wal_autocheckpoint = 0", fmt.Sprintf("PRAGMA user_version = %d", c.wal)} {
			if _, err := db.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
		copyDir := t.TempDir()
		for _, name := range []string{"grimoire.db", "grimoire.db-wal"} {
			b, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(copyDir, name), b, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		db.Close()
		older, by, err := Older(filepath.Join(copyDir, "grimoire.db"))
		if older != c.older || by != "" || err != nil {
			t.Errorf("WAL at %d: Older = %v, %q, %v; want %v, \"\"", c.wal, older, by, err, c.older)
		}
	}
}
