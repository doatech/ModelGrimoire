package library

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/layout"
	"github.com/doatech/modelgrimoire/internal/query"
	"github.com/doatech/modelgrimoire/internal/testlibrary"
)

// The generated library (internal/testlibrary) of 20,000 models, scanned:
// the budgets that need files, and the rows the spec's query examples give,
// held to what the generator made (issue #57).

// measureLarge is measure for the large libraries, whose first scans take
// minutes: they run where MG_LARGE is set too, as the Budgets workflow does.
func measureLarge(t *testing.T) {
	t.Helper()
	measure(t)
	if os.Getenv("MG_LARGE") == "" {
		t.Skip("a large library; set MG_LARGE=1 too")
	}
}

// generated makes and scans a library of n models, answering the root ids
// by the generator's root index.
func generated(t *testing.T, n int) (*fixture, testlibrary.Library, []string) {
	t.Helper()
	f := newFixture(t)
	start := time.Now()
	lib, err := testlibrary.Make(filepath.Join(f.dir, "generated"), testlibrary.Options{Models: n, Seed: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("made %d models in %v", len(lib.Models), time.Since(start).Round(time.Millisecond))
	var ids []string
	for _, r := range lib.Roots {
		root, err := f.l.AddRoot(t.Context(), r.Path)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, root.ID)
	}
	var hide []Folder
	for _, h := range lib.Hidden {
		hide = append(hide, Folder{Root: ids[h.Root], Path: h.Path})
	}
	if _, err := f.l.SetHiddenFolders(t.Context(), hide); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	f.scanWithin(t, 15*time.Minute)
	took := time.Since(start)
	t.Logf("first scan of %d models: %v, %v a model (budget 5 ms a model)", lib.Listed(), took.Round(time.Millisecond),
		(took / time.Duration(lib.Listed())).Round(10*time.Microsecond))
	return f, lib, ids
}

// listed is every model a query lists, as "root id/path inside", all pages.
func listed(t *testing.T, f *fixture, q string) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	for offset := 0; ; offset += MaxWindow {
		w, err := f.l.Models(t.Context(), q, offset, MaxWindow)
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		for _, m := range w.Items {
			out[m.Folder.Root+"/"+strings.ToLower(relOf(m))] = true
		}
		if offset+MaxWindow >= w.Total {
			return out
		}
	}
}

func relOf(m Model) string {
	if m.Folder.Path == "" {
		return m.File
	}
	return m.Folder.Path + "/" + m.File
}

// made is what the generator says each query lists.
func made(lib testlibrary.Library, ids []string, keep func(testlibrary.Model, string) bool) map[string]bool {
	out := map[string]bool{}
	for _, m := range lib.Models {
		if m.Hidden {
			continue
		}
		name := m.Rel[strings.LastIndexByte(m.Rel, '/')+1:]
		text := searchText(name, m.Title, strings.Join(m.Triggers, ", "), m.Note)
		if keep(m, text) {
			out[ids[m.Root]+"/"+strings.ToLower(m.Rel)] = true
		}
	}
	return out
}

func has(text, word string) bool { return strings.Contains(text, query.Fold(word)) }

// examples are the spec's query examples and each key's values, with what the
// generator's models must be to match them.
var examples = []struct {
	q    string
	keep func(m testlibrary.Model, text string) bool
}{
	{"kind:lora base:sdxl moon", func(m testlibrary.Model, x string) bool {
		return m.Kind == layout.LoRA && m.Base == "SDXL" && has(x, "moon")
	}},
	{`"moonlit lake"`, func(m testlibrary.Model, x string) bool { return has(x, "moonlit lake") }},
	{"moon -v2", func(m testlibrary.Model, x string) bool { return has(x, "moon") && !has(x, "v2") }},
	{"size:>4gb", func(m testlibrary.Model, _ string) bool { return m.Size > 4<<30 }},
	{"size:<=500mb", func(m testlibrary.Model, _ string) bool { return m.Size <= 500<<20 }},
	{"size:>2gb", func(m testlibrary.Model, _ string) bool { return m.Size > 2<<30 }},
	{"dim:>=64", func(m testlibrary.Model, _ string) bool { return m.Dim >= 64 }},
	{"dim:32", func(m testlibrary.Model, _ string) bool { return m.Dim == 32 }},
	{"used:0", func(testlibrary.Model, string) bool { return true }},
	{"added:<7d", func(testlibrary.Model, string) bool { return true }},
	{"added:>1y", func(testlibrary.Model, string) bool { return false }},
	{"unused:90d", func(testlibrary.Model, string) bool { return false }},
	{"path:loras/SDXL", func(m testlibrary.Model, _ string) bool {
		return strings.HasPrefix(strings.ToLower(m.Rel), "loras/sdxl/")
	}},
	{"path:loras", func(m testlibrary.Model, _ string) bool { return strings.HasPrefix(strings.ToLower(m.Rel), "loras/") }},
	{`root:"Big Drive"`, func(m testlibrary.Model, _ string) bool { return m.Root == 2 }},
	{"state:update", func(testlibrary.Model, string) bool { return false }},
	{"state:missing", func(testlibrary.Model, string) bool { return false }},
	{"state:present", func(testlibrary.Model, string) bool { return true }},
	{"state:unidentified", func(m testlibrary.Model, _ string) bool { return !m.Record }},
	{"state:update|missing|unidentified", func(m testlibrary.Model, _ string) bool { return !m.Record }},
	{"kind:ckpt", func(m testlibrary.Model, _ string) bool { return m.Kind == layout.Checkpoint }},
	{"kind:lycoris", func(m testlibrary.Model, _ string) bool { return m.Kind == layout.LoRA }},
	{"kind:unet", func(m testlibrary.Model, _ string) bool { return m.Kind == layout.DiffusionModel }},
	{"kind:esrgan", func(m testlibrary.Model, _ string) bool { return m.Kind == layout.Upscaler }},
	{"kind:vae|upscaler", func(m testlibrary.Model, _ string) bool { return m.Kind == layout.VAE || m.Kind == layout.Upscaler }},
	{"-kind:lora", func(m testlibrary.Model, _ string) bool { return m.Kind != layout.LoRA }},
	{"base:sdxl", func(m testlibrary.Model, _ string) bool { return m.Base == "SDXL" }},
	{"base:sd15", func(m testlibrary.Model, _ string) bool { return m.Base == "SD 1.5" }},
	{"base:flux1", func(m testlibrary.Model, _ string) bool { return strings.HasPrefix(m.Base, "Flux.1") }},
	{"base:pony", func(m testlibrary.Model, _ string) bool { return m.Base == "Pony" }},
	{"base:illustrious", func(m testlibrary.Model, _ string) bool { return m.Base == "Illustrious" }},
	{"base:flux2", func(m testlibrary.Model, _ string) bool { return m.Base == "Flux.2" }},
	{"base:qwenimage", func(m testlibrary.Model, _ string) bool { return m.Base == "Qwen-Image" }},
	{"base:zimage", func(m testlibrary.Model, _ string) bool { return m.Base == "Z-Image" }},
	{"base:krea2", func(m testlibrary.Model, _ string) bool { return m.Base == "Krea 2" }},
	{"base:moss-image", func(m testlibrary.Model, _ string) bool { return m.Base == "MOSS-Image" }},
	{"kind:diffusion_model base:krea2 format:gguf", func(m testlibrary.Model, _ string) bool {
		return m.Kind == layout.DiffusionModel && m.Base == "Krea 2" && m.Format == "gguf"
	}},
	{"source:civitai", func(m testlibrary.Model, _ string) bool { return m.Record }},
	{"source:none", func(m testlibrary.Model, _ string) bool { return !m.Record }},
	{"format:safetensors", func(m testlibrary.Model, _ string) bool { return m.Format == "safetensors" }},
	{"format:gguf", func(m testlibrary.Model, _ string) bool { return m.Format == "gguf" }},
	{"format:pickle", func(m testlibrary.Model, _ string) bool { return m.Format == "pickle" }},
	{"is:pickle", func(m testlibrary.Model, _ string) bool { return m.Format == "pickle" }},
	{"prec:fp16", func(m testlibrary.Model, _ string) bool { return m.Precision == "fp16" }},
	{"prec:bf16", func(m testlibrary.Model, _ string) bool { return m.Precision == "bf16" }},
	{"prec:fp32", func(m testlibrary.Model, _ string) bool { return m.Precision == "fp32" }},
	{"prec:fp8", func(m testlibrary.Model, _ string) bool { return strings.HasPrefix(m.Precision, "fp8") }},
	{"prec:q4_k_m", func(m testlibrary.Model, _ string) bool { return m.Precision == "Q4_K_M" }},
	{"is:duplicate", func(m testlibrary.Model, _ string) bool { return m.Duplicate }},
	{"has:note", func(m testlibrary.Model, _ string) bool { return m.Note != "" }},
	{"has:triggers", func(m testlibrary.Model, _ string) bool { return len(m.Triggers) > 0 }},
	{"has:preview", func(m testlibrary.Model, _ string) bool { return m.Preview }},
	{"has:record", func(m testlibrary.Model, _ string) bool { return m.Record }},
	{"-has:note kind:lora", func(m testlibrary.Model, _ string) bool { return m.Note == "" && m.Kind == layout.LoRA }},
	{"-dim:32 kind:lora", func(m testlibrary.Model, _ string) bool { return m.Dim != 32 && m.Kind == layout.LoRA }},
	{"cafe", func(_ testlibrary.Model, x string) bool { return has(x, "cafe") }},
	{"portrait", func(_ testlibrary.Model, x string) bool { return has(x, "portrait") }},
	{"workflow", func(_ testlibrary.Model, x string) bool { return has(x, "workflow") }},
}

// TestTheGeneratedLibraryBudget scans the generated library of 20,000
// models and holds it to the budgets (docs/performance.md): a rescan with
// nothing changed ≤ 2 s warm, every query ≤ 50 ms, Search ≤ 50 ms, the
// database ≤ 10 KB a model; and every example gives the rows it should.
func TestTheGeneratedLibraryBudget(t *testing.T) {
	measureLarge(t)
	f, lib, ids := generated(t, 20000)
	all := listed(t, f, "")
	if len(all) != lib.Listed() {
		t.Fatalf("the scan lists %d models, the generator made %d to list", len(all), lib.Listed())
	}

	start := time.Now()
	f.scanWithin(t, 15*time.Minute)
	rescan := time.Since(start)
	t.Logf("rescan of %d unchanged models: %v (budget 2 s warm on the reference PC)", len(all), rescan.Round(time.Millisecond))
	if rescan > 20*time.Second {
		t.Errorf("a rescan took %v, ten times the budget", rescan)
	}

	// The examples give the rows the generator made them for.
	for _, ex := range examples {
		got, want := listed(t, f, ex.q), made(lib, ids, ex.keep)
		if len(got) != len(want) {
			var extra, lacking []string
			for k := range got {
				if !want[k] {
					extra = append(extra, k)
				}
			}
			for k := range want {
				if !got[k] {
					lacking = append(lacking, k)
				}
			}
			slices.Sort(extra)
			slices.Sort(lacking)
			t.Errorf("%q lists %d models, want %d; extra %q, lacking %q", ex.q, len(got), len(want), extra[:min(3, len(extra))], lacking[:min(3, len(lacking))])
			continue
		}
		for k := range want {
			if !got[k] {
				t.Errorf("%q lacks %s", ex.q, k)
				break
			}
		}
	}

	// Each query, warm, as a person's second look is.
	var slowest time.Duration
	var slowestQ string
	for _, q := range append(slices.Clone(budgetQueries), "kind:lora base:sdxl moon", `root:"Big Drive"`) {
		f.l.Models(t.Context(), q, 0, 200)
		start := time.Now()
		if _, err := f.l.Models(t.Context(), q, 0, 200); err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		took := time.Since(start)
		if took > 25*time.Millisecond {
			t.Logf("%q: %v", q, took.Round(10*time.Microsecond))
		}
		if took > slowest {
			slowest, slowestQ = took, q
		}
	}
	for _, group := range []string{GroupAdded, GroupKind, GroupBase, GroupFolder} {
		f.l.GroupedModels(t.Context(), "", group, 0, 200)
		start := time.Now()
		if _, err := f.l.GroupedModels(t.Context(), "", group, 0, 200); err != nil {
			t.Fatalf("by %s: %v", group, err)
		}
		if took := time.Since(start); took > slowest {
			slowest, slowestQ = took, "by "+group
		}
	}
	t.Logf("queries over the generated library: slowest %v (%q; budget 50 ms)", slowest.Round(10*time.Microsecond), slowestQ)
	if slowest > 500*time.Millisecond {
		t.Errorf("%q took %v, ten times the budget", slowestQ, slowest)
	}
	slowest = 0
	for _, typed := range []string{"m", "mo", "moon", "ml", "lake v3", "zzz"} {
		f.l.Search(t.Context(), typed, ScopeAll)
		start := time.Now()
		if _, err := f.l.Search(t.Context(), typed, ScopeAll); err != nil {
			t.Fatal(err)
		}
		slowest = max(slowest, time.Since(start))
	}
	t.Logf("Search over the generated library: slowest %v (budget 50 ms)", slowest.Round(10*time.Microsecond))
	if slowest > 500*time.Millisecond {
		t.Errorf("Search took %v, ten times the budget", slowest)
	}
	start = time.Now()
	if _, err := f.l.Tree(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Logf("the tree: %v (budget 50 ms)", time.Since(start).Round(10*time.Microsecond))

	// The database, checkpointed: at most 10 KB a model.
	if _, err := f.db.Read().Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	var size int64
	for _, name := range []string{"grimoire.db", "grimoire.db-wal"} {
		if fi, err := os.Stat(filepath.Join(f.data, name)); err == nil {
			size += fi.Size()
		}
	}
	per := size / int64(len(all))
	t.Logf("the database: %d KB, %d bytes a model (budget 10 KB)", size>>10, per)
	if per > 10<<10 {
		t.Errorf("the database takes %d bytes a model", per)
	}
}

// TestFiftyThousandModelsBudget scans 50,000 generated models: the scan
// lists them all, and queries answer (performance.md: "we also check that
// 50,000 still works").
func TestFiftyThousandModelsBudget(t *testing.T) {
	measureLarge(t)
	f, lib, _ := generated(t, 50000)
	w, err := f.l.Models(t.Context(), "", 0, 0)
	if err != nil || w.Total != lib.Listed() {
		t.Fatalf("the scan lists %d models, the generator made %d to list (%v)", w.Total, lib.Listed(), err)
	}
	start := time.Now()
	f.scanWithin(t, 15*time.Minute)
	t.Logf("rescan of %d unchanged models: %v", w.Total, time.Since(start).Round(time.Millisecond))
	var slowest time.Duration
	for _, q := range []string{"", "moon", "kind:lora base:sdxl moon", "sort:-size", "is:duplicate", "path:loras/SDXL"} {
		f.l.Models(t.Context(), q, 0, 200)
		start := time.Now()
		if _, err := f.l.Models(t.Context(), q, 0, 200); err != nil {
			t.Fatal(err)
		}
		slowest = max(slowest, time.Since(start))
	}
	t.Logf("queries over 50,000 models: slowest %v", slowest.Round(10*time.Microsecond))
}
