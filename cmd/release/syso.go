package main

// The exe's icon and version info (#112): a COFF object holding a .rsrc
// section, which go build links into a Windows exe when it lies beside
// cmd/modelgrimoire's code as rsrc_windows_amd64.syso. Made here rather
// than by a tool from elsewhere (AGENTS.md, "Code rules").

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"slices"
	"strings"
	"unicode/utf16"
)

// Resource types and the language every resource is in (US English).
const (
	rtIcon      = 3
	rtGroupIcon = 14
	rtVersion   = 16
	langUS      = 0x0409
)

// iconSizes are the sizes Explorer asks for, small to large.
var iconSizes = []int{16, 20, 24, 32, 48, 64, 256}

// resource is one leaf of the resource tree.
type resource struct {
	typ, id int
	data    []byte
}

// syso makes the object file for version (v1.2.3).
func syso(version string) ([]byte, error) {
	v, err := fileVersion(version)
	if err != nil {
		return nil, err
	}
	var res []resource
	group := &bytes.Buffer{}
	binary.Write(group, binary.LittleEndian, [3]uint16{0, 1, uint16(len(iconSizes))}) // GRPICONDIR
	for i, size := range iconSizes {
		var buf bytes.Buffer
		if err := png.Encode(&buf, drawMark(size)); err != nil {
			return nil, err
		}
		id := i + 1
		res = append(res, resource{rtIcon, id, buf.Bytes()})
		w := byte(size)
		if size >= 256 {
			w = 0 // 256 is written as 0
		}
		// GRPICONDIRENTRY: width, height, colours, reserved, planes, bits,
		// size, id.
		group.Write([]byte{w, w, 0, 0})
		binary.Write(group, binary.LittleEndian, uint16(1))
		binary.Write(group, binary.LittleEndian, uint16(32))
		binary.Write(group, binary.LittleEndian, uint32(buf.Len()))
		binary.Write(group, binary.LittleEndian, uint16(id))
	}
	res = append(res, resource{rtGroupIcon, 1, group.Bytes()}, resource{rtVersion, 1, versionInfo(version, v)})
	return coff(res), nil
}

// fileVersion reads v1.2.3 (a pre-release's numbers too) as the four
// numbers version info holds.
func fileVersion(version string) ([4]uint16, error) {
	var out [4]uint16
	core, _, _ := strings.Cut(strings.TrimPrefix(version, "v"), "-")
	core, _, _ = strings.Cut(core, "+")
	var a, b, c int
	if n, err := fmt.Sscanf(core, "%d.%d.%d", &a, &b, &c); n != 3 || err != nil || a > 65535 || b > 65535 || c > 65535 || a < 0 || b < 0 || c < 0 {
		return out, fmt.Errorf("version %q isn't v1.2.3", version)
	}
	return [4]uint16{uint16(a), uint16(b), uint16(c), 0}, nil
}

// versionInfo is VS_VERSIONINFO: the fixed numbers, then the strings
// Explorer shows in the file's Details.
func versionInfo(version string, v [4]uint16) []byte {
	fixed := &bytes.Buffer{}
	ms, ls := uint32(v[0])<<16|uint32(v[1]), uint32(v[2])<<16|uint32(v[3])
	binary.Write(fixed, binary.LittleEndian, []uint32{
		0xFEEF04BD, 0x00010000, // signature, structure version
		ms, ls, ms, ls, // file and product version
		0x3F, 0, // flags mask, flags
		0x00040004, // VOS_NT_WINDOWS32
		1, 0,       // VFT_APP, no subtype
		0, 0, // no date
	})
	plain := strings.TrimPrefix(version, "v")
	strs := [][2]string{
		{"CompanyName", "doatech"},
		{"FileDescription", "Model Grimoire"},
		{"FileVersion", plain},
		{"InternalName", "ModelGrimoire"},
		{"LegalCopyright", "Copyright (C) 2026 doatech. GPL-3.0-or-later, with no warranty."},
		{"OriginalFilename", "ModelGrimoire.exe"},
		{"ProductName", "Model Grimoire"},
		{"ProductVersion", plain},
	}
	var table [][]byte
	for _, s := range strs {
		val := utf16z(s[1])
		table = append(table, node(s[0], val, len(val)/2, 1, nil))
	}
	sfi := node("StringFileInfo", nil, 0, 1, [][]byte{node("040904B0", nil, 0, 1, table)})
	translation := binary.LittleEndian.AppendUint32(nil, uint32(1200)<<16|langUS) // US English, Unicode
	vfi := node("VarFileInfo", nil, 0, 1, [][]byte{node("Translation", translation, len(translation), 0, nil)})
	return node("VS_VERSION_INFO", fixed.Bytes(), fixed.Len(), 0, [][]byte{sfi, vfi})
}

// node is one block of version info: its length, its value's length (in
// bytes for binary, in characters for text), its type, its key, then its
// value and children, each starting on a 4-byte boundary.
func node(key string, value []byte, valueLen, typ int, children [][]byte) []byte {
	b := make([]byte, 6)
	b = append(b, utf16z(key)...)
	b = pad4(b)
	b = append(b, value...)
	for _, c := range children {
		b = pad4(b)
		b = append(b, c...)
	}
	binary.LittleEndian.PutUint16(b[0:], uint16(len(b)))
	binary.LittleEndian.PutUint16(b[2:], uint16(valueLen))
	binary.LittleEndian.PutUint16(b[4:], uint16(typ))
	return b
}

func pad4(b []byte) []byte {
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

// utf16z is s in UTF-16LE with its terminating zero.
func utf16z(s string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	return append(b, 0, 0)
}

// coff writes the resources as an AMD64 COFF object of one .rsrc section:
// the directory tree (type, id, language), its data entries, then the data.
// Each data entry's offset is relocated to an RVA when the exe is linked.
func coff(res []resource) []byte {
	slices.SortFunc(res, func(a, b resource) int { return a.typ*65536 + a.id - (b.typ*65536 + b.id) })
	var types []int
	byType := map[int][]resource{}
	for _, r := range res {
		if len(byType[r.typ]) == 0 {
			types = append(types, r.typ)
		}
		byType[r.typ] = append(byType[r.typ], r)
	}
	const dirSize, entrySize, dataEntrySize = 16, 8, 16
	// Lay out: the root, each type's directory, each id's directory, then
	// the data entries, then the data.
	off := dirSize + len(types)*entrySize
	typeDir := map[int]int{}
	for _, t := range types {
		typeDir[t] = off
		off += dirSize + len(byType[t])*entrySize
	}
	idDir := map[[2]int]int{}
	for _, r := range res {
		idDir[[2]int{r.typ, r.id}] = off
		off += dirSize + entrySize
	}
	dataEntry := map[[2]int]int{}
	for _, r := range res {
		dataEntry[[2]int{r.typ, r.id}] = off
		off += dataEntrySize
	}
	dataAt := map[[2]int]int{}
	for _, r := range res {
		off = (off + 7) &^ 7
		dataAt[[2]int{r.typ, r.id}] = off
		off += len(r.data)
	}
	sec := make([]byte, (off+7)&^7)
	put32 := func(at int, v uint32) { binary.LittleEndian.PutUint32(sec[at:], v) }
	put16 := func(at int, v uint16) { binary.LittleEndian.PutUint16(sec[at:], v) }
	dir := func(at, n int) { put16(at+14, uint16(n)) } // NumberOfIdEntries; the rest stays 0
	dir(0, len(types))
	for i, t := range types {
		put32(dirSize+i*entrySize, uint32(t))
		put32(dirSize+i*entrySize+4, 0x80000000|uint32(typeDir[t]))
		dir(typeDir[t], len(byType[t]))
		for j, r := range byType[t] {
			at := typeDir[t] + dirSize + j*entrySize
			k := [2]int{r.typ, r.id}
			put32(at, uint32(r.id))
			put32(at+4, 0x80000000|uint32(idDir[k]))
			dir(idDir[k], 1)
			put32(idDir[k]+dirSize, langUS)
			put32(idDir[k]+dirSize+4, uint32(dataEntry[k]))
			put32(dataEntry[k], uint32(dataAt[k])) // the RVA, once relocated
			put32(dataEntry[k]+4, uint32(len(r.data)))
			copy(sec[dataAt[k]:], r.data)
		}
	}

	const fileHeader, sectionHeader, relocSize, symSize = 20, 40, 10, 18
	relocAt := fileHeader + sectionHeader + len(sec)
	symAt := relocAt + len(res)*relocSize
	var out bytes.Buffer
	w := func(v any) { binary.Write(&out, binary.LittleEndian, v) }
	// IMAGE_FILE_HEADER: AMD64, one section, the symbol table, no optional
	// header.
	w(uint16(0x8664))
	w(uint16(1))
	w(uint32(0))
	w(uint32(symAt))
	w(uint32(1))
	w(uint16(0))
	w(uint16(0))
	// The section header.
	out.WriteString(".rsrc\x00\x00\x00")
	w(uint32(0))
	w(uint32(0))
	w(uint32(len(sec)))
	w(uint32(fileHeader + sectionHeader))
	w(uint32(relocAt))
	w(uint32(0))
	w(uint16(len(res)))
	w(uint16(0))
	w(uint32(0x40000040)) // initialized data, readable
	out.Write(sec)
	// A relocation per data entry: IMAGE_REL_AMD64_ADDR32NB against the
	// section's symbol.
	for _, r := range res {
		w(uint32(dataEntry[[2]int{r.typ, r.id}]))
		w(uint32(0))
		w(uint16(3))
	}
	// The section's symbol, then an empty string table.
	out.WriteString(".rsrc\x00\x00\x00")
	w(uint32(0))
	w(int16(1))
	w(uint16(0))
	w(uint8(3)) // IMAGE_SYM_CLASS_STATIC
	w(uint8(0))
	w(uint32(4))
	return out.Bytes()
}

// The mark (web/static/favicon.svg): a book and a spark, drawn in a 24-unit
// box, on a dark rounded square so it shows on a light desktop too.
var (
	plate = color.NRGBA{0x13, 0x13, 0x15, 0xFF}
	ink   = color.NRGBA{0xE8, 0xE8, 0xEC, 0xFF}
	spark = color.NRGBA{0xA0, 0xA3, 0xF8, 0xFF}
)

type pt struct{ x, y float64 }

// arc is a quarter circle's points from angle a to b (degrees, y down).
func arc(cx, cy, r, a, b float64) []pt {
	var out []pt
	for i := 0; i <= 8; i++ {
		t := (a + (b-a)*float64(i)/8) * math.Pi / 180
		out = append(out, pt{cx + r*math.Cos(t), cy + r*math.Sin(t)})
	}
	return out
}

// markLines are the mark's strokes as polylines, and the colour of each.
func markLines() ([][]pt, []color.NRGBA) {
	book := append(arc(6.5, 4.5, 1.5, 180, 270), pt{19, 3}, pt{19, 18}, pt{6.5, 18})
	book = append(book, arc(6.5, 19.5, 1.5, 270, 180)...)
	book = append(book, pt{5, 4.5})
	page := append(arc(6.5, 19.5, 1.5, 180, 90), pt{19, 21})
	star := []pt{{12, 7.2}, {12.9, 9.1}, {14.8, 10}, {12.9, 10.9}, {12, 12.8}, {11.1, 10.9}, {9.2, 10}, {11.1, 9.1}, {12, 7.2}}
	return [][]pt{book, page, star}, []color.NRGBA{ink, ink, spark}
}

// drawMark draws the mark size pixels square, each pixel sampled 4×4 times.
func drawMark(size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	lines, colours := markLines()
	scale := float64(size) / 24 * 0.86
	shift := (float64(size) - 24*scale) / 2
	half := math.Max(1.6*scale, 1.25) / 2 // at least a pixel and a quarter, so 16 px reads
	radius := float64(size) * 0.22
	const n = 4
	for y := range size {
		for x := range size {
			var r, g, b, a float64
			for sy := range n {
				for sx := range n {
					px, py := float64(x)+(float64(sx)+0.5)/n, float64(y)+(float64(sy)+0.5)/n
					if !inRounded(px, py, float64(size), radius) {
						continue
					}
					c := plate
					mx, my := (px-shift)/scale, (py-shift)/scale
					for i, l := range lines {
						if distance(pt{mx, my}, l)*scale <= half {
							c = colours[i]
						}
					}
					r, g, b, a = r+float64(c.R), g+float64(c.G), b+float64(c.B), a+1
				}
			}
			if a == 0 {
				continue
			}
			img.SetNRGBA(x, y, color.NRGBA{uint8(r / a), uint8(g / a), uint8(b / a), uint8(255 * a / (n * n))})
		}
	}
	return img
}

func inRounded(x, y, size, r float64) bool {
	cx := math.Max(r, math.Min(x, size-r))
	cy := math.Max(r, math.Min(y, size-r))
	return (x-cx)*(x-cx)+(y-cy)*(y-cy) <= r*r
}

// distance is from p to the nearest point of a polyline.
func distance(p pt, l []pt) float64 {
	best := math.Inf(1)
	for i := 1; i < len(l); i++ {
		a, b := l[i-1], l[i]
		dx, dy := b.x-a.x, b.y-a.y
		t := 0.0
		if d := dx*dx + dy*dy; d > 0 {
			t = math.Max(0, math.Min(1, ((p.x-a.x)*dx+(p.y-a.y)*dy)/d))
		}
		ex, ey := a.x+t*dx-p.x, a.y+t*dy-p.y
		best = math.Min(best, math.Sqrt(ex*ex+ey*ey))
	}
	return best
}
