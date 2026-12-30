package library

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/doatech/modelgrimoire/internal/apperr"
)

// A junction is how a ComfyUI folder usually reaches another drive, and
// making one needs no privilege: a folder reached through one is the folder
// it leads to, and is refused as that library folder, or as inside it or
// holding it.
func TestRefusesAFolderAlreadyAddedReachedThroughAJunction(t *testing.T) {
	cases := []struct {
		name          string
		root          string // the library folder
		to, at, added string // a junction to the folder to, made at at; the folder added
		code          apperr.Code
	}{
		{"a junction to a library folder", "ComfyUI/models", "ComfyUI/models", "alias", "alias", CodeAlreadyAdded},
		{"a folder through a junction to a library folder", "ComfyUI/models", "ComfyUI/models", "alias", "alias/loras", CodeNested},
		{"a junction to a folder inside a library folder", "ComfyUI/models", "ComfyUI/models/loras", "alias", "alias", CodeNested},
		{"a junction to a folder holding a library folder", "ComfyUI/models", "ComfyUI", "alias", "alias", CodeNested},
		{"the folder a library folder's junction leads to", "alias", "ComfyUI/models", "alias", "ComfyUI/models", CodeAlreadyAdded},
		{"a folder inside the one a library folder's junction leads to", "alias", "ComfyUI/models", "alias", "ComfyUI/models/loras", CodeNested},
		{"a junction to a folder of its own", "ComfyUI/models", "elsewhere", "alias", "alias", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			f.folder(t, "ComfyUI/models/loras")
			junction := filepath.Join(f.dir, c.at)
			if out, err := exec.Command("cmd", "/c", "mklink", "/J", junction, f.folder(t, c.to)).CombinedOutput(); err != nil {
				t.Fatalf("mklink: %v %s", err, out)
			}
			if _, err := f.l.AddRootNamed(context.Background(), filepath.Join(f.dir, filepath.FromSlash(c.root)), "first"); err != nil {
				t.Fatal(err)
			}
			_, err := f.l.AddRoot(context.Background(), filepath.Join(f.dir, filepath.FromSlash(c.added)))
			if c.code == "" {
				if err != nil {
					t.Fatalf("it wasn't added: %v", err)
				}
				return
			}
			wantCode(t, err, c.code)
			if got := f.labels(t); got != "first*" {
				t.Errorf("library folders %q", got)
			}
		})
	}
}
