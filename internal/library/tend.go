package library

// What Tend asks of the library (docs/spec.md, § 7): a model's SHA256 worked
// out for its duplicates, and one model deleted as a plan showed it, from the
// plan's job. Tend reads the models table itself; it changes it only here.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/hashing"
)

// HashModel works out a model's SHA256 and keeps it, unless it has one for
// its size and time already. A file that changed while it was read keeps
// none, and neither does a sharded set or a model whose file is gone. It
// answers the hash, "" when there is none to keep.
func (l *Library) HashModel(ctx context.Context, id int64, progress func(done int64)) (string, error) {
	m, err := l.knownModel(ctx, id)
	if err != nil {
		return "", err
	}
	if m.state != "present" || m.shards > 1 {
		return "", nil
	}
	if sum := m.hash(); sum != "" {
		return sum, nil
	}
	roots, err := l.Roots(ctx)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(roots, func(r Root) bool { return r.ID == m.root })
	if i < 0 {
		return "", nil
	}
	abs := filepath.Join(roots[i].Path, filepath.FromSlash(m.rel))
	before, err := os.Stat(abs)
	if err != nil || before.Size() != m.size || before.ModTime().UnixMilli() != m.mtime {
		return "", nil // gone or changed since the scan: the next one reads it
	}
	sum, err := hashing.File(ctx, abs, progress)
	if err != nil {
		return "", err
	}
	if after, err := os.Stat(abs); err != nil || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return "", nil
	}
	var kept bool
	err = l.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE models SET sha256 = ?, sha256_mtime_ms = mtime_ms
			WHERE id = ? AND size = ? AND mtime_ms = ? AND state = 'present'`, sum, id, m.size, m.mtime)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		kept = n > 0
		return nil
	})
	if err != nil || !kept {
		return "", err
	}
	l.modelsWritten([]int64{id}, nil)
	return sum, nil
}

// OnDisk reports whether a present model's file is in its folder now, or
// every shard of its set: its row may outlive its files until the next scan,
// so a delete that leaves it as the copy kept looks (docs/spec.md, § 7).
func (l *Library) OnDisk(ctx context.Context, id int64) (bool, error) {
	m, err := l.knownModel(ctx, id)
	if errors.Is(err, errNoModel) {
		return false, nil
	}
	if err != nil || m.state != "present" {
		return false, err
	}
	roots, err := l.Roots(ctx)
	if err != nil {
		return false, err
	}
	i := slices.IndexFunc(roots, func(r Root) bool { return r.ID == m.root })
	if i < 0 {
		return false, nil
	}
	abs := filepath.Join(roots[i].Path, filepath.FromSlash(m.rel))
	if m.shards <= 1 {
		_, err := os.Stat(abs)
		return err == nil, nil
	}
	entries, err := os.ReadDir(filepath.Dir(abs))
	if err != nil {
		return false, nil
	}
	return len(m.ownFiles(newDirIndex(entries))) >= m.shards, nil
}

// DeleteChecked deletes one model as a preview of it alone showed it
// (confirm), from a job already running (a Tend plan's): to the Recycle Bin,
// never for good, the model first and the files beside it after. It answers
// why it stayed, "" when it went; files changed since the preview are a
// reason too.
func (l *Library) DeleteChecked(ctx context.Context, id int64, confirm string) (string, error) {
	return l.deleteChecked(ctx, id, confirm, nil)
}

// deleteChecked is DeleteChecked. prove, when not nil, is asked of the model
// as read, under its lock and just before its files go: it answers why the
// model stays, and the hold it read the model's one file under. The delete
// takes the file through that hold, so what goes is the file prove read; the
// hold is let go once the delete is over.
func (l *Library) deleteChecked(ctx context.Context, id int64, confirm string, prove func(doomed) (*fsx.Held, string, error)) (string, error) {
	tried := false
	release := func() {}
	defer func() {
		release()
		if tried {
			l.libraryChanged()
		}
	}()
	// Read under the model's lock, as a delete reads a model again: a record
	// made for a note meanwhile is among its files.
	d, why, besideWhy, err := l.discardModel(ctx, id, false, func() (doomed, string, error) {
		list, plan, err := l.deleting(ctx, Selection{IDs: []int64{id}})
		switch {
		case err != nil:
			return doomed{}, "", err
		case len(list) == 0:
			return doomed{}, "it is gone from the library already", nil
		case plan.Confirm != confirm:
			return doomed{}, "its files changed since the plan was made", nil
		case list[0].away:
			return doomed{}, awayWhy, nil
		}
		if prove != nil {
			h, why, err := prove(list[0])
			if h != nil {
				release = func() { h.Close() }
			}
			if err != nil || why != "" {
				return doomed{}, why, err
			}
			if h == nil || len(list[0].own) != 1 {
				return doomed{}, changedWhy, nil
			}
			own := slices.Clone(list[0].own)
			own[0].held = h
			list[0].own = own
		}
		tried = true
		return list[0], "", nil
	})
	if err != nil || why != "" {
		return why, err
	}
	defer l.personal.setGone(false, id) // its row, if it couldn't be removed
	if besideWhy != "" {
		l.log.Info("a file beside a deleted model stayed", "model", id, "why", besideWhy)
	}
	wr := l.newWriter()
	wr.add(write{remove: id})
	wr.flush()
	if wr.err != nil {
		return "", wr.err
	}
	l.hub.Publish("library.changed", map[string]any{"roots": []string{d.m.root}})
	return "", nil
}

// stepDuplicateRead: both files of a duplicate's delete are read and proven
// the same; neither has been looked at again, and nothing has gone.
const stepDuplicateRead = "duplicate read"

// Hashed are the SHA256s one run of a plan worked out of the copies its
// steps leave, by the file each was read from: a copy several steps leave is
// read once. It is one run's, whose steps run one after another.
type Hashed map[hashedFile]string

// hashedFile is a file as it was read: which file, its size and its time.
type hashedFile struct {
	key         string
	size, mtime int64 // mtime in nanoseconds
}

// DeleteDuplicate deletes one model as DeleteChecked does, once its file and
// the file of the model that stays (keeper) are proven the same bytes: each
// is read whole just before, the one that goes while it is held, and both
// SHA256s must be sha, the one their rows share. The rows aren't the proof:
// a row's hash may be the word of a record beside the file, and the file
// that goes is the only other copy. seen keeps what the run has read of the
// copies that stay. It answers why the model stayed, "" when it went.
func (l *Library) DeleteDuplicate(ctx context.Context, id int64, confirm string, keeper int64, sha string, seen Hashed) (string, error) {
	return l.deleteChecked(ctx, id, confirm, func(d doomed) (*fsx.Held, string, error) {
		return l.sameBytes(ctx, d, keeper, sha, seen)
	})
}

// sameBytes reads the one file of a model a delete takes and the file of the
// model that stays, and says why they aren't proven the same bytes, both of
// hash sha, "" when they are. The file that goes is held from before it is
// read, and the hold is answered with it, to be let go by the caller: the
// delete that follows takes the file through it, so it takes the file that
// was read, of the size and time its preview has, at a name that still leads
// to it.
func (l *Library) sameBytes(ctx context.Context, d doomed, keeper int64, sha string, seen Hashed) (*fsx.Held, string, error) {
	if sha == "" || d.m.shards > 1 || len(d.own) != 1 || d.m.hash() != sha {
		return nil, "its SHA256 no longer matches the plan", nil
	}
	k, why, err := l.linkedModel(ctx, keeper)
	if err != nil {
		return nil, "", err
	}
	if why != "" {
		return nil, "the copy it leaves changed or is gone", nil
	}
	gone := fmt.Sprintf("the copy it leaves, %s, changed or is gone", k.m.name)
	if k.m.hash() != sha {
		return nil, gone, nil
	}

	// The copy that stays: a plain file, as its row has it, read through one
	// handle from the look to the last byte.
	if fi, err := os.Lstat(k.path); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
		return nil, fmt.Sprintf("the copy it leaves, %s, is now a link, not a copy of its own", k.m.name), nil
	} else if err != nil || !fsx.Regular(fi.Mode()) {
		return nil, gone, nil
	}
	kept, err := fsx.OpenRead(k.path)
	if err != nil {
		return nil, gone, nil
	}
	defer kept.Close()
	keptKey, err := fsx.FileKey(kept)
	if err != nil {
		return nil, gone, nil
	}
	keptAt, err := kept.Stat()
	if err != nil || keptAt.Size() != k.m.size || keptAt.ModTime().UnixMilli() != k.m.mtime {
		return nil, gone, nil
	}

	// The file that goes: held, and read through a handle of its own.
	own := d.own[0]
	if own.link {
		return nil, "it is now a link to another file, which holds no bytes of its own", nil
	}
	h, err := fsx.Hold(own.path)
	if err != nil {
		return nil, holdWhy(err), nil
	}
	goes, err := fsx.OpenRead(own.path)
	if err != nil {
		return h, "its file can't be opened", nil
	}
	defer goes.Close()
	goesKey, err := fsx.FileKey(goes)
	if err != nil {
		return h, "its file can't be opened", nil
	}
	goesAt, err := goes.Stat()
	if err != nil || !fsx.Regular(goesAt.Mode()) || goesAt.Size() != own.size || goesAt.ModTime().UnixMilli() != own.mtime ||
		goesAt.Size() != d.m.size || goesAt.ModTime().UnixMilli() != d.m.mtime {
		return h, "it changed since the last scan", nil
	}
	if goesKey == keptKey {
		// One file under two names, or one name reached two ways: no copy
		// is proven to stay.
		return h, fmt.Sprintf("the copy it leaves, %s, is now the same file as it, not a copy", k.m.name), nil
	}

	read := func(f *os.File, what string) (string, string, error) {
		sum, err := hashing.SHA256(ctx, f, nil)
		if err != nil {
			if ctx.Err() != nil {
				return "", "", context.Cause(ctx)
			}
			l.log.Info("couldn't read a model to prove a duplicate", "model", d.m.id, "keeper", keeper, "err", err)
			return "", what, nil
		}
		return sum, "", nil
	}
	as := hashedFile{keptKey, keptAt.Size(), keptAt.ModTime().UnixNano()}
	stays, ok := seen[as]
	if !ok {
		var why string
		if stays, why, err = read(kept, fmt.Sprintf("the copy it leaves, %s, couldn't be read", k.m.name)); err != nil || why != "" {
			return h, why, err
		}
		if seen != nil {
			seen[as] = stays
		}
	}
	if stays != sha {
		return h, notSameWhy(k.m.name), nil
	}
	got, why, err := read(goes, "its file couldn't be read")
	if err != nil || why != "" {
		return h, why, err
	}
	if got != sha {
		return h, fmt.Sprintf("its bytes differ from %s's", k.m.name), nil
	}
	l.at(stepDuplicateRead)
	// Both as they were read, still: reading them took a while.
	if fi, err := kept.Stat(); err != nil || fi.Size() != keptAt.Size() || !fi.ModTime().Equal(keptAt.ModTime()) {
		return h, gone, nil
	}
	if fi, err := goes.Stat(); err != nil || fi.Size() != goesAt.Size() || !fi.ModTime().Equal(goesAt.ModTime()) {
		return h, "it changed while it was read", nil
	}
	// And the names: each still leads to the file that was read.
	if key, err := fsx.PathKey(k.path); err != nil || key != keptKey {
		return h, gone, nil
	}
	if key, err := heldKey(own.path); err != nil || key != goesKey || !h.Named() {
		return h, "it changed while it was read", nil
	}
	return h, "", nil
}
