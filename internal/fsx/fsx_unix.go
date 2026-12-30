//go:build !windows

package fsx

import (
	"errors"
	"io/fs"
	"os"

	"golang.org/x/sys/unix"
)

func openRead(path string) (*os.File, error) {
	f, err := os.Open(path)
	if pe, ok := err.(*os.PathError); ok {
		return nil, pe.Err // OpenRead names the path
	}
	return f, err
}

func local(fs.FileInfo) bool { return true }

// createPrivate makes a new temporary file; os.CreateTemp already makes it 0600.
func createPrivate(dir, prefix string) (*os.File, error) {
	return os.CreateTemp(dir, prefix+"*")
}

func mkdirPrivate(dir string) error {
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return os.Chmod(dir, 0o700)
}

func othersCanChange(dir string) (bool, error) {
	fi, err := os.Stat(dir)
	if err != nil {
		return false, err
	}
	return fi.Mode().Perm()&0o022 != 0, nil
}

// syncDir flushes the folder entry of a rename, so it survives a power cut.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	if err := d.Sync(); err != nil && !errors.Is(err, unix.EINVAL) {
		return err
	}
	return nil
}

// linkAndRemove is the portable fallback for a rename that must not replace:
// a hard link fails when the target exists.
func linkAndRemove(oldpath, newpath string) error {
	if err := os.Link(oldpath, newpath); err != nil {
		var le *os.LinkError
		if errors.As(err, &le) {
			return le.Err
		}
		return err
	}
	return os.Remove(oldpath)
}
