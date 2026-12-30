package tend

// Leftovers (docs/spec.md, § 7 "Leftovers"): the files a scan found that no
// model is (library.Leftover), less the partial files a download still
// fetches. Each is listed with when it was last written; the fix is delete,
// to the Recycle Bin, and keep takes one off the list.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
)

// safeAge is how old a leftover is before Select the safe ones picks it.
const safeAge = 24 * time.Hour

type leftovers struct{ t *Tend }

// leftover is a row of tend_leftovers.
type leftover struct {
	id                     int64
	root                   sql.NullString
	rel, path, key, reason string
	size, mtime            int64
}

const leftoverColumns = `id, root_id, rel_path, path, key, reason, size, mtime_ms`

func scanLeftover(row interface{ Scan(...any) error }) (leftover, error) {
	var r leftover
	err := row.Scan(&r.id, &r.root, &r.rel, &r.path, &r.key, &r.reason, &r.size, &r.mtime)
	return r, err
}

// leftover is the row as the library names it.
func (r leftover) leftover() library.Leftover {
	return library.Leftover{Root: r.root.String, Rel: r.rel, Path: r.path, Reason: r.reason, Size: r.size, MTime: r.mtime}
}

// Scanned keeps what a whole scan found that no model is: the leftovers in
// the library folders it read, but for folders in them it couldn't read, and
// in the records folder when it read that, are these now. A partial file a
// download fetches isn't one.
func (t *Tend) Scanned(ctx context.Context, s library.Scanned) {
	unfinished, err := t.opts.Queue.Unfinished(ctx)
	if err != nil {
		t.log.Warn("couldn't read the downloads to list leftovers", "err", err)
		return
	}
	found := map[string]library.Leftover{}
	for _, lf := range s.Leftovers {
		if lf.Reason == library.LeftPartial && fetched(lf.Path, unfinished) {
			continue
		}
		found[strings.ToLower(lf.Path)] = lf
	}
	read := map[string]bool{}
	for _, r := range s.Roots {
		read[r] = true
	}
	records := s.Records == "" || s.RecordsRead // none kept, or the folder was read
	covered := func(r leftover) bool {
		if !r.root.Valid {
			return records
		}
		if !read[r.root.String] {
			return false
		}
		rel := strings.ToLower(r.rel)
		for _, u := range s.Unread[r.root.String] {
			if strings.HasPrefix(rel, u+"/") {
				return false
			}
		}
		return true
	}
	changed := false
	now := time.Now().UnixMilli()
	err = t.db.Write(ctx, func(tx *sql.Tx) error {
		changed = false
		rows, err := tx.QueryContext(ctx, `SELECT `+leftoverColumns+` FROM tend_leftovers`)
		if err != nil {
			return err
		}
		var gone []int64
		same := map[string]bool{}
		for rows.Next() {
			r, err := scanLeftover(rows)
			if err != nil {
				rows.Close()
				return err
			}
			lf, ok := found[r.key]
			switch {
			case ok && r.root.String == lf.Root && r.rel == lf.Rel && r.path == lf.Path && r.reason == lf.Reason &&
				r.size == lf.Size && r.mtime == lf.MTime:
				same[r.key] = true
			case !ok && covered(r):
				gone = append(gone, r.id)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, id := range gone {
			if _, err := tx.ExecContext(ctx, `DELETE FROM tend_leftovers WHERE id = ?`, id); err != nil {
				return err
			}
			changed = true
		}
		for _, key := range slices.Sorted(maps.Keys(found)) { // ids in the order of the paths
			lf := found[key]
			if same[key] {
				continue
			}
			var root any
			if lf.Root != "" {
				root = lf.Root
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO tend_leftovers (root_id, rel_path, path, key, reason, size, mtime_ms, found_ms)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (key) DO UPDATE SET root_id = excluded.root_id, rel_path = excluded.rel_path,
				path = excluded.path, reason = excluded.reason, size = excluded.size, mtime_ms = excluded.mtime_ms`,
				root, lf.Rel, lf.Path, key, lf.Reason, lf.Size, lf.MTime, now); err != nil {
				return err
			}
			changed = true
		}
		return nil
	})
	if err != nil {
		t.log.Warn("couldn't keep the leftovers a scan found", "err", err)
		return
	}
	if changed {
		t.changed(Leftovers)
	}
	t.hashDuplicates(ctx)
	t.mu.Lock()
	t.linksDue, t.leftoversDue = true, true
	t.mu.Unlock()
	t.poke()
}

// tmpResume is a resume file half written: .<name>.part.json.tmp-<digits>.
var tmpResume = regexp.MustCompile(`(?i)^\.(.+)\.part\.json\.tmp-\d+$`)

// fetching is the file a download would fetch into a partial file: x for
// x.part, x.part.json and a half-written resume file; "" for a partial file
// set aside (.part.stale, .part.corrupt), which no download carries on from.
func fetching(p string) string {
	dir, name := filepath.Dir(p), filepath.Base(p)
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, ".part"):
		return filepath.Join(dir, name[:len(name)-len(".part")])
	case strings.HasSuffix(lower, ".part.json"):
		return filepath.Join(dir, name[:len(name)-len(".part.json")])
	}
	if m := tmpResume.FindStringSubmatch(name); m != nil {
		return filepath.Join(dir, m[1])
	}
	return ""
}

// fetched reports whether an unfinished download fetches into a partial file.
func fetched(p string, unfinished map[string]bool) bool {
	f := fetching(p)
	return f != "" && unfinished[strings.ToLower(f)]
}

// visible is the condition on tend_leftovers for what the list shows: not
// kept (by its path's key, not a model's id, so not notKept), and no partial file a download fetches (the argument: a JSON array of
// their keys).
const visible = `key NOT IN (SELECT key FROM tend_kept WHERE kind = 'leftovers') AND key NOT IN (SELECT value FROM json_each(?))`

// fetchedKeys are the keys of the partial and resume files the unfinished
// downloads fetch into, as visible takes them.
func fetchedKeys(p *places) string {
	keys := []string{}
	for f := range p.unfinished {
		keys = append(keys, f+".part", f+".part.json")
	}
	b, _ := json.Marshal(keys)
	return string(b)
}

var leftoverReasons = []string{library.LeftPartial, library.LeftBeside, library.LeftRecord, library.LeftMoving}

func (leftovers) kind() string      { return Leftovers }
func (leftovers) ofModels() bool    { return false }
func (leftovers) reasons() []string { return leftoverReasons }

func (l leftovers) count(ctx context.Context, p *places) (Count, error) {
	rows, err := l.t.db.Read().QueryContext(ctx, `SELECT reason, count(*), sum(size) FROM tend_leftovers WHERE `+visible+`
		GROUP BY reason`, fetchedKeys(p))
	if err != nil {
		return Count{}, err
	}
	defer rows.Close()
	by := map[string]ReasonCount{}
	for rows.Next() {
		var r ReasonCount
		if err := rows.Scan(&r.Reason, &r.Count, &r.Size); err != nil {
			return Count{}, err
		}
		by[r.Reason] = r
	}
	return counted(l, by), rows.Err()
}

func (l leftovers) window(ctx context.Context, p *places, reason string, offset, limit int) ([]Item, int, error) {
	keys := fetchedKeys(p)
	db := l.t.db.Read()
	var total int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM tend_leftovers WHERE `+visible+` AND (?2 = '' OR reason = ?2)`,
		keys, reason).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := db.QueryContext(ctx, `SELECT `+leftoverColumns+` FROM tend_leftovers WHERE `+visible+` AND (?2 = '' OR reason = ?2)
		ORDER BY mtime_ms, id LIMIT ?3 OFFSET ?4`, keys, reason, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Item
	for rows.Next() {
		r, err := scanLeftover(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, r.item(p))
	}
	return out, total, rows.Err()
}

// item is the row as the list shows it.
func (r leftover) item(p *places) Item {
	it := Item{ID: r.id, Kind: Leftovers, Reason: r.reason, Name: path.Base(r.rel), Why: r.why(),
		Fixes: []string{"delete", "keep"}, Frees: r.size}
	it.Place, it.Folder = r.place(p)
	written := time.UnixMilli(r.mtime).UTC()
	it.Time = &written
	it.Safe = p.now.Sub(written) > safeAge
	return it
}

// place names where a leftover is: its folder in its library folder, or in
// the records folder.
func (r leftover) place(p *places) (string, *library.Folder) {
	dir := path.Dir("/" + r.rel)[1:]
	if !r.root.Valid {
		return strings.TrimSuffix("Records folder/"+dir, "/"), nil
	}
	return p.in(r.root.String, dir), &library.Folder{Root: r.root.String, Path: dir}
}

// why says what a leftover is left over from.
func (r leftover) why() string {
	name := path.Base(r.rel)
	lower := strings.ToLower(name)
	switch r.reason {
	case library.LeftPartial:
		switch {
		case strings.HasSuffix(lower, ".part"):
			return "A partial file that no download is writing to."
		case strings.HasSuffix(lower, ".part.json"):
			return "A resume file for a partial file that no download is writing to."
		case strings.Contains(lower, ".part.stale"):
			return "A partial file set aside because it didn't match its download."
		case strings.Contains(lower, ".part.corrupt"):
			return "A download set aside because its SHA256 didn't match."
		}
		return "A resume file left partly written when the app stopped."
	case library.LeftBeside:
		return fmt.Sprintf("Named after “%s”, which isn't in this folder.", namedAfter(name))
	case library.LeftRecord:
		return fmt.Sprintf("A record of “%s”, which isn't in the library.", strings.TrimSuffix(name, path.Ext(name)))
	case library.LeftMoving:
		return "A copy left by a move that was stopped."
	}
	return ""
}

// namedAfter is the model a file beside one is named after, as it is spelled:
// a record's model's file name, else the stem the file starts with.
func namedAfter(name string) string {
	lower := strings.ToLower(name)
	for _, end := range []string{".metadata.json", ".cm-info.json", ".civitai.info", ".json"} {
		if strings.HasSuffix(lower, end) {
			return name[:len(name)-len(end)]
		}
	}
	if i := strings.LastIndex(lower, ".preview."); i > 0 {
		return name[:i]
	}
	return name
}

func (l leftovers) row(ctx context.Context, id int64) (leftover, error) {
	r, err := scanLeftover(l.t.db.Read().QueryRowContext(ctx, `SELECT `+leftoverColumns+` FROM tend_leftovers WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return r, errNoItem
	}
	return r, err
}

func (l leftovers) keys(ctx context.Context, p *places, ids []int64) (map[int64]string, error) {
	return readKeys(ctx, l.t.db, `SELECT id, key FROM tend_leftovers WHERE `+visible+` AND id IN (SELECT value FROM json_each(?))`,
		ids, fetchedKeys(p))
}

// still says why a leftover isn't one now, "" when it still is. seen keeps
// the folders read for it: a plan's, or a run's.
func (l leftovers) still(ctx context.Context, p *places, lf library.Leftover, seen library.Listed) (string, error) {
	if lf.Reason == library.LeftPartial && fetched(lf.Path, p.unfinished) {
		return "a download is writing to it now", nil
	}
	return l.t.opts.Library.StillLeftover(ctx, lf, seen)
}

func (l leftovers) plan(ctx context.Context, p *places, id int64, fix, _ string) (Step, string, error) {
	if fix != "delete" && fix != "keep" {
		return Step{}, "", apperr.Invalidf("items", "A leftover's fix is delete or keep.")
	}
	r, err := l.row(ctx, id)
	if errors.Is(err, errNoItem) {
		return Step{}, offList, nil
	} else if err != nil {
		return Step{}, "", err
	}
	name := path.Base(r.rel)
	if fix == "keep" {
		return keepStep(l.t, Leftovers, name, r.key), "", nil
	}
	named := Step{Name: name}
	fi, err := os.Lstat(r.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return named, "it is already gone", nil
	case err != nil:
		return named, "it can't be read", nil
	case !fsx.Regular(fi.Mode()):
		return named, "it isn't a file", nil
	case fi.Size() != r.size || fi.ModTime().UnixMilli() != r.mtime:
		// The list says what a scan read of it, how long ago it was written
		// too: a file written since isn't the one listed.
		return named, "it changed since the last scan", nil
	}
	lf := r.leftover()
	if why, err := l.still(ctx, p, lf, p.listed); err != nil || why != "" {
		return named, why, err
	}
	if !l.t.opts.Library.HasTrash(filepath.Dir(r.path)) {
		return named, "its drive has no Recycle Bin, and Tidy up never deletes files permanently", nil
	}
	place, _ := r.place(p)
	s := Step{Op: "delete", Name: name, Title: "Delete " + name, Frees: lf.Size,
		Files:  []File{{Name: name, Place: place, Role: r.reason, Size: lf.Size, Does: "trash"}},
		Checks: []Check{ownerCheck(r)},
		sum:    fmt.Sprintf("%s\x00%d\x00%d", r.path, lf.Size, lf.MTime)}
	s.run = func(ctx context.Context, _ *jobs.Task) (string, error) {
		fi, err := os.Lstat(lf.Path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return "it was already gone", l.forget(ctx, r.id)
		case err != nil:
			return "it can't be read", nil
		case !fsx.Regular(fi.Mode()) || fi.Size() != lf.Size || fi.ModTime().UnixMilli() != lf.MTime:
			return "it changed since the plan was made", nil
		}
		now, err := l.t.places(ctx)
		if err != nil {
			return "", err
		}
		// The folder as the run's first step in it read it, never as the
		// plan did: the job may have waited since.
		if why, err := l.still(ctx, now, lf, p.ran); err != nil || why != "" {
			return why, err
		}
		// The folder's time moves for this delete, and the run's reading of
		// it holds through it: if it held until now, which a step that reads
		// nothing of the folder (a partial file's) is asked here too.
		took := p.ran.Taking(lf.Path)
		if why := l.t.opts.Library.TrashFiles([]library.Leftover{lf}); why != "" {
			return why, nil
		}
		took()
		return "", l.forget(ctx, r.id)
	}
	return s, "", nil
}

// ownerCheck is the check that nothing owns a leftover: what made it one.
func ownerCheck(r leftover) Check {
	switch r.reason {
	case library.LeftPartial:
		return Check{Check: "unused", Text: "No download is writing to it."}
	case library.LeftBeside:
		return Check{Check: "unowned", Text: "The model it is named after isn't in its folder."}
	case library.LeftRecord:
		return Check{Check: "unowned", Text: "No library folder has a model at the place this record is for."}
	}
	return Check{Check: "unowned", Text: "No move in progress is writing it."}
}

// forget drops a leftover gone from the list.
func (l leftovers) forget(ctx context.Context, id int64) error {
	ctx = context.WithoutCancel(ctx) // what was done is written
	return l.t.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM tend_leftovers WHERE id = ?`, id)
		return err
	})
}

// keepStep takes an item off its list for good: it touches no file.
func keepStep(t *Tend, kind, name, key string) Step {
	s := Step{Op: "keep", Name: name, Title: "Ignore " + name + " from now on", sum: key}
	s.run = func(ctx context.Context, _ *jobs.Task) (string, error) {
		return "", t.keep(context.WithoutCancel(ctx), kind, key)
	}
	return s
}
