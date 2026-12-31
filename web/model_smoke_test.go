package web

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// previewPNG writes a small picture beside a model, as other tools leave one.
func previewPNG(t *testing.T, path string) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 30, 40))
	for i := range img.Pix {
		img.Pix[i] = 0x80
	}
	img.Set(1, 1, color.RGBA{R: 255, A: 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestAModelsPage walks a model's page as a person does: from the Library to
// it and back by Back; the star and a note, kept by the server; its
// picture large and back to its tile; Details as a sheet in a narrow window;
// a rename refused and one taken, on
// disk; Move through its preview into a folder chosen, and Undo; Identify
// from a link refusing a direct link under its field; the Metadata tab; and
// Delete, which starts on Cancel, sends the files away and goes back to the
// list, focus on it. The page shows no console error but the refusals asked for.
func TestAModelsPage(t *testing.T) {
	if testing.Short() {
		t.Skip("drives a browser")
	}
	t.Setenv("XDG_DATA_HOME", t.TempDir()) // deletes go to a trash of the test's own
	a := startApp(t)
	dir := filepath.Join(t.TempDir(), "lib")
	moon := filepath.Join(dir, "loras", "SDXL", "moonlit_lake.safetensors")
	loraFile(t, moon, 1)
	loraFile(t, filepath.Join(dir, "loras", "SDXL", "glass.safetensors"), 2)
	previewPNG(t, filepath.Join(dir, "loras", "SDXL", "moonlit_lake.preview.png"))
	styles := mkdir(t, filepath.Join(dir, "loras", "styles"))
	if _, err := a.lib.AddRoot(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	a.scanned(t, 2)
	id := modelNamed(t, a, "moonlit_lake.safetensors")
	sid := strconv.FormatInt(id, 10)
	p := openBrowser(t)
	a.open(t, p)

	// From the Library to its page; Back, named for it, goes back where it
	// came from.
	p.waitFor(here + ` === "#/library"`)
	p.eval(`location.hash = "#/model/`+sid+`", true`, nil)
	p.waitFor(crumb + ` === "moonlit_lake" && document.querySelector('.model-name')?.textContent === "moonlit_lake"`)
	p.waitFor(`document.querySelector('.model-back')?.getAttribute('aria-label') === "Back to All models"`)
	p.waitFor(`[...document.querySelectorAll('.model-prop')].some((r) => r.textContent === "Folderloras / SDXL")`)
	click(p, `.model-back`)
	p.waitFor(here + ` === "#/library"`)
	p.eval(`history.forward(), true`, nil)
	p.waitFor(here + ` === "#/model/` + sid + `" && document.querySelector('.model-name')`)

	// The star answers at once and the server keeps it.
	click(p, `.model-bar [aria-pressed]`)
	p.waitFor(`document.querySelector('.model-bar [aria-pressed]').getAttribute('aria-pressed') === "true"`)
	waitServer(t, "the favourite kept", func() bool { return personalOf(t, a, id).fav })
	p.waitFor(`[...document.querySelectorAll('.model-collection')].some((c) => c.textContent === "Favourites")`)

	// A note, typed in place, is saved once typing stops.
	click(p, `.model-note-add`)
	p.waitFor(`document.activeElement?.matches('.model-note-field')`)
	p.typeText("Best at 0.7.")
	waitServer(t, "the note saved", func() bool { return personalOf(t, a, id).note == "Best at 0.7." })
	p.press("Esc")
	p.waitFor(`document.querySelector('.model-note-words')?.textContent === "Best at 0.7."`)

	// Its picture large, first and large on the Overview: Show first keeps
	// it as the picture the model is shown by; Esc closes it, focus back on
	// its tile, which shows it was the one last looked at.
	p.waitFor(`document.querySelector('.model-top .model-tile img')`)
	click(p, `.model-top .model-tile`)
	p.waitFor(`document.querySelector('.stage .picture-large .picture-large-picture')`)
	click(p, `.picture-large-lead`)
	p.waitFor(`document.querySelector('.picture-large-lead')?.getAttribute('aria-pressed') === 'true'`)
	waitServer(t, "the lead kept", func() bool {
		var lead string
		a.db.Read().QueryRow(`SELECT lead FROM models WHERE id = ?`, id).Scan(&lead)
		return lead != ""
	})
	p.press("Esc")
	p.waitFor(`!document.querySelector('.stage').open && document.activeElement?.matches('.model-tile.is-last')`)

	// Under 1100 Details is a sheet, out from the bar's Details and put
	// away by Esc, focus back on what opened it.
	p.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1000, "height": 800, "deviceScaleFactor": 1, "mobile": false})
	p.waitFor(`document.querySelector('.frame').classList.contains('is-sheet-pane') && document.querySelector('.model-details-pill').checkVisibility()`)
	click(p, `.model-details-pill`)
	p.waitFor(`document.querySelector('.model-pane').classList.contains('is-out') && document.querySelector('.model-pane').contains(document.activeElement)`)
	p.press("Esc")
	p.waitFor(`!document.querySelector('.model-pane').classList.contains('is-out') && document.activeElement?.matches('.model-details-pill')`)
	p.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1440, "height": 900, "deviceScaleFactor": 1, "mobile": false})
	p.waitFor(`!document.querySelector('.frame').classList.contains('is-sheet-pane')`)

	// F2 renames its file in the Files tab: a name that can't be one says
	// why under the field and changes nothing; one that can renames the file
	// and what is beside it.
	p.press("F2")
	p.waitFor(here + ` === "#/model/` + sid + `/files" && document.activeElement?.matches('.model-rename-input')`)
	var chosen string
	p.eval(`document.activeElement.value.slice(document.activeElement.selectionStart, document.activeElement.selectionEnd)`, &chosen)
	if chosen != "moonlit_lake" {
		t.Errorf("the stem isn't chosen: %q", chosen)
	}
	p.typeText("moon/lake")
	p.press("Enter")
	p.waitFor(`!document.querySelector('.model-rename-reason').hidden && document.activeElement?.matches('.model-rename-input')`)
	if !exists(moon) {
		t.Fatal("a refused rename changed the file")
	}
	p.eval(`document.activeElement.select(), true`, nil)
	p.typeText("moon_lake")
	p.press("Enter")
	renamed := filepath.Join(dir, "loras", "SDXL", "moon_lake.safetensors")
	waitServerWithin(t, "the file renamed", diskWait, func() bool { return exists(renamed) && !exists(moon) })
	// The files beside a model are renamed after it.
	waitServerWithin(t, "the picture beside it renamed with it", diskWait, func() bool {
		return exists(filepath.Join(dir, "loras", "SDXL", "moon_lake.preview.png"))
	})
	p.waitFor(`[...document.querySelectorAll('.model-file-row .row-name')].some((n) => n.textContent === "moon_lake.safetensors")`)

	// Move, through its preview, to a folder chosen in Windows' dialog; its
	// message has Undo, which puts it back.
	a.chooser.mu.Lock()
	a.chooser.folders = []string{styles}
	a.chooser.mu.Unlock()
	// Details, a sheet a moment ago, keeps its place beside the files until its
	// fade ends: the button moves as it goes.
	p.waitFor(`!document.querySelector('.model-pane').checkVisibility()`)
	click(p, `.model-file-row [data-act="move"]`)
	p.waitFor(`document.querySelector('.stage .move-choice')`)
	p.eval(`[...document.querySelectorAll('.stage .move-choice')].at(-1).click(), true`, nil)
	p.waitFor(`document.querySelector('.stage .dialog-row-line')?.textContent.startsWith("loras / SDXL → loras / styles")`)
	click(p, `.stage .dialog-action`)
	moved := filepath.Join(styles, "moon_lake.safetensors")
	waitServerWithin(t, "the file moved", diskWait, func() bool { return exists(moved) && !exists(renamed) })
	// The rename's message has Undo too: the move's is the newest, at the
	// foot.
	p.waitFor(`[...document.querySelectorAll('.message')].some((m) => m.textContent.startsWith("Moved"))`)
	p.eval(`[...document.querySelectorAll('.message')].findLast((m) => m.textContent.startsWith("Moved")).querySelector('button').click(), true`, nil)
	waitServerWithin(t, "the move undone", diskWait, func() bool { return exists(renamed) && !exists(moved) })
	a.jobsIdle(t)

	// Identify from a link refuses a direct link under its field.
	click(p, `.model-more`)
	p.eval(`[...document.querySelectorAll('.menu-item')].find((b) => b.textContent === "Identify from a link…").click(), true`, nil)
	p.waitFor(`document.activeElement?.matches('.stage .dialog input')`)
	p.typeText("https://example.com/files/moon_lake.safetensors")
	p.press("Enter")
	p.waitFor(`document.querySelector('.stage .field-reason') && !document.querySelector('.stage .field-reason').hidden`)
	p.press("Esc")
	p.waitFor(`!document.querySelector('.stage').open && document.activeElement?.matches('.model-more')`)

	// Metadata sums its header up.
	click(p, `.pill-tab[data-id="metadata"]`)
	p.waitFor(`[...document.querySelectorAll('.model-meta-fact')].map((f) => f.textContent).slice(0, 2).join("|") === "Format safetensors|Tensors 2"`)

	// Delete starts on Cancel; pressed, its files go and the page goes back
	// to the list.
	p.press("Del")
	p.waitFor(`document.activeElement?.matches('.stage .dialog-cancel') && document.querySelector('.stage .dialog-title')?.textContent === "Delete moon_lake?"`)
	click(p, `.stage .dialog-action`)
	waitServerWithin(t, "the files sent away", diskWait, func() bool { return !exists(renamed) })
	p.waitFor(here + ` === "#/library"`)
	// Focus comes back to the list, never the page (review_smoke's check).
	p.waitFor(`!(` + onBody + `) && document.querySelector('.panel').contains(document.activeElement)`)
	logFocus(t, p, "back at the list")
	noConsoleErrors(t, p, "400")
}
