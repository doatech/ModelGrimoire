package layout

import "testing"

func TestDetect(t *testing.T) {
	cases := []struct {
		name    string
		names   []string
		profile Profile
		known   bool
	}{
		{"ComfyUI", []string{"checkpoints", "loras", "vae", "clip", "unet", "custom"}, ComfyUI, true},
		{"Forge", []string{"Stable-diffusion", "Lora", "VAE", "ESRGAN", "VAE-approx"}, Forge, true},
		{"case is ignored", []string{"CHECKPOINTS", "LORAS"}, ComfyUI, true},
		{"only shared folders", []string{"vae", "controlnet", "embeddings"}, "", true},
		{"a tie", []string{"loras", "Stable-diffusion"}, "", true},
		{"nothing known", []string{"photos", "notes", "lora-backup"}, "", false},
		{"empty", nil, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p, known := Detect(c.names)
			if p != c.profile || known != c.known {
				t.Fatalf("Detect(%q) = %q, %v; want %q, %v", c.names, p, known, c.profile, c.known)
			}
		})
	}
}

func TestKindOfFolder(t *testing.T) {
	cases := []struct {
		name string
		kind Kind
		ok   bool
	}{
		{"loras", LoRA, true},
		{"Lora", LoRA, true},
		{"LyCORIS", LoRA, true},
		{"unet", DiffusionModel, true},
		{"diffusion_models", DiffusionModel, true},
		{"Stable-diffusion", Checkpoint, true},
		{"checkpoints", Checkpoint, true},
		{"ESRGAN", Upscaler, true},
		{"upscale_models", Upscaler, true},
		{"clip", TextEncoder, true},
		{"clip_vision", CLIPVision, true},
		{"textual_inversion", Embedding, true},
		{"ultralytics", Detection, true},
		{"other", Other, true},
		{"SDXL", "", false},
		{"lora-backup", "", false},
		{"", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			k, ok := KindOfFolder(c.name)
			if k != c.kind || ok != c.ok {
				t.Fatalf("KindOfFolder(%q) = %q, %v; want %q, %v", c.name, k, ok, c.kind, c.ok)
			}
		})
	}
}

func TestLabel(t *testing.T) {
	if got := Label(IPAdapter); got != "IP-Adapter" {
		t.Fatalf("Label(IPAdapter) = %q", got)
	}
	if got := Label("mystery"); got != "mystery" {
		t.Fatalf("Label of an unknown kind = %q", got)
	}
}

func TestEveryKindHasAFolderInBothProfiles(t *testing.T) {
	for _, p := range []Profile{ComfyUI, Forge} {
		got := Folders(p)
		if len(got) != len(folders[p]) {
			t.Fatalf("%s: %d kinds offered, %d have folders", p, len(got), len(folders[p]))
		}
		for _, k := range got {
			if k.Folder == "" || k.Label == "" {
				t.Errorf("%s: %+v", p, k)
			}
		}
	}
	if f := Folders(ComfyUI)[2]; f.Kind != LoRA || f.Folder != "loras" {
		t.Fatalf("ComfyUI's LoRA folder: %+v", f)
	}
}

func TestKindsAsPeopleNameThem(t *testing.T) {
	for in, want := range map[string]Kind{
		"lora": LoRA, "LoRA": LoRA, "loras": LoRA, "Lora": LoRA, "lycoris": LoRA, "locon": LoRA,
		"ckpt": Checkpoint, "checkpoint": Checkpoint, "checkpoints": Checkpoint, "Stable-diffusion": Checkpoint,
		"unet": DiffusionModel, "diffusion_model": DiffusionModel, "Diffusion model": DiffusionModel, "diffusion-models": DiffusionModel,
		"esrgan": Upscaler, "upscale_models": Upscaler, "ti": Embedding, "textual_inversion": Embedding,
		"ip-adapter": IPAdapter, "IPAdapter": IPAdapter, "clip_vision": CLIPVision, "text encoder": TextEncoder,
	} {
		if got, ok := KindNamed(in); !ok || got != want {
			t.Errorf("KindNamed(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, bad := range []string{"", "spaceship", "-", "lorax"} {
		if got, ok := KindNamed(bad); ok {
			t.Errorf("KindNamed(%q) = %q", bad, got)
		}
	}
}
