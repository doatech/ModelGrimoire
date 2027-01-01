package classify

import (
	"strings"

	"github.com/doatech/modelgrimoire/internal/layout"
)

// The rules that read a kind from a header, first match wins (docs/spec.md,
// § 6 "Classification"). Tensor names are read once, into signs.

type signs struct {
	lora, controlNet, ipAdapter, vision, hypernetwork bool
	denoiser, vaeBeside, encoderBeside                bool
	vae, llm, audio, patch, textEncoder               bool
	embeddingNames                                    int // names an embedding's tensors have
	stringToParam                                     bool
}

var (
	// Besides these, LyCORIS' .hada_w1_a and .lokr_w1 mark a LoRA, and
	// input_hint_block a ControlNet.
	loraMarks       = []string{"lora_down", "lora_up", ".lora_a.", ".lora_b.", ".lora_A.", ".lora_B."}
	loraEnds        = []string{".lora_a", ".lora_b", ".lora_A", ".lora_B"} // MAGI-2's LoRAs end there, with no ".weight"
	loraPrefixes    = []string{"lora_unet_", "lora_te_", "lora_te1_", "lora_te2_"}
	controlNetMarks = []string{"control_model.", "controlnet_cond_embedding"}
	// The first blocks of the denoisers: Stable Diffusion's UNet, MMDiT
	// (SD 3), Flux and Hunyuan's double and single blocks, the
	// transformers of Qwen-Image, LTXV, HiDream, AuraFlow, Lumina, Wan and
	// MOSS-Image, Krea 2's text fusion and MiniMax H3's token refiner (their
	// blocks are plain "blocks."), and MAGI-2's adapters and blocks, whose
	// "layers.N.mlp" would read as a language model's.
	denoiserPrefixes = []string{"model.diffusion_model.", "diffusion_model.", "double_blocks.", "single_blocks.",
		"joint_blocks.", "input_blocks.", "time_embedding.", "transformer_blocks.", "single_transformer_blocks.",
		"double_stream_blocks.", "single_stream_blocks.", "double_layers.", "noise_refiner.", "patch_embedding.",
		"txtfusion.", "token_refiner.", "pre_adapter.", "block.layers."}
	vaePrefixes      = []string{"encoder.down", "decoder.up", "quant_conv", "post_quant_conv"}
	besidePrefixes   = []string{"cond_stage_model.", "conditioner.", "text_encoders.", "text_encoder."}
	textEncoderMarks = []string{"text_model.encoder.layers.", "encoder.block.0.layer."}
	visionMarks      = []string{"vision_model.encoder.layers.", "visual.transformer.resblocks."}
	// ComfyUI's model patches: Qwen-Image's block-wise ControlNet, USO's
	// SigLIP projector, Z-Image's ControlNet.
	patchNames = map[string]bool{"controlnet_blocks.0.y_rms.weight": true,
		"feature_embedder.mid_layer_norm.bias": true, "control_all_x_embedder.2-1.weight": true}
	embeddingNames = map[string]bool{"emb_params": true, "clip_l": true, "clip_g": true}
)

func readSigns(h *Header) signs {
	var s signs
	for _, t := range h.Tensors {
		n := t.Name
		// Most names carry no mark. A first look for a short part of the
		// marks, starting with a letter names seldom have, keeps a
		// checkpoint's thousands of names fast.
		s.lora = s.lora || strings.Contains(n, "lora") && (containsAny(n, loraMarks) || suffixAny(n, loraEnds) || prefixAny(n, loraPrefixes)) ||
			strings.Contains(n, "w1") && (strings.Contains(n, ".hada_w1_a") || strings.Contains(n, ".lokr_w1"))
		s.controlNet = s.controlNet || strings.Contains(n, "control") && containsAny(n, controlNetMarks) ||
			strings.Contains(n, "input_hint_block")
		s.ipAdapter = s.ipAdapter || strings.HasPrefix(n, "image_proj.") || strings.HasPrefix(n, "ip_adapter.")
		s.vision = s.vision || strings.Contains(n, "vis") && containsAny(n, visionMarks)
		s.hypernetwork = s.hypernetwork || strings.Contains(n, "model.linear1") || n == "layer_structure"
		if prefixAny(n, denoiserPrefixes) {
			s.denoiser = true
			continue
		}
		// A checkpoint keeps its VAE under a prefix, which a VAE alone may too.
		vae := strings.TrimPrefix(strings.TrimPrefix(n, "first_stage_model."), "vae.")
		s.vae = s.vae || prefixAny(vae, vaePrefixes)
		s.vaeBeside = s.vaeBeside || vae != n
		te := strings.Contains(n, "encoder.") && containsAny(n, textEncoderMarks)
		s.textEncoder = s.textEncoder || te
		s.encoderBeside = s.encoderBeside || te || prefixAny(n, besidePrefixes)
		s.llm = s.llm || llmLayer(n)
		s.audio = s.audio || strings.Contains(n, "xtractor.conv_layers.") || strings.HasPrefix(n, "wav2vec2.") ||
			strings.Contains(n, "positions") && strings.Contains(n, "encoder.embed_positions")
		s.patch = s.patch || patchNames[n]
		if embeddingNames[n] || strings.HasPrefix(n, "string_to_param.") {
			s.embeddingNames++
		}
		s.stringToParam = s.stringToParam || n == "string_to_param"
	}
	return s
}

// headerKind applies the rules; "" when none matches.
func headerKind(h *Header) (layout.Kind, string) {
	if _, ok := h.Meta["ss_network_module"]; ok {
		return layout.LoRA, "Its header has kohya LoRA metadata."
	}
	s := readSigns(h)
	switch {
	case s.lora:
		return layout.LoRA, "Its tensors are LoRA weights."
	case s.controlNet:
		return layout.ControlNet, "Its tensors are a ControlNet's."
	case s.ipAdapter:
		return layout.IPAdapter, "Its tensors are an IP-Adapter's."
	case s.vision && !s.denoiser && !s.llm: // a checkpoint or a language model may hold one
		return layout.CLIPVision, "Its tensors are a vision encoder's."
	case s.hypernetwork:
		return layout.Hypernetwork, "Its tensors are a hypernetwork's."
	case s.denoiser && (s.vaeBeside || s.encoderBeside):
		return layout.Checkpoint, "Its tensors hold a denoiser with its VAE or text encoder."
	case s.denoiser:
		return layout.DiffusionModel, "Its tensors hold only a denoiser."
	case s.vae:
		return layout.VAE, "Its tensors are a VAE's."
	case s.llm:
		return layout.LLM, "Its tensors are a language model's."
	case s.audio:
		return layout.AudioEncoder, "Its tensors are an audio encoder's."
	case s.patch:
		return layout.ModelPatch, "Its tensors are a known model patch's."
	case s.textEncoder:
		return layout.TextEncoder, "Its tensors are a text encoder's."
	case h.Format == Safetensors && len(h.Tensors) <= 2 && s.embeddingNames == len(h.Tensors) && len(h.Tensors) > 0,
		h.Format == Pickle && s.stringToParam:
		return layout.Embedding, "It holds an embedding's vectors."
	}
	if h.Format == GGUF {
		switch arch := h.Meta["general.architecture"]; {
		case ggufImage[arch]:
			return layout.DiffusionModel, "Its GGUF architecture is " + arch + ", an image or video model."
		case ggufText[arch]:
			return layout.TextEncoder, "Its GGUF architecture is " + arch + ", a text encoder."
		case arch != "":
			return layout.LLM, "Its GGUF architecture is " + clip(arch, 64) + ", a language model."
		}
	}
	return "", ""
}

// GGUF architectures of image and video models and text encoders; any other
// is a language model's.
var (
	ggufImage = map[string]bool{"flux": true, "sd1": true, "sd2": true, "sd3": true, "sdxl": true, "aura": true,
		"hidream": true, "cosmos": true, "ltxv": true, "hyvid": true, "hunyuan": true, "wan": true, "lumina2": true,
		"qwen_image": true, "chroma": true, "mochi": true, "cogvideox": true, "pixart": true, "kolors": true,
		"moss_image": true}
	ggufText = map[string]bool{"t5": true, "t5encoder": true, "umt5": true, "clip": true, "clip_l": true, "clip_g": true}
)

// llmLayer finds a language model's "layers.N.self_attn" or "layers.N.mlp"
// at the start of a name or after "model.", not inside an encoder or
// decoder as CLIP and Whisper have them.
func llmLayer(n string) bool {
	for i := 0; ; {
		j := strings.Index(n[i:], "layers.")
		if j < 0 {
			return false
		}
		at := i + j
		i = at + len("layers.")
		if at > 0 && (n[at-1] != '.' || strings.HasSuffix(n[:at], "encoder.") || strings.HasSuffix(n[:at], "decoder.")) {
			continue
		}
		rest := n[i:]
		k := 0
		for k < len(rest) && rest[k] >= '0' && rest[k] <= '9' {
			k++
		}
		if k > 0 && k < len(rest) && rest[k] == '.' &&
			(strings.HasPrefix(rest[k+1:], "self_attn") || strings.HasPrefix(rest[k+1:], "mlp")) {
			return true
		}
	}
}

func containsAny(s string, subs []string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func prefixAny(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func suffixAny(s string, suffixes []string) bool {
	for _, x := range suffixes {
		if strings.HasSuffix(s, x) {
			return true
		}
	}
	return false
}
