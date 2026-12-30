package classify

import (
	"cmp"
	"encoding/base64"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Summary is what a header says worth keeping per model (docs/spec.md, § 6
// "Classification"). It is stored as JSON; the thumbnail goes to a file.
type Summary struct {
	Tensors    int64             `json:"tensors,omitempty"`
	Parameters int64             `json:"parameters,omitempty"`
	Precision  string            `json:"precision,omitempty"` // the type holding the most bytes, "fp16", "Q4_K"; a mixed file's lowest
	Mixed      []string          `json:"mixed,omitempty"`     // a safetensors' other types holding a tenth of the bytes or more, largest first
	Quant      string            `json:"quant,omitempty"`     // a GGUF's: "Q4_K_M"
	Context    int64             `json:"context,omitempty"`   // a GGUF's context length
	Dim        int64             `json:"dim,omitempty"`       // a LoRA's network dim
	Tags       []Tag             `json:"tags,omitempty"`      // kohya's training tags, most used first
	ModelSpec  map[string]string `json:"modelspec,omitempty"` // modelspec.* without the prefix or the thumbnail
	Thumbnail  []byte            `json:"-"`                   // modelspec.thumbnail's picture; its type is unchecked
}

// Tag is a training tag and how many pictures had it.
type Tag struct {
	Tag   string `json:"tag"`
	Count int64  `json:"count"`
}

// Bounds on what a summary keeps of outside text.
const (
	maxTags       = 16
	maxTagLen     = 256
	maxSpecFields = 64
	maxSpecValue  = 4 << 10
	maxThumbnail  = 8 << 20 // as a sample picture (docs/spec.md, § 6 "Files beside a model")
)

func summarise(h *Header) Summary {
	s := Summary{Tensors: h.TensorCount}
	byType := map[string]int64{}
	for _, t := range h.Tensors {
		if e, ok := elements(t.Shape); ok && t.Shape != nil {
			s.Parameters += min(e, 1<<62-s.Parameters) // saturates rather than wraps
		}
		if t.Type != "" {
			byType[t.Type] += t.Bytes
		}
	}
	var most, all int64 = -1, 0
	for typ, n := range byType {
		all += n
		if n > most || n == most && typ < s.Precision {
			s.Precision, most = typ, n
		}
	}
	// Mixed with what: a few tensors of another type (a checkpoint's fp32
	// norms, its int64 ids) don't make a file mixed, a tenth of its bytes
	// does. A mixed file is named first by its lowest type, which is
	// what tells it from the plain file beside it. A GGUF's quant
	// already names its mix.
	if h.Format != GGUF && all > 0 {
		for typ, n := range byType {
			if typ != s.Precision && n >= (all+9)/10 {
				s.Mixed = append(s.Mixed, typ)
			}
		}
		if len(s.Mixed) > 0 {
			s.Mixed = append(s.Mixed, s.Precision)
			s.Precision = slices.MinFunc(s.Mixed, lower)
			s.Mixed = slices.DeleteFunc(s.Mixed, func(typ string) bool { return typ == s.Precision })
		}
		slices.SortFunc(s.Mixed, func(a, b string) int {
			return cmp.Or(cmp.Compare(byType[b], byType[a]), strings.Compare(a, b))
		})
		for i, typ := range s.Mixed {
			s.Mixed[i] = precisionName(typ)
		}
	}
	s.Precision = precisionName(s.Precision)
	if h.Format == GGUF {
		s.Quant = fileTypes[h.Meta["general.file_type"]]
		if s.Quant == "" {
			s.Quant = s.Precision
		}
		if s.Precision == "" {
			s.Precision = s.Quant // the tensors weren't read
		}
		if arch := h.Meta["general.architecture"]; arch != "" {
			s.Context, _ = strconv.ParseInt(h.Meta[arch+".context_length"], 10, 64)
		}
	}
	s.Dim = loraDim(h)
	s.Tags = tags(h.Meta["ss_tag_frequency"])
	var fields []string
	for k := range h.Meta {
		if strings.HasPrefix(k, "modelspec.") {
			fields = append(fields, k)
		}
	}
	slices.Sort(fields) // so the same fields are kept every time
	for _, k := range fields {
		field := k[len("modelspec."):]
		switch {
		case field == "thumbnail":
			s.Thumbnail = thumbnail(h.Meta[k])
		case len(s.ModelSpec) < maxSpecFields:
			if s.ModelSpec == nil {
				s.ModelSpec = map[string]string{}
			}
			s.ModelSpec[clip(field, maxTagLen)] = clip(h.Meta[k], maxSpecValue)
		}
	}
	return s
}

// Name is the precision as a list and a search show it: a GGUF's quant, else
// the precision, then what the file is mixed with ("int8 + bf16"). It
// is one type only for a file that isn't mixed.
func (s Summary) Name() string {
	if s.Quant != "" {
		return s.Quant
	}
	return strings.Join(append([]string{s.Precision}, s.Mixed...), " + ")
}

// lowest orders a safetensors' types from the lowest precision up: by width,
// an integer before a float of its width (docs/spec.md, § 6
// "Classification").
var lowest = []string{"I8", "U8", "F8_E4M3", "F8_E5M2", "I16", "F16", "BF16", "I32", "F32", "I64", "F64"}

// lower compares two types by their place in lowest; one with no place
// there comes after those that have one, by its name.
func lower(a, b string) int {
	ia, ib := slices.Index(lowest, a), slices.Index(lowest, b)
	if ia < 0 {
		ia = len(lowest)
	}
	if ib < 0 {
		ib = len(lowest)
	}
	return cmp.Or(cmp.Compare(ia, ib), strings.Compare(a, b))
}

// precisions name the types as people and file names do.
var precisions = map[string]string{
	"F64": "fp64", "F32": "fp32", "F16": "fp16", "BF16": "bf16",
	"F8_E4M3": "fp8_e4m3fn", "F8_E5M2": "fp8_e5m2",
	"I8": "int8", "U8": "uint8", "I16": "int16", "I32": "int32", "I64": "int64",
}

// precisionName is a type as precisions name it, else as the file does, cut
// to a tag's length: a safetensors' dtype is the file's own text.
func precisionName(typ string) string {
	if p, ok := precisions[typ]; ok {
		return p
	}
	return clip(typ, maxTagLen)
}

// loraDim is kohya's ss_network_dim, else the rank of the first lora_down or
// lora_A tensor.
func loraDim(h *Header) int64 {
	if d, err := strconv.ParseInt(h.Meta["ss_network_dim"], 10, 64); err == nil && d > 0 {
		return d
	}
	for _, t := range h.Tensors {
		if len(t.Shape) > 0 && strings.Contains(t.Name, "lora_") && (strings.Contains(t.Name, "lora_down") ||
			strings.Contains(t.Name, ".lora_A.") || strings.Contains(t.Name, ".lora_a.")) {
			return t.Shape[0]
		}
	}
	return 0
}

// tags reads kohya's ss_tag_frequency, {"dataset": {"tag": count}}, and
// answers the most used tags across the datasets.
func tags(freq string) []Tag {
	if freq == "" {
		return nil
	}
	counts := map[string]int64{}
	s := &scanner{b: []byte(freq)}
	err := s.object(func([]byte, bool) error {
		if s.peek() != '{' {
			return s.skip(0)
		}
		return s.object(func(key []byte, escaped bool) error {
			raw, err := s.number()
			if err != nil {
				return err
			}
			n, err := strconv.ParseFloat(string(raw), 64)
			if err == nil && n > 0 && n < 1<<53 && len(counts) < 1<<17 {
				counts[clip(strings.TrimSpace(text(key, escaped)), maxTagLen)] += int64(n)
			}
			return nil
		})
	})
	if err != nil || len(counts) == 0 {
		return nil
	}
	out := make([]Tag, 0, len(counts))
	for t, n := range counts {
		if t != "" {
			out = append(out, Tag{Tag: t, Count: n})
		}
	}
	slices.SortFunc(out, func(a, b Tag) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), strings.Compare(a.Tag, b.Tag))
	})
	return out[:min(len(out), maxTags)]
}

// thumbnail decodes a data URI's picture.
func thumbnail(uri string) []byte {
	rest, ok := strings.CutPrefix(uri, "data:image/")
	if !ok {
		return nil
	}
	_, data, ok := strings.Cut(rest, ";base64,")
	if !ok || base64.StdEncoding.DecodedLen(len(data)) > maxThumbnail {
		return nil
	}
	pic, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		pic, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(data, "="))
	}
	if err != nil || len(pic) == 0 {
		return nil
	}
	return pic
}

// clip cuts s to at most n bytes, on a character's edge.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
