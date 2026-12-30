package desktop

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/doatech/modelgrimoire/internal/apperr"
)

// syncBuffer collects the window's log lines.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// The page tries everything the window must refuse (docs/security.md, "The
// window"), and reports to its server what it could do.
const testPage = `
const report = (what) => fetch('/report?' + encodeURIComponent(what));
const pause = (ms) => new Promise((r) => setTimeout(r, ms));
(async () => {
  await report('loaded');
  window.open('/popup');
  report('notifications:' + await Notification.requestPermission());
  location.href = '/file';
  await pause(800);
  location.href = OTHER + '/away';
  await pause(1500);
  report('stayed');
})();
`

func TestWindowKeepsThePageHome(t *testing.T) {
	if _, err := findRuntime(); err != nil {
		t.Skip(err)
	}
	reports := make(chan string, 20)
	var appURL string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reports <- "other server: " + r.URL.Path
		// Had the page got here, it would say so.
		fmt.Fprintf(w, `<!doctype html><script>fetch(%q, {mode: "no-cors"})</script>`, appURL+"/report?arrived")
	}))
	defer other.Close()
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			fmt.Fprint(w, `<!doctype html><title>test</title><body><script src="/page.js"></script></body>`)
		case "/page.js":
			w.Header().Set("Content-Type", "text/javascript")
			fmt.Fprintf(w, "const OTHER = %q;\n%s", other.URL, testPage)
		case "/report":
			reports <- r.URL.RawQuery
		case "/file":
			w.Header().Set("Content-Disposition", `attachment; filename="file.bin"`)
			w.Write([]byte("not for keeping"))
		default:
			reports <- "app server: " + r.URL.Path
		}
	}))
	defer app.Close()
	appURL = app.URL

	// The browser processes may still hold the profile for a moment after the
	// window closes, so it is removed as best it can be, not by t.TempDir.
	profile, err := os.MkdirTemp("", "mg-webview2-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(profile)
	var logs syncBuffer
	w, err := OpenWindow(WindowOptions{
		URL: app.URL + "/#token=abc", Profile: profile,
		Log: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
	if err != nil {
		t.Fatalf("%v\n%s", err, logs.String())
	}

	seen := map[string]bool{}
	timeout := time.After(60 * time.Second)
	for !seen["stayed"] {
		select {
		case r := <-reports:
			seen[r] = true
		case <-w.Done():
			t.Fatalf("the window closed: %v\n%s", w.Err(), logs.String())
		case <-timeout:
			t.Fatalf("the page reported only %v\n%s", seen, logs.String())
		}
	}
	for _, want := range []string{"loaded", "notifications%3Adenied"} {
		if !seen[want] {
			t.Errorf("no %q from the page; it reported %v", want, seen)
		}
	}
	for r := range seen {
		if strings.HasPrefix(r, "other server") || r == "app server: /popup" || r == "arrived" {
			t.Errorf("the window let the page out: %s", r)
		}
	}
	for _, want := range []string{"navigation refused", "download refused"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("the log has no %q", want)
		}
	}
	if t.Failed() {
		t.Log(logs.String())
	}
	if p := w.Place(); p.Width <= 0 || p.Height <= 0 {
		t.Errorf("place %+v", p)
	}

	w.Close()
	select {
	case <-w.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("the window didn't close")
	}
	if err := w.Err(); err != nil {
		t.Fatalf("closed with %v", err)
	}
}

// pickerOf finds the folder picker the window shows: a dialog of the
// window's thread.
func pickerOf(t *testing.T, w *Window) windows.HWND {
	t.Helper()
	tid, err := windows.GetWindowThreadProcessId(w.hwnd, nil)
	if err != nil {
		t.Fatal(err)
	}
	var found windows.HWND
	each := windows.NewCallback(func(h windows.HWND, _ uintptr) uintptr {
		name := make([]uint16, 16)
		n, _ := windows.GetClassName(h, &name[0], int32(len(name)))
		if owner, _ := windows.GetWindowThreadProcessId(h, nil); owner == tid && windows.IsWindowVisible(h) && windows.UTF16ToString(name[:n]) == "#32770" {
			found = h
			return 0
		}
		return 1
	})
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	timeout := time.After(20 * time.Second)
	for found == 0 {
		select {
		case <-tick.C:
			windows.EnumWindows(each, nil)
		case <-timeout:
			t.Fatal("no folder picker showed")
		}
	}
	return found
}

func TestFolderPicker(t *testing.T) {
	if _, err := findRuntime(); err != nil {
		t.Skip(err)
	}
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<!doctype html><title>test</title>`)
	}))
	defer app.Close()
	profile, err := os.MkdirTemp("", "mg-webview2-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(profile)
	w, err := OpenWindow(WindowOptions{URL: app.URL + "/", Profile: profile})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		w.Close()
		select {
		case <-w.Done():
		case <-time.After(10 * time.Second):
			t.Error("the window didn't close")
		}
		// Once it has closed, a dialog is refused as the API says, not as a bug.
		if _, err := w.ChooseFolder(t.Context(), "After closing"); apperr.CodeOf(err) != apperr.Conflict {
			t.Errorf("a picker after the window closed: %v", err)
		}
	}()

	type answer struct {
		path string
		err  error
	}
	choose := func() chan answer {
		got := make(chan answer, 1)
		go func() {
			p, err := w.ChooseFolder(t.Context(), "Choose a folder")
			got <- answer{p, err}
		}()
		return got
	}
	const wmCommand, idOK, idCancel = 0x0111, 1, 2

	// Cancelled: no folder, no error. While it shows, a second one is refused.
	got := choose()
	picker := pickerOf(t, w)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if _, err := w.ChooseFolder(ctx, "A second one"); apperr.CodeOf(err) != apperr.Busy {
		t.Errorf("a second picker: %v", err)
	}
	procPostMessageW.Call(uintptr(picker), wmCommand, idCancel, 0)
	select {
	case a := <-got:
		if a.path != "" || a.err != nil {
			t.Fatalf("cancelled: %q, %v", a.path, a.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the picker didn't close")
	}

	// Picked: the folder it opened in, as a full path. Where it opens is up to
	// Windows; a place that isn't a folder on disk can't be picked, and then
	// only the cancel above is checked.
	got = choose()
	picker = pickerOf(t, w)
	procPostMessageW.Call(uintptr(picker), wmCommand, idOK, 0)
	select {
	case a := <-got:
		if a.err != nil || !filepath.IsAbs(a.path) {
			t.Fatalf("picked: %q, %v", a.path, a.err)
		}
		if fi, err := os.Stat(a.path); err != nil || !fi.IsDir() {
			t.Fatalf("picked %q: %v", a.path, err)
		}
	case <-time.After(5 * time.Second):
		t.Log("the picker opened somewhere that isn't a folder on disk; cancelling")
		procPostMessageW.Call(uintptr(picker), wmCommand, idCancel, 0)
		<-got
	}

	// The save dialog opens in the folder it is given, with the name given,
	// and answers that path; while it shows, a folder picker is refused.
	dir := t.TempDir()
	saved := make(chan answer, 1)
	go func() {
		p, err := w.ChooseSaveFile(t.Context(), "Save the fixed workflow", dir, "flow.json")
		saved <- answer{p, err}
	}()
	picker = pickerOf(t, w)
	if _, err := w.ChooseFolder(ctx, "While saving"); apperr.CodeOf(err) != apperr.Busy {
		t.Errorf("a picker while saving: %v", err)
	}
	procPostMessageW.Call(uintptr(picker), wmCommand, idOK, 0)
	select {
	case a := <-saved:
		// The temporary folder may be named short (RUNNER~1); the dialog
		// answers the long name: the same folder either way.
		in, err1 := os.Stat(filepath.Dir(a.path))
		want, err2 := os.Stat(dir)
		if a.err != nil || err1 != nil || err2 != nil || !os.SameFile(in, want) || !strings.EqualFold(filepath.Base(a.path), "flow.json") {
			t.Fatalf("saved: %q, %v", a.path, a.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the save dialog didn't close")
	}
}

func TestAnEndedBrowserProcessClosesTheWindow(t *testing.T) {
	if _, err := findRuntime(); err != nil {
		t.Skip(err)
	}
	loaded := make(chan struct{}, 1)
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/loaded" {
			select {
			case loaded <- struct{}{}:
			default:
			}
			return
		}
		fmt.Fprint(w, `<!doctype html><title>test</title><script>fetch('/loaded')</script>`)
	}))
	defer app.Close()
	profile, err := os.MkdirTemp("", "mg-webview2-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(profile)
	var logs syncBuffer
	w, err := OpenWindow(WindowOptions{URL: app.URL + "/", Profile: profile,
		Log: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))})
	if err != nil {
		t.Fatalf("%v\n%s", err, logs.String())
	}
	select {
	case <-loaded:
	case <-time.After(60 * time.Second):
		w.Close()
		t.Fatalf("the page didn't load\n%s", logs.String())
	}
	pids := make(chan uint32, 1)
	w.post(func() {
		var pid uint32
		w.wv.call(37, uintptr(unsafe.Pointer(&pid))) // get_BrowserProcessId
		pids <- pid
	})
	pid := <-pids
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		w.Close()
		t.Fatalf("opening WebView2's browser process %d: %v", pid, err)
	}
	windows.TerminateProcess(h, 1)
	windows.CloseHandle(h)
	select {
	case <-w.Done():
		if w.Err() == nil {
			t.Fatal("the window closed without saying why, so the app wouldn't open the browser")
		}
	case <-time.After(30 * time.Second):
		w.Close()
		t.Fatalf("the window stayed open without its browser process\n%s", logs.String())
	}
}

func TestRuntimeVersionsCompare(t *testing.T) {
	for _, s := range []string{"", "130.0.2849", "130.0.2849.80.1", "130.0.x.80", "130.-1.2849.80", "0.0.0.0"} {
		if v := parseVersion(s); v != nil {
			t.Errorf("parseVersion(%q) = %v, want none", s, v)
		}
	}
	a, b := parseVersion("130.0.2849.80"), parseVersion("130.0.2849.100")
	if a == nil || b == nil || !newer(b, a) || newer(a, b) || newer(a, a) {
		t.Fatalf("130.0.2849.100 must be newer than 130.0.2849.80: %v %v", a, b)
	}
	if !newer(parseVersion("131.0.0.0"), parseVersion("130.9.9999.999")) {
		t.Fatal("a later major version is newer whatever follows")
	}
}

func TestPutUTF16CutsBetweenCharacters(t *testing.T) {
	dst := make([]uint16, 4)
	putUTF16(dst, "ab😀") // a, b and a pair: no room for both halves and the NUL
	if dst[0] != 'a' || dst[1] != 'b' || dst[2] != 0 {
		t.Fatalf("%v", dst)
	}
	putUTF16(dst, "x\x00y")
	if dst[0] != 'x' || dst[1] != 'y' || dst[2] != 0 {
		t.Fatalf("%v", dst)
	}
}

// The notification shows from the window, and its icon goes with it.
func TestANotificationShows(t *testing.T) {
	if _, err := findRuntime(); err != nil {
		t.Skip(err)
	}
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<!doctype html><title>test</title>`)
	}))
	defer app.Close()
	profile, err := os.MkdirTemp("", "mg-webview2-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(profile)
	var logs syncBuffer
	w, err := OpenWindow(WindowOptions{URL: app.URL + "/", Profile: profile, Log: slog.New(slog.NewTextHandler(&logs, nil))})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		w.Close()
		<-w.Done()
	}()
	errs := make(chan error, 1)
	w.post(func() {
		errs <- w.showNotification("Download finished", "Aurora XL Base downloaded to checkpoints / SDXL.")
	})
	if err := <-errs; err != nil {
		t.Fatalf("%v\n%s", err, logs.String())
	}
	there := make(chan bool, 1)
	w.post(func() {
		w.notified(ninBalloonTimeout)
		there <- w.notifying
	})
	if <-there {
		t.Fatal("the icon stayed after its notification")
	}
}

// The window is dark from the start, as the app is dark only: WebView2's
// preferred colour scheme, so the page's prefers-color-scheme answers it, and
// the caption.
func TestWindowIsDark(t *testing.T) {
	if _, err := findRuntime(); err != nil {
		t.Skip(err)
	}
	reports := make(chan string, 20)
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			fmt.Fprint(w, `<!doctype html><title>test</title><script>
fetch('/report?' + (matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'));
</script>`)
		case "/report":
			reports <- r.URL.RawQuery
		}
	}))
	defer app.Close()
	profile, err := os.MkdirTemp("", "mg-webview2-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(profile)
	var logs syncBuffer
	w, err := OpenWindow(WindowOptions{URL: app.URL + "/#token=abc", Profile: profile,
		Log: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))})
	if err != nil {
		t.Fatalf("%v\n%s", err, logs.String())
	}
	defer func() {
		w.Close()
		<-w.Done()
	}()
	select {
	case r := <-reports:
		if r != "dark" {
			t.Fatalf("the page sees %s", r)
		}
	case <-w.Done():
		t.Fatalf("the window closed: %v\n%s", w.Err(), logs.String())
	case <-time.After(30 * time.Second):
		t.Fatalf("the page never said\n%s", logs.String())
	}
	var scheme, dark int32
	var ok bool
	done := make(chan struct{})
	w.post(func() {
		defer close(done)
		ok = windows.DwmGetWindowAttribute(w.hwnd, windows.DWMWA_USE_IMMERSIVE_DARK_MODE, unsafe.Pointer(&dark), 4) == nil
		if p := w.profile(); p != nil {
			defer p.release()
			ok = ok && p.call(8, uintptr(unsafe.Pointer(&scheme))) == nil // get_PreferredColorScheme
		}
	})
	<-done
	if !ok || dark != 1 || scheme != colorSchemeDark {
		t.Fatalf("caption dark %d, scheme %d (read %v)", dark, scheme, ok)
	}
}

// classIcons are the big and small icons of hwnd's class.
func classIcons(hwnd windows.HWND) (big, small uintptr) {
	get := user32.NewProc("GetClassLongPtrW")
	big, _, _ = get.Call(uintptr(hwnd), ^uintptr(13))   // GCLP_HICON, -14
	small, _, _ = get.Call(uintptr(hwnd), ^uintptr(33)) // GCLP_HICONSM, -34
	return big, small
}

// The window shows the exe's own icon when the exe links the release's
// .syso, and the stock one, still opening, when it links none (#228).
func TestWindowShowsTheExesIcon(t *testing.T) {
	if testing.Short() {
		t.Skip("builds an exe")
	}
	if _, err := findRuntime(); err != nil {
		t.Skip(err)
	}
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<!doctype html><title>test</title>`)
	}))
	defer app.Close()
	open := func() (big, small uintptr) {
		t.Helper()
		profile, err := os.MkdirTemp("", "mg-webview2-")
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(profile)
		w, err := OpenWindow(WindowOptions{URL: app.URL + "/", Profile: profile})
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			w.Close()
			<-w.Done()
		}()
		return classIcons(w.hwnd)
	}
	stock, _, _ := procLoadIconW.Call(0, idiApplication)

	// The test binary links no .syso.
	if big, small := open(); big != stock || small != stock {
		t.Fatalf("without an icon in the exe the class has %#x and %#x, not the stock icon %#x", big, small, stock)
	}

	// An exe that links the one the release makes.
	dir := t.TempDir()
	for name, body := range map[string]string{
		"go.mod":  "module example.com/withicon\n\ngo 1.27\n",
		"main.go": "package main\n\nfunc main() {}\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	syso := exec.Command("go", "run", "../../cmd/release", "syso", "-version", "v0.0.1", "-o", filepath.Join(dir, "rsrc_windows_amd64.syso"))
	if b, err := syso.CombinedOutput(); err != nil {
		t.Fatalf("making the .syso: %v\n%s", err, b)
	}
	exe := filepath.Join(dir, "withicon.exe")
	build := exec.Command("go", "build", "-o", exe, ".")
	build.Dir = dir
	build.Env = append(os.Environ(), "GOOS=windows", "GOARCH=amd64", "CGO_ENABLED=0", "GOWORK=off", "GOFLAGS=")
	if b, err := build.CombinedOutput(); err != nil {
		t.Fatalf("linking the .syso: %v\n%s", err, b)
	}
	// Its resources only: nothing of it runs.
	module, err := windows.LoadLibraryEx(exe, 0, windows.LOAD_LIBRARY_AS_DATAFILE|windows.LOAD_LIBRARY_AS_IMAGE_RESOURCE)
	if err != nil {
		t.Fatal(err)
	}
	iconModule = module
	defer func() {
		iconModule = 0
		windows.FreeLibrary(module)
	}()
	big, small := open()
	if big == 0 || big == stock || small == 0 || small == stock {
		t.Fatalf("the class has %#x and %#x: the stock icon is %#x", big, small, stock)
	}
	// One handle for both would mean the small size wasn't asked for.
	if big == small {
		t.Fatalf("one icon, %#x, for both sizes", big)
	}
}
