package workflow

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/comfy"
	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/layout"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/store"
)

// lib is a real library over temporary folders, as the app builds it.
type lib struct {
	*library.Library
	hub  *events.Hub
	dir  string
	db   *store.Store
	jobs *jobs.Runner
}

func newLib(t *testing.T) *lib {
	t.Helper()
	dir := t.TempDir()
	log := slog.New(slog.DiscardHandler)
	db, err := store.Open(t.Context(), filepath.Join(dir, "grimoire.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	hub := events.New("run1")
	runner, err := jobs.New(t.Context(), db, hub, log)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ran := make(chan struct{})
	go func() {
		runner.Run(ctx)
		close(ran)
	}()
	t.Cleanup(func() {
		cancel()
		<-ran
		db.Close()
	})
	return &lib{Library: library.New(db, hub, log, library.Options{Jobs: runner, Cache: filepath.Join(dir, "cache")}), hub: hub, dir: dir, db: db, jobs: runner}
}

// model writes a small safetensors file whose header names a kind, under a
// library folder at rel.
func model(t *testing.T, root, rel string, seed byte) {
	t.Helper()
	header := `{"lora_unet_a.lora_down.weight":{"dtype":"F16","shape":[8,2],"data_offsets":[0,32]}}`
	if !strings.HasPrefix(rel, "loras/") && !strings.HasPrefix(rel, "Lora/") {
		header = `{"model.diffusion_model.a.weight":{"dtype":"F16","shape":[8,2],"data_offsets":[0,32]}}`
	}
	b := binary.LittleEndian.AppendUint64(nil, uint64(len(header)))
	b = append(append(b, header...), make([]byte, 31)...)
	b = append(b, seed)
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// wait waits for job to end.
func (l *lib) wait(t *testing.T, start func() (jobs.Job, error)) {
	t.Helper()
	sub := l.hub.Subscribe(1000)
	defer sub.Close()
	j, err := start()
	if err != nil {
		t.Fatal(err)
	}
	timeout := time.After(30 * time.Second)
	for {
		select {
		case e := <-sub.C():
			var done jobs.Job
			if e.Type == "job.done" && json.Unmarshal(e.Data, &done) == nil && done.ID == j.ID {
				return
			}
		case <-timeout:
			t.Fatal("the job didn't end")
		}
	}
}

func (l *lib) scan(t *testing.T) {
	t.Helper()
	l.wait(t, func() (jobs.Job, error) { return l.Scan(t.Context(), true) })
}

// id is the id of the model at rel in root.
func (l *lib) id(t *testing.T, root library.Root, rel string) int64 {
	t.Helper()
	w, err := l.Models(t.Context(), fmt.Sprintf("root:%q", root.Label), 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range w.Items {
		if m.Folder.Root == root.ID && strings.EqualFold(m.Folder.Path+"/"+m.File, rel) {
			return m.ID
		}
	}
	t.Fatalf("no model at %s", rel)
	return 0
}

// found lists each need as "name: state step places".
func found(ns []Need) []string {
	var out []string
	for _, n := range ns {
		s := fmt.Sprintf("%s: %s %d", n.Name, n.State, n.step)
		for _, p := range n.Here {
			s += " " + p.Root + "/" + p.Path
			if p.Was != "" {
				s += " (was " + p.Was + ")"
			}
		}
		out = append(out, s)
	}
	return out
}

func wantFound(t *testing.T, got []Need, want ...string) {
	t.Helper()
	if g := found(got); !slices.Equal(g, want) {
		t.Fatalf("got:\n  %s\nwant:\n  %s", strings.Join(g, "\n  "), strings.Join(want, "\n  "))
	}
}

func TestEachStepFindsWhatTheOnesBeforeDont(t *testing.T) {
	l := newLib(t)
	mainDir, otherDir := t.TempDir(), t.TempDir()
	model(t, otherDir, "loras/SDXL/neon.safetensors", 1)
	model(t, mainDir, "loras/neon.safetensors", 2)
	model(t, mainDir, "checkpoints/SDXL/juggernaut_v9.safetensors", 3)
	model(t, mainDir, "vae/neon.safetensors", 4)
	model(t, mainDir, "Stable-diffusion/flux_dev.safetensors", 5)
	other, err := l.AddRoot(t.Context(), otherDir)
	if err != nil {
		t.Fatal(err)
	}
	main, err := l.AddRoot(t.Context(), mainDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.ChangeRoot(t.Context(), main.ID, library.RootChange{Main: new(true)}); err != nil {
		t.Fatal(err)
	}
	l.scan(t)
	s := New(l, nil, nil)
	got, err := s.Match(t.Context(), []Entry{
		{Name: `SDXL\neon.safetensors`, Kind: "lora"},           // 2: the path in its kind folder, the other folder's
		{Name: "NEON.safetensors", Kind: "lora"},                // 2: in case, the main folder's
		{Name: "juggernaut_v9.safetensors", Kind: "checkpoint"}, // 4: by its name in its kind's folder
		{Name: "lost/neon.safetensors", Kind: "lora"},           // 4: both, the main folder's first
		{Name: "neon.safetensors", Kind: "vae"},                 // 2: another kind's folder isn't taken
		{Name: "neon.safetensors"},                              // 2: kind unknown: any kind folder
		{Name: "elsewhere/neon.safetensors"},                    // 5: by its name anywhere, all three
		{Name: "flux_dev.safetensors", Kind: "diffusion_model"}, // 2: Forge's Stable-diffusion holds them
		{Name: "juggernaut_v9", Kind: "checkpoint"},             // 4: A1111 names it without its extension
		{Name: "gone.safetensors", Kind: "lora", URL: "https://example.com/gone.safetensors"},
		{Name: "gone.safetensors", Kind: "vae"},
	})
	if err != nil {
		t.Fatal(err)
	}
	m, o := main.ID, other.ID
	wantFound(t, got,
		`SDXL\neon.safetensors: here 2 `+o+"/loras/SDXL/neon.safetensors",
		"NEON.safetensors: here 2 "+m+"/loras/neon.safetensors",
		"juggernaut_v9.safetensors: here 4 "+m+"/checkpoints/SDXL/juggernaut_v9.safetensors",
		"lost/neon.safetensors: here 4 "+m+"/loras/neon.safetensors "+o+"/loras/SDXL/neon.safetensors",
		"neon.safetensors: here 2 "+m+"/vae/neon.safetensors",
		"neon.safetensors: here 2 "+m+"/loras/neon.safetensors "+m+"/vae/neon.safetensors",
		"elsewhere/neon.safetensors: here 5 "+m+"/loras/neon.safetensors "+m+"/vae/neon.safetensors "+o+"/loras/SDXL/neon.safetensors",
		"flux_dev.safetensors: here 2 "+m+"/Stable-diffusion/flux_dev.safetensors",
		"juggernaut_v9: here 4 "+m+"/checkpoints/SDXL/juggernaut_v9.safetensors",
		"gone.safetensors: link 0",
		"gone.safetensors: missing 0",
	)
	if got[9].Host != "example.com" {
		t.Errorf("host %q", got[9].Host)
	}
}

func TestAHashComesFirst(t *testing.T) {
	l := newLib(t)
	dir := t.TempDir()
	model(t, dir, "checkpoints/renamed_by_hand.safetensors", 7)
	model(t, dir, "checkpoints/juggernaut_v9.safetensors", 8)
	root, err := l.AddRoot(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	l.scan(t)
	id := l.id(t, root, "checkpoints/renamed_by_hand.safetensors")
	sum, err := l.HashModel(t.Context(), id, nil)
	if err != nil || len(sum) != 64 {
		t.Fatalf("not hashed: %q %v", sum, err)
	}
	got, err := New(l, nil, nil).Match(t.Context(), []Entry{
		{Name: "juggernaut_v9.safetensors", Kind: "checkpoint", Hash: sum},
		{Name: "juggernaut_v9", Kind: "checkpoint", ShortHash: sum[:10]},
		{Name: "juggernaut_v9", Kind: "checkpoint", ShortHash: "0123456789"}, // A1111's LoRA-style hash starts nothing: the name finds it
	})
	if err != nil {
		t.Fatal(err)
	}
	r := root.ID
	wantFound(t, got,
		"juggernaut_v9.safetensors: here 1 "+r+"/checkpoints/renamed_by_hand.safetensors",
		"juggernaut_v9: here 1 "+r+"/checkpoints/renamed_by_hand.safetensors",
		"juggernaut_v9: here 2 "+r+"/checkpoints/juggernaut_v9.safetensors",
	)
}

// A model renamed or moved here is still found by a workflow made
// before; a file of the same name in another kind's folder isn't taken.
func TestAModelRenamedHereIsFoundByItsFormerName(t *testing.T) {
	l := newLib(t)
	dir := t.TempDir()
	model(t, dir, "loras/SDXL/neon_v1.safetensors", 1)
	model(t, dir, "vae/neon_v1.safetensors", 2)
	root, err := l.AddRoot(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	l.scan(t)
	id := l.id(t, root, "loras/SDXL/neon_v1.safetensors")
	l.wait(t, func() (jobs.Job, error) { return l.Rename(t.Context(), id, "neon_glow.safetensors") })
	l.wait(t, func() (jobs.Job, error) {
		return l.Move(t.Context(), library.Selection{IDs: []int64{id}}, library.Dest{Folder: &library.Folder{Root: root.ID, Path: "loras/Krea2"}})
	})
	r := root.ID
	got, err := New(l, nil, nil).Match(t.Context(), []Entry{
		{Name: `SDXL\neon_v1.safetensors`, Kind: "lora"},
		{Name: `SDXL\neon_glow.safetensors`, Kind: "lora"},
		{Name: `Krea2\neon_glow.safetensors`, Kind: "lora"},
	})
	if err != nil {
		t.Fatal(err)
	}
	wantFound(t, got,
		`SDXL\neon_v1.safetensors: here 3 `+r+"/loras/Krea2/neon_glow.safetensors (was loras/SDXL/neon_v1.safetensors)",
		`SDXL\neon_glow.safetensors: here 3 `+r+"/loras/Krea2/neon_glow.safetensors (was loras/SDXL/neon_glow.safetensors)",
		`Krea2\neon_glow.safetensors: here 2 `+r+"/loras/Krea2/neon_glow.safetensors",
	)
}

func TestAFolderComfyUIDoesntReadIsSaid(t *testing.T) {
	l := newLib(t)
	home := t.TempDir()
	install := filepath.Join(home, "ComfyUI", "models")
	model(t, install, "loras/a.safetensors", 1)
	if err := os.WriteFile(filepath.Join(home, "ComfyUI", "main.py"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	mine := t.TempDir()
	model(t, mine, "loras/b.safetensors", 2)
	for _, d := range []string{install, mine} {
		if _, err := l.AddRoot(t.Context(), d); err != nil {
			t.Fatal(err)
		}
	}
	l.scan(t)
	finder := comfy.New(func() comfy.Places { return comfy.Places{Folders: []string{home}} }, slog.New(slog.DiscardHandler))
	got, err := New(l, finder, nil).Match(t.Context(), []Entry{{Name: "a.safetensors", Kind: "lora"}, {Name: "b.safetensors", Kind: "lora"}})
	if err != nil {
		t.Fatal(err)
	}
	if !got[0].Here[0].Reads || got[1].Here[0].Reads {
		t.Fatalf("reads: %+v %+v", got[0].Here, got[1].Here)
	}
}

func TestNeedsListsTheNodesThatAreOffLast(t *testing.T) {
	l := newLib(t)
	dir := t.TempDir()
	model(t, dir, "loras/detail_tweaker_xl.safetensors", 1)
	if _, err := l.AddRoot(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	l.scan(t)
	got, err := New(l, nil, nil).Needs(t.Context(), Texts{Workflow: testdata(t, "workflow_ui.json")})
	if err != nil || got.From != "workflow" || !got.Fixed {
		t.Fatal(got.From, got.Fixed, err)
	}
	var states []string
	seenOff := false
	for _, n := range got.Items {
		if seenOff && !n.Off {
			t.Fatalf("%s is on, after one that is off", n.Name)
		}
		seenOff = seenOff || n.Off
		states = append(states, n.State)
		if n.Name == "detail_tweaker_xl.safetensors" && (n.State != "here" || !n.Off) {
			t.Errorf("the bypassed LoRA: %+v", n)
		}
	}
	if !slices.Contains(states, "link") || !slices.Contains(states, "missing") {
		t.Errorf("states %q", states)
	}
	if p, _ := New(l, nil, nil).Needs(t.Context(), Texts{Parameters: a1111}); p.Fixed {
		t.Error("parameters give a fixed copy")
	}
}

// The review of #102 found these; each failed before its fix.

// A1111 names a model by its stem, with no folder: one renamed here is found
// by the name it had too.
func TestAPictureFromA1111FindsAModelRenamedHere(t *testing.T) {
	l := newLib(t)
	dir := t.TempDir()
	model(t, dir, "loras/SDXL/neon_v1.safetensors", 1)
	root, err := l.AddRoot(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	l.scan(t)
	id := l.id(t, root, "loras/SDXL/neon_v1.safetensors")
	l.wait(t, func() (jobs.Job, error) { return l.Rename(t.Context(), id, "neon_glow.safetensors") })
	got, err := New(l, nil, nil).Needs(t.Context(), Texts{Parameters: "a cat <lora:neon_v1:0.8>\nSteps: 20, Sampler: Euler"})
	if err != nil {
		t.Fatal(err)
	}
	wantFound(t, got.Items, "neon_v1: here 3 "+root.ID+"/loras/SDXL/neon_glow.safetensors (was loras/SDXL/neon_v1.safetensors)")
}

// A file name many models share never hides the one at the path named.
func TestManyModelsOfOneFileNameHideNone(t *testing.T) {
	l := newLib(t)
	dir := t.TempDir()
	for i := range 60 {
		model(t, dir, fmt.Sprintf("checkpoints/x%02d/model.safetensors", i), byte(i))
	}
	root, err := l.AddRoot(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	l.scan(t)
	model(t, dir, "loras/model.safetensors", 99)
	l.scan(t)
	got, err := New(l, nil, nil).Match(t.Context(), []Entry{{Name: "model.safetensors", Kind: "lora"}, {Name: "model.safetensors", Kind: "lora"}})
	if err != nil {
		t.Fatal(err)
	}
	wantFound(t, got, "model.safetensors: here 2 "+root.ID+"/loras/model.safetensors", "model.safetensors: here 2 "+root.ID+"/loras/model.safetensors")
}

// mustRoot is l's first library folder.
func mustRoot(t *testing.T, l *lib) library.Root {
	t.Helper()
	roots, err := l.Roots(t.Context())
	if err != nil || len(roots) == 0 {
		t.Fatalf("roots %v %v", roots, err)
	}
	return roots[0]
}

// fakeLib answers a library folder and the models found, whatever is asked;
// named, when set, runs as the models are looked up.
type fakeLib struct {
	roots []library.Root
	found []library.Named
	named func(ctx context.Context)
}

func (f fakeLib) Roots(context.Context) ([]library.Root, error) { return f.roots, nil }

func (f fakeLib) ModelsNamed(ctx context.Context, _ library.Lookup) ([]library.Named, error) {
	if f.named != nil {
		f.named(ctx)
	}
	return f.found, nil
}

// Matching every name in the output folders runs in the disk lane: a stop
// stops it between entries, not after them all (review finding 2).
func TestAStoppedMatchStopsBetweenEntries(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	lib := fakeLib{roots: []library.Root{{ID: "r1", Main: true}}, named: func(context.Context) { cancel() },
		found: []library.Named{{ID: 1, Root: "r1", Rel: "loras/a.safetensors"}}}
	got, err := New(lib, nil, nil).Match(ctx, []Entry{{Name: "a.safetensors", Kind: "lora"}, {Name: "b.safetensors"}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("a stopped match answered %v, %v", found(got), err)
	}
}

// eachStep is matching as the spec says it, every step over every model
// found: what the index must find, faster.
func eachStep(e Entry, found []library.Named) ([]library.Named, int) {
	stem := !IsModelName(Base(e.Name))
	same := func(a, b string) bool {
		if stem {
			a = strings.TrimSuffix(a, path.Ext(a))
		}
		return Key(a) == Key(b)
	}
	inKind := func(rel string) bool {
		k, ok := folderKind(rel)
		return ok && (e.Kind == "" || fits(e.Kind, k))
	}
	steps := []func(n library.Named) bool{
		func(n library.Named) bool {
			return n.WasRoot == "" && n.SHA256 != "" &&
				((e.Hash != "" && n.SHA256 == e.Hash) || (e.ShortHash != "" && strings.HasPrefix(n.SHA256, e.ShortHash)))
		},
		func(n library.Named) bool { return n.WasRoot == "" && inKind(n.Rel) && same(inner(n.Rel), e.Name) },
		func(n library.Named) bool {
			if n.WasRoot == "" || !inKind(n.WasRel) {
				return false
			}
			if !strings.ContainsAny(e.Name, `/\`) {
				return same(path.Base(n.WasRel), e.Name)
			}
			return same(inner(n.WasRel), e.Name)
		},
		func(n library.Named) bool {
			return n.WasRoot == "" && e.Kind != "" && inKind(n.Rel) && same(path.Base(n.Rel), Base(e.Name))
		},
		func(n library.Named) bool {
			return n.WasRoot == "" && e.Kind == "" && same(path.Base(n.Rel), Base(e.Name))
		},
	}
	for i, ok := range steps {
		var hits []library.Named
		for _, n := range found {
			if ok(n) && !slices.ContainsFunc(hits, func(h library.Named) bool { return h.ID == n.ID }) {
				hits = append(hits, n)
			}
		}
		if len(hits) > 0 {
			return hits, i + 1
		}
	}
	return nil, 0
}

// The index finds what every step over every model finds, in the same
// order, over names that differ in case, separator, folder, extension and
// dots, models found by a name they had, and hashes long and short.
func TestTheIndexFindsWhatEveryStepDoes(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 37))
	pick := func(xs ...string) string { return xs[r.IntN(len(xs))] }
	shas := []string{"", strings.Repeat("ab", 32), "abababababcd" + strings.Repeat("0", 52), strings.Repeat("0f", 32)}
	file := func() string {
		return pick("neon", "NEON", "neon.v2", "juggernaut_v9", "a.b", `x\y`, "") + pick(".safetensors", ".ckpt", ".SAFETENSORS", ".bin", "")
	}
	rel := func() string { // a file's path: its name is never empty
		f := file()
		for f == "" {
			f = file()
		}
		return pick("loras", "Lora", "checkpoints", "Stable-diffusion", "vae", "misc", "diffusion_models") + pick("", "/SDXL", "/a/b") + "/" + f
	}
	var found []library.Named
	for range 400 {
		n := library.Named{ID: int64(r.IntN(150)), Root: pick("r1", "r2"), Rel: rel(), SHA256: pick(shas...)}
		if r.IntN(4) == 0 {
			n.WasRoot, n.WasRel = n.Root, rel()
		}
		found = append(found, n)
	}
	ix := newIndex(found)
	steps := map[int]int{} // how many each step found
	for range 1000 {
		e := Entry{Name: pick("", "SDXL/", `SDXL\`, "a/b/", `loras\SDXL\`) + file(), Kind: layout.Kind(pick("", "lora", "checkpoint", "vae", "diffusion_model"))}
		if r.IntN(5) == 0 {
			e.Hash = pick(shas[1:]...)
		}
		if r.IntN(5) == 0 {
			e.ShortHash = pick("abababababab"[:10], "abababab", "0f0f0f0f0f", "0123456789")
		}
		got, gotStep := match(e, ix)
		steps[gotStep]++
		want, wantStep := eachStep(e, found)
		if gotStep != wantStep || !slices.Equal(got, want) {
			t.Fatalf("%+v: step %d %v, want step %d %v", e, gotStep, got, wantStep, want)
		}
	}
	for step := range 6 {
		if steps[step] == 0 {
			t.Errorf("no name was found at step %d: %v", step, steps)
		}
	}
}
