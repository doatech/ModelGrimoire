package workflow

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The milestone's Done when (issue #105): workflows from the common ComfyUI
// templates list their models correctly, here or missing. Each workflow in
// testdata/templates is our own, written in ComfyUI's format; the list it
// should give is kept beside it (.want), as "name | kind | state | where".

var update = flag.Bool("update", false, "write the templates' .want files from what they list")

// templateLibrary is the generated library the templates are read against:
// some of their models, in both layouts' folders and subfolders.
var templateLibrary = []string{
	"checkpoints/SD15/v1-5-pruned-emaonly-fp16.safetensors",
	"checkpoints/sd_xl_base_1.0.safetensors",
	"loras/SDXL/add-detail-xl.safetensors",
	"controlnet/control_v11p_sd15_canny_fp16.safetensors",
	"upscale_models/RealESRGAN_x4plus.pth",
	"diffusion_models/flux1-dev.safetensors",
	"text_encoders/clip_l.safetensors",
	"text_encoders/t5xxl_fp16.safetensors",
	"vae/FLUX/ae.safetensors",
	"embeddings/easynegative.safetensors",
	"checkpoints/juggernautXL_v9.safetensors",
}

func listing(t *testing.T, items []Need) string {
	t.Helper()
	var b strings.Builder
	for _, n := range items {
		state := n.State
		if n.Off {
			state += ", off"
		}
		where := "-"
		if len(n.Here) > 0 {
			where = n.Here[0].Path
		} else if n.Host != "" {
			where = n.Host
		}
		kind := string(n.Kind)
		if kind == "" {
			kind = "unknown"
		}
		fmt.Fprintf(&b, "%s | %s | %s | %s\n", n.Name, kind, state, where)
	}
	return b.String()
}

func TestTheCommonTemplatesListTheirModels(t *testing.T) {
	l := newLib(t)
	dir := t.TempDir()
	for i, rel := range templateLibrary {
		model(t, dir, rel, byte(i))
	}
	if _, err := l.AddRoot(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	l.scan(t)
	s := New(l, nil, nil)
	files, err := filepath.Glob(filepath.Join("testdata", "templates", "*"))
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, file := range files {
		ext := filepath.Ext(file)
		if ext != ".json" && ext != ".txt" {
			continue
		}
		seen++
		name := strings.TrimSuffix(filepath.Base(file), ext)
		t.Run(name, func(t *testing.T) {
			b, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			// As ComfyUI saves it: the .json, and a PNG; A1111's as a PNG,
			// Forge's as a JPEG.
			var forms map[string][]byte
			if ext == ".json" {
				forms = map[string][]byte{"json": b, "png": pngWith(t, tEXt("workflow", string(b)))}
			} else {
				forms = map[string][]byte{"png": pngWith(t, tEXt("parameters", string(b))), "jpeg": jpegWith(t, a1111EXIF(string(b)))}
			}
			wantFile := strings.TrimSuffix(file, ext) + ".want"
			var want string
			for form, data := range forms {
				texts, err := ReadData(data)
				if err != nil {
					t.Fatalf("%s: %v", form, err)
				}
				got, err := s.Needs(t.Context(), texts)
				if err != nil {
					t.Fatalf("%s: %v", form, err)
				}
				text := listing(t, got.Items)
				if *update {
					if err := os.WriteFile(wantFile, []byte(text), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				if want == "" {
					w, err := os.ReadFile(wantFile)
					if err != nil {
						t.Fatal(err)
					}
					want = string(w)
				}
				if text != want {
					t.Errorf("%s lists:\n%s\nwant:\n%s", form, text, want)
				}
			}
		})
	}
	if seen != 14 {
		t.Errorf("%d templates, want 14", seen)
	}
}
