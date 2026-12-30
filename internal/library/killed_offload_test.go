package library

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/store"
)

// TestKilledOffloadChild is the process TestAKilledOffloadIsPutRight kills:
// it offloads a model and stops dead at a step of the offload.
func TestKilledOffloadChild(t *testing.T) {
	data := os.Getenv("MG_OFFLOAD_DATA")
	if data == "" {
		t.Skip("run by TestAKilledOffloadIsPutRight")
	}
	log := slog.New(slog.DiscardHandler)
	db, err := store.Open(t.Context(), filepath.Join(data, "grimoire.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	hub := events.New("child")
	runner, err := jobs.New(t.Context(), db, hub, log)
	if err != nil {
		t.Fatal(err)
	}
	go runner.Run(context.Background())
	l := New(db, hub, log, Options{Jobs: runner})
	b := &trashed{dir: os.Getenv("MG_OFFLOAD_BIN")}
	l.trash, l.hasTrash = b.send, func(string) bool { return true }
	l.step = func(s string) {
		if s == os.Getenv("MG_OFFLOAD_STEP") {
			os.WriteFile(filepath.Join(data, "at"), []byte(s), 0o644)
			select {} // here until killed
		}
	}
	id, _ := strconv.ParseInt(os.Getenv("MG_OFFLOAD_MODEL"), 10, 64)
	plan, err := l.OffloadPreview(t.Context(), ids(id))
	if err != nil || plan.Count != 1 {
		t.Fatalf("plan %+v, %v", plan, err)
	}
	if _, err := l.Offload(t.Context(), ids(id), plan.Confirm); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Minute)
	t.Fatal("the child wasn't killed")
}

// TestAKilledOffloadIsPutRight kills a process in the middle of an offload,
// at each step, as a crash or a power cut would end the app, then starts
// again: a model marked whose file is still there is as it was, and one whose
// file went to the Recycle Bin is offloaded, with its note.
func TestAKilledOffloadIsPutRight(t *testing.T) {
	if testing.Short() {
		t.Skip("kills a child process at each step")
	}
	for _, c := range []struct {
		step, state string
		offloaded   bool
	}{{stepOffloadMarked, "present", false}, {stepOffloadSent, "missing", true}} {
		t.Run(c.step, func(t *testing.T) {
			data, dir := t.TempDir(), t.TempDir()
			bin := filepath.Join(dir, "bin")
			if err := os.MkdirAll(bin, 0o755); err != nil {
				t.Fatal(err)
			}
			log := slog.New(slog.DiscardHandler)
			f := &fixture{dir: dir}
			content := loraBytes(1, 64)
			f.file(t, "models/moon.safetensors", content)
			f.withRecord(t, "models/moon.safetensors", "kept through a kill")
			var model, collection int64
			func() {
				db, err := store.Open(t.Context(), filepath.Join(data, "grimoire.db"), log)
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				hub := events.New("parent")
				runner, err := jobs.New(t.Context(), db, hub, log)
				if err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancel(context.Background())
				var wg sync.WaitGroup
				wg.Go(func() { runner.Run(ctx) })
				defer func() { cancel(); wg.Wait() }()
				f.db, f.jobs, f.sub = db, runner, hub.Subscribe(1000)
				defer f.sub.Close()
				f.l = New(db, hub, log, Options{Jobs: runner})
				f.add(t, "models")
				f.scan(t)
				model, _ = f.hashed(t, "moon.safetensors")
				f.exec(t, `UPDATE models SET identity = ?, source = 'civitai' WHERE id = ?`, source.CivitaiIdentity(1, 101), model)
				collection = f.personal(t, model)
			}()

			child := exec.Command(os.Args[0], "-test.run=^TestKilledOffloadChild$", "-test.timeout=10m")
			child.Env = append(os.Environ(), "MG_OFFLOAD_DATA="+data, "MG_OFFLOAD_STEP="+c.step,
				"MG_OFFLOAD_MODEL="+strconv.FormatInt(model, 10), "MG_OFFLOAD_BIN="+bin)
			var out bytes.Buffer
			child.Stdout, child.Stderr = &out, &out
			if err := child.Start(); err != nil {
				t.Fatal(err)
			}
			for deadline := time.Now().Add(2 * time.Minute); ; time.Sleep(20 * time.Millisecond) {
				if _, err := os.Stat(filepath.Join(data, "at")); err == nil {
					break
				}
				if time.Now().After(deadline) {
					child.Process.Kill()
					t.Fatalf("the child never got to %s\n%s", c.step, out.String())
				}
			}
			if err := child.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			child.Wait()

			// Started again: put right before anything reads the library.
			db, err := store.Open(t.Context(), filepath.Join(data, "grimoire.db"), log)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			f.db = db
			f.l = New(db, events.New("again"), log, Options{})
			if err := f.l.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			check := func(when string) {
				t.Helper()
				if r := f.byRel(t, "moon.safetensors"); r.ID != model || r.State != c.state || (f.offloadedAt(t, model) != 0) != c.offloaded {
					t.Fatalf("%s: %s, offloaded at %d\n%s", when, r.State, f.offloadedAt(t, model), out.String())
				}
			}
			check("after Recover")
			_, err = os.Stat(filepath.Join(dir, "models", "moon.safetensors"))
			if there := err == nil; there == c.offloaded {
				t.Fatalf("its file there: %v", there)
			}
			if c.offloaded {
				if b, err := os.ReadFile(filepath.Join(bin, "0-moon.safetensors")); err != nil || !bytes.Equal(b, content) {
					t.Fatalf("the Recycle Bin's copy: %d bytes, %v", len(b), err)
				}
			}
			f.stillPersonal(t, model, collection, "kept through a kill")
			if strings.Contains(out.String(), "panic") {
				t.Fatalf("the child panicked:\n%s", out.String())
			}
		})
	}
}
