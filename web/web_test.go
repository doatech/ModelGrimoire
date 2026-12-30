package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// Static rules for the UI's files (docs/security.md, "The UI"; docs/frontend.md, "CSS").
var (
	bannedJS      = regexp.MustCompile(`\binnerHTML\b|\bouterHTML\b|insertAdjacentHTML|document\.write|\beval\s*\(|\bnew\s+Function\b|set(Timeout|Interval)\s*\(\s*['"\x60]|setAttribute\s*\(\s*['"]on|\.on[a-z]+\s*=\s*['"\x60]`)
	colourLiteral = regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b|\b(rgb|rgba|hsl|hsla|hwb|lab|lch|oklab|oklch)\(`)
	important     = regexp.MustCompile(`!important`)
	inlineStyle   = regexp.MustCompile(`\sstyle\s*=|<style\b`)
	inlineHandler = regexp.MustCompile(`\son[a-z]+\s*=`)
)

func walkUI(t *testing.T, fn func(name, body string)) {
	t.Helper()
	err := fs.WalkDir(Static(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(Static(), name)
		if err != nil {
			return err
		}
		fn(name, string(b))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestNoHTMLFromData(t *testing.T) {
	walkUI(t, func(name, body string) {
		if !strings.HasSuffix(name, ".js") {
			return
		}
		for i, line := range strings.Split(body, "\n") {
			if m := bannedJS.FindString(line); m != "" {
				t.Errorf("%s:%d uses %q; build elements with dom.h and put data in with text", name, i+1, m)
			}
		}
	})
}

func TestColoursComeFromTokens(t *testing.T) {
	walkUI(t, func(name, body string) {
		if !strings.HasSuffix(name, ".css") {
			return
		}
		for i, line := range strings.Split(body, "\n") {
			if name != "css/tokens.css" && colourLiteral.MatchString(line) {
				t.Errorf("%s:%d has a colour literal; add a token to css/tokens.css", name, i+1)
			}
			if important.MatchString(line) {
				t.Errorf("%s:%d uses !important; use the cascade layers", name, i+1)
			}
		}
	})
}

func TestHTMLHasNoInlineCode(t *testing.T) {
	walkUI(t, func(name, body string) {
		if !strings.HasSuffix(name, ".html") {
			return
		}
		for _, tag := range regexp.MustCompile(`<script\b[^>]*>`).FindAllString(body, -1) {
			if !strings.Contains(tag, " src=") {
				t.Errorf("%s has an inline script: %s", name, tag)
			}
		}
		if inlineStyle.MatchString(body) {
			t.Errorf("%s has an inline style; the CSP refuses it", name)
		}
		if inlineHandler.MatchString(body) {
			t.Errorf("%s has an inline event handler", name)
		}
	})
}

// browser finds Chrome, Chromium or Edge for the JavaScript tests.
func browser() string {
	if b := os.Getenv("CHROME_BIN"); b != "" {
		return b
	}
	var candidates []string
	if runtime.GOOS != "windows" {
		shells, _ := filepath.Glob("/opt/pw-browsers/chromium_headless_shell-*/chrome-headless-shell-*/chrome-headless-shell")
		candidates = append(candidates, shells...)
	}
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "chrome", "msedge"} {
		if p, err := exec.LookPath(name); err == nil {
			candidates = append(candidates, p)
		}
	}
	if runtime.GOOS == "windows" {
		for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LocalAppData"} {
			if base := os.Getenv(env); base != "" {
				candidates = append(candidates,
					filepath.Join(base, "Google", "Chrome", "Application", "chrome.exe"),
					filepath.Join(base, "Microsoft", "Edge", "Application", "msedge.exe"))
			}
		}
	} else {
		full, _ := filepath.Glob("/opt/pw-browsers/chromium-*/chrome-linux*/chrome")
		candidates = append(candidates, full...)
		candidates = append(candidates, "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome")
	}
	for _, c := range candidates {
		if fi, err := os.Stat(c); err == nil && !fi.IsDir() {
			return c
		}
	}
	return ""
}

type report struct {
	Status   string   `json:"status"`
	Passed   int      `json:"passed"`
	Total    int      `json:"total"`
	Failures []string `json:"failures"`
	Slow     []string `json:"slow"` // the tests that took half a second or more
}

// progress is what the page posts as each test begins.
type progress struct {
	Done     int      `json:"done"`
	Total    int      `json:"total"`
	Running  string   `json:"running"`
	Failures []string `json:"failures"`
}

// The limits on a run of the UI tests. Each test has 5 s of its own
// (runner.js) and the page posts as each begins, so only a test that blocks
// the page goes stalled without a post; the run as a whole has a limit
// with room for the suite several times over, so it never waits for ever.
const (
	startLimit = time.Minute
	stallLimit = 30 * time.Second
	runLimit   = 5 * time.Minute
)

// TestJavaScript runs test.html in a headless browser. The page posts its
// progress and result back to this test's server, so the test doesn't
// depend on how a particular browser dumps pages.
func TestJavaScript(t *testing.T) {
	bin := browser()
	if bin == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no Chrome or Edge found; CI must run the UI tests")
		}
		t.Skip("no Chrome or Edge found; set CHROME_BIN to run the UI tests")
	}
	results := make(chan report, 1)
	started := make(chan struct{}, 1)
	moved := make(chan progress, 1)
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServerFS(Static()))
	mux.HandleFunc("POST /__started", func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
	})
	mux.HandleFunc("POST /__progress", func(w http.ResponseWriter, r *http.Request) {
		var p progress
		if err := json.NewDecoder(r.Body).Decode(&p); err == nil {
			// Only the latest is kept: a post that finds one waiting takes its place.
			for {
				select {
				case moved <- p:
					return
				case old := <-moved:
					if old.Done > p.Done {
						p = old
					}
				}
			}
		}
	})
	mux.HandleFunc("POST /__report", func(w http.ResponseWriter, r *http.Request) {
		var rep report
		if err := json.NewDecoder(r.Body).Decode(&rep); err == nil {
			select {
			case results <- rep:
			default:
			}
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, bin,
		"--headless=new", "--disable-gpu", "--no-sandbox", "--no-first-run", "--no-default-browser-check", "--window-size=1440,900",
		"--user-data-dir="+t.TempDir(), srv.URL+"/test.html?report")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	stop := func() {
		cancel()
		<-exited
	}

	select {
	case <-started:
	case err := <-exited:
		t.Fatalf("%s exited before the tests started: %v\n%s", bin, err, stderr.String())
	case <-time.After(startLimit):
		stop()
		t.Fatalf("the tests didn't start in %s within %s\n%s", bin, startLimit, stderr.String())
	}
	var last progress
	sofar := func() string {
		s := fmt.Sprintf("%d of %d UI tests ended", last.Done, last.Total)
		if len(last.Failures) > 0 {
			s += fmt.Sprintf(", %d failed:\n%s", len(last.Failures), strings.Join(last.Failures, "\n"))
		}
		return s
	}
	limit := time.NewTimer(runLimit)
	defer limit.Stop()
	stall := time.NewTimer(stallLimit)
	defer stall.Stop()
	for {
		select {
		case p := <-moved:
			if p.Done >= last.Done {
				last = p
			}
			stall.Reset(stallLimit)
		case rep := <-results:
			stop()
			if len(rep.Slow) > 0 {
				t.Logf("slow UI tests:\n%s", strings.Join(rep.Slow, "\n"))
			}
			if rep.Status != "pass" || rep.Total == 0 {
				t.Fatalf("UI tests: %d of %d passed\n%s", rep.Passed, rep.Total, strings.Join(rep.Failures, "\n"))
			}
			t.Logf("%d UI tests passed in %s", rep.Total, filepath.Base(bin))
			return
		case err := <-exited:
			t.Fatalf("%s exited before reporting: %v; %s\n%s", bin, err, sofar(), stderr.String())
		case <-stall.C:
			stop()
			t.Fatalf("%q has run for %s, past its own limit: it blocks the page; %s\n%s", last.Running, stallLimit, sofar(), stderr.String())
		case <-limit.C:
			stop()
			t.Fatalf("the UI tests ran past %s, at %q; %s\n%s", runLimit, last.Running, sofar(), stderr.String())
		}
	}
}

// layerOf is the layer a JavaScript file is in (docs/frontend.md, "Layers"):
// "core", "ui", "frame" or "places/<place>", and "" for main.js and the
// tests, which may import anything.
func layerOf(name string) string {
	parts := strings.Split(name, "/")
	if len(parts) < 3 || parts[0] != "js" {
		return ""
	}
	switch parts[1] {
	case "core", "ui", "frame":
		return parts[1]
	case "places":
		return "places/" + parts[2]
	}
	return ""
}

// mayImport says whether a file in layer from may import one in layer to.
func mayImport(from, to string) bool {
	rank := map[string]int{"core": 0, "ui": 1, "frame": 2}
	if from == "" {
		return true
	}
	if strings.HasPrefix(from, "places/") {
		return to == from || rank[to] <= 2 && !strings.HasPrefix(to, "places/") && to != ""
	}
	r, ok := rank[to]
	return ok && r <= rank[from]
}

var importFrom = regexp.MustCompile(`(?m)^\s*(?:import|export)\b[^'"]*?from\s+['"]([^'"]+)['"]|^\s*import\s+['"]([^'"]+)['"]`)

// Each layer imports only the layers below it and itself, and a place
// imports no other place: a command joins them.
func TestImportsKeepTheLayers(t *testing.T) {
	seen := 0
	walkUI(t, func(name, body string) {
		if !strings.HasSuffix(name, ".js") {
			return
		}
		for _, m := range importFrom.FindAllStringSubmatch(body, -1) {
			spec := m[1] + m[2]
			if !strings.HasPrefix(spec, ".") {
				t.Errorf("%s imports %q: only the UI's own files, by a relative path", name, spec)
				continue
			}
			seen++
			to := path.Join(path.Dir(name), spec)
			if !mayImport(layerOf(name), layerOf(to)) {
				t.Errorf("%s (%s) imports %s (%s), which breaks the layers", name, layerOf(name), to, layerOf(to))
			}
		}
	})
	if seen == 0 {
		t.Fatal("no imports read")
	}
	for _, c := range []struct {
		from, to string
		ok       bool
	}{{"core", "ui", false}, {"ui", "core", true}, {"ui", "frame", false}, {"frame", "ui", true},
		{"places/library", "frame", true}, {"places/library", "places/tend", false}, {"places/tend", "places/tend", true}, {"", "places/tend", true}} {
		if mayImport(c.from, c.to) != c.ok {
			t.Errorf("mayImport(%q, %q) is %v", c.from, c.to, !c.ok)
		}
	}
}

// cssLayersOf is the cascade layers a stylesheet may write in: its folder's
// (docs/frontend.md, "Layers").
func cssLayersOf(name string) []string {
	switch {
	case name == "css/tokens.css":
		return []string{"tokens"}
	case name == "css/base.css":
		return []string{"reset", "base"}
	case strings.HasPrefix(name, "css/components/"):
		return []string{"components"}
	case strings.HasPrefix(name, "css/places/"):
		return []string{"places"}
	case name == "css/motion.css":
		return []string{"motion"}
	case name == "css/contrast.css":
		return []string{"contrast"}
	case strings.HasPrefix(name, "js/test/"):
		return []string{"places"} // the gallery's own page, after what it shows
	}
	return nil
}

var cssComment = regexp.MustCompile(`(?s)/\*.*?\*/`)

// topLevel lists a stylesheet's statements outside any block: a rule's
// prelude or an at-rule.
func topLevel(css string) []string {
	css = cssComment.ReplaceAllString(css, "")
	var out []string
	depth, start := 0, 0
	for i, r := range css {
		switch r {
		case '{':
			if depth == 0 {
				out = append(out, strings.TrimSpace(css[start:i]))
			}
			depth++
		case '}':
			depth--
			if depth == 0 {
				start = i + 1
			}
		case ';':
			if depth == 0 {
				out = append(out, strings.TrimSpace(css[start:i]))
				start = i + 1
			}
		}
	}
	return out
}

// Each stylesheet sits wholly in its folder's cascade layer, and the order
// is declared once, first, in tokens.css: a later layer wins without
// !important.
func TestStylesheetsKeepTheirLayers(t *testing.T) {
	const order = "@layer reset, tokens, base, components, places, motion, contrast"
	walkUI(t, func(name, body string) {
		if !strings.HasSuffix(name, ".css") {
			return
		}
		allowed := cssLayersOf(name)
		if allowed == nil {
			t.Errorf("%s is in no folder of a layer", name)
			return
		}
		for i, s := range topLevel(body) {
			if name == "css/tokens.css" && i == 0 {
				if s != order {
					t.Errorf("tokens.css starts with %q, not the layers' order", s)
				}
				continue
			}
			layer, ok := strings.CutPrefix(s, "@layer ")
			if !ok || !slices.Contains(allowed, layer) {
				t.Errorf("%s has %q outside its layer (%s)", name, s, strings.Join(allowed, ", "))
			}
		}
	})
	if got := topLevel("@layer a, b; @layer a { x { y: z } } .c { d: e }"); strings.Join(got, "|") != "@layer a, b|@layer a|.c" {
		t.Errorf("topLevel reads %q", got)
	}
}

// A pane that scrolls is made by one class, base.css's .scrolls, which keeps
// the room for its bar, so nothing in it moves when the bar comes or goes
// (design.md, "Visual language"; #273). No other rule makes a scroller, but
// one that keeps the room itself, as the menu does.
func TestScrollersKeepTheirGutter(t *testing.T) {
	block := regexp.MustCompile(`([^{}]*)\{([^{}]*)\}`)
	scrolls := regexp.MustCompile(`(^|[\s;])overflow(-y)?:\s*(auto|scroll)\b`)
	gutter := regexp.MustCompile(`scrollbar-gutter:\s*stable`)
	var made bool
	walkUI(t, func(name, body string) {
		if !strings.HasSuffix(name, ".css") {
			return
		}
		for _, m := range block.FindAllStringSubmatch(body, -1) {
			selector := strings.TrimSpace(m[1][strings.LastIndex(m[1], "*/")+1:])
			if name == "css/base.css" && strings.Contains(selector, ".scrolls") {
				made = made || scrolls.MatchString(m[2]) && gutter.MatchString(m[2])
				continue
			}
			if scrolls.MatchString(m[2]) && !gutter.MatchString(m[2]) {
				t.Errorf("%s: %s scrolls by a rule of its own; give its element the class scrolls", name, selector)
			}
		}
	})
	if !made {
		t.Error("base.css's .scrolls doesn't scroll with a stable gutter")
	}
}
