package classify

import (
	"strings"
	"testing"

	"github.com/doatech/modelgrimoire/internal/layout"
)

func TestClassify(t *testing.T) {
	lora := func(t *testing.T) *Header {
		return st(t, map[string]string{"ss_network_module": "networks.lora", "ss_base_model_version": "sdxl_base_v1-0"},
			names("lora_unet_x.lora_down.weight")...)
	}
	flux := func(t *testing.T) *Header { return st(t, nil, names("double_blocks.0.img_attn.qkv.weight")...) }
	qwen := func(t *testing.T) *Header { return st(t, nil, names("model.layers.0.self_attn.q_proj.weight")...) }
	// As ComfyUI's files of 2026's models name their tensors (Comfy-Org/Krea-2,
	// Comfy-Org/MOSS-Image): no metadata, no prefix.
	krea2 := func(t *testing.T) *Header {
		return st(t, nil, names("blocks.0.attn.qkv.weight", "first.weight", "tmlp.0.weight", "txtfusion.layerwise_blocks.0.attn.qkv.weight")...)
	}
	krea2LoRA := func(t *testing.T) *Header {
		return st(t, nil, names("transformer.transformer_blocks.0.attn.to_q.lora_A.weight",
			"transformer.text_fusion.layerwise_blocks.0.attn.to_q.lora_B.weight")...)
	}
	moss := func(t *testing.T) *Header {
		return st(t, nil, names("final_linear_video.weight", "layers.0.attention.qkv.weight", "time_embedding.0.weight", "text_embedder.blocks.0.weight")...)
	}
	h3 := func(t *testing.T) *Header { // Comfy-Org/MiniMax-H3-Image
		return st(t, nil, names("blocks.0.attn.qkv_proj.weight", "condition_proj.weight", "token_refiner.blocks.0.attn.qkv_proj.weight")...)
	}
	magi2 := func(t *testing.T) *Header { // Alissonerdx/MAGI-2-ComfyUI, and its LoRAs below
		return st(t, nil, names("block.layers.0.attention.linear_qkv.weight_codebook", "block.layers.0.mlp.down_proj.weight_codebook",
			"pre_adapter.video_embedder.weight")...)
	}
	magi2Shard := func(t *testing.T) *Header { return st(t, nil, names("block.layers.2.mlp.moe_mlp.router.weight")...) }
	magi2LoRA := func(t *testing.T) *Header {
		return st(t, nil, names("block.layers.2.mlp.shared_down_proj.lora_A", "block.layers.2.mlp.shared_down_proj.lora_B")...)
	}
	qwen3VL := func(t *testing.T) *Header {
		return st(t, nil, names("model.language_model.layers.0.self_attn.q_proj.weight", "model.visual.blocks.0.attn.qkv.weight")...)
	}
	none := func(*testing.T) *Header { return nil }
	cases := []struct {
		name      string
		header    func(t *testing.T) *Header
		in        Input
		kind      layout.Kind
		from      string
		disagrees bool
		reason    string // a part of it
	}{
		{"the header alone", lora, Input{}, layout.LoRA, FromHeader, false, "kohya"},
		{"the header and the service agree", lora, Input{ServiceKind: layout.LoRA}, layout.LoRA, FromHeader, false, "kohya"},
		{"the header wins a disagreement", lora, Input{ServiceKind: layout.Checkpoint}, layout.LoRA, FromHeader, true,
			"but the service labels it checkpoint"},
		{"a checkpoint label covers a diffusion model", flux, Input{ServiceKind: layout.Checkpoint}, layout.DiffusionModel, FromHeader, false, "only a denoiser"},
		{"a diffusion model label doesn't cover a checkpoint", func(t *testing.T) *Header {
			return st(t, nil, names("model.diffusion_model.x", "first_stage_model.decoder.up.0.x")...)
		}, Input{ServiceKind: layout.DiffusionModel}, layout.Checkpoint, FromHeader, true, "labels it diffusion model"},
		{"a language model the service calls a text encoder", qwen, Input{ServiceKind: layout.TextEncoder}, layout.TextEncoder, FromService, false, "labels it text encoder"},
		{"a language model in a text encoder folder", qwen, Input{Folder: "text_encoders"}, layout.TextEncoder, FromFolder, false, "text_encoders folder"},
		{"a language model the service calls a LoRA", qwen, Input{ServiceKind: layout.LoRA}, layout.LLM, FromHeader, true, "language model's"},
		{"the folder doesn't argue with a header", lora, Input{Folder: "checkpoints"}, layout.LoRA, FromHeader, false, "kohya"},
		{"the service without a header", none, Input{ServiceKind: layout.Upscaler, Folder: "loras"}, layout.Upscaler, FromService, false, "labels it upscaler"},
		{"a header that says nothing", func(t *testing.T) *Header { return st(t, nil, names("model.0.weight")...) },
			Input{ServiceKind: layout.Upscaler}, layout.Upscaler, FromService, false, "upscaler"},
		{"the folder", none, Input{Folder: "models/Lora/characters", Name: "vae.safetensors"}, layout.LoRA, FromFolder, false, "Lora folder"},
		{"the deepest kind folder", none, Input{Folder: "loras/vae"}, layout.VAE, FromFolder, false, "vae folder"},
		{"an alias", none, Input{Folder: "unet"}, layout.DiffusionModel, FromFolder, false, "unet folder"},
		{"the file name", none, Input{Folder: "downloads", Name: "4x-UltraSharp.pth"}, layout.Upscaler, FromName, false, "file name says upscaler"},
		{"a LoRA's name", none, Input{Name: "pixel-art-xl-lora.safetensors"}, layout.LoRA, FromName, false, "LoRA"},
		{"Flux's VAE by name", none, Input{Name: "ae.safetensors"}, layout.VAE, FromName, false, "VAE"},
		{"nothing", none, Input{Name: "model.safetensors"}, layout.Other, "", false, "Nothing"},
		{"Krea 2 alone", krea2, Input{Name: "krea2_turbo_fp8_scaled.safetensors"}, layout.DiffusionModel, FromHeader, false, "only a denoiser"},
		{"a Krea 2 LoRA", krea2LoRA, Input{Name: "krea2_neondrip.safetensors"}, layout.LoRA, FromHeader, false, "LoRA weights"},
		{"MOSS-Image alone", moss, Input{Name: "moss_image_sft_bf16.safetensors"}, layout.DiffusionModel, FromHeader, false, "only a denoiser"},
		{"MiniMax H3 Image alone", h3, Input{Name: "minimax_h3_image_pruned_int8_convrot.safetensors"}, layout.DiffusionModel, FromHeader, false, "only a denoiser"},
		{"MAGI-2 alone", magi2, Input{Name: "magi2_qtip_15_mix.safetensors"}, layout.DiffusionModel, FromHeader, false, "only a denoiser"},
		{"a later part of MAGI-2", magi2Shard, Input{Name: "model-00004-of-00041.safetensors"}, layout.DiffusionModel, FromHeader, false, "only a denoiser"},
		{"a MAGI-2 LoRA", magi2LoRA, Input{Name: "magi2_dmd2_v4_g0120.safetensors"}, layout.LoRA, FromHeader, false, "LoRA weights"},
		{"Krea 2's text encoder, a vision-language model", qwen3VL, Input{Folder: "text_encoders"}, layout.TextEncoder, FromFolder, false, "text_encoders folder"},
		{"Stability Matrix's folder for diffusion models", none, Input{Folder: "DiffusionModels/Krea2"}, layout.DiffusionModel, FromFolder, false, "DiffusionModels folder"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.in.Header = c.header(t)
			r := Classify(c.in)
			if r.Kind != c.kind || r.From != c.from || r.Disagrees != c.disagrees {
				t.Fatalf("got %s from %q, disagrees %v (%s); want %s from %q, disagrees %v",
					r.Kind, r.From, r.Disagrees, r.Reason, c.kind, c.from, c.disagrees)
			}
			if !strings.Contains(r.Reason, c.reason) || !strings.HasSuffix(r.Reason, ".") {
				t.Fatalf("reason %q, want it to say %q", r.Reason, c.reason)
			}
			if r.ServiceKind != c.in.ServiceKind {
				t.Fatalf("service kind %q, want %q", r.ServiceKind, c.in.ServiceKind)
			}
		})
	}
}

func TestClassifyKeepsBothReadings(t *testing.T) {
	h := st(t, nil, names("lora_unet_x.lora_down.weight")...)
	r := Classify(Input{Header: h, ServiceKind: layout.Embedding})
	if r.HeaderKind != layout.LoRA || r.ServiceKind != layout.Embedding || !r.Disagrees {
		t.Fatalf("%+v", r)
	}
}

func TestClassifyBase(t *testing.T) {
	kohya := st(t, map[string]string{"ss_network_module": "networks.lora", "ss_base_model_version": "sd_v1",
		"modelspec.architecture": "stable-diffusion-xl-v1-base/lora"}, names("x.lora_down.weight")...)
	spec := st(t, map[string]string{"modelspec.architecture": "flux-1-dev/lora"}, names("x.lora_down.weight")...)
	gguf := headerOf(t, ggufHead(3, []kv{{"general.architecture", gString, "wan"}}, nil), -1, "x.gguf")
	llama := headerOf(t, ggufHead(3, []kv{{"general.architecture", gString, "llama"}}, nil), -1, "x.gguf")
	// vantagewithai/Krea-2-Turbo-GGUF names qwen_image as its architecture;
	// its tensors are Krea 2's. unsloth/MOSS-Image-SFT-GGUF names its own.
	krea2GGUF := headerOf(t, ggufHead(3, []kv{{"general.architecture", gString, "qwen_image"}},
		[]ggufTensor{{"blocks.0.attn.qknorm.knorm.scale", 0, []uint64{128}}, {"txtfusion.layerwise_blocks.0.attn.qkv.weight", 0, []uint64{4, 4}}}), -1, "krea2_turbo-Q4_K_M.gguf")
	mossGGUF := headerOf(t, ggufHead(3, []kv{{"general.architecture", gString, "moss_image"}},
		[]ggufTensor{{"final_linear_video.weight", 0, []uint64{4, 4}}}), -1, "MOSS-Image-SFT-Q4_K_M.gguf")
	krea2LoRA := st(t, nil, names("transformer.text_fusion.layerwise_blocks.0.attn.to_q.lora_A.weight")...)
	flux3 := st(t, nil, names("content_mode_blocks.image.0.q_proj.weight", "single_blocks.0.q_proj.weight")...) // black-forest-labs/flux-3-image-klein-comfy
	flux3LoRA := st(t, nil, names("transformer.mode_blocks.image.0.attn.to_q.lora_A.weight")...)
	moss := st(t, nil, names("final_linear_video.weight", "layers.0.proj.ffn_up_gate.weight")...) // Comfy-Org/MOSS-Image
	mossLoRA := st(t, nil, names("layers.0.proj.ffn_up_gate.lora_A.weight")...)
	h3LoRA := st(t, map[string]string{"ss_base_model_version": "minimax_h3_image"}, names("diffusion_model.blocks.0.attn.qkv_proj.lora_A.weight")...)
	magi2 := st(t, nil, names("block.layers.0.attention.sinks", "pre_adapter.video_embedder.weight")...)
	cases := []struct {
		name     string
		in       Input
		base     string
		baseFrom string
	}{
		{"the service first", Input{Header: kohya, ServiceBase: "SDXL 1.0", SidecarBase: "Pony"}, "SDXL", FromService},
		{"the service's Other says nothing", Input{Header: kohya, ServiceBase: "Other", SidecarBase: "Pony"}, "Pony", FromSidecar},
		{"other tools' files next", Input{Header: kohya, SidecarBase: "Illustrious"}, "Illustrious", FromSidecar},
		{"kohya before modelspec", Input{Header: kohya}, "SD 1.5", FromHeader},
		{"modelspec", Input{Header: spec}, "Flux.1 D", FromHeader},
		{"GGUF", Input{Header: gguf}, "Wan 2.x", FromHeader},
		{"a language model's architecture isn't a base", Input{Header: llama}, "", ""},
		{"a base subfolder", Input{Folder: "loras/SDXL/characters"}, "SDXL", FromFolder},
		{"the header before the folder", Input{Header: spec, Folder: "loras/SDXL"}, "Flux.1 D", FromHeader},
		{"a subfolder only counts under a kind folder", Input{Folder: "SDXL/loras"}, "", ""},
		{"a subfolder that only starts like a base", Input{Folder: "loras/sdxl_characters"}, "", ""},
		{"an unknown service base is kept", Input{ServiceBase: "  My  Base\x00 "}, "My Base", FromService},
		{"Krea 2 by its tensors, whatever its GGUF says", Input{Header: krea2GGUF}, "Krea 2", FromHeader},
		{"a Krea 2 LoRA by its tensors", Input{Header: krea2LoRA}, "Krea 2", FromHeader},
		{"Flux.3 by its tensors", Input{Header: flux3}, "Flux.3", FromHeader},
		{"a Flux.3 LoRA by its tensors", Input{Header: flux3LoRA}, "Flux.3", FromHeader},
		{"MOSS-Image by its tensors", Input{Header: moss}, "MOSS-Image", FromHeader},
		{"a MOSS-Image LoRA by its tensors", Input{Header: mossLoRA}, "MOSS-Image", FromHeader},
		{"a MiniMax H3 Image LoRA", Input{Header: h3LoRA}, "MiniMax H3 Image", FromHeader},
		{"MAGI-2 by its tensors", Input{Header: magi2}, "MAGI-2", FromHeader},
		{"MOSS-Image's GGUF", Input{Header: mossGGUF}, "MOSS-Image", FromHeader},
		{"MOSS-Image by its repository", Input{ServiceBase: "OpenMOSS-Team/MOSS-Image-Base"}, "MOSS-Image", FromService},
		{"a Krea 2 folder in Stability Matrix's", Input{Folder: "DiffusionModels/Krea2"}, "Krea 2", FromFolder},
		{"a Qwen-Image folder", Input{Folder: "diffusion_models/Qwen-Image"}, "Qwen-Image", FromFolder},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := Classify(c.in)
			if r.Base != c.base || r.BaseFrom != c.baseFrom {
				t.Fatalf("base %q from %q, want %q from %q", r.Base, r.BaseFrom, c.base, c.baseFrom)
			}
		})
	}
}

func TestFoldBase(t *testing.T) {
	cases := map[string][]string{
		"SD 1.5": {"sd15", "SD 1.5", "sd1.5", "SD 1.4", "SD 1.5 LCM", "SD 1.5 Hyper", "sd_v1", "stable-diffusion-v1/lora", "sd1", "runwayml/stable-diffusion-v1-5"},
		"SD 2.x": {"SD 2.1", "SD 2.0 768", "SD 2.1 Unclip", "sd_v2", "stable-diffusion-v2-768-v"},
		"SDXL": {"SDXL 1.0", "SDXL Turbo", "SDXL Lightning", "SDXL Hyper", "sdxl_base_v1-0", "stable-diffusion-xl-v1-base/lora", "sdxl", "SDXL",
			"stabilityai/stable-diffusion-xl-base-1.0"},
		"Pony":             {"Pony", "pony", "ponyDiffusionV6XL"},
		"Pony V7":          {"Pony V7"},
		"Illustrious":      {"Illustrious", "illustrious_xl"},
		"NoobAI":           {"NoobAI", "noobai"},
		"SD 3":             {"SD 3", "sd3", "stable-diffusion-v3-medium"},
		"SD 3.5":           {"SD 3.5"},
		"SD 3.5 Medium":    {"SD 3.5 Medium"},
		"SD 3.5 Large":     {"SD 3.5 Large", "SD 3.5 Large Turbo", "stable-diffusion-v3.5-large/lora", "stabilityai/stable-diffusion-3.5-large"},
		"Flux.1":           {"flux", "flux1", "Flux.1"},
		"Flux.1 D":         {"Flux.1 D", "flux-1-dev/lora", "Flux.1-dev", "flux1-dev", "black-forest-labs/FLUX.1-dev"},
		"Flux.1 S":         {"Flux.1 S", "flux-1-schnell"},
		"Flux.1 Kontext":   {"Flux.1 Kontext", "flux-1-kontext-dev"},
		"Flux.1 Krea":      {"Flux.1 Krea"},
		"Flux.2":           {"Flux.2 D", "flux2", "Flux.2 Klein", "black-forest-labs/FLUX.2-dev", "flux2-klein-9b"},
		"Flux.3":           {"Flux.3", "Flux.3 Klein", "Flux.3 Klein-base", "flux3", "black-forest-labs/flux-3-image-klein"},
		"Flux.3 Video":     {"Flux 3 Video"},
		"Flux.4":           {"Flux.4"},
		"MiniMax H3":       {"MiniMax H3", "MiniMaxAI/MiniMax-H3"},
		"MiniMax H3 Image": {"MiniMax H3 Image", "minimax_h3_image", "MiniMaxAI/MiniMax-H3-Image"},
		"MAGI-2":           {"MAGI-2", "magi2", "sand-ai/MAGI-2", "sand-ai/MAGI-2-Preview"},
		"MAGI-2.5":         {"MAGI-2.5"},
		"Krea 2":           {"Krea 2", "krea2", "krea/Krea-2-Raw", "Krea-2-Turbo", "Krea 2 Turbo"},
		"MOSS-Image":       {"MOSS-Image", "moss_image", "OpenMOSS-Team/MOSS-Image-SFT", "MOSS Image Base"},
		"Z-Image":          {"Z-Image", "Z-Image Turbo", "Tongyi-MAI/Z-Image-Turbo", "z_image"},
		"Hunyuan Image":    {"HunyuanImage", "tencent/HunyuanImage-3.0", "Hunyuan Image 2.1"},
		"HiDream":          {"HiDream", "hidream"},
		"Hunyuan Video":    {"Hunyuan Video", "hunyuan", "hyvid"},
		"Hunyuan DiT":      {"Hunyuan 1", "HunyuanDiT"},
		"Wan 2.x":          {"wan", "Wan"},
		"Wan 2.1":          {"Wan Video 14B t2v", "Wan Video 14B i2v 720p", "Wan Video 1.3B t2v", "Wan 2.1"},
		"Wan 2.2":          {"Wan Video 2.2 I2V-A14B", "Wan Video 2.2 T2V-A14B", "wan2.2", "Wan-AI/Wan2.2-T2V-A14B"},
		"Wan 2.2 5B":       {"Wan Video 2.2 TI2V-5B"},
		"Wan 2.5":          {"Wan Video 2.5 T2V"},
		"LTXV":             {"LTXV", "ltxv", "LTX-Video"},
		"Qwen-Image":       {"Qwen", "qwen_image", "Qwen-Image", "Qwen/Qwen-Image", "Qwen/Qwen-Image-2.1", "Qwen-Image-2.1-Turbo"},
		"Chroma":           {"Chroma", "chroma"},
		"Lumina":           {"Lumina", "lumina2"},
		"PixArt":           {"PixArt a", "PixArt E"},
		"AuraFlow":         {"AuraFlow", "aura"},
		"Kolors":           {"Kolors"},
		"CogVideoX":        {"CogVideoX"},
		"Mochi":            {"Mochi"},
		"SVD":              {"SVD", "SVD XT", "stable-video-diffusion"},
		"":                 {"", "Other", "unknown", " "},
		"Cosmos":           {"Cosmos"},
		"qwen2":            {"qwen2"},
	}
	for want, spellings := range cases {
		for _, s := range spellings {
			if got := FoldBase(s); got != want {
				t.Errorf("FoldBase(%q) = %q, want %q", s, got, want)
			}
			if got := FoldBase(FoldBase(s)); got != want {
				t.Errorf("FoldBase isn't stable for %q: %q", s, got)
			}
		}
	}
}

func TestBaseFolder(t *testing.T) {
	cases := map[string]string{
		"SDXL 1.0": "SDXL", "SD 1.5": "SD1.5", "sd15": "SD1.5", "Pony": "Pony", "Illustrious": "Illustrious",
		"Flux.1 D": "Flux", "flux-1-schnell": "Flux", "Wan Video 2.2 TI2V-5B": "Wan", "SD 3.5 Large": "SD3.5",
		"Qwen": "Qwen-Image", "My: Base?": "My Base", "Odd.": "Odd", "": "",
		"krea/Krea-2-Turbo": "Krea2", "OpenMOSS-Team/MOSS-Image-SFT": "MOSS-Image", "Z-Image Turbo": "Z-Image", "Flux.2 Klein": "Flux2",
		"Flux.3 Klein": "Flux3", "MiniMaxAI/MiniMax-H3-Image": "MiniMax-H3-Image",
		"Qwen/Qwen3-0.6B": "Qwen3-0.6B", "someone/my-base": "my-base",
	}
	for in, want := range cases {
		if got := BaseFolder(in); got != want {
			t.Errorf("BaseFolder(%q) = %q, want %q", in, got, want)
		}
	}
	for label, folder := range baseFolders {
		if got := BaseFolder(label); got != folder {
			t.Errorf("BaseFolder(%q) = %q, want %q", label, got, folder)
		}
		if got := FoldBase(label); got != label {
			t.Errorf("label %q folds to %q", label, got)
		}
		if b, ok := isBaseName(folder); !ok || baseFolders[b] != folder {
			t.Errorf("folder %q isn't read back as a base: %q", folder, b)
		}
	}
}

func TestNameKind(t *testing.T) {
	cases := map[string]layout.Kind{
		"ip-adapter_sd15.safetensors":        layout.IPAdapter,
		"control_v11p_sd15_canny.pth":        layout.ControlNet,
		"clip_vision_g.safetensors":          layout.CLIPVision,
		"sdxl_vae.safetensors":               layout.VAE,
		"RealESRGAN_x4plus.pth":              layout.Upscaler,
		"t5xxl_fp16.safetensors":             layout.TextEncoder,
		"clip_l.safetensors":                 layout.TextEncoder,
		"mm_sd_v15_v2.ckpt":                  layout.MotionModule,
		"face_yolov8m.pt":                    layout.Detection,
		"flux1-dev.safetensors":              "",
		"aesthetic.safetensors":              "",
		"my_lora_v2.safetensors":             layout.LoRA,
		"juggernautXL_v9Rdphoto2Lightning.x": "",
	}
	for name, want := range cases {
		if got := nameKind(name); got != want {
			t.Errorf("nameKind(%q) = %q, want %q", name, got, want)
		}
	}
}
