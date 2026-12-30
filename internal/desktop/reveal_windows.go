package desktop

import (
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procILCreateFromPathW          = shell32.NewProc("ILCreateFromPathW")
	procILFree                     = shell32.NewProc("ILFree")
	procSHOpenFolderAndSelectItems = shell32.NewProc("SHOpenFolderAndSelectItems")
)

// reveal asks the shell to open the folder holding path with it selected.
// The shell takes the path as an item, never as a command line, so nothing in
// it can be read as an argument.
func reveal(path string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && !errors.Is(err, windows.Errno(1)) { // S_FALSE: already
		return fmt.Errorf("desktop: COM: %w", err)
	}
	defer windows.CoUninitialize()
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	item, _, _ := procILCreateFromPathW.Call(uintptr(unsafe.Pointer(p)))
	if item == 0 {
		return fmt.Errorf("desktop: the shell can't name %q", path)
	}
	defer procILFree.Call(item)
	if hr, _, _ := procSHOpenFolderAndSelectItems.Call(item, 0, 0, 0); hr != 0 {
		return fmt.Errorf("desktop: showing %q: HRESULT %#x", path, uint32(hr))
	}
	return nil
}
