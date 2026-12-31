package library

import (
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Budgets (docs/performance.md): each test logs its number and fails only on a
// gross miss, as a shared runner is no measure of the reference PC. They run
// where MG_BUDGETS is set, as CI's budget step does without the race
// detector, which slows code down tenfold and would time it instead.

func measure(t *testing.T) {
	t.Helper()
	if testing.Short() || os.Getenv("MG_BUDGETS") == "" {
		t.Skip("a measurement; set MG_BUDGETS=1")
	}
}

// TestRescanBudget rescans 20,000 unchanged models: ≤ 2 s warm on the
// reference PC.
func TestRescanBudget(t *testing.T) {
	measure(t)
	f := newFixture(t)
	for _, r := range []string{"one", "two", "three"} {
		f.add(t, r)
	}
	for i := range 20000 {
		head := loraBytes(byte(i), 16+2*(i/256)) // no two alike: a scan opens a model's twins
		root := []string{"one", "two", "three"}[i%3]
		f.file(t, fmt.Sprintf("%s/loras/set%02d/m%05d.safetensors", root, i%40, i), head)
	}
	start := time.Now()
	f.scanWithin(t, 15*time.Minute) // 2 to 9 minutes on a Windows runner's disk
	t.Logf("first scan of 20,000 models: %v", time.Since(start).Round(time.Millisecond))
	start = time.Now()
	f.scan(t)
	took := time.Since(start)
	t.Logf("rescan of 20,000 unchanged models: %v (budget 2 s, warm, on the reference PC)", took.Round(time.Millisecond))
	if took > 20*time.Second {
		t.Fatalf("a rescan took %v, ten times the budget", took)
	}
}

// sdxlHeader is an SDXL checkpoint's header in size and shape: about 2,500
// tensors in 375 KB of JSON.
func sdxlHeader() []byte {
	var b strings.Builder
	b.WriteString(`{"__metadata__":{"modelspec.architecture":"stable-diffusion-xl-v1-base"}`)
	off := 0
	add := func(name string) {
		fmt.Fprintf(&b, `,"%s":{"dtype":"F16","shape":[640,640,3,3],"data_offsets":[%d,%d]}`, name, off, off+16)
		off += 16
	}
	for i := range 1680 {
		add(fmt.Sprintf("model.diffusion_model.input_blocks.%d.%d.transformer_blocks.%d.attn1.to_q.weight", i%12, i%3, i))
	}
	for i := range 560 {
		add(fmt.Sprintf("conditioner.embedders.1.model.transformer.resblocks.%d.attn.in_proj_weight", i))
	}
	for i := range 250 {
		add(fmt.Sprintf("first_stage_model.encoder.down.%d.block.%d.conv1.weight", i%4, i))
	}
	b.WriteString("}")
	j := b.String()
	out := append(binary.LittleEndian.AppendUint64(nil, uint64(len(j))), j...)
	return append(out, make([]byte, off)...)
}

// TestHeaderReadBudget reads and classifies a new checkpoint's header, with
// its fingerprint and AutoV1: ≤ 5 ms a file on the reference PC.
func TestHeaderReadBudget(t *testing.T) {
	measure(t)
	f := newFixture(t)
	p := f.file(t, "sdxl.safetensors", sdxlHeader())
	fi, _ := os.Stat(p)
	ff := found{rel: "checkpoints/sdxl.safetensors", size: fi.Size(), head: fi.Size(), shards: 1}
	if v := f.l.merge(nil, ff, f.l.inspect(p, ff)); v.kind != "checkpoint" || v.fp == nil {
		t.Fatalf("read as %+v", v)
	}
	const n = 50
	start := time.Now()
	for range n {
		f.l.merge(nil, ff, f.l.inspect(p, ff))
	}
	each := time.Since(start) / n
	t.Logf("reading an SDXL checkpoint's header: %v a file (budget 5 ms on the reference PC)", each.Round(10*time.Microsecond))
	if each > 50*time.Millisecond {
		t.Fatalf("%v a file, ten times the budget", each)
	}
}

// manyModels writes n models straight into the table, varied over every
// column a query reads: a library to time queries on.
func manyModels(t testing.TB, f *fixture, n int) {
	t.Helper()
	a, b := f.add(t, "one"), f.add(t, "two")
	kinds := []string{"lora", "checkpoint", "diffusion_model", "vae", "text_encoder", "embedding", "upscaler", "controlnet"}
	bases := []string{"SDXL", "SD 1.5", "Pony", "Illustrious", "Flux.1", "Flux.1 D", "Wan 2.2", ""}
	precs := []string{"fp16", "bf16", "fp32", "fp8_e4m3fn", "Q4_K_M", ""}
	formats := []string{"safetensors", "safetensors", "safetensors", "gguf", "pickle", "onnx"}
	sources := []string{"civitai", "civitai", "huggingface", "modelscope", "direct", ""}
	now := time.Now().UnixMilli()
	err := f.db.Write(t.Context(), func(tx *sql.Tx) error {
		st, err := tx.Prepare(`INSERT INTO models (root_id, rel_path, name, size, mtime_ms, state, kind, kind_source, base, format, precision,
			dim, fingerprint, sha256, identity, source, title, version_name, version_num, triggers, has_preview, has_record, update_state, note,
			used_count, last_used_ms, added_ms, seen_ms, search) VALUES (?, ?, ?, ?, 0, ?, ?, 'header', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?)`)
		if err != nil {
			return err
		}
		defer st.Close()
		for i := range n {
			root := a.ID
			if i%3 == 2 {
				root = b.ID
			}
			kind := kinds[i%len(kinds)]
			name := fmt.Sprintf("model_%05d_%s.safetensors", i, []string{"moon", "lake", "neon", "city", "portrait", "style"}[i%6])
			rel := fmt.Sprintf("%ss/%s/set%02d/%s", kind, strings.ReplaceAll(bases[i%len(bases)], " ", ""), i%40, name)
			state := "present"
			if i%97 == 0 {
				state = "missing"
			}
			var identity, sha, dim, last, version any
			if i%4 != 0 {
				identity = fmt.Sprintf(`{"url":"https://example.com/%d"}`, i)
				sha = fmt.Sprintf("%x", sha256.Sum256([]byte(strconv.Itoa(i))))
			}
			if kind == "lora" {
				dim = []int{8, 16, 32, 64, 128}[i%5]
			}
			if i%5 == 0 {
				last = now - int64(i%400)*86400000
			}
			if i%3 == 0 {
				version = float64(i % 7)
			}
			title := fmt.Sprintf("Model %d %s", i, []string{"Moonlit", "Neon", "Café", "Aurora", "Storm"}[i%5])
			update := ""
			if i%50 == 0 {
				update = "update"
			}
			note := ""
			if i%30 == 0 {
				note = "a note about it"
			}
			triggers := ""
			if i%2 == 0 {
				triggers = "trigger one, trigger two"
			}
			_, err := st.Exec(root, rel, name, int64(i%3000)*7<<20, state, kind, bases[i%len(bases)], formats[i%len(formats)],
				precs[i%len(precs)], dim, fmt.Sprintf("fp%d", i%15000), sha, identity, sources[i%len(sources)], title,
				fmt.Sprintf("v%d", i%7), version, triggers, i%3 == 0, i%2 == 0, update, note, i%50, last,
				now-int64(i%900)*86400000, searchText(name, title, triggers, note))
			if err != nil {
				return err
			}
		}
		_, err = tx.Exec(`INSERT INTO collections (name, created_ms) VALUES ('portrait set', 0)`)
		if err == nil {
			_, err = tx.Exec(`INSERT INTO collection_models (collection_id, model_id, added_ms)
				SELECT c.id, m.id, 0 FROM collections c, models m WHERE m.id % 9 = 0 AND c.builtin = 'favourites' OR m.id % 13 = 0 AND c.name = 'portrait set'`)
		}
		if err == nil {
			_, err = tx.Exec(`ANALYZE`)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// budgetQueries are every key of the spec's table, the spec's examples and
// every sort.
var budgetQueries = []string{"", "moon", `"moonlit lake"`, "kind:lora base:sdxl moon", "kind:lora unused:90d", `collection:"portrait set"`,
	"size:>4gb", "size:<=500mb", "dim:>=64", "used:0", "added:<7d", "added:>1y", "path:loras/SDXL", "path:loras/SDXL sort:-added moon",
	"root:two", "state:update", "state:update|missing|unidentified", "state:gone", "source:civitai", "source:none", "format:gguf",
	"prec:fp8", "prec:q4_k_m", "unused:90d", "is:favourite", "is:adult", "is:keep", "is:duplicate", "is:pickle", "has:note",
	"has:triggers", "has:preview", "has:record", "hash:6b86b273", "hash:4e07", "kind:ckpt", "base:flux1", "-kind:lora cafe",
	"sort:name", "sort:-name", "sort:added", "sort:size", "sort:-size", "sort:used", "sort:-used", "sort:version", "sort:-version",
	"sort:kind", "sort:base", "kind:lora sort:name", "base:pony sort:-size"}

// TestQueryBudget runs every key, example and sort over 20,000 models: each
// gives its first 200 rows within 50 ms on the reference PC.
func TestQueryBudget(t *testing.T) {
	measure(t)
	f := newFixture(t)
	manyModels(t, f, 20000)
	var slowest time.Duration
	var slowestQ string
	for _, q := range budgetQueries {
		f.l.Models(t.Context(), q, 0, 200) // warm, as a person's second look is
		start := time.Now()
		w, err := f.l.Models(t.Context(), q, 0, 200)
		took := time.Since(start)
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		t.Logf("%-40q %5d models, first %3d in %v", q, w.Total, len(w.Items), took.Round(10*time.Microsecond))
		if took > slowest {
			slowest, slowestQ = took, q
		}
	}
	// Grouped as Display options' Group by asks, the groups counted with the
	// first 200 rows.
	for _, group := range []string{GroupAdded, GroupKind, GroupBase, GroupFolder} {
		for _, q := range []string{"", "sort:name", "kind:lora sort:-size"} {
			f.l.GroupedModels(t.Context(), q, group, 0, 200)
			start := time.Now()
			w, err := f.l.GroupedModels(t.Context(), q, group, 0, 200)
			took := time.Since(start)
			if err != nil {
				t.Fatalf("%q by %s: %v", q, group, err)
			}
			t.Logf("%-28q by %-6s %3d groups, first %3d in %v", q, group, len(w.Groups), len(w.Items), took.Round(10*time.Microsecond))
			if took > slowest {
				slowest, slowestQ = took, q+" by "+group
			}
		}
	}
	t.Logf("slowest: %q in %v (budget 50 ms on the reference PC)", slowestQ, slowest.Round(10*time.Microsecond))
	if slowest > 500*time.Millisecond {
		t.Fatalf("%q took %v, ten times the budget", slowestQ, slowest)
	}
}

// The plans: the examples that need an index use one (#51), and nothing
// scans the models once per row.
func TestThePlansUseTheIndexes(t *testing.T) {
	f := newFixture(t)
	manyModels(t, f, 2000)
	for q, want := range map[string][]string{
		"":              {"SCAN models USING COVERING INDEX models_added"},
		"sort:-added":   {"SCAN models USING COVERING INDEX models_added"},
		"added:<7d":     {"SEARCH models USING COVERING INDEX models_added (added_ms>?)"},
		"hash:6b86b273": {"models_sha256 (sha256>? AND sha256<?)"},
		"sort:-size":    {"SCAN models USING COVERING INDEX models_size"},
		"sort:-used":    {"SCAN models USING COVERING INDEX models_used"},
		"sort:used":     {"SCAN models USING COVERING INDEX models_used"},
		"is:duplicate":  {"USING INDEX models_fingerprint (fingerprint=?)"},
		"kind:lora":     {"USING INDEX models_kind_base (kind=?)"},
		"state:missing": {"USING INDEX models_missing"},
		"collection:x":  {"USING PRIMARY KEY"},
		"is:favourite":  {"USING PRIMARY KEY"},
	} {
		c, err := compile(q, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		rows, err := f.db.Read().Query(`EXPLAIN QUERY PLAN `+windowSQL(c.Where, c.Order), append(c.Args, 200, 0)...)
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			rows.Scan(&id, &parent, &notused, &detail)
			plan = append(plan, detail)
		}
		rows.Close()
		all := strings.Join(plan, "\n")
		for _, w := range want {
			if !strings.Contains(all, w) {
				t.Errorf("%q: the plan lacks %q:\n%s", q, w, all)
			}
		}
		if strings.Contains(all, "SCAN c\n") || strings.HasSuffix(all, "SCAN c") {
			t.Errorf("%q scans the collections for each model:\n%s", q, all)
		}
	}
}

// TestSearchBudget looks for models as a person types in Search, over
// 20,000 models: each answer within the API's 50 ms on the server, so the
// page shows it within 100 ms of the last key.
func TestSearchBudget(t *testing.T) {
	measure(t)
	f := newFixture(t)
	manyModels(t, f, 20000)
	// What the names kept ready to match hold, live (review finding 26).
	held := heldBy(func() any {
		names, err := f.l.searchNames(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return names
	})
	t.Logf("Search's names of 20,000 models hold %.1f MB", float64(held)/(1<<20))
	var slowest time.Duration
	for _, typed := range []string{"m", "mo", "moo", "moon", "mn", "model 1", "café", "zzz"} {
		f.l.Search(t.Context(), typed, ScopeAll) // warm
		start := time.Now()
		if _, err := f.l.Search(t.Context(), typed, ScopeAll); err != nil {
			t.Fatal(err)
		}
		slowest = max(slowest, time.Since(start))
	}
	// The first look after a scan changed a batch of models reads those again.
	var batch []int64
	for id := range int64(batchRows) {
		batch = append(batch, id*7+1)
	}
	f.l.modelsChanged(batch, []int64{3, 5})
	start := time.Now()
	if _, err := f.l.Search(t.Context(), "moon", ScopeAll); err != nil {
		t.Fatal(err)
	}
	first := time.Since(start)
	t.Logf("Search over 20,000 models: slowest %s; first after a change %s (budget 50 ms)", slowest, first)
	if max(slowest, first) > 50*time.Millisecond {
		t.Errorf("Search took %s, %s after a change", slowest, first)
	}
}

// heldBy is how many bytes of the heap what make answers holds, live.
func heldBy(make func() any) int64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	v := make()
	runtime.GC()
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(v)
	return int64(after.HeapAlloc) - int64(before.HeapAlloc)
}

// viewQueries are ten saved views' queries, the slowest to count among them.
var viewQueries = []string{"", "moon", "kind:lora base:sdxl moon", "unused:90d", "is:duplicate", "has:triggers",
	"-kind:lora cafe", "state:update|missing|unidentified", "size:>4gb", "is:favourite"}

// TestViewsBudget reads ten saved views over 20,000 models as the page does,
// each read within the API's 50 ms at the 99th percentile: the counts were
// counted after the library changed, not on the read (review finding 18).
func TestViewsBudget(t *testing.T) {
	measure(t)
	f := newFixture(t)
	manyModels(t, f, 20000)
	for i, q := range viewQueries {
		f.view(t, NewView{Name: fmt.Sprintf("View %d", i), Query: q})
	}
	start := time.Now()
	if err := f.l.recount(t.Context()); err != nil {
		t.Fatal(err)
	}
	pass := time.Since(start)
	var took []time.Duration
	for range 100 {
		start := time.Now()
		views, err := f.l.Views(t.Context())
		if err != nil || len(views) != len(viewQueries) {
			t.Fatalf("%d views, %v", len(views), err)
		}
		took = append(took, time.Since(start))
	}
	slices.Sort(took)
	p99 := took[98]
	t.Logf("%d views over 20,000 models: read in %v at the 99th percentile (budget 50 ms); counted after a change in %v",
		len(viewQueries), p99, pass.Round(10*time.Microsecond))
	if p99 > 500*time.Millisecond {
		t.Errorf("reading the views took %v, ten times the budget", p99)
	}
}

// The tree groups models in the order of the index on their folders, so it
// sorts nothing.
func TestTheTreeUsesItsIndex(t *testing.T) {
	f := newFixture(t)
	rows, err := f.db.Read().Query(`EXPLAIN QUERY PLAN ` + treeQuery)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		rows.Scan(&id, &parent, &notused, &detail)
		plan = append(plan, detail)
	}
	if all := strings.Join(plan, "\n"); !strings.Contains(all, "INDEX models_dir") || strings.Contains(all, "TEMP B-TREE") {
		t.Fatalf("the tree's plan:\n%s", all)
	}
}
