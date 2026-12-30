package classify

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
)

// fuzzParse checks what holds for any bytes: no panic; with the whole file
// given, never a request for more; asked for more, more than was given and
// no more than the cap; read, classified without a panic and summarised to
// JSON.
func fuzzParse(t *testing.T, data []byte, name string) {
	for _, size := range []int64{int64(len(data)), -1, int64(len(data)) + 1<<20} {
		h, err := Parse(data, size, name)
		var short *ShortError
		switch {
		case errors.As(err, &short):
			if size == int64(len(data)) {
				t.Fatalf("asks for %d bytes of a %d-byte file", short.Need, size)
			}
			if short.Need <= int64(len(data)) || short.Need > maxHeader || (size >= 0 && short.Need > size) {
				t.Fatalf("asks for %d bytes, given %d of %d", short.Need, len(data), size)
			}
		case err != nil:
			if !errors.Is(err, ErrMalformed) {
				t.Fatalf("an error that isn't a malformed header: %v", err)
			}
		default:
			if len(h.Tensors) > len(data) {
				t.Fatalf("%d tensors from %d bytes", len(h.Tensors), len(data))
			}
			r := Classify(Input{Header: &h, Name: name, Folder: "loras/SDXL"})
			if _, err := json.Marshal(r); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func FuzzSafetensors(f *testing.F) {
	lora, _ := safetensorsHead(map[string]string{"ss_network_module": "networks.lora", "ss_tag_frequency": `{"a": {"b": 1}}`},
		spec{"x.lora_down.weight", "F16", []int64{4, 8}})
	ckpt, _ := safetensorsHead(nil, names("model.diffusion_model.x", "first_stage_model.encoder.down.0.x")...)
	for _, seed := range [][]byte{lora, ckpt, rawSafetensors([]byte(`{"aé":{"dtype":"F16","shape":[],"data_offsets":[0,0]}}`))} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, data []byte) { fuzzParse(t, data, "model.safetensors") })
}

func FuzzGGUF(f *testing.F) {
	f.Add(ggufHead(3, []kv{{"general.architecture", gString, "flux"}, {"general.file_type", gU32, uint32(15)}},
		[]ggufTensor{{"double_blocks.0.x", 12, []uint64{256, 2}}}))
	f.Add(ggufHead(1, []kv{{"a", gArray, []string{"x", "y"}}, {"b", gF32, float32(1)}}, nil))
	f.Add(ggufHead(2, []kv{{"tokenizer.ggml.tokens", gArray, []string{"x"}}}, nil))
	f.Fuzz(func(t *testing.T, data []byte) { fuzzParse(t, data, "model.gguf") })
}

func FuzzPickle(f *testing.F) {
	f.Add(torchPickle("model.diffusion_model.x", "string_to_param"))
	f.Add(torchPickle4("lora_unet_x.lora_down.weight"))
	f.Add(torchZip(f, torchPickle("a.weight"), false))
	f.Add(torchZip(f, torchPickle4("a.weight"), true))
	f.Fuzz(func(t *testing.T, data []byte) { fuzzParse(t, data, "model.ckpt") })
}

// sdxlHead is a header the size of an SDXL checkpoint's: about 2,500
// tensors.
func sdxlHead() ([]byte, int64) {
	var ts []spec
	params := []string{"attn1.to_q.weight", "attn1.to_k.weight", "attn1.to_v.weight", "attn1.to_out.0.weight",
		"attn2.to_q.weight", "ff.net.0.proj.weight", "ff.net.2.weight", "norm1.weight"}
	for b := range 21 {
		for i := range 10 {
			for _, p := range params {
				ts = append(ts, ten(fmt.Sprintf("model.diffusion_model.input_blocks.%d.1.transformer_blocks.%d.%s", b, i, p), 640, 640))
			}
		}
	}
	for l := range 12 {
		for p := range 16 {
			ts = append(ts, ten(fmt.Sprintf("conditioner.embedders.0.transformer.text_model.encoder.layers.%d.self_attn.p%d.weight", l, p), 768, 768))
		}
	}
	for l := range 32 {
		for p := range 12 {
			ts = append(ts, ten(fmt.Sprintf("conditioner.embedders.1.model.transformer.resblocks.%d.attn.p%d.weight", l, p), 1280, 1280))
		}
	}
	for d := range 4 {
		for b := range 62 {
			ts = append(ts, ten(fmt.Sprintf("first_stage_model.encoder.down.%d.block.%d.conv1.weight", d, b), 128, 128, 3, 3))
		}
	}
	return safetensorsHead(map[string]string{"modelspec.architecture": "stable-diffusion-xl-v1-base", "modelspec.title": "SDXL"}, ts...)
}

// BenchmarkClassifySDXL reads and classifies an SDXL checkpoint's header;
// the budget is 5 ms (docs/performance.md).
func BenchmarkClassifySDXL(b *testing.B) {
	head, size := sdxlHead()
	b.SetBytes(int64(len(head)))
	for b.Loop() {
		h, err := Parse(head, size, "sdxl.safetensors")
		if err != nil {
			b.Fatal(err)
		}
		if r := Classify(Input{Header: &h}); r.Kind != "checkpoint" || r.Base != "SDXL" {
			b.Fatalf("%+v", r)
		}
	}
}
