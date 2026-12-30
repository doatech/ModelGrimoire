package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/doatech/modelgrimoire/internal/instance"
	"github.com/doatech/modelgrimoire/internal/selfupdate"
	"github.com/doatech/modelgrimoire/internal/store"
	"github.com/doatech/modelgrimoire/internal/version"
)

// A data folder from a newer build stops the start before anything is written
// or a window opens, and Windows' box says why in the board's words
// (FrStartRefused, FrStartRefusedSettings). Headless, it is only said.
func TestANewerDataFolderIsRefusedWritingNothing(t *testing.T) {
	was := version.Version
	version.Version = "0.9.1"
	t.Cleanup(func() { version.Version = was })
	dbAt := func(schema int, by string) func(t *testing.T, dir string) {
		return func(t *testing.T, dir string) {
			s, err := store.Open(t.Context(), filepath.Join(dir, "grimoire.db"), slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Write(t.Context(), func(tx *sql.Tx) error {
				q := `UPDATE app_state SET value = '"` + by + `"' WHERE key = 'writtenBy'`
				if by == "" {
					q = `DELETE FROM app_state WHERE key = 'writtenBy'`
				}
				if _, err := tx.Exec(q); err != nil {
					return err
				}
				_, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", schema))
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
	newerSettings := func(t *testing.T, dir string) {
		if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"version": 99, "app": "0.10.0"}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name       string
		make       func(*testing.T, string)
		lead, text string
	}{
		{"the library, its version known", dbAt(9999, "0.10.0"),
			"Model Grimoire can’t start: the library in its data folder was saved by a newer version, v0.10.0.",
			"This version, v0.9.1, can’t open the library without risking data loss, so nothing has been changed. Run v0.10.0 or newer, or move or rename the data folder to start with an empty library."},
		{"the library, written before versions were kept", dbAt(9999, ""),
			"Model Grimoire can’t start: the library in its data folder was saved by a newer version.",
			"This version, v0.9.1, can’t open the library without risking data loss, so nothing has been changed. Run a newer version, or move or rename the data folder to start with an empty library."},
		{"the settings", newerSettings,
			"Model Grimoire can’t start: the settings in its data folder were saved by a newer version, v0.10.0.",
			"This version, v0.9.1, can’t open the settings without risking data loss, so nothing has been changed. Run v0.10.0 or newer, or move settings.json out of the data folder to start with the default settings."},
		// spec.md § 11: one that can't be opened at all stops it too.
		{"the settings, not to be opened", func(t *testing.T, dir string) {
			if err := os.Mkdir(filepath.Join(dir, "settings.json"), 0o755); err != nil {
				t.Fatal(err)
			}
		},
			"Model Grimoire can’t start: settings.json in its data folder can’t be opened.",
			"Another app may have the file open, or this Windows account may not have permission to read it. Close that app, or move settings.json out of the data folder to start with the default settings."},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			c.make(t, dir)
			before := snapshot(t, dir)
			var shown []string
			show := showRefusal
			showRefusal = func(lead, text, data string) { shown = []string{lead, text, data} }
			t.Cleanup(func() { showRefusal = show })
			err := Run(t.Context(), Options{DataDir: dir, Mode: Window})
			var r *refused
			if !errors.As(err, &r) {
				t.Fatalf("Run = %v, want a refused start", err)
			}
			if len(shown) != 3 || shown[0] != c.lead || shown[1] != c.text || shown[2] != dir {
				t.Errorf("the box said %q\nwant %q, %q", shown, c.lead, c.text)
			}
			if after := snapshot(t, dir); after != before {
				t.Errorf("the data folder changed:\n%s\nwas\n%s", after, before)
			}
			shown = nil
			err = Run(t.Context(), Options{DataDir: dir, Mode: Headless})
			if !errors.As(err, &r) || shown != nil {
				t.Errorf("headless: Run = %v, box %q", err, shown)
			}
			// Printed as it is: it names the app once.
			if line := Line(err); line != c.lead+" "+c.text {
				t.Errorf("printed %q", line)
			}
		})
	}
}

// snapshot lists every file under dir with its size and time.
func snapshot(t *testing.T, dir string) string {
	t.Helper()
	var out string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		out += p + " " + info.ModTime().String() + " " + fmt.Sprint(info.Size()) + "\n"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A start that fails for a reason no refusal names says why in the same box:
// the window build has no console, so the person would see nothing happen.
// A library that can't be read and a full drive have words of their own;
// anything else is said with the fault. No box where nobody waits for a
// window: headless, stopped as it started, or started by an update's swap,
// whose old build waits for it to end and puts itself back.
func TestAStartThatFailsSaysWhy(t *testing.T) {
	damaged := func(t *testing.T, dir string) {
		if err := os.WriteFile(filepath.Join(dir, "grimoire.db"), bytes.Repeat([]byte("no database "), 1024), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	noLogs := func(t *testing.T, dir string) {
		if err := os.WriteFile(filepath.Join(dir, "logs"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A fault once the log is open: the library's name holds a folder.
	dbFolder := func(t *testing.T, dir string) {
		if err := os.Mkdir(filepath.Join(dir, "grimoire.db"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	const logged, unlogged = "logged", "unlogged"
	roomy := func(string) (int64, error) { return 1 << 40, nil }
	full := func(string) (int64, error) { return 0, nil }
	stopped, stop := context.WithCancel(t.Context())
	stop()
	for _, c := range []struct {
		name   string
		make   func(*testing.T, string)
		free   func(string) (int64, error)
		ctx    context.Context
		mode   Mode
		update bool
		lead   string // "" for no box
		text   string // logged or unlogged: the fault, with or without where the log is
	}{
		{"a library that is no database", damaged, roomy, t.Context(), Window, false,
			"Model Grimoire can’t start: the library in its data folder, grimoire.db, is damaged and can’t be read.",
			"Your model files aren’t affected. Move or rename the data folder to start with an empty library, and keep it in case the library can be repaired."},
		{"the same, the drive full too", damaged, full, t.Context(), Window, false,
			"Model Grimoire can’t start: the library in its data folder, grimoire.db, is damaged and can’t be read.",
			"Your model files aren’t affected. Move or rename the data folder to start with an empty library, and keep it in case the library can be repaired."},
		{"a full drive", noLogs, full, t.Context(), Browser, false,
			"Model Grimoire can’t start: the drive its data folder is on is full.",
			"Free some space on that drive, then start Model Grimoire again."},
		{"any other fault, the log open", dbFolder, roomy, t.Context(), Window, false, "Model Grimoire can’t start.", logged},
		{"any other fault, before the log", noLogs, roomy, t.Context(), Window, false, "Model Grimoire can’t start.", unlogged},
		{"headless", damaged, roomy, t.Context(), Headless, false, "", ""},
		{"stopped as it started", noLogs, roomy, stopped, Window, false, "", ""},
		{"started by an update", noLogs, roomy, t.Context(), Window, true, "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			c.make(t, dir)
			if c.update {
				t.Setenv(selfupdate.EnvReport, filepath.Join(dir, "update", "started"))
			}
			var shown []string
			show, free := showRefusal, freeSpace
			showRefusal = func(lead, text, data string) { shown = []string{lead, text, data} }
			freeSpace = c.free
			t.Cleanup(func() { showRefusal, freeSpace = show, free })
			err := Run(c.ctx, Options{DataDir: dir, Mode: c.mode})
			if err == nil {
				t.Fatal("the start didn't fail")
			}
			if _, ok := errors.AsType[*refused](err); ok {
				t.Fatalf("Run = %v, a refused start", err)
			}
			if c.lead == "" {
				if shown != nil {
					t.Errorf("the box said %q; want no box", shown)
				}
				return
			}
			want := c.text
			switch want {
			case logged:
				want = "It stopped with this fault: " + err.Error() + ". The log in its data folder, logs\\grimoire.log, has what led up to it."
				if b, rerr := os.ReadFile(filepath.Join(dir, "logs", "grimoire.log")); rerr != nil || !bytes.Contains(b, []byte("stopped with an error")) {
					t.Errorf("the log the box names doesn't have the fault: %v\n%s", rerr, b)
				}
			case unlogged:
				want = "It stopped with this fault: " + err.Error() + "."
			}
			if len(shown) != 3 || shown[0] != c.lead || shown[1] != want || shown[2] != dir {
				t.Errorf("the box said %q\nwant %q, %q", shown, c.lead, want)
			}
			// Printed as before: the fault, after the app's name.
			if line := Line(err); line != "Model Grimoire: "+err.Error() {
				t.Errorf("printed %q", line)
			}
		})
	}
}

// A start that finishes a swap stopped half way, keeping the new exe, marks
// itself as an update's start though no old build waits for it: the person
// started it, and its failed start is said.
func TestAStartThatFinishesASwapSaysWhyItFailed(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// As a swap from a build that kept no note of handing back left it: the
	// journal, and the old exe beside this one.
	old := exe + ".old"
	if err := os.WriteFile(old, []byte("the old build"), 0o755); err != nil {
		t.Skipf("can't write beside the test's exe: %v", err)
	}
	t.Cleanup(func() { os.Remove(old) })
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "update"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "update", "applying.json"), []byte(`{"from":"0.9.0","to":"0.13.0","backup":""}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "grimoire.db"), bytes.Repeat([]byte("no database "), 1024), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(selfupdate.EnvReport, "") // put back as it was when the test ends
	var shown []string
	show := showRefusal
	showRefusal = func(lead, text, data string) { shown = []string{lead, text, data} }
	t.Cleanup(func() { showRefusal = show })
	if err := Run(t.Context(), Options{DataDir: dir, Mode: Window}); err == nil {
		t.Fatal("the start didn't fail")
	}
	if os.Getenv(selfupdate.EnvReport) == "" {
		t.Skip("this start didn't mark itself as an update's: nothing to tell apart here")
	}
	if len(shown) != 3 || shown[0] != "Model Grimoire can’t start: the library in its data folder, grimoire.db, is damaged and can’t be read." {
		t.Errorf("the box said %q; want the damaged library's words", shown)
	}
}

// A refused start is said once: the box for a failed start stays shut.
func TestARefusedStartIsSaidOnce(t *testing.T) {
	was := version.Version
	version.Version = "0.9.1"
	t.Cleanup(func() { version.Version = was })
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"version": 99, "app": "0.10.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	said := 0
	show := showRefusal
	showRefusal = func(lead, text, data string) { said++ }
	t.Cleanup(func() { showRefusal = show })
	if err := Run(t.Context(), Options{DataDir: dir, Mode: Window}); err == nil {
		t.Fatal("the start wasn't refused")
	}
	if said != 1 {
		t.Errorf("the box was shown %d times, want once", said)
	}
}

// A newer build already running on the data folder is handed the launch, as
// any second launch is (spec.md, "One instance"), not refused.
func TestASecondLaunchOverANewerDataFolderHandsOver(t *testing.T) {
	was := version.Version
	version.Version = "0.9.1"
	t.Cleanup(func() { version.Version = was })
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"version": 99, "app": "0.10.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	lock, err := instance.Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	got := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Link string }
		json.NewDecoder(r.Body).Decode(&body)
		got <- body.Link
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	if err := lock.Publish(instance.Info{Port: srv.Listener.Addr().(*net.TCPAddr).Port, Token: "t"}); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, dir)
	var shown []string
	show := showRefusal
	showRefusal = func(lead, text, data string) { shown = []string{lead, text} }
	t.Cleanup(func() { showRefusal = show })
	if err := Run(t.Context(), Options{DataDir: dir, Mode: Window, Link: "modelgrimoire://x"}); err != nil || shown != nil {
		t.Fatalf("Run = %v, box %q; want it handed over", err, shown)
	}
	if link := <-got; link != "modelgrimoire://x" {
		t.Errorf("link = %q", link)
	}
	if after := snapshot(t, dir); after != before {
		t.Errorf("the data folder changed:\n%s\nwas\n%s", after, before)
	}
}

// A library older than the baseline stops the start once an update stopped
// half way had its chance to hand back to the older build, which opens it:
// the swap at start runs first, as its reading of what the last one did
// (update/result.json, told once and removed, on every system) shows. The
// library and the settings are left as they were.
func TestALibraryOlderThanTheBaselineIsRefused(t *testing.T) {
	was := version.Version
	version.Version = "0.13.0"
	t.Cleanup(func() { version.Version = was })
	dir := t.TempDir()
	path := filepath.Join(dir, "grimoire.db")
	s, err := store.Open(t.Context(), path, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Write(t.Context(), func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE app_state SET value = '"0.11.5"' WHERE key = 'writtenBy'`); err != nil {
			return err
		}
		_, err := tx.Exec("PRAGMA user_version = 21")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	result := filepath.Join(dir, "update", "result.json")
	if err := os.MkdirAll(filepath.Dir(result), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(result, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	var shown []string
	show := showRefusal
	showRefusal = func(lead, text, data string) { shown = []string{lead, text, data} }
	t.Cleanup(func() { showRefusal = show })
	err = Run(t.Context(), Options{DataDir: dir, Mode: Window})
	var r *refused
	if !errors.As(err, &r) {
		t.Fatalf("Run = %v, want a refused start", err)
	}
	lead := "Model Grimoire can’t start: the library in its data folder was saved by an older version, v0.11.5, which this version can’t bring up to date."
	text := "Nothing has been changed. Open it once in v0.12.6, then in this version, v0.13.0, or move or rename the data folder to start with an empty library."
	if len(shown) != 3 || shown[0] != lead || shown[1] != text || shown[2] != dir {
		t.Errorf("the box said %q", shown)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(after, before) {
		t.Error("the library changed")
	}
	if _, err := os.Stat(filepath.Join(dir, "settings.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("settings.json was written: %v", err)
	}
	if _, err := os.Stat(result); !errors.Is(err, os.ErrNotExist) {
		t.Error("refused before the swap at start ran")
	}
	shown = nil
	if err := Run(t.Context(), Options{DataDir: dir, Mode: Headless}); !errors.As(err, &r) || shown != nil || Line(err) != lead+" "+text {
		t.Errorf("headless: Run = %v, box %q", err, shown)
	}
}
