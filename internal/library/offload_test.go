package library

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/source"
)

// offloadedAt is when model id was offloaded, 0 for not.
func (f *fixture) offloadedAt(t testing.TB, id int64) int64 {
	t.Helper()
	var at sql.NullInt64
	if err := f.db.Read().QueryRow(`SELECT offloaded_ms FROM models WHERE id = ?`, id).Scan(&at); err != nil {
		t.Fatal(err)
	}
	return at.Int64
}

// An offload sends only the model's own file to the Recycle Bin: its row
// stays, missing and offloaded, with the person's note, and so do the files
// beside it. Only a model its service can give again goes. The file back
// where it was makes it present again, and no longer offloaded.
func TestAnOffloadSendsTheFileAndKeepsTheRest(t *testing.T) {
	f := newFixture(t)
	bin := f.bin()
	f.add(t, "models")
	moon := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
	f.file(t, "models/loras/moon.preview.png", []byte("png"))
	f.file(t, "models/loras/moon.civitai.info", []byte("{}"))
	for i, n := range []string{"star", "gone", "direct", "hand"} {
		f.file(t, "models/loras/"+n+".safetensors", loraBytes(byte(2+i), 64))
	}
	f.scan(t)
	id := func(n string) int64 { return f.byRel(t, "loras/"+n+".safetensors").ID }
	f.hashed(t, "loras/moon.safetensors") // identified by its bytes, as a service's file is
	f.exec(t, `UPDATE models SET identity = ?, source = 'civitai', note = 'mine' WHERE id = ?`, source.CivitaiIdentity(5, 9), id("moon"))
	f.exec(t, `UPDATE models SET identity = ?, source = 'civitai', update_state = 'gone' WHERE id = ?`, source.CivitaiIdentity(6, 10), id("gone"))
	f.exec(t, `UPDATE models SET identity = ?, source = 'direct' WHERE id = ?`, source.DirectIdentity("https://example.com/direct.safetensors"), id("direct"))
	f.exec(t, `UPDATE models SET linked = ?, source = 'civitai' WHERE id = ?`, source.CivitaiIdentity(7, 11), id("hand"))
	all := ids(id("moon"), id("star"), id("gone"), id("direct"), id("hand"))

	plan, err := f.l.OffloadPreview(t.Context(), all)
	if err != nil {
		t.Fatal(err)
	}
	stays := map[string]string{}
	for _, m := range plan.Models {
		stays[m.Name] = m.Stays
	}
	want := map[string]string{
		"moon.safetensors":   "",
		"star.safetensors":   "it isn't identified, so there is nowhere to download it again from",
		"gone.safetensors":   "its service no longer lists it",
		"direct.safetensors": "it came from a direct link, which may not have it later",
		"hand.safetensors":   "it is linked manually to a page, whose file isn't the one here",
	}
	if !reflect.DeepEqual(stays, want) || plan.Count != 1 || plan.Frees != int64(len(loraBytes(1, 64))) {
		t.Fatalf("plan %+v; stays %q", plan, stays)
	}

	if _, err := f.l.Offload(t.Context(), all, "stale"); apperr.From(err).Code != apperr.Stale {
		t.Fatalf("a stale confirm: %v", err)
	}
	f.events()
	j, err := f.l.Offload(t.Context(), all, plan.Confirm)
	if err != nil {
		t.Fatal(err)
	}
	m := f.waitMove(t, j)
	if m.job.State != jobs.Done || m.kind != "models.offloaded" || !strings.HasPrefix(m.text, "Offloaded 1 model:") {
		t.Fatalf("the offload ended %s, %q: %q", m.job.State, m.kind, m.text)
	}
	if !reflect.DeepEqual(bin.paths, []string{moon}) {
		t.Fatalf("sent to the Recycle Bin: %q", bin.paths)
	}
	if got := f.ls(t, "models/loras"); slices.Contains(got, "moon.safetensors") || !slices.Contains(got, "moon.preview.png") || !slices.Contains(got, "moon.civitai.info") {
		t.Fatalf("left in its folder: %q", got)
	}
	r := f.byRel(t, "loras/moon.safetensors")
	if r.State != "missing" || r.Note != "mine" || f.offloadedAt(t, r.ID) == 0 {
		t.Fatalf("its row: %+v, offloaded at %d", r, f.offloadedAt(t, r.ID))
	}
	listed, err := f.l.ModelsByID(t.Context(), []int64{r.ID})
	if err != nil || !listed[r.ID].Offloaded || listed[r.ID].Status != "" {
		t.Fatalf("listed as %+v, %v", listed[r.ID], err)
	}
	if got, err := f.l.Offloaded(t.Context(), all); err != nil || !reflect.DeepEqual(got, []int64{r.ID}) {
		t.Fatalf("Offloaded = %v, %v", got, err)
	}

	// A scan finds it missing, as it is: still offloaded.
	f.scan(t)
	if f.offloadedAt(t, r.ID) == 0 {
		t.Fatal("a scan forgot it was offloaded")
	}
	// Put back from the Recycle Bin: the model again.
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64))
	f.scan(t)
	if r := f.byRel(t, "loras/moon.safetensors"); r.State != "present" || f.offloadedAt(t, r.ID) != 0 {
		t.Fatalf("back, its row is %+v, offloaded at %d", r, f.offloadedAt(t, r.ID))
	}
	if got, _ := f.l.Offloaded(t.Context(), all); len(got) != 0 {
		t.Fatalf("Offloaded after it came back = %v", got)
	}
}

// A file that changed after the preview keeps its model whole: the offload
// says why, and nothing goes.
func TestAnOffloadLeavesAFileThatChanged(t *testing.T) {
	f := newFixture(t)
	bin := f.bin()
	f.add(t, "models")
	f.file(t, "models/moon.safetensors", loraBytes(1, 64))
	f.scan(t)
	f.hashed(t, "moon.safetensors")
	r := f.byRel(t, "moon.safetensors")
	f.exec(t, `UPDATE models SET identity = ?, source = 'civitai' WHERE id = ?`, source.CivitaiIdentity(5, 9), r.ID)
	plan, err := f.l.OffloadPreview(t.Context(), ids(r.ID))
	if err != nil {
		t.Fatal(err)
	}
	list, _, err := f.l.offloading(t.Context(), ids(r.ID))
	if err != nil || len(list) != 1 {
		t.Fatalf("offloading = %d, %v", len(list), err)
	}
	f.file(t, "models/moon.safetensors", loraBytes(9, 128)) // changed since
	why, err := f.l.offloadOne(t.Context(), list[0])
	if err != nil || why != offloadChangedWhy {
		t.Fatalf("offloadOne = %q, %v", why, err)
	}
	if len(bin.paths) != 0 || f.offloadedAt(t, r.ID) != 0 || f.byRel(t, "moon.safetensors").State != "present" {
		t.Fatalf("binned %q; row %+v", bin.paths, f.byRel(t, "moon.safetensors"))
	}
	// And the job refuses a plan that changed.
	if _, err := f.l.Offload(t.Context(), ids(r.ID), plan.Confirm); !errors.Is(err, errOffloadStale) {
		t.Fatalf("Offload after a change: %v", err)
	}
}

// offloadable adds a model its service can give again, scanned and hashed,
// and answers its id and its file's path.
func (f *fixture) offloadable(t testing.TB, rel string, seed byte) (int64, string) {
	t.Helper()
	p := f.file(t, "models/"+rel, loraBytes(seed, 64))
	f.scan(t)
	id, _ := f.hashed(t, rel)
	f.exec(t, `UPDATE models SET identity = ?, source = 'civitai' WHERE id = ?`, source.CivitaiIdentity(int64(seed), int64(seed)+100), id)
	return id, p
}

// A stop while its file goes to the Recycle Bin still writes the row: the
// model is offloaded, not left present with no file.
func TestAnOffloadStoppedAsItsFileGoesIsOffloaded(t *testing.T) {
	f := newFixture(t)
	bin := f.bin()
	f.add(t, "models")
	id, _ := f.offloadable(t, "moon.safetensors", 1)
	list, _, err := f.l.offloading(t.Context(), ids(id))
	if err != nil || len(list) != 1 {
		t.Fatalf("offloading = %d, %v", len(list), err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	f.l.trash = func(paths []string) ([]string, error) {
		cancel()
		return bin.send(paths)
	}
	if why, err := f.l.offloadOne(ctx, list[0]); why != "" || err != nil {
		t.Fatalf("offloadOne = %q, %v", why, err)
	}
	if r := f.byRel(t, "moon.safetensors"); r.State != "missing" || f.offloadedAt(t, id) == 0 {
		t.Fatalf("its row %+v, offloaded at %d", r, f.offloadedAt(t, id))
	}
}

// A file that can't be found when its model's turn comes wasn't sent
// anywhere: an offload of many runs on after a drive drops, and each model
// on it stays as it was, present and not offloaded; so does one whose file
// alone was taken away meanwhile.
func TestAnOffloadLeavesAModelWhoseFileCantBeFoundAtItsTurn(t *testing.T) {
	for _, c := range []struct {
		name, why string
		take      func(f *fixture, files ...string) error // what happens once the first model went
	}{
		{"its drive went", awayWhy, func(f *fixture, _ ...string) error {
			return os.Rename(filepath.Join(f.dir, "models"), filepath.Join(f.dir, "unplugged"))
		}},
		{"its file went", offloadChangedWhy, func(_ *fixture, files ...string) error {
			for _, p := range files {
				os.Remove(p)
			}
			return nil
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			bin := f.bin()
			f.add(t, "models")
			a, pa := f.offloadable(t, "a/first.safetensors", 1)
			b, pb := f.offloadable(t, "b/second.safetensors", 2)
			f.l.step = func(s string) {
				if s == stepOffloadSent {
					f.l.step = nil
					if err := c.take(f, pa, pb); err != nil {
						t.Error(err)
					}
				}
			}
			plan, err := f.l.OffloadPreview(t.Context(), ids(a, b))
			if err != nil || plan.Count != 2 {
				t.Fatalf("plan %+v, %v", plan, err)
			}
			f.events()
			j, err := f.l.Offload(t.Context(), ids(a, b), plan.Confirm)
			if err != nil {
				t.Fatal(err)
			}
			got := f.waitMove(t, j)
			var stayed []row
			for _, r := range f.rows(t) {
				if r.State == "present" && f.offloadedAt(t, r.ID) == 0 {
					stayed = append(stayed, r)
				}
			}
			if len(bin.paths) != 1 || len(stayed) != 1 {
				t.Fatalf("went to the Recycle Bin %q, %d models as they were; want one of each (%q)", bin.paths, len(stayed), f.rels(t))
			}
			want := "Offloaded 1 model: its file is in the Recycle Bin, and Bring back downloads it again. 1 wasn't offloaded: " +
				filepath.Base(stayed[0].Rel) + ", as " + c.why + "."
			if got.text != want {
				t.Errorf("activity %q\nwant %q", got.text, want)
			}
		})
	}
}

// An identity says which file a service has; only a hash held for the file
// as it is on disk says this file is that one. A model whose file was saved
// over since it was identified, whether a scan has read it since or not, or
// whose file was never hashed, stays: Bring back would download another
// file than the one that went.
func TestAnOffloadLeavesAFileNoHashIsHeldFor(t *testing.T) {
	saveOver := func(t *testing.T, p string) {
		t.Helper()
		if err := os.WriteFile(p, loraBytes(9, 96<<10), 0o644); err != nil {
			t.Fatal(err)
		}
		later := time.Now().Add(time.Hour)
		if err := os.Chtimes(p, later, later); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name  string
		make  func(t *testing.T, f *fixture) (id int64, p string)
		stays bool
	}{
		{"as it was identified", func(t *testing.T, f *fixture) (int64, string) {
			id, _, p := f.identified(t)
			return id, p
		}, false},
		{"saved over since, and scanned", func(t *testing.T, f *fixture) (int64, string) {
			id, _, p := f.identified(t)
			saveOver(t, p)
			f.scan(t)
			return id, p
		}, true},
		{"saved over since the last scan", func(t *testing.T, f *fixture) (int64, string) {
			id, _, p := f.identified(t)
			saveOver(t, p)
			return id, p
		}, true},
		{"saved over since, scanned and hashed again", func(t *testing.T, f *fixture) (int64, string) {
			id, was, p := f.identified(t)
			saveOver(t, p)
			f.scan(t)
			if _, sum := f.hashed(t, "loras/moon.safetensors"); sum == was {
				t.Fatal("the hash it was identified by")
			}
			return id, p
		}, true},
		{"its time changed since, scanned and hashed again", func(t *testing.T, f *fixture) (int64, string) {
			id, was, p := f.identified(t)
			later := time.Now().Add(time.Hour)
			if err := os.Chtimes(p, later, later); err != nil {
				t.Fatal(err)
			}
			f.scan(t)
			if _, sum := f.hashed(t, "loras/moon.safetensors"); sum != was {
				t.Fatal("another hash")
			}
			return id, p
		}, false},
		{"never hashed", func(t *testing.T, f *fixture) (int64, string) {
			f.add(t, "models")
			p := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
			f.scan(t)
			id := f.byRel(t, "loras/moon.safetensors").ID
			f.exec(t, `UPDATE models SET identity = ?, source = 'civitai' WHERE id = ?`, source.CivitaiIdentity(5, 9), id)
			return id, p
		}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			bin := f.bin()
			id, p := c.make(t, f)
			plan, err := f.l.OffloadPreview(t.Context(), ids(id))
			if err != nil || len(plan.Models) != 1 {
				t.Fatalf("plan %+v, %v", plan, err)
			}
			if !c.stays {
				if plan.Count != 1 || plan.Models[0].Stays != "" {
					t.Fatalf("it stays: %+v", plan)
				}
				return
			}
			if want := "its file changed since it was identified, or was never hashed, so it may not be the file its service has"; plan.Count != 0 || plan.Models[0].Stays != want {
				t.Errorf("the preview offloads %d, and says it stays as %q\nwant %q", plan.Count, plan.Models[0].Stays, want)
			}
			if _, err := f.l.Offload(t.Context(), ids(id), plan.Confirm); !apperr.Is(err, apperr.Conflict) {
				t.Errorf("Offload = %v; want it refused", err)
			}
			// At its turn too, for a plan made while its hash was held.
			list, _, err := f.l.deleting(t.Context(), ids(id))
			if err != nil || len(list) != 1 {
				t.Fatalf("deleting = %d, %v", len(list), err)
			}
			list[0].beside = nil
			if why, err := f.l.offloadOne(t.Context(), list[0]); why == "" || err != nil {
				t.Errorf("offloadOne = %q, %v; want why it stays", why, err)
			}
			if _, err := os.Stat(p); err != nil || len(bin.paths) != 0 || f.offloadedAt(t, id) != 0 {
				t.Errorf("its file: %v; went to the Recycle Bin %q; offloaded at %d", err, bin.paths, f.offloadedAt(t, id))
			}
		})
	}
}

// What the plan read is weighed again as the job reaches the model: one its
// service no longer lists since, or unlinked from its identity, stays.
func TestAnOffloadWeighsTheModelAgain(t *testing.T) {
	for _, change := range []string{`update_state = 'gone'`, `identity = NULL, source = ''`} {
		t.Run(change, func(t *testing.T) {
			f := newFixture(t)
			bin := f.bin()
			f.add(t, "models")
			id, _ := f.offloadable(t, "moon.safetensors", 1)
			list, _, err := f.l.offloading(t.Context(), ids(id))
			if err != nil || len(list) != 1 {
				t.Fatalf("offloading = %d, %v", len(list), err)
			}
			f.exec(t, `UPDATE models SET `+change+` WHERE id = ?`, id)
			if why, err := f.l.offloadOne(t.Context(), list[0]); why == "" || err != nil {
				t.Fatalf("offloadOne = %q, %v", why, err)
			}
			if len(bin.paths) != 0 || f.offloadedAt(t, id) != 0 || f.byRel(t, "moon.safetensors").State != "present" {
				t.Fatalf("binned %q, offloaded at %d", bin.paths, f.offloadedAt(t, id))
			}
		})
	}
}

// A model whose file another model in the library keeps by a hard link frees
// nothing, whether or not that model is selected too.
func TestAnOffloadFreesNothingAHardLinkKeeps(t *testing.T) {
	f := newFixture(t)
	f.bin()
	f.add(t, "models")
	a, p := f.offloadable(t, "a.safetensors", 1)
	if err := os.Link(p, filepath.Join(filepath.Dir(p), "b.safetensors")); err != nil {
		t.Skip("no hard links here:", err)
	}
	f.scan(t)
	b := f.byRel(t, "b.safetensors").ID // not identified: it stays
	for _, sel := range []Selection{ids(a), ids(a, b)} {
		plan, err := f.l.OffloadPreview(t.Context(), sel)
		if err != nil || plan.Count != 1 || plan.Frees != 0 {
			t.Fatalf("%v: plan %+v, %v", sel.IDs, plan, err)
		}
	}
}

// An offload stopped dead between its steps: past the mark with its file
// still there, the model is as it was; past the send, it is offloaded.
func TestAnOffloadStoppedDeadIsRecovered(t *testing.T) {
	for _, c := range []struct {
		step, state string
		offloaded   bool
	}{{stepOffloadMarked, "present", false}, {stepOffloadSent, "missing", true}} {
		t.Run(c.step, func(t *testing.T) {
			f := newFixture(t)
			f.bin()
			f.add(t, "models")
			id, _ := f.offloadable(t, "moon.safetensors", 1)
			list, _, err := f.l.offloading(t.Context(), ids(id))
			if err != nil || len(list) != 1 {
				t.Fatalf("offloading = %d, %v", len(list), err)
			}
			f.l.step = func(s string) {
				if s == c.step {
					runtime.Goexit() // the process ends here: nothing after it runs
				}
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				f.l.offloadOne(t.Context(), list[0])
			}()
			<-done
			f.l.step = nil
			if err := f.l.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			if r := f.byRel(t, "moon.safetensors"); r.State != c.state || (f.offloadedAt(t, id) != 0) != c.offloaded {
				t.Fatalf("after Recover: %s, offloaded at %d", r.State, f.offloadedAt(t, id))
			}
			f.scan(t)
			if r := f.byRel(t, "moon.safetensors"); r.State != c.state || (f.offloadedAt(t, id) != 0) != c.offloaded {
				t.Fatalf("after a scan: %s, offloaded at %d", r.State, f.offloadedAt(t, id))
			}
		})
	}
}

// A model whose file is a symbolic link stays: sending the link away frees
// nothing, and bringing it back would download a copy it never had.
func TestAnOffloadLeavesASymbolicLink(t *testing.T) {
	f := newFixture(t)
	f.bin()
	f.add(t, "models")
	target := f.file(t, "elsewhere/moon.safetensors", loraBytes(1, 64))
	if err := os.Symlink(target, filepath.Join(f.dir, "models", "moon.safetensors")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	f.scan(t)
	id := f.byRel(t, "moon.safetensors").ID
	f.exec(t, `UPDATE models SET identity = ?, source = 'civitai' WHERE id = ?`, source.CivitaiIdentity(1, 101), id)
	plan, err := f.l.OffloadPreview(t.Context(), ids(id))
	if err != nil || plan.Count != 0 || plan.Frees != 0 || len(plan.Models) != 1 || !strings.Contains(plan.Models[0].Stays, "link") {
		t.Fatalf("plan %+v, %v", plan, err)
	}
}
