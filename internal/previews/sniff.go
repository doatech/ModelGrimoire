package previews

import (
	"bytes"
	"encoding/binary"
	"math/bits"
	"slices"
	"strings"
)

// kinds are the only pictures kept (docs/security.md, "Outside content").
// Never SVG: it can carry scripts.
var kinds = []struct{ typ, ext string }{
	{"image/png", ".png"},
	{"image/jpeg", ".jpg"},
	{"image/gif", ".gif"},
	{"image/webp", ".webp"},
	{"image/avif", ".avif"},
	{"video/mp4", ".mp4"},
	{"video/webm", ".webm"},
}

func kind(typ string) (string, string, bool) {
	for _, k := range kinds {
		if k.typ == typ {
			return k.typ, k.ext, true
		}
	}
	return "", "", false
}

// Sniff names b's type from its first bytes, and refuses anything not in kinds:
// a picture or a video we keep, never SVG.
func Sniff(b []byte) (typ, ext string, ok bool) {
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		return kind("image/png")
	case bytes.HasPrefix(b, []byte{0xff, 0xd8, 0xff}):
		return kind("image/jpeg")
	case bytes.HasPrefix(b, []byte("GIF87a")), bytes.HasPrefix(b, []byte("GIF89a")):
		return kind("image/gif")
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return kind("image/webp")
	case len(b) >= 8 && string(b[4:8]) == "ftyp":
		return isoBrand(b)
	case webm(b):
		return kind("video/webm")
	}
	return "", "", false
}

// isoBrand reads an ISO media file's ftyp box: AVIF and MP4 share the format
// and differ by the brands it lists (HEIC and QuickTime are refused).
func isoBrand(b []byte) (string, string, bool) {
	if len(b) < 16 {
		return "", "", false
	}
	size := binary.BigEndian.Uint32(b)
	if size < 16 || size > 1<<10 {
		// 0 and 1 mean "to the end" and "a 64-bit size": not a real ftyp. A
		// real one lists a few brands; text read as a size is far larger.
		return "", "", false
	}
	end := min(int64(size), int64(len(b)))
	brands := []string{string(b[8:12])}
	for i := int64(16); i+4 <= end; i += 4 {
		brands = append(brands, string(b[i:i+4]))
	}
	if slices.Contains(brands, "avif") || slices.Contains(brands, "avis") {
		return kind("image/avif")
	}
	for _, br := range brands {
		if br == "isom" || br == "mp41" || br == "mp42" || br == "avc1" || br == "dash" || br == "M4V " ||
			(strings.HasPrefix(br, "iso") && br[3] >= '2' && br[3] <= '9') {
			return kind("video/mp4")
		}
	}
	return "", "", false
}

// webm reports whether b starts with an EBML header whose DocType is "webm"
// (Matroska shares the header with another DocType).
func webm(b []byte) bool {
	if !bytes.HasPrefix(b, []byte{0x1a, 0x45, 0xdf, 0xa3}) {
		return false
	}
	size, n := vint(b[4:])
	if n == 0 {
		return false
	}
	b = b[4+n:]
	if size < uint64(len(b)) {
		b = b[:size]
	}
	for len(b) > 0 {
		// An element: an ID (1 to 4 bytes, marker kept), a size, the data.
		idLen := bits.LeadingZeros8(b[0]) + 1
		if idLen > 4 || idLen > len(b) {
			return false
		}
		id := b[:idLen]
		size, n := vint(b[idLen:])
		if n == 0 || size > uint64(len(b)-idLen-n) {
			return false
		}
		data := b[idLen+n : idLen+n+int(size)]
		if bytes.Equal(id, []byte{0x42, 0x82}) {
			return strings.TrimRight(string(data), "\x00") == "webm"
		}
		b = b[idLen+n+int(size):]
	}
	return false
}

// vint reads an EBML variable-length number: the count of leading zero bits
// in its first byte says how many more bytes follow. n is 0 if b holds none.
func vint(b []byte) (v uint64, n int) {
	if len(b) == 0 || b[0] == 0 {
		return 0, 0
	}
	n = bits.LeadingZeros8(b[0]) + 1
	if n > len(b) {
		return 0, 0
	}
	v = uint64(b[0]) & (0xff >> n)
	for _, c := range b[1:n] {
		v = v<<8 | uint64(c)
	}
	return v, n
}
