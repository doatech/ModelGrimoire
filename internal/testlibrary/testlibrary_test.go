package testlibrary

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/layout"
)

func TestASeedMakesTheSameLibrary(t *testing.T) {
	a, err := Make(t.TempDir(), Options{Models: 400, Seed: 7})
	if err != nil {
		t.Fatal(err)
	}
	b, err := Make(t.TempDir(), Options{Models: 400, Seed: 7})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a.Models, b.Models) {
		t.Fatal("one seed made two libraries")
	}
	kinds := map[layout.Kind]int{}
	var shards, dups, hidden, records, twins int
	for _, m := range a.Models {
		kinds[m.Kind]++
		if m.Shards > 1 {
			shards++
		}
		if m.Duplicate {
			dups++
		}
		if m.Hidden {
			hidden++
		}
		if m.Record {
			records++
		}
		if m.Twin {
			twins++
		}
		p := filepath.Join(a.Roots[m.Root].Path, filepath.FromSlash(m.Rel))
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if m.Shards == 1 && fi.Size() != m.Size {
			t.Fatalf("%s is %d bytes, made as %d", m.Rel, fi.Size(), m.Size)
		}
	}
	if len(kinds) < 10 || shards == 0 || dups == 0 || hidden == 0 || records == 0 || twins == 0 || a.Listed() >= len(a.Models) {
		t.Fatalf("kinds %v, %d sets, %d duplicates, %d hidden, %d records, %d fp32 twins", kinds, shards, dups, hidden, records, twins)
	}
}

// TestMakeBudget makes the large library and the larger one, as the budgets
// do: in reasonable time, files taking little room.
func TestMakeBudget(t *testing.T) {
	if testing.Short() || os.Getenv("MG_BUDGETS") == "" || os.Getenv("MG_LARGE") == "" {
		t.Skip("a measurement over a large library; set MG_BUDGETS=1 and MG_LARGE=1")
	}
	for _, n := range []int{20000, 50000} {
		start := time.Now()
		lib, err := Make(t.TempDir(), Options{Models: n, Seed: 1})
		if err != nil {
			t.Fatal(err)
		}
		var size int64
		for _, m := range lib.Models {
			size += m.Size
		}
		t.Logf("made %d models (%d listed, %.1f TB as sizes go) in %v", len(lib.Models), lib.Listed(), float64(size)/(1<<40), time.Since(start).Round(time.Millisecond))
	}
}
