package server

import (
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/doatech/modelgrimoire/internal/comfy"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/workflow"
)

// What a workflow needs is read from its JSON or a file's data, never a path;
// each model here says where, and one missing gives its link.
func TestWorkflowNeedsRoute(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	lora(t, filepath.Join(dir, "loras", "SDXL", "neon.safetensors"))
	if _, err := f.library.AddRoot(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	f.scanned(t)
	roots, _ := f.library.Roots(t.Context())
	wf := `{"nodes":[{"id":1,"type":"LoraLoader","mode":0,"widgets_values":["SDXL\\neon.safetensors",1,1]},
		{"id":2,"type":"LoraLoader","mode":4,"widgets_values":["gone.safetensors",1,1]}],
		"models":[{"name":"gone.safetensors","directory":"loras","url":"https://civitai.com/api/download/models/1"}]}`
	body, _ := json.Marshal(map[string]string{"workflow": wf})
	data, _ := json.Marshal(map[string]string{"name": "flow.json", "data": base64.StdEncoding.EncodeToString([]byte(wf))})
	for _, b := range []string{string(body), string(data)} {
		w := f.do(t, req{method: "POST", path: "/api/workflows/needs", body: b})
		var got workflow.Needed
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		if got.From != "workflow" || !got.Fixed || len(got.Items) != 2 {
			t.Fatalf("%+v", got)
		}
		here, gone := got.Items[0], got.Items[1]
		if here.State != "here" || len(here.Here) != 1 || here.Here[0].Root != roots[0].ID || here.Here[0].Path != "loras/SDXL/neon.safetensors" || here.Off {
			t.Errorf("here: %+v", here)
		}
		if gone.State != "link" || gone.Host != "civitai.com" || !gone.Off || len(gone.Here) != 0 {
			t.Errorf("gone: %+v", gone)
		}
	}

	for b, want := range map[string]string{
		`{}`:                                 "Send a workflow",
		`{"workflow": "{}", "data": "e30="}`: "Send a workflow",
		`{"name": "a.png", "data": "not base64!"}`: "isn't base64",
		`{"name": "a.gif", "data": "R0lGODlh"}`:    "isn't a PNG, WebP or JPEG",
		`{"workflow": "{\"nodes\": 1}"}`:           "has no nodes",
		// A path is never taken: a body naming one is refused whole.
		`{"workflow": "{\"nodes\": []}", "path": "/etc/hosts"}`: "path",
	} {
		w := f.do(t, req{method: "POST", path: "/api/workflows/needs", body: b})
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %d %s", b, w.Code, w.Body.String())
		}
	}
	big, _ := json.Marshal(map[string]string{"name": "big.png", "data": base64.StdEncoding.EncodeToString(make([]byte, workflow.MaxText+1))})
	if w := f.do(t, req{method: "POST", path: "/api/workflows/needs", body: string(big)}); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("8 MiB and a byte: %d %s", w.Code, w.Body.String())
	}
}

// A fixed copy is answered to be copied, or written where the person chose
// in the save dialog, which starts in ComfyUI's workflows folder when the
// main library folder is an install's models; it never replaces a file.
func TestWorkflowFixedCopyRoute(t *testing.T) {
	f := newFixture(t)
	home := t.TempDir()
	install := filepath.Join(home, "ComfyUI", "models")
	lora(t, filepath.Join(install, "loras", "SDXL", "neon.safetensors"))
	workflows := mkdir(t, filepath.Join(home, "ComfyUI", "user", "default", "workflows"))
	f.places = comfy.Places{Folders: []string{home}}
	if _, err := f.library.AddRoot(t.Context(), install); err != nil {
		t.Fatal(err)
	}
	f.scanned(t)
	wf := `{"nodes":[{"id":1,"type":"LoraLoader","mode":0,"widgets_values":["neon.safetensors",1,1]}]}`
	body := func(save bool) string {
		b, _ := json.Marshal(map[string]any{"name": "ComfyUI_00042_.png", "data": base64.StdEncoding.EncodeToString([]byte(wf)), "save": save})
		return string(b)
	}
	local := "SDXL" + string(filepath.Separator) + "neon.safetensors"
	w := f.do(t, req{method: "POST", path: "/api/workflows/fixed-copy", body: body(false)})
	var got struct{ From, JSON, Saved string }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.From != "workflow" || got.Saved != "" {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if want, _ := json.Marshal(local); !strings.Contains(got.JSON, string(want)) {
		t.Fatalf("not fixed: %s", got.JSON)
	}

	// Saved: where the dialog says, the next free name when it is taken.
	taken := filepath.Join(workflows, "ComfyUI_00042_.json")
	if err := os.WriteFile(taken, []byte("theirs"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.chooser.saves = []string{taken, ""}
	w = f.do(t, req{method: "POST", path: "/api/workflows/fixed-copy", body: body(true)})
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Saved != filepath.Join(workflows, "ComfyUI_00042_-2.json") {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	if b, _ := os.ReadFile(taken); string(b) != "theirs" {
		t.Errorf("replaced: %q", b)
	}
	if b, _ := os.ReadFile(got.Saved); string(b) != got.JSON {
		t.Errorf("saved %q", b)
	}
	if f.chooser.savedIn[0] != workflows+"|ComfyUI_00042_.json" {
		t.Errorf("the dialog started in %q", f.chooser.savedIn[0])
	}
	// Cancelled: nothing written.
	if w := f.do(t, req{method: "POST", path: "/api/workflows/fixed-copy", body: body(true)}); w.Code != http.StatusNoContent {
		t.Errorf("cancelled: %d %s", w.Code, w.Body.String())
	}
	// Parameters give no fixed copy.
	png := []byte("\x89PNG\r\n\x1a\n")
	text := "parameters\x00a cat\nSteps: 20, Model: neon"
	png = binary.BigEndian.AppendUint32(png, uint32(len(text)))
	png = append(append(append(png, "tEXt"...), text...), 0, 0, 0, 0)
	params, _ := json.Marshal(map[string]string{"name": "a.png", "data": base64.StdEncoding.EncodeToString(png)})
	if w := f.do(t, req{method: "POST", path: "/api/workflows/fixed-copy", body: string(params)}); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "no fixed copy") {
		t.Errorf("parameters: %d %s", w.Code, w.Body.String())
	}

	// While another dialog is open, it waits for none: busy.
	f.srv.dialog.Lock()
	if w := f.do(t, req{method: "POST", path: "/api/workflows/fixed-copy", body: body(true)}); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "busy") {
		t.Errorf("busy: %d %s", w.Code, w.Body.String())
	}
	f.srv.dialog.Unlock()

	// With the main folder elsewhere, the dialog starts in the workflows
	// folder setting.
	other, err := f.library.AddRoot(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.library.ChangeRoot(t.Context(), other.ID, library.RootChange{Main: new(true)}); err != nil {
		t.Fatal(err)
	}
	mine := t.TempDir()
	f.chooser.answers = []string{mine}
	if w := f.do(t, req{method: "POST", path: "/api/settings/folder", body: `{"field": "pictures.workflowsFolder", "dialog": true}`}); w.Code != http.StatusOK {
		t.Fatalf("workflows folder: %d %s", w.Code, w.Body.String())
	}
	f.do(t, req{method: "POST", path: "/api/workflows/fixed-copy", body: body(true)})
	if got := f.chooser.savedIn[len(f.chooser.savedIn)-1]; got != mine+"|ComfyUI_00042_.json" {
		t.Errorf("the dialog started in %q", got)
	}

	// Without the window, nothing is saved.
	f.srv.opts.Chooser = nil
	if w := f.do(t, req{method: "POST", path: "/api/workflows/fixed-copy", body: body(true)}); w.Code != http.StatusConflict {
		t.Errorf("no window: %d %s", w.Code, w.Body.String())
	}
}

// A model's own pictures come after its samples and the pictures beside it,
// by index, never by a path; a file that isn't a picture isn't served.
// withOwnPicture is a library of one LoRA with a picture beside it and one
// of the person's own that used it, read from an output folder: its id,
// the picture beside it, the person's and the folder that holds it.
func withOwnPicture(t *testing.T) (f *fixture, id int64, beside string, png []byte, out string) {
	f = newFixture(t)
	dir := t.TempDir()
	lora(t, filepath.Join(dir, "loras", "neon.safetensors"))
	beside = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR beside"
	if err := os.WriteFile(filepath.Join(dir, "loras", "neon.preview.png"), []byte(beside), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := f.library.AddRoot(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	f.scanned(t)
	out = t.TempDir()
	prompt := `{"1":{"class_type":"LoraLoader","inputs":{"lora_name":"neon.safetensors"}}}`
	png = []byte("\x89PNG\r\n\x1a\n")
	text := "prompt\x00" + prompt
	png = binary.BigEndian.AppendUint32(png, uint32(len(text)))
	png = append(append(append(png, "tEXt"...), text...), 0, 0, 0, 0)
	if err := os.WriteFile(filepath.Join(out, "a.png"), png, 0o644); err != nil {
		t.Fatal(err)
	}
	f.chooser.answers = []string{out}
	if w := f.do(t, req{method: "POST", path: "/api/settings/folder", body: `{"field": "pictures.outputFolders", "dialog": true}`}); w.Code != http.StatusOK {
		t.Fatalf("output folder: %d %s", w.Code, w.Body.String())
	}
	outputs := workflow.NewOutputs(f.db, workflow.OutputsOptions{Events: f.hub, Library: f.library, Service: f.srv.opts.Workflows,
		Jobs: f.jobs, Settings: f.srv.opts.Settings.Get, Log: slog.New(slog.DiscardHandler)})
	f.srv.opts.Outputs = outputs
	sub := f.hub.Subscribe(1000)
	defer sub.Close()
	outputs.Read(t.Context())
	for e := range sub.C() {
		if e.Type == "outputs.read" {
			break
		}
	}
	if err := f.db.Read().QueryRow(`SELECT id FROM models WHERE name = 'neon.safetensors'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return f, id, beside, png, out
}

func TestOwnPicturesRoute(t *testing.T) {
	f, id, beside, png, out := withOwnPicture(t)
	w := f.do(t, req{path: fmt.Sprintf("/api/models/%d/pictures", id)})
	var list library.PictureList
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list.Items) != 2 || list.Items[0].From != "beside" || list.Items[1].From != "output" ||
		list.Items[1].Index != 1 || list.Items[1].Key == "" || list.Items[1].Cover {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	// An adult model's own pictures are covered, as its samples are.
	if err := f.db.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE models SET adult = 1 WHERE id = ?`, id)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	w = f.do(t, req{path: fmt.Sprintf("/api/models/%d/pictures", id)})
	if json.Unmarshal(w.Body.Bytes(), &list) != nil || !list.Items[1].Cover {
		t.Errorf("an adult model's own picture: %s", w.Body.String())
	}
	if w := f.do(t, req{path: fmt.Sprintf("/api/models/%d/pictures/0", id)}); w.Code != http.StatusOK || w.Body.String() != beside {
		t.Fatalf("beside it: %d %q", w.Code, w.Body.String())
	}
	w = f.do(t, req{path: fmt.Sprintf("/api/models/%d/pictures/1", id)})
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" || w.Body.Len() != len(png) {
		t.Fatalf("%d %q %d", w.Code, w.Header().Get("Content-Type"), w.Body.Len())
	}
	if w := f.do(t, req{path: fmt.Sprintf("/api/models/%d/pictures/2", id)}); w.Code != http.StatusNotFound {
		t.Errorf("a second: %d", w.Code)
	}
	// By its key, as the page asks: another picture at that index isn't served.
	if w := f.do(t, req{path: fmt.Sprintf("/api/models/%d/pictures/1?key=%s", id, list.Items[1].Key)}); w.Code != http.StatusOK {
		t.Errorf("by its key: %d", w.Code)
	}
	if w := f.do(t, req{path: fmt.Sprintf("/api/models/%d/pictures/1?key=o999-1", id)}); w.Code != http.StatusNotFound {
		t.Errorf("by another's key: %d", w.Code)
	}
	// A picture that isn't one now isn't served.
	if err := os.WriteFile(filepath.Join(out, "a.png"), []byte("<script>no</script>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if w := f.do(t, req{path: fmt.Sprintf("/api/models/%d/pictures/1", id)}); w.Code != http.StatusNotFound {
		t.Errorf("not a picture: %d %s", w.Code, w.Header().Get("Content-Type"))
	}
}

// The picture the person chose to show a model by is its first wherever
// its pictures are listed or served, and its row has a picture by it; a key
// that isn't the picture's at that index is refused, and taking the choice
// away gives the pictures their own order back.
func TestALeadPictureComesFirst(t *testing.T) {
	f, id, beside, png, _ := withOwnPicture(t)
	at := fmt.Sprintf("/api/models/%d", id)
	pictures := func() library.PictureList {
		t.Helper()
		var list library.PictureList
		if w := f.do(t, req{path: at + "/pictures"}); w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &list) != nil {
			t.Fatalf("pictures: %d %s", w.Code, w.Body.String())
		}
		return list
	}
	served := func(n int, key string) string {
		t.Helper()
		w := f.do(t, req{path: fmt.Sprintf("%s/pictures/%d?key=%s", at, n, key)})
		if w.Code != http.StatusOK {
			t.Fatalf("picture %d: %d", n, w.Code)
		}
		return w.Body.String()
	}
	before := pictures()
	own := before.Items[1]
	for _, body := range []string{`{}`, `{"id": "output:o999"}`, `{"id": "beside:.jpg"}`, `{"id": "../x.png"}`, `{"index": 1}`} {
		if w := f.do(t, req{method: "PUT", path: at + "/lead", body: body}); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", body, w.Code, w.Body.String())
		}
	}
	if w := f.do(t, req{method: "PUT", path: "/api/models/999/lead", body: `{"id": "thumbnail"}`}); w.Code != http.StatusNotFound {
		t.Errorf("no such model: %d", w.Code)
	}
	w := f.do(t, req{method: "PUT", path: at + "/lead", body: fmt.Sprintf(`{"id": %q}`, own.ID)})
	var list library.PictureList
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &list) != nil {
		t.Fatalf("put: %d %s", w.Code, w.Body.String())
	}
	if list.Items[0].From != library.FromOutput || !list.Items[0].Lead || list.Items[0].Index != 0 || list.Items[1].From != library.FromBeside ||
		list.Items[1].Lead || list.Items[1].Index != 1 || list.Lead != own.ID {
		t.Fatalf("the lead first: %s", w.Body.String())
	}
	if got := pictures(); got.Items[0].Key != own.Key || !got.Items[0].Lead {
		t.Errorf("read again: %+v", got.Items)
	}
	if got := served(0, own.Key); got != string(png) {
		t.Errorf("picture 0 is the lead: %q", got)
	}
	if got := served(1, ""); got != beside {
		t.Errorf("picture 1 is the one beside it: %q", got)
	}
	var page struct{ Items []library.Model }
	if w := f.do(t, req{path: "/api/models?q="}); json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page.Items) != 1 ||
		page.Items[0].Lead != own.ID || !page.Items[0].Preview {
		t.Errorf("the row: %s", w.Body.String())
	}
	if w := f.do(t, req{method: "DELETE", path: at + "/lead"}); w.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	if got := pictures(); got.Items[0].From != library.FromBeside || got.Items[0].Lead || got.Lead != "" {
		t.Errorf("its own order back: %+v", got)
	}
	if got := served(0, ""); got != beside {
		t.Errorf("picture 0 beside it again: %q", got)
	}
}
