package tend

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/queue"
	"github.com/doatech/modelgrimoire/internal/sidecar"
)

// weights is a safetensors file of one tensor of dtype, its bytes filled
// from seed, so two seeds are two files.
func weights(dtype string, seed byte, n int) string {
	size := map[string]int{"F32": 4, "F16": 2, "BF16": 2}[dtype]
	j := fmt.Sprintf(`{"lora_unet_a.lora_down.weight":{"dtype":"%s","shape":[%d],"data_offsets":[0,%d]}}`, dtype, n, n*size)
	b := append(binary.LittleEndian.AppendUint64(nil, uint64(len(j))), j...)
	for i := range n * size {
		b = append(b, seed+byte(i))
	}
	return string(b)
}

// civitai writes our record of a model from Civitai beside it.
func (f *fixture) civitai(t testing.TB, rel string, model, version, file int64, versionName, base string) {
	t.Helper()
	p := filepath.Join(f.dir, filepath.FromSlash(rel))
	rec := sidecar.Record{Filename: filepath.Base(p), Source: sidecar.Source{Provider: "civitai", URL: "https://civitai.com/api/download/models/1",
		ModelID: model, VersionID: version, FileID: file, VersionName: versionName}, Usage: sidecar.Usage{BaseModel: base}}
	if _, err := sidecar.WriteRecord(p+".json", rec); err != nil {
		t.Fatal(err)
	}
}

// Identify is offered on Space only where the Unidentified list could look
// the file up: one file, not kept off that list. A set of shards, or a file
// Ignored there, is listed to delete or keep alone.
func TestSpaceOffersIdentifyWhereUnidentifiedCould(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	grow := func(rel string, size int64) {
		p := f.file(t, rel, weights("F16", 9, 64))
		fh, err := os.OpenFile(p, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		fsx.Allocate(fh, size)
		fh.Close()
	}
	grow("models/loras/set-00001-of-00002.safetensors", 600<<20)
	grow("models/loras/set-00002-of-00002.safetensors", 600<<20)
	grow("models/loras/ignored.safetensors", 1<<30)
	grow("models/loras/lone.safetensors", 1<<30)
	f.scan(t)
	if j := f.waitKind(t, "hash"); j.State != jobs.Done {
		t.Fatalf("hashing ended %s", j.State)
	}
	plan, err := f.t.Plan(t.Context(), []Pick{{Kind: Unidentified, ID: f.modelID(t, "ignored.safetensors"), Fix: "keep"}})
	if err != nil || len(plan.Steps) != 1 {
		t.Fatalf("keeping it off Unidentified: %+v, %v", plan, err)
	}
	f.apply(t, plan.Confirm)
	fixes := map[string][]string{}
	for _, it := range f.list(t, Space, ReasonUnidentified) {
		fixes[it.Name] = it.Fixes
	}
	want := map[string][]string{
		"set-00001-of-00002.safetensors": {"delete", "keep"},
		"ignored.safetensors":            {"delete", "keep"},
		"lone.safetensors":               {"identify", "delete", "keep"},
	}
	if len(fixes) != len(want) {
		t.Fatalf("Space's unidentified files: %v", fixes)
	}
	for name, w := range want {
		if !slices.Equal(fixes[name], w) {
			t.Errorf("%s takes %v, want %v", name, fixes[name], w)
		}
	}
}

// waitKind waits for a job of a kind to end.
func (f *fixture) waitKind(t testing.TB, kind string) jobs.Job {
	t.Helper()
	for deadline := time.After(time.Minute); ; {
		select {
		case e := <-f.sub.C():
			var j jobs.Job
			if e.Type == "job.done" && json.Unmarshal(e.Data, &j) == nil && j.Kind == kind {
				return j
			}
		case <-deadline:
			t.Fatalf("no %s job ended", kind)
		}
	}
}

// reasons is the Space list, each item as "reason rel" under every reason it
// has, and whether it is safe.
func (f *fixture) reasons(t testing.TB) []string {
	t.Helper()
	var out []string
	for _, r := range spaceReasons {
		for _, it := range f.list(t, Space, r) {
			s := r + " " + it.Folder.Path + "/" + it.Name
			if it.Safe {
				s += " (safe)"
			}
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return out
}

// Each of Space's reasons lists what it should: proven duplicates but the
// copy kept, fp32 files beside an fp16 of the same version (safe) or the same
// name (not), versions older than another of the same model and base, what
// is marked remove, and large files not found on any service.
func TestSpaceListsEachReason(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	f.root(t, "other")
	f.file(t, "models/loras/a.safetensors", weights("F16", 1, 64))
	f.civitai(t, "models/loras/a.safetensors", 10, 100, 1000, "v1.0", "SDXL")
	f.file(t, "models/loras/a_fp32.safetensors", weights("F32", 1, 64))
	f.civitai(t, "models/loras/a_fp32.safetensors", 10, 100, 1001, "v1.0", "SDXL")
	f.file(t, "models/loras/b.safetensors", weights("F16", 2, 64))
	f.civitai(t, "models/loras/b.safetensors", 10, 101, 1002, "v2.0", "SDXL")
	f.file(t, "models/loras/c.safetensors", weights("F16", 3, 64))
	f.civitai(t, "models/loras/c.safetensors", 10, 102, 1003, "v3.0", "Pony") // another base: no newer version of a or b
	f.file(t, "models/vae/n_fp32.safetensors", weights("F32", 4, 64))
	f.file(t, "models/vae/n_fp16.safetensors", weights("F16", 4, 64))
	f.file(t, "models/x/d.safetensors", weights("F16", 5, 64))
	f.file(t, "other/x/d.safetensors", weights("F16", 5, 64)) // the same bytes, in another library folder
	f.file(t, "models/e.safetensors", weights("F16", 6, 64))
	big := f.file(t, "models/big.safetensors", weights("F16", 7, 64))
	fh, _ := os.OpenFile(big, os.O_RDWR, 0)
	fsx.Allocate(fh, 1<<30)
	fh.Close()
	f.scan(t)
	if j := f.waitKind(t, "hash"); j.State != jobs.Done {
		t.Fatalf("hashing ended %s", j.State)
	}
	if _, err := f.lib.Mark(t.Context(), library.Selection{IDs: []int64{f.modelID(t, "e.safetensors")}}, "remove"); err != nil {
		t.Fatal(err)
	}

	want := []string{
		"duplicate x/d.safetensors (safe)", // on the drive of the copy kept: it can be a hard link
		"fp32 loras/a_fp32.safetensors (safe)", "fp32 vae/n_fp32.safetensors",
		"marked /e.safetensors",
		"older loras/a.safetensors", "older loras/a_fp32.safetensors",
		"unidentified /big.safetensors",
	}
	if got := f.reasons(t); !slices.Equal(got, want) {
		t.Fatalf("Space lists\n%q\nwant\n%q", got, want)
	}
	// A large unidentified file is listed under its reason alone, looked up
	// first; the whole list, and what it could free, leave it out.
	big1 := f.list(t, Space, ReasonUnidentified)
	if len(big1) != 1 || big1[0].Frees != 1<<30 || big1[0].Safe || !slices.Equal(big1[0].Fixes, []string{"identify", "delete", "keep"}) {
		t.Fatalf("unidentified: %+v", big1)
	}
	all := f.list(t, Space, "")
	if len(all) != 5 || slices.ContainsFunc(all, func(it Item) bool { return it.Name == "big.safetensors" }) {
		t.Fatalf("all leaves the unidentified file out: %+v", all)
	}
	for _, it := range all {
		if it.Folder.Path == "x" && it.Folder.Root == f.rootID(t, "models") {
			t.Fatal("the duplicate kept, in the main folder, is listed")
		}
		fixes := []string{"delete", "keep"}
		if it.Reason == ReasonDuplicate {
			fixes = []string{"link", "delete", "keep"}
		}
		// A row says why where its head doesn't: marked to remove says nothing more.
		if (it.Why == "") != (it.Reason == ReasonMarked) || !slices.Equal(it.Fixes, fixes) {
			t.Fatalf("item %+v", it)
		}
	}
	c := f.count(t, Space)
	if c.Count != 5 || len(c.Reasons) != 5 || c.Reasons[0].Reason != ReasonDuplicate || c.Reasons[0].Count != 1 || c.Size >= 1<<30 {
		t.Fatalf("count %+v", c)
	}
	if u := c.Reasons[4]; u.Reason != ReasonUnidentified || u.Count != 1 || u.Size != 1<<30 {
		t.Fatalf("the unidentified reason's own count %+v", u)
	}
	// Its pick plans a look-up, as the Unidentified list's does; another
	// reason's model isn't looked up.
	plan, err := f.t.Plan(t.Context(), []Pick{{Kind: Space, ID: big1[0].ID, Fix: "identify"}, {Kind: Space, ID: all[0].ID, Fix: "identify"}})
	if err != nil || len(plan.Steps) != 1 || plan.Steps[0].Op != "identify" || plan.Steps[0].Kind != Space || plan.Steps[0].Frees != 0 ||
		len(plan.Refused) != 1 || plan.Refused[0].ID != all[0].ID || plan.Refused[0].Name == "" {
		t.Fatalf("identify on Space: %+v, %v", plan, err)
	}
	// Kept off for good.
	if _, err := f.t.Keep(t.Context(), Space, []int64{all[0].ID}); err != nil {
		t.Fatal(err)
	}
	if c := f.count(t, Space); c.Count != 4 {
		t.Fatalf("count after keep %+v", c)
	}
}

// modelID is the id of the model of a file name.
func (f *fixture) modelID(t testing.TB, file string) int64 {
	t.Helper()
	w, err := f.lib.Models(t.Context(), "", 0, library.MaxWindow)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range w.Items {
		if m.File == file {
			return m.ID
		}
	}
	t.Fatalf("no model %s", file)
	return 0
}

func (f *fixture) rootID(t testing.TB, label string) string {
	t.Helper()
	roots, err := f.lib.Roots(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range roots {
		if r.Label == label {
			return r.ID
		}
	}
	t.Fatalf("no library folder %s", label)
	return ""
}

// A duplicate is listed as one only once its SHA256 is proven: the same size
// and fingerprint aren't enough, and a file that differs where the
// fingerprint doesn't look isn't one. The copy kept is the one our record is
// beside, then the one in the main folder, then the oldest.
func TestADuplicateIsListedOnlyOnceItsHashIsProven(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	f.root(t, "other")
	same := weights("F16", 9, 300<<10) // larger than the fingerprint reads whole
	f.file(t, "other/d.safetensors", same)
	f.file(t, "models/d.safetensors", same)
	// The same size and the same bytes where the fingerprint reads, but not
	// all of them.
	differs := []byte(same)
	differs[len(differs)-200<<10] ^= 0xff
	f.file(t, "models/near/d.safetensors", string(differs))
	f.scan(t)
	f.waitKind(t, "hash")
	if got := f.reasons(t); !slices.Equal(got, []string{"duplicate /d.safetensors (safe)"}) || f.list(t, Space, ReasonDuplicate)[0].Folder.Root != f.rootID(t, "other") {
		t.Fatalf("Space lists %q", got)
	}
	// Without the hashes proven, none is a duplicate.
	f.exec(t, `UPDATE models SET sha256 = NULL`)
	if got := f.reasons(t); len(got) != 0 {
		t.Fatalf("without hashes, Space lists %q", got)
	}
	// A hash for another time of the file isn't proof either.
	f.exec(t, `UPDATE models SET sha256 = 'a', sha256_mtime_ms = 1`)
	if got := f.reasons(t); len(got) != 0 {
		t.Fatalf("with old hashes, Space lists %q", got)
	}

	// Our record beside one keeps that one.
	f.exec(t, `UPDATE models SET sha256 = NULL`)
	if _, err := sidecar.WriteRecord(filepath.Join(f.dir, "other", "d.safetensors.json"), sidecar.Record{Filename: "d.safetensors", Note: "mine"}); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	f.waitKind(t, "hash")
	dups := f.list(t, Space, ReasonDuplicate)
	if len(dups) != 1 || dups[0].Folder.Root != f.rootID(t, "models") || !strings.Contains(dups[0].Why, "other") {
		t.Fatalf("duplicates %+v", dups)
	}
}

// A symbolic link the person made to a model's file has its file key, but
// isn't a hard link: Space doesn't list it as one, and never keeps it as
// the copy a duplicate leaves; deleting its target says nothing keeps the
// bytes.
func TestASymbolicLinkIsntAHardLink(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	same := weights("F16", 9, 300<<10)
	target := f.file(t, "models/a/d.safetensors", same)
	f.file(t, "models/c/d.safetensors", same) // a copy of its own
	os.MkdirAll(filepath.Join(f.dir, "models", "b"), 0o755)
	if err := os.Symlink(target, filepath.Join(f.dir, "models", "b", "d.safetensors")); err != nil {
		t.Skipf("can't make a link here: %v", err)
	}
	f.scan(t)
	f.waitKind(t, "hash")
	got := f.reasons(t)
	if len(got) != 1 || !strings.HasPrefix(got[0], "duplicate ") || strings.Contains(got[0], "b/") {
		t.Fatalf("Space lists %q", got)
	}
	if dup := f.list(t, Space, ReasonDuplicate)[0]; strings.Contains(dup.Why, " b.") || strings.Contains(dup.Why, "in b") {
		t.Fatalf("the copy kept is the link: %q", dup.Why)
	}
	prev, err := f.lib.DeletePreview(t.Context(), library.Selection{IDs: []int64{f.byPath(t, "a/d.safetensors")}})
	if err != nil || len(prev.Models) != 1 || prev.Models[0].Files[0].KeptBy != "" || prev.Frees != int64(len(same)) {
		t.Fatalf("deleting the target %+v %v", prev, err)
	}
}

func (f *fixture) exec(t testing.TB, q string, args ...any) {
	t.Helper()
	err := f.db.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), q, args...)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Deleting a duplicate takes it and the files beside it to the Recycle Bin,
// and checks just before it runs that the copy it leaves is as its hash was
// worked out for: a copy changed meanwhile keeps it.
func TestDeletingADuplicateChecksTheCopyItLeaves(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	f.root(t, "other")
	same := weights("F16", 3, 64)
	keeper := f.file(t, "models/x/d.safetensors", same)
	copyOf := f.file(t, "other/x/d.safetensors", same)
	beside := []string{f.file(t, "other/x/d.civitai.info", "{}"), f.file(t, "other/x/d.preview.png", "\x89PNG\r\n\x1a\n")}
	f.file(t, "models/y/e.safetensors", weights("F16", 4, 64))
	eCopy := f.file(t, "other/y/e.safetensors", weights("F16", 4, 64))
	f.scan(t)
	f.waitKind(t, "hash")
	dups := f.list(t, Space, ReasonDuplicate)
	if len(dups) != 2 {
		t.Fatalf("duplicates %+v", dups)
	}
	plan, err := f.t.Plan(t.Context(), picks(dups, "delete"))
	if err != nil || len(plan.Steps) != 2 {
		t.Fatalf("plan %+v %v", plan, err)
	}
	var files []string
	for _, file := range plan.Steps[0].Files {
		files = append(files, file.Role+" "+file.Place+"/"+file.Name)
	}
	if !slices.Equal(files, []string{"model other › x/d.safetensors", "civitai-info other › x/d.civitai.info", "picture other › x/d.preview.png"}) {
		t.Fatalf("the step's files %q", files)
	}
	if plan.Steps[0].Frees != int64(len(same))+2+8 {
		t.Fatalf("the step frees %d", plan.Steps[0].Frees)
	}
	if c := plan.Steps[0].Checks; len(c) != 1 || c[0].Check != "same-hash" || c[0].Text != "It is identical to d.safetensors (both files are read again just before it is deleted)." {
		t.Fatalf("the step's checks %+v", c)
	}

	release := f.hold(t)
	j, err := f.t.Apply(t.Context(), plan.Confirm)
	if err != nil {
		t.Fatal(err)
	}
	// The copy e's step would leave is written to before it runs.
	later := time.Now().Add(time.Minute)
	os.Chtimes(filepath.Join(f.dir, "models", "y", "e.safetensors"), later, later)
	release()
	job, text := f.waitJob(t, j)
	if job.State != jobs.Done || text != "Applied 1 of the plan's 2 steps, freeing "+queue.SizeText(plan.Steps[0].Frees)+
		". 1 step was skipped: e.safetensors (the copy it leaves, e.safetensors, changed or is gone)." {
		t.Fatalf("job %s, activity %q", job.State, text)
	}
	for p, there := range map[string]bool{keeper: true, copyOf: false, beside[0]: false, beside[1]: false, eCopy: true} {
		if _, err := os.Lstat(p); (err == nil) != there {
			t.Fatalf("%s: %v", p, err)
		}
	}
}

// A step that takes a model's file checks it on disk against its row, and one
// that leaves a copy checks that too: each of the size and time its row has,
// which its hash was worked out for, the copy a file of its own and not the
// file that goes reached through a link. One that isn't refuses the pick,
// and skips the step when it changed while the plan waited.
func TestADeleteChecksTheFilesOnDiskAgainstTheirRows(t *testing.T) {
	at := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	// write writes a model's file, last written at a time every one shares:
	// one put in another's place keeps its time, as a copy by cp -p does.
	write := func(t *testing.T, f *fixture, rel, data string) string {
		t.Helper()
		p := f.file(t, rel, data)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// linked puts a symbolic link to target where the file at name was.
	linked := func(t *testing.T, name, target string) {
		t.Helper()
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, name); err != nil {
			t.Skipf("can't make a link here: %v", err)
		}
	}
	// duplicates is a model and its copy in another library folder, listed.
	duplicates := func(t *testing.T) (f *fixture, keeper, copyOf string, dups []Item) {
		t.Helper()
		f = newFixture(t)
		f.root(t, "models")
		f.root(t, "other")
		same := weights("F16", 3, 64)
		keeper, copyOf = write(t, f, "models/x/d.safetensors", same), write(t, f, "other/x/d.safetensors", same)
		f.scan(t)
		f.waitKind(t, "hash")
		if dups = f.list(t, Space, ReasonDuplicate); len(dups) != 1 || dups[0].Folder.Root != f.rootID(t, "other") {
			t.Fatalf("duplicates %+v", dups)
		}
		return f, keeper, copyOf, dups
	}
	// versions is an fp16 model, its fp32 copy and a newer version of it.
	versions := func(t *testing.T) (f *fixture, older, fp32, newer string) {
		t.Helper()
		f = newFixture(t)
		f.root(t, "models")
		older = write(t, f, "models/loras/a.safetensors", weights("F16", 1, 64))
		f.civitai(t, "models/loras/a.safetensors", 10, 100, 1000, "v1.0", "SDXL")
		fp32 = write(t, f, "models/loras/a_fp32.safetensors", weights("F32", 1, 64))
		f.civitai(t, "models/loras/a_fp32.safetensors", 10, 100, 1001, "v1.0", "SDXL")
		newer = write(t, f, "models/loras/b.safetensors", weights("F16", 2, 64))
		f.civitai(t, "models/loras/b.safetensors", 10, 101, 1002, "v2.0", "SDXL")
		f.scan(t)
		f.refresh(t)
		return f, older, fp32, newer
	}
	// refused plans a delete of a model, which must be refused with why and
	// leave every file in stays.
	refused := func(t *testing.T, f *fixture, id int64, why string, stays ...string) {
		t.Helper()
		plan, err := f.t.Plan(t.Context(), []Pick{{Kind: Space, ID: id, Fix: "delete"}})
		if err != nil {
			t.Fatal(err)
		}
		if len(plan.Steps) != 0 || len(plan.Refused) != 1 || plan.Refused[0].Why != why {
			t.Fatalf("plan %+v", plan)
		}
		for _, p := range stays {
			if _, err := os.Lstat(p); err != nil {
				t.Fatal(err)
			}
		}
	}

	t.Run("a duplicate written over since its scan", func(t *testing.T) {
		f, keeper, copyOf, dups := duplicates(t)
		if err := os.WriteFile(copyOf, []byte(weights("F16", 77, 4096)), 0o644); err != nil {
			t.Fatal(err)
		}
		refused(t, f, dups[0].ID, "it changed since the last scan", keeper, copyOf)
	})
	t.Run("the copy a duplicate leaves is now a link to it", func(t *testing.T) {
		f, keeper, copyOf, dups := duplicates(t)
		linked(t, keeper, copyOf)
		refused(t, f, dups[0].ID, "the copy it leaves, d.safetensors, is now a link, not a copy of its own", copyOf)
	})
	t.Run("the copy a duplicate leaves becomes a link to it while the plan waits", func(t *testing.T) {
		f, keeper, copyOf, dups := duplicates(t)
		plan, err := f.t.Plan(t.Context(), picks(dups, "delete"))
		if err != nil || len(plan.Steps) != 1 {
			t.Fatalf("plan %+v %v", plan, err)
		}
		release := f.hold(t)
		j, err := f.t.Apply(t.Context(), plan.Confirm)
		if err != nil {
			t.Fatal(err)
		}
		linked(t, keeper, copyOf)
		release()
		job, text := f.waitJob(t, j)
		want := "None of the plan's steps were done. 1 step was skipped: d.safetensors (the copy it leaves, d.safetensors, is now a link, not a copy of its own)."
		if job.State != jobs.Done || text != want {
			t.Fatalf("job %s, activity %q", job.State, text)
		}
		if _, err := os.Lstat(copyOf); err != nil {
			t.Fatalf("the only copy went: %v", err)
		}
	})
	t.Run("a duplicate that is now a link to a file elsewhere", func(t *testing.T) {
		f, keeper, copyOf, dups := duplicates(t)
		target := write(t, f, "elsewhere/d.safetensors", weights("F16", 3, 64))
		linked(t, copyOf, target)
		refused(t, f, dups[0].ID, "it is now a link to another file, which holds no bytes of its own", keeper, copyOf, target)
	})
	t.Run("a duplicate that becomes a link while the plan waits", func(t *testing.T) {
		f, keeper, copyOf, dups := duplicates(t)
		target := write(t, f, "elsewhere/d.safetensors", weights("F16", 3, 64))
		plan, err := f.t.Plan(t.Context(), picks(dups, "delete"))
		if err != nil || len(plan.Steps) != 1 {
			t.Fatalf("plan %+v %v", plan, err)
		}
		release := f.hold(t)
		j, err := f.t.Apply(t.Context(), plan.Confirm)
		if err != nil {
			t.Fatal(err)
		}
		linked(t, copyOf, target)
		release()
		job, text := f.waitJob(t, j)
		want := "None of the plan's steps were done. 1 step was skipped: d.safetensors (it is now a link to another file, which holds no bytes of its own)."
		if job.State != jobs.Done || text != want {
			t.Fatalf("job %s, activity %q", job.State, text)
		}
		for _, p := range []string{keeper, copyOf, target} {
			if _, err := os.Lstat(p); err != nil {
				t.Fatal(err)
			}
		}
	})
	t.Run("the newer version is now a link to the older one", func(t *testing.T) {
		f, older, _, newer := versions(t)
		linked(t, newer, older)
		refused(t, f, f.modelID(t, "a.safetensors"), "b.safetensors, the copy that would stay, is now the same file as it, not a copy", older)
	})
	t.Run("the fp16 copy written over since its scan", func(t *testing.T) {
		f, older, fp32, _ := versions(t)
		if err := os.WriteFile(older, []byte(weights("F16", 77, 4096)), 0o644); err != nil {
			t.Fatal(err)
		}
		refused(t, f, f.modelID(t, "a_fp32.safetensors"), "a.safetensors, the copy that would stay, changed since the last scan", fp32)
	})
	t.Run("a marked model written over since its scan", func(t *testing.T) {
		f := newFixture(t)
		f.root(t, "models")
		marked := write(t, f, "models/e.safetensors", weights("F16", 6, 64))
		f.scan(t)
		id := f.modelID(t, "e.safetensors")
		if _, err := f.lib.Mark(t.Context(), library.Selection{IDs: []int64{id}}, "remove"); err != nil {
			t.Fatal(err)
		}
		f.refresh(t)
		if err := os.WriteFile(marked, []byte(weights("F16", 77, 4096)), 0o644); err != nil {
			t.Fatal(err)
		}
		refused(t, f, id, "it changed since the last scan", marked)
	})
	// A link the person made is a model as the file it leads to is: its row
	// is of that file, and a delete takes the link.
	t.Run("a model that is a link the person made", func(t *testing.T) {
		f := newFixture(t)
		f.root(t, "models")
		target := write(t, f, "elsewhere/e.safetensors", weights("F16", 6, 64))
		link := write(t, f, "models/e.safetensors", "a link's place")
		linked(t, link, target)
		f.scan(t)
		id := f.modelID(t, "e.safetensors")
		if _, err := f.lib.Mark(t.Context(), library.Selection{IDs: []int64{id}}, "remove"); err != nil {
			t.Fatal(err)
		}
		f.refresh(t)
		plan, err := f.t.Plan(t.Context(), []Pick{{Kind: Space, ID: id, Fix: "delete"}})
		if err != nil || len(plan.Steps) != 1 || len(plan.Refused) != 0 {
			t.Fatalf("plan %+v %v", plan, err)
		}
		if job, text := f.apply(t, plan.Confirm); job.State != jobs.Done || !strings.HasPrefix(text, "Applied the plan: 1 step") {
			t.Fatalf("job %s, activity %q", job.State, text)
		}
		if _, err := os.Lstat(link); !os.IsNotExist(err) {
			t.Fatalf("the link after its delete: %v", err)
		}
		if _, err := os.Lstat(target); err != nil {
			t.Fatalf("the file the link led to: %v", err)
		}
	})
}

// A symbolic link the person made holds no bytes, wherever it leads: it is
// neither listed as a duplicate, which would offer a delete that frees
// nothing, nor chosen as the copy a duplicate leaves, which would keep the
// bytes at no name of their own in the library.
func TestALinkIsNeitherADuplicateNorTheCopyKept(t *testing.T) {
	same := weights("F16", 3, 64)
	for _, tc := range []struct {
		name  string
		files []string // each a copy of its own
		link  string   // a link to a copy outside the library
		dups  []string // "name in place: why", the duplicates listed
	}{
		{"the copy that would go is a link", []string{"models/x/d.safetensors"}, "other/x/d.safetensors", nil},
		{"the copy that would be kept is a link", []string{"other/x/d.safetensors"}, "models/x/d.safetensors", nil},
		{"a link among copies of their own", []string{"other/x/d.safetensors", "other/y/d.safetensors"}, "models/x/d.safetensors",
			[]string{"d.safetensors in other › y: Copy of d.safetensors in other › x"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.root(t, "models") // the main folder, whose copy is the one kept
			f.root(t, "other")
			at := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
			paths := []string{f.file(t, "elsewhere/d.safetensors", same)}
			for i, rel := range tc.files {
				p := f.file(t, rel, same)
				paths = append(paths, p)
				if err := os.Chtimes(p, at.Add(time.Duration(i)*time.Hour), at.Add(time.Duration(i)*time.Hour)); err != nil {
					t.Fatal(err)
				}
			}
			link := filepath.Join(f.dir, filepath.FromSlash(tc.link))
			if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(paths[0], link); err != nil {
				t.Skipf("can't make a link here: %v", err)
			}
			f.scan(t)
			f.waitKind(t, "hash") // every copy hashed, the link's row too
			var got []string
			for _, d := range f.list(t, Space, ReasonDuplicate) {
				got = append(got, d.Name+" in "+d.Place+": "+d.Why)
				if d.Frees != int64(len(same)) {
					t.Fatalf("%s frees %d", d.Name, d.Frees)
				}
			}
			if !slices.Equal(got, tc.dups) {
				t.Fatalf("duplicates %q, want %q", got, tc.dups)
			}
			if whole := f.list(t, Space, ""); len(whole) != len(tc.dups) {
				t.Fatalf("the whole list %+v", whole)
			}
			for _, p := range append(paths, link) {
				if _, err := os.Lstat(p); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// A duplicate is deleted on proof, not on its row's word: just before, the
// file that goes and the copy it leaves are both read whole, and both must
// hold the bytes of the hash their rows share. One whose bytes are others,
// with no size or time to say so, keeps both files. Several duplicates of
// one copy all go, and it stays.
func TestDeletingADuplicateReadsBothCopies(t *testing.T) {
	same := weights("F16", 9, 300<<10)
	// damage changes a byte of a file where no fingerprint reads, and keeps
	// its time: its row's hash is no longer its bytes'.
	damage := func(t *testing.T, p string) {
		t.Helper()
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		b := []byte(same)
		b[len(b)-200<<10] ^= 0xff
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, fi.ModTime(), fi.ModTime()); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name          string
		damaged, more string // the file damaged since it was hashed; another duplicate
		skipped       string
	}{
		{"the copy it leaves holds other bytes", "models/x/d.safetensors", "",
			"it isn't identical to the copy it keeps, d.safetensors, whose bytes don't match the SHA256 kept for it: " +
				"check that file, or download it again, before removing either"},
		{"it holds other bytes", "other/x/d.safetensors", "", "its bytes differ from d.safetensors's"},
		{"two duplicates of one copy", "", "other/y/d.safetensors", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.root(t, "models")
			f.root(t, "other")
			keeper := f.file(t, "models/x/d.safetensors", same)
			copies := []string{f.file(t, "other/x/d.safetensors", same)}
			if tc.more != "" {
				copies = append(copies, f.file(t, tc.more, same))
			}
			f.scan(t)
			f.waitKind(t, "hash")
			dups := f.list(t, Space, ReasonDuplicate)
			if len(dups) != len(copies) {
				t.Fatalf("duplicates %+v", dups)
			}
			if tc.damaged != "" {
				damage(t, filepath.Join(f.dir, filepath.FromSlash(tc.damaged)))
			}
			plan, err := f.t.Plan(t.Context(), picks(dups, "delete"))
			if err != nil || len(plan.Steps) != len(copies) {
				t.Fatalf("plan %+v %v", plan, err)
			}
			job, text := f.apply(t, plan.Confirm)
			want := "Applied the plan: 2 steps, freeing " + queue.SizeText(plan.Frees) + "."
			if tc.skipped != "" {
				want = "None of the plan's steps were done. 1 step was skipped: d.safetensors (" + tc.skipped + ")."
			}
			if job.State != jobs.Done || text != want {
				t.Fatalf("job %s, activity\n%q\nwant\n%q", job.State, text, want)
			}
			if _, err := os.Lstat(keeper); err != nil {
				t.Fatalf("the copy kept: %v", err)
			}
			for _, p := range copies {
				if _, err := os.Lstat(p); (err == nil) != (tc.skipped != "") {
					t.Fatalf("%s: %v", p, err)
				}
			}
		})
	}
}

// Deleting an fp32 file or an older version checks just before it runs that
// the copy it leaves is on the disk, not only in the table: one deleted in
// File Explorer since the list was made, with no scan since, still has its
// row, and both copies went.
func TestDeletingAnFP32FileOrAnOlderVersionChecksTheCopyItLeavesIsThere(t *testing.T) {
	for _, tc := range []struct{ reason, goes, stays, skipped string }{
		{ReasonFP32, "a_fp32.safetensors", "a.safetensors", "a_fp32.safetensors (a.safetensors, the copy that would stay, is gone)"},
		{ReasonOlder, "a.safetensors", "b.safetensors", "a.safetensors (b.safetensors, the copy that would stay, is gone)"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			f := newFixture(t)
			f.root(t, "models")
			f.file(t, "models/loras/a.safetensors", weights("F16", 1, 64))
			f.civitai(t, "models/loras/a.safetensors", 10, 100, 1000, "v1.0", "SDXL")
			f.file(t, "models/loras/a_fp32.safetensors", weights("F32", 1, 64))
			f.civitai(t, "models/loras/a_fp32.safetensors", 10, 100, 1001, "v1.0", "SDXL")
			f.file(t, "models/loras/b.safetensors", weights("F16", 2, 64))
			f.civitai(t, "models/loras/b.safetensors", 10, 101, 1002, "v2.0", "SDXL")
			f.scan(t)
			var items []Item
			for _, it := range f.list(t, Space, tc.reason) {
				if it.Name == tc.goes {
					items = append(items, it)
				}
			}
			plan, err := f.t.Plan(t.Context(), picks(items, "delete"))
			if err != nil || len(plan.Steps) != 1 {
				t.Fatalf("plan %+v %v, of %+v", plan, err, items)
			}
			release := f.hold(t)
			j, err := f.t.Apply(t.Context(), plan.Confirm)
			if err != nil {
				t.Fatal(err)
			}
			// The copy that would stay goes before the step runs.
			if err := os.Remove(filepath.Join(f.dir, "models", "loras", tc.stays)); err != nil {
				t.Fatal(err)
			}
			release()
			job, text := f.waitJob(t, j)
			if want := "None of the plan's steps were done. 1 step was skipped: " + tc.skipped + "."; job.State != jobs.Done || text != want {
				t.Errorf("job %s, activity %q\nwant %q", job.State, text, want)
			}
			if _, err := os.Lstat(filepath.Join(f.dir, "models", "loras", tc.goes)); err != nil {
				t.Fatalf("it went though the copy it leaves is gone: %v", err)
			}
		})
	}
}

// Where the space goes: by library folder, kind, base and folder, each
// adding up to the files' bytes, a hard link's once.
func TestWhereTheSpaceGoesAddsUp(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	f.root(t, "other")
	var sum int64
	for i, rel := range []string{"models/loras/a.safetensors", "models/loras/b.safetensors", "models/vae/c.safetensors", "other/d.safetensors"} {
		fi, _ := os.Stat(f.file(t, rel, weights("F16", byte(i), 64*(i+1))))
		sum += fi.Size()
	}
	linked := filepath.Join(f.dir, "other", "linked.safetensors")
	if err := os.Link(filepath.Join(f.dir, "models", "loras", "a.safetensors"), linked); err != nil {
		t.Skipf("no hard links here: %v", err)
	}
	f.file(t, "models/gone.safetensors", weights("F16", 9, 64))
	f.scan(t)
	os.Remove(filepath.Join(f.dir, "models", "gone.safetensors"))
	f.scan(t) // missing now: it holds no bytes
	w, err := f.t.Where(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if w.Total.Size != sum || w.Total.Count != 4 {
		t.Fatalf("total %+v, the files %d", w.Total, sum)
	}
	add := func(shares []Share) (u Use) {
		for _, s := range shares {
			u.Count += s.Count
			u.Size += s.Size
		}
		return u
	}
	for name, u := range map[string]Use{"roots": add(w.Roots), "kinds": add(w.Kinds), "bases": add(w.Bases),
		"folders": {add(w.Folders).Count + w.Rest.Count, add(w.Folders).Size + w.Rest.Size}} {
		if u != w.Total {
			t.Fatalf("%s add up to %+v, not %+v", name, u, w.Total)
		}
	}
	if len(w.Roots) != 2 || w.Roots[0].Label == "" || len(w.Largest) != 4 || w.Largest[0].Size < w.Largest[3].Size {
		t.Fatalf("where %+v", w)
	}
	if len(w.Folders) != 3 || w.Folders[0].Place == "" || w.Folders[0].Folder == nil {
		t.Fatalf("folders %+v", w.Folders)
	}
	// The largest files name their model as the Library's rows do.
	f.exec(t, `UPDATE models SET title = 'Delta', has_preview = 1, used_count = 7 WHERE id = ?`, f.modelID(t, "d.safetensors"))
	if w, err = f.t.Where(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, l := range w.Largest {
		if want := l.Name == "d.safetensors"; (l.Title == "Delta") != want || l.Preview != want || (l.Used == 7) != want {
			t.Fatalf("largest %+v", l)
		}
	}
}

// Run works the Space list out at start, and again after the models
// change, and says so: a model marked remove is listed a moment later, with
// no read asking for it (issue #79: the list is read from what was worked
// out, within the API's budget).
func TestTheSpaceListFollowsTheModels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t)
		f.root(t, "models")
		f.file(t, "models/e.safetensors", weights("F16", 6, 64))
		f.scan(t)
		id := f.modelID(t, "e.safetensors")
		ctx, cancel := context.WithCancel(t.Context())
		ran := make(chan struct{})
		go func() {
			f.t.Run(ctx)
			close(ran)
		}()
		t.Cleanup(func() {
			cancel()
			<-ran
		})
		worked := func(what string) {
			t.Helper()
			for deadline := time.After(time.Minute); ; {
				select {
				case e := <-f.sub.C():
					if e.Type == "tend.changed" && string(e.Data) == `{"kind":"space"}` {
						return
					}
				case <-deadline:
					t.Fatalf("the Space list wasn't worked out %s", what)
				}
			}
		}
		marked := func() int {
			t.Helper()
			w, err := f.t.List(t.Context(), Space, ReasonMarked, 0, 10)
			if err != nil {
				t.Fatal(err)
			}
			return len(w.Items)
		}
		worked("at start")
		if marked() != 0 {
			t.Fatal("listed before it was marked")
		}
		if _, err := f.lib.Mark(t.Context(), library.Selection{IDs: []int64{id}}, "remove"); err != nil {
			t.Fatal(err)
		}
		worked("after the mark")
		if marked() != 1 {
			t.Fatal("not listed once marked")
		}
	})
}

// A plan checks what put an item on the list against the models as they
// are, not as the list was last worked out: a mark taken off since isn't a
// reason to delete.
func TestAPlanChecksTheListAgainstTheModels(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	f.file(t, "models/e.safetensors", weights("F16", 6, 64))
	f.scan(t)
	id := f.modelID(t, "e.safetensors")
	if _, err := f.lib.Mark(t.Context(), library.Selection{IDs: []int64{id}}, "remove"); err != nil {
		t.Fatal(err)
	}
	items := f.list(t, Space, ReasonMarked)
	if len(items) != 1 {
		t.Fatalf("marked %+v", items)
	}
	f.exec(t, `UPDATE models SET mark = '' WHERE id = ?`, id) // no event: the list stays as it was
	plan, err := f.t.Plan(t.Context(), picks(items, "delete"))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Steps) != 0 || len(plan.Refused) != 1 || plan.Refused[0].Why != "it is no longer marked to remove" {
		t.Fatalf("plan %+v", plan)
	}
}

// A pick names no reason, so it is planned under the one the list shows its
// model under, the first it holds: when that doesn't hold now the pick is
// refused with that reason's why, though another of its reasons holds; and so
// it is when a copy another of its reasons says stays is gone. A later reason
// that names no copy is only left out of the step.
func TestAPickIsNeverPlannedUnderAnotherReason(t *testing.T) {
	f := newFixture(t)
	f.t.opts.OutputsRead = func() bool { return true }
	f.root(t, "models")
	f.root(t, "other")
	same := weights("F16", 3, 64)
	keeper := f.file(t, "models/x/d.safetensors", same)
	copyOf := f.file(t, "other/x/d.safetensors", same)
	f.file(t, "models/loras/a.safetensors", weights("F16", 1, 64))
	f.civitai(t, "models/loras/a.safetensors", 10, 100, 1000, "v1.0", "SDXL")
	fp32 := f.file(t, "models/loras/a_fp32.safetensors", weights("F32", 1, 64))
	f.civitai(t, "models/loras/a_fp32.safetensors", 10, 100, 1001, "v1.0", "SDXL")
	newer := f.file(t, "models/loras/b.safetensors", weights("F16", 2, 64))
	f.civitai(t, "models/loras/b.safetensors", 10, 101, 1002, "v2.0", "SDXL")
	marked := f.file(t, "models/e.safetensors", weights("F16", 6, 64))
	used := f.file(t, "models/g.safetensors", weights("F16", 7, 64))
	f.scan(t)
	f.waitKind(t, "hash")
	ids := map[string]int64{}
	for _, name := range []string{"a_fp32.safetensors", "e.safetensors", "g.safetensors"} {
		ids[name] = f.modelID(t, name)
	}
	if _, err := f.lib.Mark(t.Context(), library.Selection{IDs: []int64{ids["e.safetensors"], ids["g.safetensors"]}}, "remove"); err != nil {
		t.Fatal(err)
	}
	// Every model is unused too, a reason the whole list never shows.
	f.exec(t, `UPDATE models SET added_ms = ?`, time.Now().Add(-200*24*time.Hour).UnixMilli())
	dups := f.list(t, Space, ReasonDuplicate)
	if len(dups) != 1 || len(f.list(t, Space, ReasonUnused)) != 7 {
		t.Fatalf("duplicates %+v, unused %+v", dups, f.list(t, Space, ReasonUnused))
	}
	ids["d.safetensors"] = dups[0].ID

	// Since the list was worked out, with no scan: the copy the duplicate
	// leaves and the newer version go from the disk, one mark is taken off,
	// and a picture uses the other marked model.
	for _, p := range []string{keeper, newer} {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	f.exec(t, `UPDATE models SET mark = '' WHERE id = ?`, ids["e.safetensors"])
	f.exec(t, `UPDATE models SET last_used_ms = ? WHERE id = ?`, time.Now().UnixMilli(), ids["g.safetensors"])

	for _, tc := range []struct{ name, file, refused string }{
		{"the reason the list shows it under", "d.safetensors", "the copy it leaves, d.safetensors, changed or is gone"},
		{"a later reason whose copy is gone", "a_fp32.safetensors", "b.safetensors, the copy that would stay, is gone"},
		{"a mark taken off", "e.safetensors", "it is no longer marked to remove"},
		{"a later reason that names no copy", "g.safetensors", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := f.t.Plan(t.Context(), []Pick{{Kind: Space, ID: ids[tc.file], Fix: "delete"}})
			if err != nil {
				t.Fatal(err)
			}
			if tc.refused == "" {
				if len(plan.Steps) != 1 || len(plan.Refused) != 0 || len(plan.Steps[0].Checks) != 1 || plan.Steps[0].Checks[0].Check != "marked" {
					t.Fatalf("plan %+v", plan)
				}
				return
			}
			if len(plan.Steps) != 0 || len(plan.Refused) != 1 || plan.Refused[0].Name != tc.file || plan.Refused[0].Why != tc.refused {
				t.Fatalf("plan %+v", plan)
			}
		})
	}
	for _, p := range []string{copyOf, fp32, marked, used} {
		if _, err := os.Lstat(p); err != nil {
			t.Fatal(err)
		}
	}
}

// A pick that names the reason of the row it was made on, as the page's do,
// is planned under that reason alone: when the model isn't listed under it
// any more, whatever else it is listed under by then, the pick is refused
// and the file stays; listed under several, the step relies on that one.
func TestAPickIsPlannedUnderTheReasonItNames(t *testing.T) {
	f := newFixture(t)
	f.t.opts.OutputsRead = func() bool { return true }
	f.root(t, "models")
	f.root(t, "other")
	same := weights("F16", 3, 64)
	keeper := f.file(t, "models/x/d.safetensors", same)
	copyOf := f.file(t, "other/x/d.safetensors", same)
	both := weights("F16", 4, 64)
	f.file(t, "models/y/e.safetensors", both)
	marked := f.file(t, "other/y/e.safetensors", both)
	f.scan(t)
	f.waitKind(t, "hash")
	// Every model is unused too, a reason the whole list never shows.
	f.exec(t, `UPDATE models SET added_ms = ?`, time.Now().Add(-200*24*time.Hour).UnixMilli())
	dups := f.list(t, Space, ReasonDuplicate)
	if len(dups) != 2 {
		t.Fatalf("duplicates %+v", dups)
	}
	ids := map[string]int64{}
	for _, it := range dups {
		ids[it.Name] = it.ID
		if it.Reason != ReasonDuplicate {
			t.Fatalf("the row's reason %q", it.Reason)
		}
	}
	if _, err := f.lib.Mark(t.Context(), library.Selection{IDs: []int64{ids["e.safetensors"]}}, "remove"); err != nil {
		t.Fatal(err)
	}
	// The copy one duplicate leaves goes, and a scan sees it: the model is
	// no duplicate now, and still unused.
	if err := os.Remove(keeper); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	if d, u := f.list(t, Space, ReasonDuplicate), f.list(t, Space, ReasonUnused); len(d) != 1 || len(u) != 3 {
		t.Fatalf("after the scan: duplicates %+v, unused %+v", d, u)
	}

	for _, tc := range []struct {
		name, file, fix, reason string
		refused                 string
		checks                  []string
	}{
		{"not listed under it now, though under another", "d.safetensors", "delete", ReasonDuplicate, "it is no longer listed as a copy of another file", nil},
		{"not listed under it now, a fix its row offered", "d.safetensors", "link", ReasonDuplicate, "it is no longer listed as a copy of another file", nil},
		{"never listed under it", "d.safetensors", "delete", ReasonMarked, "it is no longer marked to remove", nil},
		{"the reason it is listed under now", "d.safetensors", "delete", ReasonUnused, "", []string{"unused"}},
		{"the first of several", "e.safetensors", "delete", ReasonDuplicate, "", []string{"same-hash"}},
		{"a later one of several", "e.safetensors", "delete", ReasonMarked, "", []string{"marked"}},
		{"a fix that reason's row doesn't offer", "e.safetensors", "link", ReasonMarked, "it can't be hard-linked to the copy kept", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := f.t.Plan(t.Context(), []Pick{{Kind: Space, ID: ids[tc.file], Fix: tc.fix, Reason: tc.reason}})
			if err != nil {
				t.Fatal(err)
			}
			if tc.refused != "" {
				if len(plan.Steps) != 0 || len(plan.Refused) != 1 || plan.Refused[0].Name != tc.file || plan.Refused[0].Why != tc.refused {
					t.Fatalf("plan %+v", plan)
				}
				return
			}
			if len(plan.Steps) != 1 || len(plan.Refused) != 0 {
				t.Fatalf("plan %+v", plan)
			}
			var checks []string
			for _, c := range plan.Steps[0].Checks {
				checks = append(checks, c.Check)
			}
			if !slices.Equal(checks, tc.checks) {
				t.Fatalf("the step relies on %v, want %v", checks, tc.checks)
			}
		})
	}
	if _, err := f.t.Plan(t.Context(), []Pick{{Kind: Space, ID: ids["e.safetensors"], Fix: "delete", Reason: "spare"}}); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("a reason the list doesn't have: %v", err)
	}
	// As the page sends it.
	var sent Pick
	if err := json.Unmarshal([]byte(`{"kind":"space","id":7,"fix":"delete","reason":"duplicate"}`), &sent); err != nil || sent != (Pick{Kind: Space, ID: 7, Fix: "delete", Reason: ReasonDuplicate}) {
		t.Fatalf("a pick read %+v %v", sent, err)
	}

	// Applied as the page would send it, the pick made on the duplicate's
	// row deletes nothing once its copy is gone.
	plan, err := f.t.Plan(t.Context(), []Pick{{Kind: Space, ID: ids["d.safetensors"], Fix: "delete", Reason: dups[0].Reason}})
	if err != nil || len(plan.Steps) != 0 {
		t.Fatalf("plan %+v %v", plan, err)
	}
	for _, p := range []string{copyOf, marked} {
		if _, err := os.Lstat(p); err != nil {
			t.Fatal(err)
		}
	}
}

// The same of a file large enough to be listed as unidentified once it is
// no duplicate: the pick made on its duplicate row doesn't become a delete
// of a large unidentified file.
func TestAPickOfADuplicateIsNotPlannedAsALargeUnidentifiedFile(t *testing.T) {
	if testing.Short() {
		t.Skip("hashes two files of 1 GiB")
	}
	f := newFixture(t)
	f.root(t, "models")
	f.root(t, "other")
	head := `{"lora_unet_a.lora_down.weight":{"dtype":"F16","shape":[536870912],"data_offsets":[0,1073741824]}}`
	sparse := func(rel string) string {
		p := f.file(t, rel, string(append([]byte{byte(len(head)), 0, 0, 0, 0, 0, 0, 0}, head...)))
		if err := os.Truncate(p, int64(8+len(head))+1<<30); err != nil {
			t.Fatal(err)
		}
		return p
	}
	keeper := sparse("models/x/big.safetensors")
	copyOf := sparse("other/x/big.safetensors")
	f.scanWithin(t, 5*time.Minute)
	for len(f.list(t, Space, ReasonDuplicate)) != 1 {
		f.waitKind(t, "hash")
	}
	dups := f.list(t, Space, ReasonDuplicate)
	if err := os.Remove(keeper); err != nil {
		t.Fatal(err)
	}
	f.scanWithin(t, 5*time.Minute)
	if d, u := f.list(t, Space, ReasonDuplicate), f.list(t, Space, ReasonUnidentified); len(d) != 0 || len(u) != 1 {
		t.Fatalf("after the scan: duplicates %+v, unidentified %+v", d, u)
	}
	plan, err := f.t.Plan(t.Context(), []Pick{{Kind: Space, ID: dups[0].ID, Fix: "delete", Reason: dups[0].Reason}})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Steps) != 0 || len(plan.Refused) != 1 || plan.Refused[0].Why != "it is no longer listed as a copy of another file" {
		t.Fatalf("plan %+v", plan)
	}
	if _, err := os.Lstat(copyOf); err != nil {
		t.Fatal(err)
	}
}

// A fix relies on the reasons it is a fix of, and on no other its model is
// listed with: a link on its being a duplicate, a separate on its being a
// hard link, a delete on anything but that. Another reason that no longer
// holds says nothing of it.
func TestAFixReliesOnlyOnItsOwnReasons(t *testing.T) {
	t.Run("a link, of a duplicate whose newer version is gone", func(t *testing.T) {
		f := newFixture(t)
		f.root(t, "models")
		same := weights("F16", 3, 64<<10)
		f.file(t, "models/x/d.safetensors", same)
		f.civitai(t, "models/x/d.safetensors", 10, 100, 1000, "v1.0", "SDXL")
		f.file(t, "models/y/d.safetensors", same)
		f.civitai(t, "models/y/d.safetensors", 10, 100, 1000, "v1.0", "SDXL")
		newer := f.file(t, "models/x/n.safetensors", weights("F16", 4, 64<<10))
		f.civitai(t, "models/x/n.safetensors", 10, 101, 1002, "v2.0", "SDXL")
		f.scan(t)
		f.waitKind(t, "hash")
		dups, older := f.list(t, Space, ReasonDuplicate), f.list(t, Space, ReasonOlder)
		if len(dups) != 1 || !slices.ContainsFunc(older, func(it Item) bool { return it.ID == dups[0].ID }) {
			t.Fatalf("duplicates %+v, older versions %+v", dups, older)
		}
		if err := os.Remove(newer); err != nil {
			t.Fatal(err)
		}
		plan, err := f.t.Plan(t.Context(), []Pick{{Kind: Space, ID: dups[0].ID, Fix: "link"}})
		if err != nil || len(plan.Refused) != 0 || len(plan.Steps) != 1 || plan.Steps[0].Op != "link" {
			t.Fatalf("plan %+v %v", plan, err)
		}
		// A delete does rely on it: the newer version is the copy that stays.
		plan, err = f.t.Plan(t.Context(), []Pick{{Kind: Space, ID: dups[0].ID, Fix: "delete"}})
		if err != nil || len(plan.Steps) != 0 || len(plan.Refused) != 1 || plan.Refused[0].Why != "n.safetensors, the copy that would stay, is gone" {
			t.Fatalf("plan of a delete %+v %v", plan, err)
		}
	})
	t.Run("a hard link marked to remove", func(t *testing.T) {
		f := newFixture(t)
		f.root(t, "models")
		one := f.file(t, "models/x/d.safetensors", weights("F16", 3, 64<<10))
		if err := os.MkdirAll(filepath.Join(f.dir, "models", "y"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(one, filepath.Join(f.dir, "models", "y", "d.safetensors")); err != nil {
			t.Skipf("can't make a hard link here: %v", err)
		}
		f.scan(t)
		linked := f.list(t, Space, ReasonLinked)
		if len(linked) != 1 {
			t.Fatalf("hard links %+v", linked)
		}
		id := linked[0].ID
		if _, err := f.lib.Mark(t.Context(), library.Selection{IDs: []int64{id}}, "remove"); err != nil {
			t.Fatal(err)
		}
		if marked := f.list(t, Space, ReasonMarked); len(marked) != 1 || marked[0].ID != id {
			t.Fatalf("marked %+v", marked)
		}
		// A delete relies on the mark, not on its being a hard link.
		plan, err := f.t.Plan(t.Context(), []Pick{{Kind: Space, ID: id, Fix: "delete"}})
		if err != nil || len(plan.Steps) != 1 || len(plan.Steps[0].Checks) != 1 || plan.Steps[0].Checks[0].Check != "marked" {
			t.Fatalf("plan of a delete %+v %v", plan, err)
		}
		// The mark is taken off, the list not yet worked out again: a
		// separate never relied on it.
		f.exec(t, `UPDATE models SET mark = '' WHERE id = ?`, id)
		plan, err = f.t.Plan(t.Context(), []Pick{{Kind: Space, ID: id, Fix: "separate"}})
		if err != nil || len(plan.Refused) != 0 || len(plan.Steps) != 1 || plan.Steps[0].Op != "separate" {
			t.Fatalf("plan of a separate %+v %v", plan, err)
		}
		// Marked again, and no longer a hard link by its rows: a delete
		// never relied on that.
		f.exec(t, `UPDATE models SET mark = 'remove' WHERE id = ?`, id)
		f.exec(t, `UPDATE models SET file_key = 'another' WHERE id <> ?`, id)
		plan, err = f.t.Plan(t.Context(), []Pick{{Kind: Space, ID: id, Fix: "delete"}})
		if err != nil || len(plan.Refused) != 0 || len(plan.Steps) != 1 || plan.Steps[0].Op != "delete" {
			t.Fatalf("plan of a delete of one no longer a hard link %+v %v", plan, err)
		}
	})
}

// A duplicate on the drive of the copy kept becomes a hard link to it
// through a plan, which says what it frees and checks; the list then names it
// under hard links, which Space's count leaves out, and a plan separates it
// again, taking the space back (issue #80). One on another drive is offered
// no link.
func TestADuplicateIsLinkedAndSeparatedThroughPlans(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	f.root(t, "other")
	same := weights("F16", 9, 64<<10)
	keeper := f.file(t, "models/x/d.safetensors", same)
	copyOf := f.file(t, "other/x/d.safetensors", same)
	f.scan(t)
	f.waitKind(t, "hash")
	dups := f.list(t, Space, ReasonDuplicate)
	if len(dups) != 1 || !slices.Equal(dups[0].Fixes, []string{"link", "delete", "keep"}) || !dups[0].Safe || dups[0].Note != "hash matches" {
		t.Fatalf("duplicates %+v", dups)
	}
	plan, err := f.t.Plan(t.Context(), picks(dups, "link"))
	if err != nil || len(plan.Steps) != 1 {
		t.Fatalf("plan %+v %v", plan, err)
	}
	st := plan.Steps[0]
	var checks []string
	for _, c := range st.Checks {
		checks = append(checks, c.Check)
	}
	if st.Op != "link" || st.Frees != int64(len(same)) || len(st.Files) != 1 || st.Files[0].Does != "link" ||
		!slices.Equal(checks, []string{"same-hash"}) || plan.Before != beforeEach || !strings.Contains(plan.Text, "Replaced with a hard link: d.safetensors in other › x (model, ") {
		t.Fatalf("the step %+v\n%s", st, plan.Text)
	}
	if job, text := f.apply(t, plan.Confirm); job.State != jobs.Done || text != "Applied the plan: 1 step, freeing "+queue.SizeText(int64(len(same)))+"." {
		t.Fatalf("job %s, activity %q", job.State, text)
	}
	if !sameFile(t, keeper, copyOf) {
		t.Fatal("the copy isn't a hard link to the kept file")
	}

	// Listed as a hard link now, to separate; not counted as space to free.
	if got := f.reasons(t); !slices.Equal(got, []string{"linked x/d.safetensors"}) {
		t.Fatalf("Space lists %q", got)
	}
	linked := f.list(t, Space, ReasonLinked)
	if !slices.Equal(linked[0].Fixes, []string{"separate", "keep"}) || linked[0].Frees != -int64(len(same)) || linked[0].Note != "hard link" {
		t.Fatalf("the hard link %+v", linked[0])
	}
	if c := f.count(t, Space); c.Count != 0 || c.Size != 0 || len(c.Reasons) != 1 || c.Reasons[0].Reason != ReasonLinked || c.Reasons[0].Count != 1 {
		t.Fatalf("count %+v", c)
	}
	if all := f.list(t, Space, ""); len(all) != 0 {
		t.Fatalf("the whole list shows a hard link: %+v", all)
	}
	plan, err = f.t.Plan(t.Context(), picks(linked, "separate"))
	if err != nil || len(plan.Steps) != 1 || plan.Steps[0].Op != "separate" || plan.Frees != -int64(len(same)) ||
		!strings.HasPrefix(plan.Text, "Plan: 1 step, 1 file, uses ") {
		t.Fatalf("plan %+v %v", plan, err)
	}
	if job, text := f.apply(t, plan.Confirm); job.State != jobs.Done || text != "Applied the plan: 1 step, using "+queue.SizeText(int64(len(same)))+"." {
		t.Fatalf("job %s, activity %q", job.State, text)
	}
	if sameFile(t, keeper, copyOf) {
		t.Fatal("the copy is still a hard link")
	}
	if b, _ := os.ReadFile(copyOf); string(b) != same {
		t.Fatal("the copy's bytes changed")
	}
	if got := f.reasons(t); !slices.Equal(got, []string{"duplicate x/d.safetensors (safe)"}) {
		t.Fatalf("Space lists %q", got)
	}

	// On another drive (as its file key says): delete, not link.
	f.exec(t, `UPDATE models SET file_key = 'ffff-1' WHERE id = ?`, dups[0].ID)
	dups = f.list(t, Space, ReasonDuplicate)
	if !slices.Equal(dups[0].Fixes, []string{"delete", "keep"}) || dups[0].Safe || dups[0].Note != "hash matches" ||
		dups[0].Why != "Copy of d.safetensors in models › x; can't be linked: on another drive" {
		t.Fatalf("a duplicate on another drive %+v", dups[0])
	}
	if plan, _ := f.t.Plan(t.Context(), picks(dups, "link")); len(plan.Refused) != 1 || plan.Refused[0].Why != "it can't be hard-linked to the copy kept" {
		t.Fatalf("plan %+v", plan)
	}
}

// A copy in its own folder is said to be beside it: the row already
// shows that folder.
func TestADuplicateBesideItsCopySaysSo(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	same := weights("F16", 9, 300<<10)
	f.file(t, "models/x/d.safetensors", same)
	f.file(t, "models/x/e.safetensors", same)
	f.scan(t)
	f.waitKind(t, "hash")
	dups := f.list(t, Space, ReasonDuplicate)
	if len(dups) != 1 || !strings.HasSuffix(dups[0].Why, " beside it") || strings.Contains(dups[0].Why, " in ") {
		t.Fatalf("duplicates %+v", dups)
	}
	// Folders are one whatever their case, as on Windows: a row kept from
	// before a folder's case changed is still beside its copy.
	f.exec(t, `UPDATE models SET rel_path = 'X/' || name WHERE name = ?`, "d.safetensors")
	if dups = f.list(t, Space, ReasonDuplicate); len(dups) != 1 || !strings.HasPrefix(dups[0].Why, "Copy of ") || !strings.Contains(dups[0].Why, " beside it") {
		t.Fatalf("a folder spelt otherwise %+v", dups)
	}
}

// sameFile reports whether two paths name one file.
func sameFile(t testing.TB, a, b string) bool {
	t.Helper()
	ka, err := fsx.PathKey(a)
	if err != nil {
		t.Fatal(err)
	}
	kb, err := fsx.PathKey(b)
	if err != nil {
		t.Fatal(err)
	}
	return ka == kb
}

// mixed is a model of two tensors, one of each type, n bytes each.
func mixed(a, b string, n int) string {
	j := fmt.Sprintf(`{"lora_unet_a.lora_down.weight":{"dtype":"%s","shape":[%d],"data_offsets":[0,%d]},"lora_unet_b.lora_down.weight":{"dtype":"%s","shape":[%d],"data_offsets":[%d,%d]}}`,
		a, n/2, n, b, n, n, 2*n)
	return string(binary.LittleEndian.AppendUint64(nil, uint64(len(j)))) + j + strings.Repeat("\x00", 2*n)
}

// A half-precision copy is fp16 or bf16 throughout: an fp32 file isn't
// listed because a file mixed of bf16 and int8 is beside it, of the same
// version and the same name (#246), nor because of a row an older build
// read as bf16, which may be such a file. Beside a true bf16 copy it is.
func TestAnFP32FileIsNotListedBesideAMixedFile(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	f.file(t, "models/unet/q_fp32.safetensors", weights("F32", 1, 64))
	f.civitai(t, "models/unet/q_fp32.safetensors", 10, 100, 1001, "v1.0", "Qwen")
	copyOf := f.file(t, "models/unet/q_bf16.safetensors", mixed("BF16", "I8", 64))
	f.civitai(t, "models/unet/q_bf16.safetensors", 10, 100, 1002, "v1.0", "Qwen")
	f.scan(t)
	if got := f.reasons(t); len(got) != 0 {
		t.Fatalf("beside a file mixed of bf16 and int8, Space lists %q", got)
	}

	// As a build before this one left the row: its most bytes are bf16.
	f.exec(t, `UPDATE models SET precision = 'bf16', header_read = 0 WHERE name = 'q_bf16.safetensors'`)
	if got := f.reasons(t); len(got) != 0 {
		t.Fatalf("beside a row an older build read, Space lists %q", got)
	}
	f.scan(t)
	if got := f.reasons(t); len(got) != 0 {
		t.Fatalf("once that row is read again, Space lists %q", got)
	}

	if err := os.WriteFile(copyOf, []byte(weights("BF16", 2, 64)), 0o644); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	if got, want := f.reasons(t), []string{"fp32 unet/q_fp32.safetensors (safe)"}; !slices.Equal(got, want) {
		t.Fatalf("beside a true bf16 copy, Space lists %q, want %q", got, want)
	}
	// A list an older build worked out may still hold the pair: the plan
	// asks again, of both rows (no event: the list stays as it was).
	items := f.list(t, Space, ReasonFP32)
	for _, name := range []string{"q_bf16.safetensors", "q_fp32.safetensors"} {
		f.exec(t, `UPDATE models SET header_read = 0 WHERE name = ?`, name)
		plan, err := f.t.Plan(t.Context(), picks(items, "delete"))
		if err != nil {
			t.Fatal(err)
		}
		if len(plan.Steps) != 0 || len(plan.Refused) != 1 {
			t.Fatalf("with %s as an older build read it, the plan is %+v", name, plan)
		}
		f.exec(t, `UPDATE models SET header_read = ? WHERE name = ?`, library.HeaderReading, name)
	}
	if plan, err := f.t.Plan(t.Context(), picks(items, "delete")); err != nil || len(plan.Steps) != 1 {
		t.Fatalf("with both read by this build, the plan is %+v, %v", plan, err)
	}

	// And an fp32 row of an older reading isn't offered either.
	f.exec(t, `UPDATE models SET header_read = 0 WHERE name = 'q_fp32.safetensors'`)
	if got := f.reasons(t); len(got) != 0 {
		t.Fatalf("an fp32 row an older build read is listed: %q", got)
	}
}

// An fp32 file pairs only with an fp16 or bf16 copy of itself: not a
// checkpoint with the VAE of its Civitai version, nor a repository's unet
// with the vae of the same name; and one paired is safe only beside its
// copy (the backend review's finding: Select the safe ones would have sent
// a model's only checkpoint to the Recycle Bin).
func TestAnFP32FilePairsOnlyWithAHalfOfItself(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	f.file(t, "models/checkpoints/m.safetensors", weights("F32", 1, 64))
	f.civitai(t, "models/checkpoints/m.safetensors", 20, 200, 2001, "v1.0", "SDXL")
	f.file(t, "models/vae/m_vae.safetensors", weights("F16", 2, 64))
	f.civitai(t, "models/vae/m_vae.safetensors", 20, 200, 2002, "v1.0", "SDXL")
	for _, rel := range []string{"unet/diffusion_pytorch_model.safetensors", "vae/diffusion_pytorch_model.fp16.safetensors"} {
		dtype := map[bool]string{true: "F32", false: "F16"}[strings.HasPrefix(rel, "unet")]
		f.file(t, "models/hf/"+rel, weights(dtype, 3, 64))
		f.repo(t, "models/hf/"+rel, "https://huggingface.co/org/sdxl/resolve/main/"+rel)
	}
	f.file(t, "models/loras/p_fp32.safetensors", weights("F32", 4, 64))
	f.civitai(t, "models/loras/p_fp32.safetensors", 30, 300, 3001, "", "SDXL")
	f.file(t, "models/loras/kept/p.safetensors", weights("F16", 4, 64)) // its copy, in another folder
	f.civitai(t, "models/loras/kept/p.safetensors", 30, 300, 3002, "", "SDXL")
	f.scan(t)
	f.exec(t, `UPDATE models SET kind = 'checkpoint' WHERE name = 'm.safetensors'`)
	f.exec(t, `UPDATE models SET kind = 'vae' WHERE name = 'm_vae.safetensors'`)
	want := []string{"fp32 loras/p_fp32.safetensors"}
	if got := f.reasons(t); !slices.Equal(got, want) {
		t.Fatalf("Space lists\n%q\nwant\n%q", got, want)
	}
}

// A plan never deletes the copy another of its steps relies on: picking an
// fp32 file and its fp16 copy, marked remove, deletes the copy and refuses
// the fp32 step, saying why (the backend review's finding: both went).
func TestAPlanKeepsWhatItsStepsRelyOn(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir()) // the trash, on Linux
	f := newFixture(t)
	f.root(t, "models")
	f.file(t, "models/loras/a_fp32.safetensors", weights("F32", 1, 64))
	f.civitai(t, "models/loras/a_fp32.safetensors", 10, 100, 1001, "", "SDXL")
	f.file(t, "models/loras/a_fp16.safetensors", weights("F16", 1, 64))
	f.civitai(t, "models/loras/a_fp16.safetensors", 10, 100, 1000, "", "SDXL")
	f.scan(t)
	if _, err := f.lib.Mark(t.Context(), library.Selection{IDs: []int64{f.modelID(t, "a_fp16.safetensors")}}, "remove"); err != nil {
		t.Fatal(err)
	}
	plan, err := f.t.Plan(t.Context(), picks(f.list(t, Space, ""), "delete"))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Steps) != 1 || plan.Steps[0].Name != "a_fp16.safetensors" || len(plan.Refused) != 1 ||
		plan.Refused[0].Why != "the copy it relies on, a_fp16.safetensors, is also deleted in this plan" {
		t.Fatalf("steps %+v, refused %+v", plan.Steps, plan.Refused)
	}
}

// Unused files: models no picture has used in 90 days, counted from when
// each was added, listed only once an output folder is set and read, and
// safe only when marked remove (issue #103).
func TestUnusedFilesAreListedOnceOutputFoldersAreRead(t *testing.T) {
	f := newFixture(t)
	read := false
	f.t.opts.OutputsRead = func() bool { return read }
	f.root(t, "models")
	for _, n := range []string{"old_unused", "old_used", "old_long_ago", "new"} {
		f.file(t, "models/loras/"+n+".safetensors", weights("F16", byte(len(n)), 64))
	}
	f.scan(t)
	long := time.Now().Add(-200 * 24 * time.Hour).UnixMilli()
	f.exec(t, `UPDATE models SET added_ms = ? WHERE name != 'new.safetensors'`, long)
	f.exec(t, `UPDATE models SET used_count = 3, last_used_ms = ? WHERE name = 'old_used.safetensors'`, time.Now().Add(-10*24*time.Hour).UnixMilli())
	f.exec(t, `UPDATE models SET used_count = 1, last_used_ms = ? WHERE name = 'old_long_ago.safetensors'`, long)
	names := func() []string {
		var out []string
		for _, it := range f.list(t, Space, ReasonUnused) {
			out = append(out, fmt.Sprintf("%s %v %s", it.Name, it.Safe, it.Why))
		}
		return out
	}
	if got := names(); len(got) != 0 {
		t.Fatalf("listed before the output folders were read: %q", got)
	}
	read = true
	got := names()
	want := []string{
		"old_long_ago.safetensors false ",
		"old_unused.safetensors false Never used",
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	if _, err := f.lib.Mark(t.Context(), library.Selection{IDs: []int64{f.modelID(t, "old_unused.safetensors")}}, "remove"); err != nil {
		t.Fatal(err)
	}
	for _, it := range f.list(t, Space, ReasonUnused) {
		if it.Safe != (it.Name == "old_unused.safetensors") {
			t.Errorf("%s safe %v", it.Name, it.Safe)
		}
	}
	// Used meanwhile, it is no step of a plan; nor once the folders aren't read.
	pick := []Pick{{Kind: Space, ID: f.modelID(t, "old_long_ago.safetensors"), Fix: "delete"}}
	if plan, err := f.t.Plan(t.Context(), pick); err != nil || len(plan.Steps) != 1 {
		t.Fatalf("%+v %v", plan, err)
	}
	f.exec(t, `UPDATE models SET last_used_ms = ? WHERE name = 'old_long_ago.safetensors'`, time.Now().UnixMilli())
	f.refresh(t)
	if plan, err := f.t.Plan(t.Context(), pick); err != nil || len(plan.Steps) != 0 || len(plan.Refused) != 1 {
		t.Fatalf("used meanwhile: %+v %v", plan, err)
	}
	read = false
	if got := names(); len(got) != 0 {
		t.Errorf("listed once the folders aren't read: %q", got)
	}
}

// Unused files are a reason of their own (#132, answer 4): listed under it,
// the most freed first and then by name, but not in the whole list or what
// it could free; a model marked remove too is there under Marked.
func TestUnusedFilesAreAReasonOfTheirOwn(t *testing.T) {
	f := newFixture(t)
	f.t.opts.OutputsRead = func() bool { return true }
	f.root(t, "models")
	f.file(t, "models/loras/b.safetensors", weights("F16", 1, 64))
	f.file(t, "models/loras/A.safetensors", weights("F16", 2, 64))
	f.file(t, "models/loras/large.safetensors", weights("F16", 3, 128))
	f.file(t, "models/loras/marked.safetensors", weights("F16", 4, 64))
	f.scan(t)
	f.exec(t, `UPDATE models SET added_ms = ?`, time.Now().Add(-200*24*time.Hour).UnixMilli())
	if _, err := f.lib.Mark(t.Context(), library.Selection{IDs: []int64{f.modelID(t, "marked.safetensors")}}, "remove"); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, it := range f.list(t, Space, ReasonUnused) {
		names = append(names, it.Name)
	}
	if want := []string{"large.safetensors", "A.safetensors", "b.safetensors", "marked.safetensors"}; !slices.Equal(names, want) {
		t.Fatalf("Unused lists %q, want %q", names, want)
	}
	all := f.list(t, Space, "")
	if len(all) != 1 || all[0].Name != "marked.safetensors" || all[0].Reason != ReasonMarked {
		t.Fatalf("the whole list %+v", all)
	}
	c := f.count(t, Space)
	if c.Count != 1 || c.Size != all[0].Frees || len(c.Reasons) != 2 || c.Reasons[1] != (ReasonCount{ReasonUnused, 4, c.Reasons[1].Size}) {
		t.Fatalf("count %+v", c)
	}
}

// Working the list out again writes only the rows that changed (review
// finding 12: every row had its place in the list, so a mark rewrote them
// all).
func TestAWorkOutWritesOnlyTheRowsThatChanged(t *testing.T) {
	f := newFixture(t)
	f.t.opts.OutputsRead = func() bool { return true }
	f.root(t, "models")
	for i := range 20 {
		f.file(t, fmt.Sprintf("models/loras/m%02d.safetensors", i), weights("F16", byte(i), 64+i))
	}
	f.scan(t)
	f.exec(t, `UPDATE models SET added_ms = ?`, time.Now().Add(-200*24*time.Hour).UnixMilli())
	f.refresh(t)
	changes := func() (n int) {
		t.Helper()
		if err := f.db.Write(t.Context(), func(tx *sql.Tx) error {
			return tx.QueryRowContext(t.Context(), `SELECT total_changes()`).Scan(&n)
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if _, err := f.lib.Mark(t.Context(), library.Selection{IDs: []int64{f.modelID(t, "m10.safetensors")}}, "remove"); err != nil {
		t.Fatal(err)
	}
	before := changes()
	f.refresh(t)
	// Its Marked row, and its Unused one now safe.
	if n := changes() - before; n != 2 {
		t.Fatalf("a mark wrote %d rows", n)
	}
	if _, err := f.t.refreshSpace(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := changes() - before; n != 2 {
		t.Fatalf("nothing changed, and %d rows were written", n-2)
	}
}

// A model kept off Space leaves its counts and its windows at once, and its
// rows the next time the list is worked out; kept twice, it is passed over.
func TestAKeepLeavesSpaceAtOnce(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	f.file(t, "models/a.safetensors", weights("F16", 1, 64))
	f.file(t, "models/b.safetensors", weights("F16", 2, 64))
	f.scan(t)
	a, b := f.modelID(t, "a.safetensors"), f.modelID(t, "b.safetensors")
	if _, err := f.lib.Mark(t.Context(), library.Selection{IDs: []int64{a, b}}, "remove"); err != nil {
		t.Fatal(err)
	}
	f.refresh(t)
	if n, err := f.t.Keep(t.Context(), Space, []int64{a}); err != nil || n != 1 {
		t.Fatalf("kept %d: %v", n, err)
	}
	counts, err := f.t.Counts(t.Context())
	if err != nil || counts[0].Count != 1 || counts[0].Reasons[0] != (ReasonCount{ReasonMarked, 1, counts[0].Size}) {
		t.Fatalf("counts after a keep %+v %v", counts[0], err)
	}
	for _, reason := range []string{"", ReasonMarked} {
		w, err := f.t.List(t.Context(), Space, reason, 0, 10)
		if err != nil || w.Total != 1 || len(w.Items) != 1 || w.Items[0].ID != b {
			t.Fatalf("%q after a keep: %+v %v", reason, w, err)
		}
	}
	if _, err := f.t.Keep(t.Context(), Space, []int64{a}); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("kept twice: %v", err)
	}
	if plan, err := f.t.Plan(t.Context(), []Pick{{Kind: Space, ID: a, Fix: "delete"}}); err != nil || len(plan.Refused) != 1 {
		t.Fatalf("a plan of a model kept off: %+v %v", plan, err)
	}
	f.refresh(t)
	var rows int
	if err := f.db.Read().QueryRow(`SELECT count(*) FROM tend_space WHERE model_id = ?`, a).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("%d rows of a model kept off, worked out again: %v", rows, err)
	}
	if c := f.count(t, Space); c.Count != 1 {
		t.Fatalf("count %+v", c)
	}
}

// Unused follows the clock: a model that reaches 90 days unused is listed
// within the hour, with no model changed.
func TestUnusedFollowsTheClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t)
		f.t.opts.OutputsRead = func() bool { return true }
		f.root(t, "models")
		f.file(t, "models/loras/old.safetensors", weights("F16", 3, 64))
		f.scan(t)
		f.exec(t, `UPDATE models SET added_ms = ?`, time.Now().Add(-unusedFor+30*time.Minute).UnixMilli())
		ctx, cancel := context.WithCancel(t.Context())
		ran := make(chan struct{})
		go func() {
			f.t.Run(ctx)
			close(ran)
		}()
		t.Cleanup(func() {
			cancel()
			<-ran
		})
		unused := func() int {
			t.Helper()
			c, err := f.t.Counts(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range c[0].Reasons {
				if r.Reason == ReasonUnused {
					return r.Count
				}
			}
			return 0
		}
		worked := func() {
			t.Helper()
			for deadline := time.After(2 * time.Hour); ; {
				select {
				case e := <-f.sub.C():
					if e.Type == "tend.changed" && string(e.Data) == `{"kind":"space"}` {
						return
					}
				case <-deadline:
					t.Fatal("the Space list wasn't worked out")
				}
			}
		}
		worked()
		if unused() != 0 {
			t.Fatal("listed before 90 days")
		}
		worked()
		if unused() != 1 {
			t.Fatal("not listed once 90 days went by")
		}
	})
}

// A read of the output folders that changes no count still lists Unused
// files: Space is worked out again on outputs.read (the review of #103).
func TestAReadOfTheOutputFoldersListsUnusedFiles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t)
		var read atomic.Bool
		f.t.opts.OutputsRead = read.Load
		f.root(t, "models")
		f.file(t, "models/loras/old.safetensors", weights("F16", 3, 64))
		f.scan(t)
		f.exec(t, `UPDATE models SET added_ms = ?`, time.Now().Add(-200*24*time.Hour).UnixMilli())
		ctx, cancel := context.WithCancel(t.Context())
		ran := make(chan struct{})
		go func() {
			f.t.Run(ctx)
			close(ran)
		}()
		t.Cleanup(func() {
			cancel()
			<-ran
		})
		unused := func() int {
			w, err := f.t.List(t.Context(), Space, ReasonUnused, 0, 10)
			if err != nil {
				t.Fatal(err)
			}
			return len(w.Items)
		}
		worked := func() {
			t.Helper()
			for deadline := time.After(time.Minute); ; {
				select {
				case e := <-f.sub.C():
					if e.Type == "tend.changed" && string(e.Data) == `{"kind":"space"}` {
						return
					}
				case <-deadline:
					t.Fatal("the Space list wasn't worked out")
				}
			}
		}
		worked()
		if unused() != 0 {
			t.Fatal("listed before the output folders were read")
		}
		read.Store(true)
		f.hub.Publish("outputs.read", map[string]int{"pictures": 0, "models": 0})
		worked()
		if unused() != 1 {
			t.Fatal("not listed once the output folders were read")
		}
	})
}

// A read doesn't wait for a work-out: its writes take seconds when many rows
// change, as when the output folders are first read, and the counts, the
// windows and a keep are answered meanwhile, from the list as last kept (the
// review of #140: the counts waited 1.5 s). A model kept while it runs stays
// off the list once it ends, and its rows go the next time.
func TestAWorkOutDoesNotHoldUpReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t)
		f.root(t, "models")
		f.file(t, "models/a.safetensors", weights("F16", 1, 64))
		f.file(t, "models/b.safetensors", weights("F16", 2, 64))
		f.file(t, "models/c.safetensors", weights("F16", 3, 64))
		f.scan(t)
		a, b, c := f.modelID(t, "a.safetensors"), f.modelID(t, "b.safetensors"), f.modelID(t, "c.safetensors")
		if _, err := f.lib.Mark(t.Context(), library.Selection{IDs: []int64{a, b}}, "remove"); err != nil {
			t.Fatal(err)
		}
		f.refresh(t)
		if _, err := f.lib.Mark(t.Context(), library.Selection{IDs: []int64{c}}, "remove"); err != nil {
			t.Fatal(err)
		}
		// The work-out waits to write c's row: the writer is held.
		held, release := make(chan struct{}), make(chan struct{})
		go f.db.Write(t.Context(), func(*sql.Tx) error {
			close(held)
			<-release
			return nil
		})
		<-held
		refreshed := make(chan error)
		go func() {
			_, err := f.t.refreshSpace(t.Context())
			refreshed <- err
		}()
		synctest.Wait()
		// A read that would wait would wait for good here.
		if !f.t.space.mu.TryLock() {
			close(release)
			<-refreshed
			t.Fatal("Space's reads wait for a work-out's writes")
		}
		f.t.space.mu.Unlock()
		shown := func(want ...int64) {
			t.Helper()
			counts, err := f.t.Counts(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			i := slices.IndexFunc(counts, func(c Count) bool { return c.Kind == Space })
			w, err := f.t.List(t.Context(), Space, "", 0, 10)
			if err != nil {
				t.Fatal(err)
			}
			var got []int64
			for _, it := range w.Items {
				got = append(got, it.ID)
			}
			slices.Sort(got)
			if counts[i].Count != len(want) || w.Total != len(want) || !slices.Equal(got, want) {
				t.Fatalf("Space counts %d, and shows %d of %v; want %v", counts[i].Count, w.Total, got, want)
			}
		}
		shown(a, b)
		// A keep waits for the writer alone.
		kept := make(chan error)
		go func() {
			_, err := f.t.Keep(t.Context(), Space, []int64{a})
			kept <- err
		}()
		synctest.Wait()
		close(release)
		if err := <-kept; err != nil {
			t.Fatal(err)
		}
		if err := <-refreshed; err != nil {
			t.Fatal(err)
		}
		shown(b, c)
		f.refresh(t)
		var rows int
		if err := f.db.Read().QueryRow(`SELECT count(*) FROM tend_space WHERE model_id = ?`, a).Scan(&rows); err != nil || rows != 0 {
			t.Fatalf("%d rows of a model kept off, worked out again: %v", rows, err)
		}
		shown(b, c)
	})
}

// The copy an fp32 file's delete leaves may be a sharded set: its row holds
// its shards' sizes together and the latest of their times, which no one
// file on the disk has. Looked at for more than being there, it never was
// "as its row has it", and the delete was refused though nothing changed.
func TestDeletingAnFP32FileBesideASetInShards(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	fp32 := f.file(t, "models/loras/a_fp32.safetensors", weights("F32", 1, 64))
	f.civitai(t, "models/loras/a_fp32.safetensors", 10, 100, 1001, "v1.0", "SDXL")
	f.file(t, "models/loras/a-00001-of-00002.safetensors", weights("F16", 1, 64))
	f.file(t, "models/loras/a-00002-of-00002.safetensors", weights("F16", 2, 64))
	f.civitai(t, "models/loras/a-00001-of-00002.safetensors", 10, 100, 1000, "v1.0", "SDXL")
	f.scan(t)
	items := f.list(t, Space, ReasonFP32)
	if len(items) != 1 {
		t.Fatalf("fp32 items %+v", items)
	}
	plan, err := f.t.Plan(t.Context(), picks(items, "delete"))
	if err != nil || len(plan.Steps) != 1 {
		t.Fatalf("plan %+v %v", plan, err)
	}
	j, err := f.t.Apply(t.Context(), plan.Confirm)
	if err != nil {
		t.Fatal(err)
	}
	if job, text := f.waitJob(t, j); job.State != jobs.Done || !strings.HasPrefix(text, "Applied the plan: 1 step") {
		t.Fatalf("job %s, activity %q", job.State, text)
	}
	if _, err := os.Lstat(fp32); err == nil {
		t.Fatal("the fp32 file is still there")
	}
}

// Of a set in shards as the copy kept, every shard is looked for, not the
// first alone: with its second shard deleted in File Explorer since the
// list was made, the set can't be loaded, and the fp32 file went all the
// same.
func TestDeletingAnFP32FileChecksEveryShardOfTheCopyItLeaves(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	fp32 := f.file(t, "models/loras/a_fp32.safetensors", weights("F32", 1, 64))
	f.civitai(t, "models/loras/a_fp32.safetensors", 10, 100, 1001, "v1.0", "SDXL")
	f.file(t, "models/loras/a-00001-of-00002.safetensors", weights("F16", 1, 64))
	second := f.file(t, "models/loras/a-00002-of-00002.safetensors", weights("F16", 2, 64))
	f.civitai(t, "models/loras/a-00001-of-00002.safetensors", 10, 100, 1000, "v1.0", "SDXL")
	f.scan(t)
	items := f.list(t, Space, ReasonFP32)
	if len(items) != 1 {
		t.Fatalf("fp32 items %+v", items)
	}
	plan, err := f.t.Plan(t.Context(), picks(items, "delete"))
	if err != nil || len(plan.Steps) != 1 {
		t.Fatalf("plan %+v %v", plan, err)
	}
	release := f.hold(t)
	j, err := f.t.Apply(t.Context(), plan.Confirm)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(second); err != nil {
		t.Fatal(err)
	}
	release()
	job, text := f.waitJob(t, j)
	if want := "None of the plan's steps were done. 1 step was skipped: a_fp32.safetensors (a-00001-of-00002.safetensors, the copy that would stay, is gone)."; job.State != jobs.Done || text != want {
		t.Errorf("job %s, activity %q\nwant %q", job.State, text, want)
	}
	if _, err := os.Lstat(fp32); err != nil {
		t.Error("the fp32 file went, and the set it was to leave has lost a shard")
	}
}
