package fsx

import (
	"errors"
	"fmt"

	"golang.org/x/sys/unix"
)

func renameNoReplace(oldpath, newpath string) error {
	err := unix.Renameat2(unix.AT_FDCWD, oldpath, unix.AT_FDCWD, newpath, unix.RENAME_NOREPLACE)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, unix.EXDEV):
		return fmt.Errorf("%w: %w", ErrCrossDevice, err)
	case errors.Is(err, unix.ENOSYS), errors.Is(err, unix.EINVAL):
		// Some file systems don't support RENAME_NOREPLACE.
		return linkAndRemove(oldpath, newpath)
	}
	return err
}
