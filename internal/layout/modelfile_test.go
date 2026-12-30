package layout

import (
	"strings"
	"testing"
)

func TestModelFile(t *testing.T) {
	exts := ModelExts()
	if len(exts) != 8 || len(modelExts) != 8 {
		t.Fatalf("%d extensions listed, %d known: want 8 of each", len(exts), len(modelExts))
	}
	for _, ext := range exts {
		if !ModelExt(ext) {
			t.Errorf("ModelExts lists %s, which ModelExt refuses", ext)
		}
		for _, name := range []string{"moon" + ext, "MOON" + strings.ToUpper(ext), "loras/a.b/Moon" + strings.ToUpper(ext[:2]) + ext[2:]} {
			if !ModelFile(name, 5<<20) {
				t.Errorf("ModelFile(%q, 5 MiB) = false", name)
			}
		}
		if ext != ".bin" && !ModelFile("moon"+ext, 0) {
			t.Errorf("ModelFile(moon%s, 0) = false: only a .bin has a least size", ext)
		}
	}
	for _, c := range []struct {
		name string
		size int64
		want bool
	}{
		{"pytorch_model.bin", MinBin, true},
		{"pytorch_model.BIN", MinBin, true},
		{"tokenizer.bin", MinBin - 1, false},
		{"tokenizer.Bin", 0, false},
		{"config.json", 5 << 20, false},
		{"notes.txt", 5 << 20, false},
		{"moon.safetensors.json", 5 << 20, false},
		{"safetensors", 5 << 20, false},
		{"folder.pt/readme", 5 << 20, false},
		{"", 5 << 20, false},
	} {
		if got := ModelFile(c.name, c.size); got != c.want {
			t.Errorf("ModelFile(%q, %d) = %v, want %v", c.name, c.size, got, c.want)
		}
	}
	if MinBin != 1<<20 {
		t.Errorf("MinBin = %d, want 1 MiB", MinBin)
	}
	if ModelExt(".SAFETENSORS") || ModelExt("safetensors") || ModelExt(".json") || ModelExt("") {
		t.Error("ModelExt takes a lower-case extension with its dot, and only a model's")
	}
	if !ModelSize(".bin", MinBin) || ModelSize(".bin", MinBin-1) || !ModelSize(".gguf", 0) {
		t.Error("ModelSize: a .bin from 1 MiB, any other at any size")
	}
}
