package comfy

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"testing"
)

// A path rooted without a drive takes the drive of the folder it is from, as
// ComfyUI's join does.
func TestARootedPathTakesItsFoldersDrive(t *testing.T) {
	secs, err := parseExtraPaths([]byte("a:\n  base_path: 'D:\\AI'\n  loras: '\\Models\\loras'\n  vae: /Models/vae\nb:\n  base_path: '\\Shared'\n  checkpoints: ckpt\n"))
	if err != nil {
		t.Fatal(err)
	}
	named, _ := resolveExtra(`C:\ComfyUI`, secs, noEnv)
	var got []string
	for _, n := range named {
		got = append(got, n.Path)
	}
	wantLines(t, got, `D:\Models\loras`, `D:\Models\vae`, `C:\Shared\ckpt`)
}

// A full path an extra paths file names is read only on a drive: one on a
// share, or made one by its base_path, is dropped, whichever way it is
// written.
func TestAnExtraPathOnAShareIsDropped(t *testing.T) {
	secs, err := parseExtraPaths([]byte(`based:
  base_path: '\\host\share\ComfyUI'
  loras: models/loras
  upscale_models: '\Models\upscale'
  vae: 'D:\Models\vae'
full:
  loras: '\\host\share\loras'
  checkpoints: //host/share/checkpoints
  vae: '\\?\UNC\host\share\vae'
  controlnet: '\??\UNC\host\share\controlnet'
  clip: 'C:\Models\clip'
`))
	if err != nil {
		t.Fatal(err)
	}
	named, dropped := resolveExtra(`C:\ComfyUI`, secs, noEnv)
	var got []string
	for _, n := range named {
		got = append(got, n.Path)
	}
	wantLines(t, got, `D:\Models\vae`, `C:\Models\clip`)
	wantLines(t, dropped, `\\host\share\ComfyUI`, "models/loras", `\Models\upscale`,
		`\\host\share\loras`, "//host/share/checkpoints", `\\?\UNC\host\share\vae`, `\??\UNC\host\share\controlnet`)
}

// asked finds as find does, and answers too each file of another app's it
// opened and each models folder it looked at.
func (p *pc) asked() (found []Install, rd Reading, asked []string) {
	f := New(p.places, slog.New(slog.DiscardHandler))
	f.reads = func(path string) { asked = append(asked, path) }
	found, rd = f.find(context.Background())
	return found, rd, asked
}

// ComfyUI Desktop's base path, Stability Matrix's library, its shared folder
// and a folder an extra paths file names are looked at only on a drive: on a
// share, nothing of them is offered or counted as read by ComfyUI, and the
// share is never asked, for a file or for a listing.
func TestAnotherAppsFolderOnAShareIsNotAsked(t *testing.T) {
	const share = `\\127.0.0.1\modelgrimoire-test\`
	cases := []struct {
		name string
		pc   func(p *pc)
	}{
		{"ComfyUI Desktop's base path", func(p *pc) {
			p.json("appdata/ComfyUI/config.json", map[string]any{"basePath": share + "ComfyUI"})
		}},
		{"Stability Matrix's library", func(p *pc) {
			p.json("appdata/StabilityMatrix/library.json", map[string]any{"LibraryPath": share + "SM"})
		}},
		// Neither the shared folder nor the one the library would have by
		// default is offered.
		{"Stability Matrix's shared folder", func(p *pc) {
			p.json("appdata/StabilityMatrix/library.json", map[string]any{"LibraryPath": p.path("E/SM")})
			p.json("E/SM/settings.json", map[string]any{"ModelDirectoryOverride": share + "Models"})
			p.dirs("E/SM/Models/Lora")
		}},
		{"a folder an extra paths file names", func(p *pc) {
			p.file("home/ComfyUI/main.py", 1)
			p.file("home/ComfyUI/extra_model_paths.yaml", 0)
			yaml := "shared:\n  loras: '" + share + "models\\loras'\n"
			if err := os.WriteFile(p.path("home/ComfyUI/extra_model_paths.yaml"), []byte(yaml), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := newPC(t)
			c.pc(p)
			found, rd, asked := p.asked()
			if len(found) != 0 {
				t.Errorf("found %+v", found)
			}
			for _, m := range append(rd.models, rd.named...) {
				if strings.HasPrefix(m, share) {
					t.Errorf("ComfyUI is said to read %q", m)
				}
			}
			if len(asked) == 0 {
				t.Error("nothing was asked: the settings weren't read")
			}
			for _, a := range asked {
				if strings.HasPrefix(a, share) {
					t.Errorf("the share was asked for %q", a)
				}
			}
		})
	}
}
