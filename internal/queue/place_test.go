package queue

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/layout"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/safepath"
	"github.com/doatech/modelgrimoire/internal/settings"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/source/civitai"
	"github.com/doatech/modelgrimoire/internal/source/direct"
	"github.com/doatech/modelgrimoire/internal/source/huggingface"
	"github.com/doatech/modelgrimoire/internal/testserver"
)

// header is a small safetensors header: metadata and F16 tensors of 2×2.
func header(meta map[string]string, tensors ...string) []byte {
	h := map[string]any{}
	if meta != nil {
		h["__metadata__"] = meta
	}
	for i, n := range tensors {
		h[n] = map[string]any{"dtype": "F16", "shape": []int{2, 2}, "data_offsets": []int{8 * i, 8*i + 8}}
	}
	j, _ := json.Marshal(h)
	b := binary.LittleEndian.AppendUint64(nil, uint64(len(j)))
	return append(b, j...)
}

var (
	sdxlLoRA = header(map[string]string{"ss_network_module": "networks.lora", "ss_base_model_version": "sdxl_base_v1-0", "ss_network_dim": "32"},
		"lora_unet_input_blocks_4_1_proj_in.lora_down.weight", "lora_unet_input_blocks_4_1_proj_in.lora_up.weight")
	sd15Checkpoint = header(map[string]string{"modelspec.architecture": "stable-diffusion-v1"},
		"model.diffusion_model.input_blocks.0.0.weight", "first_stage_model.encoder.down.0.block.0.conv1.weight",
		"cond_stage_model.transformer.text_model.encoder.layers.0.mlp.fc1.weight")
	fluxDiffusion = header(map[string]string{"modelspec.architecture": "flux-1-dev"},
		"double_blocks.0.img_attn.proj.weight", "single_blocks.0.linear1.weight")
	vae = header(nil, "encoder.down.0.block.0.conv1.weight", "decoder.up.0.block.0.conv1.weight", "quant_conv.weight")
)

// placeRig is a queue over the test server, its files with real headers.
type placeRig struct {
	ts   *testserver.Server
	q    *Queue
	root library.Root

	mu  sync.Mutex
	set settings.Settings
}

// change changes the settings the queue reads.
func (r *placeRig) change(c func(*settings.Settings)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c(&r.set)
}

func newPlaceRig(t *testing.T) *placeRig {
	t.Helper()
	ts := testserver.New()
	t.Cleanup(ts.Close)
	if err := ts.LoadAnswers("../source/civitai/testdata/answers.json"); err != nil {
		t.Fatal(err)
	}
	opts := httpx.Options{RootCAs: ts.Certs()}
	client := httpx.NewTransfer(opts)
	sources := source.New(civitai.New(httpx.NewAPI(opts), client, civitai.Options{Base: ts.Service, Local: true}), direct.New(client, direct.Options{}))
	r := &placeRig{ts: ts, set: settings.Defaults()}
	r.q, r.root = realQueue(t, sources, client, func() settings.Settings {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.set.Clone()
	})
	return r
}

func (r *placeRig) file(name string, head []byte) string {
	f := r.ts.Add(name, 2<<20)
	f.SetHead(head)
	return r.ts.URL(name)
}

func (r *placeRig) resolve(t *testing.T, link string) Resolution {
	t.Helper()
	res, err := r.q.Resolve(source.Typed(t.Context()), link, true)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestEachKindAndBaseGoesToItsFolder(t *testing.T) {
	r := newPlaceRig(t)
	for _, tc := range []struct {
		name          string
		head          []byte
		kind          layout.Kind
		base          string
		comfy, forge  string
		confident     bool
		headerReading layout.Kind
	}{
		{"sdxl_lora.safetensors", sdxlLoRA, layout.LoRA, "SDXL", "loras/SDXL", "Lora/SDXL", true, layout.LoRA},
		{"sd15_full.safetensors", sd15Checkpoint, layout.Checkpoint, "SD 1.5", "checkpoints/SD1.5", "Stable-diffusion/SD1.5", true, layout.Checkpoint},
		{"flux_dev.safetensors", fluxDiffusion, layout.DiffusionModel, "Flux.1 D", "diffusion_models/Flux", "Stable-diffusion/Flux", true, layout.DiffusionModel},
		{"ae.safetensors", vae, layout.VAE, "", "vae", "VAE", true, layout.VAE},
		{"mystery.safetensors", []byte("not a header at all, just bytes"), layout.Other, "", "other", "other", false, ""},
		{"4x_ultrasharp.pth", []byte("PK\x03\x04 not a real zip"), layout.Upscaler, "", "upscale_models", "ESRGAN", false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			link := r.file(tc.name, tc.head)
			for _, profile := range []string{"comfyui", "forge"} {
				r.change(func(s *settings.Settings) { s.Library.Layout = profile })
				res := r.resolve(t, link)
				p := res.Files[0]
				want := tc.comfy
				if profile == "forge" {
					want = tc.forge
				}
				if p.Kind != tc.kind || p.Base != tc.base || p.Confident != tc.confident || p.Reading.Header != tc.headerReading {
					t.Fatalf("%s: %s %q confident %v reading %+v", profile, p.Kind, p.Base, p.Confident, p.Reading)
				}
				if len(p.Folders) == 0 || p.Folders[0].Folder != (Folder{Root: r.root.ID, Path: want}) {
					t.Fatalf("%s: folders %+v, want %s first", profile, p.Folders, want)
				}
			}
		})
	}
	r.change(func(s *settings.Settings) { s.Library.Layout, s.Library.BaseSubfolders = "comfyui", false })
	if p := r.resolve(t, r.ts.URL("sdxl_lora.safetensors")).Files[0]; p.Folders[0].Folder.Path != "loras" {
		t.Fatalf("without base subfolders: %+v", p.Folders[0])
	}
}

func TestADisagreementNeedsYouWithBothReadings(t *testing.T) {
	r := newPlaceRig(t)
	// Civitai calls Moonlit Lake a LoRA; its file's header is a checkpoint's.
	r.ts.Add("moonlit.fp16.safetensors", 2<<20).SetHead(sd15Checkpoint)
	res := r.resolve(t, "https://civitai.com/models/5000?modelVersionId=555&fileId=901")
	p := res.Files[0]
	if p.Confident || !p.Reading.Disagrees || p.Reading.Header != layout.Checkpoint || p.Reading.Service != layout.LoRA ||
		p.Kind != layout.Checkpoint || !strings.Contains(p.Reading.Reason, "LoRA") {
		t.Fatalf("%+v", p)
	}
	// It is offered a folder all the same: the header's reading first, then
	// the service's, so either reading the person picks has its folder.
	if p.Folders[0].Folder.Path != "checkpoints/SDXL" {
		t.Fatalf("folders %+v", p.Folders)
	}
	if i := slices.IndexFunc(p.Folders, func(f Place) bool { return f.Folder.Path == "loras/SDXL" }); i < 0 ||
		!slices.Contains(p.Folders[i].Reasons, "The layout puts SDXL LoRAs here") {
		t.Fatalf("no folder for the service's reading: %+v", p.Folders)
	}
	// Without its header read, the service's label is enough.
	q, err := r.q.Resolve(source.Typed(t.Context()), "https://civitai.com/models/5000?modelVersionId=555&fileId=901", false)
	if err != nil {
		t.Fatal(err)
	}
	if p := q.Files[0]; !p.Confident || p.Kind != layout.LoRA || p.Reading.From != "service" || q.Headers {
		t.Fatalf("unread: %+v", p)
	}
	// Queued for the person to choose, the download carries both readings.
	d, err := r.q.AddResolved(t.Context(), res.ID, Pick{})
	if err != nil {
		t.Fatal(err)
	}
	if d.State != NeedsYou || d.Reading == nil || d.Reading.Header != layout.Checkpoint || d.Reading.Service != layout.LoRA || d.Kind != "checkpoint" {
		t.Fatalf("%+v %+v", d, d.Reading)
	}
	// The person says it is a LoRA: that is what it is queued and kept as.
	res = r.resolve(t, "https://civitai.com/models/5000?modelVersionId=555&fileId=901")
	r.q.Cancel(t.Context(), d.ID, DeletePartial)
	d, err = r.q.AddResolved(t.Context(), res.ID, Pick{Dest: &Folder{Root: r.root.ID, Path: "loras/SDXL"}, Kind: layout.LoRA})
	if err != nil || d.Kind != "lora" || d.Info().Kind != "lora" {
		t.Fatalf("picked a LoRA: %v %+v", err, d)
	}
	// Its reading says the person chose it, so its record and the library
	// keep it as theirs; both readings stay.
	if r := d.Info().Reading; r.From != "person" || r.Header != layout.Checkpoint || r.Service != layout.LoRA || d.Reading.From != "person" {
		t.Fatalf("the reading of the person's pick: %+v", r)
	}
	if _, err := r.q.AddResolved(t.Context(), res.ID, Pick{Kind: "spaceship"}); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("an unknown kind: %v", err)
	}
}

func TestTheFoldersAreRankedWithTheirReasons(t *testing.T) {
	r := newPlaceRig(t)
	for _, dir := range []string{"loras/SDXL", "loras/moonlit"} {
		if err := os.MkdirAll(filepath.Join(r.root.Path, filepath.FromSlash(dir)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := r.file("moonlit_lake.safetensors", sdxlLoRA)
	p := r.resolve(t, link).Files[0]
	got := []string{}
	for _, f := range p.Folders {
		got = append(got, f.Folder.Path+": "+strings.Join(f.Reasons, "; "))
	}
	want := []string{
		"loras/SDXL: The layout puts SDXL LoRAs here; Already has a folder for SDXL",
		"loras/moonlit: “moonlit” is in the file name",
		"loras: The LoRA folder",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("folders\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// Downloaded into a folder of the person's choice, it is offered there
	// next time, and the file is already here.
	fetchInto(t, r.q, p, Folder{Root: r.root.ID, Path: "loras/SDXL/night"})
	again := r.resolve(t, link).Files[0]
	if i := slices.IndexFunc(again.Folders, func(f Place) bool { return f.Folder.Path == "loras/SDXL/night" }); i < 0 ||
		!slices.Contains(again.Folders[i].Reasons, "The last SDXL LoRA went here") {
		t.Fatalf("the last download's folder isn't offered: %+v", again.Folders)
	}
	if h := again.Here; h == nil || h.Folder == nil || h.Folder.Path != "loras/SDXL/night" || h.File != "moonlit_lake.safetensors" {
		t.Fatalf("already here: %+v", again.Here)
	}
	if again.Queued != nil {
		t.Fatalf("a finished download isn't in the queue: %+v", again.Queued)
	}
	// Queued again and not started, it is in the queue: a look-up says so,
	// as queueing it once more would be refused.
	no := false
	d, err := r.q.AddResolved(t.Context(), r.resolve(t, link).ID, Pick{Dest: &Folder{Root: r.root.ID, Path: "loras/SDXL/twice"}, Start: &no})
	if err != nil {
		t.Fatal(err)
	}
	if x := r.resolve(t, link).Files[0].Queued; x == nil || x.Download != d.ID || x.State == "" {
		t.Fatalf("in the queue: %+v", x)
	}
	// The link with a query is another identity while the download is
	// unfinished, one the queue would take: the look-up doesn't call it queued.
	f := r.resolve(t, link).Files[0]
	var ident map[string]any
	if err := json.Unmarshal([]byte(f.Identity), &ident); err != nil {
		t.Fatal(err)
	}
	ident["url"] = ident["url"].(string) + "?download=true"
	b, _ := json.Marshal(ident)
	f.Identity = string(b)
	if x := r.q.queued(t.Context(), f.File); x != nil {
		t.Fatalf("an identity the queue would take reads as queued: %+v", x)
	}
}

// fetchInto queues p's resolution's first file into dest and waits for it.
func fetchInto(t *testing.T, q *Queue, p Placed, dest Folder) {
	t.Helper()
	res, err := q.Resolve(source.Typed(t.Context()), p.Link, true)
	if err != nil {
		t.Fatal(err)
	}
	d, err := q.AddResolved(t.Context(), res.ID, Pick{Dest: &dest})
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, q, d.ID)
}

func TestTheVariantPickedLastTimeIsTickedFirst(t *testing.T) {
	r := newPlaceRig(t)
	for _, n := range []string{"moonlit.fp16.safetensors", "moonlit.fp32.safetensors", "moonlit.ckpt"} {
		r.ts.Add(n, 2<<20).SetHead(sdxlLoRA)
	}
	page := "https://civitai.com/models/5000?modelVersionId=555"
	res := r.resolve(t, page)
	if res.Variant != "" || !res.Files[0].Picked {
		t.Fatalf("nothing remembered yet: %q %+v", res.Variant, res.Files[0])
	}
	if k := res.Files; k[0].Key == "" || k[0].Key == k[1].Key {
		t.Fatalf("each file has a key of its own: %q %q", k[0].Key, k[1].Key)
	}
	if named := r.resolve(t, "https://civitai.com/api/download/models/555?fileId=902"); named.Files[1].Key != res.Files[1].Key {
		t.Fatalf("the same file named two ways has two keys: %q %q", named.Files[1].Key, res.Files[1].Key)
	}
	held := false
	d, err := r.q.AddResolved(t.Context(), res.ID, Pick{File: 1, Dest: &Folder{Root: r.root.ID, Path: "loras"}, Start: &held}) // fp32, full
	if err != nil || d.State != Paused {
		t.Fatalf("queued not to start: %s %v", d.State, err)
	}
	res = r.resolve(t, page)
	if res.Variant != "fp32 · full · safetensors" || res.Files[0].Picked || !res.Files[1].Picked {
		t.Fatalf("remembered %q; picked %v %v", res.Variant, res.Files[0].Picked, res.Files[1].Picked)
	}
	// A link that names its file keeps it.
	named := r.resolve(t, "https://civitai.com/api/download/models/555?fileId=903")
	if named.Variant != "" || !named.Files[2].Picked || named.Files[1].Picked {
		t.Fatalf("a named file: %q %+v", named.Variant, named.Files)
	}
}

func TestNamesThatAreTaken(t *testing.T) {
	for _, tc := range []struct {
		name, version string
		want          []string
	}{
		{"model.safetensors", "", []string{"model.safetensors", "model-2.safetensors", "model-3.safetensors"}},
		{"model.safetensors", "v4", []string{"model.safetensors", "model.v4.safetensors", "model.v4-2.safetensors"}},
		{"model.safetensors", "4", []string{"model.safetensors", "model.v4.safetensors", "model.v4-2.safetensors"}},
		{"model.safetensors", "V3.0", []string{"model.safetensors", "model.v3.0.safetensors", "model.v3.0-2.safetensors"}},
		{"model.safetensors", "v4.0 preview", []string{"model.safetensors", "model.v4.0-preview.safetensors", "model.v4.0-preview-2.safetensors"}},
		{"model.v4.safetensors", "v4", []string{"model.v4.safetensors", "model.v4-2.safetensors", "model.v4-3.safetensors"}},
		{"model.safetensors", "Lightning", []string{"model.safetensors", "model.Lightning.safetensors", "model.Lightning-2.safetensors"}},
		{"model.safetensors", " ? ", []string{"model.safetensors", "model-2.safetensors", "model-3.safetensors"}},
	} {
		if got := Names(tc.name, tc.version)[:3]; !slices.Equal(got, tc.want) {
			t.Errorf("Names(%q, %q) = %q, want %q", tc.name, tc.version, got, tc.want)
		}
	}
}

// Every name a file at the length limit may take is a different one, and
// leaves room for its partial and resume files and the record beside it
// (#59).
func TestNamesAtTheLengthLimit(t *testing.T) {
	for _, tc := range []struct{ name, version string }{
		{strings.Repeat("a", safepath.MaxModel-12-1) + ".safetensors", ""},
		{strings.Repeat("a", safepath.MaxModel-12) + ".safetensors", "v4"},
		{strings.Repeat("b", safepath.MaxName-12) + ".safetensors", ""},
		{strings.Repeat("😀", 120) + ".gguf", "v4.0 preview"},
	} {
		names := Names(tc.name, tc.version)
		seen := map[string]bool{}
		for _, n := range names {
			if seen[strings.ToLower(n)] {
				t.Fatalf("%q twice among %d names", n, len(names))
			}
			seen[strings.ToLower(n)] = true
			for _, beside := range []string{n + ".part.json", "." + n + ".part.json.tmp-4294967295", n + ".json"} {
				if err := safepath.Name(beside); err != nil {
					t.Fatalf("%q: %v", beside, err)
				}
			}
		}
		if tc.version != "" && !strings.Contains(names[1], ".v4") {
			t.Fatalf("the version was cut: %q", names[1])
		}
		if !strings.HasSuffix(names[len(names)-1], "-999"+filepath.Ext(tc.name)) {
			t.Fatalf("the last name %q", names[len(names)-1])
		}
	}
}

// A refusal met reading a header is the file's: early access says so, with
// its page, before anything is queued; read without headers, nothing is
// asked, so nothing is refused yet.
func TestARefusalReadingAHeaderIsTheFiles(t *testing.T) {
	r := newPlaceRig(t)
	r.ts.Add("moonlit_v4.safetensors", 2<<20).SetHead(sdxlLoRA)
	res := r.resolve(t, "https://civitai.com/model-versions/777")
	f := res.Files[0]
	if f.Refused == nil || f.Refused.Code != source.CodeEarlyAccess || f.Refused.Link == "" {
		t.Fatalf("refused: %+v", f.Refused)
	}

	quiet, err := r.q.Resolve(source.Typed(t.Context()), "https://civitai.com/model-versions/777", false)
	if err != nil || quiet.Files[0].Refused != nil {
		t.Fatalf("without headers: %+v %v", quiet.Files[0].Refused, err)
	}
}

// A file that isn't weights says nothing of being here before, as a
// repository's config comes with each model; but the queue refuses it while
// it is queued, so a look-up says that.
func TestAQueuedConfigIsSaidQueued(t *testing.T) {
	hf := testserver.New()
	t.Cleanup(hf.Close)
	if err := hf.LoadAnswers("../source/huggingface/testdata/answers.json"); err != nil {
		t.Fatal(err)
	}
	opts := httpx.Options{RootCAs: hf.Certs()}
	client := httpx.NewTransfer(opts)
	q, root := realQueue(t, source.New(huggingface.New(httpx.NewAPI(opts), client, huggingface.Options{Base: hf.Service, Local: true})), client)
	link := hf.Service + "/moonlit/lake-lora/blob/main/README.md"
	resolve := func() Resolution {
		res, err := q.Resolve(source.Typed(t.Context()), link, true)
		if err != nil || len(res.Files) != 1 {
			t.Fatalf("%+v, %v", res, err)
		}
		return res
	}
	no := false
	d, err := q.AddResolved(t.Context(), resolve().ID, Pick{Dest: &Folder{Root: root.ID, Path: "loras"}, Start: &no})
	if err != nil {
		t.Fatal(err)
	}
	if x := resolve().Files[0].Queued; x == nil || x.Download != d.ID {
		t.Fatalf("in the queue: %+v", x)
	}
}

// The queue holds the rule itself: a file whose header read was refused
// isn't queued, whoever asks, and its refusal says why with the page that
// helps; the resolution's other files still queue.
func TestARefusedFileIsntQueued(t *testing.T) {
	r := newPlaceRig(t)
	r.ts.Add("moonlit_v4.safetensors", 2<<20).SetHead(sdxlLoRA)
	r.ts.Add("moonlit.fp16.safetensors", 2<<20).SetHead(sdxlLoRA)
	early := r.resolve(t, "https://civitai.com/model-versions/777")
	open := r.resolve(t, "https://civitai.com/models/5000?modelVersionId=555&fileId=901")
	if early.Files[0].Refused == nil || open.Files[0].Refused != nil {
		t.Fatalf("refused: %+v, %+v", early.Files[0].Refused, open.Files[0].Refused)
	}
	both := early
	both.Files = []Placed{early.Files[0], open.Files[0]}
	id := r.q.keep(both)

	dest := &Folder{Root: r.root.ID, Path: "loras"}
	held := false
	_, err := r.q.AddResolved(t.Context(), id, Pick{File: 0, Dest: dest, Start: &held})
	if e := apperr.From(err); e == nil || e.Code != source.CodeEarlyAccess || e.Message != early.Files[0].Refused.Message ||
		e.Link == "" || e.Link != early.Files[0].Refused.Link {
		t.Fatalf("the refused file: %#v", e)
	}
	if d, err := r.q.AddResolved(t.Context(), id, Pick{File: 1, Dest: dest, Start: &held}); err != nil || d.File != "moonlit.fp16.safetensors" {
		t.Fatalf("the other file: %v %+v", err, d)
	}
}

// The variant remembered ticks every file of it, as a model may come in
// parts, and leaves the files that aren't weights as they were.
func TestARememberedVariantTicksAllItsParts(t *testing.T) {
	r := newPlaceRig(t)
	if err := r.q.db.Write(t.Context(), func(tx *sql.Tx) error { return r.q.rememberVariant(t.Context(), tx, "Flux.1 D", "fp8") }); err != nil {
		t.Fatal(err)
	}
	files := []source.File{
		{Name: "flux-fp16-00001-of-00002.safetensors", Size: 6 << 30, Variant: "fp16", Picked: true},
		{Name: "flux-fp16-00002-of-00002.safetensors", Size: 6 << 30, Variant: "fp16", Picked: true},
		{Name: "flux-fp8-00001-of-00002.safetensors", Size: 3 << 30, Variant: "fp8"},
		{Name: "flux-fp8-00002-of-00002.safetensors", Size: 3 << 30, Variant: "fp8"},
		{Name: "README.md", Size: 2 << 10, Picked: true},
	}
	if v := r.q.variantFor(t.Context(), "Flux.1 D", files); v != "fp8" {
		t.Fatalf("variant %q", v)
	}
	var got []bool
	for _, f := range files {
		got = append(got, f.Picked)
	}
	if want := []bool{false, false, true, true, true}; !slices.Equal(got, want) {
		t.Fatalf("ticked %v, want %v", got, want)
	}
}

// refusingHeads refuses every header read, as Civitai does a version in
// early access.
type refusingHeads struct{ Resolver }

func (refusingHeads) Head(context.Context, string, source.File, int64) ([]byte, error) {
	return nil, &apperr.Error{Code: source.CodeEarlyAccess, Message: "Early access.", Link: "https://civitai.com/models/5000"}
}

// What keeps a model out keeps out the files that come with it.
func TestAModelsFilesShareItsRefusal(t *testing.T) {
	q := &Queue{opts: Options{Resolver: refusingHeads{}}, log: slog.New(slog.DiscardHandler)}
	res := &Resolution{Source: "civitai", Files: []Placed{
		{File: source.File{Name: "moonlit.safetensors", Size: 2 << 20, Picked: true}},
		{File: source.File{Name: "training.zip", Size: 1 << 20}},
	}}
	q.classifyAll(t.Context(), res, true)
	for _, f := range res.Files {
		if f.Refused == nil || f.Refused.Code != source.CodeEarlyAccess {
			t.Errorf("%s: refused %+v", f.Name, f.Refused)
		}
	}
}

type stubRanker []library.Place

func (s stubRanker) Rank(context.Context, library.Placing) []library.Place { return s }

// A repository's file keeps its folders below the one chosen, once: a folder
// that ends with them (where its model is) isn't given them again.
func TestARepositorysFoldersAreKeptOnce(t *testing.T) {
	r := stubRanker{
		{Folder: library.Folder{Root: "r1", Path: "diffusers/SDXL/vae"}, Reasons: []string{"Where this model was before"}},
		{Folder: library.Folder{Root: "r1", Path: "vae"}, Reasons: []string{"Where the layout keeps VAEs"}},
	}
	var got []string
	for _, p := range rank(t.Context(), r, &Placed{File: source.File{Name: "x.safetensors", Dir: "sdxl/vae"}}, layout.VAE, 0) {
		got = append(got, p.Folder.Path)
	}
	if want := []string{"diffusers/SDXL/vae", "vae/sdxl/vae"}; !slices.Equal(got, want) {
		t.Fatalf("folders %q, want %q", got, want)
	}
}

// AddAgain queues the file an identity names, to the folder and under the
// name given, and answers why when it doesn't: a file its source refuses, a
// link that can't be looked up, and a source that has no file of that
// identity, though it has one file (#244).
func TestAddAgainQueuesTheFileAnIdentityNames(t *testing.T) {
	r := newPlaceRig(t)
	r.change(func(s *settings.Settings) { s.Downloads.StartAtOnce = false })
	for _, n := range []string{"moonlit.fp16.safetensors", "moonlit_v4.safetensors", "dreamshaper_8.safetensors"} {
		r.ts.Add(n, 2<<20).SetHead(sdxlLoRA)
	}
	again := func(version, file int64) string {
		t.Helper()
		id := source.CivitaiIdentity(version, file)
		why, err := r.q.AddAgain(t.Context(), source.IdentityLink(id), id, Folder{Root: r.root.ID, Path: "loras/kept"}, "mine.safetensors")
		if err != nil {
			t.Fatal(err)
		}
		return why
	}
	if why := again(555, 901); why != "" {
		t.Fatalf("the file its identity names wasn't queued: %s", why)
	}
	for _, tc := range []struct {
		name          string
		version, file int64
		why           string
	}{
		{"refused", 777, 971, "its source refused the file: "},
		{"not looked up", 999, 1, "its source couldn't be looked up: "},
		{"one file, of another identity", 128713, 1, "its source no longer has that file"},
	} {
		why := again(tc.version, tc.file)
		if !strings.HasPrefix(why, tc.why) || strings.HasSuffix(why, ".") || len(why) == len(tc.why) && strings.HasSuffix(tc.why, ": ") {
			t.Errorf("%s: %q, want %q…", tc.name, why, tc.why)
		}
		if rest := strings.TrimPrefix(why, tc.why); rest != "" && rest != apperr.Part(rest) {
			t.Errorf("%s: %q isn't part of a sentence", tc.name, why)
		}
	}
	list, err := r.q.ListQueue(t.Context(), false, "", 0, 10)
	if err != nil || list.Total != 1 {
		t.Fatalf("the queue: %+v %v", list, err)
	}
	if d := list.Items[0]; d.File != "mine.safetensors" || d.Dest == nil || d.Dest.Root != r.root.ID || d.Dest.Path != "loras/kept" ||
		d.Identity() != source.CivitaiIdentity(555, 901) {
		t.Fatalf("queued %+v", d)
	}
}
