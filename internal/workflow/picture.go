package workflow

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Spec § 8, "What is read" and "Limits": a picture's text is found by its
// chunks' and segments' lengths, and its pixels are skipped, never decoded.

// ReadData reads what a dropped file carries: a PNG, WebP or JPEG picture,
// or a .json holding a workflow or a prompt.
func ReadData(data []byte) (Texts, error) {
	if len(data) > MaxText {
		return Texts{}, &Refused{Why: "The file is larger than 8 MiB."}
	}
	if t := bytes.TrimLeft(data, " \t\r\n\xef\xbb\xbf"); len(t) > 0 && t[0] == '{' {
		return readJSON(t)
	}
	return ReadPicture(bytes.NewReader(data))
}

// readJSON tells a workflow's JSON (its nodes) from a prompt's (node ids, each
// with a class_type).
func readJSON(b []byte) (Texts, error) {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(b, &probe); err != nil {
		return Texts{}, &Refused{Why: "That .json can't be read."}
	}
	if _, ok := probe["nodes"]; ok {
		return Texts{Workflow: string(b)}, nil
	}
	for _, v := range probe {
		var n struct {
			ClassType string `json:"class_type"`
		}
		if json.Unmarshal(v, &n) == nil && n.ClassType != "" {
			return Texts{Prompt: string(b)}, nil
		}
	}
	return Texts{}, &Refused{Why: "That .json is neither a ComfyUI workflow nor a prompt."}
}

var (
	pngMagic  = []byte("\x89PNG\r\n\x1a\n")
	jpegMagic = []byte{0xff, 0xd8, 0xff}
)

// ReadPicture reads the texts a PNG, WebP or JPEG carries.
func ReadPicture(r io.ReadSeeker) (Texts, error) {
	var head [12]byte
	n, err := io.ReadFull(r, head[:])
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return Texts{}, notAPicture
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return Texts{}, err
	}
	switch h := head[:n]; {
	case bytes.HasPrefix(h, pngMagic):
		return readPNG(r)
	case bytes.HasPrefix(h, jpegMagic):
		return readJPEG(r)
	case n == 12 && string(h[:4]) == "RIFF" && string(h[8:12]) == "WEBP":
		return readWebP(r)
	}
	return Texts{}, notAPicture
}

var notAPicture = &Refused{Why: "The file isn't a PNG, WebP or JPEG picture, or a workflow .json file."}

// set keeps a text under the name ComfyUI or A1111 gives it.
func (t *Texts) set(key, value string) {
	switch key {
	case "workflow":
		t.Workflow = value
	case "prompt":
		t.Prompt = value
	case "parameters":
		t.Parameters = value
	}
}

// has reports whether a text of that name was read already.
func (t *Texts) has(key string) bool {
	switch key {
	case "workflow":
		return t.Workflow != ""
	case "prompt":
		return t.Prompt != ""
	case "parameters":
		return t.Parameters != ""
	}
	return false
}

func wanted(key string) bool { return key == "workflow" || key == "prompt" || key == "parameters" }

// tooLarge is a text over MaxText.
func tooLarge(key string) error { return refusedf("The %s in the picture is larger than 8 MiB.", key) }

// readPNG reads the tEXt, zTXt and iTXt chunks named workflow, prompt and
// parameters, seeking past every other chunk, pixels included.
func readPNG(r io.ReadSeeker) (Texts, error) {
	var t Texts
	if _, err := r.Seek(int64(len(pngMagic)), io.SeekStart); err != nil {
		return t, err
	}
	var hdr [8]byte
	tried := map[string]bool{} // each name's first chunk is the one read, whatever it held
	for {
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			return t, nil // the end, or a cut file: what was read stands
		}
		size := int64(binary.BigEndian.Uint32(hdr[:4]))
		typ := string(hdr[4:])
		if size > 1<<31-1 {
			return t, nil
		}
		switch typ {
		case "IEND":
			return t, nil
		case "tEXt", "zTXt", "iTXt":
			// The keyword comes first, at most 79 bytes and a NUL.
			if size > MaxText+4096 {
				var kw [80]byte
				k, _ := io.ReadFull(r, kw[:])
				if key, _, ok := bytes.Cut(kw[:k], []byte{0}); ok && wanted(string(key)) {
					return t, tooLarge(string(key))
				}
				if _, err := r.Seek(size-int64(k)+4, io.SeekCurrent); err != nil {
					return t, nil
				}
				continue
			}
			data := make([]byte, size)
			if _, err := io.ReadFull(r, data); err != nil {
				return t, nil
			}
			// The first chunk of each name is the one read: later ones are
			// never inflated, so a file of many can't make 8 GiB of 8 MiB.
			if k, _, ok := bytes.Cut(data, []byte{0}); ok && wanted(string(k)) {
				if tried[string(k)] || t.has(string(k)) {
					if _, err := r.Seek(4, io.SeekCurrent); err != nil {
						return t, nil
					}
					continue
				}
				tried[string(k)] = true // a broken one counts: the next of its name isn't inflated
			}
			key, value, err := pngText(typ, data)
			if err != nil {
				return t, err
			}
			if len(value) > MaxText {
				return t, tooLarge(key)
			}
			if wanted(key) {
				t.set(key, value)
			}
			if _, err := r.Seek(4, io.SeekCurrent); err != nil { // the CRC
				return t, nil
			}
		default:
			if _, err := r.Seek(size+4, io.SeekCurrent); err != nil {
				return t, nil
			}
		}
	}
}

// pngText reads a text chunk's keyword and text: tEXt is Latin-1, zTXt
// Latin-1 compressed, iTXt UTF-8, compressed or not.
func pngText(typ string, data []byte) (key, value string, err error) {
	k, rest, ok := bytes.Cut(data, []byte{0})
	if !ok {
		return "", "", nil
	}
	key = string(k)
	if !wanted(key) {
		return key, "", nil
	}
	switch typ {
	case "tEXt":
		return key, latin1(rest), nil
	case "zTXt":
		if len(rest) < 1 {
			return key, "", nil
		}
		b, err := inflate(rest[1:], key)
		return key, latin1(b), err
	}
	// iTXt: compression flag, method, language tag NUL, translated keyword NUL, text.
	if len(rest) < 2 {
		return key, "", nil
	}
	compressed := rest[0] == 1
	rest = rest[2:]
	for range 2 {
		_, after, ok := bytes.Cut(rest, []byte{0})
		if !ok {
			return key, "", nil
		}
		rest = after
	}
	if compressed {
		b, err := inflate(rest, key)
		return key, toUTF8(b), err
	}
	return key, toUTF8(rest), nil
}

// inflate decompresses a zlib stream of at most MaxText bytes.
func inflate(b []byte, key string) ([]byte, error) {
	zr, err := zlib.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, nil
	}
	out, err := io.ReadAll(io.LimitReader(zr, MaxText+1))
	if len(out) > MaxText {
		return nil, tooLarge(key)
	}
	if err != nil {
		return nil, nil
	}
	return out, nil
}

func latin1(b []byte) string {
	if utf8.Valid(b) && !bytes.ContainsFunc(b, func(r rune) bool { return r >= 0x80 }) {
		return string(b)
	}
	rs := make([]rune, len(b))
	for i, c := range b {
		rs[i] = rune(c)
	}
	return string(rs)
}

func toUTF8(b []byte) string { return strings.ToValidUTF8(string(b), "�") }

// readWebP reads a WebP's EXIF chunk, seeking past the others.
func readWebP(r io.ReadSeeker) (Texts, error) {
	if _, err := r.Seek(12, io.SeekStart); err != nil {
		return Texts{}, err
	}
	var hdr [8]byte
	for {
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			return Texts{}, nil
		}
		size := int64(binary.LittleEndian.Uint32(hdr[4:]))
		if string(hdr[:4]) == "EXIF" {
			if size > MaxText+1<<16 {
				return Texts{}, &Refused{Why: "The picture's EXIF data is larger than 8 MiB."}
			}
			b := make([]byte, size)
			if _, err := io.ReadFull(r, b); err != nil {
				return Texts{}, nil
			}
			return readEXIF(bytes.TrimPrefix(b, []byte("Exif\x00\x00")))
		}
		if _, err := r.Seek(size+size&1, io.SeekCurrent); err != nil {
			return Texts{}, nil
		}
	}
}

// readJPEG reads the EXIF of a JPEG's APP1 segments, up to where its pixels
// start.
func readJPEG(r io.ReadSeeker) (Texts, error) {
	if _, err := r.Seek(2, io.SeekStart); err != nil {
		return Texts{}, err
	}
	var t Texts
	br := &byteReader{r: r}
	for {
		c, err := br.byte()
		if err != nil {
			return t, nil
		}
		if c != 0xff {
			return t, nil // not a marker: the file is not as it says
		}
		m, err := br.byte()
		for err == nil && m == 0xff { // fill bytes
			m, err = br.byte()
		}
		if err != nil {
			return t, nil
		}
		switch {
		case m == 0xda || m == 0xd9: // the pixels start, or the end
			return t, nil
		case m == 0x01 || (m >= 0xd0 && m <= 0xd7):
			continue // no length
		}
		var l [2]byte
		if _, err := io.ReadFull(r, l[:]); err != nil {
			return t, nil
		}
		size := int64(binary.BigEndian.Uint16(l[:])) - 2
		if size < 0 {
			return t, nil
		}
		if m != 0xe1 {
			if _, err := r.Seek(size, io.SeekCurrent); err != nil {
				return t, nil
			}
			continue
		}
		b := make([]byte, size)
		if _, err := io.ReadFull(r, b); err != nil {
			return t, nil
		}
		if rest, ok := bytes.CutPrefix(b, []byte("Exif\x00\x00")); ok {
			got, err := readEXIF(rest)
			if err != nil {
				return t, err
			}
			if got.Workflow != "" {
				t.Workflow = got.Workflow
			}
			if got.Prompt != "" {
				t.Prompt = got.Prompt
			}
			if got.Parameters != "" {
				t.Parameters = got.Parameters
			}
		}
	}
}

type byteReader struct{ r io.Reader }

func (b *byteReader) byte() (byte, error) {
	var c [1]byte
	_, err := io.ReadFull(b.r, c[:])
	return c[0], err
}

// EXIF tags read.
const (
	tagModel       = 0x0110 // ComfyUI's WebP save: "prompt:" and the JSON
	tagExifIFD     = 0x8769
	tagUserComment = 0x9286 // A1111's and Forge's parameters
)

// readEXIF reads a TIFF structure's text: in IFD0, ComfyUI's "prompt:…" and
// "workflow:…" (0x0110, and 0x010F and the tags below it), and in the Exif
// IFD, A1111's parameters as the UserComment.
func readEXIF(b []byte) (Texts, error) {
	var t Texts
	if len(b) < 8 {
		return t, nil
	}
	var bo binary.ByteOrder
	switch string(b[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return t, nil
	}
	if bo.Uint16(b[2:]) != 42 {
		return t, nil
	}
	var err error
	// No more text is read than the structure holds: its texts are in
	// places of their own, while entries that all point at one large text
	// would each copy it again, in every one of a JPEG's segments.
	budget := len(b)
	take := func(v []byte) bool {
		if len(v) > budget {
			return false
		}
		budget -= len(v)
		return true
	}
	ifd := func(off uint32, fn func(tag, typ uint16, value []byte, raw uint32)) {
		if int64(off)+2 > int64(len(b)) {
			return
		}
		n := int(bo.Uint16(b[off:]))
		for i := range min(n, 4096) {
			e := int64(off) + 2 + int64(i)*12
			if e+12 > int64(len(b)) {
				return
			}
			tag, typ := bo.Uint16(b[e:]), bo.Uint16(b[e+2:])
			count := bo.Uint32(b[e+4:])
			raw := bo.Uint32(b[e+8:])
			var value []byte
			if typ == 2 || typ == 7 { // ASCII, UNDEFINED: a byte each
				if count <= 4 {
					value = b[e+8 : e+8+int64(count)]
				} else if int64(raw)+int64(count) <= int64(len(b)) {
					value = b[raw : int64(raw)+int64(count)]
				}
			}
			fn(tag, typ, value, raw)
		}
	}
	var exifIFD uint32
	ifd(bo.Uint32(b[4:]), func(tag, typ uint16, value []byte, raw uint32) {
		switch {
		case tag == tagExifIFD && typ == 4:
			exifIFD = raw
		case tag <= tagModel && value != nil && take(value):
			s := strings.TrimRight(toUTF8(value), "\x00")
			if key, text, ok := strings.Cut(s, ":"); ok && (key == "prompt" || key == "workflow") {
				if len(text) > MaxText {
					err = tooLarge(key)
					return
				}
				t.set(key, text)
			}
		}
	})
	if err != nil {
		return Texts{}, err
	}
	if exifIFD != 0 {
		ifd(exifIFD, func(tag, typ uint16, value []byte, _ uint32) {
			if tag == tagUserComment && value != nil && take(value) {
				t.Parameters = userComment(value, bo)
				if len(t.Parameters) > MaxText {
					err = tooLarge("parameters")
				}
			}
		})
	}
	return t, err
}

// userComment reads an EXIF UserComment: an 8-byte charset, then the text.
// UNICODE is UTF-16, in the byte order its zero bytes show (writers differ
// from the TIFF's own).
func userComment(v []byte, bo binary.ByteOrder) string {
	if len(v) < 8 {
		return ""
	}
	charset, text := string(v[:8]), v[8:]
	if !strings.HasPrefix(charset, "UNICODE") {
		return strings.TrimRight(toUTF8(text), "\x00")
	}
	var evenZeros, oddZeros int
	for i, c := range text {
		if c == 0 {
			if i%2 == 0 {
				evenZeros++
			} else {
				oddZeros++
			}
		}
	}
	if evenZeros > oddZeros {
		bo = binary.BigEndian
	} else if oddZeros > evenZeros {
		bo = binary.LittleEndian
	}
	u := make([]uint16, len(text)/2)
	for i := range u {
		u[i] = bo.Uint16(text[2*i:])
	}
	return strings.TrimRight(string(utf16.Decode(u)), "\x00")
}
