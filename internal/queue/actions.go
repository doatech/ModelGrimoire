package queue

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/safepath"
	"github.com/doatech/modelgrimoire/internal/transfer"
)

// NewDownload is a file to queue: what a resolved link says about it, and the
// folder the person picked.
type NewDownload struct {
	Identity string // canonical JSON; the same identity is never queued twice while unfinished
	Source   string // "direct", "civitai", …
	URL      string // what the person gave; a signed query stays, resuming may need it
	Title    string
	File     string  // a name from outside; made safe here
	Dest     *Folder // nil: the person must choose
	Size     int64   // -1 when not known
	SHA256   string
	ETag     string
	Info     string // what it keeps of its resolved link (Info), JSON
	Priority string // "normal", "next" or "last"
	Kind     string // what it is placed as, and its base model, folded
	Base     string
	Reading  *Reading // how its header and its service read it
	Version  string   // its version's name, which a taken name gets first
	Variant  string   // the variant picked, remembered for its base model
	Start    *bool    // whether it starts once queued; nil: as the settings say
	// Avoid is a name in its folder it must not take, though no file has it:
	// a missing model's, which this file isn't (Pick.Avoid).
	Avoid string
	Local bool // its link is one the person typed to their own network (source.File.Local)
}

// Add queues a file and answers its row.
func (q *Queue) Add(ctx context.Context, n NewDownload) (Download, error) {
	if n.Dest != nil {
		if _, err := q.folderPath(ctx, *n.Dest); err != nil {
			return Download{}, err
		}
	}
	s := q.opts.Settings().Downloads
	state := Queued
	switch {
	case n.Dest == nil:
		state = NeedsYou
	case n.Start != nil && !*n.Start, n.Start == nil && !s.StartAtOnce:
		state = Paused
	}
	top := n.Priority == "next" || (n.Priority != "last" && s.QueueTop)
	var size, sha, etag, info any
	if n.Size >= 0 {
		size = n.Size
	}
	if n.SHA256 != "" {
		sha = strings.ToLower(n.SHA256)
	}
	if n.ETag != "" {
		etag = n.ETag
	}
	if n.Info != "" {
		info = n.Info
	}
	var root, path, reading any
	if n.Dest != nil {
		root, path = n.Dest.Root, n.Dest.Path
	}
	if n.Reading != nil {
		b, _ := json.Marshal(n.Reading)
		reading = string(b)
	}
	var d Download
	err := q.db.Write(ctx, func(tx *sql.Tx) error {
		var open int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM downloads WHERE identity = ? AND state NOT IN ('done', 'cancelled')`,
			n.Identity).Scan(&open); err != nil {
			return err
		}
		if open > 0 {
			return apperr.New(CodeAlreadyQueued, "This file is already in the queue.")
		}
		name, err := q.freeName(ctx, tx, n.Dest, safepath.CleanName(n.File), n.Version, 0, n.Identity, n.Avoid, "")
		if err != nil {
			return err
		}
		pos, err := endPosition(ctx, tx, top)
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO downloads (state, position, identity, source, url, title, file_name,
			dest_root, dest_path, size, sha256, etag, info, created_ms, kind, base, reading, version, local)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			state, pos, n.Identity, n.Source, n.URL, n.Title, name, root, path, size, sha, etag, info, nowMS(),
			n.Kind, n.Base, reading, n.Version, n.Local)
		if err != nil {
			return err
		}
		if err := q.rememberVariant(ctx, tx, n.Base, n.Variant); err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		d, err = get(ctx, tx, id)
		return err
	})
	if err != nil {
		return d, err
	}
	q.hub.Publish("download.added", d)
	q.Kick()
	return d, nil
}

// endPosition is a position before the first or after the last download.
func endPosition(ctx context.Context, tx *sql.Tx, top bool) (float64, error) {
	var p sql.NullFloat64
	agg := "max"
	if top {
		agg = "min"
	}
	if err := tx.QueryRowContext(ctx, "SELECT "+agg+"(position) FROM downloads WHERE removed_ms IS NULL").Scan(&p); err != nil {
		return 0, err
	}
	switch {
	case !p.Valid:
		return 1, nil
	case top:
		return p.Float64 - 1, nil
	}
	return p.Float64 + 1, nil
}

// freeName is name, or with its version before the extension
// (model.v4.safetensors), then -2, -3, …, so that no other unfinished
// download into the same folder (but id) has it, and no file there does
// (docs/spec.md, § 3 "Placement"); nor is it avoid, a name kept for a model
// that isn't there ("" for none). A name whose partial or resume file is in
// the folder is taken too, unless the file is the download's own: another
// download's, kept when it was cancelled, is never this one's to carry on,
// set aside or remove. Its own is the one its resume file names by identity,
// or, when it brings a partial file with it, the one at from, where its file
// is now ("" when it brings none).
func (q *Queue) freeName(ctx context.Context, tx *sql.Tx, dest *Folder, name, version string, id int64, identity, avoid, from string) (string, error) {
	if dest == nil {
		return name, nil
	}
	dir, err := q.folderPath(ctx, *dest)
	if err != nil {
		return "", err
	}
	// Windows folders ignore case: loras/SDXL and loras/sdxl are one.
	rows, err := tx.QueryContext(ctx, `SELECT file_name FROM downloads WHERE dest_root = ? AND dest_path = ? COLLATE NOCASE
		AND id != ? AND state NOT IN ('done', 'cancelled')`, dest.Root, dest.Path, id)
	if err != nil {
		return "", err
	}
	var taken []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return "", err
		}
		taken = append(taken, strings.ToLower(n))
	}
	rows.Close()
	free := func(try string) bool {
		if slices.Contains(taken, strings.ToLower(try)) || avoid != "" && strings.EqualFold(try, avoid) {
			return false
		}
		path := filepath.Join(dir, try)
		if _, err := os.Lstat(path); err == nil {
			return false
		}
		if from == "" {
			// It would start beside them: only what it can carry on from.
			return !anothersPartial(path, identity)
		}
		for _, partial := range []func(string) string{transfer.PartPath, transfer.ResumePath} {
			there, err := os.Lstat(partial(path))
			if err != nil {
				continue
			}
			// It would move its own onto them, unless they are its own.
			if own, err := os.Lstat(partial(from)); err != nil || !os.SameFile(own, there) {
				return false
			}
		}
		return true
	}
	for _, try := range Names(name, version) {
		if free(try) {
			return try, nil
		}
	}
	return "", apperr.New(apperr.Conflict, "Every name for this file is already taken in that folder.")
}

// anothersPartial reports whether a partial or resume file is beside path
// that isn't the download's whose identity this is: its resume file doesn't
// name it. A name given now stays clear of any such file.
func anothersPartial(path, identity string) bool {
	return (exists(transfer.PartPath(path)) || exists(transfer.ResumePath(path))) && !transfer.Resumes(path, identity)
}

// anothersResume reports whether the resume file beside path is another
// download's than the one whose identity this is: it names another, or
// can't be read. A partial file with no resume file is no download's: a
// transfer writes that file before it makes its partial file and removes it
// after, and carries on from none without it, only sets it aside.
func anothersResume(path, identity string) bool {
	return exists(transfer.ResumePath(path)) && !transfer.Resumes(path, identity)
}

// Names are the names a file may take, in order: its own, with its version
// before the extension, then -2, -3, … (on the versioned name when there is a
// version). Each leaves room for the files written beside it
// (safepath.MaxModel); a long name loses the end of its stem, never its
// version or number.
func Names(name, version string) []string {
	name = safepath.ModelName(name)
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	out := []string{name}
	suffix := ""
	if v := versionPart(version); v != "" && !strings.HasSuffix(strings.ToLower(stem), "."+strings.ToLower(v)) {
		suffix = "." + v
		out = append(out, safepath.Suffixed(name, suffix))
	}
	for i := 2; i < 1000; i++ {
		out = append(out, safepath.Suffixed(name, suffix+"-"+strconv.Itoa(i)))
	}
	return out
}

// versionPart is a version's name as a part of a file name: "v4" for "4" or
// "V4", "v3.0" for "v3.0", "v4.0-preview" for "v4.0 preview"; "" when it has
// no letter or digit.
func versionPart(v string) string {
	v = strings.Join(strings.FieldsFunc(v, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_')
	}), "-")
	v = strings.Trim(v, ".-")
	if v == "" || len(v) > 32 {
		return ""
	}
	if v[0] >= '0' && v[0] <= '9' {
		return "v" + v
	}
	if (v[0] == 'V' || v[0] == 'v') && len(v) > 1 && v[1] >= '0' && v[1] <= '9' {
		return "v" + v[1:]
	}
	return v
}

// folderPath is where a folder is on disk, kept inside its library folder.
func (q *Queue) folderPath(ctx context.Context, f Folder) (string, error) {
	_, p, err := q.folderIn(ctx, f)
	return p, err
}

// folderIn is folderPath, and where the folder's library folder is.
func (q *Queue) folderIn(ctx context.Context, f Folder) (root, dir string, err error) {
	roots, err := q.opts.Library.Roots(ctx)
	if err != nil {
		return "", "", err
	}
	for _, r := range roots {
		if r.ID == f.Root {
			p, err := safepath.Join(r.Path, f.Path)
			if err != nil {
				return "", "", apperr.Invalidf("dest", "%s", safepath.Say(err))
			}
			return r.Path, p, nil
		}
	}
	return "", "", apperr.New(CodeNoFolder, "That library folder isn't there any more. Choose another folder.")
}

// libraryFolderThere checks that a library folder is a folder on disk now,
// before a folder is made inside it. On a drive that is unplugged or not
// mounted it isn't, and a download never makes it: made at its path it would
// be on another drive, and the next scan would read it as the library
// folder, with none of its models (docs/spec.md, § 3 "Placement"). It is a
// disk failure, which tries again by itself.
func libraryFolderThere(root string) error {
	fi, err := os.Stat(root)
	if err == nil && fi.IsDir() {
		return nil
	}
	if err == nil {
		err = errors.New(root + " is not a folder")
	}
	return apperr.Wrap(err, transfer.CodeDisk, "The library folder isn't there. Its drive may be unplugged or not mounted. Connect the drive, then retry.")
}

// act runs an action on one download: change its row if it is in one of the
// states from, then stop its worker with cause if one is running. The row
// changes first, so the scheduler never starts it again in between.
func (q *Queue) act(ctx context.Context, id int64, cause error, from []State, set string, args ...any) (Download, error) {
	d, err := get(ctx, q.db.Read(), id)
	if err != nil {
		return d, err
	}
	if !slices.Contains(from, d.State) {
		return d, apperr.New(CodeWrongState, "That action isn't available for the download in its current state.")
	}
	quoted := make([]string, len(from))
	for i, s := range from {
		quoted[i] = "'" + string(s) + "'"
	}
	var changed bool
	err = q.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "UPDATE downloads SET "+set+" WHERE id = ? AND state IN ("+strings.Join(quoted, ",")+")", append(args, id)...)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		changed = n > 0
		d, err = get(ctx, tx, id)
		return err
	})
	if err != nil {
		return d, err
	}
	if !changed {
		return d, apperr.New(CodeWrongState, "That action isn't available for the download in its current state.")
	}
	q.stop(id, cause)
	// As its worker left it: a transfer that placed its file as the stop
	// came ends done, and said so before this would say otherwise.
	if cause != nil {
		if dd, err := get(ctx, q.db.Read(), id); err == nil {
			d = dd
		}
	}
	q.hub.Publish("download.changed", d)
	q.Kick()
	return d, nil
}

// stop stops a running download with cause and waits for it to stop.
func (q *Queue) stop(id int64, cause error) {
	if cause == nil {
		return
	}
	q.mu.Lock()
	w := q.running[id]
	if w != nil {
		w.cancel(cause)
	}
	q.mu.Unlock()
	if w != nil {
		<-w.done
	}
}

// Pause stops a download, keeping its partial file.
func (q *Queue) Pause(ctx context.Context, id int64) (Download, error) {
	d, err := q.act(ctx, id, errPaused, []State{Queued, Downloading, Waiting, Paused, Failed},
		"state = 'paused', retry_at = NULL")
	if err == nil {
		q.forgetWait(id)
	}
	return d, err
}

// forgetWait ends a download's wait for the network: its next one counts
// from its start. A pause, a cancel and a resume each do (docs/spec.md, § 4
// "Network"); a worker the queue stops does it for itself (stopped), but a
// download that waits has no worker.
func (q *Queue) forgetWait(id int64) {
	q.mu.Lock()
	q.endWait(id)
	q.mu.Unlock()
}

// endWait ends a wait, with q.mu held, and counts it: a check for the
// network that read its rows before then must not put the wait back
// (checkNetwork).
func (q *Queue) endWait(id int64) {
	delete(q.waiting, id)
	q.forgot++
}

// Resume puts a paused download, or one waiting for the network, back in line.
func (q *Queue) Resume(ctx context.Context, id int64) (Download, error) {
	d, err := q.act(ctx, id, nil, []State{Paused, Waiting}, "state = 'queued', retry_at = NULL")
	q.forgetWait(id)
	return d, err
}

// Retry tries a failed download again, its attempts reset.
func (q *Queue) Retry(ctx context.Context, id int64) (Download, error) {
	return q.act(ctx, id, nil, []State{Failed},
		"state = 'queued', attempts = 0, retry_at = NULL, error_code = '', error_text = ''")
}

// Partial is what Cancel does with a download's own partial file.
type Partial int

const (
	// UnaskedPartial is a Cancel whose person wasn't asked about the partial
	// file, as when nothing of the file was shown as downloaded. It goes only
	// if it holds none of the file: one that holds some was kept at an
	// earlier Cancel and taken up by this download, or got its bytes since
	// the person looked.
	UnaskedPartial Partial = iota
	KeepPartial            // the person chose to keep it
	DeletePartial          // the person chose to delete it
)

// Cancel stops an unfinished download for good, keeping its partial file or
// not, as partial says; it moves to history. The partial file it removes is
// its own: the one whose resume file names it.
func (q *Queue) Cancel(ctx context.Context, id int64, partial Partial) (Download, error) {
	d, err := q.act(ctx, id, errCancelled, []State{Queued, NeedsYou, Downloading, Waiting, Paused, Failed},
		"state = 'cancelled', retry_at = NULL, finished_ms = ?, removed_ms = ?", nowMS(), nowMS())
	if err == nil {
		q.forgetWait(id)
		q.forgetLink(ctx, d)
		// Only now that its worker has stopped: a transfer that placed the
		// file as the cancel came ends done, and needs it for the files beside.
		if err := q.forgetInfo(ctx, id, Cancelled); err != nil {
			q.log.Warn("couldn't forget a cancelled download's description", "id", id, "err", err)
		}
	}
	// One that ended done as the cancel came has no partial file.
	if err != nil || partial == KeepPartial || d.Dest == nil || d.State != Cancelled {
		return d, err
	}
	dir, ferr := q.folderPath(ctx, *d.Dest)
	if ferr != nil {
		return d, nil
	}
	// Our own partial file, which the person chose not to keep, and only
	// that: one beside the name that its resume file doesn't say is this
	// download's may be another's, kept at its own cancel.
	path := filepath.Join(dir, d.File)
	if !transfer.Resumes(path, d.identity) {
		return d, nil
	}
	// Not asked, the person didn't choose for bytes of the file to go.
	if partial == UnaskedPartial && slices.ContainsFunc(transfer.ReadChunks(path), func(c transfer.Chunk) bool { return c.Done > 0 }) {
		return d, nil
	}
	// The partial file first: one that won't go keeps the file that says
	// whose it is.
	for _, p := range []string{transfer.PartPath(path), transfer.ResumePath(path)} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			q.log.Warn("couldn't remove a cancelled download's partial file", "id", id, "err", err)
			break
		}
	}
	return d, nil
}

// Remove takes a finished download off the list into history; the file stays.
func (q *Queue) Remove(ctx context.Context, id int64) (Download, error) {
	return q.act(ctx, id, nil, []State{Done}, "removed_ms = ?", nowMS())
}

// PauseAll pauses every unfinished download: the rows first, so a worker
// that stops can't make room for another to start, then the workers. A
// failure that is to try again by itself is paused too, as Pause would: left
// failed, it would go back in line at its retry time.
func (q *Queue) PauseAll(ctx context.Context) error {
	if _, err := q.all(ctx, "state = 'paused', retry_at = NULL", "(state IN ('queued', 'downloading', 'waiting') OR (state = 'failed' AND retry_at IS NOT NULL))"); err != nil {
		return err
	}
	q.stopAll(errPaused)
	// Every download that waited for the network is paused now, and its
	// wait over: those in line or waiting had no worker to end it.
	q.mu.Lock()
	clear(q.waiting)
	q.forgot++
	q.mu.Unlock()
	return nil
}

// ResumeAll puts every paused download back in line.
func (q *Queue) ResumeAll(ctx context.Context) error {
	_, err := q.all(ctx, "state = 'queued'", "state = 'paused'")
	return err
}

// all changes every download in the queue that where (with its args) picks,
// and answers them as they are now.
func (q *Queue) all(ctx context.Context, set, where string, args ...any) ([]Download, error) {
	var changed []Download
	err := q.db.Write(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT id FROM downloads WHERE removed_ms IS NULL AND "+where, args...)
		if err != nil {
			return err
		}
		var ids []int64
		for rows.Next() {
			var id int64
			rows.Scan(&id)
			ids = append(ids, id)
		}
		rows.Close()
		for _, id := range ids {
			if _, err := tx.ExecContext(ctx, "UPDATE downloads SET "+set+" WHERE id = ?", id); err != nil {
				return err
			}
			d, err := get(ctx, tx, id)
			if err != nil {
				return err
			}
			changed = append(changed, d)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, d := range changed {
		q.hub.Publish("download.changed", d)
	}
	if len(changed) > 0 {
		q.Kick()
	}
	return changed, nil
}

// Move puts a download at index (from 0) among the queue's downloads.
func (q *Queue) Move(ctx context.Context, id int64, index int) (Download, error) {
	var d Download
	err := q.db.Write(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT id, position FROM downloads WHERE removed_ms IS NULL AND id != ? ORDER BY position, id", id)
		if err != nil {
			return err
		}
		var pos []float64
		for rows.Next() {
			var other int64
			var p float64
			rows.Scan(&other, &p)
			pos = append(pos, p)
		}
		rows.Close()
		if index < 0 || index > len(pos) {
			return apperr.Invalidf("position", "Positions go from 0 to %d.", len(pos))
		}
		var at float64
		switch {
		case len(pos) == 0:
			at = 1
		case index == 0:
			at = pos[0] - 1
		case index == len(pos):
			at = pos[len(pos)-1] + 1
		default:
			at = (pos[index-1] + pos[index]) / 2
		}
		if _, err := tx.ExecContext(ctx, "UPDATE downloads SET position = ? WHERE id = ? AND removed_ms IS NULL", at, id); err != nil {
			return err
		}
		d, err = get(ctx, tx, id)
		return err
	})
	if err != nil {
		return d, err
	}
	q.hub.Publish("download.changed", d)
	q.Kick()
	return d, nil
}

// SetDest changes where a download goes. Its partial file, if it has one,
// moves with it; one that can't (another drive) refuses the change. A
// download being fetched stops for the move and carries on after it, in its
// new folder or, when the move is refused, in its old one.
func (q *Queue) SetDest(ctx context.Context, id int64, dest Folder) (d Download, err error) {
	root, dir, err := q.folderIn(ctx, dest)
	if err != nil {
		return Download{}, err
	}
	if d, err = get(ctx, q.db.Read(), id); err != nil {
		return d, err
	}
	unfinished := []State{Queued, NeedsYou, Downloading, Paused, Failed, Waiting}
	if !slices.Contains(unfinished, d.State) {
		return d, apperr.New(CodeWrongState, "Only an unfinished download can be moved to another folder.")
	}
	if d.State == Downloading {
		// Stopped with no state of its own written, it is in no one's hands
		// until this ends: back in line, wherever it goes.
		defer func() {
			if err != nil {
				q.updateIf(context.WithoutCancel(ctx), id, "state = 'downloading'", "state = 'queued'")
				q.Kick()
			}
		}()
	}
	q.stop(id, errPaused)
	if d, err = get(ctx, q.db.Read(), id); err != nil {
		return d, err
	}
	// A transfer that placed its file as it was stopped ends done, there.
	if !slices.Contains(unfinished, d.State) {
		return d, apperr.New(CodeWrongState, "Only an unfinished download can be moved to another folder.")
	}
	var oldPath string
	if d.Dest != nil {
		if old, err := q.folderPath(ctx, *d.Dest); err == nil {
			oldPath = filepath.Join(old, d.File)
		}
	}
	// The folder is made when the download starts; sooner only for a partial
	// file to move into (docs/spec.md, § 3 "Placement").
	if oldPath != "" && exists(transfer.PartPath(oldPath)) {
		if err := libraryFolderThere(root); err != nil {
			return d, err
		}
		// The folders this makes go again if the move is refused: they are
		// ours, and empty.
		var made []string
		for p := dir; !exists(p) && filepath.Dir(p) != p; p = filepath.Dir(p) {
			made = append(made, p)
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return d, apperr.Wrap(err, transfer.CodeDisk, "The folder couldn't be created.")
		}
		defer func() {
			if err != nil {
				for _, p := range made {
					os.Remove(p) // only an empty one goes
				}
			}
		}()
	}
	state := d.State
	if state == NeedsYou || state == Downloading {
		state = Queued
	}
	// The partial file and its resume file go as one: a move refused part
	// way, or whose row isn't written, puts back what it moved, so the
	// download finds its bytes where its row says.
	var moved [][2]string
	err = q.db.Write(ctx, func(tx *sql.Tx) error {
		// Against the row as it is: a cancel or another move may have
		// come since it was read, and the partial file is where that left it.
		now, err := get(ctx, tx, id)
		if err != nil {
			return err
		}
		if now.State != d.State || now.File != d.File || !sameFolder(now.Dest, d.Dest) {
			return apperr.New(CodeWrongState, "The download changed while it was being moved. Look at it again, then try again.")
		}
		brings := oldPath != "" && exists(transfer.PartPath(oldPath))
		from := ""
		if brings {
			from = oldPath
		}
		name, err := q.freeName(ctx, tx, &dest, d.File, d.version, id, d.identity, "", from)
		if err != nil {
			return err
		}
		if brings {
			newPath := filepath.Join(dir, name)
			for _, mv := range [][2]string{{transfer.PartPath(oldPath), transfer.PartPath(newPath)}, {transfer.ResumePath(oldPath), transfer.ResumePath(newPath)}} {
				if !exists(mv[0]) || mv[0] == mv[1] {
					continue // nothing to move, or the folder it is in already
				}
				if err := fsx.RenameNoReplace(mv[0], mv[1]); err != nil {
					return apperr.Wrap(err, apperr.Conflict, "The partial file couldn't be moved to that folder. It may be on another drive. Cancel the download and add it again to start over in that folder.")
				}
				moved = append(moved, mv)
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE downloads SET dest_root = ?, dest_path = ?, file_name = ?, state = ? WHERE id = ?",
			dest.Root, dest.Path, name, state, id); err != nil {
			return err
		}
		d, err = get(ctx, tx, id)
		return err
	})
	if err != nil {
		for _, mv := range slices.Backward(moved) {
			if uerr := fsx.RenameNoReplace(mv[1], mv[0]); uerr != nil {
				q.log.Warn("couldn't put a partial file back after a move that was refused", "id", id, "err", uerr)
			}
		}
		return d, err
	}
	q.hub.Publish("download.changed", d)
	q.Kick()
	return d, nil
}

// sameFolder says whether two downloads' folders are the same, or both none.
func sameFolder(a, b *Folder) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// retryDue puts back in line the failed downloads whose retry time has come.
// With automatic retries switched off since they failed, none will try again
// by itself: each is a failure for good, its retry time gone and its ending
// told (Finished), which was held back for the retry.
func (q *Queue) retryDue(ctx context.Context, now time.Time) error {
	if !q.opts.Settings().Downloads.AutoRetry {
		failed, err := q.all(ctx, "retry_at = NULL", "state = 'failed' AND retry_at IS NOT NULL")
		for _, d := range failed {
			q.opts.Finished(d)
		}
		return err
	}
	_, err := q.all(ctx, "state = 'queued', retry_at = NULL", "state = 'failed' AND retry_at IS NOT NULL AND retry_at <= ?", now.UnixMilli())
	return err
}

// nextRetry is when the next failed download tries again by itself.
func (q *Queue) nextRetry(ctx context.Context) (time.Time, error) {
	var t sql.NullInt64
	err := q.db.Read().QueryRowContext(ctx, "SELECT min(retry_at) FROM downloads WHERE state = 'failed' AND retry_at IS NOT NULL").Scan(&t)
	if err != nil || !t.Valid {
		return time.Time{}, err
	}
	return time.UnixMilli(t.Int64), nil
}
