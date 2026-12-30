package web

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/doatech/modelgrimoire/internal/jobs"
)

// here is the address after # the page shows.
const here = `location.hash`

// crumb is the view's name in the panel's bar.
const crumb = `document.querySelector('.crumbs-here')?.textContent`

// TestTheFrame walks the frame as a person does: the rail and the sidebar,
// Back and Forward, a link to a place, Search from the rail and from Ctrl F,
// a link pasted anywhere, a job's failure, first run, and the narrow window's
// sheet, which a press in a layer over it leaves out. The page shows no
// console error.
func TestTheFrame(t *testing.T) {
	if testing.Short() {
		t.Skip("drives a browser")
	}
	a, p, _ := libraryOf(t, "loras/moonlit_lake.safetensors")
	moon := modelNamed(t, a, "moonlit_lake.safetensors")

	// The page fits the window, at its first size and at 1440 × 900: only
	// the panes scroll.
	for _, size := range [][2]int{{1360, 860}, {1440, 900}} {
		p.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": size[0], "height": size[1], "deviceScaleFactor": 1, "mobile": false})
		var fits bool
		p.eval(`document.documentElement.scrollHeight <= innerHeight && document.documentElement.scrollWidth <= innerWidth`, &fits)
		if !fits {
			t.Errorf("at %d×%d the page scrolls", size[0], size[1])
		}
	}

	// The rail: each place, marked current, its address written, its sidebar
	// its own; the sidebar's items. Downloads' views name themselves alone
	// (the Downloads and Log boards): the sidebar takes the page back.
	p.waitFor(here + ` === "#/library" && ` + crumb + ` === "All models"`)
	for _, place := range []struct{ id, hash, crumb string }{
		{"downloads", "#/downloads", "Queue"}, {"tidy", "#/tidy", "Free up space"}, {"activity", "#/activity", "Everything"},
		{"settings", "#/settings", "Library"}, {"library", "#/library", "All models"},
	} {
		click(p, `.rail-place[data-place="`+place.id+`"]`)
		p.waitFor(here + ` === ` + jsString(place.hash) + ` && ` + crumb + ` === ` + jsString(place.crumb) +
			` && document.querySelector('.rail-place[aria-current="page"]')?.dataset.place === ` + jsString(place.id))
	}
	click(p, `.rail-place[data-place="downloads"]`)
	click(p, `.sidebar-item[href="#/downloads/history"]`)
	p.waitFor(here + ` === "#/downloads/history" && ` + crumb + ` === "History" && document.querySelector('.sidebar-item[aria-current="page"]')?.textContent === "History"`)
	click(p, `.sidebar-item[href="#/downloads"]`)
	p.waitFor(here + ` === "#/downloads" && ` + crumb + ` === "Queue"`)
	// A folder's caret is a target of 24: a press beside its triangle
	// is the caret's, not the folder's link.
	click(p, `.rail-place[data-place="library"]`)
	p.waitFor(`document.querySelector('.sidebar-label[data-fold="library.folders"]')`)
	p.eval(`(() => { const l = document.querySelector('.sidebar-label[data-fold="library.folders"]'); if (l.getAttribute('aria-expanded') === 'false') l.click(); return true; })()`, nil)
	p.waitFor(`document.querySelector('.sidebar-tree-caret:not(.is-blank)')?.checkVisibility()`)
	var caret struct{ W, H int }
	p.eval(`(() => { const c = document.querySelector('.sidebar-tree-caret:not(.is-blank)'); const r = c.getBoundingClientRect();
		const x = r.left + r.width / 2, y = r.top + r.height / 2; let w = 0, h = 0;
		for (let d = -20; d <= 20; d++) { if (document.elementFromPoint(x + d, y)?.closest('[data-caret]') === c) w++; if (document.elementFromPoint(x, y + d)?.closest('[data-caret]') === c) h++; }
		return { W: w, H: h }; })()`, &caret)
	if caret.W < 24 || caret.H < 24 {
		t.Errorf("a folder's caret is a target of %d × %d, want at least 24 × 24", caret.W, caret.H)
	}
	click(p, `.rail-place[data-place="downloads"]`)
	p.waitFor(here + ` === "#/downloads" && ` + crumb + ` === "Queue"`)

	// The sidebar is one Tab stop, the arrows inside.
	p.tabTo(`.sidebar-item[aria-current="page"]`, false)
	p.press("Down")
	p.press("Enter")
	p.waitFor(here + ` === "#/downloads/history"`)

	// Back and Forward step through what was shown.
	p.eval(`history.back(), true`, nil)
	p.waitFor(here + ` === "#/downloads" && ` + crumb + ` === "Queue"`)
	p.eval(`history.forward(), true`, nil)
	p.waitFor(here + ` === "#/downloads/history" && ` + crumb + ` === "History"`)
	waitServer(t, "the route kept", func() bool { return a.state.ui().Route == "#/downloads/history" })

	// A link to a place opens it, the token kept for the tab; one beside a
	// token keeps its place and drops the token; one that names nothing opens
	// where the page was.
	p.navigate(a.base + "/?again#/settings/accounts")
	p.waitFor(loaded + ` && ` + crumb + ` === "Accounts"`)
	p.navigate(a.base + "/?token#/tidy/updates&token=" + smokeToken)
	p.waitFor(loaded + ` && ` + crumb + ` === "Updates" && ` + here + ` === "#/tidy/updates"`)
	p.navigate(a.base + "/?nowhere#/nowhere/at/all")
	p.waitFor(loaded + ` && ` + here + ` === "#/tidy/updates"`)

	// Search from the rail: what is typed finds the model, Enter opens it,
	// and Esc closes the box, focus back where it was.
	click(p, `.rail-place[aria-label="Search"]`)
	p.waitFor(`document.activeElement?.classList.contains('search-input')`)
	p.typeText("moonlit")
	p.waitFor(`document.querySelector('.search-row[aria-selected="true"] .search-name')?.textContent === "moonlit_lake"`)
	p.press("Enter")
	p.waitFor(`!document.querySelector('dialog.stage[open]') && ` + here + ` === "#/model/` + strconv.FormatInt(moon, 10) + `"`)
	p.waitFor(crumb + ` === "moonlit_lake"`)
	waitServer(t, "the model kept as opened", func() bool {
		return slices.Equal(a.state.ui().Recent, []string{"#/model/" + strconv.FormatInt(moon, 10)})
	})
	// Ctrl F from anywhere; nothing typed lists what was opened, then the
	// actions; the arrows and Enter run one.
	p.tabTo(`.pill-tab[aria-selected="true"]`, false)
	p.press("Ctrl+F")
	p.waitFor(`document.activeElement?.classList.contains('search-input') && document.querySelector('.search-label')?.textContent === "Recent"`)
	p.press("Esc")
	p.waitFor(`!document.querySelector('dialog.stage[open]') && document.activeElement?.matches('.pill-tab[aria-selected="true"]')`)
	p.press("Ctrl+F")
	p.waitFor(`document.activeElement?.classList.contains('search-input')`)
	p.typeText("tidy")
	p.waitFor(`document.querySelector('.search-row[aria-selected="true"]')?.textContent === "Open Tidy up" && document.querySelector('.search-label')?.textContent === "Actions1"`)
	p.press("Enter")
	p.waitFor(here + ` === "#/tidy"`)
	p.press("Ctrl+F")
	p.typeText("zzzz")
	p.waitFor(`document.querySelector('.search-none')?.textContent === "Nothing matches “zzzz”. Try fewer letters."`)
	p.press("Down") // nothing to move to
	p.press("Esc")
	p.waitFor(`!document.querySelector('dialog.stage[open]')`)

	// Search opening a folder from a row of the Library's list: the list
	// drawn for the folder has focus, never the page. Search opened from a
	// popover's field closes it, and Esc gives focus back to its pill.
	click(p, `.rail-place[data-place="library"]`)
	p.waitFor(`document.querySelector('.sidebar-item[href="#/library"]')`)
	click(p, `.sidebar-item[href="#/library"]`)
	p.waitFor(here + ` === "#/library" && document.querySelector('.library-row')`)
	p.tabTo(`.library-row`, false)
	p.press("Ctrl+F")
	p.waitFor(`document.activeElement?.classList.contains('search-input')`)
	p.typeText("loras")
	p.waitFor(`[...document.querySelectorAll('.search-row-place .search-title')].some((e) => e.textContent.includes('loras'))`)
	p.eval(`[...document.querySelectorAll('.search-row-place')].find((e) => e.querySelector('.search-title')?.textContent.includes('loras')).click(), true`, nil)
	p.waitFor(here + `.startsWith("#/library/folder/") && !document.querySelector('dialog.stage[open]') && document.querySelector('.panel').contains(document.activeElement)`)
	logFocus(t, p, "a folder opened from Search")
	p.tabTo(`.library-filter`, false)
	p.press("Enter")
	p.waitFor(`document.querySelector('.popover')?.contains(document.activeElement)`)
	p.press("Ctrl+F")
	p.waitFor(`document.activeElement?.classList.contains('search-input') && !document.querySelector('.popover')`)
	p.press("Esc")
	p.waitFor(`!document.querySelector('dialog.stage[open]') && document.activeElement?.matches('.library-filter')`)
	click(p, `.rail-place[data-place="tidy"]`)
	p.waitFor(here + ` === "#/tidy"`)

	// A link pasted anywhere but a field opens the add box with it; pasted
	// into a field it is the field's.
	paste := func(target string) {
		p.eval(`(() => { const dt = new DataTransfer(); dt.setData('text/plain', 'see https://example.com/files/moon.safetensors');
			(`+target+`).dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true })); return true; })()`, nil)
	}
	paste(`document.body`)
	p.waitFor(`!document.querySelector('.add-box').hidden && document.querySelector('.add-single .add-tag-name')?.textContent.includes('example.com/files/moon.safetensors')`)
	// Left out, the box is empty again; put away and opened from +, its
	// field has focus, and Esc gives it back to the +.
	click(p, `.add-single .add-leave`)
	p.waitFor(`!document.querySelector('.add-single') && document.activeElement?.classList.contains('add-field')`)
	click(p, `.add-box .icon-button[aria-label="Close"]`)
	p.waitFor(`document.querySelector('.add-box').hidden`)
	click(p, `.sidebar-add`)
	p.waitFor(`!document.querySelector('.add-box').hidden && document.activeElement?.classList.contains('add-field')`)
	p.press("Esc")
	p.waitFor(`document.querySelector('.add-box').hidden && document.activeElement?.classList.contains('sidebar-add')`)
	p.press("Ctrl+F")
	p.waitFor(`document.activeElement?.classList.contains('search-input')`)
	paste(`document.activeElement`)
	p.press("Esc")
	p.waitFor(`!document.querySelector('dialog.stage[open]') && document.querySelector('.add-box').hidden`)

	// A job the person asked for that fails is a problem message, which
	// stays until it is closed.
	if _, err := a.jobs.Add(t.Context(), jobs.Spec{Kind: "check", Lane: jobs.Light, Title: "Smoke check", ByPerson: true},
		func(context.Context, *jobs.Task) error { return errors.New("no luck") }); err != nil {
		t.Fatal(err)
	}
	p.waitFor(`document.querySelector('.message-problem')?.textContent.includes('Smoke check didn’t finish.')`)
	click(p, `.message-problem .icon-button[aria-label="Close"]`)
	p.waitFor(`!document.querySelector('.message-problem:not(.is-leaving)')`)

	// Narrow windows: under 1100 the right pane is a sheet; under 900 the
	// sidebar hides behind the rail, and the current place's rail button
	// slides it out; Esc, a choice in it or a press outside puts it back.
	size := func(w int, want string) {
		p.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": w, "height": 700, "deviceScaleFactor": 1, "mobile": false})
		p.waitFor(want)
	}
	size(1000, `document.querySelector('.frame').classList.contains('is-sheet-pane') && !document.querySelector('.frame').classList.contains('is-narrow-side')`)
	// A press outside the right pane's sheet, on words that take no focus,
	// puts it away and gives focus back as Esc does.
	p.eval(`location.hash = "#/model/`+strconv.FormatInt(moon, 10)+`", true`, nil)
	p.waitFor(`document.querySelector('.model-details-pill')?.checkVisibility()`)
	p.tabTo(`.model-details-pill`, false)
	p.press("Enter")
	p.waitFor(`document.querySelector('.model-pane').classList.contains('is-out') && document.querySelector('.model-pane').contains(document.activeElement)`)
	click(p, `.crumbs-here`)
	p.waitFor(`!document.querySelector('.model-pane').classList.contains('is-out') && document.activeElement?.matches('.model-details-pill')`)
	click(p, `.rail-place[data-place="tidy"]`)
	p.waitFor(here + ` === "#/tidy"`)
	size(860, `document.querySelector('.frame').classList.contains('is-narrow-side') && !document.querySelector('.sidebar').checkVisibility()`)
	var fits bool
	p.eval(`document.documentElement.scrollWidth <= innerWidth && document.documentElement.scrollHeight <= innerHeight`, &fits)
	if !fits {
		t.Error("at 860 × 700 the page scrolls")
	}
	p.tabTo(`.rail-place[aria-current="page"]`, true)
	p.press("Enter")
	p.waitFor(`document.querySelector('.sidebar').checkVisibility() && document.querySelector('.sidebar').contains(document.activeElement)`)
	p.press("Esc")
	p.waitFor(`!document.querySelector('.sidebar').checkVisibility() && document.activeElement?.matches('.rail-place[aria-current="page"]')`)
	logFocus(t, p, "the sidebar put away")
	p.press("Enter")
	p.waitFor(`document.querySelector('.sidebar').checkVisibility()`)
	click(p, `.panel`)
	p.waitFor(`!document.querySelector('.sidebar').checkVisibility()`)
	logFocus(t, p, "the sidebar put away by a press outside it")
	// It slides out: a press waits until it is still, as a person's would.
	// An item chosen in it, by a click or by the keys, puts it back, and
	// focus goes to what the item shows or the rail button, never the page.
	sidebarStill := `document.querySelector('.sidebar').checkVisibility() && !document.querySelector('.sidebar').getAnimations().length`
	click(p, `.rail-place[aria-current="page"]`)
	p.waitFor(sidebarStill)
	click(p, `.sidebar-item[href="#/tidy/updates"]`)
	p.waitFor(here + ` === "#/tidy/updates" && !document.querySelector('.sidebar').checkVisibility()`)
	p.waitFor(`!document.querySelector(".sidebar").contains(document.activeElement)`)
	logFocus(t, p, "an item chosen in the sidebar's sheet by a click")
	p.tabTo(`.rail-place[aria-current="page"]`, true)
	p.press("Enter")
	p.waitFor(sidebarStill + ` && document.activeElement?.matches('.sidebar-item[href="#/tidy/updates"]')`)
	p.press("Up")
	p.press("Enter")
	p.waitFor(here + ` === "#/tidy" && !document.querySelector('.sidebar').checkVisibility()`)
	p.waitFor(`!document.querySelector(".sidebar").contains(document.activeElement)`)
	logFocus(t, p, "an item chosen in the sidebar's sheet by the keys")
	// Focus leaving the sheet by Tab, or Add a model in it opening the box,
	// puts it back, so what has focus isn't under it.
	p.tabTo(`.rail-place[aria-current="page"]`, true)
	p.press("Enter")
	p.waitFor(sidebarStill + ` && document.querySelector('.sidebar').contains(document.activeElement)`)
	p.tabToEl(`(document.activeElement && !document.querySelector('.sidebar').contains(document.activeElement) && !document.activeElement.matches('.rail-place')) ? document.activeElement : null`, false)
	p.waitFor(`!document.querySelector('.sidebar').checkVisibility()`)
	click(p, `.rail-place[aria-current="page"]`)
	p.waitFor(sidebarStill)
	click(p, `.sidebar-add`)
	p.waitFor(`!document.querySelector('.add-box').hidden && document.activeElement?.classList.contains('add-field') && !document.querySelector('.sidebar').checkVisibility()`)
	p.press("Esc")
	p.waitFor(`document.querySelector('.add-box').hidden && document.activeElement?.matches('.rail-place[aria-current="page"]')`)
	// A press in a layer over the sheet (a Limits row's popover) leaves the
	// sheet out; Esc closes the popover alone, then the sheet.
	click(p, `.rail-place[data-place="downloads"]`)
	p.waitFor(here + ` === "#/downloads"`)
	click(p, `.rail-place[aria-current="page"]`)
	p.waitFor(sidebarStill)
	click(p, `.sidebar-setting[data-key="downloads.limits:speed"]`)
	p.waitFor(`document.activeElement?.matches('.popover input')`)
	click(p, `.popover .field-hint, .popover input`)
	var out bool
	// A sheet is put away a task after the press: look once that has passed.
	p.eval(`new Promise((r) => setTimeout(() => r(Boolean(document.querySelector('.popover')) && document.querySelector('.sidebar').checkVisibility()), 100))`, &out)
	if !out {
		t.Error("a press in a popover over the sidebar's sheet put the sheet away")
	}
	p.press("Esc")
	p.waitFor(`!document.querySelector('.popover') && document.querySelector('.sidebar').checkVisibility()`)
	p.press("Esc")
	p.waitFor(`!document.querySelector('.sidebar').checkVisibility()`)
	logFocus(t, p, "the popover and the sheet put away")
	p.call("Emulation.clearDeviceMetricsOverride", nil)
	p.waitFor(`!document.querySelector('.frame').classList.contains('is-narrow-side') && document.querySelector('.sidebar').checkVisibility()`)

	noConsoleErrors(t, p, "/api/resolve") // the pasted link leads nowhere here

	// A token the app no longer takes (it was started again, and the page
	// reloaded) can't be joined: the page says to open it from its window,
	// never a blank page.
	p.navigate(a.base + "/?stale#/library&token=NOTTHETOKEN")
	p.waitFor(`!document.querySelector('.no-token').hidden && document.querySelector('.frame').hidden`)
}

// First run shows instead of the frame while there is no library folder;
// Skip for now goes on to the Library, and a link pasted there still opens
// the add box.
func TestFirstRunShowsInsteadOfTheFrame(t *testing.T) {
	if testing.Short() {
		t.Skip("drives a browser")
	}
	a := startApp(t)
	p := openBrowser(t)
	a.openFirstRun(t, p)
	var title string
	p.eval(`document.querySelector('.first-run-title').textContent`, &title)
	if !strings.Contains(title, "Where are your models") {
		t.Errorf("first run says %q", title)
	}
	click(p, `.first-run-skip`)
	p.waitFor(loaded + ` && ` + here + ` === "#/library"`)
	noConsoleErrors(t, p)
}
