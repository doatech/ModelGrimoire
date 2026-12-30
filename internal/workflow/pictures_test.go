package workflow

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
	"unicode/utf16"
)

// Our own test pictures, built as ComfyUI and A1111 write theirs: a PNG's
// text chunks before its pixels, a WebP's EXIF chunk, a JPEG's APP1.

func onePixel() image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{200, 10, 10, 255})
	return img
}

// pngChunk is a PNG chunk with its length and CRC.
func pngChunk(typ string, data []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	b = append(b, typ...)
	b = append(b, data...)
	return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(append([]byte(typ), data...)))
}

func tEXt(key, text string) []byte { return pngChunk("tEXt", append([]byte(key+"\x00"), text...)) }

// iTXt writes an iTXt chunk, compressed when z.
func iTXt(key, text string, z bool) []byte {
	body := []byte(text)
	flag := byte(0)
	if z {
		var buf bytes.Buffer
		w := zlib.NewWriter(&buf)
		w.Write(body)
		w.Close()
		body, flag = buf.Bytes(), 1
	}
	data := append([]byte(key+"\x00"), flag, 0)
	data = append(data, "en\x00\x00"...)
	return pngChunk("iTXt", append(data, body...))
}

// pngWith is a small real PNG with chunks after its header, as PIL puts
// ComfyUI's and A1111's text.
func pngWith(t testing.TB, chunks ...[]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, onePixel()); err != nil {
		t.Fatal(err)
	}
	b := buf.Bytes()
	const afterIHDR = 8 + 25
	out := append([]byte{}, b[:afterIHDR]...)
	for _, c := range chunks {
		out = append(out, c...)
	}
	return append(out, b[afterIHDR:]...)
}

// exifTag is one IFD entry of ASCII (2) or UNDEFINED (7) bytes.
type exifTag struct {
	tag   uint16
	typ   uint16
	value []byte
}

// tiff writes a TIFF structure: IFD0 with tags, and an Exif IFD with exif
// when given.
func tiff(bo binary.AppendByteOrder, ifd0 []exifTag, exif []exifTag) []byte {
	head := []byte("II*\x00")
	if bo == binary.AppendByteOrder(binary.BigEndian) {
		head = []byte("MM\x00*")
	}
	if exif != nil {
		ifd0 = append(ifd0, exifTag{tag: tagExifIFD, typ: 4})
	}
	ifdSize := func(n int) int { return 2 + 12*n + 4 }
	off0 := 8
	offExif := off0 + ifdSize(len(ifd0))
	data := offExif
	if exif != nil {
		data += ifdSize(len(exif))
	}
	b := append([]byte{}, head...)
	b = bo.AppendUint32(b, uint32(off0))
	var blobs []byte
	write := func(tags []exifTag) {
		b = bo.AppendUint16(b, uint16(len(tags)))
		for _, x := range tags {
			b = bo.AppendUint16(b, x.tag)
			b = bo.AppendUint16(b, x.typ)
			switch {
			case x.tag == tagExifIFD:
				b = bo.AppendUint32(b, 1)
				b = bo.AppendUint32(b, uint32(offExif))
			case len(x.value) <= 4:
				b = bo.AppendUint32(b, uint32(len(x.value)))
				b = append(b, append(x.value, make([]byte, 4-len(x.value))...)...)
			default:
				b = bo.AppendUint32(b, uint32(len(x.value)))
				b = bo.AppendUint32(b, uint32(data+len(blobs)))
				blobs = append(blobs, x.value...)
			}
		}
		b = bo.AppendUint32(b, 0)
	}
	write(ifd0)
	if exif != nil {
		write(exif)
	}
	return append(b, blobs...)
}

// comfyEXIF is the EXIF ComfyUI's WebP save writes: the prompt as 0x0110,
// the workflow as 0x010F.
func comfyEXIF(prompt, workflow string) []byte {
	var tags []exifTag
	if workflow != "" {
		tags = append(tags, exifTag{0x010F, 2, []byte("workflow:" + workflow + "\x00")})
	}
	if prompt != "" {
		tags = append(tags, exifTag{tagModel, 2, []byte("prompt:" + prompt + "\x00")})
	}
	return tiff(binary.LittleEndian, tags, nil)
}

// a1111EXIF is the EXIF A1111 and Forge write to a JPEG or WebP: the
// parameters as a UNICODE UserComment, big-endian as piexif writes it.
func a1111EXIF(parameters string) []byte {
	u := utf16.Encode([]rune(parameters))
	v := []byte("UNICODE\x00")
	for _, c := range u {
		v = binary.BigEndian.AppendUint16(v, c)
	}
	return tiff(binary.BigEndian, []exifTag{{0x0131, 2, []byte("Forge\x00")}}, []exifTag{{tagUserComment, 7, v}})
}

// webpWith is a WebP with an EXIF chunk; its image chunk holds bytes no one
// decodes.
func webpWith(exif []byte, prefix bool) []byte {
	chunk := func(fourcc string, data []byte) []byte {
		b := append([]byte(fourcc), binary.LittleEndian.AppendUint32(nil, uint32(len(data)))...)
		b = append(b, data...)
		if len(data)%2 == 1 {
			b = append(b, 0)
		}
		return b
	}
	if prefix {
		exif = append([]byte("Exif\x00\x00"), exif...)
	}
	body := append([]byte("WEBP"), chunk("VP8X", make([]byte, 10))...)
	body = append(body, chunk("VP8L", []byte{0x2f, 1, 0, 0, 0})...)
	body = append(body, chunk("EXIF", exif)...)
	return append(append([]byte("RIFF"), binary.LittleEndian.AppendUint32(nil, uint32(len(body)))...), body...)
}

// jpegWith is a small real JPEG with an APP1 EXIF segment after its start.
func jpegWith(t testing.TB, exif []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, onePixel(), nil); err != nil {
		t.Fatal(err)
	}
	b := buf.Bytes()
	seg := append([]byte("Exif\x00\x00"), exif...)
	app1 := append([]byte{0xff, 0xe1}, binary.BigEndian.AppendUint16(nil, uint16(len(seg)+2))...)
	app1 = append(app1, seg...)
	return append(append(append([]byte{}, b[:2]...), app1...), b[2:]...)
}
