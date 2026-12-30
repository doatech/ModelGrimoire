package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/doatech/modelgrimoire/internal/sidecar"
)

func (f *fixture) changeModel(t testing.TB, id int64, c string) ModelDetail {
	t.Helper()
	var mc ModelChange
	if err := json.Unmarshal([]byte(c), &mc); err != nil {
		t.Fatal(err)
	}
	d, err := f.l.ChangeModel(t.Context(), id, mc)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// changeAsPerson is changeModel from a step hook inside a disk job: the change
// runs on a goroutine of its own, as the server runs the person's, and the
// hook waits for it. The job's goroutine holds its thread at background
// priority on Windows, where, on a busy runner, the change's writes and syncs
// queued behind everything else's until the test's minute ran out.
func (f *fixture) changeAsPerson(t testing.TB, id int64, c string) {
	t.Helper()
	var mc ModelChange
	if err := json.Unmarshal([]byte(c), &mc); err != nil {
		t.Error(err)
		return
	}
	done := make(chan error, 1)
	go func() {
		_, err := f.l.ChangeModel(context.Background(), id, mc)
		done <- err
	}()
	if err := <-done; err != nil {
		t.Errorf("changing model %d with %s: %v", id, c, err)
	}
}

func (f *fixture) count(t testing.TB, q string) int {
	t.Helper()
	w, err := f.l.Models(t.Context(), q, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	return w.Total
}

// A note and an adult mark go into the model's record, one made for them when
// it has none, so they survive a scan, a move and the database being emptied.
func TestANoteAndAnAdultMarkTravelWithTheFile(t *testing.T) {
	f := newFixture(t)
	root := f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
	// The service says it is adult, through another tool's file.
	f.file(t, "models/loras/moon.civitai.info", []byte(`{"id":5,"modelId":4,"name":"v1","model":{"name":"Moon","type":"LORA","nsfw":true}}`))
	f.scan(t)
	m := f.byRel(t, "loras/moon.safetensors")
	if !*f.described(t, "loras/moon.safetensors").ServiceAdult {
		t.Fatal("the service's adult flag wasn't read")
	}
	d := f.changeModel(t, m.ID, `{"note": "Glows at night", "adult": false, "mark": "keep"}`)
	if d.Note != "Glows at night" || d.AdultMark == nil || *d.AdultMark || d.Mark != "keep" {
		t.Fatalf("answered %+v", d)
	}
	rec, err := sidecar.ReadRecord(filepath.Join(f.dir, "models", "loras", "moon.safetensors.json"))
	if err != nil || rec.Note != "Glows at night" || rec.NSFWMark == nil || *rec.NSFWMark || rec.Filename != "moon.safetensors" || rec.Source.Provider != "" {
		t.Fatalf("the record %+v, %v", rec, err)
	}
	check := func(when string) {
		t.Helper()
		rel := "loras/SDXL/moon.safetensors"
		if when == "before the move" {
			rel = "loras/moon.safetensors"
		}
		got := f.described(t, rel)
		if got.Note != "Glows at night" || got.Adult == nil || *got.Adult || !*got.ServiceAdult {
			t.Fatalf("%s: note %q, adult %v, service's %v", when, got.Note, got.Adult, got.ServiceAdult)
		}
		if f.count(t, "has:note glows") != 1 || f.count(t, "is:adult") != 0 { // the person's mark over the service's
			t.Fatalf("%s: the queries don't follow", when)
		}
	}
	check("before the move")
	f.scan(t)
	check("before the move")
	f.move(t, ids(m.ID), to(root, "loras/SDXL"))
	check("after the move")
	f.exec(t, `DELETE FROM models`)
	f.scan(t)
	check("after the database was emptied")

	// Cleared, the note goes from the record too, and the adult mark is back
	// to the service's.
	m = f.byRel(t, "loras/SDXL/moon.safetensors")
	f.changeModel(t, m.ID, `{"note": "", "adult": null}`)
	rec, _ = sidecar.ReadRecord(filepath.Join(f.dir, "models", "loras", "SDXL", "moon.safetensors.json"))
	if rec.Note != "" || rec.NSFWMark != nil {
		t.Fatalf("cleared: %+v", rec)
	}
	f.scan(t)
	if got := f.described(t, "loras/SDXL/moon.safetensors"); got.Note != "" || got.Adult != nil || f.count(t, "is:adult") != 1 {
		t.Fatalf("after a scan: %q, %v, adult as the service says: %d", got.Note, got.Adult, f.count(t, "is:adult"))
	}
}

// A note goes into the record a download wrote, keeping the rest of it; with
// records off it stays in the database; another tool's .json of the record's
// name is left alone.
func TestANoteGoesWhereRecordsAre(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/a.safetensors", loraBytes(1, 64))
	sidecar.WriteRecord(filepath.Join(f.dir, "models", "a.safetensors.json"), sidecar.Record{Filename: "a.safetensors",
		Source: sidecar.Source{Provider: "civitai", ModelName: "Aurora", VersionID: 5, FileID: 6}})
	f.file(t, "models/b.safetensors", loraBytes(2, 64))
	f.file(t, "models/c.safetensors", loraBytes(3, 64))
	f.file(t, "models/c.safetensors.json", []byte(`{"description": "another tool's"}`))
	f.scan(t)
	f.changeModel(t, f.byRel(t, "a.safetensors").ID, `{"note": "kept"}`)
	if rec, _ := sidecar.ReadRecord(filepath.Join(f.dir, "models", "a.safetensors.json")); rec.Note != "kept" || rec.Source.ModelName != "Aurora" || rec.Source.FileID != 6 {
		t.Fatalf("the download's record %+v", rec)
	}
	f.l.opts.WriteRecords = func() bool { return false }
	f.changeModel(t, f.byRel(t, "b.safetensors").ID, `{"note": "only here"}`)
	if _, err := os.Stat(filepath.Join(f.dir, "models", "b.safetensors.json")); err == nil {
		t.Fatal("a record written with records off")
	}
	f.l.opts.WriteRecords = nil
	f.changeModel(t, f.byRel(t, "c.safetensors").ID, `{"note": "mine"}`)
	if b, _ := os.ReadFile(filepath.Join(f.dir, "models", "c.safetensors.json")); string(b) != `{"description": "another tool's"}` {
		t.Fatalf("another tool's file: %s", b)
	}
	if f.count(t, "has:note") != 3 {
		t.Fatal("a note isn't in the database")
	}
}

// Marking a selection adult, or not, changes those that aren't so already, in
// one event, writes each one's record, and leaves a moving model as it is.
func TestASelectionIsMarkedAdult(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/a.safetensors", loraBytes(1, 64))
	f.file(t, "models/a.civitai.info", []byte(`{"id":5,"modelId":4,"name":"v1","model":{"name":"A","type":"LORA","nsfw":true}}`))
	f.file(t, "models/b.safetensors", loraBytes(2, 64))
	f.file(t, "models/c.safetensors", loraBytes(3, 64))
	f.file(t, "models/d.safetensors", loraBytes(4, 64))
	f.scan(t)
	a, b, d := f.byRel(t, "a.safetensors"), f.byRel(t, "b.safetensors"), f.byRel(t, "d.safetensors")
	f.exec(t, `INSERT INTO moves (model_id, plan, phase) VALUES (?, '{}', 'copying')`, d.ID)
	f.events()
	n, err := f.l.MarkAdult(t.Context(), Selection{Query: ptr("")}, true)
	if err != nil || n != 2 || f.count(t, "is:adult") != 3 { // b and c; a was, d is moving
		t.Fatalf("%d changed, %v; %d adult", n, err, f.count(t, "is:adult"))
	}
	var events int
	for _, e := range f.events() {
		if e.Type == "models.changed" {
			events++
		}
	}
	if events != 1 {
		t.Fatalf("%d events", events)
	}
	if rec, err := sidecar.ReadRecord(filepath.Join(f.dir, "models", "b.safetensors.json")); err != nil || rec.NSFWMark == nil || !*rec.NSFWMark {
		t.Fatalf("b's record %+v, %v", rec, err)
	}
	if got := f.described(t, "d.safetensors"); got.Adult != nil {
		t.Fatalf("the moving model was marked: %v", *got.Adult)
	}
	// Not adult: the person's mark over the service's.
	if n, err := f.l.MarkAdult(t.Context(), ids(a.ID, b.ID), false); err != nil || n != 2 || f.count(t, "is:adult") != 1 {
		t.Fatalf("not adult: %d changed, %v; %d adult", n, err, f.count(t, "is:adult"))
	}
	if got := f.described(t, "a.safetensors"); got.Adult == nil || *got.Adult {
		t.Fatalf("a's mark %v", got.Adult)
	}
	if _, err := f.l.MarkAdult(t.Context(), Selection{}, true); err == nil {
		t.Fatal("a selection of nothing was taken")
	}
}

func TestAChangeIsChecked(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/a.safetensors", loraBytes(1, 64))
	f.scan(t)
	id := f.byRel(t, "a.safetensors").ID
	for _, c := range []string{`{"note": "` + strings.Repeat("x", MaxNote+1) + `"}`, `{"mark": "maybe"}`} {
		var mc ModelChange
		json.Unmarshal([]byte(c), &mc)
		if _, err := f.l.ChangeModel(t.Context(), id, mc); err == nil {
			t.Errorf("%.40s… was taken", c)
		}
	}
	var mc ModelChange
	json.Unmarshal([]byte(`{"note": "x"}`), &mc)
	if _, err := f.l.ChangeModel(t.Context(), 9999, mc); err == nil {
		t.Error("a model that isn't there was changed")
	}
}

// Marks on many models selected by a query are one statement and one event:
// 2,000 here, several of the batches other writes announce in.
func TestMarksOnManyModelsAreOneEvent(t *testing.T) {
	f := newFixture(t)
	manyModels(t, f, 2000)
	f.events()
	n, err := f.l.Mark(t.Context(), Selection{Query: ptr(""), Except: []int64{1}}, "keep")
	if err != nil || n != 1999 {
		t.Fatalf("%d changed, %v", n, err)
	}
	var events int
	for _, e := range f.events() {
		if e.Type == "models.changed" {
			events++
			var d struct{ IDs []int64 }
			json.Unmarshal(e.Data, &d)
			if len(d.IDs) != 1999 {
				t.Fatalf("an event of %d ids", len(d.IDs))
			}
		}
	}
	if events != 1 || f.count(t, "is:keep") != 1999 || f.count(t, "is:remove") != 0 {
		t.Fatalf("%d events, %d kept", events, f.count(t, "is:keep"))
	}
	if n, err := f.l.Mark(t.Context(), Selection{Query: ptr("")}, "keep"); err != nil || n != 1 {
		t.Fatalf("marking again changed %d, %v", n, err)
	}
	if _, err := f.l.Mark(t.Context(), Selection{Query: ptr("")}, "maybe"); err == nil {
		t.Fatal("an unknown mark was taken")
	}
}

// A note set while a move runs: on a model not moved yet, it stays, and its
// record goes with it; on one being moved, it is refused, rather than written
// where the model was. Records on or off.
func TestANoteWhileAMoveRuns(t *testing.T) {
	for _, records := range []bool{true, false} {
		t.Run(fmt.Sprint("records ", records), func(t *testing.T) {
			f := newFixture(t)
			f.l.opts.WriteRecords = func() bool { return records }
			f.l.volumes = func(string, string) bool { return false } // copied: a moment to act in
			root := f.add(t, "models")
			f.file(t, "models/loras/a.safetensors", loraBytes(1, 64))
			f.file(t, "models/loras/b.safetensors", loraBytes(2, 64))
			f.scan(t)
			a, b := f.byRel(t, "loras/a.safetensors"), f.byRel(t, "loras/b.safetensors")
			copying, goOn := make(chan struct{}), make(chan struct{})
			release := sync.OnceFunc(func() { close(goOn) })
			t.Cleanup(release) // a failed check doesn't leave the move waiting
			first := true
			f.l.step = func(s string) {
				if s == stepCopying && first {
					first = false
					copying <- struct{}{}
					<-goOn
				}
			}
			f.events()
			j, err := f.l.Move(t.Context(), Selection{Query: ptr("")}, to(root, "loras/SDXL"))
			if err != nil {
				t.Fatal(err)
			}
			<-copying // a is being copied; b waits its turn
			_, err = f.l.ChangeModel(t.Context(), a.ID, ModelChange{Note: ptr("for a")})
			wantCode(t, err, "conflict")
			// A restore's change skips it too (#110's review).
			if skipped, err := f.l.SetPersonal(t.Context(), []PersonalChange{{ID: a.ID, To: Personal{Note: "restored"}}}); err != nil || !slices.Equal(skipped, []int64{a.ID}) {
				t.Fatalf("a restore while it moves: skipped %v, %v", skipped, err)
			}
			f.changeModel(t, b.ID, `{"note": "for b", "mark": "keep"}`)
			release()
			if got := f.waitMove(t, j); got.text != "Moved 2 models to loras / SDXL." {
				t.Fatalf("activity %q", got.text)
			}
			if d, err := f.l.ModelDetail(t.Context(), b.ID); err != nil || d.Note != "for b" || d.Mark != "keep" || d.Path != "loras/SDXL/b.safetensors" {
				t.Fatalf("b after the move: %+v, %v", d, err)
			}
			if d, err := f.l.ModelDetail(t.Context(), a.ID); err != nil || d.Note != "" {
				t.Fatalf("a after the move: %+v, %v", d, err)
			}
			want := "loras/SDXL/a.safetensors loras/SDXL/b.safetensors"
			if records {
				want += " loras/SDXL/b.safetensors.json"
				if rec, err := sidecar.ReadRecord(filepath.Join(f.dir, "models", "loras", "SDXL", "b.safetensors.json")); err != nil || rec.Note != "for b" {
					t.Fatalf("b's record %+v, %v", rec, err)
				}
			}
			if files := f.files(t, "models"); strings.Join(files, " ") != want {
				t.Fatalf("files %q", files)
			}
		})
	}
}

// A note, an adult mark or an identity set while a scan reads the model's
// changed file stays once the scan writes it: the row is merged again inside
// the write, not over what the scan read before its walk (review finding 7).
// Records off, so nothing on disk brings the note back.
func TestANoteSetWhileAScanReadsSurvivesIt(t *testing.T) {
	f := newFixture(t)
	f.l.opts.WriteRecords = func() bool { return false }
	f.add(t, "models")
	f.file(t, "models/loras/a.safetensors", loraBytes(1, 64))
	f.scan(t)
	a := f.byRel(t, "loras/a.safetensors")
	f.file(t, "models/loras/a.safetensors", loraBytes(2, 66)) // changed: read again
	var changed error
	f.l.step = func(s string) {
		if s == stepScanReading {
			_, changed = f.l.ChangeModel(t.Context(), a.ID, ModelChange{Note: ptr("my note"), Adult: Nullable[bool]{Set: true, Value: ptr(true)}})
			if changed == nil {
				changed = f.db.Write(t.Context(), func(tx *sql.Tx) error {
					_, err := tx.Exec(`UPDATE models SET identity = '{"url":"https://example.com/a.safetensors"}', source = 'direct' WHERE id = ?`, a.ID)
					return err
				})
			}
		}
	}
	f.scan(t)
	f.l.step = nil
	if changed != nil {
		t.Fatal(changed)
	}
	d, err := f.l.ModelDetail(t.Context(), a.ID)
	if err != nil || d.Note != "my note" || d.AdultMark == nil || !*d.AdultMark || d.Size != int64(len(loraBytes(2, 66))) {
		t.Fatalf("after the scan: %+v, %v", d, err)
	}
	if m := f.described(t, "loras/a.safetensors"); m.Identity != `{"url":"https://example.com/a.safetensors"}` || m.Source != "direct" {
		t.Fatalf("identity %+v", m)
	}
	// Its words are searched as set.
	if n := f.count(t, "my note"); n != 1 {
		t.Fatalf("a search for its note found %d", n)
	}
}

// A change of the adult mark alone keeps the note the row has when it is
// written, and the words searched are its title and note as they are then:
// ChangeModel reads the row inside its write (review finding 7). In a bubble,
// so the change is known to wait for the write before it is committed.
func TestAChangeKeepsWhatTheRowHasWhenWritten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t)
		f.add(t, "models")
		f.file(t, "models/loras/a.safetensors", loraBytes(1, 64))
		f.scan(t)
		a := f.byRel(t, "loras/a.safetensors")
		done := make(chan error, 1)
		err := f.db.Write(t.Context(), func(tx *sql.Tx) error {
			if _, err := tx.Exec(`UPDATE models SET title = 'Moonlit Lake', note = 'theirs' WHERE id = ?`, a.ID); err != nil {
				return err
			}
			// The change waits for this write; before the fix, it read the
			// row as it was before it.
			go func() {
				_, err := f.l.ChangeModel(context.Background(), a.ID, ModelChange{Adult: Nullable[bool]{Set: true, Value: ptr(true)}})
				done <- err
			}()
			synctest.Wait()
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		d, err := f.l.ModelDetail(t.Context(), a.ID)
		if err != nil || d.Note != "theirs" || d.AdultMark == nil || !*d.AdultMark {
			t.Fatalf("%+v, %v", d, err)
		}
		if n := f.count(t, "moonlit theirs"); n != 1 {
			t.Fatalf("a search for its title and note found %d", n)
		}
	})
}

// heldAt runs first and, once it is at step (stepPersonal: it has committed
// a change and not yet written the record), starts each of then. It answers
// how many of them ended before first went on from there, and their errors.
// In a bubble, so one waiting is known to.
func (f *fixture) heldAt(t *testing.T, step string, first func(), then ...func() error) (early int, errs []error) {
	t.Helper()
	done := make(chan error, len(then))
	held := false
	f.l.step = func(s string) {
		if s != step || held {
			return
		}
		held = true
		for _, fn := range then {
			go func() { done <- fn() }()
		}
		synctest.Wait()
		early = len(done)
	}
	first()
	if !held {
		t.Fatalf("first never got to %s", step)
	}
	for range then {
		errs = append(errs, <-done)
	}
	f.l.step = nil
	return early, errs
}

// recordIsRow fails unless the record of the model at rel says the row's note
// and adult mark.
func (f *fixture) recordIsRow(t *testing.T, id int64, rel string) {
	t.Helper()
	d, err := f.l.ModelDetail(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := sidecar.ReadRecord(filepath.Join(f.dir, "models", filepath.FromSlash(rel)+".json"))
	if err != nil || rec.Note != d.Note || !sameBool(rec.NSFWMark, d.AdultMark) {
		t.Fatalf("the row says %q, %v; the record %+v, %v", d.Note, d.AdultMark, rec, err)
	}
}

// Changes to one model at once write its record in the order they were
// committed, whichever goes first: the record says what the row says (#349).
func TestChangesAtOnceLeaveTheRecordAsTheRow(t *testing.T) {
	firsts := map[string]func(t *testing.T, f *fixture, id int64){
		"a note": func(t *testing.T, f *fixture, id int64) { f.changeModel(t, id, `{"note": "first", "adult": true}`) },
		"a selection marked adult": func(t *testing.T, f *fixture, id int64) {
			if _, err := f.l.MarkAdult(t.Context(), Selection{IDs: []int64{id}}, true); err != nil {
				t.Error(err)
			}
		},
		"a restore": func(t *testing.T, f *fixture, id int64) {
			if _, err := f.l.SetPersonal(t.Context(), []PersonalChange{{ID: id, To: Personal{Note: "restored", Adult: ptr(true)}}}); err != nil {
				t.Error(err)
			}
		},
	}
	for name, first := range firsts {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFixture(t)
				f.add(t, "models")
				f.file(t, "models/loras/a.safetensors", loraBytes(1, 64))
				f.scan(t)
				a := f.byRel(t, "loras/a.safetensors").ID
				early, errs := f.heldAt(t, stepPersonal, func() { first(t, f, a) },
					func() error {
						_, err := f.l.ChangeModel(context.Background(), a, ModelChange{Note: ptr("second")})
						return err
					},
					func() error {
						_, err := f.l.MarkAdult(context.Background(), Selection{IDs: []int64{a}}, false)
						return err
					})
				if early != 0 || errs[0] != nil || errs[1] != nil {
					t.Fatalf("%d went past the first's record; %v", early, errs)
				}
				f.recordIsRow(t, a, "loras/a.safetensors")
			})
		})
	}
}

// A model's change holds up no other model's: a note on one isn't kept
// waiting for the records of a selection it isn't in (#349's review).
func TestAChangeWaitsForItsModelAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t)
		f.add(t, "models")
		f.file(t, "models/a.safetensors", loraBytes(1, 64))
		f.file(t, "models/b.safetensors", loraBytes(2, 64))
		f.scan(t)
		a, b := f.byRel(t, "a.safetensors").ID, f.byRel(t, "b.safetensors").ID
		early, errs := f.heldAt(t, stepPersonal, func() {
			if _, err := f.l.MarkAdult(t.Context(), Selection{IDs: []int64{a}}, true); err != nil {
				t.Error(err)
			}
		}, func() error {
			_, err := f.l.ChangeModel(context.Background(), b, ModelChange{Note: ptr("b's")})
			return err
		})
		if early != 1 || errs[0] != nil {
			t.Fatalf("b's note waited for a's record: %d ended, %v", early, errs)
		}
	})
}

// A note saved as a relink writes the record waits for it, so the record
// says the note the row has (#349's review).
func TestANoteWhileARelinkWritesTheRecord(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t)
		f.add(t, "models")
		f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
		f.withRecord(t, "models/loras/moon.safetensors", "kept")
		f.scan(t)
		m := f.byRel(t, "loras/moon.safetensors").ID
		time.Sleep(time.Second) // the bubble's clock: its file comes after the scan that last saw it
		f.moveAway(t, "models/loras/moon.safetensors", "models/other/moonlight.safetensors")
		if err := os.Rename(filepath.Join(f.dir, "models", "loras", "moon.safetensors.json"),
			filepath.Join(f.dir, "models", "other", "moonlight.safetensors.json")); err != nil {
			t.Fatal(err)
		}
		f.scan(t)
		n := f.byRel(t, "other/moonlight.safetensors").ID
		if found, err := f.l.Candidates(t.Context(), []int64{m}); err != nil || found[m].ID != n {
			t.Fatalf("candidates %+v %v", found, err)
		}
		early, errs := f.heldAt(t, stepPersonal, func() {
			if why, err := f.l.Relink(t.Context(), m, n); why != "" || err != nil {
				t.Errorf("not relinked: %q %v", why, err)
			}
		}, func() error {
			_, err := f.l.ChangeModel(context.Background(), m, ModelChange{Note: ptr("newer")})
			return err
		})
		if early != 0 || errs[0] != nil {
			t.Fatalf("the note went past the relink's record: %d, %v", early, errs)
		}
		f.recordIsRow(t, m, "other/moonlight.safetensors")
	})
}

// A note saved while a move plans the model waits for its journal row: a
// record made then wouldn't be in the plan, and would stay where the model
// was (#349's review).
func TestANoteWhileAMovePlans(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t)
		root := f.add(t, "models")
		f.file(t, "models/loras/a.safetensors", loraBytes(1, 64))
		f.scan(t)
		a := f.byRel(t, "loras/a.safetensors").ID
		var early bool
		done := make(chan error, 1)
		asked := false
		f.l.volumes = func(string, string) bool { // asked once its files are chosen
			if !asked {
				asked = true
				go func() {
					_, err := f.l.ChangeModel(context.Background(), a, ModelChange{Note: ptr("kept")})
					done <- err
				}()
				synctest.Wait()
				early = len(done) > 0
			}
			return true
		}
		f.move(t, Selection{IDs: []int64{a}}, to(root, "loras/SDXL"))
		if early {
			t.Fatal("the note went past the move's plan")
		}
		// Refused while it moves, or written where it is once it has moved.
		want := "loras/SDXL/a.safetensors"
		if err := <-done; err == nil {
			want += " loras/SDXL/a.safetensors.json"
			f.recordIsRow(t, a, "loras/SDXL/a.safetensors")
		} else {
			wantCode(t, err, "conflict")
		}
		if files := f.files(t, "models"); strings.Join(files, " ") != want {
			t.Fatalf("files %q", files)
		}
	})
}

// A scan that follows a model moved outside the app, its record with it,
// keeps a note saved while it ran: newer than the one the record held when
// the walk read it.
func TestANoteSetWhileAScanFollowsAMovedModelSurvivesIt(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/a/moon.safetensors", loraBytes(1, 64))
	f.withRecord(t, "models/a/moon.safetensors", "old")
	f.scan(t)
	m := f.byRel(t, "a/moon.safetensors")
	if err := os.MkdirAll(filepath.Join(f.dir, "models", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"moon.safetensors", "moon.safetensors.json"} {
		if err := os.Rename(filepath.Join(f.dir, "models", "a", name), filepath.Join(f.dir, "models", "b", name)); err != nil {
			t.Fatal(err)
		}
	}
	var changed error
	var once sync.Once
	f.l.step = func(s string) {
		if s == stepScanWriting {
			once.Do(func() { _, changed = f.l.ChangeModel(context.Background(), m.ID, ModelChange{Note: ptr("new")}) })
		}
	}
	f.scan(t)
	f.l.step = nil
	if changed != nil {
		t.Fatal(changed)
	}
	if r := f.byRel(t, "b/moon.safetensors"); r.ID != m.ID || r.Note != "new" {
		t.Fatalf("after the scan: %+v", r)
	}
	f.scan(t)
	if r := f.byRel(t, "b/moon.safetensors"); r.Note != "new" {
		t.Fatalf("after the next scan: %+v", r)
	}
}
