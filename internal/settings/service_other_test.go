//go:build !windows

package settings

import (
	"os"
	"path/filepath"
	"testing"
)

// settings.json is the person's alone (0600): it names their folders.
func TestSettingsAreSavedPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if _, _, err := Load(path, discard); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if m := fi.Mode().Perm(); m != 0o600 {
		t.Fatalf("settings.json is saved %o", m)
	}
}
