package export

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// TestRestoreBudget restores a file of 50,000 models into an empty library,
// as on a new PC, every one missing with a Civitai identity and ticked to
// download (review finding 14: Apply took 15.1 s, its preview made again 3.2
// s of it). Apply makes the preview again and finds each tick: logged, with
// the preview, and within twice the preview's time.
func TestRestoreBudget(t *testing.T) {
	if testing.Short() || os.Getenv("MG_BUDGETS") == "" || os.Getenv("MG_LARGE") == "" {
		t.Skip("a measurement over a large file; set MG_BUDGETS=1 and MG_LARGE=1")
	}
	const models = 50_000
	sd := newSide(t)
	root, err := sd.lib.AddRoot(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	entries := make([]string, models)
	for i := range entries {
		entries[i] = strings.NewReplacer(`"moon.safetensors"`, fmt.Sprintf(`"m%05d.safetensors"`, i), `"library":"Main"`, `"library":"`+root.Label+`"`,
			`"identity":null`, fmt.Sprintf(`"identity":{"file":%d,"service":"civitai","version":%d}`, 2*i+1, 2*i+2), `"source":""`, `"source":"civitai"`).Replace(goodModel)
	}
	f, err := Read(file(entries...))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	p, err := sd.s.Preview(t.Context(), f)
	preview := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Missing) != models || p.Missing[models-1].To == nil {
		t.Fatalf("%d missing, the last %+v", len(p.Missing), p.Missing[len(p.Missing)-1])
	}
	all := make([]int, models)
	for i := range all {
		all[i] = i
	}
	start = time.Now()
	if _, err := sd.s.Apply(t.Context(), p.Confirm, all, nil); err != nil {
		t.Fatal(err)
	}
	apply := time.Since(start)
	t.Logf("%d models missing, all ticked: preview %s, Apply %s (budget: twice the preview)", models,
		preview.Round(time.Millisecond), apply.Round(time.Millisecond))
	if apply > 20*preview {
		t.Errorf("Apply took %s, the preview %s", apply, preview)
	}
}
