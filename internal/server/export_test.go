package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/doatech/modelgrimoire/internal/export"
	"github.com/doatech/modelgrimoire/internal/jobs"
)

// An export is written where the save dialog says, never over a file: a name
// taken takes the next free one. Cancelled, nothing is written.
func TestExportGoesWhereTheSaveDialogSays(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	at := filepath.Join(dir, "library.json")
	os.WriteFile(at, []byte("mine"), 0o644)
	f.chooser.saves = []string{at, ""}
	w := f.do(t, req{method: "POST", path: "/api/export", body: `{"dialog":true}`})
	if w.Code != http.StatusAccepted {
		t.Fatalf("export: %d %s", w.Code, w.Body)
	}
	if j := f.waitJob(t, w.Body); j.State != jobs.Done {
		t.Fatalf("the export ended %s: %+v", j.State, j.Error)
	}
	if b, _ := os.ReadFile(at); string(b) != "mine" {
		t.Fatalf("the file there was written over: %q", b)
	}
	b, err := os.ReadFile(filepath.Join(dir, "library-2.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := export.Read(b); err != nil {
		t.Fatalf("the export can't be read back: %v", err)
	}
	if got := f.chooser.savedIn[0]; !strings.HasPrefix(got, "|model-grimoire-library-") || !strings.HasSuffix(got, ".json") {
		t.Fatalf("the dialog started as %q", got)
	}
	if w := f.do(t, req{method: "POST", path: "/api/export", body: `{"dialog":true}`}); w.Code != http.StatusNoContent {
		t.Fatalf("a cancelled export answered %d %s", w.Code, w.Body)
	}
}

// Restore's preview takes the file as the body, at most 32 MB, and a refusal
// names the field at fault.
func TestRestorePreviewRefusesSayingWhich(t *testing.T) {
	f := newFixture(t)
	big := `{"format":"` + strings.Repeat("x", export.MaxFile) + `"}`
	w := f.do(t, req{method: "POST", path: "/api/restore/preview", body: big})
	if w.Code != http.StatusRequestEntityTooLarge || !strings.Contains(w.Body.String(), "The file is larger than 32 MB, the most an export can be.") {
		t.Fatalf("a file over 32 MB: %d %s", w.Code, w.Body)
	}
	file := `{"format":"model-grimoire-library","version":1,"app":"","exported":"2026-11-02T10:00:00Z","collections":[],"models":[
		{"file":"moon.safetensors","size":12,"sha256":"","identity":null,"source":"","library":"Main","folder":"../x",
		"kind":"lora","base":"","title":"","note":"","mark":"","adult":null,"collections":[]}]}`
	w = f.do(t, req{method: "POST", path: "/api/restore/preview", body: file})
	var e struct {
		Error struct{ Code, Message, Field string }
	}
	json.Unmarshal(w.Body.Bytes(), &e)
	if w.Code != http.StatusBadRequest || e.Error.Field != "models[0].folder" || !strings.Contains(e.Error.Message, "is outside its library folder") {
		t.Fatalf("a folder that leaves: %d %s", w.Code, w.Body)
	}
	good := strings.Replace(file, `"../x"`, `""`, 1)
	w = f.do(t, req{method: "POST", path: "/api/restore/preview", body: good})
	var p export.Preview
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &p) != nil || p.Models != 1 || len(p.Missing) != 1 || p.Confirm == "" {
		t.Fatalf("a good file: %d %s", w.Code, w.Body)
	}
	w = f.do(t, req{method: "POST", path: "/api/restore", body: `{"confirm":"` + p.Confirm + `","download":[]}`})
	if w.Code != http.StatusAccepted {
		t.Fatalf("restore: %d %s", w.Code, w.Body)
	}
	f.waitJob(t, w.Body)
	if w := f.do(t, req{method: "POST", path: "/api/restore", body: `{"confirm":"` + p.Confirm + `"}`}); w.Code != http.StatusConflict {
		t.Fatalf("a second restore of one preview: %d %s", w.Code, w.Body)
	}
}
