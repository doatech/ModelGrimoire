package classify

import (
	"testing"

	"github.com/doatech/modelgrimoire/internal/layout"
)

// headerOf parses a header the test built, failing on an error.
func headerOf(t *testing.T, head []byte, size int64, name string) *Header {
	t.Helper()
	h, err := Parse(head, size, name)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return &h
}

func st(t *testing.T, meta map[string]string, tensors ...spec) *Header {
	t.Helper()
	head, size := safetensorsHead(meta, tensors...)
	return headerOf(t, head, size, "model.safetensors")
}

func TestRules(t *testing.T) {
	sd15 := []string{"model.diffusion_model.input_blocks.0.0.weight", "model.diffusion_model.out.2.weight",
		"first_stage_model.encoder.down.0.block.0.conv1.weight", "first_stage_model.decoder.up.0.block.0.conv1.weight",
		"cond_stage_model.transformer.text_model.encoder.layers.0.self_attn.k_proj.weight"}
	cases := []struct {
		name string
		h    func(t *testing.T) *Header
		kind layout.Kind
	}{
		// 1. kohya metadata, before any tensor rule.
		{"kohya metadata", func(t *testing.T) *Header {
			return st(t, map[string]string{"ss_network_module": "networks.lora"}, names("control_model.input_hint_block.0.weight")...)
		}, layout.LoRA},
		// 2. Tensor names.
		{"kohya LoRA names", func(t *testing.T) *Header {
			return st(t, nil, names("lora_unet_down_blocks_0_attentions_0_proj_in.lora_down.weight", "lora_unet_down_blocks_0_attentions_0_proj_in.alpha")...)
		}, layout.LoRA},
		{"PEFT LoRA", func(t *testing.T) *Header {
			return st(t, nil, names("transformer.single_transformer_blocks.0.attn.to_k.lora_A.weight", "transformer.single_transformer_blocks.0.attn.to_k.lora_B.weight")...)
		}, layout.LoRA},
		{"LoHa", func(t *testing.T) *Header { return st(t, nil, names("lycoris_unet_x.hada_w1_a")...) }, layout.LoRA},
		{"LoKr", func(t *testing.T) *Header { return st(t, nil, names("lycoris_unet_x.lokr_w1")...) }, layout.LoRA},
		{"a LoRA of a ControlNet is a LoRA", func(t *testing.T) *Header {
			return st(t, nil, names("control_model.input_blocks.1.lora_down.weight", "control_model.input_hint_block.0.weight")...)
		}, layout.LoRA},
		{"ControlNet", func(t *testing.T) *Header {
			return st(t, nil, names("control_model.input_blocks.0.0.weight", "control_model.input_hint_block.0.weight")...)
		}, layout.ControlNet},
		{"diffusers ControlNet before its UNet-like blocks", func(t *testing.T) *Header {
			return st(t, nil, names("time_embedding.linear_1.weight", "controlnet_cond_embedding.conv_in.weight")...)
		}, layout.ControlNet},
		{"IP-Adapter", func(t *testing.T) *Header {
			return st(t, nil, names("image_proj.proj.weight", "ip_adapter.1.to_k_ip.weight")...)
		}, layout.IPAdapter},
		{"CLIP vision", func(t *testing.T) *Header {
			return st(t, nil, names("vision_model.embeddings.patch_embedding.weight", "vision_model.encoder.layers.0.self_attn.k_proj.weight")...)
		}, layout.CLIPVision},
		{"a whole CLIP is CLIP vision", func(t *testing.T) *Header {
			return st(t, nil, names("text_model.encoder.layers.0.mlp.fc1.weight", "vision_model.encoder.layers.0.mlp.fc1.weight")...)
		}, layout.CLIPVision},
		{"a language model with eyes is a language model", func(t *testing.T) *Header {
			return st(t, nil, names("vision_tower.vision_model.encoder.layers.0.mlp.fc1.weight", "language_model.model.layers.0.self_attn.q_proj.weight")...)
		}, layout.LLM},
		{"a checkpoint with a vision encoder is a checkpoint", func(t *testing.T) *Header {
			return st(t, nil, names(append(sd15, "conditioner.embedders.0.open_clip.model.visual.transformer.resblocks.0.attn.in_proj_weight")...)...)
		}, layout.Checkpoint},
		{"hypernetwork", func(t *testing.T) *Header {
			return st(t, nil, names("model.linear1.weight", "model.linear2.weight")...)
		}, layout.Hypernetwork},
		// 3. A denoiser.
		{"SD 1.5 checkpoint", func(t *testing.T) *Header { return st(t, nil, names(sd15...)...) }, layout.Checkpoint},
		{"SDXL checkpoint", func(t *testing.T) *Header {
			return st(t, nil, names("model.diffusion_model.input_blocks.0.0.weight", "conditioner.embedders.1.model.transformer.resblocks.0.attn.in_proj_weight")...)
		}, layout.Checkpoint},
		{"Flux with its VAE", func(t *testing.T) *Header {
			return st(t, nil, names("model.diffusion_model.double_blocks.0.img_attn.qkv.weight", "vae.decoder.up.0.block.0.conv1.weight")...)
		}, layout.Checkpoint},
		{"Flux alone", func(t *testing.T) *Header {
			return st(t, nil, names("double_blocks.0.img_attn.qkv.weight", "single_blocks.0.linear1.weight", "img_in.weight")...)
		}, layout.DiffusionModel},
		{"SD 3 alone", func(t *testing.T) *Header { return st(t, nil, names("joint_blocks.0.x_block.attn.qkv.weight")...) }, layout.DiffusionModel},
		{"a UNet alone", func(t *testing.T) *Header {
			return st(t, nil, names("model.diffusion_model.input_blocks.0.0.weight", "model.diffusion_model.out.2.weight")...)
		}, layout.DiffusionModel},
		{"Wan alone", func(t *testing.T) *Header {
			return st(t, nil, names("patch_embedding.weight", "blocks.0.self_attn.q.weight", "head.modulation")...)
		}, layout.DiffusionModel},
		{"Qwen-Image alone", func(t *testing.T) *Header {
			return st(t, nil, names("transformer_blocks.0.attn.to_q.weight", "img_in.weight")...)
		}, layout.DiffusionModel},
		// 4. VAE.
		{"Flux's VAE", func(t *testing.T) *Header {
			return st(t, nil, names("encoder.down.0.block.0.conv1.weight", "decoder.up.0.block.0.conv1.weight")...)
		}, layout.VAE},
		{"diffusers VAE", func(t *testing.T) *Header {
			return st(t, nil, names("encoder.down_blocks.0.resnets.0.conv1.weight", "quant_conv.weight", "post_quant_conv.weight")...)
		}, layout.VAE},
		{"a VAE kept with its prefix", func(t *testing.T) *Header {
			return st(t, nil, names("first_stage_model.encoder.down.0.block.0.conv1.weight")...)
		}, layout.VAE},
		// 5. Language models, audio, patches, text encoders.
		{"LLM", func(t *testing.T) *Header {
			return st(t, nil, names("model.embed_tokens.weight", "model.layers.0.self_attn.q_proj.weight", "model.layers.0.mlp.up_proj.weight")...)
		}, layout.LLM},
		{"Whisper is an audio encoder", func(t *testing.T) *Header {
			return st(t, nil, names("model.encoder.conv1.weight", "model.encoder.embed_positions.weight", "model.encoder.layers.0.self_attn.k_proj.weight", "model.decoder.layers.0.self_attn.k_proj.weight")...)
		}, layout.AudioEncoder},
		{"wav2vec2", func(t *testing.T) *Header {
			return st(t, nil, names("wav2vec2.feature_extractor.conv_layers.0.conv.weight")...)
		}, layout.AudioEncoder},
		{"model patch", func(t *testing.T) *Header {
			return st(t, nil, names("controlnet_blocks.0.y_rms.weight", "img_in.weight")...)
		}, layout.ModelPatch},
		{"CLIP-L text", func(t *testing.T) *Header {
			return st(t, nil, names("text_model.embeddings.token_embedding.weight", "text_model.encoder.layers.0.self_attn.k_proj.weight")...)
		}, layout.TextEncoder},
		{"T5", func(t *testing.T) *Header {
			return st(t, nil, names("shared.weight", "encoder.block.0.layer.0.SelfAttention.q.weight")...)
		}, layout.TextEncoder},
		// 6. Embeddings.
		{"SD 1.5 embedding", func(t *testing.T) *Header { return st(t, nil, ten("emb_params", 4, 768)) }, layout.Embedding},
		{"SDXL embedding", func(t *testing.T) *Header { return st(t, nil, ten("clip_l", 4, 768), ten("clip_g", 4, 1280)) }, layout.Embedding},
		{"three tensors aren't an embedding", func(t *testing.T) *Header {
			return st(t, nil, ten("clip_l"), ten("clip_g"), ten("emb_params"))
		}, ""},
		{"a pickled embedding", func(t *testing.T) *Header {
			return headerOf(t, torchPickle("string_to_token", "string_to_param", "name"), -1, "x.pt")
		}, layout.Embedding},
		// 7. GGUF architecture, after the tensors.
		{"GGUF Flux", func(t *testing.T) *Header {
			return headerOf(t, ggufHead(3, []kv{{"general.architecture", gString, "flux"}}, nil), -1, "x.gguf")
		}, layout.DiffusionModel},
		{"GGUF T5", func(t *testing.T) *Header {
			return headerOf(t, ggufHead(3, []kv{{"general.architecture", gString, "t5encoder"}}, nil), -1, "x.gguf")
		}, layout.TextEncoder},
		{"GGUF llama", func(t *testing.T) *Header {
			return headerOf(t, ggufHead(3, []kv{{"general.architecture", gString, "llama"}, {"tokenizer.ggml.model", gString, "gpt2"}}, nil), -1, "x.gguf")
		}, layout.LLM},
		{"GGUF tensors before its architecture", func(t *testing.T) *Header {
			return headerOf(t, ggufHead(3, []kv{{"general.architecture", gString, "llama"}},
				[]ggufTensor{{"double_blocks.0.img_attn.qkv.weight", 12, []uint64{3072, 9216}}}), -1, "x.gguf")
		}, layout.DiffusionModel},
		// Nothing.
		{"an upscaler's tensors say nothing", func(t *testing.T) *Header {
			return st(t, nil, names("model.0.weight", "model.1.sub.0.RDB1.conv1.0.weight")...)
		}, ""},
		{"ONNX", func(t *testing.T) *Header { return headerOf(t, make([]byte, 64), -1, "x.onnx") }, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, why := headerKind(c.h(t))
			if got != c.kind {
				t.Fatalf("kind %q (%s), want %q", got, why, c.kind)
			}
			if (got == "") != (why == "") {
				t.Fatalf("kind %q with reason %q", got, why)
			}
		})
	}
}

func TestPickleRules(t *testing.T) {
	sd := []string{"state_dict", "model.diffusion_model.input_blocks.0.0.weight",
		"first_stage_model.encoder.down.0.block.0.conv1.weight", "cond_stage_model.transformer.text_model.encoder.layers.0.self_attn.k_proj.weight"}
	cases := []struct {
		name string
		file []byte
		kind layout.Kind
	}{
		{"a zipped checkpoint", torchZip(t, torchPickle(sd...), false), layout.Checkpoint},
		{"a zipped LoRA, sizes after the data", torchZip(t, torchPickle4("lora_unet_x.lora_down.weight"), true), layout.LoRA},
		{"a raw pickle", torchPickle(sd[1:2]...), layout.DiffusionModel},
		{"a hypernetwork", torchPickle("layer_structure", "activation_func", "linear.0.weight"), layout.Hypernetwork},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := headerOf(t, c.file, int64(len(c.file)), "model.ckpt")
			if h.Format != Pickle || !h.CanRunCode {
				t.Fatalf("format %q, can run code %v", h.Format, h.CanRunCode)
			}
			if got, why := headerKind(h); got != c.kind {
				t.Fatalf("kind %q (%s), want %q", got, why, c.kind)
			}
		})
	}
}

func TestLLMLayer(t *testing.T) {
	cases := map[string]bool{
		"model.layers.0.self_attn.q_proj.weight":            true,
		"layers.12.mlp.down_proj.weight":                    true,
		"language_model.model.layers.3.mlp.gate_proj":       true,
		"text_model.encoder.layers.0.self_attn.k_proj":      false,
		"model.decoder.layers.0.self_attn.k_proj":           false,
		"blocks.0.self_attn.q.weight":                       false,
		"model.layers.x.self_attn":                          false,
		"model.layers.0":                                    false,
		"conv_layers.0.self_attn":                           false,
		"model.layers.0.input_layernorm.weight":             false,
		"vision_model.encoder.layers.0.mlp.fc1.weight":      false,
		"model.layers.0.self_attn.q_proj.weight.layers.1.x": true,
	}
	for name, want := range cases {
		if got := llmLayer(name); got != want {
			t.Errorf("llmLayer(%q) = %v, want %v", name, got, want)
		}
	}
}
