package comfy

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/layout"
)

// folders resolves an extra paths file against dir and lists what it names as
// "section key path", the path relative to dir when inside it.
func folders(t *testing.T, dir string, text string, e env) []string {
	t.Helper()
	secs, err := parseExtraPaths([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	named, _ := resolveExtra(dir, secs, e)
	var out []string
	for _, n := range named {
		p := n.Path
		if rel, err := filepath.Rel(dir, p); err == nil && filepath.IsLocal(rel) {
			p = filepath.ToSlash(rel)
		}
		out = append(out, n.Section+" "+n.Key+" "+p)
	}
	return out
}

func wantLines(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("got:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

var noEnv = env{lookup: func(string) (string, bool) { return "", false }}

func TestReadsComfyUIsExample(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "extra_model_paths.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	const sd = "path/to/stable-diffusion-webui/"
	wantLines(t, folders(t, dir, string(b), noEnv),
		"a111 checkpoints "+sd+"models/Stable-diffusion",
		"a111 configs "+sd+"models/Stable-diffusion",
		"a111 vae "+sd+"models/VAE",
		"a111 loras "+sd+"models/Lora",
		"a111 loras "+sd+"models/LyCORIS",
		"a111 upscale_models "+sd+"models/ESRGAN",
		"a111 upscale_models "+sd+"models/RealESRGAN",
		"a111 upscale_models "+sd+"models/SwinIR",
		"a111 embeddings "+sd+"embeddings",
		"a111 hypernetworks "+sd+"models/hypernetworks",
		"a111 controlnet "+sd+"models/ControlNet",
	)
}

func TestReadsComfyUIDesktopsConfig(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "extra_models_config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	dir, base := t.TempDir(), t.TempDir()
	got := folders(t, dir, strings.Replace(string(b), "BASE", base, 1), noEnv)
	if len(got) != 34 {
		t.Fatalf("%d folders, want 34:\n%s", len(got), strings.Join(got, "\n"))
	}
	for _, want := range []string{
		"comfyui_desktop checkpoints " + filepath.Join(base, "models", "checkpoints"),
		"comfyui_desktop loras " + filepath.Join(base, "models", "loras"),
		"comfyui_desktop download_model_base " + filepath.Join(base, "models"),
	} {
		if !slices.Contains(got, want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestReadsAHandWrittenFile(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	e := env{home: home, lookup: func(k string) (string, bool) {
		if k == "MODELS" {
			return filepath.Join(dir, "drive"), true
		}
		return "", false
	}}
	text := "\ufeff---\r\n" + `# my models
comfyui:   # the main one
    base_path: "~/AI"
    is_default: true
    checkpoints: 'checkpoints # not a comment'   # a comment
    loras: |
        loras

        "loras/quoted stays"
    vae: vae # trailing comment

shared:
  base_path: '%MODELS%/models'
  'text_encoders': text encoders
  clip: "clip/it''s\\fine"
  unset:
"empty section":
`
	wantLines(t, folders(t, dir, text, e),
		"comfyui checkpoints home/AI/checkpoints # not a comment",
		"comfyui loras home/AI/loras",
		`comfyui loras home/AI/"loras/quoted stays"`,
		"comfyui vae home/AI/vae",
		"shared text_encoders drive/models/text encoders",
		"shared clip drive/models/"+filepath.ToSlash(`clip/it''s\fine`), // a backslash is Windows' separator
	)

	// A %VAR% that isn't set stays as written, from the file's folder.
	wantLines(t, folders(t, dir, "s:\n  base_path: '%NOPE%'\n  loras: x\n", e), "s loras %NOPE%/x")
}

func TestRefusesMoreYAMLThanTheFilesUse(t *testing.T) {
	for name, text := range map[string]string{
		"a tab indent":        "a:\n\tloras: x\n",
		"a key at the top":    "a: x\n",
		"no section":          "  loras: x\n",
		"a nested mapping":    "a:\n  loras:\n    sub: x\n",
		"uneven keys":         "a:\n  loras: x\n    vae: y\n",
		"a sequence":          "a:\n  - x\n",
		"a sequence value":    "a:\n  loras: - x\n",
		"a flow list":         "a:\n  loras: [x, y]\n",
		"a flow map":          "a:\n  loras: {x: y}\n",
		"a folded block":      "a:\n  loras: >\n    x\n",
		"an anchor":           "a:\n  loras: &x y\n",
		"an alias":            "a:\n  loras: *x\n",
		"a tag":               "a:\n  loras: !!str x\n",
		"an open quote":       "a:\n  loras: 'x\n",
		"text after a quote":  "a:\n  loras: 'x' y\n",
		"a bad escape":        "a:\n  loras: \"C:\\models\"\n",
		"a key in a value":    "a:\n  loras: x: y\n",
		"no colon":            "a:\n  loras\n",
		"a multi-line plain":  "a:\n  loras: x\n   y\n",
		"a block's indicator": "a:\n  loras: |2\n    x\n",
		"too large":           "a:\n  loras: " + strings.Repeat("x", maxExtraPaths) + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			if secs, err := parseExtraPaths([]byte(text)); err == nil {
				t.Fatalf("read as %+v", secs)
			}
		})
	}
}

func TestARelativePathMustStayInItsFolder(t *testing.T) {
	dir := t.TempDir()
	abs := filepath.Join(t.TempDir(), "elsewhere")
	text := fmt.Sprintf(`inside:
    loras: models/loras
    vae: ../outside/vae
    checkpoints: %s
based:
    base_path: sub
    loras: ../../escapes
    vae: ok
left:
    base_path: ../up
    loras: models/loras
    checkpoints: %s
`, yamlQuote(abs), yamlQuote(abs))
	secs, err := parseExtraPaths([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	named, dropped := resolveExtra(dir, secs, noEnv)
	var got []string
	for _, n := range named {
		got = append(got, n.Section+" "+n.Path)
	}
	wantLines(t, got,
		"inside "+filepath.Join(dir, "models", "loras"),
		"inside "+abs,
		"based "+filepath.Join(dir, "sub", "ok"),
		"left "+abs, // a full path is used as it is
	)
	wantLines(t, dropped, "../outside/vae", "../../escapes", "../up", "models/loras")
}

// Of the full paths Windows takes, only one on a drive's letter is read from
// another app's file: a share and a device path, which can name one, have
// none.
func TestAShareIsToldFromADriveByItsPath(t *testing.T) {
	cases := []struct {
		name, path string
		drive      bool
	}{
		{"a drive", `C:\ComfyUI\models`, true},
		{"a drive, forward slashes", `d:/AI/models`, true},
		{"a drive the person mapped", `Z:\models`, true},
		{"a share", `\\host\share\models`, false},
		{"a share, forward slashes", `//host/share/models`, false},
		{"a share by its address", `\\192.168.1.9\share\models`, false},
		{"a share as a device path", `\\?\UNC\host\share\models`, false},
		{"a share as an NT path", `\??\UNC\host\share\models`, false},
		{"a device", `\\.\pipe\models`, false},
		{"a drive as a device path", `\\?\C:\models`, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := onLetter(c.path); got != c.drive {
				t.Errorf("onLetter(%s) = %v", c.path, got)
			}
			if onShare(c.path) != (runtime.GOOS == "windows" && !c.drive) {
				t.Errorf("onShare(%s) = %v on %s", c.path, onShare(c.path), runtime.GOOS)
			}
		})
	}
}

// extraPC is a fake PC with a ComfyUI install and its extra paths file.
func extraPC(t *testing.T, yaml string) *pc {
	p := newPC(t)
	p.file("home/ComfyUI/main.py", 1)
	p.dirs("home/ComfyUI/models/checkpoints")
	p.file("home/ComfyUI/extra_model_paths.yaml", 0)
	if err := os.WriteFile(p.path("home/ComfyUI/extra_model_paths.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestOffersTheFoldersExtraPathsName(t *testing.T) {
	p := extraPC(t, "")
	p.dirs("E/AI/models/Stable-diffusion", "E/AI/models/Lora", "E/AI/embeddings", "home/ComfyUI/shared/loras")
	p.file("E/AI/models/Lora/moon.safetensors", 4)
	os.WriteFile(p.path("home/ComfyUI/extra_model_paths.yaml"), []byte(fmt.Sprintf(`a111:
    base_path: %s
    checkpoints: models/Stable-diffusion
    loras: |
        models/Lora
        models/LyCORIS
    embeddings: embeddings
    custom_nodes: extensions
mine:
    loras: shared/loras
    vae: ../../E/AI/models/VAE
again:
    base_path: models
    checkpoints: checkpoints
`, yamlQuote(p.path("E/AI")))), 0o644)
	wantFound(t, p.find(),
		"ComfyUI | home/ComfyUI/models | comfyui | 0 | 0",
		"a111 [extra_model_paths.yaml] | E/AI/models | forge | 1 | 4",
		"mine [extra_model_paths.yaml] | home/ComfyUI/shared | comfyui | 0 | 0",
	)
}

func TestComfyUIDesktopsExtraPathsAreRead(t *testing.T) {
	p := newPC(t)
	p.dirs("D/ComfyUI/models/checkpoints", "F/models/loras")
	p.json("appdata/ComfyUI/config.json", map[string]any{"basePath": p.path("D/ComfyUI")})
	b, err := os.ReadFile(filepath.Join("testdata", "extra_models_config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(b), "BASE", p.path("D/ComfyUI"), 1) + "more:\n  base_path: " + yamlQuote(p.path("F")) + "\n  loras: models/loras\n"
	p.file("appdata/ComfyUI/extra_models_config.yaml", 0)
	os.WriteFile(p.path("appdata/ComfyUI/extra_models_config.yaml"), []byte(text), 0o644)
	wantFound(t, p.find(),
		"ComfyUI Desktop | D/ComfyUI/models | comfyui | 0 | 0",
		"more [extra_models_config.yaml] | F/models | comfyui | 0 | 0",
	)
	rd := New(p.places, slog.New(slog.DiscardHandler)).Reading(context.Background())
	wantLines(t, rd.Files, p.path("appdata/ComfyUI/extra_models_config.yaml"))
}

func TestABrokenExtraPathsFileIsSkippedWithALogLine(t *testing.T) {
	p := extraPC(t, "a111:\n  loras: [x]\n")
	var log bytes.Buffer
	f := New(p.places, slog.New(slog.NewTextHandler(&log, nil)))
	if got := f.Installs(context.Background()); len(got) != 1 {
		t.Fatalf("found %+v", got)
	}
	if !strings.Contains(log.String(), "extra model paths") || !strings.Contains(log.String(), "extra_model_paths.yaml") {
		t.Fatalf("log: %s", log.String())
	}
}

func TestReadingSaysWhichFoldersComfyUIReads(t *testing.T) {
	p := extraPC(t, "")
	p.dirs("E/models/loras", "F/models/loras", "G/models/Lora")
	os.WriteFile(p.path("home/ComfyUI/extra_model_paths.yaml"), []byte("x:\n  loras: "+yamlQuote(p.path("E/models/loras"))+"\n"), 0o644)
	rd := New(p.places, slog.New(slog.DiscardHandler)).Reading(context.Background())
	for folder, want := range map[string]bool{
		"home/ComfyUI/models": true,  // the install's own
		"HOME/comfyui/Models": true,  // in any case
		"E/models":            true,  // holds a folder its file names
		"E":                   true,  // so does this
		"F/models":            false, // named nowhere
		"home/ComfyUI":        false, // not its models folder
	} {
		if got := rd.Reads(p.path(folder)); got != want {
			t.Errorf("Reads(%s) = %v, want %v", folder, got, want)
		}
	}
	wantLines(t, rd.Files, p.path("home/ComfyUI/extra_model_paths.yaml"))
	if w, ok := rd.Workflows(p.path("HOME/ComfyUI/models")); !ok || w != p.path("home/ComfyUI/user/default/workflows") {
		t.Errorf("workflows %q %v", w, ok)
	}
	if _, ok := rd.Workflows(p.path("E/models")); ok {
		t.Error("a folder its file names has ComfyUI's workflows")
	}
}

func TestASnippetMakesComfyUIReadTheFolder(t *testing.T) {
	p := newPC(t)
	p.dirs("G/My models/Stable-diffusion", "G/My models/Lora", "G/My models/LyCORIS", "G/My models/VAE", "G/My models/.cache", "G/My models/other", "G/My models/notes")
	folder := p.path("G/My models")
	s := Snippet("D: models #1", folder, layout.ComfyUI)
	name := sectionName("D: models #1", folder)
	if !regexp.MustCompile(`^model_grimoire_d_models_1_[0-9a-f]{6}$`).MatchString(name) || !strings.HasPrefix(s, name+":\n    base_path: '") {
		t.Fatalf("snippet:\n%s", s)
	}
	got := folders(t, t.TempDir(), s, noEnv)
	at := func(rel string) string { return filepath.Join(folder, rel) }
	wantLines(t, got,
		name+" checkpoints "+at("Stable-diffusion"),
		name+" diffusion_models "+at("Stable-diffusion"),
		name+" loras "+at("Lora"),
		name+" loras "+at("LyCORIS"),
		name+" vae "+at("VAE"),
	)

	// A folder with no kind folders yet gets its layout's.
	empty := p.path("H/it's empty")
	p.dirs("H/it's empty")
	got = folders(t, t.TempDir(), Snippet("", empty, layout.Forge), noEnv)
	en := sectionName("", empty)
	if len(got) != 17 || got[0] != en+" checkpoints "+filepath.Join(empty, "Stable-diffusion") || !slices.Contains(got, en+" upscale_models "+filepath.Join(empty, "ESRGAN")) {
		t.Fatalf("got:\n%s", strings.Join(got, "\n"))
	}
}

func FuzzParseExtraPaths(f *testing.F) {
	for _, name := range []string{"extra_model_paths.example.yaml", "extra_models_config.yaml"} {
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Add([]byte("a:\n  loras: |\n    x\n  vae: 'y'\n"))
	f.Add([]byte("a:\n  k: \"C:\\\\x\" # c\n"))
	dir := f.TempDir()
	f.Fuzz(func(t *testing.T, b []byte) {
		secs, err := parseExtraPaths(b)
		if err != nil {
			return
		}
		named, _ := resolveExtra(dir, secs, noEnv)
		for _, n := range named {
			if !filepath.IsAbs(n.Path) {
				t.Fatalf("%q isn't a full path", n.Path)
			}
		}
	})
}

// The review of #100 found these; each failed before its fix.

func TestAFileOfManyKeysIsRefusedQuickly(t *testing.T) {
	var b strings.Builder
	b.WriteString("s:\n")
	for i := 0; b.Len() < maxExtraPaths-64; i++ {
		fmt.Fprintf(&b, "  k%d: d%d/x\n", i, i)
	}
	start := time.Now()
	if _, err := parseExtraPaths([]byte(b.String())); err == nil {
		t.Error("read")
	}
	var empty strings.Builder
	for i := 0; empty.Len() < maxExtraPaths-64; i++ {
		fmt.Fprintf(&empty, "s%d:\n", i)
	}
	if _, err := parseExtraPaths([]byte(empty.String())); err == nil {
		t.Error("empty sections read")
	}
	// At the caps, a file is read and offered in step with its size.
	var most strings.Builder
	for s := range 10 {
		fmt.Fprintf(&most, "s%d:\n", s)
		for k := range 99 {
			fmt.Fprintf(&most, "  k%d: /d%d/e%d/x\n", k, s, k)
		}
	}
	p := extraPC(t, most.String())
	p.find()
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("took %v", d)
	}
}

func TestCustomNodesAreNoModelsComfyUIReads(t *testing.T) {
	p := extraPC(t, "")
	p.dirs("E/AI/Lora", "E/AI/custom_nodes")
	os.WriteFile(p.path("home/ComfyUI/extra_model_paths.yaml"), []byte("nodes:\n  custom_nodes: "+yamlQuote(p.path("E/AI/custom_nodes"))+"\n"), 0o644)
	if New(p.places, slog.New(slog.DiscardHandler)).Reading(context.Background()).Reads(p.path("E/AI")) {
		t.Error("a folder of custom nodes alone is read for models")
	}
}

func TestTwoSnippetsPastedAreBothRead(t *testing.T) {
	p := extraPC(t, "")
	p.dirs("E/one/Lora", "E/two/Lora")
	one, two := p.path("E/one"), p.path("E/two")
	text := Snippet("Модели", one, layout.Forge) + Snippet("模型", two, layout.Forge)
	os.WriteFile(p.path("home/ComfyUI/extra_model_paths.yaml"), []byte(text), 0o644)
	rd := New(p.places, slog.New(slog.DiscardHandler)).Reading(context.Background())
	if !rd.Reads(one) || !rd.Reads(two) {
		t.Errorf("reads %v %v:\n%s", rd.Reads(one), rd.Reads(two), text)
	}
}

func TestAFolderNotOfferedLeavesTheNextOne(t *testing.T) {
	p := extraPC(t, "")
	p.dirs("E/AI/models/sd", "E/AI/models/my-loras", "E/AI/embeddings")
	os.WriteFile(p.path("home/ComfyUI/extra_model_paths.yaml"), []byte("mine:\n  base_path: "+yamlQuote(p.path("E/AI"))+
		"\n  checkpoints: models/sd\n  loras: models/my-loras\n  embeddings: embeddings\n"), 0o644)
	wantFound(t, p.find(),
		"ComfyUI | home/ComfyUI/models | comfyui | 0 | 0",
		"mine [extra_model_paths.yaml] | E/AI | comfyui | 0 | 0",
	)
}
