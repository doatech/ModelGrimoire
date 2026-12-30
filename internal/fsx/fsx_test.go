package fsx

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"
)

// read reads a file as the app does, sharing delete: a held file can be read.
func read(t *testing.T, name string) string {
	t.Helper()
	f, err := OpenRead(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func onlyFiles(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if len(got) != len(want) {
		t.Fatalf("folder holds %v, want %v (no temporary files left)", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("folder holds %v, want %v", got, want)
		}
	}
}

func TestWriteFileAtomicCreatesAndReplaces(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "settings.json")
	if err := WriteFileAtomic(name, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(name, []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := read(t, name); got != "two" {
		t.Fatalf("content = %q", got)
	}
	onlyFiles(t, dir, "settings.json")
}

// A copy that fails part way leaves the file as it was, and no temporary
// file beside it.
func TestCopyAtomicReplacesOrLeavesTheFile(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "grimoire.db")
	if err := CopyAtomic(name, strings.NewReader("the copy"), 0o644); err != nil {
		t.Fatal(err)
	}
	broken := io.MultiReader(strings.NewReader("half"), iotest.ErrReader(errors.New("the drive went")))
	if err := CopyAtomic(name, broken, 0o644); err == nil {
		t.Fatal("a failed read was written")
	}
	if got := read(t, name); got != "the copy" {
		t.Fatalf("content = %q", got)
	}
	onlyFiles(t, dir, "grimoire.db")
}

func TestWriteFileAtomicLeavesOldFileWhenFolderIsGone(t *testing.T) {
	err := WriteFileAtomic(filepath.Join(t.TempDir(), "missing", "x.json"), []byte("x"), 0o644)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("err = %v, want not exist", err)
	}
}

func TestWritePrivateAtomicIntoAMissingFolder(t *testing.T) {
	err := WritePrivateAtomic(filepath.Join(t.TempDir(), "missing", "secrets.dat"), []byte("x"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("err = %v, want not exist", err)
	}
}

func TestWritePrivateAtomic(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "secrets.dat")
	if err := WritePrivateAtomic(name, []byte("s3cret")); err != nil {
		t.Fatal(err)
	}
	if got := read(t, name); got != "s3cret" {
		t.Fatalf("content = %q", got)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if perm := fi.Mode().Perm(); perm != 0o600 {
			t.Fatalf("mode = %o, want 600", perm)
		}
	}
	onlyFiles(t, dir, "secrets.dat")
}

func TestRenameNoReplace(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.part")
	b := filepath.Join(dir, "b.safetensors")
	if err := os.WriteFile(a, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RenameNoReplace(a, b); err != nil {
		t.Fatal(err)
	}
	if got := read(t, b); got != "new" {
		t.Fatalf("content = %q", got)
	}
	if _, err := os.Stat(a); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("source still there: %v", err)
	}
}

func TestRenameNoReplaceRefusesAnExistingTarget(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.part")
	b := filepath.Join(dir, "b.safetensors")
	if err := os.WriteFile(a, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := RenameNoReplace(a, b)
	if !errors.Is(err, fs.ErrExist) {
		t.Fatalf("err = %v, want it to match fs.ErrExist", err)
	}
	if got := read(t, b); got != "keep me" {
		t.Fatalf("target was overwritten: %q", got)
	}
	if got := read(t, a); got != "new" {
		t.Fatalf("source changed: %q", got)
	}
}

// Windows moves a file over another hard link of itself even without
// MOVEFILE_REPLACE_EXISTING; the name is taken all the same.
func TestRenameNoReplaceRefusesAHardLinkOfTheSameFile(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.resume")
	b := filepath.Join(dir, "b.resume")
	if err := os.WriteFile(a, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(a, b); err != nil {
		t.Skipf("no hard links here: %v", err)
	}
	if err := RenameNoReplace(a, b); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("err = %v, want it to match fs.ErrExist", err)
	}
	for _, p := range []string{a, b} {
		if got := read(t, p); got != "{}" {
			t.Fatalf("%s holds %q", p, got)
		}
	}
}

func TestRenameNoReplaceMissingSource(t *testing.T) {
	dir := t.TempDir()
	err := RenameNoReplace(filepath.Join(dir, "nope"), filepath.Join(dir, "b"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("err = %v, want not exist", err)
	}
}

func TestRegularTakesFilesBehindReparsePoints(t *testing.T) {
	for m, want := range map[fs.FileMode]bool{
		0o644: true, fs.ModeIrregular: true, // a OneDrive or compressed file on Windows
		fs.ModeDir: false, fs.ModeSymlink: false, fs.ModeNamedPipe: false, fs.ModeSocket: false,
		fs.ModeDevice: false, fs.ModeDevice | fs.ModeCharDevice: false, fs.ModeDir | fs.ModeIrregular: false,
	} {
		if Regular(m) != want {
			t.Errorf("Regular(%v) = %v", m, !want)
		}
	}
}

func TestOpenReadReads(t *testing.T) {
	name := filepath.Join(t.TempDir(), "model.safetensors")
	if err := os.WriteFile(name, []byte("tensors"), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := OpenRead(name)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(f)
	f.Close()
	if err != nil || string(b) != "tensors" {
		t.Fatalf("%q %v", b, err)
	}
	var pe *os.PathError
	if _, err := OpenRead(name + ".gone"); !errors.Is(err, fs.ErrNotExist) || !errors.As(err, &pe) || pe.Path != name+".gone" {
		t.Fatalf("a missing file: %v", err)
	}
	if info, err := os.Stat(name); err != nil || !Local(info) {
		t.Fatalf("a file here isn't local: %v", err)
	}
}

// A file set aside never goes over one set aside before: the earlier one
// moves on to the next free name, and the newest is the one called .broken.
func TestSetAsideKeepsWhatWasSetAsideBefore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	for _, text := range []string{"first", "second", "third"} {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := SetAside(path); err != nil {
			t.Fatalf("setting %q aside: %v", text, err)
		}
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%q is still at its name: %v", text, err)
		}
	}
	for name, want := range map[string]string{".broken": "third", ".broken-2": "first", ".broken-3": "second"} {
		if b, err := os.ReadFile(path + name); err != nil || string(b) != want {
			t.Errorf("settings.json%s holds %q, %v; want %q", name, b, err, want)
		}
	}
}
