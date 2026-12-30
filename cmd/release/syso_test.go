package main

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"unicode/utf16"
)

// rsrc reads an exe's resources: each type's ids and their data.
func rsrc(t *testing.T, exe string) map[int]map[int][]byte {
	t.Helper()
	f, err := pe.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s := f.Section(".rsrc")
	if s == nil {
		t.Fatal("the exe has no resources")
	}
	data, err := s.Data()
	if err != nil {
		t.Fatal(err)
	}
	u16 := func(at uint32) int { return int(binary.LittleEndian.Uint16(data[at:])) }
	u32 := func(at uint32) uint32 { return binary.LittleEndian.Uint32(data[at:]) }
	entries := func(dir uint32) [][2]uint32 {
		var out [][2]uint32
		n := u16(dir+12) + u16(dir+14)
		for i := range uint32(n) {
			out = append(out, [2]uint32{u32(dir + 16 + i*8), u32(dir + 16 + i*8 + 4)})
		}
		return out
	}
	out := map[int]map[int][]byte{}
	for _, te := range entries(0) {
		out[int(te[0])] = map[int][]byte{}
		for _, ie := range entries(te[1] &^ 0x80000000) {
			lang := entries(ie[1] &^ 0x80000000)[0]
			entry := lang[1]
			rva, size := u32(entry), u32(entry+4)
			at := rva - s.VirtualAddress
			out[int(te[0])][int(ie[0])] = data[at : at+size]
		}
	}
	return out
}

func utf16Of(s string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	return b
}

// The .syso links into a Windows exe, which then holds the icon at every
// size, its group, and the version Explorer shows (issue #112).
func TestTheExeCarriesItsIconAndVersion(t *testing.T) {
	if testing.Short() {
		t.Skip("builds an exe")
	}
	dir := t.TempDir()
	obj, err := syso("v0.9.1")
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string][]byte{
		"go.mod":                  []byte("module example.com/withicon\n\ngo 1.27\n"),
		"main.go":                 []byte("package main\n\nfunc main() {}\n"),
		"rsrc_windows_amd64.syso": obj,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	exe := filepath.Join(dir, "withicon.exe")
	cmd := exec.Command("go", "build", "-o", exe, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH=amd64", "CGO_ENABLED=0", "GOWORK=off", "GOFLAGS=")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("linking the .syso: %v\n%s", err, b)
	}
	res := rsrc(t, exe)
	if len(res[rtIcon]) != len(iconSizes) {
		t.Fatalf("%d icons, want %d", len(res[rtIcon]), len(iconSizes))
	}
	for id, png := range res[rtIcon] {
		if !bytes.HasPrefix(png, []byte("\x89PNG\r\n\x1a\n")) {
			t.Errorf("icon %d isn't a PNG", id)
		}
	}
	group := res[rtGroupIcon][1]
	if len(group) != 6+14*len(iconSizes) || binary.LittleEndian.Uint16(group[4:]) != uint16(len(iconSizes)) {
		t.Fatalf("the icon group is %d bytes", len(group))
	}
	info := res[rtVersion][1]
	for _, want := range []string{"VS_VERSION_INFO", "Model Grimoire", "0.9.1", "ModelGrimoire.exe", "Copyright (C) 2026 doatech"} {
		if !bytes.Contains(info, utf16Of(want)) {
			t.Errorf("the version info lacks %q", want)
		}
	}
	at := bytes.Index(info, binary.LittleEndian.AppendUint32(nil, 0xFEEF04BD))
	if at < 0 || binary.LittleEndian.Uint32(info[at+8:]) != 0<<16|9 || binary.LittleEndian.Uint32(info[at+12:]) != 1<<16 {
		t.Fatalf("the fixed version isn't 0.9.1.0")
	}
}

func TestAVersionIsRead(t *testing.T) {
	if v, err := fileVersion("v1.22.333-rc.1"); err != nil || v != [4]uint16{1, 22, 333, 0} {
		t.Fatalf("%v %v", v, err)
	}
	for _, bad := range []string{"", "v1.2", "v1.2.x", "v70000.0.0"} {
		if _, err := fileVersion(bad); err == nil {
			t.Errorf("%q was read", bad)
		}
	}
}
