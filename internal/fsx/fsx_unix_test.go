//go:build !windows

package fsx

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOthersCanChangeReadsTheWriteBits(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode os.FileMode
		want bool
	}{
		{"private", 0o700, false},
		{"others may read", 0o755, false},
		{"the group may write", 0o770, true},
		{"anyone may write", 0o707, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Chmod(dir, tc.mode); err != nil {
				t.Fatal(err)
			}
			got, err := OthersCanChange(dir)
			if err != nil || got != tc.want {
				t.Fatalf("OthersCanChange = %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}

func TestMkdirPrivateIsTheUsersAlone(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "webview2")
	if err := MkdirPrivate(dir); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(t.TempDir(), "old")
	if err := os.Mkdir(old, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := MkdirPrivate(old); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{dir, old} {
		if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o700 {
			t.Fatalf("%s: %v %v", p, fi.Mode(), err)
		}
	}
}
