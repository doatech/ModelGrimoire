package classify

import (
	"encoding/binary"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestParseFormats(t *testing.T) {
	stHead, stSize := safetensorsHead(nil, ten("a"))
	zipped := torchZip(t, torchPickle("a.weight"), false)
	plainZip := torchZip(t, torchPickle("a.weight"), false)
	copy(plainZip[30+len("archive/data"):], "x") // data.pkl becomes data.xkl
	cases := []struct {
		name       string
		head       []byte
		size       int64
		file       string
		format     Format
		canRunCode bool
	}{
		{"safetensors", stHead, stSize, "a.safetensors", Safetensors, false},
		{"safetensors named as a pickle", stHead, stSize, "a.ckpt", Safetensors, true},
		{"GGUF named as a pickle", ggufHead(3, nil, nil), -1, "a.bin", GGUF, true},
		{"GGUF", ggufHead(3, nil, nil), -1, "a.gguf", GGUF, false},
		{"zipped pickle", zipped, int64(len(zipped)), "a.pt", Pickle, true},
		{"raw pickle", torchPickle("a.weight"), -1, "a.bin", Pickle, true},
		{"a zip without a pickle, named as one", plainZip, int64(len(plainZip)), "a.pth", OtherFormat, true},
		{"a zip without a pickle", plainZip, int64(len(plainZip)), "a.zip", OtherFormat, false},
		{"ONNX", make([]byte, 100), 100, "a.onnx", ONNX, false},
		{"something else named as a pickle", make([]byte, 100), 100, "a.bin", OtherFormat, true},
		{"something else", make([]byte, 100), 100, "a.dat", OtherFormat, false},
		{"a tiny file", []byte("hi"), 2, "a.pt", OtherFormat, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h, err := Parse(c.head, c.size, c.file)
			if err != nil {
				t.Fatal(err)
			}
			if h.Format != c.format || h.CanRunCode != c.canRunCode {
				t.Fatalf("format %q, can run code %v; want %q, %v", h.Format, h.CanRunCode, c.format, c.canRunCode)
			}
		})
	}
}

// A service's file is a pickle by its name, as the walk's are (spec § 6).
func TestPickleNames(t *testing.T) {
	for name, want := range map[string]bool{"a.ckpt": true, "A.PT": true, "dir/a.pth": true, "pytorch_model.bin": true,
		"a.safetensors": false, "a.gguf": false, "a.ckpt.json": false, "ckpt": false} {
		if PickleName(name) != want {
			t.Errorf("PickleName(%q) = %v", name, !want)
		}
	}
}

func TestParseAsksForMore(t *testing.T) {
	head, size := safetensorsHead(map[string]string{"a": strings.Repeat("x", 5000)}, ten("w"))
	cases := []struct {
		name string
		head []byte
		size int64
		need int64
	}{
		{"safetensors: exactly its header", head[:1000], size, int64(len(head))},
		{"safetensors, size unknown", head[:1000], -1, int64(len(head))},
		{"too few bytes to tell", head[:5], -1, sniff},
		{"too few bytes to tell, in a small file", head[:5], 12, 12},
		{"GGUF: double", ggufHead(3, []kv{{"general.name", gString, strings.Repeat("n", 300)}}, nil)[:40], -1, 80},
		{"GGUF: what a string needs", ggufHead(3, []kv{{"general.name", gString, strings.Repeat("n", 9000)}}, nil)[:1000], -1, 24 + 8 + 12 + 4 + 8 + 9000},
		{"GGUF: no more than the file", ggufHead(3, []kv{{"general.name", gString, strings.Repeat("n", 300)}}, nil)[:200], 356, 356},
		{"zipped pickle: its whole entry", torchZip(t, torchPickle(strings.Repeat("k", 4000)), false)[:500], -1, 0},
		{"raw pickle: double", torchPickle(strings.Repeat("k", 4000))[:500], -1, 1000},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse(c.head, c.size, "model.x")
			var short *ShortError
			if !errors.As(err, &short) {
				t.Fatalf("got %v, want a ShortError", err)
			}
			if c.need != 0 && short.Need != c.need {
				t.Fatalf("needs %d, want %d", short.Need, c.need)
			}
			if short.Need <= int64(len(c.head)) {
				t.Fatalf("needs %d, but has %d", short.Need, len(c.head))
			}
		})
	}
}

func TestZippedPickleAsksForItsEntry(t *testing.T) {
	var keys []string
	for i := range 200 {
		keys = append(keys, fmt.Sprintf("model.layers.%d.weight", i))
	}
	file := torchZip(t, torchPickle(keys...), false)
	_, err := Parse(file[:500], -1, "model.ckpt")
	var short *ShortError
	if !errors.As(err, &short) {
		t.Fatalf("got %v", err)
	}
	h, err := Parse(file[:short.Need], -1, "model.ckpt")
	if err != nil || len(h.Tensors) != 200 || h.Tensors[199].Name != keys[199] {
		t.Fatalf("with %d bytes: %v, %d keys", short.Need, err, len(h.Tensors))
	}
}

func TestParseRefusesMalformed(t *testing.T) {
	st := func(js string) []byte { return rawSafetensors([]byte(js)) }
	withLength := func(n uint64) []byte {
		return append(binary.LittleEndian.AppendUint64(nil, n), `{"a":{"dtype":"F16","shape":[1],"data_offsets":[0,2]}}`...)
	}
	good := `{"dtype":"F16","shape":[1],"data_offsets":[0,2]}`
	cases := []struct {
		name string
		head []byte
		size int64
		file string
	}{
		{"a header past the end of the file", withLength(60 << 20), 1024, "a.safetensors"},
		{"a header past 64 MiB", withLength(64<<20 + 1), -1, "a.safetensors"},
		{"a header of one byte", withLength(1), -1, "a.safetensors"},
		{"not JSON", st(`{"abcdefgh":`), -1, "a.safetensors"},
		{"not an object", st(`["a", "b", "c", "d"]`), -1, "a.safetensors"},
		{"bytes after the header", st(`{"a":` + good + `}xx`), -1, "a.safetensors"},
		{"no offsets", st(`{"a":{"dtype":"F16","shape":[1]}}`), -1, "a.safetensors"},
		{"no dtype", st(`{"a":{"shape":[1],"data_offsets":[0,2]}}`), -1, "a.safetensors"},
		{"offsets backwards", st(`{"a":{"dtype":"F16","shape":[1],"data_offsets":[2,0]}}`), -1, "a.safetensors"},
		{"offsets past the file", st(`{"a":` + good + `}`), int64(8 + len(`{"a":`+good+`}`) + 1), "a.safetensors"},
		{"three offsets", st(`{"a":{"dtype":"F16","shape":[1],"data_offsets":[0,1,2]}}`), -1, "a.safetensors"},
		{"a negative dimension", st(`{"a":{"dtype":"F16","shape":[-1],"data_offsets":[0,2]}}`), -1, "a.safetensors"},
		{"a fractional dimension", st(`{"a":{"dtype":"F16","shape":[1.5],"data_offsets":[0,2]}}`), -1, "a.safetensors"},
		{"a dimension too big", st(`{"a":{"dtype":"F16","shape":[1234567890123456789],"data_offsets":[0,2]}}`), -1, "a.safetensors"},
		{"a bad escape", st(`{"a\q":` + good + `}`), -1, "a.safetensors"},
		{"a control character", st("{\"a\x01\":" + good + `}`), -1, "a.safetensors"},
		{"too deep", st(`{"a":{"dtype":"F16","shape":[1],"data_offsets":[0,2],"x":` + strings.Repeat("[", 100) + strings.Repeat("]", 100) + `}}`), -1, "a.safetensors"},
		{"GGUF version 0", ggufHead(0, nil, nil), -1, "a.gguf"},
		{"GGUF version 4", ggufHead(4, nil, nil), -1, "a.gguf"},
		{"GGUF without its magic", make([]byte, 64), -1, "a.gguf"},
		{"GGUF value type 13", ggufHead(3, []kv{{"a", 13, uint32(0)}}, nil), -1, "a.gguf"},
		{"GGUF version 9, named as a pickle", ggufHead(9, nil, nil), -1, "a.ckpt"},
		{"a header past the end of the file, named as a pickle", withLength(60 << 20), 1024, "a.bin"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			size := c.size
			if size == -1 {
				size = int64(len(c.head)) + 1<<20
			}
			if _, err := Parse(c.head, size, c.file); !errors.Is(err, ErrMalformed) {
				t.Fatalf("got %v, want a malformed header", err)
			}
		})
	}
}

func TestSafetensorsHeader(t *testing.T) {
	js := `{"__metadata__":{"format":"pt","n":3,"o":{"a":[1]}},` +
		`"café.😀.\ud800x":{"dtype":"BF16","shape":[2,3],"data_offsets":[0,12],"extra":[true,null,-1.5e3]},` +
		`"scalar":{"dtype":"F32","shape":[],"data_offsets":[12,16]}}   `
	h, err := Parse(rawSafetensors([]byte(js)), int64(8+len(js)+16), "x.safetensors")
	if err != nil {
		t.Fatal(err)
	}
	want := Header{Format: Safetensors, TensorCount: 2,
		Meta: map[string]string{"format": "pt", "n": "3", "o": `{"a":[1]}`},
		Tensors: []Tensor{
			{Name: "café.😀.�x", Type: "BF16", Shape: []int64{2, 3}, Bytes: 12},
			{Name: "scalar", Type: "F32", Shape: []int64{}, Bytes: 4},
		}}
	if !reflect.DeepEqual(h, want) {
		t.Fatalf("got %#v\nwant %#v", h, want)
	}
}

func TestGGUFHeader(t *testing.T) {
	for _, version := range []uint32{1, 2, 3} {
		head := ggufHead(version, []kv{
			{"general.architecture", gString, "flux"},
			{"general.file_type", gU32, uint32(15)},
			{"general.flag", gBool, true},
			{"x.scale", gF32, float32(0.5)},
			{"x.big", gU64, uint64(1 << 40)},
			{"x.list", gArray, []string{"a", "bb", "ccc"}},
		}, []ggufTensor{
			{"double_blocks.0.img_attn.qkv.weight", 12, []uint64{3072, 9216}},
			{"img_in.bias", 0, []uint64{3072}},
			{"odd", 200, []uint64{7}},
		})
		h, err := Parse(head, int64(len(head)), "x.gguf")
		if err != nil {
			t.Fatalf("version %d: %v", version, err)
		}
		want := Header{Format: GGUF, TensorCount: 3, Meta: map[string]string{
			"general.architecture": "flux", "general.file_type": "15", "general.flag": "true",
			"x.scale": "0.5", "x.big": "1099511627776", "x.list": "[3 × string]",
		}, Tensors: []Tensor{
			{Name: "double_blocks.0.img_attn.qkv.weight", Type: "Q4_K", Shape: []int64{3072, 9216}, Bytes: 3072 * 9216 / 256 * 144},
			{Name: "img_in.bias", Type: "F32", Shape: []int64{3072}, Bytes: 3072 * 4},
			{Name: "odd", Type: "type 200", Shape: []int64{7}},
		}}
		if !reflect.DeepEqual(h, want) {
			t.Fatalf("version %d: got %#v\nwant %#v", version, h, want)
		}
	}
}

func TestGGUFStopsAtTheTokenizer(t *testing.T) {
	vocab := make([]string, 50000)
	for i := range vocab {
		vocab[i] = "token"
	}
	head := ggufHead(3, []kv{
		{"general.architecture", gString, "llama"},
		{"llama.context_length", gU32, uint32(8192)},
		{"tokenizer.ggml.tokens", gArray, vocab},
		{"after", gString, "never read"},
	}, []ggufTensor{{"blk.0.attn_q.weight", 12, []uint64{4096, 4096}}})
	h, err := Parse(head[:2000], -1, "x.gguf") // the vocabulary is far past these bytes
	if err != nil {
		t.Fatal(err)
	}
	if h.Meta["llama.context_length"] != "8192" || h.Meta["after"] != "" || len(h.Tensors) != 0 || h.TensorCount != 1 {
		t.Fatalf("%+v", h)
	}
}

func TestPickleKeys(t *testing.T) {
	keys := []string{"state_dict", "model.diffusion_model.out.2.weight", "first_stage_model.decoder.up.0.x"}
	for name, file := range map[string][]byte{
		"protocol 2":                 torchPickle(keys...),
		"protocol 4":                 torchPickle4(keys...),
		"zipped":                     torchZip(t, torchPickle(keys...), false),
		"zipped, sizes after":        torchZip(t, torchPickle4(keys...), true),
		"old format, data following": append(append(torchPickle("magic"), torchPickle(keys...)...), 0x10, 0, 0, 0, 0xff, 0x80),
	} {
		t.Run(name, func(t *testing.T) {
			h, err := Parse(file, int64(len(file)), "model.ckpt")
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, k := range h.Tensors {
				if k.Name != "magic" {
					got = append(got, k.Name)
				}
			}
			if !reflect.DeepEqual(got, keys) {
				t.Fatalf("keys %q, want %q", got, keys)
			}
			if strings.HasPrefix(name, "zipped") && (len(h.Entries) == 0 || h.Entries[0] != "archive/data.pkl") {
				t.Fatalf("entries %q", h.Entries)
			}
		})
	}
}

// TestHugeLengthsAllocateNothing feeds lengths and counts far past the bytes
// given: each must fail, or ask for more, without allocating what it claims.
func TestHugeLengthsAllocateNothing(t *testing.T) {
	ggufWith := func(rest ...byte) []byte {
		b := append([]byte("GGUF"), 3, 0, 0, 0)
		return append(b, rest...)
	}
	u64 := func(v uint64) []byte { return binary.LittleEndian.AppendUint64(nil, v) }
	cat := func(parts ...[]byte) []byte {
		var b []byte
		for _, p := range parts {
			b = append(b, p...)
		}
		return append(b, make([]byte, 1024-len(b)%1024)...)
	}
	key := cat(u64(1), []byte("k"))[:9]
	cases := []struct {
		name string
		head []byte
	}{
		{"safetensors claims 60 MB", cat(u64(60<<20), []byte("{"))},
		{"safetensors claims 2^63", cat(u64(1<<63), []byte("{"))},
		{"GGUF claims 2^60 key/values", ggufWith(cat(u64(0), u64(1<<60))...)},
		{"GGUF claims 1 M key/values", ggufWith(cat(u64(0), u64(1<<20))...)},
		{"GGUF claims 2^60 tensors", ggufWith(cat(u64(1<<60), u64(0))...)},
		{"GGUF claims a 2^62-byte key", ggufWith(cat(u64(0), u64(1), u64(1<<62))...)},
		{"GGUF claims a 1 MiB key", ggufWith(cat(u64(0), u64(1), u64(1<<20))...)},
		{"GGUF claims a 2^40-byte string", ggufWith(cat(u64(0), u64(1), key, []byte{8, 0, 0, 0}, u64(1<<40))...)},
		{"GGUF claims 16 M strings", ggufWith(cat(u64(0), u64(1), key, []byte{9, 0, 0, 0, 8, 0, 0, 0}, u64(16<<20-1))...)},
		{"GGUF claims 2^50 numbers", ggufWith(cat(u64(0), u64(1), key, []byte{9, 0, 0, 0, 4, 0, 0, 0}, u64(1<<50))...)},
		{"GGUF claims 16 M arrays", ggufWith(cat(u64(0), u64(1), key, []byte{9, 0, 0, 0, 9, 0, 0, 0}, u64(16<<20-1))...)},
		{"GGUF claims a 64 KiB tensor name", ggufWith(cat(u64(1), u64(0), u64(64<<10))...)},
		{"pickle claims a 2^62-byte string", cat([]byte{0x80, 4, 0x8d}, u64(1<<62))},
		{"zip claims a 4 GB pickle", cat([]byte("PK\x03\x04"), make([]byte, 14), []byte{0xfe, 0xff, 0xff, 0xff, 0, 0, 0, 0, 8, 0, 0, 0}, []byte("data.pkl"))},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, size := range []int64{int64(len(c.head)), -1} {
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				for range 10 {
					_, err := Parse(c.head, size, "x")
					var short *ShortError
					if errors.As(err, &short) && (short.Need <= int64(len(c.head)) || short.Need > maxHeader) {
						t.Fatalf("size %d: asks for %d", size, short.Need)
					}
				}
				runtime.ReadMemStats(&after)
				if n := after.TotalAlloc - before.TotalAlloc; n > 10*64<<10 {
					t.Fatalf("size %d: allocated %d bytes in 10 reads", size, n)
				}
			}
		})
	}
}
