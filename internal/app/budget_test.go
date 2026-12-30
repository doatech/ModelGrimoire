package app

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/store"
	"github.com/doatech/modelgrimoire/internal/testlibrary"
)

// afterTests stops what a test left running for the heap profile, which go
// test -memprofile writes once the tests have ended.
var afterTests []func()

func TestMain(m *testing.M) {
	code := m.Run()
	for _, stop := range afterTests {
		stop()
	}
	os.Exit(code)
}

// TestIdleMemoryBudget runs the app over a generated library of 20,000
// models, and of 50,000, scanned as it starts, and measures it idle once its
// jobs have ended: its live heap, and the process's resident memory, where
// the system says (docs/performance.md, budget 70 MB at 20,000). The app
// builds no profiler (#132, answer 11); go test -memprofile profiles it
// instead, as it is left running until the profile is written, one size at
// a time:
//
//	MG_BUDGETS=1 MG_LARGE=1 go test -run 'TestIdleMemoryBudget/20000' -memprofilerate=1 -memprofile idle.out ./internal/app
//	go tool pprof -sample_index=inuse_space -top idle.out
func TestIdleMemoryBudget(t *testing.T) {
	if testing.Short() || os.Getenv("MG_BUDGETS") == "" || os.Getenv("MG_LARGE") == "" {
		t.Skip("a measurement over a large library; set MG_BUDGETS=1 and MG_LARGE=1")
	}
	for _, n := range []int{20000, 50000} {
		t.Run(strconv.Itoa(n), func(t *testing.T) { idleApp(t, n) })
	}
}

func idleApp(t *testing.T, models int) {
	// Not t.TempDir: with -memprofile the app outlives the test.
	dir, err := os.MkdirTemp("", "idle")
	if err != nil {
		t.Fatal(err)
	}
	lib, err := testlibrary.Make(filepath.Join(dir, "library"), testlibrary.Options{Models: models, Seed: 1})
	if err != nil {
		os.RemoveAll(dir)
		t.Fatal(err)
	}
	data := filepath.Join(dir, "data")
	listed := lib.Listed()
	addFolders(t, data, lib)
	lib = testlibrary.Library{} // the app's memory is measured, not the generator's

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	out := lines{make(chan string, 100)}
	go func() { done <- Run(ctx, Options{DataDir: data, Mode: Headless, Stdout: out}) }()
	stop := func() {
		cancel()
		<-done
		os.RemoveAll(dir)
	}
	if f := flag.Lookup("test.memprofile"); f != nil && f.Value.String() != "" {
		afterTests = append(afterTests, stop)
	} else {
		t.Cleanup(stop)
	}
	addr, err := url.Parse(strings.TrimPrefix(waitFor(t, out.c, "Model Grimoire is running at "), "Model Grimoire is running at "))
	if err != nil {
		t.Fatal(err)
	}
	token := strings.TrimPrefix(addr.Fragment, "token=")
	// Polled every 20 ms, as a test that watches the app it runs does
	// (docs/conventions.md, "Tests"), up to the longest first scan.
	start := time.Now()
	for deadline := start.Add(45 * time.Minute); ; time.Sleep(20 * time.Millisecond) {
		req, _ := http.NewRequest("GET", "http://"+addr.Host+"/api/jobs?limit=100", nil)
		req.Header.Set("X-Grimoire-Token", token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if !strings.Contains(string(b), `"state":"running"`) && !strings.Contains(string(b), `"state":"queued"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the jobs at start didn't end")
		}
	}
	t.Logf("the jobs at start ended after %v", time.Since(start).Round(time.Second))

	// Idle is a few turns after: what the jobs' end set off (the views
	// counted again, at most every 2 seconds) has run.
	time.Sleep(3 * 2 * time.Second)
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	t.Logf("idle with %d models: heap %.1f MB live, %.1f MB kept idle; stacks %.1f MB; %.1f MB from the system for Go",
		listed, mb(m.HeapAlloc), mb(m.HeapIdle-m.HeapReleased), mb(m.StackInuse), mb(m.Sys))
	if r, ok := residentMemory(); ok {
		t.Logf("process: %s (budget 70 MB at 20,000)", r)
	}
	if models == 20000 && m.HeapAlloc > 700<<20 {
		t.Errorf("the app holds %d MB of heap idle, ten times the budget", m.HeapAlloc>>20)
	}
}

func mb(n uint64) float64 { return float64(n) / (1 << 20) }

// addFolders adds the generated library's folders to a new data folder, and
// hides the ones it hides, as a person would before the app starts.
func addFolders(t *testing.T, data string, lib testlibrary.Library) {
	t.Helper()
	if err := os.MkdirAll(data, 0o755); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	db, err := store.Open(t.Context(), filepath.Join(data, "grimoire.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	l := library.New(db, events.New("folders"), log, library.Options{})
	var ids []string
	for _, r := range lib.Roots {
		root, err := l.AddRoot(t.Context(), r.Path)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, root.ID)
	}
	var hide []library.Folder
	for _, h := range lib.Hidden {
		hide = append(hide, library.Folder{Root: ids[h.Root], Path: h.Path})
	}
	if _, err := l.SetHiddenFolders(t.Context(), hide); err != nil {
		t.Fatal(err)
	}
}

// residentMemory is this process's resident memory, what of it is files
// mapped (the program's code) and what is its own, where the system says
// (Linux).
func residentMemory() (string, bool) {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return "", false
	}
	kb := map[string]int64{}
	for line := range strings.SplitSeq(string(b), "\n") {
		if k, rest, ok := strings.Cut(line, ":"); ok && (strings.HasPrefix(k, "Rss") || k == "VmRSS") {
			kb[k], _ = strconv.ParseInt(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), "kB")), 10, 64)
		}
	}
	return fmt.Sprintf("%d MB resident: %d MB its own, %d MB of files mapped", kb["VmRSS"]>>10, kb["RssAnon"]>>10, kb["RssFile"]>>10), kb["VmRSS"] > 0
}
