package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
)

// waitJob waits for the job a 202 answer named to end.
func (f *fixture) waitJob(t *testing.T, w interface{ Bytes() []byte }) jobs.Job {
	t.Helper()
	var b struct{ Job int64 }
	if json.Unmarshal(w.Bytes(), &b) != nil || b.Job == 0 {
		t.Fatalf("no job in %s", w.Bytes())
	}
	timeout := time.After(30 * time.Second)
	for {
		j, err := f.jobs.Get(t.Context(), b.Job)
		if err == nil && j.State != jobs.Queued && j.State != jobs.Running {
			return j
		}
		select {
		case <-timeout:
			t.Fatal("the job didn't end")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// Models move by ids to a folder named by its library folder and path, or to
// one the person picks in the dialog; never to a path the page sends.
func TestModelsMoveToAFolderNamedByRootAndPath(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	root, err := f.library.AddRoot(t.Context(), mkdir(t, filepath.Join(dir, "models")))
	if err != nil {
		t.Fatal(err)
	}
	lora(t, filepath.Join(dir, "models", "loras", "a.safetensors"))
	lora(t, filepath.Join(dir, "models", "loras", "b.safetensors"))
	f.scanned(t)
	page, err := f.library.Models(t.Context(), "sort:name", 0, 10)
	if err != nil || page.Total != 2 {
		t.Fatalf("models %+v, %v", page, err)
	}
	a, b := page.Items[0].ID, page.Items[1].ID

	for _, tc := range []struct{ name, body string }{
		{"a path", `{"ids": [1], "dest": {"path": "/tmp"}}`},
		{"both a folder and the dialog", `{"ids": [1], "dest": {"root": "` + root.ID + `", "path": "x", "dialog": true}}`},
		{"no such library folder", `{"ids": [1], "dest": {"root": "r00000000", "path": "x"}}`},
		{"a path that climbs out", `{"ids": [1], "dest": {"root": "` + root.ID + `", "path": "../x"}}`},
		{"a query that can't be read", `{"query": "colour:red", "dest": {"root": "` + root.ID + `", "path": "x"}}`},
		{"an unknown field", `{"ids": [1], "dest": {"root": "` + root.ID + `", "path": "x"}, "to": "/tmp"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if w := f.do(t, req{method: "POST", path: "/api/models/move", body: tc.body}); w.Code != http.StatusBadRequest {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
		})
	}

	w := f.do(t, req{method: "POST", path: "/api/models/move", body: `{"ids": [` + itoa(a) + `], "dest": {"root": "` + root.ID + `", "path": "loras/SDXL"}}`})
	if w.Code != http.StatusAccepted {
		t.Fatalf("move: %d %s", w.Code, w.Body.String())
	}
	inside := f.waitJob(t, w.Body)
	if inside.State != jobs.Done {
		t.Fatalf("the move ended %s", inside.State)
	}
	if _, err := os.Stat(filepath.Join(dir, "models", "loras", "SDXL", "a.safetensors")); err != nil {
		t.Fatal(err)
	}

	// The dialog cancelled moves nothing; a folder picked outside the
	// library takes the model out of it.
	if w := f.do(t, req{method: "POST", path: "/api/models/move", body: `{"ids": [` + itoa(b) + `], "dest": {"dialog": true}}`}); w.Code != http.StatusNoContent {
		t.Fatalf("cancelled: %d %s", w.Code, w.Body.String())
	}
	out := mkdir(t, filepath.Join(dir, "archive"))
	f.chooser.answers = []string{out}
	w = f.do(t, req{method: "POST", path: "/api/models/move", body: `{"ids": [` + itoa(b) + `], "dest": {"dialog": true}}`})
	if w.Code != http.StatusAccepted {
		t.Fatalf("to the dialog's folder: %d %s", w.Code, w.Body.String())
	}
	move := f.waitJob(t, w.Body)
	if _, err := os.Stat(filepath.Join(out, "b.safetensors")); err != nil {
		t.Fatal(err)
	}

	// Undo takes back the move that stayed in the library; one that left it
	// can't be.
	if w := f.do(t, req{method: "POST", path: "/api/models/move/undo", body: `{"job": ` + itoa(move.ID) + `}`}); w.Code != http.StatusNotFound {
		t.Fatalf("undo a move out of the library: %d %s", w.Code, w.Body.String())
	}
	// The moves that can still be undone: the one within the library alone.
	if w := f.do(t, req{method: "GET", path: "/api/models/move/undo"}); w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"jobs":[`+itoa(inside.ID)+`]}` {
		t.Fatalf("undoable: %d %s", w.Code, w.Body.String())
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// A rename takes a name, never a path; a delete needs its preview's confirm,
// and sends the files to the trash, where they can be put back.
func TestRenameAndDeleteThroughTheAPI(t *testing.T) {
	f := newFixture(t)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	dir := t.TempDir()
	if _, err := f.library.AddRoot(t.Context(), mkdir(t, filepath.Join(dir, "models"))); err != nil {
		t.Fatal(err)
	}
	lora(t, filepath.Join(dir, "models", "loras", "a.safetensors"))
	f.scanned(t)
	page, _ := f.library.Models(t.Context(), "", 0, 10)
	id := itoa(page.Items[0].ID)

	if w := f.do(t, req{method: "POST", path: "/api/models/" + id + "/rename", body: `{"name": "../b"}`}); w.Code != http.StatusBadRequest {
		t.Fatalf("a path for a name: %d %s", w.Code, w.Body.String())
	}
	w := f.do(t, req{method: "POST", path: "/api/models/" + id + "/rename", body: `{"name": "b"}`})
	if w.Code != http.StatusAccepted {
		t.Fatalf("rename: %d %s", w.Code, w.Body.String())
	}
	f.waitJob(t, w.Body)
	if _, err := os.Stat(filepath.Join(dir, "models", "loras", "b.safetensors")); err != nil {
		t.Fatal(err)
	}

	w = f.do(t, req{method: "POST", path: "/api/models/delete/preview", body: `{"ids": [` + id + `]}`})
	var plan struct {
		Models  []struct{ Files []struct{ Name, Role string } }
		Files   int
		Confirm string
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &plan) != nil || plan.Files != 1 || plan.Models[0].Files[0].Name != "b.safetensors" {
		t.Fatalf("preview: %d %s", w.Code, w.Body.String())
	}
	if w := f.do(t, req{method: "POST", path: "/api/models/delete", body: `{"ids": [` + id + `], "confirm": "stale"}`}); w.Code != http.StatusConflict {
		t.Fatalf("a stale confirm: %d %s", w.Code, w.Body.String())
	}
	w = f.do(t, req{method: "POST", path: "/api/models/delete", body: `{"ids": [` + id + `], "confirm": "` + plan.Confirm + `"}`})
	if w.Code != http.StatusAccepted {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	if j := f.waitJob(t, w.Body); j.State != jobs.Done {
		t.Fatalf("the delete ended %s", j.State)
	}
	if _, err := os.Stat(filepath.Join(dir, "models", "loras", "b.safetensors")); err == nil {
		t.Fatal("the file is still there")
	}
	if page, _ := f.library.Models(t.Context(), "", 0, 10); page.Total != 0 {
		t.Fatalf("%d models left", page.Total)
	}
}

func TestNotesAndMarksThroughTheAPI(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	if _, err := f.library.AddRoot(t.Context(), mkdir(t, filepath.Join(dir, "models"))); err != nil {
		t.Fatal(err)
	}
	lora(t, filepath.Join(dir, "models", "loras", "a.safetensors"))
	lora(t, filepath.Join(dir, "models", "loras", "b.safetensors"))
	f.scanned(t)
	page, _ := f.library.Models(t.Context(), "sort:name", 0, 10)
	id := itoa(page.Items[0].ID)
	w := f.do(t, req{method: "PATCH", path: "/api/models/" + id, body: `{"note": "Night", "adult": true, "mark": "keep"}`})
	var d struct {
		Note      string
		AdultMark *bool
		Mark      string
		Adult     bool
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &d) != nil || d.Note != "Night" || d.AdultMark == nil || !*d.AdultMark || !d.Adult || d.Mark != "keep" {
		t.Fatalf("PATCH: %d %s", w.Code, w.Body.String())
	}
	w = f.do(t, req{method: "PATCH", path: "/api/models/" + id, body: `{"adult": null}`})
	if json.Unmarshal(w.Body.Bytes(), &d) != nil || d.AdultMark != nil || d.Note != "Night" || d.Mark != "keep" {
		t.Fatalf("adult null: %d %s", w.Code, w.Body.String())
	}
	for _, body := range []string{`{"colour": "red"}`, `{"mark": "maybe"}`, `{"adult": "yes"}`} {
		if w := f.do(t, req{method: "PATCH", path: "/api/models/" + id, body: body}); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, w.Code)
		}
	}
	w = f.do(t, req{method: "POST", path: "/api/models/mark", body: `{"query": "", "except": [` + id + `], "mark": "remove"}`})
	if w.Code != http.StatusOK || w.Body.String() != "{\"changed\":1}\n" {
		t.Fatalf("mark: %d %s", w.Code, w.Body.String())
	}
	if w := f.do(t, req{method: "POST", path: "/api/models/mark", body: `{"query": ""}`}); w.Code != http.StatusBadRequest {
		t.Fatalf("no mark: %d", w.Code)
	}
	w = f.do(t, req{method: "POST", path: "/api/models/adult", body: `{"ids": [` + id + `], "adult": true}`})
	if w.Code != http.StatusOK || w.Body.String() != "{\"changed\":1}\n" {
		t.Fatalf("adult: %d %s", w.Code, w.Body.String())
	}
	if w := f.do(t, req{method: "POST", path: "/api/models/adult", body: `{"ids": [` + id + `]}`}); w.Code != http.StatusBadRequest {
		t.Fatalf("adult or not unsaid: %d", w.Code)
	}
	// A range of the query's rows, as Shift selects them (issue #141): the
	// second by name, b.
	w = f.do(t, req{method: "POST", path: "/api/models/mark", body: `{"query": "sort:name", "range": [1, 1], "except": [], "mark": "keep"}`})
	if w.Code != http.StatusOK || w.Body.String() != "{\"changed\":1}\n" {
		t.Fatalf("mark a range: %d %s", w.Code, w.Body.String())
	}
	if m, _ := f.library.ModelDetail(t.Context(), page.Items[1].ID); m.Mark != "keep" {
		t.Fatalf("b's mark %q", m.Mark)
	}
	w = f.do(t, req{method: "POST", path: "/api/models/mark", body: `{"ids": [` + id + `], "range": [0, 1], "mark": "keep"}`})
	if _, field := errorCode(t, w); w.Code != http.StatusBadRequest || field != "range" {
		t.Fatalf("a range of ids: %d %s", w.Code, w.Body.String())
	}
}

// A move's folders are ranked as a download's are, its own folder left out;
// the folders remembered per kind and base are read and replaced whole.
func TestPlacesForAMoveAndRememberedFolders(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	root, err := f.library.AddRoot(t.Context(), mkdir(t, filepath.Join(dir, "models")))
	if err != nil {
		t.Fatal(err)
	}
	lora(t, filepath.Join(dir, "models", "loras", "a.safetensors"))
	lora(t, filepath.Join(dir, "models", "loras", "keep", "b.safetensors"))
	f.scanned(t)
	page, _ := f.library.Models(t.Context(), "sort:name", 0, 10)
	w := f.do(t, req{method: "POST", path: "/api/models/places", body: `{"ids": [` + itoa(page.Items[0].ID) + `]}`})
	var got struct {
		Folders []library.Place
		Kind    string
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Kind != "lora" || len(got.Folders) == 0 {
		t.Fatalf("places: %d %s", w.Code, w.Body.String())
	}
	for _, p := range got.Folders {
		if p.Folder.Path == "loras" {
			t.Fatalf("its own folder is offered: %s", w.Body.String())
		}
	}
	if got.Folders[0].Folder.Path != "loras/keep" || got.Folders[0].Reasons[0] != "Contains 1 LoRA" {
		t.Fatalf("first: %+v", got.Folders[0])
	}

	// Dropped onto the library folder: its folder for their kind.
	w = f.do(t, req{method: "POST", path: "/api/models/kind-folder", body: `{"query": "", "root": "` + root.ID + `"}`})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `{"folder":{"root":"`+root.ID+`","path":"loras"}}`) {
		t.Fatalf("kind folder: %d %s", w.Code, w.Body.String())
	}
	if w := f.do(t, req{method: "POST", path: "/api/models/kind-folder", body: `{"query": "colour:red", "root": "` + root.ID + `"}`}); w.Code != http.StatusBadRequest {
		t.Fatalf("a query that can't be read: %d", w.Code)
	}

	body := `{"items": [{"kind": "lora", "base": "", "folder": {"root": "` + root.ID + `", "path": "loras/keep"}}]}`
	if w := f.do(t, req{method: "PUT", path: "/api/destinations", body: body}); w.Code != http.StatusOK {
		t.Fatalf("PUT: %d %s", w.Code, w.Body.String())
	}
	w = f.do(t, req{path: "/api/destinations"})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"path":"loras/keep"`) {
		t.Fatalf("GET: %d %s", w.Code, w.Body.String())
	}
	if w := f.do(t, req{method: "PUT", path: "/api/destinations", body: `{"items": [{"kind": "lora", "folder": {"root": "` + root.ID + `", "path": "/abs"}}]}`}); w.Code != http.StatusBadRequest {
		t.Fatalf("a path that isn't one: %d", w.Code)
	}
}

// Move's preview answers what a move would do and moves nothing; a
// folder picked in the dialog comes back as a library folder, or as a pick
// the move that follows names it by, never as a path.
func TestMovesPreviewThroughTheAPI(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	root, err := f.library.AddRoot(t.Context(), mkdir(t, filepath.Join(dir, "models")))
	if err != nil {
		t.Fatal(err)
	}
	lora(t, filepath.Join(dir, "models", "loras", "a.safetensors"))
	f.scanned(t)
	page, _ := f.library.Models(t.Context(), "", 0, 10)
	id := itoa(page.Items[0].ID)

	type answer struct {
		Place  string
		Moves  int
		Models []struct {
			Name, From, To, Stays string
		}
		Dest map[string]string
	}
	read := func(body string) answer {
		t.Helper()
		w := f.do(t, req{method: "POST", path: "/api/models/move/preview", body: body})
		var a answer
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &a) != nil {
			t.Fatalf("preview %s: %d %s", body, w.Code, w.Body.String())
		}
		return a
	}
	a := read(`{"ids": [` + id + `], "dest": {"root": "` + root.ID + `", "path": "loras/SDXL"}}`)
	if a.Place != "loras/SDXL" || a.Moves != 1 || a.Models[0].From != "loras" || a.Dest["root"] != root.ID || a.Dest["path"] != "loras/SDXL" {
		t.Fatalf("preview %+v", a)
	}
	if _, err := os.Stat(filepath.Join(dir, "models", "loras", "SDXL")); err == nil {
		t.Fatal("the preview made the folder")
	}
	// The dialog: a folder in the library comes back by its root and path.
	f.chooser.answers = []string{mkdir(t, filepath.Join(dir, "models", "loras", "styles"))}
	if a := read(`{"ids": [` + id + `], "dest": {"dialog": true}}`); a.Dest["root"] != root.ID || a.Dest["path"] != "loras/styles" {
		t.Fatalf("a folder in the library: %+v", a.Dest)
	}
	// One outside it comes back as a pick, which the move then takes.
	out := mkdir(t, filepath.Join(dir, "archive"))
	f.chooser.answers = []string{out}
	a = read(`{"ids": [` + id + `], "dest": {"dialog": true}}`)
	if a.Dest["pick"] == "" || strings.Contains(a.Dest["pick"], "archive") || a.Place != out {
		t.Fatalf("a folder outside: %+v", a)
	}
	w := f.do(t, req{method: "POST", path: "/api/models/move", body: `{"ids": [` + id + `], "dest": {"pick": "` + a.Dest["pick"] + `"}}`})
	if w.Code != http.StatusAccepted {
		t.Fatalf("move to the pick: %d %s", w.Code, w.Body.String())
	}
	f.waitJob(t, w.Body)
	if _, err := os.Stat(filepath.Join(out, "a.safetensors")); err != nil {
		t.Fatal(err)
	}
	if w := f.do(t, req{method: "POST", path: "/api/models/move", body: `{"ids": [` + id + `], "dest": {"pick": "nope"}}`}); w.Code != http.StatusBadRequest {
		t.Fatalf("a pick no dialog gave: %d", w.Code)
	}
}
