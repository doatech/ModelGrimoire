package fsx

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestTrashTakesFilesAwayWithoutDeletingThem(t *testing.T) {
	setTrash(t)
	dir := t.TempDir()
	a := filepath.Join(dir, "model.safetensors")
	b := filepath.Join(dir, "model.safetensors.json")
	os.WriteFile(a, []byte("model"), 0o644)
	os.WriteFile(b, []byte("{}"), 0o644)
	if !HasTrash(dir) {
		t.Fatal("no trash for the test's folder")
	}
	if err := Trash([]string{a, b}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{a, b} {
		if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s is still there: %v", p, err)
		}
	}
	trashed(t, "model.safetensors", "model")
	// Another of the same name goes too.
	os.WriteFile(a, []byte("another"), 0o644)
	if err := Trash([]string{a}); err != nil {
		t.Fatal(err)
	}
	trashed(t, "model.safetensors", "another")
	if err := Trash([]string{filepath.Join(dir, "missing")}); err == nil {
		t.Fatal("a file that isn't there went to the trash")
	}
}

// Held files go to the trash by their names, which is all the Recycle Bin
// takes, and TrashHeld says where each went, to tell the held file from one
// another app put at its name meanwhile, which went in its place. On Windows
// the hold shares delete, which the shell's move takes.
func TestTrashHeldSaysWhetherTheHeldFileWent(t *testing.T) {
	setTrash(t)
	dir := t.TempDir()
	a := filepath.Join(dir, "a.safetensors")
	b := filepath.Join(dir, "b.safetensors")
	os.WriteFile(a, []byte("model"), 0o644)
	os.WriteFile(b, []byte("model"), 0o644)
	ha, err := Hold(a)
	if err != nil {
		t.Fatal(err)
	}
	defer ha.Close()
	hb, err := Hold(b)
	if err != nil {
		t.Fatal(err)
	}
	defer hb.Close()
	os.Remove(b) // another app puts a new file at b's name
	os.WriteFile(b, []byte("another"), 0o644)
	where, err := TrashHeld([]*Held{ha, hb})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{a, b} {
		if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s is still there: %v", p, err)
		}
	}
	if len(where) != 2 || where[0] == "" || !ha.At(where[0]) {
		t.Fatalf("the held file that went isn't where it went: %q", where)
	}
	if where[1] != "" && hb.At(where[1]) {
		t.Fatalf("the file put at a held file's name is taken for it: %q", where)
	}
	trashed(t, "b.safetensors", "another")
}
