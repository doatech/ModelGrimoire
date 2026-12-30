package fsx

import "golang.org/x/sys/unix"

// openHeld opens the file itself, a link not followed, only to keep it:
// O_PATH needs no right to read it.
func openHeld(path string) (int, error) {
	return unix.Open(path, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
}
