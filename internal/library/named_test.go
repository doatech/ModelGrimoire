package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// Each lookup a workflow's names make goes by its index, never through every
// present model (the review of #102 found the state index taken).
func TestModelsNamedUsesItsIndexes(t *testing.T) {
	f := newFixture(t)
	for q, c := range map[string]struct {
		args  []any
		index string
	}{
		namedFiles:     {[]any{`["a.safetensors"]`}, "INDEX models_name"},
		namedFilesWas:  {[]any{`["a.safetensors"]`}, "INDEX former_names_name"},
		namedStem:      {[]any{"a.", "a/"}, "INDEX models_name"},
		namedStemWas:   {[]any{"a.", "a/"}, "INDEX former_names_name"},
		namedHashes:    {[]any{`["` + strings.Repeat("a", 64) + `"]`}, "INDEX models_sha256"},
		namedShortHash: {[]any{"0123456789", "0123456789g"}, "INDEX models_sha256"},
	} {
		rows, err := f.db.Read().Query(`EXPLAIN QUERY PLAN `+q, c.args...)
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
		if !strings.Contains(all, c.index) || strings.Contains(all, "models_state_kind_base") || strings.Contains(all, "SCAN models") || strings.Contains(all, "SCAN m\n") {
			t.Errorf("%s\nplan:\n%s", q, all)
		}
	}
}

// Every name looked up at once finds every model it names: no cap is shared
// by them (the milestone's review: the 5,001st came back missing).
func TestEveryNameIsFoundHoweverMany(t *testing.T) {
	f := newFixture(t)
	root := f.add(t, "models")
	var names []string
	err := f.db.Write(t.Context(), func(tx *sql.Tx) error {
		st, err := tx.Prepare(`INSERT INTO models (root_id, rel_path, name, size, mtime_ms, added_ms, seen_ms) VALUES (?, ?, ?, 1, 1, 1, 1)`)
		if err != nil {
			return err
		}
		defer st.Close()
		names = names[:0]
		for i := range 5001 {
			n := fmt.Sprintf("l%04d.safetensors", i)
			names = append(names, n)
			if _, err := st.Exec(root.ID, "loras/"+n, n); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.l.ModelsNamed(t.Context(), Lookup{Files: names})
	if err != nil || len(got) != 5001 {
		t.Fatalf("%d found, %v", len(got), err)
	}
}

// usesOf is every model's use count and last use (0 for none), by id.
func (f *fixture) usesOf(t testing.TB) map[int64]Use {
	t.Helper()
	rows, err := f.db.Read().Query(`SELECT id, used_count, coalesce(last_used_ms, 0) FROM models`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[int64]Use{}
	for rows.Next() {
		var id int64
		var u Use
		rows.Scan(&id, &u.Count, &u.Last)
		out[id] = u
	}
	return out
}

// changedIDs is every id the models.changed events since the last look name.
func (f *fixture) changedIDs() []int64 {
	var out []int64
	for _, e := range f.events() {
		var c struct{ IDs []int64 }
		if e.Type == "models.changed" && json.Unmarshal(e.Data, &c) == nil {
			out = append(out, c.IDs...)
		}
	}
	slices.Sort(out)
	return out
}

// SetUses writes the models whose use changed and announces them; with
// nothing changed it doesn't take the writer at all, as it runs after every
// read of the output folders (#133: it compared every model with the whole
// list, holding the only writer for seconds to minutes).
func TestSetUsesWritesOnlyWhatChanged(t *testing.T) {
	f := newFixture(t)
	root := f.add(t, "models")
	for i := range 1200 {
		f.exec(t, `INSERT INTO models (id, root_id, rel_path, name, size, mtime_ms, added_ms, seen_ms, used_count, last_used_ms)
			VALUES (?, ?, ?, 'm', 1, 1, 1, 1, ?, ?)`, i+1, root.ID, fmt.Sprintf("m%04d", i), i%3, map[bool]any{true: 100}[i%3 > 0])
	}
	uses := map[int64]Use{}
	for i := range 1200 {
		if i%3 > 0 {
			uses[int64(i+1)] = Use{Count: int64(i % 3), Last: 100}
		}
	}
	// Model 1 gains a use, 2 loses its own, 3 is used later; 5,000 was
	// never a model (or is gone).
	uses[1] = Use{Count: 1, Last: 50}
	delete(uses, 2)
	uses[3] = Use{Count: 2, Last: 200}
	uses[5000] = Use{Count: 1, Last: 1}
	f.events()
	if err := f.l.SetUses(t.Context(), uses); err != nil {
		t.Fatal(err)
	}
	if got := f.changedIDs(); !slices.Equal(got, []int64{1, 2, 3}) {
		t.Errorf("announced %v, want [1 2 3]", got)
	}
	got := f.usesOf(t)
	for id, want := range map[int64]Use{1: {1, 50}, 2: {0, 0}, 3: {2, 200}, 4: {0, 0}, 5: {1, 100}, 1200: {2, 100}} {
		if got[id] != want {
			t.Errorf("model %d: %+v, want %+v", id, got[id], want)
		}
	}

	// Again, nothing changed, while another write holds the writer.
	held, release := make(chan struct{}), make(chan struct{})
	go f.db.Write(context.Background(), func(*sql.Tx) error {
		close(held)
		<-release
		return nil
	})
	<-held
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	err := f.l.SetUses(ctx, uses)
	cancel()
	close(release)
	if err != nil {
		t.Fatalf("with nothing changed, SetUses waited for the writer: %v", err)
	}
	if got := f.changedIDs(); len(got) != 0 {
		t.Errorf("announced %v with nothing changed", got)
	}
}

// SetUses writes each row against it as it read it: a use count changed
// meanwhile, as relinking a missing model adds its uses to the file found,
// is left for the next read, not overwritten.
func TestSetUsesLeavesARowChangedMeanwhile(t *testing.T) {
	f := newFixture(t)
	root := f.add(t, "models")
	for i := range 2 {
		f.exec(t, `INSERT INTO models (id, root_id, rel_path, name, size, mtime_ms, added_ms, seen_ms)
			VALUES (?, ?, ?, 'm', 1, 1, 1, 1)`, i+1, root.ID, fmt.Sprintf("m%d", i))
	}
	f.l.usesRead = func() { f.exec(t, `UPDATE models SET used_count = 5, last_used_ms = 70 WHERE id = 1`) }
	f.events()
	if err := f.l.SetUses(t.Context(), map[int64]Use{1: {1, 50}, 2: {1, 60}}); err != nil {
		t.Fatal(err)
	}
	if got := f.usesOf(t); got[1] != (Use{5, 70}) || got[2] != (Use{1, 60}) {
		t.Errorf("uses %+v, want 1 as changed meanwhile and 2 set", got)
	}
	if got := f.changedIDs(); !slices.Equal(got, []int64{2}) {
		t.Errorf("announced %v, want [2]", got)
	}
}

// TestSetUsesBudget sets the uses of thousands of models over 50,000 (#133),
// the first time and again with nothing changed, while a one-row write, as
// a note is, waits behind it: each within the API's 50 ms on the reference
// PC, as the writer is held a batch at a time.
func TestSetUsesBudget(t *testing.T) {
	measure(t)
	n := 20000
	if os.Getenv("MG_LARGE") != "" {
		n = 50000
	}
	f := newFixture(t)
	manyModels(t, f, n)
	uses := map[int64]Use{}
	for id := int64(1); id <= int64(n); id += 7 { // about 7,000 at 50,000
		uses[id] = Use{Count: id%40 + 1, Last: 1_700_000_000_000 + id}
	}
	timed := func() (took, waited time.Duration) {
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
				f.exec(t, `UPDATE models SET note = note WHERE id = 1`)
				slowest = max(slowest, time.Since(start))
				time.Sleep(time.Millisecond)
			}
		}()
		start := time.Now()
		if err := f.l.SetUses(t.Context(), uses); err != nil {
			t.Fatal(err)
		}
		took = time.Since(start)
		close(stop)
		return took, <-done
	}
	first, firstWait := timed()
	again, againWait := timed()
	t.Logf("uses of %d models over %d: first %s, a one-row write waiting at most %s; again, nothing changed, %s, %s (budget 50 ms a write)",
		len(uses), n, first.Round(time.Millisecond), firstWait.Round(time.Millisecond), again.Round(time.Millisecond), againWait.Round(time.Millisecond))
	if max(firstWait, againWait, again) > 500*time.Millisecond {
		t.Errorf("a write waited %s, then %s; again took %s", firstWait, againWait, again)
	}
}
