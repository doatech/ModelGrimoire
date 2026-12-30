package web

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// A headless browser driven over the DevTools protocol, for smoke tests that
// need what a person does: real key presses, so Tab, Space and Enter do what
// they do, and the page's console. The protocol runs over a WebSocket, which
// the standard library lacks; the few lines of it needed here are below.

// page is one browser tab.
type page struct {
	t      *testing.T
	conn   net.Conn
	r      *bufio.Reader
	wmu    sync.Mutex
	mu     sync.Mutex
	nextID int
	calls  map[int]chan cdpReply
	errs   []string                         // console errors and uncaught exceptions
	listen map[string]func(json.RawMessage) // other events, by method
}

type cdpReply struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// openBrowser starts a headless browser and returns its first tab, or skips
// the test where there is no browser (and fails in CI). Every test that
// drives one is left out of `go test -short` (conventions.md, "Tests").
func openBrowser(t *testing.T) *page {
	t.Helper()
	if testing.Short() {
		t.Skip("drives a browser")
	}
	bin := browser()
	if bin == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no Chrome or Edge found; CI must run the UI tests")
		}
		t.Skip("no Chrome or Edge found; set CHROME_BIN to run the UI tests")
	}
	profile := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, bin,
		"--headless=new", "--disable-gpu", "--no-sandbox", "--no-first-run", "--no-default-browser-check",
		"--remote-debugging-port=0", "--window-size=1360,860", "--user-data-dir="+profile, "about:blank")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	// On Windows the browser's own processes outlive it holding its stderr,
	// so Wait would wait for them: the Budgets run hung on it for 90 minutes.
	cmd.WaitDelay = 10 * time.Second
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() {
		cmd.Wait()
		close(exited)
	}()
	t.Cleanup(func() {
		cancel()
		<-exited
	})

	// The browser writes its port to the profile once it listens, and lists
	// its first tab a moment later, so both are polled. A shared CI runner
	// under the race detector can take a while to start it.
	var port, ws string
	var targets []struct{ Type, WebSocketDebuggerURL string }
	for deadline := time.Now().Add(time.Minute); ws == ""; {
		if port == "" {
			if b, err := os.ReadFile(filepath.Join(profile, "DevToolsActivePort")); err == nil {
				port, _, _ = strings.Cut(string(b), "\n")
			}
		}
		if port != "" {
			targets = nil
			resp, err := http.Get("http://127.0.0.1:" + port + "/json/list")
			if err == nil {
				err = json.NewDecoder(resp.Body).Decode(&targets)
				resp.Body.Close()
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, tg := range targets {
				if tg.Type == "page" {
					ws = tg.WebSocketDebuggerURL
				}
			}
			if ws != "" {
				break
			}
		}
		select {
		case <-exited:
			t.Fatalf("%s exited at start\n%s", bin, stderr.String())
		case <-time.After(20 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			cancel()
			<-exited // stderr is written until the browser has gone
			if port == "" {
				t.Fatalf("%s didn't open its debugging port\n%s", bin, stderr.String())
			}
			t.Fatalf("no page among %+v\n%s", targets, stderr.String())
		}
	}
	p := &page{t: t, calls: map[int]chan cdpReply{}, listen: map[string]func(json.RawMessage){}}
	if err := p.dial(ws); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.conn.Close() })
	go p.read()
	for _, domain := range []string{"Runtime", "Log", "Page"} {
		p.call(domain+".enable", nil)
	}
	return p
}

// dial opens the WebSocket (RFC 6455) at url, ws://host/path.
func (p *page) dial(url string) error {
	hostPath := strings.TrimPrefix(url, "ws://")
	host, path, _ := strings.Cut(hostPath, "/")
	conn, err := net.Dial("tcp", host)
	if err != nil {
		return err
	}
	key := make([]byte, 16)
	rand.Read(key)
	fmt.Fprintf(conn, "GET /%s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"+
		"Sec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n", path, host, base64.StdEncoding.EncodeToString(key))
	r := bufio.NewReader(conn)
	resp, err := http.ReadResponse(r, nil)
	if err != nil {
		conn.Close()
		return err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		conn.Close()
		return fmt.Errorf("websocket: %s", resp.Status)
	}
	p.conn, p.r = conn, r
	return nil
}

// send writes one masked text frame, as a client must.
func (p *page) send(msg []byte) error {
	p.wmu.Lock()
	defer p.wmu.Unlock()
	head := []byte{0x81}
	switch n := len(msg); {
	case n < 126:
		head = append(head, 0x80|byte(n))
	case n < 1<<16:
		head = append(head, 0x80|126, byte(n>>8), byte(n))
	default:
		head = append(head, 0x80|127)
		head = binary.BigEndian.AppendUint64(head, uint64(n))
	}
	mask := make([]byte, 4)
	rand.Read(mask)
	masked := make([]byte, len(msg))
	for i, b := range msg {
		masked[i] = b ^ mask[i%4]
	}
	_, err := p.conn.Write(append(append(head, mask...), masked...))
	return err
}

// frame reads one message, joining fragments and answering pings.
func (p *page) frame() ([]byte, error) {
	var msg []byte
	for {
		var h [2]byte
		if _, err := io.ReadFull(p.r, h[:]); err != nil {
			return nil, err
		}
		n := uint64(h[1] & 0x7f)
		switch n {
		case 126:
			var b [2]byte
			if _, err := io.ReadFull(p.r, b[:]); err != nil {
				return nil, err
			}
			n = uint64(binary.BigEndian.Uint16(b[:]))
		case 127:
			var b [8]byte
			if _, err := io.ReadFull(p.r, b[:]); err != nil {
				return nil, err
			}
			n = binary.BigEndian.Uint64(b[:])
		}
		payload := make([]byte, n)
		if _, err := io.ReadFull(p.r, payload); err != nil {
			return nil, err
		}
		switch op := h[0] & 0x0f; op {
		case 0x8:
			return nil, io.EOF
		case 0x9, 0xa: // ping, pong: the browser doesn't send them unasked
			continue
		default:
			msg = append(msg, payload...)
		}
		if h[0]&0x80 != 0 {
			return msg, nil
		}
	}
}

func (p *page) read() {
	for {
		b, err := p.frame()
		if err != nil {
			p.mu.Lock()
			for id, ch := range p.calls {
				close(ch)
				delete(p.calls, id)
			}
			p.mu.Unlock()
			return
		}
		var m struct {
			ID     int             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			cdpReply
		}
		if json.Unmarshal(b, &m) != nil {
			continue
		}
		if m.ID != 0 {
			p.mu.Lock()
			ch := p.calls[m.ID]
			delete(p.calls, m.ID)
			p.mu.Unlock()
			if ch != nil {
				ch <- m.cdpReply
			}
			continue
		}
		p.mu.Lock()
		if e := consoleError(m.Method, m.Params); e != "" {
			p.errs = append(p.errs, e)
		}
		fn := p.listen[m.Method]
		p.mu.Unlock()
		if fn != nil {
			fn(m.Params)
		}
	}
}

// consoleError describes an event that puts an error in the console, or "".
func consoleError(method string, params json.RawMessage) string {
	switch method {
	case "Runtime.exceptionThrown":
		var e struct {
			ExceptionDetails struct {
				Text      string
				Exception struct{ Description string }
			}
		}
		json.Unmarshal(params, &e)
		return "exception: " + e.ExceptionDetails.Text + " " + e.ExceptionDetails.Exception.Description
	case "Runtime.consoleAPICalled":
		var e struct {
			Type string
			Args []struct {
				Value       any
				Description string
			}
		}
		json.Unmarshal(params, &e)
		if e.Type != "error" && e.Type != "warning" && e.Type != "assert" {
			return ""
		}
		var parts []string
		for _, a := range e.Args {
			parts = append(parts, fmt.Sprint(a.Value, a.Description))
		}
		return "console." + e.Type + ": " + strings.Join(parts, " ")
	case "Log.entryAdded":
		var e struct {
			Entry struct{ Level, Source, Text, URL string }
		}
		json.Unmarshal(params, &e)
		if e.Entry.Level != "error" && e.Entry.Level != "warning" {
			return ""
		}
		return fmt.Sprintf("%s %s: %s %s", e.Entry.Source, e.Entry.Level, e.Entry.Text, e.Entry.URL)
	}
	return ""
}

// call runs a protocol method and returns its result.
func (p *page) call(method string, params any) json.RawMessage {
	p.t.Helper()
	return p.callWithin(method, params, 20*time.Second)
}

// callWithin is call with a limit of d on the answer.
func (p *page) callWithin(method string, params any, d time.Duration) json.RawMessage {
	p.t.Helper()
	p.mu.Lock()
	p.nextID++
	id := p.nextID
	ch := make(chan cdpReply, 1)
	p.calls[id] = ch
	p.mu.Unlock()
	msg, _ := json.Marshal(map[string]any{"id": id, "method": method, "params": params})
	if err := p.send(msg); err != nil {
		p.t.Fatalf("%s: %v", method, err)
	}
	select {
	case r, ok := <-ch:
		if !ok {
			p.t.Fatalf("%s: the browser went away", method)
		}
		if r.Error != nil {
			p.t.Fatalf("%s: %s", method, r.Error.Message)
		}
		return r.Result
	case <-time.After(d):
		p.t.Fatalf("%s: no answer in %v", method, d)
	}
	return nil
}

// eval runs a JavaScript expression in the page, waits for it if it is a
// promise, and decodes its value into out (when out isn't nil).
func (p *page) eval(expr string, out any) {
	p.t.Helper()
	p.evalWithin(expr, out, 20*time.Second)
}

// evalWithin is eval with a limit of d on the answer.
func (p *page) evalWithin(expr string, out any, d time.Duration) {
	p.t.Helper()
	res := p.callWithin("Runtime.evaluate", map[string]any{"expression": expr, "returnByValue": true, "awaitPromise": true}, d)
	var r struct {
		Result           struct{ Value json.RawMessage }
		ExceptionDetails *struct {
			Text      string
			Exception struct{ Description string }
		}
	}
	if err := json.Unmarshal(res, &r); err != nil {
		p.t.Fatal(err)
	}
	if r.ExceptionDetails != nil {
		p.t.Fatalf("%s\n%s %s", expr, r.ExceptionDetails.Text, r.ExceptionDetails.Exception.Description)
	}
	if out != nil {
		if err := json.Unmarshal(r.Result.Value, out); err != nil {
			p.t.Fatalf("%s: %v (%s)", expr, err, r.Result.Value)
		}
	}
}

// waitFor waits until the expression is true in the page, for up to 5 s.
func (p *page) waitFor(expr string) {
	p.t.Helper()
	p.waitWithin(expr, 5*time.Second)
}

// waitWithin waits until the expression is true in the page, for up to d:
// longer than waitFor for what waits on the network, as a link's lookup does.
func (p *page) waitWithin(expr string, d time.Duration) {
	p.t.Helper()
	d *= slowdown
	var ok bool
	// The page's own wait ends first; the protocol's limit is only for a
	// page that no longer answers, so a wait longer than call's 20 s holds.
	p.evalWithin(`new Promise((resolve) => {
		const until = performance.now() + `+strconv.FormatInt(d.Milliseconds(), 10)+`;
		const tick = () => {
			let v = false;
			try { v = Boolean(`+expr+`); } catch {}
			if (v || performance.now() > until) resolve(v);
			else setTimeout(tick, 10);
		};
		tick();
	})`, &ok, d+10*time.Second)
	if !ok {
		p.t.Fatalf("timed out waiting for %s", expr)
	}
}

// navigateWait is how long a navigation has for its answer, and then for its
// load.
const navigateWait = time.Minute

// navigate goes to url and waits for its document to load: until then a
// test's next look at the page may land in the document being left, whose
// event stream has just been cut. A change of the fragment alone loads no
// document (Page.navigate answers no loaderId), so it doesn't wait.
//
// The answer and the load each have a minute, as the browser's start has: a
// test's first navigation starts the page's renderer, and on a busy runner
// that took over the 20 s other calls have (#121).
func (p *page) navigate(url string) {
	p.t.Helper()
	loaded := make(chan struct{}, 1)
	p.mu.Lock()
	p.listen["Page.loadEventFired"] = func(json.RawMessage) {
		select {
		case loaded <- struct{}{}:
		default:
		}
	}
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.listen, "Page.loadEventFired")
		p.mu.Unlock()
	}()
	var r struct {
		LoaderID  string `json:"loaderId"`
		ErrorText string `json:"errorText"`
	}
	json.Unmarshal(p.callWithin("Page.navigate", map[string]any{"url": url}, navigateWait), &r)
	if r.ErrorText != "" {
		p.t.Fatalf("navigating to %s: %s", url, r.ErrorText)
	}
	if r.LoaderID == "" {
		return
	}
	select {
	case <-loaded:
	case <-time.After(navigateWait):
		p.t.Fatalf("%s didn't load", url)
	}
}

// heapHolds says whether the page's JavaScript heap still holds s, after a
// garbage collection: a token typed once must not stay (security.md).
func (p *page) heapHolds(s string) bool {
	p.t.Helper()
	var snap strings.Builder
	p.mu.Lock()
	p.listen["HeapProfiler.addHeapSnapshotChunk"] = func(params json.RawMessage) {
		var c struct{ Chunk string }
		json.Unmarshal(params, &c)
		snap.WriteString(c.Chunk) // only this goroutine writes, before the reply below
	}
	p.mu.Unlock()
	p.call("HeapProfiler.enable", nil)
	p.call("HeapProfiler.collectGarbage", nil)
	p.call("HeapProfiler.takeHeapSnapshot", map[string]any{"reportProgress": false})
	p.mu.Lock()
	delete(p.listen, "HeapProfiler.addHeapSnapshotChunk")
	p.mu.Unlock()
	return strings.Contains(snap.String(), s)
}

func (p *page) consoleErrors() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.errs...)
}

// keyInfo is what the protocol needs to press a key as a keyboard would.
type keyInfo struct {
	key, code, text string
	vk              int
}

var namedKeys = map[string]keyInfo{
	"Tab":       {"Tab", "Tab", "", 9},
	"Enter":     {"Enter", "Enter", "\r", 13},
	"Esc":       {"Escape", "Escape", "", 27},
	"Space":     {" ", "Space", " ", 32},
	"Backspace": {"Backspace", "Backspace", "", 8},
	"Del":       {"Delete", "Delete", "", 46},
	"Up":        {"ArrowUp", "ArrowUp", "", 38},
	"Down":      {"ArrowDown", "ArrowDown", "", 40},
	"Left":      {"ArrowLeft", "ArrowLeft", "", 37},
	"Right":     {"ArrowRight", "ArrowRight", "", 39},
	"Home":      {"Home", "Home", "", 36},
	"End":       {"End", "End", "", 35},
	"F1":        {"F1", "F1", "", 112},
	"F2":        {"F2", "F2", "", 113},
	"F10":       {"F10", "F10", "", 121},
	"Menu":      {"ContextMenu", "ContextMenu", "", 93},
	"?":         {"?", "Slash", "?", 191},
	">":         {">", "Period", ">", 190},
}

// press presses a key as the app names it ("Ctrl+K", "Shift+Tab", "Enter",
// "j") and lets it go.
func (p *page) press(combo string) {
	p.t.Helper()
	parts := strings.Split(combo, "+")
	name := parts[len(parts)-1]
	mods := 0
	for _, m := range parts[:len(parts)-1] {
		mods |= map[string]int{"Alt": 1, "Ctrl": 2, "Shift": 8}[m]
	}
	k, ok := namedKeys[name]
	if !ok {
		switch c := name[0]; {
		case len(name) == 1 && c >= '0' && c <= '9':
			k = keyInfo{name, "Digit" + name, name, int(c)}
		case len(name) == 1 && strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ", rune(c)):
			lower := strings.ToLower(name)
			if mods&8 != 0 {
				name = strings.ToUpper(name)
			} else {
				name = lower
			}
			k = keyInfo{name, "Key" + strings.ToUpper(lower), name, int(strings.ToUpper(lower)[0])}
		default:
			p.t.Fatalf("press: no key %q", combo)
		}
	}
	if (k.key == "?" || k.key == ">") && mods == 0 {
		mods = 8 // both are typed with Shift
	}
	text := k.text
	if mods&(1|2) != 0 {
		text = "" // a shortcut types nothing
	}
	down := map[string]any{"type": "rawKeyDown", "key": k.key, "code": k.code, "windowsVirtualKeyCode": k.vk, "modifiers": mods}
	if text != "" {
		down["type"] = "keyDown"
		down["text"] = text
	}
	p.call("Input.dispatchKeyEvent", down)
	p.call("Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": k.key, "code": k.code, "windowsVirtualKeyCode": k.vk, "modifiers": mods})
}

// middle is the middle of what the CSS selector finds, in the window.
func (p *page) middle(selector string) (x, y float64) {
	p.t.Helper()
	p.waitFor(`document.querySelector(` + jsString(selector) + `)`)
	var at struct{ X, Y float64 }
	p.eval(`(() => { const r = document.querySelector(`+jsString(selector)+`).getBoundingClientRect(); return { x: r.left + r.width / 2, y: r.top + r.height / 2 }; })()`, &at)
	return at.X, at.Y
}

// rightClick clicks the middle of what the CSS selector finds with the right
// button, as a person opening its menu does.
func (p *page) rightClick(selector string) {
	p.t.Helper()
	x, y := p.middle(selector)
	for _, typ := range []string{"mousePressed", "mouseReleased"} {
		p.call("Input.dispatchMouseEvent", map[string]any{"type": typ, "x": x, "y": y, "button": "right", "buttons": 2, "clickCount": 1})
	}
}

// drag drags what the selector from finds over what to finds, as a mouse
// does: pressed, moved until the browser starts the drag, then over the
// target. over looks at the target while the drag is there, and answers
// whether to drop; else the drag is let go, as Esc does.
func (p *page) drag(from, to string, over func() bool) {
	p.t.Helper()
	started := make(chan json.RawMessage, 1)
	p.mu.Lock()
	p.listen["Input.dragIntercepted"] = func(params json.RawMessage) {
		select {
		case started <- params:
		default:
		}
	}
	p.mu.Unlock()
	p.call("Input.setInterceptDrags", map[string]any{"enabled": true})
	defer p.call("Input.setInterceptDrags", map[string]any{"enabled": false})
	fx, fy := p.middle(from)
	tx, ty := p.middle(to)
	mouse := func(typ string, x, y float64, buttons int) {
		p.call("Input.dispatchMouseEvent", map[string]any{"type": typ, "x": x, "y": y, "button": "left", "buttons": buttons, "clickCount": 1})
	}
	mouse("mousePressed", fx, fy, 1)
	var data struct{ Data json.RawMessage }
	for step := 1; data.Data == nil; step++ {
		if step > 20 {
			p.t.Fatalf("dragging %s didn't start a drag", from)
		}
		mouse("mouseMoved", fx+float64(step*4), fy+float64(step*2), 1)
		select {
		case params := <-started:
			json.Unmarshal(params, &data)
		case <-time.After(100 * time.Millisecond):
		}
	}
	for _, typ := range []string{"dragEnter", "dragOver"} {
		p.call("Input.dispatchDragEvent", map[string]any{"type": typ, "x": tx, "y": ty, "data": data.Data})
	}
	if over() {
		p.call("Input.dispatchDragEvent", map[string]any{"type": "drop", "x": tx, "y": ty, "data": data.Data})
	} else {
		p.call("Input.dispatchDragEvent", map[string]any{"type": "dragCancel", "x": tx, "y": ty, "data": data.Data})
	}
	mouse("mouseReleased", tx, ty, 0)
}

// typeText types text into whatever has focus.
func (p *page) typeText(s string) {
	p.t.Helper()
	p.call("Input.insertText", map[string]any{"text": s})
}

// tabTo presses Tab (or Shift+Tab) until the focused element matches the CSS
// selector, at most 80 times, as a person reaching a control would.
func (p *page) tabTo(selector string, back bool) {
	p.t.Helper()
	key := "Tab"
	if back {
		key = "Shift+Tab"
	}
	sel, _ := json.Marshal(selector)
	for range 80 {
		var at bool
		p.eval(`document.activeElement?.matches(`+string(sel)+`) ?? false`, &at)
		if at {
			return
		}
		p.press(key)
	}
	var where string
	p.eval(`document.activeElement?.outerHTML.slice(0, 120) ?? ''`, &where)
	p.t.Fatalf("Tab didn't reach %s; focus is on %s", selector, where)
}

// focused describes the focused element: its tag, id and accessible label.
func (p *page) focused() string {
	p.t.Helper()
	var s string
	p.eval(`(() => { const e = document.activeElement; return e ? [e.tagName.toLowerCase(), e.id, e.getAttribute('aria-label') ?? e.textContent.trim().slice(0, 40)].join(' ') : '' })()`, &s)
	return s
}

func jsString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
