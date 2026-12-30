package workflow

import (
	"database/sql"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/library"
)

// Reading the output folders (performance.md): 20,000 pictures read the
// first time within 1 ms each, and again, nothing changed, within 2 s. A
// measurement, where MG_BUDGETS is set; it fails only on a gross miss.
func TestOutputFoldersBudget(t *testing.T) {
	if testing.Short() || os.Getenv("MG_BUDGETS") == "" {
		t.Skip("a measurement; set MG_BUDGETS=1")
	}
	n := 20_000
	if s := os.Getenv("MG_PICTURES"); s != "" {
		n, _ = strconv.Atoi(s)
	}
	l := newLib(t)
	dir := t.TempDir()
	for i := range 50 {
		model(t, dir, fmt.Sprintf("loras/l%02d.safetensors", i), byte(i))
	}
	if _, err := l.AddRoot(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	l.scan(t)
	out := t.TempDir()
	for i := range n {
		prompt := fmt.Sprintf(`{"1":{"class_type":"LoraLoader","inputs":{"lora_name":"l%02d.safetensors"}},"2":{"class_type":"CLIPTextEncode","inputs":{"text":"picture %d"}}}`, i%60, i)
		picture(t, out, fmt.Sprintf("%03d/ComfyUI_%05d_.png", i/1000, i), pngWith(t, tEXt("prompt", prompt)), 1+i%28)
	}
	o := newOutputs(t, l, out)
	start := time.Now()
	o.read(t)
	first := time.Since(start)
	start = time.Now()
	o.read(t)
	again := time.Since(start)
	t.Logf("%d pictures: first read %s (%.2f ms each, budget 1 ms); again %s (budget 2 s)", n, first, float64(first.Microseconds())/1000/float64(n), again)
	if first > time.Duration(n)*10*time.Millisecond || again > 20*time.Second {
		t.Errorf("reading the output folders took %s, then %s", first, again)
	}
	if c, _ := l.use(t, l.id(t, mustRoot(t, l), "loras/l00.safetensors")); c == 0 {
		t.Error("no uses counted")
	}
}

// TestOutputUsesBudget writes 100,000 picture uses of 5,000 models over a
// library of 50,000 (#133): the first time, again with nothing changed, as
// a new start does, and with one picture in a hundred changed, while a
// one-row write, as a note is, waits behind it. Each write within the API's
// 50 ms on the reference PC, as the writer is held a batch at a time.
func TestOutputUsesBudget(t *testing.T) {
	if testing.Short() || os.Getenv("MG_BUDGETS") == "" || os.Getenv("MG_LARGE") == "" {
		t.Skip("a measurement over a large library; set MG_BUDGETS=1 and MG_LARGE=1")
	}
	const models, used, pictures = 50_000, 5_000, 33_334
	l := newLib(t)
	root, err := l.AddRoot(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := l.db.Write(t.Context(), func(tx *sql.Tx) error {
		if _, err := tx.Exec(`WITH RECURSIVE n (i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
			INSERT INTO models (id, root_id, rel_path, name, size, mtime_ms, added_ms, seen_ms)
			SELECT i, ?, 'loras/m' || i || '.safetensors', 'm' || i || '.safetensors', 1, 1, 1, 1 FROM n`, models, root.ID); err != nil {
			return err
		}
		_, err := tx.Exec(`WITH RECURSIVE n (i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
			INSERT INTO outputs (id, path, size, mtime_ms) SELECT i, '/out/' || i || '.png', 1, i FROM n`, pictures)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// Each picture uses three models of the 5,000.
	var all []use
	for p := int64(1); p <= pictures; p++ {
		for k := range int64(3) {
			all = append(all, use{(p*7+k*1013)%used + 1, p, p})
		}
	}
	o := newOutputs(t, l)
	timed := func(all []use) (took, waited time.Duration) {
		stop := make(chan struct{})
		done := make(chan time.Duration)
		go func() {
			var slowest time.Duration
			for {
				select {
				case <-stop:
					done <- slowest
					return
				default:
				}
				start := time.Now()
				if err := l.db.Write(t.Context(), func(tx *sql.Tx) error {
					_, err := tx.Exec(`UPDATE models SET note = note WHERE id = 1`)
					return err
				}); err != nil {
					t.Error(err)
				}
				slowest = max(slowest, time.Since(start))
				time.Sleep(time.Millisecond)
			}
		}()
		start := time.Now()
		if err := o.writeUses(t.Context(), slices.Clone(all)); err != nil {
			t.Fatal(err)
		}
		took = time.Since(start)
		close(stop)
		return took, <-done
	}
	first, firstWait := timed(all)
	same, sameWait := timed(all)
	o = newOutputs(t, l)
	start, startWait := timed(all)
	changed := slices.Clone(all)
	for i := 0; i < len(changed); i += 300 {
		changed[i].mtime++
	}
	some, someWait := timed(changed)
	var n int
	l.db.Read().QueryRow(`SELECT count(*) FROM output_uses`).Scan(&n)
	t.Logf("%d uses of %d models over %d: first %s (a one-row write waiting at most %s); nothing changed %s (%s); "+
		"nothing changed after a start %s (%s); one in a hundred changed %s (%s) (budget 50 ms a write)", n, used, models,
		first.Round(time.Millisecond), firstWait.Round(time.Millisecond), same.Round(time.Millisecond), sameWait.Round(time.Millisecond),
		start.Round(time.Millisecond), startWait.Round(time.Millisecond), some.Round(time.Millisecond), someWait.Round(time.Millisecond))
	if n != len(all) {
		t.Errorf("output_uses holds %d rows, want %d", n, len(all))
	}
	if max(firstWait, sameWait, startWait, someWait) > 500*time.Millisecond || max(same, start, some) > 20*time.Second {
		t.Errorf("a write waited %s at most; again took %s, %s and %s", max(firstWait, sameWait, startWait, someWait), same, start, some)
	}
}

// TestMatchingNamesBudget matches 5,000 names, each found as it is and in
// another library folder, by every form a picture names a model in: its path
// in its kind folder, its file name, A1111's stem, a SHA256, a short hash and
// a name it had (review finding 2: 3,000 names took 13 s). Within a second.
func TestMatchingNamesBudget(t *testing.T) {
	if testing.Short() || os.Getenv("MG_BUDGETS") == "" {
		t.Skip("a measurement; set MG_BUDGETS=1")
	}
	const names = 5_000
	lib := fakeLib{roots: []library.Root{{ID: "main", Main: true}, {ID: "other"}}}
	var entries []Entry
	for i := range names {
		sha := strings.Repeat(fmt.Sprintf("%016x", uint64(i+1)*0x9e3779b97f4a7c15), 4)
		file := fmt.Sprintf("m%05d.safetensors", i)
		for r, root := range []string{"main", "other"} {
			lib.found = append(lib.found, library.Named{ID: int64(2*i + r + 1), Root: root, Rel: "loras/SDXL/" + file, SHA256: sha})
		}
		if i%6 == 5 {
			lib.found = append(lib.found, library.Named{ID: int64(2*i + 1), Root: "main", Rel: "loras/SDXL/" + file,
				WasRoot: "main", WasRel: fmt.Sprintf("loras/old/w%05d.safetensors", i)})
		}
		e := Entry{Kind: "lora"}
		switch i % 6 {
		case 0:
			e.Name = `SDXL\` + file
		case 1:
			e.Name = "elsewhere/" + file
		case 2:
			e.Name, e.Kind = strings.TrimSuffix(file, ".safetensors"), ""
		case 3:
			e.Name, e.Hash = "renamed.safetensors", sha
		case 4:
			e.Name, e.Kind, e.ShortHash = "renamed", "", sha[:10]
		case 5:
			e.Name = fmt.Sprintf(`old\w%05d.safetensors`, i)
		}
		entries = append(entries, e)
	}
	s := New(lib, nil, nil)
	start := time.Now()
	got, err := s.Match(t.Context(), entries)
	took := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d names over %d models found: %s (budget 1 s)", names, len(lib.found), took.Round(time.Millisecond))
	for i, n := range got {
		if n.State != "here" {
			t.Fatalf("%s isn't found", entries[i].Name)
		}
	}
	if took > 10*time.Second {
		t.Errorf("matching %d names took %s", names, took)
	}
}
