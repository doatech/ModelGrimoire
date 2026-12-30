package library

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/sidecar"
)

// moved is what a move job said and sent.
type moved struct {
	job    jobs.Job
	text   string   // its Activity entry
	kind   string   // the entry's
	ref    jobs.Ref // the entry's
	events []events.Event
}

// waitMove waits for the job j to end, and answers it with its Activity
// entry and the events sent meanwhile.
func (f *fixture) waitMove(t testing.TB, j jobs.Job) moved {
	t.Helper()
	var out moved
	for deadline := time.After(time.Minute); ; {
		select {
		case e := <-f.sub.C():
			out.events = append(out.events, e)
			switch e.Type {
			case "activity.added":
				var a jobs.Entry
				if json.Unmarshal(e.Data, &a) == nil && a.Ref["job"] == j.ID {
					out.text, out.kind, out.ref = a.Text, a.Kind, a.Ref
				}
			case "job.done":
				if json.Unmarshal(e.Data, &out.job) == nil && out.job.ID == j.ID {
					return out
				}
			}
		case <-deadline:
			t.Fatalf("the move %d didn't end", j.ID)
		}
	}
}

// move moves the models a selection names and waits for it.
func (f *fixture) move(t testing.TB, sel Selection, dest Dest) moved {
	t.Helper()
	f.events()
	j, err := f.l.Move(t.Context(), sel, dest)
	if err != nil {
		t.Fatal(err)
	}
	m := f.waitMove(t, j)
	if m.job.State != jobs.Done {
		t.Fatalf("the move ended %s: %+v", m.job.State, m.job.Error)
	}
	return m
}

func ids(id ...int64) Selection { return Selection{IDs: id} }

func to(root Root, rel string) Dest { return Dest{Folder: &Folder{Root: root.ID, Path: rel}} }

// files lists the files under the test's folder rel, with forward slashes.
func (f *fixture) files(t testing.TB, rel string) []string {
	t.Helper()
	var out []string
	base := filepath.Join(f.dir, filepath.FromSlash(rel))
	filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			r, _ := filepath.Rel(base, p)
			out = append(out, filepath.ToSlash(r))
		}
		return nil
	})
	slices.Sort(out)
	return out
}

// personal gives a model a note in its record, a mark and a collection, which
// a move must keep.
func (f *fixture) personal(t testing.TB, id int64) int64 {
	t.Helper()
	c, err := f.l.AddCollection(t.Context(), "Kept "+time.Now().Format("150405.000000000"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.l.Collect(t.Context(), c.ID, ids(id), true); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `UPDATE models SET mark = 'keep' WHERE id = ?`, id)
	return c.ID
}

// stillPersonal checks a moved model kept its note, mark and collection.
func (f *fixture) stillPersonal(t testing.TB, id, collection int64, note string) {
	t.Helper()
	var gotNote, mark string
	var in bool
	err := f.db.Read().QueryRow(`SELECT note, mark, EXISTS (SELECT 1 FROM collection_models WHERE model_id = models.id AND collection_id = ?)
		FROM models WHERE id = ?`, collection, id).Scan(&gotNote, &mark, &in)
	if err != nil {
		t.Fatal(err)
	}
	if gotNote != note || mark != "keep" || !in {
		t.Fatalf("after the move: note %q, mark %q, in its collection %v", gotNote, mark, in)
	}
}

func (f *fixture) noJournal(t testing.TB) {
	t.Helper()
	var n int
	if err := f.db.Read().QueryRow(`SELECT count(*) FROM moves`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d moves left in the journal: %v", n, err)
	}
}

// withRecord writes our record beside a model, holding a note.
func (f *fixture) withRecord(t testing.TB, rel, note string) {
	t.Helper()
	if _, err := sidecar.WriteRecord(filepath.Join(f.dir, filepath.FromSlash(rel))+".json",
		sidecar.Record{Filename: filepath.Base(rel), Note: note}); err != nil {
		t.Fatal(err)
	}
}

func TestAMoveTakesTheModelAndTheFilesBesideIt(t *testing.T) {
	for _, across := range []bool{false, true} {
		name := "on one drive"
		if across {
			name = "across drives"
		}
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			if across {
				f.l.volumes = func(string, string) bool { return false }
			}
			root := f.add(t, "models")
			model := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 4096))
			f.withRecord(t, "models/loras/moon.safetensors", "my favourite")
			for _, name := range []string{"moon.civitai.info", "moon.preview.png", "moon.txt", "moon.metadata.json"} {
				f.file(t, "models/loras/"+name, []byte("{}"))
			}
			f.file(t, "models/loras/sun.safetensors", loraBytes(2, 64))
			old := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
			os.Chtimes(model, old, old)
			f.scan(t)
			m := f.byRel(t, "loras/moon.safetensors")
			c := f.personal(t, m.ID)

			got := f.move(t, ids(m.ID), to(root, "loras/SDXL"))
			if got.text != "Moved 1 model to loras / SDXL." {
				t.Fatalf("activity %q", got.text)
			}
			want := []string{"loras/SDXL/moon.civitai.info", "loras/SDXL/moon.metadata.json", "loras/SDXL/moon.preview.png",
				"loras/SDXL/moon.safetensors", "loras/SDXL/moon.safetensors.json", "loras/SDXL/moon.txt", "loras/sun.safetensors"}
			if files := f.files(t, "models"); !slices.Equal(files, want) {
				t.Fatalf("files %q", files)
			}
			after := f.byRel(t, "loras/SDXL/moon.safetensors")
			if after.ID != m.ID || after.FP != m.FP || after.Size != m.Size {
				t.Fatalf("moved %+v, was %+v", after, m)
			}
			if across == (after.Key == m.Key) {
				t.Fatalf("file key %s, was %s (a copy has another, a rename the same)", after.Key, m.Key)
			}
			if fi, err := os.Stat(filepath.Join(f.dir, "models/loras/SDXL/moon.safetensors")); err != nil || !fi.ModTime().Equal(old) {
				t.Fatalf("its time: %v, %v", fi.ModTime(), err)
			}
			f.stillPersonal(t, m.ID, c, "my favourite")
			f.noJournal(t)
			changed := false
			for _, e := range got.events {
				changed = changed || e.Type == "models.changed" && strings.Contains(string(e.Data), "[")
			}
			if !changed {
				t.Fatal("no models.changed for the moved model")
			}
			// A scan afterwards finds it where it is, as it is.
			for _, e := range f.scan(t) {
				if e.Type == "models.changed" || e.Type == "models.removed" {
					t.Fatalf("a scan after the move sent %s %s", e.Type, e.Data)
				}
			}
		})
	}
}

// No move writes over a file: a model whose name, in any case, or whose
// companion's name is taken where it goes stays where it was, and the rest
// go on.
func TestAMoveNeverOverwrites(t *testing.T) {
	for _, across := range []bool{false, true} {
		t.Run(map[bool]string{false: "on one drive", true: "across drives"}[across], func(t *testing.T) {
			f := newFixture(t)
			if across {
				f.l.volumes = func(string, string) bool { return false }
			}
			root := f.add(t, "models")
			for _, n := range []string{"a", "b", "c", "d"} {
				f.file(t, "models/loras/"+n+".safetensors", loraBytes(n[0], 64))
			}
			f.file(t, "models/loras/c.preview.png", []byte("c's picture"))
			f.file(t, "models/loras/SDXL/a.safetensors", []byte("another a"))
			f.file(t, "models/loras/SDXL/B.SAFETENSORS", []byte("another b"))
			f.file(t, "models/loras/SDXL/c.preview.png", []byte("another picture"))
			f.scan(t)
			var sel []int64
			for _, r := range f.rows(t) {
				if !strings.Contains(r.Rel, "SDXL") {
					sel = append(sel, r.ID)
				}
			}
			got := f.move(t, ids(sel...), to(root, "loras/SDXL"))
			if !strings.HasPrefix(got.text, "Moved 1 of 4 models to loras / SDXL. 3 stayed where they were: ") ||
				!strings.Contains(got.text, "a.safetensors, as a file called “a.safetensors” is in that folder") ||
				!strings.Contains(got.text, "b.safetensors, as a file called “b.safetensors” is in that folder") ||
				!strings.Contains(got.text, "c.safetensors, as a file called “c.preview.png” is in that folder") {
				t.Fatalf("activity %q", got.text)
			}
			want := []string{"loras/SDXL/B.SAFETENSORS", "loras/SDXL/a.safetensors", "loras/SDXL/c.preview.png", "loras/SDXL/d.safetensors",
				"loras/a.safetensors", "loras/b.safetensors", "loras/c.preview.png", "loras/c.safetensors"}
			if files := f.files(t, "models"); !slices.Equal(files, want) {
				t.Fatalf("files %q", files)
			}
			for rel, data := range map[string]string{"a.safetensors": "another a", "B.SAFETENSORS": "another b", "c.preview.png": "another picture"} {
				if b, _ := os.ReadFile(filepath.Join(f.dir, "models/loras/SDXL", rel)); string(b) != data {
					t.Fatalf("%s holds %q", rel, b)
				}
			}
			f.noJournal(t)
		})
	}
}

// A file beside a model named after a stem another model shares stays; our
// record, named after the model's whole name, goes with it.
func TestFilesOfAStemTwoModelsShareStay(t *testing.T) {
	f := newFixture(t)
	root := f.add(t, "models")
	f.file(t, "models/checkpoints/aurora.safetensors", loraBytes(1, 64))
	f.file(t, "models/checkpoints/aurora.ckpt", loraBytes(2, 64))
	f.file(t, "models/checkpoints/aurora.preview.png", []byte("picture"))
	f.withRecord(t, "models/checkpoints/aurora.safetensors", "")
	f.scan(t)
	m := f.byRel(t, "checkpoints/aurora.safetensors")
	f.move(t, ids(m.ID), to(root, "checkpoints/SDXL"))
	want := []string{"checkpoints/SDXL/aurora.safetensors", "checkpoints/SDXL/aurora.safetensors.json", "checkpoints/aurora.ckpt", "checkpoints/aurora.preview.png"}
	if files := f.files(t, "models"); !slices.Equal(files, want) {
		t.Fatalf("files %q", files)
	}
}

// Other tools' files stay when the settings say they don't move; our record
// always goes.
func TestOnlyOurRecordGoesWhenFilesBesideDontMove(t *testing.T) {
	f := newFixture(t)
	f.l.opts.MoveSidecars = func() bool { return false }
	root := f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
	f.file(t, "models/loras/moon.civitai.info", []byte("{}"))
	f.withRecord(t, "models/loras/moon.safetensors", "kept")
	f.scan(t)
	f.move(t, ids(f.byRel(t, "loras/moon.safetensors").ID), to(root, "loras/SDXL"))
	want := []string{"loras/SDXL/moon.safetensors", "loras/SDXL/moon.safetensors.json", "loras/moon.civitai.info"}
	if files := f.files(t, "models"); !slices.Equal(files, want) {
		t.Fatalf("files %q", files)
	}
}

// A sharded set moves whole, as one model.
func TestAShardedSetMovesWhole(t *testing.T) {
	for _, across := range []bool{false, true} {
		t.Run(map[bool]string{false: "on one drive", true: "across drives"}[across], func(t *testing.T) {
			f := newFixture(t)
			if across {
				f.l.volumes = func(string, string) bool { return false }
			}
			root := f.add(t, "models")
			for _, n := range []string{"1", "2", "3"} {
				f.file(t, "models/text_encoders/qwen-0000"+n+"-of-00003.safetensors", loraBytes(n[0], 64))
			}
			f.withRecord(t, "models/text_encoders/qwen-00001-of-00003.safetensors", "")
			f.scan(t)
			m := f.byRel(t, "text_encoders/qwen-00001-of-00003.safetensors")
			f.move(t, ids(m.ID), to(root, "text_encoders/Qwen"))
			want := []string{"text_encoders/Qwen/qwen-00001-of-00003.safetensors", "text_encoders/Qwen/qwen-00001-of-00003.safetensors.json",
				"text_encoders/Qwen/qwen-00002-of-00003.safetensors", "text_encoders/Qwen/qwen-00003-of-00003.safetensors"}
			if files := f.files(t, "models"); !slices.Equal(files, want) {
				t.Fatalf("files %q", files)
			}
			if after := f.byRel(t, "text_encoders/Qwen/qwen-00001-of-00003.safetensors"); after.ID != m.ID || after.Shards != 3 || after.Size != m.Size {
				t.Fatalf("the set %+v, was %+v", after, m)
			}
		})
	}
}

// A record in the records folder moves to the record's place for where the
// model goes: another library folder's part of the mirror here.
func TestARecordInTheRecordsFolderMoves(t *testing.T) {
	f := newFixture(t)
	mirror := t.TempDir()
	f.l.opts.Records = func() string { return mirror }
	main, other := f.add(t, "main"), f.add(t, "other")
	f.file(t, "main/loras/moon.safetensors", loraBytes(1, 64))
	rec := filepath.Join(mirror, "loras", "moon.safetensors.json")
	os.MkdirAll(filepath.Dir(rec), 0o755)
	if _, err := sidecar.WriteRecord(rec, sidecar.Record{Filename: "moon.safetensors", Note: "in the mirror"}); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	m := f.byRel(t, "loras/moon.safetensors")
	_ = main
	got := f.move(t, ids(m.ID), to(other, "loras"))
	if got.text != "Moved 1 model to other › loras." {
		t.Fatalf("activity %q", got.text)
	}
	if _, err := os.Stat(rec); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the record is still where it was: %v", err)
	}
	if r, err := sidecar.ReadRecord(filepath.Join(mirror, "@roots", "other", "loras", "moon.safetensors.json")); err != nil || r.Note != "in the mirror" {
		t.Fatalf("the record where it goes: %+v, %v", r, err)
	}
	if d := f.described(t, "loras/moon.safetensors"); d.Root != other.ID || !d.HasRecord || d.Note != "in the mirror" {
		t.Fatalf("moved %+v", d)
	}
	// Out of the library, it goes beside the model.
	out := f.folder(t, "archive")
	f.move(t, ids(m.ID), Dest{Path: out})
	if r, err := sidecar.ReadRecord(filepath.Join(out, "moon.safetensors.json")); err != nil || r.Note != "in the mirror" {
		t.Fatalf("the record out of the library: %+v, %v", r, err)
	}
	if _, err := os.Stat(filepath.Join(mirror, "@outside")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a record in the records folder for a model outside the library: %v", err)
	}
}

// Moving into a kind folder sets the kind, as a scan reads it there: unless
// the file's header, its service or the person says what it is.
func TestMovingIntoAKindFolderSetsTheKind(t *testing.T) {
	f := newFixture(t)
	root := f.add(t, "models")
	f.file(t, "models/other/x4.pth", []byte("not a pickle, so its header says nothing"))
	f.file(t, "models/other/moon.safetensors", loraBytes(1, 64))
	f.scan(t)
	pth, lora := f.byRel(t, "other/x4.pth"), f.byRel(t, "other/moon.safetensors")
	if pth.Kind == "upscaler" || lora.Kind != "lora" {
		t.Fatalf("before: %s, %s", pth.Kind, lora.Kind)
	}
	f.move(t, ids(pth.ID, lora.ID), to(root, "upscale_models"))
	if m := f.byRel(t, "upscale_models/x4.pth"); m.Kind != "upscaler" || m.From != "folder" {
		t.Fatalf("a model whose header says nothing: %s from %s", m.Kind, m.From)
	}
	if m := f.byRel(t, "upscale_models/moon.safetensors"); m.Kind != "lora" || m.From != "header" {
		t.Fatalf("a LoRA by its header: %s from %s", m.Kind, m.From)
	}
	f.exec(t, `UPDATE models SET kind = 'vae', kind_source = 'person' WHERE id = ?`, pth.ID)
	f.move(t, ids(pth.ID), to(root, "loras"))
	if m := f.byRel(t, "loras/x4.pth"); m.Kind != "vae" || m.From != "person" {
		t.Fatalf("the person's kind: %s from %s", m.Kind, m.From)
	}
}

// A move stopped while it copies leaves the model where it was, whole, and
// its copy goes.
func TestAStoppedMoveLeavesTheModelWhereItWas(t *testing.T) {
	f := newFixture(t)
	f.l.volumes = func(string, string) bool { return false }
	root := f.add(t, "models")
	f.sparse(t, "models/loras/big.safetensors", 64<<20)
	f.file(t, "models/loras/small.safetensors", loraBytes(1, 64))
	f.scan(t)
	big := f.byRel(t, "loras/big.safetensors")
	copying, stopped := make(chan struct{}), make(chan struct{})
	f.l.step = func(s string) {
		if s == stepCopying {
			copying <- struct{}{}
			<-stopped // the copy goes on once the job is stopped
		}
	}
	f.events()
	job, err := f.l.Move(t.Context(), Selection{Query: ptr("")}, to(root, "loras/SDXL"))
	if err != nil {
		t.Fatal(err)
	}
	<-copying
	f.jobs.Stop(t.Context(), job.ID)
	close(stopped)
	got := f.waitMove(t, job)
	if got.job.State != jobs.Cancelled || !strings.HasPrefix(got.text, "Stopped. ") {
		t.Fatalf("the move ended %s, saying %q", got.job.State, got.text)
	}
	if files := f.files(t, "models"); !slices.Equal(files, []string{"loras/big.safetensors", "loras/small.safetensors"}) {
		t.Fatalf("files %q", files)
	}
	if m := f.byRel(t, "loras/big.safetensors"); m.ID != big.ID {
		t.Fatal("the model's row changed")
	}
	f.noJournal(t)
}

// Undo moves the models back, each to the folder it came from.
func TestAMoveIsUndone(t *testing.T) {
	f := newFixture(t)
	root := f.add(t, "models")
	f.file(t, "models/loras/a/one.safetensors", loraBytes(1, 64))
	f.file(t, "models/loras/b/two.safetensors", loraBytes(2, 64))
	f.scan(t)
	got := f.move(t, Selection{Query: ptr("")}, to(root, "loras/all"))
	if files := f.files(t, "models"); !slices.Equal(files, []string{"loras/all/one.safetensors", "loras/all/two.safetensors"}) {
		t.Fatalf("moved: %q", files)
	}
	if got.ref["undo"] != 1 {
		t.Fatalf("the entry doesn't offer Undo: %v", got.ref)
	}
	if u := f.l.Undoable(); !slices.Equal(u, []int64{got.job.ID}) {
		t.Fatalf("undoable %v, want the move", u)
	}
	j, err := f.l.UndoMove(t.Context(), got.job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if u := f.l.Undoable(); len(u) != 0 {
		t.Fatalf("undoable once undone: %v", u)
	}
	back := f.waitMove(t, j)
	if back.text != "Moved 2 models back." {
		t.Fatalf("activity %q", back.text)
	}
	// A move back has no Undo of its own.
	if _, ok := back.ref["undo"]; ok {
		t.Fatalf("the move back offers Undo: %v", back.ref)
	}
	if _, err := f.l.UndoMove(t.Context(), j.ID); err == nil {
		t.Fatal("undid a move back")
	}
	if files := f.files(t, "models"); !slices.Equal(files, []string{"loras/a/one.safetensors", "loras/b/two.safetensors"}) {
		t.Fatalf("back: %q", files)
	}
	if _, err := f.l.UndoMove(t.Context(), 99999); err == nil {
		t.Fatal("undid a move that never was")
	}
}

// A move that finds nothing to move when it runs says so: the page waits for
// what it says.
func TestAMoveOfNothingSaysSo(t *testing.T) {
	f := newFixture(t)
	root := f.add(t, "models")
	if got := f.move(t, ids(99999), to(root, "loras")); got.text != "No model was moved." || got.ref["undo"] != 0 {
		t.Fatalf("activity %q, %v", got.text, got.ref)
	}
}

// A folder outside the library, picked in the dialog, takes the files out of
// it: the model leaves the library.
func TestAMoveOutOfTheLibrary(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
	f.withRecord(t, "models/loras/moon.safetensors", "")
	f.scan(t)
	m := f.byRel(t, "loras/moon.safetensors")
	out := f.folder(t, "archive")
	got := f.move(t, ids(m.ID), Dest{Path: out})
	if got.text != "Moved 1 model to "+out+"." || got.ref["undo"] != 0 {
		t.Fatalf("activity %q, %v", got.text, got.ref)
	}
	if files := f.files(t, "archive"); !slices.Equal(files, []string{"moon.safetensors", "moon.safetensors.json"}) {
		t.Fatalf("files %q", files)
	}
	if len(f.rows(t)) != 0 {
		t.Fatal("the model is still in the library")
	}
	removed := false
	for _, e := range got.events {
		removed = removed || e.Type == "models.removed"
	}
	if !removed {
		t.Fatal("no models.removed")
	}
}

// A model with a record beside it, from before the records folder was set,
// and one in the records folder leaves the library with the records folder's
// beside it, as the preview says: the old one stays where it was, a leftover,
// and the model brought back into the library is whole.
func TestAModelWithTwoRecordsMovesOutOfTheLibrary(t *testing.T) {
	for _, across := range []bool{false, true} {
		name := "on one drive"
		if across {
			name = "across drives"
		}
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.l.volumes = func(string, string) bool { return !across }
			left := f.leftovers()
			mirror := t.TempDir()
			f.l.opts.Records = func() string { return mirror }
			main := f.add(t, "models")
			f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
			f.withRecord(t, "models/loras/moon.safetensors", "the old one beside it")
			rec := filepath.Join(mirror, "loras", "moon.safetensors.json")
			os.MkdirAll(filepath.Dir(rec), 0o755)
			if _, err := sidecar.WriteRecord(rec, sidecar.Record{Filename: "moon.safetensors", Note: "in the mirror"}); err != nil {
				t.Fatal(err)
			}
			f.scan(t)
			m := f.byRel(t, "loras/moon.safetensors")
			out := f.folder(t, "archive")

			pv, err := f.l.MovePreview(t.Context(), ids(m.ID), Dest{Path: out})
			if err != nil {
				t.Fatal(err)
			}
			pm := pv.Models[0]
			if pv.Moves != 1 || pm.Stays != "" || !slices.Equal(pm.Beside, []string{".safetensors.json"}) || pv.Beside != 1 ||
				pm.Left != "Its old record beside it stays in the library." {
				t.Fatalf("the preview: %+v, %+v", pv, pm)
			}
			got := f.move(t, ids(m.ID), Dest{Path: out})
			if got.text != "Moved 1 model to "+out+"." {
				t.Fatalf("activity %q", got.text)
			}
			if files := f.files(t, "archive"); !slices.Equal(files, []string{"moon.safetensors", "moon.safetensors.json"}) {
				t.Fatalf("files there %q", files)
			}
			if r, err := sidecar.ReadRecord(filepath.Join(out, "moon.safetensors.json")); err != nil || r.Note != "in the mirror" {
				t.Fatalf("the record there: %+v, %v", r, err)
			}
			if files := f.files(t, "models"); !slices.Equal(files, []string{"loras/moon.safetensors.json"}) {
				t.Fatalf("files left %q", files)
			}
			if r, err := sidecar.ReadRecord(filepath.Join(f.dir, "models", "loras", "moon.safetensors.json")); err != nil || r.Note != "the old one beside it" {
				t.Fatalf("the old record: %+v, %v", r, err)
			}
			if _, err := os.Stat(rec); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("the record is still in the records folder: %v", err)
			}
			f.noJournal(t)

			f.scan(t)
			if _, listed := left.last(t); !slices.Equal(listed, []string{"beside loras/moon.safetensors.json"}) {
				t.Fatalf("leftovers %q", listed)
			}
			// Back in the library, its record is the one that went with it.
			f.add(t, "archive")
			f.scan(t)
			if d := f.described(t, "moon.safetensors"); !d.HasRecord || d.Note != "in the mirror" {
				t.Fatalf("back in the library: %+v", d)
			}
			// Back into the folder it left, it stays out: the old record has
			// the name, and nothing is written over it.
			back := f.byRel(t, "moon.safetensors")
			got = f.move(t, ids(back.ID), to(main, "loras"))
			if want := "No model was moved. 1 stayed where it was: moon.safetensors, as a file called “moon.safetensors.json” is in that folder."; got.text != want {
				t.Fatalf("activity %q", got.text)
			}
			if r, err := sidecar.ReadRecord(filepath.Join(f.dir, "models", "loras", "moon.safetensors.json")); err != nil || r.Note != "the old one beside it" {
				t.Fatalf("the old record: %+v, %v", r, err)
			}
		})
	}
}

// Inside the library, a model with a record beside it and one in the records
// folder takes each where it goes: the one beside it beside it, the records
// folder's to its place there. Nothing stays behind, and Undo is offered.
func TestAModelWithTwoRecordsMovesInsideTheLibrary(t *testing.T) {
	f := newFixture(t)
	mirror := t.TempDir()
	f.l.opts.Records = func() string { return mirror }
	root := f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
	f.withRecord(t, "models/loras/moon.safetensors", "the old one beside it")
	rec := filepath.Join(mirror, "loras", "moon.safetensors.json")
	os.MkdirAll(filepath.Dir(rec), 0o755)
	if _, err := sidecar.WriteRecord(rec, sidecar.Record{Filename: "moon.safetensors", Note: "in the mirror"}); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	m := f.byRel(t, "loras/moon.safetensors")
	pv, err := f.l.MovePreview(t.Context(), ids(m.ID), to(root, "loras/kept"))
	if err != nil {
		t.Fatal(err)
	}
	if pm := pv.Models[0]; pm.Stays != "" || pm.Left != "" || !slices.Equal(pm.Beside, []string{".safetensors.json", ".safetensors.json"}) {
		t.Fatalf("the preview: %+v", pm)
	}
	got := f.move(t, ids(m.ID), to(root, "loras/kept"))
	if got.text != "Moved 1 model to loras / kept." || got.ref["undo"] != 1 {
		t.Fatalf("activity %q, %v", got.text, got.ref)
	}
	if files := f.files(t, "models"); !slices.Equal(files, []string{"loras/kept/moon.safetensors", "loras/kept/moon.safetensors.json"}) {
		t.Fatalf("files %q", files)
	}
	if r, err := sidecar.ReadRecord(filepath.Join(f.dir, "models", "loras", "kept", "moon.safetensors.json")); err != nil || r.Note != "the old one beside it" {
		t.Fatalf("the record beside it: %+v, %v", r, err)
	}
	if r, err := sidecar.ReadRecord(filepath.Join(mirror, "loras", "kept", "moon.safetensors.json")); err != nil || r.Note != "in the mirror" {
		t.Fatalf("the records folder's: %+v, %v", r, err)
	}
	if _, err := os.Stat(rec); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the records folder's is still where it was: %v", err)
	}
}

// A records folder that is the library folder itself makes the record beside
// a model and its place there one file: a move plans it once, inside the
// library or out of it, and no old record stays.
func TestARecordsFolderThatIsTheLibraryFolderMovesTheRecordOnce(t *testing.T) {
	f := newFixture(t)
	root := f.add(t, "models")
	f.l.opts.Records = func() string { return root.Path }
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
	f.withRecord(t, "models/loras/moon.safetensors", "the one record")
	f.scan(t)
	m := f.byRel(t, "loras/moon.safetensors")

	pv, err := f.l.MovePreview(t.Context(), ids(m.ID), to(root, "loras/kept"))
	if err != nil {
		t.Fatal(err)
	}
	if pm := pv.Models[0]; pm.Stays != "" || pm.Left != "" || !slices.Equal(pm.Beside, []string{".safetensors.json"}) {
		t.Fatalf("the preview inside: %+v", pm)
	}
	if got := f.move(t, ids(m.ID), to(root, "loras/kept")); got.text != "Moved 1 model to loras / kept." {
		t.Fatalf("activity %q", got.text)
	}
	if files := f.files(t, "models"); !slices.Equal(files, []string{"loras/kept/moon.safetensors", "loras/kept/moon.safetensors.json"}) {
		t.Fatalf("files inside %q", files)
	}

	out := f.folder(t, "archive")
	pv, err = f.l.MovePreview(t.Context(), ids(m.ID), Dest{Path: out})
	if err != nil {
		t.Fatal(err)
	}
	if pm := pv.Models[0]; pm.Stays != "" || pm.Left != "" || !slices.Equal(pm.Beside, []string{".safetensors.json"}) {
		t.Fatalf("the preview out: %+v", pm)
	}
	f.move(t, ids(m.ID), Dest{Path: out})
	if files := f.files(t, "archive"); !slices.Equal(files, []string{"moon.safetensors", "moon.safetensors.json"}) {
		t.Fatalf("files out %q", files)
	}
	if files := f.files(t, "models"); len(files) != 0 {
		t.Fatalf("files left %q", files)
	}
	if r, err := sidecar.ReadRecord(filepath.Join(out, "moon.safetensors.json")); err != nil || r.Note != "the one record" {
		t.Fatalf("the record out: %+v, %v", r, err)
	}
}

// A model stays where it was when a missing model is listed under its name
// where it goes, or when it is being moved already.
func TestAMoveLeavesWhatItMustNotTouch(t *testing.T) {
	f := newFixture(t)
	root := f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
	gone := f.file(t, "models/loras/SDXL/moon.safetensors", loraBytes(2, 64))
	f.file(t, "models/loras/busy.safetensors", loraBytes(3, 64))
	f.scan(t)
	os.Remove(gone)
	f.scan(t) // listed, missing
	moon, busy := f.byRel(t, "loras/moon.safetensors"), f.byRel(t, "loras/busy.safetensors")
	f.exec(t, `INSERT INTO moves (model_id, plan, phase) VALUES (?, '{}', 'copying')`, busy.ID)
	got := f.move(t, ids(moon.ID, busy.ID), to(root, "loras/SDXL"))
	want := "No model was moved. 2 stayed where they were: busy.safetensors, as it is already being moved; moon.safetensors, as a missing model with that name is listed in that folder."
	if got.text != want {
		t.Fatalf("activity %q", got.text)
	}
}

// A folder the scan leaves out is refused: models moved there would leave the
// library.
func TestAMoveIntoAFolderTheScanSkipsIsRefused(t *testing.T) {
	f := newFixture(t)
	root := f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
	f.scan(t)
	if _, err := f.l.SetHiddenFolders(t.Context(), []Folder{{Root: root.ID, Path: "loras/Old"}}); err != nil {
		t.Fatal(err)
	}
	for _, dest := range []string{"loras/.cache", "loras/node_modules/x", "loras/old/deeper", strings.Repeat("d/", 16) + "d"} {
		_, err := f.l.Move(t.Context(), Selection{Query: ptr("")}, to(root, dest))
		wantCode(t, err, "invalid")
	}
	if _, err := f.l.Move(t.Context(), Selection{Query: ptr("")}, to(root, strings.Repeat("d/", 15)+"d")); err != nil {
		t.Fatalf("a folder as deep as the scan looks: %v", err)
	}
}

// A folder behind a link that leads nowhere is refused, not made.
func TestAMoveBehindADeadLinkIsRefused(t *testing.T) {
	f := newFixture(t)
	root := f.add(t, "models")
	if err := os.Symlink(filepath.Join(f.dir, "unplugged"), filepath.Join(f.dir, "models", "loras")); err != nil {
		t.Skipf("can't make a symbolic link here: %v", err)
	}
	_, err := f.l.Move(t.Context(), Selection{Query: ptr("")}, to(root, "loras/SDXL"))
	wantCode(t, err, "conflict")
	if _, err := os.Stat(filepath.Join(f.dir, "unplugged")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("the link's target was made")
	}
}

// At start, a move still copying is undone and one placing its files is
// finished: either way the model is whole, in one place, and its row says
// where.
func TestRecoverUndoesACopyAndFinishesAPlacing(t *testing.T) {
	f := newFixture(t)
	root := f.add(t, "models")
	f.file(t, "models/loras/copying.safetensors", loraBytes(1, 64))
	f.file(t, "models/loras/placing.safetensors", loraBytes(2, 64))
	f.file(t, "models/loras/renaming.safetensors", loraBytes(3, 64))
	f.scan(t)
	abs := func(rel string) string { return filepath.Join(f.dir, "models", filepath.FromSlash(rel)) }
	os.MkdirAll(abs("loras/SDXL"), 0o755)
	journal := func(rel, phase string, copy bool) {
		m := f.byRel(t, rel)
		p := plan{Files: []pair{{From: abs(rel), To: abs("loras/SDXL/" + filepath.Base(rel)), Copy: copy}}, Own: 1, Root: root.ID,
			Rel: "loras/SDXL/" + filepath.Base(rel)}
		b, _ := json.Marshal(p)
		f.exec(t, `INSERT INTO moves (model_id, plan, phase) VALUES (?, ?, ?)`, m.ID, string(b), phase)
	}
	// Half a copy: its .moving is there.
	f.file(t, "models/loras/SDXL/copying.safetensors.moving", loraBytes(1, 10))
	journal("loras/copying.safetensors", "copying", true)
	// A whole copy, checked; the original still there.
	f.file(t, "models/loras/SDXL/placing.safetensors.moving", loraBytes(2, 64))
	journal("loras/placing.safetensors", "placing", true)
	// A rename not done yet.
	journal("loras/renaming.safetensors", "placing", false)

	if err := f.l.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	want := []string{"loras/SDXL/placing.safetensors", "loras/SDXL/renaming.safetensors", "loras/copying.safetensors"}
	if files := f.files(t, "models"); !slices.Equal(files, want) {
		t.Fatalf("files %q", files)
	}
	for _, rel := range []string{"loras/copying.safetensors", "loras/SDXL/placing.safetensors", "loras/SDXL/renaming.safetensors"} {
		f.byRel(t, rel)
	}
	f.noJournal(t)
}

// Finishing a move at start never splits a sharded set, never deletes an
// original for a file that isn't its copy, and leaves a model whose move
// can't be read as it is.
func TestRecoverKeepsAModelWhole(t *testing.T) {
	f := newFixture(t)
	root := f.add(t, "models")
	for _, n := range []string{"1", "2"} {
		f.file(t, "models/te/q-0000"+n+"-of-00002.safetensors", loraBytes(n[0], 64))
	}
	f.file(t, "models/loras/taken.safetensors", loraBytes(3, 64))
	f.file(t, "models/loras/unread.safetensors", loraBytes(4, 64))
	f.scan(t)
	abs := func(rel string) string { return filepath.Join(f.dir, "models", filepath.FromSlash(rel)) }
	journal := func(rel, plan string) {
		f.exec(t, `INSERT INTO moves (model_id, plan, phase) VALUES (?, ?, 'placing')`, f.byRel(t, rel).ID, plan)
	}
	copyOf := func(rel, to string) pair { return pair{From: abs(rel), To: abs(to), Copy: true} }
	// Both shards copied; then another file took the second's name.
	f.file(t, "models/te2/q-00001-of-00002.safetensors.moving", loraBytes('1', 64))
	f.file(t, "models/te2/q-00002-of-00002.safetensors.moving", loraBytes('2', 64))
	f.file(t, "models/te2/q-00002-of-00002.safetensors", []byte("another file"))
	b, _ := json.Marshal(plan{Files: []pair{copyOf("te/q-00001-of-00002.safetensors", "te2/q-00001-of-00002.safetensors"),
		copyOf("te/q-00002-of-00002.safetensors", "te2/q-00002-of-00002.safetensors")}, Own: 2, Root: root.ID, Rel: "te2/q-00001-of-00002.safetensors"})
	journal("te/q-00001-of-00002.safetensors", string(b))
	// A copy that went, its name since taken by another file.
	f.file(t, "models/archive/taken.safetensors", []byte("not the copy"))
	b, _ = json.Marshal(plan{Files: []pair{copyOf("loras/taken.safetensors", "archive/taken.safetensors")}, Own: 1, Root: root.ID, Rel: "archive/taken.safetensors"})
	journal("loras/taken.safetensors", string(b))
	journal("loras/unread.safetensors", `{"files": "not a list"}`)

	if err := f.l.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	want := []string{"archive/taken.safetensors", "loras/taken.safetensors", "loras/unread.safetensors",
		"te/q-00001-of-00002.safetensors", "te/q-00002-of-00002.safetensors", "te2/q-00002-of-00002.safetensors"}
	if files := f.files(t, "models"); !slices.Equal(files, want) {
		t.Fatalf("files %q", files)
	}
	if got, _ := os.ReadFile(abs("te2/q-00002-of-00002.safetensors")); string(got) != "another file" {
		t.Fatal("the other file was touched")
	}
	for _, rel := range []string{"te/q-00001-of-00002.safetensors", "loras/taken.safetensors", "loras/unread.safetensors"} {
		f.byRel(t, rel)
	}
	f.noJournal(t)
}

// A move stopped while copying to a drive that isn't there at the next start
// says where its copy may be, as nothing else will find it: to delete while
// its original is there, and to keep where the original can't be found, as
// that copy may be all that is left of it.
func TestRecoverSaysWhereACopyWasLeft(t *testing.T) {
	for _, original := range []bool{true, false} {
		t.Run(map[bool]string{true: "its original there", false: "its original not found"}[original], func(t *testing.T) {
			f := newFixture(t)
			root := f.add(t, "models")
			from := f.file(t, "models/loras/away.safetensors", loraBytes(1, 64))
			f.scan(t)
			m := f.byRel(t, "loras/away.safetensors")
			to := filepath.Join(f.dir, "unplugged", "loras", "away.safetensors")
			b, _ := json.Marshal(plan{Files: []pair{{From: from, To: to, Copy: true}}, Own: 1, Root: root.ID})
			f.exec(t, `INSERT INTO moves (model_id, plan, phase) VALUES (?, ?, 'copying')`, m.ID, string(b))
			if !original {
				if err := os.Remove(from); err != nil {
					t.Fatal(err)
				}
			}
			if err := f.l.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			list, err := f.jobs.Activity(t.Context(), 0, 10)
			if err != nil || len(list) != 1 || list[0].Kind != "models.left" || !strings.Contains(list[0].Text, to+".moving") {
				t.Fatalf("activity %+v, %v", list, err)
			}
			if says := strings.Contains(list[0].Text, "Delete what was left"); says != original {
				t.Errorf("activity says to delete the copy: %v; %q", says, list[0].Text)
			}
			f.byRel(t, "loras/away.safetensors")
			f.noJournal(t)
		})
	}
}

// A copy whose original isn't there may be the only one, whatever the journal
// says of the move: a power cut can keep an original's removal and lose the
// journal's last write and the copy's rename. Recovery never removes it.
// The copy of a model of one file that is the file its row describes, by
// size and fingerprint, is put in place, and the move is finished; any other
// is left as it is, and Activity says where.
func TestRecoverKeepsACopyWhoseOriginalIsGone(t *testing.T) {
	whole := loraBytes(1, 64<<10)
	for _, c := range []struct {
		name   string
		phase  string
		shards int
		copy   []byte // what the copy holds
		taken  bool   // another file has its name where it goes
		away   bool   // its original's folder isn't there either: a drive that isn't connected
		placed bool   // the move is finished
	}{
		{"a whole copy", "copying", 1, whole, false, false, true},
		{"a whole copy, its original's drive away", "copying", 1, whole, false, true, true},
		{"a copy cut short", "copying", 1, whole[:40<<10], false, false, false},
		{"a copy of its size and other bytes", "copying", 1, loraBytes(2, 64<<10), false, false, false},
		{"a copy cut short, its original's drive away", "copying", 1, whole[:40<<10], false, true, false},
		{"a set's copies", "copying", 2, whole, false, false, false},
		{"a whole copy whose name was taken while placing", "placing", 1, whole, true, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			root := f.add(t, "models")
			abs := func(rel string) string { return filepath.Join(f.dir, "models", filepath.FromSlash(rel)) }
			names := []string{"moon.safetensors"}
			if c.shards > 1 {
				names = []string{"moon-00001-of-00002.safetensors", "moon-00002-of-00002.safetensors"}
			}
			for _, n := range names {
				f.file(t, "models/loras/"+n, whole)
			}
			f.scan(t)
			m := f.byRel(t, "loras/"+names[0])
			p := plan{Own: len(names), Root: root.ID, Rel: "archive/" + names[0]}
			var copies []string
			for _, n := range names {
				p.Files = append(p.Files, pair{From: abs("loras/" + n), To: abs("archive/" + n), Copy: true})
				copies = append(copies, "archive/"+n+".moving")
				f.file(t, "models/archive/"+n+".moving", c.copy)
				if err := os.Remove(abs("loras/" + n)); err != nil {
					t.Fatal(err)
				}
			}
			if c.taken {
				f.file(t, "models/archive/"+names[0], []byte("another file"))
			}
			if c.away {
				if err := os.Rename(abs("loras"), filepath.Join(f.dir, "unplugged")); err != nil {
					t.Fatal(err)
				}
			}
			b, _ := json.Marshal(p)
			f.exec(t, `INSERT INTO moves (model_id, plan, phase) VALUES (?, ?, ?)`, m.ID, string(b), c.phase)

			if err := f.l.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			list, err := f.jobs.Activity(t.Context(), 0, 10)
			if err != nil {
				t.Fatal(err)
			}
			f.noJournal(t)
			if c.placed {
				if files := f.files(t, "models"); !slices.Equal(files, []string{"archive/moon.safetensors"}) {
					t.Fatalf("files %q; want the copy in place", files)
				}
				if got, _ := os.ReadFile(abs("archive/moon.safetensors")); !bytes.Equal(got, whole) {
					t.Errorf("the model in place holds %d bytes", len(got))
				}
				if r := f.byRel(t, "archive/moon.safetensors"); r.ID != m.ID {
					t.Errorf("its row %+v", r)
				}
				// Its original on a drive that isn't there is said, as for a
				// move stopped while placing.
				if c.away != (len(list) == 1 && list[0].Kind == "models.left" && strings.Contains(list[0].Text, p.Files[0].From)) || len(list) > 1 {
					t.Errorf("activity %+v", list)
				}
				return
			}
			want := slices.Clone(copies)
			if c.taken {
				want = append([]string{"archive/" + names[0]}, want...)
			}
			if files := f.files(t, "models"); !slices.Equal(files, want) {
				t.Fatalf("files %q; want the copies left, %q", files, want)
			}
			for _, rel := range copies {
				if got, _ := os.ReadFile(abs(rel)); !bytes.Equal(got, c.copy) {
					t.Errorf("%s holds %d bytes; want it as it was", rel, len(got))
				}
			}
			if c.taken {
				if got, _ := os.ReadFile(abs("archive/" + names[0])); string(got) != "another file" {
					t.Error("the other file was touched")
				}
			}
			if len(list) != 1 || list[0].Kind != "models.left" {
				t.Fatalf("activity %+v; want where the copies were left", list)
			}
			for _, rel := range copies {
				if !strings.Contains(list[0].Text, abs(rel)) {
					t.Errorf("activity %q doesn't name %s", list[0].Text, abs(rel))
				}
			}
			if r := f.byRel(t, "loras/"+names[0]); r.ID != m.ID {
				t.Errorf("its row %+v; want it as it was", r)
			}
		})
	}
}

// A move still copying by its journal, finished at start because the
// model's copy is whole and its original gone, puts in place only what is
// proven whole: the model's file by its row, a file beside it by its
// original, there and the same. A copy beside the model whose original
// can't be found is never given its final name: it stays as it is, named in
// Activity, which doesn't say to delete it or its original, as either may
// be the only whole one. One whose original is there and differs goes, and
// the original stays where it was.
func TestRecoverPlacesOnlyACopyProvenWhole(t *testing.T) {
	whole := loraBytes(1, 64<<10)
	picture := bytes.Repeat([]byte("picture "), 1000)
	for _, c := range []struct {
		name     string
		copy     []byte // what the copy of the file beside the model holds
		away     bool   // the originals' folder isn't there: a drive that isn't connected
		original bool   // the original of the file beside it is still there
		want     []string
	}{
		{"cut before its first byte, the originals' drive away", picture[:0], true, false,
			[]string{"archive/moon.preview.png.moving", "archive/moon.safetensors"}},
		{"cut short, the originals' drive away", picture[:5], true, false,
			[]string{"archive/moon.preview.png.moving", "archive/moon.safetensors"}},
		{"whole, its original gone", picture, false, false,
			[]string{"archive/moon.preview.png.moving", "archive/moon.safetensors"}},
		{"cut short, its original there", picture[:5], false, true,
			[]string{"archive/moon.safetensors", "loras/moon.preview.png"}},
		{"whole, its original there", picture, false, true,
			[]string{"archive/moon.preview.png", "archive/moon.safetensors"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			root := f.add(t, "models")
			abs := func(rel string) string { return filepath.Join(f.dir, "models", filepath.FromSlash(rel)) }
			f.file(t, "models/loras/moon.safetensors", whole)
			f.file(t, "models/loras/moon.preview.png", picture)
			f.scan(t)
			m := f.byRel(t, "loras/moon.safetensors")
			p := plan{Own: 1, Root: root.ID, Rel: "archive/moon.safetensors", Files: []pair{
				{From: abs("loras/moon.safetensors"), To: abs("archive/moon.safetensors"), Copy: true},
				{From: abs("loras/moon.preview.png"), To: abs("archive/moon.preview.png"), Copy: true},
			}}
			f.file(t, "models/archive/moon.safetensors.moving", whole)
			f.file(t, "models/archive/moon.preview.png.moving", c.copy)
			switch {
			case c.away:
				if err := os.Rename(abs("loras"), filepath.Join(f.dir, "unplugged")); err != nil {
					t.Fatal(err)
				}
			default:
				if err := os.Remove(abs("loras/moon.safetensors")); err != nil {
					t.Fatal(err)
				}
				if !c.original {
					if err := os.Remove(abs("loras/moon.preview.png")); err != nil {
						t.Fatal(err)
					}
				}
			}
			b, _ := json.Marshal(p)
			f.exec(t, `INSERT INTO moves (model_id, plan, phase) VALUES (?, ?, 'copying')`, m.ID, string(b))

			if err := f.l.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			if files := f.files(t, "models"); !slices.Equal(files, c.want) {
				t.Fatalf("files %q, want %q", files, c.want)
			}
			if r := f.byRel(t, "archive/moon.safetensors"); r.ID != m.ID {
				t.Errorf("its row %+v", r)
			}
			f.noJournal(t)
			// Whatever is left of the file beside it is as it was: the copy
			// kept, the original, or the copy put in place whole.
			for _, rel := range c.want {
				is := picture
				if strings.HasSuffix(rel, movingSuffix) {
					is = c.copy
				}
				if got, err := os.ReadFile(abs(rel)); strings.Contains(rel, "preview") && (err != nil || !bytes.Equal(got, is)) {
					t.Errorf("%s holds %d bytes, %v; want %d", rel, len(got), err, len(is))
				}
			}
			list, err := f.jobs.Activity(t.Context(), 0, 10)
			if err != nil {
				t.Fatal(err)
			}
			kept := abs("archive/moon.preview.png.moving")
			named := false
			for _, a := range list {
				named = named || strings.Contains(a.Text, kept)
				if strings.Contains(a.Text, "moon.preview.png") && strings.Contains(strings.ToLower(a.Text), "delete") {
					t.Errorf("activity says to delete what may be the only whole copy: %q", a.Text)
				}
			}
			if named != slices.Contains(c.want, "archive/moon.preview.png.moving") {
				t.Errorf("the copy kept is named in Activity: %v; activity %+v", named, list)
			}
		})
	}
}

// A model whose file went after the scan is left as it is, and the move says
// why.
func TestAModelWhoseFileWentIsLeft(t *testing.T) {
	f := newFixture(t)
	root := f.add(t, "models")
	p := f.file(t, "models/loras/gone.safetensors", loraBytes(1, 64))
	f.scan(t)
	m := f.byRel(t, "loras/gone.safetensors")
	os.Remove(p)
	got := f.move(t, ids(m.ID), to(root, "loras/SDXL"))
	if got.text != "No model was moved. 1 stayed where it was: gone.safetensors, as its file isn't there." {
		t.Fatalf("activity %q", got.text)
	}
	var rel string
	f.db.Read().QueryRow(`SELECT rel_path FROM models WHERE id = ?`, m.ID).Scan(&rel)
	if rel != "loras/gone.safetensors" {
		t.Fatalf("its row: %s", rel)
	}
}

// A background scan that gives way to a move while it reads changed files
// stops: what it read is older than the move, and a model it was about to
// read again at its old place keeps what it is. It is queued again, and
// finds every model where it is.
func TestAScanOvertakenByAMoveStops(t *testing.T) {
	f := newFixture(t)
	root := f.add(t, "models")
	const n = 100
	for i := range n {
		f.file(t, fmt.Sprintf("models/loras/s%04d/m.safetensors", i), loraBytes(byte(i), 16))
	}
	f.file(t, "models/loras/zzz/zzz.safetensors", loraBytes(1, 64))
	f.scan(t)
	x := f.byRel(t, "loras/zzz/zzz.safetensors")
	// Every file changed since: the next scan reads them all again.
	later := time.Now().Add(time.Hour)
	filepath.WalkDir(filepath.Join(f.dir, "models"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			os.Chtimes(p, later, later)
		}
		return nil
	})
	f.events()
	// As the scan starts reading the changed files, the person moves the
	// last one: a fast drive could read them all before an event said so.
	// Once: the scan queued again reads them too, and a move from there
	// would overtake it in turn, leaving a third scan to run as the test ends.
	moved := make(chan jobs.Job, 1)
	var once sync.Once
	f.l.step = func(s string) {
		if s != stepScanReading {
			return
		}
		once.Do(func() {
			m, err := f.l.Move(context.Background(), ids(x.ID), to(root, "loras/SDXL"))
			if err != nil {
				t.Error(err)
			}
			moved <- m
		})
	}
	var move jobs.Job
	bg, err := f.l.Scan(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	scans := map[int64]bool{bg.ID: true}
	ended := map[int64]bool{}
	for deadline := time.After(2 * time.Minute); move.ID == 0 || len(ended) < len(scans)+1; {
		select {
		case move = <-moved:
		case e := <-f.sub.C():
			var j jobs.Job
			if json.Unmarshal(e.Data, &j) != nil {
				continue
			}
			switch {
			case e.Type == "job.added" && j.Kind == "scan":
				scans[j.ID] = true
			case e.Type == "job.done" && (scans[j.ID] || j.ID == move.ID):
				if j.State != jobs.Done {
					t.Fatalf("job %s ended %s: %+v", j.Kind, j.State, j.Error)
				}
				ended[j.ID] = true
			}
		case <-deadline:
			t.Fatal("the scans and the move didn't end")
		}
	}
	if len(scans) != 2 {
		t.Fatalf("%d scans; the overtaken one is queued again once", len(scans))
	}
	if m := f.byRel(t, "loras/SDXL/zzz.safetensors"); m.ID != x.ID || m.Kind != "lora" || m.FP != x.FP {
		t.Fatalf("the moved model %+v, was %+v", m, x)
	}
	if rows := f.rows(t); len(rows) != n+1 {
		t.Fatalf("%d models, want %d", len(rows), n+1)
	}
}

// irregular is a file behind a reparse point that isn't a link, as Go sees a
// OneDrive file on Windows.
type irregular string

func (e irregular) Name() string               { return string(e) }
func (e irregular) IsDir() bool                { return false }
func (e irregular) Type() fs.FileMode          { return fs.ModeIrregular }
func (e irregular) Info() (fs.FileInfo, error) { return e, nil }
func (e irregular) Size() int64                { return 1 }
func (e irregular) Mode() fs.FileMode          { return fs.ModeIrregular }
func (e irregular) ModTime() time.Time         { return time.Time{} }
func (e irregular) Sys() any                   { return nil }

// The files beside a model on OneDrive are its files like any others: our
// record goes with it, and its pictures and trigger words.
func TestFilesBesideOnOneDriveAreItsFiles(t *testing.T) {
	entries := []fs.DirEntry{irregular("moon.safetensors"), irregular("moon.safetensors.json"), irregular("moon.preview.png"), irregular("moon.txt")}
	var roles []string
	for _, b := range companionsOf("moon.safetensors", "/m", newDirIndex(entries), entries[:1], true) {
		roles = append(roles, b.role)
	}
	slices.Sort(roles)
	if want := []string{rolePicture, roleRecord, roleTriggers}; !slices.Equal(roles, want) {
		t.Fatalf("the files beside it: %q, want %q", roles, want)
	}
}

// A read-only model moved across drives lands once, still read-only: its
// original goes though Windows refuses to delete a read-only file as it is
// (issue #76).
func TestAReadOnlyModelMovesAcrossDrivesOnce(t *testing.T) {
	f := newFixture(t)
	f.l.volumes = func(string, string) bool { return false }
	root := f.add(t, "models")
	p := f.file(t, "models/loras/a.safetensors", loraBytes(1, 64))
	if err := os.Chmod(p, 0o444); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	if got := f.move(t, Selection{Query: ptr("")}, to(root, "loras/SDXL")); got.text != "Moved 1 model to loras / SDXL." {
		t.Fatalf("activity %q", got.text)
	}
	if files := f.files(t, "models"); !slices.Equal(files, []string{"loras/SDXL/a.safetensors"}) {
		t.Fatalf("files %q", files)
	}
	fi, err := os.Stat(filepath.Join(f.dir, "models", "loras", "SDXL", "a.safetensors"))
	if err != nil || fi.Mode().Perm()&0o200 != 0 {
		t.Fatalf("the copy isn't read-only: %v, %v", fi.Mode(), err)
	}
	f.noJournal(t)
}

// An original that can't be removed once its copy is in place undoes the
// move: the model stays whole where it was, with no copy left behind, and
// Activity says why.
func TestAnOriginalThatWontGoKeepsTheModelWhereItWas(t *testing.T) {
	f := newFixture(t)
	f.l.volumes = func(string, string) bool { return false }
	f.l.unremovable = func(p string) bool { return filepath.Base(p) == "a.safetensors" }
	root := f.add(t, "models")
	f.file(t, "models/loras/a.safetensors", loraBytes(1, 64))
	f.file(t, "models/loras/a.preview.png", []byte("a's picture"))
	f.scan(t)
	got := f.move(t, Selection{Query: ptr("")}, to(root, "loras/SDXL"))
	if got.text != "No model was moved. 1 stayed where it was: a.safetensors, as its original couldn't be removed." {
		t.Fatalf("activity %q", got.text)
	}
	if files := f.files(t, "models"); !slices.Equal(files, []string{"loras/a.preview.png", "loras/a.safetensors"}) {
		t.Fatalf("files %q", files)
	}
	if r := f.byRel(t, "loras/a.safetensors"); r.ID == 0 {
		t.Fatal("its row moved")
	}
	f.noJournal(t)
}

// An original goes by its name, once its copy is in place: a file another
// app put at that name meanwhile isn't the file that was copied, and stays.
// The move is undone as for an original that won't go: the model stays
// where it was, the file at its name the one that app made, and no copy of
// the older bytes is left in its place.
func TestAMoveLeavesAFilePutAtItsOriginalsName(t *testing.T) {
	for _, how := range replacing {
		t.Run(how, func(t *testing.T) {
			f := newFixture(t)
			f.l.volumes = func(string, string) bool { return false }
			root := f.add(t, "models")
			p := f.file(t, "models/a/moon.safetensors", loraBytes(1, 64))
			f.scan(t)
			id := f.byRel(t, "a/moon.safetensors").ID
			newer := loraBytes(7, 96)
			f.l.step = func(s string) {
				if s == stepAll {
					f.l.step = nil
					replace(t, how, p, newer)
				}
			}
			got := f.move(t, ids(id), to(root, "b"))
			if want := "No model was moved. 1 stayed where it was: moon.safetensors, as its original couldn't be removed."; got.text != want {
				t.Errorf("activity %q\nwant %q", got.text, want)
			}
			if b, err := os.ReadFile(p); err != nil || !bytes.Equal(b, newer) {
				t.Errorf("the file put at its name: %d bytes, %v; want it as that app made it", len(b), err)
			}
			want := []string{"a/moon.safetensors"}
			if how == "renamed aside" {
				want = append(want, "a/moon.safetensors.aside")
			}
			if files := f.files(t, "models"); !slices.Equal(files, want) {
				t.Errorf("files %q, want %q", files, want)
			}
			if r := f.byRel(t, "a/moon.safetensors"); r.ID != id {
				t.Errorf("its row %+v", r)
			}
			f.noJournal(t)
		})
	}
}

// A model moved shows where it is now while the move goes on to the next:
// its row goes once it has waited its time, a long copy asking as it goes,
// not at the end of the job (review finding 20). In a bubble, so b's copy
// outlasts a's wait on its clock.
func TestAMovedModelShowsWhereItIsWhileTheMoveGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t)
		f.l.volumes = func(string, string) bool { return false } // copied
		f.l.heldFor = 50 * time.Millisecond
		root := f.add(t, "models")
		f.file(t, "models/loras/a.safetensors", loraBytes(1, 64))
		f.sparse(t, "models/loras/b.safetensors", 64<<20) // copied in chunks
		f.scan(t)
		a := f.byRel(t, "loras/a.safetensors")
		copies := 0
		synced, goOn := make(chan struct{}), make(chan struct{})
		release := sync.OnceFunc(func() { close(goOn) })
		t.Cleanup(release)
		f.l.step = func(s string) {
			switch {
			case s == stepCopying:
				if copies++; copies == 2 {
					time.Sleep(100 * time.Millisecond) // b's copy outlasts a's wait
				}
			case s == stepSynced && copies == 2:
				synced <- struct{}{}
				<-goOn
			}
		}
		f.events()
		j, err := f.l.Move(t.Context(), Selection{Query: ptr("")}, to(root, "loras/SDXL"))
		if err != nil {
			t.Fatal(err)
		}
		<-synced // b is copied, not yet in place
		if d, err := f.l.ModelDetail(t.Context(), a.ID); err != nil || d.Path != "loras/SDXL/a.safetensors" {
			t.Fatalf("a while b moves: %+v, %v", d, err)
		}
		if _, err := f.l.ChangeModel(t.Context(), a.ID, ModelChange{Note: ptr("moved")}); err != nil {
			t.Fatalf("a's note while b moves: %v", err)
		}
		release()
		if got := f.waitMove(t, j); got.text != "Moved 2 models to loras / SDXL." {
			t.Fatalf("activity %q", got.text)
		}
	})
}

// A model whose row goes while the move that moved it runs, as its library
// folder is removed, is left out of the move's Undo: a new model may take its
// id (#132, answer 6). Its row goes before it is written, or after.
func TestAMovesUndoLeavesOutWhatWentWhileItRan(t *testing.T) {
	for _, tc := range []struct {
		name string
		held time.Duration
	}{{"held", time.Hour}, {"written", time.Nanosecond}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.l.heldFor = tc.held
			f.add(t, "models")
			other := f.add(t, "other")
			f.file(t, "models/loras/a.safetensors", loraBytes(1, 64))
			f.file(t, "models/loras/b.safetensors", loraBytes(2, 64))
			f.scan(t)
			a := f.byRel(t, "loras/a.safetensors")
			deleted := 0
			var removeErr error
			f.l.step = func(s string) {
				if s == stepDeleted {
					if deleted++; deleted == 2 { // b's files are moved, its row not yet written
						removeErr = f.l.RemoveRoot(context.Background(), other.ID)
					}
				}
			}
			moved := f.move(t, Selection{Query: ptr("")}, to(other, "loras"))
			if removeErr != nil {
				t.Fatal(removeErr)
			}
			if _, ok := moved.ref["undo"]; ok {
				t.Fatalf("an Undo for models no longer in the library: %+v", moved.ref)
			}
			f.l.step = nil
			f.file(t, "models/loras/c.safetensors", loraBytes(3, 64))
			f.scan(t)
			if c := f.byRel(t, "loras/c.safetensors"); c.ID != a.ID {
				t.Fatalf("the new model has id %d, not %d: the test shows nothing", c.ID, a.ID)
			}
			_, err := f.l.UndoMove(t.Context(), moved.job.ID)
			wantCode(t, err, "not_found")
			if files := f.files(t, "models"); !slices.Equal(files, []string{"loras/c.safetensors"}) {
				t.Fatalf("files %q", files)
			}
		})
	}
}

// A move by a range takes the models in those rows when it is asked for, not
// when its job starts: a move queued before it that takes rows out of the
// query would shift the range onto models the person never picked (#141).
func TestAMoveByARangeTakesTheRowsWhenAsked(t *testing.T) {
	f := newFixture(t)
	root := f.add(t, "models")
	for _, n := range []string{"a", "b", "c", "d", "e", "f"} {
		f.file(t, "models/inbox/"+n+".safetensors", loraBytes(n[0], 64))
	}
	f.scan(t)
	placing, goOn := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(goOn) })
	t.Cleanup(release)
	held := false
	f.l.step = func(s string) {
		if s == stepPlacing && !held {
			held = true
			placing <- struct{}{}
			<-goOn
		}
	}
	f.events()
	q := "path:inbox sort:name"
	first, err := f.l.Move(t.Context(), Selection{Query: &q, Range: []int{0, 1}}, to(root, "A"))
	if err != nil {
		t.Fatal(err)
	}
	<-placing // the first move is under way; the page still shows a to f
	second, err := f.l.Move(t.Context(), Selection{Query: &q, Range: []int{2, 3}}, to(root, "B"))
	if err != nil {
		t.Fatal(err)
	}
	release()
	f.waitMove(t, first)
	f.waitMove(t, second)
	want := []string{"A/a.safetensors", "A/b.safetensors", "B/c.safetensors", "B/d.safetensors", "inbox/e.safetensors", "inbox/f.safetensors"}
	if files := f.files(t, "models"); !slices.Equal(files, want) {
		t.Fatalf("files %q, want %q", files, want)
	}
}

// Move's preview says what a move would do, changing nothing: each
// model, where it goes, the files beside it that go with it, and those that
// would stay and why, as the move itself then does.
func TestAMovesPreviewSaysWhatItWouldDo(t *testing.T) {
	f := newFixture(t)
	root := f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
	f.withRecord(t, "models/loras/moon.safetensors", "")
	f.file(t, "models/loras/moon.preview.png", []byte("picture"))
	f.file(t, "models/loras/sun.safetensors", loraBytes(2, 64))
	f.file(t, "models/loras/SDXL/styles/sun.safetensors", []byte("another sun"))
	f.scan(t)
	moon, sun := f.byRel(t, "loras/moon.safetensors"), f.byRel(t, "loras/sun.safetensors")
	before := f.files(t, "models")

	pv, err := f.l.MovePreview(t.Context(), ids(moon.ID, sun.ID), to(root, "loras/SDXL/styles"))
	if err != nil {
		t.Fatal(err)
	}
	if pv.Place != "loras/SDXL/styles" || pv.Moves != 1 || pv.Stays != 1 || pv.Beside != 2 || pv.Size != moon.Size || pv.Drives != "one" || len(pv.Models) != 2 {
		t.Fatalf("preview %+v", pv)
	}
	byID := map[int64]MovePreviewModel{}
	for _, m := range pv.Models {
		byID[m.ID] = m
	}
	if m := byID[moon.ID]; m.From != "loras" || m.To != "loras/SDXL/styles" || strings.Join(m.Beside, " ") != ".safetensors.json .preview.png" || m.Stays != "" {
		t.Fatalf("moon %+v", m)
	}
	if m := byID[sun.ID]; m.Stays != "a file called “sun.safetensors” is in that folder" {
		t.Fatalf("sun %+v", m)
	}
	if after := f.files(t, "models"); !slices.Equal(after, before) {
		t.Fatalf("a preview changed the files: %q", after)
	}
	// Into a folder not made yet: nothing is made.
	pv, err = f.l.MovePreview(t.Context(), ids(moon.ID), to(root, "loras/new"))
	if err != nil || pv.Moves != 1 {
		t.Fatalf("into a folder not there: %+v, %v", pv, err)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "models/loras/new")); err == nil {
		t.Fatal("the preview made the folder")
	}
	// Across drives it says so; a folder the scan skips is refused as Move refuses it.
	f.l.volumes = func(string, string) bool { return false }
	if pv, _ := f.l.MovePreview(t.Context(), ids(moon.ID), to(root, "loras/SDXL")); pv.Drives != "two" {
		t.Fatalf("across drives: %+v", pv)
	}
	if _, err := f.l.MovePreview(t.Context(), ids(moon.ID), to(root, "loras/.hidden")); err == nil {
		t.Fatal("a folder the scan skips")
	}
}

// A preview of many models in one folder reads that folder once, where a move
// reads it again for each: 3,000 in one folder took 10 s when it read it for
// each (performance.md, "API reads").
func TestAMovesPreviewReadsEachFolderOnce(t *testing.T) {
	f := newFixture(t)
	root := f.add(t, "models")
	const n = 40
	for i := range n {
		f.file(t, fmt.Sprintf("models/loras/m%02d.safetensors", i), loraBytes(byte(i), 64))
	}
	f.scan(t)
	reads := map[string]int{}
	was := readDir
	readDir = func(dir string) ([]os.DirEntry, error) {
		reads[dir]++
		return was(dir)
	}
	t.Cleanup(func() { readDir = was })
	pv, err := f.l.MovePreview(t.Context(), Selection{Query: new(string)}, to(root, "elsewhere"))
	if err != nil {
		t.Fatal(err)
	}
	if pv.Moves != n {
		t.Fatalf("preview %+v", pv)
	}
	if got := reads[filepath.Join(f.dir, "models", "loras")]; got != 1 {
		t.Fatalf("the folder was read %d times for %d models", got, n)
	}
}

// A preview says what the move does when one model changes what the next one
// in its folder takes: once moon.ckpt has gone, moon.safetensors no longer
// shares its stem, so its picture goes with it, or, with that name taken
// there, it stays.
func TestAMovesPreviewSeesWhatTheModelsBeforeTook(t *testing.T) {
	for _, taken := range []bool{false, true} {
		f := newFixture(t)
		root := f.add(t, "models")
		f.file(t, "models/loras/moon.ckpt", loraBytes(1, 64))
		f.file(t, "models/loras/moon.safetensors", loraBytes(2, 64))
		f.file(t, "models/loras/moon.preview.png", []byte("picture"))
		if taken {
			f.file(t, "models/elsewhere/moon.preview.png", []byte("theirs"))
		}
		f.scan(t)
		pv, err := f.l.MovePreview(t.Context(), Selection{Query: new(string)}, to(root, "elsewhere"))
		if err != nil {
			t.Fatal(err)
		}
		f.move(t, Selection{Query: new(string)}, to(root, "elsewhere"))
		stayed := 0
		for _, rel := range []string{"loras/moon.ckpt", "loras/moon.safetensors"} {
			if _, err := os.Stat(filepath.Join(f.dir, "models", filepath.FromSlash(rel))); err == nil {
				stayed++
			}
		}
		beside := 0
		if _, err := os.Stat(filepath.Join(f.dir, "models", "loras", "moon.preview.png")); err != nil {
			beside = 1
		}
		if pv.Stays != stayed || pv.Moves != 2-stayed || pv.Beside != beside {
			t.Errorf("taken %v: the preview said %d go, %d stay, %d beside; the move moved %d, left %d, took %d beside", taken, pv.Moves, pv.Stays, pv.Beside, 2-stayed, stayed, beside)
		}
	}
}

// A copy to a drive without room for it is said to stay in the preview, as the
// move would leave it; the models after it are counted against what is left.
func TestAMovesPreviewSaysWhatHasNoRoom(t *testing.T) {
	f := newFixture(t)
	f.l.volumes = func(string, string) bool { return false }
	root := f.add(t, "models")
	f.file(t, "models/loras/a.safetensors", loraBytes(1, 64))
	f.file(t, "models/loras/b.safetensors", loraBytes(2, 64))
	f.scan(t)
	a := f.byRel(t, "loras/a.safetensors")
	f.l.free = func(string) int64 { return spareRoom + a.Size + a.Size/2 } // room for one
	pv, err := f.l.MovePreview(t.Context(), Selection{Query: new(string)}, to(root, "elsewhere"))
	if err != nil {
		t.Fatal(err)
	}
	if pv.Moves != 1 || pv.Stays != 1 || pv.Drives != "two" {
		t.Fatalf("preview %+v", pv)
	}
	if !slices.ContainsFunc(pv.Models, func(m MovePreviewModel) bool { return m.Stays == "there isn't room for it on that drive" }) {
		t.Fatalf("models %+v", pv.Models)
	}
}

// Recovery takes a <name>.moving as the move's own only where the move makes
// one: a copy, or a rename in case. A rename on one drive makes none, and its
// plan never looked whether that name was free: half a copy an older move
// left where the model goes was renamed to the model's name, the model left
// behind; or, with the model renamed already, its record was sent back.
func TestRecoverLeavesAMovingFileARenameDidntMake(t *testing.T) {
	for name, renamed := range map[string]bool{"stopped before the rename": false, "stopped after it": true} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			root := f.add(t, "models")
			model := loraBytes(1, 64)
			f.file(t, "models/loras/moon.safetensors", model)
			f.withRecord(t, "models/loras/moon.safetensors", "the person's note")
			f.scan(t)
			m := f.byRel(t, "loras/moon.safetensors")
			abs := func(rel string) string { return filepath.Join(f.dir, "models", filepath.FromSlash(rel)) }
			f.file(t, "models/SDXL/moon.safetensors.moving", model[:20])
			p := plan{Files: []pair{
				{From: abs("loras/moon.safetensors"), To: abs("SDXL/moon.safetensors")},
				{From: abs("loras/moon.safetensors.json"), To: abs("SDXL/moon.safetensors.json")},
			}, Own: 1, Root: root.ID, Rel: "SDXL/moon.safetensors", Record: abs("SDXL/moon.safetensors.json")}
			if renamed {
				if err := os.Rename(p.Files[0].From, p.Files[0].To); err != nil {
					t.Fatal(err)
				}
			}
			b, _ := json.Marshal(p)
			f.exec(t, `INSERT INTO moves (model_id, plan, phase) VALUES (?, ?, 'placing')`, m.ID, string(b))
			if err := f.l.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			want := []string{"SDXL/moon.safetensors", "SDXL/moon.safetensors.json", "SDXL/moon.safetensors.moving"}
			if got := f.files(t, "models"); !slices.Equal(got, want) {
				t.Errorf("files %q\nwant %q", got, want)
			}
			if got, _ := os.ReadFile(abs("SDXL/moon.safetensors")); !bytes.Equal(got, model) {
				t.Errorf("SDXL/moon.safetensors holds %d bytes, not the model's %d", len(got), len(model))
			}
			if got, _ := os.ReadFile(abs("SDXL/moon.safetensors.moving")); !bytes.Equal(got, model[:20]) {
				t.Errorf("the other move's half copy holds %d bytes", len(got))
			}
			if at := f.byRel(t, "SDXL/moon.safetensors"); at.ID != m.ID {
				t.Errorf("the model at SDXL/moon.safetensors is %d, not %d", at.ID, m.ID)
			}
		})
	}
}

// A delete, move or rename stopped as its job starts, before it reads what
// it acts on, says "Stopped." in Activity: a stop isn't a failure, so nothing
// else tells it.
func TestAJobStoppedAsItStartsSaysSo(t *testing.T) {
	f := newFixture(t)
	f.bin()
	root := f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
	f.scan(t)
	m := f.byRel(t, "loras/moon.safetensors")
	plan, err := f.l.DeletePreview(t.Context(), ids(m.ID))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, want string
		start      func() (jobs.Job, error)
	}{
		{"delete", "Stopped. No model was deleted.", func() (jobs.Job, error) {
			return f.l.Delete(t.Context(), ids(m.ID), plan.Confirm, false)
		}},
		{"move", "Stopped. No model was moved.", func() (jobs.Job, error) {
			return f.l.Move(t.Context(), ids(m.ID), to(root, "loras/SDXL"))
		}},
		{"rename", "Stopped. moon.safetensors wasn't renamed.", func() (jobs.Job, error) {
			return f.l.Rename(t.Context(), m.ID, "sun")
		}},
	} {
		started, goOn := make(chan struct{}), make(chan struct{})
		var once sync.Once
		f.l.step = func(s string) {
			if s == stepStarting {
				once.Do(func() {
					close(started)
					<-goOn
				})
			}
		}
		f.events()
		j, err := c.start()
		if err != nil {
			t.Fatal(err)
		}
		<-started
		if _, err := f.jobs.Stop(t.Context(), j.ID); err != nil {
			t.Fatal(err)
		}
		close(goOn)
		got := f.waitMove(t, j)
		f.l.step = nil
		if got.job.State != jobs.Cancelled || got.text != c.want || got.kind != "models.stayed" {
			t.Errorf("%s: ended %s, saying %s %q; want %q", c.name, got.job.State, got.kind, got.text, c.want)
		}
	}
	if files := f.files(t, "models"); !slices.Equal(files, []string{"loras/moon.safetensors"}) {
		t.Fatalf("files %q", files)
	}
}

// A move stopped while placing, its originals on a drive that isn't there at
// the next start, is finished in its new folder, as its copies are whole;
// the originals can't be removed, and the next scan of that drive would find
// them as a second model: where they were is said.
func TestRecoverSaysWhereOriginalsWereLeft(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	usb := f.add(t, "usb")
	f.file(t, "usb/loras/away.safetensors", loraBytes(1, 64))
	f.scan(t)
	m := f.byRel(t, "loras/away.safetensors")
	root := f.byRel(t, "loras/away.safetensors").Root
	if root != usb.ID {
		t.Fatalf("the model is in %s", root)
	}
	from := filepath.Join(f.dir, "usb", "loras", "away.safetensors")
	to := filepath.Join(f.dir, "models", "loras", "away.safetensors")
	f.file(t, "models/loras/away.safetensors.moving", loraBytes(1, 64))
	models, err := f.l.Roots(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(plan{Files: []pair{{From: from, To: to, Copy: true}}, Own: 1, Root: models[0].ID, Rel: "loras/away.safetensors"})
	f.exec(t, `INSERT INTO moves (model_id, plan, phase) VALUES (?, ?, 'placing')`, m.ID, string(b))
	if err := os.Rename(filepath.Join(f.dir, "usb"), filepath.Join(f.dir, "unplugged")); err != nil {
		t.Fatal(err)
	}
	if err := f.l.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(to); err != nil {
		t.Fatalf("the copy isn't in place: %v", err)
	}
	list, err := f.jobs.Activity(t.Context(), 0, 10)
	if err != nil || len(list) != 1 || list[0].Kind != "models.left" || !strings.Contains(list[0].Text, from) {
		t.Fatalf("activity %+v, %v", list, err)
	}
	f.noJournal(t)
}
