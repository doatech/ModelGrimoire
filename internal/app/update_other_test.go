//go:build !windows

package app

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/doatech/modelgrimoire/internal/instance"
)

// Off Windows a release is unpacked by hand, and the app swaps nothing in: a
// start removes no file beside the program, so one the person kept as
// <program>.old stays.
func TestAStartKeepsAnOldProgramWhereReleasesAreInstalledByHand(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(t.TempDir(), "modelgrimoire")
	for p, b := range map[string]string{exe: "this release", exe + ".old": "the release before, kept by hand"} {
		if err := os.WriteFile(p, []byte(b), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	lock, err := instance.Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { lock.Release() }()
	if _, err := swap(t.Context(), dir, exe, false, slog.New(slog.DiscardHandler), &lock); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(exe + ".old"); string(b) != "the release before, kept by hand" {
		t.Fatalf("the program kept as .old holds %q", b)
	}
}
