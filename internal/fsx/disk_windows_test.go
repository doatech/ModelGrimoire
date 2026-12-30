package fsx

import (
	"fmt"
	"os"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// allocated is what the file takes on disk.
func allocated(t *testing.T, f *os.File) int64 {
	t.Helper()
	var info struct {
		AllocationSize int64
		EndOfFile      int64
		NumberOfLinks  uint32
		DeletePending  byte
		Directory      byte
	}
	err := windows.GetFileInformationByHandleEx(windows.Handle(f.Fd()), windows.FileStandardInfo,
		(*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	if err != nil {
		t.Fatal(err)
	}
	return info.AllocationSize
}

func TestDriveNamesTheLetter(t *testing.T) {
	for _, tc := range []struct{ path, want string }{
		{`C:\Models\loras`, "C:"},
		{`d:\x`, "D:"},
		{`\\nas\share\models`, ""},
	} {
		if got := Drive(tc.path); got != tc.want {
			t.Errorf("Drive(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

func TestDriveKindOfTheSystemDrive(t *testing.T) {
	// CI's virtual disks may not say; the call must not fail either way.
	t.Logf("%s: %q", os.Getenv("SystemDrive"), DriveKind(os.Getenv("SystemDrive")+`\`))
}

// Windows has two errors of its own for a full drive, where another system
// gives ENOSPC: both are told, wrapped as a failed write gives them.
func TestNoRoomTellsWindowsFullDrive(t *testing.T) {
	for _, code := range []syscall.Errno{39, 112} {
		err := &os.PathError{Op: "write", Path: `C:\data\grimoire.db`, Err: code}
		if !NoRoom(fmt.Errorf("opening the library: %w", err)) {
			t.Errorf("error %d isn't told as a full drive", code)
		}
	}
	if NoRoom(&os.PathError{Op: "open", Path: `C:\data`, Err: syscall.ERROR_ACCESS_DENIED}) {
		t.Error("access denied is told as a full drive")
	}
}
