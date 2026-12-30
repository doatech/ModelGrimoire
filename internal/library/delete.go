package library

// Deleting models (docs/spec.md, § 6 "Working with models"): first a preview
// of every file that will go and their total, then the delete, which sends
// them to the Recycle Bin as a job. The model goes first; if it can't, nothing
// else of it is touched. A file on a drive without a Recycle Bin goes for good
// only when the person said so after seeing it.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/sidecar"
)

// DeletePlan is what deleting models removes, for the person to see first.
type DeletePlan struct {
	Models  []DeleteModel `json:"models"`
	Files   int           `json:"files"`
	Size    int64         `json:"size"`    // bytes, every file's
	Frees   int64         `json:"frees"`   // bytes freed: Size less what a hard link outside the delete keeps
	ForGood int           `json:"forGood"` // files on a drive without a Recycle Bin: they go for good, if the person says so
	// Confirm is what the delete needs: the plan as it is now. A delete with
	// another is refused as stale.
	Confirm string `json:"confirm"`
}

// DeleteModel is a model a delete removes, and its files.
type DeleteModel struct {
	ID     int64        `json:"id"`
	Name   string       `json:"name"`
	Folder Folder       `json:"folder"`
	Files  []DeleteFile `json:"files"` // the model's own first; none when its file is gone
	// Stays is why the delete will leave the model, "" when it won't: its
	// folder can't be read, so its files can't be listed either.
	Stays string `json:"stays,omitempty"`
}

// DeleteFile is one file a delete removes.
type DeleteFile struct {
	Name      string `json:"name"`
	Role      string `json:"role"` // as the inspector's Files tab names them: model, shard, record, picture, …
	Size      int64  `json:"size"`
	Elsewhere bool   `json:"elsewhere,omitempty"` // in the records folder
	ForGood   bool   `json:"forGood,omitempty"`   // its drive has no Recycle Bin
	KeptBy    string `json:"keptBy,omitempty"`    // a model whose file this is too (a hard link), which keeps its bytes
}

// doomed is a model a delete removes, with its files as they are on disk.
type doomed struct {
	m      *known
	own    []doomedFile // the model's own files
	beside []doomedFile
	// away says the folder of a model that has its file can't be told from
	// here (a drive that isn't connected, a folder that can't be listed):
	// the file is there, out of reach, and its row stays for when it is back.
	away bool
	// info is the .civitai.info of its stem as its plan found it, "" for
	// none: one there since is the model's, made after the person saw it.
	info string
}

// awayWhy is why a model whose folder can't be reached isn't deleted.
const awayWhy = "its folder can't be read now, perhaps on a drive that isn't connected"

type doomedFile struct {
	path, role  string
	size, mtime int64
	previewed   bool // size and mtime are as a preview showed it; it goes only as it was then
	listed      bool // one of a list (Tidy up's leftovers), no model's own: gone already, it is passed over
	trash       bool // its drive has a Recycle Bin
	link        bool // a symbolic link, which holds no bytes of the file it leads to
	// held is the hold the file is under already, by a caller that read it:
	// the delete takes the file held, at its name still, never another put
	// there since. nil: the delete holds the file at the name itself.
	held *fsx.Held
}

var errStale = apperr.New(apperr.Stale, "The models or their files changed since the preview. Review what will be deleted, then delete again.")

// DeletePreview says what deleting the models a selection names removes:
// every file, the total, and the value Delete needs.
func (l *Library) DeletePreview(ctx context.Context, sel Selection) (DeletePlan, error) {
	_, plan, err := l.deleting(ctx, sel)
	return plan, err
}

// Delete queues a disk job for the person that deletes the models a selection
// names, as the preview with confirm showed them: to the Recycle Bin, and for
// good where a drive has none only when forGood says the person agreed. A
// plan that changed since is refused as stale, now or when the job starts.
func (l *Library) Delete(ctx context.Context, sel Selection, confirm string, forGood bool) (jobs.Job, error) {
	if l.opts.Jobs == nil {
		return jobs.Job{}, apperr.New(apperr.Conflict, "Models can't be deleted here.")
	}
	_, plan, err := l.deleting(ctx, sel)
	if err != nil {
		return jobs.Job{}, err
	}
	if confirm == "" || confirm != plan.Confirm {
		return jobs.Job{}, errStale
	}
	title := fmt.Sprintf("Deleting %d models", len(plan.Models))
	if len(plan.Models) == 1 {
		title = "Deleting " + plan.Models[0].Name
	}
	return l.opts.Jobs.Add(ctx, jobs.Spec{Kind: "delete", Lane: jobs.Disk, Title: title, ByPerson: true},
		func(ctx context.Context, t *jobs.Task) error {
			defer l.libraryChanged()
			l.at(stepStarting)
			// As they are when it runs: a scan may have run first.
			list, plan, err := l.deleting(ctx, sel)
			if err == nil && plan.Confirm != confirm {
				err = errStale
			}
			if err != nil {
				// A refusal is told by the job's failure, which says why; a
				// stop isn't a failure, so its entry says it.
				if ctx.Err() != nil {
					l.sayDeleted(t, 0, "Stopped. No model was deleted.")
				}
				return err
			}
			return l.deleteAll(ctx, t, list, forGood)
		})
}

// sayDeleted writes a delete's Activity entry: models.stayed when it deleted
// none, which Activity doesn't mark as done.
func (l *Library) sayDeleted(t *jobs.Task, deleted int, text string) {
	kind := "models.deleted"
	if deleted == 0 {
		kind = "models.stayed"
	}
	if _, err := l.opts.Jobs.AddActivity(context.Background(), kind, text, jobs.Ref{"job": t.ID()}); err != nil {
		l.log.Warn("couldn't add a delete to the activity list", "err", err)
	}
}

// DeletePreviews says, of each model named, what deleting it alone removes,
// as DeletePreview of its id alone answers: a model gone, or whose library
// folder is, isn't in the answer. A Tend plan of many deletes is a step for
// each: the models are read once, their hard links worked out once and each
// folder listed once, not once a model (review finding 13).
func (l *Library) DeletePreviews(ctx context.Context, ids []int64) (map[int64]DeletePlan, error) {
	where, args, err := Selection{IDs: ids}.where()
	if err != nil {
		return nil, err
	}
	models, err := l.selected(ctx, where, args)
	if err != nil {
		return nil, err
	}
	pv, err := l.previewing(ctx)
	if err != nil {
		return nil, err
	}
	keepers, err := l.linkedNames(ctx, models, true)
	if err != nil {
		return nil, err
	}
	out := map[int64]DeletePlan{}
	for _, m := range models {
		if _, plan, lines, ok := pv.one(m, keepers[m.id]); ok {
			sum := sha256.Sum256([]byte(lines))
			plan.Confirm = hex.EncodeToString(sum[:16])
			out[m.id] = plan
		}
	}
	return out, nil
}

// deleting reads the models a selection names and their files, as a delete
// would remove them now.
func (l *Library) deleting(ctx context.Context, sel Selection) ([]doomed, DeletePlan, error) {
	where, args, err := sel.where()
	if err != nil {
		return nil, DeletePlan{}, err
	}
	models, err := l.selected(ctx, where, args)
	if err != nil {
		return nil, DeletePlan{}, err
	}
	pv, err := l.previewing(ctx)
	if err != nil {
		return nil, DeletePlan{}, err
	}
	keepers, err := l.linkedNames(ctx, models, false)
	if err != nil {
		return nil, DeletePlan{}, err
	}
	plan := DeletePlan{Models: []DeleteModel{}}
	var list []doomed
	sum := sha256.New()
	for _, m := range models {
		d, one, lines, ok := pv.one(m, keepers[m.id])
		if !ok {
			continue
		}
		io.WriteString(sum, lines)
		plan.Models = append(plan.Models, one.Models...)
		plan.Files += one.Files
		plan.Size += one.Size
		plan.Frees += one.Frees
		plan.ForGood += one.ForGood
		list = append(list, d)
	}
	plan.Confirm = hex.EncodeToString(sum.Sum(nil)[:16])
	return list, plan, nil
}

// preview is what previews of several models share: the library folders,
// each folder's listing, and whether a folder's drive has a Recycle Bin.
type preview struct {
	l        *Library
	roots    []Root
	listings map[string]*dirIndex
	unread   map[string]bool // folders that are there and couldn't be listed
	trashes  map[string]bool
}

func (l *Library) previewing(ctx context.Context) (*preview, error) {
	roots, err := l.Roots(ctx)
	if err != nil {
		return nil, err
	}
	return &preview{l: l, roots: roots, listings: map[string]*dirIndex{}, unread: map[string]bool{}, trashes: map[string]bool{}}, nil
}

func (pv *preview) hasTrash(dir string) bool {
	t, ok := pv.trashes[dir]
	if !ok {
		if pv.l.hasTrash != nil {
			t = pv.l.hasTrash(dir)
		} else {
			t = fsx.HasTrash(dir)
		}
		pv.trashes[dir] = t
	}
	return t
}

// one reads what deleting m removes, keptBy naming the model whose file its
// file is too (a hard link outside the delete): its files on disk, and the
// plan of m alone, but its confirm value, whose lines it answers. ok is
// false when m's library folder is gone.
func (pv *preview) one(m *known, keptBy string) (doomed, DeletePlan, string, bool) {
	i := slices.IndexFunc(pv.roots, func(r Root) bool { return r.ID == m.root })
	if i < 0 {
		return doomed{}, DeletePlan{}, "", false
	}
	abs := filepath.Join(pv.roots[i].Path, filepath.FromSlash(m.rel))
	dir := filepath.Dir(abs)
	ix, ok := pv.listings[dir]
	if !ok {
		// A folder that isn't there went with what it held; one that is
		// and won't be listed (no permission, a failing disk) holds files
		// that can't be told from here, as one out of reach does.
		entries, err := readDir(dir)
		ix = newDirIndex(entries)
		pv.listings[dir] = ix
		pv.unread[dir] = err != nil && !errors.Is(err, fs.ErrNotExist)
	}
	d := doomed{m: m, away: m.state == "present" && (pv.unread[dir] || !reachable(pv.roots[i].Path, dir))}
	if e, ok := ix.byName[strings.ToLower(sidecar.Stem(m.name))+".civitai.info"]; ok {
		d.info = filepath.Join(dir, e.Name())
	}
	file := func(p, role string) doomedFile {
		f := doomedFile{path: p, role: role, previewed: true, trash: pv.hasTrash(filepath.Dir(p))}
		if fi, err := os.Lstat(p); err == nil {
			f.size, f.mtime, f.link = fi.Size(), fi.ModTime().UnixMilli(), fi.Mode()&fs.ModeSymlink != 0
		}
		return f
	}
	var own []fs.DirEntry
	if m.state == "present" {
		own = m.ownFiles(ix)
	}
	for _, e := range own {
		role := roleModel
		if m.shards > 1 {
			role = roleShard
		}
		d.own = append(d.own, file(filepath.Join(dir, e.Name()), role))
	}
	for _, b := range companionsOf(m.name, dir, ix, own, true) {
		d.beside = append(d.beside, file(b.path, b.role))
	}
	if rec := pv.l.mirroredRecord(pv.roots, abs); rec != "" {
		d.beside = append(d.beside, file(rec, roleRecord))
	}
	plan := DeletePlan{}
	dm := DeleteModel{ID: m.id, Name: m.name, Folder: Folder{Root: m.root, Path: path.Dir("/" + m.rel)[1:]}, Files: []DeleteFile{}}
	var lines strings.Builder
	fmt.Fprintf(&lines, "%d\n", m.id)
	if d.away {
		// It stays whole, so nothing of it is listed or counted: not its
		// record in the records folder either, which can be read and would
		// show as going. Back in reach, it is another plan.
		dm.Stays = awayWhy
		lines.WriteString("away\n")
		plan.Models = []DeleteModel{dm}
		return d, plan, lines.String(), true
	}
	for n, f := range slices.Concat(d.own, d.beside) {
		df := DeleteFile{Name: filepath.Base(f.path), Role: f.role, Size: f.size, Elsewhere: filepath.Dir(f.path) != dir, ForGood: !f.trash}
		if n < len(d.own) && m.shards == 1 {
			df.KeptBy = keptBy
		}
		dm.Files = append(dm.Files, df)
		plan.Files++
		plan.Size += f.size
		if df.KeptBy == "" {
			plan.Frees += f.size
		}
		if !f.trash {
			plan.ForGood++
		}
		fmt.Fprintf(&lines, "%s\x00%d\x00%d\x00%t\n", f.path, f.size, f.mtime, f.trash) // a bin gone since: stale
	}
	plan.Models = []DeleteModel{dm}
	return d, plan, lines.String(), true
}

// linkedNames are, by model, another present model whose file is the same
// (a hard link) and which isn't among models: it keeps the bytes. Alone, each
// model is weighed as though deleted by itself, so the other may be among
// models too. A symbolic link the person made has its target's key, but
// keeps nothing. A row with the same file key is only where to look: the
// two are one file under two names when the disk says so now (keepsBytes).
func (l *Library) linkedNames(ctx context.Context, models []*known, alone bool) (map[int64]string, error) {
	doomed := map[int64]bool{}
	keys := map[string]bool{}
	for _, m := range models {
		if !alone {
			doomed[m.id] = true
		}
		if m.fileKey != "" {
			keys[m.fileKey] = true
		}
	}
	roots, err := l.Roots(ctx)
	if err != nil {
		return nil, err
	}
	at := map[string]string{}
	for _, r := range roots {
		at[r.ID] = r.Path
	}
	rows, err := l.db.Read().QueryContext(ctx, `SELECT file_key, id, name, root_id, rel_path FROM models WHERE state = 'present' AND file_key IN (
		SELECT file_key FROM models WHERE file_key IS NOT NULL GROUP BY file_key HAVING count(*) > 1) ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type named struct {
		id         int64
		name, path string
	}
	// By file key, the models not deleted, in the order of their ids.
	other := map[string][]named{}
	for rows.Next() {
		var key, name, root, rel string
		var id int64
		if err := rows.Scan(&key, &id, &name, &root, &rel); err != nil {
			return nil, err
		}
		if dir, ok := at[root]; ok && keys[key] && !doomed[id] {
			other[key] = append(other[key], named{id, name, filepath.Join(dir, filepath.FromSlash(rel))})
		}
	}
	out := map[int64]string{}
	for _, m := range models {
		dir, ok := at[m.root]
		if m.fileKey == "" || !ok {
			continue
		}
		p := filepath.Join(dir, filepath.FromSlash(m.rel))
		if i := slices.IndexFunc(other[m.fileKey], func(n named) bool { return n.id != m.id && keepsBytes(p, n.path) }); i >= 0 {
			out[m.id] = other[m.fileKey][i].name
		}
	}
	return out, rows.Err()
}

// keepsBytes reports whether the name other keeps the bytes of the file at
// path once path has gone: on disk now it is the same file, itself and not a
// symbolic link to it, and another entry of a folder. One folder reached as
// two library folders (a link or junction to it, a second mount) lists one
// entry twice: the same name, in any case, in the same folder is the name
// that goes. What can't be read keeps nothing.
func keepsBytes(path, other string) bool {
	oi, err := os.Lstat(other)
	if err != nil || oi.Mode()&fs.ModeSymlink != 0 {
		return false
	}
	pi, err := os.Stat(path)
	if err != nil || !os.SameFile(pi, oi) {
		return false
	}
	if !strings.EqualFold(filepath.Base(path), filepath.Base(other)) {
		return true
	}
	in, err := os.Stat(filepath.Dir(path))
	if err != nil {
		return false
	}
	otherIn, err := os.Stat(filepath.Dir(other))
	return err == nil && !os.SameFile(in, otherIn)
}

// deleteAll deletes each model in turn and removes its row, in batches with
// one models.removed each, written once the oldest has waited a second, then
// says in Activity what went and what stayed.
func (l *Library) deleteAll(ctx context.Context, t *jobs.Task, list []doomed, forGood bool) error {
	wr := l.newTimedWriter()
	var (
		deleted, nuked int
		skipped        []skip
		stopped        error
		roots          []string
		gone           []int64
	)
	defer func() { l.personal.setGone(false, gone...) }() // the rows that couldn't be removed
	// Not stopped here: a stop is found in the loop, which says it.
	pv, err := l.previewing(context.WithoutCancel(ctx))
	if err != nil {
		return err
	}
	for i, d := range list {
		if err := t.GiveWay(ctx); err != nil {
			stopped = err
			break
		}
		t.Progress(jobs.Progress{Done: int64(i), Total: int64(len(list)), Note: d.m.name})
		if d.away {
			skipped = append(skipped, skip{d.m.name, awayWhy})
			continue
		}
		planned := d
		d, why, besideWhy, err := l.discardModel(ctx, d.m.id, forGood, func() (doomed, string, error) {
			now, why := pv.again(context.WithoutCancel(ctx), planned)
			return now, why, nil
		})
		if err != nil {
			stopped = err
			break
		}
		if why != "" {
			skipped = append(skipped, skip{d.m.name, why})
			continue
		}
		if besideWhy != "" {
			l.log.Info("a file beside a deleted model stayed", "model", d.m.id, "why", besideWhy)
		}
		gone = append(gone, d.m.id)
		deleted++
		if slices.ContainsFunc(d.own, func(f doomedFile) bool { return !f.trash }) {
			nuked++
		}
		if !slices.Contains(roots, d.m.root) {
			roots = append(roots, d.m.root)
		}
		wr.add(write{remove: d.m.id})
		if wr.err != nil {
			break
		}
	}
	wr.flush()
	if stopped == nil {
		stopped = wr.err // the rows couldn't be written: said all the same
	}
	if deleted > 0 {
		l.hub.Publish("library.changed", map[string]any{"roots": roots})
	}
	text := deletedText(deleted, nuked, skipped)
	if stopped != nil {
		text = "Stopped. " + text
	}
	l.sayDeleted(t, deleted, text)
	return stopped
}

// stepDeleteDiscarded: a model's files have gone; its row hasn't.
const stepDeleteDiscarded = "delete discarded"

// discardModel runs discard under model id's lock, on the files read finds
// under it: a change of its note or adult mark holds the lock to its
// record's write, so the record it made is among them. When its files went
// it marks the model gone before letting the lock go: a change then finds it
// gone until its row is removed, and writes no record where its files were.
// The mark, not the lock, lasts to the row's removal: a delete of many would
// hold the locks of a batch at once, which a selection's change, taking them
// in the order of their ids, could be waiting on in another order. It
// answers the model as read, and why it stays, "" when it went.
func (l *Library) discardModel(ctx context.Context, id int64, forGood bool, read func() (doomed, string, error)) (d doomed, why, besideWhy string, err error) {
	unlock, err := l.lockPersonal(ctx, id)
	if err != nil {
		return doomed{}, "", "", err
	}
	d, why, err = read()
	if err == nil && why == "" {
		if why, besideWhy = l.discard(d.own, d.beside, forGood); why == "" {
			l.personal.setGone(true, id)
		}
	}
	unlock()
	if err != nil {
		return doomed{}, "", "", err
	}
	if why == "" {
		l.at(stepDeleteDiscarded)
	}
	return d, why, besideWhy, nil
}

// again looks for our record of d once more, in a delete that has run on
// since its plan was checked: one made since (for a note saved meanwhile)
// goes with the model to the Recycle Bin, held and checked by its size and
// time as they were then. Where it would go for good, or can't be read, it
// keeps the model, as a changed file does: nothing the person didn't see
// goes for good. A .civitai.info of its stem made since (an identify
// meanwhile) keeps the model too: it would stay beside nothing. Only these
// places are looked at, no folder is listed again: other files are as the
// plan listed them. A model whose folder can't be reached by now (its drive
// went while the delete ran) stays as one out of reach does: its files
// aren't there to find, and aren't gone. A missing model's files aren't looked at: no note or
// identify writes for it, so what is there now isn't its. Its row is, under
// its lock, which a relink takes: one relinked to a file found, or found
// back where it was, since the plan stays. It answers d with that record
// among its files, or why the model stays.
func (pv *preview) again(ctx context.Context, d doomed) (doomed, string) {
	if d.m.state != "present" {
		var state, root, rel string
		err := pv.l.db.Read().QueryRowContext(ctx, `SELECT state, root_id, rel_path FROM models WHERE id = ?`, d.m.id).Scan(&state, &root, &rel)
		if err != nil || state != d.m.state || root != d.m.root || rel != d.m.rel {
			return d, changedWhy
		}
		return d, ""
	}
	i := slices.IndexFunc(pv.roots, func(r Root) bool { return r.ID == d.m.root })
	if i < 0 {
		return d, ""
	}
	abs := filepath.Join(pv.roots[i].Path, filepath.FromSlash(d.m.rel))
	dir := filepath.Dir(abs)
	if !reachable(pv.roots[i].Path, dir) {
		return d, awayWhy
	}
	// The same file by its key, not its name: one another app changed the
	// case of is it where the system folds case, and only there.
	planned := map[string]bool{}
	for _, f := range slices.Concat(d.own, d.beside) {
		if k, err := fsx.PathKey(f.path); err == nil {
			planned[k] = true
		}
	}
	inPlan := func(p string) bool {
		k, err := fsx.PathKey(p)
		return err == nil && planned[k] || slices.ContainsFunc(slices.Concat(d.own, d.beside), func(f doomedFile) bool { return f.path == p })
	}
	info := filepath.Join(dir, sidecar.Stem(d.m.name)+".civitai.info")
	if _, err := os.Lstat(info); err == nil && info != d.info && (d.info == "" || !sameFile(info, d.info)) {
		return d, changedWhy
	}
	for _, p := range []string{filepath.Join(dir, sidecar.RecordName(d.m.name)), pv.l.mirroredRecord(pv.roots, abs)} {
		if p == "" || inPlan(p) {
			continue
		}
		fi, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || !fsx.Regular(fi.Mode()) {
			return d, changedWhy
		}
		if _, err := sidecar.ReadRecord(p); errors.Is(err, sidecar.ErrNotOurs) {
			continue // another tool's: as the plan had it, without it
		} else if err != nil {
			return d, changedWhy
		}
		f := doomedFile{path: p, role: roleRecord, size: fi.Size(), mtime: fi.ModTime().UnixMilli(), previewed: true, trash: pv.hasTrash(filepath.Dir(p))}
		if !f.trash {
			return d, changedWhy
		}
		d.beside = append(d.beside, f)
	}
	return d, ""
}

// outOfReach reports whether the folder of model m can't be told from here
// now (reachable), as a drive gone since a plan read it leaves it.
func (l *Library) outOfReach(ctx context.Context, m *known) (bool, error) {
	roots, err := l.Roots(ctx)
	if err != nil {
		return false, err
	}
	i := slices.IndexFunc(roots, func(r Root) bool { return r.ID == m.root })
	if i < 0 {
		return true, nil
	}
	return !reachable(roots[i].Path, filepath.Dir(filepath.Join(roots[i].Path, filepath.FromSlash(m.rel)))), nil
}

// changedWhy is why a delete leaves a file that isn't as its preview had it.
const changedWhy = "it changed after the delete was confirmed"

// stepDeleteChecked: a model's files are held and looked at; none has gone.
const stepDeleteChecked = "delete checked"

// asPreviewed reports whether a file is as its preview had it, by size and
// time; one no preview showed is.
func asPreviewed(f doomedFile, fi fs.FileInfo) bool {
	return !f.previewed || fi.Size() == f.size && fi.ModTime().UnixMilli() == f.mtime
}

// doomedHeld is a file a delete holds from its look until it has gone.
type doomedHeld struct {
	f    doomedFile
	h    *fsx.Held
	link bool
}

// let lets the file go, once.
func (t *doomedHeld) let() error {
	if t.h == nil {
		return nil
	}
	err := t.h.Close()
	t.h = nil
	return err
}

// discard deletes a model's own files, then the files beside it: to the
// Recycle Bin, or for good where their drive has none and forGood. It answers
// why the model stays, "" when its own files went, and why the files beside
// it stayed, if they did. One of its own files that a preview showed and
// can't be found now keeps the model, as a changed file does: it didn't go. Every file of it, the ones beside it too, is held
// and looked at before any goes, and held until it has gone (the plan was
// checked when the job started, and a delete of many models is at work long
// after): one not as the preview had it, by size and time, or one another
// app put at the name of one held, keeps the model and all its files, as one
// gone alone would leave the rest behind. One of its own files another app
// has open keeps them all too; one beside it keeps only the files beside it.
// One at a path too long for the Recycle Bin keeps them all: the Recycle Bin
// would take the rest and leave it.
func (l *Library) discard(own, beside []doomedFile, forGood bool) (string, string) {
	var all []*doomedHeld
	defer func() {
		for _, t := range all {
			t.let()
		}
	}()
	take := func(files []doomedFile, own bool) (ts []*doomedHeld, why string, changed bool, long doomedFile) {
		for _, f := range files {
			if _, err := os.Lstat(f.path); errors.Is(err, fs.ErrNotExist) && f.held == nil {
				// One of the model's own that a preview showed and isn't
				// there didn't go: it was taken away since, or its drive
				// dropped, and the model stays, its row with it. A file
				// beside it, or one of a list (Tidy up's leftovers), is
				// passed over as gone already.
				if own && f.previewed && !f.listed {
					changed = true
				}
				continue
			}
			if f.trash && long.path == "" && l.tooLongForTrash(f.path) {
				long = f
			}
			h, err := f.held, error(nil)
			if h == nil {
				h, err = fsx.Hold(f.path)
			}
			if err != nil {
				if why == "" {
					why = "Model Grimoire doesn't have permission to change its folder"
					if errors.Is(err, fsx.ErrInUse) {
						why = "it is open in another app, such as ComfyUI: close it there, then try again"
					}
				}
				if fi, err := os.Lstat(f.path); err == nil && !asPreviewed(f, fi) {
					changed = true
				}
				continue
			}
			t := &doomedHeld{f: f, h: h}
			all, ts = append(all, t), append(ts, t)
			fi, err := os.Lstat(f.path)
			if err != nil || !asPreviewed(f, fi) {
				changed = true
				continue
			}
			t.link = fi.Mode()&fs.ModeSymlink != 0
			if !f.trash && !forGood && why == "" {
				why = "its drive has no Recycle Bin, and permanent deletion wasn't chosen"
			}
		}
		return ts, why, changed, long
	}
	mine, why, changed, long := take(own, true)
	by, besideWhy, besideChanged, besideLong := take(beside, false)
	if changed || besideChanged {
		return changedWhy, ""
	}
	if why != "" {
		return why, ""
	}
	if long.path == "" {
		long = besideLong
	}
	if long.path != "" {
		return tooLongWhy(long), ""
	}
	l.at(stepDeleteChecked)
	for _, t := range all {
		if !t.h.Named() {
			return changedWhy, ""
		}
	}
	if why := l.send(mine); why != "" {
		return why, ""
	}
	if besideWhy == "" {
		besideWhy = l.send(by)
	}
	return "", besideWhy
}

// send deletes held files, answering why they stay, "" when they went. The
// Recycle Bin takes paths: after it, each held file must be the one that
// went, not one another app put at its name meanwhile (that one is in the
// Recycle Bin, to be put back from there). A file goes for good through its
// hold, a link by its name, as the person's link and not what it leads to;
// either is looked for on disk once it is let go.
func (l *Library) send(ts []*doomedHeld) string {
	var bin, gone []*doomedHeld
	for _, t := range ts {
		if t.f.trash {
			bin = append(bin, t)
		} else {
			gone = append(gone, t)
		}
	}
	if len(bin) > 0 {
		var (
			where []string
			err   error
		)
		if l.trash != nil {
			paths := make([]string, len(bin))
			for i, t := range bin {
				paths[i] = t.f.path
			}
			where, err = l.trash(paths)
		} else {
			hs := make([]*fsx.Held, len(bin))
			for i, t := range bin {
				hs[i] = t.h
			}
			where, err = fsx.TrashHeld(hs)
		}
		if err != nil {
			l.log.Info("couldn't send files to the Recycle Bin", "err", err)
			if errors.Is(err, fsx.ErrPathTooLong) { // measured in discard: only if the shell's limit isn't ours
				return tooLongWhy(doomedFile{role: roleModel})
			}
			if errors.Is(err, fsx.ErrNoTrash) {
				return "it can't go to the Recycle Bin, perhaps because it is larger than the Recycle Bin allows"
			}
			return "it couldn't go to the Recycle Bin"
		}
		for i, t := range bin {
			// The shell may say it went when it skipped a file (one opened since).
			if _, err := os.Lstat(t.f.path); err == nil {
				l.log.Info("a file sent to the Recycle Bin is still there", "file", t.f.path)
				return "it couldn't go to the Recycle Bin"
			}
			if !t.link && (i >= len(where) || where[i] == "" || !t.h.At(where[i])) {
				l.log.Info("another file went to the Recycle Bin in place of one held", "file", t.f.path)
				return changedWhy
			}
		}
	}
	for _, t := range gone {
		var err error
		if t.link {
			err = os.Remove(t.f.path)
		} else {
			err = t.h.Remove()
		}
		if cerr := t.let(); err == nil {
			err = cerr
		}
		if err != nil {
			l.log.Info("couldn't delete a file", "file", t.f.path, "err", err)
			return "it couldn't be deleted"
		}
		if _, err := os.Lstat(t.f.path); err == nil {
			l.log.Info("a file deleted is still there", "file", t.f.path)
			return "it is still there after it was deleted, perhaps as another app has it open"
		}
	}
	return ""
}

func (l *Library) tooLongForTrash(path string) bool {
	if l.trashLong != nil {
		return l.trashLong(path)
	}
	return fsx.TooLongForTrash(path)
}

// tooLongWhy is why a model stays when a file of it is at a path too long
// for the Recycle Bin, naming the file when it isn't the model. The app
// deletes for good only where a drive has no Recycle Bin, so the way out is
// a shorter path.
func tooLongWhy(f doomedFile) string {
	whose := "its path"
	if f.role != roleModel {
		whose = "the path of " + filepath.Base(f.path)
	}
	return whose + " is too long for the Recycle Bin: shorten a folder's name, then delete it again"
}

// deletedText says what a delete did.
func deletedText(deleted, nuked int, skipped []skip) string {
	var b strings.Builder
	models := func(n int) string {
		if n == 1 {
			return "1 model"
		}
		return strconv.Itoa(n) + " models"
	}
	switch {
	case deleted == 0:
		b.WriteString("No model was deleted.")
	case nuked == 0:
		fmt.Fprintf(&b, "Sent %s to the Recycle Bin.", models(deleted))
	case nuked == deleted:
		fmt.Fprintf(&b, "Permanently deleted %s.", models(deleted))
	default:
		fmt.Fprintf(&b, "Sent %s to the Recycle Bin and permanently deleted %d.", models(deleted-nuked), nuked)
	}
	if n := len(skipped); n > 0 {
		if n == 1 {
			b.WriteString(" 1 wasn't deleted: ")
		} else {
			fmt.Fprintf(&b, " %d weren't deleted: ", n)
		}
		b.WriteString(skipText(skipped))
		b.WriteString(".")
	}
	return b.String()
}
