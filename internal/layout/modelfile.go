package layout

import (
	"maps"
	"path"
	"slices"
	"strings"
)

// What a model file is (docs/spec.md, § 6 "Folders and scanning"): one of
// these extensions, and a .bin only from MinBin. The scan, a ComfyUI folder's
// count and a repository's pick all ask here, so a file that is downloaded is
// also listed and counted.
var modelExts = map[string]bool{".safetensors": true, ".sft": true, ".ckpt": true, ".pt": true, ".pth": true,
	".gguf": true, ".onnx": true, ".bin": true}

// MinBin is the size a .bin is a model from; smaller ones are configs and
// tokenizers.
const MinBin = 1 << 20

// ModelExt says whether ext, lower-case with its dot, is a model file's.
func ModelExt(ext string) bool { return modelExts[ext] }

// ModelExts lists the extensions, lower-case with their dots, in order.
func ModelExts() []string { return slices.Sorted(maps.Keys(modelExts)) }

// ModelSize says whether a file of a model's extension (lower-case) is big
// enough to be one. Only a .bin's size matters: a caller that would have to
// ask the system for a size needs it for nothing else.
func ModelSize(ext string, size int64) bool { return ext != ".bin" || size >= MinBin }

// ModelFile says whether a file is a model, by its name (or path, with
// forward slashes) and size.
func ModelFile(name string, size int64) bool {
	ext := strings.ToLower(path.Ext(name))
	return modelExts[ext] && ModelSize(ext, size)
}
