//go:build !windows

package logging

import (
	"os"
	"path/filepath"
	"testing"
)

// The logs folder and each log file the app makes are the person's alone
// (0700, 0600): the log names their models and folders. A file that is
// there keeps its access until a rotation starts a new one.
func TestTheLogIsPrivate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	l, err := New(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	l.Info("a line")
	l.Close()
	mode := func(p string) os.FileMode {
		t.Helper()
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		return fi.Mode().Perm()
	}
	name := filepath.Join(dir, "grimoire.log")
	if d, f := mode(dir), mode(name); d != 0o700 || f != 0o600 {
		t.Fatalf("the folder is made %o, the log %o", d, f)
	}

	if err := os.Chmod(name, 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := NewRotator(name, 100, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if m := mode(name); m != 0o644 {
		t.Fatalf("a log that was there was given %o", m)
	}
	for range 4 {
		if _, err := r.Write([]byte("0123456789012345678901234567890123456789\n")); err != nil {
			t.Fatal(err)
		}
	}
	if m := mode(name); m != 0o600 {
		t.Fatalf("a rotation's new file is made %o", m)
	}
}
