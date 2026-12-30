package previews

import (
	"strings"
	"testing"
)

// Tiny heads of real files: just the bytes sniff reads.
var (
	pngHead  = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"
	jpegHead = "\xff\xd8\xff\xe0\x00\x10JFIF\x00"
	gifHead  = "GIF89a\x01\x00\x01\x00"
	webpHead = "RIFF\x24\x00\x00\x00WEBPVP8 "
	avifHead = "\x00\x00\x00\x1cftypavif\x00\x00\x00\x00avifmif1miaf"
	avisHead = "\x00\x00\x00\x20ftypmsf1\x00\x00\x00\x00msf1iso8avisMA1A"
	mp4Head  = "\x00\x00\x00\x20ftypisom\x00\x00\x02\x00isomiso2avc1mp41"
	m4vHead  = "\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42"
	webmHead = "\x1a\x45\xdf\xa3\x9f\x42\x86\x81\x01\x42\xf7\x81\x01\x42\xf2\x81\x04\x42\xf3\x81\x08\x42\x82\x84webm\x42\x87\x81\x04\x42\x85\x81\x02"
	mkvHead  = "\x1a\x45\xdf\xa3\xa3\x42\x86\x81\x01\x42\xf7\x81\x01\x42\xf2\x81\x04\x42\xf3\x81\x08\x42\x82\x88matroska\x42\x87\x81\x04\x42\x85\x81\x02"
	heicHead = "\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic"
	movHead  = "\x00\x00\x00\x14ftypqt  \x00\x00\x02\x00qt  "
)

func TestSniff(t *testing.T) {
	cases := []struct {
		name, head, typ, ext string
	}{
		{"png", pngHead, "image/png", ".png"},
		{"jpeg", jpegHead, "image/jpeg", ".jpg"},
		{"gif", gifHead, "image/gif", ".gif"},
		{"webp", webpHead, "image/webp", ".webp"},
		{"avif", avifHead, "image/avif", ".avif"},
		{"avif sequence", avisHead, "image/avif", ".avif"},
		{"mp4", mp4Head, "video/mp4", ".mp4"},
		{"mp4 by mp42", m4vHead, "video/mp4", ".mp4"},
		{"webm", webmHead, "video/webm", ".webm"},
		{"matroska", mkvHead, "", ""},
		{"heic", heicHead, "", ""},
		{"quicktime", movHead, "", ""},
		{"web page", "<!doctype html><html><body>sign in</body></html>", "", ""},
		{"svg", `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`, "", ""},
		{"svg with xml declaration", `<?xml version="1.0"?><svg/>`, "", ""},
		{"zip", "PK\x03\x04\x14\x00\x00\x00", "", ""},
		{"empty", "", "", ""},
		{"riff but wave", "RIFF\x24\x00\x00\x00WAVEfmt ", "", ""},
		{"ftyp too short", "\x00\x00\x00\x0cftypisom", "", ""},
		{"markup sized as an ftyp box", "<p>\x10ftypisom\x00\x00\x00\x00isom</p>", "", ""},
		{"ftyp with a 64-bit size", "\x00\x00\x00\x01ftypisom\x00\x00\x00\x00isom", "", ""},
		{"webm cut short", webmHead[:20], "", ""},
		{"ebml with a size past the end", "\x1a\x45\xdf\xa3\x88\x42\x82\x8fwebm", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			typ, ext, ok := Sniff([]byte(c.head))
			if typ != c.typ || ext != c.ext || ok != (c.typ != "") {
				t.Fatalf("sniff = %q %q %v, want %q %q", typ, ext, ok, c.typ, c.ext)
			}
		})
	}
}

func FuzzSniff(f *testing.F) {
	for _, s := range []string{pngHead, jpegHead, gifHead, webpHead, avifHead, avisHead, mp4Head, webmHead, mkvHead, heicHead, "<svg/>"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		typ, ext, ok := Sniff(b)
		if !ok {
			if typ != "" || ext != "" {
				t.Fatalf("refused but named %q %q", typ, ext)
			}
			return
		}
		if wtyp, wext, _ := kind(typ); wtyp != typ || wext != ext {
			t.Fatalf("sniff named %q %q, not a kept kind", typ, ext)
		}
		if strings.HasPrefix(strings.TrimSpace(string(b)), "<") {
			t.Fatalf("markup taken for %s", typ)
		}
	})
}
