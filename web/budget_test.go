package web

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/instance"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/store"
	"github.com/doatech/modelgrimoire/internal/testlibrary"
)

// The app's budgets with a large library (docs/performance.md, "Budgets"),
// measured on the real program over a data folder holding the generated
// library of 20,000 models, scanned: the release build's size, start to
// listening, start to the library painted, scrolling the Library's rows,
// typing in Filter and in Search, API reads, memory idle.
// Each number is logged; a test fails only on a gross miss, as a shared
// runner is no measure of the reference PC.

// scannedDataFolder makes the generated library and a data folder whose
// database holds it, scanned, as the app leaves it.
func scannedDataFolder(t *testing.T, models int) (data string, listed int) {
	t.Helper()
	dir := t.TempDir()
	// MG_KEEP names an empty folder to make them in and leave them, for the
	// app to be run over by hand and profiled (performance.md, "Measuring").
	if keep := os.Getenv("MG_KEEP"); keep != "" {
		dir = keep
	}
	lib, err := testlibrary.Make(filepath.Join(dir, "library"), testlibrary.Options{Models: models, Seed: 1})
	if err != nil {
		t.Fatal(err)
	}
	data = filepath.Join(dir, "data")
	if err := os.MkdirAll(data, 0o755); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	db, err := store.Open(t.Context(), filepath.Join(data, "grimoire.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	hub := events.New("budget")
	runner, err := jobs.New(t.Context(), db, hub, log)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	ran := make(chan struct{})
	go func() {
		runner.Run(ctx)
		close(ran)
	}()
	defer func() {
		cancel()
		<-ran
	}()
	l := library.New(db, hub, log, library.Options{Jobs: runner, Cache: filepath.Join(data, "cache")})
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
	sub := hub.Subscribe(100000)
	defer sub.Close()
	j, err := l.Scan(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.After(15 * time.Minute); ; {
		select {
		case e := <-sub.C():
			var done jobs.Job
			if e.Type == "job.done" && json.Unmarshal(e.Data, &done) == nil && done.ID == j.ID {
				return data, lib.Listed()
			}
		case <-deadline:
			t.Fatal("the scan didn't end")
		}
	}
}

// percentile is the p-th percentile of durations.
func percentile(d []time.Duration, p float64) time.Duration {
	s := slices.Clone(d)
	slices.Sort(s)
	return s[min(len(s)-1, int(float64(len(s))*p))]
}

func TestTheAppBudget(t *testing.T) {
	if testing.Short() || os.Getenv("MG_BUDGETS") == "" || os.Getenv("MG_LARGE") == "" {
		t.Skip("a measurement over a large library; set MG_BUDGETS=1 and MG_LARGE=1")
	}
	data, listed := scannedDataFolder(t, 20000)
	bin := filepath.Join(t.TempDir(), "modelgrimoire")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	// The release build's flags (cmd/release), so what is measured is what ships.
	ldflags := "-s -w"
	if runtime.GOOS == "windows" {
		ldflags += " -H windowsgui"
	}
	build := exec.Command("go", "build", "-trimpath", "-ldflags", ldflags, "-o", bin, "../cmd/modelgrimoire")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the app: %v\n%s", err, out)
	}
	if fi, err := os.Stat(bin); err == nil {
		t.Logf("the release build for %s: %.1f MB (budget 25 MB for the Windows exe)", runtime.GOOS, float64(fi.Size())/1e6)
	}
	p := openBrowser(t) // started first: its own start isn't the app's

	// Start: the process, to its address printed (listening).
	cmd := exec.Command(bin, "-no-gui", "-data", data, "-port", "17788")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = io.Discard
	start := time.Now()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	var addr string
	lines := bufio.NewScanner(stdout)
	for lines.Scan() {
		if _, a, ok := strings.Cut(lines.Text(), "running at "); ok {
			addr = a
			break
		}
	}
	listening := time.Since(start)
	if addr == "" {
		t.Fatal("the app printed no address")
	}
	go io.Copy(io.Discard, stdout)
	// The address comes without its token down a pipe: instance.json has it.
	info, err := instance.Read(data)
	if err != nil {
		t.Fatal(err)
	}
	token := info.Token
	p.navigate(strings.TrimRight(addr, "/") + "/#token=" + token)
	p.waitWithin(`document.querySelector('.library-row[data-id] .row-name')?.textContent`, time.Minute)
	painted := time.Since(start)
	t.Logf("start: listening after %v (budget 150 ms); the library of %d models painted after %v (budget 1 s, warm)",
		listening.Round(time.Millisecond), listed, painted.Round(time.Millisecond))
	if painted > 10*time.Second {
		t.Errorf("the library was painted after %v, ten times the budget", painted)
	}
	p.waitWithin(loaded, time.Minute)

	// The scan at start ends before the rest is measured.
	u, _ := url.Parse(addr)
	base := u.Scheme + "://" + u.Host
	get := func(path string) (time.Duration, []byte) {
		t.Helper()
		req, _ := http.NewRequest("GET", base+path, nil)
		req.Header.Set("X-Grimoire-Token", token)
		start := time.Now()
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, res.StatusCode, b)
		}
		return time.Since(start), b
	}
	// A wait, not a budget: on a slow disk the start's duplicate hash of the
	// generated library's large files took 14 minutes.
	for deadline := time.Now().Add(30 * time.Minute); ; time.Sleep(200 * time.Millisecond) {
		_, b := get("/api/jobs?limit=100")
		if !strings.Contains(string(b), `"state":"running"`) && !strings.Contains(string(b), `"state":"queued"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the jobs at start didn't end: %.2000s", b)
		}
	}

	// Ten saved views, counted after the library changes, never on the read
	// (review finding 18).
	for i, q := range []string{"", "moon", "kind:lora base:sdxl moon", "unused:90d", "is:duplicate", "has:triggers",
		"-kind:lora cafe", "state:update|missing|unidentified", "size:>4gb", "is:favourite"} {
		body, _ := json.Marshal(map[string]any{"name": fmt.Sprintf("View %d", i), "query": q})
		req, _ := http.NewRequest("POST", base+"/api/views", strings.NewReader(string(body)))
		req.Header.Set("X-Grimoire-Token", token)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusCreated {
			t.Fatalf("adding a view: %d", res.StatusCode)
		}
	}

	// Scrolling the Library's rows: a screen's height a frame, as a flick
	// of the wheel does, with the frames' times and the rows in the page.
	// Twice: the first time each window of rows is read as it comes into
	// view and the rows are drawn blank, then filled; the second, the rows
	// are there and every frame draws a screen of them. The browser's own
	// count of the time it styled and laid out is logged with the frames.
	p.call("Performance.enable", nil)
	styled := func() (ms float64) {
		var got struct {
			Metrics []struct {
				Name  string
				Value float64
			}
		}
		json.Unmarshal(p.call("Performance.getMetrics", nil), &got)
		for _, m := range got.Metrics {
			if m.Name == "RecalcStyleDuration" || m.Name == "LayoutDuration" {
				ms += 1000 * m.Value
			}
		}
		return ms
	}
	for _, pass := range []string{"scrolling", "scrolling again, the rows read"} {
		var scrolled struct {
			Frames, Rows, Late int
			Mean, Slowest      float64
		}
		before := styled()
		p.eval(`new Promise((resolve) => {
			const s = document.querySelector('.library-list');
			s.scrollTop = 0;
			const times = [];
			let rows = 0;
			const step = (now) => {
				times.push(now);
				rows = Math.max(rows, s.querySelectorAll('.row').length);
				if (times.length > 240 || s.scrollTop + s.clientHeight >= s.scrollHeight) {
					const gaps = times.slice(1).map((t, i) => t - times[i]);
					resolve({ frames: gaps.length, rows, late: gaps.filter((g) => g > 20).length, mean: gaps.reduce((a, b) => a + b) / gaps.length, slowest: Math.max(...gaps) });
					return;
				}
				s.scrollTop += s.clientHeight;
				requestAnimationFrame(step);
			};
			requestAnimationFrame(step);
		})`, &scrolled)
		work := (styled() - before) / float64(max(1, scrolled.Frames))
		t.Logf("%s: %d frames, %.1f ms a frame on average (%.0f a second), %d over 20 ms, the slowest %.1f ms; style and layout %.1f ms a frame; at most %d rows in the page (budget 60 a second, 80 rows)",
			pass, scrolled.Frames, scrolled.Mean, 1000/scrolled.Mean, scrolled.Late, scrolled.Slowest, work, scrolled.Rows)
		if scrolled.Frames < 120 {
			t.Errorf("the list reached its end after %d frames: it didn't hold the library", scrolled.Frames)
		}
		if scrolled.Rows > 80 {
			t.Errorf("%d rows in the page as the list scrolled; at most 80", scrolled.Rows)
		}
		if scrolled.Mean > 10*1000.0/60 {
			t.Errorf("scrolling took %.1f ms a frame, ten times the budget", scrolled.Mean)
		}
	}

	// Typing in Filter's query, and in Search: from the keys to the screen.
	p.eval(`document.querySelector('.library-filter').click(), true`, nil)
	p.waitFor(`document.activeElement?.classList.contains('filter-find')`)
	p.eval(`document.querySelector('.filter-query input').focus(), true`, nil)
	words := `document.querySelector('.panel-bar-words').textContent`
	var was string
	p.eval(words, &was)
	typed := time.Now()
	p.typeText("moon")
	p.waitFor(words + ` !== ` + jsString(was))
	filter := time.Since(typed)
	p.press("Esc")
	p.press("Ctrl+F")
	p.waitFor(`document.activeElement?.classList.contains('search-input')`)
	typed = time.Now()
	p.typeText("lake")
	p.waitFor(`[...document.querySelectorAll('.search-label')].some((g) => g.textContent.startsWith('Models'))`)
	search := time.Since(typed)
	p.press("Esc")
	t.Logf("typing: Filter's results after %v, Search's models after %v (budget 100 ms from the last key)",
		filter.Round(time.Millisecond), search.Round(time.Millisecond))
	if max(filter, search) > time.Second {
		t.Errorf("typing took %v and %v to show, ten times the budget", filter, search)
	}

	// API reads that don't touch the network: the 99th percentile.
	var w struct{ Items []struct{ ID int64 } }
	_, b := get("/api/models?q=kind:lora&limit=50")
	json.Unmarshal(b, &w)
	paths := []string{"/api/models", "/api/models?q=moon", "/api/models?q=kind:lora%20base:sdxl%20sort:-size", "/api/models?q=is:duplicate",
		"/api/models?q=sort:name&offset=10000", "/api/tree", "/api/views", "/api/collections", "/api/search?q=moon",
		"/api/search?q=ml&scope=models", "/api/jobs", "/api/settings", "/api/roots", "/api/ui-state"}
	for _, m := range w.Items[:min(10, len(w.Items))] {
		id := strconv.FormatInt(m.ID, 10)
		paths = append(paths, "/api/models/"+id, "/api/models/"+id+"/header", "/api/models/"+id+"/files", "/api/models/"+id+"/versions",
			"/api/models/"+id+"/pictures")
	}
	var took, views []time.Duration
	slowest := map[time.Duration]string{}
	for range 5 {
		for _, path := range paths {
			d, _ := get(path)
			took = append(took, d)
			slowest[d] = path
		}
	}
	for range 100 {
		d, _ := get("/api/views")
		views = append(views, d)
	}
	t.Logf("GET /api/views with 10 saved views: 99th percentile %v (budget 50 ms)", percentile(views, 0.99).Round(10*time.Microsecond))
	p99 := percentile(took, 0.99)
	t.Logf("API reads: %d, 99th percentile %v, slowest %v (%s; budget 50 ms)", len(took), p99.Round(10*time.Microsecond),
		slices.Max(took).Round(10*time.Microsecond), slowest[slices.Max(took)])
	if p99 > 500*time.Millisecond {
		t.Errorf("the API's 99th percentile is %v, ten times the budget", p99)
	}

	// Memory, idle with the large library.
	time.Sleep(5 * time.Second)
	if mem, ok := rss(cmd.Process.Pid); ok {
		t.Logf("memory idle with %d models: %d MB resident (budget 70 MB)", listed, mem>>20)
		if mem > 700<<20 {
			t.Errorf("the app holds %d MB idle, ten times the budget", mem>>20)
		}
	} else {
		t.Log("memory: this system doesn't say a process's resident memory here; measured by hand on the reference PC")
	}
	noConsoleErrors(t, p)
}
