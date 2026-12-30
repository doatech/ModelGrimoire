package fsx

import (
	"os"
	"path/filepath"
	"testing"
)

func key(t *testing.T, path string) string {
	t.Helper()
	k, err := PathKey(path)
	if err != nil || k == "" {
		t.Fatalf("PathKey(%s) = %q, %v", path, k, err)
	}
	return k
}

func TestAFileKeepsItsKeyThroughARenameAndACopyHasAnother(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.safetensors")
	os.WriteFile(a, []byte("model"), 0o644)
	was := key(t, a)
	f, err := os.Open(a)
	if err != nil {
		t.Fatal(err)
	}
	if k, err := FileKey(f); err != nil || k != was {
		t.Fatalf("FileKey of the open file = %q, %v; want %q", k, err, was)
	}
	f.Close()

	os.Mkdir(filepath.Join(dir, "moved"), 0o755)
	b := filepath.Join(dir, "moved", "b.safetensors")
	if err := os.Rename(a, b); err != nil {
		t.Fatal(err)
	}
	if k := key(t, b); k != was {
		t.Fatalf("renamed: %q, was %q", k, was)
	}
	c := filepath.Join(dir, "c.safetensors")
	os.WriteFile(c, []byte("model"), 0o644)
	if k := key(t, c); k == was {
		t.Fatal("a copy has the original's key")
	}
	if _, err := PathKey(a); err == nil {
		t.Fatal("a key for a file that isn't there")
	}
}

func TestALinkHasTheKeyOfWhatItLeadsTo(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "D", "loras")
	os.MkdirAll(target, 0o755)
	file := filepath.Join(target, "m.safetensors")
	os.WriteFile(file, []byte("model"), 0o644)
	link := filepath.Join(dir, "models-loras")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("can't make a symbolic link here: %v", err) // Windows without the right to
	}
	if key(t, link) != key(t, target) {
		t.Error("a folder through a link has another key")
	}
	if key(t, filepath.Join(link, "m.safetensors")) != key(t, file) {
		t.Error("a file through a linked folder has another key")
	}
	if key(t, link) == key(t, dir) {
		t.Error("two folders share a key")
	}
}
