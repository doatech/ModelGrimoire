package fsx

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Holding lets another app rename a file, or delete it, and put a new one at
// its name: the held file tells it isn't the one there now, as a delete by
// name asks just before it goes, though a new file may get a deleted one's
// inode number. Renamed by the hold itself, it is still its own.
func TestAHeldFileTellsAnotherPutAtItsName(t *testing.T) {
	for _, how := range []string{"renamed aside", "deleted"} {
		t.Run(how, func(t *testing.T) {
			dir := t.TempDir()
			a := filepath.Join(dir, "a.safetensors")
			os.WriteFile(a, []byte("model"), 0o644)
			h, err := Hold(a)
			if err != nil {
				t.Fatal(err)
			}
			defer h.Close()
			if !h.Named() {
				t.Fatal("the held file isn't the one at its name")
			}
			if err := h.Rename(filepath.Join(dir, "b.safetensors")); err != nil || !h.Named() {
				t.Fatalf("renamed by the hold, it isn't the one at its name: %v", err)
			}
			if how == "deleted" {
				err = os.Remove(h.Path())
			} else {
				err = os.Rename(h.Path(), filepath.Join(dir, "aside.safetensors"))
			}
			if err != nil {
				t.Fatal(err)
			}
			if h.Named() {
				t.Fatal("gone from its name, it is still the one there")
			}
			if err := os.WriteFile(h.Path(), []byte("another"), 0o644); err != nil {
				t.Fatal(err)
			}
			if h.Named() || h.At(h.Path()) {
				t.Fatal("another file at its name is taken for it")
			}
		})
	}
}

func TestAHeldFileIsRenamedNeverOverAnotherAndRemoved(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.safetensors")
	taken := filepath.Join(dir, "taken.safetensors")
	os.WriteFile(a, []byte("model"), 0o644)
	os.WriteFile(taken, []byte("another"), 0o644)
	os.Mkdir(filepath.Join(dir, "loras"), 0o755)

	h, err := Hold(a)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Rename(taken); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("renamed over another file: %v", err)
	}
	if got := read(t, taken); got != "another" {
		t.Fatalf("the file there holds %q", got)
	}
	to := filepath.Join(dir, "loras", "b.safetensors")
	if err := h.Rename(to); err != nil {
		t.Fatal(err)
	}
	if h.Path() != to || read(t, to) != "model" {
		t.Fatalf("the file is at %s, holding %q", h.Path(), read(t, to))
	}
	if _, err := os.Lstat(a); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the old name is still there: %v", err)
	}
	if err := h.Remove(); err != nil {
		t.Fatal(err)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(to); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the removed file is still there: %v", err)
	}
	if _, err := Hold(filepath.Join(dir, "missing.safetensors")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("held a file that isn't there: %v", err)
	}
}

func TestSameVolume(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "a"), 0o755)
	os.WriteFile(filepath.Join(dir, "a", "m.safetensors"), []byte("model"), 0o644)
	same, err := SameVolume(filepath.Join(dir, "a", "m.safetensors"), dir)
	if err != nil || !same {
		t.Fatalf("a file and its folder's parent: %v, %v", same, err)
	}
	if _, err := SameVolume(filepath.Join(dir, "missing"), dir); err == nil {
		t.Fatal("a volume for what isn't there")
	}
}

// Replace puts another file in a held file's place in one step, over a
// read-only one too; Remove takes a read-only file; and Keep takes a
// removal back while the file is held, where the system lets it (Windows).
func TestAHeldFileIsReplacedAndRemovedReadOnly(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.safetensors")
	b := filepath.Join(dir, "a.safetensors.linking")
	os.WriteFile(a, []byte("old"), 0o444)
	os.WriteFile(b, []byte("new"), 0o644)
	h, err := Hold(a)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Replace(b); err != nil {
		t.Fatal(err)
	}
	h.Close()
	if got := read(t, a); got != "new" {
		t.Fatalf("the name holds %q", got)
	}
	if _, err := os.Lstat(b); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the file put in its place is still there too: %v", err)
	}

	os.Chmod(a, 0o444)
	if err := Remove(a); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(a); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the read-only file is still there: %v", err)
	}

	c := filepath.Join(dir, "c.safetensors")
	os.WriteFile(c, []byte("kept"), 0o444)
	h, err = Hold(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Remove(); err != nil {
		t.Fatal(err)
	}
	err = h.Keep()
	h.Close()
	_, there := os.Lstat(c)
	if runtime.GOOS == "windows" {
		if err != nil || there != nil {
			t.Fatalf("not kept: %v, %v", err, there)
		}
	} else if !errors.Is(err, errors.ErrUnsupported) || there == nil {
		t.Fatalf("kept, where a removed file goes at once: %v, %v", err, there)
	}
}

// A deferred Close after an explicit one must not close what the system has
// given the held file's number since: another file opened in between.
func TestAHeldFileClosedTwiceLeavesAnotherOpenFile(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.safetensors")
	b := filepath.Join(dir, "b.safetensors")
	os.WriteFile(a, []byte("model"), 0o644)
	os.WriteFile(b, []byte("another"), 0o644)
	h, err := Hold(a)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(b)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := h.Close(); err != nil {
		t.Fatalf("closed again: %v", err)
	}
	got, err := io.ReadAll(f)
	if err != nil || string(got) != "another" {
		t.Fatalf("the file opened between the closes reads %q, %v", got, err)
	}
}
