package web

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/doatech/modelgrimoire/internal/library"
)

// openSection opens a Settings section from the sidebar, and waits for its
// page.
func openSection(p *page, id, title string) {
	p.t.Helper()
	click(p, `.sidebar-item[href="#/settings`+map[bool]string{true: "", false: "/" + id}[id == "library"]+`"]`)
	p.waitFor(`document.querySelector('.settings-title')?.textContent === ` + jsString(title))
}

// goTo shows a route in the page, as a link in it would.
func goTo(p *page, hash string) {
	p.t.Helper()
	p.eval(`(() => { location.hash = `+jsString(hash)+`; return true; })()`, nil)
}

// settingRow is the expression of the Settings row named so.
func settingRow(name string) string {
	return `[...document.querySelectorAll('.settings-row')].find((r) => r.querySelector('.settings-row-name')?.textContent === ` + jsString(name) + `)`
}

// TestEverySettingRoundTrips changes settings in each section with the keys
// and sees the server hold each, then reloads the page and sees each as it
// was left: a number, a switch, a choice, the hours, a folder chosen and
// removed, a rule; a value that can't be used says why and isn't saved.
func TestEverySettingRoundTrips(t *testing.T) {
	if testing.Short() {
		t.Skip("drives a browser")
	}
	a := startApp(t).withFolder(t)
	out, records := t.TempDir(), t.TempDir()
	a.chooser.mu.Lock()
	a.chooser.folders = []string{out, records}
	a.chooser.mu.Unlock()
	p := openBrowser(t)
	a.open(t, p)
	goTo(p, "#/settings/downloads")
	p.waitFor(`document.querySelector('.settings-title')?.textContent === 'Downloads'`)

	p.tabToEl(settingRow("Downloads at once")+`.querySelector('input')`, false)
	p.press("Ctrl+A")
	p.typeText("3")
	p.press("Enter")
	waitServer(t, "files at once saved", func() bool { return a.settings.Get().Downloads.FilesAtOnce == 3 })
	// What can't be used says why under its row, with the invalid edge, and
	// isn't saved.
	p.tabToEl(settingRow("Speed limit")+`.querySelector('input')`, false)
	p.press("Ctrl+A")
	p.typeText("0")
	p.press("Enter")
	p.waitFor(settingRow("Speed limit") + `.querySelector('.settings-reason:not([hidden])')?.textContent === 'Use 1 or more, or leave it empty for no limit.' && ` +
		settingRow("Speed limit") + `.querySelector('input').getAttribute('aria-invalid') === 'true'`)
	p.press("Ctrl+A")
	p.typeText("2.5")
	p.press("Enter")
	waitServer(t, "the speed limit saved", func() bool { return a.settings.Get().Downloads.SpeedLimit == 2621440 })
	p.waitFor(settingRow("Speed limit") + `.querySelector('.settings-reason').hidden`)
	// Download hours: Only then, with the arrows.
	p.tabToEl(settingRow("Download hours")+`.querySelector('.segment[aria-checked="true"]')`, false)
	p.press("Right")
	p.press("Right")
	waitServer(t, "the hours saved", func() bool { return a.settings.Get().Downloads.Timed.Mode == "window" })
	p.tabToEl(settingRow("Try again by itself")+`.querySelector('input')`, false)
	p.press("Space")
	waitServer(t, "retry saved", func() bool { return !a.settings.Get().Downloads.AutoRetry })
	p.tabToEl(settingRow("New downloads go")+`.querySelector('.segment[aria-checked="true"]')`, false)
	p.press("Right")
	waitServer(t, "the queue's start saved", func() bool { return a.settings.Get().Downloads.QueueTop })

	openSection(p, "pictures", "Pictures")
	p.tabToEl(`[...document.querySelectorAll('.settings-add')].find((b) => b.textContent === 'Add an output folder')`, false)
	p.press("Enter")
	waitServer(t, "the output folder added", func() bool { return slices.Contains(a.settings.Get().Pictures.OutputFolders, out) })
	p.waitFor(`Boolean(` + settingRow(out) + `)`)

	openSection(p, "files", "Files beside models")
	p.tabToEl(settingRow("Where records go")+`.querySelector('.segment[aria-checked="true"]')`, false)
	p.press("Right")
	waitServer(t, "the records folder chosen", func() bool { return a.settings.Get().Sidecars.RecordsFolder == records })
	p.waitFor(settingRow("Where records go") + `.querySelector('.settings-path').textContent === ` + jsString(records))

	openSection(p, "automatic", "Automatic")
	p.tabToEl(settingRow("Identify new files")+`.querySelector('input')`, false)
	p.press("Space")
	waitServer(t, "identify saved", func() bool { return a.settings.Get().Background.IdentifyNew })
	// Remove old leftovers starts at 30 days, said beside it.
	p.tabToEl(settingRow("Remove old leftovers")+`.querySelector('input[role="switch"]')`, false)
	p.press("Space")
	waitServer(t, "leftovers on", func() bool { return a.settings.Get().Background.LeftoverDays == 30 })
	p.waitFor(settingRow("Remove old leftovers") + `.querySelector('.settings-days:not([hidden]) input').value === '30'`)

	openSection(p, "library", "Library")
	p.tabToEl(settingRow("Folder layout")+`.querySelector('.segment[aria-checked="true"]')`, false)
	p.press("Right")
	waitServer(t, "the layout saved", func() bool { return a.settings.Get().Library.Layout == "forge" })

	// After a reload each is as it was left.
	p.navigate("about:blank")
	p.navigate(a.base + "/#/settings/downloads&token=" + smokeToken)
	p.waitFor(`document.querySelector('.settings-title')?.textContent === 'Downloads'`)
	p.waitFor(settingRow("Downloads at once") + `.querySelector('input').value === '3' && ` +
		settingRow("Speed limit") + `.querySelector('input').value === '2.5' && !` +
		settingRow("Try again by itself") + `.querySelector('input').checked && ` +
		settingRow("New downloads go") + `.querySelector('[aria-checked="true"]').textContent === 'To the front' && ` +
		settingRow("Download hours") + `.querySelector('[aria-checked="true"]').textContent === 'Only then'`)
	// Remove takes the folder away, focus going on in the page.
	openSection(p, "pictures", "Pictures")
	p.tabToEl(settingRow(out)+`.querySelector('button')`, false)
	p.press("Enter")
	waitServer(t, "the output folder removed", func() bool { return !slices.Contains(a.settings.Get().Pictures.OutputFolders, out) })
	p.waitFor(`!` + settingRow(out) + ` && document.activeElement?.textContent === 'Add an output folder'`)
	// Beside the model clears the records folder.
	openSection(p, "files", "Files beside models")
	p.tabToEl(settingRow("Where records go")+`.querySelector('.segment[aria-checked="true"]')`, false)
	p.press("Left")
	waitServer(t, "the records folder cleared", func() bool { return a.settings.Get().Sidecars.RecordsFolder == "" })
	noConsoleErrors(t, p, "Use 1 or more")
}

// TestTokensAreNeverShownBack saves a token from Settings › Accounts with the
// keys, then looks for it everywhere the page keeps things: its markup, its
// fields, its storage and its JavaScript heap; only its last four show. One
// from the environment has nothing to press; removing one asks first.
func TestTokensAreNeverShownBack(t *testing.T) {
	if testing.Short() {
		t.Skip("drives a browser")
	}
	const fromEnv = "civitai-from-the-environment-0123456789"
	t.Setenv("MG_SMOKE_CIVITAI_TOKEN", fromEnv)
	const token = "hf_SmokeToken0123456789abcdefABCDEF"
	a := startApp(t).withFolder(t)
	p := openBrowser(t)
	a.open(t, p)
	goTo(p, "#/settings/accounts")
	p.waitFor(settingRow("Civitai") + `?.querySelector('.settings-row-hint').textContent === 'From MG_SMOKE_CIVITAI_TOKEN: change it there'`)
	p.waitFor(`[...` + settingRow("Civitai") + `.querySelectorAll('button')].every((b) => b.hidden)`)

	p.tabToEl(settingRow("Hugging Face")+`.querySelector('[aria-label="Paste a Hugging Face access token…"]')`, false)
	p.press("Enter")
	p.waitFor(`document.activeElement?.type === 'password'`)
	p.typeText(token)
	p.press("Enter")
	waitServer(t, "the token saved", func() bool { v, _ := a.secrets.Get("huggingface"); return v == token })
	p.waitFor(`!document.querySelector('dialog.stage[open]') && ` + settingRow("Hugging Face") + `.querySelector('.settings-row-hint').textContent === 'Ends in CDEF'`)
	// Focus is on the row's button now shown, not the page.
	p.waitFor(`document.activeElement?.getAttribute('aria-label') === 'Replace the Hugging Face access token…'`)

	for _, secret := range []string{token, fromEnv} {
		var found bool
		p.eval(`(() => {
			const s = `+jsString(secret)+`;
			const values = [...document.querySelectorAll('input, textarea')].map((i) => i.value);
			const stored = [sessionStorage, localStorage].flatMap((st) => Object.keys(st).map((k) => k + '=' + st.getItem(k)));
			return [document.documentElement.outerHTML, ...values, ...stored].some((x) => x.includes(s));
		})()`, &found)
		if found {
			t.Errorf("a token is in the page's markup, fields or storage")
		}
		if p.heapHolds(secret) {
			t.Errorf("a token is still in the page's JavaScript heap")
		}
	}

	// Removing it asks first.
	p.tabToEl(settingRow("Hugging Face")+`.querySelector('[aria-label="Remove the Hugging Face access token…"]')`, false)
	p.press("Enter")
	p.waitFor(`document.querySelector('.stage .dialog-title')?.textContent === 'Remove your Hugging Face access token?'`)
	if !a.secrets.Status("huggingface").Set {
		t.Fatal("removed before it was asked")
	}
	p.tabTo(`.stage .dialog-action`, true)
	p.press("Enter")
	waitServer(t, "the token removed", func() bool { return !a.secrets.Status("huggingface").Set })
	p.waitFor(settingRow("Hugging Face") + `.querySelector('.settings-row-hint').textContent === 'Not set'`)
	logFocus(t, p, "the token removed")
	noConsoleErrors(t, p)
}

// TestTheLibraryFoldersWithTheKeys makes the other folder the main one,
// renames it, and removes the first one, whose files stay, from Settings ›
// Library with the keys; focus is never left on the page. A remembered
// folder is forgotten and a hidden one shown again.
func TestTheLibraryFoldersWithTheKeys(t *testing.T) {
	if testing.Short() {
		t.Skip("drives a browser")
	}
	a := startApp(t)
	first, second := t.TempDir(), t.TempDir()
	loraFile(t, filepath.Join(first, "loras", "moon.safetensors"), 3)
	r1, err := a.lib.AddRoot(t.Context(), first)
	if err != nil {
		t.Fatal(err)
	}
	r2, err := a.lib.AddRoot(t.Context(), second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.lib.SetHiddenFolders(t.Context(), []library.Folder{{Root: r1.ID, Path: "loras/old"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.lib.SetDestinations(t.Context(), []library.Destination{{Kind: "lora", Base: "SDXL", Folder: library.Folder{Root: r1.ID, Path: "loras/SDXL"}}}); err != nil {
		t.Fatal(err)
	}
	a.scanned(t, 1)
	p := openBrowser(t)
	a.open(t, p)
	goTo(p, "#/settings/library")
	folder := func(label string) string {
		return `[...document.querySelectorAll('.settings-row')].find((r) => r.querySelector('.settings-row-name')?.textContent === ` + jsString(label) + `)`
	}
	p.waitFor(folder(r1.Label) + `?.querySelector('.settings-holds .row-fact-words')?.textContent === '1 model'`)

	// Make main moves the main folder; focus goes to its More.
	p.tabToEl(folder(r2.Label)+`.querySelector('.button')`, false)
	p.press("Enter")
	waitServer(t, "the main folder moved", func() bool {
		roots, err := a.lib.Roots(t.Context())
		return err == nil && len(roots) == 2 && roots[1].Main && !roots[0].Main
	})
	p.waitFor(`document.activeElement === ` + folder(r2.Label) + `.querySelector('.icon-button')`)

	// Rename… from its More.
	p.press("Enter")
	p.waitFor(`document.querySelector('.menu') && document.activeElement?.closest('.menu')`)
	p.press("Enter")
	p.waitFor(`document.activeElement?.matches('.stage .field-input')`)
	p.press("Ctrl+A")
	p.typeText("Renders")
	p.press("Enter")
	waitServer(t, "the folder renamed", func() bool {
		roots, _ := a.lib.Roots(t.Context())
		return len(roots) == 2 && roots[1].Label == "Renders"
	})
	p.waitFor(`Boolean(` + folder("Renders") + `) && !document.querySelector('dialog.stage[open]')`)
	logFocus(t, p, "renamed")

	// Remove… asks, and the files stay.
	p.tabToEl(folder(r1.Label)+`.querySelector('.icon-button')`, true)
	p.press("Enter")
	p.waitFor(`document.activeElement?.closest('.menu')`)
	p.press("End")
	p.press("Enter")
	p.waitFor(`document.querySelector('.stage .dialog-title')?.textContent === ` + jsString("Remove "+r1.Label+" from the library?"))
	p.tabTo(`.stage .dialog-action`, true)
	p.press("Enter")
	waitServer(t, "the folder removed", func() bool {
		roots, _ := a.lib.Roots(t.Context())
		return len(roots) == 1
	})
	if _, err := os.Stat(filepath.Join(first, "loras", "moon.safetensors")); err != nil {
		t.Errorf("the file went with its folder: %v", err)
	}
	p.waitFor(`!` + folder(r1.Label) + ` && document.activeElement === ` + folder("Renders") + `.querySelector('.icon-button')`)

	// Its remembered and hidden folders went with it; the server says none,
	// and their boxes go.
	p.waitFor(`!['Remembered folders', 'Hidden folders'].some((n) => [...document.querySelectorAll('.settings-group-label')].some((l) => l.textContent === n && !l.closest('[hidden]')))`)
	noConsoleErrors(t, p)
}

// TestForgettingAndShowingAgain forgets a remembered folder and shows a
// hidden one again, the server holding the rest.
func TestForgettingAndShowingAgain(t *testing.T) {
	if testing.Short() {
		t.Skip("drives a browser")
	}
	a := startApp(t)
	root, err := a.lib.AddRoot(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.lib.SetHiddenFolders(t.Context(), []library.Folder{{Root: root.ID, Path: "loras/old"}, {Root: root.ID, Path: "vae/old"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.lib.SetDestinations(t.Context(), []library.Destination{
		{Kind: "lora", Base: "SDXL", Folder: library.Folder{Root: root.ID, Path: "loras/SDXL"}},
		{Kind: "lora", Base: "Pony", Folder: library.Folder{Root: root.ID, Path: "loras/Pony"}},
	}); err != nil {
		t.Fatal(err)
	}
	p := openBrowser(t)
	a.open(t, p)
	goTo(p, "#/settings/library")
	p.waitFor(`Boolean(` + settingRow("SDXL LoRAs") + `)`)
	p.tabToEl(settingRow("SDXL LoRAs")+`.querySelector('button')`, false)
	p.press("Enter")
	waitServer(t, "the remembered folder forgotten", func() bool {
		d, err := a.lib.Destinations(t.Context())
		return err == nil && len(d) == 1 && d[0].Base == "Pony"
	})
	p.waitFor(`!` + settingRow("SDXL LoRAs") + ` && document.activeElement === ` + settingRow("Pony LoRAs") + `.querySelector('button')`)
	hidden := settingRow(root.Label + " › loras / old")
	p.tabToEl(hidden+`.querySelector('button')`, false)
	p.press("Enter")
	waitServer(t, "the hidden folder shown", func() bool {
		h, err := a.lib.HiddenFolders(t.Context())
		return err == nil && len(h) == 1 && h[0].Path == "vae/old"
	})
	p.waitFor(`!` + hidden)
	logFocus(t, p, "shown again")
	noConsoleErrors(t, p)
}

// TestExportAndRestoreWithTheKeyboardOnly exports the library from Settings ›
// Advanced, takes a note, a mark and a collection away, and restores them
// from the export with the keys: Restore shows what it would change before
// it changes anything, its main button has focus and names it, and focus
// goes back to Restore…. A file that isn't an export is refused, saying why.
func TestExportAndRestoreWithTheKeyboardOnly(t *testing.T) {
	if testing.Short() {
		t.Skip("drives a browser")
	}
	a := startApp(t)
	dir := t.TempDir()
	loraFile(t, filepath.Join(dir, "loras", "moon.safetensors"), 3)
	if _, err := a.lib.AddRoot(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	a.scanned(t, 1)
	id := modelNamed(t, a, "moon.safetensors")
	note, keep := "for night scenes", "keep"
	if _, err := a.lib.ChangeModel(t.Context(), id, library.ModelChange{Note: &note, Mark: &keep}); err != nil {
		t.Fatal(err)
	}
	cols, err := a.lib.Collections(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	fav := cols[0].ID
	if _, err := a.lib.Collect(t.Context(), fav, library.Selection{IDs: []int64{id}}, true); err != nil {
		t.Fatal(err)
	}
	p := openBrowser(t)
	a.open(t, p)

	out := filepath.Join(t.TempDir(), "library.json")
	a.chooser.mu.Lock()
	a.chooser.saves = []string{out}
	a.chooser.mu.Unlock()
	goTo(p, "#/settings/advanced")
	p.tabToEl(settingRow("Notes, marks and collections")+`.querySelector('button')`, false)
	p.press("Enter")
	waitServer(t, "the export written", func() bool { _, err := os.Stat(out); return err == nil })
	exported, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}

	none := ""
	if _, err := a.lib.ChangeModel(t.Context(), id, library.ModelChange{Note: &none, Mark: &none}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.lib.Collect(t.Context(), fav, library.Selection{IDs: []int64{id}}, false); err != nil {
		t.Fatal(err)
	}

	chooseFile(p, "library.json", string(exported))
	p.tabTo(`.settings-restore`, false)
	p.press("Enter")
	dialog := `document.querySelector('.stage .dialog-restore')`
	p.waitFor(dialog + ` && document.querySelector('.stage .dialog-line').textContent === '1 model in the file: 1 in your library, 0 not.'`)
	p.waitFor(`[...document.querySelectorAll('.restore-row .restore-tags')].some((w) => [...w.querySelectorAll('.tag')].map((t) => t.textContent).join('|') === 'Note|Keep|+ Favourites')`)
	p.waitFor(`document.activeElement?.matches('.dialog-restore .dialog-action') && document.activeElement.textContent === 'Restore 1 model'`)
	if got := personalOf(t, a, id); got.note != "" {
		t.Fatalf("the note came back before Restore: %+v", got)
	}
	p.press("Enter")
	p.waitFor(`!` + dialog)
	waitServer(t, "the note, mark and collection back", func() bool {
		got := personalOf(t, a, id)
		return got.note == note && got.mark == keep && got.fav
	})
	p.waitFor(`document.activeElement?.classList.contains('settings-restore')`)

	// A file that isn't an export is refused, naming why; nothing changes.
	chooseFile(p, "flow.json", `{"format": "model-grimoire-library", "version": 2, "models": [{"file": 7}]}`)
	p.press("Enter")
	p.waitFor(dialog + ` && document.querySelector('.stage .dialog-line').textContent.startsWith('This file can’t be restored: ')`)
	p.press("Esc")
	p.waitFor(`!` + dialog + ` && document.activeElement?.classList.contains('settings-restore')`)
	noConsoleErrors(t, p, "restore/preview")
}
