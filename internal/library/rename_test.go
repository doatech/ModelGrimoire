package library

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/safepath"
	"github.com/doatech/modelgrimoire/internal/sidecar"
)

// rename renames a model and waits for it.
func (f *fixture) rename(t testing.TB, id int64, name string) moved {
	t.Helper()
	f.events()
	j, err := f.l.Rename(t.Context(), id, name)
	if err != nil {
		t.Fatal(err)
	}
	m := f.waitMove(t, j)
	if m.job.State != jobs.Done {
		t.Fatalf("the rename ended %s: %+v", m.job.State, m.job.Error)
	}
	return m
}

// A rename keeps the extension, takes the files beside the model with it,
// and its record names the new file.
func TestARenameTakesTheFilesBesideIt(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
	f.withRecord(t, "models/loras/moon.safetensors", "my note")
	for _, n := range []string{"moon.preview.png", "moon.civitai.info", "moon.txt", "moon.json"} {
		f.file(t, "models/loras/"+n, []byte("{}"))
	}
	f.scan(t)
	m := f.byRel(t, "loras/moon.safetensors")
	c := f.personal(t, m.ID)
	got := f.rename(t, m.ID, "sun")
	if got.text != "Renamed moon.safetensors to sun.safetensors." || got.kind != "models.moved" {
		t.Fatalf("activity %q", got.text)
	}
	want := []string{"loras/sun.civitai.info", "loras/sun.json", "loras/sun.preview.png", "loras/sun.safetensors", "loras/sun.safetensors.json", "loras/sun.txt"}
	if files := f.files(t, "models"); !slices.Equal(files, want) {
		t.Fatalf("files %q", files)
	}
	if r, err := sidecar.ReadRecord(filepath.Join(f.dir, "models", "loras", "sun.safetensors.json")); err != nil || r.Filename != "sun.safetensors" || r.Note != "my note" {
		t.Fatalf("the record %+v, %v", r, err)
	}
	if after := f.byRel(t, "loras/sun.safetensors"); after.ID != m.ID {
		t.Fatalf("another row: %+v", after)
	}
	f.stillPersonal(t, m.ID, c, "my note")
	// The extension typed or not is kept; another typed is part of the name.
	f.rename(t, m.ID, "moon.SAFETENSORS")
	f.rename(t, m.ID, "moon.ckpt")
	if files := f.files(t, "models"); !slices.Contains(files, "loras/moon.ckpt.safetensors") {
		t.Fatalf("files %q", files)
	}
}

func TestARenameRefusesWhatCantBeAName(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
	for _, n := range []string{"1", "2"} {
		f.file(t, "models/te/t5-0000"+n+"-of-00002.safetensors", loraBytes(n[0], 64))
	}
	f.file(t, "models/loras/gone.safetensors", loraBytes(3, 64))
	f.scan(t)
	m := f.byRel(t, "loras/moon.safetensors")
	for _, name := range []string{"", "  ", "a/b", `a\b`, "a:b", "a*b", `a"b`, "a<b", "a>b", "a|b", "a?b", "a\x01b", "CON", "con.txt",
		"moon", strings.Repeat("x", safepath.MaxModel-len(".safetensors")+1)} {
		if _, err := f.l.Rename(t.Context(), m.ID, name); err == nil {
			t.Errorf("renamed to %q", name)
		}
	}
	if _, err := f.l.Rename(t.Context(), m.ID, strings.Repeat("x", safepath.MaxModel-len(".safetensors"))); err != nil {
		t.Errorf("a name at the limit: %v", err)
	}
	f.waitJob(t, "move")
	wantCode(t, func() error {
		_, err := f.l.Rename(t.Context(), f.byRel(t, "te/t5-00001-of-00002.safetensors").ID, "t6")
		return err
	}(), "conflict")
	gone := f.byRel(t, "loras/gone.safetensors")
	os.Remove(filepath.Join(f.dir, "models", "loras", "gone.safetensors"))
	f.scan(t)
	wantCode(t, func() error { _, err := f.l.Rename(t.Context(), gone.ID, "back"); return err }(), "conflict")
	wantCode(t, func() error { _, err := f.l.Rename(t.Context(), 9999, "x"); return err }(), "not_found")
}

// A rename never writes over a file: the model's new name taken, in any
// case, or a file beside it's, leaves it as it was.
func TestARenameNeverOverwrites(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
	f.file(t, "models/loras/moon.preview.png", []byte("moon's"))
	f.file(t, "models/loras/SUN.safetensors", loraBytes(2, 64))
	f.file(t, "models/loras/star.preview.png", []byte("another's"))
	f.scan(t)
	m := f.byRel(t, "loras/moon.safetensors")
	for name, why := range map[string]string{"sun": "a file called “sun.safetensors” is in that folder", "star": "a file called “star.preview.png” is in that folder"} {
		f.events()
		j, err := f.l.Rename(t.Context(), m.ID, name)
		if err != nil {
			t.Fatal(err)
		}
		if got := f.waitMove(t, j); got.text != "moon.safetensors wasn't renamed: "+why+"." || got.kind != "models.stayed" {
			t.Fatalf("activity %s %q", got.kind, got.text)
		}
	}
	want := []string{"loras/SUN.safetensors", "loras/moon.preview.png", "loras/moon.safetensors", "loras/star.preview.png"}
	if files := f.files(t, "models"); !slices.Equal(files, want) {
		t.Fatalf("files %q", files)
	}
	f.noJournal(t)
}

// A rename in case only is a rename: the files and the row take the new case.
func TestARenameInCaseOnly(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
	f.file(t, "models/loras/moon.preview.png", []byte("picture"))
	f.file(t, "models/loras/Moon.txt", []byte("its words, in the new case already"))
	f.withRecord(t, "models/loras/moon.safetensors", "")
	f.scan(t)
	m := f.byRel(t, "loras/moon.safetensors")
	f.rename(t, m.ID, "Moon")
	want := []string{"loras/Moon.preview.png", "loras/Moon.safetensors", "loras/Moon.safetensors.json", "loras/Moon.txt"}
	if files := f.files(t, "models"); !slices.Equal(files, want) {
		t.Fatalf("files %q", files)
	}
	var rel, name string
	f.db.Read().QueryRow(`SELECT rel_path, name FROM models WHERE id = ?`, m.ID).Scan(&rel, &name)
	if rel != "loras/Moon.safetensors" || name != "Moon.safetensors" {
		t.Fatalf("the row: %s, %s", rel, name)
	}
}

// Undo names a renamed model back, with the files beside it, and only once.
func TestARenameIsUndoneOnce(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
	f.file(t, "models/loras/moon.preview.png", []byte("picture"))
	f.scan(t)
	m := f.byRel(t, "loras/moon.safetensors")
	got := f.rename(t, m.ID, "sun")
	if got.ref["undo"] != 1 {
		t.Fatalf("the rename's entry doesn't offer Undo: %v", got.ref)
	}
	j, err := f.l.UndoMove(t.Context(), got.job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if back := f.waitMove(t, j); back.text != "Moved 1 model back." {
		t.Fatalf("activity %q", back.text)
	}
	if files := f.files(t, "models"); !slices.Equal(files, []string{"loras/moon.preview.png", "loras/moon.safetensors"}) {
		t.Fatalf("files %q", files)
	}
	if after := f.byRel(t, "loras/moon.safetensors"); after.ID != m.ID {
		t.Fatalf("another row: %+v", after)
	}
	_, err = f.l.UndoMove(t.Context(), got.job.ID)
	wantCode(t, err, "not_found")
}

// A rename whose model went before its job ran fails with why and writes no
// entry: the failure is told once, by itself.
func TestARenameWhoseModelWentFailsWithoutAnEntry(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	p := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
	f.scan(t)
	m := f.byRel(t, "loras/moon.safetensors")
	release := f.holdDisk(t)
	f.events()
	j, err := f.l.Rename(t.Context(), m.ID, "sun")
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(p)
	f.exec(t, `DELETE FROM models WHERE id = ?`, m.ID)
	release()
	got := f.waitMove(t, j)
	if got.job.State != jobs.Failed || got.job.Error == nil || got.job.Error.Code != apperr.NotFound || got.text != "" {
		t.Errorf("job %s %+v, activity %q", got.job.State, got.job.Error, got.text)
	}
}
