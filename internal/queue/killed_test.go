package queue

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/settings"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/source/direct"
	"github.com/doatech/modelgrimoire/internal/store"
	"github.com/doatech/modelgrimoire/internal/testserver"
	"github.com/doatech/modelgrimoire/internal/transfer"
)

// queueIn runs a real queue over the database in dataDir, as one start of the
// app does: with libDir added as its library folder, or, started again, with
// the one it has. It resolves direct links and fetches over plain HTTP.
func queueIn(t *testing.T, dataDir, libDir string, again bool) (*Queue, library.Root) {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	db, err := store.Open(context.Background(), filepath.Join(dataDir, "grimoire.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	hub := events.New("run")
	lib := library.New(db, hub, log, library.Options{})
	var root library.Root
	if again {
		roots, err := lib.Roots(context.Background())
		if err != nil || len(roots) != 1 {
			t.Fatalf("the library folders of the first start: %v, %v", roots, err)
		}
		root = roots[0]
	} else if root, err = lib.AddRoot(context.Background(), libDir); err != nil {
		t.Fatal(err)
	}
	client := httpx.NewTransfer(httpx.Options{})
	sources := source.New(direct.New(client, direct.Options{}))
	q := New(db, hub, Options{Settings: settings.Defaults, Resolver: Services(sources, client), Library: lib, Log: log,
		Transfer: transfer.Options{Client: client}})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		q.Run(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
		db.Close()
	})
	return q, root
}

// The child: the app in a process of its own, downloading a file until the
// test kills it.
func TestKilledQueueChild(t *testing.T) {
	url := os.Getenv("MG_KILLED_URL")
	if url == "" {
		t.Skip("run by TestAKilledDownloadWithoutRangesCarriesOnAtItsName")
	}
	q, root := queueIn(t, os.Getenv("MG_KILLED_DATA"), os.Getenv("MG_KILLED_LIB"), false)
	r, err := q.Resolve(source.Typed(context.Background()), url, false)
	if err != nil {
		t.Fatal(err)
	}
	d, err := q.AddResolved(context.Background(), r.ID, Pick{Dest: &Folder{Root: root.ID, Path: "loras"}})
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, q, d.ID)
	t.Fatal("the child wasn't killed")
}

// TestAKilledDownloadWithoutRangesCarriesOnAtItsName kills the app (a crash,
// a power cut) while a file comes whole from a server that does no ranges,
// and starts it again: the download starts over under the name it had, its
// partial file said whose it was all along, and none is left holding the
// name.
func TestAKilledDownloadWithoutRangesCarriesOnAtItsName(t *testing.T) {
	if testing.Short() {
		t.Skip("kills a child process mid-download")
	}
	ts := testserver.New()
	defer ts.Close()
	f := ts.Add("moon.safetensors", 24<<20)
	f.Set(func(b *testserver.Behaviour) { b.NoRanges, b.Rate = true, 2<<20 }) // slow enough to be killed in the middle
	data, lib := t.TempDir(), t.TempDir()
	dir := filepath.Join(lib, "loras")
	path := filepath.Join(dir, f.Name)
	holds := func() []string {
		entries, _ := os.ReadDir(dir)
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		return names
	}

	child := exec.Command(os.Args[0], "-test.run=^TestKilledQueueChild$", "-test.timeout=10m")
	child.Env = append(os.Environ(), "MG_KILLED_URL="+ts.Plain+"/"+f.Name, "MG_KILLED_DATA="+data, "MG_KILLED_LIB="+lib)
	var out bytes.Buffer
	child.Stdout, child.Stderr = &out, &out
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Minute)
	for {
		if fi, err := os.Stat(transfer.PartPath(path)); err == nil && fi.Size() >= 4<<20 {
			break
		}
		if time.Now().After(deadline) {
			child.Process.Kill()
			t.Fatalf("the child never got 4 MiB of the way: the folder holds %v\n%s", holds(), out.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := os.Stat(transfer.ResumePath(path)); err != nil {
		t.Errorf("while the file comes nothing says whose its partial file is: the folder holds %v", holds())
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	child.Wait()

	// The app starts again.
	f.Set(func(b *testserver.Behaviour) { b.Rate = 0 })
	q, _ := queueIn(t, data, lib, true)
	list, err := q.ListQueue(context.Background(), false, "", 0, 10)
	if err != nil || len(list.Items) != 1 {
		t.Fatalf("the downloads of the first start: %+v, %v", list.Items, err)
	}
	got := waitDone(t, q, list.Items[0].ID)
	if got.File != f.Name {
		t.Errorf("started again, the download is named %q, not %q", got.File, f.Name)
	}
	if err := f.Verify(filepath.Join(dir, got.File)); err != nil {
		t.Error(err)
	}
	// What the kill left is set aside, as any partial file that can't be
	// carried on from is; nothing holds the name.
	if names := holds(); !slices.Equal(names, []string{f.Name, f.Name + ".part.stale"}) {
		t.Errorf("the folder holds %v", names)
	}
}
