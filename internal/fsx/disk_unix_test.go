//go:build !windows

package fsx

import (
	"os"
	"syscall"
	"testing"
)

// allocated is what the file takes on disk.
func allocated(t *testing.T, f *os.File) int64 {
	t.Helper()
	fi, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	return fi.Sys().(*syscall.Stat_t).Blocks * 512
}

func TestDriveHasNoLetterHere(t *testing.T) {
	if d := Drive("/home/me/models"); d != "" {
		t.Fatalf("Drive = %q, want none", d)
	}
}
