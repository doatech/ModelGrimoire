package web

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/comfy"
	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/export"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/logging"
	"github.com/doatech/modelgrimoire/internal/queue"
	"github.com/doatech/modelgrimoire/internal/secrets"
	"github.com/doatech/modelgrimoire/internal/server"
	"github.com/doatech/modelgrimoire/internal/settings"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/source/direct"
	"github.com/doatech/modelgrimoire/internal/store"
	"github.com/doatech/modelgrimoire/internal/tend"
	"github.com/doatech/modelgrimoire/internal/testserver"
	"github.com/doatech/modelgrimoire/internal/transfer"
	"github.com/doatech/modelgrimoire/internal/workflow"
)

// Smoke tests drive the whole UI in a headless browser against the real API:
// the server with its guards and every service it uses, over an empty data
// folder. Only the window's folder dialog and the places searched for installs
// are stand-ins; downloads come from the test server.

type smokeApp struct {
	base, url string // the address, and the address with the token
	dir       string // the data folder
	settings  *settings.Service
	secrets   *secrets.Store
	jobs      *jobs.Runner
	lib       *library.Library
	db        *store.Store
	queue     *queue.Queue
	tend      *tend.Tend
	export    *export.Service
	files     *testserver.Server // where links lead
	state     *memState
	chooser   *answers
	places    comfy.Places
	revealed  atomic.Int32 // files shown in Explorer
	drop      func()       // closes every connection, as a sleep or a network blip does
}

// answers stands in for the window's folder dialog: each call takes the next
// folder, or cancels when there is none left.
type answers struct {
	mu      sync.Mutex
	folders []string
	saves   []string // what the save dialog answers, in turn
}

func (a *answers) ChooseSaveFile(context.Context, string, string, string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.saves) == 0 {
		return "", nil
	}
	p := a.saves[0]
	a.saves = a.saves[1:]
	return p, nil
}

func (a *answers) ChooseFolder(context.Context, string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.folders) == 0 {
		return "", nil
	}
	p := a.folders[0]
	a.folders = a.folders[1:]
	return p, nil
}

// memState is app_state in memory.
type memState struct {
	mu sync.Mutex
	m  map[string][]byte
}

func (s *memState) Load(_ context.Context, key string, v any) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.m[key]
	return ok && json.Unmarshal(b, v) == nil
}

func (s *memState) Save(_ context.Context, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.m[key] = b
	s.mu.Unlock()
	return nil
}

// ui reads what the page saved of itself, under the key the server keeps it
// by.
func (s *memState) ui() (u server.UIState) {
	s.Load(context.Background(), "page", &u)
	return u
}

const smokeToken = "smoke-token-0123456789abcdef"

// startApp runs the server over a new data folder, as app.Run does. tweak,
// when given, changes the server's options first. An empty data folder starts
// with first run; withFolder starts past it instead.
func startApp(t *testing.T, tweak ...func(*server.Options)) *smokeApp {
	t.Helper()
	return startAppWith(t, nil, tweak...)
}

// startAppWith is startApp resolving links through the services made by
// services, which may answer from the test server; nil: direct links only.
func startAppWith(t *testing.T, services func(files *testserver.Server, opts httpx.Options) *source.Registry, tweak ...func(*server.Options)) *smokeApp {
	t.Helper()
	a := &smokeApp{dir: t.TempDir(), state: &memState{m: map[string][]byte{}}, chooser: &answers{}}
	lg, err := logging.New(logging.Options{Dir: filepath.Join(a.dir, "logs")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lg.Close() })
	log := lg.Logger
	if a.settings, _, err = settings.Load(filepath.Join(a.dir, "settings.json"), log); err != nil {
		t.Fatal(err)
	}
	if a.secrets, _, err = secrets.Open(filepath.Join(a.dir, "secrets.dat"), map[string]string{"huggingface": "MG_SMOKE_HF_TOKEN", "civitai": "MG_SMOKE_CIVITAI_TOKEN"}); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.Context(), filepath.Join(a.dir, "grimoire.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	a.db = db
	hub := events.New("smoke")
	lg.Ring.OnAppend(func(e logging.Entry) { hub.Publish("log.line", e) })
	if a.jobs, err = jobs.New(t.Context(), db, hub, log); err != nil {
		t.Fatal(err)
	}
	a.lib = library.New(db, hub, log, library.Options{Jobs: a.jobs, Cache: filepath.Join(a.dir, "cache"),
		Scanned: func(ctx context.Context, s library.Scanned) { a.tend.Scanned(ctx, s) }})
	a.files = testserver.New()
	t.Cleanup(a.files.Close)
	netOpts := httpx.Options{RootCAs: a.files.Certs()}
	client := httpx.NewTransfer(netOpts)
	sources := source.New(direct.New(client, direct.Options{}))
	if services != nil {
		sources = services(a.files, netOpts)
	}
	a.queue = queue.New(db, hub, queue.Options{Settings: a.settings.Get, Resolver: queue.Services(sources, client), Library: a.lib, Log: log,
		Transfer: transfer.Options{Client: client}})
	a.tend = tend.New(db, hub, tend.Options{Library: a.lib, Queue: a.queue, Jobs: a.jobs, Sources: sources, Log: log})
	a.export = export.New(db, export.Options{Library: a.lib, Queue: a.queue, Jobs: a.jobs, App: "0.0.0-smoke", Log: log})
	a.settings.OnChange(func(s settings.Snapshot) {
		hub.Publish("settings.changed", s)
		a.queue.Kick()
	})

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	finder := comfy.New(func() comfy.Places { return a.places }, log)
	opts := server.Options{
		Port: port, Token: smokeToken, UI: Static(),
		Info:   server.AppInfo{Version: "0.0.0-smoke", Run: "smoke", Platform: "test", DataFolder: a.dir},
		Events: hub, Settings: a.settings, Secrets: a.secrets, Jobs: a.jobs, Library: a.lib, Queue: a.queue, Tend: a.tend, Export: a.export,
		Chooser: a.chooser, Comfy: finder, Workflows: workflow.New(a.lib, finder, nil),
		LogRing: lg.Ring, Log: log, State: a.state,
		OpenURL: func(string) error { return nil },
		Reveal:  func(string) error { a.revealed.Add(1); return nil },
	}
	for _, fn := range tweak {
		fn(&opts)
	}
	var (
		connsMu sync.Mutex
		conns   = map[net.Conn]bool{}
	)
	httpSrv := &http.Server{Handler: server.New(opts).Handler(), ConnState: func(c net.Conn, s http.ConnState) {
		connsMu.Lock()
		defer connsMu.Unlock()
		if s == http.StateClosed || s == http.StateHijacked {
			delete(conns, c)
		} else {
			conns[c] = true
		}
	}}
	a.drop = func() {
		connsMu.Lock()
		defer connsMu.Unlock()
		for c := range conns {
			c.Close()
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() { a.jobs.Run(ctx) })
	wg.Go(func() { a.queue.Run(ctx) })
	wg.Go(func() { a.tend.Run(ctx) })
	wg.Go(func() { a.lib.CountViews(ctx) })
	wg.Go(func() {
		if err := httpSrv.Serve(l); !errors.Is(err, http.ErrServerClosed) {
			t.Error(err)
		}
	})
	t.Cleanup(func() {
		httpSrv.Close() // event streams never end on their own
		cancel()
		wg.Wait()
		db.Close()
	})
	// A failed test says what the server was doing: a wait on its work that
	// timed out on a CI runner is otherwise told by nothing (#124).
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		if w, err := a.jobs.List(context.Background(), 0, 20); err == nil {
			for _, j := range w.Items {
				t.Logf("job %d %s %s on %s: %q, error %+v", j.ID, j.Kind, j.State, j.Lane, j.Title, j.Error)
			}
		}
		if b, err := os.ReadFile(filepath.Join(a.dir, "logs", "grimoire.log")); err == nil {
			lines := strings.Split(strings.TrimSpace(string(b)), "\n")
			t.Logf("the app's log, its last lines:\n%s", strings.Join(lines[max(0, len(lines)-40):], "\n"))
		}
	})
	a.base = "http://127.0.0.1:" + strconv.Itoa(port)
	a.url = a.base + "/#token=" + smokeToken
	return a
}

// withFolder makes a library folder, as first run leaves one, so the frame
// shows at once.
func (a *smokeApp) withFolder(t *testing.T) *smokeApp {
	t.Helper()
	if _, err := a.lib.AddRoot(t.Context(), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	return a
}

// loaded holds once the page is connected, has read the app's state and
// shows the frame at a place: its sidebar marks the item shown.
const loaded = `!document.querySelector('.frame').hidden && Boolean(document.querySelector('.sidebar-item[aria-current="page"]'))`

// firstRunLoaded holds once the page has read the app's state and shows first
// run instead of the frame.
const firstRunLoaded = `!document.querySelector('.first-run').hidden && document.querySelector('.frame').hidden && Boolean(document.querySelector('.first-run button'))`

// openFirstRun loads the app over a data folder with no library folder, and
// waits until first run shows.
func (a *smokeApp) openFirstRun(t *testing.T, p *page) {
	t.Helper()
	p.navigate(a.url)
	p.waitFor(firstRunLoaded)
}

// open loads the app in p and waits until it is connected and loaded.
func (a *smokeApp) open(t *testing.T, p *page) {
	t.Helper()
	p.navigate(a.url)
	p.waitFor(loaded)
}

// waitServer waits until cond holds on the server side, for up to 5 s.
func waitServer(t *testing.T, what string, cond func() bool) {
	t.Helper()
	waitServerWithin(t, what, 5*time.Second, cond)
}

// diskWait is how long a wait on the server's disk work has: a scan, a
// move, files sent to the Recycle Bin. On a busy Windows runner a plan that
// sent three small files to the Recycle Bin took 5.5 s (#124); only a gross
// miss fails (docs/conventions.md, "Tests").
const diskWait = 30 * time.Second

// waitServerWithin waits until cond holds on the server side, for up to d.
func waitServerWithin(t *testing.T, what string, d time.Duration, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(d * slowdown); !cond(); {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// machineShort are the failed loads that say the machine ran short, not that
// the app answered wrong: a busy Windows runner, with every package's tests
// at once, ran out of socket buffers as a page loaded its stylesheets.
var machineShort = []string{"net::ERR_NO_BUFFER_SPACE", "net::ERR_INSUFFICIENT_RESOURCES"}

// noConsoleErrors fails the test on any console error but those holding one
// of expected, or of machineShort. A refusal the test asks for counts:
// browsers log every 4xx answer to fetch as a failed load.
func noConsoleErrors(t *testing.T, p *page, expected ...string) {
	t.Helper()
	expected = append(expected, machineShort...)
	var errs []string
	for _, e := range p.consoleErrors() {
		if !slices.ContainsFunc(expected, func(x string) bool { return strings.Contains(e, x) }) {
			errs = append(errs, e)
		}
	}
	if len(errs) > 0 {
		t.Errorf("the console has errors:\n%s", strings.Join(errs, "\n"))
	}
}

// modelNamed is the id of the model of a file name.
func modelNamed(t testing.TB, a *smokeApp, name string) int64 {
	t.Helper()
	var id int64
	if err := a.db.Read().QueryRow(`SELECT id FROM models WHERE name = ?`, name).Scan(&id); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return id
}
