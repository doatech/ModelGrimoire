package comfy

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/doatech/modelgrimoire/internal/layout"
)

// pc is a fake PC under a temporary folder.
type pc struct {
	t    testing.TB
	root string
}

func newPC(t testing.TB) *pc { return &pc{t: t, root: t.TempDir()} }

func (p *pc) path(rel string) string { return filepath.Join(p.root, filepath.FromSlash(rel)) }

// file writes a file of size bytes (sparse, so a big one costs nothing).
func (p *pc) file(rel string, size int64) {
	p.t.Helper()
	name := p.path(rel)
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		p.t.Fatal(err)
	}
	f, err := os.Create(name)
	if err != nil {
		p.t.Fatal(err)
	}
	defer f.Close()
	if err := f.Truncate(size); err != nil {
		p.t.Fatal(err)
	}
}

func (p *pc) dirs(rels ...string) {
	p.t.Helper()
	for _, rel := range rels {
		if err := os.MkdirAll(p.path(rel), 0o755); err != nil {
			p.t.Fatal(err)
		}
	}
}

func (p *pc) json(rel string, v any) {
	p.t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		p.t.Fatal(err)
	}
	p.file(rel, 0)
	if err := os.WriteFile(p.path(rel), b, 0o644); err != nil {
		p.t.Fatal(err)
	}
}

func (p *pc) places() Places {
	return Places{Config: p.path("appdata"), Folders: []string{
		p.path("home"), p.path("home/Desktop"), p.path("home/Downloads"), p.path("home/Documents"),
		p.path("C"), p.path("D"),
	}}
}

// find lists what is found as "name | path | layout | models | size", the path
// relative to the fake PC.
func (p *pc) find() []string {
	p.t.Helper()
	f := New(p.places, slog.New(slog.DiscardHandler))
	var out []string
	for _, in := range f.Installs(context.Background()) {
		rel, err := filepath.Rel(p.root, in.Path)
		if err != nil {
			p.t.Fatal(err)
		}
		name := in.Name
		if in.File != "" {
			name += " [" + in.File + "]"
		}
		out = append(out, fmt.Sprintf("%s | %s | %s | %d | %d", name, filepath.ToSlash(rel), in.Layout, in.Models, in.Size))
	}
	return out
}

func wantFound(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("found:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func TestFindsEachKindOfInstallByItsFolder(t *testing.T) {
	p := newPC(t)
	p.file("home/ComfyUI_windows_portable/ComfyUI/models/checkpoints/sdxl.safetensors", 100)
	p.dirs("home/ComfyUI_windows_portable/ComfyUI/models/loras")
	p.file("home/Documents/ComfyUI/models/loras/moon.safetensors", 10)
	p.file("C/stable-diffusion-webui/models/Stable-diffusion/v15.ckpt", 20)
	p.dirs("C/stable-diffusion-webui/models/Lora")
	p.file("D/stable-diffusion-webui-forge/models/Lora/sun.safetensors", 30)
	p.file("D/webui_forge_cu121_torch231/webui/models/ESRGAN/x4.pth", 40)
	p.dirs("D/webui_forge_cu121_torch231/webui/models/Stable-diffusion")
	wantFound(t, p.find(),
		"ComfyUI portable | home/ComfyUI_windows_portable/ComfyUI/models | comfyui | 1 | 100",
		"ComfyUI | home/Documents/ComfyUI/models | comfyui | 1 | 10",
		"A1111 | C/stable-diffusion-webui/models | forge | 1 | 20",
		"Forge | D/stable-diffusion-webui-forge/models | forge | 1 | 30",
		"Forge | D/webui_forge_cu121_torch231/webui/models | forge | 1 | 40",
	)
}

func TestFolderNamesIgnoreCase(t *testing.T) {
	p := newPC(t)
	p.dirs("home/comfyui/models/CHECKPOINTS", "home/Webui_Forge_x/webui/models/lora")
	wantFound(t, p.find(), // in the listing's order
		"Forge | home/Webui_Forge_x/webui/models | forge | 0 | 0",
		"ComfyUI | home/comfyui/models | comfyui | 0 | 0",
	)
}

func TestTheLayoutComesFromTheFoldersFirst(t *testing.T) {
	// A ComfyUI folder kept in Forge's layout, and one with only shared names.
	p := newPC(t)
	p.dirs("home/ComfyUI/models/Stable-diffusion", "home/ComfyUI/models/Lora")
	p.dirs("C/ComfyUI/models/vae", "C/ComfyUI/models/embeddings")
	wantFound(t, p.find(),
		"ComfyUI | home/ComfyUI/models | forge | 0 | 0",
		"ComfyUI | C/ComfyUI/models | comfyui | 0 | 0",
	)
}

func TestIgnoresLookAlikes(t *testing.T) {
	p := newPC(t)
	p.dirs(
		"home/ComfyUI",                       // no models folder: a workflows folder, say
		"home/Desktop/ComfyUI/models/photos", // a models folder with no kind folder
		"home/ComfyUI-Manager/models/loras",  // not the name
		"home/my-stable-diffusion-webui/models/Lora",
		"home/webui_forge_/webui/models/Lora",              // the prefix alone
		"home/Downloads/webui_forge_x/models/Lora",         // not where the package keeps them
		"home/projects/ComfyUI/models/loras",               // deeper than the top level
		"home/ComfyUI_windows_portable/models/checkpoints", // the portable keeps them in ComfyUI/
	)
	p.file("C/StabilityMatrix", 1) // a file, not a folder
	p.file("C/webui_forge_cu121.zip", 1)
	p.file("D/ComfyUI", 1)
	wantFound(t, p.find())
}

func TestCountsModelsShallowly(t *testing.T) {
	p := newPC(t)
	m := "home/ComfyUI/models/"
	p.file(m+"checkpoints/a.safetensors", 1000)
	p.file(m+"checkpoints/b.GGUF", 2000)
	p.file(m+"loras/SDXL/c.safetensors", 300)   // a base folder: counted
	p.file(m+"loras/SDXL/old/d.safetensors", 7) // deeper: not looked at
	p.file(m+"loras/readme.txt", 5)             // not a model
	p.file(m+"loras/small.bin", 1000)           // a .bin under 1 MB
	p.file(m+"text_encoders/t5.bin", 1<<20)     // a .bin of 1 MB
	p.file(m+".cache/e.safetensors", 9)         // hidden
	p.file(m+"loras/.trash/f.safetensors", 9)   // hidden
	p.file(m+"stray.safetensors", 9)            // beside the kind folders
	wantFound(t, p.find(), fmt.Sprintf("ComfyUI | home/ComfyUI/models | comfyui | 4 | %d", 1000+2000+300+1<<20))
}

func TestFollowsLinkedFolders(t *testing.T) {
	p := newPC(t)
	p.file("E/shared/loras/moon.safetensors", 50)
	p.dirs("home/ComfyUI/models")
	if err := os.Symlink(p.path("E/shared/loras"), p.path("home/ComfyUI/models/loras")); err != nil {
		t.Skip("can't make a symbolic link here:", err)
	}
	wantFound(t, p.find(), "ComfyUI | home/ComfyUI/models | comfyui | 1 | 50")
}

func TestFindsComfyUIDesktopFromItsConfig(t *testing.T) {
	p := newPC(t)
	p.file("D/ComfyUI/models/checkpoints/a.safetensors", 5)
	p.json("appdata/ComfyUI/config.json", map[string]any{"installState": "installed", "basePath": p.path("D/ComfyUI")})
	// Found by its name on the drive too, it is listed once, as ComfyUI Desktop.
	wantFound(t, p.find(), "ComfyUI Desktop | D/ComfyUI/models | comfyui | 1 | 5")
}

// Stability Matrix keeps one shared Models folder, which its packages link
// to (A1111, Forge) or are set up to read (ComfyUI, Fooocus, InvokeAI): that
// folder is offered, with its own folder names, and a package only when it
// is set to keep its models itself.
func TestFindsStabilityMatrixsSharedModels(t *testing.T) {
	p := newPC(t)
	lib := "E/SM"
	p.json("appdata/StabilityMatrix/library.json", map[string]any{"LibraryPath": p.path(lib)})
	p.json(lib+"/settings.json", map[string]any{"InstalledPackages": []map[string]any{
		{"DisplayName": "ComfyUI", "PackageName": "ComfyUI", "LibraryPath": `Packages\ComfyUI`},
		{"DisplayName": "Forge", "PackageName": "stable-diffusion-webui-forge", "LibraryPath": `Packages\Forge`, "PreferredSharedFolderMethod": "Symlink"},
		{"DisplayName": "My A1111", "PackageName": "stable-diffusion-webui", "LibraryPath": `Packages\A1111`, "PreferredSharedFolderMethod": "None"},
		{"DisplayName": "Empty", "PackageName": "ComfyUI", "LibraryPath": `Packages\Empty`, "PreferredSharedFolderMethod": "None"},
		{"DisplayName": "Escapes", "PackageName": "ComfyUI", "LibraryPath": `..\..\home\ComfyUI`, "PreferredSharedFolderMethod": "None"},
		{"DisplayName": "Absolute", "PackageName": "ComfyUI", "LibraryPath": p.path("home/ComfyUI"), "PreferredSharedFolderMethod": "None"},
		{"DisplayName": "Itself", "PackageName": "ComfyUI", "LibraryPath": ``, "PreferredSharedFolderMethod": "None"},
	}})
	p.dirs(lib+"/Models/StableDiffusion", lib+"/Models/DiffusionModels", lib+"/Models/TextEncoders", lib+"/Models/Ultralytics")
	p.file(lib+"/Models/Lora/Krea2/krea2_neondrip.safetensors", 3)
	p.file(lib+"/Models/DiffusionModels/krea2_turbo_fp8_scaled.safetensors", 5)
	p.dirs(lib+"/Packages/ComfyUI/models/checkpoints", lib+"/Packages/Forge/models/Lora")
	p.file(lib+"/Packages/A1111/models/Lora/own.safetensors", 7)
	p.dirs(lib+"/Packages/Empty", "home/ComfyUI/models/loras")
	wantFound(t, p.find(),
		"Stability Matrix | E/SM/Models | forge | 2 | 8",
		"My A1111 (Stability Matrix) | E/SM/Packages/A1111/models | forge | 1 | 7",
		"ComfyUI | home/ComfyUI/models | comfyui | 0 | 0",
	)

	// Its settings may keep the shared folder elsewhere; only a full path counts.
	p.dirs("F/Models/Lora")
	p.json(lib+"/settings.json", map[string]any{"ModelDirectoryOverride": p.path("F/Models")})
	wantFound(t, p.find(), "Stability Matrix | F/Models | forge | 0 | 0", "ComfyUI | home/ComfyUI/models | comfyui | 0 | 0")
	p.json(lib+"/settings.json", map[string]any{"ModelDirectoryOverride": "F/Models"})
	wantFound(t, p.find(), "Stability Matrix | E/SM/Models | forge | 2 | 8", "ComfyUI | home/ComfyUI/models | comfyui | 0 | 0")
}

func TestFindsPortableStabilityMatrixByItsFolder(t *testing.T) {
	p := newPC(t)
	p.json("D/StabilityMatrix/Data/settings.json", map[string]any{"InstalledPackages": []map[string]any{
		{"PackageName": "ComfyUI", "LibraryPath": `Packages\ComfyUI`},
	}})
	p.file("D/StabilityMatrix/Data/.sm-portable", 0)
	p.dirs("D/StabilityMatrix/Data/Models/StableDiffusion", "D/StabilityMatrix/Data/Models/Lora")
	wantFound(t, p.find(), "Stability Matrix | D/StabilityMatrix/Data/Models | forge | 0 | 0")
}

func TestBadSettingsFilesAreSkipped(t *testing.T) {
	p := newPC(t)
	p.dirs("D/AI/ComfyUI/models/checkpoints", "E/SM/Packages/ComfyUI/models/checkpoints")
	p.file("appdata/ComfyUI/config.json", 0)
	os.WriteFile(p.path("appdata/ComfyUI/config.json"), []byte(`{"basePath": `), 0o644)
	p.json("appdata/StabilityMatrix/library.json", map[string]any{"LibraryPath": "E/SM"}) // relative
	wantFound(t, p.find())

	// Too large to be a settings file.
	big := map[string]any{"basePath": p.path("D/AI/ComfyUI"), "pad": strings.Repeat("x", maxDesktopConfig)}
	p.json("appdata/ComfyUI/config.json", big)
	wantFound(t, p.find())

	// .NET may start its JSON with a byte order mark.
	os.WriteFile(p.path("appdata/ComfyUI/config.json"), []byte("\xef\xbb\xbf{\"basePath\": "+mustJSON(t, p.path("D/AI/ComfyUI"))+"}"), 0o644)
	wantFound(t, p.find(), "ComfyUI Desktop | D/AI/ComfyUI/models | comfyui | 0 | 0")
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestNothingToFind(t *testing.T) {
	p := newPC(t)
	if got := New(p.places, slog.New(slog.DiscardHandler)).Installs(context.Background()); got == nil || len(got) != 0 {
		t.Fatalf("got %#v, want an empty list", got)
	}
	f := New(func() Places { return Places{} }, slog.New(slog.DiscardHandler))
	if got := f.Installs(context.Background()); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

// BenchmarkInstalls finds installs on a busy PC: a home, its Downloads and
// Documents and two drives with 2,000 entries each, and five installs of 400
// models. Finding has a 200 ms budget on a real PC (docs/performance.md); like
// every benchmark it informs and doesn't gate, as a shared CI runner's disk
// is no measure of one.
func BenchmarkInstalls(b *testing.B) {
	p := newPC(b)
	for _, top := range []string{"home", "home/Downloads", "home/Documents", "C", "D"} {
		for i := range 2000 {
			p.dirs(fmt.Sprintf("%s/folder%04d", top, i))
		}
	}
	installs := []string{"home/ComfyUI", "C/ComfyUI", "D/ComfyUI", "home/Documents/ComfyUI", "home/Desktop/ComfyUI"}
	for _, in := range installs {
		for i := range 400 {
			p.file(fmt.Sprintf("%s/models/loras/set%d/m%03d.safetensors", in, i%8, i), 1)
		}
	}
	f := New(p.places, slog.New(slog.DiscardHandler))
	for b.Loop() {
		if got := f.Installs(context.Background()); len(got) != len(installs) {
			b.Fatalf("found %d installs", len(got))
		}
	}
}

func TestStopsWhenCancelled(t *testing.T) {
	p := newPC(t)
	p.dirs("home/ComfyUI/models/loras")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := New(p.places, slog.New(slog.DiscardHandler)).Installs(ctx); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestInstallJSON(t *testing.T) {
	b, _ := json.Marshal(Install{ID: "i0123456789ab", Name: "ComfyUI", Path: `C:\ComfyUI\models`, Layout: layout.ComfyUI, Models: 3, Size: 42})
	if want := `{"id":"i0123456789ab","name":"ComfyUI","path":"C:\\ComfyUI\\models","layout":"comfyui","models":3,"size":42}`; string(b) != want {
		t.Fatalf("%s", b)
	}
}

func TestAnInstallIsFoundByItsID(t *testing.T) {
	p := newPC(t)
	p.dirs("home/ComfyUI/models/loras", "home/stable-diffusion-webui-forge/models/Lora")
	f := New(p.places, slog.New(slog.DiscardHandler))
	all := f.Installs(context.Background())
	if len(all) != 2 || all[0].ID == all[1].ID || !regexp.MustCompile(`^i[0-9a-f]{12}$`).MatchString(all[0].ID) {
		t.Fatalf("installs %+v", all)
	}
	got, ok := f.Install(context.Background(), all[1].ID)
	if !ok || got.Path != all[1].Path {
		t.Fatalf("Install(%s) = %+v, %v", all[1].ID, got, ok)
	}
	if _, ok := f.Install(context.Background(), "i000000000000"); ok {
		t.Error("an id nothing has was found")
	}
	if installID(`C:\ComfyUI\models`) != installID(`c:\comfyui\MODELS`) {
		t.Error("the id depends on case")
	}
}

func TestAFirstLookAtAFolderCountsItAsAnInstall(t *testing.T) {
	p := newPC(t)
	p.file("Stuff/models/Lora/a.safetensors", 300)
	p.file("Stuff/models/Lora/SDXL/b.safetensors", 200)
	p.file("Stuff/models/Lora/SDXL/old/c.safetensors", 7) // deeper: not looked at
	p.file("Stuff/models/Stable-diffusion/d.ckpt", 1000)
	p.file("Stuff/models/loose.safetensors", 40) // beside the folders: counted
	p.file("Stuff/models/notes.txt", 5)          // not a model
	p.file("Stuff/models/.cache/e.safetensors", 9)
	got := PeekAt(p.path("Stuff/models"))
	if want := (Peek{Layout: layout.Forge, Models: 4, Size: 300 + 200 + 1000 + 40}); got != want {
		t.Errorf("PeekAt = %+v, want %+v", got, want)
	}
	// Folders that name no kind follow no layout.
	p.file("Loose/x.safetensors", 10)
	if got := PeekAt(p.path("Loose")); got != (Peek{Models: 1, Size: 10}) {
		t.Errorf("PeekAt(loose) = %+v", got)
	}
	// One that can't be read holds nothing.
	if got := PeekAt(p.path("gone")); got != (Peek{}) {
		t.Errorf("PeekAt(gone) = %+v", got)
	}
}
