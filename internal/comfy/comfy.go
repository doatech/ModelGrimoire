// Package comfy knows the apps whose models a library lives beside: it finds
// ComfyUI, Forge, A1111 and Stability Matrix installs on this PC (docs/spec.md,
// § 9), and reads the extra_model_paths.yaml files that tell ComfyUI where
// else to look: their folders are offered too, and they say which library
// folders ComfyUI reads.
//
// Finding never walks the disk. It reads ComfyUI Desktop's and Stability
// Matrix's settings, lists the top level of a few folders and of the fixed
// drives, and looks at most two folders deep into each install's models folder.
// What it reads is other apps' files: their size is capped, and a path in them
// is used only when it is absolute, or stays inside its folder when relative.
package comfy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/layout"
	"github.com/doatech/modelgrimoire/internal/safepath"
)

// Install is an app's models folder found on this PC, offered as a library
// folder.
type Install struct {
	ID     string         `json:"id"`             // names it to the API, which never takes a path
	Name   string         `json:"name"`           // for people: "ComfyUI portable", "Forge (Stability Matrix)", an extra paths file's section
	Path   string         `json:"path"`           // its models folder; for showing only
	Layout layout.Profile `json:"layout"`         // read from the folder names, else what the app uses
	Models int            `json:"models"`         // model files seen in a shallow look
	Size   int64          `json:"size"`           // their bytes
	File   string         `json:"file,omitempty"` // for a folder an extra paths file names, not an install: that file's name
}

// Places are where to look.
type Places struct {
	Config  string   // the per-user settings folder (%APPDATA%) holding ComfyUI Desktop's and Stability Matrix's
	Folders []string // their top level only: home, Desktop, Downloads, Documents, the fixed drives' roots
}

// Finder finds installs.
type Finder struct {
	places func() Places
	log    *slog.Logger
	// reads is a test's: told each file of another app's that is about to be
	// opened and each models folder about to be looked at, before it is.
	reads func(path string)
}

func (f *Finder) reading(path string) {
	if f.reads != nil {
		f.reads(path)
	}
}

// New returns a finder that asks places where to look each time, so a drive
// plugged in since is seen. A nil places means DefaultPlaces.
func New(places func() Places, log *slog.Logger) *Finder {
	if places == nil {
		places = DefaultPlaces
	}
	return &Finder{places: places, log: log.With("component", "comfy")}
}

// The most we read of another app's settings file.
const (
	maxDesktopConfig = 1 << 20
	maxMatrixConfig  = 8 << 20
)

// Installs finds the installs on this PC, each models folder once, in the
// order: ComfyUI Desktop, Stability Matrix's models, folders by name, then the
// folders ComfyUI's extra paths files name.
func (f *Finder) Installs(ctx context.Context) []Install {
	found, _ := f.find(ctx)
	return found
}

// Reading is what ComfyUI reads on this PC: its installs' models folders and
// the folders its extra paths files name.
type Reading struct {
	models []string
	named  []string
	// Files are where a section can be pasted: each ComfyUI install's
	// extra_model_paths.yaml (beside main.py) and ComfyUI Desktop's
	// extra_models_config.yaml, whether or not they exist yet.
	Files []string
}

// Reading reads what ComfyUI reads now.
func (f *Finder) Reading(ctx context.Context) Reading {
	_, rd := f.find(ctx)
	return rd
}

// Reads reports whether ComfyUI reads models in folder: it is an install's
// models folder, or holds a folder an extra paths file names.
func (r Reading) Reads(folder string) bool {
	for _, m := range r.models {
		if sameFolder(m, folder) {
			return true
		}
	}
	for _, n := range r.named {
		if safepath.Inside(folder, n) {
			return true
		}
	}
	return false
}

// Workflows is where ComfyUI keeps its workflows when folder is one of its
// installs' models folders: user/default/workflows beside it (spec § 9).
func (r Reading) Workflows(folder string) (string, bool) {
	for _, m := range r.models {
		if sameFolder(m, folder) {
			return filepath.Join(filepath.Dir(m), "user", "default", "workflows"), true
		}
	}
	return "", false
}

// extraFile is an extra paths file to read, and whether a section can be
// pasted into it.
type extraFile struct {
	path  string
	paste bool
}

func (f *Finder) find(ctx context.Context) ([]Install, Reading) {
	pl := f.places()
	found := []Install{}
	var rd Reading
	var files []extraFile
	addFile := func(name string, paste bool) {
		for _, x := range files {
			if sameFolder(x.path, name) {
				return
			}
		}
		files = append(files, extraFile{name, paste})
		if paste {
			rd.Files = append(rd.Files, name)
		}
	}
	// add offers models as name; comfyApp says it is a ComfyUI install, whose
	// models ComfyUI reads and whose extra_model_paths.yaml is beside main.py.
	// It reports whether models is offered, now or before.
	add := func(name, models string, fallback layout.Profile, comfyApp bool) bool {
		f.reading(models)
		if comfyApp {
			rd.models = append(rd.models, models)
			if dir := filepath.Dir(models); isFile(filepath.Join(dir, "main.py")) {
				addFile(filepath.Join(dir, "extra_model_paths.yaml"), true)
			}
		}
		for _, in := range found {
			if sameFolder(in.Path, models) {
				return true
			}
		}
		in, ok := look(name, models, fallback)
		if ok {
			found = append(found, in)
		}
		return ok
	}

	if pl.Config != "" {
		var desktop struct {
			BasePath string `json:"basePath"`
		}
		if f.readJSON(filepath.Join(pl.Config, "ComfyUI", "config.json"), maxDesktopConfig, &desktop) && filepath.IsAbs(desktop.BasePath) {
			if !onShare(desktop.BasePath) {
				add("ComfyUI Desktop", filepath.Join(desktop.BasePath, "models"), layout.ComfyUI, true)
			}
			// Desktop hands ComfyUI this file at start.
			addFile(filepath.Join(pl.Config, "ComfyUI", "extra_models_config.yaml"), true)
		}
		var matrix struct {
			LibraryPath string `json:"LibraryPath"`
		}
		if f.readJSON(filepath.Join(pl.Config, "StabilityMatrix", "library.json"), maxDesktopConfig, &matrix) && filepath.IsAbs(matrix.LibraryPath) && !onShare(matrix.LibraryPath) {
			f.matrixLibrary(filepath.Clean(matrix.LibraryPath), add, addFile)
		}
	}

	for _, dir := range pl.Folders {
		if ctx.Err() != nil {
			break
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name, p := e.Name(), filepath.Join(dir, e.Name())
			if !isDir(p, e) {
				continue
			}
			switch {
			case strings.EqualFold(name, "ComfyUI_windows_portable"):
				add("ComfyUI portable", filepath.Join(p, "ComfyUI", "models"), layout.ComfyUI, true)
			case strings.EqualFold(name, "ComfyUI"):
				add("ComfyUI", filepath.Join(p, "models"), layout.ComfyUI, true)
			case strings.EqualFold(name, "stable-diffusion-webui-forge"):
				add("Forge", filepath.Join(p, "models"), layout.Forge, false)
			case strings.EqualFold(name, "stable-diffusion-webui"):
				add("A1111", filepath.Join(p, "models"), layout.Forge, false)
			case len(name) > len("webui_forge_") && strings.EqualFold(name[:len("webui_forge_")], "webui_forge_"):
				add("Forge", filepath.Join(p, "webui", "models"), layout.Forge, false) // the one-click package
			case strings.EqualFold(name, "StabilityMatrix"):
				// Portable, its library is Data beside the app.
				if !f.matrixLibrary(filepath.Join(p, "Data"), add, addFile) {
					f.matrixLibrary(p, add, addFile)
				}
			}
		}
	}

	for _, x := range files {
		if ctx.Err() != nil {
			break
		}
		named := f.readExtra(x.path)
		for _, n := range named {
			if !notModels[n.Key] {
				rd.named = append(rd.named, n.Path)
			}
		}
		// In each section the folder holding most of its kind folders first,
		// then any other neither inside nor around one offered.
		for _, sec := range offered(named) {
			var taken []string
			for _, p := range sec {
				if slices.ContainsFunc(taken, func(t string) bool { return safepath.Inside(t, p.Path) || safepath.Inside(p.Path, t) }) {
					continue
				}
				n := len(found)
				if add(p.Section, p.Path, layout.ComfyUI, false) {
					taken = append(taken, p.Path)
					if len(found) > n {
						found[n].File = filepath.Base(x.path)
					}
				}
			}
		}
	}
	return found, rd
}

// readExtra reads an extra paths file and the folders it names. A missing
// file names none; one that can't be read is skipped with a log line.
func (f *Finder) readExtra(name string) []extraFolderPath {
	b, ok := f.readFile(name, maxExtraPaths)
	if !ok {
		return nil
	}
	secs, err := parseExtraPaths(b)
	if err != nil {
		f.log.Info("skipped ComfyUI's extra model paths: it can't be read", "file", name, "err", err)
		return nil
	}
	named, dropped := resolveExtra(filepath.Dir(name), secs, systemEnv())
	for _, d := range dropped {
		f.log.Info("skipped an extra model path that leaves its file's folder or is on a network share", "file", name, "path", d)
	}
	return named
}

// notModels are keys that name no models: ComfyUI's custom nodes, and
// Desktop's folder for downloads, which holds the kind folders others name.
var notModels = map[string]bool{"custom_nodes": true, "download_model_base": true}

// offered is the folders each of a file's sections may offer: the folders
// its kind folders are in, the one holding most first (base_path/models holds
// the a111 example's Stable-diffusion and Lora; base_path only its
// embeddings).
func offered(named []extraFolderPath) [][]extraFolderPath {
	var out [][]extraFolderPath
	for i := 0; i < len(named); {
		sec := named[i].Section
		var parents []extraFolderPath
		var counts []int
		at := map[string]int{}
		for ; i < len(named) && named[i].Section == sec; i++ {
			if notModels[named[i].Key] {
				continue
			}
			p := filepath.Dir(named[i].Path)
			j, ok := at[safepath.Fold(p)]
			if !ok {
				j = len(parents)
				at[safepath.Fold(p)] = j
				parents = append(parents, extraFolderPath{Section: sec, Path: p})
				counts = append(counts, 0)
			}
			counts[j]++
		}
		order := make([]int, len(parents))
		for k := range order {
			order[k] = k
		}
		slices.SortStableFunc(order, func(a, b int) int { return counts[b] - counts[a] })
		cands := make([]extraFolderPath, len(order))
		for k, o := range order {
			cands[k] = parents[o]
		}
		out = append(out, cands)
	}
	return out
}

// Install finds the install with id as Installs finds it now, so the person
// can tick one and the app add it without the page ever sending a path.
func (f *Finder) Install(ctx context.Context, id string) (Install, bool) {
	for _, in := range f.Installs(ctx) {
		if in.ID == id {
			return in, true
		}
	}
	return Install{}, false
}

// installID names an install by its models folder: "i" and 12 hex. The same
// folder in another case has the same id, as folders compare without case.
func installID(models string) string {
	sum := sha256.Sum256([]byte(safepath.Fold(models)))
	return "i" + hex.EncodeToString(sum[:6])
}

// matrixLibrary adds a Stability Matrix library's models: its shared Models
// folder, which its packages link to or are set up to read, and the packages
// set to keep their own. It reports whether lib is one.
// A ComfyUI package's extra_model_paths.yaml, which Stability Matrix writes
// to point it at the shared folder, is read but not offered for pasting:
// Stability Matrix writes it again.
func (f *Finder) matrixLibrary(lib string, add func(name, models string, fallback layout.Profile, comfyApp bool) bool, addFile func(name string, paste bool)) bool {
	var settings struct {
		ModelDirectoryOverride string // the shared folder, when it isn't lib's Models
		InstalledPackages      []struct {
			DisplayName string
			PackageName string
			LibraryPath string // relative to lib: Packages\ComfyUI
			// Symlink, Configuration or None; unset is the package's
			// default, which shares but for trainers that have no models.
			PreferredSharedFolderMethod string
		}
	}
	if !f.readJSON(filepath.Join(lib, "settings.json"), maxMatrixConfig, &settings) {
		return false
	}
	shared := filepath.Join(lib, "Models")
	if o := settings.ModelDirectoryOverride; filepath.IsAbs(o) {
		shared = filepath.Clean(o)
	}
	if !onShare(shared) {
		add("Stability Matrix", shared, layout.Forge, false) // its folder names are A1111's: StableDiffusion, Lora, ESRGAN
	}
	for _, p := range settings.InstalledPackages {
		rel := filepath.FromSlash(strings.ReplaceAll(p.LibraryPath, `\`, "/"))
		if rel == "" || filepath.IsAbs(rel) {
			continue
		}
		dir := filepath.Join(lib, rel)
		if !safepath.Within(lib, dir) || filepath.Clean(dir) == filepath.Clean(lib) {
			continue
		}
		comfyApp := strings.Contains(strings.ToLower(p.PackageName), "comfy")
		if comfyApp {
			addFile(filepath.Join(dir, "extra_model_paths.yaml"), false)
		}
		if !strings.EqualFold(p.PreferredSharedFolderMethod, "None") {
			continue
		}
		name := p.DisplayName
		if name == "" {
			name = p.PackageName
		}
		fallback := layout.Forge
		if comfyApp {
			fallback = layout.ComfyUI
		}
		add(name+" (Stability Matrix)", filepath.Join(dir, "models"), fallback, comfyApp)
	}
	return true
}

// readJSON reads another app's JSON file of at most limit bytes into v. A
// missing file is quietly false; anything else wrong is logged, then false.
func (f *Finder) readJSON(name string, limit int64, v any) bool {
	b, ok := f.readFile(name, limit)
	if !ok {
		return false
	}
	if err := json.Unmarshal(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), v); err != nil { // .NET may write a BOM
		f.log.Debug("reading another app's settings", "file", name, "err", err)
		return false
	}
	return true
}

// readFile reads another app's file of at most limit bytes. A missing file is
// quietly false; anything else wrong is logged, then false.
func (f *Finder) readFile(name string, limit int64) ([]byte, bool) {
	f.reading(name)
	file, err := fsx.OpenRead(name)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			f.log.Info("skipped another app's settings: it can't be opened", "file", name, "err", err)
		}
		return nil, false
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = errors.New("too large")
	}
	if err != nil {
		f.log.Info("skipped another app's settings: it can't be read", "file", name, "err", err)
		return nil, false
	}
	return b, true
}

// look checks that models is a models folder (it holds a kind folder of either
// layout) and takes a shallow count of what is in it: files in each of its
// folders and one level below, where a base-model folder would be.
func look(name, models string, fallback layout.Profile) (Install, bool) {
	entries, err := os.ReadDir(models)
	if err != nil {
		return Install{}, false
	}
	in := Install{ID: installID(models), Name: name, Path: models}
	var dirs []string
	for _, e := range entries {
		if p := filepath.Join(models, e.Name()); !hidden(e.Name()) && isDir(p, e) {
			dirs = append(dirs, e.Name())
		}
	}
	profile, known := layout.Detect(dirs)
	if !known {
		return Install{}, false
	}
	in.Layout = profile
	if in.Layout == "" {
		in.Layout = fallback
	}
	for _, d := range dirs {
		sub := count(filepath.Join(models, d), &in)
		for _, s := range sub {
			count(filepath.Join(models, d, s), &in)
		}
	}
	return in, true
}

// Peek is a first look at a folder the person chose, before it is added as
// a library folder: the layout its folders follow ("" when they name no kind
// or lean neither way) and the model files in it, counted as an install's
// are, in it and two folders deep.
type Peek struct {
	Layout layout.Profile `json:"layout"`
	Models int            `json:"models"`
	Size   int64          `json:"size"`
}

// PeekAt takes a first look at dir. It reads at most three levels of
// folders, never the files' contents.
func PeekAt(dir string) Peek {
	var in Install
	var dirs []string
	for _, d := range count(dir, &in) {
		if !hidden(d) {
			dirs = append(dirs, d)
		}
	}
	profile, _ := layout.Detect(dirs)
	for _, d := range dirs {
		for _, s := range count(filepath.Join(dir, d), &in) {
			count(filepath.Join(dir, d, s), &in)
		}
	}
	return Peek{Layout: profile, Models: in.Models, Size: in.Size}
}

// count adds the model files directly in dir to in, and returns the folders
// beside them.
func count(dir string, in *Install) (folders []string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	for _, e := range entries {
		if hidden(e.Name()) {
			continue
		}
		p := filepath.Join(dir, e.Name())
		fi, err := info(p, e)
		if err != nil {
			continue
		}
		if fi.IsDir() {
			folders = append(folders, e.Name())
		} else if layout.ModelFile(e.Name(), fi.Size()) {
			in.Models++
			in.Size += fi.Size()
		}
	}
	return folders
}

func hidden(name string) bool { return strings.HasPrefix(name, ".") }

// info is what e names, following a link: Stability Matrix and many people
// link model folders and files to another drive. Go reports a Windows
// junction as irregular, a symbolic link as a link.
func info(p string, e fs.DirEntry) (fs.FileInfo, error) {
	if e.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		return os.Stat(p)
	}
	return e.Info()
}

func isFile(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

// sameFolder reports whether a and b are one folder, ignoring case.
func sameFolder(a, b string) bool { return strings.EqualFold(filepath.Clean(a), filepath.Clean(b)) }

func isDir(p string, e fs.DirEntry) bool {
	if e.IsDir() {
		return true
	}
	fi, err := info(p, e)
	return err == nil && fi.IsDir()
}
