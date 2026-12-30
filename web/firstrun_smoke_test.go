package web

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/doatech/modelgrimoire/internal/server"
)

// tickRow is the expression of first run's Folders row whose path ends so,
// end written with slashes: Windows writes the path with backslashes.
func tickRow(end string) string {
	return `[...document.querySelectorAll('.first-run-tick')].find((r) => r.querySelector('.first-run-path').textContent.replaceAll('\\', '/').endsWith(` + jsString(end) + `))`
}

const currentStep = `document.querySelector('.first-run-step.is-current')?.textContent`

// footFacts is the expression of the foot's facts, joined by |.
const footFacts = `[...document.querySelectorAll('.first-run-foot-words .row-fact-words')].map((f) => f.textContent).join('|')`

// First run with the keys alone, its wrong turns included, over real installs:
// both found and ticked, ComfyUI's the main one; a folder inside it added
// through the folder dialog says why and holds Next back until it is
// unticked; Forge unticked; the other layout chosen, base-model folders
// off. Enter on a box goes on, adding only what is ticked, in order, the
// first the main one, and taking off what was unticked. A key pasted in
// Accounts is saved; Next goes to Scan, which follows the scan to its end;
// Open the library shows the Library, and so does the next start.
func TestFirstRunWithTheKeyboardOnly(t *testing.T) {
	if testing.Short() {
		t.Skip("drives a browser")
	}
	a := startApp(t)
	_, comfyModels := installs(t, a)
	a.chooser.folders = []string{filepath.Join(comfyModels, "loras")}

	p := openBrowser(t)
	a.openFirstRun(t, p)
	p.waitFor(`document.querySelectorAll('.first-run-tick').length === 2 && document.activeElement?.matches('.first-run-tick input')`)
	var what []string
	p.eval(`[...document.querySelectorAll('.first-run-tick')].map((r) => [r.querySelector('.first-run-what .tag')?.textContent, r.querySelector('.first-run-what .row-fact-words')?.textContent, r.querySelector('.first-run-main').hidden ? '' : 'main'].join('|'))`, &what)
	if len(what) != 2 || what[0] != "ComfyUI portable|2 models|main" || what[1] != "Forge|1 model|" {
		t.Fatalf("rows %q", what)
	}
	p.waitFor(footFacts + ` === '3 models to scan|8.79 KB'`)

	// A folder inside ComfyUI's, through Add another folder: it says why and
	// Next waits.
	p.tabTo(`.first-run .settings-add`, false)
	p.press("Enter")
	p.waitFor(tickRow("loras") + `?.querySelector('.first-run-what').textContent.startsWith('It is inside ')`)
	p.waitFor(`document.activeElement === ` + tickRow("loras") + `.querySelector('input')`)
	p.waitFor(`document.querySelector('.first-run-next').getAttribute('aria-disabled') === 'true'`)
	// Space leaves it out; Next can go on.
	p.press("Space")
	p.waitFor(`document.querySelector('.first-run-next').getAttribute('aria-disabled') !== 'true'`)
	// Forge left out with Space.
	p.tabToEl(tickRow("models")+`.querySelector('input')`, true) // ComfyUI's
	p.press("Tab")
	p.waitFor(`document.activeElement === ` + tickRow("webui/models") + `.querySelector('input')`)
	p.press("Space")
	p.waitFor(footFacts + ` === '2 models to scan|7.81 KB'`)

	// The other layout with the arrows, base-model folders off with Space.
	p.tabTo(`.first-run .segment[tabindex="0"]`, false)
	p.press("Right")
	waitServer(t, "the layout saved", func() bool { return a.settings.Get().Library.Layout == "forge" })
	p.press("Tab")
	p.press("Space")
	waitServer(t, "base-model folders off", func() bool { return !a.settings.Get().Library.BaseSubfolders })

	// Enter on a box goes on: ComfyUI's added, the folder inside it taken off.
	p.tabTo(`.first-run-tick input`, true)
	p.press("Enter")
	p.waitWithin(currentStep+` === '2Accounts'`, diskWait)
	roots, err := a.lib.Roots(t.Context())
	if err != nil || len(roots) != 1 || roots[0].Path != comfyModels || !roots[0].Main {
		t.Fatalf("library folders %+v, %v", roots, err)
	}
	if a.settings.Get().Library.Layout != "forge" {
		t.Error("the layout chosen was undone by the one found")
	}

	// A key pasted in Accounts is saved; focus starts on the first to paste.
	p.waitFor(`document.activeElement?.getAttribute('aria-label') === 'Paste a Civitai API key…'`)
	p.press("Enter")
	p.waitFor(`document.activeElement?.type === 'password'`)
	p.typeText("abcd1234efgh5678")
	p.press("Enter")
	p.waitFor(`!document.querySelector('dialog.stage[open]') && document.querySelector('[data-service="civitai"] .settings-row-hint').textContent === 'Ends in 5678'`)
	if v, _ := a.secrets.Get("civitai"); v != "abcd1234efgh5678" {
		t.Errorf("the key saved is %q", v)
	}
	p.tabTo(`.first-run-next`, false)
	p.press("Enter")

	// Scan follows the scan to its end; focus is on Open the library.
	p.waitFor(currentStep + ` === '3Scan' && document.activeElement?.classList.contains('first-run-next')`)
	p.waitWithin(`[...document.querySelectorAll('.first-run-scan')].every((r) => r.dataset.state === 'done') && document.querySelector('.first-run-title').textContent === 'Your library is ready'`, diskWait)
	p.waitFor(`document.querySelector('.first-run-line').textContent === '2 models in 1 folder. Nothing was moved.'`)

	// Enter opens the Library, focus on its list and first run's page gone;
	// the next start shows it.
	p.press("Enter")
	p.waitFor(loaded + ` && document.querySelector('.first-run').hidden && !document.querySelector('.first-run').firstChild`)
	p.waitFor(`document.querySelector('.library-list')?.contains(document.activeElement)`)
	// Back, or first run's address, over the library it made shows the
	// Library: first run is gone into only while there is no library folder.
	stepped := func(how string) string {
		return `new Promise((ok) => { addEventListener('popstate', () => setTimeout(ok, 50), { once: true }); ` + how + `; })`
	}
	p.eval(stepped(`history.back()`), nil)
	p.waitFor(loaded + ` && location.hash.startsWith('#/library') && !document.querySelector('.first-run').firstChild`)
	p.eval(stepped(`location.hash = '#/first-run'`), nil)
	p.waitFor(loaded + ` && location.hash.startsWith('#/library') && !document.querySelector('.first-run').firstChild`)
	noConsoleErrors(t, p)
	p.navigate("about:blank")
	a.open(t, p)
	noConsoleErrors(t, p)
}

// The data folder others can change is warned of on first run's Folders
// step, before anything is set up from it, and Keep this folder works
// there; Skip for now takes off the folder added here, its files kept, and
// first run comes back at the next start.
func TestFirstRunWarnsOfASharedDataFolderAndSkips(t *testing.T) {
	if testing.Short() {
		t.Skip("drives a browser")
	}
	kept := 0
	a := startApp(t, func(o *server.Options) {
		o.Info.DataFolderShared = true
		o.KeepDataFolder = func() error { kept++; return nil }
	})
	installs(t, a)
	added := mkdir(t, filepath.Join(t.TempDir(), "added"))
	a.chooser.folders = []string{added}
	p := openBrowser(t)
	a.openFirstRun(t, p)
	p.waitFor(`document.querySelector('.first-run-notice .notice')?.textContent.includes('Other users of this PC can change the folder the app keeps its data in.')`)
	p.waitFor(`document.activeElement?.matches('.first-run-tick input')`)
	p.tabTo(`.first-run-notice .notice button`, true)
	p.press("Enter")
	p.waitFor(`!document.querySelector('.first-run-notice .notice')`)
	if kept != 1 {
		t.Errorf("Keep this folder was heard %d times", kept)
	}
	logFocus(t, p, "the notice answered")

	p.tabTo(`.first-run .settings-add`, false)
	p.press("Enter")
	p.waitFor(`document.querySelectorAll('.first-run-tick').length === 3`)
	waitServer(t, "the folder added", func() bool {
		roots, err := a.lib.Roots(t.Context())
		return err == nil && len(roots) == 1
	})
	p.tabTo(`.first-run-skip`, false)
	p.press("Enter")
	p.waitFor(loaded + ` && document.querySelector('.first-run').hidden`)
	waitServer(t, "the folder taken off", func() bool {
		roots, err := a.lib.Roots(t.Context())
		return err == nil && len(roots) == 0
	})
	if _, err := os.Stat(added); err != nil {
		t.Errorf("the folder itself went: %v", err)
	}
	noConsoleErrors(t, p)
	p.navigate("about:blank") // the next start: the page loads afresh
	a.openFirstRun(t, p)
	noConsoleErrors(t, p)
}

// A link handed over while first run shows opens nothing over it; once the
// Library shows, the add box has it.
func TestFirstRunKeepsALinkHandedOver(t *testing.T) {
	if testing.Short() {
		t.Skip("drives a browser")
	}
	a := startApp(t, func(o *server.Options) {
		hub := o.Events
		o.OnOpen = func(link string) error { hub.Publish("app.open", map[string]string{"link": link}); return nil }
	})
	installs(t, a)
	p := openBrowser(t)
	a.openFirstRun(t, p)
	p.waitFor(`document.activeElement?.matches('.first-run-tick input')`)

	req, err := http.NewRequest("POST", a.base+"/api/app/open", strings.NewReader(`{"link": "https://example.com/a.safetensors"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Grimoire-Token", smokeToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("open: %d", resp.StatusCode)
	}
	p.waitFor(`document.querySelector('.add-box') && !document.querySelector('.first-run').hidden`)
	var over bool
	p.eval(`document.querySelector('.add-box').checkVisibility()`, &over)
	if over {
		t.Error("the add box shows over first run")
	}
	// Through the steps: the installs found added; Open the library shows
	// the add box with the link.
	p.press("Enter")
	p.waitWithin(currentStep+` === '2Accounts'`, diskWait)
	// Focus goes to the first key to paste once the keys are read: tabbing
	// on before then would race it.
	p.waitFor(`document.activeElement?.getAttribute('aria-label') === 'Paste a Civitai API key…'`)
	p.tabTo(`.first-run-next`, false)
	p.press("Enter")
	p.waitFor(currentStep + ` === '3Scan' && document.activeElement?.classList.contains('first-run-next')`)
	p.press("Enter")
	p.waitFor(loaded + ` && document.querySelector('.add-box').checkVisibility() && document.querySelector('.add-box').textContent.includes('a.safetensors')`)
	noConsoleErrors(t, p)
}
