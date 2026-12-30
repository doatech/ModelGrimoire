package app

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/desktop"
	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/instance"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/logging"
	"github.com/doatech/modelgrimoire/internal/settings"
	"github.com/doatech/modelgrimoire/internal/store"
	"github.com/doatech/modelgrimoire/internal/workflow"
)

// lines collects what Run prints.
type lines struct{ c chan string }

func (l lines) Write(p []byte) (int, error) {
	for _, s := range strings.Split(strings.TrimSpace(string(p)), "\n") {
		select {
		case l.c <- s:
		default:
		}
	}
	return len(p), nil
}

// IsTerminal has Run print as it does to the person's terminal, which the
// tests read the address from. notTerminal is where it prints as to a file.
func (l lines) IsTerminal() bool { return true }

type notTerminal struct{ io.Writer }

func waitFor(t *testing.T, c chan string, prefix string) string {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case s := <-c:
			if strings.HasPrefix(s, prefix) {
				return s
			}
		case <-deadline:
			t.Fatalf("no line starting %q", prefix)
		}
	}
}

// Others may read a file the output goes to, or a service's journal: the
// address is printed there without its token, by the app and by a second
// launch, with how to see it. A second launch in a terminal prints it whole
// (security.md, "The local server", 4).
func TestTheTokenIsPrintedOnlyToATerminal(t *testing.T) {
	dir := t.TempDir()
	out := lines{make(chan string, 100)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Run(ctx, Options{DataDir: dir, Mode: Headless, Stdout: notTerminal{out}}) }()
	line := waitFor(t, out.c, "Model Grimoire is running at ")
	info, err := instance.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("Model Grimoire is running at http://127.0.0.1:%d/", info.Port); line != want {
		t.Errorf("printed %q, want %q", strings.ReplaceAll(line, info.Token, "<the token>"), want)
	}
	waitFor(t, out.c, "To see it with its token, ")

	second := lines{make(chan string, 10)}
	if err := Run(context.Background(), Options{DataDir: dir, Mode: Headless, Stdout: notTerminal{second}}); err != nil {
		t.Fatalf("hand-over: %v", err)
	}
	if got, want := waitFor(t, second.c, "Model Grimoire is already running"), fmt.Sprintf("Model Grimoire is already running at http://127.0.0.1:%d/", info.Port); got != want {
		t.Errorf("a second launch printed %q, want %q", strings.ReplaceAll(got, info.Token, "<the token>"), want)
	}
	waitFor(t, second.c, "To see it with its token, ")

	inTerminal := lines{make(chan string, 10)}
	if err := Run(context.Background(), Options{DataDir: dir, Mode: Headless, Stdout: inTerminal}); err != nil {
		t.Fatalf("hand-over: %v", err)
	}
	if got, want := waitFor(t, inTerminal.c, "Model Grimoire is already running"), fmt.Sprintf("Model Grimoire is already running at http://127.0.0.1:%d/#token=%s", info.Port, info.Token); got != want {
		t.Errorf("a second launch in a terminal didn't print the address with its token, but %q", strings.ReplaceAll(got, info.Token, "<the token>"))
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(stopDeadline):
		t.Fatal("Run didn't stop")
	}
	// Nothing else printed there held it either.
	for _, c := range []chan string{out.c, second.c} {
		close(c)
		for l := range c {
			if strings.Contains(l, info.Token) {
				t.Errorf("printed with the token: %q", strings.ReplaceAll(l, info.Token, "<the token>"))
			}
		}
	}
}

// With -browser and no desktop to open a browser on, the address is printed
// to be opened by hand, under the same rule: whole only to a terminal.
func TestTheAddressToOpenByHandFollowsTheSameRule(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("elsewhere -browser opens a browser")
	}
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	for name, terminal := range map[string]bool{"to a terminal": true, "to a file": false} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			out := lines{make(chan string, 100)}
			var stdout io.Writer = out
			if !terminal {
				stdout = notTerminal{out}
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- Run(ctx, Options{DataDir: dir, Mode: Browser, Stdout: stdout}) }()
			line := waitFor(t, out.c, "Open this address in your browser: ")
			info, err := instance.Read(dir)
			if err != nil {
				t.Fatal(err)
			}
			want := fmt.Sprintf("Open this address in your browser: http://127.0.0.1:%d/", info.Port)
			if terminal {
				want += "#token=" + info.Token
			}
			if line != want {
				t.Fatalf("printed %q, want %q", strings.ReplaceAll(line, info.Token, "<the token>"), strings.ReplaceAll(want, info.Token, "<the token>"))
			}
			if !terminal {
				waitFor(t, out.c, "To see it with its token, ")
			}
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("Run: %v", err)
				}
			case <-time.After(stopDeadline):
				t.Fatal("Run didn't stop")
			}
		})
	}
}

func TestRunServesHandsOverAndStops(t *testing.T) {
	dir := t.TempDir()
	out := lines{make(chan string, 100)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, Options{DataDir: dir, Mode: Headless, Stdout: out}) }()

	line := waitFor(t, out.c, "Model Grimoire is running at ")
	addr, err := url.Parse(strings.TrimPrefix(line, "Model Grimoire is running at "))
	if err != nil {
		t.Fatal(err)
	}
	token := strings.TrimPrefix(addr.Fragment, "token=")
	if addr.Hostname() != "127.0.0.1" || token == "" {
		t.Fatalf("address %q", line)
	}

	// The API answers with the token, and only with it.
	get := func(tok string) int {
		req, _ := http.NewRequest("GET", "http://"+addr.Host+"/api/app", nil)
		req.Header.Set("X-Grimoire-Token", tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if tok == token {
			var info struct{ Version, Run string }
			if err := json.NewDecoder(resp.Body).Decode(&info); err != nil || info.Run == "" {
				t.Fatalf("app info: %+v %v", info, err)
			}
		}
		return resp.StatusCode
	}
	if got := get(token); got != http.StatusOK {
		t.Fatalf("with token: %d", got)
	}
	if got := get("nope"); got != http.StatusUnauthorized {
		t.Fatalf("without token: %d", got)
	}

	// The token is never served: not in the page, not in a file anyone can fetch.
	resp, err := http.Get("http://" + addr.Host + "/")
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if strings.Contains(string(page), token) {
		t.Fatal("the page contains the token")
	}

	// The data folder holds what the architecture says.
	for _, name := range []string{"settings.json", "grimoire.db", "instance.lock", "instance.json", filepath.Join("logs", "grimoire.log")} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	// A second launch hands over and returns at once.
	second := lines{make(chan string, 10)}
	if err := Run(context.Background(), Options{DataDir: dir, Mode: Headless, Stdout: second, Link: "modelgrimoire://add?url=x"}); err != nil {
		t.Fatalf("hand-over: %v", err)
	}
	waitFor(t, second.c, "Model Grimoire is already running")

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(stopDeadline):
		t.Fatal("Run didn't stop")
	}
	if _, err := os.Stat(filepath.Join(dir, "instance.json")); !os.IsNotExist(err) {
		t.Fatal("instance.json left behind")
	}
	l, err := instance.Acquire(dir)
	if err != nil {
		t.Fatalf("lock not released: %v", err)
	}
	l.Release()
}

func TestHandOffWaitsForAStartingApp(t *testing.T) {
	dir := t.TempDir()
	lock, err := instance.Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	got := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Grimoire-Token") != "fresh" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var body struct{ Link string }
		json.NewDecoder(r.Body).Decode(&body)
		got <- body.Link
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port

	// An address left from a crash, then, a moment later, the real one.
	if err := lock.Publish(instance.Info{Port: port, Token: "stale"}); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		lock.Publish(instance.Info{Port: port, Token: "fresh"})
	}()
	if l, err := handOff(t.Context(), dir, "modelgrimoire://x", io.Discard); err != nil || l != nil {
		t.Fatal(l, err)
	}
	if link := <-got; link != "modelgrimoire://x" {
		t.Fatalf("link = %q", link)
	}
}

func TestHandOffStartsInPlaceOfAnAppThatStopped(t *testing.T) {
	dir := t.TempDir()
	lock, err := instance.Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	// The running app is stopping: its address is withdrawn, then the lock goes.
	if err := lock.Unpublish(); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		lock.Release()
	}()
	l, err := handOff(t.Context(), dir, "", io.Discard)
	if err != nil || l == nil {
		t.Fatalf("handOff = %v, %v; want the lock", l, err)
	}
	l.Release()
}

func TestOutputBorrowsTheTerminalOnlyToPrint(t *testing.T) {
	attached := 0
	term, err := os.CreateTemp(t.TempDir(), "terminal")
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	var own strings.Builder
	stdout, stderr := output(func() *os.File { attached++; return term }, &own, &own)
	if attached != 0 {
		t.Fatal("the terminal was borrowed before anything was printed")
	}
	fmt.Fprint(stdout, "one ")
	fmt.Fprint(stderr, "two")
	if attached != 1 || own.Len() != 0 {
		t.Fatalf("attached %d times; own output %q", attached, own.String())
	}
	if b, _ := os.ReadFile(term.Name()); string(b) != "one two" {
		t.Fatalf("the terminal got %q", b)
	}
	// Without a terminal, the process's own outputs.
	stdout, _ = output(func() *os.File { return nil }, &own, &own)
	fmt.Fprint(stdout, "three")
	if own.String() != "three" {
		t.Fatalf("own output %q", own.String())
	}
}

func TestASecondLaunchReopensTheBrowserWithoutAWindow(t *testing.T) {
	for _, tc := range []struct {
		mode Mode
		want int
	}{{Browser, 1}, {Window, 1}, {Headless, 0}} {
		opened := 0
		reopen(nil, tc.mode, func() { opened++ })
		if opened != tc.want {
			t.Errorf("mode %d: opened the browser %d times, want %d", tc.mode, opened, tc.want)
		}
	}
}

func TestLoadStateKeepsTheValueWhenItCantBeRead(t *testing.T) {
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "grimoire.db"), logging.Discard())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	type layout struct {
		Height int    `json:"height"`
		Tab    string `json:"tab"`
		Width  int    `json:"width"`
	}
	if err := saveState(db, "ui", map[string]any{"height": 5000, "tab": 7, "width": 9}); err != nil {
		t.Fatal(err)
	}
	v := layout{Height: 168, Tab: "activity", Width: 248}
	if loadState(t.Context(), db, "ui", &v) {
		t.Fatal("a value of the wrong shape was read")
	}
	if v != (layout{168, "activity", 248}) {
		t.Fatalf("a failed read changed the value: %+v", v)
	}
	saveState(db, "ui", map[string]any{"height": 300})
	if !loadState(t.Context(), db, "ui", &v) || v != (layout{300, "activity", 248}) {
		t.Fatalf("a good value: %+v", v)
	}
}

func TestEventStreamEndsOnStop(t *testing.T) {
	dir := t.TempDir()
	out := lines{make(chan string, 100)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, Options{DataDir: dir, Mode: Headless, Stdout: out}) }()
	addr, _ := url.Parse(strings.TrimPrefix(waitFor(t, out.c, "Model Grimoire is running at "), "Model Grimoire is running at "))

	req, _ := http.NewRequest("GET", "http://"+addr.Host+"/api/events", nil)
	req.Header.Set("X-Grimoire-Token", strings.TrimPrefix(addr.Fragment, "token="))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() && sc.Text() != "event: hello" {
	}
	start := time.Now()
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > stopGrace {
		t.Fatalf("stopping took %v; an open event stream must not hold it up", time.Since(start))
	}
}

func TestWindowPlaceIsRemembered(t *testing.T) {
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "grimoire.db"), logging.Discard())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var got desktop.Place
	if loadState(t.Context(), db, "window", &got) {
		t.Fatalf("a new database has a place: %+v", got)
	}
	for _, want := range []desktop.Place{
		{X: 100, Y: 50, Width: 1360, Height: 860},
		{X: -1500, Y: 20, Width: 1200, Height: 800, Maximized: true}, // saving again replaces it
	} {
		if err := saveState(db, "window", want); err != nil {
			t.Fatal(err)
		}
		if !loadState(t.Context(), db, "window", &got) || got != want {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	}
}

func TestSharedDataFolderWarnsUntilKept(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the mode bits don't make a folder shared on Windows; fsx tests the access list")
	}
	dir := t.TempDir()
	db, err := store.Open(t.Context(), filepath.Join(dir, "grimoire.db"), logging.Discard())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	log := logging.Discard()
	if sharedWarning(t.Context(), db, dir, log) {
		t.Fatal("a private folder is flagged")
	}
	if err := os.Chmod(dir, 0o775); err != nil {
		t.Fatal(err)
	}
	if !sharedWarning(t.Context(), db, dir, log) {
		t.Fatal("a folder the group may change isn't flagged")
	}
	if err := saveState(db, keptSharedKey, dir); err != nil {
		t.Fatal(err)
	}
	if sharedWarning(t.Context(), db, dir, log) {
		t.Fatal("flagged after the person kept it")
	}
	// The same database in another folder (a copied portable folder) warns again.
	if err := saveState(db, keptSharedKey, filepath.Join(dir, "elsewhere")); err != nil {
		t.Fatal(err)
	}
	if !sharedWarning(t.Context(), db, dir, log) {
		t.Fatal("kept for another folder, yet not flagged")
	}
}

// The output folders are read once at start, after the start's scan, not
// also before it (#133: every start matched every picture twice).
func TestStartReadsTheOutputFoldersOnce(t *testing.T) {
	dir := t.TempDir()
	out := lines{make(chan string, 100)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, Options{DataDir: dir, Mode: Headless, Stdout: out}) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	addr, _ := url.Parse(strings.TrimPrefix(waitFor(t, out.c, "Model Grimoire is running at "), "Model Grimoire is running at "))
	var reads int
	for deadline := time.Now().Add(30 * time.Second); ; {
		req, _ := http.NewRequest("GET", "http://"+addr.Host+"/api/jobs?limit=1000", nil)
		req.Header.Set("X-Grimoire-Token", strings.TrimPrefix(addr.Fragment, "token="))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var w struct {
			Items []struct{ Kind, State string }
		}
		err = json.NewDecoder(resp.Body).Decode(&w)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		var scanned, busy bool
		reads = 0
		for _, j := range w.Items {
			switch {
			case j.Kind == "scan":
				scanned = scanned || j.State == "done"
			case j.Kind == "outputs":
				reads++
				busy = busy || j.State == "queued" || j.State == "running"
			}
		}
		if scanned && reads > 0 && !busy {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the start's scan and read didn't end: %+v", w.Items)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if reads != 1 {
		t.Errorf("the output folders were read %d times at start, want once", reads)
	}
}

// The output folders are read at start behind the start's scan, not at its
// end only: a scan stopped in Activity before it ends still has them read,
// once (#133).
func TestTheStartReadsTheOutputFoldersThoughItsScanStops(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "grimoire.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	hub := events.New("run")
	runner, err := jobs.New(t.Context(), db, hub, log)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ran := make(chan struct{})
	go func() {
		runner.Run(ctx)
		close(ran)
	}()
	defer func() {
		cancel()
		<-ran
	}()
	var outputs *workflow.Outputs
	lib := library.New(db, hub, log, library.Options{Jobs: runner,
		Scanned: func(ctx context.Context, _ library.Scanned) { outputs.Read(ctx) }})
	outputs = workflow.NewOutputs(db, workflow.OutputsOptions{Events: hub, Library: lib, Service: workflow.New(lib, nil, nil),
		Jobs: runner, Settings: settings.Defaults, Log: log})
	sub := hub.Subscribe(1000)
	defer sub.Close()

	// The person's own job on the disk lane holds both back.
	release := make(chan struct{})
	if _, err := runner.Add(t.Context(), jobs.Spec{Kind: "hold", Lane: jobs.Disk, Title: "Holding the disk", ByPerson: true},
		func(context.Context, *jobs.Task) error { <-release; return nil }); err != nil {
		t.Fatal(err)
	}
	scanAtStart(t.Context(), lib, outputs, log)
	list := func() map[string][]jobs.Job {
		w, err := runner.List(t.Context(), 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string][]jobs.Job{}
		for _, j := range w.Items {
			out[j.Kind] = append(out[j.Kind], j)
		}
		return out
	}
	if scans := list()["scan"]; len(scans) != 1 {
		t.Fatalf("scans %+v", scans)
	} else if _, err := runner.Stop(t.Context(), scans[0].ID); err != nil {
		t.Fatal(err)
	}
	close(release)
	for timeout := time.After(30 * time.Second); ; {
		var j jobs.Job
		select {
		case e := <-sub.C():
			if e.Type != "job.done" || json.Unmarshal(e.Data, &j) != nil || j.Kind != "outputs" {
				continue
			}
		case <-timeout:
			t.Fatal("the output folders weren't read")
		}
		break
	}
	got := list()
	if got["scan"][0].State != jobs.Cancelled {
		t.Errorf("the scan %s, want %s", got["scan"][0].State, jobs.Cancelled)
	}
	if reads := got["outputs"]; len(reads) != 1 || reads[0].State != jobs.Done {
		t.Errorf("reads %+v, want one, done", reads)
	}
}

// Changes to the settings may be told out of order: an older revision told
// after a newer one doesn't read the output folders again (#348).
func TestOutputFoldersAreReadAgainOnlyForANewerRevision(t *testing.T) {
	at := func(rev uint64, folders ...string) settings.Snapshot {
		s := settings.Snapshot{Revision: rev, Settings: settings.Defaults()}
		s.Settings.Pictures.OutputFolders = folders
		return s
	}
	h := newFoldersHeard(at(1))
	if !h.changed(at(3, `D:\out`)) {
		t.Fatal("a newer revision with another folder isn't read")
	}
	if h.changed(at(2)) {
		t.Fatal("an older revision told late is read")
	}
	if h.changed(at(4, `D:\out`)) {
		t.Fatal("the folders as heard are read again")
	}
}
