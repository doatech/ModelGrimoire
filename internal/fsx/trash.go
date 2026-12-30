package fsx

import (
	"errors"
	"fmt"
)

// ErrNoTrash is wrapped by Trash when a file can't go to the Recycle Bin:
// its drive has none (some network and removable drives), or it is too big
// for it. Such a file is left as it is; deleting it for good is the person's
// call.
var ErrNoTrash = errors.New("the file can't go to the Recycle Bin")

// ErrPathTooLong is wrapped by Trash on Windows when a file's path is too
// long for the Recycle Bin: the shell takes none of MAX_PATH (260
// characters) or more, though the drive has one. It is an ErrNoTrash.
var ErrPathTooLong = fmt.Errorf("%w: its path is too long", ErrNoTrash)

// HasTrash reports whether files in dir go to the Recycle Bin: a drive
// fixed in this PC on Windows, the freedesktop trash on Linux.
func HasTrash(dir string) bool { return hasTrash(dir) }

// TooLongForTrash reports whether a file's path is too long for the Recycle
// Bin, which Trash refuses with ErrPathTooLong: a caller that sends several
// files measures each before any goes. Only Windows has such a limit.
func TooLongForTrash(path string) bool { return tooLongForTrash(path) }

// Trash sends files to the Recycle Bin, where the person can restore them
// from Explorer, or on Linux to the freedesktop trash. Nothing is deleted
// for good: a file that can't go there stays and the error wraps ErrNoTrash.
// It returns once every file has gone, or with the first error; the caller
// checks which are still there.
func Trash(paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	return trash(paths)
}

// TrashHeld sends held files to the Recycle Bin as Trash does, by their
// paths, which is all the shell takes, and answers where each one that went
// is now, for the caller to tell the held file is the one that went (At):
// another app may put a file at a held file's name. On Windows that is the
// held file's own place, "" when it isn't in the Recycle Bin (another file
// went in its place, or the hold is of what a link leads to); on Linux the
// trash entry its path went to. It returns with the first error.
func TrashHeld(hs []*Held) ([]string, error) {
	if len(hs) == 0 {
		return nil, nil
	}
	return trashHeld(hs)
}
