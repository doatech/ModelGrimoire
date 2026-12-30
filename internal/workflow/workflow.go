// Package workflow reads which models a ComfyUI workflow, a picture or A1111's
// parameters name (docs/spec.md, § 8): from a PNG's text chunks, a WebP's or
// JPEG's EXIF, or a .json, and says what each needs and what each used.
//
// What it reads comes from anywhere. A picture is never decoded: its text is
// found by chunk and segment lengths, its pixels skipped. Text is read up to
// 8 MiB, and a workflow's nodes, subgraphs and nesting are capped. A name is
// text to match, never a path.
package workflow

import (
	"fmt"
	"strings"

	"github.com/doatech/modelgrimoire/internal/layout"
)

// Limits (spec § 8, "Limits").
const (
	MaxText      = 8 << 20 // a workflow, prompt or parameters text, and a dropped file
	MaxNodes     = 10_000
	MaxSubgraphs = 100
	MaxNesting   = 16
	maxName      = 4096 // a longer value is no file name
)

// Texts are what a picture or a .json carries; each is "" when it has none.
type Texts struct {
	Workflow   string // ComfyUI's graph as its editor has it
	Prompt     string // ComfyUI's graph as it was sent to run
	Parameters string // A1111's and Forge's
}

// Entry is a model a workflow names (spec § 8, "What a workflow names").
type Entry struct {
	Name      string      `json:"name"`             // as written: SDXL\juggernaut_v9.safetensors
	Kind      layout.Kind `json:"kind"`             // "" when unknown
	Node      string      `json:"node"`             // its node's id; "" for one declared on the workflow alone
	Type      string      `json:"type"`             // its node's type: LoraLoader
	Input     string      `json:"input"`            // the widget or input: lora_name; "" when unknown
	Off       bool        `json:"off"`              // every node naming it is muted or bypassed
	URL       string      `json:"url,omitempty"`    // where the workflow says it comes from: offered, never followed
	Directory string      `json:"folder,omitempty"` // the folder it declares
	Hash      string      `json:"hash,omitempty"`   // a declared SHA256, 64 hex in lower case
	ShortHash string      `json:"short,omitempty"`  // A1111's: 10 hex, the start of a checkpoint's SHA256
	// Tensors is A1111's hash of a LoRA's or an embedding's tensors (Lora
	// hashes, TI hashes), 12 hex: no start of the file's SHA256, so it finds
	// nothing in the library, but Civitai keeps it (AutoV3) and Find looks
	// it up there.
	Tensors string `json:"tensors,omitempty"`
}

// Reading is what was read and from where: "workflow", "prompt" or
// "parameters".
type Reading struct {
	From    string  `json:"from"`
	Entries []Entry `json:"entries"`
}

// Refused is a file or workflow the reader won't take; Error says why, for
// people.
type Refused struct{ Why string }

func (r *Refused) Error() string { return r.Why }

func refusedf(format string, args ...any) error { return &Refused{Why: fmt.Sprintf(format, args...)} }

// Needs is what a workflow needs: what its workflow names, with the
// nodes that are off marked; with no workflow, its prompt; with neither, its
// parameters.
func Needs(t Texts) (Reading, error) {
	switch {
	case t.Workflow != "":
		e, err := ReadWorkflow([]byte(t.Workflow))
		return Reading{From: "workflow", Entries: e}, err
	case t.Prompt != "":
		e, err := ReadPrompt([]byte(t.Prompt))
		return Reading{From: "prompt", Entries: e}, err
	case t.Parameters != "":
		return Reading{From: "parameters", Entries: ReadParameters(t.Parameters)}, nil
	}
	return Reading{}, &Refused{Why: "The file contains no ComfyUI workflow or prompt, and no A1111 parameters."}
}

// Used is what a picture used: its prompt, which is what ran; else its
// workflow without the nodes that are off; else its parameters. A text that
// can't be read gives way to the next.
func Used(t Texts) (Reading, error) {
	var first error
	if t.Prompt != "" {
		e, err := ReadPrompt([]byte(t.Prompt))
		if err == nil {
			return Reading{From: "prompt", Entries: e}, nil
		}
		first = err
	}
	if t.Workflow != "" {
		e, err := ReadWorkflow([]byte(t.Workflow))
		if err == nil {
			// A model the workflow declares is used only where a node names it.
			on := e[:0]
			for _, x := range e {
				if !x.Off && x.Node != "" {
					on = append(on, x)
				}
			}
			return Reading{From: "workflow", Entries: on}, nil
		}
		if first == nil {
			first = err
		}
	}
	if t.Parameters != "" {
		return Reading{From: "parameters", Entries: ReadParameters(t.Parameters)}, nil
	}
	if first == nil {
		first = &Refused{Why: "The file contains no ComfyUI workflow or prompt, and no A1111 parameters."}
	}
	return Reading{}, first
}

// modelExts are the files a workflow names (spec § 8): ComfyUI's, and GGUF.
var modelExts = []string{".safetensors", ".sft", ".ckpt", ".pt", ".pt2", ".pth", ".bin", ".pkl", ".gguf"}

// IsModelName reports whether s names a model file by its extension. A
// prompt's text may end in one too ("…, embedding:easynegative.pt"): text
// that names an embedding, or runs on with a comma and a space, is no file.
func IsModelName(s string) bool {
	if s == "" || len(s) > maxName || strings.ContainsAny(s, "\n\r\x00") || strings.Contains(s, ", ") || strings.Contains(s, "embedding:") {
		return false
	}
	l := strings.ToLower(s)
	for _, ext := range modelExts {
		if strings.HasSuffix(l, ext) && len(l) > len(ext) {
			return true
		}
	}
	return false
}

// Key is how two names are told apart: case and the separator ignored, as a
// workflow made on Windows names SDXL\model and one made elsewhere SDXL/model.
func Key(name string) string { return strings.ToLower(strings.ReplaceAll(name, `\`, "/")) }

// Base is a name's file name, after its last separator of either kind.
func Base(name string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		return name[i+1:]
	}
	return name
}
