package fsx

import (
	"errors"
	"os"
	"strings"
)

// ErrInUse is wrapped by Hold when another app has the file open and won't
// let it be moved or deleted meanwhile, as ComfyUI does with a model it has
// loaded on Windows.
var ErrInUse = errors.New("the file is open in another app")

// Held is a file held for a move or a delete. On Windows no other app can
// open it meanwhile unless it lets the file go, so a set of files held
// together moves or goes whole: if one is in use, Hold says so before any
// is touched. Elsewhere holding keeps the file open, which stops no app,
// and checks that the file is there and that its folder may be changed.
type Held struct {
	path   string
	closed bool
	held
}

// Hold holds the file at path; Close lets it go.
func Hold(path string) (*Held, error) {
	h, err := hold(path)
	if err != nil {
		return nil, &os.PathError{Op: "hold", Path: path, Err: err}
	}
	return &Held{path: path, held: h}, nil
}

// Named reports whether the file at the held file's path is still the one
// held. Holding lets another app rename the file, or delete it, and put
// another at its name, which a step by name (the Recycle Bin's) would take
// instead. On Windows the held file is told by its handle, through any
// links; elsewhere by its device and inode, a link not followed, which no
// other file takes while it is held.
func (h *Held) Named() bool { return h.at(h.path) }

// At reports whether the file at path is the one held, as Named does.
func (h *Held) At(path string) bool { return h.at(path) }

// Path is where the file is now.
func (h *Held) Path() string { return h.path }

// Rename moves the file to newpath on the same volume, and fails with an
// error matching fs.ErrExist when something is there already, or with
// ErrCrossDevice when newpath is on another volume.
func (h *Held) Rename(newpath string) error {
	if err := h.rename(h.path, newpath); err != nil {
		return &os.LinkError{Op: "rename", Old: h.path, New: newpath, Err: err}
	}
	h.path = newpath
	return nil
}

// Remove deletes the file for good, read-only or not: it is gone once it is
// let go. On Windows it goes through the handle, so a file another app put
// at its name meanwhile stays; elsewhere it goes by its name.
func (h *Held) Remove() error {
	if err := h.remove(h.path); err != nil {
		return &os.PathError{Op: "remove", Path: h.path, Err: err}
	}
	return nil
}

// Keep takes back Remove while the file is held. On Windows a removed file
// goes when it is let go, so it can be kept until then; elsewhere it is gone
// at once, and Keep fails with an error matching errors.ErrUnsupported.
func (h *Held) Keep() error {
	if err := h.keep(); err != nil {
		return &os.PathError{Op: "keep", Path: h.path, Err: err}
	}
	return nil
}

// Replace puts the file at from in the held file's place on the same volume,
// in one step: the name always holds one or the other, even when the held
// file is read-only. The held file is gone once it is let go, unless
// another name has it (a hard link). On Windows it needs Windows 10 1809 or
// later.
func (h *Held) Replace(from string) error {
	if err := h.replace(from, h.path); err != nil {
		return &os.LinkError{Op: "replace", Old: from, New: h.path, Err: err}
	}
	return nil
}

// Remove deletes the file at path for good, read-only or not.
func Remove(path string) error {
	h, err := Hold(path)
	if err != nil {
		return err
	}
	err = h.Remove()
	if cerr := h.Close(); err == nil {
		err = cerr
	}
	return err
}

// Close lets the file go. It may be called again, as a deferred Close after
// an explicit one is: a second call does nothing, so it never closes a
// descriptor or handle the system has since given another file.
func (h *Held) Close() error {
	if h.closed {
		return nil
	}
	h.closed = true
	return h.close()
}

// SameVolume reports whether two existing files or folders, through any
// links, are on one volume, so one can be renamed into the other.
func SameVolume(a, b string) (bool, error) {
	ka, err := PathKey(a)
	if err != nil {
		return false, err
	}
	kb, err := PathKey(b)
	if err != nil {
		return false, err
	}
	va, _, _ := strings.Cut(ka, "-")
	vb, _, _ := strings.Cut(kb, "-")
	return va == vb, nil
}
