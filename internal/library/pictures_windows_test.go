package library

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

// A picture beside a model is served shared for delete: while the page reads
// it, Explorer or another tool can still rename it (conventions.md, "Files
// and paths").
func TestAPictureBeingServedCanBeRenamed(t *testing.T) {
	r := newPictureRig(t)
	id := r.model(t)
	list, err := r.l.Pictures(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	n := -1
	for _, p := range list.Items {
		if p.From == FromBeside && p.Ready {
			n = p.Index
			break
		}
	}
	if n < 0 {
		t.Fatalf("no picture beside it: %s", summary(list))
	}
	f, _, err := r.l.OpenPicture(t.Context(), id, n)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	dir := filepath.Join(r.dir, "models", "loras")
	for _, name := range []string{"lake.preview.png", "lake.webp"} {
		if err := os.Rename(filepath.Join(dir, name), filepath.Join(dir, "moved-"+name)); err != nil {
			t.Fatalf("%s can't be renamed while it is served: %v", name, err)
		}
	}
	if b, err := io.ReadAll(f); err != nil || len(b) == 0 {
		t.Fatalf("the picture served: %d bytes, %v", len(b), err)
	}
}
