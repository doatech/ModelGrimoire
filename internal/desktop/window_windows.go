package desktop

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/doatech/modelgrimoire/internal/logging"
)

// Window is the app's window: a Win32 window holding WebView2, on a thread of
// its own. Win32 windows and COM objects belong to the thread that made them,
// so every call on them happens there; other goroutines reach it with post.
type Window struct {
	opts   WindowOptions
	log    *slog.Logger
	origin string        // the only origin the page may show
	calls  chan func()   // run on the window's thread, in order
	done   chan struct{} // closed once the window's thread has ended
	err    error         // why the page couldn't be shown; read after done
	hwnd   windows.HWND  // set before OpenWindow returns, then never changed

	mu    sync.Mutex
	place Place

	// The window's thread only.
	vtbl         [4]uintptr // the methods every handler shares
	handlers     []*handler
	pins         runtime.Pinner
	env, ctl, wv *com
	asking       bool // a confirmation is showing
	picking      bool // a folder dialog is showing
	notifying    bool // the notification icon is there
	iconSm       windows.Handle
	clipSeq      uint32 // the clipboard's sequence number when the window last went to the back
}

// appIcon is the exe's icon: the group icon cmd/release's .syso links.
const appIcon = 1

// iconModule holds the icon; 0 is this exe. A test names another, as a test
// binary links no .syso.
var iconModule windows.Handle

// icons loads module's icon at the sizes Windows shows it: big for Alt-Tab
// and the taskbar, small for the title bar and the notification area. An exe
// without one (a plain go build) gets the stock icon. The class keeps them for
// as long as the process runs, so they are never destroyed.
func icons(module windows.Handle) (big, small windows.Handle) {
	stock, _, _ := procLoadIconW.Call(0, idiApplication)
	load := func(cx, cy uintptr) windows.Handle {
		w, _, _ := procGetSystemMetrics.Call(cx)
		h, _, _ := procGetSystemMetrics.Call(cy)
		icon, _, _ := procLoadImageW.Call(uintptr(module), appIcon, imageIcon, w, h, 0)
		if icon == 0 {
			return windows.Handle(stock)
		}
		return windows.Handle(icon)
	}
	return load(smCxIcon, smCyIcon), load(smCxSmIcon, smCySmIcon)
}

// OpenWindow opens the app's window at opts.URL and returns once it is on the
// screen; the page loads in it while the caller carries on. It fails when
// there is no WebView2 to show the page; the app opens the browser instead.
func OpenWindow(opts WindowOptions) (*Window, error) {
	u, err := url.Parse(opts.URL)
	if err != nil || u.Scheme != "http" || u.Host == "" {
		return nil, fmt.Errorf("the window opens only the app's own address, not %q", logging.URLString(opts.URL))
	}
	dll, err := findRuntime()
	if err != nil {
		return nil, err
	}
	if opts.Log == nil {
		opts.Log = logging.Discard()
	}
	w := &Window{
		opts:   opts,
		log:    opts.Log.With("component", "window"),
		origin: "http://" + u.Host,
		calls:  make(chan func(), 16), // a few at a time: a dialog, a show, a confirmation
		done:   make(chan struct{}),
	}
	started := make(chan error, 1)
	go w.run(dll, started) // Done lets the owner wait for it
	if err := <-started; err != nil {
		<-w.done
		return nil, err
	}
	return w, nil
}

// Done is closed once the window has closed and its thread has ended.
func (w *Window) Done() <-chan struct{} { return w.done }

// Err says why the window closed by itself (WebView2 couldn't show the page),
// or nil when the person or Close closed it. Read it after Done.
func (w *Window) Err() error { return w.err }

// Place is where the window is, or was when it closed.
func (w *Window) Place() Place {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.place
}

// Show brings the window to the front, restored if it was minimised (a
// second launch asks for this).
func (w *Window) Show() { w.post(w.bringBack) }

// bringBack restores the window if it is minimised and puts it in front.
func (w *Window) bringBack() {
	if r, _, _ := procIsIconic.Call(uintptr(w.hwnd)); r != 0 {
		procShowWindow.Call(uintptr(w.hwnd), swRestore)
	}
	procSetForegroundWindow.Call(uintptr(w.hwnd))
}

// Close closes the window, as if the person had.
func (w *Window) Close() {
	procPostMessageW.Call(uintptr(w.hwnd), wmClose, 0, 0)
}

// post queues fn to run on the window's thread. A closed window drops it, and
// so does a full queue: the window is stuck, and waiting would stick the
// caller too.
func (w *Window) post(fn func()) bool {
	select {
	case <-w.done:
		return false
	default:
	}
	select {
	case w.calls <- fn:
		procPostMessageW.Call(uintptr(w.hwnd), wmCall, 0, 0)
		return true
	default:
		w.log.Warn("the window isn't answering; a call was dropped")
		return false
	}
}

func (w *Window) run(dll string, started chan<- error) {
	defer close(w.done)
	// Never unlocked: the thread ends with this goroutine, taking its window
	// and COM state with it.
	runtime.LockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && !errors.Is(err, windows.Errno(1)) { // S_FALSE: already
		started <- fmt.Errorf("starting COM: %w", err)
		return
	}
	defer windows.CoUninitialize()
	w.vtbl = handlerTable()
	w.pins.Pin(w) // WebView2 holds the address of w.vtbl through every handler
	defer w.pins.Unpin()

	err := w.create()
	if err == nil {
		err = w.startWebView(dll)
	}
	if err != nil {
		if w.hwnd != 0 {
			procDestroyWindow.Call(uintptr(w.hwnd))
		}
		started <- err
		return
	}
	started <- nil

	var m msg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 { // WM_QUIT, or a failure
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	for _, c := range []*com{w.wv, w.ctl, w.env} {
		if c != nil {
			c.release()
		}
	}
}

// create makes the Win32 window where the window was last, and shows it.
func (w *Window) create() error {
	// Sharp text on every screen; fails harmlessly when a manifest set it.
	callIf(procSetProcessDpiAwarenessContext, dpiPerMonitorV2)
	var inst windows.Handle
	if err := windows.GetModuleHandleEx(0, nil, &inst); err != nil {
		return err
	}
	// A class per window, as the class carries this window's procedure.
	class := utf16(fmt.Sprintf("ModelGrimoire %p", w))
	// The page's ground until WebView2 paints, so the window never flashes
	// white.
	brush, _, _ := procCreateSolidBrush.Call(uintptr(windowChrome.ground))
	from := iconModule
	if from == 0 {
		from = inst
	}
	icon, iconSm := icons(from)
	w.iconSm = iconSm
	cursor, _, _ := procLoadCursorW.Call(0, idcArrow)
	wc := wndClassEx{
		wndProc:    windows.NewCallback(w.wndproc),
		instance:   inst,
		icon:       icon,
		cursor:     windows.Handle(cursor),
		background: windows.Handle(brush),
		className:  class,
		iconSm:     iconSm,
	}
	wc.size = uint32(unsafe.Sizeof(wc))
	if r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return fmt.Errorf("registering the window class: %w", err)
	}

	scale := 1.0
	if dpi := callIf(procGetDpiForSystem); dpi > 0 {
		scale = float64(dpi) / 96
	}
	p := placeWindow(w.opts.Place, screens(), scale)
	w.place = p
	hwnd, _, err := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(utf16("Model Grimoire"))),
		wsOverlappedWindow, uintptr(p.X), uintptr(p.Y), uintptr(p.Width), uintptr(p.Height), 0, 0, uintptr(inst), 0)
	if hwnd == 0 {
		return fmt.Errorf("creating the window: %w", err)
	}
	w.hwnd = windows.HWND(hwnd)
	w.clipSeq = clipboardSeq() // what was copied before the app opened isn't offered
	w.paintCaption()
	show := uintptr(swShowNormal)
	if p.Maximized {
		show = swShowMaximized
	}
	procShowWindow.Call(hwnd, show)
	return nil
}

// paintCaption sets Windows' title bar to the page's colours: dark, then
// Windows 11's caption and its words. Windows 10 ignores the colours and draws
// its own dark bar.
func (w *Window) paintCaption() {
	dark := int32(1)
	c := windowChrome
	windows.DwmSetWindowAttribute(w.hwnd, windows.DWMWA_USE_IMMERSIVE_DARK_MODE, unsafe.Pointer(&dark), 4)
	windows.DwmSetWindowAttribute(w.hwnd, windows.DWMWA_CAPTION_COLOR, unsafe.Pointer(&c.caption), 4)
	windows.DwmSetWindowAttribute(w.hwnd, windows.DWMWA_TEXT_COLOR, unsafe.Pointer(&c.text), 4)
}

// screens lists the screens' work areas, the main screen first.
func screens() []rect {
	var out []rect
	// One callback per window opened, which Windows keeps until the end.
	each := windows.NewCallback(func(mon windows.Handle, _ windows.Handle, _ *winRect, _ uintptr) uintptr {
		mi := monitorInfo{}
		mi.size = uint32(unsafe.Sizeof(mi))
		if r, _, _ := procGetMonitorInfoW.Call(uintptr(mon), uintptr(unsafe.Pointer(&mi))); r != 0 {
			s := rect{int(mi.work.left), int(mi.work.top), int(mi.work.right - mi.work.left), int(mi.work.bottom - mi.work.top)}
			if mi.flags&monitorInfoPrimary != 0 {
				out = append([]rect{s}, out...)
			} else {
				out = append(out, s)
			}
		}
		return 1
	})
	procEnumDisplayMonitors.Call(0, 0, each, 0)
	return out
}

func (w *Window) wndproc(hwnd windows.HWND, m uint32, wp, lp uintptr) uintptr {
	switch m {
	case wmCall:
		for {
			select {
			case fn := <-w.calls:
				fn()
			default:
				return 0
			}
		}
	case wmSize:
		w.resize()
		w.remember(hwnd)
		return 0
	case wmMove:
		if w.ctl != nil {
			w.ctl.call(23) // NotifyParentWindowPositionChanged: menus and pickers follow the window
		}
		w.remember(hwnd)
		return 0
	case wmSetFocus:
		if w.ctl != nil {
			w.ctl.call(12, 0) // MoveFocus(PROGRAMMATIC): keys go to the page
		}
		return 0
	case wmGetMinMaxInfo:
		dpi := callIf(procGetDpiForWindow, uintptr(hwnd))
		if dpi == 0 {
			dpi = 96
		}
		mmi := (*minMaxInfo)(unsafe.Add(nil, lp))
		mmi.minTrackSize = point{int32(640 * dpi / 96), int32(400 * dpi / 96)}
		return 0
	case wmDPIChanged:
		// Moved to a screen with another scale: take the size Windows suggests.
		r := (*winRect)(unsafe.Add(nil, lp))
		procSetWindowPos.Call(uintptr(hwnd), 0, uintptr(r.left), uintptr(r.top), uintptr(r.right-r.left), uintptr(r.bottom-r.top), swpNoZOrder|swpNoActivate)
		return 0
	case wmClose:
		procDestroyWindow.Call(uintptr(hwnd))
		return 0
	case wmNotify:
		w.notified(lp)
		return 0
	case wmDestroy:
		w.endNotification()
		if w.ctl != nil {
			w.ctl.call(24) // Close: the browser processes end
		}
		procPostQuitMessage.Call(0)
		return 0
	case wmActivate:
		w.activated(wp&0xffff != waInactive)
		// and on to the default, which gives the window the keyboard
	case wmQueryEndSession:
		return 1
	case wmEndSession:
		// Windows may end the process as soon as this returns.
		if wp != 0 && w.opts.EndSession != nil {
			w.opts.EndSession()
		}
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(m), wp, lp)
	return r
}

// remember keeps the window's place as it changes. A minimised window keeps
// the place it will come back to; a maximised one, where it goes when
// restored.
func (w *Window) remember(hwnd windows.HWND) {
	if r, _, _ := procIsIconic.Call(uintptr(hwnd)); r != 0 {
		return
	}
	zoomed, _, _ := procIsZoomed.Call(uintptr(hwnd))
	var r winRect
	if zoomed == 0 {
		procGetWindowRect.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&r)))
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.place.Maximized = zoomed != 0
	if zoomed == 0 {
		w.place.X, w.place.Y = int(r.left), int(r.top)
		w.place.Width, w.place.Height = int(r.right-r.left), int(r.bottom-r.top)
	}
}

// fail closes the window when WebView2 couldn't show the page; Err says why.
func (w *Window) fail(err error) {
	if w.err == nil {
		w.err = err
	}
	procDestroyWindow.Call(uintptr(w.hwnd))
}

// callIf calls a procedure newer Windows versions have, or answers 0.
func callIf(p *windows.LazyProc, args ...uintptr) uintptr {
	if p.Find() != nil {
		return 0
	}
	r, _, _ := p.Call(args...)
	return r
}
