package fsx

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// A model another app has open without letting it be deleted, as ComfyUI
// keeps one it has loaded, can't be held; one it shares can, and then the
// app can't open it the other way meanwhile.
func TestAFileOpenInAnotherAppIsntHeld(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.safetensors")
	os.WriteFile(path, []byte("model"), 0o644)
	open := func(share uint32) windows.Handle {
		t.Helper()
		p, _ := windows.UTF16PtrFromString(path)
		h, err := windows.CreateFile(p, windows.GENERIC_READ, share, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	h := open(windows.FILE_SHARE_READ)
	if _, err := Hold(path); !errors.Is(err, ErrInUse) {
		t.Fatalf("held a file open without sharing delete: %v", err)
	}
	windows.CloseHandle(h)

	held, err := Hold(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	p, _ := windows.UTF16PtrFromString(path)
	if h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0); err == nil {
		windows.CloseHandle(h)
		t.Fatal("another app opened a held file without letting it go")
	}
	f, err := OpenRead(path) // ours, which lets it go
	if err != nil {
		t.Fatalf("a held file can't be read: %v", err)
	}
	f.Close()
}

// A held file another app renamed, with a new file put at its name, is the
// one that goes for good, through its handle; the new file stays.
func TestAHeldFileRemovedIsntTheOneAtItsName(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "m.safetensors")
	aside := filepath.Join(dir, "aside.safetensors")
	os.WriteFile(path, []byte("model"), 0o444)
	h, err := Hold(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, aside); err != nil {
		t.Fatalf("a held file can't be renamed by another app: %v", err)
	}
	os.WriteFile(path, []byte("another"), 0o644)
	if err := h.Remove(); err != nil {
		t.Fatal(err)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	if got := read(t, path); got != "another" {
		t.Fatalf("the file at its name holds %q", got)
	}
	if _, err := os.Lstat(aside); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the held file is still there: %v", err)
	}
}
