package desktop

import (
	"context"
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/doatech/modelgrimoire/internal/apperr"
)

// The shell's file dialog (IFileOpenDialog), asked for folders.
var (
	clsidFileOpenDialog = windows.GUID{Data1: 0xDC1C5A9C, Data2: 0xE88A, Data3: 0x4DDE, Data4: [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
	iidFileOpenDialog   = windows.GUID{Data1: 0xD57C7288, Data2: 0xD4AD, Data3: 0x4768, Data4: [8]byte{0xBE, 0x02, 0x9D, 0x96, 0x95, 0x32, 0xD9, 0x60}}
)

const (
	clsctxInprocServer = 0x1

	fosNoChangeDir     = 0x00000008
	fosPickFolders     = 0x00000020
	fosForceFileSystem = 0x00000040 // folders on disk only, not "This PC" or a library
	fosPathMustExist   = 0x00000800

	sigdnFileSysPath = 0x80058000

	errCancelled = hresult(0x800704C7) // HRESULT_FROM_WIN32(ERROR_CANCELLED)
)

// errClosed answers a dialog asked for after the window closed (it failed and
// the app went on in the browser, or the app is stopping).
var errClosed = apperr.New(apperr.Conflict, "Model Grimoire's window has closed, so a folder can't be chosen.")

// ChooseFolder shows Windows' folder picker, owned by the window, and answers
// the full path of the folder the person picked, or "" when they cancelled.
// It waits for their answer, or for ctx; one picker shows at a time.
func (w *Window) ChooseFolder(ctx context.Context, title string) (string, error) {
	type answer struct {
		path string
		err  error
	}
	got := make(chan answer, 1)
	if !w.post(func() {
		p, err := w.pickFolder(title)
		got <- answer{p, err}
	}) {
		return "", errClosed
	}
	select {
	case a := <-got:
		return a.path, a.err
	case <-ctx.Done():
		return "", ctx.Err() // the picker stays until answered; the answer is dropped
	case <-w.done:
		return "", errClosed
	}
}

// pickFolder runs the picker on the window's thread. Its loop keeps the window
// and the page going while it waits.
func (w *Window) pickFolder(title string) (string, error) {
	if w.picking {
		return "", apperr.New(apperr.Busy, "A folder dialog is already open. Close it first.")
	}
	w.picking = true
	defer func() { w.picking = false }()
	var d *com
	hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidFileOpenDialog)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidFileOpenDialog)), uintptr(unsafe.Pointer(&d)))
	if int32(hr) < 0 {
		return "", fmt.Errorf("opening the folder dialog: %w", hresult(hr))
	}
	defer d.release()
	var opts uint32
	if err := d.call(10, uintptr(unsafe.Pointer(&opts))); err != nil { // GetOptions
		return "", err
	}
	if err := d.call(9, uintptr(opts|fosPickFolders|fosForceFileSystem|fosPathMustExist|fosNoChangeDir)); err != nil { // SetOptions
		return "", err
	}
	d.call(17, uintptr(unsafe.Pointer(utf16(title))))  // SetTitle
	if err := d.call(3, uintptr(w.hwnd)); err != nil { // Show, owned by the window
		if errors.Is(err, errCancelled) {
			return "", nil
		}
		return "", fmt.Errorf("showing the folder dialog: %w", err)
	}
	var item *com
	if err := d.call(20, uintptr(unsafe.Pointer(&item))); err != nil { // GetResult
		return "", err
	}
	defer item.release()
	var p *uint16
	if err := item.call(5, sigdnFileSysPath, uintptr(unsafe.Pointer(&p))); err != nil { // IShellItem::GetDisplayName
		return "", err
	}
	return takeString(p), nil
}
