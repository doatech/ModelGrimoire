package library

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/layout"
	"github.com/doatech/modelgrimoire/internal/safepath"
)

// What the walk takes and skips (docs/spec.md, § 6 "Folders and scanning").
// What a model file is, is layout's to say (layout.ModelExt, layout.ModelSize).
const maxDepth = 16 // folders deeper below their root are left out

// skipped is whether the walk leaves a folder out by its name: hidden ones,
// Python's and Node's own, and Windows' own at a drive's top (a library
// folder may be a drive's root, or hold a folder a drive is mounted at):
// what was sent to the Recycle Bin is no model of the library's.
func skipped(name string) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	for _, own := range []string{"__pycache__", "node_modules", "$RECYCLE.BIN", "System Volume Information"} {
		if strings.EqualFold(name, own) {
			return true
		}
	}
	return false
}

// shardName reads a sharded set's file name: model-00001-of-00003.safetensors.
var shardName = regexp.MustCompile(`(?i)^(.+)-(\d{3,5})-of-(\d{3,5})(\.[a-z0-9]+)$`)

// found is a model the walk found: a file, or a sharded set named by its
// first file.
type found struct {
	rel     string // forward slashes, inside the root: "loras/SDXL/moon.safetensors"
	size    int64  // every shard's together
	mtime   int64  // Unix milliseconds; the newest shard's
	shards  int
	head    int64        // the first file's own size: its header and fingerprint are read from it
	besides []besideFile // the files beside it: its record, other tools', a picture
}

func (f found) dir() string  { return path.Dir("/" + f.rel)[1:] }
func (f found) name() string { return path.Base(f.rel) }

// walked is what walking one root found.
type walked struct {
	root  Root
	files []found
	// read is false when the root itself couldn't be read, as on an unplugged
	// drive: its models are left as they are.
	read bool
	// failed are folders that couldn't be read, and files that couldn't be
	// looked at, lower-cased: their models are left as they are too.
	failed []string
	left   []Leftover // files no model is, before what the library lists is asked
}

// keySet is the folders walked, by file key, shared by the walks of every
// drive so no folder is entered twice through the person's links.
type keySet struct {
	mu   sync.Mutex
	keys map[string]bool
}

// add reports whether key is new.
func (s *keySet) add(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.keys[key] {
		return false
	}
	s.keys[key] = true
	return true
}

// walker walks one root.
type walker struct {
	ctx      context.Context
	roots    []string // every library folder, its links resolved
	seen     *keySet
	hidden   map[string]bool // lower-cased paths inside this root
	giveWay  func() error    // between folders
	progress func(rel string)
	out      walked
	err      error // why the walk stopped early
}

// walk lists the models in root: model files by extension (a .bin from
// 1 MiB), following the person's links and junctions, never entering a
// folder twice, skipping hidden, Python's, Node's and Windows' own folders,
// folders the person hid, and anything deeper than 16 folders. It returns
// early only when giveWay says the job stops.
func walk(ctx context.Context, root Root, roots []string, hidden map[string]bool, seen *keySet, giveWay func() error, progress func(string)) (walked, error) {
	w := &walker{ctx: ctx, roots: roots, seen: seen, hidden: hidden, giveWay: giveWay, progress: progress, out: walked{root: root}}
	w.dir(root.Path, "", 0)
	return w.out, w.err
}

func (w *walker) dir(abs, rel string, depth int) {
	if w.err != nil {
		return
	}
	if w.err = w.giveWay(); w.err != nil {
		return
	}
	w.progress(rel)
	entries, err := os.ReadDir(abs)
	if err != nil {
		if rel != "" {
			w.out.failed = append(w.out.failed, strings.ToLower(rel))
		}
		return
	}
	if rel == "" {
		w.out.read = true
	}
	var files []found
	others := map[string]fs.DirEntry{} // lower-cased: the files beside the models
	// Every model file's name and stem, lower-cased, whether the walk takes
	// it or not (a cloud file, a small .bin): files named after one aren't
	// left over.
	models, stems := map[string]bool{}, map[string]bool{}
	for _, e := range entries {
		name := e.Name()
		full := filepath.Join(abs, name)
		childRel := name
		if rel != "" {
			childRel = rel + "/" + name
		}
		ext := strings.ToLower(filepath.Ext(name))
		var info fs.FileInfo
		if e.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			// A link or junction the person made: followed. One that
			// leads nowhere may lead to an unplugged drive: what was found
			// through it is left as it is, a model file as a folder, and
			// the files named after a model file still are.
			if info, err = os.Stat(full); err != nil {
				w.out.failed = append(w.out.failed, strings.ToLower(childRel))
				if layout.ModelExt(ext) {
					models[strings.ToLower(name)] = true
					stems[strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))] = true
				}
				continue
			}
			// A folder in a library folder is that folder's, whichever walk
			// comes to the link first.
			if info.IsDir() && w.inRoots(full) {
				continue
			}
		}
		if e.IsDir() || info != nil && info.IsDir() {
			if skipped(name) || depth+1 > maxDepth || w.hidden[strings.ToLower(childRel)] {
				continue
			}
			if key, err := fsx.PathKey(full); err == nil && !w.seen.add(key) {
				continue
			}
			w.dir(full, childRel, depth+1)
			continue
		}
		if !layout.ModelExt(ext) {
			others[strings.ToLower(name)] = e
			continue
		}
		models[strings.ToLower(name)] = true
		stems[strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))] = true
		if info == nil {
			// On Windows the listing carries the size and time: no system
			// call here.
			if info, err = e.Info(); err != nil {
				// Gone since the folder was listed, or a disk that won't
				// say: only the first is known to be gone.
				if !errors.Is(err, fs.ErrNotExist) {
					w.out.failed = append(w.out.failed, strings.ToLower(childRel))
				}
				continue
			}
		}
		// A file whose bytes are only in the cloud isn't read: reading it
		// would download it.
		if !fsx.Regular(info.Mode()) || !fsx.Local(info) || !layout.ModelSize(ext, info.Size()) {
			continue
		}
		files = append(files, found{rel: childRel, size: info.Size(), mtime: info.ModTime().UnixMilli(), shards: 1, head: info.Size()})
	}
	files = sets(files)
	for i := range files {
		files[i].besides = besidesOf(files[i].name(), abs, others)
	}
	w.out.files = append(w.out.files, files...)
	for lower, e := range others {
		reason := leftoverIn(lower, models, stems)
		if reason == "" || !fsx.Regular(e.Type()) {
			continue
		}
		if info, err := e.Info(); err == nil {
			w.out.left = append(w.out.left, Leftover{Root: w.out.root.ID, Rel: path.Join(rel, e.Name()), Path: filepath.Join(abs, e.Name()),
				Reason: reason, Size: info.Size(), MTime: info.ModTime().UnixMilli()})
		}
	}
}

// inRoots reports whether the folder a link leads to is in a library folder.
func (w *walker) inRoots(link string) bool {
	target, err := filepath.EvalSymlinks(link)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(w.roots, func(r string) bool { return safepath.Inside(r, target) })
}

// sets makes each sharded set in one folder's files one model, named by its
// first file, with every shard's size and the newest shard's time.
func sets(files []found) []found {
	type part struct {
		n int
		f found
	}
	groups := map[string][]part{}
	var out []found
	for _, f := range files {
		m := shardName.FindStringSubmatch(f.name())
		if m == nil {
			out = append(out, f)
			continue
		}
		n, _ := strconv.Atoi(m[2])
		key := strings.ToLower(m[1] + "\x00" + m[3] + "\x00" + m[4])
		groups[key] = append(groups[key], part{n, f})
	}
	for _, parts := range groups {
		slices.SortFunc(parts, func(a, b part) int { return a.n - b.n })
		set := parts[0].f
		for _, p := range parts[1:] {
			set.size += p.f.size
			set.mtime = max(set.mtime, p.f.mtime)
			set.shards++
		}
		out = append(out, set)
	}
	slices.SortFunc(out, func(a, b found) int { return strings.Compare(a.rel, b.rel) })
	return out
}

// under reports whether rel (lower-cased) is one of the paths, or in one that
// is a folder.
func under(rel string, paths []string) bool {
	for _, p := range paths {
		if rel == p || strings.HasPrefix(rel, p+"/") {
			return true
		}
	}
	return false
}
