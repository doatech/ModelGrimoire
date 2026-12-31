package web

import (
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/comfy"
	"github.com/doatech/modelgrimoire/internal/queue"
	"github.com/doatech/modelgrimoire/internal/server"
	"github.com/doatech/modelgrimoire/internal/testserver"
)

// addRow is the add box's row whose words hold text.
func addRow(text string) string {
	return `[...document.querySelectorAll('.add-row')].find((r) => r.textContent.includes(` + jsString(text) + `))`
}

// pasteIn pastes text on target (an expression), as Ctrl V does.
func pasteIn(p *page, target, text string) {
	p.eval(`(() => { const dt = new DataTransfer(); dt.setData('text/plain', `+jsString(text)+`);
		(`+target+`).dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true })); return true; })()`, nil)
}

// dropFile drops a file of text named name on the window, as one dragged
// from Explorer.
func dropFile(p *page, name, typ, text string) {
	p.eval(`(() => { const dt = new DataTransfer(); dt.items.add(new File([`+jsString(text)+`], `+jsString(name)+`, { type: `+jsString(typ)+` }));
		document.body.dispatchEvent(new DragEvent('dragover', { dataTransfer: dt, bubbles: true, cancelable: true }));
		document.body.dispatchEvent(new DragEvent('drop', { dataTransfer: dt, bubbles: true, cancelable: true })); return true; })()`, nil)
}

// allDownloads is every download, in the queue and in history.
func allDownloads(t *testing.T, a *smokeApp) []queue.Download {
	t.Helper()
	var all []queue.Download
	for _, history := range []bool{false, true} {
		l, err := a.queue.ListQueue(t.Context(), history, "", 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, l.Items...)
	}
	return all
}

// TestAddingModelsFromLinks pastes a list into the add box and downloads it
// with the keys, against recorded Civitai and Hugging Face answers and the
// test server: a Civitai checkpoint, a Hugging Face LoRA, a direct link, the
// first link again named another way, a bad link, a gated repository, an
// early-access version, one the token is wrong for, and a file nothing
// tells the kind of. A row each; the one that needs the person is answered
// with its first folder; Download takes the ready ones, each file lands in
// its folder, and the rows left say why, kept when the box is put away.
func TestAddingModelsFromLinks(t *testing.T) {
	if testing.Short() {
		t.Skip("drives a browser")
	}
	a := startAddApp(t)
	roots, err := a.lib.Roots(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	checkpoint := a.files.Add("dreamshaper_8.safetensors", 2<<20)
	checkpoint.SetHead(safetensors(map[string]string{"modelspec.architecture": "stable-diffusion-v1"},
		"model.diffusion_model.input_blocks.0.0.weight", "first_stage_model.encoder.down.0.block.0.conv1.weight",
		"cond_stage_model.transformer.text_model.encoder.layers.0.mlp.fc1.weight"))
	lora := a.files.Add("moonlit_lake.safetensors", 2<<20)
	lora.SetHead(safetensors(map[string]string{"ss_network_module": "networks.lora", "ss_base_model_version": "sdxl_base_v1-0", "ss_network_dim": "32"},
		"lora_unet_input_blocks_4_1_proj_in.lora_down.weight", "lora_unet_input_blocks_4_1_proj_in.lora_up.weight"))
	vae := a.files.Add("sdxl_vae.safetensors", 1<<20)
	vae.SetHead(safetensors(map[string]string{}, "encoder.down.0.block.0.conv1.weight", "decoder.up.0.block.0.conv1.weight", "quant_conv.weight"))
	unsure := a.files.Add("night_city.safetensors", 1<<20) // no header to read: a guess, which needs the person

	list := strings.Join([]string{
		"https://civitai.com/models/4384?modelVersionId=128713",
		a.files.Service + "/moonlit/lake-lora/blob/main/moonlit_lake.safetensors",
		a.files.URL(vae.Name),
		"https://civitai.red/model-versions/128713", // the first again
		"https://civitai.com/models/abc",
		a.files.Service + "/meta-llama/Gated-1B/blob/main/model.safetensors",
		"https://civitai.com/model-versions/777",
		"https://civitai.com/model-versions/779",
		a.files.URL(unsure.Name),
	}, "\n")

	p := openBrowser(t)
	a.open(t, p)
	click(p, `.sidebar-add`)
	p.waitFor(`!document.querySelector('.add-box').hidden && document.activeElement?.classList.contains('add-field')`)
	pasteIn(p, `document.activeElement`, list)

	// A row per link; the second Civitai link names the first's version, so
	// it counts once.
	rows := `[...document.querySelectorAll('.add-row')]`
	p.waitWithin(rows+`.length === 8 && !document.querySelector('.add-row[data-state="looking"], .add-row[data-state="waiting"]')`, 60*time.Second)
	for text, want := range map[string]string{
		"DreamShaper 8": "ready", "moonlit/lake-lora": "ready", vae.Name: "ready", unsure.Name: "needs",
		"civitai.com/models/abc": "failed", "Gated-1B": "failed", "v4.0 preview": "refused", "v4.0 members": "refused",
	} {
		p.waitFor(addRow(text) + `?.dataset.state === ` + jsString(want))
	}
	p.waitFor(`document.querySelector('.add-tabs .pill-tab[aria-selected="true"]').textContent === 'Links8'`)
	// Each refusal says why on its row; one its service's page helps offers it.
	var refusals int
	p.eval(rows+`.filter((r) => ['failed', 'refused'].includes(r.dataset.state) && r.querySelector('.add-row-line').textContent.length > 10).length`, &refusals)
	if refusals != 4 {
		t.Errorf("%d rows say why they can't be added; want 4", refusals)
	}
	if !p.has(`.add-row .add-act`) {
		t.Error("no refused row offers its page or Try again")
	}
	p.waitFor(addRow("moonlit/lake-lora") + `.querySelector('.add-row-line').textContent.startsWith('LoRA for SDXL')`)
	// The foot says only what Download and the rows can't: who needs you.
	p.waitFor(`document.querySelector('.add-foot .add-needs').textContent === '1 needs you' && document.querySelector('.add-foot .add-download').textContent === 'Download 3'`)

	// The one that needs the person takes its first folder, from the keys.
	p.tabTo(`.add-row[data-state="needs"] .add-answers .button`, false)
	var chosen string
	p.eval(`document.activeElement.textContent`, &chosen)
	p.press("Enter")
	p.waitFor(addRow(unsure.Name) + `.dataset.state === 'ready'`)
	p.waitFor(`document.querySelector('.add-foot .add-download').textContent === 'Download 4'`)

	// Download takes the ready rows; the box stays on those left.
	p.tabTo(`.add-foot .add-download`, false)
	p.press("Enter")
	p.waitFor(rows + `.length === 4 && ` + rows + `.every((r) => ['failed', 'refused'].includes(r.dataset.state))`)
	// Esc puts it away, focus going back; it keeps what was in it.
	p.press("Esc")
	p.waitFor(`document.querySelector('.add-box').hidden && document.activeElement?.classList.contains('sidebar-add')`)
	click(p, `.sidebar-add`)
	p.waitFor(`!document.querySelector('.add-box').hidden && ` + rows + `.length === 4`)

	want := map[string]string{
		checkpoint.Name: "checkpoints/SD1.5",
		lora.Name:       "loras/SDXL",
		vae.Name:        "vae",
		unsure.Name:     strings.ReplaceAll(chosen, " / ", "/"),
	}
	waitServerWithin(t, "four downloads done", 60*time.Second, func() bool {
		done := 0
		for _, d := range allDownloads(t, a) {
			if d.State == queue.Done {
				done++
			}
		}
		return done == len(want)
	})
	for _, f := range []*testserver.File{checkpoint, lora, vae, unsure} {
		if err := f.Verify(filepath.Join(roots[0].Path, filepath.FromSlash(want[f.Name]), f.Name)); err != nil {
			t.Error(err)
		}
	}
	// The bad link and the refused ones are refused by the API, which the
	// browser logs; nothing else is.
	noConsoleErrors(t, p, "/api/resolve")
}

// TestALinkGivenAtLaunchOpensTheAddBox starts the app with a
// modelgrimoire:// link, as a launch by one does, and holds the page's first
// read of the library folders back: the add box opens with the link once
// they are read, held, nothing looked up until Look it up (#205). A reload
// doesn't open it again.
func TestALinkGivenAtLaunchOpensTheAddBox(t *testing.T) {
	if testing.Short() {
		t.Skip("drives a browser")
	}
	const link = "https://civitai.com/models/4384?modelVersionId=128713"
	var resolved int
	a := startApp(t, func(o *server.Options) {
		o.Link = "modelgrimoire://add?url=" + url.QueryEscape(link)
	}).withFolder(t)
	p := openBrowser(t)
	hold(p, "*/api/roots*", "GET", 2*time.Second)
	a.open(t, p)
	p.waitFor(`!document.querySelector('.add-box').hidden && document.querySelector('.add-single')?.dataset.state === 'held'`)
	p.waitFor(`document.querySelector('.add-single .add-tag-name').textContent === 'civitai.com/models/4384'`)
	p.waitFor(`document.querySelector('.add-single .add-download').textContent === 'Look it up'`)
	time.Sleep(300 * time.Millisecond)
	p.eval(`performance.getEntriesByType('resource').filter((e) => e.name.includes('/api/resolve')).length`, &resolved)
	if resolved != 0 {
		t.Errorf("a handed link was looked up %d times before it was asked to be", resolved)
	}
	// Asked for once: a reload doesn't open it again.
	p.navigate(a.base + "/?again#token=" + smokeToken)
	p.waitFor(loaded)
	time.Sleep(300 * time.Millisecond)
	if p.has(`.add-box:not([hidden])`) {
		var what string
		p.eval(`document.querySelector('.add-box').textContent`, &what)
		t.Errorf("the launch link opened the add box again after a reload: %s", what)
	}
	noConsoleErrors(t, p)
}

// TestTheWorkflowTab drops a workflow on the window and works with what it
// needs from the keys: the rows, here and missing, those of muted nodes last;
// the snippet of a folder ComfyUI doesn't read; Show opening a model;
// Look up putting a link to this PC in the Links tab, where, not typed, it
// is refused until the person pastes it; and Copy with your file paths.
func TestTheWorkflowTab(t *testing.T) {
	if testing.Short() {
		t.Skip("drives a browser")
	}
	a := startApp(t)
	home := t.TempDir()
	install := filepath.Join(home, "ComfyUI", "models")
	loraFile(t, filepath.Join(install, "loras", "SDXL", "neon.safetensors"), 1)
	if err := os.WriteFile(filepath.Join(home, "ComfyUI", "main.py"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	mine := t.TempDir()
	loraFile(t, filepath.Join(mine, "loras", "moon.safetensors"), 2)
	a.places = comfy.Places{Folders: []string{home}}
	for _, d := range []string{install, mine} {
		if _, err := a.lib.AddRoot(t.Context(), d); err != nil {
			t.Fatal(err)
		}
	}
	a.scanned(t, 2)
	gone := a.files.Add("gone.safetensors", 1<<10)
	wf := `{"nodes":[
		{"id":1,"type":"LoraLoader","mode":0,"widgets_values":["SDXL\\neon.safetensors",1,1]},
		{"id":2,"type":"LoraLoader","mode":0,"widgets_values":["moon.safetensors",1,1]},
		{"id":3,"type":"LoraLoader","mode":0,"widgets_values":["gone.safetensors",1,1]},
		{"id":4,"type":"VAELoader","mode":0,"widgets_values":["lost_vae.safetensors"]},
		{"id":5,"type":"LoraLoader","mode":4,"widgets_values":["bypassed.safetensors",1,1]}],
		"models":[{"name":"gone.safetensors","directory":"loras","url":"` + a.files.URL(gone.Name) + `"}]}`
	p := openBrowser(t)
	a.open(t, p)

	wfRow := func(name string) string {
		return `[...document.querySelectorAll('.add-wf-row')].find((r) => r.dataset.name === ` + jsString(name) + `)`
	}
	dropFile(p, "flow.json", "application/json", wf)
	p.waitFor(`!document.querySelector('.add-box').hidden && document.querySelector('.add-tabs .pill-tab[aria-selected="true"]').dataset.id === 'workflow'`)
	p.waitFor(`document.querySelector('.add-wf-what')?.textContent === 'ComfyUI workflow'`)
	p.waitFor(`document.querySelector('.add-wf-pane .add-summary').textContent === '1 has no link'`)
	p.waitFor(wfRow(`SDXL\neon.safetensors`) + `?.dataset.state === 'here' && ` + wfRow("gone.safetensors") + `.dataset.state === 'link' && ` + wfRow("lost_vae.safetensors") + `.dataset.state === 'missing'`)
	p.waitFor(wfRow("lost_vae.safetensors") + `.querySelector('.add-wf-kind').textContent === 'VAE'`)
	// The files of nodes that are off come last, under their head.
	p.waitFor(`[...document.querySelectorAll('.add-wf-rows > li')].slice(-2).map((r) => r.dataset.name ?? r.textContent).join('|') === 'In muted or bypassed nodes|bypassed.safetensors'`)

	// The folder ComfyUI doesn't read says so, with its snippet.
	p.waitFor(wfRow("moon.safetensors") + `.textContent.includes('ComfyUI doesn’t read this folder')`)
	p.tabToEl(wfRow("moon.safetensors")+`.querySelector('.add-wf-snippet')`, false)
	p.press("Enter")
	p.waitFor(`document.querySelector('.stage[open] .snippet')?.textContent.includes('loras')`)
	p.press("Esc")
	p.waitFor(`!document.querySelector('.stage[open]') && document.activeElement?.classList.contains('add-wf-snippet')`)

	// Copy with your file paths writes the workflow with the local names.
	p.eval(`(() => { navigator.clipboard.writeText = async (t) => { window.copied = t; }; return true; })()`, nil)
	click(p, `.add-copy`)
	p.waitFor(`document.querySelector('.add-copy').textContent === 'Copied' && JSON.parse(window.copied).nodes.length === 5`)

	// Look up puts its link in the Links tab. A workflow's link to this PC
	// isn't the person's: it is refused, saying to paste it; pasted, it is
	// theirs and looked up again.
	p.tabToEl(wfRow("gone.safetensors")+`.querySelector('.add-wf-act')`, false)
	// The box shows the Links tab once the link is read; its row in the
	// Workflow tab says where it went (seen below, back on that tab).
	p.press("Enter")
	click(p, `.add-tabs [data-id="link"]`)
	p.waitFor(`document.querySelector('.add-single')?.dataset.state === 'failed' && document.querySelector('.add-single').textContent.includes('Paste it here')`)
	pasteIn(p, `document.body`, a.files.URL(gone.Name))
	p.waitFor(`document.querySelector('.add-single')?.dataset.state === 'needs' || document.querySelector('.add-single')?.dataset.state === 'ready'`)

	// Show opens a model here.
	click(p, `.add-tabs [data-id="workflow"]`)
	p.waitFor(wfRow("gone.safetensors") + `?.textContent.includes('In the Links tab')`)
	p.tabToEl(wfRow(`SDXL\neon.safetensors`)+`.querySelector('.add-wf-act')`, true)
	p.press("Enter")
	neon := modelNamed(t, a, "neon.safetensors")
	p.waitFor(`location.hash === '#/model/` + strconv.FormatInt(neon, 10) + `'`)
	// The add box moves over for its Details, so they come before a click there.
	p.waitFor(`document.querySelector('.model-pane')?.checkVisibility()`)

	// A file that isn't a workflow says so in the well.
	dropFile(p, "notes.json", "application/json", `{"hello": 1}`)
	p.waitFor(`document.querySelector('.add-wf-refused-title')?.textContent === 'No workflow in this file'`)
	// Choose another file reads the one chosen in the browser's own dialog.
	chooseFile(p, "again.json", wf)
	click(p, `.add-wf-head .button-ghost`)
	p.waitFor(`document.querySelector('.add-file-name')?.textContent === 'again.json' && document.querySelectorAll('.add-wf-row').length === 5`)
	// An export dropped is Restore's: its dialog opens over the add box.
	dropFile(p, "library.json", "application/json", `{"format": "model-grimoire-library", "version": 1}`)
	p.waitFor(`document.querySelector('.stage[open] .dialog-title')?.textContent === 'Restore from library.json'`)
	p.press("Esc")
	p.waitFor(`!document.querySelector('.stage').open`)
	noConsoleErrors(t, p, "/api/resolve", "/api/workflows/needs")
}

// TestAddingAFolderOnThisPC adds a folder from the add box: the folder
// dialog's answer is shown with what a first look finds before anything is
// added; a folder inside a library folder says why and adds nothing; Add as a
// library folder adds it and shows it in the Library.
func TestAddingAFolderOnThisPC(t *testing.T) {
	if testing.Short() {
		t.Skip("drives a browser")
	}
	a := startApp(t).withFolder(t)
	roots, err := a.lib.Roots(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	stuff := t.TempDir()
	loraFile(t, filepath.Join(stuff, "loras", "moon.safetensors"), 1)
	inside := mkdir(t, filepath.Join(roots[0].Path, "loras"))
	a.chooser.folders = []string{inside, stuff}
	p := openBrowser(t)
	a.open(t, p)
	click(p, `.sidebar-add`)
	click(p, `.add-tabs [data-id="folder"]`)
	p.waitFor(`document.querySelector('.add-folder-pane .button-main')?.textContent === 'Choose a folder…'`)
	click(p, `.add-folder-pane .button-main`)
	// Inside a library folder: it says why, and the button waits.
	p.waitFor(`document.querySelector('.add-folder-path')?.textContent === ` + jsString(inside) + ` && document.querySelector('.add-folder-why').textContent.includes('inside the library folder')`)
	p.waitFor(`document.activeElement?.textContent === 'Choose another folder…'`)
	click(p, `.add-folder-foot .button-main`)
	time.Sleep(200 * time.Millisecond)
	if r, _ := a.lib.Roots(t.Context()); len(r) != 1 {
		t.Fatalf("a folder inside a library folder was added: %+v", r)
	}
	// Another: shown with what is in it, then added.
	p.tabTo(`.add-folder-foot .button-pill`, true)
	p.press("Enter")
	p.waitFor(`document.querySelector('.add-folder-path')?.textContent === ` + jsString(stuff) + ` && /^About 1 model\|\d+ B\|ComfyUI$/.test([...document.querySelectorAll('.add-folder-found .row-fact, .add-folder-found .tag')].map((x) => x.textContent).join('|'))`)
	if r, _ := a.lib.Roots(t.Context()); len(r) != 1 {
		t.Fatalf("a folder was added before Add as a library folder: %+v", r)
	}
	p.waitFor(`document.activeElement?.textContent === 'Add as a library folder'`)
	p.press("Enter")
	p.waitFor(`document.querySelector('.add-box').hidden && location.hash.startsWith('#/library/folder/')`)
	r, _ := a.lib.Roots(t.Context())
	if len(r) != 2 || r[1].Path != stuff {
		t.Fatalf("roots %+v", r)
	}
	a.jobsIdle(t)
	noConsoleErrors(t, p)
}
