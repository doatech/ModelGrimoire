// Package classify reads a model file's header and says what the model is: its
// kind, its base model, and a summary of the header (docs/spec.md, § 6
// "Classification").
//
// It is pure: it takes the first bytes of a file and values, never paths,
// files, sockets or clocks. Headers come from outside, so every length in one
// is checked against what remains and a cap before anything is allocated or
// read, and pickles are only walked, never unpickled
// (docs/security.md, "Outside content").
package classify

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"strings"
)

// maxHeader caps every header (docs/security.md, "Outside content").
const maxHeader = 64 << 20

// Format is how a model file is stored; the values are the models.format
// column's.
type Format string

const (
	Safetensors Format = "safetensors"
	GGUF        Format = "gguf"
	Pickle      Format = "pickle"
	ONNX        Format = "onnx"
	OtherFormat Format = "other"
)

// Tensor is one tensor a header names.
type Tensor struct {
	Name  string
	Type  string  // safetensors' dtype ("F16") or GGUF's type ("Q4_K"); "" in a pickle
	Shape []int64 // nil in a pickle
	Bytes int64   // what its data takes; 0 when not known
}

// Header is what a file's header says.
type Header struct {
	Format Format
	// Tensors as the header lists them. For a pickle, the key-like strings
	// walked from it (mostly its tensors' names), without types or shapes.
	Tensors []Tensor
	// TensorCount is the count the file declares: a GGUF's key/values stop
	// at the first tokenizer.* one, before its tensors. 0 for a pickle.
	TensorCount int64
	// Meta is safetensors' __metadata__, or a GGUF's key/values as text with
	// arrays summarised ("[32000 × string]").
	Meta map[string]string
	// Entries are a zipped pickle's entry names, as far as the bytes go.
	Entries []string
	// CanRunCode is set for a pickle, and for any file named as one: loading
	// it the usual way can run code, whatever its first bytes read as.
	CanRunCode bool
}

// ShortError says the header goes on past the bytes given. Need is how many
// bytes from the start of the file hold it, or, for a GGUF or a raw pickle,
// whose lengths are only known as they are read, the next step towards it.
// Need is never more than the file's size, when that is known, or the 64 MiB
// cap.
type ShortError struct{ Need int64 }

func (e *ShortError) Error() string {
	return fmt.Sprintf("header needs the first %d bytes", e.Need)
}

// ErrMalformed is wrapped by the error for a header that can't be read.
var ErrMalformed = errors.New("malformed header")

func malformed(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrMalformed, fmt.Sprintf(format, args...))
}

// sniff is how many bytes tell the formats apart.
const sniff = 16

// pickleExts are the names a pickle goes by (docs/spec.md, § 6).
var pickleExts = map[string]bool{".ckpt": true, ".pt": true, ".pth": true, ".bin": true}

// PickleName says whether a file's name is one a pickle goes by: a file that
// may run code when it is loaded, whatever a service says it holds.
func PickleName(name string) bool { return pickleExts[strings.ToLower(path.Ext(name))] }

// Parse reads the header at the start of a model file. head is the file's
// first bytes, size the whole file's size (-1 when not known) and name its
// file name, for the extension. When head ends before the header does, it
// answers a *ShortError, and the caller reads more and asks again; a file it
// doesn't recognise is OtherFormat, not an error.
//
// A file named as a pickle can run code when it is loaded, whatever its
// first bytes read as: tools choose how to load a file by its name, and a
// pickle can be made to start as another format does. One whose header
// can't be read is an error as any other is, with no header to mark: who
// shows it goes by PickleName.
func Parse(head []byte, size int64, name string) (Header, error) {
	h, err := parse(head, size, name)
	if err == nil && PickleName(name) {
		h.CanRunCode = true
	}
	return h, err
}

func parse(head []byte, size int64, name string) (Header, error) {
	if size >= 0 && size < int64(len(head)) {
		size = int64(len(head)) // the bytes are the truth
	}
	if len(head) < sniff && (size < 0 || size > int64(len(head))) {
		need := int64(sniff)
		if size >= 0 {
			need = min(need, size)
		}
		return Header{}, &ShortError{Need: need}
	}
	ext := strings.ToLower(path.Ext(name))
	switch {
	case bytes.HasPrefix(head, []byte("GGUF")):
		return parseGGUF(head, size)
	case bytes.HasPrefix(head, []byte("PK\x03\x04")):
		return parseZip(head, size)
	case len(head) >= 2 && head[0] == 0x80 && head[1] >= 2 && head[1] <= 5:
		return parsePickle(head, size)
	case len(head) > 8 && head[8] == '{', ext == ".safetensors", ext == ".sft":
		return parseSafetensors(head, size)
	case ext == ".gguf":
		return Header{}, malformed("gguf: no GGUF magic")
	case ext == ".onnx":
		return Header{Format: ONNX}, nil
	}
	return Header{Format: OtherFormat}, nil
}

// short answers that need bytes hold the header: a *ShortError, or a
// malformed header when the file or the cap is smaller.
func short(need, size int64) error {
	if size >= 0 && need > size {
		return malformed("header runs past the end of the file")
	}
	if need > maxHeader {
		return malformed("header larger than 64 MiB")
	}
	return &ShortError{Need: need}
}
