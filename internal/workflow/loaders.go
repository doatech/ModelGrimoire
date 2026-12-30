package workflow

import "github.com/doatech/modelgrimoire/internal/layout"

// loader is a model input of one of ComfyUI's loaders, and the kind it takes.
type loader struct {
	input string
	kind  layout.Kind
}

// loaders are ComfyUI's own loaders and the common custom ones: each node
// type's model inputs, in the order of its widgets (spec § 8, "Its kind"). A
// workflow's widget values have no names, so its k-th model file is the k-th
// input here; a prompt names its inputs.
var loaders = map[string][]loader{
	"CheckpointLoaderSimple":      {{"ckpt_name", layout.Checkpoint}},
	"CheckpointLoader":            {{"ckpt_name", layout.Checkpoint}},
	"ImageOnlyCheckpointLoader":   {{"ckpt_name", layout.Checkpoint}},
	"unCLIPCheckpointLoader":      {{"ckpt_name", layout.Checkpoint}},
	"LoraLoader":                  {{"lora_name", layout.LoRA}},
	"LoraLoaderModelOnly":         {{"lora_name", layout.LoRA}},
	"VAELoader":                   {{"vae_name", layout.VAE}},
	"UNETLoader":                  {{"unet_name", layout.DiffusionModel}},
	"UnetLoaderGGUF":              {{"unet_name", layout.DiffusionModel}},
	"CLIPLoader":                  {{"clip_name", layout.TextEncoder}},
	"CLIPLoaderGGUF":              {{"clip_name", layout.TextEncoder}},
	"DualCLIPLoader":              {{"clip_name1", layout.TextEncoder}, {"clip_name2", layout.TextEncoder}},
	"DualCLIPLoaderGGUF":          {{"clip_name1", layout.TextEncoder}, {"clip_name2", layout.TextEncoder}},
	"TripleCLIPLoader":            {{"clip_name1", layout.TextEncoder}, {"clip_name2", layout.TextEncoder}, {"clip_name3", layout.TextEncoder}},
	"QuadrupleCLIPLoader":         {{"clip_name1", layout.TextEncoder}, {"clip_name2", layout.TextEncoder}, {"clip_name3", layout.TextEncoder}, {"clip_name4", layout.TextEncoder}},
	"CLIPVisionLoader":            {{"clip_name", layout.CLIPVision}},
	"ControlNetLoader":            {{"control_net_name", layout.ControlNet}},
	"DiffControlNetLoader":        {{"control_net_name", layout.ControlNet}},
	"UpscaleModelLoader":          {{"model_name", layout.Upscaler}},
	"StyleModelLoader":            {{"style_model_name", layout.StyleModel}},
	"HypernetworkLoader":          {{"hypernetwork_name", layout.Hypernetwork}},
	"IPAdapterModelLoader":        {{"ipadapter_file", layout.IPAdapter}},
	"ADE_LoadAnimateDiffModel":    {{"model_name", layout.MotionModule}},
	"ModelPatchLoader":            {{"name", layout.ModelPatch}},
	"AudioEncoderLoader":          {{"audio_encoder_name", layout.AudioEncoder}},
	"UltralyticsDetectorProvider": {{"model_name", layout.Detection}},
}

// loaderKind is the kind of a node's input named so, or of its k-th model
// file when the input has no name.
func loaderKind(nodeType, input string, k int) (string, layout.Kind) {
	ins := loaders[nodeType]
	if input != "" {
		for _, l := range ins {
			if l.input == input {
				return input, l.kind
			}
		}
		return input, ""
	}
	if k >= 0 && k < len(ins) {
		return ins[k].input, ins[k].kind
	}
	return "", ""
}
