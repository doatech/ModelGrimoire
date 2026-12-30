package classify

import (
	"encoding/binary"
	"errors"
	"slices"
)

// A safetensors file is an 8-byte little-endian length, a JSON header of that
// many bytes naming each tensor's dtype, shape and data offsets (plus
// __metadata__, strings to strings), then the data.

// maxDims bounds a tensor's shape; real ones have at most 5.
const maxDims = 16

func parseSafetensors(head []byte, size int64) (Header, error) {
	if len(head) < 8 {
		return Header{}, malformed("safetensors: shorter than its length")
	}
	n := binary.LittleEndian.Uint64(head)
	if n < 2 || n > maxHeader {
		return Header{}, malformed("safetensors: header length %d", n)
	}
	end := 8 + int64(n)
	if int64(len(head)) < end {
		return Header{}, short(end, size)
	}
	data := int64(-1) // bytes after the header, when known
	if size >= 0 {
		data = size - end
	}
	h := Header{Format: Safetensors}
	s := &scanner{b: head[8:end]}
	h.Tensors = make([]Tensor, 0, min(n/96, 1<<14)) // an entry takes about 100 bytes
	err := s.object(func(key []byte, escaped bool) error {
		if string(key) == "__metadata__" {
			m, err := s.meta()
			h.Meta = m
			return err
		}
		t, err := s.tensor(data)
		t.Name = text(key, escaped)
		h.Tensors = append(h.Tensors, t)
		return err
	})
	if err != nil {
		return Header{}, malformed("safetensors: %v at byte %d", err, 8+s.i)
	}
	for _, c := range s.b[s.i:] {
		if c != ' ' && c != 0 { // writers pad the header with spaces
			return Header{}, malformed("safetensors: bytes after the header")
		}
	}
	h.TensorCount = int64(len(h.Tensors))
	return h, nil
}

// meta reads __metadata__. Its values should be strings; another value is
// kept as its JSON.
func (s *scanner) meta() (map[string]string, error) {
	m := map[string]string{}
	err := s.object(func(key []byte, escaped bool) error {
		k := text(key, escaped)
		if s.peek() == '"' {
			raw, esc, err := s.str()
			m[k] = text(raw, esc)
			return err
		}
		start := s.i
		err := s.skip(0)
		m[k] = string(s.b[start:s.i])
		return err
	})
	return m, err
}

// tensor reads one tensor's entry; data is the bytes after the header, -1
// when not known.
func (s *scanner) tensor(data int64) (Tensor, error) {
	var t Tensor
	var shape [maxDims]int64
	var offsets [2]int64
	dims, offs := -1, 0
	err := s.object(func(key []byte, _ bool) error {
		switch string(key) {
		case "dtype":
			raw, esc, err := s.str()
			t.Type = dtype(raw, esc)
			return err
		case "shape":
			dims = 0
			return s.array(func() error {
				if dims == maxDims {
					return errSyntax
				}
				d, err := s.whole()
				shape[dims] = d
				dims++
				return err
			})
		case "data_offsets":
			return s.array(func() error {
				if offs == 2 {
					return errSyntax
				}
				o, err := s.whole()
				offsets[offs] = o
				offs++
				return err
			})
		}
		return s.skip(0)
	})
	if err != nil {
		return t, err
	}
	if t.Type == "" || dims < 0 || offs != 2 || offsets[0] > offsets[1] || (data >= 0 && offsets[1] > data) {
		return t, errBadTensor
	}
	t.Shape = slices.Clone(shape[:dims:dims])
	if t.Shape == nil {
		t.Shape = []int64{} // a scalar
	}
	t.Bytes = offsets[1] - offsets[0]
	return t, nil
}

var errBadTensor = errors.New("a tensor without a dtype, shape or offsets inside the file")

// dtype names a tensor's type without allocating for the usual ones.
func dtype(raw []byte, escaped bool) string {
	for _, d := range dtypes {
		if string(raw) == d {
			return d
		}
	}
	return text(raw, escaped)
}

var dtypes = []string{"F16", "BF16", "F32", "F8_E4M3", "F8_E5M2", "F64", "I8", "U8", "I16", "I32", "I64", "BOOL"}
