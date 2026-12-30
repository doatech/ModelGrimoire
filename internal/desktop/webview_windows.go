package desktop

import (
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/doatech/modelgrimoire/internal/logging"
)

// Our own binding to WebView2. Microsoft's WebView2Loader.dll finds the
// installed runtime and calls its EmbeddedBrowserWebView.dll; we do the same,
// so the exe ships no DLL. The COM methods are called by their slot in the
// interface's table, in the order of Microsoft's WebView2.idl.

// webView2Client is the WebView2 runtime's id in Edge Update's registry keys.
const webView2Client = "{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}"

// minRuntime is the oldest runtime (major version) with every method we call
// on the newer interfaces (settings, downloads). Edge Update keeps the runtime
// far newer than this on any supported Windows.
const minRuntime = 110

// errNoRuntime says why the window can't open, for the log.
var errNoRuntime = errors.New("the WebView2 runtime isn't installed (or is older than version 110); install it from Microsoft, or use -browser")

// findRuntime returns the newest installed WebView2 runtime's
// EmbeddedBrowserWebView.dll: the one for all users, in Program Files, or the
// person's own, in their local app data. Each says its version in Edge Update's
// key (Microsoft's documented way to detect the runtime).
func findRuntime() (string, error) {
	arch, ok := map[string]string{"amd64": "x64", "arm64": "arm64", "386": "x86"}[runtime.GOARCH]
	if !ok {
		return "", errNoRuntime
	}
	best, bestVersion := "", []int(nil)
	for _, place := range []struct {
		root   registry.Key
		folder *windows.KNOWNFOLDERID
	}{
		{registry.LOCAL_MACHINE, windows.FOLDERID_ProgramFilesX86},
		{registry.CURRENT_USER, windows.FOLDERID_LocalAppData},
	} {
		k, err := registry.OpenKey(place.root, `SOFTWARE\Microsoft\EdgeUpdate\Clients\`+webView2Client, registry.QUERY_VALUE|registry.WOW64_32KEY)
		if err != nil {
			continue
		}
		pv, _, err := k.GetStringValue("pv")
		k.Close()
		version := parseVersion(pv)
		if err != nil || version == nil {
			continue
		}
		dir, err := windows.KnownFolderPath(place.folder, 0)
		if err != nil {
			continue
		}
		dll := filepath.Join(dir, "Microsoft", "EdgeWebView", "Application", pv, "EBWebView", arch, "EmbeddedBrowserWebView.dll")
		if fi, err := os.Stat(dll); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		if bestVersion == nil || newer(version, bestVersion) {
			best, bestVersion = dll, version
		}
	}
	if best == "" || bestVersion[0] < minRuntime {
		return "", errNoRuntime
	}
	return best, nil
}

// parseVersion reads "131.0.2903.70"; nil when it isn't a version.
func parseVersion(s string) []int {
	parts := strings.Split(s, ".")
	if len(parts) != 4 {
		return nil
	}
	v := make([]int, 4)
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil
		}
		v[i] = n
	}
	if v[0] == 0 {
		return nil // "0.0.0.0" marks a broken install
	}
	return v
}

func newer(a, b []int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}

// handler is a COM object of ours that WebView2 calls back. Every Completed and
// EventHandler interface WebView2 has is IUnknown plus one method, Invoke, with
// two arguments: an HRESULT and the result, or the sender and the event's
// arguments.
type handler struct {
	vtbl   *[4]uintptr
	iid    string // the interface it is, which WebView2 may ask for
	invoke func(a uintptr, b *com)
	log    *slog.Logger
}

// The handler interfaces' ids, from WebView2.idl.
const (
	iidEnvironmentCompleted  = "{4E8A3389-C9D8-4BD2-B6B5-124FEE6CC14D}"
	iidControllerCompleted   = "{6C4819F3-C9B7-4260-8127-C9F5BDE7F68C}"
	iidNavigationStarting    = "{9ADBE429-F36D-432B-9DDC-F8881FBD76E3}"
	iidNewWindowRequested    = "{D4C185FE-C81C-4989-97AF-2D3FA7AB5651}"
	iidPermissionRequested   = "{15E1C6A3-C72A-4DF3-91D7-D097FBEC6BFD}"
	iidDownloadStarting      = "{EFEDC989-C396-41CA-83F7-07F845A55724}"
	iidAcceleratorKeyPressed = "{B29C7E28-FA79-41A8-8E44-65811C76DCB2}"
	iidWebResourceRequested  = "{AB00B74C-15F1-4646-80E8-E76341D25D71}"
	iidProcessFailed         = "{79E0AEA4-990B-42D9-AA1D-0FCC2E5BC7F1}"
)

// handlerTable builds the methods every handler shares. Windows keeps a
// callback for the life of the process, so this runs once per window.
func handlerTable() [4]uintptr {
	return [4]uintptr{
		windows.NewCallback(func(h *handler, iid *windows.GUID, out *uintptr) uintptr {
			if *iid == iidIUnknown || strings.EqualFold(iid.String(), h.iid) {
				*out = uintptr(unsafe.Pointer(h))
				return 0
			}
			h.log.Debug("WebView2 asked a handler for an interface it isn't", "handler", h.iid, "asked", iid.String())
			*out = 0
			return eNoInterface
		}),
		// The window keeps its handlers until it closes, so counting is moot.
		windows.NewCallback(func(*handler) uintptr { return 1 }),
		windows.NewCallback(func(*handler) uintptr { return 1 }),
		windows.NewCallback(func(h *handler, a uintptr, b *com) uintptr {
			h.invoke(a, b)
			return 0
		}),
	}
}

// handler makes a COM handler for the interface iid that runs fn. It stays
// pinned in place until the window has closed, as WebView2 holds its address.
func (w *Window) handler(iid string, fn func(a uintptr, b *com)) *handler {
	h := &handler{vtbl: &w.vtbl, iid: iid, invoke: fn, log: w.log}
	w.pins.Pin(h)
	w.handlers = append(w.handlers, h)
	return h
}

// listen adds a handler (interface iid) for the event whose add_ method is in
// slot.
func (w *Window) listen(c *com, slot int, iid string, fn func(args *com)) error {
	h := w.handler(iid, func(_ uintptr, args *com) { fn(args) })
	var token int64
	return c.call(slot, uintptr(unsafe.Pointer(h)), uintptr(unsafe.Pointer(&token)))
}

// startWebView asks the runtime for a WebView2 environment with our profile;
// the rest happens in its callbacks, on this thread, as messages arrive.
func (w *Window) startWebView(dll string) error {
	lib, err := windows.LoadLibraryEx(dll, 0, windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		return fmt.Errorf("loading %s: %w", dll, err)
	}
	create, err := windows.GetProcAddress(lib, "CreateWebViewEnvironmentWithOptionsInternal")
	if err != nil {
		return fmt.Errorf("%s has no entry point we know: %w", dll, err)
	}
	profile, err := windows.UTF16PtrFromString(w.opts.Profile)
	if err != nil {
		return err
	}
	done := w.handler(iidEnvironmentCompleted, func(hr uintptr, env *com) {
		if int32(hr) < 0 || env == nil {
			w.fail(fmt.Errorf("starting WebView2: %w", hresult(hr)))
			return
		}
		env.addRef()
		w.env = env
		// ICoreWebView2Environment::CreateCoreWebView2Controller
		if err := env.call(3, uintptr(w.hwnd), uintptr(unsafe.Pointer(w.handler(iidControllerCompleted, w.controllerCreated)))); err != nil {
			w.fail(fmt.Errorf("creating the WebView2 controller: %w", err))
		}
	})
	// The same arguments Microsoft's loader passes: check for a running
	// browser process with this profile, the installed (not a fixed-version)
	// runtime, our profile, no options.
	hr, _, _ := syscall.SyscallN(create, 1, 0, uintptr(unsafe.Pointer(profile)), 0, uintptr(unsafe.Pointer(done)))
	if int32(hr) < 0 {
		return fmt.Errorf("starting WebView2: %w", hresult(hr))
	}
	return nil
}

// controllerCreated sets the page up and opens our address.
func (w *Window) controllerCreated(hr uintptr, ctl *com) {
	if int32(hr) < 0 || ctl == nil {
		w.fail(fmt.Errorf("creating the WebView2 controller: %w", hresult(hr)))
		return
	}
	ctl.addRef()
	w.ctl = ctl
	if err := ctl.call(25, uintptr(unsafe.Pointer(&w.wv))); err != nil { // get_CoreWebView2
		w.fail(fmt.Errorf("getting the WebView2: %w", err))
		return
	}
	if err := w.configure(); err != nil {
		w.fail(err)
		return
	}
	w.resize()
	if err := w.wv.call(5, uintptr(unsafe.Pointer(utf16(w.opts.URL)))); err != nil { // Navigate
		w.fail(fmt.Errorf("opening the page: %w", err))
		return
	}
	ctl.call(12, 0) // MoveFocus(PROGRAMMATIC)
}

// configure applies the rules in docs/security.md, "The window", before the
// page loads: settings first, then the events that keep the page in its place.
func (w *Window) configure() error {
	var s *com
	if err := w.wv.call(3, uintptr(unsafe.Pointer(&s))); err != nil { // get_Settings
		return fmt.Errorf("reading WebView2's settings: %w", err)
	}
	defer s.release()
	debug := boolArg(w.opts.Debug)
	for _, set := range []struct {
		slot  int
		value uintptr
		name  string
	}{
		{6, 0, "web messages"}, // the page talks to the app over HTTP only
		{10, 0, "the status bar"},
		{12, debug, "dev tools"},
		{14, debug, "the browser's context menu"}, // it offers reload, print and save
		{16, 0, "host objects"},
		{24, debug, "the browser's keys"}, // print, find, reload, history; the page still gets the keys
		{26, 0, "saving passwords"},
		{28, 0, "autofill"}, // it would keep what is typed, tokens included
		{32, 0, "swipe navigation"},
	} {
		if err := s.call(set.slot, set.value); err != nil {
			return fmt.Errorf("setting %s: %w", set.name, err)
		}
	}
	w.setBackground()
	w.setColorScheme()
	for _, ev := range []struct {
		on   *com
		slot int
		iid  string
		fn   func(*com)
		name string
	}{
		{w.wv, 7, iidNavigationStarting, w.navigationStarting, "NavigationStarting"},
		{w.wv, 44, iidNewWindowRequested, w.newWindowRequested, "NewWindowRequested"},
		{w.wv, 23, iidPermissionRequested, w.permissionRequested, "PermissionRequested"},
		{w.wv, 75, iidDownloadStarting, w.downloadStarting, "DownloadStarting"}, // ICoreWebView2_4
		{w.ctl, 19, iidAcceleratorKeyPressed, w.acceleratorKeyPressed, "AcceleratorKeyPressed"},
		{w.wv, 55, iidWebResourceRequested, w.webResourceRequested, "WebResourceRequested"},
	} {
		if err := w.listen(ev.on, ev.slot, ev.iid, ev.fn); err != nil {
			return fmt.Errorf("listening for %s: %w", ev.name, err)
		}
	}
	// Not needed for the rules above, so a runtime that won't tell doesn't
	// stop the window.
	if err := w.listen(w.wv, 25, iidProcessFailed, w.processFailed); err != nil {
		w.log.Warn("not told when WebView2's processes end", "err", err)
	}
	// Every page and frame request, so webResourceRequested sees them all.
	if err := w.wv.call(57, uintptr(unsafe.Pointer(utf16("*"))), 1); err != nil { // AddWebResourceRequestedFilter(DOCUMENT)
		return fmt.Errorf("filtering page requests: %w", err)
	}
	return nil
}

// processFailed answers one of WebView2's processes ending: a page that
// crashed or hung is loaded again; without its browser process the window is
// useless, so it closes and the app goes on in the default browser.
func (w *Window) processFailed(args *com) {
	const (
		browserProcessExited      = 0
		renderProcessExited       = 1
		renderProcessUnresponsive = 2
	)
	var kind int32
	if err := args.call(3, uintptr(unsafe.Pointer(&kind))); err != nil { // get_ProcessFailedKind
		return
	}
	switch kind {
	case browserProcessExited:
		w.fail(errors.New("WebView2's browser process ended"))
	case renderProcessExited, renderProcessUnresponsive:
		w.log.Warn("the page's process ended or hung; loading it again", "kind", kind)
		if err := w.wv.call(31); err != nil { // Reload
			w.fail(fmt.Errorf("loading the page again: %w", err))
		}
	default:
		w.log.Info("a WebView2 helper process ended", "kind", kind) // it starts another itself
	}
}

// setBackground paints the page's ground until the page does, rather than
// WebView2's white.
func (w *Window) setBackground() {
	iid := windows.GUID{Data1: 0xc979903e, Data2: 0xd4ca, Data3: 0x4228, Data4: [8]byte{0x92, 0xeb, 0x47, 0xee, 0x3f, 0xa9, 0x6e, 0xab}}
	var ctl2 *com
	if w.ctl.call(0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&ctl2))) != nil || ctl2 == nil {
		return
	}
	defer ctl2.release()
	// put_DefaultBackgroundColor(COREWEBVIEW2_COLOR{A, R, G, B}), passed as
	// four bytes in one register: a COLORREF's R, G and B after A.
	ctl2.call(27, uintptr(0xFF|windowChrome.ground<<8))
}

// colorSchemeDark is COREWEBVIEW2_PREFERRED_COLOR_SCHEME_DARK.
const colorSchemeDark = 2

// iidWebView13 is ICoreWebView2_13's, the first with the profile.
var iidWebView13 = windows.GUID{Data1: 0xf75f09a8, Data2: 0x667e, Data3: 0x4983, Data4: [8]byte{0x88, 0xd6, 0xc8, 0x77, 0x3f, 0x31, 0x5e, 0x84}}

// profile is WebView2's ICoreWebView2Profile, for the caller to release;
// nil on a runtime without profiles (before 1.0.1072).
func (w *Window) profile() *com {
	var wv13, p *com
	if w.wv == nil || w.wv.call(0, uintptr(unsafe.Pointer(&iidWebView13)), uintptr(unsafe.Pointer(&wv13))) != nil || wv13 == nil {
		return nil
	}
	defer wv13.release()
	if wv13.call(105, uintptr(unsafe.Pointer(&p))) != nil { // get_Profile
		return nil
	}
	return p
}

// setColorScheme tells WebView2 the page is dark, so the browser's own parts
// (a scrollbar, a native control) are dark from the first paint. Without a
// profile the system's stands until the page's color-scheme loads.
func (w *Window) setColorScheme() {
	p := w.profile()
	if p == nil {
		w.log.Debug("WebView2 has no profile; the page sets its own colour scheme")
		return
	}
	defer p.release()
	if err := p.call(9, colorSchemeDark); err != nil { // put_PreferredColorScheme
		w.log.Warn("couldn't set WebView2's colour scheme", "err", err)
	}
}

// navigationStarting keeps the page on our origin. A link to the web is
// cancelled here and, when the person clicked it, offered to the browser.
func (w *Window) navigationStarting(args *com) {
	var uri *uint16
	var user int32
	args.call(3, uintptr(unsafe.Pointer(&uri)))  // get_Uri
	args.call(4, uintptr(unsafe.Pointer(&user))) // get_IsUserInitiated
	target := takeString(uri)
	nav := navigate(w.origin, target)
	w.log.Debug("navigation starting", "to", logging.URLString(target), "user", user != 0, "allowed", nav == navAllow)
	if nav == navAllow {
		return
	}
	if err := args.call(8, 1); err != nil { // put_Cancel
		w.log.Error("couldn't cancel a navigation", "err", err)
	}
	w.outside(nav, target, user != 0)
}

// webResourceRequested answers, here, every page request for anywhere but our
// origin. A cancelled navigation stays on the page, but WebView2 may have sent
// its request already, which a script could use to carry data out; answered
// here, no request leaves. 204 No Content leaves the page where it is.
func (w *Window) webResourceRequested(args *com) {
	var req *com
	if args.call(3, uintptr(unsafe.Pointer(&req))) != nil || req == nil { // get_Request
		return
	}
	defer req.release()
	var uri *uint16
	req.call(3, uintptr(unsafe.Pointer(&uri))) // get_Uri
	target := takeString(uri)
	if navigate(w.origin, target) == navAllow {
		return
	}
	var resp *com
	// ICoreWebView2Environment::CreateWebResourceResponse(no body, 204, reason, no headers)
	if err := w.env.call(4, 0, 204, uintptr(unsafe.Pointer(utf16("No Content"))), uintptr(unsafe.Pointer(utf16(""))), uintptr(unsafe.Pointer(&resp))); err != nil {
		w.log.Error("couldn't answer a page request", "err", err)
		return
	}
	defer resp.release()
	if err := args.call(5, uintptr(unsafe.Pointer(resp))); err != nil { // put_Response
		w.log.Error("couldn't answer a page request", "err", err)
		return
	}
	w.log.Debug("page request answered here", "to", logging.URLString(target))
}

// newWindowRequested refuses every new window: window.open, target="_blank",
// and Ctrl, Shift or middle clicks on links.
func (w *Window) newWindowRequested(args *com) {
	var uri *uint16
	var user int32
	args.call(6, 1)                              // put_Handled, with no window given: none opens
	args.call(3, uintptr(unsafe.Pointer(&uri)))  // get_Uri
	args.call(8, uintptr(unsafe.Pointer(&user))) // get_IsUserInitiated
	target := takeString(uri)
	w.outside(navigate(w.origin, target), target, user != 0)
}

// outside offers an https: page to the default browser, once the person
// confirms; everything else is only logged.
func (w *Window) outside(nav navigation, target string, user bool) {
	if nav == navOutside && user {
		w.post(func() { w.confirmOutside(target) })
		return
	}
	w.log.Info("navigation refused", "to", logging.URLString(target))
}

func (w *Window) confirmOutside(target string) {
	if w.asking {
		return
	}
	w.asking = true
	defer func() { w.asking = false }()
	text := "Open this page in your browser?\n\n" + target
	if r, _ := windows.MessageBox(w.hwnd, utf16(text), utf16("Model Grimoire"), mbYesNo|mbIconWarning|mbDefButton2); r != idYes {
		return
	}
	if err := OpenURL(target); err != nil {
		w.log.Warn("couldn't open the browser", "err", err)
	}
}

// permissionRequested refuses camera, microphone, location, notifications,
// clipboard reads and the rest.
func (w *Window) permissionRequested(args *com) {
	args.call(7, 2) // put_State(COREWEBVIEW2_PERMISSION_STATE_DENY)
}

// downloadStarting refuses downloads the page starts.
func (w *Window) downloadStarting(args *com) {
	args.call(5, 1) // put_Cancel
	args.call(9, 1) // put_Handled: no download bar either
	w.log.Info("download refused")
}

// acceleratorKeyPressed gives back keyboard zoom (Ctrl+Plus, Ctrl+Minus,
// Ctrl+0), which turning the browser's keys off takes away. The zoom factor is
// a double, which Go passes to Windows in a float register only on amd64; on
// arm64 Ctrl+wheel still zooms.
func (w *Window) acceleratorKeyPressed(args *com) {
	if w.opts.Debug || runtime.GOARCH != "amd64" {
		return
	}
	var kind int32
	var vk uint32
	args.call(3, uintptr(unsafe.Pointer(&kind))) // get_KeyEventKind
	args.call(4, uintptr(unsafe.Pointer(&vk)))   // get_VirtualKey
	// Key down only (not up, not with Alt), with Ctrl held.
	if kind != 0 || !keyDown(vkControl) || keyDown(vkMenu) {
		return
	}
	var dir int
	switch vk {
	case 0xBB, 0x6B: // VK_OEM_PLUS, VK_ADD
		dir = 1
	case 0xBD, 0x6D: // VK_OEM_MINUS, VK_SUBTRACT
		dir = -1
	case 0x30, 0x60: // 0, VK_NUMPAD0
		dir = 0
	default:
		return
	}
	var cur float64
	if w.ctl.call(7, uintptr(unsafe.Pointer(&cur))) != nil { // get_ZoomFactor
		return
	}
	w.ctl.call(8, uintptr(math.Float64bits(zoomBy(cur, dir)))) // put_ZoomFactor
	args.call(8, 1)                                            // put_Handled
}

func keyDown(vk uintptr) bool {
	r, _, _ := procGetAsyncKeyState.Call(vk)
	return r&0x8000 != 0
}

// resize fits the page to the window's client area.
func (w *Window) resize() {
	if w.ctl == nil {
		return
	}
	var r winRect
	procGetClientRect.Call(uintptr(w.hwnd), uintptr(unsafe.Pointer(&r)))
	// put_Bounds takes a RECT by value: on amd64 that is a pointer to a copy,
	// on arm64 two registers.
	if runtime.GOARCH == "arm64" {
		w.ctl.call(6, uintptr(uint64(uint32(r.left))|uint64(uint32(r.top))<<32), uintptr(uint64(uint32(r.right))|uint64(uint32(r.bottom))<<32))
		return
	}
	w.ctl.call(6, uintptr(unsafe.Pointer(&r)))
}
