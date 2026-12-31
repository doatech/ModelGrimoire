package library

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/store"
)

// twins makes two copies of one model in a library folder, a/m.safetensors
// (kept) and b/m.safetensors, scans them and works the kept one's SHA256
// out: the copy's id, the kept one's and the hash.
func (f *fixture) twins(t testing.TB, data []byte) (copyID, keeperID int64, sha string) {
	t.Helper()
	f.add(t, "models")
	f.file(t, "models/a/m.safetensors", data)
	f.file(t, "models/b/m.safetensors", data)
	f.scan(t)
	keeperID, copyID = f.byRel(t, "a/m.safetensors").ID, f.byRel(t, "b/m.safetensors").ID
	sha, err := f.l.HashModel(t.Context(), keeperID, nil)
	if err != nil || sha == "" {
		t.Fatalf("hash %q, %v", sha, err)
	}
	return copyID, keeperID, sha
}

// copied puts a copy of a file in its place, of its bytes and its time, as a
// library copied to another drive or put back from a backup has it.
func (f *fixture) copied(t testing.TB, rel string) {
	t.Helper()
	p := filepath.Join(f.dir, filepath.FromSlash(rel))
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	was := f.keyOnDisk(t, rel)
	if err := errors.Join(os.WriteFile(p+".new", b, 0o644), os.Chtimes(p+".new", fi.ModTime(), fi.ModTime()), os.Rename(p+".new", p)); err != nil {
		t.Fatal(err)
	}
	if f.keyOnDisk(t, rel) == was {
		t.Fatalf("%s is the same file still", rel)
	}
}

func (f *fixture) noLinks(t testing.TB) {
	t.Helper()
	var n int
	if err := f.db.Read().QueryRow(`SELECT count(*) FROM links`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d swaps left in the journal: %v", n, err)
	}
}

// keyOnDisk is the file key of a file under the test's folder.
func (f *fixture) keyOnDisk(t testing.TB, rel string) string {
	t.Helper()
	k, err := fsx.PathKey(filepath.Join(f.dir, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// A copy on the drive of the model it duplicates becomes another name of
// that model's file, its bytes checked first; a scan keeps both as they are;
// deleting it says the other keeps the bytes; and Separate gives it its own
// copy again. On Windows this is NTFS's hard links, in CI's Windows job.
func TestADuplicateIsLinkedKeptAndSeparatedAgain(t *testing.T) {
	f := newFixture(t)
	data := loraBytes(5, 300<<10)
	copyID, keeperID, sha := f.twins(t, data)
	if why, err := f.l.Link(t.Context(), copyID, keeperID, sha, nil); why != "" || err != nil {
		t.Fatalf("not linked: %q, %v", why, err)
	}
	keeper := f.keyOnDisk(t, "models/a/m.safetensors")
	if f.keyOnDisk(t, "models/b/m.safetensors") != keeper {
		t.Fatal("the copy isn't a name of the kept file")
	}
	if b, _ := os.ReadFile(filepath.Join(f.dir, "models", "b", "m.safetensors")); !bytes.Equal(b, data) {
		t.Fatal("the copy's bytes changed")
	}
	if files := f.files(t, "models"); !slices.Equal(files, []string{"a/m.safetensors", "b/m.safetensors"}) {
		t.Fatalf("files %q", files)
	}
	if r := f.byRel(t, "b/m.safetensors"); r.Key != keeper || r.SHA256 != sha {
		t.Fatalf("the copy's row %+v", r)
	}
	f.noLinks(t)

	// Kept: a scan finds both, as they are.
	f.scan(t)
	for _, rel := range []string{"a/m.safetensors", "b/m.safetensors"} {
		if r := f.byRel(t, rel); r.State != "present" || r.Key != keeper {
			t.Fatalf("after a scan, %s's row %+v", rel, r)
		}
	}
	if r := f.byRel(t, "b/m.safetensors"); r.ID != copyID || r.SHA256 != sha {
		t.Fatalf("after a scan, the copy's row %+v", r)
	}
	prev, err := f.l.DeletePreview(t.Context(), ids(copyID))
	if err != nil {
		t.Fatal(err)
	}
	if prev.Models[0].Files[0].KeptBy != "m.safetensors" || prev.Frees != 0 || prev.Size != int64(len(data)) {
		t.Fatalf("deleting a link says %+v", prev)
	}
	if prev, _ := f.l.DeletePreview(t.Context(), ids(copyID, keeperID)); prev.Frees != prev.Size {
		t.Fatalf("deleting both names frees %d of %d", prev.Frees, prev.Size)
	}

	// Separate again: its own copy, the same bytes.
	if why, err := f.l.Separate(t.Context(), copyID, nil); why != "" || err != nil {
		t.Fatalf("not separated: %q, %v", why, err)
	}
	own := f.keyOnDisk(t, "models/b/m.safetensors")
	if own == keeper {
		t.Fatal("the copy is still a name of the kept file")
	}
	if b, _ := os.ReadFile(filepath.Join(f.dir, "models", "b", "m.safetensors")); !bytes.Equal(b, data) {
		t.Fatal("the copy's bytes changed")
	}
	if r := f.byRel(t, "b/m.safetensors"); r.Key != own || r.SHA256 != sha {
		t.Fatalf("the separated copy's row %+v", r)
	}
	if files := f.files(t, "models"); !slices.Equal(files, []string{"a/m.safetensors", "b/m.safetensors"}) {
		t.Fatalf("files %q", files)
	}
	f.noLinks(t)
	if why, _ := f.l.Separate(t.Context(), copyID, nil); why != "it isn't a hard link to another model" {
		t.Fatalf("separated twice: %q", why)
	}
}

// The kept file is read through one handle, opened once the copy is read:
// what that handle is of must be as the kept model's row has it, whatever a
// look at its name said before the copy was read. One written meanwhile
// stops the link before anything is journalled or made.
func TestALinkLooksAtTheKeptFileItReads(t *testing.T) {
	f := newFixture(t)
	copyID, keeperID, sha := f.twins(t, loraBytes(5, 300<<10))
	before := f.keyOnDisk(t, "models/b/m.safetensors")
	var reached []string
	f.l.step = func(s string) { reached = append(reached, s) }
	touched := false
	// While the copy is read, after the kept file's name was looked at.
	progress := func(int64) {
		if !touched {
			touched = true
			later := time.Now().Add(time.Minute)
			if err := os.Chtimes(filepath.Join(f.dir, "models", "a", "m.safetensors"), later, later); err != nil {
				t.Error(err)
			}
		}
	}
	why, err := f.l.Link(t.Context(), copyID, keeperID, sha, progress)
	if err != nil || why != "the copy it keeps, m.safetensors, changed or is gone" || !touched {
		t.Fatalf("why %q, %v, touched %t", why, err, touched)
	}
	if len(reached) != 0 {
		t.Fatalf("the link went on to %q", reached)
	}
	if f.keyOnDisk(t, "models/b/m.safetensors") != before {
		t.Fatal("the copy was swapped")
	}
	f.noLinks(t)
}

// Link refuses, touching nothing, what it can't prove: bytes that differ
// where the fingerprint doesn't look, a kept file changed since its hash, a
// copy on another drive, and a name beside it taken.
func TestALinkIsMadeOnlyOnProof(t *testing.T) {
	data := loraBytes(5, 300<<10)
	for _, tc := range []struct {
		name, why string
		setup     func(f *fixture, sha *string)
	}{
		{"other bytes", "its bytes differ from m.safetensors's", func(f *fixture, _ *string) {
			b := slices.Clone(data)
			b[len(b)-100<<10] ^= 0xff
			os.WriteFile(filepath.Join(f.dir, "models", "b", "m.safetensors"), b, 0o644)
			os.Chtimes(filepath.Join(f.dir, "models", "b", "m.safetensors"), time.Now(), time.Now())
		}},
		{"kept file changed", "the copy it keeps, m.safetensors, changed or is gone", func(f *fixture, _ *string) {
			later := time.Now().Add(time.Minute)
			os.Chtimes(filepath.Join(f.dir, "models", "a", "m.safetensors"), later, later)
		}},
		{"kept file written while the copy was hashed", "the copy it keeps, m.safetensors, changed or is gone", func(f *fixture, _ *string) {
			f.l.step = func(s string) {
				if s == stepLinkJournalled {
					later := time.Now().Add(2 * time.Minute)
					os.Chtimes(filepath.Join(f.dir, "models", "a", "m.safetensors"), later, later)
				}
			}
		}},
		{"kept file of other bytes than its hash", "it isn't identical to the copy it keeps, m.safetensors, whose bytes don't match the SHA256 kept for it: " +
			"check that file, or download it again, before removing either", func(f *fixture, _ *string) {
			// Damaged where no size or time says so: its row's hash is no
			// longer its bytes'.
			p := filepath.Join(f.dir, "models", "a", "m.safetensors")
			fi, _ := os.Stat(p)
			b := slices.Clone(data)
			b[len(b)-100<<10] ^= 0xff
			os.WriteFile(p, b, 0o644)
			os.Chtimes(p, fi.ModTime(), fi.ModTime())
		}},
		{"another hash", "the copy it keeps, m.safetensors, changed or is gone", func(_ *fixture, sha *string) {
			*sha = strings.Repeat("0", 64)
		}},
		{"another drive", "it is on a different drive from m.safetensors", func(f *fixture, _ *string) {
			f.l.volumes = func(string, string) bool { return false }
		}},
		{"name taken", "a file called “m.safetensors.linking” is in its folder", func(f *fixture, _ *string) {
			f.file(t, "models/b/m.safetensors.linking", []byte("another"))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			copyID, keeperID, sha := f.twins(t, data)
			before := f.keyOnDisk(t, "models/b/m.safetensors")
			tc.setup(f, &sha)
			if why, err := f.l.Link(t.Context(), copyID, keeperID, sha, nil); why != tc.why || err != nil {
				t.Fatalf("why %q, %v", why, err)
			}
			if f.keyOnDisk(t, "models/b/m.safetensors") != before {
				t.Fatal("the copy was swapped")
			}
			if b, err := os.ReadFile(filepath.Join(f.dir, "models", "b", "m.safetensors.linking")); err == nil && string(b) != "another" {
				t.Fatal("a link was left beside it")
			}
			f.noLinks(t)
		})
	}
}

// A link that can't be taken back (on Windows, another app has the kept
// file open) keeps its journal row, so the next start removes it.
func TestALinkThatCantBeRemovedWaitsForTheNextStart(t *testing.T) {
	f := newFixture(t)
	copyID, keeperID, sha := f.twins(t, loraBytes(5, 300<<10))
	tmp := filepath.Join(f.dir, "models", "b", "m.safetensors.linking")
	f.l.step = func(s string) {
		if s == stepLinkMade {
			// A folder with a file in it stands in for a file that can't go.
			os.Remove(tmp)
			f.file(t, "models/b/m.safetensors.linking/x", []byte("x"))
		}
	}
	if why, err := f.l.Link(t.Context(), copyID, keeperID, sha, nil); why != "the copy it keeps, m.safetensors, changed or is gone" || err != nil {
		t.Fatalf("why %q, %v", why, err)
	}
	var n int
	if err := f.db.Read().QueryRow(`SELECT count(*) FROM links`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("%d journal rows, %v; want the link's kept", n, err)
	}
	os.RemoveAll(tmp)
	if err := f.l.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.noLinks(t)
}

// TestKilledLinkChild is the process TestAKilledLinkLeavesTheModelWhole
// kills: it links or separates a model and stops dead at a step.
func TestKilledLinkChild(t *testing.T) {
	data := os.Getenv("MG_LINK_DATA")
	if data == "" {
		t.Skip("run by TestAKilledLinkLeavesTheModelWhole")
	}
	log := slog.New(slog.DiscardHandler)
	db, err := store.Open(t.Context(), filepath.Join(data, "grimoire.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	l := New(db, events.New("child"), log, Options{})
	l.step = func(s string) {
		if s == os.Getenv("MG_LINK_STEP") {
			os.WriteFile(filepath.Join(data, "at"), []byte(s), 0o644)
			select {} // here until killed
		}
	}
	id, _ := strconv.ParseInt(os.Getenv("MG_LINK_MODEL"), 10, 64)
	keeper, _ := strconv.ParseInt(os.Getenv("MG_LINK_KEEPER"), 10, 64)
	var why string
	if os.Getenv("MG_LINK_OP") == "separate" {
		why, err = l.Separate(t.Context(), id, nil)
	} else {
		why, err = l.Link(t.Context(), id, keeper, os.Getenv("MG_LINK_SHA"), nil)
	}
	t.Fatalf("the child wasn't killed: %q, %v", why, err)
}

// TestAKilledLinkLeavesTheModelWhole kills a process at every step of a link
// and of a separate, as a crash or a power cut would end the app, then
// starts again: the model's name holds its bytes, linked or its own copy,
// nothing is left beside it, and its row says which file it is (issue #80).
func TestAKilledLinkLeavesTheModelWhole(t *testing.T) {
	if testing.Short() {
		t.Skip("kills a child process at each step")
	}
	for _, tc := range []struct {
		op, step string
		linked   bool // the copy is a name of the kept file at the end
	}{
		{"link", stepLinkJournalled, false},
		{"link", stepLinkMade, false},
		{"link", stepLinkSwapped, true},
		{"separate", stepSeparateJournalled, true},
		{"separate", stepSeparateCopying, true},
		{"separate", stepSeparateCopied, true},
		{"separate", stepSeparateSwapped, false},
	} {
		t.Run(tc.op+" "+tc.step, func(t *testing.T) { killedLink(t, tc.op, tc.step, tc.linked) })
	}
}

func killedLink(t *testing.T, op, step string, linked bool) {
	data, dir := t.TempDir(), t.TempDir()
	content := loraBytes(7, 6<<20) // past a copy's first chunk
	var copyID, keeperID int64
	var sha string
	log := slog.New(slog.DiscardHandler)
	// The two copies in a library, linked first for a separate; then closed,
	// as the app would be.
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
		f := &fixture{dir: dir, db: db, jobs: runner, sub: hub.Subscribe(1000)}
		defer f.sub.Close()
		f.l = New(db, hub, log, Options{Jobs: runner})
		copyID, keeperID, sha = f.twins(t, content)
		if op == "separate" {
			if why, err := f.l.Link(t.Context(), copyID, keeperID, sha, nil); why != "" || err != nil {
				t.Fatalf("not linked first: %q, %v", why, err)
			}
		}
	}()

	child := exec.Command(os.Args[0], "-test.run=^TestKilledLinkChild$", "-test.timeout=10m")
	child.Env = append(os.Environ(), "MG_LINK_DATA="+data, "MG_LINK_STEP="+step, "MG_LINK_OP="+op,
		"MG_LINK_MODEL="+strconv.FormatInt(copyID, 10), "MG_LINK_KEEPER="+strconv.FormatInt(keeperID, 10), "MG_LINK_SHA="+sha)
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

	// Started again: the swap is finished or undone before anything reads
	// the library.
	db, err := store.Open(t.Context(), filepath.Join(data, "grimoire.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	f := &fixture{dir: dir, db: db, l: New(db, events.New("again"), log, Options{})}
	if err := f.l.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	if files := f.files(t, "models"); !slices.Equal(files, []string{"a/m.safetensors", "b/m.safetensors"}) {
		t.Fatalf("files %q\n%s", files, out.String())
	}
	for _, rel := range []string{"a", "b"} {
		if b, err := os.ReadFile(filepath.Join(dir, "models", rel, "m.safetensors")); err != nil || !bytes.Equal(b, content) {
			t.Fatalf("%s/m.safetensors isn't whole: %d bytes, %v", rel, len(b), err)
		}
	}
	keeper, own := f.keyOnDisk(t, "models/a/m.safetensors"), f.keyOnDisk(t, "models/b/m.safetensors")
	if (own == keeper) != linked {
		t.Fatalf("linked %t, want %t", own == keeper, linked)
	}
	if r := f.byRel(t, "b/m.safetensors"); r.ID != copyID || r.Key != own {
		t.Fatalf("the row %+v, on disk %s", r, own)
	}
	f.noLinks(t)
	if strings.Contains(out.String(), "panic") {
		t.Fatalf("the child panicked:\n%s", out.String())
	}
}

// A separate needs room for the copy on its drive, and a model that isn't
// a hard link has nothing to separate.
func TestSeparateNeedsALink(t *testing.T) {
	f := newFixture(t)
	copyID, _, _ := f.twins(t, loraBytes(5, 64<<10))
	if why, err := f.l.Separate(t.Context(), copyID, nil); why != "it isn't a hard link to another model" || err != nil {
		t.Fatalf("why %q, %v", why, err)
	}
	if _, err := os.Lstat(filepath.Join(f.dir, "models", "b", "m.safetensors"+separatingSuffix)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a copy was left beside it: %v", err)
	}
	f.noLinks(t)
}

// The model's file is looked at once more just before the swap: with a new
// file put at its name after it was hashed (while the journal's write
// waited, where no handle holds the name), the link went over the new file
// and its bytes were gone.
func TestALinkLeavesAFileWrittenAtTheNameAfterItWasHashed(t *testing.T) {
	f := newFixture(t)
	copyID, keeperID, sha := f.twins(t, loraBytes(5, 300<<10))
	dup := filepath.Join(f.dir, "models", "b", "m.safetensors")
	other := loraBytes(9, 400<<10) // another version, saved at the name by another app
	var put error
	f.l.step = func(s string) {
		if s == stepLinkJournalled {
			os.WriteFile(dup+".new", other, 0o644)
			later := time.Now().Add(time.Minute)
			os.Chtimes(dup+".new", later, later)
			put = os.Rename(dup+".new", dup)
		}
	}
	why, err := f.l.Link(t.Context(), copyID, keeperID, sha, nil)
	if put != nil {
		t.Skipf("nothing can be put at a held file's name here (Windows: the hold refuses it): %v", put)
	}
	b, _ := os.ReadFile(dup)
	if !bytes.Equal(b, other) {
		t.Fatalf("the file written at the duplicate's name is gone (Link said %q, %v): %d bytes there now, the kept file's", why, err, len(b))
	}
}

// The kept file is hashed too, and the link is a name of the file that was
// hashed: with another file of its size and time put at the kept name after
// that, the model stays as it was, and so do its own bytes.
func TestALinkIsANameOfTheKeptFileThatWasHashed(t *testing.T) {
	f := newFixture(t)
	data := loraBytes(5, 300<<10)
	copyID, keeperID, sha := f.twins(t, data)
	kept, dup := filepath.Join(f.dir, "models", "a", "m.safetensors"), filepath.Join(f.dir, "models", "b", "m.safetensors")
	fi, err := os.Stat(kept)
	if err != nil {
		t.Fatal(err)
	}
	other := slices.Clone(data)
	other[len(other)-100<<10] ^= 0xff
	var put error
	f.l.step = func(s string) {
		if s == stepLinkJournalled {
			os.WriteFile(kept+".new", other, 0o644)
			os.Chtimes(kept+".new", fi.ModTime(), fi.ModTime())
			put = os.Rename(kept+".new", kept)
		}
	}
	why, err := f.l.Link(t.Context(), copyID, keeperID, sha, nil)
	if put != nil {
		t.Skipf("nothing can be put at the name of a file being read here: %v", put)
	}
	if why != "the copy it keeps, m.safetensors, changed or is gone" || err != nil {
		t.Fatalf("why %q, %v", why, err)
	}
	if b, _ := os.ReadFile(dup); !bytes.Equal(b, data) {
		t.Fatal("the model's bytes are gone: its name is a link to a file that was never hashed")
	}
	if _, err := os.Lstat(dup + linkingSuffix); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a link was left beside it: %v", err)
	}
	f.noLinks(t)
}

// A separate too: its copy takes a while, and a new file put at the name
// meanwhile isn't the one copied. The copy went over it.
func TestASeparateLeavesAFileWrittenAtTheNameWhileItWasCopied(t *testing.T) {
	f := newFixture(t)
	copyID, keeperID, sha := f.twins(t, loraBytes(5, 300<<10))
	if why, err := f.l.Link(t.Context(), copyID, keeperID, sha, nil); why != "" || err != nil {
		t.Fatalf("not linked first: %q, %v", why, err)
	}
	dup := filepath.Join(f.dir, "models", "b", "m.safetensors")
	other := loraBytes(9, 400<<10)
	var put error
	f.l.step = func(s string) {
		if s == stepSeparateCopied {
			os.WriteFile(dup+".new", other, 0o644)
			put = os.Rename(dup+".new", dup)
		}
	}
	why, err := f.l.Separate(t.Context(), copyID, nil)
	if put != nil {
		t.Skipf("nothing can be put at a held file's name here (Windows: the hold refuses it): %v", put)
	}
	if b, _ := os.ReadFile(dup); !bytes.Equal(b, other) {
		t.Fatalf("the file written at the model's name is gone (Separate said %q, %v): %d bytes there now", why, err, len(b))
	}
	if why != "its file changed while it was copied" || err != nil {
		t.Errorf("Separate said %q, %v", why, err)
	}
	if _, err := os.Lstat(dup + separatingSuffix); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the copy was left beside it: %v", err)
	}
}

// crashAt runs act and stops it at step, as the app stopping there would: by
// a panic the step raises, so nothing after it runs.
func crashAt(t *testing.T, f *fixture, step string, act func()) {
	t.Helper()
	type stop struct{}
	f.l.step = func(s string) {
		if s == step {
			panic(stop{})
		}
	}
	func() {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(stop); !ok {
					panic(r)
				}
			}
		}()
		act()
	}()
	f.l.step = nil
}

// A swap the app was stopped in waits, in its journal, while its library
// folder isn't there (a drive that isn't connected at the next start):
// read as "nothing to tidy", its row went, and the .linking or .separating
// file stayed beside the model for good once the drive was back.
func TestASwapStoppedOnADriveThatIsAwayAtStartWaitsForIt(t *testing.T) {
	for _, tc := range []struct{ op, step, suffix string }{
		{"link", stepLinkMade, linkingSuffix},
		{"separate", stepSeparateCopied, separatingSuffix},
	} {
		t.Run(tc.op, func(t *testing.T) {
			f := newFixture(t)
			got := f.leftovers()
			copyID, keeperID, sha := f.twins(t, loraBytes(5, 300<<10))
			if tc.op == "separate" {
				if why, err := f.l.Link(t.Context(), copyID, keeperID, sha, nil); why != "" || err != nil {
					t.Fatalf("not linked first: %q, %v", why, err)
				}
			}
			crashAt(t, f, tc.step, func() {
				if tc.op == "link" {
					f.l.Link(t.Context(), copyID, keeperID, sha, nil)
				} else {
					f.l.Separate(t.Context(), copyID, nil)
				}
			})
			tmp := filepath.Join(f.dir, "models", "b", "m.safetensors"+tc.suffix)
			if _, err := os.Lstat(tmp); err != nil {
				t.Fatalf("the crash left no %s: %v", tc.suffix, err)
			}
			// The drive is unplugged while the app is stopped, and started again.
			lib, away := filepath.Join(f.dir, "models"), filepath.Join(f.dir, "models-away")
			if err := os.Rename(lib, away); err != nil {
				t.Fatal(err)
			}
			if err := f.l.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			var rows int
			f.db.Read().QueryRow(`SELECT count(*) FROM links`).Scan(&rows)
			// The drive is back; the app starts again and scans.
			if err := os.Rename(away, lib); err != nil {
				t.Fatal(err)
			}
			if err := f.l.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			f.scan(t)
			_, left := got.last(t)
			if _, err := os.Lstat(tmp); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("%s is left beside the model for good (journal rows after the start without the drive: %d; leftovers listed: %q)",
					filepath.Base(tmp), rows, left)
			}
		})
	}
}

// A folder inside the library folder that is a link to another drive is
// away when that drive is: looked for by the library folder alone, the swap
// read as "nothing to tidy", and its temporary file stayed for good.
func TestASwapStoppedInALinkedFolderThatIsAwayWaitsForIt(t *testing.T) {
	for _, tc := range []struct{ op, step, suffix string }{
		{"link", stepLinkMade, linkingSuffix},
		{"separate", stepSeparateCopied, separatingSuffix},
	} {
		t.Run(tc.op, func(t *testing.T) {
			f := newFixture(t)
			got := f.leftovers()
			// models/ext is a link to another place (a drive, a junction).
			ext, extAway := filepath.Join(f.dir, "drive"), filepath.Join(f.dir, "drive-away")
			if err := os.MkdirAll(filepath.Join(f.dir, "models"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(ext, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(ext, filepath.Join(f.dir, "models", "ext")); err != nil {
				t.Skip(err)
			}
			data := loraBytes(5, 300<<10)
			f.add(t, "models")
			f.file(t, "models/ext/a/m.safetensors", data)
			f.file(t, "models/ext/b/m.safetensors", data)
			f.scan(t)
			keeperID, copyID := f.byRel(t, "ext/a/m.safetensors").ID, f.byRel(t, "ext/b/m.safetensors").ID
			sha, err := f.l.HashModel(t.Context(), keeperID, nil)
			if err != nil || sha == "" {
				t.Fatalf("hash %q, %v", sha, err)
			}
			if tc.op == "separate" {
				if why, err := f.l.Link(t.Context(), copyID, keeperID, sha, nil); why != "" || err != nil {
					t.Fatalf("not linked first: %q, %v", why, err)
				}
			}
			crashAt(t, f, tc.step, func() {
				if tc.op == "link" {
					f.l.Link(t.Context(), copyID, keeperID, sha, nil)
				} else {
					f.l.Separate(t.Context(), copyID, nil)
				}
			})
			tmp := filepath.Join(f.dir, "models", "ext", "b", "m.safetensors"+tc.suffix)
			if _, err := os.Lstat(tmp); err != nil {
				t.Fatalf("the crash left no %s: %v", tc.suffix, err)
			}
			// The linked drive is unplugged while the app is stopped, and started again.
			if err := os.Rename(ext, extAway); err != nil {
				t.Fatal(err)
			}
			if err := f.l.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			var rows int
			f.db.Read().QueryRow(`SELECT count(*) FROM links`).Scan(&rows)
			if err := os.Rename(extAway, ext); err != nil {
				t.Fatal(err)
			}
			if err := f.l.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			f.scan(t)
			_, left := got.last(t)
			if _, err := os.Lstat(tmp); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("%s is left beside the model for good (journal rows after the start without the drive: %d; leftovers listed: %q)",
					filepath.Base(tmp), rows, left)
			}
		})
	}
}

// A swap whose row waited for its drive is off once its model has moved
// (the drive came back while the app ran, and the model was moved). The next
// start recovered it by the path in its journal: a link put a file back at
// the name the model had left and gave the model's row the kept file's key;
// a separate left its whole copy for good.
func TestASwapThatWaitedIsOffOnceItsModelHasMoved(t *testing.T) {
	for _, tc := range []struct{ op, step, suffix string }{
		{"link", stepLinkMade, linkingSuffix},
		{"separate", stepSeparateCopied, separatingSuffix},
	} {
		t.Run(tc.op, func(t *testing.T) {
			f := newFixture(t)
			copyID, keeperID, sha := f.twins(t, loraBytes(5, 300<<10))
			if tc.op == "separate" {
				if why, err := f.l.Link(t.Context(), copyID, keeperID, sha, nil); why != "" || err != nil {
					t.Fatalf("not linked first: %q, %v", why, err)
				}
			}
			crashAt(t, f, tc.step, func() {
				if tc.op == "link" {
					f.l.Link(t.Context(), copyID, keeperID, sha, nil)
				} else {
					f.l.Separate(t.Context(), copyID, nil)
				}
			})
			lib, away := filepath.Join(f.dir, "models"), filepath.Join(f.dir, "models-away")
			if err := os.Rename(lib, away); err != nil {
				t.Fatal(err)
			}
			if err := f.l.Recover(t.Context()); err != nil { // the start without the drive
				t.Fatal(err)
			}
			if err := os.Rename(away, lib); err != nil { // plugged in while the app runs
				t.Fatal(err)
			}
			f.scan(t)
			roots, _ := f.l.Roots(t.Context())
			f.events()
			job, err := f.l.Move(t.Context(), ids(copyID), to(roots[0], "c"))
			if err != nil {
				t.Fatal(err)
			}
			if got := f.waitMove(t, job); !strings.HasPrefix(got.text, "Moved 1 model") {
				t.Fatalf("the move in that session: %q", got.text)
			}
			if err := f.l.Recover(t.Context()); err != nil { // the next start
				t.Fatal(err)
			}
			for _, gone := range []string{"models/b/m.safetensors", "models/b/m.safetensors" + tc.suffix} {
				if _, err := os.Lstat(filepath.Join(f.dir, filepath.FromSlash(gone))); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("%s is there after the next start: %v", gone, err)
				}
			}
			var key string
			if err := f.db.Read().QueryRow(`SELECT coalesce(file_key, '') FROM models WHERE id = ?`, copyID).Scan(&key); err != nil {
				t.Fatal(err)
			}
			if own, err := fsx.PathKey(filepath.Join(f.dir, "models", "c", "m.safetensors")); err != nil || key != own {
				t.Errorf("the moved model's row has the file key %q, its file %q (%v)", key, own, err)
			}
			var rows int
			f.db.Read().QueryRow(`SELECT count(*) FROM links`).Scan(&rows)
			if rows != 0 {
				t.Errorf("%d journal rows left", rows)
			}
		})
	}
}

// The temporary file of a swap that is off goes when a model has its bytes,
// wherever the kept model is now: looked for only where the kept file was
// journalled, it stayed for good once that model had moved too.
func TestASwapThatWaitedGoesThoughItsKeptCopyMoved(t *testing.T) {
	for _, moved := range []string{"both", "keeper"} {
		t.Run(moved, func(t *testing.T) {
			f := newFixture(t)
			copyID, keeperID, sha := f.twins(t, loraBytes(5, 300<<10))
			crashAt(t, f, stepLinkMade, func() { f.l.Link(t.Context(), copyID, keeperID, sha, nil) })
			lib, away := filepath.Join(f.dir, "models"), filepath.Join(f.dir, "models-away")
			if err := os.Rename(lib, away); err != nil {
				t.Fatal(err)
			}
			if err := f.l.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(away, lib); err != nil {
				t.Fatal(err)
			}
			f.scan(t)
			roots, _ := f.l.Roots(t.Context())
			f.events()
			which := ids(keeperID)
			if moved == "both" {
				// one at a time: they share a name
				job, err := f.l.Move(t.Context(), ids(copyID), to(roots[0], "c"))
				if err != nil {
					t.Fatal(err)
				}
				if got := f.waitMove(t, job); !strings.HasPrefix(got.text, "Moved 1 model") {
					t.Fatalf("move: %q", got.text)
				}
			}
			job, err := f.l.Move(t.Context(), which, to(roots[0], "d"))
			if err != nil {
				t.Fatal(err)
			}
			if got := f.waitMove(t, job); !strings.HasPrefix(got.text, "Moved 1 model") {
				t.Fatalf("move: %q", got.text)
			}
			if err := f.l.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			var rows int
			f.db.Read().QueryRow(`SELECT count(*) FROM links`).Scan(&rows)
			tmp := filepath.Join(f.dir, "models", "b", "m.safetensors"+linkingSuffix)
			if _, err := os.Lstat(tmp); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s is left after the next start, journal rows %d (err %v)", tmp, rows, err)
			}
			// and at the start after
			if err := f.l.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			f.scan(t)
			if _, err := os.Lstat(tmp); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("still left after another start and a scan")
			}
		})
	}
}

// A swap that waited is off too when its model left the library since: the
// link's temporary file was put at the deleted model's name, and the next
// scan listed it as a model again.
func TestASwapThatWaitedIsOffOnceItsModelWasDeleted(t *testing.T) {
	f := newFixture(t)
	f.bin() // the delete below goes to the fixture's bin, not this machine's
	copyID, keeperID, sha := f.twins(t, loraBytes(5, 300<<10))
	crashAt(t, f, stepLinkMade, func() { f.l.Link(t.Context(), copyID, keeperID, sha, nil) })
	lib, away := filepath.Join(f.dir, "models"), filepath.Join(f.dir, "models-away")
	if err := os.Rename(lib, away); err != nil {
		t.Fatal(err)
	}
	if err := f.l.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(away, lib); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	f.events()
	_, got := f.deleted(t, ids(copyID), true)
	t.Logf("the delete: %q", got.text)
	name := filepath.Join(f.dir, "models", "b", "m.safetensors")
	if _, err := os.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("not deleted: %v", err)
	}
	if err := f.l.Recover(t.Context()); err != nil { // the next start
		t.Fatal(err)
	}
	if _, err := os.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the deleted model's name holds a file again after the next start (err %v)", err)
	}
	f.scan(t)
	var n int
	f.db.Read().QueryRow(`SELECT count(*) FROM models WHERE rel_path = 'b/m.safetensors' AND state = 'present'`).Scan(&n)
	t.Logf("models at b/m.safetensors after the next scan: %d; files: %q", n, f.files(t, "models"))
}

// waited is a swap's row waiting through a start without its drive, which
// then comes back while the app runs, and is scanned.
func waited(t *testing.T, f *fixture) {
	t.Helper()
	lib, away := filepath.Join(f.dir, "models"), filepath.Join(f.dir, "models-away")
	if err := os.Rename(lib, away); err != nil {
		t.Fatal(err)
	}
	if err := f.l.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(away, lib); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	f.events()
}

// With the model's own file gone, a link stopped half way takes its name, of
// the kept model's bytes wherever that model is now: looked for only where
// it was journalled, a kept model moved since left the link's file for good.
func TestALinkStoppedTakesItsModelsNameThoughTheKeptModelMoved(t *testing.T) {
	for _, movedKeeper := range []bool{false, true} {
		name := "keeper-stays"
		if movedKeeper {
			name = "keeper-moved"
		}
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			got := f.leftovers()
			copyID, keeperID, sha := f.twins(t, loraBytes(5, 300<<10))
			crashAt(t, f, stepLinkMade, func() { f.l.Link(t.Context(), copyID, keeperID, sha, nil) })
			waited(t, f)
			roots, _ := f.l.Roots(t.Context())
			if movedKeeper {
				job, err := f.l.Move(t.Context(), ids(keeperID), to(roots[0], "d"))
				if err != nil {
					t.Fatal(err)
				}
				if got := f.waitMove(t, job); !strings.HasPrefix(got.text, "Moved 1 model") {
					t.Fatalf("move: %q", got.text)
				}
			}
			// the model's file goes outside the app
			if err := os.Remove(filepath.Join(f.dir, "models", "b", "m.safetensors")); err != nil {
				t.Fatal(err)
			}
			if err := f.l.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			var rows int
			f.db.Read().QueryRow(`SELECT count(*) FROM links`).Scan(&rows)
			if err := f.l.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			f.scan(t)
			_, left := got.last(t)
			var state string
			f.db.Read().QueryRow(`SELECT state FROM models WHERE id = ?`, copyID).Scan(&state)
			tmp := filepath.Join(f.dir, "models", "b", "m.safetensors"+linkingSuffix)
			if _, err := os.Lstat(tmp); err == nil {
				t.Errorf("%s is left for good (leftovers listed: %q)", tmp, left)
			}
			if state != "present" || rows != 0 {
				t.Errorf("the model is %s with %d journal rows; want it present again, as a link of the kept file", state, rows)
			}
		})
	}
}

// A separate's copy of a model deleted since goes: its row went, and the
// copy, a whole model's size, stayed with nothing to name it.
func TestASeparateThatWaitedLeavesNoCopyOfAModelDeletedSince(t *testing.T) {
	for _, step := range []string{stepSeparateCopying, stepSeparateCopied} {
		t.Run(step, func(t *testing.T) {
			if step == stepSeparateCopying && runtime.GOOS == "windows" {
				// crashAt stops the copy by a panic, with its files still
				// open: Windows won't rename their folder away after.
				t.Skip("a copy stopped by a panic keeps its files open, which Windows holds in place")
			}
			f := newFixture(t)
			f.bin() // the delete below goes to the fixture's bin, not this machine's
			got := f.leftovers()
			copyID, keeperID, sha := f.twins(t, loraBytes(5, 300<<10))
			if why, err := f.l.Link(t.Context(), copyID, keeperID, sha, nil); why != "" || err != nil {
				t.Fatalf("not linked first: %q, %v", why, err)
			}
			crashAt(t, f, step, func() { f.l.Separate(t.Context(), copyID, nil) })
			waited(t, f)
			f.deleted(t, ids(copyID), true)
			if err := f.l.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			var rows int
			f.db.Read().QueryRow(`SELECT count(*) FROM links`).Scan(&rows)
			if err := f.l.Recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			f.scan(t)
			_, left := got.last(t)
			tmp := filepath.Join(f.dir, "models", "b", "m.safetensors"+separatingSuffix)
			fi, err := os.Lstat(tmp)
			if err == nil {
				t.Errorf("%s (%d bytes) is left for good, journal rows %d, leftovers %q", tmp, fi.Size(), rows, left)
			}
		})
	}
}

// So does a link's other name of two models both deleted since: it was the
// last name of bytes the person had deleted.
func TestALinkThatWaitedLeavesNoNameOfModelsDeletedSince(t *testing.T) {
	f := newFixture(t)
	f.bin() // the delete below goes to the fixture's bin, not this machine's
	got := f.leftovers()
	copyID, keeperID, sha := f.twins(t, loraBytes(5, 300<<10))
	crashAt(t, f, stepLinkMade, func() { f.l.Link(t.Context(), copyID, keeperID, sha, nil) })
	waited(t, f)
	f.deleted(t, ids(copyID, keeperID), true)
	if err := f.l.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	var rows int
	f.db.Read().QueryRow(`SELECT count(*) FROM links`).Scan(&rows)
	f.scan(t)
	_, left := got.last(t)
	tmp := filepath.Join(f.dir, "models", "b", "m.safetensors"+linkingSuffix)
	if fi, err := os.Lstat(tmp); err == nil {
		t.Errorf("%s (%d bytes) is left for good, journal rows %d, leftovers %q", tmp, fi.Size(), rows, left)
	}
}

// A temporary file that has to stay is said in Activity as its row goes: the
// kept model's file went outside the app, and the link's file may be the
// last of its bytes. Nothing else names it again.
func TestASwapsFileThatStaysIsSaid(t *testing.T) {
	f := newFixture(t)
	copyID, keeperID, sha := f.twins(t, loraBytes(5, 300<<10))
	crashAt(t, f, stepLinkMade, func() { f.l.Link(t.Context(), copyID, keeperID, sha, nil) })
	if err := os.Remove(filepath.Join(f.dir, "models", "a", "m.safetensors")); err != nil {
		t.Fatal(err)
	}
	if err := f.l.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(f.dir, "models", "b", "m.safetensors"+linkingSuffix)
	if _, err := os.Lstat(tmp); err != nil {
		t.Fatalf("the last name of the kept file's bytes went: %v", err)
	}
	list, err := f.jobs.Activity(t.Context(), 0, 10)
	if err != nil || len(list) != 1 || list[0].Kind != "models.left" || !strings.Contains(list[0].Text, tmp) {
		t.Fatalf("activity %+v, %v; want the file that stays said", list, err)
	}
}

// And of a swap that is off: its link's file stays, and is said, while a
// model is still listed where the kept file was and that file is gone (taken
// outside the app). It may be the last name of that model's bytes.
func TestALinkThatWaitedKeepsTheLastNameOfAModelStillListed(t *testing.T) {
	f := newFixture(t)
	f.bin() // the delete below goes to the fixture's bin, not this machine's
	copyID, keeperID, sha := f.twins(t, loraBytes(5, 300<<10))
	crashAt(t, f, stepLinkMade, func() { f.l.Link(t.Context(), copyID, keeperID, sha, nil) })
	waited(t, f)
	f.deleted(t, ids(copyID), true)
	if err := os.Remove(filepath.Join(f.dir, "models", "a", "m.safetensors")); err != nil {
		t.Fatal(err)
	}
	before, _ := f.jobs.Activity(t.Context(), 0, 50)
	if err := f.l.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(f.dir, "models", "b", "m.safetensors"+linkingSuffix)
	if _, err := os.Lstat(tmp); err != nil {
		t.Fatalf("the last name of the kept model's bytes went: %v", err)
	}
	list, err := f.jobs.Activity(t.Context(), 0, 50)
	if err != nil || len(list) != len(before)+1 || list[0].Kind != "models.left" || !strings.Contains(list[0].Text, tmp) {
		t.Fatalf("activity %+v, %v; want the file that stays said", list, err)
	}
	var rows int
	f.db.Read().QueryRow(`SELECT count(*) FROM links`).Scan(&rows)
	if rows != 0 {
		t.Errorf("%d journal rows left", rows)
	}
}

// A separate's copy that stays is never said to be deleted: with both names
// of the file gone outside the app, it is the only copy of a model the
// library still lists.
func TestASeparatesCopyThatStaysIsNotSaidToBeDeleted(t *testing.T) {
	f := newFixture(t)
	copyID, keeperID, sha := f.twins(t, loraBytes(5, 300<<10))
	if why, err := f.l.Link(t.Context(), copyID, keeperID, sha, nil); why != "" || err != nil {
		t.Fatalf("not linked first: %q, %v", why, err)
	}
	crashAt(t, f, stepSeparateCopied, func() { f.l.Separate(t.Context(), copyID, nil) })
	for _, name := range []string{"a", "b"} {
		if err := os.Remove(filepath.Join(f.dir, "models", name, "m.safetensors")); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.l.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(f.dir, "models", "b", "m.safetensors"+separatingSuffix)
	if _, err := os.Lstat(tmp); err != nil {
		t.Fatalf("the only copy went: %v", err)
	}
	list, err := f.jobs.Activity(t.Context(), 0, 10)
	if err != nil || len(list) != 1 || list[0].Kind != "models.left" || !strings.Contains(list[0].Text, tmp) ||
		!strings.Contains(list[0].Text, "rename it to use it") || strings.Contains(list[0].Text, "delete the copy") {
		t.Fatalf("activity %+v, %v; want the copy said, to check and use or delete", list, err)
	}
}

// In a library copied since its scan, the rows' file keys are of the files it
// was copied from: a link writes the kept model's key with the linked one's,
// so the two read as one file, not as two copies still.
func TestALinkInACopiedLibraryIsKnownAsOne(t *testing.T) {
	f := newFixture(t)
	copyID, keeperID, sha := f.twins(t, loraBytes(5, 300<<10))
	f.copied(t, "models/a/m.safetensors")
	f.copied(t, "models/b/m.safetensors")
	if why, err := f.l.Link(t.Context(), copyID, keeperID, sha, nil); why != "" || err != nil {
		t.Fatalf("not linked: %q, %v", why, err)
	}
	key := f.keyOnDisk(t, "models/a/m.safetensors")
	if a, b := f.byRel(t, "a/m.safetensors").Key, f.byRel(t, "b/m.safetensors").Key; a != key || b != key {
		t.Fatalf("the kept model's key is %s and the linked one's %s, want %s", a, b, key)
	}
}

// A scan finds which file a model with a twin is when only that changed: a
// library copied, a hard link another tool made (or parted), a row whose key
// a file of its own was given since. What else the rows hold stays.
func TestAScanFindsWhichFileATwinIsNow(t *testing.T) {
	f := newFixture(t)
	_, _, sha := f.twins(t, loraBytes(5, 300<<10))
	f.file(t, "models/c/other.safetensors", loraBytes(9, 200<<10))
	f.scan(t)
	check := func(what string) {
		t.Helper()
		f.scan(t)
		for _, rel := range []string{"a/m.safetensors", "b/m.safetensors", "c/other.safetensors"} {
			if r, want := f.byRel(t, rel), f.keyOnDisk(t, "models/"+rel); r.Key != want || r.State != "present" {
				t.Fatalf("%s: %s is %s with the key %s, want %s", what, rel, r.State, r.Key, want)
			}
		}
		if r := f.byRel(t, "a/m.safetensors"); r.SHA256 != sha {
			t.Fatalf("%s: the SHA256 is %q, want %q", what, r.SHA256, sha)
		}
	}

	f.copied(t, "models/a/m.safetensors")
	f.copied(t, "models/b/m.safetensors")
	check("copied")

	a, b := filepath.Join(f.dir, "models", "a", "m.safetensors"), filepath.Join(f.dir, "models", "b", "m.safetensors")
	fi, err := os.Stat(b)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.Chtimes(a, fi.ModTime(), fi.ModTime()), os.Remove(b), os.Link(a, b)); err != nil {
		t.Fatal(err)
	}
	f.scan(t) // a's time changed: read again
	if _, err := f.l.HashModel(t.Context(), f.byRel(t, "a/m.safetensors").ID, nil); err != nil {
		t.Fatal(err)
	}
	check("linked by another tool")
	f.copied(t, "models/b/m.safetensors")
	check("parted by another tool")

	if err := f.db.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE models SET file_key = ? WHERE rel_path = 'c/other.safetensors'`, f.keyOnDisk(t, "models/a/m.safetensors"))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	check("another file's key")
}

// The twin may be a file this very scan finds: a hard link another tool made
// to a model that had none, in a copied library.
func TestAScanFindsWhichFileANewLinksTwinIs(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	p := f.file(t, "models/a/m.safetensors", loraBytes(5, 300<<10))
	f.scan(t)
	f.copied(t, "models/a/m.safetensors")
	link := filepath.Join(f.dir, "models", "a", "n.safetensors")
	if err := os.Link(p, link); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	key := f.keyOnDisk(t, "models/a/m.safetensors")
	if m, n := f.byRel(t, "a/m.safetensors").Key, f.byRel(t, "a/n.safetensors").Key; m != key || n != key {
		t.Fatalf("the keys are %s and %s, want %s", m, n, key)
	}
}

// A file key a scan read is not written over one written meanwhile, as by a
// link made or a move to another drive.
func TestAScansFileKeyIsNotWrittenOverANewerOne(t *testing.T) {
	f := newFixture(t)
	copyID, _, _ := f.twins(t, loraBytes(5, 300<<10))
	m, err := f.l.knownModel(t.Context(), copyID)
	if err != nil {
		t.Fatal(err)
	}
	newer := *m
	newer.fileKey = "read before the row changed"
	wr := f.l.newWriter()
	wr.add(write{m: &newer, key: "ffff-1"})
	wr.flush()
	if r := f.byRel(t, "b/m.safetensors"); wr.err != nil || r.Key != m.fileKey {
		t.Fatalf("the key is %s, want %s: %v", r.Key, m.fileKey, wr.err)
	}
}
