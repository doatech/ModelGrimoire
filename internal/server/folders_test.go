package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"

	"github.com/doatech/modelgrimoire/internal/settings"
)

func settingsOf(t *testing.T, w *httptest.ResponseRecorder) settings.Snapshot {
	t.Helper()
	var snap settings.Snapshot
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &snap) != nil {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	return snap
}

func TestSettingsFolderThroughTheDialog(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	records, out := filepath.Join(dir, "records"), filepath.Join(dir, "out")
	f.chooser.answers = []string{records, out}

	// Chosen: set (or added), and answered with the settings.
	w := f.do(t, req{method: "POST", path: "/api/settings/folder", body: `{"field": "sidecars.recordsFolder", "dialog": true}`})
	if snap := settingsOf(t, w); snap.Settings.Sidecars.RecordsFolder != records {
		t.Fatalf("records folder %q", snap.Settings.Sidecars.RecordsFolder)
	}
	w = f.do(t, req{method: "POST", path: "/api/settings/folder", body: `{"field": "pictures.outputFolders", "dialog": true}`})
	snap := settingsOf(t, w)
	if !slices.Equal(snap.Settings.Pictures.OutputFolders, []string{out}) {
		t.Fatalf("output folders %q", snap.Settings.Pictures.OutputFolders)
	}

	// Cancelled: nothing changes.
	w = f.do(t, req{method: "POST", path: "/api/settings/folder", body: `{"field": "pictures.workflowsFolder", "dialog": true}`})
	if w.Code != http.StatusNoContent {
		t.Fatalf("cancel: %d %s", w.Code, w.Body.String())
	}
	if now := settingsOf(t, f.do(t, req{path: "/api/settings"})); now.Revision != snap.Revision || now.Settings.Pictures.WorkflowsFolder != "" {
		t.Fatalf("a cancelled dialog changed the settings: %+v", now)
	}

	// Without a window there is no dialog to ask.
	f.srv.opts.Chooser = nil
	w = f.do(t, req{method: "POST", path: "/api/settings/folder", body: `{"field": "pictures.workflowsFolder", "dialog": true}`})
	if code, _ := errorCode(t, w); w.Code != http.StatusConflict || code != "conflict" {
		t.Fatalf("no window: %d %s", w.Code, w.Body.String())
	}
}

func TestSettingsFolderNeverTakesAPath(t *testing.T) {
	f := newFixture(t)
	for _, tt := range []struct {
		body        string
		code, field string
	}{
		{`{"field": "pictures.workflowsFolder", "dialog": true, "path": "C:\\Windows"}`, "bad_request", ""},
		{`{"field": "pictures.workflowsFolder", "path": "C:\\Windows"}`, "bad_request", ""},
		{`{"field": "pictures.workflowsFolder", "dialog": false}`, "invalid", "dialog"},
		{`{"field": "downloads.connections", "dialog": true}`, "invalid", "field"},
		{`{"dialog": true}`, "invalid", "field"},
	} {
		w := f.do(t, req{method: "POST", path: "/api/settings/folder", body: tt.body})
		if code, field := errorCode(t, w); w.Code != http.StatusBadRequest || code != tt.code || field != tt.field {
			t.Errorf("%s: %d %s", tt.body, w.Code, w.Body.String())
		}
	}
	if f.chooser.calls != 0 {
		t.Fatalf("the dialog opened %d times", f.chooser.calls)
	}
}

func TestOneFolderDialogAtATime(t *testing.T) {
	f := newFixture(t)
	f.chooser.answers = []string{mkdir(t, filepath.Join(t.TempDir(), "models"))}
	f.chooser.opened, f.chooser.hold = make(chan struct{}), make(chan struct{})
	first := make(chan *httptest.ResponseRecorder)
	go func() { first <- f.do(t, req{method: "POST", path: "/api/roots", body: `{"dialog": true}`}) }()
	<-f.chooser.opened

	// While it is open, a second dialog, from either route, is refused.
	for _, q := range []req{
		{method: "POST", path: "/api/roots", body: `{"dialog": true}`},
		{method: "POST", path: "/api/settings/folder", body: `{"field": "pictures.outputFolders", "dialog": true}`},
	} {
		w := f.do(t, q)
		if code, _ := errorCode(t, w); w.Code != http.StatusConflict || code != "busy" {
			t.Errorf("%s while a dialog is open: %d %s", q.path, w.Code, w.Body.String())
		}
	}
	close(f.chooser.hold)
	if w := <-first; w.Code != http.StatusCreated {
		t.Fatalf("the first dialog's answer: %d %s", w.Code, w.Body.String())
	}

	// Once it is answered, the next one opens.
	f.chooser.mu.Lock()
	f.chooser.hold = nil
	f.chooser.mu.Unlock()
	if w := f.do(t, req{method: "POST", path: "/api/settings/folder", body: `{"field": "pictures.outputFolders", "dialog": true}`}); w.Code != http.StatusNoContent {
		t.Fatalf("after the first: %d %s", w.Code, w.Body.String())
	}
	if f.chooser.calls != 2 {
		t.Fatalf("the dialog opened %d times", f.chooser.calls)
	}
}

func TestADialogLeftUnansweredIsNotAFailure(t *testing.T) {
	f := newFixture(t)
	f.chooser.opened, f.chooser.hold = make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	got := make(chan *httptest.ResponseRecorder)
	go func() { got <- f.do(t, req{method: "POST", path: "/api/roots", body: `{"dialog": true}`, ctx: ctx}) }()
	<-f.chooser.opened
	cancel() // the page goes away
	w := <-got
	if code, _ := errorCode(t, w); w.Code != http.StatusConflict || code != "conflict" {
		t.Fatalf("a dialog whose page went away: %d %s", w.Code, w.Body.String())
	}
}
