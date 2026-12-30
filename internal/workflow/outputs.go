package workflow

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/layout"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/safepath"
	"github.com/doatech/modelgrimoire/internal/settings"
	"github.com/doatech/modelgrimoire/internal/store"
)

// Spec § 8, "Output folders": the person's own pictures, each read once for
// the models it used, by a background disk job that gives way to the
// person's work. What a picture names is kept, and matched again when the
// library changes, so a model moved here keeps the uses made before.

// Newest is how many of a model's own pictures its page shows.
const Newest = 24

// pictureExts are the pictures read (spec § 8: not video, AVIF or EXR).
var pictureExts = map[string]bool{".png": true, ".webp": true, ".jpg": true, ".jpeg": true}

// writeBatch is how many pictures one write keeps.
const writeBatch = 200

// OutputsOptions are what reading the output folders needs.
type OutputsOptions struct {
	Events   *events.Hub // told of each read that ends
	Library  *library.Library
	Service  *Service
	Jobs     *jobs.Runner
	Settings func() settings.Settings
	Log      *slog.Logger
}

// Outputs reads the output folders and keeps what each picture used.
type Outputs struct {
	db   *store.Store
	opts OutputsOptions
	log  *slog.Logger

	readDir func(string) ([]fs.DirEntry, error) // os.ReadDir; a test makes one fail

	usesMu  sync.Mutex
	usesSum [32]byte // of what output_uses was last made to hold; zero before the first time

	mu      sync.Mutex
	job     int64    // the read queued or running, 0 for none
	again   bool     // asked for while one runs: it reads again once done
	readFor []string // the folders the last read that finished, all of them read, was of
	unread  string   // the folders the last read couldn't read, joined: said again only when it changes
}

// NewOutputs returns a reader of the output folders.
func NewOutputs(db *store.Store, opts OutputsOptions) *Outputs {
	return &Outputs{db: db, opts: opts, log: opts.Log.With("component", "outputs"), readDir: os.ReadDir}
}

// Read queues reading the output folders as a background disk job: at start,
// when the folders change, and after a scan. One running reads again when it
// is done; one waiting is enough.
func (o *Outputs) Read(ctx context.Context) {
	o.mu.Lock()
	defer o.mu.Unlock()
	// A job stopped before it ran never ends here: its state says.
	if o.job != 0 {
		if j, err := o.opts.Jobs.Get(ctx, o.job); err == nil {
			switch j.State {
			case jobs.Queued:
				return
			case jobs.Running:
				o.again = true
				return
			}
		}
	}
	j, err := o.opts.Jobs.Add(ctx, jobs.Spec{Kind: "outputs", Lane: jobs.Disk, Title: "Scanning the output folders"}, o.run)
	if err != nil {
		o.job = 0
		o.log.Warn("couldn't queue reading the output folders", "err", err)
		return
	}
	o.job = j.ID
}

// IsRead reports whether output folders are set and the last read was of
// them, every one read: Space lists unused files only then (spec § 7).
func (o *Outputs) IsRead() bool {
	folders := o.opts.Settings().Pictures.OutputFolders
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(folders) > 0 && slices.Equal(folders, o.readFor)
}

// name is a model a picture names, as kept.
type name struct {
	Name  string      `json:"n"`
	Kind  layout.Kind `json:"k,omitempty"`
	Hash  string      `json:"h,omitempty"`
	Short string      `json:"s,omitempty"`
}

func (n name) entry() Entry {
	return Entry{Name: n.Name, Kind: n.Kind, Hash: n.Hash, ShortHash: n.Short}
}

type stat struct{ size, mtime int64 }

func (o *Outputs) run(ctx context.Context, task *jobs.Task) (err error) {
	folders := slices.Clone(o.opts.Settings().Pictures.OutputFolders)
	w := lister{task: task, found: map[string]picFile{}, seen: map[string]bool{}, readDir: o.readDir}
	defer func() {
		o.mu.Lock()
		switch {
		case err == nil && w.allRoots:
			o.readFor = folders
		case err == nil:
			o.readFor = nil // a folder couldn't be read: not read as a whole
		}
		again := o.again
		o.job, o.again = 0, false
		o.mu.Unlock()
		if again {
			o.Read(context.WithoutCancel(ctx))
		}
	}()

	// The pictures there now, by their listing. A folder that can't be read
	// (a drive gone, no access) keeps what it held as it was: it is said in
	// Activity, and Unused files aren't listed until every folder is read.
	w.allRoots = true
	for _, root := range folders {
		if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
			w.allRoots = false
			w.unread = append(w.unread, root)
			continue
		}
		if err := w.dir(ctx, root, 0); err != nil {
			return err
		}
	}
	inRoots := func(p string) bool {
		for _, r := range folders {
			if safepath.Inside(r, p) {
				return true
			}
		}
		return false
	}
	kept := func(p string) bool {
		for _, d := range w.unread {
			if safepath.Inside(d, p) {
				return true
			}
		}
		return false
	}

	// What was read before: a picture gone is dropped, a changed one read again.
	known := map[string]stat{}
	var gone []int64
	rows, err := o.db.Read().QueryContext(ctx, `SELECT id, path, size, mtime_ms FROM outputs`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		var p string
		var s stat
		if err := rows.Scan(&id, &p, &s.size, &s.mtime); err != nil {
			rows.Close()
			return err
		}
		if f, ok := w.found[safepath.Fold(p)]; !ok || f.path != p {
			if !inRoots(p) || !kept(p) {
				gone = append(gone, id)
			}
			continue
		}
		known[safepath.Fold(p)] = s
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	dropped := len(gone)
	for len(gone) > 0 {
		n := min(len(gone), 500)
		ids, _ := json.Marshal(gone[:n])
		if err := o.db.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `DELETE FROM outputs WHERE id IN (SELECT value FROM json_each(?))`, string(ids))
			return err
		}); err != nil {
			return err
		}
		gone = gone[n:]
	}
	var todo []string
	for k, f := range w.found {
		if s, ok := known[k]; !ok || s != f.stat {
			todo = append(todo, k)
		}
	}
	slices.Sort(todo)

	// Each new or changed picture, for its text alone.
	type read struct {
		path  string
		s     stat
		names string
	}
	var batch []read
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		err := o.db.Write(ctx, func(tx *sql.Tx) error {
			for _, r := range batch {
				if _, err := tx.ExecContext(ctx, `INSERT INTO outputs (path, size, mtime_ms, names) VALUES (?, ?, ?, ?)
					ON CONFLICT (path) DO UPDATE SET size = excluded.size, mtime_ms = excluded.mtime_ms, names = excluded.names`,
					r.path, r.s.size, r.s.mtime, r.names); err != nil {
					return err
				}
			}
			return nil
		})
		batch = batch[:0]
		return err
	}
	for i, p := range todo {
		if err := task.GiveWay(ctx); err != nil {
			return err
		}
		task.Progress(jobs.Progress{Done: int64(i), Total: int64(len(todo))})
		f := w.found[p]
		batch = append(batch, read{f.path, f.stat, o.namesIn(f.path)})
		if len(batch) == writeBatch {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := flush(); err != nil {
		return err
	}

	used, err := o.match(ctx)
	if err != nil {
		return err
	}
	unread := strings.Join(w.unread, "\x00")
	o.mu.Lock()
	unreadChanged := unread != o.unread
	o.unread = unread
	o.mu.Unlock()
	text := "Read the output folders: " + readWords(len(w.found), len(todo), used) + "."
	if len(w.unread) > 0 {
		text += fmt.Sprintf(" %s can't be read now (a missing drive, or no access), so the pictures found there before still count.", strings.Join(w.unread, ", "))
	}
	// With no output folders set nothing was read, and Activity isn't
	// told so after every scan; but the pictures read before, dropped with
	// the last folder, are said: not a read's words, as none was.
	if len(folders) == 0 && dropped > 0 {
		verb := "are"
		if dropped == 1 {
			verb = "is"
		}
		text = fmt.Sprintf("No output folders are set, so the %s read before %s dropped, and the use counts from them.",
			plural(dropped, "picture"), verb)
	}
	// A read that found no picture new, changed or gone and reads the same
	// folders as the last one says nothing: one runs after every scan, and a
	// scan after each time the window gets focus. Pictures that now match
	// other models (one added or moved here) aren't news of their own either:
	// the use counts show on the models, and a first start would otherwise
	// say its pictures twice, read before the library's first scan and
	// matched after it.
	said := dropped > 0 || len(folders) > 0 && (len(todo) > 0 || unreadChanged)
	if said {
		if _, err := o.opts.Jobs.AddActivity(ctx, "outputs.read", text, nil); err != nil {
			o.log.Warn("couldn't add to the activity list", "err", err)
		}
	}
	if o.opts.Events != nil {
		o.opts.Events.Publish("outputs.read", map[string]int{"pictures": len(w.found), "models": used})
	}
	return nil
}

// picFile is a picture there now.
type picFile struct {
	path string
	stat
}

// lister lists the pictures in the output folders: following links and
// junctions into folders (each folder once), passing over hidden ones and
// cloud files whose bytes aren't on this PC, and keeping the folders it
// couldn't list. Pictures are kept by their folded path, as the table
// compares them.
type lister struct {
	task     *jobs.Task
	found    map[string]picFile
	seen     map[string]bool // folders listed, by their real path
	unread   []string
	allRoots bool
	n        int
	readDir  func(string) ([]fs.DirEntry, error)
}

const maxWalkDepth = 32

func (w *lister) dir(ctx context.Context, dir string, depth int) error {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		if w.seen[safepath.Fold(real)] {
			return nil
		}
		w.seen[safepath.Fold(real)] = true
	}
	entries, err := w.readDir(dir)
	if err != nil {
		w.unread = append(w.unread, dir)
		w.allRoots = false // a folder not listed isn't read: what it holds is unknown
		return nil
	}
	for _, e := range entries {
		if w.n++; w.n%500 == 0 {
			if err := w.task.GiveWay(ctx); err != nil {
				return err
			}
		}
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		var fi fs.FileInfo
		if e.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			fi, err = os.Stat(p) // a link or junction: what it names
		} else {
			fi, err = e.Info()
		}
		if err != nil {
			continue
		}
		if fi.IsDir() {
			if depth < maxWalkDepth {
				if err := w.dir(ctx, p, depth+1); err != nil {
					return err
				}
			}
			continue
		}
		if !pictureExts[strings.ToLower(filepath.Ext(p))] || !fsx.Regular(fi.Mode()) || !fsx.Local(fi) {
			continue
		}
		k := safepath.Fold(p)
		if _, ok := w.found[k]; !ok {
			w.found[k] = picFile{p, stat{fi.Size(), fi.ModTime().UnixMilli()}}
		}
	}
	return nil
}

// namesIn reads what a picture used: its prompt, else its workflow
// without the nodes that are off, else its parameters. One that can't be
// read names nothing, and is read again only when it changes.
func (o *Outputs) namesIn(p string) string {
	f, err := fsx.OpenRead(p)
	if err != nil {
		return "[]"
	}
	defer f.Close()
	t, err := ReadPicture(f)
	if err != nil {
		o.log.Debug("couldn't read a picture's text", "file", p, "err", err)
		return "[]"
	}
	r, err := Used(t)
	if err != nil {
		return "[]"
	}
	names := make([]name, 0, len(r.Entries))
	for _, e := range r.Entries {
		names = append(names, name{Name: e.Name, Kind: e.Kind, Hash: e.Hash, Short: e.ShortHash})
	}
	b, _ := json.Marshal(names)
	return string(b)
}

// match matches what every picture names to the library as it is now,
// writes which models each used, and sets each model's use count and last
// use (spec § 8). It answers how many models were used.
func (o *Outputs) match(ctx context.Context) (int, error) {
	type picture struct {
		id, mtime int64
		names     []name
	}
	var pics []picture
	rows, err := o.db.Read().QueryContext(ctx, `SELECT id, mtime_ms, names FROM outputs WHERE names != '[]'`)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var p picture
		var raw string
		if err := rows.Scan(&p.id, &p.mtime, &raw); err != nil {
			rows.Close()
			return 0, err
		}
		json.Unmarshal([]byte(raw), &p.names)
		pics = append(pics, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	// Each name once, however many pictures name it.
	at := map[name]int{}
	var entries []Entry
	for _, p := range pics {
		for _, n := range p.names {
			if _, ok := at[n]; !ok {
				at[n] = len(entries)
				entries = append(entries, n.entry())
			}
		}
	}
	needs, err := o.opts.Service.Match(ctx, entries)
	if err != nil {
		return 0, err
	}
	uses := map[int64]library.Use{}
	var all []use
	for _, p := range pics {
		models := map[int64]bool{}
		for _, n := range p.names {
			for _, h := range needs[at[n]].Here {
				models[h.ID] = true
			}
		}
		for m := range models {
			u := uses[m]
			u.Count++
			u.Last = max(u.Last, p.mtime)
			uses[m] = u
			all = append(all, use{m, p.id, p.mtime})
		}
	}
	if err := o.writeUses(ctx, all); err != nil {
		return 0, err
	}
	return len(uses), o.opts.Library.SetUses(ctx, uses)
}

// use is a row of output_uses: a model a picture used, with its time.
type use struct{ model, output, mtime int64 }

// writeUses makes output_uses hold all. It runs after every read and seldom
// changes much, so what was last written is kept as a hash: a read that
// changes nothing, and finds as many rows as it wrote, writes nothing. Only
// a model or picture deleted removes rows here (their foreign keys), so the
// count tells a table that lost some, which a model added again with the
// same id would otherwise never get back. Otherwise the table is compared
// with all, and only the rows gone, new or changed are written, 500 to a
// transaction, so the writer is never held for the whole table.
func (o *Outputs) writeUses(ctx context.Context, all []use) error {
	slices.SortFunc(all, func(a, b use) int { return cmp.Or(cmp.Compare(a.model, b.model), cmp.Compare(a.output, b.output)) })
	h := sha256.New()
	var b [24]byte
	for _, u := range all {
		binary.LittleEndian.PutUint64(b[0:], uint64(u.model))
		binary.LittleEndian.PutUint64(b[8:], uint64(u.output))
		binary.LittleEndian.PutUint64(b[16:], uint64(u.mtime))
		h.Write(b[:])
	}
	var sum [32]byte
	h.Sum(sum[:0])
	o.usesMu.Lock()
	defer o.usesMu.Unlock()
	if sum == o.usesSum {
		var n int
		if err := o.db.Read().QueryRowContext(ctx, `SELECT count(*) FROM output_uses`).Scan(&n); err != nil {
			return err
		}
		if n == len(all) {
			return nil
		}
	}

	type key struct{ model, output int64 }
	have := map[key]int64{}
	rows, err := o.db.Read().QueryContext(ctx, `SELECT model_id, output_id, mtime_ms FROM output_uses`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var k key
		var mtime int64
		if err := rows.Scan(&k.model, &k.output, &mtime); err != nil {
			rows.Close()
			return err
		}
		have[k] = mtime
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var put []use
	for _, u := range all {
		k := key{u.model, u.output}
		if mtime, ok := have[k]; !ok || mtime != u.mtime {
			put = append(put, u)
		}
		delete(have, k)
	}
	gone := make([]key, 0, len(have))
	for k := range have {
		gone = append(gone, k)
	}
	for len(gone)+len(put) > 0 {
		dels := gone[:min(len(gone), 500)]
		puts := put[:min(len(put), 500-len(dels))]
		gone, put = gone[len(dels):], put[len(puts):]
		err := o.db.Write(ctx, func(tx *sql.Tx) error {
			del, err := tx.PrepareContext(ctx, `DELETE FROM output_uses WHERE model_id = ? AND output_id = ?`)
			if err != nil {
				return err
			}
			defer del.Close()
			for _, k := range dels {
				if _, err := del.ExecContext(ctx, k.model, k.output); err != nil {
					return err
				}
			}
			// A model gone meanwhile has no uses to keep.
			ins, err := tx.PrepareContext(ctx, `INSERT INTO output_uses (model_id, output_id, mtime_ms)
				SELECT ?1, ?2, ?3 WHERE EXISTS (SELECT 1 FROM models WHERE id = ?1)
				ON CONFLICT (model_id, output_id) DO UPDATE SET mtime_ms = excluded.mtime_ms`)
			if err != nil {
				return err
			}
			defer ins.Close()
			for _, u := range puts {
				if _, err := ins.ExecContext(ctx, u.model, u.output, u.mtime); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	o.usesSum = sum
	return nil
}

// Picture is one of a model's own pictures.
type Picture struct {
	ID    int64
	Path  string
	Mtime int64
}

// Pictures answers a model's newest pictures in the output folders, by an
// index, and after them the picture keep (an output's id, 0 for none) where
// it is one of the model's older than those: the one the person chose to
// show the model by stays listed however many come after it.
func (o *Outputs) Pictures(ctx context.Context, model, keep int64) ([]Picture, error) {
	rows, err := o.db.Read().QueryContext(ctx, `SELECT o.id, o.path, u.mtime_ms FROM output_uses u JOIN outputs o ON o.id = u.output_id
		WHERE u.model_id = ? ORDER BY u.mtime_ms DESC, o.id DESC LIMIT ?`, model, Newest)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Picture
	kept := keep == 0
	for rows.Next() {
		var p Picture
		if err := rows.Scan(&p.ID, &p.Path, &p.Mtime); err != nil {
			return nil, err
		}
		kept = kept || p.ID == keep
		out = append(out, p)
	}
	if err := rows.Err(); err != nil || kept {
		return out, err
	}
	var p Picture
	err = o.db.Read().QueryRowContext(ctx, `SELECT o.id, o.path, u.mtime_ms FROM output_uses u JOIN outputs o ON o.id = u.output_id
		WHERE u.model_id = ? AND o.id = ?`, model, keep).Scan(&p.ID, &p.Path, &p.Mtime)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return out, nil
	case err != nil:
		return nil, err
	}
	return append(out, p), nil
}

// Key names a picture to the page as long as it is the same picture: its id
// and modified time.
func (p Picture) Key() string { return fmt.Sprintf("o%d-%d", p.ID, p.Mtime) }

// Open opens one of a model's own pictures, the n-th as Pictures lists them
// with keep, when it is still a plain file inside an output folder and, when
// key isn't "", still the one the page named (a newer picture moves the
// others along).
func (o *Outputs) Open(ctx context.Context, model int64, n int, key string, keep int64) (*os.File, error) {
	pics, err := o.Pictures(ctx, model, keep)
	if err != nil {
		return nil, err
	}
	if n < 0 || n >= len(pics) || (key != "" && pics[n].Key() != key) {
		return nil, fs.ErrNotExist
	}
	p := pics[n].Path
	inside := false
	for _, root := range o.opts.Settings().Pictures.OutputFolders {
		inside = inside || safepath.Within(root, p)
	}
	if !inside {
		return nil, fs.ErrNotExist
	}
	f, err := fsx.OpenRead(p)
	if err != nil {
		return nil, err
	}
	if fi, err := f.Stat(); err != nil || !fsx.Regular(fi.Mode()) {
		f.Close()
		return nil, fs.ErrNotExist
	}
	return f, nil
}

// readWords is what a read of the output folders found, leaving out the
// parts that are none, so it reads as a sentence rather than counters:
// "7 pictures, 2 new or changed, 8 models used".
func readWords(found, changed, used int) string {
	// Pictures in a folder that can't be read now still count, so a read
	// that found none may still leave models used.
	parts := []string{"no pictures"}
	if found > 0 {
		parts[0] = plural(found, "picture")
	}
	if changed > 0 {
		parts = append(parts, thousands(changed)+" new or changed")
	}
	if used > 0 {
		parts = append(parts, plural(used, "model")+" used")
	}
	return strings.Join(parts, ", ")
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return thousands(n) + " " + word + "s"
}
