package fsx

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestAllocateTakesNoSpace(t *testing.T) {
	name := filepath.Join(t.TempDir(), "big.part")
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	const size = 10 << 30
	sparse, err := Allocate(f, size)
	if err != nil {
		t.Fatal(err)
	}
	if !sparse {
		t.Skip("the test folder's file system has no sparse files")
	}
	fi, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if fi.Size() != size {
		t.Fatalf("size = %d, want %d", fi.Size(), size)
	}
	// A write far into the file costs only its own pages.
	if _, err := f.WriteAt([]byte("tail"), size-4); err != nil {
		t.Fatal(err)
	}
	if used := allocated(t, f); used > 16<<20 {
		t.Fatalf("a 10 GiB file takes %d bytes on disk; want almost none", used)
	}
}

func TestFreeSpace(t *testing.T) {
	n, err := FreeSpace(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if n <= 0 {
		t.Fatalf("FreeSpace = %d, want some", n)
	}
	free, total, err := Space(t.TempDir())
	if err != nil || free <= 0 || total < free {
		t.Fatalf("Space = %d of %d, %v; want some of more", free, total, err)
	}
	if _, err := FreeSpace(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("FreeSpace of a missing folder: no error")
	}
}

func TestDriveKindIsOneOfThree(t *testing.T) {
	dir := t.TempDir()
	k := DriveKind(dir)
	switch k {
	case SSD, HDD, "":
		t.Logf("the test folder's drive: %q", k)
	default:
		t.Fatalf("DriveKind = %q", k)
	}
	// A path not made yet is on its drive all the same (Windows finds the
	// volume from the path alone), or unknown; never another drive's kind.
	if m := DriveKind(filepath.Join(dir, "missing")); m != "" && m != k {
		t.Fatalf("DriveKind of a missing path = %q, its drive's is %q", m, k)
	}
}

// The system's error for a drive with no room is told however it is
// wrapped; another error isn't.
func TestNoRoomTellsAFullDrive(t *testing.T) {
	full := &os.PathError{Op: "write", Path: "grimoire.db", Err: syscall.ENOSPC}
	if !NoRoom(fmt.Errorf("opening the library: %w", full)) {
		t.Error("ENOSPC isn't told as a full drive")
	}
	if NoRoom(fs.ErrNotExist) || NoRoom(nil) {
		t.Error("an error of another kind is told as a full drive")
	}
}
