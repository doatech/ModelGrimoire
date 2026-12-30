package fsx

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func setTrash(*testing.T) {}

// trashed can't look into the Recycle Bin here; the file being gone, with
// Trash saying it went, is what is checked. Putting it back from Explorer is
// checked by hand.
func trashed(*testing.T, string, string) {}

// at makes a file at a path of n characters, in folders of its own, its
// short names spelt out as the shell spells them.
func at(t *testing.T, n int) string {
	t.Helper()
	dir := longForm(t.TempDir())
	if !HasTrash(dir) {
		t.Fatal("no Recycle Bin for the test's folder")
	}
	a := strings.Repeat("a", 100)
	return file(t, filepath.Join(dir, a), n)
}

// file makes model.safetensors at a path of n characters in a folder of its
// own under dir.
func file(t *testing.T, dir string, n int) string {
	t.Helper()
	const name = `\model.safetensors`
	p := filepath.Join(dir, strings.Repeat("b", n-len(dir)-len(name)-1)) + name
	if len(p) != n {
		t.Fatalf("the path is %d characters", len(p))
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("model"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// stayed checks the file is there as it was.
func stayed(t *testing.T, p string) {
	t.Helper()
	if b, err := os.ReadFile(p); err != nil || string(b) != "model" {
		t.Fatalf("the file didn't stay: %q, %v", b, err)
	}
}

// The shell recycles no path of 260 characters or more, though the drive has
// a Recycle Bin: a file at 259 goes there, and one at 260 stays, the error
// saying its path is too long, never that it went or went for good.
func TestAPathTooLongForTheRecycleBinStays(t *testing.T) {
	t.Run("259 characters", func(t *testing.T) {
		p := at(t, 259)
		if TooLongForTrash(p) {
			t.Fatal("measured as too long")
		}
		h, err := Hold(p)
		if err != nil {
			t.Fatal(err)
		}
		defer h.Close()
		where, err := TrashHeld([]*Held{h})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("the file is still there: %v", err)
		}
		if len(where) != 1 || where[0] == "" || !h.At(where[0]) {
			t.Fatalf("the file isn't in the Recycle Bin: %q", where)
		}
	})
	t.Run("260 characters", func(t *testing.T) {
		p := at(t, 260)
		if !TooLongForTrash(p) {
			t.Fatal("not measured as too long")
		}
		h, err := Hold(p)
		if err != nil {
			t.Fatal(err)
		}
		_, heldErr := TrashHeld([]*Held{h})
		h.Close() // the hold lets no one else read it
		for name, err := range map[string]error{"TrashHeld": heldErr, "Trash": Trash([]string{p})} {
			if !errors.Is(err, ErrPathTooLong) || !errors.Is(err, ErrNoTrash) {
				t.Fatalf("%s: %v", name, err)
			}
		}
		stayed(t, p)
	})
}

// A path written with a short name is measured as the shell spells it: one
// of 259 characters so, longer spelt out, stays.
func TestAPathShortOnlyInShortNamesStays(t *testing.T) {
	dir := filepath.Join(longForm(t.TempDir()), strings.Repeat("a", 100))
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	in, _ := windows.UTF16PtrFromString(dir)
	buf := make([]uint16, windows.MAX_PATH)
	n, err := windows.GetShortPathName(in, &buf[0], uint32(len(buf)))
	if short := windows.UTF16ToString(buf[:n]); err != nil || len(short) >= len(dir) {
		t.Skipf("the drive keeps no short names: %q, %v", short, err)
	} else {
		dir = short
	}
	p := file(t, dir, 259)
	if !TooLongForTrash(p) {
		t.Fatal("not measured as too long")
	}
	if err := Trash([]string{p}); !errors.Is(err, ErrPathTooLong) {
		t.Fatalf("Trash: %v", err)
	}
	stayed(t, p)
}
