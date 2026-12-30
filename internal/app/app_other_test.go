//go:build !windows

package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A data folder the app makes is the person's alone (0700), and so is what
// it makes inside: on a shared server, with home folders others can walk
// into, nobody else reads the library, the log or the settings. A folder
// that is there keeps the access the person gave it; the files made in it
// are private all the same.
func TestTheDataFolderIsPrivate(t *testing.T) {
	cases := []struct {
		name   string
		made   bool // by the person, before the app starts
		folder os.FileMode
	}{
		{"a folder the app makes", false, 0o700},
		{"a folder that is there", true, 0o755},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "data")
			if c.made {
				if err := os.Mkdir(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			out := lines{make(chan string, 100)}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- Run(ctx, Options{DataDir: dir, Mode: Headless, Stdout: out}) }()
			waitFor(t, out.c, "Model Grimoire is running at ")
			want := map[string]os.FileMode{
				"":                  c.folder,
				"settings.json":     0o600,
				"grimoire.db":       0o600,
				"grimoire.db-wal":   0o600,
				"grimoire.db-shm":   0o600,
				"instance.json":     0o600,
				"instance.lock":     0o600,
				"logs":              0o700,
				"logs/grimoire.log": 0o600,
				"logs/crash.txt":    0o600,
				"cache":             0o700,
			}
			for name, mode := range want {
				fi, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name)))
				if err != nil {
					t.Errorf("%s: %v", name, err)
				} else if got := fi.Mode().Perm(); got != mode {
					t.Errorf("%q is %o, want %o", name, got, mode)
				}
			}
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("Run: %v", err)
				}
			case <-time.After(stopDeadline):
				t.Fatal("Run didn't stop")
			}
		})
	}
}
