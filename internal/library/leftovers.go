package library

// Leftovers (docs/spec.md, § 7 "Leftovers"): files a scan finds that no model
// is. A download's partial files, a move's copies, files named after a model
// that isn't in their folder, and records in the records folder whose model
// isn't anywhere. The scan notes them as it walks, as it lists every folder
// anyway, and hands them to Tend, which keeps the list and knows which partial
// files a download still uses.

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/layout"
	"github.com/doatech/modelgrimoire/internal/sidecar"
)

// Why a file is left over.
const (
	LeftPartial = "partial" // a download's partial or resume file
	LeftBeside  = "beside"  // named after a model that isn't in its folder
	LeftRecord  = "record"  // a record in the records folder whose model isn't in the library
	LeftMoving  = "moving"  // a move's copy no move under way names
)

// Leftover is a file a scan found that no model is.
type Leftover struct {
	Root   string // the library folder it is in; "" for the records folder
	Rel    string // inside it, with forward slashes
	Path   string // absolute
	Reason string // LeftPartial, LeftBeside, LeftRecord or LeftMoving
	Size   int64
	MTime  int64 // Unix milliseconds: when it was last written
}

// Scanned is what a whole scan found that no model is, for Tend.
type Scanned struct {
	Roots []string // the library folders it read: their leftovers are these
	// Unread are folders in them that couldn't be read, and files that
	// couldn't be looked at, lower-cased by root: what was found there before
	// stays as it was.
	Unread map[string][]string
	// Records is the records folder in the settings, "" for none;
	// RecordsRead says it was read, so its leftovers are these.
	Records     string
	RecordsRead bool
	Leftovers   []Leftover
}

// partialName is a download's partial file, its resume file, either kept
// aside (docs/spec.md, § 4 "Resume"), or a resume file half written.
var partialName = regexp.MustCompile(`\.part(\.json|\.stale(-\d+)?|\.corrupt(-\d+)?)?$|^\..+\.part\.json\.tmp-\d+$`)

// leftoverIn says why a file in a folder is left over, by its name
// (lower-cased) and the model files there (their lower-cased names and
// stems, whether the walk takes them or not): "" when it isn't.
func leftoverIn(name string, models, stems map[string]bool) string {
	switch {
	case partialName.MatchString(name):
		return LeftPartial
	case strings.HasSuffix(name, movingSuffix):
		return LeftMoving
	}
	if model, stem, ok := besideOf(name); ok && !(stem && stems[model] || !stem && models[model]) {
		return LeftBeside
	}
	return ""
}

// besideOf says which model a file that sits beside one is named after, by
// its lower-cased name: a record of ours names the model's file name, other
// tools' files and preview pictures its stem. ok is false for a name that may
// be anything: a .json, a picture or a .txt of a stem alone, as a folder's
// config.json is.
func besideOf(name string) (model string, stem, ok bool) {
	if m, found := strings.CutSuffix(name, ".json"); found && layout.ModelExt(filepath.Ext(m)) {
		return m, false, true
	}
	for _, end := range []string{".metadata.json", ".cm-info.json", ".civitai.info"} {
		if s, found := strings.CutSuffix(name, end); found && s != "" {
			return s, true, true
		}
	}
	for _, ext := range pictureExts {
		if s, found := strings.CutSuffix(name, ".preview"+ext); found && s != "" {
			return s, true, true
		}
	}
	return "", false, false
}

// leftovers are what a finished scan found that no model is: what the walks
// noted, less files named after a model the library lists (present or
// missing) and copies a move under way names, and the records in the records
// folder whose model isn't in the library.
func (l *Library) leftovers(ctx context.Context, roots []Root, models []*known, results []walked) (Scanned, error) {
	s := Scanned{Unread: map[string][]string{}, Records: l.records()}
	listed := map[string]bool{} // root, lower-cased folder and name; and its stem
	for _, m := range models {
		dir, name := path.Split(strings.ToLower(m.rel))
		listed[m.root+"\x00"+dir+"\x00"+name] = true
		listed[m.root+"\x00"+dir+"\x00\x00"+strings.TrimSuffix(name, path.Ext(name))] = true
	}
	moving, err := l.journalled(ctx)
	if err != nil {
		return Scanned{}, err
	}
	for _, w := range results {
		if !w.read {
			continue
		}
		s.Roots = append(s.Roots, w.root.ID)
		if len(w.failed) > 0 {
			s.Unread[w.root.ID] = w.failed
		}
		for _, lf := range w.left {
			switch lf.Reason {
			case LeftBeside:
				dir, name := path.Split(strings.ToLower(lf.Rel))
				model, stem, _ := besideOf(name)
				key := w.root.ID + "\x00" + dir + "\x00" + model
				if stem {
					key = w.root.ID + "\x00" + dir + "\x00\x00" + model
				}
				if listed[key] {
					continue // a missing model's: Missing shows it
				}
			case LeftMoving:
				if moving[strings.ToLower(lf.Path)] {
					continue
				}
			}
			s.Leftovers = append(s.Leftovers, lf)
		}
	}
	if s.Records != "" {
		found, read := l.recordLeftovers(roots, models, results, s.Records)
		s.RecordsRead = read
		s.Leftovers = append(s.Leftovers, found...)
	}
	return s, nil
}

// journalled are the copies the moves under way make, lower-cased: their
// <name>.moving files.
func (l *Library) journalled(ctx context.Context) (map[string]bool, error) {
	rows, err := l.db.Read().QueryContext(ctx, `SELECT plan FROM moves`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var p plan
		if json.Unmarshal([]byte(raw), &p) != nil {
			continue
		}
		for _, f := range p.Files {
			out[strings.ToLower(f.To+movingSuffix)] = true
		}
	}
	return out, rows.Err()
}

// recordLeftovers walks the records folder for our records whose model isn't
// in the library: no library folder lists a model, present or missing, where
// the record mirrors one, nor has a file there. Any library folder counts,
// whichever the record's place names: the records stay where they are when
// the main folder changes or a folder is renamed. Records of files outside
// the library (@outside) can't be told from ones of files still there, and
// are left alone. read is false when the folder couldn't be read.
func (l *Library) recordLeftovers(roots []Root, models []*known, results []walked, mirror string) (out []Leftover, read bool) {
	held := map[string]bool{} // lower-cased paths inside any library folder
	for _, m := range models {
		held[strings.ToLower(m.rel)] = true
	}
	for _, w := range results {
		for _, f := range w.files {
			held[strings.ToLower(f.rel)] = true
		}
	}
	if fi, err := os.Stat(mirror); err != nil || !fi.IsDir() {
		return nil, false
	}
	read = true
	filepath.WalkDir(mirror, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == mirror {
				read = false
			}
			return nil
		}
		rel, rerr := filepath.Rel(mirror, p)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == "@outside" || strings.Count(rel, "/") > maxDepth+2 {
				return fs.SkipDir
			}
			return nil
		}
		model, ok := mirrored(rel)
		if !ok || held[strings.ToLower(model)] || !fsx.Regular(d.Type()) {
			return nil
		}
		for _, r := range roots {
			if _, err := os.Lstat(filepath.Join(r.Path, filepath.FromSlash(model))); err == nil {
				return nil
			}
		}
		if _, err := sidecar.ReadRecord(p); err != nil {
			return nil // not ours, or can't be read: left alone
		}
		if info, err := d.Info(); err == nil {
			out = append(out, Leftover{Rel: rel, Path: p, Reason: LeftRecord, Size: info.Size(), MTime: info.ModTime().UnixMilli()})
		}
		return nil
	})
	return out, read
}

// mirrored is the path inside a library folder of the model a record in the
// records folder (rel, inside it) is for: the main folder's tree is at the
// top, another library folder's under @roots/<label>/.
func mirrored(rel string) (string, bool) {
	model, ok := strings.CutSuffix(rel, ".json")
	if !ok || !layout.ModelExt(strings.ToLower(path.Ext(model))) {
		return "", false
	}
	if rest, ok := strings.CutPrefix(model, "@roots/"); ok {
		_, model, ok = strings.Cut(rest, "/")
		if !ok {
			return "", false
		}
	}
	return model, model != ""
}

// Listed is what one plan of leftovers, or one run of its steps, has read of
// the folders they are in, each folder once however many of its files are
// asked about: the models in it, by name and by stem, lower-cased. A reading
// is used only while the folder looks as it did when it was read (its time,
// which the file system moves when a name comes or goes, and its size): one
// that changed is read again. The folder is looked at as its path leads to
// it, through a link or a junction: a link's own time never moves. A nil one
// keeps nothing: each folder is read each time.
type Listed map[string]*listedModels

type listedModels struct {
	names, stems map[string]bool
	at           fs.FileInfo // the folder as a look had it just before it was read; nil: it couldn't be looked at
}

// asRead reports whether the folder at dir looks as it did when it was read.
func (in *listedModels) asRead(dir string) bool {
	now, err := os.Stat(dir)
	return err == nil && in.at != nil && os.SameFile(in.at, now) && now.ModTime().Equal(in.at.ModTime()) && now.Size() == in.at.Size()
}

// Taking is called just before the caller itself takes the file at path, no
// model, out of its folder, and answers what to call once it has. The
// folder's time moves for that, and what was read of its models holds as it
// did: but only a reading that held until the file went. One the folder had
// already moved past is dropped here, whatever kind of file is taken, so the
// next to ask reads the folder again. A change another made between the look
// here and the one in took isn't told from the caller's own.
func (ls Listed) Taking(path string) (took func()) {
	dir := filepath.Dir(path)
	in, ok := ls[dir]
	if !ok {
		return func() {}
	}
	if !in.asRead(dir) {
		delete(ls, dir)
		return func() {}
	}
	return func() { in.at, _ = os.Stat(dir) }
}

// models are the models in a folder; fresh says it was read just now, not
// earlier for another file.
func (ls Listed) models(dir string) (in *listedModels, fresh bool) {
	if in, ok := ls[dir]; ok && in.asRead(dir) {
		return in, false
	}
	in = &listedModels{names: map[string]bool{}, stems: map[string]bool{}}
	// Looked at before it is read: a name that comes while it is read moves
	// its time past this.
	in.at, _ = os.Stat(dir)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		n := strings.ToLower(e.Name())
		if ext := filepath.Ext(n); layout.ModelExt(ext) {
			in.names[n], in.stems[strings.TrimSuffix(n, ext)] = true, true
		}
	}
	if ls != nil {
		ls[dir] = in
	}
	return in, true
}

// modelNames are the names a model the file named base sits beside would
// usually have: the model's name or stem as lower-cased, and as the file
// spells it, with each extension a model has for a stem.
func modelNames(base, model string, stem bool) []string {
	spelled := []string{model}
	if len(base) >= len(model) && base[:len(model)] != model && strings.ToLower(base[:len(model)]) == model {
		spelled = append(spelled, base[:len(model)])
	}
	if !stem {
		return spelled
	}
	var out []string
	for _, s := range spelled {
		for _, ext := range layout.ModelExts() {
			out = append(out, s+ext)
		}
	}
	return out
}

// StillLeftover says why a file a scan found left over isn't one now, ""
// when it still is: a model it is named after is in its folder now, a move
// under way makes it, or a model is where its record mirrors one. Whether a
// download uses a partial file is Tend's to ask the queue. seen keeps the
// folders read, for one plan or one run and no longer, each for as long as
// the folder looks as it did then: against a folder read earlier, the names
// the model would usually have are looked for on disk too, as a file system
// may keep a folder's time too coarsely to tell a model that came since.
func (l *Library) StillLeftover(ctx context.Context, lf Leftover, seen Listed) (string, error) {
	switch lf.Reason {
	case LeftBeside:
		base := filepath.Base(lf.Path)
		model, stem, ok := besideOf(strings.ToLower(base))
		if !ok {
			return "it isn't named after a model", nil
		}
		const there = "a model it is named after is in its folder"
		in, fresh := seen.models(filepath.Dir(lf.Path))
		if stem && in.stems[model] || !stem && in.names[model] {
			return there, nil
		}
		if !fresh {
			for _, name := range modelNames(base, model, stem) {
				if _, err := os.Lstat(filepath.Join(filepath.Dir(lf.Path), name)); err == nil {
					return there, nil
				}
			}
		}
		// A model listed there, missing or not: its paths, whatever their case.
		dir := path.Dir("/" + lf.Rel)[1:]
		var rels []string
		if stem {
			for _, ext := range layout.ModelExts() {
				rels = append(rels, path.Join(dir, model+ext))
			}
		} else {
			rels = append(rels, path.Join(dir, model))
		}
		names, _ := json.Marshal(rels)
		var listed bool
		if err := l.db.Read().QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM models WHERE root_id = ?
			AND rel_path IN (SELECT value FROM json_each(?)))`, lf.Root, string(names)).Scan(&listed); err != nil {
			return "", err
		}
		if listed {
			return "a model it is named after is listed in its folder", nil
		}
	case LeftMoving:
		moving, err := l.journalled(ctx)
		if err != nil {
			return "", err
		}
		if moving[strings.ToLower(lf.Path)] {
			return "a move in progress is writing it", nil
		}
	case LeftRecord:
		model, ok := mirrored(lf.Rel)
		if !ok {
			return "it isn't a record of a model", nil
		}
		var n int
		if err := l.db.Read().QueryRowContext(ctx, `SELECT count(*) FROM models WHERE rel_path = ?`, model).Scan(&n); err != nil {
			return "", err
		}
		if n > 0 {
			return "the model it was kept for is there", nil
		}
		roots, err := l.Roots(ctx)
		if err != nil {
			return "", err
		}
		for _, r := range roots {
			if _, err := os.Lstat(filepath.Join(r.Path, filepath.FromSlash(model))); err == nil {
				return "the model it was kept for is there", nil
			}
		}
	}
	return "", nil
}

// HasTrash reports whether files in a folder go to the Recycle Bin.
func (l *Library) HasTrash(dir string) bool {
	if l.hasTrash != nil {
		return l.hasTrash(dir)
	}
	return fsx.HasTrash(dir)
}

// TrashFiles sends leftovers to the Recycle Bin as a delete does, never for
// good: none goes while another app has one open or one is at a path too long
// for it, and each is checked gone after. Each goes only as it is given, of
// its size and time, looked at once it is held: one written since stays, and
// so do they all.
// It answers why they stayed, "" when they went; a file gone already is
// passed over.
func (l *Library) TrashFiles(files []Leftover) string {
	doomed := make([]doomedFile, len(files))
	for i, f := range files {
		doomed[i] = doomedFile{path: f.Path, size: f.Size, mtime: f.MTime, previewed: true, listed: true, trash: true}
	}
	why, _ := l.discard(doomed, nil, false)
	if why == changedWhy {
		why = "it changed since the plan was made"
	}
	return why
}
