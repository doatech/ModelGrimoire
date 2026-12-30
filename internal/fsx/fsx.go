// Package fsx writes files the way the app needs: atomically, without
// replacing what is already there, and privately; and says when a folder isn't
// private.
//
// Every file of our own (settings, records, resume files) is written with
// WriteFileAtomic, so a crash leaves the old file or the new one, never half
// of either; one written where the person chose (an export, a fixed
// workflow) with WriteNew, never over a file. Moves that must not overwrite
// use RenameNoReplace.
package fsx

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
)

// ErrCrossDevice is wrapped by RenameNoReplace when the two paths are on
// different volumes; the caller copies instead.
var ErrCrossDevice = errors.New("cross-device rename")

// WriteFileAtomic writes data to name through a temporary file in the same
// folder, flushed to disk before it replaces name.
func WriteFileAtomic(name string, data []byte, perm fs.FileMode) error {
	return writeAtomic(name, bytes.NewReader(data), perm, false)
}

// CopyAtomic is WriteFileAtomic for what r reads, streamed: for files too
// large to hold in memory (a database's copy, an exe).
func CopyAtomic(name string, r io.Reader, perm fs.FileMode) error {
	return writeAtomic(name, r, perm, false)
}

// WritePrivateAtomic is WriteFileAtomic for files only the current user may
// read: on Windows an access list for the user and SYSTEM, elsewhere mode 0600.
// The temporary file is created that way, so there is no moment in which
// another user could open it.
func WritePrivateAtomic(name string, data []byte) error {
	return writeAtomic(name, bytes.NewReader(data), 0o600, true)
}

func writeAtomic(name string, r io.Reader, perm fs.FileMode, private bool) (err error) {
	dir := filepath.Dir(name)
	prefix := "." + filepath.Base(name) + ".tmp-"
	var f *os.File
	if private {
		f, err = createPrivate(dir, prefix)
	} else {
		f, err = os.CreateTemp(dir, prefix+"*")
	}
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(tmp)
		}
	}()
	if !private {
		if err = f.Chmod(perm); err != nil && !errors.Is(err, errors.ErrUnsupported) {
			return err
		}
	}
	if _, err = io.Copy(f, r); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp, name); err != nil {
		return err
	}
	return syncDir(dir)
}

// ErrNamesTaken is WriteNew's error when every name offered is taken.
var ErrNamesTaken = errors.New("every name for it is taken in that folder")

// WriteNew writes data in dir under the first of names that is free, never
// over a file: a temporary file beside it first, flushed, then renamed
// without replacing, so a file at the name is never half written. It answers
// the path written.
func WriteNew(dir string, names []string, data []byte) (string, error) {
	tmp, err := os.CreateTemp(dir, ".modelgrimoire-*.partial")
	if err != nil {
		return "", err
	}
	_, err = tmp.Write(data)
	if serr := tmp.Sync(); err == nil {
		err = serr
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	defer os.Remove(tmp.Name()) // gone once renamed; ours if not
	if err != nil {
		return "", err
	}
	for _, name := range names {
		p := filepath.Join(dir, name)
		err := RenameNoReplace(tmp.Name(), p)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		return p, syncDir(dir)
	}
	return "", ErrNamesTaken
}

// SetAside renames path to path+".broken": a file of ours that can't be
// read, kept for the person and out of the way. One set aside before is kept
// too, never written over: it moves on to the first free of .broken-2,
// .broken-3, … first, so the newest is the one called .broken.
func SetAside(path string) error {
	broken := path + ".broken"
	if _, err := os.Lstat(broken); err == nil {
		err = ErrNamesTaken
		for n := 2; n < 1000 && err != nil; n++ {
			if err = RenameNoReplace(broken, broken+"-"+strconv.Itoa(n)); err != nil && !errors.Is(err, fs.ErrExist) {
				return err
			}
		}
		if err != nil {
			return ErrNamesTaken
		}
	}
	return RenameNoReplace(path, broken)
}

// RenameNoReplace renames oldpath to newpath, and fails with an error matching
// fs.ErrExist when newpath already exists. It never copies: across volumes it
// fails with an error matching ErrCrossDevice.
func RenameNoReplace(oldpath, newpath string) error {
	if err := renameNoReplace(oldpath, newpath); err != nil {
		return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: err}
	}
	return nil
}

// OpenRead opens a file for reading, as os.Open does, but on Windows lets
// other apps rename, move or delete it while it is open (FILE_SHARE_DELETE):
// a model is read for minutes while it is hashed, and Explorer or ComfyUI
// mustn't find it locked meanwhile.
func OpenRead(path string) (*os.File, error) {
	f, err := openRead(path)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return f, nil
}

// Regular reports whether a file of mode m is one to read: a regular file,
// or one behind a reparse point that isn't a link (a OneDrive file, a
// compressed one), which Go calls irregular on Windows.
func Regular(m fs.FileMode) bool { return m.Type()&^fs.ModeIrregular == 0 }

// Local reports whether a file's bytes are on this PC: on Windows, not a
// cloud file whose bytes are fetched when it is read (OneDrive's
// online-only), which a scan would download.
func Local(info fs.FileInfo) bool { return local(info) }

// MkdirPrivate makes dir, and its parents, if they are missing, and lets only
// the current user and SYSTEM (mode 0700 elsewhere) into dir and everything
// made in it, whatever the folder above allows. An existing dir is given the
// same access, passed on to what it already holds. It is for folders others
// write into on the person's behalf, as WebView2 does with its profile.
func MkdirPrivate(dir string) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	return mkdirPrivate(dir)
}

// OthersCanChange says whether anyone but the current user, SYSTEM and the
// Administrators may change what is in dir. On Windows that is read from the
// folder's owner and access list; elsewhere, from its group and other write
// bits. Docs: security.md, "Files on disk".
func OthersCanChange(dir string) (bool, error) {
	return othersCanChange(dir)
}
