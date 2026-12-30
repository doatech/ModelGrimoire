//go:build !windows

package fsx

import (
	"errors"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// held is the file kept open, and its device and inode: no app locks a file
// against a rename, so the hold stops nothing, but while the file is open
// its inode is never given to another, so a file made at its name meanwhile
// is told from it. Holding checks that the file is there and that its
// folder lets it be renamed or removed.
type held struct {
	fd       int
	dev, ino uint64
}

func hold(path string) (held, error) {
	fd, err := openHeld(path)
	if err != nil {
		return held{}, err
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		unix.Close(fd)
		return held{}, err
	}
	if st.Mode&unix.S_IFMT == unix.S_IFDIR {
		unix.Close(fd)
		return held{}, errors.New("a folder, not a file")
	}
	if err := unix.Access(filepath.Dir(path), unix.W_OK); err != nil {
		unix.Close(fd)
		return held{}, err
	}
	return held{fd: fd, dev: uint64(st.Dev), ino: uint64(st.Ino)}, nil
}

// at compares the device and inode at path, a link not followed, with the
// held file's. Nothing stops another app putting a new file there just
// after: a caller's check just before it acts is the control here.
func (h held) at(path string) bool {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return false
	}
	return uint64(st.Dev) == h.dev && uint64(st.Ino) == h.ino
}

func (held) rename(oldpath, newpath string) error  { return renameNoReplace(oldpath, newpath) }
func (held) remove(path string) error              { return unix.Unlink(path) }
func (held) keep() error                           { return errors.ErrUnsupported }
func (held) replace(oldpath, newpath string) error { return unix.Rename(oldpath, newpath) }
func (h held) close() error                        { return unix.Close(h.fd) }
