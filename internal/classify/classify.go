package classify

import (
	"path"
	"strings"

	"github.com/doatech/modelgrimoire/internal/layout"
)

// Where a reading came from: the models.kind_source column's values, and the
// base's.
const (
	FromHeader  = "header"
	FromService = "service"
	FromSidecar = "sidecar" // other tools' files beside the model; bases only
	FromFolder  = "folder"
	FromName    = "name"
)

// Input is what is known of a model.
type Input struct {
	Header      *Header     // nil when it wasn't read, or couldn't be
	Name        string      // the file name
	Folder      string      // the folder a found file sits in, inside its root, with forward slashes; "" for none
	ServiceKind layout.Kind // the service's label as a kind; "" when it gave none
	ServiceBase string      // the service's base model, as it spells it
	SidecarBase string      // the base model other tools' files beside the model give
}

// Result is what the model is, and why.
type Result struct {
	Kind        layout.Kind `json:"kind"`
	From        string      `json:"from"`   // FromHeader, FromService, FromFolder, FromName, or "" when nothing said
	Reason      string      `json:"reason"` // a sentence for people
	HeaderKind  layout.Kind `json:"header_kind,omitempty"`
	ServiceKind layout.Kind `json:"service_kind,omitempty"`
	// Disagrees is set when the header and the service name different kinds;
	// the header's wins. A service's label that covers more than one kind
	// (Civitai's Checkpoint is also a diffusion model alone) isn't a
	// disagreement.
	Disagrees bool    `json:"disagrees,omitempty"`
	Base      string  `json:"base,omitempty"`      // folded (FoldBase)
	BaseFrom  string  `json:"base_from,omitempty"` // FromService, FromSidecar, FromHeader, FromFolder or ""
	Summary   Summary `json:"summary"`
}

// Classify names a model's kind and base. The header is read first and is the
// only confident reading; then the service's label, the folder a found file
// sits in, and the file name (docs/spec.md, § 6 "Classification").
func Classify(in Input) Result {
	r := Result{Kind: layout.Other, ServiceKind: in.ServiceKind}
	var why string
	if in.Header != nil {
		r.HeaderKind, why = headerKind(in.Header)
		r.Summary = summarise(in.Header)
	}
	other, from, otherWhy := otherReading(in)
	switch {
	case r.HeaderKind == "" && other == "":
		r.Reason = "Nothing in the file, its name, its folder or a service says what kind it is."
	case r.HeaderKind == "":
		r.Kind, r.From, r.Reason = other, from, otherWhy
	case r.HeaderKind == layout.LLM && other == layout.TextEncoder:
		// Many text encoders are language models; only their use tells.
		r.Kind, r.From, r.Reason = other, from, otherWhy
	default:
		r.Kind, r.From, r.Reason = r.HeaderKind, FromHeader, why
		if in.ServiceKind != "" && in.ServiceKind != r.HeaderKind &&
			!(in.ServiceKind == layout.Checkpoint && r.HeaderKind == layout.DiffusionModel) {
			r.Disagrees = true
			r.Reason = strings.TrimSuffix(why, ".") + ", but the service labels it " + layout.InWords(in.ServiceKind) + "."
		}
	}
	r.Base, r.BaseFrom = base(in)
	return r
}

// otherReading is the best reading besides the header's: the service's
// label, the folder, then the file name.
func otherReading(in Input) (layout.Kind, string, string) {
	if in.ServiceKind != "" {
		return in.ServiceKind, FromService, "The service labels it " + layout.InWords(in.ServiceKind) + "."
	}
	if k, folder, _ := folderKind(in.Folder); k != "" {
		return k, FromFolder, "It is in the " + folder + " folder."
	}
	if k := nameKind(in.Name); k != "" {
		return k, FromName, "Its file name says " + layout.InWords(k) + "."
	}
	return "", "", ""
}

// folderKind reads the deepest kind folder in a found file's folder, and the
// first folder below it whose name is a base model.
func folderKind(folder string) (k layout.Kind, name, base string) {
	parts := strings.Split(folder, "/")
	for i := len(parts) - 1; i >= 0; i-- {
		kind, ok := layout.KindOfFolder(parts[i])
		if !ok {
			continue
		}
		for _, p := range parts[i+1:] {
			if b, ok := isBaseName(p); ok {
				return kind, parts[i], b
			}
		}
		return kind, parts[i], ""
	}
	return "", "", ""
}

// nameWords are words in file names that say a kind, tried in order on the
// lower-cased stem with every run of other characters made "_" and "_" at
// both ends.
var nameWords = []struct {
	kind  layout.Kind
	words []string
}{
	{layout.IPAdapter, []string{"ip_adapter", "ipadapter"}},
	{layout.ControlNet, []string{"controlnet", "_control_", "_t2i_adapter"}},
	{layout.CLIPVision, []string{"clip_vision", "clipvision", "image_encoder"}},
	{layout.LoRA, []string{"_lora_", "_locon_", "_loha_", "_lokr_", "_lycoris_", "_dora_"}},
	{layout.VAE, []string{"_vae_", "_ae_"}},
	{layout.Upscaler, []string{"esrgan", "_upscale", "_2x_", "_4x_", "_8x_", "_x2_", "_x4_", "_swinir", "_scunet"}},
	{layout.TextEncoder, []string{"_t5", "_umt5", "_clip_l_", "_clip_g_", "text_encoder"}},
	{layout.MotionModule, []string{"_mm_sd", "motion_module", "animatediff"}},
	{layout.Hypernetwork, []string{"hypernet"}},
	{layout.Detection, []string{"_yolo", "_bbox_", "_segm_"}},
	{layout.Embedding, []string{"_embedding_", "_textual_inversion_"}},
	{layout.DiffusionModel, []string{"_unet_"}},
}

func nameKind(name string) layout.Kind {
	stem := strings.ToLower(strings.TrimSuffix(name, path.Ext(name)))
	var b strings.Builder
	b.WriteByte('_')
	for _, r := range stem {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r > 0x7f {
			b.WriteRune(r)
		} else if !strings.HasSuffix(b.String(), "_") {
			b.WriteByte('_')
		}
	}
	b.WriteByte('_')
	n := b.String()
	for _, w := range nameWords {
		for _, word := range w.words {
			if strings.Contains(n, word) {
				return w.kind
			}
		}
	}
	return ""
}

// base finds the base model: the service's, other tools' files', the
// header's (its tensors, then its metadata), then a base subfolder the file
// sits in.
func base(in Input) (string, string) {
	if b := FoldBase(in.ServiceBase); b != "" {
		return b, FromService
	}
	if b := FoldBase(in.SidecarBase); b != "" {
		return b, FromSidecar
	}
	if h := in.Header; h != nil {
		if b := tensorBase(h); b != "" {
			return b, FromHeader
		}
		for _, key := range []string{"ss_base_model_version", "general.architecture", "modelspec.architecture"} {
			if b, known := foldBase(h.Meta[key]); known {
				return b, FromHeader
			}
		}
	}
	if _, _, b := folderKind(in.Folder); b != "" {
		return b, FromFolder
	}
	return "", ""
}
