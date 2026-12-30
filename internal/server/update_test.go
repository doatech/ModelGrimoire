package server

import (
	"crypto/ed25519"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/selfupdate"
)

// Without an updater, About says this build doesn't update itself, and the
// actions are refused.
func TestUpdateRoutesWithoutAnUpdater(t *testing.T) {
	f := newFixture(t)
	w := f.do(t, req{path: "/api/update"})
	var st selfupdate.Status
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &st) != nil || st.Why == "" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for _, p := range []string{"/api/update/check", "/api/update/install"} {
		if w := f.do(t, req{method: "POST", path: p, body: `{}`}); w.Code != http.StatusConflict {
			t.Fatalf("%s: %d %s", p, w.Code, w.Body)
		}
	}
}

// Install of an update staged already restarts the app when asked to, and
// a development build's check is refused with why.
func TestInstallRestartsWhenAsked(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	exe := filepath.Join(t.TempDir(), "ModelGrimoire.exe")
	os.MkdirAll(filepath.Join(dir, "update"), 0o755)
	note, _ := json.Marshal(map[string]string{"from": "v0.9.0", "to": "v0.9.1", "exe": exe + ".new", "sha256": strings.Repeat("0", 64)})
	os.WriteFile(filepath.Join(dir, "update", "staged.json"), note, 0o644)
	pub, _, _ := ed25519.GenerateKey(nil)
	f.srv.opts.Update = selfupdate.New(selfupdate.Options{Version: "v0.9.0", Key: pub, Dir: dir, Exe: exe, Jobs: f.jobs, Events: f.hub, Log: slog.New(slog.DiscardHandler)})
	restarted := make(chan struct{}, 1)
	f.srv.opts.Restart = func() { restarted <- struct{}{} }
	w := f.do(t, req{path: "/api/update"})
	var st selfupdate.Status
	if json.Unmarshal(w.Body.Bytes(), &st); st.Staged != "v0.9.1" || st.Why != "" {
		t.Fatalf("%s", w.Body)
	}
	w = f.do(t, req{method: "POST", path: "/api/update/install", body: `{"restart":true}`})
	if w.Code != http.StatusAccepted {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	select {
	case <-restarted:
	case <-time.After(time.Minute):
		t.Fatal("no restart")
	}
	if w := f.do(t, req{method: "POST", path: "/api/update/install", body: `{"later":true}`}); w.Code != http.StatusBadRequest {
		t.Fatalf("an unknown field: %d", w.Code)
	}

	f.srv.opts.Update = selfupdate.New(selfupdate.Options{Version: "0.0.0-dev", Key: pub, Dir: dir, Exe: exe, Jobs: f.jobs, Log: slog.New(slog.DiscardHandler)})
	w = f.do(t, req{method: "POST", path: "/api/update/check", body: `{}`})
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "development build") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}
