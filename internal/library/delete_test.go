package library

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/sidecar"
)

// trashed keeps what a delete sent to the Recycle Bin, in place of it: each
// file moved into a folder of its own, as the real one moves it, so the
// delete can tell the file it held is the one that went.
type trashed struct {
	dir   string
	paths []string
}

func (b *trashed) send(paths []string) ([]string, error) {
	var where []string
	for _, p := range paths {
		to := filepath.Join(b.dir, fmt.Sprintf("%d-%s", len(b.paths), filepath.Base(p)))
		if err := os.Rename(p, to); err != nil {
			return where, err
		}
		b.paths = append(b.paths, p)
		where = append(where, to)
	}
	return where, nil
}

// bin stands in for the Recycle Bin, on every drive, and keeps what went to
// it: the test is the library's, not the machine's.
func (f *fixture) bin() *trashed {
	b := &trashed{dir: filepath.Join(f.dir, "bin")}
	if err := os.MkdirAll(b.dir, 0o755); err != nil {
		panic(err)
	}
	f.l.trash, f.l.hasTrash = b.send, func(string) bool { return true }
	return b
}

// ls names what is in the folder at rel, under the fixture's folder.
func (f *fixture) ls(t testing.TB, rel string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(f.dir, filepath.FromSlash(rel)))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// deleted deletes as the preview says, and waits for it.
func (f *fixture) deleted(t testing.TB, sel Selection, forGood bool) (DeletePlan, moved) {
	t.Helper()
	plan, err := f.l.DeletePreview(t.Context(), sel)
	if err != nil {
		t.Fatal(err)
	}
	f.events()
	j, err := f.l.Delete(t.Context(), sel, plan.Confirm, forGood)
	if err != nil {
		t.Fatal(err)
	}
	m := f.waitMove(t, j)
	if m.job.State != jobs.Done {
		t.Fatalf("the delete ended %s: %+v", m.job.State, m.job.Error)
	}
	return plan, m
}

// The preview lists exactly what the delete removes: the model's files, its
// shards, the files beside it and its record in the records folder, but not
// a file of a stem another model shares, and nothing of another model.
func TestTheDeletePreviewListsWhatGoes(t *testing.T) {
	f := newFixture(t)
	bin := f.bin()
	mirror := t.TempDir()
	f.l.opts.Records = func() string { return mirror }
	f.add(t, "models")
	for _, n := range []string{"1", "2"} {
		f.file(t, "models/te/t5-0000"+n+"-of-00002.safetensors", loraBytes(n[0], 64))
	}
	f.file(t, "models/te/t5-00001-of-00002.civitai.info", []byte("{}"))
	f.file(t, "models/loras/moon.safetensors", loraBytes(3, 64))
	f.file(t, "models/loras/moon.ckpt", loraBytes(4, 64))
	f.file(t, "models/loras/moon.preview.png", []byte("shared by moon.ckpt"))
	f.file(t, "models/loras/moon.safetensors.json", []byte(`{"schema":1}`)) // beside it, from before the records folder
	rec := filepath.Join(mirror, "loras", "moon.safetensors.json")
	os.MkdirAll(filepath.Dir(rec), 0o755)
	sidecar.WriteRecord(rec, sidecar.Record{Filename: "moon.safetensors"})
	f.scan(t)
	set, moon := f.byRel(t, "te/t5-00001-of-00002.safetensors"), f.byRel(t, "loras/moon.safetensors")

	plan, got := f.deleted(t, ids(set.ID, moon.ID), false)
	var listed []string
	for _, m := range plan.Models {
		for _, file := range m.Files {
			listed = append(listed, file.Role+" "+file.Name)
		}
	}
	want := []string{"model moon.safetensors", "record moon.safetensors.json", "record moon.safetensors.json",
		"shard t5-00001-of-00002.safetensors", "shard t5-00002-of-00002.safetensors", "civitai-info t5-00001-of-00002.civitai.info"}
	if !slices.Equal(listed, want) || plan.Files != 6 || plan.ForGood != 0 || len(plan.Models) != 2 {
		t.Fatalf("listed %q (%d files, %d for good)", listed, plan.Files, plan.ForGood)
	}
	if !plan.Models[0].Files[2].Elsewhere || plan.Models[0].Files[1].Elsewhere {
		t.Fatal("the record in the records folder isn't marked as elsewhere")
	}
	if len(bin.paths) != plan.Files {
		t.Fatalf("sent %q to the Recycle Bin; the preview listed %d", bin.paths, plan.Files)
	}
	if got.text != "Sent 2 models to the Recycle Bin." {
		t.Fatalf("activity %q", got.text)
	}
	if files := f.files(t, "models"); !slices.Equal(files, []string{"loras/moon.ckpt", "loras/moon.preview.png"}) {
		t.Fatalf("files left %q", files)
	}
	if _, err := os.Stat(rec); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the mirrored record: %v", err)
	}
	if rels := f.rels(t); !slices.Equal(rels, []string{"loras/moon.ckpt"}) {
		t.Fatalf("models left %q", rels)
	}
	removed := false
	for _, e := range got.events {
		removed = removed || e.Type == "models.removed" && strings.Contains(string(e.Data), "[")
	}
	if !removed {
		t.Fatal("no models.removed")
	}
}

// A delete whose preview went stale is refused: nothing goes that the person
// didn't see.
func TestAStaleDeleteIsRefused(t *testing.T) {
	f := newFixture(t)
	f.bin()
	f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
	f.scan(t)
	m := f.byRel(t, "loras/moon.safetensors")
	plan, err := f.l.DeletePreview(t.Context(), ids(m.ID))
	if err != nil {
		t.Fatal(err)
	}
	// Its drive's Recycle Bin gone since: what would go to it would go for good.
	f.l.hasTrash = func(string) bool { return false }
	_, err = f.l.Delete(t.Context(), ids(m.ID), plan.Confirm, true)
	wantCode(t, err, "stale")
	f.l.hasTrash = func(string) bool { return true }
	f.file(t, "models/loras/moon.preview.png", []byte("new since"))
	_, err = f.l.Delete(t.Context(), ids(m.ID), plan.Confirm, false)
	wantCode(t, err, "stale")
	_, err = f.l.Delete(t.Context(), ids(m.ID), "", false)
	wantCode(t, err, "stale")
	if files := f.files(t, "models"); len(files) != 2 {
		t.Fatalf("files %q", files)
	}
}

// The model goes first: when it can't, the files beside it stay too.
func TestAModelThatCantGoKeepsItsFiles(t *testing.T) {
	f := newFixture(t)
	bin := f.bin()
	f.l.trash = func(paths []string) ([]string, error) {
		if strings.HasSuffix(paths[0], "stuck.safetensors") {
			return nil, errors.New("refused")
		}
		return bin.send(paths)
	}
	f.add(t, "models")
	f.file(t, "models/loras/stuck.safetensors", loraBytes(1, 64))
	f.file(t, "models/loras/stuck.preview.png", []byte("picture"))
	f.file(t, "models/loras/fine.safetensors", loraBytes(2, 64))
	f.scan(t)
	_, got := f.deleted(t, Selection{Query: ptr("")}, false)
	if got.text != "Sent 1 model to the Recycle Bin. 1 wasn't deleted: stuck.safetensors, as it couldn't go to the Recycle Bin." || got.kind != "models.deleted" {
		t.Fatalf("activity %s %q", got.kind, got.text)
	}
	if files := f.files(t, "models"); !slices.Equal(files, []string{"loras/stuck.preview.png", "loras/stuck.safetensors"}) {
		t.Fatalf("files %q", files)
	}
	if rels := f.rels(t); !slices.Equal(rels, []string{"loras/stuck.safetensors"}) {
		t.Fatalf("models %q", rels)
	}
}

// A file the Recycle Bin said it took but left is checked for: its model
// stays, row and all, and its entry isn't one of a thing done.
func TestADeleteChecksTheFilesWent(t *testing.T) {
	f := newFixture(t)
	f.bin()
	f.l.trash = func([]string) ([]string, error) { return nil, nil } // says it took them, takes none
	f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
	f.scan(t)
	_, got := f.deleted(t, Selection{Query: ptr("")}, false)
	if got.text != "No model was deleted. 1 wasn't deleted: moon.safetensors, as it couldn't go to the Recycle Bin." || got.kind != "models.stayed" {
		t.Fatalf("activity %s %q", got.kind, got.text)
	}
	f.byRel(t, "loras/moon.safetensors")
}

// A file of a model at a path too long for the Recycle Bin, its own or one
// beside it, keeps the model and all its files, and the delete says why,
// naming the file: the Recycle Bin would take the rest and leave it, and the
// preview had it going there, as its drive has one.
func TestAPathTooLongForTheRecycleBinKeepsTheModel(t *testing.T) {
	for name, long := range map[string]string{
		"the model":  "moon.safetensors",
		"its record": "moon.safetensors.json",
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			bin := f.bin()
			tooLong := func(p string) bool { return filepath.Base(p) == long }
			// As the shell does: it names each file before any goes.
			f.l.trashLong, f.l.trash = tooLong, func(paths []string) ([]string, error) {
				for _, p := range paths {
					if tooLong(p) {
						return nil, fmt.Errorf("fsx: %s: %w", p, fsx.ErrPathTooLong)
					}
				}
				return bin.send(paths)
			}
			f.add(t, "models")
			f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
			f.file(t, "models/loras/moon.preview.png", []byte("picture"))
			f.file(t, "models/loras/moon.safetensors.json", []byte("{}"))
			f.scan(t)
			_, got := f.deleted(t, Selection{Query: ptr("")}, false)
			whose := "its path"
			if long != "moon.safetensors" {
				whose = "the path of " + long
			}
			if want := "No model was deleted. 1 wasn't deleted: moon.safetensors, as " + whose + " is too long for the Recycle Bin: shorten a folder's name, then delete it again."; got.text != want || got.kind != "models.stayed" {
				t.Fatalf("activity %s %q", got.kind, got.text)
			}
			if files := f.files(t, "models"); len(files) != 3 || len(bin.paths) != 0 {
				t.Fatalf("files %q, sent %q", files, bin.paths)
			}
			f.byRel(t, "loras/moon.safetensors")
		})
	}
}

// A drive without a Recycle Bin says so in the preview; its files go for
// good only when the person says so.
func TestFilesWithoutARecycleBinGoOnlyForGood(t *testing.T) {
	f := newFixture(t)
	bin := f.bin()
	f.l.hasTrash = func(string) bool { return false }
	f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
	f.scan(t)
	m := f.byRel(t, "loras/moon.safetensors")
	plan, got := f.deleted(t, ids(m.ID), false)
	if plan.ForGood != 1 || !plan.Models[0].Files[0].ForGood {
		t.Fatalf("the preview %+v", plan)
	}
	if !strings.Contains(got.text, "its drive has no Recycle Bin") || len(f.files(t, "models")) != 1 {
		t.Fatalf("without saying so: %q, files %q", got.text, f.files(t, "models"))
	}
	_, got = f.deleted(t, ids(m.ID), true)
	if got.text != "Permanently deleted 1 model." || len(f.files(t, "models")) != 0 || len(bin.paths) != 0 {
		t.Fatalf("for good: %q, files %q, in the bin %q", got.text, f.files(t, "models"), bin.paths)
	}
}

// A plan of many deletes previews each model as deleting it alone would:
// two names of one file each say the other keeps its bytes, though both are
// asked for at once, and a model not here isn't answered (review finding
// 13, where a Tend plan previewed its deletes one by one).
func TestEachDeletePreviewIsTheModelsAlone(t *testing.T) {
	f := newFixture(t)
	f.bin()
	f.add(t, "models")
	f.file(t, "models/a/m.safetensors", loraBytes(1, 64))
	if err := os.MkdirAll(filepath.Join(f.dir, "models", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(f.dir, "models", "a", "m.safetensors"), filepath.Join(f.dir, "models", "b", "m.safetensors")); err != nil {
		t.Skip("no hard links here:", err)
	}
	f.file(t, "models/loras/moon.safetensors", loraBytes(3, 64))
	f.file(t, "models/loras/moon.preview.png", []byte("beside it"))
	f.file(t, "models/loras/sun.safetensors", loraBytes(4, 64))
	f.scan(t)
	a, b := f.byRel(t, "a/m.safetensors"), f.byRel(t, "b/m.safetensors")
	moon, sun := f.byRel(t, "loras/moon.safetensors"), f.byRel(t, "loras/sun.safetensors")
	all := []int64{a.ID, b.ID, moon.ID, sun.ID, 999}
	got, err := f.l.DeletePreviews(t.Context(), all)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("%d previews: %+v", len(got), got)
	}
	for _, id := range all[:4] {
		alone, err := f.l.DeletePreview(t.Context(), ids(id))
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got[id], alone) {
			t.Errorf("model %d previewed with the others\n%+v\nalone\n%+v", id, got[id], alone)
		}
	}
	if got[a.ID].Models[0].Files[0].KeptBy != "m.safetensors" || got[a.ID].Frees != 0 || got[b.ID].Frees != 0 {
		t.Errorf("a hard link's previews: %+v, %+v", got[a.ID], got[b.ID])
	}
	if len(got[moon.ID].Models[0].Files) != 2 || got[moon.ID].Frees != got[moon.ID].Size {
		t.Errorf("moon's preview: %+v", got[moon.ID])
	}
}

// Another model keeps a deleted model's bytes only when it is, on disk now,
// the same file under another name: two rows with one file key aren't two
// names of a file when one folder is reached as two library folders (a link
// or junction to a folder already added), or when a key is another file's
// by now. The preview then counts the bytes as freed and names no keeper,
// and the delete is of the one file.
func TestOnlyAnotherNameOfAFileKeepsItsBytes(t *testing.T) {
	cases := []struct {
		name string
		make func(t *testing.T, f *fixture) (going row)
		kept string // the model the preview says keeps the bytes
	}{
		{"a hard link", func(t *testing.T, f *fixture) row {
			f.add(t, "models")
			a := f.file(t, "models/a/moon.safetensors", loraBytes(1, 64))
			if err := os.Link(a, filepath.Join(f.folder(t, "models/b"), "moon.safetensors")); err != nil {
				t.Skip("no hard links here:", err)
			}
			f.scan(t)
			return f.byRel(t, "b/moon.safetensors")
		}, "moon.safetensors"},
		{"a hard link beside it", func(t *testing.T, f *fixture) row {
			f.add(t, "models")
			a := f.file(t, "models/a/moon.safetensors", loraBytes(1, 64))
			if err := os.Link(a, filepath.Join(f.dir, "models", "a", "sun.safetensors")); err != nil {
				t.Skip("no hard links here:", err)
			}
			f.scan(t)
			return f.byRel(t, "a/sun.safetensors")
		}, "moon.safetensors"},
		{"one folder as two library folders", func(t *testing.T, f *fixture) row {
			f.add(t, "models")
			f.file(t, "models/moon.safetensors", loraBytes(1, 64))
			alias := filepath.Join(f.dir, "alias")
			if err := os.Symlink(filepath.Join(f.dir, "models"), alias); err != nil {
				t.Skip("no symbolic links here:", err)
			}
			// As a library made before such a folder was refused holds it.
			f.exec(t, `INSERT INTO roots (id, path, label, main, position, added_ms) VALUES ('r00000001', ?, 'alias', 0, 1, 0)`, alias)
			f.scan(t)
			for _, r := range f.rows(t) {
				if r.Root == "r00000001" {
					return r
				}
			}
			t.Fatalf("the file isn't listed under the second library folder: %q", f.rels(t))
			return row{}
		}, ""},
		{"a file key another file has now", func(t *testing.T, f *fixture) row {
			f.add(t, "models")
			f.file(t, "models/a/moon.safetensors", loraBytes(1, 64))
			f.file(t, "models/b/sun.safetensors", loraBytes(2, 64))
			f.scan(t)
			going := f.byRel(t, "b/sun.safetensors")
			f.exec(t, `UPDATE models SET file_key = ? WHERE rel_path = 'a/moon.safetensors'`, going.Key)
			return going
		}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			bin := f.bin()
			going := c.make(t, f)
			var twin int
			if err := f.db.Read().QueryRow(`SELECT count(*) FROM models WHERE file_key = ? AND id <> ?`, going.Key, going.ID).Scan(&twin); err != nil || twin != 1 {
				t.Fatalf("%d other rows with its file key, %v; want 1", twin, err)
			}
			many, err := f.l.DeletePreviews(t.Context(), []int64{going.ID})
			if err != nil {
				t.Fatal(err)
			}
			plan, _ := f.deleted(t, ids(going.ID), false)
			if !reflect.DeepEqual(many[going.ID], plan) {
				t.Errorf("a plan's preview %+v\nthe delete's %+v", many[going.ID], plan)
			}
			frees := plan.Size
			if c.kept != "" {
				frees = 0
			}
			if got := plan.Models[0].Files[0].KeptBy; got != c.kept || plan.Frees != frees {
				t.Errorf("the preview says it is kept by %q and frees %d of %d bytes; want %q and %d", got, plan.Frees, plan.Size, c.kept, frees)
			}
			if len(bin.paths) != 1 {
				t.Errorf("went to the Recycle Bin: %q", bin.paths)
			}
			// The other row stays: its file is there still, or the next scan
			// says it is missing.
			f.scan(t)
			state := "present"
			if c.name == "one folder as two library folders" {
				state = "missing"
			}
			if rows := f.rows(t); len(rows) != 1 || rows[0].State != state {
				t.Errorf("the rows left: %q; want the other one, %s", f.rels(t), state)
			}
		})
	}
}

// A model in the Recycle Bin has no row while the delete goes on to the
// next, so a delete the app dies in leaves none come back as missing (review
// finding 20).
func TestADeletedModelsRowGoesWhileTheDeleteGoesOn(t *testing.T) {
	// In a bubble: the time a model waits is the bubble's, not a clock that
	// on Windows moves in ticks.
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t)
		bin := f.bin()
		f.add(t, "models")
		for i, name := range []string{"a", "b", "c"} {
			f.file(t, "models/loras/"+name+".safetensors", loraBytes(byte(i+1), 64))
		}
		f.scan(t)
		a := f.byRel(t, "loras/a.safetensors")
		var rowsLeft []int
		f.l.trash = func(paths []string) ([]string, error) {
			switch {
			case strings.HasSuffix(paths[0], "b.safetensors"):
				time.Sleep(f.l.heldFor) // b goes slowly: a's row has waited its second
			case strings.HasSuffix(paths[0], "c.safetensors"):
				var n int
				f.db.Read().QueryRow(`SELECT count(*) FROM models WHERE id = ?`, a.ID).Scan(&n)
				rowsLeft = append(rowsLeft, n)
			}
			return bin.send(paths)
		}
		f.deleted(t, Selection{Query: ptr("")}, false)
		if !slices.Equal(rowsLeft, []int{0}) {
			t.Fatalf("a's rows while c went: %v", rowsLeft)
		}
	})
}

// A model deleted takes its keeps and its Undo with it: SQLite gives the
// next new model its id, which would inherit them (#132, answer 6;
// library-core#1).
func TestADeletedModelLeavesNoKeepOrUndoToItsId(t *testing.T) {
	f := newFixture(t)
	f.bin()
	root := f.add(t, "models")
	f.file(t, "models/loras/a.safetensors", loraBytes(1, 64))
	f.scan(t)
	a := f.byRel(t, "loras/a.safetensors")
	moved := f.move(t, ids(a.ID), to(root, "loras/SDXL"))
	if moved.ref["undo"] != 1 {
		t.Fatalf("no Undo: %+v", moved)
	}
	f.exec(t, `INSERT INTO tend_kept (kind, key, kept_ms) VALUES ('space', ?1, 1), ('missing', ?1, 1)`, fmt.Sprint(a.ID))
	f.deleted(t, ids(a.ID), false)
	f.file(t, "models/loras/c.safetensors", loraBytes(3, 64))
	f.scan(t)
	if c := f.byRel(t, "loras/c.safetensors"); c.ID != a.ID {
		t.Fatalf("the new model has id %d, not %d: the test shows nothing", c.ID, a.ID)
	}
	var kept int
	if err := f.db.Read().QueryRow(`SELECT count(*) FROM tend_kept WHERE key = ?`, fmt.Sprint(a.ID)).Scan(&kept); err != nil || kept != 0 {
		t.Fatalf("%d keeps left, %v", kept, err)
	}
	_, err := f.l.UndoMove(t.Context(), moved.job.ID)
	wantCode(t, err, "not_found")
	if files := f.files(t, "models"); !slices.Equal(files, []string{"loras/c.safetensors"}) {
		t.Fatalf("files %q", files)
	}
}

// holdDisk holds the disk lane with a job of the person's, so the next one
// waits; release lets it run.
func (f *fixture) holdDisk(t testing.TB) (release func()) {
	t.Helper()
	gate, started := make(chan struct{}), make(chan struct{})
	if _, err := f.jobs.Add(t.Context(), jobs.Spec{Kind: "hold", Lane: jobs.Disk, Title: "hold", ByPerson: true},
		func(context.Context, *jobs.Task) error { close(started); <-gate; return nil }); err != nil {
		t.Fatal(err)
	}
	<-started
	return func() { close(gate) }
}

// Each file is looked at again just before it goes, not only when the job
// starts: a delete of many models is at work long after its check. A file
// written at a model's name while the one before it went, never shown in
// the preview, went too: for good, on a drive without a Recycle Bin.
func TestADeleteLeavesAFileChangedWhileItRan(t *testing.T) {
	f := newFixture(t)
	bin := f.bin()
	f.l.hasTrash = func(dir string) bool { return !strings.Contains(dir, "nobin") }
	f.add(t, "models")
	f.file(t, "models/a/one.safetensors", loraBytes(1, 64))
	two := f.file(t, "models/nobin/two.safetensors", loraBytes(2, 64))
	f.scan(t)
	one, m2 := f.byRel(t, "a/one.safetensors"), f.byRel(t, "nobin/two.safetensors")
	other := loraBytes(9, 4096)
	f.l.trash = func(paths []string) ([]string, error) {
		// While the first model goes, another app writes the second's file.
		if err := os.WriteFile(two, other, 0o644); err != nil {
			t.Fatal(err)
		}
		return bin.send(paths)
	}
	_, got := f.deleted(t, ids(one.ID, m2.ID), true)
	if want := "Sent 1 model to the Recycle Bin. 1 wasn't deleted: two.safetensors, as it changed after the delete was confirmed."; got.text != want {
		t.Errorf("activity %q\nwant %q", got.text, want)
	}
	if b, err := os.ReadFile(two); err != nil || !bytes.Equal(b, other) {
		t.Fatalf("the file written meanwhile: %v", err)
	}
	var n int
	if err := f.db.Read().QueryRow(`SELECT count(*) FROM models WHERE id = ?`, m2.ID).Scan(&n); err != nil || n != 1 {
		t.Errorf("its model left the library: %d rows, %v", n, err)
	}
}

// replacing are the ways another app may put a new file at a held file's
// name: renaming it aside first, or deleting it, the unkind way, where a new
// file may get the deleted one's inode number.
var replacing = []string{"renamed aside", "deleted"}

// replace puts data at name in place of the file there, as how says.
func replace(t *testing.T, how, name string, data []byte) {
	t.Helper()
	var err error
	if how == "deleted" {
		err = os.Remove(name)
	} else {
		err = os.Rename(name, name+".aside")
	}
	if err != nil {
		t.Error(err)
	}
	if err := os.WriteFile(name, data, 0o644); err != nil {
		t.Error(err)
	}
}

// replacedCases runs a test for each way of replacing a file, a delete to
// the Recycle Bin and one for good.
func replacedCases(t *testing.T, run func(t *testing.T, how string, forGood bool)) {
	for _, how := range replacing {
		for _, forGood := range []bool{false, true} {
			t.Run(how+map[bool]string{false: ", to the Recycle Bin", true: ", for good"}[forGood], func(t *testing.T) {
				run(t, how, forGood)
			})
		}
	}
}

// A file another app replaces after the delete looked at it and before it
// goes stays, and so does the model: the Recycle Bin takes a name, and took
// the new file the person never saw.
func TestADeleteLeavesAFilePutAtTheNameAfterItsCheck(t *testing.T) {
	replacedCases(t, func(t *testing.T, how string, forGood bool) {
		f := newFixture(t)
		bin := f.bin()
		f.l.hasTrash = func(string) bool { return !forGood }
		f.add(t, "models")
		moon := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
		f.scan(t)
		m := f.byRel(t, "loras/moon.safetensors")
		other := loraBytes(9, 4096)
		var once sync.Once
		f.l.step = func(s string) {
			if s == stepDeleteChecked {
				once.Do(func() { replace(t, how, moon, other) })
			}
		}
		_, got := f.deleted(t, ids(m.ID), forGood)
		if want := "No model was deleted. 1 wasn't deleted: moon.safetensors, as it changed after the delete was confirmed."; got.text != want {
			t.Errorf("activity %q\nwant %q", got.text, want)
		}
		if b, err := os.ReadFile(moon); err != nil || !bytes.Equal(b, other) || len(bin.paths) != 0 {
			t.Fatalf("the file put at its name went: %v, in the bin %q", err, bin.paths)
		}
		f.byRel(t, "loras/moon.safetensors")
	})
}

// A file replaced while the Recycle Bin takes the files by their names went
// in place of the one held: the model counts as changed, its row stays, and
// the new file is in the Recycle Bin, to be put back from there.
func TestADeleteTellsTheRecycleBinTookAnotherFile(t *testing.T) {
	for _, how := range replacing {
		t.Run(how, func(t *testing.T) {
			f := newFixture(t)
			bin := f.bin()
			f.add(t, "models")
			moon := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
			f.scan(t)
			m := f.byRel(t, "loras/moon.safetensors")
			f.l.trash = func(paths []string) ([]string, error) {
				replace(t, how, moon, loraBytes(9, 4096))
				return bin.send(paths)
			}
			_, got := f.deleted(t, ids(m.ID), false)
			if want := "No model was deleted. 1 wasn't deleted: moon.safetensors, as it changed after the delete was confirmed."; got.text != want {
				t.Errorf("activity %q\nwant %q", got.text, want)
			}
			if !slices.Equal(bin.paths, []string{moon}) {
				t.Errorf("in the bin %q", bin.paths)
			}
			f.byRel(t, "loras/moon.safetensors")
		})
	}
}

// Every file of a model is held from the one look before any goes, the ones
// beside it with its own: a picture replaced while the model's file is held
// keeps the model, the picture and its row, in a delete and in Maintenance's.
// The model went first, then the picture was looked at alone, and the
// delete said only that the model went.
func TestADeleteHoldsTheFilesBesideAModelWithIt(t *testing.T) {
	for _, how := range replacing {
		for _, tend := range []bool{false, true} {
			t.Run(how+map[bool]string{false: ", deleted", true: ", deleted by a plan"}[tend], func(t *testing.T) {
				f := newFixture(t)
				bin := f.bin()
				f.add(t, "models")
				f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
				picture := f.file(t, "models/loras/moon.preview.png", []byte("\x89PNG\r\n\x1a\n"))
				f.scan(t)
				m := f.byRel(t, "loras/moon.safetensors")
				other := []byte("\x89PNG\r\n\x1a\nanother picture")
				var once sync.Once
				f.l.step = func(s string) {
					if s == stepDeleteChecked {
						once.Do(func() { replace(t, how, picture, other) })
					}
				}
				want := "it changed after the delete was confirmed"
				var why string
				if tend {
					plans, err := f.l.DeletePreviews(t.Context(), []int64{m.ID})
					if err != nil {
						t.Fatal(err)
					}
					if why, err = f.l.DeleteChecked(t.Context(), m.ID, plans[m.ID].Confirm); err != nil {
						t.Fatal(err)
					}
				} else {
					_, got := f.deleted(t, ids(m.ID), false)
					why = strings.TrimSuffix(strings.TrimPrefix(got.text, "No model was deleted. 1 wasn't deleted: moon.safetensors, as "), ".")
				}
				if why != want {
					t.Errorf("why %q, want %q", why, want)
				}
				if len(bin.paths) != 0 {
					t.Errorf("in the bin %q", bin.paths)
				}
				if b, err := os.ReadFile(picture); err != nil || !bytes.Equal(b, other) {
					t.Errorf("the picture put at its name: %v", err)
				}
				f.byRel(t, "loras/moon.safetensors")
			})
		}
	}
}

// A note or adult mark saved once a delete has sent a model's files away,
// and before its row goes, leaves no record of ours where the model was: the
// change finds the model gone. It made a new record beside nothing (#356).
func TestAChangeAfterADeleteSentTheFilesWritesNoRecord(t *testing.T) {
	for _, tend := range []bool{false, true} {
		t.Run(map[bool]string{false: "deleted", true: "deleted by a plan"}[tend], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFixture(t)
				f.bin()
				f.add(t, "models")
				f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
				f.scan(t)
				m := f.byRel(t, "loras/moon.safetensors").ID
				_, errs := f.heldAt(t, stepDeleteDiscarded, func() {
					if !tend {
						f.deleted(t, ids(m), false)
						return
					}
					plans, err := f.l.DeletePreviews(t.Context(), []int64{m})
					if err != nil {
						t.Fatal(err)
					}
					if why, err := f.l.DeleteChecked(t.Context(), m, plans[m].Confirm); why != "" || err != nil {
						t.Errorf("stayed: %q, %v", why, err)
					}
				}, func() error {
					if _, err := f.l.ChangeModel(context.Background(), m, ModelChange{Note: ptr("late")}); !errors.Is(err, errNoModel) {
						return fmt.Errorf("a note: %v", err)
					}
					return nil
				}, func() error {
					if n, err := f.l.MarkAdult(context.Background(), ids(m), true); n != 0 || err != nil {
						return fmt.Errorf("marked adult: %d, %v", n, err)
					}
					return nil
				}, func() error {
					skipped, err := f.l.SetPersonal(context.Background(), []PersonalChange{{ID: m, To: Personal{Note: "restored"}}})
					if !slices.Equal(skipped, []int64{m}) || err != nil {
						return fmt.Errorf("restored: skipped %v, %v", skipped, err)
					}
					return nil
				})
				for _, err := range errs {
					if err != nil {
						t.Error(err)
					}
				}
				left, err := os.ReadDir(filepath.Join(f.dir, "models", "loras"))
				if err != nil || len(left) != 0 {
					t.Fatalf("left where the model was: %v, %v", left, err)
				}
				if f.l.personal.isGone(m) {
					t.Error("still marked gone once its row went")
				}
			})
		})
	}
}

// A delete of many looks for each model's record again at its turn: a note
// saved on a later model while an earlier one goes makes a record of ours,
// which goes with the model, note and all; for good, where there is no
// Recycle Bin, it keeps the model, as a changed file does, since the person
// never saw it. Another tool's file made meanwhile is as the plan had it:
// not there. The record stayed beside nothing (#362).
func TestADeleteTakesARecordMadeWhileAnEarlierModelWent(t *testing.T) {
	for _, made := range []string{"a note", "a note, for good", "another tool's .json"} {
		t.Run(made, func(t *testing.T) {
			f := newFixture(t)
			bin := f.bin()
			forGood := made == "a note, for good"
			if forGood {
				f.l.hasTrash = func(string) bool { return false }
			}
			f.add(t, "models")
			f.file(t, "models/loras/a.safetensors", loraBytes(1, 64))
			f.file(t, "models/loras/b.safetensors", loraBytes(2, 64))
			f.scan(t)
			a, b := f.byRel(t, "loras/a.safetensors").ID, f.byRel(t, "loras/b.safetensors").ID
			var once sync.Once
			f.l.step = func(s string) {
				if s == stepDeleteDiscarded {
					once.Do(func() { // a has gone; b is next
						if made == "another tool's .json" {
							f.file(t, "models/loras/b.safetensors.json", []byte(`{"description": "theirs"}`))
						} else if _, err := f.l.ChangeModel(context.Background(), b, ModelChange{Note: ptr("late")}); err != nil {
							t.Errorf("the note: %v", err)
						}
					})
				}
			}
			_, got := f.deleted(t, ids(a, b), forGood)
			f.l.step = nil
			want := map[string]string{
				"a note":               "Sent 2 models to the Recycle Bin.",
				"a note, for good":     "Permanently deleted 1 model. 1 wasn't deleted: b.safetensors, as it changed after the delete was confirmed.",
				"another tool's .json": "Sent 2 models to the Recycle Bin.",
			}[made]
			if got.text != want {
				t.Errorf("activity %q\nwant %q", got.text, want)
			}
			left := f.ls(t, "models/loras")
			switch made {
			case "a note, for good":
				if !slices.Equal(left, []string{"b.safetensors", "b.safetensors.json"}) {
					t.Errorf("left %q", left)
				}
				f.byRel(t, "loras/b.safetensors")
				return
			case "another tool's .json":
				if !slices.Equal(left, []string{"b.safetensors.json"}) {
					t.Errorf("left %q", left)
				}
				return
			}
			if len(left) != 0 || len(f.rows(t)) != 0 {
				t.Errorf("left where the models were %q, %d rows", left, len(f.rows(t)))
			}
			i := slices.Index(bin.paths, filepath.Join(f.dir, "models", "loras", "b.safetensors.json"))
			if i < 0 {
				t.Fatalf("in the bin %q", bin.paths)
			}
			rec, err := sidecar.ReadRecord(filepath.Join(bin.dir, fmt.Sprintf("%d-b.safetensors.json", i)))
			if err != nil || rec.Note != "late" {
				t.Errorf("the record in the bin: %+v, %v", rec, err)
			}
		})
	}
}

// At a model's turn a delete looks again only at a present model: a missing
// one has no note or identify writing for it, so a file and our record found
// at its name since are another's, and stay; its row goes. They went to the
// Recycle Bin, record and all, the file left (#362's review).
func TestADeleteOfAMissingModelLeavesWhatCameAtItsName(t *testing.T) {
	f := newFixture(t)
	f.bin()
	f.add(t, "models")
	f.file(t, "models/loras/a.safetensors", loraBytes(1, 64))
	x := f.file(t, "models/loras/x.safetensors", loraBytes(2, 64))
	f.scan(t)
	if err := os.Remove(x); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	a, m := f.byRel(t, "loras/a.safetensors").ID, f.byRel(t, "loras/x.safetensors").ID
	var once sync.Once
	f.l.step = func(s string) {
		if s == stepDeleteDiscarded {
			once.Do(func() { // a has gone; x is next
				f.file(t, "models/loras/x.safetensors", loraBytes(3, 64))
				f.withRecord(t, "models/loras/x.safetensors", "another's")
			})
		}
	}
	_, got := f.deleted(t, ids(a, m), false)
	f.l.step = nil
	if want := "Sent 2 models to the Recycle Bin."; got.text != want {
		t.Errorf("activity %q, want %q", got.text, want)
	}
	if left := f.ls(t, "models/loras"); !slices.Equal(left, []string{"x.safetensors", "x.safetensors.json"}) {
		t.Errorf("left %q", left)
	}
	if n := len(f.rows(t)); n != 0 {
		t.Errorf("%d rows left", n)
	}
}

// An identify of a model while a delete works through the ones before it
// writes a .civitai.info the plan didn't list, which keeps the model, as a
// changed file does, with its records on or off: the person didn't see it,
// and it would stay beside nothing (#362's review).
func TestADeleteLeavesAModelIdentifiedWhileItRan(t *testing.T) {
	for _, records := range []bool{true, false} {
		t.Run(map[bool]string{true: "records on", false: "records off"}[records], func(t *testing.T) {
			f := newFixture(t)
			f.bin()
			f.l.opts.WriteRecords = func() bool { return records }
			f.add(t, "models")
			f.file(t, "models/loras/a.safetensors", loraBytes(1, 64))
			f.file(t, "models/loras/b.safetensors", loraBytes(2, 64<<10))
			f.scan(t)
			a := f.byRel(t, "loras/a.safetensors").ID
			b, sum := f.hashed(t, "loras/b.safetensors")
			var once sync.Once
			f.l.step = func(s string) {
				if s == stepDeleteDiscarded {
					once.Do(func() {
						if why, err := f.l.Identify(context.Background(), b, knownFile(sum), sum, true); why != "" || err != nil {
							t.Errorf("not identified: %q, %v", why, err)
						}
					})
				}
			}
			_, got := f.deleted(t, ids(a, b), false)
			f.l.step = nil
			if want := "Sent 1 model to the Recycle Bin. 1 wasn't deleted: b.safetensors, as it changed after the delete was confirmed."; got.text != want {
				t.Errorf("activity %q\nwant %q", got.text, want)
			}
			want := []string{"b.civitai.info", "b.safetensors"}
			if records {
				want = append(want, "b.safetensors.json")
			}
			if left := f.ls(t, "models/loras"); !slices.Equal(left, want) {
				t.Errorf("left %q, want %q", left, want)
			}
		})
	}
}

// Our record a delete finds at a model's turn is held and checked by its
// size and time as it found it: one another app put at its name after that
// keeps the model, as a changed file does (#362's review).
func TestADeleteLeavesARecordReplacedAfterItsLook(t *testing.T) {
	f := newFixture(t)
	bin := f.bin()
	f.add(t, "models")
	f.file(t, "models/loras/a.safetensors", loraBytes(1, 64))
	f.file(t, "models/loras/b.safetensors", loraBytes(2, 64))
	f.scan(t)
	a, b := f.byRel(t, "loras/a.safetensors").ID, f.byRel(t, "loras/b.safetensors").ID
	record := filepath.Join(f.dir, "models", "loras", "b.safetensors.json")
	var noted, replaced sync.Once
	f.l.step = func(s string) {
		if s == stepDeleteDiscarded {
			noted.Do(func() { f.changeAsPerson(t, b, `{"note": "late"}`) })
		}
	}
	f.l.trashLong = func(p string) bool { // as the delete holds b's files, after its look
		if p == record {
			replaced.Do(func() {
				f.file(t, "models/loras/b.safetensors.json", []byte(`{"description": "another app's, at its name"}`))
			})
		}
		return false
	}
	_, got := f.deleted(t, ids(a, b), false)
	f.l.step = nil
	if want := "Sent 1 model to the Recycle Bin. 1 wasn't deleted: b.safetensors, as it changed after the delete was confirmed."; got.text != want {
		t.Errorf("activity %q\nwant %q", got.text, want)
	}
	if slices.Contains(bin.paths, record) {
		t.Errorf("in the bin %q", bin.paths)
	}
}

// A record a note makes at a model's name, beside one of another case the
// plan listed, is another file where names keep their case: it goes with
// the model. Told apart by lower-casing, it was taken for the planned one and
// left beside nothing (#362's review).
func TestADeleteTellsARecordOfAnotherCaseByItsFile(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		t.Skip("names fold case here")
	}
	f := newFixture(t)
	bin := f.bin()
	f.add(t, "models")
	f.file(t, "models/loras/Alpha.safetensors", loraBytes(1, 64))
	f.file(t, "models/loras/Foo.safetensors", loraBytes(2, 64))
	if _, err := sidecar.WriteRecord(filepath.Join(f.dir, "models", "loras", "foo.safetensors.json"), sidecar.Record{Filename: "Foo.safetensors"}); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	a, m := f.byRel(t, "loras/Alpha.safetensors").ID, f.byRel(t, "loras/Foo.safetensors").ID
	var once sync.Once
	f.l.step = func(s string) {
		if s == stepDeleteDiscarded {
			once.Do(func() { f.changeAsPerson(t, m, `{"note": "late"}`) })
		}
	}
	plan, got := f.deleted(t, ids(a, m), false)
	f.l.step = nil
	if plan.Files != 3 || got.text != "Sent 2 models to the Recycle Bin." {
		t.Errorf("%d files planned; activity %q", plan.Files, got.text)
	}
	if left := f.ls(t, "models/loras"); len(left) != 0 {
		t.Errorf("left %q; in the bin %q", left, bin.paths)
	}
}

// Two models that share a stem, deleted together, go together: the picture
// of their stem, which neither's plan listed, stays. Once the first had gone
// the second was listed again and took the picture for a new file
// (#362's review).
func TestADeleteOfModelsSharingAStemTakesThemBoth(t *testing.T) {
	f := newFixture(t)
	f.bin()
	f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(3, 64))
	f.file(t, "models/loras/moon.ckpt", loraBytes(4, 64))
	f.file(t, "models/loras/moon.preview.png", []byte("\x89PNG\r\n\x1a\n"))
	f.scan(t)
	a, b := f.byRel(t, "loras/moon.safetensors").ID, f.byRel(t, "loras/moon.ckpt").ID
	_, got := f.deleted(t, ids(a, b), false)
	if want := "Sent 2 models to the Recycle Bin."; got.text != want {
		t.Errorf("activity %q, want %q", got.text, want)
	}
	if left := f.ls(t, "models/loras"); !slices.Equal(left, []string{"moon.preview.png"}) {
		t.Errorf("left %q", left)
	}
}

// A delete of many models in one folder lists it for its plan, as it is
// asked for and as its job starts, not again for each model: 3,000 models in a folder of 12,000
// files took 25 s where each listed it, half a second where not (#362's
// review).
func TestADeleteOfManyInOneFolderListsItOnce(t *testing.T) {
	f := newFixture(t)
	f.bin()
	f.add(t, "models")
	const n = 20
	for i := range n {
		f.file(t, fmt.Sprintf("models/loras/m%02d.safetensors", i), loraBytes(byte(i), 64))
		f.file(t, fmt.Sprintf("models/loras/m%02d.preview.png", i), []byte("\x89PNG\r\n\x1a\n"))
		f.file(t, fmt.Sprintf("models/loras/keep%02d.safetensors", i), loraBytes(byte(i), 4000))
	}
	f.scan(t)
	var sel []int64
	for _, r := range f.rows(t) {
		if strings.HasPrefix(r.Rel, "loras/m") {
			sel = append(sel, r.ID)
		}
	}
	plan, err := f.l.DeletePreview(t.Context(), Selection{IDs: sel})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	reads := 0
	was := readDir
	readDir = func(dir string) ([]os.DirEntry, error) {
		if filepath.Base(dir) == "loras" {
			mu.Lock()
			reads++
			mu.Unlock()
		}
		return was(dir)
	}
	t.Cleanup(func() { readDir = was })
	f.events()
	j, err := f.l.Delete(t.Context(), Selection{IDs: sel}, plan.Confirm, false)
	if err != nil {
		t.Fatal(err)
	}
	got := f.waitMove(t, j)
	mu.Lock()
	defer mu.Unlock()
	if want := fmt.Sprintf("Sent %d models to the Recycle Bin.", n); reads != 2 || got.text != want {
		t.Errorf("the folder listed %d times; %q", reads, got.text)
	}
}

// A delete stopped while its job reads its plan, which a stop doesn't cut
// short, still says in Activity that it stopped. Reading the library folders
// for the delete's look at each record ended it with no entry (#362's
// review).
func TestADeleteStoppedAsItStartsSaysSo(t *testing.T) {
	f := newFixture(t)
	f.bin()
	f.add(t, "models")
	f.file(t, "models/loras/a.safetensors", loraBytes(1, 64))
	f.scan(t)
	a := f.byRel(t, "loras/a.safetensors").ID
	plan, err := f.l.DeletePreview(t.Context(), ids(a))
	if err != nil {
		t.Fatal(err)
	}
	release := f.holdDisk(t)
	f.events()
	j, err := f.l.Delete(t.Context(), ids(a), plan.Confirm, false)
	if err != nil {
		t.Fatal(err)
	}
	f.l.hasTrash = func(string) bool { // as the job reads its plan
		f.jobs.Stop(context.Background(), j.ID)
		return true
	}
	release()
	got := f.waitMove(t, j)
	if got.text != "Stopped. No model was deleted." || got.kind != "models.stayed" {
		t.Errorf("the job %s; its entry %q (%s)", got.job.State, got.text, got.kind)
	}
	f.byRel(t, "loras/a.safetensors")
}

// An identify or a restore that gets the model's lock only once a delete has
// sent its files away and removed its row, its gone mark cleared, writes
// nothing where the model was: not when the row is gone, nor when a new
// model has taken its id meanwhile (SQLite gives a removed top id to the
// next), in another folder or as a new file at the same place. The identify
// wrote the deleted file's record and .civitai.info there, and the restore
// the record it kept over the new model's own: the row was asked of by its
// id alone, or not at all. (A read again asks of the row itself first.)
func TestAFillAfterADeleteRemovedTheRowWritesNothing(t *testing.T) {
	cases := []struct {
		name, newFile, want string
	}{
		{"the row gone", "", "it isn't in the library any more"},
		{"its id taken elsewhere", "models/checkpoints/new.safetensors", "it isn't where it was any more"},
		{"its id taken at its place", "models/loras/moon.safetensors", "its file changed since the last scan"},
	}
	for _, restore := range []bool{false, true} {
		for _, c := range cases {
			t.Run(map[bool]string{false: "identify", true: "restore"}[restore]+", "+c.name, func(t *testing.T) {
				f := newFixture(t)
				f.bin()
				var id int64
				var sum string
				if restore {
					id, sum, _ = f.identified(t)
				} else {
					f.add(t, "models")
					f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
					f.scan(t)
					id, sum = f.hashed(t, "loras/moon.safetensors")
				}
				plan, err := f.l.DeletePreview(t.Context(), ids(id))
				if err != nil {
					t.Fatal(err)
				}
				newRecord := `{"note": "the new file's own"}`
				deleted := func() { // the fill has looked; the delete runs to its end
					job, err := f.l.Delete(t.Context(), ids(id), plan.Confirm, false)
					if err != nil {
						t.Error(err)
						return
					}
					f.waitMove(t, job)
					if c.newFile == "" {
						return
					}
					f.file(t, c.newFile, loraBytes(9, 32<<10))
					f.file(t, strings.TrimSuffix(c.newFile, ".safetensors")+".safetensors.json", []byte(newRecord))
					f.scan(t)
					if got := f.byRel(t, strings.TrimPrefix(c.newFile, "models/")).ID; got != id {
						t.Fatalf("the new model is %d, not the deleted one's %d", got, id)
					}
				}
				var why string
				if restore {
					f.l.step = func(s string) {
						if s == stepRestoring {
							f.l.step = nil
							deleted()
						}
					}
					why, _, err = f.l.Restore(t.Context(), id)
					f.l.step = nil
				} else {
					f.l.kept = func() {
						f.l.kept = nil
						deleted()
					}
					why, err = f.l.Identify(t.Context(), id, knownFile(sum), sum, true)
				}
				if why != c.want || err != nil {
					t.Errorf("answered %q, %v; want %q", why, err, c.want)
				}
				want := []string{}
				if c.newFile == "models/loras/moon.safetensors" {
					want = []string{"moon.safetensors", "moon.safetensors.json"}
				}
				if left := f.ls(t, "models/loras"); !slices.Equal(left, want) {
					t.Errorf("left in models/loras %q, want %q", left, want)
				}
				if c.newFile != "" {
					rec := strings.TrimSuffix(c.newFile, ".safetensors") + ".safetensors.json"
					if b, err := os.ReadFile(filepath.Join(f.dir, filepath.FromSlash(rec))); err != nil || string(b) != newRecord {
						t.Errorf("the new model's record: %q, %v", b, err)
					}
				}
			})
		}
	}
}

// An identify or a read again that looked at a model's file before a delete
// sent it away writes no record or .civitai.info where the model was: under
// the model's lock it finds the model gone. Both were left beside nothing,
// and the identify said it went (#361).
func TestAFillAfterADeleteSentTheFilesWritesNothing(t *testing.T) {
	for _, again := range []bool{false, true} {
		t.Run(map[bool]string{false: "identify", true: "read again"}[again], func(t *testing.T) {
			f := newFixture(t)
			f.bin()
			var id int64
			var sum string
			if again {
				id, sum, _ = f.identified(t)
			} else {
				f.add(t, "models")
				f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
				f.scan(t)
				id, sum = f.hashed(t, "loras/moon.safetensors")
			}
			plan, err := f.l.DeletePreview(t.Context(), ids(id))
			if err != nil {
				t.Fatal(err)
			}
			discarded, goOn := make(chan struct{}), make(chan struct{})
			f.l.step = func(s string) {
				if s == stepDeleteDiscarded {
					close(discarded)
					<-goOn
				}
			}
			var job jobs.Job
			f.l.kept = func() { // the fill has looked; the delete sends the files away
				f.l.kept = nil
				var err error
				if job, err = f.l.Delete(t.Context(), ids(id), plan.Confirm, false); err != nil {
					t.Error(err)
					close(discarded)
					return
				}
				<-discarded
			}
			var why string
			if again {
				why, err = f.l.ReadAgain(t.Context(), id, redFile(sum), true)
			} else {
				why, err = f.l.Identify(t.Context(), id, knownFile(sum), sum, true)
			}
			close(goOn)
			m := f.waitMove(t, job)
			f.l.step = nil
			if want := "it isn't in the library any more"; why != want || err != nil {
				t.Errorf("answered %q, %v; want %q", why, err, want)
			}
			if want := "Sent 1 model to the Recycle Bin."; m.text != want {
				t.Errorf("the delete: %s %q", m.job.State, m.text)
			}
			left, err := os.ReadDir(filepath.Join(f.dir, "models", "loras"))
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range left {
				t.Errorf("left where the model was: %s", e.Name())
			}
			if n := len(f.rows(t)); n != 0 {
				t.Errorf("%d rows left", n)
			}
		})
	}
}

// A relink of a missing model to a file, as a delete of either has sent its
// files away (forced: both run on the disk lane), leaves both rows as they
// are: no record beside the file deleted, no row of a file still there gone
// with the missing model's. Only the missing model's mark was looked at, and
// after the merge (#361's review).
func TestARelinkAsADeleteSentEitherAwayLeavesThem(t *testing.T) {
	for _, deleting := range []string{"the file's model", "the missing model"} {
		t.Run(deleting, func(t *testing.T) {
			f := newFixture(t)
			f.bin()
			f.add(t, "models")
			f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
			f.scan(t)
			m := f.byRel(t, "loras/moon.safetensors").ID
			f.exec(t, `UPDATE models SET note = 'mine' WHERE id = ?`, m)
			f.moveAway(t, "models/loras/moon.safetensors", "models/other/moonlight.safetensors")
			f.scan(t)
			n := f.byRel(t, "other/moonlight.safetensors").ID
			var why string
			var err error
			var once sync.Once
			f.l.step = func(s string) {
				if s == stepDeleteDiscarded {
					once.Do(func() { why, err = f.l.Relink(context.Background(), m, n) })
				}
			}
			gone, stays, want := n, m, "the file found isn't one that may be it any more"
			if deleting == "the missing model" {
				gone, stays, want = m, n, "it isn't in the library any more"
			}
			f.deleted(t, ids(gone), false)
			f.l.step = nil
			if why != want || err != nil {
				t.Errorf("the relink answered %q, %v; want %q", why, err, want)
			}
			rows := f.rows(t)
			if len(rows) != 1 || rows[0].ID != stays {
				t.Errorf("rows %+v, want %d's alone", rows, stays)
			}
			if deleting == "the file's model" {
				if left := f.ls(t, "models/other"); len(left) != 0 {
					t.Errorf("left where the file was: %q", left)
				}
			} else if left := f.ls(t, "models/other"); !slices.Equal(left, []string{"moonlight.safetensors"}) {
				t.Errorf("in its folder %q", left)
			}
		})
	}
}

// A restore that looked at a model's file as a delete held it, and waited
// for the model's lock, finds the model gone once the delete has sent its
// files away, and says so: it writes nothing where the model was. It went on
// to find the file not there (#361's review).
func TestARestoreAsADeleteSendsTheFilesWritesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t)
		f.bin()
		id, _, _ := f.identified(t)
		plan, err := f.l.DeletePreview(t.Context(), ids(id))
		if err != nil {
			t.Fatal(err)
		}
		var why string
		early, errs := f.heldAt(t, stepDeleteChecked, func() {
			f.events()
			j, err := f.l.Delete(t.Context(), ids(id), plan.Confirm, false)
			if err != nil {
				t.Fatal(err)
			}
			f.waitMove(t, j)
		}, func() (err error) {
			why, _, err = f.l.Restore(context.Background(), id)
			return err
		})
		if early != 0 || errs[0] != nil || why != "it isn't in the library any more" {
			t.Errorf("%d ended before the delete went on; the restore answered %q, %v", early, why, errs[0])
		}
		if left := f.ls(t, "models/loras"); len(left) != 0 {
			t.Errorf("left where the model was: %q", left)
		}
	})
}

// Maintenance's delete reads its plan under the model's lock: a note saved
// as it starts, whose record wasn't written yet, is in what it reads, which
// isn't the plan any more, and the model stays with its record. Read before
// the lock, the plan matched and the record stayed beside nothing (#362's
// review).
func TestAPlansDeleteReadsTheModelUnderItsLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t)
		f.bin()
		f.add(t, "models")
		f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
		f.scan(t)
		m := f.byRel(t, "loras/moon.safetensors").ID
		plans, err := f.l.DeletePreviews(t.Context(), []int64{m})
		if err != nil {
			t.Fatal(err)
		}
		var why string
		early, errs := f.heldAt(t, stepPersonal, func() { f.changeModel(t, m, `{"note": "late"}`) },
			func() (err error) {
				why, err = f.l.DeleteChecked(context.Background(), m, plans[m].Confirm)
				return err
			})
		if early != 0 || errs[0] != nil || why != "its files changed since the plan was made" {
			t.Errorf("%d ended before the note's record; the delete answered %q, %v", early, why, errs[0])
		}
		if left := f.ls(t, "models/loras"); !slices.Equal(left, []string{"moon.safetensors", "moon.safetensors.json"}) {
			t.Errorf("left %q", left)
		}
	})
}

// An identify writes the .civitai.info under the model's lock with its
// record: a move waiting for the lock plans the model with both, and takes
// them. Written after the lock, it was left where the model was (#361).
func TestAnIdentifyWritesItsInfoBeforeAMovePlansTheModel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t)
		root := f.add(t, "models")
		f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
		f.scan(t)
		id, sum := f.hashed(t, "loras/moon.safetensors")
		early, errs := f.heldAt(t, stepFillingInfo, func() {
			f.l.Identify(t.Context(), id, knownFile(sum), sum, true)
		}, func() error {
			f.events()
			j, err := f.l.Move(context.Background(), ids(id), to(root, "elsewhere"))
			if err != nil {
				return err
			}
			if m := f.waitMove(t, j); m.job.State != jobs.Done {
				return fmt.Errorf("the move ended %s", m.job.State)
			}
			return nil
		})
		if early != 0 || errs[0] != nil {
			t.Errorf("%d moved before the .civitai.info was written: %v", early, errs[0])
		}
		if left := f.ls(t, "models/loras"); len(left) != 0 {
			t.Errorf("left where the model was: %q", left)
		}
		if moved := f.ls(t, "models/elsewhere"); !slices.Contains(moved, "moon.civitai.info") {
			t.Errorf("moved %q", moved)
		}
	})
}

// A model added while a delete goes on, which SQLite gives the id of a row
// the delete removed, is no model a delete sent away: a note and an adult
// mark are saved on it. It was answered as gone until the delete ended
// (#356's review).
func TestANewModelWithADeletedModelsIDIsntGone(t *testing.T) {
	f := newFixture(t)
	f.bin()
	root := f.add(t, "models")
	f.file(t, "models/loras/b.safetensors", loraBytes(2, 64))
	f.file(t, "models/loras/c.safetensors", loraBytes(3, 64))
	f.scan(t)
	f.file(t, "models/loras/a.safetensors", loraBytes(1, 64))
	f.scan(t)
	a, b, c := f.byRel(t, "loras/a.safetensors").ID, f.byRel(t, "loras/b.safetensors").ID, f.byRel(t, "loras/c.safetensors").ID
	f.l.heldFor = time.Nanosecond // each row goes before the next model
	n := 0
	var (
		added   int64
		err     error
		noteErr error
		marked  int
	)
	f.l.step = func(s string) {
		if s != stepDeleteDiscarded {
			return
		}
		if n++; n != 3 { // a, the top id, went first; b's row is gone too
			return
		}
		f.file(t, "models/checkpoints/new.safetensors", loraBytes(9, 64))
		if added, err = f.l.AddDownloaded(context.Background(), Downloaded{Folder: Folder{Root: root.ID, Path: "checkpoints"}, File: "new.safetensors"}); err != nil {
			return
		}
		_, noteErr = f.l.ChangeModel(context.Background(), added, ModelChange{Note: ptr("mine")})
		marked, _ = f.l.MarkAdult(context.Background(), ids(added), true)
	}
	f.deleted(t, ids(a, b, c), false)
	f.l.step = nil
	if err != nil || added != a {
		t.Fatalf("the new model is %d, not a's %d: %v", added, a, err)
	}
	if noteErr != nil || marked != 1 {
		t.Errorf("the new model's note: %v; marked adult: %d of 1", noteErr, marked)
	}
}

// A model whose folder can't be reached (a drive that isn't connected) has
// its file out of reach, not gone: a delete leaves its row, with its note,
// for when the drive is back. With the folder unread the delete found no
// file to send, removed the row and said the model went to the Recycle Bin.
func TestADeleteOnADriveThatIsntConnectedLeavesTheModel(t *testing.T) {
	f := newFixture(t)
	f.bin()
	// Its record is in a records folder that can be read: it stays too, and
	// isn't listed as going.
	mirror := t.TempDir()
	f.l.opts.Records = func() string { return mirror }
	f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
	rec := filepath.Join(mirror, "loras", "moon.safetensors.json")
	os.MkdirAll(filepath.Dir(rec), 0o755)
	if _, err := sidecar.WriteRecord(rec, sidecar.Record{Filename: "moon.safetensors"}); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	m := f.byRel(t, "loras/moon.safetensors")
	f.exec(t, `UPDATE models SET note = 'mine' WHERE id = ?`, m.ID)
	at, away := filepath.Join(f.dir, "models"), filepath.Join(f.dir, "unplugged")
	if err := os.Rename(at, away); err != nil {
		t.Fatal(err)
	}
	// The preview says it before the delete does: it listed no file for the
	// model, and nothing of why.
	pv, err := f.l.DeletePreview(t.Context(), ids(m.ID))
	if err != nil || len(pv.Models) != 1 || len(pv.Models[0].Files) != 0 || pv.Models[0].Stays != "its folder can't be read now, perhaps on a drive that isn't connected" {
		t.Errorf("the preview %+v, %v; want the model with no files and why it stays", pv.Models, err)
	}
	if pv.Files != 0 || pv.Size != 0 {
		t.Errorf("the preview counts %d files, %d bytes for a model that stays", pv.Files, pv.Size)
	}
	_, got := f.deleted(t, ids(m.ID), false)
	if want := "No model was deleted. 1 wasn't deleted: moon.safetensors, as its folder can't be read now, perhaps on a drive that isn't connected."; got.text != want {
		t.Errorf("activity %q\nwant %q", got.text, want)
	}
	if _, err := os.Stat(rec); err != nil {
		t.Errorf("its record in the records folder went: %v", err)
	}
	var note string
	if err := f.db.Read().QueryRow(`SELECT note FROM models WHERE id = ?`, m.ID).Scan(&note); err != nil || note != "mine" {
		t.Fatalf("its row: note %q, %v", note, err)
	}
	if _, err := os.Stat(filepath.Join(away, "loras", "moon.safetensors")); err != nil {
		t.Fatal(err)
	}
}

// A file that can't be found when its model's turn comes isn't a model that
// went. A delete of many runs on after a drive drops: each model on it stays
// in the library with what the person kept of it, its file out of reach, and
// one whose file alone was taken away meanwhile stays too, as changed.
func TestADeleteLeavesAModelWhoseFileCantBeFoundAtItsTurn(t *testing.T) {
	for _, c := range []struct {
		name, why string
		take      func(f *fixture) error // what happens once the first model went
	}{
		{"its drive went", awayWhy, func(f *fixture) error {
			return os.Rename(filepath.Join(f.dir, "models"), filepath.Join(f.dir, "unplugged"))
		}},
		{"its file went", changedWhy, func(f *fixture) error {
			os.Remove(filepath.Join(f.dir, "models", "a", "first.safetensors"))
			os.Remove(filepath.Join(f.dir, "models", "b", "second.safetensors"))
			return nil
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			bin := f.bin()
			f.add(t, "models")
			f.file(t, "models/a/first.safetensors", loraBytes(1, 64))
			f.file(t, "models/b/second.safetensors", loraBytes(2, 64))
			f.scan(t)
			first, second := f.byRel(t, "a/first.safetensors"), f.byRel(t, "b/second.safetensors")
			kept := map[int64]int64{first.ID: f.personal(t, first.ID), second.ID: f.personal(t, second.ID)}
			f.l.step = func(s string) {
				if s == stepDeleteDiscarded {
					f.l.step = nil
					if err := c.take(f); err != nil {
						t.Error(err)
					}
				}
			}
			_, got := f.deleted(t, ids(first.ID, second.ID), false)
			rows := f.rows(t)
			if len(bin.paths) != 1 || len(rows) != 1 || rows[0].State != "present" {
				t.Fatalf("went to the Recycle Bin %q, rows left %q; want one of each", bin.paths, f.rels(t))
			}
			stayed := rows[0]
			if want := "Sent 1 model to the Recycle Bin. 1 wasn't deleted: " + path.Base(stayed.Rel) + ", as " + c.why + "."; got.text != want {
				t.Errorf("activity %q\nwant %q", got.text, want)
			}
			f.stillPersonal(t, stayed.ID, kept[stayed.ID], "")
			if c.name == "its drive went" {
				if _, err := os.Stat(filepath.Join(f.dir, "unplugged", filepath.FromSlash(stayed.Rel))); err != nil {
					t.Errorf("its file on the drive that went: %v", err)
				}
			}
		})
	}
}

// A delete refused when its job starts, its plan changed while it waited,
// fails with why and writes no entry: the failure is told once, by itself.
func TestADeleteRefusedAsItStartsFailsWithoutAnEntry(t *testing.T) {
	f := newFixture(t)
	f.bin()
	f.add(t, "models")
	p := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
	f.scan(t)
	m := f.byRel(t, "loras/moon.safetensors")
	plan, err := f.l.DeletePreview(t.Context(), ids(m.ID))
	if err != nil {
		t.Fatal(err)
	}
	release := f.holdDisk(t)
	f.events()
	j, err := f.l.Delete(t.Context(), ids(m.ID), plan.Confirm, false)
	if err != nil {
		t.Fatal(err)
	}
	f.file(t, "models/loras/moon.preview.png", []byte("new since"))
	release()
	got := f.waitMove(t, j)
	if got.job.State != jobs.Failed || got.job.Error == nil || got.job.Error.Code != apperr.Stale || got.text != "" {
		t.Errorf("job %s %+v, activity %q", got.job.State, got.job.Error, got.text)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatal(err)
	}
}

// The files beside a model are looked at with it, before any goes: with the
// model's own file gone to the bin first, a picture rewritten meanwhile held
// back every file beside it, left alone with no model, and the delete said
// only that the model went.
func TestADeleteLeavesTheModelWhenAFileBesideItChanged(t *testing.T) {
	f := newFixture(t)
	bin := f.bin()
	f.add(t, "models")
	f.file(t, "models/a/one.safetensors", loraBytes(1, 64))
	moon := f.file(t, "models/loras/moon.safetensors", loraBytes(2, 64))
	picture := f.file(t, "models/loras/moon.preview.png", []byte("\x89PNG\r\n\x1a\n"))
	f.withRecord(t, "models/loras/moon.safetensors", "the person's note")
	f.scan(t)
	one, m := f.byRel(t, "a/one.safetensors"), f.byRel(t, "loras/moon.safetensors")
	f.l.trash = func(paths []string) ([]string, error) {
		// While the model before it goes, another app rewrites the picture.
		if err := os.WriteFile(picture, []byte("\x89PNG\r\n\x1a\nanother picture"), 0o644); err != nil {
			t.Fatal(err)
		}
		return bin.send(paths)
	}
	_, got := f.deleted(t, ids(one.ID, m.ID), false)
	if want := "Sent 1 model to the Recycle Bin. 1 wasn't deleted: moon.safetensors, as it changed after the delete was confirmed."; got.text != want {
		t.Errorf("activity %q\nwant %q", got.text, want)
	}
	if _, err := os.Stat(moon); err != nil {
		t.Fatalf("the model went without the files beside it: %v", err)
	}
	if at := f.byRel(t, "loras/moon.safetensors"); at.ID != m.ID {
		t.Errorf("its row is %d, not %d", at.ID, m.ID)
	}
}

// A folder that is there and can't be listed holds files that can't be told
// from here, as one on a drive that isn't connected does: read as empty, the
// model's row went and its file stayed.
func TestADeleteInAFolderThatCantBeListedLeavesTheModel(t *testing.T) {
	f := newFixture(t)
	f.bin()
	f.add(t, "models")
	p := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
	f.scan(t)
	m := f.byRel(t, "loras/moon.safetensors")
	dir := filepath.Dir(p)
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	if _, err := os.ReadDir(dir); err == nil {
		t.Skip("this user lists a folder whatever its mode (root, or Windows)")
	}
	_, got := f.deleted(t, ids(m.ID), false)
	os.Chmod(dir, 0o755)
	if want := "No model was deleted. 1 wasn't deleted: moon.safetensors, as its folder can't be read now, perhaps on a drive that isn't connected."; got.text != want {
		t.Errorf("activity %q\nwant %q", got.text, want)
	}
	if at := f.byRel(t, "loras/moon.safetensors"); at.ID != m.ID {
		t.Errorf("its row is %d, not %d", at.ID, m.ID)
	}
}

// A delete of many reaches a missing model as its row is: one relinked to a
// file found while the delete was on an earlier model is present now, and
// stays, its file with it. Only the row the person saw missing goes.
func TestADeleteLeavesAMissingModelRelinkedMeanwhile(t *testing.T) {
	f := newFixture(t)
	f.bin()
	f.add(t, "models")
	f.file(t, "models/loras/a.safetensors", loraBytes(2, 64<<10))
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
	f.scan(t)
	a := f.byRel(t, "loras/a.safetensors").ID
	m := f.byRel(t, "loras/moon.safetensors").ID
	f.moveAway(t, "models/loras/moon.safetensors", "models/other/moonlight.safetensors")
	f.scan(t)
	n := f.byRel(t, "other/moonlight.safetensors").ID
	var why string
	var err error
	var once sync.Once
	f.l.step = func(s string) {
		if s == stepDeleteDiscarded { // a's files have gone; moon's turn is next
			once.Do(func() { why, err = f.l.Relink(context.Background(), m, n) })
		}
	}
	f.deleted(t, ids(a, m), false)
	f.l.step = nil
	if why != "" || err != nil {
		t.Fatalf("the relink answered %q, %v", why, err)
	}
	rows := f.rows(t)
	if len(rows) != 1 || rows[0].ID != m || rows[0].Rel != "other/moonlight.safetensors" || rows[0].State != "present" {
		t.Fatalf("rows %+v, want %d's alone, at the file found", rows, m)
	}
	// The file, and the record the relink named it in.
	if left := f.ls(t, "models/other"); !slices.Equal(left, []string{"moonlight.safetensors", "moonlight.safetensors.json"}) {
		t.Errorf("in its folder %q", left)
	}
}
