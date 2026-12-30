package workflow

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func testdata(t testing.TB, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// lines lists entries as "name | kind | node input | off | folder url hash".
func lines(es []Entry) []string {
	var out []string
	for _, e := range es {
		s := fmt.Sprintf("%s | %s | %s %s", e.Name, e.Kind, e.Node, e.Input)
		if e.Off {
			s += " | off"
		}
		if e.Directory != "" || e.URL != "" || e.Hash != "" || e.ShortHash != "" {
			s += " | " + strings.TrimSpace(strings.Join([]string{e.Directory, e.URL, e.Hash, e.ShortHash}, " "))
		}
		out = append(out, s)
	}
	return out
}

func want(t *testing.T, got []Entry, want ...string) {
	t.Helper()
	if g := lines(got); !slices.Equal(g, want) {
		t.Fatalf("got:\n  %s\nwant:\n  %s", strings.Join(g, "\n  "), strings.Join(want, "\n  "))
	}
}

// What the UI workflow in testdata names, in order.
var uiNeeds = []string{
	`SDXL\juggernautXL_v9.safetensors | checkpoint | 1 ckpt_name | checkpoints https://civitai.com/api/download/models/456194 33e58e86686f6b386c526682b5da9228ead4f91d994abd4b053442dc5b42719e`,
	"detail_tweaker_xl.safetensors | lora | 2 lora_name | off",
	"muted_lora.safetensors | lora | 3 lora_name | off",
	"EasyNegative | embedding | 4 ",
	`SDXL\fancy.pt | embedding | 4 `,
	"sdxl_vae.safetensors | vae | 5 vae_name",
	"custom_thing-Q8_0.gguf |  | 9 model",
	"flux1-dev.safetensors | diffusion_model | a1b2c3d4-0000-4000-8000-0000000000aa:1 unet_name | diffusion_models https://huggingface.co/black-forest-labs/FLUX.1-dev/resolve/main/flux1-dev.safetensors",
	"clip_l.safetensors | text_encoder | a1b2c3d4-0000-4000-8000-0000000000bb:1 clip_name1",
	"t5xxl_fp16.safetensors | text_encoder | a1b2c3d4-0000-4000-8000-0000000000bb:1 clip_name2",
	"control_canny.safetensors | controlnet | a1b2c3d4-0000-4000-8000-0000000000cc:1 control_net_name | off",
	"4x_ultrasharp.pth | upscaler | a1b2c3d4-0000-4000-8000-0000000000dd:1 model_name | off",
	"ae.safetensors | vae |   | vae https://huggingface.co/black-forest-labs/FLUX.1-dev/resolve/main/ae.safetensors",
	"not_a_link.safetensors | lora |   | loras",
}

// What the API prompt in testdata names: what ran, nothing off.
var apiUsed = []string{
	`SDXL\juggernautXL_v9.safetensors | checkpoint | 1 ckpt_name`,
	"EasyNegative | embedding | 4 text",
	`SDXL\fancy.pt | embedding | 4 text`,
	"sdxl_vae.safetensors | vae | 5 vae_name",
	"flux1-dev.safetensors | diffusion_model | 6:1 unet_name",
	"clip_l.safetensors | text_encoder | 6:2:1 clip_name1",
	"t5xxl_fp16.safetensors | text_encoder | 6:2:1 clip_name2",
	"custom_thing-Q8_0.gguf |  | 9 model",
}

func TestAWorkflowNamesItsModelsSubgraphsAndDeclarations(t *testing.T) {
	got, err := ReadWorkflow([]byte(testdata(t, "workflow_ui.json")))
	if err != nil {
		t.Fatal(err)
	}
	// A VAE named in a node that's on and in a bypassed subgraph is on.
	want(t, got, uiNeeds...)
}

func TestAPromptNamesWhatRan(t *testing.T) {
	got, err := ReadPrompt([]byte(testdata(t, "workflow_api.json")))
	if err != nil {
		t.Fatal(err)
	}
	want(t, got, apiUsed...)
}

// What a workflow needs lists the bypassed LoRA as off; what the
// picture used, from its prompt, doesn't name it, and without a prompt the
// nodes that are off are left out.
func TestNeedsAndUsedDifferAsD45Says(t *testing.T) {
	both := Texts{Workflow: testdata(t, "workflow_ui.json"), Prompt: testdata(t, "workflow_api.json")}
	needs, err := Needs(both)
	if err != nil || needs.From != "workflow" {
		t.Fatal(needs.From, err)
	}
	want(t, needs.Entries, uiNeeds...)
	used, err := Used(both)
	if err != nil || used.From != "prompt" {
		t.Fatal(used.From, err)
	}
	want(t, used.Entries, apiUsed...)

	used, err = Used(Texts{Workflow: both.Workflow})
	if err != nil || used.From != "workflow" {
		t.Fatal(used.From, err)
	}
	for _, e := range used.Entries {
		if e.Off || strings.Contains(e.Name, "detail_tweaker") {
			t.Errorf("used an entry that is off: %+v", e)
		}
	}
	// Four entries are off, and two the workflow declares no node names.
	if len(used.Entries) != len(uiNeeds)-6 {
		t.Errorf("used %d entries, want %d", len(used.Entries), len(uiNeeds)-6)
	}

	// A prompt that can't be read gives way to the workflow.
	if used, err := Used(Texts{Prompt: "{", Workflow: both.Workflow}); err != nil || used.From != "workflow" {
		t.Errorf("%s %v", used.From, err)
	}
	if _, err := Needs(Texts{}); err == nil {
		t.Error("nothing to read was read")
	}
}

const a1111 = "masterpiece, a cat <lora:SDXL/neon_glow:0.8> <lora:add_detail:1>\n" +
	"Negative prompt: lowres <lora:neg_only:1>\n" +
	`Steps: 20, Sampler: DPM++ 2M, CFG scale: 7, Seed: 1, Size: 1024x1024, Model hash: 6CE0161689, Model: juggernautXL_v9, ` +
	`Lora hashes: "neon_glow: 7c6bad76eb54, add_detail: 0123456789ab", TI hashes: "EasyNegative: c74b4e810b03", Version: f2.0.1v1.10.1`

var a1111Names = []string{
	"juggernautXL_v9 | checkpoint |  Model | 6ce0161689",
	"SDXL/neon_glow | lora |  prompt",
	"add_detail | lora |  prompt",
	"EasyNegative | embedding |  TI hashes",
}

func TestParametersNameTheCheckpointLoRAsAndEmbeddings(t *testing.T) {
	want(t, ReadParameters(a1111), a1111Names...)
	// Only a hash, a tag alone, and nothing at all.
	want(t, ReadParameters("a dog <lora:solo>\nSteps: 4, Model hash: 0123456789"), "0123456789 | checkpoint |  Model | 0123456789", "solo | lora |  prompt")
	want(t, ReadParameters("just a caption"))
}

func TestPicturesFromComfyUICarryTheirWorkflowAndPrompt(t *testing.T) {
	wf, pr := testdata(t, "workflow_ui.json"), testdata(t, "workflow_api.json")
	for name, data := range map[string][]byte{
		"PNG tEXt":           pngWith(t, tEXt("prompt", pr), tEXt("workflow", wf)),
		"PNG iTXt":           pngWith(t, iTXt("prompt", pr, false), iTXt("workflow", wf, true)),
		"WebP":               webpWith(comfyEXIF(pr, wf), false),
		"WebP with its Exif": webpWith(comfyEXIF(pr, wf), true),
		"JPEG":               jpegWith(t, comfyEXIF(pr, "")),
	} {
		t.Run(name, func(t *testing.T) {
			got, err := ReadData(data)
			if err != nil {
				t.Fatal(err)
			}
			if got.Prompt != pr {
				t.Errorf("prompt: %.40q", got.Prompt)
			}
			if name != "JPEG" && got.Workflow != wf {
				t.Errorf("workflow: %.40q", got.Workflow)
			}
			used, err := Used(got)
			if err != nil {
				t.Fatal(err)
			}
			want(t, used.Entries, apiUsed...)
		})
	}
}

func TestPicturesFromA1111AndForgeCarryTheirParameters(t *testing.T) {
	for name, data := range map[string][]byte{
		"A1111 PNG":  pngWith(t, tEXt("parameters", a1111)),
		"Forge JPEG": jpegWith(t, a1111EXIF(a1111)),
		"Forge WebP": webpWith(a1111EXIF(a1111), true),
		"UTF-8 iTXt": pngWith(t, iTXt("parameters", a1111+" ünïcödé", false)),
	} {
		t.Run(name, func(t *testing.T) {
			got, err := ReadData(data)
			if err != nil {
				t.Fatal(err)
			}
			needs, err := Needs(got)
			if err != nil || needs.From != "parameters" {
				t.Fatal(needs.From, err)
			}
			want(t, needs.Entries, a1111Names...)
		})
	}
}

func TestAJSONIsAWorkflowOrAPrompt(t *testing.T) {
	if got, err := ReadData([]byte(testdata(t, "workflow_ui.json"))); err != nil || got.Workflow == "" {
		t.Errorf("workflow: %v", err)
	}
	if got, err := ReadData([]byte("\xef\xbb\xbf" + testdata(t, "workflow_api.json"))); err != nil || got.Prompt == "" {
		t.Errorf("prompt: %v", err)
	}
	for _, data := range []string{`{"a": 1}`, `{`, "GIF89a", ""} {
		var r *Refused
		if _, err := ReadData([]byte(data)); !errors.As(err, &r) {
			t.Errorf("%q: %v", data, err)
		}
	}
}

// nodes makes n plain nodes.
func nodes(n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = map[string]any{"id": i + 1, "type": "Note", "mode": 0}
	}
	return out
}

func TestAWorkflowOverACapIsRefusedSayingWhich(t *testing.T) {
	sub := func(id string, ns []any) map[string]any { return map[string]any{"id": id, "nodes": ns} }
	chain := func(n int) []any {
		var subs []any
		for i := range n {
			var ns []any
			if i+1 < n {
				ns = []any{map[string]any{"id": 1, "type": fmt.Sprintf("s%d", i+1)}}
			}
			subs = append(subs, sub(fmt.Sprintf("s%d", i), ns))
		}
		return subs
	}
	many := make([]any, MaxSubgraphs+1)
	for i := range many {
		many[i] = sub(fmt.Sprintf("s%d", i), nil)
	}
	for name, c := range map[string]struct {
		doc  map[string]any
		says string
	}{
		"nodes":        {map[string]any{"nodes": nodes(MaxNodes + 1)}, "more than 10,000 nodes"},
		"subgraphs":    {map[string]any{"nodes": nodes(1), "definitions": map[string]any{"subgraphs": many}}, "more than 100 subgraphs"},
		"nested":       {map[string]any{"nodes": []any{map[string]any{"id": 1, "type": "s0"}}, "definitions": map[string]any{"subgraphs": chain(MaxNesting + 1)}}, "nested more than 16 levels deep"},
		"itself":       {map[string]any{"nodes": nodes(1), "definitions": map[string]any{"subgraphs": []any{sub("a", []any{map[string]any{"id": 1, "type": "a"}})}}}, "contains itself"},
		"in subgraphs": {map[string]any{"nodes": nodes(MaxNodes / 2), "definitions": map[string]any{"subgraphs": []any{sub("a", nodes(MaxNodes/2+1))}}}, "more than 10,000 nodes"},
	} {
		t.Run(name, func(t *testing.T) {
			b, _ := json.Marshal(c.doc)
			_, err := ReadWorkflow(b)
			var r *Refused
			if !errors.As(err, &r) || !strings.Contains(r.Why, c.says) {
				t.Fatalf("%v, want %q", err, c.says)
			}
		})
	}
	// At the caps, it is read.
	b, _ := json.Marshal(map[string]any{"nodes": []any{map[string]any{"id": 1, "type": "s0"}}, "definitions": map[string]any{"subgraphs": chain(MaxNesting)}})
	if _, err := ReadWorkflow(b); err != nil {
		t.Errorf("16 deep: %v", err)
	}
	pr := map[string]any{}
	for i := range MaxNodes + 1 {
		pr[fmt.Sprint(i)] = map[string]any{"class_type": "Note", "inputs": map[string]any{}}
	}
	b, _ = json.Marshal(pr)
	if _, err := ReadPrompt(b); err == nil || !strings.Contains(err.Error(), "10,000") {
		t.Errorf("prompt: %v", err)
	}
}

func TestTextOver8MiBIsRefused(t *testing.T) {
	big := strings.Repeat("x", MaxText+1)
	for name, data := range map[string][]byte{
		"PNG tEXt":                         pngWith(t, tEXt("workflow", big)),
		"PNG tEXt, its keyword read first": pngWith(t, tEXt("workflow", big+strings.Repeat("y", 8192))),
		"PNG iTXt":                         pngWith(t, iTXt("prompt", big, true)),
		"WebP":                             webpWith(comfyEXIF(big, ""), false),
		"a dropped file":                   []byte(big),
	} {
		t.Run(name, func(t *testing.T) {
			var r *Refused
			var err error
			if name == "a dropped file" {
				_, err = ReadData(data)
			} else {
				_, err = ReadPicture(bytes.NewReader(data))
			}
			if !errors.As(err, &r) || !strings.Contains(r.Why, "8 MiB") {
				t.Fatalf("%v", err)
			}
		})
	}
	// Another chunk of that size is passed over.
	if _, err := ReadPicture(bytes.NewReader(pngWith(t, tEXt("Comment", big), tEXt("prompt", "{}")))); err != nil {
		t.Errorf("another chunk: %v", err)
	}
}

// A cut or broken picture gives what was read before the break.
func TestABrokenPictureGivesWhatItCan(t *testing.T) {
	data := pngWith(t, tEXt("parameters", a1111))
	for n := range len(data) {
		if _, err := ReadPicture(bytes.NewReader(data[:n])); err != nil {
			var r *Refused
			if !errors.As(err, &r) {
				t.Fatalf("cut at %d: %v", n, err)
			}
		}
	}
}

func FuzzReadData(f *testing.F) {
	wf, pr := testdata(f, "workflow_ui.json"), testdata(f, "workflow_api.json")
	f.Add(pngWith(f, tEXt("prompt", pr), iTXt("workflow", wf, true)))
	f.Add(webpWith(comfyEXIF(pr, wf), true))
	f.Add(jpegWith(f, a1111EXIF(a1111)))
	f.Add([]byte(wf))
	f.Fuzz(func(t *testing.T, b []byte) {
		got, err := ReadData(b)
		if err != nil {
			return
		}
		Needs(got)
		Used(got)
	})
}

func FuzzReadWorkflow(f *testing.F) {
	f.Add([]byte(testdata(f, "workflow_ui.json")))
	f.Add([]byte(`{"nodes":[{"id":1,"type":"a","mode":4}],"definitions":{"subgraphs":[{"id":"a","nodes":[{"type":"a"}]}]}}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		es, err := ReadWorkflow(b)
		if err != nil {
			return
		}
		for _, e := range es {
			if e.Name == "" || len(e.Name) > maxName {
				t.Fatalf("entry %+v", e)
			}
		}
	})
}

func FuzzReadPrompt(f *testing.F) {
	f.Add([]byte(testdata(f, "workflow_api.json")))
	f.Fuzz(func(t *testing.T, b []byte) {
		ReadPrompt(b)
	})
}

func FuzzReadParameters(f *testing.F) {
	f.Add(a1111)
	f.Add(`Steps: 1, Lora hashes: "a: b, c`)
	f.Fuzz(func(t *testing.T, s string) {
		for _, e := range ReadParameters(s) {
			if e.Name == "" {
				t.Fatalf("entry %+v", e)
			}
		}
	})
}

func FuzzReadEXIF(f *testing.F) {
	f.Add(comfyEXIF(`{"1":{}}`, `{"nodes":[]}`))
	f.Add(a1111EXIF(a1111))
	f.Fuzz(func(t *testing.T, b []byte) {
		readEXIF(b)
	})
}

// The review of #101 found these; each failed before its fix.

func TestAModelTheWorkflowDeclaresIsUsedOnlyWhereANodeThatIsOnNamesIt(t *testing.T) {
	wf := `{"nodes":[{"id":1,"type":"CheckpointLoaderSimple","mode":0,"widgets_values":["base.safetensors"]},
		{"id":2,"type":"LoraLoader","mode":4,"widgets_values":["bypassed.safetensors",1,1]}],
		"models":[{"name":"base.safetensors","directory":"checkpoints"},
		{"name":"bypassed.safetensors","directory":"loras","url":"https://example.com/b"},
		{"name":"unused.safetensors","directory":"loras"}]}`
	needs, err := Needs(Texts{Workflow: wf})
	if err != nil {
		t.Fatal(err)
	}
	want(t, needs.Entries,
		"base.safetensors | checkpoint | 1 ckpt_name | checkpoints",
		"bypassed.safetensors | lora | 2 lora_name | off | loras https://example.com/b",
		"unused.safetensors | lora |   | loras",
	)
	used, err := Used(Texts{Workflow: wf})
	if err != nil {
		t.Fatal(err)
	}
	want(t, used.Entries, "base.safetensors | checkpoint | 1 ckpt_name | checkpoints")
}

func TestATextEndingInAModelExtensionIsText(t *testing.T) {
	wf := `{"nodes":[{"id":7,"type":"CLIPTextEncode","mode":0,"widgets_values":["lowres, bad hands, embedding:easynegative.safetensors"]}]}`
	got, err := ReadWorkflow([]byte(wf))
	if err != nil {
		t.Fatal(err)
	}
	want(t, got, "easynegative.safetensors | embedding | 7 ")
	got, err = ReadPrompt([]byte(`{"7":{"class_type":"CLIPTextEncode","inputs":{"text":"lowres, bad hands, embedding:easynegative.pt"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	want(t, got, "easynegative.pt | embedding | 7 text")
}

func TestFilesAlikeInNameOfOtherKindsAreTwo(t *testing.T) {
	got, err := ReadWorkflow([]byte(`{"nodes":[
		{"id":1,"type":"ControlNetLoader","mode":0,"widgets_values":["diffusion_pytorch_model.safetensors"]},
		{"id":2,"type":"VAELoader","mode":0,"widgets_values":["diffusion_pytorch_model.safetensors"]},
		{"id":3,"type":"CheckpointLoaderSimple","mode":0,"widgets_values":["SD15\\model.safetensors"]},
		{"id":4,"type":"CLIPVisionLoader","mode":0,"widgets_values":[],"properties":{"models":[{"name":"model.safetensors","directory":"clip_vision","url":"https://huggingface.co/x/model.safetensors"}]}},
		{"id":5,"type":"SomeNode","mode":0,"widgets_values":["diffusion_pytorch_model.safetensors"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	want(t, got,
		"diffusion_pytorch_model.safetensors | controlnet | 1 control_net_name",
		"diffusion_pytorch_model.safetensors | vae | 2 vae_name",
		`SD15\model.safetensors | checkpoint | 3 ckpt_name`,
		"model.safetensors | clip_vision | 4  | clip_vision https://huggingface.co/x/model.safetensors",
	)
}

func TestTwoLoRATagsOfOneFileNameInTwoFoldersAreTwo(t *testing.T) {
	want(t, ReadParameters("a <lora:SDXL/style:1> <lora:SD15/style:0.5>\nSteps: 20, Lora hashes: \"style: 0123456789ab\""),
		"SDXL/style | lora |  prompt",
		"SD15/style | lora |  prompt",
	)
}

func TestAPromptIsReadInTheSameOrderEveryTime(t *testing.T) {
	pr := `{"9":{"class_type":"A","inputs":{"m":"same.safetensors"}},"10":{"class_type":"A","inputs":{"m":"same.safetensors"}},
		"6:1":{"class_type":"A","inputs":{"m":"same.safetensors"}},"20":{"class_type":"A","inputs":{"m":"same.safetensors"}},
		"3:2":{"class_type":"A","inputs":{"m":"other.safetensors"}}}`
	for range 50 {
		got, err := ReadPrompt([]byte(pr))
		if err != nil {
			t.Fatal(err)
		}
		want(t, got, "other.safetensors |  | 3:2 m", "same.safetensors |  | 6:1 m")
	}
	ids := []string{"10", "9", "6:1", "6:2:1", "6:10", "x", "3:2", "20"}
	slices.SortFunc(ids, naturally)
	if got := strings.Join(ids, " "); got != "3:2 6:1 6:2:1 6:10 9 10 20 x" {
		t.Errorf("order %s", got)
	}
}

func TestANodeNamingTooManyFilesIsRefused(t *testing.T) {
	names := make([]string, maxEntries+1)
	for i := range names {
		names[i] = fmt.Sprintf("%d.pt", i)
	}
	b, _ := json.Marshal(map[string]any{"nodes": []any{map[string]any{"id": 1, "type": "X", "widgets_values": names}}})
	var r *Refused
	if _, err := ReadWorkflow(b); !errors.As(err, &r) || !strings.Contains(r.Why, "more than 10,000 files") {
		t.Fatalf("%v", err)
	}
}

func TestManyCompressedChunksAreNotEachInflated(t *testing.T) {
	zeros := strings.Repeat("\x00", 1<<20)
	chunks := [][]byte{iTXt("workflow", `{"nodes":[]}`, true)}
	for range 64 {
		chunks = append(chunks, iTXt("workflow", zeros, true))
	}
	got, err := ReadData(pngWith(t, chunks...))
	if err != nil || got.Workflow != `{"nodes":[]}` {
		t.Fatalf("%.20q %v", got.Workflow, err)
	}
	data := pngWith(t, chunks...)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	ReadData(data)
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; n > 32<<20 {
		t.Errorf("reading took %d MiB: the later chunks were inflated", n>>20)
	}
}

// A broken compressed chunk counts as its name's first: the next of its
// name isn't inflated (the milestone's review: 509 of them made 10 GiB).
func TestBrokenCompressedChunksAreNotEachInflated(t *testing.T) {
	zeros := strings.Repeat("\x00", 1<<20)
	broken := iTXt("prompt", zeros, true)
	broken[len(broken)-5] ^= 0xff // the Adler-32 of its stream, before the CRC
	var chunks [][]byte
	for range 64 {
		chunks = append(chunks, broken)
	}
	data := pngWith(t, chunks...)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	ReadData(data)
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; n > 32<<20 {
		t.Errorf("reading took %d MiB: each broken chunk was inflated", n>>20)
	}
}

// A workflow declares at most as many models as it may name files, and each
// is looked up by its file name's index: the work is bounded, not only what
// is kept. Past the 10,000 files kept, every further declaration still
// looked through all of them, so 8 MiB of declarations held the reader, and
// the disk lane when a picture carried them, for three minutes; this
// megabyte of them took 20 s.
func TestManyDeclaredModelsAreRefusedWithoutLookingThroughThemAll(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"nodes":[],"models":[`)
	for i := 0; b.Len() < 1<<20; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"name":"%x"}`, i)
	}
	b.WriteString(`]}`)
	began := time.Now()
	var r *Refused
	if _, err := ReadWorkflow([]byte(b.String())); !errors.As(err, &r) || r.Why != "The file declares more than 10,000 models." {
		t.Fatalf("%v", err)
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("reading it took %v", took)
	}
}

// A declaration still finds the file a node names by its file name in
// another folder, the first such entry of a kind alike: the index answers
// as the look through every entry did.
func TestADeclarationFindsItsFileByNameInAnotherFolder(t *testing.T) {
	doc := `{"nodes":[
		{"id":1,"type":"CheckpointLoaderSimple","widgets_values":["SDXL/moon.safetensors"]},
		{"id":2,"type":"LoraLoader","widgets_values":["other/moon.safetensors",1,1]}],
		"models":[{"name":"moon.safetensors","directory":"loras","hash":"` + strings.Repeat("ab", 32) + `","hash_type":"sha256"}]}`
	w, err := ReadWorkflow([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	var hashed []string
	for _, e := range w {
		if e.Hash != "" {
			hashed = append(hashed, e.Name)
		}
	}
	if len(w) != 2 || !slices.Equal(hashed, []string{"other/moon.safetensors"}) {
		t.Fatalf("entries %+v; want the LoRA to take the declaration's hash", w)
	}
}

// EXIF entries that all point at one large text are each read once at
// most for what one picture's texts can hold: 4,096 of them at 8 MB took a
// WebP 35 s and tens of GB to read.
func TestEXIFEntriesSharingOneTextAreNotEachRead(t *testing.T) {
	const entries, size = 4096, 256 << 10
	value := 8 + 2 + entries*12 + 4
	b := make([]byte, value+size)
	copy(b, "II*\x00")
	binary.LittleEndian.PutUint32(b[4:], 8)
	binary.LittleEndian.PutUint16(b[8:], entries)
	for i := range entries {
		e := 10 + i*12
		binary.LittleEndian.PutUint16(b[e:], 0x010E) // ImageDescription, ASCII
		binary.LittleEndian.PutUint16(b[e+2:], 2)
		binary.LittleEndian.PutUint32(b[e+4:], size)
		binary.LittleEndian.PutUint32(b[e+8:], uint32(value))
	}
	copy(b[value:], bytes.Repeat([]byte("a"), size))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	readEXIF(b)
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; n > 128<<20 {
		t.Errorf("reading took %d MiB: each entry's text was read again", n>>20)
	}
}

// A LoRA's and an embedding's hash of their tensors are kept for Find, and
// matched to nothing here.
func TestParametersKeepTheTensorsHashes(t *testing.T) {
	got := map[string]string{}
	for _, e := range ReadParameters(a1111) {
		got[e.Name] = e.Tensors
	}
	want := map[string]string{"juggernautXL_v9": "", "SDXL/neon_glow": "7c6bad76eb54", "add_detail": "0123456789ab", "EasyNegative": "c74b4e810b03"}
	if !maps.Equal(got, want) {
		t.Errorf("tensors hashes %v, want %v", got, want)
	}
	// Anything but 12 hex is no hash.
	for _, v := range []string{"style: 0123", "style: 0123456789az", "style: 0123456789abcd"} {
		if e := ReadParameters("a\nSteps: 1, Lora hashes: \"" + v + "\""); len(e) != 1 || e[0].Tensors != "" {
			t.Errorf("%q: %+v", v, e)
		}
	}
}
