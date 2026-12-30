package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"testing/synctest"
	"time"

	"github.com/doatech/modelgrimoire/internal/comfy"
	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/export"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/logging"
	"github.com/doatech/modelgrimoire/internal/polite"
	"github.com/doatech/modelgrimoire/internal/queue"
	"github.com/doatech/modelgrimoire/internal/secrets"
	"github.com/doatech/modelgrimoire/internal/settings"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/store"
	"github.com/doatech/modelgrimoire/internal/tend"
	"github.com/doatech/modelgrimoire/internal/workflow"
)

const (
	testPort  = 7788
	testHost  = "127.0.0.1:7788"
	testToken = "test-token-0123456789"
)

var testUI = fstest.MapFS{
	"index.html":     {Data: []byte("<!doctype html><title>ui</title>")},
	"test.html":      {Data: []byte("tests")},
	"gallery.html":   {Data: []byte("gallery")},
	"js/test/run.js": {Data: []byte("// tests")},
	"css/tokens.css": {Data: []byte(":root{}")},
}

type fixture struct {
	srv      *Server
	h        http.Handler
	hub      *events.Hub
	opened   []string
	revealed []string
	secrets  *secrets.Store
	jobs     *jobs.Runner
	chooser  *fakeChooser
	places   comfy.Places // where finding installs looks
	state    *memState
	library  *library.Library
	queue    *queue.Queue
	tend     *tend.Tend
	export   *export.Service
	db       *store.Store
	resolver swapResolver // what the queue resolves links with; tests point it at a test server
}

// swapResolver is a queue.Resolver a test sets after the fixture is made.
type swapResolver struct{ queue.Resolver }

// use points the fixture's queue at services, fetching with client.
func (f *fixture) use(r *source.Registry, client httpx.Doer) {
	f.resolver.Resolver = queue.Services(r, client)
}

// newFixture is the server over an empty data folder. Tend asks services,
// the services' test servers, for updates and to identify files; with none
// it asks no one.
func newFixture(t *testing.T, services ...source.Service) *fixture {
	t.Helper()
	dir := t.TempDir()
	log := slog.New(slog.DiscardHandler)
	set, _, err := settings.Load(filepath.Join(dir, "settings.json"), log)
	if err != nil {
		t.Fatal(err)
	}
	sec, _, err := secrets.Open(filepath.Join(dir, "secrets.dat"), map[string]string{"huggingface": "MG_SERVER_TEST_NO_HF", "civitai": "MG_SERVER_TEST_NO_CIVITAI"})
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.Context(), filepath.Join(dir, "grimoire.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{hub: events.New("run1"), secrets: sec, chooser: &fakeChooser{}, state: &memState{m: map[string][]byte{}}}
	f.jobs, err = jobs.New(t.Context(), db, f.hub, log)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ran := make(chan struct{})
	go func() {
		f.jobs.Run(ctx)
		close(ran)
	}()
	t.Cleanup(func() {
		cancel()
		<-ran
		db.Close()
	})
	f.db = db
	f.library = library.New(db, f.hub, log, library.Options{Jobs: f.jobs, Cache: filepath.Join(dir, "cache"),
		Scanned: func(ctx context.Context, s library.Scanned) { f.tend.Scanned(ctx, s) }})
	// The queue isn't run: its actions work on the table, and nothing starts.
	f.queue = queue.New(db, f.hub, queue.Options{Settings: set.Get, Library: f.library, Log: log, Resolver: &f.resolver})
	f.tend = tend.New(db, f.hub, tend.Options{Library: f.library, Queue: f.queue, Jobs: f.jobs, Sources: source.New(services...), Log: log})
	f.export = export.New(db, export.Options{Library: f.library, Queue: f.queue, Jobs: f.jobs, App: "1.2.3", Log: log})
	finder := comfy.New(func() comfy.Places { return f.places }, log)
	f.srv = New(Options{
		Port: testPort, Token: testToken, UI: testUI,
		Info:   AppInfo{Version: "1.2.3", Run: "run1", Platform: "test", DataFolder: filepath.Join(dir, "data")},
		Events: f.hub, Settings: set, Secrets: sec, Jobs: f.jobs, LogRing: logging.NewRing(10), Log: log,
		Library: f.library, Queue: f.queue, Tend: f.tend, Export: f.export, Chooser: f.chooser, State: f.state, Pacer: polite.New(f.hub.Publish),
		Sources: source.New(services...),
		Comfy:   finder, Workflows: workflow.New(f.library, finder, nil),
		OnOpen:  func(link string) error { f.opened = append(f.opened, link); return nil },
		OpenURL: func(u string) error { f.opened = append(f.opened, u); return nil },
		Reveal:  func(p string) error { f.revealed = append(f.revealed, p); return nil },
	})
	f.h = f.srv.Handler()
	return f
}

type req struct {
	method, path, body string
	host, origin, site string
	token              *string
	contentType        string
	ctx                context.Context
}

func (f *fixture) do(t *testing.T, q req) *httptest.ResponseRecorder {
	t.Helper()
	if q.method == "" {
		q.method = "GET"
	}
	var body io.Reader
	if q.body != "" {
		body = strings.NewReader(q.body)
	}
	r := httptest.NewRequest(q.method, q.path, body)
	if q.ctx != nil {
		r = r.WithContext(q.ctx)
	}
	r.Host = testHost
	if q.host != "" {
		r.Host = q.host
	}
	if q.origin != "" {
		r.Header.Set("Origin", q.origin)
	}
	if q.site != "" {
		r.Header.Set("Sec-Fetch-Site", q.site)
	}
	tok := testToken
	if q.token != nil {
		tok = *q.token
	}
	if tok != "" {
		r.Header.Set("X-Grimoire-Token", tok)
	}
	if q.body != "" {
		ct := "application/json"
		if q.contentType != "" {
			ct = q.contentType
		}
		r.Header.Set("Content-Type", ct)
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	return w
}

func ptr(s string) *string { return &s }

func errorCode(t *testing.T, w *httptest.ResponseRecorder) (code, field string) {
	t.Helper()
	var b struct {
		Error struct{ Code, Field string }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatalf("error body %q: %v", w.Body.String(), err)
	}
	return b.Error.Code, b.Error.Field
}

func TestHostMustBeThisServer(t *testing.T) {
	f := newFixture(t)
	for _, host := range []string{"127.0.0.1:7788", "localhost:7788"} {
		if w := f.do(t, req{path: "/api/app", host: host}); w.Code != http.StatusOK {
			t.Errorf("Host %s: %d", host, w.Code)
		}
	}
	// DNS rebinding sends the attacker's own name.
	for _, host := range []string{"evil.example:7788", "127.0.0.1:9999", "127.0.0.1", "[::1]:7788"} {
		if w := f.do(t, req{path: "/api/app", host: host}); w.Code != http.StatusMisdirectedRequest {
			t.Errorf("Host %q: %d, want 421", host, w.Code)
		}
	}
}

func TestCrossSiteRequestsAreRefused(t *testing.T) {
	f := newFixture(t)
	for _, o := range []string{"https://evil.example", "null", "http://127.0.0.1:9999"} {
		if w := f.do(t, req{path: "/api/app", origin: o}); w.Code != http.StatusForbidden {
			t.Errorf("Origin %q: %d, want 403", o, w.Code)
		}
	}
	if w := f.do(t, req{path: "/api/app", site: "cross-site"}); w.Code != http.StatusForbidden {
		t.Errorf("Sec-Fetch-Site cross-site: %d", w.Code)
	}
	if w := f.do(t, req{path: "/api/app", origin: "http://127.0.0.1:7788", site: "same-origin"}); w.Code != http.StatusOK {
		t.Errorf("own origin: %d", w.Code)
	}
}

func TestEveryAPIRequestNeedsTheToken(t *testing.T) {
	f := newFixture(t)
	for _, tok := range []string{"", "wrong", testToken + "x"} {
		for _, path := range []string{"/api/app", "/api/settings", "/api/events", "/api/nope"} {
			w := f.do(t, req{path: path, token: ptr(tok)})
			if w.Code != http.StatusUnauthorized {
				t.Errorf("%s with token %q: %d, want 401", path, tok, w.Code)
			}
		}
	}
	w := f.do(t, req{path: "/api/app"})
	var info AppInfo
	if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil || info.Version != "1.2.3" {
		t.Fatalf("app info %q", w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Grimoire-Seq") == "" {
		t.Fatalf("headers %v", w.Header())
	}
}

func TestUIIsServedWithoutTokenAndWithHeaders(t *testing.T) {
	f := newFixture(t)
	w := f.do(t, req{path: "/", token: ptr("")})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "<title>ui</title>") {
		t.Fatalf("index: %d %q", w.Code, w.Body.String())
	}
	csp := w.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "script-src 'self'") {
		t.Fatalf("CSP = %q", csp)
	}
	if w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("headers %v", w.Header())
	}
	for _, p := range []string{"/test.html", "/gallery.html", "/js/test/run.js"} {
		if w := f.do(t, req{path: p, token: ptr("")}); w.Code != http.StatusNotFound {
			t.Errorf("%s served without -dev: %d", p, w.Code)
		}
	}
	f.srv.opts.Info.Dev = true
	for _, p := range []string{"/test.html", "/gallery.html", "/js/test/run.js"} {
		if w := f.do(t, req{path: p, token: ptr("")}); w.Code != http.StatusOK {
			t.Errorf("%s not served with -dev: %d", p, w.Code)
		}
	}
}

// The UI's files carry an ETag, so a load is answered 304 for each file it
// has rather than sent all of them again (review ui-css#2).
func TestUIFilesAreRevalidated(t *testing.T) {
	f := newFixture(t)
	for _, p := range []string{"/", "/css/tokens.css"} {
		w := f.do(t, req{path: p, token: ptr("")})
		tag := w.Header().Get("ETag")
		if w.Code != http.StatusOK || tag == "" || w.Header().Get("Cache-Control") != "no-cache" {
			t.Fatalf("%s: %d, headers %v", p, w.Code, w.Header())
		}
		r := httptest.NewRequest("GET", p, nil)
		r.Host = testHost
		r.Header.Set("If-None-Match", tag)
		again := httptest.NewRecorder()
		f.h.ServeHTTP(again, r)
		if again.Code != http.StatusNotModified || again.Body.Len() != 0 {
			t.Errorf("%s again: %d, %d bytes", p, again.Code, again.Body.Len())
		}
		r.Header.Set("If-None-Match", `"0000000000000000"`)
		changed := httptest.NewRecorder()
		f.h.ServeHTTP(changed, r)
		if changed.Code != http.StatusOK || changed.Body.String() != w.Body.String() {
			t.Errorf("%s with another tag: %d", p, changed.Code)
		}
	}
}

func TestUnknownAPIRouteIsJSON404(t *testing.T) {
	f := newFixture(t)
	w := f.do(t, req{path: "/api/nope"})
	if code, _ := errorCode(t, w); w.Code != http.StatusNotFound || code != "not_found" {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestPutSettings(t *testing.T) {
	f := newFixture(t)
	cur := f.do(t, req{path: "/api/settings"}).Body.String()

	if w := f.do(t, req{method: "PUT", path: "/api/settings", body: cur, contentType: "text/plain"}); w.Code != http.StatusUnsupportedMediaType {
		t.Errorf("text/plain: %d", w.Code)
	}
	if w := f.do(t, req{method: "PUT", path: "/api/settings", body: `{"surprise": 1}`}); w.Code != http.StatusBadRequest {
		t.Errorf("unknown field: %d", w.Code)
	}
	if w := f.do(t, req{method: "PUT", path: "/api/settings", body: cur + cur}); w.Code != http.StatusBadRequest {
		t.Errorf("two values: %d", w.Code)
	}
	big := `{"pictures": {"workflowsFolder": "` + strings.Repeat("x", defaultBody) + `"}}`
	if w := f.do(t, req{method: "PUT", path: "/api/settings", body: big}); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("too large: %d", w.Code)
	}

	bad := strings.Replace(cur, `"connections":16`, `"connections":99`, 1)
	w := f.do(t, req{method: "PUT", path: "/api/settings", body: bad})
	if code, field := errorCode(t, w); w.Code != http.StatusBadRequest || code != "invalid" || field != "downloads.connections" {
		t.Fatalf("invalid: %d %s", w.Code, w.Body.String())
	}

	good := strings.Replace(cur, `"connections":16`, `"connections":8`, 1)
	w = f.do(t, req{method: "PUT", path: "/api/settings", body: good})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"connections":8`) || !strings.Contains(w.Body.String(), `"revision":2`) {
		t.Fatalf("valid: %d %s", w.Code, w.Body.String())
	}

	// cur was read at revision 1; saving it again would undo the change above.
	w = f.do(t, req{method: "PUT", path: "/api/settings", body: cur})
	if code, _ := errorCode(t, w); w.Code != http.StatusConflict || code != "stale" {
		t.Fatalf("stale: %d %s", w.Code, w.Body.String())
	}
}

func TestAccountsNeverReturnTheToken(t *testing.T) {
	f := newFixture(t)
	w := f.do(t, req{method: "PUT", path: "/api/accounts/civitai", body: `{"token": "supersecret-token-123"}`})
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "supersecret") {
		t.Fatalf("put: %d %s", w.Code, w.Body.String())
	}
	w = f.do(t, req{path: "/api/accounts"})
	if !strings.Contains(w.Body.String(), `"civitai":{"set":true,"source":"saved","last4":"-123"}`) || strings.Contains(w.Body.String(), "supersecret") || strings.Contains(w.Body.String(), "token-123") {
		t.Fatalf("get: %s", w.Body.String())
	}
	if w := f.do(t, req{method: "DELETE", path: "/api/accounts/civitai"}); w.Code != http.StatusOK {
		t.Fatalf("delete: %d", w.Code)
	}
	if f.secrets.Status("civitai").Set {
		t.Fatal("token still set")
	}
	if w := f.do(t, req{method: "PUT", path: "/api/accounts/other", body: `{"token": "x"}`}); w.Code != http.StatusNotFound {
		t.Fatalf("unknown service: %d", w.Code)
	}
}

func TestATokenFromTheEnvironmentIsNotChangedHere(t *testing.T) {
	t.Setenv("MG_SERVER_TEST_CIVITAI", "from-the-environment")
	sec, _, err := secrets.Open(filepath.Join(t.TempDir(), "secrets.dat"), map[string]string{"civitai": "MG_SERVER_TEST_CIVITAI"})
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{h: New(Options{Port: testPort, Token: testToken, Secrets: sec, Log: slog.New(slog.DiscardHandler)}).Handler()}
	w := f.do(t, req{path: "/api/accounts"})
	if !strings.Contains(w.Body.String(), `"civitai":{"set":true,"source":"env","env":"MG_SERVER_TEST_CIVITAI","last4":"ment"}`) || strings.Contains(w.Body.String(), "from-the-environment") {
		t.Fatalf("get: %s", w.Body.String())
	}
	// The accounts are the secrets store's names: this one keeps no other.
	if strings.Contains(w.Body.String(), "huggingface") {
		t.Errorf("an account the store doesn't keep: %s", w.Body.String())
	}
	if w := f.do(t, req{method: "PUT", path: "/api/accounts/huggingface", body: `{"token": "x"}`}); w.Code != http.StatusNotFound {
		t.Errorf("a token for a service the store doesn't keep: %d", w.Code)
	}
	for _, q := range []req{
		{method: "PUT", path: "/api/accounts/civitai", body: `{"token": "another"}`},
		{method: "DELETE", path: "/api/accounts/civitai"},
	} {
		w := f.do(t, q)
		if code, _ := errorCode(t, w); w.Code != http.StatusConflict || code != "conflict" {
			t.Errorf("%s: %d %s", q.method, w.Code, w.Body.String())
		}
	}
	if v, _ := sec.Get("civitai"); v != "from-the-environment" {
		t.Errorf("the token is now %q", v)
	}
}

func TestOpenAndOpenExternal(t *testing.T) {
	f := newFixture(t)
	if w := f.do(t, req{method: "POST", path: "/api/app/open", body: `{"link": "modelgrimoire://add?url=x"}`}); w.Code != http.StatusNoContent {
		t.Fatalf("open: %d", w.Code)
	}
	if w := f.do(t, req{method: "POST", path: "/api/app/open-external", body: `{"url": "javascript:alert(1)"}`}); w.Code != http.StatusBadRequest {
		t.Fatalf("javascript: link: %d", w.Code)
	}
	if w := f.do(t, req{method: "POST", path: "/api/app/open-external", body: `{"url": "https://civitai.com/models/1"}`}); w.Code != http.StatusNoContent {
		t.Fatalf("https link: %d", w.Code)
	}
	if len(f.opened) != 2 || f.opened[1] != "https://civitai.com/models/1" {
		t.Fatalf("opened %v", f.opened)
	}
}

func TestTheLaunchLinkIsHandedOnce(t *testing.T) {
	f := newFixture(t)
	opts := f.srv.opts
	opts.Link = "modelgrimoire://add?url=x"
	f.h = New(opts).Handler()
	for _, want := range []string{"modelgrimoire://add?url=x", ""} {
		w := f.do(t, req{method: "POST", path: "/api/app/launch-link", body: `{}`})
		if got := decodeInto[map[string]string](t, w.Body.Bytes())["link"]; w.Code != http.StatusOK || got != want {
			t.Fatalf("%d %q, want %q", w.Code, got, want)
		}
	}
}

// Links handed over while no page listens wait for the next page, once; with
// a page listening, its event carries them and nothing waits.
func TestLinksHandedOverWithNoPageWaitForOne(t *testing.T) {
	f := newFixture(t)
	// Tend listens to the hub for the app's whole life: it is no page.
	tend := f.hub.Subscribe(4)
	defer tend.Close()
	launchLink := func() string {
		w := f.do(t, req{method: "POST", path: "/api/app/launch-link", body: `{}`})
		return decodeInto[map[string]string](t, w.Body.Bytes())["link"]
	}
	for _, link := range []string{"https://civitai.com/models/1", "https://huggingface.co/a/b"} {
		if w := f.do(t, req{method: "POST", path: "/api/app/open", body: `{"link": "` + link + `"}`}); w.Code != http.StatusNoContent {
			t.Fatalf("open: %d", w.Code)
		}
	}
	for _, want := range []string{"https://civitai.com/models/1\nhttps://huggingface.co/a/b", ""} {
		if got := launchLink(); got != want {
			t.Fatalf("%q, want %q", got, want)
		}
	}
	// An assistant proposing again and again: the newest links are kept.
	for i := range maxHeldLinks + 5 {
		f.do(t, req{method: "POST", path: "/api/app/open", body: fmt.Sprintf(`{"link": "https://civitai.com/models/%d"}`, i)})
	}
	if held := strings.Split(launchLink(), "\n"); len(held) != maxHeldLinks || held[0] != "https://civitai.com/models/5" {
		t.Fatalf("held %d links from %q, want the newest %d", len(held), held[0], maxHeldLinks)
	}
	ctx, cancel := context.WithCancel(t.Context())
	streamed := make(chan struct{})
	go func() {
		defer close(streamed)
		f.do(t, req{path: "/api/events", ctx: ctx})
	}()
	for f.srv.pages.Load() == 0 {
		runtime.Gosched()
	}
	f.do(t, req{method: "POST", path: "/api/app/open", body: `{"link": "https://civitai.com/models/2"}`})
	cancel()
	<-streamed
	if got := launchLink(); got != "" {
		t.Fatalf("with a page listening, %q waits too", got)
	}
}

func TestKeepingTheSharedDataFolderEndsTheWarning(t *testing.T) {
	f := newFixture(t)
	f.srv.opts.Info.DataFolderShared = true
	kept := 0
	f.srv.opts.KeepDataFolder = func() error { kept++; return nil }
	shared := func() bool {
		t.Helper()
		var info struct {
			Shared bool `json:"dataFolderShared"`
		}
		if err := json.Unmarshal(f.do(t, req{path: "/api/app"}).Body.Bytes(), &info); err != nil {
			t.Fatal(err)
		}
		return info.Shared
	}
	if !shared() {
		t.Fatal("no warning")
	}
	if w := f.do(t, req{method: "POST", path: "/api/app/keep-data-folder", body: `{}`}); w.Code != http.StatusNoContent {
		t.Fatalf("keep: %d %s", w.Code, w.Body)
	}
	if shared() || kept != 1 {
		t.Fatalf("after keeping: warning %v, saved %d times", shared(), kept)
	}
}

func TestPanicsBecomeInternalErrors(t *testing.T) {
	f := newFixture(t)
	h := f.srv.api(route{pattern: "GET /api/boom", handler: func(http.ResponseWriter, *http.Request) error { panic("boom") }})
	r := httptest.NewRequest("GET", "/api/boom", nil)
	r.Header.Set("X-Grimoire-Token", testToken)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if code, _ := errorCode(t, w); w.Code != http.StatusInternalServerError || code != "internal" {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "boom") {
		t.Fatal("panic value leaked to the client")
	}
}

func TestEventStream(t *testing.T) {
	f := newFixture(t)
	f.hub.Publish("before", 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host = testHost
		f.h.ServeHTTP(w, r)
	}))
	defer srv.Close()
	r, _ := http.NewRequestWithContext(t.Context(), "GET", srv.URL+"/api/events", nil)
	r.Header.Set("X-Grimoire-Token", testToken)
	resp, err := srv.Client().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}
	lines := bufio.NewScanner(resp.Body)
	next := func() string {
		for lines.Scan() {
			if l := lines.Text(); l != "" && !strings.HasPrefix(l, "retry:") {
				return l
			}
		}
		t.Fatal("stream ended")
		return ""
	}
	if got := next(); got != "id: 1" {
		t.Fatalf("hello id line %q", got)
	}
	if got := next(); got != "event: hello" {
		t.Fatalf("got %q", got)
	}
	if got := next(); got != `data: {"run":"run1","seq":1}` {
		t.Fatalf("got %q", got)
	}
	go func() {
		time.Sleep(20 * time.Millisecond)
		f.hub.Publish("settings.changed", map[string]int{"x": 1})
	}()
	if got := next() + "|" + next() + "|" + next(); got != `id: 2|event: settings.changed|data: {"x":1}` {
		t.Fatalf("event = %q", got)
	}
}

func TestListenMovesOnWhenThePortIsTaken(t *testing.T) {
	first, err := Listen(0, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	port := first.Addr().(*net.TCPAddr).Port
	second, err := Listen(port, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if got := second.Addr().(*net.TCPAddr).Port; got == port {
		t.Fatal("got the taken port")
	}
	if host, _, _ := net.SplitHostPort(second.Addr().String()); host != "127.0.0.1" {
		t.Fatalf("listening on %s, want 127.0.0.1", host)
	}
}

// ipv6 is whether this computer has an IPv6 loopback to test on.
func ipv6() bool {
	l, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		return false
	}
	l.Close()
	return true
}

// Both loopback addresses are held, on one port, so nobody else answers at
// localhost: with IPv6, 127.0.0.1 and ::1; without, 127.0.0.1 alone, said in
// the log.
func TestListenHoldsBothLoopbackAddresses(t *testing.T) {
	var said strings.Builder
	l, err := Listen(0, slog.New(slog.NewTextHandler(&said, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	port := strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
	if other, err := net.Listen("tcp", "127.0.0.1:"+port); err == nil {
		other.Close()
		t.Error("127.0.0.1 on the app's port was free for another listener")
	}
	if !ipv6() {
		if !strings.Contains(said.String(), "127.0.0.1 alone") {
			t.Errorf("without IPv6 the log says %q", said.String())
		}
		t.Skip("no IPv6 loopback on this computer")
	}
	if other, err := net.Listen("tcp", "[::1]:"+port); err == nil {
		other.Close()
		t.Error("::1 on the app's port was free for another listener")
	}
	if said.Len() != 0 {
		t.Errorf("with IPv6 the log says %q", said.String())
	}
}

// An address is missing only when the system says the computer doesn't have
// it. Any other failure to listen there (its ports all taken) leaves it an
// address the app must hold, or whoever took them answers at it.
func TestAnAddressIsMissingOnlyWhenTheSystemSaysSo(t *testing.T) {
	if err := absent(second + ":0"); err != nil {
		t.Errorf("%s, which this computer has: %v", second, err)
	}
	// A port someone holds there: the listen fails, and the address is
	// still this computer's.
	held, err := net.Listen("tcp", second+":0")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := absent(held.Addr().String()); err != nil {
		t.Errorf("a port taken reads as an address this computer doesn't have: %v", err)
	}
	if missing(errors.New("anything else")) {
		t.Error("an error that names no cause reads as an address this computer doesn't have")
	}
	t.Run("an address no computer has", func(t *testing.T) {
		// 192.0.2.1 is kept for documents. Listening there is refused by
		// this computer itself, and sends nothing.
		const nowhere = "192.0.2.1:0"
		if l, err := net.Listen("tcp", nowhere); err == nil {
			l.Close()
			t.Skip("this computer lets a program listen on an address it doesn't have")
		}
		if err := absent(nowhere); err == nil {
			t.Error("192.0.2.1 wasn't missing")
		}
	})
}

func TestListenPassesOverAPortTakenOnIPv6(t *testing.T) {
	if !ipv6() {
		t.Skip("no IPv6 loopback on this computer")
	}
	taken, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	port := taken.Addr().(*net.TCPAddr).Port
	l, err := Listen(port, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if got := l.Addr().(*net.TCPAddr).Port; got == port {
		t.Fatalf("listening on %d, which someone else holds on ::1", port)
	}
}

// second is another loopback address every computer the tests run on has,
// standing in for ::1 where there is no IPv6: all of 127.0.0.0/8 is
// loopback on Linux and Windows.
const second = "127.0.0.2"

// A port is taken when either address is: the search moves on, to a port
// free on both, and the last resort is a port free on both too.
func TestAPortTakenOnEitherAddressIsPassedOver(t *testing.T) {
	both := []string{"127.0.0.1", second}
	for _, held := range both {
		t.Run("held on "+held, func(t *testing.T) {
			taken, err := net.Listen("tcp", held+":0")
			if err != nil {
				t.Fatal(err)
			}
			defer taken.Close()
			port := taken.Addr().(*net.TCPAddr).Port
			l, err := listen(port, both)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			got := l.Addr().(*net.TCPAddr).Port
			if got == port {
				t.Fatalf("listening on %d, which someone else holds on %s", port, held)
			}
			for _, host := range both {
				if other, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(got))); err == nil {
					other.Close()
					t.Errorf("%s:%d was free for another listener", host, got)
				}
			}
		})
	}
	t.Run("any free port", func(t *testing.T) {
		l, err := listen(0, both)
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		port := strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
		for _, host := range both {
			if other, err := net.Listen("tcp", net.JoinHostPort(host, port)); err == nil {
				other.Close()
				t.Errorf("%s:%s was free for another listener", host, port)
			}
		}
	})
}

// Whichever address a request arrives at, it passes the same guards and is
// answered the same: the names stay 127.0.0.1 and localhost, and the
// address ::1 as a name is refused like any other.
func TestBothAddressesAnswerUnderTheGuards(t *testing.T) {
	f := newFixture(t)
	hosts := []string{"127.0.0.1", second}
	if ipv6() {
		hosts = append(hosts, "::1")
	}
	l, err := listen(0, hosts)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: f.h}
	served := make(chan struct{})
	go func() {
		srv.Serve(l)
		close(served)
	}()
	t.Cleanup(func() {
		srv.Close()
		<-served
	})
	port := strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
	token := "X-Grimoire-Token: " + testToken + "\r\n"
	for _, host := range hosts {
		for _, tc := range []struct {
			name, head string
			want       int
		}{
			{"by 127.0.0.1", "Host: " + testHost + "\r\n" + token, http.StatusOK},
			{"by localhost", "Host: localhost:7788\r\nOrigin: http://localhost:7788\r\n" + token, http.StatusOK},
			{"without the token", "Host: localhost:7788\r\n", http.StatusUnauthorized},
			{"from another site", "Host: localhost:7788\r\nOrigin: https://evil.example\r\n" + token, http.StatusForbidden},
			{"by ::1", "Host: [::1]:7788\r\n" + token, http.StatusMisdirectedRequest},
			{"by another name", "Host: evil.example:7788\r\n" + token, http.StatusMisdirectedRequest},
		} {
			t.Run(host+" "+tc.name, func(t *testing.T) {
				_, br := send(t, net.JoinHostPort(host, port), "GET /api/app HTTP/1.1\r\n"+tc.head+"\r\n")
				resp, err := http.ReadResponse(br, nil)
				if err != nil {
					t.Fatalf("no answer: %v", err)
				}
				if resp.StatusCode != tc.want {
					t.Errorf("answered %d, want %d", resp.StatusCode, tc.want)
				}
			})
		}
	}
}

// pipes is a listener of connections in memory. As a real one does, it
// waits in Accept until a connection comes (dial), and it counts those it
// has handed out. It fails an Accept with what is put in fail.
type pipes struct {
	accepted atomic.Int32
	queue    chan net.Conn // eight: the connections a test dials before any is accepted
	fail     chan error    // one: a test's one error
	closed   chan struct{}
}

func newPipes() *pipes {
	return &pipes{queue: make(chan net.Conn, 8), fail: make(chan error, 1), closed: make(chan struct{})}
}

// dial queues a connection and answers its far end.
func (p *pipes) dial() net.Conn {
	near, far := net.Pipe()
	p.queue <- near
	return far
}

func (p *pipes) Accept() (net.Conn, error) {
	select {
	case c := <-p.queue:
		p.accepted.Add(1)
		return pipeConn{c}, nil
	case err := <-p.fail:
		return nil, err
	case <-p.closed:
		return nil, net.ErrClosed
	}
}
func (p *pipes) Close() error   { close(p.closed); return nil }
func (p *pipes) Addr() net.Addr { return &net.TCPAddr{} }

// pipeConn has the two methods of a TCP connection the listener keeps.
type pipeConn struct{ net.Conn }

func (pipeConn) CloseWrite() error                 { return nil }
func (pipeConn) ReadFrom(io.Reader) (int64, error) { return 0, nil }

// The cap is one for both addresses, and counts connections, not addresses:
// an address nothing comes to holds none of it. With every slot held, each
// address takes one more connection, which waits for a slot, and leaves the
// rest in its queue.
func TestTheListenerServesOnlyItsCapAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v4, v6 := newPipes(), newPipes()
		l := capConns(2, v4, v6)
		next := func() net.Conn {
			c, err := l.Accept()
			if err != nil {
				t.Fatal(err)
			}
			return c
		}
		taken := func(p *pipes, want int32, when string) {
			t.Helper()
			synctest.Wait()
			if n := p.accepted.Load(); n != want {
				t.Fatalf("%s: the address has taken %d connections from its queue, want %d", when, n, want)
			}
		}
		for range 4 {
			v4.dial()
		}
		// Both slots go to the one address connections come to.
		a, b := next(), next()
		taken(v4, 3, "with both slots held")
		b.Close()
		c := next()
		taken(v4, 4, "with both slots held again")
		a.Close()
		a.Close() // a connection closed twice gives back one slot, not two
		d := next()
		v6.dial()
		v6.dial()
		taken(v6, 1, "with both slots held by the other address")

		// An address's error is Accept's, and costs no slot.
		c.Close()
		e := next()
		d.Close()
		next()
		synctest.Wait() // both addresses wait for a connection
		refused := errors.New("refused")
		v4.fail <- refused
		v6.fail <- refused
		for range 2 {
			if _, err := l.Accept(); !errors.Is(err, refused) {
				t.Fatalf("Accept after an address failed: %v", err)
			}
		}
		e.Close()
		v4.dial()
		next()
		waiting := v6.dial()
		taken(v6, 3, "after two errors, with both slots held")

		// Closing the listener closes both addresses, ends an Accept, and
		// closes the connection that waited for a slot.
		ended := make(chan error, 1) // one: the Accept's error
		go func() {
			_, err := l.Accept()
			ended <- err
		}()
		synctest.Wait()
		l.Close()
		if err := <-ended; !errors.Is(err, net.ErrClosed) {
			t.Fatalf("Accept on a closed listener: %v", err)
		}
		for _, p := range []*pipes{v4, v6} {
			select {
			case <-p.closed:
			default:
				t.Fatal("an address was left open")
			}
		}
		if _, err := waiting.Read(make([]byte, 1)); err == nil {
			t.Fatal("the connection that waited for a slot was left open")
		}
	})
}

func TestListenCapsItsConnections(t *testing.T) {
	l, err := Listen(0, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if c, ok := l.(*capped); !ok || cap(c.slots) != maxConns {
		t.Fatalf("Listen gave a %T, want one capped at %d connections", l, maxConns)
	}
}

// overLoopback serves h as the app does, on a listener capped at n
// connections over two addresses, and answers the first's. Nothing comes to
// the other, as little does to ::1.
func overLoopback(t *testing.T, h http.Handler, n int) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	idle, err := net.Listen("tcp", second+":0")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(h)
	srv.Listener.Close()
	srv.Listener = capConns(n, l, idle)
	srv.Start()
	t.Cleanup(srv.Close)
	return l.Addr().String()
}

// send opens a connection and writes text on it; the test reads the answer
// within ten seconds or fails.
func send(t *testing.T, addr, text string) (net.Conn, *bufio.Reader) {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.WriteString(c, text); err != nil {
		t.Fatal(err)
	}
	return c, bufio.NewReader(c)
}

func TestAConnectionPastTheCapIsServedWhenOneCloses(t *testing.T) {
	addr := overLoopback(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok") }), 2)
	get := "GET / HTTP/1.1\r\nHost: " + testHost + "\r\n\r\n"
	var held []net.Conn
	for range 2 {
		c, br := send(t, addr, get)
		resp, err := http.ReadResponse(br, nil)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body) // answered: the server holds this connection
		held = append(held, c)
	}
	// The third is accepted and waits for a slot, and is served when one is
	// free: the server gave back the slot of the connection it closed.
	_, br := send(t, addr, get)
	held[0].Close()
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatalf("the connection that waited wasn't served: %v", err)
	}
	if body, _ := io.ReadAll(resp.Body); string(body) != "ok" {
		t.Fatalf("the connection that waited was answered %q", body)
	}
}

// A request the server refuses is answered at once and its connection
// closed, though it promised a body and sent none, or sent it whole: the
// server doesn't wait for what it won't read (security.md, "The local
// server", 9).
func TestARefusedRequestClosesItsConnection(t *testing.T) {
	f := newFixture(t)
	token := "X-Grimoire-Token: " + testToken + "\r\n"
	json := "Content-Type: application/json\r\n"
	for _, tc := range []struct {
		name, head string
		want       int
	}{
		{"without the token", "POST /api/library/scan HTTP/1.1\r\nHost: " + testHost + "\r\n" + json, http.StatusUnauthorized},
		{"another host", "POST /api/library/scan HTTP/1.1\r\nHost: evil.example:7788\r\n" + token + json, http.StatusMisdirectedRequest},
		{"another origin", "POST /api/library/scan HTTP/1.1\r\nHost: " + testHost + "\r\nOrigin: https://evil.example\r\n" + token + json, http.StatusForbidden},
		{"another site", "POST /api/library/scan HTTP/1.1\r\nHost: " + testHost + "\r\nSec-Fetch-Site: cross-site\r\n" + token + json, http.StatusForbidden},
		{"an origin that isn't the host", "POST /api/library/scan HTTP/1.1\r\nHost: " + testHost + "\r\nOrigin: http://localhost:7788\r\n" + token + json, http.StatusForbidden},
		{"a form", "POST /api/library/scan HTTP/1.1\r\nHost: " + testHost + "\r\n" + token + "Content-Type: text/plain\r\n", http.StatusUnsupportedMediaType},
	} {
		for _, body := range []struct{ name, sent string }{
			{"no body", "{"},
			{"its body", "{" + strings.Repeat(" ", 998) + "}"},
		} {
			t.Run(tc.name+", "+body.name, func(t *testing.T) {
				t.Parallel()
				closed := make(chan struct{}, 1) // one: this test's connection
				srv := httptest.NewUnstartedServer(f.h)
				srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
					if s == http.StateClosed {
						closed <- struct{}{}
					}
				}
				srv.Start()
				t.Cleanup(srv.Close) // after the connection closes: an answer still awaited would hold it
				_, br := send(t, srv.Listener.Addr().String(), tc.head+"Content-Length: 1000\r\n\r\n"+body.sent)
				resp, err := http.ReadResponse(br, nil)
				if err != nil {
					t.Fatalf("no answer: %v", err)
				}
				if resp.StatusCode != tc.want || !resp.Close {
					t.Errorf("answered %d, closing %v; want %d, closing", resp.StatusCode, resp.Close, tc.want)
				}
				if _, err := io.Copy(io.Discard, br); err != nil {
					t.Errorf("the server didn't end the connection: %v", err)
				}
				select {
				case <-closed:
				case <-time.After(10 * time.Second):
					t.Error("the server still holds the connection")
				}
			})
		}
	}
}

// A body has a time to arrive in, longer on a route that takes a larger
// one; past it the request is answered and its connection closed, whether
// the handler was reading the body or never would.
func TestABodyThatStopsComingIsCutOff(t *testing.T) {
	f := newFixture(t)
	f.srv.bodyWait = 10 * time.Millisecond
	token := "X-Grimoire-Token: " + testToken + "\r\n"
	for _, tc := range []struct {
		name, head string
		waits      time.Duration // in bodyWaits
		want       int
	}{
		{"a body of 1 MiB at most", "POST /api/library/scan HTTP/1.1\r\n" + token, 1, http.StatusBadRequest},
		{"a workflow", "POST /api/workflows/needs HTTP/1.1\r\n" + token, 12, http.StatusBadRequest},
		{"an export", "POST /api/restore/preview HTTP/1.1\r\n" + token, 32, http.StatusBadRequest},
		{"a route that reads no body", "DELETE /api/views/1 HTTP/1.1\r\n" + token, 1, http.StatusNotFound},
		{"a file of the page", "GET /css/tokens.css HTTP/1.1\r\n", 1, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(f.h)
			t.Cleanup(srv.Close) // after the connection closes, as above
			start := time.Now()
			_, br := send(t, srv.Listener.Addr().String(), tc.head+"Host: "+testHost+"\r\nContent-Type: application/json\r\nContent-Length: 1000\r\n\r\n{")
			resp, err := http.ReadResponse(br, nil)
			if err != nil {
				t.Fatalf("no answer: %v", err)
			}
			if resp.StatusCode != tc.want || !resp.Close {
				t.Errorf("answered %d, closing %v; want %d, closing", resp.StatusCode, resp.Close, tc.want)
			}
			if took, least := time.Since(start), tc.waits*f.srv.bodyWait; took < least {
				t.Errorf("cut off after %v, before its %v", took, least)
			}
			if _, err := io.Copy(io.Discard, br); err != nil {
				t.Errorf("the server didn't end the connection: %v", err)
			}
		})
	}
}

// The time is the body's, not the answer's: a folder dialog stays open as
// long as the person takes.
func TestAnAnswerMayTakeLongerThanItsBody(t *testing.T) {
	f := newFixture(t)
	f.srv.bodyWait = 20 * time.Millisecond
	f.chooser.opened, f.chooser.hold = make(chan struct{}, 1), make(chan struct{})
	srv := httptest.NewServer(f.h)
	defer srv.Close()
	answered := make(chan int, 1) // one: the answer's status
	go func() {
		r, _ := http.NewRequestWithContext(t.Context(), "POST", srv.URL+"/api/roots", strings.NewReader(`{"dialog":true}`))
		r.Host = testHost
		r.Header.Set("X-Grimoire-Token", testToken)
		r.Header.Set("Content-Type", "application/json")
		resp, err := srv.Client().Do(r)
		if err != nil {
			answered <- 0
			return
		}
		resp.Body.Close()
		answered <- resp.StatusCode
	}()
	<-f.chooser.opened
	select {
	case code := <-answered:
		t.Fatalf("answered %d while the dialog was open", code)
	case <-time.After(3 * f.srv.bodyWait):
	}
	close(f.chooser.hold) // cancelled: nothing is added
	if code := <-answered; code != http.StatusNoContent {
		t.Fatalf("answered %d, want 204", code)
	}
}

func TestJobsCanBeListedAndStopped(t *testing.T) {
	f := newFixture(t)
	if w := f.do(t, req{path: "/api/jobs"}); w.Code != http.StatusOK || w.Body.String() != `{"total":0,"offset":0,"items":[]}`+"\n" {
		t.Fatalf("no jobs: %d %s", w.Code, w.Body.String())
	}
	started := make(chan struct{})
	j, err := f.jobs.Add(t.Context(), jobs.Spec{Kind: "scan", Lane: jobs.Disk, Title: "Scanning"},
		func(ctx context.Context, _ *jobs.Task) error {
			close(started)
			<-ctx.Done()
			return context.Cause(ctx)
		})
	if err != nil {
		t.Fatal(err)
	}
	<-started

	var list struct {
		Total int
		Items []jobs.Job
	}
	w := f.do(t, req{path: "/api/jobs?offset=0&limit=10"})
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || list.Total != 1 || list.Items[0].ID != j.ID {
		t.Fatalf("list: %s", w.Body.String())
	}
	for _, q := range []string{"limit=0", "limit=1001", "offset=-1", "limit=x"} {
		w := f.do(t, req{path: "/api/jobs?" + q})
		if code, _ := errorCode(t, w); w.Code != http.StatusBadRequest || code != "invalid" {
			t.Errorf("%s: %d %s", q, w.Code, w.Body.String())
		}
	}

	stop := "/api/jobs/" + strconv.FormatInt(j.ID, 10) + "/stop"
	// Like every change, a stop comes with a JSON body, so a form can't send one.
	if w := f.do(t, req{method: "POST", path: stop}); w.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("stop without a body: %d", w.Code)
	}
	w = f.do(t, req{method: "POST", path: stop, body: `{}`})
	var stopped jobs.Job
	if err := json.Unmarshal(w.Body.Bytes(), &stopped); w.Code != http.StatusOK || err != nil || !stopped.Stopping {
		t.Fatalf("stop: %d %s", w.Code, w.Body.String())
	}
	for _, p := range []string{"/api/jobs/999/stop", "/api/jobs/x/stop"} {
		if w := f.do(t, req{method: "POST", path: p, body: `{}`}); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
}

func TestActivityPagesNewestFirst(t *testing.T) {
	f := newFixture(t)
	for _, text := range []string{"one", "two", "three"} {
		if _, err := f.jobs.AddActivity(t.Context(), "test", text, nil); err != nil {
			t.Fatal(err)
		}
	}
	page := func(q string) []jobs.Entry {
		t.Helper()
		w := f.do(t, req{path: "/api/activity?" + q})
		var body struct{ Items []jobs.Entry }
		if err := json.Unmarshal(w.Body.Bytes(), &body); w.Code != http.StatusOK || err != nil {
			t.Fatalf("%s: %d %s", q, w.Code, w.Body.String())
		}
		return body.Items
	}
	first := page("limit=2")
	if len(first) != 2 || first[0].Text != "three" || first[1].Text != "two" {
		t.Fatalf("first page %+v", first)
	}
	if next := page("limit=2&before=" + strconv.FormatInt(first[1].ID, 10)); len(next) != 1 || next[0].Text != "one" {
		t.Fatalf("next page %+v", next)
	}
	w := f.do(t, req{path: "/api/activity?before=x"})
	if code, field := errorCode(t, w); w.Code != http.StatusBadRequest || code != "invalid" || field != "before" {
		t.Fatalf("bad before: %d %s", w.Code, w.Body.String())
	}
}
