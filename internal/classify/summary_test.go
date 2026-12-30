package classify

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestSummary(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\nnot really")
	freq := `{"10_moon": {"moon": 12, "sky": 3, "night": 5}, "5_sea": {"sky": 10, "sea": 4}, "x": 3}`
	h := st(t, map[string]string{
		"ss_network_module":      "networks.lora",
		"ss_network_dim":         "32",
		"ss_tag_frequency":       freq,
		"modelspec.title":        "Moon",
		"modelspec.architecture": "stable-diffusion-xl-v1-base/lora",
		"modelspec.thumbnail":    "data:image/png;base64," + base64.StdEncoding.EncodeToString(png),
	}, spec{"a.lora_down.weight", "F16", []int64{16, 320}}, spec{"b", "F32", []int64{10}}, spec{"c", "BF16", []int64{2, 2}})
	s := Classify(Input{Header: h}).Summary
	want := Summary{
		Tensors: 3, Parameters: 16*320 + 10 + 4, Precision: "fp16", Dim: 32,
		Tags:      []Tag{{"sky", 13}, {"moon", 12}, {"night", 5}, {"sea", 4}},
		ModelSpec: map[string]string{"title": "Moon", "architecture": "stable-diffusion-xl-v1-base/lora"},
		Thumbnail: png,
	}
	if !reflect.DeepEqual(s, want) {
		t.Fatalf("got %#v\nwant %#v", s, want)
	}
	js, err := json.Marshal(s)
	if err != nil || bytes.Contains(js, []byte("thumbnail")) {
		t.Fatalf("JSON %s, %v: the thumbnail stays out", js, err)
	}
}

func TestSummaryLoRADimFromTensors(t *testing.T) {
	for _, name := range []string{"lora_unet_x.lora_down.weight", "unet.x.lora_A.weight"} {
		h := st(t, nil, spec{name, "F16", []int64{8, 768}})
		if d := Classify(Input{Header: h}).Summary.Dim; d != 8 {
			t.Errorf("%s: dim %d, want 8", name, d)
		}
	}
}

func TestSummaryKeepsTheTopSixteenTags(t *testing.T) {
	var parts []string
	for i := range 40 {
		parts = append(parts, fmt.Sprintf("%q: %d", fmt.Sprint("tag", i), i))
	}
	h := st(t, map[string]string{"ss_tag_frequency": `{"d": {` + strings.Join(parts, ",") + `}}`}, ten("x"))
	tags := Classify(Input{Header: h}).Summary.Tags
	if len(tags) != 16 || tags[0] != (Tag{"tag39", 39}) || tags[15] != (Tag{"tag24", 24}) {
		t.Fatalf("%v", tags)
	}
}

func TestSummaryOfBrokenMetadata(t *testing.T) {
	h := st(t, map[string]string{"ss_tag_frequency": `{"d": {"a": "x"}}`, "modelspec.thumbnail": "data:image/png;base64,***",
		"ss_network_dim": "None", "modelspec.description": strings.Repeat("é", 3000)}, ten("x"))
	s := Classify(Input{Header: h}).Summary
	if s.Tags != nil || s.Thumbnail != nil || s.Dim != 0 {
		t.Fatalf("%+v", s)
	}
	if d := s.ModelSpec["description"]; len(d) > maxSpecValue || !strings.HasPrefix(d, "éé") || strings.ContainsRune(d, '�') {
		t.Fatalf("description kept as %d bytes", len(d))
	}
}

func TestGGUFSummary(t *testing.T) {
	llama := ggufHead(3, []kv{{"general.architecture", gString, "llama"}, {"general.file_type", gU32, uint32(15)},
		{"llama.context_length", gU32, uint32(8192)}, {"tokenizer.ggml.model", gString, "gpt2"}},
		[]ggufTensor{{"blk.0.attn_q.weight", 12, []uint64{256, 256}}})
	flux := ggufHead(3, []kv{{"general.architecture", gString, "flux"}}, []ggufTensor{
		{"double_blocks.0.x", 12, []uint64{3072, 3072}}, {"double_blocks.0.y", 14, []uint64{256, 256}}, {"img_in.bias", 0, []uint64{3072}}})
	cases := []struct {
		name string
		head []byte
		want Summary
	}{
		{"its file type, its tensors unread", llama, Summary{Tensors: 1, Quant: "Q4_K_M", Precision: "Q4_K_M", Context: 8192}},
		{"its tensors", flux, Summary{Tensors: 3, Parameters: 3072*3072 + 256*256 + 3072, Precision: "Q4_K", Quant: "Q4_K"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := Classify(Input{Header: headerOf(t, c.head, -1, "x.gguf")}).Summary
			if !reflect.DeepEqual(s, c.want) {
				t.Fatalf("got %+v, want %+v", s, c.want)
			}
		})
	}
}

// A file whose second type holds a tenth of its bytes or more is mixed, and
// says with what (#236); a few tensors of another type don't make it so. It
// is named first by its lowest type, not the one with the most bytes (#246).
func TestSummaryMixedPrecision(t *testing.T) {
	gguf := ggufHead(3, []kv{{"general.architecture", gString, "flux"}}, []ggufTensor{
		{"double_blocks.0.x", 12, []uint64{64, 64}}, {"double_blocks.0.y", 0, []uint64{64, 64}}})
	cases := []struct {
		name      string
		h         *Header
		precision string
		mixed     []string
		named     string
	}{
		{"6 parts bf16, 3 int8, under a tenth fp8", st(t, nil, spec{"a", "BF16", []int64{300}}, spec{"b", "I8", []int64{300}}, spec{"c", "F8_E4M3", []int64{90}}),
			"int8", []string{"bf16"}, "int8 + bf16"},
		{"the rest largest first", st(t, nil, spec{"a", "F32", []int64{100}}, spec{"b", "F8_E4M3", []int64{100}}, spec{"c", "F16", []int64{150}}),
			"fp8_e4m3fn", []string{"fp32", "fp16"}, "fp8_e4m3fn + fp32 + fp16"},
		{"two types of one width", st(t, nil, spec{"a", "BF16", []int64{100}}, spec{"b", "F16", []int64{100}}),
			"fp16", []string{"bf16"}, "fp16 + bf16"},
		{"two types of one width, the other way round", st(t, nil, spec{"a", "F16", []int64{100}}, spec{"b", "BF16", []int64{300}}),
			"fp16", []string{"bf16"}, "fp16 + bf16"},
		{"an integer before a float of its width", st(t, nil, spec{"a", "F8_E5M2", []int64{400}}, spec{"b", "U8", []int64{100}}, spec{"c", "F8_E4M3", []int64{100}}),
			"uint8", []string{"fp8_e5m2", "fp8_e4m3fn"}, "uint8 + fp8_e5m2 + fp8_e4m3fn"},
		{"a type with no place in the order comes last", st(t, nil, spec{"a", "U16", []int64{100}}, spec{"b", "F64", []int64{100}}),
			"fp64", []string{"U16"}, "fp64 + U16"},
		{"a sliver of other types", st(t, nil, spec{"a", "F16", []int64{1000}}, spec{"b", "F32", []int64{40}}, spec{"ids", "I64", []int64{1, 9}}),
			"fp16", nil, "fp16"},
		{"a sliver of a lower type", st(t, nil, spec{"a", "BF16", []int64{1000}}, spec{"b", "I8", []int64{90}}),
			"bf16", nil, "bf16"},
		{"one type", st(t, nil, ten("a")), "fp16", nil, "fp16"},
		{"a GGUF's quant names its mix", headerOf(t, gguf, -1, "x.gguf"), "fp32", nil, "fp32"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := Classify(Input{Header: c.h}).Summary
			if s.Precision != c.precision || !reflect.DeepEqual(s.Mixed, c.mixed) || s.Name() != c.named {
				t.Fatalf("precision %q mixed %q named %q, want %q %q %q", s.Precision, s.Mixed, s.Name(), c.precision, c.mixed, c.named)
			}
		})
	}
	if got := (Summary{Precision: "Q4_K", Quant: "Q4_K_M"}).Name(); got != "Q4_K_M" {
		t.Fatalf("a GGUF is named %q, want its quant", got)
	}
}

// The parameter count saturates: two tensors whose elements together pass
// what an int64 holds added up to a negative count, kept in the model's row.
func TestTheParameterCountSaturates(t *testing.T) {
	huge := Tensor{Shape: []int64{999999999999999999, 9}}
	s := summarise(&Header{Tensors: []Tensor{huge, huge, {Shape: []int64{4}}}})
	if s.Parameters != 1<<62 {
		t.Fatalf("Parameters = %d, want it held at 1<<62", s.Parameters)
	}
}
