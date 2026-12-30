//go:build !windows && !linux

package fsx

import (
	"errors"
	"fmt"
	"syscall"
)

func renameNoReplace(oldpath, newpath string) error {
	err := linkAndRemove(oldpath, newpath)
	if errors.Is(err, syscall.EXDEV) {
		return fmt.Errorf("%w: %w", ErrCrossDevice, err)
	}
	return err
}
