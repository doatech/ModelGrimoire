package web

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/polite"
	"github.com/doatech/modelgrimoire/internal/queue"
	"github.com/doatech/modelgrimoire/internal/server"
	"github.com/doatech/modelgrimoire/internal/testserver"
	"github.com/doatech/modelgrimoire/internal/transfer"
)

// dlRow is download id's row in Downloads' list.
func dlRow(id int64) string {
	return `document.querySelector('.download-row[data-id="` + strconv.FormatInt(id, 10) + `"]')`
}

// dlSel is the CSS selector of download id's row.
func dlSel(id int64) string {
	return `.download-row[data-id="` + strconv.FormatInt(id, 10) + `"]`
}

// TestDownloadsWithTheKeyboard works the queue against the real API and
// the test server: a download runs with its percentage and the rail's dot;
// Space pauses and resumes it; Enter shows it in the pane with its parts; a
// row dragged above another moves it in the queue; Sites shows a paced
// site and the pause it asked for; Delete cancels one after
// asking, focus on Keep downloading, keeping its partial file on disk; the
// other finishes under Done today with the queue's one message, Enter
// opens its model, and its menu takes it off the list, its file staying; one that needs a folder gets it from Choose a folder,
// which remembers it; the Log names what happened; History shows what was
// cancelled before today and offers it again; a Limits row saves the speed
// limit and says why a value can't be used; and under 1100 the pane is a
// sheet that Esc puts away. Focus never falls to the page.
func TestDownloadsWithTheKeyboard(t *testing.T) {
	if testing.Short() {
		t.Skip("drives a browser and downloads")
	}
	var hub *events.Hub
	a := startApp(t, func(o *server.Options) {
		hub = o.Events
		o.Pacer = polite.New(hub.Publish)
	}).withFolder(t)
	roots, err := a.lib.Roots(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	root := roots[0]
	// Slow enough to act in the middle: 64 MB at 256 KB/s a connection.
	slow := func(f *testserver.File) { f.Set(func(b *testserver.Behaviour) { b.Rate = 256 << 10 }) }
	first := a.files.Add("aurora_xl_base.safetensors", 64<<20)
	second := a.files.Add("moon_lora.safetensors", 64<<20)
	slow(first)
	slow(second)
	add := func(f *testserver.File, title string, dest *queue.Folder, reading *queue.Reading) int64 {
		t.Helper()
		d, err := a.queue.Add(t.Context(), queue.NewDownload{
			Identity: `{"f":"` + f.Name + `"}`, Source: "direct", URL: a.files.URL(f.Name), Title: title, File: f.Name,
			Dest: dest, Size: -1, Priority: "last", Local: true, Kind: "lora", Base: "SDXL", Reading: reading,
		})
		if err != nil {
			t.Fatal(err)
		}
		return d.ID
	}
	get := func(id int64) queue.Download {
		t.Helper()
		d, err := a.queue.Get(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	order := func() []int64 {
		t.Helper()
		l, err := a.queue.ListQueue(t.Context(), false, "", 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		var out []int64
		for _, d := range l.Items {
			if d.State != queue.Done {
				out = append(out, d.ID)
			}
		}
		return out
	}
	sd15 := &queue.Folder{Root: root.ID, Path: "checkpoints/SD15"}

	one := add(first, "Aurora XL Base", sd15, nil)
	p := openBrowser(t)
	p.navigate(a.base + "/#/downloads&token=" + smokeToken)
	p.waitFor(loaded + ` && ` + crumb + ` === "Queue"`)

	// It runs: its row under Downloading with its percentage, the rail's dot
	// amber, focus on its row (the list's one Tab stop).
	p.waitWithin(dlRow(one)+`?.classList.contains('is-downloading') && /^[1-9]\d?%$/.test(`+dlRow(one)+`.querySelector('.download-row-pct').textContent)`, 30*time.Second)
	p.waitFor(`document.querySelector('.rail-dot')?.classList.contains('is-working')`)
	p.waitFor(`document.activeElement === ` + dlRow(one))

	// Sites: a paced site with its requests in use, and until when it asked
	// the app to slow down, as host.changed says them; none in use, none
	// listed.
	until := time.Now().Add(time.Hour)
	hub.Publish("host.changed", polite.Host{Host: "civitai", InUse: 1, Limit: 2, WaitUntil: &until})
	site := `document.querySelector('.sidebar-fact')`
	p.waitFor(site + `?.textContent === 'civitai.com1 of 2' && ` + site + `.parentElement.querySelector('.sidebar-item-line')?.textContent.startsWith('Waiting until ')`)
	hub.Publish("host.changed", polite.Host{Host: "civitai", InUse: 0, Limit: 2})
	p.waitFor(`!` + site + ` && ![...document.querySelectorAll('.sidebar-label')].some((l) => l.textContent === 'Sites')`)

	// Space pauses it, keeping what came, and resumes it.
	p.press("Space")
	waitServer(t, "the pause", func() bool { return get(one).State == queue.Paused })
	p.waitFor(dlRow(one) + `?.classList.contains('is-paused') && document.activeElement === ` + dlRow(one))
	if get(one).DoneBytes == 0 {
		t.Fatal("paused with nothing done")
	}
	p.press("Space")
	waitServer(t, "the resume", func() bool { s := get(one).State; return s == queue.Queued || s == queue.Downloading })

	// Enter shows it in the pane: its name, and its parts as a map named in
	// words, which its tooltip says too.
	p.press("Enter")
	p.waitFor(`document.querySelector('.download-pane .pane-title')?.textContent === 'Aurora XL Base'`)
	p.waitWithin(`/^(\d+ of 8 parts done(, \d+ downloading)?|All 8 parts done), 8 MB each$/.test(document.querySelector('.download-pane .parts')?.getAttribute('aria-label') ?? '')`, 30*time.Second)
	p.waitFor(`document.querySelector('.download-pane .parts').dataset.tip === document.querySelector('.download-pane .parts').getAttribute('aria-label')`)

	// A second one, dragged above the first: the queue's order follows.
	two := add(second, "Moon LoRA", sd15, nil)
	p.waitWithin(dlRow(two)+`?.classList.contains('is-downloading')`, 30*time.Second)
	p.drag(dlSel(two), dlSel(one), func() bool {
		p.waitFor(`!document.querySelector('.download-drop-line').hidden`)
		return true
	})
	waitServer(t, "the new order", func() bool { got := order(); return len(got) == 2 && got[0] == two })
	p.waitFor(dlRow(two) + `?.getAttribute('aria-posinset') === '1'`)

	// Delete asks to cancel the first, focus on Keep downloading; kept, its
	// partial file stays on disk.
	click(p, dlSel(one)+` .row-name`)
	p.waitFor(`document.activeElement === ` + dlRow(one))
	p.press("Del")
	p.waitFor(`document.querySelector('.stage .dialog-title')?.textContent === 'Cancel Aurora XL Base?'`)
	p.waitFor(`document.activeElement?.textContent === 'Keep downloading'`)
	p.tabTo(`.stage input[value="delete"]`, true)
	p.press("Down")
	p.waitFor(`document.querySelector('.stage input[value="keep"]').checked`)
	p.tabTo(`.stage .dialog-action`, false)
	p.press("Enter")
	p.waitFor(`!` + dlRow(one))
	if d := get(one); d.State != queue.Cancelled || d.Removed == nil {
		t.Fatalf("cancelled: %+v", d)
	}
	part := transfer.PartPath(filepath.Join(root.Path, "checkpoints", "SD15", first.Name))
	if _, err := os.Stat(part); err != nil {
		t.Fatalf("the partial file wasn't kept: %v", err)
	}
	p.waitFor(`document.activeElement === ` + dlRow(two)) // focus stays in the list

	// The other finishes once the server is fast (for connections made from
	// now: pause and resume), under Done today, its file whole on disk; the
	// queue's one message says so, and the rail's dot goes.
	second.Set(func(b *testserver.Behaviour) { b.Rate = 0 })
	p.press("Space")
	waitServer(t, "the second's pause", func() bool { return get(two).State == queue.Paused })
	p.waitFor(`document.activeElement === ` + dlRow(two) + ` && ` + dlRow(two) + `.classList.contains('is-paused')`)
	p.press("Space")
	waitServerWithin(t, "the second download", diskWait, func() bool { return get(two).State == queue.Done })
	p.waitFor(dlRow(two) + `?.classList.contains('is-done') && [...document.querySelectorAll('.group-title')].some((g) => g.textContent === 'Done today')`)
	if err := second.Verify(filepath.Join(root.Path, "checkpoints", "SD15", second.Name)); err != nil {
		t.Fatal(err)
	}
	p.waitFor(`[...document.querySelectorAll('.message')].some((m) => m.textContent.includes('Moon LoRA is downloaded.'))`)
	p.waitFor(`document.querySelector('.rail-dot').hidden`)

	// Enter on it opens its model, once the library has it.
	a.scanned(t, 1)
	model := modelNamed(t, a, second.Name)
	p.waitFor(`document.activeElement === ` + dlRow(two))
	p.press("Enter")
	p.waitFor(here + ` === "#/model/` + strconv.FormatInt(model, 10) + `"`)
	p.eval(`history.back(), true`, nil)
	p.waitFor(here + ` === "#/downloads" && Boolean(` + dlRow(two) + `)`)

	// Its menu, from a right click: Remove from the list takes it off and
	// leaves its file where it is.
	p.rightClick(dlSel(two))
	p.waitFor(`[...document.querySelectorAll('.menu .menu-label')].map((b) => b.textContent).join('|') === 'Open|Show in folder|Remove from the list'`)
	p.press("End")
	p.press("Enter")
	waitServer(t, "the removal", func() bool { return get(two).Removed != nil })
	p.waitFor(`!` + dlRow(two))
	if err := second.Verify(filepath.Join(root.Path, "checkpoints", "SD15", second.Name)); err != nil {
		t.Fatalf("removed from the list, its file changed: %v", err)
	}
	logFocus(t, p, "after Remove from the list")

	// One that needs a folder: its row says why with the one button that
	// answers it; Choose a folder starts on the file's own reading, and the
	// folder chosen is the download's and is remembered.
	third := a.files.Add("neon_signage.safetensors", 1<<20)
	three := add(third, "Neon Signage v6", nil, &queue.Reading{Header: "lora", Service: "checkpoint", Disagrees: true})
	p.waitFor(dlRow(three) + `?.classList.contains('is-needs') && ` + dlRow(three) + `.querySelector('.row-line').textContent === 'Its file and its page disagree about what it is.'`)
	p.waitFor(`document.querySelector('.rail-dot')?.classList.contains('is-needs-you')`)
	click(p, dlSel(three)+` .row-name`)
	p.press("Space")
	p.waitFor(`document.querySelector('.stage .dialog-title')?.textContent === 'Where should Neon Signage v6 go?'`)
	p.waitFor(`document.querySelector('.stage .dialog-line')?.textContent.startsWith('Its file says LoRA; its ')`)
	p.waitFor(`document.querySelectorAll('.stage .choose-selects .select')[1]?.textContent.startsWith('LoRA')`)
	p.tabTo(`.stage .dialog-action`, false)
	p.press("Enter")
	waitServerWithin(t, "the folder chosen", diskWait, func() bool {
		d := get(three)
		return d.Dest != nil && d.Dest.Root == root.ID && d.Dest.Path == "loras/SDXL"
	})
	remembered, err := a.lib.Destinations(t.Context())
	if err != nil || len(remembered) != 1 || remembered[0].Kind != "lora" || remembered[0].Folder.Path != "loras/SDXL" {
		t.Fatalf("remembered %+v, %v", remembered, err)
	}
	waitServerWithin(t, "the third download", diskWait, func() bool { return get(three).State == queue.Done })
	if err := third.Verify(filepath.Join(root.Path, "loras", "SDXL", third.Name)); err != nil {
		t.Fatal(err)
	}

	// The Log names what happened, newest at the top.
	click(p, `.sidebar-item[href="#/downloads/log"]`)
	p.waitFor(crumb + ` === "Log"`)
	p.waitFor(`[...document.querySelectorAll('.log-line')].some((l) => l.querySelector('.log-name').textContent === 'Moon LoRA' && l.querySelector('.log-message').textContent === 'download done')`)
	p.waitFor(`/^\d+ lines today$/.test(document.querySelector('.panel-bar-words').textContent)`)

	// History: what ended before today. The one cancelled, put back a day,
	// shows under Yesterday, and its menu downloads it again from the add box.
	yesterday := time.Now().Add(-24 * time.Hour).UnixMilli()
	if err := a.db.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(context.Background(), `UPDATE downloads SET finished_ms = ?, removed_ms = ? WHERE id = ?`, yesterday, yesterday, one)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	click(p, `.sidebar-item[href="#/downloads/history"]`)
	p.waitFor(crumb + ` === "History"`)
	p.waitFor(`document.querySelector('.download-list .group-title')?.textContent === 'Yesterday' && ` + dlRow(one) + `?.querySelector('.row-line').textContent === 'Cancelled'`)
	p.tabTo(dlSel(one), false)
	p.press("Menu")
	p.waitFor(`document.querySelector('.menu .menu-label')?.textContent === 'Download again'`)
	p.press("Enter")
	p.waitFor(`!document.querySelector('.add-box').hidden && document.querySelector('.add-single')?.textContent.includes('aurora_xl_base')`)
	click(p, `.add-box .icon-button[aria-label="Close"]`)
	p.waitFor(`document.querySelector('.add-box').hidden`)

	// Limits: Speed opens its popover; a value that can't be used says why
	// and isn't saved; 5 is saved and the row says so.
	click(p, `.sidebar-setting[data-key="downloads.limits:speed"]`)
	p.waitFor(`document.activeElement?.matches('.popover input')`)
	p.typeText("fast")
	p.press("Enter")
	p.waitFor(`document.querySelector('.popover .field-reason:not([hidden])')?.textContent.startsWith('Type a speed in MB/s')`)
	p.eval(`document.activeElement.select(), true`, nil)
	p.typeText("5")
	p.press("Enter")
	waitServer(t, "the speed limit", func() bool { return a.settings.Get().Downloads.SpeedLimit == 5<<20 })
	p.waitFor(`document.querySelector('.popover .field-reason').hidden`)
	p.press("Esc")
	p.waitFor(`!document.querySelector('.popover') && document.querySelector('.sidebar-setting[data-key="downloads.limits:speed"] .sidebar-item-value')?.textContent === '5 MB/s'`)
	logFocus(t, p, "after the popover")

	// Under 1100 the pane is a sheet: a click on a download brings it out,
	// Esc puts it away and focus goes back to the row.
	click(p, `.sidebar-item[href="#/downloads"]`)
	p.waitFor(crumb + ` === "Queue" && Boolean(` + dlRow(three) + `)`)
	p.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1000, "height": 760, "deviceScaleFactor": 1, "mobile": false})
	p.waitFor(`document.querySelector('.frame').classList.contains('is-sheet-pane') && !document.querySelector('.download-pane').checkVisibility()`)
	fourth := a.files.Add("glass_morph.safetensors", 64<<20)
	slow(fourth)
	four := add(fourth, "Glass Morph", sd15, nil)
	p.waitWithin(dlRow(four)+`?.classList.contains('is-downloading')`, 30*time.Second)
	click(p, dlSel(four)+` .row-name`)
	p.waitFor(`document.querySelector('.download-pane').classList.contains('is-out') && document.querySelector('.download-pane').contains(document.activeElement)`)
	p.press("Esc")
	p.waitFor(`!document.querySelector('.download-pane').classList.contains('is-out') && document.activeElement === ` + dlRow(four))
	noConsoleErrors(t, p)
}

// TestTwoHundredDownloadsUpdateInTime fills the queue with 200 downloads and
// times a change from the server to the screen (performance.md: 100 ms from
// an event to the page), with no more than 80 rows in the page.
func TestTwoHundredDownloadsUpdateInTime(t *testing.T) {
	if testing.Short() {
		t.Skip("drives a browser")
	}
	a := startApp(t).withFolder(t)
	var last queue.Download
	for i := range 200 {
		d, err := a.queue.Add(t.Context(), queue.NewDownload{
			Identity: `{"n":` + strconv.Itoa(i) + `}`, Source: "direct", URL: a.files.URL("none"),
			Title: "Model " + strconv.Itoa(i), File: "model_" + strconv.Itoa(i) + ".safetensors", Size: 1 << 30, Priority: "last",
		}) // no folder: each waits for one, and none starts
		if err != nil {
			t.Fatal(err)
		}
		last = d
	}
	p := openBrowser(t)
	p.navigate(a.base + "/#/downloads&token=" + smokeToken)
	p.waitFor(loaded + ` && document.querySelectorAll('.download-row').length > 0 && document.querySelector('.sidebar-item[aria-current="page"] .sidebar-item-count')?.textContent === '200'`)
	var rows int
	p.eval(`document.querySelectorAll('.download-row').length`, &rows)
	if rows > 80 {
		t.Errorf("%d rows in the page; at most 80", rows)
	}

	id := strconv.FormatInt(last.ID, 10)
	p.eval(`window.seen = new Promise((resolve) => {
		const check = () => document.querySelector('.download-row[aria-posinset="1"]')?.dataset.id === '`+id+`';
		new MutationObserver((_, o) => { if (check()) { o.disconnect(); resolve(Date.now()); } })
			.observe(document.querySelector('.download-list'), { childList: true, subtree: true, attributes: true, characterData: true });
	}); true`, nil)
	sent := time.Now()
	if _, err := a.queue.Move(t.Context(), last.ID, 0); err != nil {
		t.Fatal(err)
	}
	var seen int64
	p.eval(`window.seen`, &seen)
	took := time.UnixMilli(seen).Sub(sent)
	t.Logf("200 downloads, event to screen: %s (budget 100 ms)", took)
	// Shared CI runners are no measure of a PC, so only a gross miss fails.
	if took > time.Second {
		t.Errorf("a change took %s to reach the screen", took)
	}
	p.eval(`document.querySelectorAll('.download-row').length`, &rows)
	if rows > 80 {
		t.Errorf("%d rows in the page after the move; at most 80", rows)
	}
	noConsoleErrors(t, p)
}
