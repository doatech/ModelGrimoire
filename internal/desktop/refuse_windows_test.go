package desktop

import (
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The box a refused start shows opens as a task dialog titled Model
// Grimoire with our two buttons, and answers the one clicked. The test clicks
// it from the box's own callback, so nothing waits on a person.
func TestTheRefusedStartBoxShows(t *testing.T) {
	for press, label := range map[int32]string{idClose: "Close", idOpenFolder: "Open the data folder"} {
		var title string
		var found bool
		done := make(chan refusedBox, 1)
		go func() {
			done <- showRefusal("Model Grimoire can’t start: the library in its data folder was saved by a newer version, v9.9.9.", "This version can’t open the library without risking data loss, so nothing has been changed.", func(hwnd uintptr) {
				title = windowText(hwnd)
				var b uintptr
				b, found = children(hwnd)[label]
				if found {
					click(b)
				} else {
					click(children(hwnd)["Close"])
				}
			})
		}()
		select {
		case b := <-done:
			if !b.taskDialog {
				t.Fatal("the plain message box showed: comctl32 6 couldn't be had")
			}
			if b.pressed != press {
				t.Errorf("pressed %d, the box answered %d (the dialog said %d)", press, b.pressed, b.raw)
			}
		case <-time.After(30 * time.Second):
			t.Fatal("the box didn't take the button pressed")
		}
		if title != "Model Grimoire" {
			t.Errorf("the box is titled %q", title)
		}
		if !found {
			t.Errorf("no button says %q", label)
		}
	}
}

// windowText is a window's title or a control's words.
func windowText(hwnd uintptr) string {
	buf := make([]uint16, 512)
	n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf[:n])
}

// children lists a window's controls with their words.
func children(hwnd uintptr) map[string]uintptr {
	out := map[string]uintptr{}
	cb := windows.NewCallback(func(child, _ uintptr) uintptr {
		if t := windowText(child); t != "" {
			out[t] = child
		}
		return 1
	})
	procEnumChildWindows.Call(hwnd, cb, 0)
	return out
}

// click presses a button as a click does.
func click(button uintptr) {
	procPostMessageW.Call(button, bmClick, 0, 0)
}

// The data folder is opened by a path that can only name a folder.
func TestTheDataFolderIsOpenedAsAFolder(t *testing.T) {
	for dir, want := range map[string]string{
		`D:\ModelGrimoire`:       `D:\ModelGrimoire\`,
		`D:\ModelGrimoire\`:      `D:\ModelGrimoire\`,
		`D:\Model Grimoire\data`: `D:\Model Grimoire\data\`,
		`D:\`:                    `D:\`,
		`D:/ModelGrimoire/`:      `D:/ModelGrimoire/`,
	} {
		if got := asFolder(dir); got != want {
			t.Errorf("asFolder(%q) = %q, want %q", dir, got, want)
		}
	}
}
