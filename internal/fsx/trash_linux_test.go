package fsx

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// setTrash makes the test's trash the home trash, in its own folder on the
// drive the test's files are on.
func setTrash(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
}

// trashed checks a file of that name is in the trash holding data, with the
// note that says where it was.
func trashed(t *testing.T, name, data string) {
	t.Helper()
	trash := filepath.Join(os.Getenv("XDG_DATA_HOME"), "Trash")
	entries, _ := os.ReadDir(filepath.Join(trash, "files"))
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), name) {
			continue
		}
		b, _ := os.ReadFile(filepath.Join(trash, "files", e.Name()))
		info, err := os.ReadFile(filepath.Join(trash, "info", e.Name()+".trashinfo"))
		if string(b) == data && err == nil && strings.Contains(string(info), "/"+name+"\n") && strings.HasPrefix(string(info), "[Trash Info]\nPath=/") {
			return
		}
	}
	t.Fatalf("%s holding %q isn't in the trash", name, data)
}

// A new home has no data folder yet: its trash is still the home trash,
// made by the first delete, never another drive's.
func TestTheHomeTrashBeforeItsFolderIsMade(t *testing.T) {
	data := filepath.Join(t.TempDir(), "local", "share")
	t.Setenv("XDG_DATA_HOME", data)
	dir := t.TempDir()
	if got, _, err := trashDir(dir, false); err != nil || got != filepath.Join(data, "Trash") {
		t.Fatalf("the trash is %s, %v", got, err)
	}
	a := filepath.Join(dir, "model.safetensors")
	os.WriteFile(a, []byte("model"), 0o644)
	if err := Trash([]string{a}); err != nil {
		t.Fatal(err)
	}
	trashed(t, "model.safetensors", "model")
}

// A file left in the trash's files/ without its note doesn't stop a delete:
// the next name is taken.
func TestTheTrashTakesTheNextNameFree(t *testing.T) {
	setTrash(t)
	trash := filepath.Join(os.Getenv("XDG_DATA_HOME"), "Trash")
	os.MkdirAll(filepath.Join(trash, "files"), 0o700)
	os.WriteFile(filepath.Join(trash, "files", "model.safetensors"), []byte("left"), 0o600)
	a := filepath.Join(t.TempDir(), "model.safetensors")
	os.WriteFile(a, []byte("model"), 0o644)
	if err := Trash([]string{a}); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(trash, "files", "model.safetensors.2")); err != nil || string(got) != "model" {
		t.Fatalf("the file in the trash: %q, %v", got, err)
	}
}

// A drive's own trash is used only when it is ours, and names a file from
// the drive's top.
func TestADrivesTrash(t *testing.T) {
	dir := t.TempDir()
	trash := filepath.Join(dir, ".Trash-1000")
	if err := ownTrash(trash); err != nil {
		t.Fatalf("not there yet: %v", err)
	}
	os.Mkdir(filepath.Join(dir, "elsewhere"), 0o700)
	os.Symlink(filepath.Join(dir, "elsewhere"), trash)
	if err := ownTrash(trash); err == nil {
		t.Fatal("a link taken for a trash")
	}
	os.Remove(trash)
	os.WriteFile(trash, nil, 0o600)
	if err := ownTrash(trash); err == nil {
		t.Fatal("a file taken for a trash")
	}
	at := time.Date(2026, 10, 29, 12, 0, 0, 0, time.Local)
	for top, want := range map[string]string{
		"":           "Path=/media/usb/loras/a%20b.safetensors\n",
		"/media/usb": "Path=loras/a%20b.safetensors\n",
	} {
		if info, err := trashInfo("/media/usb/loras/a b.safetensors", top, at); err != nil || !strings.Contains(info, want) || !strings.HasSuffix(info, "DeletionDate=2026-10-29T12:00:00\n") {
			t.Errorf("from %q: %q, %v", top, info, err)
		}
	}
}

// A file in a folder that is a link to another drive (a library folder may
// be one) goes to that drive's trash, at the drive's top, where a file
// manager looks. The walk up the path as written stopped at the link, and
// the file went to a hidden trash made inside the linked folder: restored by
// nothing, emptied by nothing, and not seen by the library's walk.
func TestTrashThroughALinkedFolderGoesToTheDrivesTop(t *testing.T) {
	other := "/dev/shm"
	var a, b unix.Stat_t
	if unix.Stat(other, &a) != nil || unix.Stat(t.TempDir(), &b) != nil || a.Dev == b.Dev {
		t.Skip("needs /dev/shm on another drive than the temp folder")
	}
	setTrash(t) // home trash on the temp folder's drive
	real, err := os.MkdirTemp(other, "grimoire-models-")
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { os.RemoveAll(real) })
	link := filepath.Join(t.TempDir(), "models")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(link, "model.safetensors")
	os.WriteFile(f, []byte("model"), 0o644)
	if err := Trash([]string{f}); err != nil {
		t.Fatal(err)
	}
	uid := strconv.Itoa(os.Getuid())
	want := filepath.Join(other, ".Trash-"+uid)
	t.Cleanup(func() {
		// Only what the test put there, and the folders if that was all:
		// the trash may be someone's.
		os.Remove(filepath.Join(want, "files", "model.safetensors"))
		os.Remove(filepath.Join(want, "info", "model.safetensors.trashinfo"))
		for _, d := range []string{"files", "info", ""} {
			os.Remove(filepath.Join(want, d))
		}
	})
	inside := filepath.Join(real, ".Trash-"+uid, "files", "model.safetensors")
	if _, err := os.Lstat(inside); err == nil {
		t.Fatalf("the file went to %s, a hidden folder inside the linked library folder; the drive's trash is %s", inside, want)
	}
	if _, err := os.Lstat(filepath.Join(want, "files", "model.safetensors")); err != nil {
		t.Fatalf("not in the drive's trash: %v", err)
	}
}
