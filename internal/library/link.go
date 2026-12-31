package library

// Hard links (docs/spec.md, § 7 "Duplicates as hard links"): a model whose
// file holds the same bytes as a kept model's on the same drive becomes
// another name of that file, and later, when wanted, a copy of its own again.
// Either way the new file is made beside the model's under a temporary name
// (<name>.linking, <name>.separating) and renamed over it in one step, so
// the model's name always holds its bytes. The links table says a swap is
// under way: one the app was stopped in is finished or undone at the next
// start (Recover).

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/hashing"
)

const (
	linkingSuffix    = ".linking"
	separatingSuffix = ".separating"
)

// The steps of a link and of a separate, for tests that stop one in the
// middle (l.step).
const (
	stepLinkJournalled     = "link journalled"     // the journal says so; nothing is on disk yet
	stepLinkMade           = "link made"           // <name>.linking is another name of the kept file
	stepLinkSwapped        = "link swapped"        // the model's name is the kept file's; its row is as it was
	stepSeparateJournalled = "separate journalled" // the journal says so; nothing is on disk yet
	stepSeparateCopying    = "separate copying"    // the first bytes of <name>.separating are written
	stepSeparateCopied     = "separate copied"     // <name>.separating is synced and checked
	stepSeparateSwapped    = "separate swapped"    // the model's name is its copy; its row is as it was
)

var errLinking = apperr.New(apperr.Conflict, "That model is already being linked.")

// linked is a model a link or a separate works on, and where its file is.
type linked struct {
	m    *known
	path string
}

// linkedModel reads a model whose file a link or a separate can change: a
// present model of one file in a library folder. It answers why not, "" when
// it is one.
func (l *Library) linkedModel(ctx context.Context, id int64) (linked, string, error) {
	m, err := l.knownModel(ctx, id)
	if errors.Is(err, errNoModel) {
		return linked{}, "it is gone from the library already", nil
	}
	if err != nil {
		return linked{}, "", err
	}
	if m.state != "present" {
		return linked{}, "its file isn't there", nil
	}
	if m.shards > 1 {
		return linked{}, "a sharded set isn't linked", nil
	}
	roots, err := l.Roots(ctx)
	if err != nil {
		return linked{}, "", err
	}
	i := slices.IndexFunc(roots, func(r Root) bool { return r.ID == m.root })
	if i < 0 {
		return linked{}, "its library folder was removed", nil
	}
	return linked{m: m, path: filepath.Join(roots[i].Path, filepath.FromSlash(m.rel))}, "", nil
}

// sameFile reports whether two names are of one file.
func sameFile(a, b string) bool {
	ka, err := fsx.PathKey(a)
	if err != nil {
		return false
	}
	kb, err := fsx.PathKey(b)
	return err == nil && ka == kb
}

// holdWhy says why a file couldn't be held.
func holdWhy(err error) string {
	switch {
	case errors.Is(err, fsx.ErrInUse):
		return "it is open in another app, such as ComfyUI: close it there, then try again"
	case errors.Is(err, fs.ErrPermission):
		return "Model Grimoire doesn't have permission to change its folder"
	}
	return "its file can't be opened"
}

// Link makes a model's file another name of a kept model's file (a hard
// link), which holds the same bytes on the same drive, from a job already
// running (a Tend plan's); sha is the SHA256 the plan saw them share. Just
// before, it checks the kept file is as its hash was worked out for, holds
// the model's file so no other app has it open, and works the SHA256 of both
// out again: a link is for good, and a row's hash may be the word of a record
// beside the file. It answers why the model stayed as it was, "" when it is
// linked.
func (l *Library) Link(ctx context.Context, id, keeper int64, sha string, progress func(done int64)) (string, error) {
	c, why, err := l.linkedModel(ctx, id)
	if why != "" || err != nil {
		return why, err
	}
	k, why, err := l.linkedModel(ctx, keeper)
	if err != nil {
		return "", err
	}
	if why != "" || sha == "" || k.m.hash() != sha {
		return fmt.Sprintf("the copy it keeps, %s, changed or is gone", k.m.name), nil
	}
	if fi, err := os.Lstat(k.path); err != nil || !fi.Mode().IsRegular() || fi.Size() != k.m.size || fi.ModTime().UnixMilli() != k.m.mtime {
		return fmt.Sprintf("the copy it keeps, %s, changed or is gone", k.m.name), nil
	}
	before, err := os.Lstat(c.path)
	switch {
	case err != nil:
		return "its file isn't there", nil
	case !before.Mode().IsRegular():
		return "it isn't a plain file (a cloud file, or a link), which can't be a hard link", nil
	case before.Size() != k.m.size:
		return fmt.Sprintf("its bytes differ from %s's", k.m.name), nil
	case sameFile(c.path, k.path):
		return fmt.Sprintf("it is a hard link to %s already", k.m.name), nil
	}
	if same, err := l.sameVolume(filepath.Dir(c.path), filepath.Dir(k.path)); err != nil || !same {
		return fmt.Sprintf("it is on a different drive from %s", k.m.name), nil
	}
	tmp := c.path + linkingSuffix
	if _, err := os.Lstat(tmp); err == nil {
		return fmt.Sprintf("a file called “%s” is in its folder", filepath.Base(tmp)), nil
	}
	h, err := fsx.Hold(c.path)
	if err != nil {
		return holdWhy(err), nil
	}
	defer h.Close()
	// Which file it is, to tell it by just before the swap.
	key, err := heldKey(c.path)
	if err != nil {
		return "its file can't be opened", nil
	}

	// The bytes that go are worked out again: they must be the kept file's.
	got, err := hashing.File(ctx, c.path, progress)
	if err != nil {
		if ctx.Err() != nil {
			return "", context.Cause(ctx)
		}
		l.log.Info("couldn't read a model to link it", "model", id, "err", err)
		return "its file couldn't be read", nil
	}
	if got != sha {
		return fmt.Sprintf("its bytes differ from %s's", k.m.name), nil
	}
	if after, err := os.Lstat(c.path); err != nil || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return "it changed while it was read", nil
	}
	// And the bytes that stay: the kept file's, read through a handle kept
	// open until the link is made, which must be a name of the file read.
	kept, err := fsx.OpenRead(k.path)
	if err != nil {
		return fmt.Sprintf("the copy it keeps, %s, changed or is gone", k.m.name), nil
	}
	defer kept.Close()
	keptKey, kerr := fsx.FileKey(kept)
	if fi, err := kept.Stat(); err != nil || kerr != nil || !fi.Mode().IsRegular() || fi.Size() != k.m.size || fi.ModTime().UnixMilli() != k.m.mtime {
		return fmt.Sprintf("the copy it keeps, %s, changed or is gone", k.m.name), nil
	}
	stays, err := hashing.SHA256(ctx, kept, nil)
	if err != nil {
		if ctx.Err() != nil {
			return "", context.Cause(ctx)
		}
		l.log.Info("couldn't read the kept copy of a model to link it", "model", id, "keeper", keeper, "err", err)
		return fmt.Sprintf("the copy it keeps, %s, couldn't be read", k.m.name), nil
	}
	if stays != sha {
		return notSameWhy(k.m.name), nil
	}

	if err := l.journalLink(ctx, id, "link", c.path, tmp, k.path, sha); err != nil {
		if errors.Is(err, errLinking) {
			return "it is already being linked", nil
		}
		return "", err
	}
	l.at(stepLinkJournalled)
	if err := os.Link(k.path, tmp); err != nil {
		if ferr := l.forgetLink(id); ferr != nil {
			return "", ferr
		}
		if errors.Is(err, fs.ErrExist) {
			return fmt.Sprintf("a file called “%s” is in its folder", filepath.Base(tmp)), nil
		}
		l.log.Info("couldn't make a hard link", "model", id, "err", err)
		return "its drive can't make hard links", nil
	}
	l.at(stepLinkMade)
	// The kept file as hashed, still: the link was made by its name, so it
	// must be a name of the file that was read, and that file as it was
	// then; another app may have written it, or put another at its name,
	// meanwhile. The link is another name of its bytes as they are now.
	made, kerr := heldKey(tmp)
	kept.Close() // read by now: nothing of ours has it open when the link is put in place, or taken back
	if kerr != nil || made != keptKey {
		return l.unlink(id, tmp, fmt.Sprintf("the copy it keeps, %s, changed or is gone", k.m.name))
	}
	if fi, err := os.Lstat(tmp); err != nil || fi.Size() != k.m.size || fi.ModTime().UnixMilli() != k.m.mtime {
		return l.unlink(id, tmp, fmt.Sprintf("the copy it keeps, %s, changed or is gone", k.m.name))
	}
	// And the model's file as hashed, still: the journal's write may have
	// waited, and where no handle holds a name (Linux) another app may have
	// put a new file at it meanwhile, which the swap would take for the copy.
	if !unchanged(c.path, before, key) {
		return l.unlink(id, tmp, "it changed while it was read")
	}
	// Over the model's name in one step; its own bytes go when it is let go.
	if err := h.Replace(tmp); err != nil {
		l.log.Info("couldn't put a hard link in a model's place", "model", id, "err", err)
		return l.unlink(id, tmp, "its file couldn't be swapped for the link")
	}
	l.at(stepLinkSwapped)
	h.Close()
	// Checked on disk: the row says what is there.
	if !sameFile(c.path, k.path) {
		return "the link isn't in its place", l.linkWritten(id, 0, c.path, "")
	}
	return "", l.linkWritten(id, keeper, c.path, sha)
}

// notSameWhy is why a duplicate isn't linked to, or deleted for, a kept copy
// whose bytes aren't the ones its SHA256 names: the two aren't the same
// file, whatever their rows say.
func notSameWhy(keeper string) string {
	return fmt.Sprintf("it isn't identical to the copy it keeps, %s, whose bytes don't match the SHA256 kept for it: check that file, or download it again, before removing either", keeper)
}

// unchanged reports whether the file at path is still the one before was
// read from, whose key was key: the same file, of its size and time.
// The file is told by its key, read then and now: os.SameFile of two
// FileInfos reads a file's id on Windows only when it is asked, by the name,
// so it would compare the file at the name now with itself.
func unchanged(path string, before fs.FileInfo, key string) bool {
	now, err := os.Lstat(path)
	if err != nil || now.Size() != before.Size() || !now.ModTime().Equal(before.ModTime()) {
		return false
	}
	k, err := heldKey(path)
	return err == nil && k == key
}

// heldKey is the key of the file at path, read while the file is held:
// opened sharing delete (fsx.OpenRead), which a held file takes on Windows
// and a plain open, fsx.PathKey's, doesn't.
func heldKey(path string) (string, error) {
	f, err := fsx.OpenRead(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return fsx.FileKey(f)
}

// unlink takes back a link made beside a model and not put in its place,
// answering why. Its journal row stays when the link can't be removed (on
// Windows, another app may have the kept file open), so Recover takes it
// back at the next start, not a leftover no one lists.
func (l *Library) unlink(id int64, tmp, why string) (string, error) {
	if err := os.Remove(tmp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		l.log.Info("couldn't remove a hard link made beside a model; it goes at the next start", "model", id, "err", err)
		return why, nil
	}
	return why, l.forgetLink(id)
}

// Separate gives a model whose file is another name of a model's file (a
// hard link) a copy of its own, from a job already running (a Tend plan's):
// copied beside it to <name>.separating, synced and checked, then renamed
// over its name in one step. It needs room for the copy on its drive. It
// answers why the model stayed as it was, "" when it has its own copy.
func (l *Library) Separate(ctx context.Context, id int64, progress func(done int64)) (string, error) {
	c, why, err := l.linkedModel(ctx, id)
	if why != "" || err != nil {
		return why, err
	}
	var other int64
	err = l.db.Read().QueryRowContext(ctx, `SELECT id FROM models WHERE file_key = ? AND id != ? AND state = 'present'
		ORDER BY id LIMIT 1`, c.m.fileKey, id).Scan(&other)
	if errors.Is(err, sql.ErrNoRows) {
		return "it isn't a hard link to another model", nil
	}
	if err != nil {
		return "", err
	}
	o, why, err := l.linkedModel(ctx, other)
	if err != nil {
		return "", err
	}
	if why != "" || !sameFile(c.path, o.path) {
		return "it isn't a hard link to another model", nil
	}
	before, err := os.Lstat(c.path)
	if err != nil || before.Size() != c.m.size || before.ModTime().UnixMilli() != c.m.mtime {
		return "its file changed since the scan", nil
	}
	if free, err := fsx.FreeSpace(filepath.Dir(c.path)); err == nil && free < c.m.size+spareRoom {
		return "there isn't room for its copy on its drive", nil
	}
	tmp := c.path + separatingSuffix
	if _, err := os.Lstat(tmp); err == nil {
		return fmt.Sprintf("a file called “%s” is in its folder", filepath.Base(tmp)), nil
	}
	h, err := fsx.Hold(c.path)
	if err != nil {
		return holdWhy(err), nil
	}
	defer h.Close()
	key, err := heldKey(c.path)
	if err != nil {
		return "its file can't be opened", nil
	}

	if err := l.journalLink(ctx, id, "separate", c.path, tmp, o.path, ""); err != nil {
		if errors.Is(err, errLinking) {
			return "it is already being linked", nil
		}
		return "", err
	}
	l.at(stepSeparateJournalled)
	undo := func() error {
		removeCopy(tmp)
		return l.forgetLink(id)
	}
	var done int64
	first := true
	err = copyOut(ctx, c.path, tmp, func(n int) {
		done += int64(n)
		if progress != nil {
			progress(done)
		}
		if first {
			first = false
			l.at(stepSeparateCopying)
		}
	})
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			if ferr := l.forgetLink(id); ferr != nil {
				return "", ferr
			}
			return fmt.Sprintf("a file called “%s” is in its folder", filepath.Base(tmp)), nil
		}
		if uerr := undo(); uerr != nil {
			return "", uerr
		}
		if ctx.Err() != nil {
			return "", context.Cause(ctx)
		}
		l.log.Info("couldn't copy a model to separate it", "model", id, "err", err)
		return "it couldn't be copied", nil
	}
	// The copy is checked by its SHA256, worked out again.
	want := c.m.hash()
	if want == "" {
		want, err = hashing.File(ctx, c.path, nil)
	}
	got, gerr := hashing.File(ctx, tmp, nil)
	if err != nil || gerr != nil || got != want {
		if uerr := undo(); uerr != nil {
			return "", uerr
		}
		if ctx.Err() != nil {
			return "", context.Cause(ctx)
		}
		return "its copy didn't match it", nil
	}
	l.at(stepSeparateCopied)
	// The model's file as it was copied, still: the copy took a while, and
	// a new file another app put at the name meanwhile isn't the one copied.
	if !unchanged(c.path, before, key) {
		if uerr := undo(); uerr != nil {
			return "", uerr
		}
		return "its file changed while it was copied", nil
	}
	if err := h.Replace(tmp); err != nil {
		if uerr := undo(); uerr != nil {
			return "", uerr
		}
		l.log.Info("couldn't put a model's copy in its place", "model", id, "err", err)
		return "its copy couldn't be put in its place", nil
	}
	l.at(stepSeparateSwapped)
	h.Close()
	if err := l.linkWritten(id, 0, c.path, ""); err != nil || !sameFile(c.path, o.path) {
		return "", err
	}
	return "its copy isn't in its place", nil // checked on disk
}

// journalLink writes a swap to the links table before any file is touched.
func (l *Library) journalLink(ctx context.Context, id int64, op, path, temp, keeper, sha string) error {
	return l.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO links (model_id, op, path, temp, keeper, sha256) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT DO NOTHING`, id, op, path, temp, keeper, sha)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errLinking
		}
		return nil
	})
}

// forgetLink takes a swap off the links table once nothing of it is on disk.
func (l *Library) forgetLink(id int64) error {
	return l.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM links WHERE model_id = ?`, id)
		return err
	})
}

// linkWritten writes a model's row as its file is now (the file it is a name
// of, its time; for a link, the SHA256 now proven for it) and takes its swap
// off the links table, in one transaction. keeper, when not 0, is the model
// whose file it was just seen to be a name of: its row takes the same file
// key, as the one it has may be of a file since copied or restored in its
// place, and two rows of one file with two keys would read as two copies.
func (l *Library) linkWritten(id, keeper int64, path, sha string) error {
	key, kerr := fsx.PathKey(path)
	fi, serr := os.Stat(path)
	err := l.db.Write(context.Background(), func(tx *sql.Tx) error {
		if kerr == nil && serr == nil {
			if _, err := tx.Exec(`UPDATE models SET file_key = ?, size = ?, mtime_ms = ?,
				sha256 = CASE WHEN ? != '' THEN ? ELSE sha256 END,
				sha256_mtime_ms = CASE WHEN ? != '' THEN ? ELSE sha256_mtime_ms END WHERE id = ?`,
				key, fi.Size(), fi.ModTime().UnixMilli(), sha, sha, sha, fi.ModTime().UnixMilli(), id); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE models SET file_key = ? WHERE id = ?`, key, keeper); err != nil {
				return err
			}
		}
		_, err := tx.Exec(`DELETE FROM links WHERE model_id = ?`, id)
		return err
	})
	if err != nil {
		return err
	}
	l.libraryChanged()
	written := []int64{id}
	if keeper != 0 {
		written = append(written, keeper)
	}
	l.modelsWritten(written, nil)
	return nil
}

// recoverLinks finishes or undoes the swaps the app was stopped in (the links
// table): the temporary file goes while the model's name is there (the swap
// didn't happen, or did), and the model's row is written as its file is.
func (l *Library) recoverLinks(ctx context.Context) error {
	rows, err := l.db.Read().QueryContext(ctx, `SELECT model_id, op, path, temp, keeper, sha256 FROM links`)
	if err != nil {
		return err
	}
	type entry struct {
		id                          int64
		op, path, temp, keeper, sha string
	}
	var list []entry
	for rows.Next() {
		var e entry
		if err := rows.Scan(&e.id, &e.op, &e.path, &e.temp, &e.keeper, &e.sha); err != nil {
			rows.Close()
			return err
		}
		list = append(list, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	roots, err := l.Roots(ctx)
	if err != nil {
		return err
	}
	exists := func(p string) bool { _, err := os.Lstat(p); return err == nil }
	for _, e := range list {
		// In a library folder that isn't there now (its drive isn't
		// connected), neither file can be told: the swap waits for the
		// start that finds the folder, or its temporary file would stay
		// beside the model for good, with nothing to say whose it is.
		if away(roots, e.path) {
			l.log.Info("a hard link the app was stopped in is on a drive that isn't there; it is tidied when it is back", "model", e.id, "file", e.path)
			continue
		}
		// Its model moved since, or left the library (the drive came back
		// in a session the row waited through): the swap is off. Nothing is
		// put at the name it left, and its row isn't written from a file
		// that isn't its own. The temporary file goes: a separate's is a
		// copy of a file that is where its model is now, or that the person
		// deleted; a link's, when nothing the library lists needs it.
		if left, err := l.leftSince(ctx, roots, e.id, e.path); err != nil {
			return err
		} else if left {
			if exists(e.temp) && (e.op == "separate" || l.unneeded(ctx, roots, e.temp, e.keeper)) {
				removeCopy(e.temp)
				if exists(e.temp) {
					l.log.Info("couldn't remove a hard link's temporary file; it goes at the next start", "file", e.temp)
					continue
				}
			}
			l.leftTemp(ctx, e.op, e.temp)
			if err := l.forgetLink(e.id); err != nil {
				return err
			}
			l.log.Info("dropped a hard link the app was stopped in: its model has moved or gone since", "model", e.id, "op", e.op)
			continue
		}
		switch {
		case !exists(e.temp):
		case exists(e.path):
			// A link's temporary file is another name of the kept file, a
			// separate's a copy: either way the model's name holds its bytes.
			if e.op == "separate" || l.spare(ctx, roots, e.temp, e.keeper) {
				removeCopy(e.temp)
				if exists(e.temp) {
					// Still open in another app: its row stays for the next start.
					l.log.Info("couldn't remove a hard link's temporary file; it goes at the next start", "file", e.temp)
					continue
				}
			}
		case e.op == "link" && l.spare(ctx, roots, e.temp, e.keeper):
			// The model's file went meanwhile: the link, of the same bytes
			// (the kept model's, wherever it is now), takes its name.
			if err := fsx.RenameNoReplace(e.temp, e.path); err != nil {
				l.log.Warn("couldn't put a hard link in a model's place", "file", e.path, "err", err)
			}
		}
		// A temporary file that stays is said: its row goes now, and
		// nothing else would name it again.
		l.leftTemp(ctx, e.op, e.temp)
		sha := e.sha
		if e.op == "link" && !sameFile(e.path, e.keeper) {
			sha = "" // not linked: the SHA256 of its own file stays as it was
		}
		if err := l.linkWritten(e.id, 0, e.path, sha); err != nil {
			return err
		}
		l.log.Info("tidied a hard link the app was stopped in", "model", e.id, "op", e.op)
	}
	return nil
}

// away reports whether path is in a library folder that can't be reached
// now: the folder itself isn't there, or a link on the way down to path
// leads nowhere, as one to a drive that isn't connected does.
func away(roots []Root, path string) bool {
	for _, r := range roots {
		if rel, err := filepath.Rel(r.Path, path); err == nil && filepath.IsLocal(rel) {
			return !reachable(r.Path, filepath.Dir(path))
		}
	}
	return false
}

// leftSince reports whether model id isn't the library's model at path any
// more: moved since its swap was journalled, or gone from the library, in a
// session its row waited through.
func (l *Library) leftSince(ctx context.Context, roots []Root, id int64, path string) (bool, error) {
	m, err := l.knownModel(ctx, id)
	if errors.Is(err, errNoModel) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	i := slices.IndexFunc(roots, func(r Root) bool { return r.ID == m.root })
	return i >= 0 && filepath.Join(roots[i].Path, filepath.FromSlash(m.rel)) != path, nil
}

// spare reports whether a link's temporary file is only another name of
// bytes a model has: of the kept file where it was journalled, or of a
// present model's file wherever it is now (the kept model, moved since).
// Then it can go and nothing is lost.
func (l *Library) spare(ctx context.Context, roots []Root, temp, keeper string) bool {
	if sameFile(temp, keeper) {
		return true
	}
	key, err := fsx.PathKey(temp)
	if err != nil {
		return false
	}
	rows, err := l.db.Read().QueryContext(ctx, `SELECT root_id, rel_path FROM models WHERE file_key = ? AND state = 'present'`, key)
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var root, rel string
		if rows.Scan(&root, &rel) != nil {
			return false
		}
		if i := slices.IndexFunc(roots, func(r Root) bool { return r.ID == root }); i >= 0 &&
			sameFile(temp, filepath.Join(roots[i].Path, filepath.FromSlash(rel))) {
			return true
		}
	}
	return false
}

// unneeded reports whether a link's temporary file can go with nothing lost
// that the library lists: it is only another name of a model's file (spare),
// or no model is listed at the kept file's place any more (it moved, its
// bytes with it, or the person deleted it). One still listed there whose
// file this isn't (gone or changed outside the app) may have its last copy
// in it: it stays.
func (l *Library) unneeded(ctx context.Context, roots []Root, temp, keeper string) bool {
	if l.spare(ctx, roots, temp, keeper) {
		return true
	}
	for _, r := range roots {
		rel, err := filepath.Rel(r.Path, keeper)
		if err != nil || !filepath.IsLocal(rel) {
			continue
		}
		var listed bool
		if err := l.db.Read().QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM models WHERE root_id = ? AND rel_path = ?)`,
			r.ID, filepath.ToSlash(rel)).Scan(&listed); err != nil || listed {
			return false
		}
	}
	return true
}

// leftTemp says in Activity that a swap the app was stopped in left its
// temporary file, when it is still there as its journal row goes: nothing
// else names the file again, and no list shows it.
func (l *Library) leftTemp(ctx context.Context, op, temp string) {
	if _, err := os.Lstat(temp); err != nil || l.opts.Jobs == nil {
		return
	}
	// Either may be the last copy of a model the library still lists, whose
	// own file went meanwhile: never "delete it" alone.
	text := "Making a hard link was interrupted when the app stopped, and left " + temp + ". It may hold the only copy of a model whose file changed or went missing since: rename it to use it, or delete it."
	if op == "separate" {
		text = "Separating a hard link was interrupted when the app stopped, and left " + temp + ". It may hold the only copy of a model whose file went missing since, and may not be whole: check it, then rename it to use it, or delete it."
	}
	if _, err := l.opts.Jobs.AddActivity(ctx, "models.left", text, nil); err != nil {
		l.log.Warn("couldn't say what a hard link left", "err", err)
	}
}
