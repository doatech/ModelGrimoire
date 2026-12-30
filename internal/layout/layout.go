// Package layout knows the kinds of model and the folders the ComfyUI and
// Forge/A1111 layouts keep them in (docs/spec.md, § 6 "Layouts").
//
// It is pure: it takes names and values, never paths on disk.
package layout

import "strings"

// Kind is what a model is (docs/spec.md, § 2).
type Kind string

const (
	Checkpoint     Kind = "checkpoint"
	DiffusionModel Kind = "diffusion_model"
	LoRA           Kind = "lora"
	VAE            Kind = "vae"
	TextEncoder    Kind = "text_encoder"
	CLIPVision     Kind = "clip_vision"
	ControlNet     Kind = "controlnet"
	Embedding      Kind = "embedding"
	Upscaler       Kind = "upscaler"
	IPAdapter      Kind = "ipadapter"
	StyleModel     Kind = "style_model"
	Hypernetwork   Kind = "hypernetwork"
	MotionModule   Kind = "motion_module"
	LLM            Kind = "llm"
	Detection      Kind = "detection"
	AudioEncoder   Kind = "audio_encoder"
	ModelPatch     Kind = "model_patch"
	Other          Kind = "other"
)

// Profile is a layout, named as settings name it.
type Profile string

const (
	ComfyUI Profile = "comfyui"
	Forge   Profile = "forge" // Forge and A1111
)

// kinds is the one table of kinds: each with its name for people and its
// folder in each profile, under the models folder, in the order they are
// offered. A new kind is a constant and a row here; the tests fail on a
// constant without a row, and on a row without a label or a folder.
var kinds = []struct {
	Kind         Kind
	Label        string
	Comfy, Forge string
}{
	{Checkpoint, "Checkpoint", "checkpoints", "Stable-diffusion"},
	{DiffusionModel, "Diffusion model", "diffusion_models", "Stable-diffusion"},
	{LoRA, "LoRA", "loras", "Lora"},
	{VAE, "VAE", "vae", "VAE"},
	{TextEncoder, "Text encoder", "text_encoders", "text_encoder"},
	{CLIPVision, "CLIP vision", "clip_vision", "clip_vision"},
	{ControlNet, "ControlNet", "controlnet", "ControlNet"},
	{Embedding, "Embedding", "embeddings", "embeddings"},
	{Upscaler, "Upscaler", "upscale_models", "ESRGAN"},
	{IPAdapter, "IP-Adapter", "ipadapter", "ipadapter"},
	{StyleModel, "Style model", "style_models", "style_models"},
	{Hypernetwork, "Hypernetwork", "hypernetworks", "hypernetworks"},
	{MotionModule, "Motion module", "animatediff_models", "animatediff"},
	{LLM, "LLM", "LLM", "LLM"},
	{Detection, "Detection", "ultralytics", "detection"},
	{AudioEncoder, "Audio encoder", "audio_encoders", "audio_encoders"},
	{ModelPatch, "Model patch", "model_patches", "model_patches"},
	{Other, "Other", "other", "other"},
}

// folders is the table read by profile and kind: a profile's column.
var folders = func() map[Profile]map[Kind]string {
	m := map[Profile]map[Kind]string{ComfyUI: {}, Forge: {}}
	for _, k := range kinds {
		m[ComfyUI][k.Kind], m[Forge][k.Kind] = k.Comfy, k.Forge
	}
	return m
}()

// Detect reads a models folder's subfolder names and says which profile they
// follow. Only names one profile has and the other doesn't count, ignoring
// case as Windows does: "loras" is ComfyUI's, "Lora" Forge's, "vae" either.
// known reports whether any name is a kind folder of either profile; profile
// is "" when known is false or the names don't lean either way.
func Detect(names []string) (profile Profile, known bool) {
	var comfy, forge int
	for _, n := range names {
		c, f := has(ComfyUI, n), has(Forge, n)
		known = known || c || f
		switch {
		case c && !f:
			comfy++
		case f && !c:
			forge++
		}
	}
	switch {
	case comfy > forge:
		return ComfyUI, known
	case forge > comfy:
		return Forge, known
	}
	return "", known
}

func has(p Profile, name string) bool {
	for _, f := range folders[p] {
		if strings.EqualFold(f, name) {
			return true
		}
	}
	return false
}

// Known reports whether k is one of the kinds.
func Known(k Kind) bool {
	for _, l := range kinds {
		if l.Kind == k {
			return true
		}
	}
	return false
}

// Label is a kind's name for people ("LoRA", "Text encoder"); an unknown kind
// keeps its own spelling.
func Label(k Kind) string {
	for _, l := range kinds {
		if l.Kind == k {
			return l.Label
		}
	}
	return string(k)
}

// InWords is a kind's name inside a sentence: "checkpoint", but "LoRA".
func InWords(k Kind) string {
	l := Label(k)
	word, _, _ := strings.Cut(l, " ")
	if len(word) > 1 && strings.ToLower(word[1:]) == word[1:] {
		return strings.ToLower(l[:1]) + l[1:]
	}
	return l
}

// aliases are other names people and other tools give kind folders
// (docs/spec.md, § 6 "Layouts"), squashed. Stability Matrix's shared Models
// folder brings the singular "Hypernetwork", its IP-Adapter, upscaler and
// detection folders, and TAESD's approximate VAEs.
var aliases = map[string]Kind{
	"unet": DiffusionModel, "lycoris": LoRA, "lyco": LoRA, "locon": LoRA, "clip": TextEncoder,
	"textualinversion": Embedding, "realesrgan": Upscaler, "swinir": Upscaler, "bsrgan": Upscaler,
	"scunet": Upscaler, "ldsr": Upscaler, "t2iadapter": ControlNet, "ipadapters15": IPAdapter,
	"ipadaptersxl": IPAdapter, "hypernetwork": Hypernetwork, "vaeapprox": VAE, "approxvae": VAE,
	"sams": Detection, "afterdetailer": Detection, "adetailer": Detection,
}

// KindOfFolder says which kind a folder of this name holds in either profile,
// or by an alias, ignoring case, spaces, "-" and "_": Stability Matrix's
// "DiffusionModels" is ComfyUI's "diffusion_models". Forge's
// "Stable-diffusion" holds checkpoints and diffusion models alike; it answers
// checkpoint.
func KindOfFolder(name string) (Kind, bool) {
	if k, ok := kindByName(name); ok {
		return k, true
	}
	k, ok := aliases[squash(name)]
	return k, ok
}

// kindByName is the kind whose folder is named so in either profile.
func kindByName(name string) (Kind, bool) {
	n := squash(name)
	for _, k := range kinds {
		if squash(folders[ComfyUI][k.Kind]) == n || squash(folders[Forge][k.Kind]) == n {
			return k.Kind, true
		}
	}
	return "", false
}

// KindFolder is a kind, its name, and the folder a profile keeps it in.
type KindFolder struct {
	Kind   Kind   `json:"kind"`
	Label  string `json:"label"`
	Folder string `json:"folder"`
}

// Folders lists every kind with profile's folder for it.
func Folders(p Profile) []KindFolder {
	out := make([]KindFolder, len(kinds))
	for i, k := range kinds {
		out[i] = KindFolder{Kind: k.Kind, Label: k.Label, Folder: folders[p][k.Kind]}
	}
	return out
}

// queryAliases are names people type for a kind in a query beside its
// folders' (docs/spec.md, § 6 "Searching").
var queryAliases = map[string]Kind{"ckpt": Checkpoint, "ti": Embedding}

// KindNamed reads a kind as a person names it: its id ("diffusion_model"),
// its label ("Diffusion model"), either layout's folder ("loras", "Lora")
// or an alias ("ckpt", "lycoris", "unet", "esrgan"), ignoring case, spaces
// and "-" or "_".
func KindNamed(name string) (Kind, bool) {
	n := squash(name)
	if n == "" {
		return "", false
	}
	for _, k := range kinds {
		if squash(string(k.Kind)) == n || squash(k.Label) == n {
			return k.Kind, true
		}
	}
	if k, ok := queryAliases[n]; ok {
		return k, true
	}
	return KindOfFolder(n)
}

// squash lower-cases s and drops spaces, "-" and "_".
func squash(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case ' ', '-', '_':
			return -1
		}
		if 'A' <= r && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}
