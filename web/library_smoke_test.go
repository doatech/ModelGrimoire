package web

import (
	"database/sql"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"
)

// The Library's smoke tests (docs/design.md, "Library"): its main flows in
// the real app, where a bug would cost: files renamed, moved and deleted,
// a selection that names rows never read, a model's menu, and focus that
// never falls to the page.

// rowOf finds a Library row by the model's name.
func rowOf(name string) string {
	return `[...document.querySelectorAll('.library-row')].find((r) => r.querySelector('.row-name')?.textContent === ` + jsString(name) + `)`
}

// focusedRow is the name of the row with focus, or "".
const focusedRow = `(document.activeElement?.closest('.library-row')?.querySelector('.row-name')?.textContent ?? '')`

// selectedCount is what the selection bar counts, or "" while it is hidden.
const selectedCount = `(() => { const b = document.querySelector('.selection-bar'); return b && !b.hidden ? b.querySelector('.selection-count').textContent : ''; })()`

// TestTheLibraryWithTheKeyboard walks the Library with the keys alone:
// focus on the rows on arriving, the arrows over the group heads, Space and
// Shift selecting, Esc clearing, Enter opening a model, F2 renaming the file
// (a refused name said under the field), the row's menu from Shift F10 and
// from a right click on another row, Delete asking first with focus on
// Cancel, then sending the files away, and focus kept on its model as one
// arrives above it. Focus never falls to the page.
func TestTheLibraryWithTheKeyboard(t *testing.T) {
	if testing.Short() {
		t.Skip("drives a browser")
	}
	a, p, dir := libraryOf(t, "loras/SDXL/moonlit_lake.safetensors", "loras/SDXL/ember_glow.safetensors", "loras/Flux/neon_noir.safetensors",
		"loras/paper_cutout.safetensors")
	// Two of them added last month: two groups, the heads between their rows.
	if err := a.db.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), `UPDATE models SET added_ms = added_ms - 40 * 86400000 WHERE name IN ('neon_noir.safetensors', 'paper_cutout.safetensors')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	p.navigate(a.base + "/?again#/library")
	p.waitFor(loaded + ` && document.querySelectorAll('.library-row[data-id]').length === 4 && document.querySelectorAll('.group-head').length === 2`)
	p.waitFor(focusedRow + ` !== ""`)
	logFocus(t, p, "arriving")

	// The arrows pass over the heads; Space selects, Shift with an arrow
	// takes the rows between; Esc clears and focus stays on the row.
	var first string
	p.eval(focusedRow, &first)
	p.press("Space")
	p.waitFor(selectedCount + ` === "1 selected" && document.querySelectorAll('.library-row[aria-selected]').length === 4`)
	for range 3 {
		p.press("Shift+Down")
	}
	p.waitFor(selectedCount + ` === "4 selected"`)
	p.press("Esc")
	p.waitFor(selectedCount + ` === "" && !document.querySelector('.library-row[aria-selected]')`)
	logFocus(t, p, "the selection cleared")
	p.press("Home")
	p.waitFor(focusedRow + ` === ` + jsString(first))

	// Enter opens the model; Back comes back to the rows.
	p.press("Enter")
	p.waitFor(here + `.startsWith("#/model/")`)
	p.eval(`history.back(), true`, nil)
	p.waitFor(here + ` === "#/library" && document.querySelectorAll('.library-row[data-id]').length === 4`)

	// F2 renames the file of the row with focus: a name that can't be one is
	// refused under the field; Esc puts it back; a good one renames it.
	p.waitFor(focusedRow + ` !== ""`)
	p.eval(focusedRow, &first)
	p.press("F2")
	p.waitFor(`document.activeElement?.classList.contains('rename-input')`)
	p.press("Ctrl+A")
	p.typeText("bad/name")
	p.press("Enter")
	p.waitFor(`document.querySelector('.rename-reason:not([hidden])')?.textContent.length > 0 && document.activeElement?.classList.contains('rename-input')`)
	p.press("Esc")
	p.waitFor(`!document.querySelector('.rename') && ` + focusedRow + ` === ` + jsString(first))
	p.press("F2")
	p.waitFor(`document.activeElement?.classList.contains('rename-input')`)
	p.press("Ctrl+A")
	p.typeText("renamed_by_keys")
	p.press("Enter")
	p.waitFor(`!document.querySelector('.rename')`)
	logFocus(t, p, "renamed")
	var renamed string
	waitServerWithin(t, "the file renamed", diskWait, func() bool {
		matches, _ := filepath.Glob(filepath.Join(dir, "loras", "*", "renamed_by_keys.safetensors"))
		more, _ := filepath.Glob(filepath.Join(dir, "loras", "renamed_by_keys.safetensors"))
		matches = append(matches, more...)
		if len(matches) == 1 {
			renamed = matches[0]
		}
		return len(matches) == 1
	})
	p.waitFor(rowOf("renamed_by_keys") + ` !== undefined`)

	// Shift F10 opens the row's menu, with Rename the file and Delete in it;
	// Esc closes it, focus back on the row.
	p.waitFor(`document.activeElement?.classList.contains('library-row')`)
	p.press("Shift+F10")
	p.waitFor(`[...document.querySelectorAll('.menu:popover-open .menu-item')].map((b) => b.textContent).join('|').includes('Rename the file')`)
	p.press("Esc")
	p.waitFor(`!document.querySelector('.menu:popover-open') && document.activeElement?.classList.contains('library-row')`)

	// A right click on another row opens that row's menu, moving neither
	// focus nor the selection (#275); Esc gives focus back to the row it was on.
	var on string
	p.eval(focusedRow, &on)
	p.eval(`[...document.querySelectorAll('.library-row[data-id]')].find((r) => r !== document.activeElement).dataset.smoke = 'other', true`, nil)
	var other string
	p.eval(`document.querySelector('[data-smoke="other"] .row-name').textContent`, &other)
	p.rightClick(`[data-smoke="other"] .row-line`)
	p.waitFor(`document.querySelector('.menu:popover-open')?.getAttribute('aria-label') === ` + jsString(other))
	p.waitFor(selectedCount + ` === "" && document.querySelector('[data-smoke="other"]').classList.contains('is-menu')`)
	p.press("Esc")
	p.waitFor(`!document.querySelector('.menu:popover-open') && ` + focusedRow + ` === ` + jsString(on))

	// Delete asks first, focus on Cancel: Enter there deletes nothing. Then
	// its button, reached with the keys, sends the files away.
	click(p, `[data-id] .row-name`)
	p.waitFor(here + `.startsWith("#/model/")`)
	p.eval(`history.back(), true`, nil)
	p.waitFor(here + ` === "#/library" && document.querySelectorAll('.library-row[data-id]').length === 4`)
	p.eval(`(`+rowOf("renamed_by_keys")+`).focus(), true`, nil)
	p.press("Del")
	p.waitFor(`document.activeElement?.classList.contains('dialog-cancel') && document.querySelector('.dialog-title')?.textContent === "Delete renamed_by_keys?"`)
	p.press("Enter")
	p.waitFor(`!document.querySelector('dialog.stage[open]')`)
	logFocus(t, p, "Delete cancelled")
	if !exists(renamed) {
		t.Fatal("Cancel deleted the file")
	}
	p.eval(`(`+rowOf("renamed_by_keys")+`).focus(), true`, nil)
	p.press("Del")
	p.waitFor(`document.activeElement?.classList.contains('dialog-cancel')`)
	p.press("Shift+Tab")
	p.waitFor(`document.activeElement?.classList.contains('dialog-action')`)
	p.press("Enter")
	waitServerWithin(t, "the file deleted", diskWait, func() bool { return !exists(renamed) })
	p.waitFor(`document.querySelectorAll('.library-row[data-id]').length === 3`)
	logFocus(t, p, "deleted")

	// A model that arrives above the focused row doesn't take its focus:
	// focus stays on its model, not on the row's place (#300).
	p.press("End")
	var last string
	p.eval(focusedRow, &last)
	loraFile(t, filepath.Join(dir, "loras", "SDXL", "a_new_arrival.safetensors"), 9)
	a.scanned(t, 4)
	p.waitFor(`document.querySelectorAll('.library-row[data-id]').length === 4 && ` + rowOf("a_new_arrival") + ` !== undefined`)
	p.waitFor(focusedRow + ` === ` + jsString(last) + ` && document.activeElement?.classList.contains('library-row')`)
	noConsoleErrors(t, p, "/rename") // the refused name
}

// TestMovingModelsAndTheirUndo: two rows selected with Ctrl and a click,
// dragged onto a folder in the sidebar's tree, open Move with that folder
// chosen; it says what happens first and moves only on its button; the
// message's Undo puts them back. A row dragged onto a collection joins it.
func TestMovingModelsAndTheirUndo(t *testing.T) {
	if testing.Short() {
		t.Skip("drives a browser")
	}
	a, p, dir := libraryOf(t, "loras/SDXL/moonlit_lake.safetensors", "loras/SDXL/ember_glow.safetensors", "loras/Flux/neon_noir.safetensors")
	p.waitFor(`document.querySelectorAll('.library-row[data-id]').length === 3`)

	// The tree opens on its caret.
	click(p, `.sidebar-item[data-level="0"] .sidebar-tree-caret`)
	p.waitFor(`[...document.querySelectorAll('.sidebar-item[data-level="1"]')].some((x) => x.textContent.startsWith('loras'))`)
	click(p, `.sidebar-item[data-level="1"] .sidebar-tree-caret`)
	p.waitFor(`[...document.querySelectorAll('.sidebar-item[data-level="2"]')].some((x) => x.textContent.startsWith('Flux'))`)
	p.eval(`[...document.querySelectorAll('.sidebar-item[data-level="2"]')].find((x) => x.textContent.startsWith('Flux')).classList.add('smoke-flux'), true`, nil)

	// Two selected with Ctrl and a click.
	for _, name := range []string{"moonlit_lake", "ember_glow"} {
		p.eval(`(`+rowOf(name)+`).dataset.smoke = '`+name+`', true`, nil)
		x, y := p.middle(`[data-smoke="` + name + `"] .row-line`)
		for _, typ := range []string{"mousePressed", "mouseReleased"} {
			p.call("Input.dispatchMouseEvent", map[string]any{"type": typ, "x": x, "y": y, "button": "left", "buttons": 1, "clickCount": 1, "modifiers": 2})
		}
	}
	p.waitFor(selectedCount + ` === "2 selected"`)

	// Dragged onto loras/Flux: the chip says what a drop does, and Move opens
	// with it chosen, saying what happens.
	p.drag(`[data-smoke="moonlit_lake"] .row-line`, `.smoke-flux`, func() bool {
		p.waitFor(`document.querySelector('.drag-chip')?.textContent === "Move 2 models to loras / Flux" && document.querySelector('.smoke-flux').classList.contains('is-drop')`)
		return true
	})
	p.waitFor(`document.querySelector('.dialog-title')?.textContent === "Move 2 models" && document.querySelectorAll('.move-what .dialog-row').length === 2`)
	p.waitFor(`!document.querySelector('.drag-chip')`) // gone with the drag
	if !exists(filepath.Join(dir, "loras", "SDXL", "moonlit_lake.safetensors")) {
		t.Fatal("a file moved before Move was pressed")
	}
	click(p, `.dialog-action`)
	waitServerWithin(t, "the files moved", diskWait, func() bool {
		return exists(filepath.Join(dir, "loras", "Flux", "moonlit_lake.safetensors")) && exists(filepath.Join(dir, "loras", "Flux", "ember_glow.safetensors"))
	})
	// What moved is said, with Undo, which puts them back.
	p.waitFor(`[...document.querySelectorAll('.message')].some((m) => m.textContent.includes('Undo'))`)
	p.eval(`[...document.querySelectorAll('.message button')].find((b) => b.textContent === 'Undo').click(), true`, nil)
	waitServerWithin(t, "the move undone", diskWait, func() bool {
		return exists(filepath.Join(dir, "loras", "SDXL", "moonlit_lake.safetensors")) && exists(filepath.Join(dir, "loras", "SDXL", "ember_glow.safetensors"))
	})

	// A row dragged onto a collection joins it, with no message.
	c, err := a.lib.AddCollection(t.Context(), "Night scenes")
	if err != nil {
		t.Fatal(err)
	}
	p.waitFor(`[...document.querySelectorAll('.sidebar-item-name')].some((x) => x.textContent === "Night scenes")`)
	p.press("Esc")
	p.eval(`[...document.querySelectorAll('.sidebar-item')].find((x) => x.querySelector('.sidebar-item-name')?.textContent === "Night scenes").classList.add('smoke-night'), (`+rowOf("neon_noir")+`).dataset.smoke = 'neon', true`, nil)
	p.drag(`[data-smoke="neon"] .row-line`, `.smoke-night`, func() bool {
		p.waitFor(`document.querySelector('.drag-chip')?.textContent === "Add 1 model to Night scenes"`)
		return true
	})
	neon := modelNamed(t, a, "neon_noir.safetensors")
	waitServer(t, "neon noir in the collection", func() bool {
		var n int
		a.db.Read().QueryRow(`SELECT count(*) FROM collection_models WHERE collection_id = ? AND model_id = ?`, c.ID, neon).Scan(&n)
		return n == 1
	})

	// The collection's menu removes it, asking first; its models stay. The
	// sidebar may be drawn again as the collection changes, so its item is
	// named by its address, not the mark put on it before.
	p.rightClick(`.sidebar-item[href="#/library/collection/` + strconv.FormatInt(c.ID, 10) + `"]`)
	p.waitFor(`document.querySelector('.menu:popover-open')?.getAttribute('aria-label') === "Night scenes"`)
	p.eval(`[...document.querySelectorAll('.menu:popover-open .menu-item')].find((b) => b.textContent === 'Remove…').click(), true`, nil)
	p.waitFor(`document.querySelector('.dialog-title')?.textContent === "Remove Night scenes?"`)
	click(p, `.dialog-action`)
	p.waitFor(`![...document.querySelectorAll('.sidebar-item-name')].some((x) => x.textContent === "Night scenes")`)
	if !exists(filepath.Join(dir, "loras", "Flux", "neon_noir.safetensors")) {
		t.Error("removing a collection touched its model")
	}
	noConsoleErrors(t, p)
}

// TestARangeOfRowsNeverReadInAGroupedList: Shift End from a row in the
// first group of a grouped list ordered by name takes rows the page never
// read; the server names the models in those rows as the grouped list shows
// them, not the query's own order. 20,000 rows keep at most 80 in the page.
func TestARangeOfRowsNeverReadInAGroupedList(t *testing.T) {
	if testing.Short() {
		t.Skip("drives a browser")
	}
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	a := startApp(t)
	root, err := a.lib.AddRoot(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a.jobsIdle(t)
	a.manyModels(t, root.ID, 20000)
	// Every other one added last year: two groups, each by name. The second
	// by name is the one added last, so the list starts with model_00000
	// only once it is ordered by name.
	if err := a.db.Write(t.Context(), func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(t.Context(), `UPDATE models SET added_ms = added_ms - 400 * 86400000 WHERE id % 2 = 0`); err != nil {
			return err
		}
		_, err := tx.ExecContext(t.Context(), `UPDATE models SET added_ms = added_ms + 60000 WHERE name = 'model_00002.safetensors'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	c, err := a.lib.AddCollection(t.Context(), "Range")
	if err != nil {
		t.Fatal(err)
	}
	p := openBrowser(t)
	p.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1440, "height": 900, "deviceScaleFactor": 1, "mobile": false})
	a.open(t, p)
	p.waitFor(`document.querySelector('.library-tabs .pill-tab[data-id="*"] .pill-count')?.textContent === "20,000"`)
	p.waitFor(`document.querySelector('.library-row[data-id] .row-name')?.textContent === "model_00002"`)

	// Order by Name, in Display options. The list read in the new order
	// starts again from its top, so the keys wait for it.
	click(p, `.library-display`)
	p.waitFor(`document.querySelector('.display')`)
	click(p, `.display-row:nth-child(2) .select-small`)
	p.waitFor(`document.querySelector('.menu:popover-open')`)
	p.eval(`[...document.querySelectorAll('.menu:popover-open .menu-item')].find((b) => b.textContent === 'Name').click(), true`, nil)
	p.press("Esc")
	p.waitFor(`document.querySelector('.library-row[data-id] .row-name')?.textContent === "model_00000"`)

	// From the third row, Shift End: the rest of both groups.
	p.tabTo(`.library-row`, false)
	p.press("Home")
	p.press("Down")
	p.press("Down")
	p.waitFor(`document.activeElement?.getAttribute('aria-rowindex') === "4"`)
	p.press("Shift+End")
	p.waitFor(selectedCount + ` === "19,998 selected"`)
	var rows int
	p.eval(`document.querySelectorAll('.library-list .row').length`, &rows)
	if rows > 80 {
		t.Errorf("%d rows in the page; at most 80", rows)
	}
	click(p, `.selection-collect`)
	p.waitFor(`document.querySelector('.collect')`)
	p.eval(`[...document.querySelectorAll('.collect-item')].find((l) => l.textContent === 'Range').querySelector('input').click(), true`, nil)
	waitServerWithin(t, "the range in the collection", 10*time.Second, func() bool {
		var n int
		a.db.Read().QueryRow(`SELECT count(*) FROM collection_models WHERE collection_id = ?`, c.ID).Scan(&n)
		return n == 19998
	})
	// The two not taken are the grouped list's first two rows.
	w, err := a.lib.GroupedModels(t.Context(), "sort:name", "added", 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	var left []int64
	r, err := a.db.Read().Query(`SELECT id FROM models WHERE id NOT IN (SELECT model_id FROM collection_models WHERE collection_id = ?) ORDER BY id`, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	for r.Next() {
		var id int64
		r.Scan(&id)
		left = append(left, id)
	}
	r.Close()
	want := []int64{w.Items[0].ID, w.Items[1].ID}
	slices.Sort(want)
	if !slices.Equal(left, want) {
		t.Errorf("left out %v, want the grouped list's first rows %v", left, want)
	}
	noConsoleErrors(t, p)
}

// TestAnEmptyCollectionAndAFilterThatMatchesNothing: an empty collection
// says what to do and offers to remove itself; a filter that matches
// nothing says so where the rows would be, with Clear the filter; a query
// that can't be read says why under its field, the rows staying.
func TestAnEmptyCollectionAndAFilterThatMatchesNothing(t *testing.T) {
	if testing.Short() {
		t.Skip("drives a browser")
	}
	a, p, _ := libraryOf(t, "loras/moonlit_lake.safetensors")
	c, err := a.lib.AddCollection(t.Context(), "Product shots")
	if err != nil {
		t.Fatal(err)
	}
	p.navigate(a.base + "/#/library/collection/" + strconv.FormatInt(c.ID, 10))
	p.waitFor(`document.querySelector('.empty-title')?.textContent === "Nothing in Product shots yet" && document.querySelector('.panel-bar-words').textContent === ""`)
	p.eval(`[...document.querySelectorAll('.empty button')].map((b) => b.textContent).join('|')`, nil)

	p.navigate(a.base + "/#/library")
	p.waitFor(`document.querySelectorAll('.library-row[data-id]').length === 1`)
	click(p, `.library-filter`)
	p.waitFor(`document.activeElement?.classList.contains('filter-find')`)
	p.tabTo(`.filter-query input`, false)
	p.typeText("nothing_is_called_this")
	p.waitFor(`document.querySelector('.rows-none')?.textContent.includes('No models match these filters.')`)
	p.press("Ctrl+A")
	p.typeText("kind:nonsense")
	p.waitFor(`document.querySelector('.filter-query .field-reason:not([hidden])')`)
	p.press("Esc")
	p.waitFor(`!document.querySelector('.popover')`)
	click(p, `.rows-none button`)
	p.waitFor(`document.querySelectorAll('.library-row[data-id]').length === 1 && !document.querySelector('.filter-pill')`)
	logFocus(t, p, "the filter cleared")
	noConsoleErrors(t, p, "400")
}
