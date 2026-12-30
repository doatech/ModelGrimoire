// Package testlibrary makes a large synthetic library, for tests and the
// budgets (docs/performance.md, "Measuring"): model files with real headers
// (safetensors, GGUF, zipped pickles) in sparse files of realistic sizes,
// laid out as ComfyUI and Forge lay them out, with sharded sets, records and
// other tools' files beside some, a few duplicates, folders the walk skips or
// the person hid, and a link between roots. A seed makes the same library
// again. It writes files only; the test adds the roots and scans.
package testlibrary

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"

	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/layout"
	"github.com/doatech/modelgrimoire/internal/sidecar"
)

// Options say what to make.
type Options struct {
	Models int    // model files and sets, hidden and skipped ones included
	Seed   uint64 // the same seed makes the same library
}

// Root is one of the library folders made.
type Root struct {
	Path    string
	Profile layout.Profile
}

// Model is a model as the generator made it: what a scan should find.
type Model struct {
	Root      int    // its root's index
	Rel       string // inside the root, forward slashes; a set's first shard
	Kind      layout.Kind
	Base      string // the label its folder names, "" for none
	Format    string // safetensors, gguf or pickle
	Precision string // as the library names it: fp16, bf16, fp32, fp8_e4m3fn, Q4_K_M; "" when it can't be read
	Dim       int64  // a LoRA's network dim, 0 for none
	Size      int64  // all shards together
	Shards    int
	Title     string // from a file beside it: our record, Civitai's or LoRA Manager's
	Version   string
	Triggers  []string
	Note      string
	Record    bool  // our record is beside it: identified, from Civitai
	ModelID   int64 // the Civitai model its record names, 0 for none
	Twin      bool  // an fp32 file of the same Civitai version as the fp16 or bf16 model made before it, beside it
	Preview   bool  // a picture is beside it
	Duplicate bool  // another model here has the same bytes
	Hidden    bool  // in a folder the person hides, or one the walk skips: not listed
}

// Library is what was made.
type Library struct {
	Roots  []Root
	Hidden []Hidden // the folders the person hides, for SetHiddenFolders
	Models []Model  // every model made, hidden ones too
	Linked bool     // a link between roots was made (it needs the right to make links)
}

// Hidden is a folder to hide: its root's index and its path inside.
type Hidden struct {
	Root int
	Path string
}

// Listed is how many models a scan lists, after hiding.
func (l Library) Listed() int {
	n := 0
	for _, m := range l.Models {
		if !m.Hidden {
			n++
		}
	}
	return n
}

// The roots: ComfyUI's models folder, Forge's, and a second drive in
// ComfyUI's layout.
var roots = []struct {
	name    string
	profile layout.Profile
	share   int // of each 8 models
}{{"comfy", layout.ComfyUI, 4}, {"forge", layout.Forge, 2}, {"Big Drive", layout.ComfyUI, 2}}

// kinds are what is made, with their share of 100 and realistic sizes.
var kinds = []struct {
	kind     layout.Kind
	share    int
	min, max int64 // bytes
}{
	{layout.LoRA, 45, 8 << 20, 300 << 20},
	{layout.Checkpoint, 12, 2 << 30, 7 << 30},
	{layout.DiffusionModel, 8, 6 << 30, 24 << 30},
	{layout.VAE, 5, 80 << 20, 330 << 20},
	{layout.TextEncoder, 5, 250 << 20, 10 << 30},
	{layout.Embedding, 8, 4 << 10, 200 << 10},
	{layout.ControlNet, 6, 700 << 20, 2500 << 20},
	{layout.Upscaler, 5, 16 << 20, 70 << 20},
	{layout.CLIPVision, 3, 600 << 20, 4 << 30},
	{layout.IPAdapter, 3, 50 << 20, 700 << 20},
}

// base is a base model's label, its share of 100 in a list, and the folder
// name base subfolders give it.
type base struct {
	label, folder string
	share         int
}

// The base models as a library of 2026 holds them: LoRAs for every one,
// checkpoints for the Stable Diffusion family only, diffusion models alone
// for the newer ones.
var (
	bases = []base{{"SDXL", "SDXL", 22}, {"Illustrious", "Illustrious", 15}, {"Pony", "Pony", 8}, {"SD 1.5", "SD1.5", 5},
		{"Flux.1", "Flux", 10}, {"Flux.2", "Flux2", 8}, {"Qwen-Image", "Qwen-Image", 12}, {"Z-Image", "Z-Image", 10},
		{"Krea 2", "Krea2", 6}, {"MOSS-Image", "MOSS-Image", 4}}
	checkpointBases = []base{{"SDXL", "SDXL", 40}, {"Illustrious", "Illustrious", 30}, {"Pony", "Pony", 15}, {"SD 1.5", "SD1.5", 15}}
	diffusionBases  = []base{{"Flux.1", "Flux", 15}, {"Flux.2", "Flux2", 15}, {"Qwen-Image", "Qwen-Image", 25},
		{"Z-Image", "Z-Image", 20}, {"Krea 2", "Krea2", 15}, {"MOSS-Image", "MOSS-Image", 10}}
)

// denoisers are how each newer model's file names its tensors, with the
// architecture its GGUFs give ("" for none made): Krea 2's say qwen_image,
// as vantagewithai/Krea-2-Turbo-GGUF does, and only its tensors tell.
var denoisers = map[string]struct {
	tensor, arch, dtype string
}{
	"Flux.1":     {"double_blocks.%d.img_attn.qkv.weight", "flux", "F8_E4M3"},
	"Flux.2":     {"double_blocks.%d.img_attn.qkv.weight", "", "F8_E4M3"},
	"Qwen-Image": {"transformer_blocks.%d.attn.to_q.weight", "qwen_image", "BF16"},
	"Z-Image":    {"noise_refiner.%d.attention.qkv.weight", "", "BF16"},
	"Krea 2":     {"txtfusion.layerwise_blocks.%d.attn.qkv.weight", "qwen_image", "F8_E4M3"},
	"MOSS-Image": {"time_embedding.%d.weight", "moss_image", "BF16"},
}

var words = []string{"moonlit", "lake", "neon", "city", "aurora", "velvet", "ember", "frost", "sable", "gilded", "misty",
	"harbor", "copper", "willow", "raven", "solar", "tidal", "amber", "portrait", "style", "anime", "photo", "cafe", "storm"}

// Make makes a library in dir, which must be empty.
func Make(dir string, opts Options) (Library, error) {
	g := &gen{dir: dir, r: rand.New(rand.NewPCG(opts.Seed, opts.Seed^0x9e3779b97f4a7c15))}
	for _, r := range roots {
		p := filepath.Join(dir, r.name)
		if err := os.MkdirAll(p, 0o755); err != nil {
			return Library{}, err
		}
		g.lib.Roots = append(g.lib.Roots, Root{Path: p, Profile: r.profile})
	}
	g.lib.Hidden = []Hidden{{0, "loras/_old"}}
	for i := range opts.Models {
		if err := g.model(i); err != nil {
			return Library{}, err
		}
	}
	// A link from the second drive into the first: its folder is walked once.
	target := filepath.Join(dir, "comfy", "loras", "Pony")
	if err := os.MkdirAll(target, 0o755); err != nil {
		return Library{}, err
	}
	link := filepath.Join(dir, "Big Drive", "loras", "linked")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		return Library{}, err
	}
	g.lib.Linked = os.Symlink(target, link) == nil
	return g.lib, nil
}

type gen struct {
	dir string
	r   *rand.Rand
	lib Library
}

// base picks one of list by its shares.
func (g *gen) base(list []base) base {
	shares := make([]int, len(list))
	for i, b := range list {
		shares[i] = b.share
	}
	return list[g.pick(shares)]
}

func (g *gen) pick(shares []int) int {
	n := g.r.IntN(100)
	for i, s := range shares {
		if n < s {
			return i
		}
		n -= s
	}
	return len(shares) - 1
}

// model makes the i-th model.
func (g *gen) model(i int) error {
	var m Model
	m.Root = []int{0, 0, 0, 0, 1, 1, 2, 2}[i%8]
	ks := make([]int, len(kinds))
	for k, x := range kinds {
		ks[k] = x.share
	}
	k := kinds[g.pick(ks)]
	m.Kind = k.kind
	var base base
	switch m.Kind {
	case layout.Upscaler:
	case layout.Checkpoint:
		base = g.base(checkpointBases)
	case layout.DiffusionModel:
		base = g.base(diffusionBases)
	default:
		base = g.base(bases)
	}
	m.Base = base.label
	m.Size = k.min + g.r.Int64N(k.max-k.min)
	m.Shards = 1

	name := fmt.Sprintf("%s_%s_%05d", words[g.r.IntN(len(words))], words[g.r.IntN(len(words))], i)
	folder := layout.Folders(g.lib.Roots[m.Root].Profile)
	var kindFolder string
	for _, f := range folder {
		if f.Kind == m.Kind {
			kindFolder = f.Folder
		}
	}
	dir := kindFolder
	if base.folder != "" {
		dir += "/" + base.folder
	}
	if i%50 == 7 {
		dir += fmt.Sprintf("/set%02d", i%13) // deeper folders
	}
	switch {
	case i%200 == 3 && m.Root == 0 && m.Kind == layout.LoRA:
		dir, m.Hidden, m.Base = "loras/_old", true, "" // the folder the person hides
	case i%500 == 11:
		dir, m.Hidden = ".cache/"+dir, true // the walk skips dot folders
	}

	var head []byte
	ext := ".safetensors"
	m.Format = "safetensors"
	switch m.Kind {
	case layout.LoRA:
		m.Dim = []int64{8, 16, 32, 64, 128}[g.r.IntN(5)]
		dtype := []string{"F16", "BF16"}[g.r.IntN(2)]
		m.Precision = map[string]string{"F16": "fp16", "BF16": "bf16"}[dtype]
		head = loraHead(i, dtype, m.Dim)
	case layout.Checkpoint:
		if i%20 == 9 {
			ext, m.Format = ".ckpt", "pickle"
			head = pickle(i, []string{"model.diffusion_model.input_blocks.0.0.weight", "first_stage_model.decoder.conv_in.weight",
				"cond_stage_model.transformer.text_model.embeddings.position_ids"})
			break
		}
		m.Precision = "fp16"
		head = safetensors(i, nil, tensors("F16", 120, func(n int) (string, []int64) {
			switch n % 3 {
			case 0:
				return fmt.Sprintf("model.diffusion_model.input_blocks.%d.0.in_layers.2.weight", n), []int64{320, 320, 3, 3}
			case 1:
				return fmt.Sprintf("first_stage_model.decoder.up.%d.block.0.conv1.weight", n), []int64{128, 128, 3, 3}
			}
			return fmt.Sprintf("conditioner.embedders.0.transformer.text_model.encoder.layers.%d.mlp.fc1.weight", n), []int64{3072, 768}
		}))
	case layout.DiffusionModel:
		d := denoisers[m.Base]
		if i%5 < 2 && d.arch != "" {
			ext, m.Format = ".gguf", "gguf"
			ft, quant := []uint32{15, 7}[i%2], []string{"Q4_K_M", "Q8_0"}[i%2]
			m.Precision = quant
			head = gguf(i, ft, d.arch, d.tensor)
			break
		}
		m.Precision = map[string]string{"F8_E4M3": "fp8_e4m3fn", "BF16": "bf16"}[d.dtype]
		head = safetensors(i, nil, tensors(d.dtype, 60, func(n int) (string, []int64) {
			return fmt.Sprintf(d.tensor, n), []int64{9216, 3072}
		}))
		if i%7 == 0 {
			m.Shards = 3 // a sharded set: one model
		}
	case layout.VAE:
		m.Precision = "fp32"
		head = safetensors(i, nil, tensors("F32", 40, func(n int) (string, []int64) {
			if n%2 == 0 {
				return fmt.Sprintf("encoder.down.%d.block.0.conv1.weight", n), []int64{128, 128, 3, 3}
			}
			return fmt.Sprintf("decoder.up.%d.block.0.conv1.weight", n), []int64{128, 128, 3, 3}
		}))
	case layout.TextEncoder:
		m.Precision = "fp16"
		head = safetensors(i, nil, tensors("F16", 48, func(n int) (string, []int64) {
			return fmt.Sprintf("text_model.encoder.layers.%d.self_attn.k_proj.weight", n), []int64{768, 768}
		}))
	case layout.Embedding:
		m.Precision = "fp32"
		head = safetensors(i, nil, []tensor{{"emb_params", "F32", []int64{int64(1 + g.r.IntN(16)), 768}}})
	case layout.ControlNet:
		m.Precision = "fp16"
		head = safetensors(i, nil, tensors("F16", 40, func(n int) (string, []int64) {
			if n == 0 {
				return "control_model.input_hint_block.0.weight", []int64{16, 3, 3, 3}
			}
			return fmt.Sprintf("control_model.input_blocks.%d.0.weight", n), []int64{320, 320, 3, 3}
		}))
	case layout.Upscaler:
		ext, m.Format = ".pth", "pickle"
		head = pickle(i, []string{"model.0.weight", "model.1.sub.0.RDB1.conv1.weight", "model.1.sub.0.RDB1.conv2.weight"})
	case layout.CLIPVision:
		m.Precision = "fp16"
		head = safetensors(i, nil, tensors("F16", 48, func(n int) (string, []int64) {
			return fmt.Sprintf("vision_model.encoder.layers.%d.self_attn.k_proj.weight", n), []int64{1024, 1024}
		}))
	case layout.IPAdapter:
		m.Precision = "fp16"
		head = safetensors(i, nil, tensors("F16", 16, func(n int) (string, []int64) {
			if n == 0 {
				return "image_proj.proj.weight", []int64{3072, 1024}
			}
			return fmt.Sprintf("ip_adapter.%d.to_k_ip.weight", n), []int64{1280, 1024}
		}))
	}
	m.Size = max(m.Size, int64(len(head)), dataOf(head)*int64(m.Shards))

	file := name + ext
	if m.Shards > 1 {
		file = fmt.Sprintf("%s-%05d-of-%05d%s", name, 1, m.Shards, ext)
	}
	m.Rel = dir + "/" + file
	abs := filepath.Join(g.lib.Roots[m.Root].Path, filepath.FromSlash(m.Rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return err
	}
	each := m.Size / int64(m.Shards)
	for s := 1; s <= m.Shards; s++ {
		p := abs
		if s > 1 {
			p = filepath.Join(filepath.Dir(abs), fmt.Sprintf("%s-%05d-of-%05d%s", name, s, m.Shards, ext))
		}
		h := head
		if s > 1 {
			h = safetensors(i*10+s, nil, tensors("F8_E4M3", 4, func(n int) (string, []int64) {
				return fmt.Sprintf("single_blocks.%d.linear1.weight", n), []int64{21504, 3072}
			}))
		}
		if err := sparse(p, h, each); err != nil {
			return err
		}
	}
	m.Size = each * int64(m.Shards)

	// Files beside it: our record, Civitai's description, LoRA Manager's,
	// a picture.
	stem := strings.TrimSuffix(abs, ext)
	if m.Shards > 1 {
		stem = filepath.Join(filepath.Dir(abs), strings.TrimSuffix(file, ext))
	}
	title := strings.ToUpper(name[:1]) + strings.ReplaceAll(name[1:strings.LastIndexByte(name, '_')], "_", " ")
	switch {
	case i%10 < 3: // our record
		m.Record, m.Title, m.Version = true, title, fmt.Sprintf("v%d.0", 1+i%5)
		m.Triggers = []string{words[i%len(words)], words[(i+7)%len(words)]}
		m.Note = ""
		if i%30 == 0 {
			m.Note = "kept for the old workflow"
		}
		m.ModelID = int64(1000 + i/3)
		if _, err := sidecar.WriteRecord(abs+".json", record(m, filepath.Base(abs), int64(100000+i), int64(200000+i))); err != nil {
			return err
		}
	case i%10 == 3: // Civitai's description, as tools keep it
		m.Title, m.Version, m.Triggers = title, "v1.0", []string{words[(i+3)%len(words)]}
		info := map[string]any{"id": 300000 + i, "modelId": 3000 + i, "name": m.Version, "trainedWords": m.Triggers,
			"baseModel": m.Base, "model": map[string]any{"name": m.Title, "type": civitaiType(m.Kind)}, "files": []any{}}
		if err := writeJSON(stem+".civitai.info", info); err != nil {
			return err
		}
	case i%10 == 4 && m.Kind == layout.LoRA: // LoRA Manager's
		m.Title = title // its notes stay LoRA Manager's
		lm := map[string]any{"file_name": filepath.Base(stem), "model_name": m.Title, "base_model": m.Base, "notes": "a favourite for portraits"}
		if err := writeJSON(stem+".metadata.json", lm); err != nil {
			return err
		}
	}
	if i%20 == 5 {
		m.Preview = true
		png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89")
		if err := os.WriteFile(stem+".preview.png", png, 0o644); err != nil {
			return err
		}
	}
	g.lib.Models = append(g.lib.Models, m)

	// Now and then a LoRA's fp32 file beside it, of the same Civitai
	// version: Space lists it, as the fp16 or bf16 one does the same.
	if i%300 == 41 && m.Kind == layout.LoRA && m.Record && !m.Hidden {
		t := m
		t.Precision, t.Twin = "fp32", true
		twin := name + "_fp32" + ext
		t.Rel = dir + "/" + twin
		h := loraHead(i, "F32", m.Dim)
		t.Size = max(m.Size, dataOf(h))
		p := filepath.Join(filepath.Dir(abs), twin)
		if err := sparse(p, h, t.Size); err != nil {
			return err
		}
		if _, err := sidecar.WriteRecord(p+".json", record(t, twin, int64(100000+i), int64(900000+i))); err != nil {
			return err
		}
		g.lib.Models = append(g.lib.Models, t)
	}

	// Now and then the same file a second time, on another drive: a duplicate,
	// in a folder that says nothing, so of a kind its header says.
	if i%400 == 17 && !m.Hidden && m.Shards == 1 && !m.Record && m.Title == "" && !m.Preview && m.Format == "safetensors" {
		d := m
		d.Root = 2
		d.Rel = "duplicates/" + file
		dst := filepath.Join(g.lib.Roots[2].Path, "duplicates", file)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := sparse(dst, head, m.Size); err != nil {
			return err
		}
		// Its folder names no kind or base: its header says the kind, and
		// Krea 2's tensors its base.
		d.Base = ""
		if m.Kind == layout.DiffusionModel && m.Base == "Krea 2" {
			d.Base = m.Base
		}
		g.lib.Models[len(g.lib.Models)-1].Duplicate = true
		d.Duplicate = true
		g.lib.Models = append(g.lib.Models, d)
	}
	return nil
}

// loraHead is a kohya LoRA's header, its tensors of dtype.
func loraHead(i int, dtype string, dim int64) []byte {
	meta := map[string]string{"ss_network_module": "networks.lora", "ss_network_dim": fmt.Sprint(dim)}
	return safetensors(i, meta, tensors(dtype, 24, func(n int) (string, []int64) {
		if n%2 == 0 {
			return fmt.Sprintf("lora_unet_down_blocks_%d_attentions_0_proj_in.lora_down.weight", n/2), []int64{dim, 320}
		}
		return fmt.Sprintf("lora_unet_down_blocks_%d_attentions_0_proj_in.lora_up.weight", n/2), []int64{320, dim}
	}))
}

// record is our record of a model downloaded from Civitai, as file.
func record(m Model, file string, version, fileID int64) sidecar.Record {
	strength := 0.8
	return sidecar.Record{Filename: file,
		Source: sidecar.Source{Provider: "civitai", URL: "https://civitai.com/api/download/models/1", ModelID: m.ModelID,
			VersionID: version, FileID: fileID, ModelName: m.Title, VersionName: m.Version},
		Usage: sidecar.Usage{BaseModel: m.Base, TriggerWords: m.Triggers, SuggestedStrength: &strength},
		Note:  m.Note}
}

func civitaiType(k layout.Kind) string {
	return map[layout.Kind]string{layout.LoRA: "LORA", layout.Checkpoint: "Checkpoint", layout.Embedding: "TextualInversion",
		layout.ControlNet: "Controlnet", layout.Upscaler: "Upscaler", layout.VAE: "VAE"}[k]
}

func writeJSON(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// sparse writes head at the start of a file of size bytes that takes no room
// beyond it.
func sparse(path string, head []byte, size int64) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err := f.Write(head); err != nil {
		f.Close()
		return err
	}
	if _, err := fsx.Allocate(f, max(size, int64(len(head)))); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

type tensor struct {
	name, dtype string
	shape       []int64
}

func tensors(dtype string, n int, each func(int) (string, []int64)) []tensor {
	out := make([]tensor, n)
	for i := range out {
		name, shape := each(i)
		out[i] = tensor{name, dtype, shape}
	}
	return out
}

var dtypeSize = map[string]int64{"F16": 2, "BF16": 2, "F32": 4, "F8_E4M3": 1}

// safetensors is a safetensors file's header; id makes it the only one of
// its kind, so no two files are duplicates by chance. The file must hold the
// tensors it names: see dataOf.
func safetensors(id int, meta map[string]string, ts []tensor) []byte {
	if meta == nil {
		meta = map[string]string{}
	}
	meta["mg.synthetic"] = fmt.Sprint(id)
	obj := map[string]any{"__metadata__": meta}
	var off int64
	for _, t := range ts {
		n := dtypeSize[t.dtype]
		for _, d := range t.shape {
			n *= d
		}
		obj[t.name] = map[string]any{"dtype": t.dtype, "shape": t.shape, "data_offsets": []int64{off, off + n}}
		off += n
	}
	js, _ := json.Marshal(obj)
	return append(binary.LittleEndian.AppendUint64(nil, uint64(len(js))), js...)
}

// dataOf is how big a safetensors file whose header is head must be: the
// header, then its tensors' bytes. 0 for another format.
func dataOf(head []byte) int64 {
	if len(head) < 8 || bytes.HasPrefix(head, []byte("GGUF")) || bytes.HasPrefix(head, []byte("PK")) {
		return 0
	}
	n := int64(binary.LittleEndian.Uint64(head))
	var obj map[string]json.RawMessage
	if json.Unmarshal(head[8:8+n], &obj) != nil {
		return 0
	}
	var end int64
	for k, v := range obj {
		var t struct {
			Offsets [2]int64 `json:"data_offsets"`
		}
		if k != "__metadata__" && json.Unmarshal(v, &t) == nil {
			end = max(end, t.Offsets[1])
		}
	}
	return 8 + n + end
}

// gguf is a GGUF file's start: a denoiser whose architecture is arch and
// whose tensors are named as tensor says, quantised as fileType says.
func gguf(id int, fileType uint32, arch, tensor string) []byte {
	var b bytes.Buffer
	str := func(s string) {
		binary.Write(&b, binary.LittleEndian, uint64(len(s)))
		b.WriteString(s)
	}
	const tensorsN = 8
	b.WriteString("GGUF")
	binary.Write(&b, binary.LittleEndian, uint32(3))
	binary.Write(&b, binary.LittleEndian, uint64(tensorsN))
	binary.Write(&b, binary.LittleEndian, uint64(3))
	str("general.architecture")
	binary.Write(&b, binary.LittleEndian, uint32(8))
	str(arch)
	str("general.name")
	binary.Write(&b, binary.LittleEndian, uint32(8))
	str(fmt.Sprintf("synthetic %d", id))
	str("general.file_type")
	binary.Write(&b, binary.LittleEndian, uint32(4))
	binary.Write(&b, binary.LittleEndian, fileType)
	for t := range tensorsN {
		str(fmt.Sprintf(tensor, t))
		binary.Write(&b, binary.LittleEndian, uint32(2))
		binary.Write(&b, binary.LittleEndian, uint64(3072))
		binary.Write(&b, binary.LittleEndian, uint64(9216))
		binary.Write(&b, binary.LittleEndian, uint32(12)) // Q4_K
		binary.Write(&b, binary.LittleEndian, uint64(t)*16<<20)
	}
	for b.Len()%32 != 0 {
		b.WriteByte(0)
	}
	return b.Bytes()
}

// pickle is a PyTorch zip's start: archive/data.pkl, a dict of the keys, the
// first entry stored as PyTorch stores it.
func pickle(id int, keys []string) []byte {
	var p bytes.Buffer
	p.WriteString("\x80\x02}(")
	for _, k := range append(keys, fmt.Sprintf("synthetic_%d", id)) {
		p.WriteByte('X')
		binary.Write(&p, binary.LittleEndian, uint32(len(k)))
		p.WriteString(k)
		p.WriteByte('N')
	}
	p.WriteString("u.")
	var z bytes.Buffer
	w := zip.NewWriter(&z)
	f, _ := w.CreateRaw(&zip.FileHeader{Name: "archive/data.pkl", Method: zip.Store, CRC32: crc32.ChecksumIEEE(p.Bytes()),
		CompressedSize64: uint64(p.Len()), UncompressedSize64: uint64(p.Len())})
	f.Write(p.Bytes())
	w.Flush()
	return z.Bytes()
}
