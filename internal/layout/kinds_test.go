package layout

import "testing"

// The folders name where files are downloaded and moved (docs/spec.md, § 6
// "Layouts"), so every answer is written out here: the order, each kind's
// label and its folder in each profile.
func TestKindsFoldersAndLabelsArePinned(t *testing.T) {
	want := []struct {
		kind                Kind
		label, comfy, forge string
	}{
		{"checkpoint", "Checkpoint", "checkpoints", "Stable-diffusion"},
		{"diffusion_model", "Diffusion model", "diffusion_models", "Stable-diffusion"},
		{"lora", "LoRA", "loras", "Lora"},
		{"vae", "VAE", "vae", "VAE"},
		{"text_encoder", "Text encoder", "text_encoders", "text_encoder"},
		{"clip_vision", "CLIP vision", "clip_vision", "clip_vision"},
		{"controlnet", "ControlNet", "controlnet", "ControlNet"},
		{"embedding", "Embedding", "embeddings", "embeddings"},
		{"upscaler", "Upscaler", "upscale_models", "ESRGAN"},
		{"ipadapter", "IP-Adapter", "ipadapter", "ipadapter"},
		{"style_model", "Style model", "style_models", "style_models"},
		{"hypernetwork", "Hypernetwork", "hypernetworks", "hypernetworks"},
		{"motion_module", "Motion module", "animatediff_models", "animatediff"},
		{"llm", "LLM", "LLM", "LLM"},
		{"detection", "Detection", "ultralytics", "detection"},
		{"audio_encoder", "Audio encoder", "audio_encoders", "audio_encoders"},
		{"model_patch", "Model patch", "model_patches", "model_patches"},
		{"other", "Other", "other", "other"},
	}
	for p, folder := range map[Profile]func(i int) string{
		ComfyUI: func(i int) string { return want[i].comfy },
		Forge:   func(i int) string { return want[i].forge },
	} {
		got := Folders(p)
		if len(got) != len(want) {
			t.Fatalf("%s: %d kinds, want %d", p, len(got), len(want))
		}
		for i, w := range want {
			if wk := (KindFolder{Kind: w.kind, Label: w.label, Folder: folder(i)}); got[i] != wk {
				t.Errorf("%s, place %d: %+v, want %+v", p, i, got[i], wk)
			}
			if f := FolderFor(p, w.kind, nil); f != folder(i) {
				t.Errorf("%s: FolderFor(%s) = %q, want %q", p, w.kind, f, folder(i))
			}
		}
	}
	for _, w := range want {
		if got := Label(w.kind); got != w.label {
			t.Errorf("Label(%s) = %q, want %q", w.kind, got, w.label)
		}
		if !Known(w.kind) {
			t.Errorf("Known(%s) is false", w.kind)
		}
	}
	// A profile nobody named has no folders, and an unknown kind none in any.
	for _, f := range Folders("swarm") {
		if f.Folder != "" {
			t.Errorf("an unknown profile's %s folder is %q", f.Kind, f.Folder)
		}
	}
	if f := FolderFor(ComfyUI, "mystery", nil); f != "" || Known("mystery") {
		t.Errorf("an unknown kind: folder %q, known %v", f, Known("mystery"))
	}
}
