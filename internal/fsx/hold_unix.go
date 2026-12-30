//go:build !windows && !linux

package fsx

import "golang.org/x/sys/unix"

// openHeld opens the file to keep it; a link is refused (development only).
func openHeld(path string) (int, error) {
	return unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
}
