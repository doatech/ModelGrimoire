package library

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/sidecar"
)

// moveAway moves a file outside the app the way the scan can't follow: a
// copy under another name (another file id and name), the original gone.
func (f *fixture) moveAway(t testing.TB, from, to string) {
	t.Helper()
	// A file is a missing model's only when it came after the scan that last
	// saw the model, by times in milliseconds: this one comes in a later one.
	time.Sleep(time.Millisecond)
	b, err := os.ReadFile(filepath.Join(f.dir, filepath.FromSlash(from)))
	if err != nil {
		t.Fatal(err)
	}
	f.file(t, to, b)
	if err := os.Remove(filepath.Join(f.dir, filepath.FromSlash(from))); err != nil {
		t.Fatal(err)
	}
}

// A model moved outside the app, renamed so a scan can't follow it, is
// found again by fingerprint and relinked: one row, the missing model's, at
// the file, with its note, mark and collection, and the file's own note
// merged in; its record names the file now (issue #82's Done when).
func TestAMissingModelIsFoundAgainAndRelinked(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
	f.withRecord(t, "models/loras/moon.safetensors", "kept through a relink")
	f.scan(t)
	m := f.byRel(t, "loras/moon.safetensors").ID
	collection := f.personal(t, m)

	f.moveAway(t, "models/loras/moon.safetensors", "models/other/moonlight.safetensors")
	if err := os.Rename(filepath.Join(f.dir, "models", "loras", "moon.safetensors.json"),
		filepath.Join(f.dir, "models", "other", "moonlight.safetensors.json")); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	if r := f.byRel(t, "loras/moon.safetensors"); r.ID != m || r.State != "missing" {
		t.Fatalf("not missing: %+v", r)
	}
	n := f.byRel(t, "other/moonlight.safetensors").ID
	f.exec(t, `UPDATE models SET note = 'its own' WHERE id = ?`, n)
	found, err := f.l.Candidates(t.Context(), []int64{m})
	if err != nil || found[m].ID != n || found[m].By != "fingerprint" || found[m].Folder.Path != "other" {
		t.Fatalf("candidates %+v %v", found, err)
	}

	if why, err := f.l.Relink(t.Context(), m, n); why != "" || err != nil {
		t.Fatalf("not relinked: %q %v", why, err)
	}
	if r := f.byRel(t, "other/moonlight.safetensors"); r.ID != m || r.State != "present" {
		t.Fatalf("the row %+v", r)
	}
	if rows := f.rows(t); len(rows) != 1 {
		t.Fatalf("rows %+v", rows)
	}
	f.stillPersonal(t, m, collection, "kept through a relink\n\nits own")
	// The path it had is one of its names now, and goes with it.
	named, err := f.l.ModelsNamed(t.Context(), Lookup{Files: []string{"moon.safetensors"}})
	if err != nil || len(named) != 1 || named[0].ID != m || named[0].WasRel != "loras/moon.safetensors" || named[0].Rel != "other/moonlight.safetensors" {
		t.Fatalf("former names %+v %v", named, err)
	}
	if r, err := sidecar.ReadRecord(filepath.Join(f.dir, "models", "other", "moonlight.safetensors.json")); err != nil || r.Filename != "moonlight.safetensors" {
		t.Fatalf("the record names %q: %v", r.Filename, err)
	}
	if why, _ := f.l.Relink(t.Context(), m, n); why != "it isn't missing any more" {
		t.Fatalf("relinked twice: %q", why)
	}
}

// A model renamed outside the app is found by its hash; a copy that was in
// the library before the model went missing is another model's and isn't
// offered, nor is a file whose source says it is another model.
func TestAMissingModelIsFoundByHashNeverInAnotherModelsFile(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
	f.file(t, "models/copies/moon.safetensors", loraBytes(1, 64<<10)) // a copy, there all along
	f.scan(t)
	m := f.byRel(t, "loras/moon.safetensors").ID
	if _, err := f.l.HashModel(t.Context(), m, nil); err != nil {
		t.Fatal(err)
	}
	f.moveAway(t, "models/loras/moon.safetensors", "models/loras/renamed.safetensors")
	f.scan(t)
	n := f.byRel(t, "loras/renamed.safetensors").ID
	if _, err := f.l.HashModel(t.Context(), n, nil); err != nil {
		t.Fatal(err)
	}
	found, err := f.l.Candidates(t.Context(), []int64{m})
	if err != nil || found[m].ID != n || found[m].By != "hash" {
		t.Fatalf("candidates %+v %v", found, err)
	}
	copyID := f.byRel(t, "copies/moon.safetensors").ID
	if why, _ := f.l.Relink(t.Context(), m, copyID); why != "the file found isn't one that may be it any more" {
		t.Fatalf("took another model's file: %q", why)
	}
	f.exec(t, `UPDATE models SET identity = '{"file":1,"service":"civitai","version":1}' WHERE id = ?`, m)
	f.exec(t, `UPDATE models SET identity = '{"file":2,"service":"civitai","version":2}' WHERE id = ?`, n)
	if found, _ := f.l.Candidates(t.Context(), []int64{m}); len(found) != 0 {
		t.Fatalf("a file whose source says it's another model is offered: %+v", found)
	}
}

// A forgotten model leaves no row; one that is there again isn't forgotten.
func TestAForgottenModelLeavesNoRow(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
	f.file(t, "models/loras/lake.safetensors", loraBytes(2, 64))
	f.scan(t)
	m, l := f.byRel(t, "loras/moon.safetensors").ID, f.byRel(t, "loras/lake.safetensors").ID
	f.personal(t, m)
	os.Remove(filepath.Join(f.dir, "models", "loras", "moon.safetensors"))
	f.scan(t)
	if why, err := f.l.Forget(t.Context(), m); why != "" || err != nil {
		t.Fatalf("not forgotten: %q %v", why, err)
	}
	var n int
	f.db.Read().QueryRow(`SELECT (SELECT count(*) FROM models WHERE id = ?) + (SELECT count(*) FROM collection_models WHERE model_id = ?)`, m, m).Scan(&n)
	if n != 0 {
		t.Fatalf("%d rows of it are left", n)
	}
	if why, _ := f.l.Forget(t.Context(), l); why != "it isn't missing any more" {
		t.Fatalf("a present model forgotten: %q", why)
	}
}

// A missing model downloaded again into its folder, under its name, is the
// model again: the same row, with its note and its record (issue #82's
// Done when).
func TestAMissingModelDownloadedAgainIsTheModelAgain(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	data := loraBytes(1, 64)
	p := f.file(t, "models/loras/moon.safetensors", data)
	f.withRecord(t, "models/loras/moon.safetensors", "downloaded again")
	f.scan(t)
	m := f.byRel(t, "loras/moon.safetensors").ID
	collection := f.personal(t, m)
	os.Remove(p)
	f.scan(t)
	if r := f.byRel(t, "loras/moon.safetensors"); r.State != "missing" {
		t.Fatalf("not missing: %+v", r)
	}
	f.file(t, "models/loras/moon.safetensors", data)
	roots, _ := f.l.Roots(t.Context())
	id, err := f.l.AddDownloaded(t.Context(), Downloaded{Folder: Folder{Root: roots[0].ID, Path: "loras"}, File: "moon.safetensors"})
	if err != nil || id != m {
		t.Fatalf("the download is model %d, not %d: %v", id, m, err)
	}
	if r := f.byRel(t, "loras/moon.safetensors"); r.State != "present" {
		t.Fatalf("the row %+v", r)
	}
	f.stillPersonal(t, m, collection, "downloaded again")
}

// A relinked model takes the found file's own hash, or none. It kept the
// hash of the file it had: with a file of the same size and time found by its
// name, other bytes, its row said those bytes had the old SHA256, and a true
// copy of the old file linked to it became another name of the wrong bytes.
func TestARelinkedModelTakesTheFoundFilesHash(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.add(t, "other")
	old, other := loraBytes(1, 64<<10), loraBytes(2, 64<<10)
	oldPath := f.file(t, "models/a/m.safetensors", old)
	f.file(t, "other/copy.safetensors", old)
	f.scan(t)
	m := f.byRel(t, "a/m.safetensors").ID
	c := f.byRel(t, "copy.safetensors").ID
	sum, err := f.l.HashModel(t.Context(), m, nil)
	if err != nil || sum == "" {
		t.Fatal(sum, err)
	}
	fi, _ := os.Stat(oldPath)
	newPath := f.file(t, "models/b/m.safetensors", other)
	os.Chtimes(newPath, fi.ModTime(), fi.ModTime())
	os.Remove(oldPath)
	f.scan(t)
	n := f.byRel(t, "b/m.safetensors").ID
	if found, _ := f.l.Candidates(t.Context(), []int64{m}); found[m].ID != n || found[m].By != "name" {
		t.Fatalf("candidates %+v", found)
	}
	if why, err := f.l.Relink(t.Context(), m, n); why != "" || err != nil {
		t.Fatalf("not relinked: %q %v", why, err)
	}
	if s, err := f.l.HashModel(t.Context(), c, nil); err != nil || s != sum {
		t.Fatal(s, err)
	}
	k, _ := f.l.knownModel(t.Context(), m)
	if k.hash() == sum {
		why, err := f.l.Link(t.Context(), c, m, sum, nil)
		b, _ := os.ReadFile(filepath.Join(f.dir, "other", "copy.safetensors"))
		t.Fatalf("the relinked model holds the old file's SHA256 for other bytes; Link of the true copy to it: %q, %v; the copy's bytes kept: %t",
			why, err, bytes.Equal(b, old))
	}
}
