package desktop

import (
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The box is a task dialog, which takes buttons of our own words; it is in
// comctl32 6, which an exe without a manifest gets only inside an activation
// context. Shell32 carries the manifest that asks for it (resource 124). When
// that can't be had, a plain message box says the same with OK.
var (
	procCreateActCtxW    = kernel32.NewProc("CreateActCtxW")
	procActivateActCtx   = kernel32.NewProc("ActivateActCtx")
	procDeactivateActCtx = kernel32.NewProc("DeactivateActCtx")
	procReleaseActCtx    = kernel32.NewProc("ReleaseActCtx")
	procGetWindowTextW   = user32.NewProc("GetWindowTextW")
	procMessageBeep      = user32.NewProc("MessageBeep")
	procEnumChildWindows = user32.NewProc("EnumChildWindows")
)

const (
	idOpenFolder = 100
	idClose      = 101

	tdfAllowDialogCancellation  = 0x0008
	tdfPositionRelativeToWindow = 0x1000
	tdErrorIcon                 = 0xFFFE // MAKEINTRESOURCEW(-2): the WORD, not a pointer

	tdnCreated       = 0
	tdnButtonClicked = 2
	bmClick          = 0x00F5

	actctxFlagResourceNameValid      = 0x008
	actctxFlagAssemblyDirectoryValid = 0x004

	mbOK        = 0x00000000
	mbIconError = 0x00000010
)

// refusedBox is how the box opened, for its test.
type refusedBox struct {
	taskDialog bool  // a task dialog, not the plain box
	pressed    int32 // the button pressed: idOpenFolder or idClose
	raw        int32 // what the task dialog answered, for the test
}

// openDataFolder opens the data folder in Explorer; a test replaces it.
var openDataFolder = func(dir string) {
	windows.ShellExecute(0, utf16("open"), utf16(asFolder(dir)), nil, nil, swShowNormal)
}

// asFolder is dir as the shell can read only as a folder, ending in a
// separator. Without one, "open" may prefer a file beside the folder with
// its name and a program's extension, and run it.
func asFolder(dir string) string {
	if strings.HasSuffix(dir, `\`) || strings.HasSuffix(dir, "/") {
		return dir
	}
	return dir + `\`
}

func refuseStart(lead, text, dataDir string) {
	if b := showRefusal(lead, text, nil); b.pressed == idOpenFolder {
		openDataFolder(dataDir)
	}
}

// showRefusal shows the box and waits for it; created, when given, is told
// the box's window once it shows (the test presses a button there).
func showRefusal(lead, text string, created func(hwnd uintptr)) refusedBox {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if pressed, raw, ok := taskDialog(lead, text, created); ok {
		return refusedBox{taskDialog: true, pressed: pressed, raw: raw}
	}
	windows.MessageBox(0, utf16(lead+"\n\n"+text), utf16("Model Grimoire"), mbOK|mbIconError)
	return refusedBox{pressed: idClose}
}

// taskDialog shows the task dialog inside comctl32 6's activation context;
// ok is false when either can't be had.
func taskDialog(lead, text string, created func(hwnd uintptr)) (pressed, raw int32, ok bool) {
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return 0, 0, false
	}
	// ACTCTXW: cbSize, dwFlags, lpSource, wProcessorArchitecture, wLangId,
	// lpAssemblyDirectory, lpResourceName, lpApplicationName, hModule.
	var act struct {
		size        uint32
		flags       uint32
		source      *uint16
		arch, lang  uint16
		dir         *uint16
		resource    uintptr
		application *uint16
		module      windows.Handle
	}
	act.size = uint32(unsafe.Sizeof(act))
	act.flags = actctxFlagResourceNameValid | actctxFlagAssemblyDirectoryValid
	act.source = utf16(sys + `\shell32.dll`)
	act.dir = utf16(sys)
	act.resource = 124
	h, _, _ := procCreateActCtxW.Call(uintptr(unsafe.Pointer(&act)))
	if h == uintptr(windows.InvalidHandle) {
		return 0, 0, false
	}
	defer procReleaseActCtx.Call(h)
	var cookie uintptr
	if r, _, _ := procActivateActCtx.Call(h, uintptr(unsafe.Pointer(&cookie))); r == 0 {
		return 0, 0, false
	}
	defer procDeactivateActCtx.Call(0, cookie)
	// Loaded by name inside the context, so it is comctl32 6.
	comctl, err := windows.LoadLibrary("comctl32.dll")
	if err != nil {
		return 0, 0, false
	}
	defer windows.FreeLibrary(comctl)
	proc, err := windows.GetProcAddress(comctl, "TaskDialogIndirect")
	if err != nil {
		return 0, 0, false
	}

	title, content := utf16("Model Grimoire"), utf16(lead+"\n\n"+text)
	open, closeText := utf16("Open the data folder"), utf16("Close")
	// TASKDIALOG_BUTTON and TASKDIALOGCONFIG are packed to a byte
	// (commctrl.h), so they are laid out by hand: 64-bit offsets.
	// On the heap, and pinned there: Windows keeps their addresses while the
	// callback below runs Go code on this goroutine, whose stack may be moved
	// by it. new alone left them on the stack (they don't escape through
	// SyscallN), where the button pressed was then written into memory the
	// stack had left.
	buttons, cfg, button := new([24]byte), new([160]byte), new(int32)
	var pin runtime.Pinner
	defer pin.Unpin()
	pin.Pin(buttons)
	pin.Pin(cfg)
	pin.Pin(button)
	putI32(buttons[0:], idOpenFolder)
	putPtr(buttons[4:], unsafe.Pointer(open))
	putI32(buttons[12:], idClose)
	putPtr(buttons[16:], unsafe.Pointer(closeText))
	// The button comes from the dialog's own notice of the click, which
	// names it whatever the dialog answers when it closes.
	clicked := int32(0)
	cb := windows.NewCallback(func(hwnd, note, wParam, _, _ uintptr) uintptr {
		if note == tdnButtonClicked {
			clicked = int32(wParam)
		}
		if note == tdnCreated {
			procSetForegroundWindow.Call(hwnd)
			if created != nil {
				created(hwnd)
			}
		}
		return 0
	})
	putU32(cfg[0:], 160)
	putU32(cfg[20:], tdfAllowDialogCancellation|tdfPositionRelativeToWindow)
	putPtr(cfg[28:], unsafe.Pointer(title))
	putUintptr(cfg[36:], tdErrorIcon)
	putPtr(cfg[52:], unsafe.Pointer(content))
	putU32(cfg[60:], 2)
	putPtr(cfg[64:], unsafe.Pointer(&buttons[0]))
	putI32(cfg[72:], idClose)
	putUintptr(cfg[140:], cb)
	procMessageBeep.Call(mbIconError)
	hr, _, _ := syscall.SyscallN(proc, uintptr(unsafe.Pointer(&cfg[0])), uintptr(unsafe.Pointer(button)), 0, 0)
	runtime.KeepAlive(title)
	runtime.KeepAlive(content)
	runtime.KeepAlive(open)
	runtime.KeepAlive(closeText)
	runtime.KeepAlive(buttons)
	runtime.KeepAlive(cfg)
	if hr != 0 {
		return 0, 0, false
	}
	if clicked == idOpenFolder || *button == idOpenFolder {
		return idOpenFolder, *button, true
	}
	return idClose, *button, true // Esc and the title bar's close are Close
}

func putU32(b []byte, v uint32) {
	b[0], b[1], b[2], b[3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
}
func putI32(b []byte, v int32) { putU32(b, uint32(v)) }
func putUintptr(b []byte, v uintptr) {
	putU32(b, uint32(v))
	putU32(b[4:], uint32(uint64(v)>>32))
}
func putPtr(b []byte, p unsafe.Pointer) { putUintptr(b, uintptr(p)) }
