package library

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/safepath"
)

// Root is a library folder (docs/spec.md, § 2 and § 11).
type Root struct {
	ID    string `json:"id"`    // "r" and 8 hex; never changes, so references survive a reorder
	Label string `json:"label"` // unique ignoring case; root:<label> in queries
	Main  bool   `json:"main"`  // downloads go here; exactly one while any root exists
	Path  string `json:"path"`  // absolute, for showing only
}

// RootList is the library folders in the person's order, as the API answers
// and roots.changed carries them.
type RootList struct {
	Items []Root `json:"items"`
}

// RootChange is a change to one root; nil fields stay as they are.
type RootChange struct {
	Label    *string `json:"label"`
	Main     *bool   `json:"main"`     // only true: the main folder moves by making another one main
	Position *int    `json:"position"` // its place in the order, from 0
}

// Codes for a folder that can't be added.
const (
	CodeNotAFolder   apperr.Code = "not_a_folder"
	CodeAlreadyAdded apperr.Code = "already_added"
	CodeNested       apperr.Code = "nested"
)

// maxLabel is the longest label, in characters.
const maxLabel = 60

// querier is a transaction or the read pool.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// Roots returns the library folders in the person's order.
func (l *Library) Roots(ctx context.Context) ([]Root, error) {
	return listRoots(ctx, l.db.Read())
}

// AddRoot makes a folder the person chose a library folder, labelled by its
// own name. The first one becomes the main folder. A folder that is a library
// folder already, or sits inside one, or holds one, is refused: its models
// would be listed twice. It is the folder it is on disk, however its path is
// written: one reached through a link or junction is refused the same.
func (l *Library) AddRoot(ctx context.Context, path string) (Root, error) {
	return l.AddRootNamed(ctx, path, "")
}

// AddRootNamed is AddRoot with the label the folder should start with, as an
// install found on this PC is added under its name ("ComfyUI"), not its
// models folder's; "" takes the folder's own name.
func (l *Library) AddRootNamed(ctx context.Context, path, label string) (Root, error) {
	path, err := rootPath(path)
	if err != nil {
		return Root{}, err
	}

	l.rootsMu.Lock()
	defer l.rootsMu.Unlock()
	// The folders are looked at on disk before the write, so the write waits
	// on no drive: rootsMu keeps them as they are listed here, on the
	// writer's connection as the write lists them.
	var on []Root
	if err := l.db.Write(ctx, func(tx *sql.Tx) (err error) { on, err = listRoots(ctx, tx); return err }); err != nil {
		return Root{}, err
	}
	if err := clash(on, path); err != nil {
		return Root{}, err
	}
	if err := clashOnDisk(on, path); err != nil {
		return Root{}, err
	}
	var (
		added Root
		list  []Root
	)
	err = l.db.Write(ctx, func(tx *sql.Tx) error {
		roots, err := listRoots(ctx, tx)
		if err != nil {
			return err
		}
		if err := clash(roots, path); err != nil {
			return err
		}
		name := strings.TrimSpace(label)
		if name == "" {
			name = defaultName(path)
		}
		added = Root{ID: newID(roots), Label: uniqueLabel(name, roots), Main: len(roots) == 0, Path: path}
		_, err = tx.ExecContext(ctx, `INSERT INTO roots (id, path, label, main, position, added_ms)
			VALUES (?, ?, ?, ?, (SELECT coalesce(max(position) + 1, 0) FROM roots), ?)`,
			added.ID, added.Path, added.Label, added.Main, time.Now().UnixMilli())
		list = append(roots, added)
		return err
	})
	if err != nil {
		return Root{}, err
	}
	l.countsChanged() // root: names a label
	l.hub.Publish("roots.changed", RootList{list})
	l.log.Info("library folder added", "root", added.ID, "path", added.Path)
	return added, nil
}

// CheckRoot says whether path could be added as a library folder now, as
// AddRoot would refuse it, changing nothing: the add box shows a folder
// before it is added (docs/design.md, "The add box", Folder on this PC).
func (l *Library) CheckRoot(ctx context.Context, path string) error {
	path, err := rootPath(path)
	if err != nil {
		return err
	}
	roots, err := l.Roots(ctx)
	if err != nil {
		return err
	}
	if err := clash(roots, path); err != nil {
		return err
	}
	return clashOnDisk(roots, path)
}

// rootPath is path cleaned, once it is known to be a folder that opens.
func rootPath(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("library: root %q is not absolute", path)
	}
	path = filepath.Clean(path)
	if fi, err := os.Stat(path); err != nil || !fi.IsDir() {
		return "", apperr.Wrap(err, CodeNotAFolder, "That folder can't be opened, so it can't be added as a library folder.")
	}
	return path, nil
}

// clash refuses a folder that is a library folder already, or sits inside
// one, or holds one: its models would be listed twice.
func clash(roots []Root, path string) error {
	for _, r := range roots {
		if err := clashWith(r, safepath.Inside(r.Path, path), safepath.Inside(path, r.Path)); err != nil {
			return err
		}
	}
	return nil
}

// clashWith is why a folder can't be added beside library folder r: it is
// inside r, r is inside it, or both, which is r itself. nil when neither.
func clashWith(r Root, inside, holds bool) error {
	switch {
	case inside && holds:
		return apperr.New(CodeAlreadyAdded, fmt.Sprintf("This folder is already the library folder “%s”.", r.Label))
	case inside:
		return apperr.New(CodeNested, fmt.Sprintf("This folder is inside the library folder “%s”, so its models are in the library already.", r.Label))
	case holds:
		return apperr.New(CodeNested, fmt.Sprintf("This folder contains the library folder “%s”. Remove “%s” first, then add this folder.", r.Label, r.Label))
	}
	return nil
}

// clashOnDisk is clash by what the folders are on disk, where their paths
// don't say it: a folder reached through a link or junction, another drive
// letter or a second mount is the folder it leads to. Two library folders
// that are one folder list each of its files as two models, and one's
// delete takes the other's file. One folder inside the other is told by
// going up from the inner one (keysAbove) until a folder is the outer one,
// which a link, a junction and a drive letter or mount of the outer folder
// or of one above it allow. An inner folder reached by a drive letter or
// mount of a folder below the outer one has nothing above it that leads
// there, and is not refused. A library folder that can't be opened now (its
// drive is away) can't be told, and refuses nothing.
func clashOnDisk(roots []Root, path string) error {
	key := folderKey(path)
	if key == "" {
		return nil
	}
	var above map[string]bool // read once, and only with a library folder to compare
	for _, r := range roots {
		rk := folderKey(r.Path)
		if rk == "" {
			continue
		}
		if above == nil {
			above = keysAbove(path)
		}
		if err := clashWith(r, rk == key || above[rk], rk == key || keysAbove(r.Path)[key]); err != nil {
			return err
		}
	}
	return nil
}

// folderKey says which folder is at path, through any links (fsx.PathKey),
// "" when it can't be told: it can't be opened, or its drive gives every
// folder the index 0, as some network drives do.
func folderKey(path string) string {
	k, err := fsx.PathKey(path)
	if err != nil || strings.HasSuffix(k, "-0") {
		return ""
	}
	return k
}

// keysAbove are the folders above path on disk, by their keys: those its
// path names, and those that hold the folder its links lead to. Above a
// drive letter or a mount point they are the ones its path names, never
// those that hold on its volume the folder it shows.
func keysAbove(path string) map[string]bool {
	keys := map[string]bool{}
	for _, p := range []string{path, realPath(path)} {
		for up := filepath.Dir(p); up != p; p, up = up, filepath.Dir(up) {
			if k := folderKey(up); k != "" {
				keys[k] = true
			}
		}
	}
	return keys
}

// realPath is path with the links and junctions on its way followed, so the
// folders its text names above it are the ones that hold it on disk; path
// as far as it could be followed when a part of it can't be read.
// filepath.EvalSymlinks follows symbolic links and leaves a Windows junction
// as it is; os.Readlink reads where one leads, always a whole path.
func realPath(path string) string {
	for range 40 { // junctions followed, one a turn: more is a loop
		if p, err := filepath.EvalSymlinks(path); err == nil {
			path = p
		}
		var chain []string // path and the folders above it, the top first
		for p, up := path, filepath.Dir(path); ; p, up = up, filepath.Dir(up) {
			chain = append(chain, p)
			if up == p {
				break
			}
		}
		slices.Reverse(chain)
		followed := false
		for _, p := range chain {
			to, err := os.Readlink(p)
			if err != nil || !filepath.IsAbs(to) {
				continue
			}
			rest, err := filepath.Rel(p, path)
			if err != nil {
				return path
			}
			path, followed = filepath.Join(to, rest), true
			break
		}
		if !followed {
			break
		}
	}
	return path
}

// ChangeRoot renames a root, makes it the main folder, or moves it in the
// order, all at once.
func (l *Library) ChangeRoot(ctx context.Context, id string, c RootChange) (Root, error) {
	l.rootsMu.Lock()
	defer l.rootsMu.Unlock()
	var (
		changed Root
		list    []Root
	)
	err := l.db.Write(ctx, func(tx *sql.Tx) error {
		roots, err := listRoots(ctx, tx)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(roots, func(r Root) bool { return r.ID == id })
		if i < 0 {
			return errNoRoot
		}
		r := roots[i]
		if c.Label != nil {
			label, err := checkLabel(*c.Label, id, roots)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE roots SET label = ? WHERE id = ?`, label, id); err != nil {
				return err
			}
			r.Label = label
		}
		switch {
		case c.Main == nil || *c.Main == r.Main:
		case !*c.Main:
			return apperr.Invalidf("main", "There must always be a main folder. Make another folder the main folder instead.")
		default:
			// Two statements: SQLite checks the one-main index row by row.
			if _, err := tx.ExecContext(ctx, `UPDATE roots SET main = 0 WHERE main = 1`); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE roots SET main = 1 WHERE id = ?`, id); err != nil {
				return err
			}
			for j := range roots {
				roots[j].Main = false
			}
			r.Main = true
		}
		roots[i] = r
		if c.Position != nil {
			p := *c.Position
			if p < 0 || p >= len(roots) {
				return apperr.Invalidf("position", "The position must be from 0 to %d.", len(roots)-1)
			}
			roots = slices.Insert(slices.Delete(roots, i, i+1), p, r)
			for n, r := range roots {
				if _, err := tx.ExecContext(ctx, `UPDATE roots SET position = ? WHERE id = ?`, n, r.ID); err != nil {
					return err
				}
			}
		}
		changed, list = r, roots
		return nil
	})
	if err != nil {
		return Root{}, err
	}
	l.countsChanged() // root: names a label
	l.hub.Publish("roots.changed", RootList{list})
	return changed, nil
}

// RemoveRoot takes a folder out of the library. Its files stay where they are;
// its models, hidden folders and remembered destinations go, and downloads
// aimed at it lose their folder and wait for another (the database's foreign
// keys do this). When it was the main folder, the first one left takes over.
func (l *Library) RemoveRoot(ctx context.Context, id string) error {
	l.rootsMu.Lock()
	defer l.rootsMu.Unlock()
	var (
		removed Root
		list    []Root
		models  []int64
	)
	err := l.db.Write(ctx, func(tx *sql.Tx) error {
		roots, err := listRoots(ctx, tx)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(roots, func(r Root) bool { return r.ID == id })
		if i < 0 {
			return errNoRoot
		}
		removed = roots[i]
		list = slices.Delete(roots, i, i+1)
		if models, err = modelsIn(ctx, tx, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM roots WHERE id = ?`, id); err != nil {
			return err
		}
		if removed.Main && len(list) > 0 {
			list[0].Main = true
			_, err = tx.ExecContext(ctx, `UPDATE roots SET main = 1 WHERE id = ?`, list[0].ID)
		}
		return err
	})
	if err != nil {
		return err
	}
	if len(models) > 0 {
		l.modelsWritten(nil, models)
	}
	l.countsChanged() // root: names a label
	l.hub.Publish("roots.changed", RootList{list})
	l.log.Info("library folder removed", "root", removed.ID, "path", removed.Path, "models", len(models))
	return nil
}

var errNoRoot = apperr.New(apperr.NotFound, "There is no such library folder.")

func listRoots(ctx context.Context, q querier) ([]Root, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, label, main, path FROM roots ORDER BY position, added_ms`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Root{}
	for rows.Next() {
		var r Root
		if err := rows.Scan(&r.ID, &r.Label, &r.Main, &r.Path); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func modelsIn(ctx context.Context, q querier, root string) ([]int64, error) {
	rows, err := q.QueryContext(ctx, `SELECT id FROM models WHERE root_id = ? ORDER BY id`, root)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// newID returns an id no root has: "r" and 8 hex.
func newID(roots []Root) string {
	for {
		b := make([]byte, 4)
		rand.Read(b)
		id := "r" + hex.EncodeToString(b)
		if !slices.ContainsFunc(roots, func(r Root) bool { return r.ID == id }) {
			return id
		}
	}
}

// checkLabel tidies and checks a label the person typed for root id. Labels
// name a root in queries and its folder in a records mirror (@roots/<label>),
// so they are folder names, unique ignoring case.
func checkLabel(label, id string, roots []Root) (string, error) {
	label = strings.TrimSpace(label)
	if n := utf8.RuneCountInString(label); n < 1 || n > maxLabel {
		return "", apperr.Invalidf("label", "A label must be 1 to %d characters long.", maxLabel)
	}
	if safepath.Name(label) != nil {
		return "", apperr.Invalidf("label", `A label can't contain < > : " / \ | ? *, end with a dot, or be a name Windows reserves, such as CON.`)
	}
	for _, r := range roots {
		if r.ID != id && strings.EqualFold(r.Label, label) {
			return "", apperr.Invalidf("label", "Another library folder is already called “%s”.", r.Label)
		}
	}
	return label, nil
}

// defaultLabel is the folder's own name, made a valid label and unique with a
// number when another root has it.
func defaultLabel(path string, roots []Root) string {
	return uniqueLabel(defaultName(path), roots)
}

// defaultName is the folder's own name: a drive root, "D:", is "D", and a
// folder called models is named by the folder it is in (D:\ComfyUI\models is
// "ComfyUI"), since every install keeps its models in one and the name says
// nothing on its own.
func defaultName(path string) string {
	e := elements(path)
	if len(e) == 0 {
		return "Library"
	}
	name := e[len(e)-1]
	if strings.EqualFold(name, "models") && len(e) > 1 {
		name = e[len(e)-2]
	}
	return strings.TrimSuffix(name, ":")
}

// uniqueLabel makes name a valid label, unique with a number when another
// root has it.
func uniqueLabel(name string, roots []Root) string {
	name = cut(safepath.CleanName(name), maxLabel)
	label := name
	for n := 2; slices.ContainsFunc(roots, func(r Root) bool { return strings.EqualFold(r.Label, label) }); n++ {
		suffix := " " + strconv.Itoa(n)
		label = cut(name, maxLabel-len(suffix)) + suffix
	}
	return label
}

// cut shortens s to at most n characters, without leaving a trailing dot or
// space, which no folder name may end with.
func cut(s string, n int) string {
	if utf8.RuneCountInString(s) > n {
		s = string([]rune(s)[:n])
	}
	if s = strings.TrimRight(s, ". "); s == "" {
		return "Library"
	}
	return s
}

// elements splits a clean absolute path into its folder names, the drive or
// share first on Windows.
func elements(p string) []string {
	var out []string
	for e := range strings.SplitSeq(filepath.ToSlash(p), "/") {
		if e != "" {
			out = append(out, e)
		}
	}
	return out
}
