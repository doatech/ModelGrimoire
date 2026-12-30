package classify

import (
	"encoding/binary"
	"errors"
	"math"
	"math/bits"
	"strconv"
	"strings"
)

// A GGUF file is the magic "GGUF", a version, the tensor and key/value
// counts, the key/values, then each tensor's name, shape, type and offset.
// Version 1 has 32-bit counts and lengths, later ones 64-bit.

// Caps (docs/security.md, "Outside content").
const (
	maxKVs        = 1 << 20
	maxString     = 1 << 20
	maxArray      = 16 << 20
	maxName       = 64 << 10
	maxTensors    = 1 << 20
	maxGGUFDims   = 8 // GGML has 4
	maxArrayDepth = 4
)

// errShort says the bytes ran out before the header did.
var errShort = errors.New("short")

type gguf struct {
	b    []byte
	i    int
	size int64  // the whole file's, -1 when not known
	v1   bool   // 32-bit counts and lengths
	want uint64 // when short: the bytes that would have done
}

func parseGGUF(head []byte, size int64) (Header, error) {
	r := &gguf{b: head, size: size}
	h, err := r.header()
	if errors.Is(err, errShort) {
		need := max(r.want, 2*uint64(len(head)))
		need = min(need, maxHeader)
		if size >= 0 {
			need = min(need, uint64(size))
		}
		return Header{}, &ShortError{Need: int64(need)}
	}
	if err != nil {
		return Header{}, err
	}
	return h, nil
}

// need checks that n more bytes are there: answers errShort when they are in
// the file but not in the bytes given, and malformed when past the end of
// the file or the cap.
func (r *gguf) need(n uint64) error {
	left := uint64(len(r.b) - r.i)
	if n <= left {
		return nil
	}
	if r.size >= 0 && n > uint64(r.size)-uint64(r.i) {
		return malformed("gguf: runs past the end of the file at byte %d", r.i)
	}
	if uint64(r.i) > maxHeader || n > maxHeader-uint64(r.i) {
		return malformed("gguf: header larger than 64 MiB")
	}
	r.want = uint64(r.i) + n
	return errShort
}

// room checks that count items of at least each bytes could fit in the rest
// of the file, so a huge count fails before it is looped over.
func (r *gguf) room(count, each uint64) error {
	if r.size < 0 {
		return nil
	}
	hi, lo := bits.Mul64(count, each)
	if hi != 0 || lo > uint64(r.size)-uint64(r.i) {
		return malformed("gguf: %d items can't fit in the file", count)
	}
	return nil
}

func (r *gguf) fixed(n int) (uint64, error) {
	if err := r.need(uint64(n)); err != nil {
		return 0, err
	}
	var v uint64
	switch n {
	case 1:
		v = uint64(r.b[r.i])
	case 2:
		v = uint64(binary.LittleEndian.Uint16(r.b[r.i:]))
	case 4:
		v = uint64(binary.LittleEndian.Uint32(r.b[r.i:]))
	default:
		v = binary.LittleEndian.Uint64(r.b[r.i:])
	}
	r.i += n
	return v, nil
}

func (r *gguf) u32() (uint64, error) { return r.fixed(4) }

// count reads a count or length: 32 bits in version 1, 64 after.
func (r *gguf) count() (uint64, error) {
	if r.v1 {
		return r.fixed(4)
	}
	return r.fixed(8)
}

// str reads a string of at most limit bytes.
func (r *gguf) str(limit uint64) (string, error) {
	n, err := r.count()
	if err != nil {
		return "", err
	}
	if n > limit {
		return "", malformed("gguf: a string of %d bytes", n)
	}
	if err := r.need(n); err != nil {
		return "", err
	}
	s := string(r.b[r.i : r.i+int(n)])
	r.i += int(n)
	return s, nil
}

func (r *gguf) header() (Header, error) {
	r.i = 4 // the magic
	v, err := r.u32()
	if err != nil {
		return Header{}, err
	}
	if v < 1 || v > 3 {
		return Header{}, malformed("gguf: version %d", v)
	}
	r.v1 = v == 1
	tensors, err := r.count()
	if err != nil {
		return Header{}, err
	}
	kvs, err := r.count()
	if err != nil {
		return Header{}, err
	}
	if tensors > maxTensors || kvs > maxKVs {
		return Header{}, malformed("gguf: %d tensors, %d key/values", tensors, kvs)
	}
	if err := r.room(kvs, 13); err != nil { // a key's length, a type, a byte
		return Header{}, err
	}
	h := Header{Format: GGUF, TensorCount: int64(tensors), Meta: make(map[string]string, min(kvs, 64))}
	for range kvs {
		key, err := r.str(maxString)
		if err != nil {
			return Header{}, err
		}
		if strings.HasPrefix(key, "tokenizer.") {
			return h, nil // the vocabulary follows, often megabytes, and nothing here needs it
		}
		typ, err := r.u32()
		if err != nil {
			return Header{}, err
		}
		val, err := r.value(typ, 0)
		if err != nil {
			return Header{}, err
		}
		h.Meta[key] = val
	}
	if err := r.room(tensors, 24); err != nil { // a name's length, dims, a type, an offset
		return Header{}, err
	}
	h.Tensors = make([]Tensor, 0, min(tensors, 1<<12))
	for range tensors {
		t, err := r.tensor()
		if err != nil {
			return Header{}, err
		}
		h.Tensors = append(h.Tensors, t)
	}
	return h, nil
}

func (r *gguf) tensor() (Tensor, error) {
	name, err := r.str(maxName)
	if err != nil {
		return Tensor{}, err
	}
	n, err := r.u32()
	if err != nil {
		return Tensor{}, err
	}
	if n > maxGGUFDims {
		return Tensor{}, malformed("gguf: a tensor with %d dimensions", n)
	}
	t := Tensor{Name: name, Shape: make([]int64, n)}
	for j := range t.Shape {
		d, err := r.count()
		if err != nil {
			return Tensor{}, err
		}
		if d > math.MaxInt64 {
			return Tensor{}, malformed("gguf: a dimension of %d", d)
		}
		t.Shape[j] = int64(d)
	}
	typ, err := r.u32()
	if err != nil {
		return Tensor{}, err
	}
	if _, err := r.fixed(8); err != nil { // the data's offset
		return Tensor{}, err
	}
	t.Type = "type " + strconv.FormatUint(typ, 10)
	if typ < uint64(len(ggmlTypes)) && ggmlTypes[typ].name != "" {
		g := ggmlTypes[typ]
		t.Type = g.name
		if e, ok := elements(t.Shape); ok && e%g.block == 0 {
			if hi, lo := bits.Mul64(uint64(e/g.block), uint64(g.size)); hi == 0 && lo <= math.MaxInt64 {
				t.Bytes = int64(lo)
			}
		}
	}
	return t, nil
}

// value reads a value of type typ as text; an array is summarised.
func (r *gguf) value(typ uint64, depth int) (string, error) {
	switch typ {
	case 0, 2, 4, 10: // unsigned
		v, err := r.fixed(ggufSizes[typ])
		return strconv.FormatUint(v, 10), err
	case 1, 3, 5, 11: // signed
		n := ggufSizes[typ]
		v, err := r.fixed(n)
		s := int64(v<<(64-8*n)) >> (64 - 8*n) // sign-extend
		return strconv.FormatInt(s, 10), err
	case 6:
		v, err := r.fixed(4)
		return strconv.FormatFloat(float64(math.Float32frombits(uint32(v))), 'g', -1, 32), err
	case 12:
		v, err := r.fixed(8)
		return strconv.FormatFloat(math.Float64frombits(v), 'g', -1, 64), err
	case 7:
		v, err := r.fixed(1)
		return strconv.FormatBool(v != 0), err
	case 8:
		return r.str(maxString)
	case 9:
		return r.array(depth)
	}
	return "", malformed("gguf: value type %d", typ)
}

// array passes over an array, checking each element, and summarises it.
func (r *gguf) array(depth int) (string, error) {
	if depth >= maxArrayDepth {
		return "", malformed("gguf: arrays nested too deep")
	}
	typ, err := r.u32()
	if err != nil {
		return "", err
	}
	n, err := r.count()
	if err != nil {
		return "", err
	}
	if n > maxArray {
		return "", malformed("gguf: an array of %d", n)
	}
	switch {
	case typ < uint64(len(ggufSizes)) && ggufSizes[typ] > 0:
		size := n * uint64(ggufSizes[typ])
		if err := r.need(size); err != nil {
			return "", err
		}
		r.i += int(size)
	case typ == 8:
		if err := r.room(n, 4); err != nil {
			return "", err
		}
		for range n {
			l, err := r.count()
			if err != nil {
				return "", err
			}
			if l > maxString {
				return "", malformed("gguf: a string of %d bytes", l)
			}
			if err := r.need(l); err != nil {
				return "", err
			}
			r.i += int(l)
		}
	case typ == 9:
		if err := r.room(n, 8); err != nil {
			return "", err
		}
		for range n {
			if _, err := r.array(depth + 1); err != nil {
				return "", err
			}
		}
	default:
		return "", malformed("gguf: array of type %d", typ)
	}
	return "[" + strconv.FormatUint(n, 10) + " × " + ggufTypeNames[typ] + "]", nil
}

// ggufSizes are the value types' sizes in bytes; 0 for string and array.
var ggufSizes = []int{1, 1, 2, 2, 4, 4, 4, 1, 0, 0, 8, 8, 8}

var ggufTypeNames = []string{"uint8", "int8", "uint16", "int16", "uint32", "int32", "float32",
	"bool", "string", "array", "uint64", "int64", "float64"}

// ggmlTypes are the tensor types: a block of elements and its size in bytes.
var ggmlTypes = []struct {
	name        string
	block, size int64
}{
	0: {"F32", 1, 4}, 1: {"F16", 1, 2}, 2: {"Q4_0", 32, 18}, 3: {"Q4_1", 32, 20},
	6: {"Q5_0", 32, 22}, 7: {"Q5_1", 32, 24}, 8: {"Q8_0", 32, 34}, 9: {"Q8_1", 32, 36},
	10: {"Q2_K", 256, 84}, 11: {"Q3_K", 256, 110}, 12: {"Q4_K", 256, 144}, 13: {"Q5_K", 256, 176},
	14: {"Q6_K", 256, 210}, 15: {"Q8_K", 256, 292}, 16: {"IQ2_XXS", 256, 66}, 17: {"IQ2_XS", 256, 74},
	18: {"IQ3_XXS", 256, 98}, 19: {"IQ1_S", 256, 50}, 20: {"IQ4_NL", 32, 18}, 21: {"IQ3_S", 256, 110},
	22: {"IQ2_S", 256, 82}, 23: {"IQ4_XS", 256, 136}, 24: {"I8", 1, 1}, 25: {"I16", 1, 2},
	26: {"I32", 1, 4}, 27: {"I64", 1, 8}, 28: {"F64", 1, 8}, 29: {"IQ1_M", 256, 56},
	30: {"BF16", 1, 2}, 34: {"TQ1_0", 256, 54}, 35: {"TQ2_0", 256, 66}, 39: {"MXFP4", 32, 17},
}

// fileTypes name general.file_type, what a GGUF was quantised to.
var fileTypes = map[string]string{
	"0": "F32", "1": "F16", "2": "Q4_0", "3": "Q4_1", "7": "Q8_0", "8": "Q5_0", "9": "Q5_1",
	"10": "Q2_K", "11": "Q3_K_S", "12": "Q3_K_M", "13": "Q3_K_L", "14": "Q4_K_S", "15": "Q4_K_M",
	"16": "Q5_K_S", "17": "Q5_K_M", "18": "Q6_K", "19": "IQ2_XXS", "20": "IQ2_XS", "21": "Q2_K_S",
	"22": "IQ3_XS", "23": "IQ3_XXS", "24": "IQ1_S", "25": "IQ4_NL", "26": "IQ3_S", "27": "IQ3_M",
	"28": "IQ2_S", "29": "IQ2_M", "30": "IQ4_XS", "31": "IQ1_M", "32": "BF16", "36": "TQ1_0",
	"37": "TQ2_0", "38": "MXFP4",
}

// elements multiplies a shape out; false when it overflows or is negative.
func elements(shape []int64) (int64, bool) {
	e := int64(1)
	for _, d := range shape {
		if d < 0 {
			return 0, false
		}
		hi, lo := bits.Mul64(uint64(e), uint64(d))
		if hi != 0 || lo > math.MaxInt64 {
			return 0, false
		}
		e = int64(lo)
	}
	return e, true
}
