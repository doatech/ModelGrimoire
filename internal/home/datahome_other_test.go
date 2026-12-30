//go:build !windows

package home

import (
	"path/filepath"
	"testing"
)

// Off Windows the data folder is XDG's, when it names one absolutely.
func TestTheDataHomeFollowsXDG(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	for xdg, want := range map[string]string{
		"/srv/data":    "/srv/data/model-grimoire",
		"":             filepath.Join(h, ".local", "share", "model-grimoire"),
		"relative/dir": filepath.Join(h, ".local", "share", "model-grimoire"),
	} {
		t.Setenv("XDG_DATA_HOME", xdg)
		if got, err := dataHome(); err != nil || got != want {
			t.Errorf("XDG_DATA_HOME=%q: %q, %v; want %q", xdg, got, err, want)
		}
	}
}
