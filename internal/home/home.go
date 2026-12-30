// Package home decides where settings, the database, caches and logs live.
package home

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/version"
)

// database is the file that marks a data folder: the app's database
// (docs/architecture.md, "Storage"), which every start that got as far as the
// library leaves there.
const database = "grimoire.db"

// Dir returns the data folder. An explicit folder wins. A built exe keeps its
// data beside itself when it can write there, so the portable zip stays
// self-contained; otherwise the data goes to the person's own data folder.
// A release started from a temp folder (straight from its zip, or unpacked
// under /tmp) uses the person's own data folder too: what is kept in a temp
// folder is cleaned away. Only when its working folder already holds the
// person's database does it stay there, with the library a build before kept.
// `go run` (whose binary sits in a temp folder or in Go's build cache) uses
// the working folder.
func Dir(explicit string) (string, error) {
	if explicit != "" {
		return filepath.Abs(explicit)
	}
	exe, err := os.Executable()
	if err != nil {
		return os.Getwd()
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return os.Getwd()
	}
	return dirFor(filepath.Dir(exe), !strings.Contains(version.Version, "-dev"))
}

// dirFor is the data folder of an exe in dir, a release's or not.
func dirFor(dir string, release bool) (string, error) {
	switch {
	case !release && (isTemp(dir) || goRuns(dir)):
		return os.Getwd()
	case !isTemp(dir) && writable(dir):
		return dir, nil
	}
	// Earlier builds keep the data of an exe in a temp folder in its working
	// folder. A library there stays in use: a build that went elsewhere would
	// start empty, and one an update's swap started would never write the
	// report the old exe waits for, which is in that folder
	// (selfupdate.Started).
	if isTemp(dir) {
		if wd, err := os.Getwd(); err == nil && holdsData(wd) {
			return wd, nil
		}
	}
	local, err := dataHome()
	if err != nil {
		if isTemp(dir) {
			return os.Getwd()
		}
		return dir, nil
	}
	return local, nil
}

// holdsData says whether dir is a data folder of the person's in use: it
// holds the database, a plain file that is theirs. A working folder may be
// one every user writes to (/tmp), so a file of that name another user left
// there, or a link, a pipe or a folder, picks nothing.
func holdsData(dir string) bool {
	fi, err := os.Lstat(filepath.Join(dir, database))
	return err == nil && fsx.Regular(fi.Mode()) && mine(fi)
}

// goRuns says whether dir is where `go run` keeps a binary it built before:
// a folder named <hash>-d in Go's build cache.
func goRuns(dir string) bool {
	return strings.HasSuffix(filepath.Base(dir), "-d") && filepath.Base(filepath.Dir(filepath.Dir(dir))) == "go-build"
}

// dataHome is the person's own data folder for the app: under
// %LOCALAPPDATA% on Windows, and elsewhere under $XDG_DATA_HOME, else
// ~/.local/share, as the freedesktop layout has it.
func dataHome() (string, error) {
	if runtime.GOOS == "windows" {
		local, err := os.UserCacheDir()
		return filepath.Join(local, "Model Grimoire"), err
	}
	if d := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(d) {
		return filepath.Join(d, "model-grimoire"), nil
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, ".local", "share", "model-grimoire"), nil
}

func writable(dir string) bool {
	f, err := os.CreateTemp(dir, ".write-probe-*")
	if err != nil {
		return false
	}
	name := f.Name()
	f.Close()
	os.Remove(name)
	return true
}

func isTemp(dir string) bool {
	tmp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		return false
	}
	// Both sides in the same form: on Windows this also expands 8.3 short
	// names such as RUNNER~1, which TEMP often holds.
	if d, err := filepath.EvalSymlinks(dir); err == nil {
		dir = d
	}
	rel, err := filepath.Rel(tmp, dir)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
