package library

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/store"
)

// TestKilledMoveChild is the process TestAKilledMoveLeavesOneWholeModel
// kills: it moves a model and stops dead at a step of the move.
func TestKilledMoveChild(t *testing.T) {
	data := os.Getenv("MG_MOVE_DATA")
	if data == "" {
		t.Skip("run by TestAKilledMoveLeavesOneWholeModel")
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
	if os.Getenv("MG_MOVE_COPY") != "" {
		l.volumes = func(string, string) bool { return false }
	}
	l.step = func(s string) {
		if s == os.Getenv("MG_MOVE_STEP") {
			os.WriteFile(filepath.Join(data, "at"), []byte(s), 0o644)
			select {} // here until killed
		}
	}
	id, _ := strconv.ParseInt(os.Getenv("MG_MOVE_MODEL"), 10, 64)
	if _, err := l.Move(t.Context(), ids(id), Dest{Folder: &Folder{Root: os.Getenv("MG_MOVE_ROOT"), Path: "loras/SDXL"}}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Minute)
	t.Fatal("the child wasn't killed")
}

// TestAKilledMoveLeavesOneWholeModel kills a process in the middle of a move,
// at every step, as a crash or a power cut would end the app, then starts
// again: the model is whole, in the old place or the new one and never both
// or neither, no .moving copy is left, and its row says where it is, with its
// note and collection. A
// power cut also takes back what nothing had synced when it came: the
// journal's last write and the copies' renames into place, while an
// original's removal, on another drive, may have reached the disk. Then the
// model's copy, whole by its row, is put in place, and the copy of a file
// beside it, which nothing proves, stays <name>.moving.
func TestAKilledMoveLeavesOneWholeModel(t *testing.T) {
	if testing.Short() {
		t.Skip("kills a child process at each step")
	}
	for _, tc := range []struct {
		step   string
		copy   bool
		shards int
		moved  bool // the model ends up where it was going
		cut    bool // a power cut: the journal's last write and the copies' renames are lost
	}{
		{stepCopying, true, 1, false, false},
		{stepSynced, true, 1, false, false},
		{stepPlacing, true, 1, true, false},
		{stepPlaced, true, 1, true, false},
		{stepAll, true, 1, true, false},
		{stepDeleted, true, 1, true, false},
		{stepCopying, true, 3, false, false},
		{stepPlaced, true, 3, true, false},
		{stepPlaced, false, 3, true, false},
		{stepDeleted, false, 1, true, false},
		{stepAll, true, 1, false, true},
		{stepDeleted, true, 1, true, true},
	} {
		how := "renamed"
		if tc.copy {
			how = "copied"
		}
		if tc.cut {
			how += " before a power cut"
		}
		t.Run(fmt.Sprintf("%s %d %s", how, tc.shards, tc.step), func(t *testing.T) {
			killedMove(t, tc.step, tc.copy, tc.shards, tc.moved, tc.cut)
		})
	}
}

func killedMove(t *testing.T, step string, copy bool, shards int, moved, cut bool) {
	data, dir := t.TempDir(), t.TempDir()
	log := slog.New(slog.DiscardHandler)

	// A library with the model in it, its note in its record, in a
	// collection; then closed, as the app would be.
	names := []string{"moon.safetensors"}
	if shards > 1 {
		names = nil
		for n := range shards {
			names = append(names, fmt.Sprintf("moon-%05d-of-%05d.safetensors", n+1, shards))
		}
	}
	content := map[string][]byte{}
	f := &fixture{dir: dir}
	for i, name := range names {
		content[name] = loraBytes(byte(i+1), 6<<20) // past a copy's first chunk
		f.file(t, "models/loras/"+name, content[name])
	}
	f.withRecord(t, "models/loras/"+names[0], "kept through a kill")
	var root Root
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
		root = f.add(t, "models")
		f.scan(t)
		model = f.byRel(t, "loras/"+names[0]).ID
		collection = f.personal(t, model)
	}()

	child := exec.Command(os.Args[0], "-test.run=^TestKilledMoveChild$", "-test.timeout=10m")
	child.Env = append(os.Environ(), "MG_MOVE_DATA="+data, "MG_MOVE_STEP="+step, "MG_MOVE_MODEL="+strconv.FormatInt(model, 10),
		"MG_MOVE_ROOT="+root.ID)
	if copy {
		child.Env = append(child.Env, "MG_MOVE_COPY=1")
	}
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
			t.Fatalf("the child never got to %s\n%s", step, out.String())
		}
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	child.Wait()

	// Started again: the move is finished or undone before anything reads
	// the library.
	db, err := store.Open(t.Context(), filepath.Join(data, "grimoire.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	f.db = db
	if cut {
		// What nothing had synced is as it was before: each copy in place is
		// <name>.moving again, and the journal says copying.
		for _, n := range append(slices.Clone(names), names[0]+".json") {
			placed := filepath.Join(dir, "models", "loras", "SDXL", n)
			if err := os.Rename(placed, placed+movingSuffix); err != nil {
				t.Fatal(err)
			}
		}
		f.exec(t, `UPDATE moves SET phase = 'copying' WHERE model_id = ? AND phase = 'placing'`, model)
	}
	f.l = New(db, events.New("again"), log, Options{})
	if err := f.l.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	var want []string
	where := "loras/"
	if moved {
		where = "loras/SDXL/"
	}
	for _, n := range names {
		want = append(want, where+n)
	}
	record := where + names[0] + ".json"
	if cut && moved {
		// Its original gone, nothing proves the record's copy whole: it is
		// kept as it is, never given its final name. The note is the row's.
		record += movingSuffix
	}
	want = append(want, record)
	slices.Sort(want)
	if files := f.files(t, "models"); !slices.Equal(files, want) {
		t.Fatalf("files %q, want %q\n%s", files, want, out.String())
	}
	for _, n := range names {
		if b, err := os.ReadFile(filepath.Join(dir, "models", filepath.FromSlash(where), n)); err != nil || !bytes.Equal(b, content[n]) {
			t.Fatalf("%s isn't whole: %d bytes, %v", n, len(b), err)
		}
	}
	if m := f.byRel(t, where+names[0]); m.ID != model || m.Shards != shards {
		t.Fatalf("the row %+v", m)
	}
	f.stillPersonal(t, model, collection, "kept through a kill")
	f.noJournal(t)
	if _, err := os.Stat(filepath.Join(dir, "models", "loras", "SDXL")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "panic") {
		t.Fatalf("the child panicked:\n%s", out.String())
	}
}
