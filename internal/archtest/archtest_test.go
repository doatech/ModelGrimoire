// Package archtest checks the architecture's rules (docs/architecture.md,
// "Packages" and "Dependencies") against the code: layers, the same-layer edges
// allowed, the modules allowed outside the standard library, and the imports and
// calls kept to one place. It has no code of its own, only this test.
package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const module = "github.com/doatech/modelgrimoire"

// layers places every package. A package may import packages of a lower layer,
// and of its own layer only through an edge listed in sameLayer.
var layers = map[string]int{
	"internal/apperr":   0,
	"internal/safepath": 0,
	"internal/fsx":      0,
	"internal/version":  0,
	"web":               0,

	"internal/home":     1,
	"internal/instance": 1,
	"internal/logging":  1,
	"internal/secrets":  1,
	"internal/settings": 1,
	"internal/store":    1,
	"internal/events":   1,
	"internal/httpx":    1,

	"internal/classify": 2,
	"internal/layout":   2,
	"internal/query":    2,

	"internal/hashing":            3,
	"internal/sidecar":            3,
	"internal/polite":             3,
	"internal/source":             3,
	"internal/source/civitai":     3,
	"internal/source/huggingface": 3,
	"internal/source/modelscope":  3,
	"internal/source/direct":      3,
	"internal/transfer":           3,
	"internal/previews":           3,
	"internal/testserver":         3,
	"internal/testlibrary":        3,

	"internal/jobs":     4,
	"internal/library":  4,
	"internal/queue":    4,
	"internal/tend":     4,
	"internal/workflow": 4,
	"internal/comfy":    4,
	"internal/export":   4,

	"internal/server":     5,
	"internal/desktop":    5,
	"internal/selfupdate": 5,
	"internal/mcp":        5,

	"internal/app": 6,

	"cmd/modelgrimoire": 7,
	"cmd/release":       7,

	"internal/archtest": 8,
}

var sameLayer = map[string][]string{
	"internal/classify":           {"internal/layout"},
	"internal/source/civitai":     {"internal/source", "internal/polite"},
	"internal/source/huggingface": {"internal/source", "internal/polite"},
	"internal/source/modelscope":  {"internal/source", "internal/polite"},
	"internal/source/direct":      {"internal/source", "internal/polite"},
	"internal/source":             {"internal/polite"},
	"internal/testlibrary":        {"internal/sidecar"},
	"internal/queue":              {"internal/library", "internal/jobs"},
	"internal/tend":               {"internal/library", "internal/queue", "internal/jobs"},
	"internal/workflow":           {"internal/library", "internal/queue", "internal/jobs", "internal/comfy"},
	"internal/export":             {"internal/library", "internal/queue", "internal/jobs"},
	"internal/library":            {"internal/jobs"},
	"internal/server":             {"internal/selfupdate"},
	"internal/comfy":              {"internal/jobs"},
}

// onlyIn lists imports allowed in a few packages only.
var onlyIn = map[string][]string{
	"modernc.org/sqlite": {"internal/store"},
	"os/exec":            {"internal/desktop", "internal/selfupdate", "cmd/release"},
	"unsafe":             {"internal/desktop", "internal/fsx", "internal/secrets"},
}

// pure packages read values and readers, never the system.
var pure = []string{"internal/classify", "internal/layout", "internal/query"}
var impure = []string{"os", "os/exec", "net", "net/http", "io/fs", "path/filepath", "syscall", "unsafe"}

// cmdMayImport keeps the command thin.
var cmdMayImport = []string{"internal/app", "internal/version"}

// modules lists the only modules outside the standard library the code may
// import, tests included (docs/architecture.md, "Dependencies").
var modules = []string{"golang.org/x/sys", "modernc.org/sqlite"}

type goFile struct {
	pkg     string // "internal/server"
	name    string // file name
	test    bool
	ast     *ast.File
	imports []string
}

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}

func parseAll(t *testing.T) []goFile {
	t.Helper()
	return parseTree(t, repoRoot(t))
}

// parseTree parses the Go files under root the go tool builds: not those in
// testdata, nor in a folder or file whose name starts with _ or ., which it
// ignores (a scratch _dir isn't a package).
func parseTree(t *testing.T, root string) []goFile {
	t.Helper()
	var files []goFile
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if p != root && (ignored(name) || name == "testdata" || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || ignored(d.Name()) {
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, filepath.Dir(p))
		gf := goFile{pkg: filepath.ToSlash(rel), name: filepath.Base(p), test: strings.HasSuffix(p, "_test.go"), ast: f}
		for _, imp := range f.Imports {
			v, _ := strconv.Unquote(imp.Path.Value)
			gf.imports = append(gf.imports, v)
		}
		files = append(files, gf)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no Go files found")
	}
	return files
}

func ignored(name string) bool { return strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".") }

// The walk takes what the go tool builds, and skips what it ignores.
func TestTheWalkSkipsWhatTheGoToolIgnores(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"internal/kept/kept.go", "internal/kept/_old.go", "internal/kept/.swap.go",
		"_scratch/scratch.go", ".cache/cache.go", "internal/kept/testdata/data.go"} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("package x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	for _, f := range parseTree(t, root) {
		got = append(got, f.pkg+"/"+f.name)
	}
	if len(got) != 1 || got[0] != "internal/kept/kept.go" {
		t.Fatalf("parsed %q, want only internal/kept/kept.go", got)
	}
}

func TestEveryPackageHasALayer(t *testing.T) {
	for _, f := range parseAll(t) {
		if _, ok := layers[f.pkg]; !ok {
			t.Errorf("%s has no layer: add it to the table in this test and to docs/architecture.md", f.pkg)
		}
	}
}

func TestImportsFollowTheLayers(t *testing.T) {
	for _, f := range parseAll(t) {
		if f.test {
			continue // tests may import helpers from anywhere below the app
		}
		from, ok := layers[f.pkg]
		if !ok {
			continue
		}
		for _, imp := range f.imports {
			if !strings.HasPrefix(imp, module+"/") {
				continue
			}
			to := strings.TrimPrefix(imp, module+"/")
			toLayer, ok := layers[to]
			switch {
			case !ok:
				t.Errorf("%s/%s imports %s, which has no layer", f.pkg, f.name, to)
			case toLayer > from:
				t.Errorf("%s/%s (layer %d) imports %s (layer %d): imports go down the layers", f.pkg, f.name, from, to, toLayer)
			case toLayer == from && !slices.Contains(sameLayer[f.pkg], to):
				t.Errorf("%s/%s imports %s in the same layer; allowed edges are in sameLayer", f.pkg, f.name, to)
			}
		}
	}
}

func TestRestrictedImports(t *testing.T) {
	for _, f := range parseAll(t) {
		if f.test {
			continue
		}
		for _, imp := range f.imports {
			allowed, restricted := onlyIn[imp]
			if restricted && !slices.Contains(allowed, f.pkg) {
				t.Errorf("%s/%s imports %s, allowed only in %v", f.pkg, f.name, imp, allowed)
			}
			if imp == "unsafe" && !strings.HasSuffix(f.name, "_windows.go") {
				t.Errorf("%s/%s imports unsafe outside a _windows.go file", f.pkg, f.name)
			}
			if slices.Contains(pure, f.pkg) && slices.Contains(impure, imp) {
				t.Errorf("%s/%s imports %s; layer-2 packages stay pure", f.pkg, f.name, imp)
			}
			if f.pkg == "cmd/modelgrimoire" && strings.HasPrefix(imp, module+"/") &&
				!slices.Contains(cmdMayImport, strings.TrimPrefix(imp, module+"/")) {
				t.Errorf("the command imports %s; it should only call the app", imp)
			}
		}
	}
}

func TestOnlyListedModules(t *testing.T) {
	for _, f := range parseAll(t) {
		for _, imp := range f.imports {
			first, _, _ := strings.Cut(imp, "/")
			if !strings.Contains(first, ".") || strings.HasPrefix(imp, module+"/") {
				continue // the standard library, or our own
			}
			listed := slices.ContainsFunc(modules, func(m string) bool {
				return imp == m || strings.HasPrefix(imp, m+"/")
			})
			if !listed {
				t.Errorf("%s/%s imports %s: use the standard library, or add the module to docs/architecture.md, docs/decisions.md and this test", f.pkg, f.name, imp)
			}
		}
	}
}

// selector reports calls like http.Get or uses like http.DefaultClient, given
// the file's local name for net/http.
func selectors(f goFile, importPath string) map[string][]token.Pos {
	local := path.Base(importPath)
	found := false
	for _, imp := range f.ast.Imports {
		if v, _ := strconv.Unquote(imp.Path.Value); v == importPath {
			found = true
			if imp.Name != nil {
				local = imp.Name.Name
			}
		}
	}
	out := map[string][]token.Pos{}
	if !found {
		return out
	}
	ast.Inspect(f.ast, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == local {
				out[sel.Sel.Name] = append(out[sel.Sel.Name], sel.Pos())
			}
		}
		return true
	})
	return out
}

func TestHTTPClientsComeFromHttpx(t *testing.T) {
	banned := []string{"DefaultClient", "DefaultTransport", "Get", "Head", "Post", "PostForm", "Client", "Transport"}
	for _, f := range parseAll(t) {
		if f.test || f.pkg == "internal/httpx" {
			continue
		}
		for name := range selectors(f, "net/http") {
			if slices.Contains(banned, name) {
				t.Errorf("%s/%s uses http.%s; build clients in internal/httpx", f.pkg, f.name, name)
			}
		}
	}
}

func TestPurePackagesDontReadTheClock(t *testing.T) {
	for _, f := range parseAll(t) {
		if f.test || !slices.Contains(pure, f.pkg) {
			continue
		}
		if uses := selectors(f, "time"); len(uses["Now"]) > 0 || len(uses["Since"]) > 0 {
			t.Errorf("%s/%s reads the clock; pass the time in", f.pkg, f.name)
		}
	}
}

func TestNoInitFunctions(t *testing.T) {
	for _, f := range parseAll(t) {
		if f.test {
			continue
		}
		for _, d := range f.ast.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "init" {
				t.Errorf("%s/%s has an init function; pass dependencies to constructors instead", f.pkg, f.name)
			}
		}
	}
}
