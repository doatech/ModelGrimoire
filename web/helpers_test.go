package web

// Helpers the smoke tests share: libraries and files made for a test, reads
// of the server's state, and what a person does in the page beyond cdp_test.go.

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/comfy"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/source/civitai"
	"github.com/doatech/modelgrimoire/internal/source/direct"
	"github.com/doatech/modelgrimoire/internal/source/huggingface"
	"github.com/doatech/modelgrimoire/internal/testserver"
)

// safetensors is a small safetensors header: metadata and F16 tensors.
func safetensors(meta map[string]string, tensors ...string) []byte {
	h := map[string]any{"__metadata__": meta}
	for i, n := range tensors {
		h[n] = map[string]any{"dtype": "F16", "shape": []int{2, 2}, "data_offsets": []int{8 * i, 8*i + 8}}
	}
	j, _ := json.Marshal(h)
	return append(binary.LittleEndian.AppendUint64(nil, uint64(len(j))), j...)
}

// startAddApp is the app with Civitai's and Hugging Face's recorded answers
// and the test server's files behind them.
func startAddApp(t *testing.T) *smokeApp {
	t.Helper()
	return startAppWith(t, func(files *testserver.Server, opts httpx.Options) *source.Registry {
		for _, svc := range []string{"huggingface", "civitai"} {
			if err := files.LoadAnswers(filepath.Join("..", "internal", "source", svc, "testdata", "answers.json")); err != nil {
				t.Fatal(err)
			}
		}
		client := httpx.NewTransfer(opts)
		return source.New(
			huggingface.New(httpx.NewAPI(opts), client, huggingface.Options{Base: files.Service, Token: func() string { return "hf_good" }, Local: true}),
			civitai.New(httpx.NewAPI(opts), client, civitai.Options{Base: files.Service, Token: func() string { return "civ_wrong" }, Local: true}),
			direct.New(client, direct.Options{}),
		)
	}).withFolder(t)
}

// loraFile writes a small LoRA: a safetensors header naming LoRA weights,
// and bytes of its own so no two are one file.
func loraFile(t *testing.T, path string, seed byte) {
	t.Helper()
	header := `{"lora_unet_a.lora_down.weight":{"dtype":"F16","shape":[8,2],"data_offsets":[0,32]},` +
		`"lora_unet_a.lora_up.weight":{"dtype":"F16","shape":[2,8],"data_offsets":[32,64]}}`
	b := binary.LittleEndian.AppendUint64(nil, uint64(len(header)))
	b = append(append(b, header...), bytes.Repeat([]byte{seed}, 64)...)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// scanned scans the library for the person and waits until it holds n models.
func (a *smokeApp) scanned(t *testing.T, n int) {
	t.Helper()
	if _, err := a.lib.Scan(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	waitServerWithin(t, strconv.Itoa(n)+" models", diskWait, func() bool {
		w, err := a.lib.Models(t.Context(), "", 0, 0)
		return err == nil && w.Total == n
	})
}

// manyModels puts n models in the library's database, as a scan of a big
// library would, without the files.
func (a *smokeApp) manyModels(t *testing.T, root string, n int) {
	t.Helper()
	now := time.Now().UnixMilli()
	err := a.db.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM n WHERE i < ? - 1)
			INSERT INTO models (root_id, rel_path, name, size, mtime_ms, kind, format, precision, added_ms, seen_ms, search)
			SELECT ?, printf('loras/set%02d/model_%05d.safetensors', i % 40, i), printf('model_%05d.safetensors', i),
				1048576 + i, 0, 'lora', 'safetensors', 'fp16', ? - i * 1000, 0, printf('model %05d', i) FROM n`, n, root, now)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// jobsIdle waits until no job waits or runs.
func (a *smokeApp) jobsIdle(t *testing.T) {
	t.Helper()
	waitServerWithin(t, "the jobs to end", diskWait, func() bool {
		w, err := a.jobs.List(t.Context(), 0, 50)
		if err != nil {
			return false
		}
		for _, j := range w.Items {
			if j.State == jobs.Queued || j.State == jobs.Running {
				return false
			}
		}
		return true
	})
}

// mkdir makes a folder and its parents, and answers it.
func mkdir(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// installs makes a ComfyUI and a Forge install under a home folder the app
// looks in, and answers the ComfyUI one's models folder.
func installs(t *testing.T, a *smokeApp) (home, comfyModels string) {
	t.Helper()
	home = t.TempDir()
	file := func(rel string, size int) {
		p := filepath.Join(home, filepath.FromSlash(rel))
		mkdir(t, filepath.Dir(p))
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	file("ComfyUI_windows_portable/ComfyUI/models/loras/moon.safetensors", 3000)
	file("ComfyUI_windows_portable/ComfyUI/models/checkpoints/aurora.safetensors", 5000)
	file("webui_forge_cu124/webui/models/Lora/glass.safetensors", 1000)
	a.places = comfy.Places{Folders: []string{home}}
	return home, filepath.Join(home, "ComfyUI_windows_portable", "ComfyUI", "models")
}

// leftover writes a file a scan lists as left over, last written ago.
func leftover(t *testing.T, path string, ago time.Duration) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("left over"), 0o644); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-ago)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

// modelIn is the id of the model of a file name in a folder of loras.
func modelIn(t testing.TB, a *smokeApp, folder, name string) int64 {
	t.Helper()
	var id int64
	if err := a.db.Read().QueryRow(`SELECT id FROM models WHERE rel_path = ?`, "loras/"+folder+"/"+name).Scan(&id); err != nil {
		t.Fatalf("%s/%s: %v", folder, name, err)
	}
	return id
}

// personalState is what a person keeps on a model: its note, its keep or
// remove mark, and whether it is a favourite.
type personalState struct {
	note, mark string
	fav        bool
}

// personalOf reads a model's personal state from the database.
func personalOf(t *testing.T, a *smokeApp, id int64) personalState {
	t.Helper()
	var s personalState
	if err := a.db.Read().QueryRow(`SELECT note, mark FROM models WHERE id = ?`, id).Scan(&s.note, &s.mark); err != nil {
		t.Fatal(err)
	}
	rows, err := a.db.Read().Query(`SELECT cm.model_id FROM collection_models cm JOIN collections c ON c.id = cm.collection_id WHERE c.builtin = 'favourites'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var m int64
		rows.Scan(&m)
		if m == id {
			s.fav = true
		}
	}
	return s
}

// libraryOf is the app over a library folder of LoRAs at rels, scanned, open
// in a browser.
func libraryOf(t *testing.T, rels ...string) (*smokeApp, *page, string) {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	a := startApp(t)
	dir := filepath.Join(t.TempDir(), "lib")
	for i, rel := range rels {
		loraFile(t, filepath.Join(dir, filepath.FromSlash(rel)), byte(i+1))
	}
	if _, err := a.lib.AddRoot(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	a.scanned(t, len(rels))
	p := openBrowser(t)
	a.open(t, p)
	return a, p, dir
}

// onBody holds while focus has fallen to the page.
const onBody = `document.activeElement === document.body || document.activeElement === null`

// logFocus logs where focus is, and fails the test if it fell to the page.
func logFocus(t *testing.T, p *page, what string) {
	t.Helper()
	var body bool
	p.eval(onBody, &body)
	t.Logf("%s: focus on %q (body: %v)", what, p.focused(), body)
	if body {
		t.Errorf("%s: focus fell to the page", what)
	}
}

// has says whether an element matches the CSS selector now.
func (p *page) has(selector string) bool {
	p.t.Helper()
	var at bool
	p.eval(`Boolean(document.querySelector(`+jsString(selector)+`))`, &at)
	return at
}

// click presses the left button on the middle of what the CSS selector finds.
func click(p *page, selector string) {
	x, y := p.middle(selector)
	for _, typ := range []string{"mousePressed", "mouseReleased"} {
		p.call("Input.dispatchMouseEvent", map[string]any{"type": typ, "x": x, "y": y, "button": "left", "buttons": 1, "clickCount": 1})
	}
}

// hold pauses requests whose URL matches pattern and method is method for d.
func hold(p *page, pattern, method string, d time.Duration) {
	p.mu.Lock()
	p.listen["Fetch.requestPaused"] = func(params json.RawMessage) {
		var ev struct {
			RequestID string `json:"requestId"`
			Request   struct{ Method, URL string }
		}
		json.Unmarshal(params, &ev)
		go func() {
			if ev.Request.Method == method {
				time.Sleep(d)
			}
			// Sent without waiting for its answer: the test may have ended
			// meanwhile, and a call would fail it after the fact.
			p.mu.Lock()
			p.nextID++
			id := p.nextID
			p.mu.Unlock()
			msg, _ := json.Marshal(map[string]any{"id": id, "method": "Fetch.continueRequest", "params": map[string]any{"requestId": ev.RequestID}})
			p.send(msg)
		}()
	}
	p.mu.Unlock()
	p.call("Fetch.enable", map[string]any{"patterns": []map[string]any{{"urlPattern": pattern}}})
}

// chooseFile answers the next file dialog the page opens with a .json of
// text, as a person choosing a file would.
func chooseFile(p *page, name, text string) {
	p.eval(`(() => {
		const click = HTMLInputElement.prototype.click;
		HTMLInputElement.prototype.click = function () {
			if (this.type !== 'file') return click.call(this);
			HTMLInputElement.prototype.click = click;
			const dt = new DataTransfer();
			dt.items.add(new File([`+jsString(text)+`], `+jsString(name)+`, { type: 'application/json' }));
			this.files = dt.files;
			this.dispatchEvent(new Event('change'));
		};
		return true;
	})()`, nil)
}

// tabToEl presses Tab, or Shift Tab, until focus is on the element expr
// answers (a CSS selector can't name a row by its words).
func (p *page) tabToEl(expr string, back bool) {
	p.t.Helper()
	key := "Tab"
	if back {
		key = "Shift+Tab"
	}
	for range 120 {
		var at bool
		p.eval(`(() => { const want = `+expr+`; return Boolean(want) && document.activeElement === want; })()`, &at)
		if at {
			return
		}
		p.press(key)
	}
	var where string
	p.eval(`document.activeElement?.outerHTML.slice(0, 120) ?? ''`, &where)
	p.t.Fatalf("Tab didn't reach %s; focus is on %s", expr, where)
}

// exists says whether a file is there.
func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
