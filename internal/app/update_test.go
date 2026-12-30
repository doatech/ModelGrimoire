package app

import (
	"bufio"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/instance"
	"github.com/doatech/modelgrimoire/internal/selfupdate"
	"github.com/doatech/modelgrimoire/internal/store"
)

// build builds a package into dir as name, at version (for the app), with
// any more flags the build takes.
func build(t *testing.T, pkg, dir, name, version string, flags ...string) string {
	t.Helper()
	out := filepath.Join(dir, name)
	args := append([]string{"build", "-o", out}, flags...)
	if version != "" {
		args = append(args, "-ldflags", "-X github.com/doatech/modelgrimoire/internal/version.Version="+version)
	}
	cmd := exec.Command("go", append(args, pkg)...)
	cmd.Dir = filepath.Join("..", "..")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building %s: %v\n%s", pkg, err, b)
	}
	return out
}

// stage writes what an install leaves: next beside exe as <exe>.new, and the
// note that names it.
func stage(t *testing.T, data, exe, next, from, to string) {
	t.Helper()
	b, err := os.ReadFile(next)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe+".new", b, 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	note, _ := json.Marshal(map[string]string{"from": from, "to": to, "exe": exe + ".new", "sha256": hex.EncodeToString(sum[:])})
	os.MkdirAll(filepath.Join(data, "update"), 0o755)
	if err := os.WriteFile(filepath.Join(data, "update", "staged.json"), note, 0o644); err != nil {
		t.Fatal(err)
	}
}

var running = regexp.MustCompile(`running at (http://127\.0\.0\.1:\d+)/`)

// start runs exe headless over data, with env added to its environment, and
// answers the address it prints and its token, which doesn't come down a
// pipe: instance.json has it. The process, and any it hands over to, are
// stopped when the test ends.
func start(t *testing.T, exe, data string, env ...string) (ended <-chan struct{}, addr, token string) {
	t.Helper()
	cmd := exec.Command(exe, "-no-gui", "-data", data, "-port", "0")
	cmd.Env = append(os.Environ(), env...)
	return serve(t, cmd, data)
}

// serve is start for a command the test made, which runs the app over data.
func serve(t *testing.T, cmd *exec.Cmd, data string) (ended <-chan struct{}, addr, token string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdout, cmd.Stderr = w, w
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	w.Close()
	done := make(chan struct{})
	go func() {
		cmd.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		cmd.Process.Kill()
		<-done
		if info, err := instance.Read(data); err == nil {
			if p, err := os.FindProcess(info.PID); err == nil {
				p.Kill()
				// The one it handed over to runs from the test's folder: on
				// Windows its exe can't be removed until it has exited. Where
				// it isn't ours to wait for, Wait answers at once.
				p.Wait()
			}
		}
		r.Close()
	})
	found := make(chan []string, 1)
	go func() {
		sc := bufio.NewScanner(r)
		var all strings.Builder
		for sc.Scan() {
			all.WriteString(sc.Text() + "\n")
			if m := running.FindStringSubmatch(sc.Text()); m != nil {
				found <- m
				io.Copy(io.Discard, r)
				return
			}
		}
		t.Logf("output:\n%s", all.String())
		close(found)
	}()
	select {
	case m, ok := <-found:
		if !ok {
			t.Fatal("it ended without serving")
		}
		info, err := instance.Read(data)
		if err != nil {
			t.Fatal(err)
		}
		return done, m[1], info.Token
	case <-time.After(2 * time.Minute):
		t.Fatal("it didn't start")
	}
	return done, "", ""
}

// get reads an API route of a running app.
func get(t *testing.T, addr, token, path string, v any) {
	t.Helper()
	req, _ := http.NewRequest("GET", addr+path, nil)
	req.Header.Set("X-Grimoire-Token", token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		t.Fatal(err)
	}
}

func activityHolds(t *testing.T, addr, token, text string) bool {
	t.Helper()
	var a struct{ Items []struct{ Text string } }
	get(t, addr, token, "/api/activity?limit=50", &a)
	for _, e := range a.Items {
		if strings.Contains(e.Text, text) {
			return true
		}
	}
	return false
}

// An update staged by one build is swapped in when it next starts: the new
// build starts, reports in and serves, and the old one ends (issue #111).
// Then a new build that doesn't start is rolled back: the old exe comes back
// with the database copy taken before the new one changed it, and serves.
// Both run the real exes, on Windows in CI too.
func TestAnUpdateIsSwappedInOrRolledBack(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the app")
	}
	bin := t.TempDir()
	v1 := build(t, "./cmd/modelgrimoire", bin, "v1-"+selfupdate.ExeName, "v0.0.1")
	v2 := build(t, "./cmd/modelgrimoire", bin, "v2-"+selfupdate.ExeName, "v0.0.2")
	broken := build(t, "./internal/app/testdata/broken", bin, "broken-"+selfupdate.ExeName, "")

	t.Run("a good build starts and reports in", func(t *testing.T) {
		dir, data := t.TempDir(), t.TempDir()
		exe := filepath.Join(dir, selfupdate.ExeName)
		copyFile(t, v1, exe)
		stage(t, data, exe, v2, "v0.0.1", "v0.0.2")
		old, addr, token := start(t, exe, data)
		var info struct{ Version string }
		get(t, addr, token, "/api/app", &info)
		if info.Version != "v0.0.2" {
			t.Fatalf("serving %s", info.Version)
		}
		select {
		case <-old: // the old one ended, handing over
		case <-time.After(time.Minute):
			t.Fatal("the old one didn't end")
		}
		if !sameBytes(t, exe, v2) || !sameBytes(t, exe+".old", v1) {
			t.Fatal("the exes weren't swapped")
		}
		waitUntil(t, "Activity to say so", func() bool { return activityHolds(t, addr, token, "updated to v0.0.2 from v0.0.1") })
	})

	// A release in a temp folder, as these exes are, that was given no -data
	// stays with the library in its working folder, where the builds before
	// kept it: the new exe, started there with the same arguments, finds the
	// same data folder, and in it the report it is to write.
	t.Run("a build with its data in the working folder is swapped in", func(t *testing.T) {
		t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "share"))
		t.Setenv("LOCALAPPDATA", filepath.Join(t.TempDir(), "Local"))
		dir, data := t.TempDir(), t.TempDir()
		exe := filepath.Join(dir, selfupdate.ExeName)
		copyFile(t, v1, exe)
		addCollection(t, filepath.Join(data, "grimoire.db"), "Kept through an update")
		stage(t, data, exe, v2, "v0.0.1", "v0.0.2")
		cmd := exec.Command(exe, "-no-gui", "-port", "0")
		cmd.Dir = data
		old, addr, token := serve(t, cmd, data)
		var info struct{ Version string }
		get(t, addr, token, "/api/app", &info)
		if info.Version != "v0.0.2" {
			t.Fatalf("serving %s", info.Version)
		}
		select {
		case <-old: // the old one ended, handing over
		case <-time.After(time.Minute):
			t.Fatal("the old one didn't end")
		}
		var cols struct{ Items []struct{ Name string } }
		get(t, addr, token, "/api/collections", &cols)
		if !strings.Contains(strings.Join(names(cols.Items), ","), "Kept through an update") {
			t.Fatalf("the new build isn't on the library the old one kept: %+v", cols.Items)
		}
		waitUntil(t, "Activity to say so", func() bool { return activityHolds(t, addr, token, "updated to v0.0.2 from v0.0.1") })
	})

	t.Run("a broken build is rolled back", func(t *testing.T) {
		dir, data := t.TempDir(), t.TempDir()
		exe := filepath.Join(dir, selfupdate.ExeName)
		copyFile(t, v1, exe)
		// A library in the old build's database.
		addCollection(t, filepath.Join(data, "grimoire.db"), "Kept through a rollback")
		stage(t, data, exe, broken, "v0.0.1", "v0.0.2")
		_, addr, token := start(t, exe, data)
		var info struct{ Version string }
		get(t, addr, token, "/api/app", &info)
		if info.Version != "v0.0.1" {
			t.Fatalf("serving %s", info.Version)
		}
		if !sameBytes(t, exe, v1) || !sameBytes(t, exe+".broken", broken) {
			t.Fatal("the old exe wasn't put back")
		}
		var cols struct{ Items []struct{ Name string } }
		get(t, addr, token, "/api/collections", &cols)
		if !strings.Contains(strings.Join(names(cols.Items), ","), "Kept through a rollback") {
			t.Fatalf("the database copy wasn't put back: %+v", cols.Items)
		}
		if !activityHolds(t, addr, token, "v0.0.2 didn't start: it closed during startup (exit code 3). v0.0.1 was restored") {
			t.Fatal("Activity doesn't say what happened")
		}
	})

	// Both stopped before the new build reported in: the next start is the
	// new build's, from the exe's own path, which hands back to the old one
	// to put itself back (#135).
	t.Run("a swap a stop interrupted is put back", func(t *testing.T) {
		dir, data := t.TempDir(), t.TempDir()
		exe := filepath.Join(dir, selfupdate.ExeName)
		copyFile(t, v2, exe)
		copyFile(t, v1, exe+".old")
		dbPath := filepath.Join(data, "grimoire.db")
		addCollection(t, dbPath, "Kept through a rollback")
		backup := filepath.Join(data, "update", "grimoire.db.before-v0.0.2")
		os.MkdirAll(filepath.Dir(backup), 0o755)
		if err := store.CopyTo(t.Context(), dbPath, backup); err != nil {
			t.Fatal(err)
		}
		addCollection(t, dbPath, "Made by the new build")
		journal, _ := json.Marshal(map[string]any{"from": "v0.0.1", "to": "v0.0.2", "backup": backup, "hand_back": true})
		if err := os.WriteFile(filepath.Join(data, "update", "applying.json"), journal, 0o644); err != nil {
			t.Fatal(err)
		}
		_, addr, token := start(t, exe, data)
		var info struct{ Version string }
		get(t, addr, token, "/api/app", &info)
		if info.Version != "v0.0.1" {
			t.Fatalf("serving %s", info.Version)
		}
		if !sameBytes(t, exe, v1) || !sameBytes(t, exe+".broken", v2) {
			t.Fatal("the old exe wasn't put back")
		}
		var cols struct{ Items []struct{ Name string } }
		get(t, addr, token, "/api/collections", &cols)
		if got := strings.Join(names(cols.Items), ","); !strings.Contains(got, "Kept through a rollback") || strings.Contains(got, "Made by the new build") {
			t.Fatalf("the database copy wasn't put back: %s", got)
		}
		if !activityHolds(t, addr, token, "v0.0.2 didn't start: Model Grimoire stopped before the new version had started. v0.0.1 was restored") {
			t.Fatal("Activity doesn't say what happened")
		}
	})

	// The same stop, the database copy gone since: there is no way back, so
	// the new build stays and says so, and the old exe until it has served.
	t.Run("a swap a stop interrupted whose copy is gone keeps the new build", func(t *testing.T) {
		dir, data := t.TempDir(), t.TempDir()
		exe := filepath.Join(dir, selfupdate.ExeName)
		copyFile(t, v2, exe)
		copyFile(t, v1, exe+".old")
		addCollection(t, filepath.Join(data, "grimoire.db"), "Made by the new build")
		backup := filepath.Join(data, "update", "grimoire.db.before-v0.0.2")
		os.MkdirAll(filepath.Dir(backup), 0o755)
		journal, _ := json.Marshal(map[string]any{"from": "v0.0.1", "to": "v0.0.2", "backup": backup, "hand_back": true})
		if err := os.WriteFile(filepath.Join(data, "update", "applying.json"), journal, 0o644); err != nil {
			t.Fatal(err)
		}
		_, addr, token := start(t, exe, data)
		var info struct{ Version string }
		get(t, addr, token, "/api/app", &info)
		if info.Version != "v0.0.2" {
			t.Fatalf("serving %s", info.Version)
		}
		if !sameBytes(t, exe, v2) || !sameBytes(t, exe+".old", v1) {
			t.Fatal("the exes aren't as they were")
		}
		var cols struct{ Items []struct{ Name string } }
		get(t, addr, token, "/api/collections", &cols)
		if got := strings.Join(names(cols.Items), ","); !strings.Contains(got, "Made by the new build") {
			t.Fatalf("the database isn't as it was: %s", got)
		}
		if !activityHolds(t, addr, token, "the copy of the library from before the update is missing, so v0.0.1 wasn't restored. v0.0.2 is kept") {
			t.Fatal("Activity doesn't say what happened")
		}
		waitUntil(t, "the journal to go", func() bool {
			_, err := os.Stat(filepath.Join(data, "update", "applying.json"))
			return err != nil
		})
	})
}

// newerSchema builds the app at version with one migration more than this
// tree has: a stand-in for a release that changes the schema.
func newerSchema(t *testing.T, dir, name, version string) string {
	t.Helper()
	migrations, err := filepath.Abs(filepath.Join("..", "store", "migrations"))
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(migrations)
	if err != nil || len(entries) == 0 {
		t.Fatalf("reading the migrations: %v", err)
	}
	last, err := strconv.Atoi(entries[len(entries)-1].Name()[:4]) // NNNN_name.sql, in order
	if err != nil {
		t.Fatal(err)
	}
	sql := filepath.Join(dir, "stand_in.sql")
	if err := os.WriteFile(sql, []byte("CREATE TABLE stand_in (id INTEGER PRIMARY KEY);\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	overlay, _ := json.Marshal(map[string]any{"Replace": map[string]string{
		filepath.Join(migrations, fmt.Sprintf("%04d_stand_in.sql", last+1)): sql,
	}})
	file := filepath.Join(dir, "overlay.json")
	if err := os.WriteFile(file, overlay, 0o644); err != nil {
		t.Fatal(err)
	}
	return build(t, "./cmd/modelgrimoire", dir, name, version, "-overlay", file)
}

// A swap stopped after the new build had migrated the library, before it
// reported in: the old build handed back to finds a library from a newer
// schema, which stops any other start of it. It puts the copy back first,
// and starts as it was. The two builds are of different schemas, as a
// release that changes the schema and the one before it are.
func TestAHandBackPutsBackALibraryTheNewBuildMigrated(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the app")
	}
	bin := t.TempDir()
	v1 := build(t, "./cmd/modelgrimoire", bin, "v1-"+selfupdate.ExeName, "v0.0.1")
	v2 := newerSchema(t, bin, "v2-"+selfupdate.ExeName, "v0.0.2")

	// stopped leaves the exe folder and the data folder as that stop does.
	stopped := func(t *testing.T) (exe, data string) {
		dir, data := t.TempDir(), t.TempDir()
		exe = filepath.Join(dir, selfupdate.ExeName)
		dbPath := filepath.Join(data, "grimoire.db")
		addCollection(t, dbPath, "Kept through a rollback")
		backup := filepath.Join(data, "update", "grimoire.db.before-v0.0.2")
		os.MkdirAll(filepath.Dir(backup), 0o755)
		if err := store.CopyTo(t.Context(), dbPath, backup); err != nil {
			t.Fatal(err)
		}
		// The new build migrates the library, and is stopped.
		copyFile(t, v2, exe)
		ended, _, _ := start(t, exe, data)
		info, err := instance.Read(data)
		if err != nil {
			t.Fatal(err)
		}
		p, err := os.FindProcess(info.PID)
		if err != nil {
			t.Fatal(err)
		}
		p.Kill()
		<-ended
		if newer, _, err := store.Newer(dbPath); err != nil || !newer {
			t.Fatalf("the new build left a library this one opens: %v, %v", newer, err)
		}
		copyFile(t, v1, exe+".old")
		journal, _ := json.Marshal(map[string]any{"from": "v0.0.1", "to": "v0.0.2", "backup": backup, "hand_back": true})
		if err := os.WriteFile(filepath.Join(data, "update", "applying.json"), journal, 0o644); err != nil {
			t.Fatal(err)
		}
		return exe, data
	}
	oldIsBack := func(t *testing.T, exe, addr, token string) {
		t.Helper()
		var info struct{ Version string }
		get(t, addr, token, "/api/app", &info)
		if info.Version != "v0.0.1" {
			t.Fatalf("serving %s", info.Version)
		}
		if !sameBytes(t, exe, v1) || !sameBytes(t, exe+".broken", v2) {
			t.Fatal("the old exe wasn't put back")
		}
		var cols struct{ Items []struct{ Name string } }
		get(t, addr, token, "/api/collections", &cols)
		if got := strings.Join(names(cols.Items), ","); !strings.Contains(got, "Kept through a rollback") {
			t.Fatalf("the database copy wasn't put back: %s", got)
		}
		if !activityHolds(t, addr, token, "v0.0.2 didn't start: Model Grimoire stopped before the new version had started. v0.0.1 was restored") {
			t.Fatal("Activity doesn't say what happened")
		}
	}

	t.Run("the next start, the new build's, hands back", func(t *testing.T) {
		exe, data := stopped(t)
		_, addr, token := start(t, exe, data)
		oldIsBack(t, exe, addr, token)
	})

	// The old build alone, started as a new one hands back to it: the
	// library is still the newer one when it starts.
	t.Run("the old build handed back to puts the copy back before it looks", func(t *testing.T) {
		exe, data := stopped(t)
		_, addr, token := start(t, exe+".old", data, selfupdate.EnvHandBack+"=1")
		oldIsBack(t, exe, addr, token)
	})
}

// addCollection adds a collection to the library at db, made if need be.
func addCollection(t *testing.T, db, name string) {
	t.Helper()
	s, err := store.Open(t.Context(), db, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO collections (name, created_ms) VALUES (?, 1)`, name)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func names(items []struct{ Name string }) []string {
	var out []string
	for _, i := range items {
		out = append(out, i.Name)
	}
	return out
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	b, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, b, 0o755); err != nil {
		t.Fatal(err)
	}
}

func sameBytes(t *testing.T, a, b string) bool {
	t.Helper()
	x, err1 := os.ReadFile(a)
	y, err2 := os.ReadFile(b)
	return err1 == nil && err2 == nil && string(x) == string(y)
}

// waitUntil polls what it waits for, every 20 ms, up to a minute: the
// processes it watches run outside the test (docs/conventions.md, "Tests").
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); !cond(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}
