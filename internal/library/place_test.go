package library

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/doatech/modelgrimoire/internal/layout"
)

// rankedFor is a ranking as "label/path: reason; reason", best first.
func rankedFor(t *testing.T, f *fixture, p Placing, last *Folder) []string {
	t.Helper()
	r, err := f.l.Ranker(t.Context(), layout.ComfyUI, true, func(layout.Kind, string) *Folder { return last })
	if err != nil {
		t.Fatal(err)
	}
	label := map[string]string{}
	for _, root := range f.roots(t) {
		label[root.ID] = root.Label
	}
	var out []string
	for _, c := range r.Rank(t.Context(), p) {
		out = append(out, label[c.Folder.Root]+"/"+c.Folder.Path+": "+strings.Join(c.Reasons, "; "))
	}
	return out
}

// Every reason a folder is offered for, in the spec's order, over the query
// fixture library: two of its LoRAs are versions of one Civitai model.
func TestPlacementRanksEveryReasonInOrder(t *testing.T) {
	f, _ := queryLibrary(t)
	roots := f.roots(t)
	main, big := roots[0], roots[1]
	f.exec(t, `INSERT INTO model_details (model_id, meta) SELECT id, '{"modelId":100}' FROM models WHERE rel_path LIKE 'loras/SDXL/moonlit_lake_v%'`)
	lora := Placing{Kind: layout.LoRA, Base: "SDXL", Name: "moonlit_lake_v4.safetensors", Civitai: 100}
	last := &Folder{Root: big.ID, Path: "loras/Krea2"}

	got := rankedFor(t, f, lora, last)
	want := []string{
		"models/loras/SDXL: v3.0 is in this folder; Contains 2 SDXL LoRAs",
		"Big Drive/loras/Krea2: The last SDXL LoRA went here; Contains LoRAs",
		"models/loras: The LoRA folder",
	}
	if !slices.Equal(got[:3], want) {
		t.Fatalf("ranked\n%s\nwant first\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	rest := slices.Clone(got[3:])
	slices.Sort(rest)
	if want := []string{"Big Drive/loras/Illustrious: Contains LoRAs", "models/loras/Pony: Contains LoRAs", "models/loras/sd15: Contains LoRAs"}; !slices.Equal(rest, want) {
		t.Fatalf("the folders holding LoRAs: %q", rest)
	}

	// Where the model was before, by its identity, or by its name for one
	// missing now; ahead of a version's folder.
	got = rankedFor(t, f, Placing{Kind: layout.LoRA, Base: "Pony", Name: "x.safetensors", Identity: `{"url":"https://example.com/C"}`, Civitai: 100}, nil)
	if got[0] != "models/loras/Pony: Where this model was before; Contains 1 Pony LoRA" || got[1] != "models/loras/SDXL: v3.0 is in this folder; Contains LoRAs" {
		t.Fatalf("before: %q", got)
	}
	got = rankedFor(t, f, Placing{Kind: layout.Upscaler, Name: "4X-ULTRASHARP.pth"}, nil)
	if got[0] != "models/upscale_models: Where this model was before; The layout puts upscalers here" {
		t.Fatalf("a missing model by name: %q", got)
	}

	// A folder holding more of the kind and base wins a tie: the layout's base
	// subfolder holding 2 SDXL LoRAs (147) over a version's folder holding 1
	// (146).
	if err := os.MkdirAll(filepath.Join(main.Path, "loras", "SDXL"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `UPDATE models SET base = 'SDXL' WHERE rel_path = 'loras/Illustrious/cafe_portraits.safetensors'`)
	f.exec(t, `INSERT INTO model_details (model_id, meta) SELECT id, '{"modelId":200}' FROM models WHERE rel_path = 'loras/Illustrious/cafe_portraits.safetensors'`)
	got = rankedFor(t, f, Placing{Kind: layout.LoRA, Base: "SDXL", Name: "new.safetensors", Civitai: 200}, nil)
	if got[0] != "models/loras/SDXL: Contains 2 SDXL LoRAs; The layout puts SDXL LoRAs here" || got[1] != "Big Drive/loras/Illustrious: Another version of this model is here; Contains 1 SDXL LoRA" {
		t.Fatalf("more first: %q", got)
	}

	// A remembered folder first, whatever else; for its base, else for every
	// base. Never a folder a move takes the model from.
	if _, err := f.l.SetDestinations(t.Context(), []Destination{
		{Kind: "lora", Base: "sdxl", Folder: Folder{Root: big.ID, Path: "loras/sent"}},
		{Kind: "lora", Base: "", Folder: Folder{Root: main.ID, Path: "loras/any"}},
	}); err != nil {
		t.Fatal(err)
	}
	if got := rankedFor(t, f, lora, nil); got[0] != "Big Drive/loras/sent: You chose this folder for SDXL LoRAs" {
		t.Fatalf("remembered: %q", got)
	}
	if got := rankedFor(t, f, Placing{Kind: layout.LoRA, Base: "Pony", Name: "y.safetensors"}, nil); got[0] != "models/loras/any: You chose this folder for Pony LoRAs" {
		t.Fatalf("remembered for every base: %q", got)
	}
	except := rankedFor(t, f, Placing{Kind: layout.LoRA, Base: "SDXL", Name: "z.safetensors", Civitai: 100, Except: &Folder{Root: main.ID, Path: "loras/SDXL"}}, nil)
	if slices.ContainsFunc(except, func(s string) bool { return strings.HasPrefix(s, "models/loras/SDXL:") }) {
		t.Fatalf("its own folder offered: %q", except)
	}
}

// The folders remembered are kept per kind and base, the base folded, and go
// with their library folder.
func TestRememberedFoldersAreKeptAndForgotten(t *testing.T) {
	f := newFixture(t)
	a, b := f.add(t, "a"), f.add(t, "b")
	kept, err := f.l.SetDestinations(t.Context(), []Destination{
		{Kind: "lora", Base: "sdxl", Folder: Folder{Root: a.ID, Path: "loras/x"}},
		{Kind: "lora", Base: "SDXL 1.0", Folder: Folder{Root: b.ID, Path: "loras/y"}}, // the same base: the last kept
		{Kind: "vae", Base: "", Folder: Folder{Root: a.ID, Path: "vae"}},
	})
	if err != nil || len(kept) != 2 || kept[0].Base != "SDXL" || kept[0].Folder.Path != "loras/y" || kept[1].Kind != "vae" {
		t.Fatalf("kept %+v, %v", kept, err)
	}
	for _, bad := range []Destination{
		{Kind: "nothing", Folder: Folder{Root: a.ID}},
		{Kind: "lora", Folder: Folder{Root: "r00000000"}},
		{Kind: "lora", Folder: Folder{Root: a.ID, Path: "../out"}},
	} {
		if _, err := f.l.SetDestinations(t.Context(), []Destination{bad}); err == nil {
			t.Errorf("kept %+v", bad)
		}
	}
	if err := f.l.RemoveRoot(t.Context(), b.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := f.l.Destinations(t.Context()); len(list) != 1 || list[0].Kind != "vae" {
		t.Fatalf("after removing its library folder: %+v", list)
	}
}

// Models dropped onto a library folder go to its folder for their kind, as
// it is spelled there, or to the library folder itself for a mixed set.
func TestADropOnALibraryFolderGoesToItsKindFolder(t *testing.T) {
	f := newFixture(t)
	root := f.add(t, "models")
	other := f.add(t, "other")
	f.file(t, "models/loras/a.safetensors", loraBytes(1, 64))
	f.file(t, "models/loras/b.safetensors", loraBytes(2, 64))
	f.file(t, "models/vae/ae.safetensors", loraBytes(3, 64))
	if err := os.Mkdir(filepath.Join(f.dir, "other", "Loras"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	f.exec(t, `UPDATE models SET kind = 'vae' WHERE rel_path = 'vae/ae.safetensors'`)
	a, b, ae := f.byRel(t, "loras/a.safetensors"), f.byRel(t, "loras/b.safetensors"), f.byRel(t, "vae/ae.safetensors")
	for _, c := range []struct {
		sel  Selection
		root string
		want Folder
	}{
		{ids(a.ID, b.ID), other.ID, Folder{Root: other.ID, Path: "Loras"}},
		{ids(a.ID), root.ID, Folder{Root: root.ID, Path: "loras"}},
		{Selection{Query: ptr("kind:lora")}, other.ID, Folder{Root: other.ID, Path: "Loras"}},
		{ids(a.ID, ae.ID), other.ID, Folder{Root: other.ID}},
		{Selection{Query: ptr("")}, root.ID, Folder{Root: root.ID}},
	} {
		got, err := f.l.KindFolder(t.Context(), c.sel, c.root, layout.ComfyUI)
		if err != nil || got != c.want {
			t.Errorf("%+v onto %s: %+v, %v", c.sel, c.root, got, err)
		}
	}
	_, err := f.l.KindFolder(t.Context(), ids(99999), root.ID, layout.ComfyUI)
	wantCode(t, err, "invalid")
	_, err = f.l.KindFolder(t.Context(), ids(a.ID), "r00000000", layout.ComfyUI)
	wantCode(t, err, "invalid")
}
