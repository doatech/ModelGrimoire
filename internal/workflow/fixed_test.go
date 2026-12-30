package workflow

import (
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/comfy"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
)

// widgets lists each node's widget values, and the names declared, of a
// fixed workflow.
func widgets(t *testing.T, text string) (map[string]any, []string) {
	t.Helper()
	var doc struct {
		Nodes []struct {
			ID      json.Number `json:"id"`
			Widgets any         `json:"widgets_values"`
		} `json:"nodes"`
		Definitions struct {
			Subgraphs []struct {
				Nodes []struct {
					ID      json.Number `json:"id"`
					Widgets any         `json:"widgets_values"`
				} `json:"nodes"`
			} `json:"subgraphs"`
		} `json:"definitions"`
		Models []struct{ Name string } `json:"models"`
	}
	d := json.NewDecoder(strings.NewReader(text))
	d.UseNumber()
	if err := d.Decode(&doc); err != nil {
		t.Fatal(err)
	}
	out := map[string]any{}
	for _, n := range doc.Nodes {
		out[n.ID.String()] = n.Widgets
	}
	for i, s := range doc.Definitions.Subgraphs {
		for _, n := range s.Nodes {
			out[string(rune('a'+i))+":"+n.ID.String()] = n.Widgets
		}
	}
	var declared []string
	for _, m := range doc.Models {
		declared = append(declared, m.Name)
	}
	return out, declared
}

// A fixed copy names each file here as ComfyUI's loaders list it on this
// PC: its path inside its kind folder, with \ on Windows; a missing one
// stays; a seed keeps every digit.
func TestAFixedCopyNamesTheLocalFiles(t *testing.T) {
	l := newLib(t)
	dir := t.TempDir()
	model(t, dir, "checkpoints/XL/juggernautXL_v9.safetensors", 1)
	model(t, dir, "loras/detail_tweaker_xl.safetensors", 2)
	model(t, dir, "diffusion_models/flux/flux1-dev.safetensors", 3)
	model(t, dir, "vae/FLUX/ae.safetensors", 4)
	if _, err := l.AddRoot(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	l.scan(t)
	s := New(l, nil, nil)
	for _, sep := range []byte{'\\', '/'} {
		f, err := s.fixed(t.Context(), Texts{Workflow: testdata(t, "workflow_ui.json")}, sep)
		if err != nil || f.From != "workflow" {
			t.Fatal(f.From, err)
		}
		w, declared := widgets(t, f.JSON)
		s := string(sep)
		check := func(node string, i int, want any) {
			t.Helper()
			if got := w[node].([]any)[i]; got != want {
				t.Errorf("node %s widget %d: %v, want %v", node, i, got, want)
			}
		}
		check("1", 0, "XL"+s+"juggernautXL_v9.safetensors") // SDXL\ on the PC that saved it
		check("2", 0, "detail_tweaker_xl.safetensors")      // a bypassed node's too
		check("3", 0, "muted_lora.safetensors")             // missing: as it was
		check("5", 0, "sdxl_vae.safetensors")
		check("8", 0, json.Number("156680208700286"))
		check("a:1", 0, "flux"+s+"flux1-dev.safetensors") // in a subgraph
		if declared[0] != "FLUX"+s+"ae.safetensors" || declared[1] != "not_a_link.safetensors" {
			t.Errorf("declared %q", declared)
		}
		if !strings.Contains(f.JSON, `"name": "XL`+strings.ReplaceAll(s, `\`, `\\`)+`juggernautXL_v9.safetensors"`) {
			t.Errorf("the node's declared name isn't fixed:\n%.600s", f.JSON)
		}
	}

	// A prompt read alone gives a fixed prompt; parameters give none.
	f, err := s.fixed(t.Context(), Texts{Prompt: testdata(t, "workflow_api.json")}, '\\')
	if err != nil || f.From != "prompt" || !strings.Contains(f.JSON, `"ckpt_name": "XL\\juggernautXL_v9.safetensors"`) || !strings.Contains(f.JSON, `"unet_name": "flux\\flux1-dev.safetensors"`) {
		t.Fatalf("%s %v\n%.400s", f.From, err, f.JSON)
	}
	var r *Refused
	if _, err := s.Fixed(t.Context(), Texts{Parameters: a1111}); !errors.As(err, &r) {
		t.Errorf("parameters: %v", err)
	}
}

// A model found by a name it had is named as it is now.
func TestAFixedCopyNamesAModelMovedHereAsItIsNow(t *testing.T) {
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
	l.wait(t, func() (jobs.Job, error) {
		return l.Move(t.Context(), library.Selection{IDs: []int64{id}}, library.Dest{Folder: &library.Folder{Root: root.ID, Path: "loras/Krea2"}})
	})
	f, err := New(l, nil, nil).fixed(t.Context(), Texts{Workflow: `{"nodes":[{"id":1,"type":"LoraLoader","mode":0,"widgets_values":["SDXL\\neon_v1.safetensors",1,1]}]}`}, '\\')
	if err != nil {
		t.Fatal(err)
	}
	if w, _ := widgets(t, f.JSON); w["1"].([]any)[0] != `Krea2\neon_glow.safetensors` {
		t.Errorf("named %v", w["1"])
	}
}

func TestASaveNeverReplacesAFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "flow.json")
	if err := os.WriteFile(path, []byte("theirs"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := SaveNew(path, []byte("ours"))
	if err != nil || got != filepath.Join(dir, "flow-2.json") {
		t.Fatalf("%q %v", got, err)
	}
	if b, _ := os.ReadFile(path); string(b) != "theirs" {
		t.Errorf("replaced: %q", b)
	}
	if got, _ := SaveNew(path, []byte("ours again")); got != filepath.Join(dir, "flow-3.json") {
		t.Errorf("third: %q", got)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "flow-2.json")); string(b) != "ours" {
		t.Errorf("second: %q", b)
	}
}

// The review of #104 found these; each failed before its fix.

func TestAFixedCopyWritesEachNameAsTheEntryItWasJoinedTo(t *testing.T) {
	l := newLib(t)
	dir := t.TempDir()
	model(t, dir, "loras/A/style.safetensors", 1)
	model(t, dir, "loras/B/style.safetensors", 2)
	model(t, dir, "checkpoints/X/foo.safetensors", 3)
	model(t, dir, "embeddings/neg/easyneg.safetensors", 4)
	if _, err := l.AddRoot(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	l.scan(t)
	wf := `{"nodes":[
		{"id":1,"type":"LoraLoader","mode":0,"widgets_values":["A\\style.safetensors",1,1]},
		{"id":2,"type":"LoraLoader","mode":0,"widgets_values":["B\\style.safetensors",1,1],"properties":{"models":[{"name":"style.safetensors","directory":"loras","url":"https://example.com/b"}]}},
		{"id":3,"type":"LoraLoader","mode":0,"widgets_values":["foo.safetensors",1,1],"properties":{"models":[{"name":"foo.safetensors","directory":"loras","url":"https://example.com/foo"}]}},
		{"id":4,"type":"SomeNode","mode":0,"widgets_values":["X\\foo.safetensors"]},
		{"id":5,"type":"CLIPTextEncode","mode":0,"widgets_values":["a cat, embedding:easyneg, (embedding:missing_one:1.2)"]},
		{"id":6,"type":"KSampler","mode":0,"widgets_values":[18446744073709551615,"fixed"]}]}`
	f, err := New(l, nil, nil).fixed(t.Context(), Texts{Workflow: wf}, '\\')
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"name": "B\\style.safetensors"`,                      // node 2's declaration is node 2's file
		`"name": "foo.safetensors"`,                           // a missing LoRA's declaration stays
		`"X\\foo.safetensors"`,                                // the checkpoint of the same file name, its own
		`embedding:neg\\easyneg, (embedding:missing_one:1.2)`, // an embedding as ComfyUI finds it
		`18446744073709551615`,                                // a seed keeps every digit
	} {
		if !strings.Contains(f.JSON, want) {
			t.Errorf("no %s in:\n%s", want, f.JSON)
		}
	}
	if strings.Contains(f.JSON, `"name": "A\\style.safetensors"`) {
		t.Errorf("node 2 declares node 1's file:\n%s", f.JSON)
	}
}

// The name written is one ComfyUI lists: a copy in a folder it reads before
// the main folder's.
func TestAFixedCopyNamesTheFileComfyUIReads(t *testing.T) {
	l := newLib(t)
	home := t.TempDir()
	install := filepath.Join(home, "ComfyUI", "models")
	model(t, install, "loras/neon.safetensors", 1)
	mainDir := t.TempDir()
	model(t, mainDir, "loras/SDXL/neon.safetensors", 2)
	main, err := l.AddRoot(t.Context(), mainDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.AddRoot(t.Context(), install); err != nil {
		t.Fatal(err)
	}
	if _, err := l.ChangeRoot(t.Context(), main.ID, library.RootChange{Main: new(true)}); err != nil {
		t.Fatal(err)
	}
	l.scan(t)
	finder := comfy.New(func() comfy.Places { return comfy.Places{Folders: []string{home}} }, slog.New(slog.DiscardHandler))
	f, err := New(l, finder, nil).fixed(t.Context(), Texts{Workflow: `{"nodes":[{"id":1,"type":"LoraLoader","mode":0,"widgets_values":["Pony\\neon.safetensors",1,1]}]}`}, '\\')
	if err != nil {
		t.Fatal(err)
	}
	if w, _ := widgets(t, f.JSON); w["1"].([]any)[0] != "neon.safetensors" {
		t.Errorf("named %v", w["1"])
	}
}

func TestASaveLeavesNoHalfFile(t *testing.T) {
	dir := t.TempDir()
	if _, err := SaveNew(filepath.Join(dir, "flow.json"), []byte("ours")); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != "flow.json" {
		t.Errorf("left %v", entries)
	}
	// A folder that can't be written is the folder's fault, said in our own
	// words: answered as a refusal of the workflow, it reached the page as
	// 400 on "data", with Go's error and our temporary file's path in it.
	_, err := SaveNew(filepath.Join(dir, "gone", "flow.json"), []byte("ours"))
	if e := apperr.From(err); e.Code != CodeWriteFailed || e.Message != "The fixed workflow couldn't be saved in that folder. That folder isn't there any more. Choose another." {
		t.Errorf("a folder gone: %v", err)
	}
	if _, refused := errors.AsType[*Refused](err); refused {
		t.Errorf("a folder gone is answered as the workflow's fault: %v", err)
	}
}
