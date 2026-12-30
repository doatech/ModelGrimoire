package web

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/tend"
)

// TestTidyUpWithTheKeyboard walks Tidy up over real files, in a library
// folder with a non-ASCII name (issue #78), with the keys where a person
// would use them: Leftovers' safe ones picked and their plan read, nothing
// changed on disk before Apply, then exactly those files sent away; a fix
// chosen from a row's menu picks it, and Ignore takes the file off the list
// without touching it; an exact duplicate made a hard link to the copy
// kept; a rule's switch saving its setting and then saying when it runs;
// the plan as a sheet in a narrow window; Unidentified's Ignore; Storage
// opening the Library. The page shows no console error.
func TestTidyUpWithTheKeyboard(t *testing.T) {
	if testing.Short() {
		t.Skip("drives a browser")
	}
	t.Setenv("XDG_DATA_HOME", t.TempDir()) // the trash, on Linux
	a := startApp(t)
	dir := filepath.Join(t.TempDir(), "Modèles ünïcode")
	loraFile(t, filepath.Join(dir, "loras", "Été", "a.safetensors"), 1)
	keeper := filepath.Join(dir, "loras", "x", "d.safetensors")
	copyOf := filepath.Join(dir, "loras", "y", "d.safetensors")
	loraFile(t, keeper, 7)
	loraFile(t, copyOf, 7)
	old := []string{
		filepath.Join(dir, "loras", "Été", "b.safetensors.part"),
		filepath.Join(dir, "loras", "Été", "b.safetensors.part.json"),
		filepath.Join(dir, "loras", "Été", "gone.civitai.info"),
	}
	for _, p := range old {
		leftover(t, p, 48*time.Hour)
	}
	fresh := filepath.Join(dir, "loras", "Été", "c.safetensors.part")
	leftover(t, fresh, time.Minute) // not a day old yet: not safe
	if _, err := a.lib.AddRoot(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	a.scanned(t, 3)
	count := func(kind, reason string) int {
		counts, err := a.tend.Counts(t.Context())
		if err != nil {
			return -1
		}
		for _, c := range counts {
			if c.Kind != kind {
				continue
			}
			if reason == "" {
				return c.Count
			}
			for _, r := range c.Reasons {
				if r.Reason == reason {
					return r.Count
				}
			}
		}
		return 0
	}
	waitServerWithin(t, "four leftovers and a proven duplicate", diskWait, func() bool {
		return count(tend.Leftovers, "") == 4 && count(tend.Space, "duplicate") == 1
	})

	p := openBrowser(t)
	a.open(t, p)
	side := func(label string) string {
		return `[...document.querySelectorAll('.sidebar-item')].find((x) => x.querySelector('.sidebar-item-name')?.textContent === ` + jsString(label) + `)`
	}
	sideCount := func(label string) string { return side(label) + `?.querySelector('.sidebar-item-count')?.textContent` }
	rows := `[...document.querySelectorAll('.tidy-row:not(.is-reading)')]`
	steps := `[...document.querySelectorAll('.plan-step')]`

	// 1. Tidy up from the rail: Free up space, the sidebar counting each list.
	click(p, `.rail-place[data-place="tidy"]`)
	p.waitFor(here + ` === "#/tidy" && ` + crumb + ` === "Free up space" && ` + sideCount("Leftovers") + ` === "4"`)

	// 2. Leftovers, its rows named in mono, where they are said under the
	// non-ASCII folder.
	p.eval(side("Leftovers")+`.click(), true`, nil)
	p.waitFor(crumb + ` === "Leftovers" && ` + rows + `.length === 4 && ` + rows + `[0].querySelector('.row-line').textContent.endsWith('loras / Été')`)

	// 3. Pick the safe ones, from the keys: the three a day old. The plan
	// lists each, and nothing has changed on disk.
	p.tabTo(`.tidy-safe`, false)
	p.press("Enter")
	p.waitFor(rows + `.filter((r) => r.getAttribute('aria-selected') === 'true').length === 3`)
	p.waitFor(steps + `.length === 3 && document.querySelector('.plan-apply').getAttribute('aria-disabled') === null`)
	var said []string
	p.eval(steps+`.map((s) => s.querySelector('.plan-op').textContent + ' ' + s.querySelector('.plan-file').textContent)`, &said)
	if len(said) != 3 || said[0] != "Delete b.safetensors.part" {
		t.Fatalf("the plan's steps: %q", said)
	}
	p.waitFor(`document.querySelector('.plan-costs').textContent === '3 to the Recycle Bin'`)
	for _, f := range old {
		if _, err := os.Lstat(f); err != nil {
			t.Fatalf("%s went before Apply: %v", f, err)
		}
	}

	// 4. Apply, from the keys: one message says what it did; exactly those
	// files went, and the list and its count follow.
	p.tabTo(`.plan-apply`, false)
	p.press("Enter")
	p.waitWithin(`[...document.querySelectorAll('.message-text')].some((t) => t.textContent.startsWith('Applied the plan: 3 steps'))`, diskWait)
	for _, f := range old {
		if _, err := os.Lstat(f); err == nil {
			t.Fatalf("%s is still there", f)
		}
	}
	if _, err := os.Lstat(fresh); err != nil {
		t.Fatalf("the one not picked: %v", err)
	}
	p.waitFor(rows + `.length === 1 && ` + sideCount("Leftovers") + ` === "1" && document.querySelector('.plan-note').textContent === 'Pick items to see what would change.'`)

	// 5. A fix chosen from the row's menu (the menu key) picks the row:
	// Ignore, first of the two, takes it off the list and leaves the file.
	p.tabTo(`.tidy-row`, false)
	p.press("Menu")
	p.waitFor(`document.activeElement?.matches('.menu-item') && document.activeElement.textContent === 'Ignore'`)
	p.press("Enter")
	p.waitFor(rows + `[0]?.getAttribute('aria-selected') === 'true' && ` + rows + `[0].querySelector('.tidy-fix').textContent === 'Ignore'`)
	p.waitFor(steps + `.length === 1 && document.querySelector('.plan-op').textContent === 'Ignore'`)
	p.tabTo(`.plan-apply`, false)
	p.press("Enter")
	p.waitWithin(sideCount("Leftovers")+` === undefined && document.querySelector('.tidy-none .empty-title')?.textContent === 'No leftovers'`, diskWait)
	if _, err := os.Lstat(fresh); err != nil {
		t.Fatalf("Ignore touched the file: %v", err)
	}
	// Focus, on Apply as the list emptied, goes to the bar's More, the one
	// control left.
	p.waitFor(`document.activeElement?.getAttribute('aria-label') === 'More'`)

	// 6. Free up space: the duplicate, its rule off and saying nothing; a
	// pick with Space gives it its suggested fix, Link, and applying it makes
	// the copy another name of the file kept.
	links := `document.querySelector('.tidy-rule input[data-rule="hardLinkDupes"]')`
	linksLine := `document.querySelector('#tidy-rule-line-hardLinkDupes').textContent`
	p.waitFor(`!` + links + `.checked && ` + linksLine + ` === ''`)
	p.eval(side("Free up space")+`.click(), true`, nil)
	p.waitFor(crumb + ` === "Free up space" && ` + rows + `.length === 1`)
	p.tabTo(`.tidy-row`, false)
	p.press("Space")
	p.waitFor(steps + `.length === 1 && document.querySelector('.plan-op').textContent === 'Link' && ` + rows + `[0].querySelector('.tidy-fix').textContent === 'Link'`)
	if sameFile(t, keeper, copyOf) {
		t.Fatal("linked before Apply")
	}
	// The plan as a sheet in a narrow window: the plan bar's Show the plan
	// opens it with focus in it; Esc puts it away, focus back on the button.
	p.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1000, "height": 800, "deviceScaleFactor": 1, "mobile": false})
	t.Cleanup(func() { p.call("Emulation.clearDeviceMetricsOverride", map[string]any{}) })
	p.waitFor(`document.querySelector('.frame').classList.contains('is-sheet-pane')`)
	p.waitFor(`getComputedStyle(document.querySelector('.plan-pane')).display === 'none' && getComputedStyle(document.querySelector('.plan-bar-show')).display !== 'none'`)
	p.tabTo(`.plan-bar-show`, false)
	p.press("Enter")
	p.waitFor(`document.querySelector('.plan-pane').classList.contains('is-out') && document.querySelector('.plan-pane').contains(document.activeElement)`)
	p.press("Esc")
	p.waitFor(`!document.querySelector('.plan-pane').classList.contains('is-out') && document.activeElement?.classList.contains('plan-bar-show')`)
	p.call("Emulation.clearDeviceMetricsOverride", map[string]any{})
	p.waitFor(`!document.querySelector('.frame').classList.contains('is-sheet-pane')`)
	click(p, `.plan-apply`)
	p.waitWithin(`[...document.querySelectorAll('.message-text')].some((t) => t.textContent.startsWith('Applied the plan: 1 step, freeing'))`, diskWait)
	if !sameFile(t, keeper, copyOf) {
		t.Fatal("the duplicate isn't a hard link to the copy kept")
	}

	// 7. The rule's switch, from the keys, is its setting.
	p.tabTo(`.tidy-rule input[data-rule="hardLinkDupes"]`, false)
	p.press("Space")
	p.waitFor(links + `.checked && ` + linksLine + ` === 'Runs after the next scan'`)
	waitServer(t, "the setting", func() bool { return a.settings.Get().Background.HardLinkDupes })

	// 8. Unidentified: a file looked up before, with nothing found, offers
	// From a link… and Ignore; the link's dialog says why a link can't be
	// used under its field and stays; Ignore takes the file off the list.
	if err := a.db.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO tend_lookups (model_id, size, mtime_ms, looked_ms, pages, site)
			SELECT id, size, mtime_ms, ?, '[]', '' FROM models WHERE name = 'a.safetensors'`, time.Now().UnixMilli())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	p.eval(side("Unidentified")+`.click(), true`, nil)
	p.waitFor(crumb + ` === "Unidentified" && ` + rows + `.length === 3 && document.querySelector('.tidy-identify-all').textContent === 'Identify all 2'`)
	p.waitFor(`[...document.querySelectorAll('.group-title')].map((x) => x.textContent).join() === 'Nothing found,Not looked up yet'`)
	p.tabTo(`.tidy-row`, false)
	p.press("Tab")
	p.press("Tab")
	p.waitFor(`document.activeElement?.dataset.act === 'link'`)
	p.press("Enter")
	p.waitFor(`document.activeElement?.matches('.dialog .field-input')`)
	p.typeText("https://example.com/a.safetensors")
	p.press("Enter")
	p.waitFor(`document.querySelector('.dialog .field-reason')?.hidden === false && document.querySelector('.dialog .field-reason').textContent.length > 10`)
	p.press("Esc")
	p.waitFor(`!document.querySelector('.dialog') && document.activeElement?.dataset.act === 'link'`)
	p.press("Shift+Tab")
	p.waitFor(`document.activeElement?.dataset.act === 'keep'`)
	p.press("Enter")
	waitServer(t, "one kept off the list", func() bool { return count(tend.Unidentified, "") == 2 })
	p.waitFor(rows + `.length === 2 && ` + sideCount("Unidentified") + ` === "2"`)
	// Focus, on Ignore as its row went, goes to the row in its place.
	p.waitFor(`document.activeElement?.matches('.tidy-row')`)

	// 9. Storage: a kind's row opens it in the Library.
	p.eval(side("Storage")+`.click(), true`, nil)
	p.waitFor(crumb + ` === "Storage" && document.querySelector('.tidy-part .tidy-part-name')?.textContent === 'LoRAs'`)
	p.tabTo(`.tidy-part`, false)
	p.press("Enter")
	p.waitFor(here + ` === "#/library/kind/lora"`)
	noConsoleErrors(t, p, "400 (Bad Request)")
}

// sameFile says whether two names are one file.
func sameFile(t *testing.T, a, b string) bool {
	t.Helper()
	x, err := os.Stat(a)
	if err != nil {
		t.Fatal(err)
	}
	y, err := os.Stat(b)
	if err != nil {
		t.Fatal(err)
	}
	return os.SameFile(x, y)
}
