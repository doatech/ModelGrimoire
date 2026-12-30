package layout

import (
	"reflect"
	"slices"
	"testing"
)

func TestFolderForPrefersWhatIsThere(t *testing.T) {
	for _, tc := range []struct {
		profile Profile
		kind    Kind
		subs    []string
		want    string
	}{
		{ComfyUI, LoRA, nil, "loras"},
		{ComfyUI, LoRA, []string{"Loras"}, "Loras"},
		{ComfyUI, LoRA, []string{"lycoris", "checkpoints"}, "lycoris"},
		{ComfyUI, DiffusionModel, []string{"unet"}, "unet"},
		{ComfyUI, DiffusionModel, []string{"unet", "diffusion_models"}, "diffusion_models"},
		{ComfyUI, Upscaler, []string{"ESRGAN"}, "ESRGAN"},
		{Forge, LoRA, []string{"loras"}, "loras"},
		{Forge, LoRA, nil, "Lora"},
		{Forge, DiffusionModel, []string{"Stable-diffusion"}, "Stable-diffusion"},
		{ComfyUI, VAE, []string{"loras"}, "vae"},
		// Either profile's folder, however it is spelled, before an alias;
		// a diffusion model's own folder before Forge's shared one.
		{Forge, LoRA, []string{"LyCORIS", "Lora"}, "Lora"},
		{ComfyUI, TextEncoder, []string{"clip", "TextEncoders"}, "TextEncoders"},
		{Forge, DiffusionModel, []string{"StableDiffusion", "DiffusionModels"}, "DiffusionModels"},
		{Forge, DiffusionModel, []string{"Stable-diffusion", "diffusion_models"}, "diffusion_models"},
		{Forge, DiffusionModel, []string{"diffusion_models", "Stable-diffusion"}, "diffusion_models"},
		{Forge, DiffusionModel, []string{"Stable-diffusion", "unet"}, "unet"},
		{Forge, DiffusionModel, []string{"stable-diffusion"}, "stable-diffusion"},
		{Forge, Checkpoint, []string{"Stable-diffusion", "checkpoints"}, "Stable-diffusion"},
		{ComfyUI, DiffusionModel, []string{"StableDiffusion"}, "StableDiffusion"},
		{ComfyUI, Checkpoint, []string{"StableDiffusion"}, "StableDiffusion"},
	} {
		if got := FolderFor(tc.profile, tc.kind, tc.subs); got != tc.want {
			t.Errorf("FolderFor(%s, %s, %q) = %q, want %q", tc.profile, tc.kind, tc.subs, got, tc.want)
		}
	}
}

// stabilityMatrix is Stability Matrix's shared Models folder as it makes it:
// a folder for each of its SharedFolderType names (StabilityMatrix.Core,
// Models/SharedFolderType.cs and Helper/SharedFolders.cs).
var stabilityMatrix = []string{"AfterDetailer", "ApproxVAE", "AudioEncoders", "BackgroundRemoval", "BSRGAN",
	"ClipVision", "Codeformer", "ControlNet", "DeepDanbooru", "DiffusionModels", "Diffusers", "Embeddings", "ESRGAN",
	"GFPGAN", "GLIGEN", "Hypernetwork", "IpAdapter", "IpAdapters15", "IpAdaptersXl", "Karlo", "LDSR", "Lora",
	"LyCORIS", "ModelPatches", "PromptExpansion", "RealESRGAN", "Sams", "ScuNET", "StableDiffusion", "StyleModels",
	"SVD", "SwinIR", "T2IAdapter", "TextEncoders", "Ultralytics", "VAE"}

// Every kind lands in the folder Stability Matrix keeps it in, whichever
// profile the person chose; the three it has none for get the profile's.
func TestFolderForStabilityMatrixsSharedFolder(t *testing.T) {
	want := map[Kind]string{
		Checkpoint: "StableDiffusion", DiffusionModel: "DiffusionModels", LoRA: "Lora", VAE: "VAE",
		TextEncoder: "TextEncoders", CLIPVision: "ClipVision", ControlNet: "ControlNet", Embedding: "Embeddings",
		Upscaler: "ESRGAN", IPAdapter: "IpAdapter", StyleModel: "StyleModels", Hypernetwork: "Hypernetwork",
		Detection: "Ultralytics", AudioEncoder: "AudioEncoders", ModelPatch: "ModelPatches",
	}
	for _, p := range []Profile{Forge, ComfyUI} {
		for _, k := range kinds {
			w, ok := want[k.Kind]
			if !ok {
				w = folders[p][k.Kind]
			}
			if got := FolderFor(p, k.Kind, stabilityMatrix); got != w {
				t.Errorf("%s, %s: %q, want %q", p, k.Kind, got, w)
			}
		}
	}
	for name, k := range map[string]Kind{"LyCORIS": LoRA, "SwinIR": Upscaler, "IpAdaptersXl": IPAdapter, "Sams": Detection,
		"ApproxVAE": VAE, "T2IAdapter": ControlNet} {
		if got, ok := KindOfFolder(name); !ok || got != k {
			t.Errorf("KindOfFolder(%q) = %q, %v; want %q", name, got, ok, k)
		}
	}
	for _, name := range []string{"Diffusers", "Karlo", "GLIGEN", "GFPGAN", "Codeformer", "DeepDanbooru", "PromptExpansion", "BackgroundRemoval", "SVD"} {
		if got, ok := KindOfFolder(name); ok {
			t.Errorf("KindOfFolder(%q) = %q; it holds no kind of ours", name, got)
		}
	}
}

// The library's reasons rank above the layout's, in the spec's order, a
// remembered folder first whatever else is; a folder holding more of the same
// kind and base ranks above one holding fewer, never above the next reason.
func TestTheLibrarysReasonsRankInTheSpecsOrder(t *testing.T) {
	got := Rank([]Candidate{
		{"r1", "kind-only", []Reason{ReasonHoldsKind}, 0},
		{"r1", "layout", []Reason{ReasonLayout}, 0},
		{"r1", "holds-two", []Reason{ReasonHolds}, 2},
		{"r1", "holds-nine", []Reason{ReasonHolds}, 9},
		{"r1", "version", []Reason{ReasonVersion}, 0},
		{"r1", "before", []Reason{ReasonBefore}, 0},
		{"r2", "remembered", []Reason{ReasonRemembered}, 0},
		{"r1", "before", []Reason{ReasonLayout}, 0},
	})
	var order []string
	for _, c := range got {
		order = append(order, c.Path)
	}
	want := []string{"remembered", "before", "version", "holds-nine", "holds-two", "layout", "kind-only"}
	if !slices.Equal(order, want) {
		t.Fatalf("order %q, want %q", order, want)
	}
	if got[1].Reasons[0] != ReasonBefore || got[1].Reasons[1] != ReasonLayout {
		t.Fatalf("its reasons, best first: %q", got[1].Reasons)
	}
}

func TestRankAddsUpReasons(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cands []Candidate
		want  []Choice
	}{
		{"the layout's folder first", []Candidate{
			{"r1", "loras", []Reason{ReasonKind}, 0},
			{"r1", "loras/SDXL", []Reason{ReasonLayout}, 0},
		}, []Choice{{"r1", "loras/SDXL", 50, []Reason{ReasonLayout}}, {"r1", "loras", 10, []Reason{ReasonKind}}}},
		{"one folder named twice, case aside", []Candidate{
			{"r1", "loras/SDXL", []Reason{ReasonLayout}, 0},
			{"r1", "loras/sdxl", []Reason{ReasonBase, ReasonLayout}, 0},
			{"r1", "loras/SDXL", []Reason{ReasonLast}, 0},
		}, []Choice{{"r1", "loras/SDXL", 100, []Reason{ReasonLayout, ReasonBase}}}},
		{"a word of the name and the last download beat the layout", []Candidate{
			{"r1", "loras/SDXL", []Reason{ReasonLayout}, 0},
			{"r1", "loras/SDXL/moonlit", []Reason{ReasonNameWord}, 0},
			{"r1", "loras/SDXL/moonlit", []Reason{ReasonLast}, 0},
		}, []Choice{{"r1", "loras/SDXL/moonlit", 60, []Reason{ReasonNameWord, ReasonLast}}, {"r1", "loras/SDXL", 50, []Reason{ReasonLayout}}}},
		{"the same path in two library folders", []Candidate{
			{"r1", "loras", []Reason{ReasonKind}, 0}, {"r2", "loras", []Reason{ReasonLast}, 0},
		}, []Choice{{"r2", "loras", 20, []Reason{ReasonLast}}, {"r1", "loras", 10, []Reason{ReasonKind}}}},
		{"ties keep their order", []Candidate{
			{"r1", "a", []Reason{ReasonKind}, 0}, {"r1", "b", []Reason{ReasonKind}, 0},
		}, []Choice{{"r1", "a", 10, []Reason{ReasonKind}}, {"r1", "b", 10, []Reason{ReasonKind}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Rank(tc.cands); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Rank = %+v\nwant   %+v", got, tc.want)
			}
		})
	}
}

func TestWords(t *testing.T) {
	if got := Words("Moonlit_Lake-v3 (night).safetensors"); !slices.Equal(got, []string{"moonlit", "lake", "v3", "night"}) {
		t.Fatal(got)
	}
}
