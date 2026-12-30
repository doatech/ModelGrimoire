package server

import (
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/sidecar"
)

// lora writes a small LoRA's file at p.
func lora(t *testing.T, p string) {
	t.Helper()
	j := `{"lora_unet_a.lora_down.weight":{"dtype":"F16","shape":[2],"data_offsets":[0,4]}}`
	mkdir(t, filepath.Dir(p))
	if err := os.WriteFile(p, append(append(binary.LittleEndian.AppendUint64(nil, uint64(len(j))), j...), 1, 2, 3, 4), 0o644); err != nil {
		t.Fatal(err)
	}
}

// scanned asks for a scan through the API and waits for it to end.
func (f *fixture) scanned(t *testing.T) {
	t.Helper()
	sub := f.hub.Subscribe(1000)
	defer sub.Close()
	w := f.do(t, req{method: "POST", path: "/api/library/scan", body: `{}`})
	var b struct{ Job int64 }
	if w.Code != http.StatusAccepted || json.Unmarshal(w.Body.Bytes(), &b) != nil || b.Job == 0 {
		t.Fatalf("POST /api/library/scan: %d %s", w.Code, w.Body.String())
	}
	timeout := time.After(30 * time.Second)
	for {
		select {
		case e := <-sub.C():
			var j jobs.Job
			if e.Type == "job.done" && json.Unmarshal(e.Data, &j) == nil && j.ID == b.Job {
				return
			}
		case <-timeout:
			t.Fatal("the scan didn't end")
		}
	}
}

func TestTheTreeAfterAScan(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	root, err := f.library.AddRoot(t.Context(), mkdir(t, filepath.Join(dir, "models")))
	if err != nil {
		t.Fatal(err)
	}
	lora(t, filepath.Join(dir, "models", "loras", "SDXL", "a.safetensors"))
	lora(t, filepath.Join(dir, "models", "loras", "b.safetensors"))
	f.scanned(t)
	w := f.do(t, req{path: "/api/tree"})
	var tree struct{ Items []library.TreeRoot }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &tree) != nil {
		t.Fatalf("GET /api/tree: %d %s", w.Code, w.Body.String())
	}
	if len(tree.Items) != 1 || tree.Items[0].ID != root.ID || tree.Items[0].Count != 2 ||
		len(tree.Items[0].Folders) != 1 || tree.Items[0].Folders[0].Path != "loras" || tree.Items[0].Folders[0].Folders[0].Path != "loras/SDXL" {
		t.Fatalf("tree %s", w.Body.String())
	}
}

func TestAFolderAddedIsScanned(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	lora(t, filepath.Join(dir, "models", "loras", "a.safetensors"))
	f.chooser.answers = []string{filepath.Join(dir, "models")}
	sub := f.hub.Subscribe(1000)
	defer sub.Close()
	if w := f.do(t, req{method: "POST", path: "/api/roots", body: `{"dialog": true}`}); w.Code != http.StatusCreated {
		t.Fatalf("add: %d %s", w.Code, w.Body.String())
	}
	timeout := time.After(30 * time.Second)
	for {
		select {
		case e := <-sub.C():
			var j jobs.Job
			if e.Type != "job.done" || json.Unmarshal(e.Data, &j) != nil || j.Kind != "scan" {
				continue
			}
			if !j.ByPerson {
				t.Error("the scan of a folder added isn't the person's")
			}
			w := f.do(t, req{path: "/api/models"})
			if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"file":"a.safetensors"`) {
				t.Fatalf("GET /api/models after the scan: %d %s", w.Code, w.Body.String())
			}
			return
		case <-timeout:
			t.Fatal("no scan ended after the folder was added")
		}
	}
}

func TestScansOnFocusAreThrottledAtTheServer(t *testing.T) {
	f := newFixture(t)
	if w := f.do(t, req{method: "POST", path: "/api/library/scan", body: `{"focus": true}`}); w.Code != http.StatusAccepted {
		t.Fatalf("the first focus: %d %s", w.Code, w.Body.String())
	}
	if w := f.do(t, req{method: "POST", path: "/api/library/scan", body: `{"focus": true}`}); w.Code != http.StatusNoContent {
		t.Fatalf("a second focus at once: %d %s", w.Code, w.Body.String())
	}
	if w := f.do(t, req{method: "POST", path: "/api/library/scan", body: `{"why": "x"}`}); w.Code != http.StatusBadRequest {
		t.Fatalf("an unknown field: %d", w.Code)
	}
}

func TestHiddenFoldersAreRootsAndRelativePaths(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	root, err := f.library.AddRoot(t.Context(), mkdir(t, filepath.Join(dir, "models")))
	if err != nil {
		t.Fatal(err)
	}
	body := `{"folders": [{"root": "` + root.ID + `", "path": "loras/old"}]}`
	if w := f.do(t, req{method: "PUT", path: "/api/hidden-folders", body: body}); w.Code != http.StatusOK ||
		w.Body.String() != `{"folders":[{"root":"`+root.ID+`","path":"loras/old"}]}`+"\n" {
		t.Fatalf("PUT: %d %s", w.Code, w.Body.String())
	}
	if w := f.do(t, req{path: "/api/hidden-folders"}); w.Body.String() != `{"folders":[{"root":"`+root.ID+`","path":"loras/old"}]}`+"\n" {
		t.Fatalf("GET: %s", w.Body.String())
	}
	for _, bad := range []string{
		`{"folders": [{"root": "` + root.ID + `", "path": "../outside"}]}`,
		`{"folders": [{"root": "` + root.ID + `", "path": "C:/Windows"}]}`,
		`{"folders": [{"root": "` + root.ID + `", "path": "/etc"}]}`,
		`{"folders": [{"root": "` + root.ID + `", "path": ""}]}`,
		`{"folders": [{"root": "r00000000", "path": "x"}]}`,
		`{"folders": [{"path": "` + filepath.ToSlash(dir) + `"}]}`,
	} {
		w := f.do(t, req{method: "PUT", path: "/api/hidden-folders", body: bad})
		if code, _ := errorCode(t, w); w.Code != http.StatusBadRequest || code != "invalid" {
			t.Errorf("PUT %s: %d %s", bad, w.Code, w.Body.String())
		}
	}
	if w := f.do(t, req{path: "/api/hidden-folders"}); w.Body.String() != `{"folders":[{"root":"`+root.ID+`","path":"loras/old"}]}`+"\n" {
		t.Fatalf("a refused PUT changed them: %s", w.Body.String())
	}
}

func TestModelsAnswerAQuerysWindow(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	if _, err := f.library.AddRoot(t.Context(), mkdir(t, filepath.Join(dir, "models"))); err != nil {
		t.Fatal(err)
	}
	lora(t, filepath.Join(dir, "models", "loras", "moon.safetensors"))
	lora(t, filepath.Join(dir, "models", "loras", "lake.safetensors"))
	lora(t, filepath.Join(dir, "models", "vae", "ae.safetensors"))
	f.scanned(t)

	w := f.do(t, req{path: "/api/models?q=path%3Aloras%20sort%3Aname&limit=1"})
	var page library.ModelWindow
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &page) != nil {
		t.Fatalf("GET /api/models: %d %s", w.Code, w.Body.String())
	}
	if page.Total != 2 || len(page.Items) != 1 || page.Items[0].File != "lake.safetensors" || page.Sort != "name" || page.Items[0].Folder.Path != "loras" {
		t.Fatalf("%s", w.Body.String())
	}
	if w := f.do(t, req{path: "/api/models"}); !strings.Contains(w.Body.String(), `"total":3`) {
		t.Fatalf("every model: %s", w.Body.String())
	}

	// A query that can't be read says where, and answers no models.
	w = f.do(t, req{path: "/api/models?q=" + url.QueryEscape("moon colour:red")})
	if w.Code != http.StatusBadRequest ||
		w.Body.String() != `{"error":{"code":"invalid","message":"“colour:” isn't a filter. The filters are kind, base, path, root, state, source, format, prec, size, dim, used, added, unused, collection, is, has, hash, sort.","field":"q","at":{"start":5,"length":7}}}`+"\n" {
		t.Fatalf("a bad query: %d %s", w.Code, w.Body.String())
	}
	for _, bad := range []string{"/api/models?limit=1001", "/api/models?offset=-1", "/api/models?limit=x"} {
		if w := f.do(t, req{path: bad}); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}

	// Grouped: the groups as library.ModelGroup writes them, a folder's by its
	// library folder and path; limit=0 reads only the counts.
	if w := f.do(t, req{path: "/api/models"}); !strings.Contains(w.Body.String(), `"groups":null`) {
		t.Errorf("not grouped: %s", w.Body.String())
	}
	root := page.Items[0].Folder.Root
	w = f.do(t, req{path: "/api/models?group=folder&limit=0"})
	want := `"items":[],"took":`
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), want) || !strings.Contains(w.Body.String(),
		`"groups":[{"root":"`+root+`","path":"loras","count":2,"size":`) || !strings.Contains(w.Body.String(), `{"root":"`+root+`","path":"vae","count":1,"size":`) {
		t.Errorf("by folder: %d %s", w.Code, w.Body.String())
	}
	w = f.do(t, req{path: "/api/models?group=kind&q=sort:name"})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"groups":[{"key":"lora","count":3,"size":`) {
		t.Errorf("by kind: %d %s", w.Code, w.Body.String())
	}
	w = f.do(t, req{path: "/api/models?group=colour"})
	if code, field := errorCode(t, w); w.Code != http.StatusBadRequest || code != "invalid" || field != "group" {
		t.Errorf("a grouping there isn't: %d %s", w.Code, w.Body.String())
	}
}

func TestAModelsPicturesAreServedByIndex(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	if _, err := f.library.AddRoot(t.Context(), mkdir(t, filepath.Join(dir, "models"))); err != nil {
		t.Fatal(err)
	}
	lora(t, filepath.Join(dir, "models", "loras", "moon.safetensors"))
	png := "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"
	os.WriteFile(filepath.Join(dir, "models", "loras", "moon.preview.png"), []byte(png+"beside"), 0o644)
	os.WriteFile(filepath.Join(dir, "models", "loras", "moon.jpg"), []byte(`<svg onload="alert(1)"/>`), 0o644)
	f.scanned(t)
	page := decodeInto[library.ModelWindow](t, f.do(t, req{path: "/api/models"}).Body.Bytes())
	at := "/api/models/" + strconv.FormatInt(page.Items[0].ID, 10) + "/pictures"
	if w := f.do(t, req{path: at}); w.Code != http.StatusOK ||
		w.Body.String() != `{"items":[{"index":0,"id":"beside:.preview.png","from":"beside","type":"image","ready":true,"cover":false}],"fetch":true,"lead":""}`+"\n" {
		t.Fatalf("GET pictures: %d %s", w.Code, w.Body.String())
	}
	w := f.do(t, req{path: at + "/0"})
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("X-Content-Type-Options") != "nosniff" ||
		w.Body.String() != png+"beside" {
		t.Fatalf("GET picture 0: %d %v %q", w.Code, w.Header(), w.Body.String())
	}
	for _, bad := range []string{at + "/1", at + "/x", at + "/-1", "/api/models/999/pictures", "/api/models/999/pictures/0", "/api/models/x/pictures"} {
		if w := f.do(t, req{path: bad}); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d %s", bad, w.Code, w.Body.String())
		}
	}
	if w := f.do(t, req{method: "POST", path: at + "/fetch", body: `{}`}); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"from":"beside"`) {
		t.Fatalf("POST fetch: %d %s", w.Code, w.Body.String())
	}
}

// The inspector's routes, for a model with our record beside it and one
// without (issue #55).
func TestTheInspectorsRoutes(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	if _, err := f.library.AddRoot(t.Context(), mkdir(t, filepath.Join(dir, "models"))); err != nil {
		t.Fatal(err)
	}
	moon := filepath.Join(dir, "models", "loras", "moon.safetensors")
	lora(t, moon)
	lora(t, filepath.Join(dir, "models", "loras", "plain.safetensors"))
	rec := sidecar.Record{Filename: "moon.safetensors", Source: sidecar.Source{Provider: "civitai", ModelID: 7, VersionID: 8, FileID: 9,
		ModelName: "Moon", VersionName: "v1", About: "<b>not</b> markup"}, Usage: sidecar.Usage{TriggerWords: []string{"moon"}}}
	if _, err := sidecar.WriteRecord(moon+".json", rec); err != nil {
		t.Fatal(err)
	}
	f.scanned(t)
	page := decodeInto[library.ModelWindow](t, f.do(t, req{path: "/api/models?q=sort:name"}).Body.Bytes())
	if len(page.Items) != 2 {
		t.Fatalf("models %+v", page.Items)
	}
	for i, want := range []struct {
		name, files string
		record      bool
		by          string
	}{
		{"Moon", "model:moon.safetensors record:moon.safetensors.json", true, "civitai"},
		{"plain", "model:plain.safetensors", false, ""},
	} {
		at := "/api/models/" + strconv.FormatInt(page.Items[i].ID, 10)
		d := decodeInto[library.ModelDetail](t, f.do(t, req{path: at}).Body.Bytes())
		if d.Name != want.name || d.Record != want.record || d.Kind != "lora" || d.Path != "loras/"+strings.ToLower(want.name)+".safetensors" {
			t.Errorf("GET %s: %+v", at, d)
		}
		if want.record && (d.Service == nil || d.Service.About != "<b>not</b> markup" || d.Service.VersionID != 8 || len(d.Triggers) != 1) {
			t.Errorf("GET %s: service %+v, triggers %q", at, d.Service, d.Triggers)
		}
		h := decodeInto[struct{ Header map[string]any }](t, f.do(t, req{path: at + "/header"}).Body.Bytes())
		if h.Header["format"] != "safetensors" || h.Header["tensors"] != float64(1) {
			t.Errorf("GET %s/header: %v", at, h.Header)
		}
		files := decodeInto[struct{ Items []library.ModelFile }](t, f.do(t, req{path: at + "/files"}).Body.Bytes())
		var got []string
		for _, x := range files.Items {
			got = append(got, x.Role+":"+x.Name)
		}
		if strings.Join(got, " ") != want.files {
			t.Errorf("GET %s/files: %s", at, strings.Join(got, " "))
		}
		v := decodeInto[library.VersionList](t, f.do(t, req{path: at + "/versions"}).Body.Bytes())
		if v.By != want.by || len(v.Items) != 1 || v.Items[0].ID != page.Items[i].ID {
			t.Errorf("GET %s/versions: %+v", at, v)
		}
		if w := f.do(t, req{method: "POST", path: at + "/reveal", body: `{}`}); w.Code != http.StatusNoContent {
			t.Errorf("POST %s/reveal: %d %s", at, w.Code, w.Body.String())
		}
		// The page names a model, never a path.
		if w := f.do(t, req{method: "POST", path: at + "/reveal", body: `{"path": "/etc"}`}); w.Code != http.StatusBadRequest {
			t.Errorf("POST %s/reveal with a path: %d", at, w.Code)
		}
	}
	if len(f.revealed) != 2 || f.revealed[0] != moon {
		t.Fatalf("revealed %q", f.revealed)
	}
	for _, path := range []string{"/api/models/999", "/api/models/x", "/api/models/999/header", "/api/models/999/files", "/api/models/999/versions"} {
		if w := f.do(t, req{path: path}); w.Code != http.StatusNotFound {
			t.Errorf("GET %s: %d", path, w.Code)
		}
	}
	if w := f.do(t, req{method: "POST", path: "/api/models/999/reveal", body: `{}`}); w.Code != http.StatusNotFound {
		t.Errorf("POST reveal for no model: %d", w.Code)
	}

	// One of the files its Files tab lists, named as the listing names it;
	// nothing else, and never a path.
	at := "/api/models/" + strconv.FormatInt(page.Items[0].ID, 10) + "/reveal"
	if w := f.do(t, req{method: "POST", path: at, body: `{"file": "moon.safetensors.json"}`}); w.Code != http.StatusNoContent {
		t.Errorf("POST reveal of its record: %d %s", w.Code, w.Body.String())
	}
	if got := f.revealed[len(f.revealed)-1]; got != moon+".json" {
		t.Errorf("revealed %s, not its record", got)
	}
	n := len(f.revealed)
	for _, name := range []string{"plain.safetensors", "", "../loras/moon.safetensors.json", moon + ".json", "/etc/passwd"} {
		body, _ := json.Marshal(map[string]string{"file": name})
		w := f.do(t, req{method: "POST", path: at, body: string(body)})
		if e := decodeInto[struct{ Error struct{ Code, Field string } }](t, w.Body.Bytes()); w.Code != http.StatusBadRequest || e.Error.Code != "invalid" || e.Error.Field != "file" {
			t.Errorf("POST reveal of %q: %d %s", name, w.Code, w.Body.String())
		}
	}
	if len(f.revealed) != n {
		t.Errorf("revealed %q", f.revealed[n:])
	}

	// A folder, by its library folder and a path inside it.
	root := f.roots(t)[0].ID
	if w := f.do(t, req{method: "POST", path: "/api/folders/reveal", body: `{"root": "` + root + `", "path": "loras"}`}); w.Code != http.StatusNoContent {
		t.Errorf("POST /api/folders/reveal: %d %s", w.Code, w.Body.String())
	}
	if got := f.revealed[len(f.revealed)-1]; got != filepath.Dir(moon) {
		t.Errorf("revealed %s", got)
	}
	for body, code := range map[string]int{
		`{"root": "` + root + `", "path": "../.."}`:                  http.StatusBadRequest,
		`{"root": "` + root + `", "path": "/etc"}`:                   http.StatusBadRequest,
		`{"root": "r00000000", "path": "loras"}`:                     http.StatusBadRequest,
		`{"root": "` + root + `", "path": "missing"}`:                http.StatusNotFound,
		`{"root": "` + root + `", "path": "loras/moon.safetensors"}`: http.StatusNotFound,
	} {
		if w := f.do(t, req{method: "POST", path: "/api/folders/reveal", body: body}); w.Code != code {
			t.Errorf("POST /api/folders/reveal %s: %d, want %d", body, w.Code, code)
		}
	}
}

func TestTheSearchRoute(t *testing.T) {
	f := newFixture(t)
	f.scannedLibrary(t)
	res := decodeInto[library.SearchResult](t, f.do(t, req{path: "/api/search?q=moo"}).Body.Bytes())
	if len(res.Models) != 1 || res.Models[0].Name != "moon" || res.Models[0].Kind != "lora" || len(res.Collections) != 0 || res.Folders == nil {
		t.Fatalf("all: %+v", res)
	}
	res = decodeInto[library.SearchResult](t, f.do(t, req{path: "/api/search?q=lor&scope=folders"}).Body.Bytes())
	if len(res.Models) != 0 || len(res.Folders) != 1 || res.Folders[0].Path != "loras" || res.Folders[0].Count != 2 {
		t.Fatalf("folders: %+v", res)
	}
	w := f.do(t, req{path: "/api/search?q=x&scope=everything"})
	if code, field := errorCode(t, w); w.Code != http.StatusBadRequest || code != "invalid" || field != "scope" {
		t.Fatalf("a scope that isn't one: %d %s %s", w.Code, code, field)
	}
	if w := f.do(t, req{path: "/api/palette?q=moo"}); w.Code != http.StatusNotFound {
		t.Fatalf("the palette's route is still there: %d", w.Code)
	}
}
