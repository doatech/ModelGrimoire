package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// migration is one numbered SQL file.
type migration struct {
	version int
	name    string
	sql     string
	// Asked for by a line of the file (docs/architecture.md, "Migrations").
	noForeignKeys bool // "-- migrate: foreign_keys off": it rebuilds a table others refer to
	vacuum        bool // "-- migrate: vacuum": it frees much space, given back once it is in
}

var migrationName = regexp.MustCompile(`^(\d{4})_[a-z0-9_]+\.sql$`)

// directives reads what a migration asks of the runner, from its lines that
// start "-- migrate:". One the runner doesn't know is refused: a misspelt
// "foreign_keys off" would let a rebuild cascade its children away.
func directives(m *migration) error {
	for line := range strings.Lines(m.sql) {
		d, ok := strings.CutPrefix(strings.TrimSpace(line), "-- migrate:")
		if !ok {
			continue
		}
		switch strings.TrimSpace(d) {
		case "foreign_keys off":
			m.noForeignKeys = true
		case "vacuum":
			m.vacuum = true
		default:
			return fmt.Errorf("migration %s asks for %q, which isn't one the runner knows", m.name, strings.TrimSpace(d))
		}
	}
	return nil
}

// loadMigrations reads NNNN_name.sql files and checks they are numbered one
// after another from the first, the baseline: the schema it builds whole
// (docs/architecture.md, "Migrations").
func loadMigrations(fsys fs.FS) ([]migration, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	var out []migration
	for _, e := range entries {
		m := migrationName.FindStringSubmatch(e.Name())
		if m == nil {
			return nil, fmt.Errorf("migration %q is not named NNNN_name.sql", e.Name())
		}
		b, err := fs.ReadFile(fsys, e.Name())
		if err != nil {
			return nil, err
		}
		v, _ := strconv.Atoi(m[1])
		mi := migration{version: v, name: e.Name(), sql: string(b)}
		if err := directives(&mi); err != nil {
			return nil, err
		}
		out = append(out, mi)
	}
	slices.SortFunc(out, func(a, b migration) int { return a.version - b.version })
	if len(out) == 0 {
		return nil, errors.New("no migrations")
	}
	for i, m := range out {
		if want := out[0].version + i; m.version != want {
			return nil, fmt.Errorf("migration %s: want number %04d", m.name, want)
		}
	}
	return out, nil
}

func (s *Store) migrate(ctx context.Context, fsys fs.FS, log *slog.Logger) error {
	all, err := loadMigrations(fsys)
	if err != nil {
		return err
	}
	if err := s.w.QueryRowContext(ctx, "PRAGMA user_version").Scan(&s.version); err != nil {
		return err
	}
	base, latest := all[0].version, all[len(all)-1].version
	if s.version > latest {
		return fmt.Errorf("%w: it is at schema %d and this build knows up to %d; use a newer Model Grimoire",
			ErrTooNew, s.version, latest)
	}
	if s.version > 0 && s.version < base {
		return fmt.Errorf("%w: it is at schema %d and this build starts at %d; open it once in %s first",
			ErrTooOld, s.version, base, BaselineRelease)
	}
	if s.version == latest {
		return nil
	}
	if s.version > 0 {
		if err := s.backup(ctx, latest); err != nil {
			return fmt.Errorf("copying the database before migrating it: %w", err)
		}
	}
	vacuum := false
	pending := all
	if s.version > 0 {
		pending = all[s.version-base+1:]
	}
	for _, m := range pending {
		if err := s.apply(ctx, m); err != nil {
			return fmt.Errorf("migration %s: %w", m.name, err)
		}
		log.Info("database migrated", "component", "store", "schema", m.version)
		s.version = m.version
		vacuum = vacuum || m.vacuum
	}
	if vacuum {
		// Once every migration is in, so a later one's space is given back
		// too; outside their transactions, as VACUUM must be. A failure (a
		// full disk) leaves the space unused, not the schema behind.
		start := time.Now()
		if _, err := s.w.ExecContext(ctx, "VACUUM"); err != nil {
			log.Warn("couldn't give the space a migration freed back", "component", "store", "schema", s.version, "err", err)
		} else {
			log.Info("database compacted", "component", "store", "schema", s.version, "took", time.Since(start))
		}
	}
	return nil
}

// apply runs one migration in a transaction that also sets user_version.
//
// One that asks for foreign keys off runs with them off, as a rebuild of a
// table others refer to must (create the new table, copy, drop the old one,
// rename): with them on, dropping the old table would cascade its children
// away and commit without an error. SQLite ignores the pragma inside a
// transaction, so it is set on the writer's connection before BEGIN, and
// every reference is checked before the commit.
func (s *Store) apply(ctx context.Context, m migration) error {
	run := func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			return err
		}
		if m.noForeignKeys {
			if err := foreignKeysHold(ctx, tx); err != nil {
				return err
			}
		}
		// PRAGMA takes no parameters; the version is our own integer.
		_, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", m.version))
		return err
	}
	if !m.noForeignKeys {
		return s.Write(ctx, run)
	}
	conn, err := s.w.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys = OFF"); err != nil {
		return err
	}
	err = func() error {
		tx, err := conn.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if err := run(tx); err != nil {
			tx.Rollback()
			return err
		}
		return tx.Commit()
	}()
	// Back on whatever happened: the writer's connection outlives this.
	if _, onErr := conn.ExecContext(context.WithoutCancel(ctx), "PRAGMA foreign_keys = ON"); onErr != nil {
		return errors.Join(err, fmt.Errorf("turning foreign keys back on: %w", onErr))
	}
	return err
}

// foreignKeysHold fails when a row refers to one that isn't there.
func foreignKeysHold(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	defer rows.Close()
	var broken []string
	for rows.Next() {
		var table, parent string
		var rowid sql.NullInt64
		var fk int
		if err := rows.Scan(&table, &rowid, &parent, &fk); err != nil {
			return err
		}
		if len(broken) < 5 {
			broken = append(broken, fmt.Sprintf("%s row %d refers to a %s row that isn't there", table, rowid.Int64, parent))
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(broken) > 0 {
		return fmt.Errorf("it leaves references broken: %s", strings.Join(broken, "; "))
	}
	return nil
}

// backup keeps a copy of the database as grimoire.db.bak-<from>-<to>, keeping
// the newest two copies.
func (s *Store) backup(ctx context.Context, to int) error {
	dst := fmt.Sprintf("%s.bak-%d-%d", s.path, s.version, to)
	os.Remove(dst) // VACUUM INTO refuses a file that holds anything; an old copy of the same step is stale
	if err := private(dst); err != nil {
		return err
	}
	if _, err := s.w.ExecContext(ctx, "VACUUM INTO ?", dst); err != nil {
		return err
	}
	// Listed, not globbed: a folder name may hold [ or ], which a glob reads as
	// a pattern.
	entries, _ := os.ReadDir(filepath.Dir(s.path))
	prefix := filepath.Base(s.path) + ".bak-"
	var old []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), prefix) {
			old = append(old, filepath.Join(filepath.Dir(s.path), e.Name()))
		}
	}
	if len(old) <= 2 {
		return nil
	}
	slices.SortFunc(old, func(a, b string) int { return backupOrder(a) - backupOrder(b) })
	for _, f := range old[:len(old)-2] {
		os.Remove(f)
	}
	return nil
}

// backupOrder sorts copies by the schema they were made from.
func backupOrder(name string) int {
	i := strings.LastIndex(name, ".bak-")
	from, _, _ := strings.Cut(name[i+len(".bak-"):], "-")
	n, _ := strconv.Atoi(from)
	return n
}
