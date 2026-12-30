//go:build !windows

package home

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// A working folder may be one every user writes to, as /tmp is. Only a plain
// file of the person's own counts as their database there: another user's
// file of that name, a link to one or a pipe leaves the data in the person's
// own folder, and a pipe is never opened.
func TestAnotherUsersDatabaseInTheWorkingFolderPicksNothing(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "share"))
	own, err := dataHome()
	if err != nil {
		t.Fatal(err)
	}
	temp := filepath.Join(t.TempDir(), "ModelGrimoire")
	if err := os.MkdirAll(temp, 0o755); err != nil {
		t.Fatal(err)
	}
	plain := func(wd string) error { return os.WriteFile(filepath.Join(wd, database), nil, 0o666) }
	for _, c := range []struct {
		name  string
		holds func(wd string) error
		self  func() int
		stays bool
	}{
		{"the person's own file", plain, os.Geteuid, true},
		{"another user's file", plain, func() int { return os.Geteuid() + 1 }, false},
		{"a link to the person's own file", func(wd string) error {
			if err := os.WriteFile(filepath.Join(wd, "other.db"), nil, 0o644); err != nil {
				return err
			}
			return os.Symlink("other.db", filepath.Join(wd, database))
		}, os.Geteuid, false},
		{"a pipe", func(wd string) error { return syscall.Mkfifo(filepath.Join(wd, database), 0o666) }, os.Geteuid, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			wd, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			if err := c.holds(wd); err != nil {
				t.Fatal(err)
			}
			was := self
			self = c.self
			t.Cleanup(func() { self = was })
			want := own
			if c.stays {
				want = wd
			}
			if got, err := dirFor(temp, true); err != nil || got != want {
				t.Errorf("a release in a temp folder, its working folder %q: %q, %v; want %q", wd, got, err, want)
			}
		})
	}
}
