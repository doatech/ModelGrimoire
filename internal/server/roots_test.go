package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/doatech/modelgrimoire/internal/comfy"
	"github.com/doatech/modelgrimoire/internal/library"
)

// fakeChooser stands in for the native folder dialog: it answers with the
// next folder in its list, or "" (cancelled) when the list is empty. With hold
// set, the dialog says so on opened and stays open until hold is closed.
type fakeChooser struct {
	mu           sync.Mutex
	answers      []string
	calls        int
	opened, hold chan struct{}
	saves        []string // what the save dialog answers, in turn
	savedIn      []string // the folder and name each save dialog started with
}

func (c *fakeChooser) ChooseSaveFile(_ context.Context, _, folder, name string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.savedIn = append(c.savedIn, folder+"|"+name)
	var p string
	if len(c.saves) > 0 {
		p, c.saves = c.saves[0], c.saves[1:]
	}
	return p, nil
}

func (c *fakeChooser) ChooseFolder(ctx context.Context, _ string) (string, error) {
	c.mu.Lock()
	c.calls++
	var p string
	if len(c.answers) > 0 {
		p, c.answers = c.answers[0], c.answers[1:]
	}
	opened, hold := c.opened, c.hold
	c.mu.Unlock()
	if hold != nil {
		opened <- struct{}{}
		select {
		case <-hold:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return p, nil
}

func mkdir(t *testing.T, p string) string {
	t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func (f *fixture) roots(t *testing.T) []library.Root {
	t.Helper()
	w := f.do(t, req{path: "/api/roots"})
	var list library.RootList
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &list) != nil || list.Items == nil {
		t.Fatalf("GET /api/roots: %d %s", w.Code, w.Body.String())
	}
	return list.Items
}

func TestRootsRoutes(t *testing.T) {
	f := newFixture(t)
	if r := f.roots(t); len(r) != 0 {
		t.Fatalf("roots %+v", r)
	}
	dir := t.TempDir()
	f.chooser.answers = []string{mkdir(t, filepath.Join(dir, "ComfyUI", "models")), mkdir(t, filepath.Join(dir, "Loras"))}

	w := f.do(t, req{method: "POST", path: "/api/roots", body: `{"dialog": true}`})
	var first library.Root
	if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &first) != nil || !first.Main || first.Label != "ComfyUI" {
		t.Fatalf("add: %d %s", w.Code, w.Body.String())
	}
	w = f.do(t, req{method: "POST", path: "/api/roots", body: `{"dialog": true}`})
	var second library.Root
	if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &second) != nil || second.Main {
		t.Fatalf("add: %d %s", w.Code, w.Body.String())
	}

	w = f.do(t, req{method: "PATCH", path: "/api/roots/" + second.ID, body: `{"label": "My loras", "main": true, "position": 0}`})
	var changed library.Root
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &changed) != nil || changed.Label != "My loras" || !changed.Main {
		t.Fatalf("change: %d %s", w.Code, w.Body.String())
	}
	if r := f.roots(t); len(r) != 2 || r[0].ID != second.ID || !r[0].Main || r[1].Main {
		t.Fatalf("roots %+v", r)
	}

	w = f.do(t, req{method: "PATCH", path: "/api/roots/" + first.ID, body: `{"label": "my LORAS"}`})
	if code, field := errorCode(t, w); w.Code != http.StatusBadRequest || code != "invalid" || field != "label" {
		t.Fatalf("taken label: %d %s", w.Code, w.Body.String())
	}

	if w := f.do(t, req{method: "DELETE", path: "/api/roots/" + second.ID}); w.Code != http.StatusNoContent {
		t.Fatalf("remove: %d %s", w.Code, w.Body.String())
	}
	if r := f.roots(t); len(r) != 1 || r[0].ID != first.ID || !r[0].Main {
		t.Fatalf("roots %+v", r)
	}
	for _, q := range []req{
		{method: "PATCH", path: "/api/roots/" + second.ID, body: `{"label": "x"}`},
		{method: "DELETE", path: "/api/roots/" + second.ID},
	} {
		if w := f.do(t, q); w.Code != http.StatusNotFound {
			t.Errorf("%s of a removed root: %d", q.method, w.Code)
		}
	}
}

func TestAddingARootNeverTakesAPath(t *testing.T) {
	f := newFixture(t)
	dir := mkdir(t, filepath.Join(t.TempDir(), "models"))
	path, _ := json.Marshal(dir)
	for _, body := range []string{
		`{"path": ` + string(path) + `}`,
		`{"dialog": true, "path": ` + string(path) + `}`,
		`{"dialog": true, "folder": {"root": "r00000000", "path": "loras"}}`,
	} {
		w := f.do(t, req{method: "POST", path: "/api/roots", body: body})
		if code, _ := errorCode(t, w); w.Code != http.StatusBadRequest || code != "bad_request" {
			t.Errorf("%s: %d %s", body, w.Code, w.Body.String())
		}
	}
	w := f.do(t, req{method: "POST", path: "/api/roots", body: `{"dialog": false}`})
	if code, field := errorCode(t, w); w.Code != http.StatusBadRequest || code != "invalid" || field != "dialog" {
		t.Errorf("no dialog: %d %s", w.Code, w.Body.String())
	}
	// Nor can a change give a root a new path.
	f.chooser.answers = []string{mkdir(t, filepath.Join(t.TempDir(), "a"))}
	f.do(t, req{method: "POST", path: "/api/roots", body: `{"dialog": true}`})
	id := f.roots(t)[0].ID
	if w := f.do(t, req{method: "PATCH", path: "/api/roots/" + id, body: `{"path": ` + string(path) + `}`}); w.Code != http.StatusBadRequest {
		t.Errorf("PATCH with a path: %d %s", w.Code, w.Body.String())
	}
	if r := f.roots(t); len(r) != 1 || r[0].Path == dir {
		t.Fatalf("roots %+v", r)
	}
	if f.chooser.calls != 1 {
		t.Fatalf("the dialog opened %d times", f.chooser.calls)
	}
}

func TestAddingARootThroughTheDialog(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()

	// Cancelled: nothing changes.
	if w := f.do(t, req{method: "POST", path: "/api/roots", body: `{"dialog": true}`}); w.Code != http.StatusNoContent {
		t.Fatalf("cancel: %d %s", w.Code, w.Body.String())
	}
	if r := f.roots(t); len(r) != 0 {
		t.Fatalf("roots %+v", r)
	}

	// A folder inside a library folder is refused with a reason.
	f.chooser.answers = []string{mkdir(t, filepath.Join(dir, "models")), mkdir(t, filepath.Join(dir, "models", "loras"))}
	f.do(t, req{method: "POST", path: "/api/roots", body: `{"dialog": true}`})
	w := f.do(t, req{method: "POST", path: "/api/roots", body: `{"dialog": true}`})
	if code, _ := errorCode(t, w); w.Code != http.StatusConflict || code != "nested" {
		t.Fatalf("nested: %d %s", w.Code, w.Body.String())
	}

	// Without a window there is no dialog to ask.
	f.srv.opts.Chooser = nil
	w = f.do(t, req{method: "POST", path: "/api/roots", body: `{"dialog": true}`})
	if code, _ := errorCode(t, w); w.Code != http.StatusConflict || code != "conflict" {
		t.Fatalf("no window: %d %s", w.Code, w.Body.String())
	}
}

func TestInstallsRoute(t *testing.T) {
	f := newFixture(t)
	home := t.TempDir()
	f.places = comfy.Places{Folders: []string{home}}
	if w := f.do(t, req{path: "/api/comfy/installs"}); w.Code != http.StatusOK || w.Body.String() != "{\"items\":[]}\n" {
		t.Fatalf("nothing found: %d %s", w.Code, w.Body.String())
	}
	mkdir(t, filepath.Join(home, "ComfyUI", "models", "loras"))
	w := f.do(t, req{path: "/api/comfy/installs"})
	var got struct{ Items []comfy.Install }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got.Items) != 1 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if in := got.Items[0]; in.Name != "ComfyUI" || in.Path != filepath.Join(home, "ComfyUI", "models") || in.Layout != "comfyui" {
		t.Fatalf("install %+v", in)
	}
}

// Each library folder says whether ComfyUI reads it; one it doesn't gets
// the section that makes it, and where to paste it.
func TestSnippetsRoute(t *testing.T) {
	f := newFixture(t)
	home := t.TempDir()
	f.places = comfy.Places{Folders: []string{home}}
	install := mkdir(t, filepath.Join(home, "ComfyUI", "models", "loras"))
	if err := os.WriteFile(filepath.Join(home, "ComfyUI", "main.py"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	other := mkdir(t, filepath.Join(t.TempDir(), "Mine", "Lora"))
	for _, dir := range []string{filepath.Dir(install), filepath.Dir(other)} {
		if _, err := f.library.AddRoot(t.Context(), dir); err != nil {
			t.Fatal(err)
		}
	}
	roots, _ := f.library.Roots(t.Context())
	var got struct {
		Items []struct {
			Root    string
			Reads   bool
			Snippet string
		}
		Files []string
	}
	w := f.do(t, req{path: "/api/comfy/snippets"})
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got.Items) != 2 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if it := got.Items[0]; it.Root != roots[0].ID || !it.Reads || it.Snippet != "" {
		t.Errorf("the install's: %+v", it)
	}
	if it := got.Items[1]; it.Root != roots[1].ID || it.Reads || !strings.Contains(it.Snippet, "    loras: Lora\n") {
		t.Errorf("the other: %+v", it)
	}
	if len(got.Files) != 1 || got.Files[0] != filepath.Join(home, "ComfyUI", "extra_model_paths.yaml") {
		t.Errorf("files %q", got.Files)
	}

	// Pasted, it is read.
	if err := os.WriteFile(got.Files[0], []byte(got.Items[1].Snippet), 0o644); err != nil {
		t.Fatal(err)
	}
	w = f.do(t, req{path: "/api/comfy/snippets"})
	if json.Unmarshal(w.Body.Bytes(), &got) != nil || !got.Items[1].Reads {
		t.Errorf("after pasting: %s", w.Body.String())
	}
}

func TestAddingAnInstallByItsID(t *testing.T) {
	f := newFixture(t)
	home := t.TempDir()
	f.places = comfy.Places{Folders: []string{home}}
	models := mkdir(t, filepath.Join(home, "ComfyUI", "models", "loras"))
	var found struct{ Items []comfy.Install }
	if w := f.do(t, req{path: "/api/comfy/installs"}); json.Unmarshal(w.Body.Bytes(), &found) != nil || len(found.Items) != 1 {
		t.Fatalf("installs: %s", w.Body.String())
	}
	id := found.Items[0].ID

	w := f.do(t, req{method: "POST", path: "/api/roots", body: `{"install": "` + id + `"}`})
	var root library.Root
	if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &root) != nil || root.Path != filepath.Dir(models) || !root.Main {
		t.Fatalf("add: %d %s", w.Code, w.Body.String())
	}
	if f.chooser.calls != 0 {
		t.Error("the dialog was opened")
	}
	if w := f.do(t, req{method: "POST", path: "/api/roots", body: `{"install": "` + id + `"}`}); w.Code != http.StatusConflict {
		t.Errorf("twice: %d %s", w.Code, w.Body.String())
	}
	for body, status := range map[string]int{
		`{"install": "i000000000000"}`:              http.StatusNotFound,
		`{"install": "` + id + `", "dialog": true}`: http.StatusBadRequest,
		`{}`:                                  http.StatusBadRequest,
		`{"install": "/home/someone/models"}`: http.StatusNotFound,
	} {
		if w := f.do(t, req{method: "POST", path: "/api/roots", body: body}); w.Code != status {
			t.Errorf("%s: %d %s, want %d", body, w.Code, w.Body.String(), status)
		}
	}
}

// Each library folder's free space is read from its drive; one whose drive
// can't be read says so with null.
func TestSpaceRoute(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	f.chooser.answers = []string{mkdir(t, filepath.Join(dir, "a")), mkdir(t, filepath.Join(dir, "b"))}
	var ids []string
	for range 2 {
		var rt library.Root
		w := f.do(t, req{method: "POST", path: "/api/roots", body: `{"dialog": true}`})
		if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &rt) != nil {
			t.Fatalf("add: %d %s", w.Code, w.Body.String())
		}
		ids = append(ids, rt.ID)
	}
	os.Remove(filepath.Join(dir, "b")) // its folder gone, as an unplugged drive's
	w := f.do(t, req{path: "/api/space"})
	var got struct {
		Items []struct {
			Root  string `json:"root"`
			Drive string `json:"drive"`
			Free  *int64 `json:"free"`
			Total *int64 `json:"total"`
		} `json:"items"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got.Items) != 2 {
		t.Fatalf("GET /api/space: %d %s", w.Code, w.Body.String())
	}
	if a := got.Items[0]; a.Root != ids[0] || a.Free == nil || *a.Free <= 0 || a.Total == nil || *a.Total < *a.Free {
		t.Fatalf("the first folder %+v", a)
	}
	if b := got.Items[1]; b.Root != ids[1] || b.Free != nil || b.Total != nil {
		t.Fatalf("the folder whose drive went %+v", b)
	}
}

// TestAFirstLookBeforeAFolderIsAdded: the add box shows a folder before it
// is added. The look changes nothing, says what it finds and why one can't
// be added, and keeps the folder under a pick the add takes; a pick it
// never gave adds nothing.
func TestAFirstLookBeforeAFolderIsAdded(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	models := mkdir(t, filepath.Join(dir, "models", "loras"))
	if err := os.WriteFile(filepath.Join(models, "moon.safetensors"), make([]byte, 300), 0o644); err != nil {
		t.Fatal(err)
	}
	type look struct {
		Pick    string `json:"pick"`
		Path    string `json:"path"`
		Layout  string `json:"layout"`
		Models  int    `json:"models"`
		Size    int64  `json:"size"`
		Refused *struct{ Code, Message string }
	}
	lookAt := func(answer string) (int, look) {
		t.Helper()
		f.chooser.answers = []string{answer}
		w := f.do(t, req{method: "POST", path: "/api/roots/look", body: `{"dialog": true}`})
		var l look
		if w.Code == http.StatusOK {
			if err := json.Unmarshal(w.Body.Bytes(), &l); err != nil {
				t.Fatal(err)
			}
		}
		return w.Code, l
	}

	// Cancelled: 204, and nothing kept.
	if code, _ := lookAt(""); code != http.StatusNoContent {
		t.Fatalf("cancel: %d", code)
	}
	// Without the dialog there is nothing to look at.
	if w := f.do(t, req{method: "POST", path: "/api/roots/look", body: `{}`}); w.Code != http.StatusBadRequest {
		t.Fatalf("no dialog: %d %s", w.Code, w.Body.String())
	}

	top := filepath.Join(dir, "models")
	code, l := lookAt(top)
	if code != http.StatusOK || l.Pick == "" || l.Path != top || l.Layout != "comfyui" || l.Models != 1 || l.Size != 300 || l.Refused != nil {
		t.Fatalf("look: %d %+v", code, l)
	}
	if r := f.roots(t); len(r) != 0 {
		t.Fatalf("a look added a folder: %+v", r)
	}

	// The pick adds it.
	w := f.do(t, req{method: "POST", path: "/api/roots", body: `{"pick": "` + l.Pick + `"}`})
	if w.Code != http.StatusCreated {
		t.Fatalf("add by pick: %d %s", w.Code, w.Body.String())
	}
	if r := f.roots(t); len(r) != 1 || r[0].Path != top {
		t.Fatalf("roots %+v", r)
	}

	// A folder inside it says why at the look, and gives no pick.
	code, l = lookAt(models)
	if code != http.StatusOK || l.Pick != "" || l.Refused == nil || l.Refused.Code != "nested" || !strings.Contains(l.Refused.Message, "inside the library folder") {
		t.Fatalf("nested look: %d %+v", code, l)
	}

	// A pick never given is refused; so are a pick and a dialog together.
	w = f.do(t, req{method: "POST", path: "/api/roots", body: `{"pick": "nope"}`})
	if code, field := errorCode(t, w); w.Code != http.StatusBadRequest || code != "invalid" || field != "pick" {
		t.Fatalf("unknown pick: %d %s", w.Code, w.Body.String())
	}
	w = f.do(t, req{method: "POST", path: "/api/roots", body: `{"pick": "x", "dialog": true}`})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("pick and dialog: %d %s", w.Code, w.Body.String())
	}
}
