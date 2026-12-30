package library

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/query"
)

func ptrTo[T any](v T) *T { return &v }

func TestViewsAreRenamedChangedAndRemoved(t *testing.T) {
	f, _ := queryLibrary(t)
	ctx := t.Context()
	loras := f.view(t, NewView{Name: "LoRAs", Query: "kind:lora"})
	all := f.view(t, NewView{Name: "All models"})
	if loras.Count == nil || *loras.Count != 6 || all.Count == nil || *all.Count != 17 {
		t.Fatalf("counts %v %v", loras.Count, all.Count)
	}

	// Renamed and given another query at once; the count follows the query.
	v, err := f.l.ChangeView(ctx, loras.ID, ViewChange{Name: ptrTo(" SDXL LoRAs "), Query: ptrTo("kind:lora base:sdxl")})
	if err != nil || v.Name != "SDXL LoRAs" || v.Query != "kind:lora base:sdxl" || *v.Count != 2 {
		t.Fatalf("ChangeView = %+v, %v", v, err)
	}
	// The query alone, then the name alone.
	if v, err = f.l.ChangeView(ctx, all.ID, ViewChange{Query: ptrTo("is:favourite")}); err != nil || v.Name != "All models" || *v.Count != 2 {
		t.Fatalf("the query: %+v, %v", v, err)
	}
	if v, err = f.l.ChangeView(ctx, all.ID, ViewChange{Name: ptrTo("Favourites")}); err != nil || v.Query != "is:favourite" {
		t.Fatalf("the name: %+v, %v", v, err)
	}

	// Refusals change nothing.
	_, err = f.l.ChangeView(ctx, loras.ID, ViewChange{Name: ptrTo("x"), Query: ptrTo("kind:lora colour:red")})
	var qe *query.Error
	if !errors.As(err, &qe) || qe.Start != 10 {
		t.Fatalf("a query that can't be read: %v", err)
	}
	if _, err := f.l.ChangeView(ctx, loras.ID, ViewChange{Name: ptrTo(strings.Repeat("x", 61))}); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("a long name: %v", err)
	}
	if _, err := f.l.ChangeView(ctx, 999, ViewChange{Name: ptrTo("x")}); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("no such view: %v", err)
	}
	if _, err := f.l.AddView(ctx, NewView{Name: "Bad", Query: `"open`}); !errors.As(err, &qe) {
		t.Fatalf("a new view with a query that can't be read: %v", err)
	}
	if got := f.names(t); got != "Favourites, SDXL LoRAs" {
		t.Fatalf("views %s", got)
	}

	if err := f.l.RemoveView(ctx, all.ID); err != nil || f.names(t) != "SDXL LoRAs" {
		t.Fatalf("after removing a view: %v %s", err, f.names(t))
	}
	if err := f.l.RemoveView(ctx, all.ID); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("removed twice: %v", err)
	}
}

func (f *fixture) collections(t *testing.T) string {
	t.Helper()
	list, err := f.l.Collections(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, c := range list {
		out = append(out, c.Name+"="+string(rune('0'+c.Count)))
	}
	return strings.Join(out, " ")
}

func TestCollectionsKeepTheirRules(t *testing.T) {
	f, _ := queryLibrary(t)
	ctx := t.Context()
	if got := f.collections(t); got != "Favourites=2 portrait set=2" {
		t.Fatalf("collections %s", got)
	}
	faces, err := f.l.AddCollection(ctx, "  Faces   and  hands ")
	if err != nil || faces.Name != "Faces and hands" || faces.Favourites || faces.Count != 0 {
		t.Fatalf("AddCollection = %+v, %v", faces, err)
	}
	for _, bad := range []string{"", "   ", strings.Repeat("é", 61), "PORTRAIT SET", "favourites", "a\x00b"} {
		if _, err := f.l.AddCollection(ctx, bad); !apperr.Is(err, apperr.Invalid) {
			t.Errorf("AddCollection(%q): %v", bad, err)
		}
	}
	if c, err := f.l.RenameCollection(ctx, faces.ID, "Faces"); err != nil || c.Name != "Faces" {
		t.Fatalf("renamed: %+v, %v", c, err)
	}
	if _, err := f.l.RenameCollection(ctx, faces.ID, "Portrait Set"); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("renamed to another's name: %v", err)
	}
	if c, err := f.l.RenameCollection(ctx, faces.ID, "FACES"); err != nil || c.Name != "FACES" {
		t.Fatalf("renamed by case only: %+v, %v", c, err)
	}
	// Favourites always exists, by its name.
	list, _ := f.l.Collections(ctx)
	fav := list[0]
	if !fav.Favourites || fav.Name != "Favourites" {
		t.Fatalf("first %+v", fav)
	}
	if _, err := f.l.RenameCollection(ctx, fav.ID, "Best"); !apperr.Is(err, apperr.Conflict) {
		t.Fatalf("renamed Favourites: %v", err)
	}
	if err := f.l.RemoveCollection(ctx, fav.ID); !apperr.Is(err, apperr.Conflict) {
		t.Fatalf("removed Favourites: %v", err)
	}
	if err := f.l.RemoveCollection(ctx, faces.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.l.RemoveCollection(ctx, faces.ID); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("removed twice: %v", err)
	}
	if got := f.collections(t); got != "Favourites=2 portrait set=2" {
		t.Fatalf("collections %s", got)
	}
}

func TestModelsAreCollectedByIdsAndByQuery(t *testing.T) {
	f, letters := queryLibrary(t)
	ctx := t.Context()
	id := map[string]int64{}
	for i, l := range letters {
		id[l] = i
	}
	set, _ := f.l.AddCollection(ctx, "Set")
	f.events()
	n, err := f.l.Collect(ctx, set.ID, Selection{IDs: []int64{id["A"], id["B"], 999}}, true)
	if err != nil || n != 2 {
		t.Fatalf("by ids: %d, %v", n, err)
	}
	if got := sorted(run(t, f, letters, "collection:set")); got != "AB" {
		t.Fatalf("collection:set %s", got)
	}
	var changed []int64
	for _, e := range f.events() {
		if e.Type == "models.changed" {
			var d struct{ IDs []int64 }
			json.Unmarshal(e.Data, &d)
			changed = append(changed, d.IDs...)
		}
	}
	slices.Sort(changed)
	if want := []int64{id["A"], id["B"]}; !slices.Equal(changed, want) {
		t.Fatalf("models.changed %v, want %v", changed, want)
	}
	// Everything a query matches now, except some, in one go; again, nothing new.
	q := "kind:lora"
	if n, err := f.l.Collect(ctx, set.ID, Selection{Query: &q, Except: []int64{id["D"]}}, true); err != nil || n != 3 {
		t.Fatalf("by query: %d, %v", n, err)
	}
	if n, _ := f.l.Collect(ctx, set.ID, Selection{Query: &q, Except: []int64{id["D"]}}, true); n != 0 {
		t.Fatalf("again: %d", n)
	}
	if got := sorted(run(t, f, letters, "collection:SET")); got != "ABCLO" {
		t.Fatalf("collection:set %s", got)
	}
	q = "base:sdxl"
	if n, err := f.l.Collect(ctx, set.ID, Selection{Query: &q}, false); err != nil || n != 2 {
		t.Fatalf("taken out by query: %d, %v", n, err)
	}
	if got := sorted(run(t, f, letters, "collection:set")); got != "CLO" {
		t.Fatalf("collection:set %s", got)
	}
	// Refusals change nothing.
	bad := "kind:lora colour:red"
	var qe *query.Error
	if _, err := f.l.Collect(ctx, set.ID, Selection{Query: &bad}, true); !errors.As(err, &qe) {
		t.Fatalf("a query that can't be read: %v", err)
	}
	for _, s := range []Selection{{}, {IDs: []int64{1}, Query: &q}, {IDs: []int64{1}, Except: []int64{2}}} {
		if _, err := f.l.Collect(ctx, set.ID, s, true); !apperr.Is(err, apperr.Invalid) {
			t.Errorf("Collect(%+v): %v", s, err)
		}
	}
	if _, err := f.l.Collect(ctx, 999, Selection{IDs: []int64{1}}, true); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("no such collection: %v", err)
	}
	if got := sorted(run(t, f, letters, "collection:set")); got != "CLO" {
		t.Fatalf("after refusals: %s", got)
	}
}

// A range is the rows of a query from one to another in its order, as the
// page's windows show them, read by it or not (issue #141); its exceptions
// are left out, and a range that names no rows is refused.
func TestARangeIsTheRowsOfAQueryInItsOrder(t *testing.T) {
	f, letters := queryLibrary(t)
	ctx := t.Context()
	q := "sort:name"
	order := run(t, f, letters, q)
	if len(order) < 6 {
		t.Fatalf("too few models: %q", order)
	}
	id := map[byte]int64{}
	for i, l := range letters {
		id[l[0]] = i
	}
	set, _ := f.l.AddCollection(ctx, "Range")
	if n, err := f.l.Collect(ctx, set.ID, Selection{Query: &q, Range: []int{1, 4}, Except: []int64{id[order[2]]}}, true); err != nil || n != 3 {
		t.Fatalf("by range: %d, %v", n, err)
	}
	if got, want := sorted(run(t, f, letters, "collection:range")), sorted(order[1:2]+order[3:5]); got != want {
		t.Fatalf("collection:range %s, want %s", got, want)
	}
	// Past the end: the rows there are.
	last := len(order) - 1
	if n, err := f.l.Collect(ctx, set.ID, Selection{Query: &q, Range: []int{last, last + 50}}, true); err != nil || n != 1 {
		t.Fatalf("to past the end: %d, %v", n, err)
	}
	if got, want := sorted(run(t, f, letters, "collection:range")), sorted(order[1:2]+order[3:5]+order[last:]); got != want {
		t.Fatalf("collection:range %s, want %s", got, want)
	}
	for _, s := range []Selection{
		{IDs: []int64{1}, Range: []int{0, 1}},
		{Query: &q, Range: []int{2, 1}},
		{Query: &q, Range: []int{-1, 1}},
		{Query: &q, Range: []int{1}},
	} {
		if _, err := f.l.Collect(ctx, set.ID, s, true); !apperr.Is(err, apperr.Invalid) {
			t.Errorf("Collect(%+v): %v", s, err)
		}
	}
}

// A range is as long as the person makes it, as Select all is: more rows
// than a selection's ids take the rows there are, for a move too (#141).
func TestARangeHasNoCap(t *testing.T) {
	f := newFixture(t)
	root := f.add(t, "models")
	f.file(t, "models/inbox/a.safetensors", loraBytes(1, 64))
	f.file(t, "models/inbox/b.safetensors", loraBytes(2, 64))
	f.scan(t)
	q := "path:inbox sort:name"
	set, _ := f.l.AddCollection(t.Context(), "Long")
	if n, err := f.l.Collect(t.Context(), set.ID, Selection{Query: &q, Range: []int{1, 1 + maxSelected}}, true); err != nil || n != 1 {
		t.Fatalf("a long range: %d, %v", n, err)
	}
	f.move(t, Selection{Query: &q, Range: []int{0, math.MaxInt}}, to(root, "A"))
	if files := f.files(t, "models"); !slices.Equal(files, []string{"A/a.safetensors", "A/b.safetensors"}) {
		t.Fatalf("files %q", files)
	}
}

// counted waits on sub for views.counted to say each view's count, by id. sub
// is the test's own: the fixture's helpers read f.sub until their job is
// done, and would take a views.counted announced meanwhile.
func counted(t *testing.T, sub *events.Subscription, want map[int64]int) {
	t.Helper()
	var last string
	for deadline := time.After(10 * time.Second); ; {
		select {
		case e := <-sub.C():
			if e.Type != "views.counted" {
				continue
			}
			last = string(e.Data)
			var got struct{ Items []ViewCount }
			json.Unmarshal(e.Data, &got)
			ok := len(got.Items) == len(want)
			for _, v := range got.Items {
				ok = ok && v.Count != nil && *v.Count == want[v.ID]
			}
			if ok {
				return
			}
		case <-deadline:
			t.Fatalf("no views.counted with %v; the last was %s", want, last)
		}
	}
}

// The views are counted after the library changes, off the read path, and
// the counts stay right after a scan, a move, a delete and a rename of what
// a query names (review finding 18): a read answers what was counted.
func TestViewsAreCountedAfterTheLibraryChanges(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	t.Cleanup(func() {
		cancel()
		wg.Wait()
	})
	root := f.add(t, "models")
	f.file(t, "models/loras/a.safetensors", loraBytes(1, 64))
	f.file(t, "models/loras/b.safetensors", loraBytes(2, 64))
	f.scan(t)
	loras := f.view(t, NewView{Name: "LoRAs", Query: "kind:lora"})
	in := f.view(t, NewView{Name: "In loras", Query: "path:loras"})
	main := f.view(t, NewView{Name: "On Main", Query: "root:Main"})
	f.l.counts.every, f.l.counts.soon = 0, 0 // as soon as each change
	sub := f.l.hub.Subscribe(1000)
	t.Cleanup(sub.Close)
	wg.Go(func() { f.l.CountViews(ctx) })

	f.file(t, "models/loras/c.safetensors", loraBytes(3, 64))
	f.scan(t)
	counted(t, sub, map[int64]int{loras.ID: 3, in.ID: 3, main.ID: 0})

	f.move(t, ids(f.byRel(t, "loras/a.safetensors").ID), to(root, "kept"))
	counted(t, sub, map[int64]int{loras.ID: 3, in.ID: 2, main.ID: 0})

	f.bin()
	f.deleted(t, ids(f.byRel(t, "loras/b.safetensors").ID), false)
	counted(t, sub, map[int64]int{loras.ID: 2, in.ID: 1, main.ID: 0})

	// root: names a library folder by its label.
	if _, err := f.change(t, root.ID, RootChange{Label: ptrTo("Main")}); err != nil {
		t.Fatal(err)
	}
	counted(t, sub, map[int64]int{loras.ID: 2, in.ID: 1, main.ID: 2})

	// collection: names a collection by its name, so a rename counts too.
	underNew := f.view(t, NewView{Name: "Under New", Query: "collection:New"})
	underOld := f.view(t, NewView{Name: "Under Old", Query: "collection:Old"})
	old, err := f.l.AddCollection(t.Context(), "Old")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.l.Collect(t.Context(), old.ID, ids(f.byRel(t, "kept/a.safetensors").ID), true); err != nil {
		t.Fatal(err)
	}
	counted(t, sub, map[int64]int{loras.ID: 2, in.ID: 1, main.ID: 2, underNew.ID: 0, underOld.ID: 1})
	if _, err := f.l.RenameCollection(t.Context(), old.ID, "New"); err != nil {
		t.Fatal(err)
	}
	counted(t, sub, map[int64]int{loras.ID: 2, in.ID: 1, main.ID: 2, underNew.ID: 1, underOld.ID: 0})

	// A row gone behind the library's back is still counted: a read doesn't
	// count again.
	f.exec(t, `DELETE FROM models WHERE rel_path = 'loras/c.safetensors'`)
	views, err := f.l.Views(t.Context())
	if err != nil || views[0].ID != in.ID || *views[0].Count != 1 || *views[1].Count != 2 || *views[2].Count != 2 {
		t.Fatalf("a read counted again: %+v %v", views, err)
	}
}

// The views are counted on their clock: a moment after a change, so
// a burst is counted once; no sooner than countsEvery after the last count,
// so a scan's many writes cost a few; and every countsClock, as a query of
// a time ago (added:<12h) moves with it. In a bubble, so the times are held
// exactly.
func TestViewsAreCountedOnTheirClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t)
		f.add(t, "models")
		for i := range 4 {
			f.file(t, fmt.Sprintf("models/loras/%d.safetensors", i), loraBytes(byte(i+1), 64))
		}
		f.scan(t)
		f.view(t, NewView{Name: "LoRAs", Query: "kind:lora"})
		ctx, cancel := context.WithCancel(t.Context())
		var wg sync.WaitGroup
		defer func() {
			cancel()
			wg.Wait()
		}()
		started := time.Now()
		wg.Go(func() { f.l.CountViews(ctx) })
		synctest.Wait() // counted as it starts
		for len(f.sub.C()) > 0 {
			<-f.sub.C()
		}
		time.Sleep(time.Minute)

		// next is when the next views.counted comes after since, and its count.
		next := func(since time.Time) (time.Duration, int) {
			t.Helper()
			for deadline := time.After(time.Hour); ; {
				select {
				case e := <-f.sub.C():
					if e.Type != "views.counted" {
						continue
					}
					var got struct{ Items []ViewCount }
					json.Unmarshal(e.Data, &got)
					return time.Since(since), *got.Items[0].Count
				case <-deadline:
					t.Fatal("no views.counted within an hour")
				}
			}
		}
		gone := func(i int) {
			f.exec(t, `DELETE FROM models WHERE rel_path = ?`, fmt.Sprintf("loras/%d.safetensors", i))
		}

		burst := time.Now()
		gone(0)
		f.l.countsChanged()
		time.Sleep(countsSoon / 2)
		gone(1)
		f.l.countsChanged()
		if at, n := next(burst); at != countsSoon || n != 2 {
			t.Fatalf("a burst: counted %d after %v, want 2 after %v", n, at, countsSoon)
		}
		last := time.Now()
		gone(2)
		f.l.countsChanged()
		if at, n := next(last); at != countsEvery || n != 1 {
			t.Fatalf("a change after a count: counted %d after %v, want 1 after %v", n, at, countsEvery)
		}
		gone(3) // behind the library's back: only the clock counts it
		if at, n := next(started); at != countsClock+countsSoon || n != 0 {
			t.Fatalf("on the clock: counted %d after %v, want 0 after %v", n, at, countsClock+countsSoon)
		}
	})
}

// The counts of views and collections follow the library as models come
// and go.
func TestCountsFollowTheLibrary(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	f.add(t, "models")
	f.file(t, "models/loras/a.safetensors", loraBytes(1, 64))
	f.file(t, "models/loras/b.safetensors", loraBytes(2, 64))
	f.scan(t)
	v := f.view(t, NewView{Name: "LoRAs", Query: "kind:lora"})
	fav, _ := f.l.Collections(ctx)
	q := "kind:lora"
	f.l.Collect(ctx, fav[0].ID, Selection{Query: &q}, true)
	if *v.Count != 2 || f.collections(t) != "Favourites=2" {
		t.Fatalf("%v %s", *v.Count, f.collections(t))
	}
	f.file(t, "models/loras/c.safetensors", loraBytes(3, 64))
	os.Remove(filepath.Join(f.dir, "models", "loras", "a.safetensors"))
	f.scan(t)
	views, _ := f.l.Views(ctx)
	if *views[0].Count != 3 { // a missing model still matches until it is forgotten
		t.Fatalf("after a scan: %d", *views[0].Count)
	}
	r := f.roots(t)[0]
	f.l.SetHiddenFolders(ctx, []Folder{{Root: r.ID, Path: "loras"}})
	f.scan(t)
	views, _ = f.l.Views(ctx)
	if *views[0].Count != 0 || f.collections(t) != "Favourites=0" {
		t.Fatalf("after hiding them: %d %s", *views[0].Count, f.collections(t))
	}
}

// Collection names are unique ignoring case in any script, not only A to Z,
// which is all the table's own rule folds; renamed to its own name in
// another case, a collection is still itself.
func TestCollectionNamesAreUniqueIgnoringCaseInAnyScript(t *testing.T) {
	f := newFixture(t)
	if _, err := f.l.AddCollection(t.Context(), "Émigré"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.l.AddCollection(t.Context(), "émigré"); err == nil {
		list, _ := f.l.Collections(t.Context())
		var names []string
		for _, c := range list {
			names = append(names, c.Name)
		}
		t.Fatalf("a second collection differing only in case was made: %q", names)
	}
	made, err := f.l.AddCollection(t.Context(), "Ærø")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.l.RenameCollection(t.Context(), made.ID, "ÉMIGRÉ"); apperr.From(err).Field != "name" {
		t.Errorf("renamed to another's name in capitals: %v", err)
	}
	if c, err := f.l.RenameCollection(t.Context(), made.ID, "ærø"); err != nil || c.Name != "ærø" {
		t.Errorf("renamed to its own name in small letters: %+v, %v", c, err)
	}
}
