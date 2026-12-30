package web

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/queue"
)

// seenWithin waits for the promise window.seen, which the page resolves with
// Date.now() once what it waits for is on the screen, and says how long that
// took from sent. Shared CI runners are no measure of a PC, so only a gross
// miss (a second against performance.md's 100 ms) fails.
func seenWithin(t *testing.T, p *page, what string, sent time.Time) {
	t.Helper()
	var seen int64
	p.eval(`window.seen`, &seen)
	took := time.UnixMilli(seen).Sub(sent)
	t.Logf("%s, event to screen: %s (budget 100 ms)", what, took)
	if took > time.Second {
		t.Errorf("%s took %s to reach the screen", what, took)
	}
}

// watchFor sets window.seen to a promise that resolves once cond holds in
// the page, checked on every change to it.
func watchFor(p *page, cond string) {
	p.eval(`window.seen = new Promise((resolve) => {
		const check = () => `+cond+`;
		if (check()) return resolve(Date.now());
		new MutationObserver((_, o) => { if (check()) { o.disconnect(); resolve(Date.now()); } })
			.observe(document.body, { childList: true, subtree: true, attributes: true, characterData: true });
	}); true`, nil)
}

// rowWith is the Activity row whose sentence holds words.
func rowWith(words string) string {
	return `[...document.querySelectorAll('.activity-row')].find((r) => r.textContent.includes(` + jsString(words) + `))`
}

// TestActivity drives Activity in the real app: a job running reaches the
// screen in time with its step, Stop from the keys keeps focus while it
// stops and asks no message; a move's entry fades in with Undo, which puts
// the files back on disk; a job that failed is a problem message that stays
// until closed while finished ones leave by themselves, and its row shows
// its details; a download waiting on the person is under Needs you, its
// Choose a folder opening Downloads; an entry heard reaches the screen in
// time; a narrow window keeps the list. Focus never falls to the page.
func TestActivity(t *testing.T) {
	if testing.Short() {
		t.Skip("drives a browser")
	}
	a, p, dir := libraryOf(t, "loras/a/moonlit_lake.safetensors", "loras/a/paper_cutout.safetensors")
	roots, err := a.lib.Roots(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	click(p, `.rail-place[data-place="activity"]`)
	p.waitFor(here + ` === "#/activity" && document.querySelector('.empty-title')?.textContent === "Nothing has happened yet"`)

	// A job the person asked for reaches the screen in time, with the step
	// it is on, how far beside its bar, and the sidebar's count.
	watchFor(p, `Boolean(document.querySelector('.activity-job'))`)
	sent := time.Now()
	stopped := make(chan struct{})
	j, err := a.jobs.Add(t.Context(), jobs.Spec{Kind: "identify-all", Lane: jobs.Network, Title: "Identifying 9 models", ByPerson: true},
		func(ctx context.Context, task *jobs.Task) error {
			task.Progress(jobs.Progress{Done: 3, Total: 9, Note: "glass_morph.safetensors"})
			<-ctx.Done()
			close(stopped)
			time.Sleep(600 * time.Millisecond) // the step in hand ends first
			return context.Cause(ctx)
		})
	if err != nil {
		t.Fatal(err)
	}
	seenWithin(t, p, "a job added", sent)
	p.waitFor(`[...document.querySelectorAll('.activity-job-line .row-fact')].map((f) => f.textContent).join(" | ") === "glass_morph.safetensors"` +
		` && document.querySelector('.activity-amount')?.textContent === "3 of 9"` +
		` && document.querySelector('.sidebar-item[href="#/activity/running"] .sidebar-item-count')?.textContent === "1"`)

	// Stop from the keys: the row is the list's Tab stop, its Stop the next.
	p.tabTo(`.activity-job`, false)
	p.press("Tab")
	p.waitFor(`document.activeElement?.matches('.activity-stop')`)
	p.press("Enter")
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop didn't reach the job")
	}
	p.waitFor(`document.activeElement?.matches('.activity-stop[aria-disabled="true"]') && document.querySelector('.activity-job-line').textContent === "Stopping…"`)
	waitServer(t, "the job stopped", func() bool {
		got, err := a.jobs.Get(t.Context(), j.ID)
		return err == nil && got.State == jobs.Cancelled
	})
	// Stopped, it leaves: nothing to tell, so no message, and focus goes to
	// what the empty list offers.
	p.waitFor(`!document.querySelector('.activity-job') && document.activeElement?.matches('.empty .button')`)
	logFocus(t, p, "the job stopped")
	time.Sleep(300 * time.Millisecond)
	if p.has(`.message`) {
		t.Error("a job the person stopped has a message")
	}

	// A move the person asked for: its entry fades in with Undo, and its
	// message says what came of it.
	moon := modelIn(t, a, "a", "moonlit_lake.safetensors")
	if _, err := a.lib.Move(t.Context(), library.Selection{IDs: []int64{moon}}, library.Dest{Folder: &library.Folder{Root: roots[0].ID, Path: "loras/b"}}); err != nil {
		t.Fatal(err)
	}
	moved := rowWith("Moved 1 model to loras / b.")
	p.waitFor(moved + `?.classList.contains('is-new') && ` + moved + `.querySelector('.activity-act')?.textContent === "Undo"`)
	p.waitFor(`[...document.querySelectorAll('.message:not(.message-problem)')].some((m) => m.textContent.includes('Moved') && m.querySelector('.message-action')?.textContent === "Undo")`)
	doneShown := time.Now()
	if _, err := os.Stat(filepath.Join(dir, "loras", "b", "moonlit_lake.safetensors")); err != nil {
		t.Fatalf("the move didn't happen: %v", err)
	}

	// A job the person asked for that fails: a problem message, and its row
	// with its details.
	if _, err := a.jobs.Add(t.Context(), jobs.Spec{Kind: "move", Lane: jobs.Light, Title: "Smoke check", ByPerson: true},
		func(context.Context, *jobs.Task) error { return errors.New("no luck") }); err != nil {
		t.Fatal(err)
	}
	p.waitFor(`document.querySelector('.message-problem')?.textContent.includes('Smoke check didn’t finish.')`)
	failed := rowWith("Smoke check didn’t finish.")
	p.waitFor(failed + `?.querySelector('.activity-act')?.textContent === "Details"`)
	p.eval(failed+`.querySelector('.activity-act').setAttribute('data-test', 'details'), true`, nil)
	click(p, `[data-test="details"]`)
	p.waitFor(`document.querySelector('dialog.stage[open] .dialog-title')?.textContent === "Smoke check" && document.querySelector('dialog.stage[open] .dialog-line').textContent.startsWith('Something went wrong')`)
	p.press("Esc")
	p.waitFor(`!document.querySelector('dialog.stage[open]') && document.activeElement?.matches('[data-test="details"]')`)

	// Undo on the entry puts the file back on disk, once.
	p.eval(moved+`.querySelector('.activity-act').setAttribute('data-test', 'undo'), true`, nil)
	click(p, `[data-test="undo"]`)
	waitServerWithin(t, "the file back", diskWait, func() bool {
		_, err := os.Stat(filepath.Join(dir, "loras", "a", "moonlit_lake.safetensors"))
		return err == nil
	})
	p.waitFor(`!` + moved + `.querySelector('.activity-act')`)
	logFocus(t, p, "Undo pressed")

	// Messages' three levels: what finished leaves by itself, the problem
	// stays until it is closed.
	click(p, `.panel-bar`) // the pointer off the messages, which holds them
	p.waitWithin(`!document.querySelector('.message:not(.message-problem)')`, 15*time.Second)
	if time.Since(doneShown) < 5*time.Second {
		t.Errorf("a finished job's message left after %s; it stays 6 s", time.Since(doneShown))
	}
	if !p.has(`.message-problem:not(.is-leaving)`) {
		t.Fatal("the problem left by itself")
	}
	click(p, `.message-problem .icon-button[aria-label="Close"]`)
	p.waitFor(`!document.querySelector('.message-problem:not(.is-leaving)')`)

	// A download that waits for a folder is under Needs you; Choose a folder
	// opens it in Downloads.
	if _, err := a.queue.Add(t.Context(), queue.NewDownload{Identity: `{"n":1}`, Source: "direct", URL: a.files.URL("none"),
		Title: "Aurora XL", File: "aurora_xl.safetensors", Size: 1 << 20, Priority: "last"}); err != nil {
		t.Fatal(err)
	}
	p.waitFor(`document.querySelector('.sidebar-item[href="#/activity/needs-you"] .sidebar-item-count')?.textContent === "1"`)
	click(p, `.sidebar-item[href="#/activity/needs-you"]`)
	p.waitFor(here + ` === "#/activity/needs-you" && ` + crumb + ` === "Needs you" && document.querySelectorAll('.activity-entry').length === 1` +
		` && document.querySelector('.activity-text').textContent === "Aurora XL needs a folder."` +
		` && document.querySelector('.activity-entry .activity-act').textContent === "Choose a folder"`)
	click(p, `.activity-entry .activity-act`)
	p.waitFor(here + ` === "#/downloads/queue/needs-you"`)

	// An entry heard comes back to Activity in time, faded in.
	click(p, `.rail-place[data-place="activity"]`)
	p.waitFor(here + ` === "#/activity/needs-you"`)
	click(p, `.sidebar-item[href="#/activity"]`)
	p.waitFor(here + ` === "#/activity" && Boolean(` + moved + `)`)
	watchFor(p, `Boolean(`+rowWith("The library was exported to smoke.json.")+`)`)
	sent = time.Now()
	if _, err := a.jobs.AddActivity(t.Context(), "library.exported", "The library was exported to smoke.json.", nil); err != nil {
		t.Fatal(err)
	}
	seenWithin(t, p, "an entry added", sent)
	var first string
	p.eval(`document.querySelector('.activity-entry .activity-text').textContent`, &first)
	if !strings.HasPrefix(first, "The library was exported") {
		t.Errorf("the newest entry isn't first: %q", first)
	}
	// The tabs: Library lists the moves and the export, not the download.
	click(p, `.pill-tab[data-id="library"]`)
	p.waitFor(here + ` === "#/activity/everything/library" && ![...document.querySelectorAll('.activity-text')].some((r) => r.textContent.includes('Aurora'))` +
		` && [...document.querySelectorAll('.activity-text')].some((r) => r.textContent.includes('exported'))`)

	// A narrow window keeps the list, the sidebar behind the rail.
	p.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 860, "height": 700, "deviceScaleFactor": 1, "mobile": false})
	p.waitFor(`document.querySelector('.frame').classList.contains('is-narrow-side') && document.querySelector('.activity-list').checkVisibility()`)
	var fits bool
	p.eval(`document.documentElement.scrollWidth <= innerWidth && document.querySelector('.activity-time').getBoundingClientRect().right <= innerWidth`, &fits)
	if !fits {
		t.Error("at 860 × 700 Activity doesn't fit")
	}
	p.call("Emulation.clearDeviceMetricsOverride", nil)

	noConsoleErrors(t, p)
}
