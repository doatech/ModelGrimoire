package classify

import (
	"bytes"
	"encoding/binary"
	"strings"
)

// A pickle is a program for Python's unpickler, and loading one can run any
// code. It is never unpickled here: the opcodes are only stepped over, and
// the strings they push kept when they look like keys, which in a PyTorch
// file are mostly its tensors' names, so the rules can read them.
//
// PyTorch saves a zip whose first entry is <name>/data.pkl, or, before 1.6, a
// run of raw pickles followed by the tensors' bytes.

// Bounds on what a walk keeps.
const (
	maxKeys    = 1 << 20
	maxKeyLen  = 512
	maxEntries = 1 << 10
)

// parseZip reads a zip's local file headers as far as the bytes go, and walks
// the first .pkl entry's pickle. A zip without one is OtherFormat.
func parseZip(head []byte, size int64) (Header, error) {
	h := Header{Format: OtherFormat}
	for i := 0; i+30 <= len(head) && len(h.Entries) < maxEntries; {
		if !bytes.HasPrefix(head[i:], []byte("PK\x03\x04")) {
			break
		}
		le16 := func(at int) int { return int(binary.LittleEndian.Uint16(head[i+at:])) }
		flags, method := le16(6), le16(8)
		csize := uint64(binary.LittleEndian.Uint32(head[i+18:]))
		usize := uint64(binary.LittleEndian.Uint32(head[i+22:]))
		name := i + 30
		extra := name + le16(26)
		data := extra + le16(28)
		if data > len(head) {
			break
		}
		if csize == 0xFFFFFFFF { // zip64: the sizes are in an extra field
			csize = zip64Size(head[extra:data], usize == 0xFFFFFFFF)
		}
		entry := string(head[name:extra])
		h.Entries = append(h.Entries, entry)
		known := flags&8 == 0 || csize != 0 // else the size follows the data
		if strings.HasSuffix(entry, ".pkl") && h.Format == OtherFormat {
			h.Format, h.CanRunCode = Pickle, true
			if method == 0 {
				end := uint64(len(head))
				if known && csize <= uint64(len(head)-data) {
					end = uint64(data) + csize
				} else if known && uint64(data) <= maxHeader && csize <= maxHeader-uint64(data) &&
					(size < 0 || uint64(data)+csize <= uint64(size)) {
					return Header{}, &ShortError{Need: int64(data) + int64(csize)}
				}
				h.Tensors, _ = walkPickle(head[data:end])
			}
		}
		if !known || csize > uint64(len(head)-data) {
			break
		}
		i = data + int(csize)
	}
	return h, nil
}

// zip64Size finds the compressed size in a zip64 extra field, which holds the
// uncompressed size first when that too overflowed.
func zip64Size(extra []byte, withUncompressed bool) uint64 {
	for len(extra) >= 4 {
		id, n := binary.LittleEndian.Uint16(extra), int(binary.LittleEndian.Uint16(extra[2:]))
		if n > len(extra)-4 {
			break
		}
		if id == 1 {
			field := extra[4 : 4+n]
			if withUncompressed {
				field = field[min(8, len(field)):]
			}
			if len(field) >= 8 {
				return binary.LittleEndian.Uint64(field)
			}
			break
		}
		extra = extra[4+n:]
	}
	return 0
}

// parsePickle walks a raw pickle stream: PyTorch's old format writes several
// in a row.
func parsePickle(head []byte, size int64) (Header, error) {
	keys, complete := walkPickle(head)
	if !complete && size != int64(len(head)) && len(head) < maxHeader {
		need := min(2*int64(len(head)), maxHeader)
		if size >= 0 {
			need = min(need, size)
		}
		return Header{}, &ShortError{Need: need}
	}
	return Header{Format: Pickle, Tensors: keys, CanRunCode: true}, nil
}

// walkPickle steps over pickle opcodes, keeping the key-like strings pushed.
// It goes on to the next pickle when one follows a STOP. complete is false
// when the bytes end inside a pickle.
func walkPickle(b []byte) (keys []Tensor, complete bool) {
	// The last two strings pushed, as indexes into keys (-1 when not kept):
	// STACK_GLOBAL takes a module and a name, which aren't keys.
	prev, last := -1, -1
	push := func(i int) { prev, last = last, i }
	stopped := false
	for i := 0; i < len(b); {
		op := b[i]
		i++
		stopped = op == '.'
		arg, n := 0, uint64(0) // a fixed argument's size; the bytes after it
		switch op {
		case '.': // STOP
			if i < len(b) && b[i] != 0x80 {
				return keys, true // what follows isn't another pickle
			}
			prev, last = -1, -1
			continue
		case 0x80, 'K', 'U', 'C', 'h', 'q', 0x82, 0x8a, 0x8c: // 1-byte argument or length
			arg = 1
		case 'M', 0x83:
			arg = 2
		case 'J', 'T', 'X', 'B', 'j', 'r', 0x84, 0x8b:
			arg = 4
		case 'G', 0x8d, 0x8e, 0x95, 0x96:
			arg = 8
		case 'F', 'I', 'L', 'P', 'S', 'V', 'g', 'p': // one line
			j := bytes.IndexByte(b[i:], '\n')
			if j < 0 {
				return keys, false
			}
			i += j + 1
			push(-1)
			continue
		case 'c', 'i': // two lines: module and name
			for range 2 {
				j := bytes.IndexByte(b[i:], '\n')
				if j < 0 {
					return keys, false
				}
				i += j + 1
			}
			push(-1)
			continue
		case 0x93: // STACK_GLOBAL
			for _, k := range []int{last, prev} {
				if k >= 0 && k == len(keys)-1 {
					keys = keys[:k]
				}
			}
			prev, last = -1, -1
			continue
		case 0x94: // MEMOIZE leaves the stack alone
			continue
		case '(', '0', '1', '2', 'N', 'Q', 'R', 'a', 'b', 'd', '}', 'e', 'l', ']', 'o', 's', 't', ')', 'u',
			0x81, 0x85, 0x86, 0x87, 0x88, 0x89, 0x8f, 0x90, 0x91, 0x92, 0x97, 0x98:
			push(-1)
			continue
		default:
			return keys, true // not a pickle opcode: nothing more to learn
		}
		if arg > len(b)-i {
			return keys, false
		}
		switch op {
		case 'U', 'C', 0x8a, 0x8c:
			n = uint64(b[i])
		case 'T', 'X', 'B', 0x8b:
			n = uint64(binary.LittleEndian.Uint32(b[i:]))
		case 0x8d, 0x8e, 0x96:
			n = binary.LittleEndian.Uint64(b[i:])
		}
		i += arg
		if n > uint64(len(b)-i) {
			return keys, false
		}
		switch op {
		case 'X', 0x8c, 0x8d, 'T', 'U':
			if s := b[i : i+int(n)]; keyLike(s) && len(keys) < maxKeys {
				keys = append(keys, Tensor{Name: string(s)})
				push(len(keys) - 1)
			} else {
				push(-1)
			}
		case 'q', 'r', 'h', 'j': // BINPUT, LONG_BINPUT leave the stack alone; BINGET pushes
			if op == 'h' || op == 'j' {
				push(-1)
			}
		case 0x95: // FRAME: its opcodes follow
		default:
			push(-1)
		}
		i += int(n)
	}
	return keys, stopped
}

// keyLike says whether a string looks like a state dict's key: a tensor's
// name ("model.diffusion_model.out.2.weight") or a field ("string_to_param").
// PyTorch's own words for where a tensor's bytes live aren't.
func keyLike(s []byte) bool {
	if len(s) == 0 || len(s) > maxKeyLen {
		return false
	}
	letter := false
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c == '_':
			letter = true
		case c >= '0' && c <= '9', c == '.', c == '-':
		default:
			return false
		}
	}
	switch string(s) {
	case "storage", "cpu", "cuda":
		return false
	}
	return letter
}
