package library

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// openElsewhere opens a file as ComfyUI keeps a model it has loaded: without
// letting it be renamed or deleted meanwhile.
func openElsewhere(t *testing.T, path string) {
	t.Helper()
	p, _ := windows.UTF16PtrFromString(path)
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { windows.CloseHandle(h) })
}

// A model another app has open stays where it is, and a sharded set with one
// shard open stays whole: nothing of it is touched. The rest move.
func TestAModelOpenInAnotherAppStays(t *testing.T) {
	for _, across := range []bool{false, true} {
		t.Run(map[bool]string{false: "on one drive", true: "across drives"}[across], func(t *testing.T) {
			f := newFixture(t)
			if across {
				f.l.volumes = func(string, string) bool { return false }
			}
			root := f.add(t, "models")
			f.file(t, "models/loras/open.safetensors", loraBytes(1, 64))
			f.file(t, "models/loras/free.safetensors", loraBytes(2, 64))
			for _, n := range []string{"1", "2"} {
				f.file(t, "models/loras/set-0000"+n+"-of-00002.safetensors", loraBytes(n[0], 64))
			}
			f.scan(t)
			openElsewhere(t, filepath.Join(f.dir, "models", "loras", "open.safetensors"))
			openElsewhere(t, filepath.Join(f.dir, "models", "loras", "set-00002-of-00002.safetensors"))
			got := f.move(t, Selection{Query: ptr("")}, to(root, "loras/SDXL"))
			if !strings.Contains(got.text, "open.safetensors, as it is open in another app") ||
				!strings.Contains(got.text, "set-00001-of-00002.safetensors, as it is open in another app") {
				t.Fatalf("activity %q", got.text)
			}
			want := []string{"loras/SDXL/free.safetensors", "loras/open.safetensors", "loras/set-00001-of-00002.safetensors", "loras/set-00002-of-00002.safetensors"}
			if files := f.files(t, "models"); !slices.Equal(files, want) {
				t.Fatalf("files %q", files)
			}
			f.noJournal(t)
		})
	}
}

// A model another app has open isn't deleted, and the files beside it stay
// with it; the rest go to the Recycle Bin.
func TestADeleteLeavesAModelOpenInAnotherAppWhole(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/loras/open.safetensors", loraBytes(1, 64))
	f.file(t, "models/loras/open.preview.png", []byte("picture"))
	f.file(t, "models/loras/free.safetensors", loraBytes(2, 64))
	f.scan(t)
	openElsewhere(t, filepath.Join(f.dir, "models", "loras", "open.safetensors"))
	f.l.trash = nil // the real Recycle Bin: its shell call is what refuses an open file
	_, got := f.deleted(t, Selection{Query: ptr("")}, false)
	if got.text != "Sent 1 model to the Recycle Bin. 1 wasn't deleted: open.safetensors, as it is open in another app, such as ComfyUI: close it there, then try again." {
		t.Fatalf("activity %q", got.text)
	}
	if files := f.files(t, "models"); !slices.Equal(files, []string{"loras/open.preview.png", "loras/open.safetensors"}) {
		t.Fatalf("files %q", files)
	}
}
