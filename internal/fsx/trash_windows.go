package fsx

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The shell's file operation (IFileOperation), which sends files to the
// Recycle Bin as Explorer does, so Explorer can put them back.
var (
	ole32   = windows.NewLazySystemDLL("ole32.dll")
	shell32 = windows.NewLazySystemDLL("shell32.dll")

	procCoCreateInstance            = ole32.NewProc("CoCreateInstance")
	procSHCreateItemFromParsingName = shell32.NewProc("SHCreateItemFromParsingName")

	clsidFileOperation = windows.GUID{Data1: 0x3AD05575, Data2: 0x8857, Data3: 0x4850, Data4: [8]byte{0x92, 0x77, 0x11, 0xB8, 0x5B, 0xDB, 0x8E, 0x09}}
	iidFileOperation   = windows.GUID{Data1: 0x947AAB5F, Data2: 0x0A5C, Data3: 0x4C13, Data4: [8]byte{0xB4, 0xD6, 0x4B, 0xF7, 0x83, 0x6F, 0xC9, 0xF8}}
	iidShellItem       = windows.GUID{Data1: 0x43826D1E, Data2: 0xE718, Data3: 0x42EE, Data4: [8]byte{0xBC, 0x55, 0xA1, 0xE2, 0x61, 0xC3, 0x7B, 0xFE}}
	iidProgressSink    = windows.GUID{Data1: 0x04B0F1A7, Data2: 0x9490, Data3: 0x44BC, Data4: [8]byte{0x96, 0xE1, 0x42, 0x96, 0xA3, 0x12, 0x52, 0xE2}}
	iidUnknown         = windows.GUID{Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
)

const (
	errNoInterface      = 0x80004002
	errAbort            = 0x80004004
	clsctxAll           = 0x17
	fofSilent           = 0x0004
	fofNoConfirmation   = 0x0010
	fofAllowUndo        = 0x0040
	fofNoErrorUI        = 0x0400
	fofxRecycleOnDelete = 0x00080000
	// TSF_DELETE_RECYCLE_IF_POSSIBLE: the shell will recycle the item; without
	// it, the item would be deleted for good.
	tsfDeleteRecycleIfPossible = 0x80
)

// IFileOperation's methods, by slot.
const (
	opAdvise            = 3
	opUnadvise          = 4
	opSetOperationFlags = 5
	opDeleteItem        = 18
	opPerformOperations = 21
)

// comObject is a COM interface pointer: its first word is its method table.
type comObject struct{ vtbl *[32]uintptr }

//go:uintptrescapes
func (c *comObject) call(slot int, args ...uintptr) error {
	hr, _, _ := syscall.SyscallN(c.vtbl[slot], append([]uintptr{uintptr(unsafe.Pointer(c))}, args...)...)
	if int32(hr) < 0 {
		return fmt.Errorf("HRESULT 0x%08X", uint32(hr))
	}
	return nil
}

func (c *comObject) release() { syscall.SyscallN(c.vtbl[2], uintptr(unsafe.Pointer(c))) }

// sink is our IFileOperationProgressSink: it stops an item the shell would
// delete for good rather than recycle.
type sink struct {
	vtbl    *[19]uintptr
	refused atomic.Bool
}

// sinkTable is the sink's methods. Windows keeps a callback for the life of
// the process, so it is made once.
var sinkTable = sync.OnceValue(func() *[19]uintptr {
	cb := windows.NewCallback
	return &[19]uintptr{
		cb(func(s *sink, iid *windows.GUID, out *uintptr) uintptr {
			if *iid == iidUnknown || *iid == iidProgressSink {
				*out = uintptr(unsafe.Pointer(s))
				return 0
			}
			*out = 0
			return errNoInterface
		}),
		cb(func(*sink) uintptr { return 1 }),                                                       // AddRef: the sink outlives the operation
		cb(func(*sink) uintptr { return 1 }),                                                       // Release
		cb(func(*sink) uintptr { return 0 }),                                                       // StartOperations
		cb(func(*sink, uintptr) uintptr { return 0 }),                                              // FinishOperations
		cb(func(*sink, uintptr, uintptr, uintptr) uintptr { return 0 }),                            // PreRenameItem
		cb(func(*sink, uintptr, uintptr, uintptr, uintptr, uintptr) uintptr { return 0 }),          // PostRenameItem
		cb(func(*sink, uintptr, uintptr, uintptr, uintptr) uintptr { return 0 }),                   // PreMoveItem
		cb(func(*sink, uintptr, uintptr, uintptr, uintptr, uintptr, uintptr) uintptr { return 0 }), // PostMoveItem
		cb(func(*sink, uintptr, uintptr, uintptr, uintptr) uintptr { return 0 }),                   // PreCopyItem
		cb(func(*sink, uintptr, uintptr, uintptr, uintptr, uintptr, uintptr) uintptr { return 0 }), // PostCopyItem
		cb(func(s *sink, flags, _ uintptr) uintptr { // PreDeleteItem
			if flags&tsfDeleteRecycleIfPossible == 0 {
				s.refused.Store(true)
				return errAbort
			}
			return 0
		}),
		cb(func(*sink, uintptr, uintptr, uintptr, uintptr) uintptr { return 0 }),                            // PostDeleteItem
		cb(func(*sink, uintptr, uintptr, uintptr) uintptr { return 0 }),                                     // PreNewItem
		cb(func(*sink, uintptr, uintptr, uintptr, uintptr, uintptr, uintptr, uintptr) uintptr { return 0 }), // PostNewItem
		cb(func(*sink, uintptr, uintptr) uintptr { return 0 }),                                              // UpdateProgress
		cb(func(*sink) uintptr { return 0 }),                                                                // ResetTimer
		cb(func(*sink) uintptr { return 0 }),                                                                // PauseTimer
		cb(func(*sink) uintptr { return 0 }),                                                                // ResumeTimer
	}
})

func trash(paths []string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && !errors.Is(err, windows.Errno(1)) { // S_FALSE: already
		return fmt.Errorf("fsx: COM: %w", err)
	}
	defer windows.CoUninitialize()

	var op *comObject
	if hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidFileOperation)), 0, clsctxAll,
		uintptr(unsafe.Pointer(&iidFileOperation)), uintptr(unsafe.Pointer(&op))); int32(hr) < 0 || op == nil {
		return fmt.Errorf("fsx: the shell's file operation: HRESULT 0x%08X", uint32(hr))
	}
	defer op.release()
	if err := op.call(opSetOperationFlags, fofNoConfirmation|fofSilent|fofNoErrorUI|fofAllowUndo|fofxRecycleOnDelete); err != nil {
		return err
	}
	s := &sink{vtbl: sinkTable()}
	var pin runtime.Pinner
	pin.Pin(s)
	defer pin.Unpin()
	var cookie uint32
	if err := op.call(opAdvise, uintptr(unsafe.Pointer(s)), uintptr(unsafe.Pointer(&cookie))); err != nil {
		return err
	}
	defer op.call(opUnadvise, uintptr(cookie))
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			return err
		}
		if tooLongForTrash(abs) { // nothing has gone yet
			return fmt.Errorf("fsx: %s: %w", p, ErrPathTooLong)
		}
		name, err := windows.UTF16PtrFromString(abs)
		if err != nil {
			return err
		}
		var item *comObject
		if hr, _, _ := procSHCreateItemFromParsingName.Call(uintptr(unsafe.Pointer(name)), 0,
			uintptr(unsafe.Pointer(&iidShellItem)), uintptr(unsafe.Pointer(&item))); int32(hr) < 0 || item == nil {
			return fmt.Errorf("fsx: the shell can't name %s: HRESULT 0x%08X", p, uint32(hr))
		}
		err = op.call(opDeleteItem, uintptr(unsafe.Pointer(item)), 0)
		item.release()
		if err != nil {
			return err
		}
	}
	err := op.call(opPerformOperations)
	if s.refused.Load() {
		return ErrNoTrash
	}
	return err
}

// trashHeld: where each went is the held file's own place now, read from its
// handle, when that is in the Recycle Bin folder of its drive.
func trashHeld(hs []*Held) ([]string, error) {
	paths := make([]string, len(hs))
	for i, h := range hs {
		paths[i] = h.Path()
	}
	if err := trash(paths); err != nil {
		return nil, err
	}
	where := make([]string, len(hs))
	for i, h := range hs {
		if p, err := finalPath(h.h); err == nil && inRecycleBin(p) {
			where[i] = p
		}
	}
	return where, nil
}

// finalPath is where the file of handle h is now, as a drive letter path
// (flags 0: FILE_NAME_NORMALIZED, VOLUME_NAME_DOS).
func finalPath(h windows.Handle) (string, error) {
	buf := make([]uint16, windows.MAX_PATH)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
		if err != nil {
			return "", err
		}
		if int(n) < len(buf) {
			return windows.UTF16ToString(buf[:n]), nil
		}
		buf = make([]uint16, n)
	}
}

// inRecycleBin reports whether p is inside its drive's Recycle Bin folder.
func inRecycleBin(p string) bool {
	p = strings.TrimPrefix(p, `\\?\`)
	rest := strings.TrimPrefix(p[len(filepath.VolumeName(p)):], `\`)
	top, _, found := strings.Cut(rest, `\`)
	return found && strings.EqualFold(top, "$Recycle.Bin")
}

// tooLongForTrash: the shell recycles no path of MAX_PATH (260) characters
// or more, measured with its short names spelt out (RUNNER~1 is
// runneradmin to it).
func tooLongForTrash(p string) bool {
	return len(utf16.Encode([]rune(longForm(p)))) >= windows.MAX_PATH
}

// longForm is p made absolute with its short names spelt out, or only made
// absolute when they can't be read (it isn't there).
func longForm(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	in, err := windows.UTF16PtrFromString(longPath(abs))
	if err != nil {
		return abs
	}
	buf := make([]uint16, windows.MAX_PATH)
	for {
		n, err := windows.GetLongPathName(in, &buf[0], uint32(len(buf)))
		if err != nil || n == 0 {
			return abs
		}
		if int(n) < len(buf) {
			out := windows.UTF16ToString(buf[:n])
			if rest, ok := strings.CutPrefix(out, `\\?\UNC\`); ok {
				return `\\` + rest
			}
			return strings.TrimPrefix(out, `\\?\`)
		}
		buf = make([]uint16, n)
	}
}

// hasTrash: a drive fixed in this PC has a Recycle Bin; network and
// removable drives haven't.
func hasTrash(dir string) bool {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	root, err := windows.UTF16PtrFromString(filepath.VolumeName(abs) + `\`)
	if err != nil {
		return false
	}
	return windows.GetDriveType(root) == windows.DRIVE_FIXED
}
