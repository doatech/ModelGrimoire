package fsx

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

// The freedesktop.org trash: a file goes to files/ in the trash of its own
// drive, with a .trashinfo in info/ saying where it was and when, so a file
// manager can put it back. The home trash serves the drive holding it;
// another drive's is .Trash-<uid> at its top.

func trash(paths []string) error {
	_, err := trashAll(paths)
	return err
}

// trashHeld: where each went is its entry in files/, which the caller tells
// the held file by.
func trashHeld(hs []*Held) ([]string, error) {
	paths := make([]string, len(hs))
	for i, h := range hs {
		paths[i] = h.Path()
	}
	return trashAll(paths)
}

// trashAll trashes each file in turn, and answers the entry in files/ each
// went to.
func trashAll(paths []string) ([]string, error) {
	var where []string
	for _, p := range paths {
		to, err := trashOne(p)
		if err != nil {
			return where, err
		}
		where = append(where, to)
	}
	return where, nil
}

func trashOne(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	// Its folder as it really is: one reached through a link to another
	// drive is on that drive, whose top the walk up the path as written
	// never reaches (it stops at the link, and the trash was made inside the
	// linked folder, where no file manager looks).
	abs = filepath.Join(realDir(filepath.Dir(abs)), filepath.Base(abs))
	dir, top, err := trashDir(filepath.Dir(abs), true)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrNoTrash, err)
	}
	info, err := trashInfo(abs, top, time.Now())
	if err != nil {
		return "", err
	}
	base := filepath.Base(abs)
	for n := 1; n < 10000; n++ {
		name := base
		if n > 1 {
			name = base + "." + strconv.Itoa(n)
		}
		// The info file claims the name; the file follows it in.
		f, err := os.OpenFile(filepath.Join(dir, "info", name+".trashinfo"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.WriteString(info)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		to := filepath.Join(dir, "files", name)
		if err == nil {
			err = renameNoReplace(abs, to)
		}
		if err != nil {
			os.Remove(f.Name())
			if errors.Is(err, fs.ErrExist) {
				continue // a file left in files/ without its note: the next name
			}
			if errors.Is(err, ErrCrossDevice) {
				return "", fmt.Errorf("%w: %w", ErrNoTrash, err)
			}
			return "", err
		}
		return to, nil
	}
	return "", fmt.Errorf("%w: every name in the trash is taken", ErrNoTrash)
}

// trashDir is the trash for files in dir: the home trash when dir is on its
// drive, else the drive's own, at its top. make makes it when it isn't there.
func trashDir(dir string, make bool) (trash, top string, err error) {
	dev := func(p string) (uint64, error) {
		var st unix.Stat_t
		err := unix.Stat(p, &st)
		return st.Dev, err
	}
	at, err := dev(dir)
	if err != nil {
		return "", "", err
	}
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", "", err
		}
		data = filepath.Join(home, ".local", "share")
	}
	trash = filepath.Join(data, "Trash")
	// A new home may have no data folder yet: the nearest folder up from it says its drive.
	if d, err := dev(existing(data)); err == nil && d == at {
		return trash, "", makeTrash(trash, make)
	}
	// The top of dir's drive: the last folder up from it on the same device.
	top = dir
	for {
		up := filepath.Dir(top)
		if d, err := dev(up); up == top || err != nil || d != at {
			break
		}
		top = up
	}
	trash = filepath.Join(top, ".Trash-"+strconv.Itoa(os.Getuid()))
	if err := ownTrash(trash); err != nil {
		return "", "", err
	}
	return trash, top, makeTrash(trash, make)
}

// ownTrash checks a drive's trash, when it is there, is ours: on a drive
// others share, a folder, not a link, owned by this user.
func ownTrash(trash string) error {
	var st unix.Stat_t
	if err := unix.Lstat(trash, &st); err == nil && (st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != uint32(os.Getuid())) {
		return fmt.Errorf("%s isn't a trash of ours", trash)
	}
	return nil
}

// trashInfo is the .trashinfo note for a file at abs: where it was, from the
// drive's top for a drive's own trash (top), so the drive can be mounted
// elsewhere, and when it went.
func trashInfo(abs, top string, at time.Time) (string, error) {
	where := abs
	if top != "" {
		var err error
		if where, err = filepath.Rel(top, abs); err != nil {
			return "", err
		}
	}
	return "[Trash Info]\nPath=" + (&url.URL{Path: where}).EscapedPath() + "\nDeletionDate=" + at.Format("2006-01-02T15:04:05") + "\n", nil
}

// makeTrash makes a trash's folders, or with make false checks they could be.
func makeTrash(dir string, make bool) error {
	if !make {
		return unix.Access(existing(dir), unix.W_OK)
	}
	for _, sub := range []string{"files", "info"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			return err
		}
	}
	return nil
}

// existing is p, or the nearest folder up from it that is there.
func existing(p string) string {
	for {
		up := filepath.Dir(p)
		if _, err := os.Stat(p); err == nil || up == p {
			return p
		}
		p = up
	}
}

// The freedesktop trash takes any path the file has.
func tooLongForTrash(string) bool { return false }

func hasTrash(dir string) bool {
	_, _, err := trashDir(realDir(dir), false)
	return err == nil
}

// realDir is dir with the links on its way followed, dir itself when they
// can't be.
func realDir(dir string) string {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		return real
	}
	return dir
}
