package library

// Moving models (docs/spec.md, § 6 "Working with models"): to another library
// folder, or anywhere the person picks, with the files beside them, never over
// a file. On one volume each file is renamed; across volumes it is copied to
// <name>.moving beside where it goes, synced and checked against the original,
// renamed into place, and only then is the original deleted. The moves table
// says how far each model got, so a move the app was stopped in the middle of
// is undone (still copying) or finished (placing) at the next start: a model
// is always whole, in one place or the other.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/hashing"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/layout"
	"github.com/doatech/modelgrimoire/internal/safepath"
	"github.com/doatech/modelgrimoire/internal/sidecar"
)

const (
	movingSuffix = ".moving"
	copyChunk    = 4 << 20  // a copy reads and writes this much at a time
	spareRoom    = 64 << 20 // a drive keeps this much free after a copy
	undosKept    = 20       // the last moves Undo can take back
)

// Dest is where a move goes: a folder in a library folder, or the folder the
// person picked in the folder dialog, which may be outside the library.
type Dest struct {
	Folder *Folder
	Path   string // absolute; only from the folder dialog
}

// target is where one model goes: a folder in a library folder (root), or one
// outside the library (root.ID ""), and, for a rename, its new file name.
type target struct {
	root Root
	dir  string // absolute
	rel  string // the folder inside root, with forward slashes
	name string // the model's file name there; "" keeps its own
}

// pair is one file of a move: where it is, where it goes, and whether it is
// copied (across volumes) or renamed.
type pair struct {
	From string `json:"from"`
	To   string `json:"to"`
	Copy bool   `json:"copy"`
}

// plan is how one model moves, as the moves table keeps it.
type plan struct {
	Files []pair `json:"files"` // the model's own files first, then the files beside it
	Own   int    `json:"own"`   // how many of Files are the model's own
	Root  string `json:"root"`  // the library folder it goes to; "" outside the library
	Rel   string `json:"rel"`   // its first file's path there
	// Record is where our record goes, "" for none: renamed, it names the
	// model's new file name.
	Record string `json:"record,omitempty"`
	// oldRecord is a record beside the model that stays where it is: one
	// from before the records folder, as the model leaves the library.
	oldRecord bool
}

// moveItem is one model of a move job and where it goes.
type moveItem struct {
	m  *known
	tg target
}

// undoItem is where a moved model was, and its name there, for Undo.
type undoItem struct {
	id   int64
	from Folder
	name string
}

// skip is a model a move left where it was, and why.
type skip struct {
	name, why string
}

// moveState is what a move job keeps between its models.
type moveState struct {
	roots    []Root
	listings map[string]map[string]int // a folder's names, lower-cased, read once: how many have each
	sources  map[string]*dirIndex      // a preview's source folders, each read once
	wr       *writer
	moved    int
	skipped  []skip
	undo     []undoItem
	done     int64 // bytes, for progress
	total    int64
}

// The steps of a move, for tests that stop it in the middle (l.step).
const (
	stepCopying = "copying" // the first bytes of a copy are written
	stepSynced  = "synced"  // every copy is synced and checked; the journal says copying still
	stepPlacing = "placing" // the journal says placing; nothing is in place yet
	stepPlaced  = "placed"  // the first file is in place
	stepAll     = "all"     // every file is in place; the originals are still there
	stepDeleted = "deleted" // the originals are gone; the model's row is as it was
	// A delete's, move's or rename's job has started; nothing is read yet.
	stepStarting = "starting"
)

var errMoving = apperr.New(apperr.Conflict, "That model is already being moved.")

// Move queues a disk job that moves the models a selection names to dest, and
// answers it. A query that can't be read is refused with its *query.Error, and
// a folder that can't be one, at once.
func (l *Library) Move(ctx context.Context, sel Selection, dest Dest) (jobs.Job, error) {
	where, args, err := sel.where()
	if err != nil {
		return jobs.Job{}, err
	}
	if sel.Range != nil {
		// Its rows are taken now: a move queued before this one may take
		// rows out of the query, which would shift the range onto others.
		if where, args, err = l.rowsNow(ctx, where, args); err != nil {
			return jobs.Job{}, err
		}
	}
	roots, err := l.Roots(ctx)
	if err != nil {
		return jobs.Job{}, err
	}
	tg, err := targetOf(roots, dest)
	if err != nil {
		return jobs.Job{}, err
	}
	if err := checkFolder(tg); err != nil {
		return jobs.Job{}, err
	}
	if why, err := l.unwalked(ctx, tg); err != nil {
		return jobs.Job{}, err
	} else if why != "" {
		return jobs.Job{}, apperr.Invalidf("dest", "%s", why)
	}
	place := placeWords(roots, tg)
	say := func(st *moveState, of int) string { return movedText(st, place, of) }
	return l.moveJob(ctx, "Moving models to "+place, true, say, func(ctx context.Context) ([]moveItem, error) {
		models, err := l.selected(ctx, where, args)
		if err != nil {
			return nil, err
		}
		items := make([]moveItem, len(models))
		for i, m := range models {
			items[i] = moveItem{m, tg}
		}
		return items, nil
	})
}

// UndoMove queues a move job that takes back what the move job job moved
// (or renamed): each model to the folder it was in, under the name it had.
func (l *Library) UndoMove(ctx context.Context, job int64) (jobs.Job, error) {
	l.undoMu.Lock()
	items, ok := l.undos[job]
	// Once: a second Undo would take back what moved since.
	delete(l.undos, job)
	l.undoOrder = slices.DeleteFunc(l.undoOrder, func(j int64) bool { return j == job })
	l.undoMu.Unlock()
	if !ok {
		return jobs.Job{}, apperr.New(apperr.NotFound, "That move can no longer be undone.")
	}
	say := func(st *moveState, of int) string { return movedText(st, "", of) }
	return l.moveJob(ctx, "Moving models back", false, say, func(ctx context.Context) ([]moveItem, error) {
		roots, err := l.Roots(ctx)
		if err != nil {
			return nil, err
		}
		var out []moveItem
		for _, u := range items {
			m, err := scanKnown(l.db.Read().QueryRowContext(ctx, knownByID, u.id))
			if errors.Is(err, sql.ErrNoRows) {
				continue // gone since
			} else if err != nil {
				return nil, err
			}
			tg, err := targetOf(roots, Dest{Folder: &u.from})
			if err != nil {
				continue // its library folder was removed
			}
			if m.name != u.name {
				tg.name = u.name // renamed: named back
			}
			out = append(out, moveItem{m, tg})
		}
		return out, nil
	})
}

// rowsNow is a selection's condition as the ids of the models it names now.
func (l *Library) rowsNow(ctx context.Context, where string, args []any) (string, []any, error) {
	rows, err := l.db.Read().QueryContext(ctx, `SELECT id FROM models WHERE `+where, args...)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return "", nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return "", nil, err
	}
	// Not Selection{IDs}: a range takes more rows than a body's ids.
	list, _ := json.Marshal(ids)
	return "id IN (SELECT value FROM json_each(?))", []any{string(list)}, nil
}

// selected reads the models a selection's condition names, in path order.
func (l *Library) selected(ctx context.Context, where string, args []any) ([]*known, error) {
	rows, err := l.db.Read().QueryContext(ctx, `SELECT `+knownColumns+` FROM models WHERE `+where+` ORDER BY root_id, rel_path`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*known
	for rows.Next() {
		m, err := scanKnown(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// unwalked says why the scan would leave models in a move's folder out of
// the library, "" when it wouldn't: a folder it skips on the way, one too
// deep, or one hidden.
func (l *Library) unwalked(ctx context.Context, tg target) (string, error) {
	if tg.root.ID == "" || tg.rel == "" {
		return "", nil
	}
	parts := strings.Split(tg.rel, "/")
	if len(parts) > maxDepth {
		return "That folder is deeper than the scan goes, so models moved there would leave the library.", nil
	}
	for _, p := range parts {
		if skipped(p) {
			return fmt.Sprintf("The scan skips “%s”, so models moved there would leave the library.", p), nil
		}
	}
	hidden, err := l.hiddenSets(ctx)
	if err != nil {
		return "", err
	}
	if hiddenUnder(strings.ToLower(tg.rel)+"/", hidden[tg.root.ID]) {
		return "That folder is hidden, so models moved there would leave the library.", nil
	}
	return "", nil
}

// targetOf reads where a move goes.
func targetOf(roots []Root, dest Dest) (target, error) {
	if dest.Folder != nil {
		i := slices.IndexFunc(roots, func(r Root) bool { return r.ID == dest.Folder.Root })
		if i < 0 {
			return target{}, apperr.Invalidf("dest", "There is no such library folder.")
		}
		rel, err := safepath.Rel(dest.Folder.Path)
		if err != nil {
			return target{}, apperr.Invalidf("dest", "A folder is named by a path inside its library folder.")
		}
		dir, err := safepath.Join(roots[i].Path, rel)
		if err != nil {
			return target{}, apperr.Invalidf("dest", "A folder is named by a path inside its library folder.")
		}
		return target{root: roots[i], dir: dir, rel: rel}, nil
	}
	abs := filepath.Clean(dest.Path)
	if !filepath.IsAbs(abs) {
		return target{}, fmt.Errorf("library: a move to %q, which isn't absolute", dest.Path)
	}
	for _, r := range roots {
		if safepath.Inside(r.Path, abs) {
			rel := strings.Join(elements(abs)[len(elements(r.Path)):], "/")
			if _, err := safepath.Rel(rel); err != nil {
				return target{}, apperr.Invalidf("dest", "That folder's name can't be used on Windows.")
			}
			return target{root: r, dir: abs, rel: rel}, nil
		}
	}
	return target{dir: abs}, nil
}

// placeName names a target's folder for people: its path in its library
// folder (with the folder's label when there are several), or the whole path
// outside the library.
func placeName(roots []Root, tg target) string {
	switch {
	case tg.root.ID == "":
		return tg.dir
	case tg.rel == "":
		return tg.root.Label
	case len(roots) > 1:
		return tg.root.Label + "/" + tg.rel
	}
	return tg.rel
}

// placeWords names a target's folder in a sentence, as the UI writes a
// folder: "loras / SDXL", with its library folder first where there are
// several ("ComfyUI portable › loras / SDXL").
func placeWords(roots []Root, tg target) string {
	if tg.root.ID == "" || tg.rel == "" {
		return placeName(roots, tg)
	}
	rel := strings.ReplaceAll(tg.rel, "/", " / ")
	if len(roots) > 1 {
		return tg.root.Label + " › " + rel
	}
	return rel
}

// checkFolder makes sure a move's folder can be used: each folder on the way
// to it inside its library folder is a folder, and a link the person made on
// the way leads somewhere. A folder that isn't there yet is made by the move.
func checkFolder(tg target) error {
	base := tg.root.Path
	if tg.root.ID == "" {
		base = tg.dir
	}
	dir := base
	parts := []string{""}
	if tg.rel != "" {
		parts = append(parts, strings.Split(tg.rel, "/")...)
	}
	for i, p := range parts {
		if i > 0 {
			dir = filepath.Join(dir, p)
		}
		fi, err := os.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) && i > 0 {
			return nil // made by the move, with what is below it
		}
		if err != nil {
			return apperr.Wrap(err, apperr.Conflict, "That folder can't be opened.")
		}
		if fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			// A link the person made must lead to a folder: one that
			// leads nowhere may lead to an unplugged drive.
			if fi, err = os.Stat(dir); err != nil {
				return apperr.New(apperr.Conflict, "That folder is behind a link whose target is missing, perhaps on a drive that isn't connected.")
			}
		}
		if !fi.IsDir() {
			return apperr.New(apperr.Conflict, fmt.Sprintf("There's a file called “%s” where that folder would be.", fi.Name()))
		}
	}
	return nil
}

// moveJob adds a disk job for the person that moves the items items reads
// when it starts, says in Activity what it did (say: models.stayed when it
// moved none, which Activity doesn't mark as done), and, when undoable,
// keeps what it moved for Undo: a move back has none of its own.
func (l *Library) moveJob(ctx context.Context, title string, undoable bool, say func(st *moveState, of int) string,
	items func(context.Context) ([]moveItem, error)) (jobs.Job, error) {
	if l.opts.Jobs == nil {
		return jobs.Job{}, apperr.New(apperr.Conflict, "Models can't be moved here.")
	}
	return l.opts.Jobs.Add(ctx, jobs.Spec{Kind: "move", Lane: jobs.Disk, Title: title, ByPerson: true},
		func(ctx context.Context, t *jobs.Task) error {
			defer l.libraryChanged()
			// Watched before its models are read: one removed from then on
			// stays out of its Undo.
			l.watchUndo(t.ID())
			l.at(stepStarting)
			list, err := items(ctx)
			if err != nil {
				l.keepUndo(t.ID(), nil)
				// A refusal is told by the job's failure, which says why; a
				// stop isn't a failure, so its entry says it.
				if ctx.Err() != nil {
					if _, err := l.opts.Jobs.AddActivity(context.Background(), "models.stayed", "Stopped. "+say(&moveState{}, 0), jobs.Ref{"job": t.ID()}); err != nil {
						l.log.Warn("couldn't add a move to the activity list", "err", err)
					}
				}
				return err
			}
			st, err := l.moveAll(ctx, t, list)
			// Undo is kept before the entry offers it: the page may ask at once.
			ref := jobs.Ref{"job": t.ID()}
			kept := st.undo
			if !undoable {
				kept = nil
			}
			if l.keepUndo(t.ID(), kept) {
				ref["undo"] = 1
			}
			// Said even when nothing was there to move: the page waits for it.
			text := say(st, len(list))
			if err != nil && ctx.Err() != nil {
				text = "Stopped. " + text
			}
			kind := "models.moved"
			if st.moved == 0 {
				kind = "models.stayed"
			}
			if _, err := l.opts.Jobs.AddActivity(context.Background(), kind, text, ref); err != nil {
				l.log.Warn("couldn't add a move to the activity list", "err", err)
			}
			return err
		})
}

// moveAll moves each item in turn, writing the models' rows in batches as a
// scan does, and once the oldest has waited a second, a copy across drives
// asking as it goes. A stop leaves the model in hand where it was.
func (l *Library) moveAll(ctx context.Context, t *jobs.Task, items []moveItem) (*moveState, error) {
	st := &moveState{listings: map[string]map[string]int{}, wr: l.newTimedWriter()}
	roots, err := l.Roots(ctx)
	if err != nil {
		return st, err
	}
	st.roots = roots
	for _, it := range items {
		st.total += it.m.size
	}
	var stopped error
	for _, it := range items {
		if err := t.GiveWay(ctx); err != nil {
			stopped = err
			break
		}
		t.Progress(jobs.Progress{Done: st.done, Total: st.total, Note: it.m.name})
		why, err := l.moveOne(ctx, t, st, it)
		if err != nil {
			stopped = err
			break
		}
		if why != "" {
			st.skipped = append(st.skipped, skip{it.m.name, why})
		}
		st.done += it.m.size
	}
	st.wr.flush()
	if st.wr.err != nil {
		return st, st.wr.err
	}
	if st.moved > 0 {
		l.hub.Publish("library.changed", map[string]any{"roots": rootIDs(roots)})
	}
	return st, stopped
}

// moveOne moves one model and queues its row's change. It answers why the
// model stayed where it was, or an error that stops the job: the job was
// stopped (the model stays), or the database failed.
func (l *Library) moveOne(ctx context.Context, t *jobs.Task, st *moveState, it moveItem) (string, error) {
	m, tg := it.m, it.tg
	// From its plan to its journal row, no note is written into its record:
	// one made meanwhile wouldn't be in the plan, and would stay behind.
	unlock, err := l.lockPersonal(ctx, m.id)
	if err != nil {
		return "", err
	}
	defer unlock()
	i := slices.IndexFunc(st.roots, func(r Root) bool { return r.ID == m.root })
	if i < 0 {
		return "its library folder was removed", nil
	}
	p, why := l.planMove(ctx, st, st.roots[i], m, tg, false)
	if why != "" {
		return why, nil
	}
	held, why := holdAll(p)
	defer func() {
		for _, h := range held {
			h.Close()
		}
	}()
	if why != "" {
		return why, nil
	}
	for _, f := range p.Files {
		if f.Copy {
			if free, err := l.freeSpace(filepath.Dir(f.To)); err == nil && free < copyBytes(p)+spareRoom {
				return "there isn't room for it on that drive", nil
			}
			break
		}
	}
	if err := l.journal(ctx, m.id, p); err != nil {
		if errors.Is(err, errMoving) {
			return "it is already being moved", nil
		}
		return "", err
	}
	unlock()
	forget := func() error {
		return l.db.Write(context.Background(), func(tx *sql.Tx) error {
			_, err := tx.Exec(`DELETE FROM moves WHERE model_id = ?`, m.id)
			return err
		})
	}

	// Copy what crosses volumes, each to <name>.moving beside where it goes.
	if err := l.copyAll(ctx, t, st, p); err != nil {
		removeMoving(p)
		if ferr := forget(); ferr != nil {
			return "", ferr
		}
		if ctx.Err() != nil {
			return "", context.Cause(ctx)
		}
		l.log.Warn("couldn't copy a model to move it", "model", m.id, "err", err)
		return "it couldn't be copied there", nil
	}
	l.at(stepSynced)
	if err := l.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE moves SET phase = 'placing' WHERE model_id = ?`, m.id)
		return err
	}); err != nil {
		removeMoving(p)
		forget()
		return "", err
	}
	l.at(stepPlacing)

	// Into place, the model's own files first. A name taken since it was
	// looked at puts back what was placed.
	for n, f := range p.Files {
		var err error
		switch {
		case f.Copy:
			err = fsx.RenameNoReplace(f.To+movingSuffix, f.To)
		case caseOnly(f):
			if err = held[n].Rename(f.To + movingSuffix); err == nil {
				err = held[n].Rename(f.To)
			}
		default:
			err = held[n].Rename(f.To)
		}
		if err != nil {
			l.log.Info("couldn't put a moved file in place", "file", f.To, "err", err)
			putBack(p, held, n)
			removeMoving(p)
			if ferr := forget(); ferr != nil {
				return "", ferr
			}
			if errors.Is(err, fs.ErrExist) {
				return fmt.Sprintf("a file called “%s” is in that folder", filepath.Base(f.To)), nil
			}
			return "it couldn't be placed there", nil
		}
		if n == 0 {
			l.at(stepPlaced)
		}
	}
	l.at(stepAll)
	// The copies' originals go. One that can't (issue #76) undoes the move
	// while none has gone for good: the model stays whole where it was.
	var removed []*fsx.Held
	for n, f := range p.Files {
		if !f.Copy {
			continue
		}
		err := l.removeOriginal(held[n])
		if err == nil {
			removed = append(removed, held[n])
			continue
		}
		l.log.Warn("couldn't remove a moved file's original", "file", f.From, "err", err)
		kept := true
		for _, h := range removed {
			if h.Keep() != nil {
				kept = false // gone already, as files go at once outside Windows
			}
		}
		if !kept {
			break
		}
		putBack(p, held, len(p.Files))
		if ferr := forget(); ferr != nil {
			return "", ferr
		}
		return "its original couldn't be removed", nil
	}
	for _, h := range held {
		h.Close() // on Windows a removed original goes now
	}
	held = nil
	l.at(stepDeleted)
	nameRecord(p, l.log)

	st.moved++
	if tg.root.ID != "" {
		st.undo = append(st.undo, undoItem{id: m.id, from: Folder{Root: m.root, Path: path.Dir("/" + m.rel)[1:]}, name: m.name})
	}
	st.placed(p)
	st.wr.add(l.movedWrite(st.roots, m, p))
	return "", st.wr.err
}

// caseOnly reports whether a file is renamed only in its case. It goes
// through <name>.moving, as some file systems take a name in another case for
// the file itself.
func caseOnly(f pair) bool {
	return !f.Copy && f.From != f.To && filepath.Dir(f.From) == filepath.Dir(f.To) && strings.EqualFold(filepath.Base(f.From), filepath.Base(f.To))
}

// planMove works out a model's files and where each goes. It answers why the
// model can't go when it can't, never touching a file: its file is gone, or a
// name it needs there is taken (in any case). dry makes no folder, for
// Move's preview: a folder not there yet is read as empty.
func (l *Library) planMove(ctx context.Context, st *moveState, src Root, m *known, tg target, dry bool) (plan, string) {
	if m.state != "present" {
		return plan{}, "its file isn't there"
	}
	oldAbs := filepath.Join(src.Path, filepath.FromSlash(m.rel))
	oldDir := filepath.Dir(oldAbs)
	name := cmpOr(tg.name, m.name)
	if safepath.Inside(oldDir, tg.dir) && safepath.Inside(tg.dir, oldDir) && name == m.name {
		return plan{}, "it is already in that folder"
	}
	if dry {
		if err := checkFolder(tg); err != nil {
			return plan{}, apperr.From(err).Message
		}
	} else if err := makeFolder(tg); err != nil {
		return plan{}, apperr.From(err).Message
	}
	// A preview, which moves nothing, reads each folder once; a move reads it
	// again for each model, as the ones before it changed it.
	ix := st.sources[oldDir]
	if ix == nil || !dry {
		entries, err := readDir(oldDir)
		if err != nil {
			return plan{}, "its folder can't be read"
		}
		ix = newDirIndex(entries)
		if dry {
			st.sources[oldDir] = ix
		}
	}
	stem := strings.TrimSuffix(m.name, filepath.Ext(m.name))
	newStem := strings.TrimSuffix(name, filepath.Ext(name))
	// A companion keeps what follows the stem: an ending of plain letters, the
	// same length lower-cased.
	renamed := func(file string) string {
		rest := len(strings.ToLower(file)) - len(strings.ToLower(stem))
		return newStem + file[len(file)-rest:]
	}

	p := plan{Root: tg.root.ID, Rel: path.Join(tg.rel, name)}
	own := m.ownFiles(ix)
	if len(own) == 0 {
		return plan{}, "its file isn't there"
	}
	for _, e := range own {
		if e.Type()&fs.ModeSymlink != 0 {
			return plan{}, "it is a link to a file elsewhere: move that file instead"
		}
		to := e.Name()
		if tg.name != "" {
			to = name
		}
		p.Files = append(p.Files, pair{From: filepath.Join(oldDir, e.Name()), To: filepath.Join(tg.dir, to)})
	}
	p.Own = len(p.Files)

	// The files beside it: our record always, the rest as the settings say.
	// Out of the library, the records folder's record is the one that goes
	// beside it, as a scan reads it over the one beside: that one, from
	// before the folder was set, stays where it is. A records folder that is
	// a library folder makes them one file, planned once, as the records
	// folder's.
	mirrored := l.mirroredRecord(st.roots, oldAbs)
	for _, b := range companionsOf(m.name, oldDir, ix, own, l.opts.MoveSidecars == nil || l.opts.MoveSidecars()) {
		if b.role == roleRecord && mirrored != "" {
			if sameFile(b.path, mirrored) {
				continue
			}
			if tg.root.ID == "" {
				p.oldRecord = true
				continue
			}
		}
		to := filepath.Join(tg.dir, renamed(filepath.Base(b.path)))
		p.Files = append(p.Files, pair{From: b.path, To: to})
		if b.role == roleRecord {
			p.Record = to
		}
	}
	if from := mirrored; from != "" {
		// Out of the library, it goes beside the model: the records folder
		// keeps the library's.
		to := filepath.Join(tg.dir, sidecar.RecordName(name))
		var err error
		if tg.root.ID != "" {
			to, err = sidecar.MirrorPath(l.records(), sidecarRoots(st.roots), filepath.Join(tg.dir, name))
		}
		if err != nil || !dry && os.MkdirAll(filepath.Dir(to), 0o755) != nil {
			return plan{}, "its record can't be moved with it"
		}
		if to != from {
			p.Files = append(p.Files, pair{From: from, To: to})
			p.Record = to
		}
	}

	// A file beside it already called as it will be stays as it is.
	p.Files = append(p.Files[:p.Own], slices.DeleteFunc(p.Files[p.Own:], func(f pair) bool { return f.From == f.To })...)

	// Nothing is written over: each name it needs is free, whatever its case.
	for i := range p.Files {
		f := &p.Files[i]
		same, err := l.sameVolume(filepath.Dir(f.From), existing(filepath.Dir(f.To)))
		if err != nil {
			return plan{}, "the folder can't be opened"
		}
		f.Copy = !same
		names, err := st.listing(filepath.Dir(f.To))
		if err != nil {
			return plan{}, "the folder can't be read"
		}
		// The file itself, renamed in another case, takes its own name.
		self := 0
		if caseOnly(*f) {
			self = 1
		}
		if names[strings.ToLower(filepath.Base(f.To))] > self {
			return plan{}, fmt.Sprintf("a file called “%s” is in that folder", filepath.Base(f.To))
		}
		if (f.Copy || caseOnly(*f)) && names[strings.ToLower(filepath.Base(f.To)+movingSuffix)] > 0 {
			return plan{}, fmt.Sprintf("a file called “%s” is in that folder", filepath.Base(f.To)+movingSuffix)
		}
	}
	if tg.root.ID != "" {
		// A model listed there whose file is gone keeps the name too.
		var state string
		err := l.db.Read().QueryRowContext(ctx, `SELECT state FROM models WHERE root_id = ? AND rel_path = ? AND id != ?`,
			tg.root.ID, p.Rel, m.id).Scan(&state)
		switch {
		case err == nil && state == "missing":
			return plan{}, "a missing model with that name is listed in that folder"
		case err == nil:
			return plan{}, fmt.Sprintf("a file called “%s” is in that folder", name)
		}
	}
	return p, ""
}

// companionsOf are the files beside a model in its folder's listing that go
// where it goes: our record always, the rest (other tools' files, pictures,
// <stem>.txt) when others is true and no other model in the folder shares
// the stem they are named after.
func companionsOf(model, dir string, ix *dirIndex, own []fs.DirEntry, others bool) []besideFile {
	stem := strings.TrimSuffix(model, filepath.Ext(model))
	shared := false
	for _, e := range ix.stems[strings.ToLower(stem)] {
		if !slices.ContainsFunc(own, func(o fs.DirEntry) bool { return o.Name() == e.Name() }) {
			shared = true
		}
	}
	files := besidesOf(model, dir, ix.byName)
	if e, ok := ix.byName[strings.ToLower(stem)+".txt"]; ok && fsx.Regular(e.Type()) {
		files = append(files, besideFile{role: roleTriggers, path: filepath.Join(dir, e.Name())})
	}
	return slices.DeleteFunc(files, func(b besideFile) bool { return b.role != roleRecord && (!others || shared) })
}

// mirroredRecord is where a model's record is in the records folder, when the
// settings keep records there and one is: "" otherwise.
func (l *Library) mirroredRecord(roots []Root, abs string) string {
	mirror := l.records()
	if mirror == "" {
		return ""
	}
	p, err := sidecar.MirrorPath(mirror, sidecarRoots(roots), abs)
	if err != nil {
		return ""
	}
	if fi, err := os.Lstat(p); err != nil || !fsx.Regular(fi.Mode()) {
		return ""
	}
	return p
}

// dirIndex is a folder's listing looked up by name: built once a folder, so a
// plan for each of its models asks it without going through it again (a
// preview of 20,000 models in one folder).
type dirIndex struct {
	entries []fs.DirEntry
	byName  map[string]fs.DirEntry   // lower-cased name → the entry (the last of names that differ only in case)
	byLower map[string][]fs.DirEntry // lower-cased name → every entry of it
	stems   map[string][]fs.DirEntry // a model file's lower-cased stem → the model files of it
	gone    map[string]bool          // names a preview's earlier model took away
}

// remove takes name out, as a preview's earlier model moves it: the next one
// in the folder sees what the move would see, without reading it again.
func (ix *dirIndex) remove(name string) {
	lower := strings.ToLower(name)
	drop := func(list []fs.DirEntry) []fs.DirEntry {
		return slices.DeleteFunc(list, func(e fs.DirEntry) bool { return e.Name() == name })
	}
	if ix.byLower[lower] = drop(ix.byLower[lower]); len(ix.byLower[lower]) == 0 {
		delete(ix.byLower, lower)
		delete(ix.byName, lower)
	} else {
		ix.byName[lower] = ix.byLower[lower][len(ix.byLower[lower])-1]
	}
	if ext := filepath.Ext(lower); layout.ModelExt(ext) {
		stem := strings.TrimSuffix(lower, ext)
		if ix.stems[stem] = drop(ix.stems[stem]); len(ix.stems[stem]) == 0 {
			delete(ix.stems, stem)
		}
	}
	ix.gone[name] = true
}

func newDirIndex(entries []fs.DirEntry) *dirIndex {
	ix := &dirIndex{entries: entries, byName: map[string]fs.DirEntry{}, byLower: map[string][]fs.DirEntry{}, stems: map[string][]fs.DirEntry{}, gone: map[string]bool{}}
	for _, e := range entries {
		lower := strings.ToLower(e.Name())
		ix.byName[lower] = e
		ix.byLower[lower] = append(ix.byLower[lower], e)
		if ext := filepath.Ext(lower); layout.ModelExt(ext) {
			ix.stems[strings.TrimSuffix(lower, ext)] = append(ix.stems[strings.TrimSuffix(lower, ext)], e)
		}
	}
	return ix
}

// ownFiles are a model's own files in its folder's listing: its file, or every
// shard of its set, the first first.
func (m *known) ownFiles(ix *dirIndex) []fs.DirEntry {
	sm := shardName.FindStringSubmatch(m.name)
	if sm == nil || m.shards <= 1 {
		// Its own name first; one another app changed the case of is it too,
		// but not one of two that differ only in case.
		same := ix.byLower[strings.ToLower(m.name)]
		for _, e := range same {
			if e.Name() == m.name {
				return []fs.DirEntry{e}
			}
		}
		if len(same) != 1 {
			return nil
		}
		return same
	}
	var out []fs.DirEntry
	for _, e := range ix.entries {
		if ix.gone[e.Name()] {
			continue
		}
		s := shardName.FindStringSubmatch(e.Name())
		if s != nil && strings.EqualFold(s[1], sm[1]) && s[3] == sm[3] && strings.EqualFold(s[4], sm[4]) {
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(a, b fs.DirEntry) int {
		return strings.Compare(strings.ToLower(a.Name()), strings.ToLower(b.Name()))
	})
	return out
}

// listing is a folder's names, lower-cased, with how many files have each:
// read once per job, and kept as files come and go.
func (st *moveState) listing(dir string) (map[string]int, error) {
	if names, ok := st.listings[dir]; ok {
		return names, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	names := map[string]int{}
	for _, e := range entries {
		names[strings.ToLower(e.Name())]++
	}
	st.listings[dir] = names
	return names, nil
}

// placed keeps the listings, and the folders a preview read, as a plan's
// files went.
func (st *moveState) placed(p plan) {
	for _, f := range p.Files {
		if ix, ok := st.sources[filepath.Dir(f.From)]; ok {
			ix.remove(filepath.Base(f.From))
		}
		if names, ok := st.listings[filepath.Dir(f.From)]; ok {
			names[strings.ToLower(filepath.Base(f.From))]--
		}
		if names, ok := st.listings[filepath.Dir(f.To)]; ok {
			names[strings.ToLower(filepath.Base(f.To))]++
		}
	}
}

// existing is dir, or the nearest folder above it that is there: a preview
// asks the volume of a folder the move will make.
func existing(dir string) string {
	for {
		if _, err := os.Stat(dir); err == nil {
			return dir
		}
		up := filepath.Dir(dir)
		if up == dir {
			return dir
		}
		dir = up
	}
}

// makeFolder makes the folder a move goes to, checking the way to it first.
func makeFolder(tg target) error {
	if err := checkFolder(tg); err != nil {
		return err
	}
	if err := os.MkdirAll(tg.dir, 0o755); err != nil {
		return apperr.Wrap(err, apperr.Conflict, "That folder can't be made.")
	}
	return nil
}

// holdAll holds each file a plan moves; one another app keeps open leaves
// the model where it is, before any file is touched.
func holdAll(p plan) ([]*fsx.Held, string) {
	var held []*fsx.Held
	for _, f := range p.Files {
		h, err := fsx.Hold(f.From)
		if err != nil {
			for _, h := range held {
				h.Close()
			}
			switch {
			case errors.Is(err, fsx.ErrInUse):
				return nil, "it is open in another app, such as ComfyUI: close it there, then try again"
			case errors.Is(err, fs.ErrPermission):
				return nil, "Model Grimoire doesn't have permission to change its folder"
			}
			return nil, "its files can't be opened"
		}
		held = append(held, h)
	}
	return held, ""
}

// copyBytes is how many bytes a plan copies.
func copyBytes(p plan) int64 {
	var n int64
	for _, f := range p.Files {
		if f.Copy {
			if fi, err := os.Stat(f.From); err == nil {
				n += fi.Size()
			}
		}
	}
	return n
}

// journal writes a plan to the moves table before any file is touched.
func (l *Library) journal(ctx context.Context, id int64, p plan) error {
	phase := "placing"
	if slices.ContainsFunc(p.Files, func(f pair) bool { return f.Copy }) {
		phase = "copying"
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return l.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO moves (model_id, plan, phase) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`, id, string(b), phase)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errMoving
		}
		return nil
	})
}

// copyAll copies a plan's files that cross volumes, each to <name>.moving,
// synced, with its original's time, and checked: the same size and
// fingerprint.
func (l *Library) copyAll(ctx context.Context, t *jobs.Task, st *moveState, p plan) error {
	for _, f := range p.Files {
		if !f.Copy {
			continue
		}
		if err := l.copyFile(ctx, t, st, f.From, f.To+movingSuffix); err != nil {
			return err
		}
	}
	for _, f := range p.Files {
		if f.Copy {
			if err := sameBytes(f.From, f.To+movingSuffix); err != nil {
				return err
			}
		}
	}
	return nil
}

// copyFile copies from to a new file to for a move, as copyOut does, saying
// how far it got.
func (l *Library) copyFile(ctx context.Context, t *jobs.Task, st *moveState, from, to string) error {
	done, first := st.done, true
	return copyOut(ctx, from, to, func(n int) {
		done += int64(n)
		t.Progress(jobs.Progress{Done: min(done, st.total), Total: st.total, Note: filepath.Base(from)})
		st.wr.due() // the models moved before this one show where they are now
		if first {
			first = false
			l.at(stepCopying)
		}
	})
}

// copyOut copies from to a new file to, which must not be there, synced,
// stopping when ctx ends; wrote hears each write. The copy keeps the
// original's time and mode (on Windows, whether it is read-only).
func copyOut(ctx context.Context, from, to string, wrote func(n int)) error {
	src, err := fsx.OpenRead(from) // others may still rename or delete it meanwhile
	if err != nil {
		return err
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		return err
	}
	dst, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	buf := make([]byte, copyChunk)
	for {
		if ctx.Err() != nil {
			dst.Close()
			return context.Cause(ctx)
		}
		n, rerr := src.Read(buf)
		if n > 0 {
			if _, err := dst.Write(buf[:n]); err != nil {
				dst.Close()
				return err
			}
			wrote(n)
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			dst.Close()
			return rerr
		}
	}
	if err := dst.Sync(); err != nil {
		dst.Close()
		return err
	}
	if err := dst.Close(); err != nil {
		return err
	}
	if err := os.Chtimes(to, info.ModTime(), info.ModTime()); err != nil {
		return err
	}
	return os.Chmod(to, info.Mode().Perm())
}

// sameBytes checks a copy against its original: the same size and
// fingerprint.
func sameBytes(a, b string) error {
	fingerprint := func(p string) (int64, string, error) {
		f, err := fsx.OpenRead(p)
		if err != nil {
			return 0, "", err
		}
		defer f.Close()
		fi, err := f.Stat()
		if err != nil {
			return 0, "", err
		}
		fp, err := hashing.Fingerprint(f, fi.Size())
		return fi.Size(), fp, err
	}
	sa, fa, err := fingerprint(a)
	if err != nil {
		return err
	}
	sb, fb, err := fingerprint(b)
	if err != nil {
		return err
	}
	if sa != sb || fa != fb {
		return fmt.Errorf("library: the copy of %s doesn't match it", a)
	}
	return nil
}

// removeMoving removes the copies of a plan not put in place.
func removeMoving(p plan) {
	for _, f := range p.Files {
		if f.Copy {
			removeCopy(f.To + movingSuffix)
		}
	}
}

// removeCopy removes a copy a move made, read-only as its original may be.
func removeCopy(path string) {
	if err := fsx.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		os.Remove(path)
	}
}

// removeOriginal removes the original of a file a move copied. Outside
// Windows it goes by its name, so just before, the name must still lead to
// the file held, the one that was copied: a file another app put there
// since stays, as an original that can't be removed does.
func (l *Library) removeOriginal(h *fsx.Held) error {
	if l.unremovable != nil && l.unremovable(h.Path()) {
		return fs.ErrPermission
	}
	if !h.Named() {
		return errNotTheOriginal
	}
	return h.Remove()
}

var errNotTheOriginal = errors.New("library: another file is at the original's name")

// putBack undoes the first n files a plan put in place: a copy is removed (its
// original is still there), a renamed file renamed back.
func putBack(p plan, held []*fsx.Held, n int) {
	for i := range n {
		f := p.Files[i]
		if f.Copy {
			removeCopy(f.To)
		} else {
			held[i].Rename(f.From) // if it can't go back, it is where it went: the next scan finds it
		}
	}
	// The file that couldn't be placed may be half way through a rename in
	// case.
	if n < len(p.Files) && caseOnly(p.Files[n]) && held[n].Path() != p.Files[n].From {
		held[n].Rename(p.Files[n].From)
	}
}

// movedWrite is the change to a moved model's row, as a scan would write it
// for the file where it is now: its row keeps its id, so its note, marks,
// collections and identity stay. A model moved out of the library leaves it.
func (l *Library) movedWrite(roots []Root, m *known, p plan) write {
	i := slices.IndexFunc(roots, func(r Root) bool { return r.ID == p.Root })
	if p.Root == "" || i < 0 {
		return write{remove: m.id, journal: m.id}
	}
	root := roots[i]
	abs := filepath.Join(root.Path, filepath.FromSlash(p.Rel))
	dir := filepath.Dir(abs)
	f := found{rel: p.Rel, shards: 1}
	if m.shards > 1 {
		if sm := shardName.FindStringSubmatch(filepath.Base(abs)); sm != nil {
			if set, _, ok := shardSet(dir, path.Dir("/" + p.Rel)[1:], sm); ok {
				f = set
			}
		}
	}
	if f.size == 0 {
		if fi, err := os.Stat(abs); err == nil {
			f.size, f.mtime, f.head = fi.Size(), fi.ModTime().UnixMilli(), fi.Size()
		}
	}
	f.besides = l.besidesIn(roots, dir, f.name())
	x := l.inspect(abs, f)
	return write{m: m, moved: true, root: root, f: f, facts: x, values: l.merge(m, f, x), journal: m.id}
}

// at marks a step of a move, for tests that stop it there.
func (l *Library) at(step string) {
	if l.step != nil {
		l.step(step)
	}
}

// freeSpace is the free space of dir's drive.
func (l *Library) freeSpace(dir string) (int64, error) {
	if l.free != nil {
		return l.free(dir), nil
	}
	return fsx.FreeSpace(dir)
}

// sameVolume says whether a file in folder a can be renamed into folder b.
func (l *Library) sameVolume(a, b string) (bool, error) {
	if l.volumes != nil {
		return l.volumes(a, b), nil
	}
	return fsx.SameVolume(a, b)
}

// records is the records folder in the settings, "" for beside the models.
func (l *Library) records() string {
	if l.opts.Records == nil {
		return ""
	}
	return l.opts.Records()
}

func sidecarRoots(roots []Root) []sidecar.Root {
	var out []sidecar.Root
	for _, r := range roots {
		out = append(out, sidecar.Root{Label: r.Label, Path: r.Path, Main: r.Main})
	}
	return out
}

// movedText says what a move did: how many models went where (back, for
// Undo, place ""), and which stayed and why.
func movedText(st *moveState, place string, of int) string {
	var b strings.Builder
	switch {
	case st.moved == 0:
		b.WriteString("No model was moved.")
	case place == "" && st.moved == 1:
		b.WriteString("Moved 1 model back.")
	case place == "":
		fmt.Fprintf(&b, "Moved %d models back.", st.moved)
	case st.moved == 1 && of == 1:
		fmt.Fprintf(&b, "Moved 1 model to %s.", place)
	case st.moved == of:
		fmt.Fprintf(&b, "Moved %d models to %s.", st.moved, place)
	default:
		fmt.Fprintf(&b, "Moved %d of %d models to %s.", st.moved, of, place)
	}
	if n := len(st.skipped); n > 0 {
		if n == 1 {
			b.WriteString(" 1 stayed where it was: ")
		} else {
			fmt.Fprintf(&b, " %d stayed where they were: ", n)
		}
		b.WriteString(skipText(st.skipped))
		b.WriteString(".")
	}
	return b.String()
}

// skipText names up to three models left as they were, and why.
func skipText(skipped []skip) string {
	var b strings.Builder
	for i, s := range skipped[:min(len(skipped), 3)] {
		if i > 0 {
			b.WriteString("; ")
		}
		fmt.Fprintf(&b, "%s, as %s", s.name, s.why)
	}
	if n := len(skipped); n > 3 {
		fmt.Fprintf(&b, "; and %d more", n-3)
	}
	return b.String()
}

// watchUndo notes a move job that has started: the models removed while it
// runs are kept for keepUndo to leave out.
func (l *Library) watchUndo(job int64) {
	l.undoMu.Lock()
	defer l.undoMu.Unlock()
	if l.undoGone == nil {
		l.undoGone = map[int64]map[int64]bool{}
	}
	l.undoGone[job] = map[int64]bool{}
}

// Undoable answers the move jobs Undo can still take back, oldest first:
// one undone, past the last undosKept, or whose models have all left the
// library is not among them.
func (l *Library) Undoable() []int64 {
	l.undoMu.Lock()
	defer l.undoMu.Unlock()
	return append([]int64{}, l.undoOrder...)
}

// keepUndo keeps what a move moved, for Undo, the oldest going first, and
// answers whether it kept anything. A model removed since the move started
// is left out (forgetUndo).
func (l *Library) keepUndo(job int64, items []undoItem) bool {
	l.undoMu.Lock()
	defer l.undoMu.Unlock()
	gone := l.undoGone[job]
	delete(l.undoGone, job)
	if items = slices.DeleteFunc(items, func(u undoItem) bool { return gone[u.id] }); len(items) == 0 {
		return false
	}
	if l.undos == nil {
		l.undos = map[int64][]undoItem{}
	}
	l.undos[job] = items
	l.undoOrder = append(l.undoOrder, job)
	for len(l.undoOrder) > undosKept {
		delete(l.undos, l.undoOrder[0])
		l.undoOrder = l.undoOrder[1:]
	}
	return true
}

// forgetUndo drops the models removed from what Undo would move back:
// SQLite gives a new model the highest id once its row goes, and Undo would
// move that one (#132, answer 6). A move with none left has no Undo. A move
// still running keeps them until it ends, for keepUndo to leave out.
func (l *Library) forgetUndo(removed []int64) {
	if len(removed) == 0 {
		return
	}
	gone := map[int64]bool{}
	for _, id := range removed {
		gone[id] = true
	}
	l.undoMu.Lock()
	defer l.undoMu.Unlock()
	for _, g := range l.undoGone {
		for _, id := range removed {
			g[id] = true
		}
	}
	for job, items := range l.undos {
		if items = slices.DeleteFunc(items, func(u undoItem) bool { return gone[u.id] }); len(items) > 0 {
			l.undos[job] = items
			continue
		}
		delete(l.undos, job)
		l.undoOrder = slices.DeleteFunc(l.undoOrder, func(j int64) bool { return j == job })
	}
}

// libraryChanged notes a job that changed the library's files: a background
// scan that gave way to it stops, as what it read is older.
func (l *Library) libraryChanged() {
	l.scanMu.Lock()
	l.changesEnded++
	l.scanMu.Unlock()
}

// Recover finishes or undoes the moves and hard links the app was stopped in
// the middle of (the moves and links tables), before anything else reads the
// library: a model that was still being copied stays where it was and its
// copies go, each only while its original is there; one whose files were
// being put in place is finished there; a
// link or a separate leaves the model's name holding its bytes, linked or
// not, and nothing beside it; an offload's model is offloaded once its file
// went, else as it was (recoverOffloads). It also drops what the old UI's
// view tabs left (dropTabs). Run it once at start.
func (l *Library) Recover(ctx context.Context) error {
	if err := l.recoverMoves(ctx); err != nil {
		return err
	}
	if err := l.dropTabs(ctx); err != nil {
		return err
	}
	if err := l.recoverOffloads(ctx); err != nil {
		return err
	}
	return l.recoverLinks(ctx)
}

func (l *Library) recoverMoves(ctx context.Context) error {
	rows, err := l.db.Read().QueryContext(ctx, `SELECT model_id, plan, phase FROM moves`)
	if err != nil {
		return err
	}
	type entry struct {
		id    int64
		p     plan
		phase string
	}
	var list []entry
	for rows.Next() {
		var (
			e   entry
			raw string
		)
		if err := rows.Scan(&e.id, &raw, &e.phase); err != nil {
			rows.Close()
			return err
		}
		if err := json.Unmarshal([]byte(raw), &e.p); err != nil {
			// Its model is left as it is; the next scan finds it.
			l.log.Warn("a move under way can't be read", "model", e.id, "err", err)
			e.phase = "unread"
		}
		list = append(list, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(list) == 0 {
		return err
	}
	roots, err := l.Roots(ctx)
	if err != nil {
		return err
	}
	wr := l.newWriter()
	for _, e := range list {
		if e.phase == "unread" {
			wr.add(write{journal: e.id})
			continue
		}
		l.leftAway(ctx, e.p)
		p := e.p // what is put in place
		if e.phase == "copying" {
			// Still copying, by the journal: the model stays where it was
			// and its copies go, unless its original has gone and its copy
			// is it, whole, which is a move whose last steps reached the
			// disk and whose journal didn't. That one is finished as one
			// stopped while placing, with the copies that are proven: the
			// journal doesn't say each was checked.
			if !l.copiedWhole(ctx, e.id, e.p) {
				l.copiesKept(ctx, undoCopies(e.p))
				l.log.Info("undid a move the app was stopped in", "model", e.id)
				wr.add(write{journal: e.id})
				continue
			}
			p = provenCopies(e.p)
		}
		placed := finishPlacing(p, l.log)
		if placed {
			nameRecord(p, l.log)
			l.originalsAway(ctx, p)
		}
		if !placed || len(p.Files) < len(e.p.Files) {
			l.copiesKept(ctx, undoCopies(e.p)) // the copies not put in place
		}
		m, err := scanKnown(l.db.Read().QueryRowContext(ctx, knownByID, e.id))
		switch {
		case err == nil && placed:
			wr.add(l.movedWrite(roots, m, p))
		case err == nil || errors.Is(err, sql.ErrNoRows):
			wr.add(write{journal: e.id}) // the next scan finds it wherever it is
		default:
			return err
		}
		l.log.Info("finished a move the app was stopped in", "model", e.id, "whole", placed)
	}
	wr.flush()
	return wr.err
}

// undoCopies removes the copies a move the app was stopped in left, each
// only while its original is there: a copy whose original can't be found
// may be the only one (a power cut can keep an original's removal and lose
// what the journal and the copy's folder were last told), or its original
// is on a drive that isn't connected. It answers the copies it kept.
func undoCopies(p plan) (kept []string) {
	for _, f := range p.Files {
		if !f.Copy {
			continue
		}
		copied := f.To + movingSuffix
		if _, err := os.Lstat(f.From); err == nil {
			removeCopy(copied)
		} else if _, err := os.Lstat(copied); err == nil {
			kept = append(kept, copied)
		}
	}
	return kept
}

// copiedWhole reports whether a move the journal has as still copying is
// past that on disk: the original of the model's file has gone, which a
// move removes only once every copy is checked and in place, and its copy,
// in place or not yet, is the file the model's row describes, by size and
// fingerprint, as a copy is checked against its original. Only a model of
// one file is told so: a set's row holds no fingerprint of each shard.
func (l *Library) copiedWhole(ctx context.Context, id int64, p plan) bool {
	if p.Own != 1 || len(p.Files) == 0 || !p.Files[0].Copy {
		return false
	}
	f := p.Files[0]
	if _, err := os.Lstat(f.From); err == nil {
		return false
	}
	m, err := scanKnown(l.db.Read().QueryRowContext(ctx, knownByID, id))
	if err != nil || m.shards != 1 || m.fp == "" {
		return false
	}
	at := f.To + movingSuffix
	if _, err := os.Lstat(at); err != nil {
		at = f.To
	}
	file, err := fsx.OpenRead(at)
	if err != nil {
		return false
	}
	defer file.Close()
	fi, err := file.Stat()
	if err != nil || !fsx.Regular(fi.Mode()) || fi.Size() != m.size {
		return false
	}
	fp, err := hashing.Fingerprint(file, fi.Size())
	return err == nil && fp == m.fp
}

// provenCopies is plan p without the copies beside the model that nothing
// proves whole, for a move the journal has as still copying, which says of
// no copy that it was checked: a copy beside the model stays in the plan
// only while its original is there and the same (sameBytes), as the model's
// own is vouched for by its row (copiedWhole). The rest are never given
// their final names: undoCopies removes or keeps them.
func provenCopies(p plan) plan {
	q := p
	q.Files = nil
	for i, f := range p.Files {
		if i >= p.Own && f.Copy {
			at := f.To + movingSuffix
			if _, err := os.Lstat(at); err != nil {
				at = f.To
			}
			if sameBytes(f.From, at) != nil {
				continue
			}
		}
		q.Files = append(q.Files, f)
	}
	return q
}

// copiesKept says in Activity which copies of a move the app was stopped in
// were left where they are, their originals not found: nothing else says
// what they are. It never says to delete one: the copy may be cut short
// with its original whole on a drive that isn't connected, or be all that
// is left of its file.
func (l *Library) copiesKept(ctx context.Context, kept []string) {
	if len(kept) == 0 || l.opts.Jobs == nil {
		return
	}
	text := "A move was interrupted when the app stopped, and the original of what it was copying can't be found now. The copy was kept as it is, and may be incomplete: " +
		strings.Join(kept, ", ") + ". Keep it until the original is found: on a drive that isn't connected the original is whole, and if it is gone the copy is all that is left of it."
	if _, err := l.opts.Jobs.AddActivity(ctx, "models.left", text, nil); err != nil {
		l.log.Warn("couldn't say where a move left a copy", "err", err)
	}
}

// leftAway says in Activity which copies a move the app was stopped in may
// have left on a drive that isn't there now (its folder can't be found): they
// can't be removed, and nothing else finds them later. A copy is one to
// delete only while its original is there: where the original can't be
// found, the copy may be all that is left of it, and is one to keep.
func (l *Library) leftAway(ctx context.Context, p plan) {
	var away, only []string
	for _, f := range p.Files {
		if _, err := os.Stat(filepath.Dir(f.To)); f.Copy && errors.Is(err, fs.ErrNotExist) {
			if _, err := os.Lstat(f.From); err == nil {
				away = append(away, f.To+movingSuffix)
			} else {
				only = append(only, f.To+movingSuffix)
			}
		}
	}
	say := func(copies []string, then string) {
		if len(copies) == 0 || l.opts.Jobs == nil {
			return
		}
		text := "A move was interrupted when the app stopped, and may have left " + strings.Join(copies, ", ") +
			" on a drive that wasn't connected when the app started again. " + then
		if _, err := l.opts.Jobs.AddActivity(ctx, "models.left", text, nil); err != nil {
			l.log.Warn("couldn't say where a move left a copy", "err", err)
		}
	}
	say(away, "Delete what was left once the drive is back.")
	say(only, "Its original can't be found now: keep what was left until the original is found, as it may be all that is left of it.")
}

// originalsAway says in Activity which originals a move finished at start
// may have left on a drive that isn't there now: a copy whose original's
// folder can't be found is placed as one whose original went, and its
// original, still on that drive, would come back as a second model.
func (l *Library) originalsAway(ctx context.Context, p plan) {
	var away []string
	for _, f := range p.Files {
		if _, err := os.Stat(filepath.Dir(f.From)); f.Copy && errors.Is(err, fs.ErrNotExist) {
			away = append(away, f.From)
		}
	}
	if len(away) == 0 || l.opts.Jobs == nil {
		return
	}
	text := "A move was interrupted when the app stopped, and was finished in its new folder, but may have left " + strings.Join(away, ", ") + " on a drive that wasn't connected when the app started again. Delete what was left once the drive is back."
	if _, err := l.opts.Jobs.AddActivity(ctx, "models.left", text, nil); err != nil {
		l.log.Warn("couldn't say where a move left its originals", "err", err)
	}
}

// finishPlacing finishes a move the app was stopped in while it put files in
// place: what was copied or renamed goes into place. Only when every one of
// the model's own files is there, each copy the same as its original, are the
// copies' originals deleted; else what went is put back, so the model stays
// whole where it was, a sharded set never split, and the copies not in place
// are the caller's to remove (undoCopies). It reports whether the model is
// in its new place.
func finishPlacing(p plan, log interface{ Warn(string, ...any) }) bool {
	exists := func(s string) bool { _, err := os.Lstat(s); return err == nil }
	ours := make([]bool, len(p.Files)) // in place, and it: not another file that took its name
	for i, f := range p.Files {
		switch {
		// A copy, or a rename in case, half way. Only those make a
		// <name>.moving, and only for them did the plan find that name
		// free: beside a plain rename, a file called so is someone else's.
		case (f.Copy || caseOnly(f)) && exists(f.To+movingSuffix):
			if err := fsx.RenameNoReplace(f.To+movingSuffix, f.To); err != nil {
				log.Warn("couldn't put a moved file in place", "file", f.To, "err", err)
				continue
			}
		case !f.Copy && exists(f.From) && !exists(f.To):
			if err := fsx.RenameNoReplace(f.From, f.To); err != nil {
				log.Warn("couldn't put a moved file in place", "file", f.To, "err", err)
				continue
			}
		}
		switch {
		case !exists(f.To):
		case f.Copy && exists(f.From):
			ours[i] = sameBytes(f.From, f.To) == nil
		case !f.Copy && exists(f.From) && !caseOnly(f):
			// Still where it was: what has its new name is another file.
		default:
			// A copy whose original went (they go only once all are in
			// place), or a file renamed there.
			ours[i] = true
		}
	}
	if !slices.Contains(ours[:p.Own], false) {
		for i, f := range p.Files {
			if f.Copy && ours[i] && exists(f.From) {
				if err := fsx.Remove(f.From); err != nil {
					log.Warn("couldn't remove a moved file's original", "file", f.From, "err", err)
				}
			}
		}
		return true
	}
	for i, f := range p.Files {
		switch {
		case !ours[i]:
		case f.Copy && exists(f.From):
			removeCopy(f.To) // the copy goes; its original is there
		case !f.Copy && !caseOnly(f):
			if err := fsx.RenameNoReplace(f.To, f.From); err != nil {
				log.Warn("couldn't put a file back where it was", "file", f.From, "err", err)
			}
		}
	}
	return false
}

// nameRecord makes our record name the model's file as it is called now,
// after a rename.
func nameRecord(p plan, log interface{ Warn(string, ...any) }) {
	if p.Record == "" {
		return
	}
	r, err := sidecar.ReadRecord(p.Record)
	if name := path.Base(p.Rel); err != nil || r.Filename == name {
		return
	} else {
		r.Filename = name
	}
	if _, err := sidecar.WriteRecord(p.Record, r); err != nil {
		log.Warn("couldn't name the renamed model in its record", "file", p.Record, "err", err)
	}
}

// moves is what Library keeps of moves: what Undo can take back.
type moves struct {
	undoMu    sync.Mutex
	undos     map[int64][]undoItem // by the move job's id
	undoOrder []int64
	undoGone  map[int64]map[int64]bool // by a running move job's id: the models removed since it started

	step        func(string)                     // tests: called at each step of a move
	volumes     func(a, b string) bool           // tests: whether two folders are on one volume
	unremovable func(path string) bool           // tests: an original that won't go
	trash       func([]string) ([]string, error) // tests: in place of the Recycle Bin, answering where each went
	hasTrash    func(dir string) bool            // tests: whether a folder's drive has one
	trashLong   func(path string) bool           // tests: whether a path is too long for the Recycle Bin
	free        func(dir string) int64           // tests: a drive's free space
}
