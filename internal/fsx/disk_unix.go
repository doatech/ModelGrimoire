//go:build !windows

package fsx

import (
	"os"

	"golang.org/x/sys/unix"
)

// allocate extends the file; the file systems we develop on keep the gap
// sparse by themselves.
func allocate(f *os.File, size int64) (bool, error) {
	return true, f.Truncate(size)
}

func space(dir string) (free, total int64, err error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, 0, &os.PathError{Op: "statfs", Path: dir, Err: err}
	}
	return int64(st.Bavail) * int64(st.Bsize), int64(st.Blocks) * int64(st.Bsize), nil
}

func drive(string) string { return "" }

// noRoom has nothing to add here: ENOSPC is the system's own.
func noRoom(error) bool { return false }
