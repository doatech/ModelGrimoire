package tend

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/layout"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/testlibrary"
)

// generated makes a library of n models with seed, adds its folders and
// hides what it hides, scans it and waits for its duplicates' hashes, and
// answers the root ids by the generator's root index.
func generated(t *testing.T, f *fixture, n int, seed uint64) (testlibrary.Library, []string) {
	t.Helper()
	lib, err := testlibrary.Make(filepath.Join(f.dir, "generated"), testlibrary.Options{Models: n, Seed: seed})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range lib.Roots {
		root, err := f.lib.AddRoot(t.Context(), r.Path)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, root.ID)
	}
	var hide []library.Folder
	for _, h := range lib.Hidden {
		hide = append(hide, library.Folder{Root: ids[h.Root], Path: h.Path})
	}
	if _, err := f.lib.SetHiddenFolders(t.Context(), hide); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	f.scanWithin(t, 15*time.Minute)
	t.Logf("scanned %d models in %v", lib.Listed(), time.Since(start).Round(time.Millisecond))
	return lib, ids
}

var versionNumber = regexp.MustCompile(`^v(\d+)\.0$`)

// Over the generated library each of Space's reasons lists exactly the
// models it should (issue #79): the copies of its duplicates (once their
// hashes are proven), its fp32 twins, the versions older than another of the
// same Civitai model and base, what is marked remove, and the large files no
// service knows. Where the space goes adds up to the files.
func TestSpaceOverTheGeneratedLibrary(t *testing.T) {
	if testing.Short() {
		t.Skip("scans and hashes a generated library")
	}
	f := newFixture(t)
	lib, ids := generated(t, f, 700, 26) // a seed with each reason, and small duplicates to hash
	f.waitKind(t, "hash")
	if _, err := f.lib.Mark(t.Context(), library.Selection{Query: ptr("kind:vae")}, "remove"); err != nil {
		t.Fatal(err)
	}

	want := map[string]map[string]bool{}
	for _, r := range spaceReasons {
		want[r] = map[string]bool{}
	}
	key := func(m testlibrary.Model) string { return ids[m.Root] + "/" + strings.ToLower(m.Rel) }
	byModel := map[int64][]testlibrary.Model{}
	var total int64
	for _, m := range lib.Models {
		if m.Hidden {
			continue
		}
		total += m.Size
		if m.Duplicate && m.Root == 2 && strings.HasPrefix(m.Rel, "duplicates/") {
			want[ReasonDuplicate][key(m)] = true
		}
		if m.Twin {
			want[ReasonFP32][key(m)] = true
		}
		if m.Kind == layout.VAE {
			want[ReasonMarked][key(m)] = true
		}
		if !m.Record && m.Size >= largeFile {
			want[ReasonUnidentified][key(m)] = true
		}
		if m.ModelID > 0 {
			byModel[m.ModelID] = append(byModel[m.ModelID], m)
		}
	}
	version := func(m testlibrary.Model) int {
		n, _ := strconv.Atoi(versionNumber.FindStringSubmatch(m.Version)[1])
		return n
	}
	for _, group := range byModel {
		for _, m := range group {
			for _, o := range group {
				if o.Base == m.Base && version(o) > version(m) {
					want[ReasonOlder][key(m)] = true
				}
			}
		}
	}
	for _, r := range spaceReasons {
		if r == ReasonUnused {
			continue // the generator makes no pictures; TestUnusedFilesAreListedOnceOutputFoldersAreRead lists them
		}
		if len(want[r]) == 0 && r != ReasonLinked { // the generator makes no hard links
			t.Fatalf("the generated library has no %s to list", r)
		}
		got := map[string]bool{}
		for _, it := range f.list(t, Space, r) {
			got[it.Folder.Root+"/"+strings.ToLower(strings.TrimPrefix(it.Folder.Path+"/"+it.Name, "/"))] = true
			if r == ReasonFP32 && !it.Safe {
				t.Fatalf("an fp32 twin of the same version isn't safe: %+v", it)
			}
		}
		for k := range want[r] {
			if !got[k] {
				t.Errorf("%s: %s isn't listed", r, k)
			}
		}
		for k := range got {
			if !want[r][k] {
				t.Errorf("%s: %s is listed, and shouldn't be", r, k)
			}
		}
		t.Logf("%s: %d listed", r, len(got))
	}

	// Where the space goes: each grouping adds up to the files' bytes.
	w, err := f.t.Where(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var onDisk int64
	for _, m := range lib.Models {
		if m.Hidden {
			continue
		}
		p := filepath.Join(lib.Roots[m.Root].Path, filepath.FromSlash(m.Rel))
		for s := 1; s <= m.Shards; s++ {
			name := p
			if s > 1 {
				name = strings.Replace(p, "-00001-of-", "-0000"+strconv.Itoa(s)+"-of-", 1)
			}
			fi, err := os.Stat(name)
			if err != nil {
				t.Fatal(err)
			}
			onDisk += fi.Size()
		}
	}
	if w.Total.Size != total || w.Total.Size != onDisk || w.Total.Count != lib.Listed() {
		t.Fatalf("total %+v; made %d bytes, %d on disk, %d models", w.Total, total, onDisk, lib.Listed())
	}
	sum := func(shares []Share) (u Use) {
		for _, s := range shares {
			u.Count += s.Count
			u.Size += s.Size
		}
		return u
	}
	folders := sum(w.Folders)
	folders.Count += w.Rest.Count
	folders.Size += w.Rest.Size
	for name, u := range map[string]Use{"roots": sum(w.Roots), "kinds": sum(w.Kinds), "bases": sum(w.Bases), "folders": folders} {
		if u != w.Total {
			t.Errorf("%s add up to %+v, not %+v", name, u, w.Total)
		}
	}
}

// TestSpaceBudget reads the Space list and where the space goes over 20,000
// models, as the Budgets workflow does: each is a window of what was worked
// out, or a few sums through the indexes, within the API's 50 ms.
func TestSpaceBudget(t *testing.T) {
	if testing.Short() || os.Getenv("MG_BUDGETS") == "" || os.Getenv("MG_LARGE") == "" {
		t.Skip("a measurement over a large library; set MG_BUDGETS=1 and MG_LARGE=1")
	}
	f := newFixture(t)
	generated(t, f, 20000, 1)
	// Working the list out is off the read path, after the models change:
	// logged, not held to the API's budget.
	start := time.Now()
	f.refresh(t)
	t.Logf("working the Space list out: %v", time.Since(start).Round(time.Millisecond))
	// A folder renamed outside the app: a tenth of the models missing, as
	// many found again under another folder.
	f.exec(t, `UPDATE models SET state = 'missing', seen_ms = 0 WHERE id % 10 = 0`)
	start = time.Now()
	if _, err := f.t.refreshMissing(t.Context()); err != nil { // as Run does after a change
		t.Fatal(err)
	}
	t.Logf("working Missing's reasons out: %v", time.Since(start).Round(time.Millisecond))
	for _, read := range []struct {
		what string
		run  func() error
	}{
		{"the counts", func() error { _, err := f.t.Counts(t.Context()); return err }},
		{"Space's first window", func() error { _, err := f.t.List(t.Context(), Space, "", 0, 200); return err }},
		{"Unidentified's first window", func() error { _, err := f.t.List(t.Context(), Unidentified, "", 0, 200); return err }},
		{"Missing's first window", func() error { _, err := f.t.List(t.Context(), Missing, "", 0, 200); return err }},
		{"Missing's first window of a reason", func() error { _, err := f.t.List(t.Context(), Missing, ReasonLost, 0, 200); return err }},
		{"where the space goes", func() error { _, err := f.t.Where(t.Context()); return err }},
	} {
		start := time.Now()
		const n = 10
		for range n {
			if err := read.run(); err != nil {
				t.Fatal(err)
			}
		}
		took := time.Since(start) / n
		t.Logf("%s: %v (budget 50 ms)", read.what, took.Round(100*time.Microsecond))
		if took > 500*time.Millisecond {
			t.Errorf("%s took %v: ten times the budget", read.what, took)
		}
	}
}

func ptr[T any](v T) *T { return &v }

// TestPlanBudget makes a plan of 2,000 deletes over 20,000 models, and
// applies it (review finding 13: 12 s a request, made once to show and
// again to apply). The plan and Apply, which makes it again, are logged:
// each within a second. Then the same of 2,000 leftovers in one folder of
// 18,000 names, whose run is logged too: a plan, and a run, reads the folder
// once, not once for each file.
func TestPlanBudget(t *testing.T) {
	if testing.Short() || os.Getenv("MG_BUDGETS") == "" || os.Getenv("MG_LARGE") == "" {
		t.Skip("a measurement over a large library; set MG_BUDGETS=1 and MG_LARGE=1")
	}
	const picked = 2000
	f := newFixture(t)
	generated(t, f, 20000, 1)
	var ids []int64
	rows, err := f.db.Read().QueryContext(t.Context(), `SELECT id FROM models WHERE state = 'present' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	var marked []int64 // spread over the library's folders
	for i := 0; len(marked) < picked; i += len(ids) / picked {
		marked = append(marked, ids[i])
	}
	if _, err := f.lib.Mark(t.Context(), library.Selection{IDs: marked}, "remove"); err != nil {
		t.Fatal(err)
	}
	f.refresh(t)
	var items []Item
	for len(items) < picked {
		w, err := f.t.List(t.Context(), Space, ReasonMarked, len(items), MaxWindow)
		if err != nil || len(w.Items) == 0 {
			t.Fatal(err, len(items))
		}
		items = append(items, w.Items...)
	}
	if len(items) != picked {
		t.Fatalf("%d marked to remove", len(items))
	}
	start := time.Now()
	plan, err := f.t.Plan(t.Context(), picks(items, "delete"))
	made := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	// A few rely on a copy that is marked too, and are refused.
	if len(plan.Steps) < picked*9/10 || len(plan.Steps)+len(plan.Refused) != picked {
		t.Fatalf("%d steps, %d refused: %+v", len(plan.Steps), len(plan.Refused), plan.Refused[:min(len(plan.Refused), 3)])
	}
	t.Cleanup(f.hold(t)) // the plan's job waits: it isn't measured
	start = time.Now()
	if _, err := f.t.Apply(t.Context(), plan.Confirm); err != nil {
		t.Fatal(err)
	}
	applied := time.Since(start)
	t.Logf("a plan of %d deletes over %d models: made in %v, applied in %v (budget 1 s each)", len(plan.Steps), len(ids),
		made.Round(time.Millisecond), applied.Round(time.Millisecond))
	if made > 10*time.Second || applied > 10*time.Second {
		t.Errorf("the plan took %v, Apply %v", made, applied)
	}

	t.Run("leftovers in one folder", func(t *testing.T) {
		const models, left = 8000, 2000
		f := newFixture(t)
		f.root(t, "models")
		// Each model with its picture, and the pictures of models deleted
		// in File Explorer.
		for i := range models {
			f.file(t, fmt.Sprintf("models/loras/model-%05d.safetensors", i), "x")
			f.file(t, fmt.Sprintf("models/loras/model-%05d.preview.png", i), "x")
		}
		for i := range left {
			f.file(t, fmt.Sprintf("models/loras/gone-%05d.preview.png", i), "x")
		}
		f.scanWithin(t, 10*time.Minute)
		var items []Item
		for len(items) < left {
			w, err := f.t.List(t.Context(), Leftovers, "", len(items), MaxWindow)
			if err != nil || len(w.Items) == 0 {
				t.Fatal(err, len(items))
			}
			items = append(items, w.Items...)
		}
		start := time.Now()
		plan, err := f.t.Plan(t.Context(), picks(items, "delete"))
		made := time.Since(start)
		if err != nil || len(plan.Steps) != left {
			t.Fatalf("%d steps, %d refused, %v", len(plan.Steps), len(plan.Refused), err)
		}
		release := f.hold(t)
		start = time.Now()
		j, err := f.t.Apply(t.Context(), plan.Confirm)
		if err != nil {
			t.Fatal(err)
		}
		applied := time.Since(start)
		start = time.Now()
		release()
		if job, text := f.waitJobWithin(t, j, 10*time.Minute); job.State != jobs.Done || !strings.HasPrefix(text, "Applied the plan: ") { // every step
			t.Fatalf("job %s: %s", job.State, text)
		}
		ran := time.Since(start)
		t.Logf("a plan of %d leftovers in a folder of %d names: made in %v, applied in %v (budget 1 s each), run in %v (%.2f ms a step)",
			left, 2*models+left, made.Round(time.Millisecond), applied.Round(time.Millisecond), ran.Round(time.Millisecond), float64(ran.Microseconds())/1000/left)
		if made > 10*time.Second || applied > 10*time.Second || ran > left*10*time.Millisecond {
			t.Errorf("the plan took %v, Apply %v, its run %v", made, applied, ran)
		}
	})
}

// TestKeepBudget keeps 10,000 of 50,000 models off Space at once, as Ctrl A
// and Keep it off the list now do (review finding 24: a request, a write and
// an event each, 0.79 s in the service alone): one request, one write, one
// event, within the API's 50 ms on the reference PC.
func TestKeepBudget(t *testing.T) {
	if testing.Short() || os.Getenv("MG_BUDGETS") == "" {
		t.Skip("a measurement; set MG_BUDGETS=1")
	}
	const models, kept = 50_000, 10_000
	f := newFixture(t)
	root := f.root(t, "models")
	f.exec(t, `WITH RECURSIVE n (i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO models (id, root_id, rel_path, name, size, mtime_ms, added_ms, seen_ms, mark)
		SELECT i, ?, 'loras/m' || i || '.safetensors', 'm' || i || '.safetensors', 1, 1, 1, 1, 'remove' FROM n`, models, root.ID)
	f.refresh(t) // each on Space, marked
	ids := make([]int64, kept)
	for i := range ids {
		ids[i] = int64(i)*models/kept + 1
	}
	start := time.Now()
	n, err := f.t.Keep(t.Context(), Space, ids)
	took := time.Since(start)
	if err != nil || n != kept {
		t.Fatalf("kept %d: %v", n, err)
	}
	t.Logf("kept %d of %d models off Space: %v (budget 50 ms)", kept, models, took.Round(100*time.Microsecond))
	if took > 500*time.Millisecond {
		t.Errorf("keeping %d took %v", kept, took)
	}
	// Their rows go at the next work-out; a read passes over them till then.
	start = time.Now()
	if _, err := f.t.List(t.Context(), Space, "", 0, 200); err != nil {
		t.Fatal(err)
	}
	t.Logf("Space's first window, passing over them: %v (budget 50 ms)", time.Since(start).Round(100*time.Microsecond))
}

// TestUnusedBudget lists 50,000 models as Unused, as a library whose output
// folders are read may (review finding 12: each change rewrote the whole
// table in one write, 1.0–1.2 s, and the counts were summed on each read,
// 65–97 ms). After a mark, working the list out writes only the rows that
// changed; while it runs, as while the first lists them all, no other write
// waits for it a second, and the counts answer within the API's 50 ms (the
// review of #140: they waited for the whole work-out, 1.5 s).
func TestUnusedBudget(t *testing.T) {
	if testing.Short() || os.Getenv("MG_BUDGETS") == "" || os.Getenv("MG_LARGE") == "" {
		t.Skip("a measurement over a large library; set MG_BUDGETS=1 and MG_LARGE=1")
	}
	const models = 50_000
	f := newFixture(t)
	root := f.root(t, "models")
	f.exec(t, `WITH RECURSIVE n (i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO models (id, root_id, rel_path, name, size, mtime_ms, added_ms, seen_ms)
		SELECT i, ?, 'loras/m' || i || '.safetensors', 'M' || i || '.safetensors', i % 1000 + 1, 1, 1, 1 FROM n`, models, root.ID)
	f.refresh(t) // none unused till the output folders are read

	// The writer connection's changes, and how long a write waits for it.
	changes := func() (n int64) {
		t.Helper()
		if err := f.db.Write(t.Context(), func(tx *sql.Tx) error {
			return tx.QueryRowContext(t.Context(), `SELECT total_changes()`).Scan(&n)
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	// workOut works the list out while a write and the counts are asked for
	// back to back, and logs how long it took, the rows it wrote, and the
	// longest either waited.
	workOut := func(what string) (rows int64) {
		t.Helper()
		before := changes()
		done := make(chan time.Duration)
		go func() {
			start := time.Now()
			f.t.refreshSpace(t.Context())
			done <- time.Since(start)
		}()
		var took, write, counts time.Duration
		for took == 0 {
			select {
			case took = <-done:
			default:
				start := time.Now()
				changes()
				write = max(write, time.Since(start))
				start = time.Now()
				if _, err := f.t.Counts(t.Context()); err != nil {
					t.Fatal(err)
				}
				counts = max(counts, time.Since(start))
			}
		}
		rows = changes() - before
		t.Logf("%s: worked out in %v, %d rows written; meanwhile a write waited %v at most, the counts %v (budget 50 ms)",
			what, took.Round(time.Millisecond), rows, write.Round(100*time.Microsecond), counts.Round(100*time.Microsecond))
		if write > 500*time.Millisecond || counts > 500*time.Millisecond {
			t.Errorf("%s: a write waited %v, and the counts %v", what, write, counts)
		}
		return rows
	}
	f.t.opts.OutputsRead = func() bool { return true }
	workOut("the output folders read, all unused")
	if _, err := f.lib.Mark(t.Context(), library.Selection{IDs: []int64{models / 2}}, "remove"); err != nil {
		t.Fatal(err)
	}
	if rows := workOut("after a mark"); rows > 10 {
		t.Errorf("a mark wrote %d rows", rows)
	}

	for _, read := range []struct {
		what string
		run  func() error
	}{
		{"the counts", func() error { _, err := f.t.Counts(t.Context()); return err }},
		{"Space's first window", func() error { _, err := f.t.List(t.Context(), Space, "", 0, 200); return err }},
		{"Unused's window at 40,000", func() error { _, err := f.t.List(t.Context(), Space, ReasonUnused, 40_000, 200); return err }},
	} {
		start := time.Now()
		const n = 10
		for range n {
			if err := read.run(); err != nil {
				t.Fatal(err)
			}
		}
		took := time.Since(start) / n
		t.Logf("%s: %v (budget 50 ms)", read.what, took.Round(100*time.Microsecond))
		if took > 500*time.Millisecond {
			t.Errorf("%s took %v: ten times the budget", read.what, took)
		}
	}
}
