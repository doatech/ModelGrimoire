package desktop

import (
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The Win32 calls golang.org/x/sys/windows doesn't wrap. Each procedure is
// looked up in its system DLL on first use and never changes after.
var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	ole32    = windows.NewLazySystemDLL("ole32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procAllowSetForegroundWindow      = user32.NewProc("AllowSetForegroundWindow")
	procCreateWindowExW               = user32.NewProc("CreateWindowExW")
	procDefWindowProcW                = user32.NewProc("DefWindowProcW")
	procDestroyWindow                 = user32.NewProc("DestroyWindow")
	procDispatchMessageW              = user32.NewProc("DispatchMessageW")
	procEnumDisplayMonitors           = user32.NewProc("EnumDisplayMonitors")
	procGetAsyncKeyState              = user32.NewProc("GetAsyncKeyState")
	procGetClientRect                 = user32.NewProc("GetClientRect")
	procGetDpiForSystem               = user32.NewProc("GetDpiForSystem")
	procGetDpiForWindow               = user32.NewProc("GetDpiForWindow")
	procGetForegroundWindow           = user32.NewProc("GetForegroundWindow")
	procGetMessageW                   = user32.NewProc("GetMessageW")
	procGetMonitorInfoW               = user32.NewProc("GetMonitorInfoW")
	procGetSystemMetrics              = user32.NewProc("GetSystemMetrics")
	procGetWindowRect                 = user32.NewProc("GetWindowRect")
	procIsIconic                      = user32.NewProc("IsIconic")
	procIsZoomed                      = user32.NewProc("IsZoomed")
	procLoadCursorW                   = user32.NewProc("LoadCursorW")
	procLoadIconW                     = user32.NewProc("LoadIconW")
	procLoadImageW                    = user32.NewProc("LoadImageW")
	procPostMessageW                  = user32.NewProc("PostMessageW")
	procPostQuitMessage               = user32.NewProc("PostQuitMessage")
	procRegisterClassExW              = user32.NewProc("RegisterClassExW")
	procSetForegroundWindow           = user32.NewProc("SetForegroundWindow")
	procSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetWindowPos                  = user32.NewProc("SetWindowPos")
	procShowWindow                    = user32.NewProc("ShowWindow")
	procTranslateMessage              = user32.NewProc("TranslateMessage")
	procCreateSolidBrush              = gdi32.NewProc("CreateSolidBrush")
	procCoCreateInstance              = ole32.NewProc("CoCreateInstance")
	procAttachConsole                 = kernel32.NewProc("AttachConsole")
)

const (
	wsOverlappedWindow = 0x00CF0000

	swShowNormal    = 1
	swShowMaximized = 3
	swRestore       = 9

	wmDestroy         = 0x0002
	wmMove            = 0x0003
	wmSize            = 0x0005
	wmSetFocus        = 0x0007
	wmClose           = 0x0010
	wmQueryEndSession = 0x0011
	wmEndSession      = 0x0016
	wmGetMinMaxInfo   = 0x0024
	wmDPIChanged      = 0x02E0
	wmCall            = 0x8000 + 1 // WM_APP + 1: run the queued calls

	swpNoZOrder   = 0x0004
	swpNoActivate = 0x0010

	monitorInfoPrimary = 1
	idcArrow           = 32512
	idiApplication     = 32512

	imageIcon  = 1
	smCxIcon   = 11
	smCyIcon   = 12
	smCxSmIcon = 49
	smCySmIcon = 50

	mbYesNo       = 0x00000004
	mbIconWarning = 0x00000030
	mbDefButton2  = 0x00000100
	idYes         = 6

	vkControl = 0x11
	vkMenu    = 0x12
)

// dpiPerMonitorV2 is DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2, (HANDLE)-4.
const dpiPerMonitorV2 = ^uintptr(3)

type point struct{ x, y int32 }

type winRect struct{ left, top, right, bottom int32 }

type msg struct {
	hwnd    windows.HWND
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

type wndClassEx struct {
	size       uint32
	style      uint32
	wndProc    uintptr
	clsExtra   int32
	wndExtra   int32
	instance   windows.Handle
	icon       windows.Handle
	cursor     windows.Handle
	background windows.Handle
	menuName   *uint16
	className  *uint16
	iconSm     windows.Handle
}

type monitorInfo struct {
	size    uint32
	monitor winRect
	work    winRect
	flags   uint32
}

type minMaxInfo struct {
	reserved, maxSize, maxPosition, minTrackSize, maxTrackSize point
}

// hresult is a failed COM call.
type hresult uintptr

func (h hresult) Error() string {
	return fmt.Sprintf("%v (0x%08X)", windows.Errno(uint32(h)), uint32(h))
}

// com is a COM interface pointer: the object's first word is the address of
// its table of methods. Slots count from 0, with IUnknown's three first.
type com struct{ vtbl *[128]uintptr }

// call calls the method in slot with the object as its first argument, and
// turns a failed HRESULT into an error.
//
//go:uintptrescapes
func (c *com) call(slot int, args ...uintptr) error {
	hr, _, _ := syscall.SyscallN(c.vtbl[slot], append([]uintptr{uintptr(unsafe.Pointer(c))}, args...)...)
	if int32(hr) < 0 {
		return hresult(hr)
	}
	return nil
}

func (c *com) addRef()  { syscall.SyscallN(c.vtbl[1], uintptr(unsafe.Pointer(c))) }
func (c *com) release() { syscall.SyscallN(c.vtbl[2], uintptr(unsafe.Pointer(c))) }

// iidIUnknown is IUnknown's interface id.
var iidIUnknown = windows.GUID{Data1: 0x00000000, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}

const eNoInterface = 0x80004002

// takeString copies a string COM allocated and frees it.
func takeString(p *uint16) string {
	if p == nil {
		return ""
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(p))
	return windows.UTF16PtrToString(p)
}

func utf16(s string) *uint16 {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		p, _ = windows.UTF16PtrFromString("")
	}
	return p
}

func boolArg(b bool) uintptr {
	if b {
		return 1
	}
	return 0
}
