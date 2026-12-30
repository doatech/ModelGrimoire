package classify

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"math"
	"testing"
)

// Builders of tiny synthetic headers: the bytes a real file starts with,
// without its tensors' data.

type spec struct {
	name, dtype string
	shape       []int64
}

// ten is an fp16 tensor; its shape defaults to 4×4.
func ten(name string, shape ...int64) spec {
	if len(shape) == 0 {
		shape = []int64{4, 4}
	}
	return spec{name, "F16", shape}
}

var dtypeSize = map[string]int64{"F16": 2, "BF16": 2, "F32": 4, "F64": 8, "F8_E4M3": 1, "F8_E5M2": 1, "I8": 1, "U8": 1, "U16": 2, "I64": 8}

// safetensorsHead builds a safetensors header and says how big the whole
// file would be.
func safetensorsHead(meta map[string]string, tensors ...spec) ([]byte, int64) {
	obj := map[string]any{}
	if meta != nil {
		obj["__metadata__"] = meta
	}
	var off int64
	for _, t := range tensors {
		n := dtypeSize[t.dtype]
		for _, d := range t.shape {
			n *= d
		}
		obj[t.name] = map[string]any{"dtype": t.dtype, "shape": t.shape, "data_offsets": []int64{off, off + n}}
		off += n
	}
	js, err := json.Marshal(obj)
	if err != nil {
		panic(err)
	}
	return rawSafetensors(js), int64(8+len(js)) + off
}

func rawSafetensors(js []byte) []byte {
	return append(binary.LittleEndian.AppendUint64(nil, uint64(len(js))), js...)
}

func names(ns ...string) []spec {
	out := make([]spec, len(ns))
	for i, n := range ns {
		out[i] = ten(n)
	}
	return out
}

// gguf value types.
const (
	gU32    = 4
	gF32    = 6
	gBool   = 7
	gString = 8
	gArray  = 9
	gU64    = 10
)

type kv struct {
	key string
	typ uint32
	val any // uint32, uint64, float32, bool, string, or []string for an array of strings
}

type ggufTensor struct {
	name  string
	typ   uint32
	shape []uint64
}

type ggufBuf struct {
	b  []byte
	v1 bool
}

func (g *ggufBuf) n(v uint64) {
	if g.v1 {
		g.b = binary.LittleEndian.AppendUint32(g.b, uint32(v))
		return
	}
	g.b = binary.LittleEndian.AppendUint64(g.b, v)
}

func (g *ggufBuf) str(s string) { g.n(uint64(len(s))); g.b = append(g.b, s...) }
func (g *ggufBuf) u32(v uint32) { g.b = binary.LittleEndian.AppendUint32(g.b, v) }

func ggufHead(version uint32, kvs []kv, tensors []ggufTensor) []byte {
	g := &ggufBuf{b: []byte("GGUF"), v1: version == 1}
	g.u32(version)
	g.n(uint64(len(tensors)))
	g.n(uint64(len(kvs)))
	for _, p := range kvs {
		g.str(p.key)
		g.u32(p.typ)
		switch v := p.val.(type) {
		case uint32:
			g.u32(v)
		case uint64:
			g.b = binary.LittleEndian.AppendUint64(g.b, v)
		case float32:
			g.u32(math.Float32bits(v))
		case bool:
			if v {
				g.b = append(g.b, 1)
			} else {
				g.b = append(g.b, 0)
			}
		case string:
			g.str(v)
		case []string:
			g.u32(gString)
			g.n(uint64(len(v)))
			for _, s := range v {
				g.str(s)
			}
		default:
			panic(fmt.Sprintf("no gguf value for %T", v))
		}
	}
	for _, t := range tensors {
		g.str(t.name)
		g.u32(uint32(len(t.shape)))
		for _, d := range t.shape {
			g.n(d)
		}
		g.u32(t.typ)
		g.b = binary.LittleEndian.AppendUint64(g.b, 0)
	}
	return g.b
}

// torchPickle builds a state dict the way torch.save does with protocol 2:
// each key, then a call to rebuild its tensor from a storage.
func torchPickle(keys ...string) []byte {
	b := []byte{0x80, 2, '}', 'q', 0, '('}
	for i, k := range keys {
		b = append(b, 'X')
		b = binary.LittleEndian.AppendUint32(b, uint32(len(k)))
		b = append(b, k...)
		b = append(b, "ctorch._utils\n_rebuild_tensor_v2\n((X\x07\x00\x00\x00storage"...)
		b = append(b, "ctorch\nHalfStorage\n"...)
		id := fmt.Sprint(i)
		b = append(b, 'X')
		b = binary.LittleEndian.AppendUint32(b, uint32(len(id)))
		b = append(b, id...)
		b = append(b, "X\x03\x00\x00\x00cpuK\x10tQK\x00K\x04\x85K\x01\x85\x89ccollections\nOrderedDict\n)RtR"...)
	}
	return append(b, 'u', '.')
}

// torchPickle4 is the same with protocol 4, whose globals are strings pushed
// before STACK_GLOBAL.
func torchPickle4(keys ...string) []byte {
	short := func(b []byte, s string) []byte { return append(append(b, 0x8c, byte(len(s))), s...) }
	b := []byte{0x80, 4, 0x95, 0, 0, 0, 0, 0, 0, 0, 0, '}', 0x94, '('}
	for _, k := range keys {
		b = short(b, k)
		b = append(b, 0x94)
		b = short(b, "torch._utils")
		b = append(b, 0x94)
		b = short(b, "_rebuild_tensor_v2")
		b = append(b, 0x94, 0x93, 0x94, ')', 'R')
	}
	return append(b, 'u', '.')
}

// torchZip puts a pickle in a zip as torch.save does, sizes in the local
// headers, then a tensor's bytes. descriptor writes the sizes after the
// data instead.
func torchZip(t testing.TB, pkl []byte, descriptor bool) []byte {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	add := func(name string, data []byte) {
		var w interface{ Write([]byte) (int, error) }
		var err error
		if descriptor {
			w, err = z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		} else {
			w, err = z.CreateRaw(&zip.FileHeader{Name: name, Method: zip.Store, CRC32: crc32.ChecksumIEEE(data),
				CompressedSize64: uint64(len(data)), UncompressedSize64: uint64(len(data))})
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	add("archive/data.pkl", pkl)
	add("archive/byteorder", []byte("little"))
	add("archive/data/0", make([]byte, 64))
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
