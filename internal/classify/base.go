package classify

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Base models go by many spellings: Civitai's labels ("SDXL 1.0", "Flux.1 D"),
// kohya's (sdxl_base_v1-0), modelspec's (stable-diffusion-xl-v1-base/lora),
// GGUF's architectures (sdxl) and people's (sd15). Each folds to one label,
// and each label has a folder name for base subfolders (docs/spec.md, § 6
// "Classification").

// baseFolders gives each label its folder; variants of one family share it.
var baseFolders = map[string]string{
	"SD 1.5": "SD1.5", "SD 2.x": "SD2", "SDXL": "SDXL", "Pony": "Pony", "Pony V7": "PonyV7",
	"Illustrious": "Illustrious", "NoobAI": "NoobAI",
	"SD 3": "SD3", "SD 3.5": "SD3.5", "SD 3.5 Medium": "SD3.5", "SD 3.5 Large": "SD3.5",
	"Flux.1": "Flux", "Flux.1 D": "Flux", "Flux.1 S": "Flux", "Flux.1 Kontext": "Flux", "Flux.1 Krea": "Flux",
	"Flux.2": "Flux2", "Flux.3": "Flux3", "Flux.3 Video": "Flux3-Video", "HiDream": "HiDream", "Hunyuan Video": "HunyuanVideo", "Hunyuan DiT": "HunyuanDiT",
	"Hunyuan Image": "HunyuanImage", "Wan 2.x": "Wan", "Wan 2.1": "Wan", "Wan 2.2": "Wan", "Wan 2.2 5B": "Wan",
	"Wan 2.5": "Wan", "LTXV": "LTXV", "Qwen-Image": "Qwen-Image", "Chroma": "Chroma", "Lumina": "Lumina", "PixArt": "PixArt",
	"AuraFlow": "AuraFlow", "Kolors": "Kolors", "CogVideoX": "CogVideoX", "Mochi": "Mochi", "SVD": "SVD",
	"Stable Cascade": "StableCascade", "Z-Image": "Z-Image", "Krea 2": "Krea2", "MOSS-Image": "MOSS-Image",
	"MiniMax H3": "MiniMax-H3", "MiniMax H3 Image": "MiniMax-H3-Image", "MAGI-2": "MAGI-2", "MAGI-2.5": "MAGI-2.5",
}

// basePrefixes match a folded spelling's start, in order: longer and more
// specific first.
var basePrefixes = []struct{ prefix, label string }{
	{"ponyv7", "Pony V7"}, {"ponydiffusionv7", "Pony V7"}, {"pony", "Pony"},
	{"illustrious", "Illustrious"}, {"noob", "NoobAI"},
	{"svd", "SVD"}, {"stablevideodiffusion", "SVD"}, {"stablecascade", "Stable Cascade"},
	{"sdxl", "SDXL"},
	{"sd35m", "SD 3.5 Medium"}, {"sd35l", "SD 3.5 Large"}, {"sd35", "SD 3.5"}, {"sd3", "SD 3"},
	{"sd2", "SD 2.x"}, {"sd1", "SD 1.5"},
	{"flux2", "Flux.2"}, {"flux3video", "Flux.3 Video"}, {"flux3", "Flux.3"}, {"hidream", "HiDream"},
	{"hunyuandit", "Hunyuan DiT"}, {"hunyuan1", "Hunyuan DiT"}, {"hunyuanimage", "Hunyuan Image"},
	{"hunyuan", "Hunyuan Video"}, {"hyvid", "Hunyuan Video"},
	{"ltx", "LTXV"}, {"qwenimage", "Qwen-Image"}, {"chroma", "Chroma"}, {"lumina", "Lumina"},
	{"pixart", "PixArt"}, {"aura", "AuraFlow"}, {"kolors", "Kolors"}, {"cogvideo", "CogVideoX"},
	{"mochi", "Mochi"}, {"zimage", "Z-Image"}, {"krea2", "Krea 2"}, {"mossimage", "MOSS-Image"},
	{"minimaxh3image", "MiniMax H3 Image"}, {"minimaxh3", "MiniMax H3"},
	{"magi25", "MAGI-2.5"}, {"magi2", "MAGI-2"},
}

// baseTensors are tensor names only one base model has, read before a
// header's metadata: a GGUF of Krea 2 names qwen_image as its architecture.
var baseTensors = []struct{ part, label string }{
	{"txtfusion.layerwise_blocks.", "Krea 2"},   // ComfyUI's and a GGUF's
	{"text_fusion.layerwise_blocks.", "Krea 2"}, // diffusers', as its LoRAs name them
	{"mode_blocks.image.", "Flux.3"},            // diffusers', and ComfyUI's "content_mode_blocks."
	{"proj.ffn_up_gate.", "MOSS-Image"},         // its files name no base anywhere else
	{"pre_adapter.video_embedder.", "MAGI-2"},   // Sand.ai's, and ComfyUI's single files
}

// tensorBase is the base model a header's tensor names show, or "".
func tensorBase(h *Header) string {
	for _, t := range h.Tensors {
		if !strings.Contains(t.Name, "fusion.") && !strings.Contains(t.Name, "mode_blocks.") &&
			!strings.Contains(t.Name, "ffn_up") && !strings.Contains(t.Name, "pre_adapter.") { // most names carry none
			continue
		}
		for _, b := range baseTensors {
			if strings.Contains(t.Name, b.part) {
				return b.label
			}
		}
	}
	return ""
}

// FoldBase folds a base model's spelling to its label: "sd15", "SD 1.5" and
// "sd1.5" are all "SD 1.5". A spelling it doesn't know comes back tidied;
// "", "Other" and "Unknown" come back "".
func FoldBase(s string) string {
	label, _ := foldBase(s)
	return label
}

// BaseFolder is the folder name for a base model's subfolder: "SDXL 1.0" and
// "Pony" go to "SDXL" and "Pony", every Flux.1 to "Flux". An unknown base
// keeps its own spelling, with only letters, digits, spaces and ".-_".
func BaseFolder(s string) string {
	label, known := foldBase(s)
	label = repoName(label)
	if known {
		return baseFolders[label]
	}
	f := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(" .-_", r) {
			return r
		}
		return -1
	}, label)
	return strings.TrimRight(f, ". ")
}

// specKinds are what modelspec writes after its architecture's "/": what
// follows a slash in a repository id is the repository's name instead.
var specKinds = map[string]bool{"lora": true, "lycoris": true, "textual-inversion": true, "controlnet": true,
	"hypernetwork": true, "vae": true, "ip-adapter": true, "ipadapter": true}

// repoName is a Hugging Face or ModelScope repository's name, from its id
// ("stabilityai/stable-diffusion-xl-base-1.0", as a model card's base_model
// gives it), or s as it is.
func repoName(s string) string {
	if _, name, ok := strings.Cut(strings.TrimSpace(s), "/"); ok && name != "" && !specKinds[strings.ToLower(name)] && !strings.Contains(name, "/") {
		return name
	}
	return s
}

func foldBase(s string) (label string, known bool) {
	s = repoName(s)
	n := foldedSpelling(s)
	switch n {
	case "", "other", "unknown", "none":
		return "", false
	case "qwen":
		return "Qwen-Image", true // Civitai's label
	}
	// Flux without a number is Flux.1; a later Flux is a model of its own.
	if rest, ok := strings.CutPrefix(n, "flux"); ok && (rest == "" || rest[0] < '2' || rest[0] > '9') {
		rest = strings.TrimPrefix(rest, "1")
		switch {
		case strings.HasPrefix(rest, "kontext"):
			return "Flux.1 Kontext", true
		case strings.HasPrefix(rest, "krea"):
			return "Flux.1 Krea", true
		case strings.HasPrefix(rest, "d"):
			return "Flux.1 D", true
		case strings.HasPrefix(rest, "s"):
			return "Flux.1 S", true
		}
		return "Flux.1", true
	}
	if rest, ok := strings.CutPrefix(n, "wan"); ok {
		rest = strings.TrimPrefix(rest, "video")
		switch {
		case rest == "", rest == "2x":
			return "Wan 2.x", true
		case strings.HasPrefix(rest, "22") && strings.Contains(rest, "5b"):
			return "Wan 2.2 5B", true
		case strings.HasPrefix(rest, "22"):
			return "Wan 2.2", true
		case strings.HasPrefix(rest, "25"):
			return "Wan 2.5", true
		}
		return "Wan 2.1", true // Civitai's 2.1 labels carry only the size: "Wan Video 14B t2v"
	}
	for _, p := range basePrefixes {
		if strings.HasPrefix(n, p.prefix) {
			return p.label, true
		}
	}
	return tidy(s), false
}

// foldedSpelling lower-cases a spelling and keeps its letters and digits,
// up to a "/" (modelspec's "stable-diffusion-xl-v1-base/lora"), and writes
// "stable diffusion" and kohya's "sd_v1" as "sd".
func foldedSpelling(s string) string {
	s, _, _ = strings.Cut(s, "/")
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if r < utf8.RuneSelf && (r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	n := b.String()
	if rest, ok := strings.CutPrefix(n, "stablediffusion"); ok {
		n = "sd" + rest
	}
	if len(n) > 3 && strings.HasPrefix(n, "sdv") && n[3] >= '0' && n[3] <= '9' {
		n = "sd" + n[3:]
	}
	return n
}

// tidy trims a spelling for keeping: single spaces, no control characters,
// at most 64 bytes.
func tidy(s string) string {
	s = strings.Join(strings.Fields(strings.ToValidUTF8(s, "")), " ")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	for len(s) > 64 {
		_, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
	}
	return strings.TrimSpace(s)
}

// isBaseName says whether a folder's name is a base model's: its label or
// its folder, folded ("SDXL", "sd15", "Flux"), not merely one that starts
// like one ("sdxl_characters").
func isBaseName(name string) (string, bool) {
	label, known := foldBase(name)
	if !known {
		return "", false
	}
	n := foldedSpelling(name)
	if n == foldedSpelling(label) || n == foldedSpelling(baseFolders[label]) {
		return label, true
	}
	return "", false
}

// BaseLabels are the labels a base model's spelling in a query matches: a
// family's head ("flux1", "Flux.1", "sd3.5", "wan") matches every label of
// its family, which share a base subfolder; a variant ("Flux.1 D") or an
// unknown spelling matches only itself.
func BaseLabels(s string) []string {
	label, known := foldBase(s)
	if label == "" {
		return nil
	}
	if !known {
		return []string{label}
	}
	folder := baseFolders[label]
	if head, _ := foldBase(folder); head != label {
		return []string{label}
	}
	var out []string
	for l, f := range baseFolders {
		if f == folder {
			out = append(out, l)
		}
	}
	slices.Sort(out)
	return out
}
