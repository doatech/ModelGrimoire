package fsx

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// A junction is how a ComfyUI folder usually reaches another drive; making
// one needs no special right.
func TestAJunctionHasTheKeyOfItsFolder(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "D", "loras")
	os.MkdirAll(target, 0o755)
	os.WriteFile(filepath.Join(target, "m.safetensors"), []byte("model"), 0o644)
	junction := filepath.Join(dir, "loras")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", junction, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v %s", err, out)
	}
	if key(t, junction) != key(t, target) {
		t.Error("a folder through a junction has another key")
	}
	if key(t, filepath.Join(junction, "m.safetensors")) != key(t, filepath.Join(target, "m.safetensors")) {
		t.Error("a file through a junction has another key")
	}
}
