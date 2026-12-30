//go:build !windows

package home

import (
	"io/fs"
	"os"
	"syscall"
)

// self is the user the app runs as; a test names another.
var self = os.Geteuid

// mine says whether the file is the person's own: its owner is the user the
// app runs as.
func mine(fi fs.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == self()
}
