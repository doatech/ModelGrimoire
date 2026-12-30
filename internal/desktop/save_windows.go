package desktop

import (
	"context"
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/doatech/modelgrimoire/internal/apperr"
)

// The shell's save dialog (IFileSaveDialog), for a file the app writes where
// the person chose: a fixed copy of a workflow (docs/spec.md, § 8), an
// export of the library (§ 10).
var (
	clsidFileSaveDialog = windows.GUID{Data1: 0xC0B4E2F3, Data2: 0xBA21, Data3: 0x4773, Data4: [8]byte{0x8D, 0xBA, 0x33, 0x5E, 0xC9, 0x46, 0xEB, 0x8B}}
	iidFileSaveDialog   = windows.GUID{Data1: 0x84BCCD23, Data2: 0x5FDE, Data3: 0x4CDB, Data4: [8]byte{0xAE, 0xA4, 0xAF, 0x64, 0xB8, 0x3D, 0x78, 0xAB}}
	iidShellItem        = windows.GUID{Data1: 0x43826D1E, Data2: 0xE718, Data3: 0x42EE, Data4: [8]byte{0xBC, 0x55, 0xA1, 0xE2, 0x61, 0xC3, 0x7B, 0xFE}}

	procSHCreateItemFromParsingName = shell32.NewProc("SHCreateItemFromParsingName")
)

// filterSpec is COMDLG_FILTERSPEC: a file type's name and pattern.
type filterSpec struct{ name, spec *uint16 }

// ChooseSaveFile shows Windows' save dialog for a JSON file, owned by the
// window, starting in folder (when it is one) with name, and answers the full
// path the person chose, or "" when they cancelled. It never asks to replace
// a file: the app never writes over one, it takes the next free name.
func (w *Window) ChooseSaveFile(ctx context.Context, title, folder, name string) (string, error) {
	type answer struct {
		path string
		err  error
	}
	got := make(chan answer, 1)
	if !w.post(func() {
		p, err := w.pickSave(title, folder, name)
		got <- answer{p, err}
	}) {
		return "", errClosed
	}
	select {
	case a := <-got:
		return a.path, a.err
	case <-ctx.Done():
		return "", ctx.Err()
	case <-w.done:
		return "", errClosed
	}
}

func (w *Window) pickSave(title, folder, name string) (string, error) {
	if w.picking {
		return "", apperr.New(apperr.Busy, "Another dialog is already open. Close it first.")
	}
	w.picking = true
	defer func() { w.picking = false }()
	var d *com
	hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidFileSaveDialog)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidFileSaveDialog)), uintptr(unsafe.Pointer(&d)))
	if int32(hr) < 0 {
		return "", fmt.Errorf("opening the save dialog: %w", hresult(hr))
	}
	defer d.release()
	var opts uint32
	if err := d.call(10, uintptr(unsafe.Pointer(&opts))); err != nil { // GetOptions
		return "", err
	}
	const fosOverwritePrompt = 0x00000002
	if err := d.call(9, uintptr((opts&^fosOverwritePrompt)|fosForceFileSystem|fosPathMustExist|fosNoChangeDir)); err != nil { // SetOptions
		return "", err
	}
	types := []filterSpec{{utf16("JSON file"), utf16("*.json")}}
	d.call(4, uintptr(len(types)), uintptr(unsafe.Pointer(&types[0]))) // SetFileTypes
	d.call(22, uintptr(unsafe.Pointer(utf16("json"))))                 // SetDefaultExtension
	d.call(17, uintptr(unsafe.Pointer(utf16(title))))                  // SetTitle
	d.call(15, uintptr(unsafe.Pointer(utf16(name))))                   // SetFileName
	if folder != "" {
		var item *com
		hr, _, _ := procSHCreateItemFromParsingName.Call(uintptr(unsafe.Pointer(utf16(folder))), 0,
			uintptr(unsafe.Pointer(&iidShellItem)), uintptr(unsafe.Pointer(&item)))
		if int32(hr) >= 0 {
			d.call(12, uintptr(unsafe.Pointer(item))) // SetFolder
			item.release()
		}
	}
	if err := d.call(3, uintptr(w.hwnd)); err != nil { // Show, owned by the window
		if errors.Is(err, errCancelled) {
			return "", nil
		}
		return "", fmt.Errorf("showing the save dialog: %w", err)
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
