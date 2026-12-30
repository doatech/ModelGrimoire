package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/logging"
	"github.com/doatech/modelgrimoire/internal/store"
)

// -library adds its folder once, says nothing of one added already, and
// says why of one that can't be a library folder. A folder named from the
// working folder, or from ~ as the shell leaves it after -library=, is found.
func TestALibraryFolderNamedAtStartIsAdded(t *testing.T) {
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "grimoire.db"), logging.Discard())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	log := logging.Discard()
	lib := library.New(db, events.New("flag"), log, library.Options{})
	models := t.TempDir()
	if err := os.MkdirAll(filepath.Join(models, "loras"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	addLibrary(t.Context(), lib, models, &out, log)
	addLibrary(t.Context(), lib, models, &out, log)
	addLibrary(t.Context(), lib, filepath.Join(models, "loras"), &out, log)
	addLibrary(t.Context(), lib, filepath.Join(models, "nowhere"), &out, log)
	roots, err := lib.Roots(t.Context())
	if err != nil || len(roots) != 1 || roots[0].Path != models {
		t.Fatalf("roots %+v, %v", roots, err)
	}

	var quiet bytes.Buffer
	home := t.TempDir()
	for _, d := range []string{"here", "kept"} {
		if err := os.Mkdir(filepath.Join(home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Chdir(home)
	addLibrary(t.Context(), lib, "here", &quiet, log)
	addLibrary(t.Context(), lib, "~/kept", &quiet, log)
	roots, err = lib.Roots(t.Context())
	if err != nil || len(roots) != 3 || roots[1].Path != filepath.Join(home, "here") || roots[2].Path != filepath.Join(home, "kept") || quiet.Len() > 0 {
		t.Fatalf("roots %+v, %v, said %q", roots, err, quiet.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], filepath.Join(models, "loras")+" wasn't added as a library folder: ") ||
		!strings.HasPrefix(lines[1], filepath.Join(models, "nowhere")+" wasn't added") {
		t.Fatalf("said %q", out.String())
	}
}
