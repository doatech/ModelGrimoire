//go:build !windows

package previews

import (
	"os"
	"path/filepath"
	"testing"
)

// The previews folder and each picture kept in it are made the person's
// alone (0700, 0600): the pictures are of their models. A folder that is
// there keeps the access the person gave it.
func TestAPictureIsKeptPrivate(t *testing.T) {
	srv, c, _ := picServer(t)
	dir := filepath.Join(t.TempDir(), "cache", "previews")
	kept := New(dir, c.client, Options{Allowed: local})
	p, err := kept.Fetch(ctx(t), srv.URL+"/a.webp")
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]os.FileMode{filepath.Dir(dir): 0o700, dir: 0o700, filepath.Join(dir, p.Key+p.Ext): 0o600} {
		fi, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if got := fi.Mode().Perm(); got != want {
			t.Errorf("%s is made %o, want %o", name, got, want)
		}
	}

	theirs := filepath.Join(t.TempDir(), "previews")
	if err := os.Mkdir(theirs, 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := New(theirs, c.client, Options{Allowed: local}).Fetch(ctx(t), srv.URL+"/a.webp"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(theirs)
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != 0o750 {
		t.Errorf("a folder that was there is left %o, want 750", got)
	}
}
