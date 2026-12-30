package queue

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/settings"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/store"
	"github.com/doatech/modelgrimoire/internal/transfer"
)

// call is one transfer the fake ran: the test answers it.
type call struct {
	spec   transfer.Spec
	opts   transfer.Options
	ctx    context.Context
	answer chan error
}

// fixture is a queue over a real database and a library folder, with fake
// probes and transfers the test drives.
type fixture struct {
	q        *Queue
	db       *store.Store
	root     library.Root
	calls    chan *call
	mu       sync.Mutex
	set      settings.Settings
	probe    func(Download) (Probe, error)
	free     int64
	finished []Download
	stop     func()
	hold     bool   // probes wait until their download is stopped
	slowStop string // the file whose transfer takes a second to stop: its last checkpoint
	lateStop string // the file whose transfer, stopped, places it anyway: the stop came as it renamed it
	metered  bool   // what Windows would say of the network
	reads    int    // how often the queue has read the settings
	atRead   func() // run once, at the queue's next read of the settings
}

type fakeResolver struct{ f *fixture }

func (r fakeResolver) Probe(ctx context.Context, d Download) (Probe, error) {
	r.f.mu.Lock()
	p, hold := r.f.probe, r.f.hold
	r.f.mu.Unlock()
	if hold {
		<-ctx.Done()
		return Probe{}, context.Cause(ctx)
	}
	return p(d)
}

func (fakeResolver) Source(Download) transfer.Source { return nil }

func (fakeResolver) Resolve(context.Context, string) (source.Resolved, error) {
	return source.Resolved{}, apperr.New(source.CodeBadLink, "The fake resolves nothing.")
}

func (fakeResolver) Head(context.Context, string, source.File, int64) ([]byte, error) {
	return nil, apperr.New(apperr.ServiceError, "The fake has no files.")
}

// start makes the fixture and runs the queue until the test ends. Call it
// inside a synctest bubble.
func start(t *testing.T, change ...func(*settings.Settings)) *fixture {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "grimoire.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	hub := events.New("run")
	lib := library.New(db, hub, log, library.Options{})
	root, err := lib.AddRoot(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{db: db, root: root, calls: make(chan *call, 10), set: settings.Defaults(), free: 1 << 40,
		probe: func(Download) (Probe, error) {
			return Probe{Size: 100, ETag: `"e"`, Ranges: true, Host: "cdn.test"}, nil
		}}
	for _, c := range change {
		c(&f.set)
	}
	f.q = New(db, hub, Options{
		Settings: func() settings.Settings {
			f.mu.Lock()
			f.reads++
			set, at := f.set.Clone(), f.atRead
			f.atRead = nil
			f.mu.Unlock()
			if at != nil {
				at()
			}
			return set
		},
		Resolver: fakeResolver{f}, Library: lib, Log: log,
		Run: func(ctx context.Context, spec transfer.Spec, o transfer.Options) (transfer.Result, error) {
			c := &call{spec: spec, opts: o, ctx: ctx, answer: make(chan error, 1)}
			f.calls <- c
			select {
			case err := <-c.answer:
				if err != nil {
					return transfer.Result{}, err
				}
				os.WriteFile(spec.Path, make([]byte, max(spec.Size, 0)), 0o644)
				return transfer.Result{Path: spec.Path, Size: max(spec.Size, 0), SHA256: "abc"}, nil
			case <-ctx.Done():
				f.mu.Lock()
				slow := f.slowStop != "" && filepath.Base(spec.Path) == f.slowStop
				late := f.lateStop != "" && filepath.Base(spec.Path) == f.lateStop
				f.mu.Unlock()
				if late {
					os.WriteFile(spec.Path, make([]byte, max(spec.Size, 0)), 0o644)
					return transfer.Result{Path: spec.Path, Size: max(spec.Size, 0), SHA256: "abc"}, nil
				}
				if slow {
					time.Sleep(time.Second)
				}
				return transfer.Result{}, context.Cause(ctx)
			}
		},
		FreeSpace: func(string) (int64, error) { f.mu.Lock(); defer f.mu.Unlock(); return f.free, nil },
		DriveKind: func(string) string { return "ssd" },
		Finished:  func(d Download) { f.mu.Lock(); f.finished = append(f.finished, d); f.mu.Unlock() },
		Metered:   func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.metered },
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		f.q.Run(ctx)
		close(done)
	}()
	var once sync.Once
	f.stop = func() { once.Do(func() { cancel(); <-done }) }
	t.Cleanup(func() {
		f.stop()
		db.Close()
	})
	return f
}

func (f *fixture) settings(change func(*settings.Settings)) {
	f.mu.Lock()
	change(&f.set)
	f.mu.Unlock()
	f.q.Kick()
}

func (f *fixture) add(t *testing.T, name string) Download {
	t.Helper()
	d, err := f.q.Add(t.Context(), NewDownload{Identity: `{"url":"https://cdn.test/` + name + `"}`, Source: "direct",
		URL: "https://cdn.test/" + name, Title: name, File: name, Dest: &Folder{Root: f.root.ID, Path: "loras"}, Size: 100})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// next is the next transfer started.
func (f *fixture) next(t *testing.T) *call {
	t.Helper()
	synctest.Wait()
	select {
	case c := <-f.calls:
		return c
	default:
		t.Fatal("no transfer started")
		return nil
	}
}

func (f *fixture) none(t *testing.T) {
	t.Helper()
	synctest.Wait()
	select {
	case c := <-f.calls:
		t.Fatalf("a transfer started: %s", c.spec.Path)
	default:
	}
}

func (f *fixture) state(t *testing.T, id int64) Download {
	t.Helper()
	synctest.Wait()
	d, err := f.q.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// leavePartial writes beside path what a stopped transfer of the download
// named by identity leaves: its bytes, and the resume file that names it and
// says 60 of its 100 bytes are there.
func leavePartial(t *testing.T, path, identity string) {
	t.Helper()
	leaveResume(t, path, identity, `[[0,60,true],[60,100,false]]`)
}

// leaveResume is leavePartial with the resume file's spans as given.
func leaveResume(t *testing.T, path, identity, spans string) {
	t.Helper()
	sum := sha256.Sum256([]byte(identity))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	for p, b := range map[string]string{
		transfer.PartPath(path):   "part of " + identity,
		transfer.ResumePath(path): `{"format":2,"identity":"` + hex.EncodeToString(sum[:]) + `","size":100,"spans":` + spans + `}`,
	} {
		if err := os.WriteFile(p, []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestADownloadRunsToDone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		d := f.add(t, "moon.safetensors")
		c := f.next(t)
		want := filepath.Join(f.root.Path, "loras", "moon.safetensors")
		if c.spec.Path != want || c.spec.Size != 100 || c.spec.ETag != `"e"` || c.spec.Connections != 16 || !c.spec.CheckHash {
			t.Fatalf("spec %+v", c.spec)
		}
		if got := f.state(t, d.ID); got.State != Downloading || got.Started == nil || got.Host != "cdn.test" {
			t.Fatalf("while fetching: %+v", got)
		}
		c.answer <- nil
		got := f.state(t, d.ID)
		if got.State != Done || got.DoneBytes != 100 || got.Finished == nil || got.SHA256 != "abc" {
			t.Fatalf("done: %+v", got)
		}
		if len(f.finished) != 1 {
			t.Fatal("Finished wasn't told")
		}
		if got.Checked {
			t.Error("no hash was given, yet it says one was compared")
		}
	})
}

// A done download says whether its SHA256 was compared with the one its
// service gave, as Finished today and the notification say (#190).
func TestADownloadSaysWhetherItsHashWasCompared(t *testing.T) {
	for _, check := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			f := start(t, func(s *settings.Settings) { s.Downloads.CheckHashes = check })
			f.probe = func(Download) (Probe, error) {
				return Probe{Size: 100, ETag: `"e"`, Ranges: true, Host: "cdn.test", SHA256: "abc"}, nil
			}
			d := f.add(t, "moon.safetensors")
			f.next(t).answer <- nil
			if got := f.state(t, d.ID); got.State != Done || got.Checked != check {
				t.Fatalf("with checkHashes %v: %+v", check, got)
			}
		})
	}
}

// A download's lines in the log name it, its title and the host its bytes
// come from, so Downloads' Log can show them (docs/design.md, "Downloads").
func TestADownloadsLogLinesNameIt(t *testing.T) {
	var buf bytes.Buffer
	q := &Queue{log: slog.New(slog.NewJSONHandler(&buf, nil))}
	d := Download{ID: 7, Title: "Moonlit Ink", Host: "civitai.com"}
	q.logOf(d, "cdn.test").Info("retrying a chunk")
	q.logOf(d, "").Info("download done")
	type line struct {
		Msg, Title, Host string
		ID               int64
	}
	dec := json.NewDecoder(&buf)
	for _, want := range []line{{"retrying a chunk", "Moonlit Ink", "cdn.test", 7}, {"download done", "Moonlit Ink", "civitai.com", 7}} {
		var got line
		if err := dec.Decode(&got); err != nil || got != want {
			t.Errorf("the log has %+v (%v), want %+v", got, err, want)
		}
	}
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		f.add(t, "moon.safetensors")
		c := f.next(t)
		if c.opts.Log == nil || c.opts.Log == f.q.log {
			t.Error("the transfer's log doesn't name its download")
		}
		c.answer <- nil
	})
}

func TestFilesAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		a, _, _ := f.add(t, "a.bin"), f.add(t, "b.bin"), f.add(t, "c.bin")
		first, second := f.next(t), f.next(t)
		if filepath.Base(first.spec.Path) != "a.bin" { // both start at once, in either order
			first, second = second, first
		}
		f.none(t)
		first.answer <- nil
		third := f.next(t)
		if third.spec.Path == second.spec.Path {
			t.Fatal("the same download started twice")
		}
		if f.state(t, a.ID).State != Done {
			t.Fatal("the first isn't done")
		}
		// Fewer at once: the last in line goes back to the queue.
		f.settings(func(s *settings.Settings) { s.Downloads.FilesAtOnce = 1 })
		synctest.Wait()
		if !errors.Is(context.Cause(third.ctx), errFewer) && !errors.Is(context.Cause(second.ctx), errFewer) {
			t.Fatal("neither stopped when files at once went down")
		}
	})
}

func TestPauseResumeAndCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		d := f.add(t, "p.bin")
		c := f.next(t)
		got, err := f.q.Pause(t.Context(), d.ID)
		if err != nil || got.State != Paused || !errors.Is(context.Cause(c.ctx), errPaused) {
			t.Fatalf("Pause = %+v, %v", got, err)
		}
		f.none(t)
		if _, err := f.q.Resume(t.Context(), d.ID); err != nil {
			t.Fatal(err)
		}
		c = f.next(t)
		// The partial file goes when the person doesn't keep it.
		leavePartial(t, c.spec.Path, c.spec.Identity)
		got, err = f.q.Cancel(t.Context(), d.ID, DeletePartial)
		if err != nil || got.State != Cancelled || got.Removed == nil {
			t.Fatalf("Cancel = %+v, %v", got, err)
		}
		for _, p := range []string{transfer.PartPath(c.spec.Path), transfer.ResumePath(c.spec.Path)} {
			if _, err := os.Stat(p); !os.IsNotExist(err) {
				t.Fatalf("%s was kept", filepath.Base(p))
			}
		}
		if _, err := f.q.Resume(t.Context(), d.ID); !apperr.Is(err, CodeWrongState) {
			t.Fatalf("Resume after cancel: %v", err)
		}
		list, _ := f.q.ListQueue(t.Context(), true, "", 0, 10)
		if list.Total != 1 || list.Items[0].ID != d.ID {
			t.Fatalf("history %+v", list)
		}
	})
}

// Cancel removes a partial file only when its resume file says it is this
// download's: one beside its name that another download left, kept at its
// own Cancel, is not this one's to delete (docs/spec.md, § 4 "The queue").
func TestCancelLeavesAPartialFileThatIsNotItsOwn(t *testing.T) {
	for _, tc := range []struct {
		name  string
		leave func(t *testing.T, path string) []string // what is beside the name, as paths
	}{
		{"another download's partial and resume file", func(t *testing.T, path string) []string {
			leavePartial(t, path, `{"url":"https://cdn.test/another/moon.safetensors"}`)
			return []string{transfer.PartPath(path), transfer.ResumePath(path)}
		}},
		{"a partial file with no resume file", func(t *testing.T, path string) []string {
			os.MkdirAll(filepath.Dir(path), 0o755)
			os.WriteFile(transfer.PartPath(path), []byte("whose?"), 0o644)
			return []string{transfer.PartPath(path)}
		}},
		{"a resume file that names no download", func(t *testing.T, path string) []string {
			os.MkdirAll(filepath.Dir(path), 0o755)
			os.WriteFile(transfer.PartPath(path), []byte("whose?"), 0o644)
			os.WriteFile(transfer.ResumePath(path), []byte("{}"), 0o644)
			return []string{transfer.PartPath(path), transfer.ResumePath(path)}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := start(t, func(s *settings.Settings) { s.Downloads.StartAtOnce = false })
				d := f.add(t, "moon.safetensors") // never started: it has written nothing
				there := tc.leave(t, filepath.Join(f.root.Path, "loras", d.File))
				if got, err := f.q.Cancel(t.Context(), d.ID, DeletePartial); err != nil || got.State != Cancelled {
					t.Fatalf("Cancel = %+v, %v", got, err)
				}
				for _, p := range there {
					if _, err := os.Stat(p); err != nil {
						t.Errorf("%s isn't this download's, and is gone: %v", filepath.Base(p), err)
					}
				}
			})
		})
	}
}

// A partial file that Cancel can't remove (open in another app, on Windows)
// keeps the resume file that says whose it is.
func TestACancelThatCannotRemoveThePartialFileKeepsItsResumeFile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const own = `{"url":"https://cdn.test/moon.safetensors"}`
		f := start(t, func(s *settings.Settings) { s.Downloads.StartAtOnce = false })
		d := f.add(t, "moon.safetensors")
		path := filepath.Join(f.root.Path, "loras", d.File)
		leavePartial(t, path, own)
		// A folder with a file in it stands in for one that can't be removed.
		os.Remove(transfer.PartPath(path))
		if err := os.MkdirAll(filepath.Join(transfer.PartPath(path), "held"), 0o755); err != nil {
			t.Fatal(err)
		}
		if got, err := f.q.Cancel(t.Context(), d.ID, DeletePartial); err != nil || got.State != Cancelled {
			t.Fatalf("Cancel = %+v, %v", got, err)
		}
		if !transfer.Resumes(path, own) {
			t.Error("the partial file stayed, and nothing says whose it is")
		}
	})
}

// A Cancel whose person wasn't asked about the partial file (the page asks
// only when it shows bytes downloaded) removes it only when it holds none of
// the file. One that holds some stays: kept at an earlier Cancel and taken
// up by the same link added again, it was never this Cancel's to decide
// (docs/spec.md, § 4 "The queue").
func TestACancelThatDidNotAskKeepsAPartialFileWithBytes(t *testing.T) {
	const own = `{"url":"https://cdn.test/moon.safetensors"}`
	for _, tc := range []struct {
		name    string
		leave   func(t *testing.T, path string)
		partial Partial
		stays   bool
	}{
		{"not asked, bytes kept at an earlier cancel", func(t *testing.T, path string) { leavePartial(t, path, own) }, UnaskedPartial, true},
		{"not asked, none of the file in it", func(t *testing.T, path string) { leaveResume(t, path, own, `[[0,100,false]]`) }, UnaskedPartial, false},
		{"asked, and deleted", func(t *testing.T, path string) { leavePartial(t, path, own) }, DeletePartial, false},
		{"asked, and kept", func(t *testing.T, path string) { leavePartial(t, path, own) }, KeepPartial, true},
		{"asked, and kept with none of the file in it", func(t *testing.T, path string) { leaveResume(t, path, own, `[[0,100,false]]`) }, KeepPartial, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := start(t, func(s *settings.Settings) { s.Downloads.StartAtOnce = false })
				path := filepath.Join(f.root.Path, "loras", "moon.safetensors")
				tc.leave(t, path)
				// The same link again: it takes up the partial file, and has
				// not started, so its row says nothing is downloaded.
				d := f.add(t, "moon.safetensors")
				if d.File != "moon.safetensors" || d.DoneBytes != 0 {
					t.Fatalf("added: %+v", d)
				}
				if got, err := f.q.Cancel(t.Context(), d.ID, tc.partial); err != nil || got.State != Cancelled {
					t.Fatalf("Cancel = %+v, %v", got, err)
				}
				for _, p := range []string{transfer.PartPath(path), transfer.ResumePath(path)} {
					if _, err := os.Stat(p); tc.stays != (err == nil) {
						t.Errorf("%s: %v, want it to stay: %v", filepath.Base(p), err, tc.stays)
					}
				}
			})
		})
	}
}

func TestFailuresTryAgainAfter30sTwoAndTenMinutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		d := f.add(t, "flaky.bin")
		failing := apperr.New(transfer.CodeKeptFailing, "The server kept failing.")
		began := time.Now()
		for i, wait := range retryAfter {
			f.next(t).answer <- failing
			got := f.state(t, d.ID)
			if got.State != Failed || got.RetryAt == nil || got.Attempts != i+1 || got.Error.Code != transfer.CodeKeptFailing {
				t.Fatalf("failure %d: %+v", i+1, got)
			}
			if time.Until(*got.RetryAt) != wait {
				t.Fatalf("failure %d tries again in %v, want %v", i+1, time.Until(*got.RetryAt), wait)
			}
			time.Sleep(wait)
		}
		f.next(t).answer <- failing
		got := f.state(t, d.ID)
		if got.State != Failed || got.RetryAt != nil || len(f.finished) != 1 {
			t.Fatalf("after three tries: %+v", got)
		}
		if spent := time.Since(began); spent < 12*time.Minute+30*time.Second {
			t.Fatalf("tried again too soon: %v", spent)
		}
		// Retry by hand starts over.
		got, err := f.q.Retry(t.Context(), d.ID)
		if err != nil || got.Attempts != 0 || got.State != Queued {
			t.Fatalf("Retry = %+v, %v", got, err)
		}
		f.next(t).answer <- nil
	})
}

func TestAFailureThatCantSucceedWaitsForThePerson(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		d := f.add(t, "bad.bin")
		f.next(t).answer <- apperr.New(transfer.CodeHashMismatch, "The SHA256 doesn't match.")
		got := f.state(t, d.ID)
		if got.State != Failed || got.RetryAt != nil || len(f.finished) != 1 {
			t.Fatalf("%+v", got)
		}
		time.Sleep(time.Hour)
		f.none(t)
	})
}

func TestWaitingForTheNetwork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		gone := apperr.New(apperr.Unreachable, "The server can't be reached.")
		var probes []time.Duration
		began := time.Now()
		f.mu.Lock()
		f.probe = func(Download) (Probe, error) {
			probes = append(probes, time.Since(began))
			if time.Since(began) > 50*time.Second {
				return Probe{Size: 100, Ranges: true}, nil
			}
			return Probe{}, gone
		}
		f.mu.Unlock()
		d := f.add(t, "net.bin")
		got := f.state(t, d.ID)
		if got.State != Waiting {
			t.Fatalf("with no network: %+v", got)
		}
		time.Sleep(70 * time.Second)
		c := f.next(t)
		c.answer <- nil
		if got := f.state(t, d.ID); got.State != Done {
			t.Fatalf("after the network came back: %+v", got)
		}
		// The first probe, then checks after 2, 5, 10 and 20 s, then 30 s.
		want := []time.Duration{0, 2, 7, 17, 37, 67}
		for i := range want {
			want[i] *= time.Second
		}
		if len(probes) < len(want) {
			t.Fatalf("probes at %v, want %v", probes, want)
		}
		for i, w := range want {
			if probes[i] != w {
				t.Fatalf("probes at %v, want %v", probes, want)
			}
		}
	})
}

// A wait for the network that ended is never put back by a check or a worker
// that read the download before it ended: the wait would be dated then, and
// the download's next try, 40 minutes on, would fail at its first failure
// for 30 minutes without a byte.
func TestAWaitThatEndedIsNotPutBack(t *testing.T) {
	gone := apperr.New(apperr.Unreachable, "gone")
	pause := func(t *testing.T, f *fixture, d Download) {
		if _, err := f.q.Pause(t.Context(), d.ID); err != nil {
			t.Fatal(err)
		}
	}
	resume := func(t *testing.T, f *fixture, d Download) {
		if err := f.q.ResumeAll(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	for name, tc := range map[string]struct {
		// between is what happens after the late reader read the download
		// and before it acts; back puts the download in line again.
		between, back func(*testing.T, *fixture, Download)
		late          func(*testing.T, *fixture, Download) func()
	}{
		// The scheduler's check read the rows, then the person paused.
		"a check, then a pause": {between: pause, back: resume, late: func(t *testing.T, f *fixture, d Download) func() {
			at := time.Now().Add(time.Minute) // when the row's check is due
			due, ended, _ := f.q.dueChecks(t.Context(), at)
			return func() { f.q.check(t.Context(), due, ended, at) }
		}},
		// The check read the rows, then the wait gave up and the download failed.
		"a check, then giving up": {
			between: func(t *testing.T, f *fixture, d Download) { f.q.fail(t.Context(), d, gaveUp(gone)) },
			back: func(t *testing.T, f *fixture, d Download) {
				if _, err := f.q.Retry(t.Context(), d.ID); err != nil {
					t.Fatal(err)
				}
			},
			late: func(t *testing.T, f *fixture, d Download) func() {
				at := time.Now().Add(time.Minute)
				due, ended, _ := f.q.dueChecks(t.Context(), at)
				return func() { f.q.check(t.Context(), due, ended, at) }
			}},
		// A worker's try failed as the person paused: it writes how it ended
		// after the pause has.
		"a worker, then a pause": {between: pause, back: resume, late: func(t *testing.T, f *fixture, d Download) func() {
			return func() { f.q.ended(t.Context(), d, gone, time.Time{}) }
		}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := start(t, func(s *settings.Settings) { s.Downloads.AutoRetry = false })
				f.mu.Lock()
				f.probe = func(Download) (Probe, error) { return Probe{}, gone }
				f.mu.Unlock()
				d := f.add(t, "net.bin")
				if got := f.state(t, d.ID); got.State != Waiting {
					t.Fatalf("with no network: %+v", got)
				}
				late := tc.late(t, f, d)
				tc.between(t, f, d)
				late()
				time.Sleep(40 * time.Minute)
				tc.back(t, f, d)
				if got := f.state(t, d.ID); got.State != Waiting {
					t.Fatalf("at its first failure, 40 minutes after its wait ended: %s %+v", got.State, got.Error)
				}
			})
		})
	}
}

// Nor by a check that comes by while the wait is giving up: fail ended the
// wait and then wrote the row, and a check between the two found the row
// still waiting with no wait, none ended since it looked, and made one.
func TestAWaitGivingUpIsNotPutBackByACheckMeanwhile(t *testing.T) {
	gone := apperr.New(apperr.Unreachable, "gone")
	synctest.Test(t, func(t *testing.T) {
		f := start(t, func(s *settings.Settings) { s.Downloads.AutoRetry = false })
		f.mu.Lock()
		f.probe = func(Download) (Probe, error) { return Probe{}, gone }
		f.mu.Unlock()
		d := f.add(t, "net.bin")
		if got := f.state(t, d.ID); got.State != Waiting {
			t.Fatalf("with no network: %+v", got)
		}
		synctest.Wait() // the scheduler is idle: the next read of the settings is fail's
		checked := false
		f.mu.Lock()
		f.atRead = func() {
			at := time.Now().Add(time.Minute) // when the row's check is due
			due, ended, _ := f.q.dueChecks(t.Context(), at)
			f.q.check(t.Context(), due, ended, at)
			checked = len(due) == 1
		}
		f.mu.Unlock()
		f.q.fail(t.Context(), d, gaveUp(gone))
		if !checked {
			t.Fatal("no check found the row due while it failed")
		}
		if got := f.state(t, d.ID); got.State != Failed {
			t.Fatalf("after giving up: %+v", got)
		}
		time.Sleep(40 * time.Minute)
		if _, err := f.q.Retry(t.Context(), d.ID); err != nil {
			t.Fatal(err)
		}
		if got := f.state(t, d.ID); got.State != Waiting {
			t.Fatalf("at its first failure, 40 minutes after its wait ended: %s %+v", got.State, got.Error)
		}
	})
}

func TestThirtyMinutesWithoutTheNetworkFail(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t, func(s *settings.Settings) { s.Downloads.AutoRetry = false })
		f.mu.Lock()
		f.probe = func(Download) (Probe, error) { return Probe{}, apperr.New(apperr.Unreachable, "gone") }
		f.mu.Unlock()
		d := f.add(t, "never.bin")
		time.Sleep(31 * time.Minute)
		if got := f.state(t, d.ID); got.State != Failed || got.Error.Code != apperr.Unreachable {
			t.Fatalf("after 31 minutes: %+v", got)
		}
	})
}

// A service whose API answers while its CDN can't be reached: each check
// finds the network back, and each try finds the file's host out of reach.
// The wait is dated from the last byte, so it still ends after 30 minutes,
// saying why, and the checks still space out. Bytes that come put it off.
func TestThirtyMinutesWithoutAByteFailWhenOnlyTheAPIAnswers(t *testing.T) {
	for _, tc := range []struct {
		name     string
		bytesFor time.Duration // a try reports bytes while the test is this far in
		fails    bool
	}{
		{"no byte ever", 0, true},
		{"bytes for the first 10 minutes", 10 * time.Minute, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := start(t, func(s *settings.Settings) { s.Downloads.AutoRetry = false })
				cdnGone := apperr.New(apperr.Unreachable, "The server can't be reached.")
				began := time.Now()
				d := f.add(t, "cdn.bin")
				tries := 0
				var done int64
				for time.Since(began) < 31*time.Minute {
					synctest.Wait()
					for more := true; more; {
						select {
						case c := <-f.calls:
							tries++
							if time.Since(began) < tc.bytesFor {
								c.opts.Progress(transfer.Progress{Done: done})
								time.Sleep(time.Second)
								done += 1 << 20
								c.opts.Progress(transfer.Progress{Done: done})
							}
							c.answer <- cdnGone
						default:
							more = false
						}
					}
					// Read every half minute: a failure stays, so none is missed.
					if since := time.Since(began); since < 29*time.Minute && since%(30*time.Second) == 0 {
						if got := f.state(t, d.ID); got.State == Failed {
							t.Fatalf("failed after %v: %+v", time.Since(began), got)
						}
					}
					time.Sleep(time.Second)
				}
				got := f.state(t, d.ID)
				if !tc.fails {
					if got.State == Failed {
						t.Fatalf("failed 21 minutes after its last byte: %+v", got)
					}
					return
				}
				if got.State != Failed || got.Error.Code != apperr.Unreachable || !strings.Contains(got.Error.Message, "30 minutes") {
					t.Fatalf("after 31 minutes: %+v", got)
				}
				// Checks after 2, 5, 10 and 20 s, then every 30 s: about 64
				// tries in 31 minutes, not one every 2 s.
				if tries > 70 {
					t.Fatalf("%d tries in 31 minutes", tries)
				}
			})
		})
	}
}

// A check that finds the host answering puts the download back in line; the
// time it then spends there, behind another, is no wait for the network.
func TestTimeInLineIsNoWaitForTheNetwork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t, func(s *settings.Settings) {
			s.Downloads.FilesAtOnce = 1
			s.Downloads.AutoRetry = false
		})
		gone := apperr.New(apperr.Unreachable, "The server can't be reached.")
		began := time.Now()
		f.mu.Lock()
		f.probe = func(d Download) (Probe, error) {
			if d.File == "a.bin" && time.Since(began) < time.Second {
				return Probe{}, gone
			}
			return Probe{Size: 100, Ranges: true}, nil
		}
		f.mu.Unlock()
		a := f.add(t, "a.bin")
		if got := f.state(t, a.ID); got.State != Waiting {
			t.Fatalf("a with no network: %+v", got)
		}
		f.add(t, "b.bin")
		b := f.next(t)
		time.Sleep(3 * time.Second) // the check after 2 s finds the host
		if got := f.state(t, a.ID); got.State != Queued {
			t.Fatalf("a after its check: %+v", got)
		}
		time.Sleep(40 * time.Minute)
		b.answer <- nil
		f.next(t).answer <- gone // a's file is out of reach, no byte came
		if got := f.state(t, a.ID); got.State != Waiting {
			t.Fatalf("a after 40 minutes in line: %+v", got)
		}
	})
}

func TestTheWindowAcrossMidnight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// The bubble's clock starts at midnight.
		f := start(t, func(s *settings.Settings) {
			s.Downloads.Timed = settings.Timed{Mode: "window", Start: "23:00", End: "01:00"}
		})
		f.add(t, "night.bin")
		c := f.next(t) // 00:00 is inside 23:00–01:00
		time.Sleep(time.Hour)
		synctest.Wait()
		if !errors.Is(context.Cause(c.ctx), errOutside) {
			t.Fatalf("at 01:00 the download goes on: %v", context.Cause(c.ctx))
		}
		f.none(t)
		time.Sleep(21*time.Hour + time.Minute) // 22:01
		f.none(t)
		time.Sleep(time.Hour) // 23:01
		f.next(t)
	})
}

// On a metered network the queue waits, saying so, the running download back
// in its place; with the setting off, or once the network isn't metered, it
// carries on (docs/spec.md, § 4 "Network").
func TestAMeteredNetworkHoldsTheQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		f.settings(func(s *settings.Settings) { s.Downloads.PauseMetered = true })
		d := f.add(t, "big.bin")
		c := f.next(t)
		f.mu.Lock()
		f.metered = true
		f.mu.Unlock()
		f.q.Kick()
		synctest.Wait()
		if !errors.Is(context.Cause(c.ctx), errMetered) {
			t.Fatalf("on a metered network the download goes on: %v", context.Cause(c.ctx))
		}
		if got := f.state(t, d.ID); got.State != Queued {
			t.Fatalf("held: %+v", got)
		}
		if l, err := f.q.ListQueue(t.Context(), false, "", 0, 10); err != nil || l.Held != HeldMetered {
			t.Fatalf("the list says %q, %v", l.Held, err)
		}
		f.none(t)
		f.settings(func(s *settings.Settings) { s.Downloads.PauseMetered = false })
		f.q.Kick()
		f.next(t)
		if f.q.Held() != "" {
			t.Fatalf("still held: %q", f.q.Held())
		}
	})
}

func TestInWindow(t *testing.T) {
	day := func(h, m int) time.Time { return time.Date(2026, 10, 28, h, m, 0, 0, time.UTC) }
	for _, tc := range []struct {
		start, end string
		now        time.Time
		in         bool
		edge       time.Time
	}{
		{"01:00", "07:00", day(0, 30), false, day(1, 0)},
		{"01:00", "07:00", day(3, 0), true, day(7, 0)},
		{"01:00", "07:00", day(8, 0), false, day(1, 0).AddDate(0, 0, 1)},
		{"23:00", "07:00", day(2, 0), true, day(7, 0)},
		{"23:00", "07:00", day(12, 0), false, day(23, 0)},
		{"23:00", "07:00", day(23, 30), true, day(7, 0).AddDate(0, 0, 1)},
	} {
		in, edge := inWindow(tc.start, tc.end, tc.now)
		if in != tc.in || !edge.Equal(tc.edge) {
			t.Errorf("%s–%s at %s: %v until %s, want %v until %s", tc.start, tc.end, tc.now.Format("15:04"), in, edge, tc.in, tc.edge)
		}
	}
}

func TestATimedLimitAppliesInItsWindow(t *testing.T) {
	s := settings.Defaults().Downloads
	s.SpeedLimit = 5e6
	s.Timed = settings.Timed{Mode: "limit", Start: "01:00", End: "07:00", Limit: 1e6}
	if limit, ok, _ := window(s, time.Date(2026, 1, 1, 3, 0, 0, 0, time.UTC)); limit != 1e6 || !ok {
		t.Fatalf("in the window: %d", limit)
	}
	if limit, ok, _ := window(s, time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)); limit != 5e6 || !ok {
		t.Fatalf("outside it: %d", limit)
	}
}

func TestNoRoomOnTheDrive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		f.mu.Lock()
		f.free = 64 << 20 // the file's 100 bytes plus 64 MiB don't fit
		f.mu.Unlock()
		d := f.add(t, "big.bin")
		got := f.state(t, d.ID)
		if got.State != Failed || got.Error.Code != transfer.CodeNoSpace || got.RetryAt != nil {
			t.Fatalf("%+v", got)
		}
		f.none(t)
	})
}

// The room a file needs is compared with what is free without adding up
// sizes from outside: near the top of int64 the sum would wrap, and a file
// no drive holds would be said to fit.
func TestTheRoomAFileNeedsNeverWraps(t *testing.T) {
	const gib = 1 << 30
	for _, tc := range []struct {
		name               string
		free, left, others int64
		fits               bool
	}{
		{"it fits", gib, 100 << 20, 0, true},
		{"exactly, with the spare 64 MiB", gib, gib - spareSpace - 5, 5, true},
		{"a byte short", gib, gib - spareSpace - 4, 5, false},
		{"less free than the spare", spareSpace - 1, 0, 0, false},
		{"a petabyte", gib, 1 << 50, 0, false},
		{"the largest size the sum can take", gib, math.MaxInt64 - spareSpace, 0, false},
		{"a byte more, where the sum wraps", gib, math.MaxInt64 - spareSpace + 1, 0, false},
		{"the largest number", gib, math.MaxInt64, 0, false},
		{"others that need the largest number", gib, 1, math.MaxInt64, false},
		{"both", gib, math.MaxInt64, math.MaxInt64, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := roomFor(func(string) (int64, error) { return tc.free, nil }, "x", tc.left, tc.others)
			if tc.fits != (err == nil) || err != nil && !apperr.Is(err, transfer.CodeNoSpace) {
				t.Fatalf("%d and %d more in %d free: %v", tc.left, tc.others, tc.free, err)
			}
			if err != nil && strings.Contains(apperr.From(err).Message, "-") {
				t.Errorf("it says a size below zero: %s", apperr.From(err).Message)
			}
		})
	}
}

// A file the server says is larger than any drive is refused when it
// starts, for good, before anything is worked out or made from its size
// (docs/spec.md, § 4 "One file").
func TestAFileNoDriveCouldHoldFailsForGood(t *testing.T) {
	for _, size := range []int64{transfer.MaxSize + 1, math.MaxInt64} {
		synctest.Test(t, func(t *testing.T) {
			f := start(t)
			f.probe = func(Download) (Probe, error) {
				return Probe{Size: size, ETag: `"e"`, Ranges: true, Host: "cdn.test"}, nil
			}
			d := f.add(t, "huge.bin")
			f.none(t)
			got := f.state(t, d.ID)
			if got.State != Failed || got.Error.Code != transfer.CodeTooLarge || got.RetryAt != nil {
				t.Fatalf("a file of %d bytes: %+v %+v", size, got, got.Error)
			}
			// Nor is it started again by the next start of the app.
			if err := f.q.recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			f.q.Kick()
			f.none(t)
			if got := f.state(t, d.ID); got.State != Failed {
				t.Fatalf("after a restart: %+v", got)
			}
		})
	}
}

// Two downloads to one drive with room for one: the second counts what the
// first still needs, and fails at once rather than partway through.
func TestTheDriveIsReservedForWhatOthersStillNeed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		f.mu.Lock()
		f.free = 64<<20 + 150 // one 100-byte file and the spare 64 MiB, not two
		f.mu.Unlock()
		a := f.add(t, "a.bin")
		first := f.next(t)
		b := f.add(t, "b.bin")
		got := f.state(t, b.ID)
		if got.State != Failed || got.Error.Code != transfer.CodeNoSpace || !strings.Contains(got.Error.Message, "other downloads") {
			t.Fatalf("the second download: %+v", got)
		}
		f.none(t)
		first.answer <- nil
		if got := f.state(t, a.ID); got.State != Done {
			t.Fatalf("the first download: %+v", got)
		}
		// With the first done, its bytes are on the drive's own count.
		if _, err := f.q.Retry(t.Context(), b.ID); err != nil {
			t.Fatal(err)
		}
		f.next(t).answer <- nil
		if got := f.state(t, b.ID); got.State != Done {
			t.Fatalf("the second, tried again: %+v", got)
		}
	})
}

// A paused download 900 bytes into 1000 needs only the 100 left, unless the
// file changed upstream: then its partial file is moved aside and the whole
// file must fit.
func TestTheRoomCountsOnlyAPartialFileThatCarriesOn(t *testing.T) {
	for _, tc := range []struct {
		name, sum string
		fits      bool
	}{
		{"the same hash", "old", true},
		{"a new hash", "new", false},
		{"the server stopped sending a hash", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := start(t)
				f.mu.Lock()
				f.probe = func(Download) (Probe, error) { return Probe{Size: 1000, Ranges: true, SHA256: "old"}, nil }
				f.mu.Unlock()
				d := f.add(t, "changed.bin")
				c := f.next(t)
				// What transfer would leave: 900 bytes kept, the resume file
				// saying so.
				sum := sha256.Sum256([]byte(c.spec.Identity))
				os.WriteFile(transfer.PartPath(c.spec.Path), make([]byte, 900), 0o644)
				os.WriteFile(transfer.ResumePath(c.spec.Path), []byte(`{"format":2,"identity":"`+hex.EncodeToString(sum[:])+
					`","size":1000,"etag":"","sha256":"old","spans":[[0,900,true],[900,1000,false]]}`), 0o644)
				c.opts.Progress(transfer.Progress{Done: 0, Size: 1000})
				c.opts.Progress(transfer.Progress{Done: 900, Size: 1000})
				if _, err := f.q.Pause(t.Context(), d.ID); err != nil {
					t.Fatal(err)
				}
				if got := f.state(t, d.ID); got.DoneBytes != 900 {
					t.Fatalf("paused: %+v", got)
				}
				f.mu.Lock()
				f.free = 64<<20 + 500 // the 100 bytes left, not the whole 1000
				f.probe = func(Download) (Probe, error) { return Probe{Size: 1000, Ranges: true, SHA256: tc.sum}, nil }
				f.mu.Unlock()
				if _, err := f.q.Resume(t.Context(), d.ID); err != nil {
					t.Fatal(err)
				}
				if tc.fits {
					f.next(t)
					return
				}
				got := f.state(t, d.ID)
				if got.State != Failed || got.Error.Code != transfer.CodeNoSpace {
					t.Fatalf("a changed file with room for what was left of the old one: %+v", got)
				}
				f.none(t)
			})
		})
	}
}

// A folder named in another case is the same folder on Windows: the names
// taken in it count.
func TestANameTakenCountsInAnyCaseOfItsFolder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t, func(s *settings.Settings) { s.Downloads.StartAtOnce = false })
		f.add(t, "model.safetensors") // into loras
		b, err := f.q.Add(t.Context(), NewDownload{Identity: `{"url":"https://x/y"}`, Source: "direct", URL: "https://x/y", File: "model.safetensors",
			Dest: &Folder{Root: f.root.ID, Path: "LoRAs"}, Size: 100})
		if err != nil || b.File != "model-2.safetensors" {
			t.Fatalf("%q, %v", b.File, err)
		}
	})
}

func TestNamesTakenGetTheNextFree(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t, func(s *settings.Settings) { s.Downloads.StartAtOnce = false })
		a := f.add(t, "model.safetensors")
		b, err := f.q.Add(t.Context(), NewDownload{Identity: `{"url":"https://x/y"}`, Source: "direct", URL: "https://x/y", File: "model.safetensors",
			Dest: &Folder{Root: f.root.ID, Path: "loras"}, Size: 100})
		if err != nil || a.File != "model.safetensors" || b.File != "model-2.safetensors" {
			t.Fatalf("%q and %q, %v", a.File, b.File, err)
		}
		if _, err := f.q.Add(t.Context(), NewDownload{Identity: `{"url":"https://x/y"}`, Source: "direct", URL: "https://x/y", File: "z", Size: 1}); !apperr.Is(err, CodeAlreadyQueued) {
			t.Fatalf("the same identity again: %v", err)
		}
		// A different file already in the folder: this one takes the next name.
		dir := filepath.Join(f.root.Path, "loras")
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, "model.safetensors"), []byte("someone else's"), 0o644)
		f.q.Resume(t.Context(), a.ID)
		c := f.next(t)
		if filepath.Base(c.spec.Path) != "model-3.safetensors" {
			t.Fatalf("it went to %s", c.spec.Path)
		}
		c.answer <- nil
		if b, _ := os.ReadFile(filepath.Join(dir, "model.safetensors")); string(b) != "someone else's" {
			t.Fatal("the other file was changed")
		}
	})
}

// A name with a partial or resume file beside it is taken, as a file of that
// name is, unless the resume file says it is this download's own: another
// download's, kept when it was cancelled, is never carried on, set aside or
// removed by a new one (docs/spec.md, § 3 "Placement").
func TestANameBesideAnotherDownloadsPartialFileIsTaken(t *testing.T) {
	const kept = `{"url":"https://cdn.test/kept/moon.safetensors"}`
	for _, tc := range []struct {
		name  string
		leave func(t *testing.T, path string)
		want  string
	}{
		{"another download's partial and resume file", func(t *testing.T, path string) { leavePartial(t, path, kept) }, "moon-2.safetensors"},
		{"a partial file with no resume file", func(t *testing.T, path string) {
			leavePartial(t, path, kept)
			os.Remove(transfer.ResumePath(path))
		}, "moon-2.safetensors"},
		{"a resume file with no partial file", func(t *testing.T, path string) {
			leavePartial(t, path, kept)
			os.Remove(transfer.PartPath(path))
		}, "moon-2.safetensors"},
		{"its own, kept when it was cancelled", func(t *testing.T, path string) {
			leavePartial(t, path, `{"url":"https://cdn.test/moon.safetensors"}`)
		}, "moon.safetensors"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := start(t)
				path := filepath.Join(f.root.Path, "loras", "moon.safetensors")
				tc.leave(t, path)
				before := map[string]string{}
				for _, p := range []string{transfer.PartPath(path), transfer.ResumePath(path)} {
					if b, err := os.ReadFile(p); err == nil {
						before[p] = string(b)
					}
				}
				d := f.add(t, "moon.safetensors")
				if d.File != tc.want {
					t.Errorf("added, it is named %q, want %q", d.File, tc.want)
				}
				c := f.next(t)
				if filepath.Base(c.spec.Path) != tc.want {
					t.Errorf("its transfer goes to %q, want %q", filepath.Base(c.spec.Path), tc.want)
				}
				// Cancelled without keeping its partial file, it leaves the other's.
				if _, err := f.q.Cancel(t.Context(), d.ID, DeletePartial); err != nil {
					t.Fatal(err)
				}
				for p, want := range before {
					if tc.want == "moon.safetensors" {
						continue // its own went with it
					}
					if b, err := os.ReadFile(p); err != nil || string(b) != want {
						t.Errorf("%s holds %q, %v", filepath.Base(p), b, err)
					}
				}
			})
		})
	}
}

// The next free name is found the same way when a download changes folder
// with no partial file of its own, and when a file took its name.
func TestAMoveOrARenameSkipsANameBesideAnotherDownloadsPartialFile(t *testing.T) {
	const kept = `{"url":"https://cdn.test/kept"}`
	synctest.Test(t, func(t *testing.T) {
		f := start(t, func(s *settings.Settings) { s.Downloads.StartAtOnce = false })
		moon := f.add(t, "moon.safetensors")
		dir := filepath.Join(f.root.Path, "loras", "Kept")
		leavePartial(t, filepath.Join(dir, "moon.safetensors"), kept)
		got, err := f.q.SetDest(t.Context(), moon.ID, Folder{Root: f.root.ID, Path: "loras/Kept"})
		if err != nil || got.File != "moon-2.safetensors" {
			t.Fatalf("moved beside another download's partial file: %q, %v", got.File, err)
		}
		// A different file has the name when it starts, and the next name
		// has a partial file beside it.
		sun := f.add(t, "sun.safetensors")
		dir = filepath.Join(f.root.Path, "loras")
		os.WriteFile(filepath.Join(dir, "sun.safetensors"), []byte("someone else's"), 0o644)
		leavePartial(t, filepath.Join(dir, "sun-2.safetensors"), kept)
		f.q.Resume(t.Context(), sun.ID)
		c := f.next(t)
		if filepath.Base(c.spec.Path) != "sun-3.safetensors" {
			t.Fatalf("it went to %s", c.spec.Path)
		}
		c.answer <- nil
	})
}

// A download looks again as it starts: another download's partial file
// beside its name, there unseen when the name was given (its drive away) or
// put there since, is never handed to its transfer, which would set it
// aside. It takes the next free name, as it does for a file of its name
// (docs/spec.md, § 3 "Placement"). A partial file with no resume file is no
// download's to carry on: the download keeps its name, and its transfer
// sets that file aside.
func TestADownloadStartsBesideNoOtherDownloadsPartialFile(t *testing.T) {
	const kept = `{"url":"https://cdn.test/kept/moon.safetensors"}`
	for _, tc := range []struct {
		name  string
		leave func(t *testing.T, path string)
		want  string
	}{
		{"another download's partial and resume file", func(t *testing.T, path string) { leavePartial(t, path, kept) }, "moon-2.safetensors"},
		{"a resume file with no partial file", func(t *testing.T, path string) {
			leavePartial(t, path, kept)
			os.Remove(transfer.PartPath(path))
		}, "moon-2.safetensors"},
		{"a resume file that can't be read", func(t *testing.T, path string) {
			leavePartial(t, path, kept)
			os.WriteFile(transfer.ResumePath(path), []byte("{"), 0o644)
		}, "moon-2.safetensors"},
		{"a partial file with no resume file, which no download carries on from", func(t *testing.T, path string) {
			leavePartial(t, path, kept)
			os.Remove(transfer.ResumePath(path))
		}, "moon.safetensors"},
		{"its own", func(t *testing.T, path string) {
			leavePartial(t, path, `{"url":"https://cdn.test/moon.safetensors"}`)
		}, "moon.safetensors"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := start(t, func(s *settings.Settings) { s.Downloads.StartAtOnce = false })
				d := f.add(t, "moon.safetensors") // named with nothing beside the name
				path := filepath.Join(f.root.Path, "loras", "moon.safetensors")
				tc.leave(t, path)
				before := map[string]string{}
				for _, p := range []string{transfer.PartPath(path), transfer.ResumePath(path)} {
					if b, err := os.ReadFile(p); err == nil {
						before[p] = string(b)
					}
				}
				if _, err := f.q.Resume(t.Context(), d.ID); err != nil {
					t.Fatal(err)
				}
				c := f.next(t)
				if filepath.Base(c.spec.Path) != tc.want {
					t.Errorf("its transfer goes to %q, want %q", filepath.Base(c.spec.Path), tc.want)
				}
				if got := f.state(t, d.ID); got.File != tc.want {
					t.Errorf("it is named %q, want %q", got.File, tc.want)
				}
				for p, want := range before {
					if b, err := os.ReadFile(p); err != nil || string(b) != want {
						t.Errorf("%s holds %q, %v", filepath.Base(p), b, err)
					}
				}
				c.answer <- nil
			})
		})
	}
}

// Named while its library folder's drive was away, when nothing there could
// be looked at, it looks once the drive is back.
func TestADownloadNamedWithItsDriveAwayLooksWhenItStarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		away := f.root.Path + "-unplugged"
		if err := os.Rename(f.root.Path, away); err != nil {
			t.Fatal(err)
		}
		// On the drive: another download's partial file, kept at its Cancel.
		leavePartial(t, filepath.Join(away, "loras", "moon.safetensors"), `{"url":"https://cdn.test/kept/moon.safetensors"}`)
		d := f.add(t, "moon.safetensors")
		f.none(t)
		if got := f.state(t, d.ID); got.State != Failed || got.File != "moon.safetensors" {
			t.Fatalf("with the drive away: %+v", got)
		}
		if err := os.Rename(away, f.root.Path); err != nil {
			t.Fatal(err)
		}
		time.Sleep(retryAfter[0])
		c := f.next(t)
		if filepath.Base(c.spec.Path) != "moon-2.safetensors" {
			t.Errorf("its transfer goes to %s, beside another download's partial file", c.spec.Path)
		}
		c.answer <- nil
	})
}

func TestTheSameFileAlreadyThereIsDone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t, func(s *settings.Settings) { s.Downloads.StartAtOnce = false })
		d := f.add(t, "here.bin")
		dir := filepath.Join(f.root.Path, "loras")
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, "here.bin"), make([]byte, 100), 0o644) // the size the server says, no hash known
		f.q.Resume(t.Context(), d.ID)
		f.none(t)
		if got := f.state(t, d.ID); got.State != Done {
			t.Fatalf("%+v", got)
		}
	})
}

// The app killed after a download's file was renamed into place and before
// its resume file was removed: started again, the download is done with the
// file it has, not fetched again into a second copy, and the resume file
// goes. A different file under the name is left to the transfer as before.
func TestADownloadKilledAsItsFileWasPlacedIsDone(t *testing.T) {
	body := []byte("moon")
	sum := sha256.Sum256(body)
	want := hex.EncodeToString(sum[:])
	for _, tc := range []struct {
		name   string
		ranges bool
		there  string
		done   bool
	}{
		{"a file that came whole", false, "moon", true},
		{"a file that came in chunks", true, "moon", true},
		{"another file under its name", true, "noon", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := start(t, func(s *settings.Settings) { s.Downloads.StartAtOnce = false })
				f.mu.Lock()
				f.probe = func(Download) (Probe, error) {
					return Probe{Size: 4, Ranges: tc.ranges, SHA256: want, Host: "cdn.test"}, nil
				}
				f.mu.Unlock()
				d := f.add(t, "moon.safetensors")
				path := filepath.Join(f.root.Path, "loras", "moon.safetensors")
				leaveResume(t, path, `{"url":"https://cdn.test/moon.safetensors"}`, `[[0,100,true]]`)
				if err := os.Rename(transfer.PartPath(path), path); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(tc.there), 0o644); err != nil {
					t.Fatal(err)
				}
				if _, err := f.q.Resume(t.Context(), d.ID); err != nil {
					t.Fatal(err)
				}
				if !tc.done {
					c := f.next(t)
					if filepath.Base(c.spec.Path) != "moon.safetensors" || !exists(transfer.ResumePath(path)) {
						t.Errorf("its transfer goes to %s, its resume file there: %v", c.spec.Path, exists(transfer.ResumePath(path)))
					}
					c.answer <- nil
					return
				}
				f.none(t)
				if got := f.state(t, d.ID); got.State != Done || got.File != "moon.safetensors" {
					t.Errorf("started again it is %s as %q, want done as it was placed", got.State, got.File)
				}
				if exists(transfer.ResumePath(path)) {
					t.Error("the resume file of the placed file is still there, holding the name")
				}
				if b, _ := os.ReadFile(path); string(b) != tc.there {
					t.Errorf("the placed file holds %q", b)
				}
			})
		})
	}
}

func TestUnfinishedDownloadsCarryOnAfterARestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		d := f.add(t, "restart.bin")
		f.next(t) // fetching when the app stops
		f.stop()
		if got, _ := get(t.Context(), f.db.Read(), d.ID); got.State != Queued {
			t.Fatalf("after the app stopped: %+v", got)
		}
		// A crash leaves it downloading, or waiting; the next start queues it.
		for _, s := range []State{Downloading, Waiting} {
			f.db.Write(t.Context(), func(tx *sql.Tx) error {
				_, err := tx.ExecContext(t.Context(), "UPDATE downloads SET state = ?", s)
				return err
			})
			if err := f.q.recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got, _ := get(t.Context(), f.db.Read(), d.ID); got.State != Queued {
				t.Fatalf("a download left %s: %+v", s, got)
			}
		}
	})
}

func TestMoveAndSetDest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t, func(s *settings.Settings) { s.Downloads.StartAtOnce = false })
		a, b, c := f.add(t, "a"), f.add(t, "b"), f.add(t, "c")
		if _, err := f.q.Move(t.Context(), c.ID, 0); err != nil {
			t.Fatal(err)
		}
		if _, err := f.q.Move(t.Context(), a.ID, 2); err != nil {
			t.Fatal(err)
		}
		list, _ := f.q.ListQueue(t.Context(), false, "", 0, 10)
		order := []int64{list.Items[0].ID, list.Items[1].ID, list.Items[2].ID}
		if order[0] != c.ID || order[1] != b.ID || order[2] != a.ID {
			t.Fatalf("order %v, want c, b, a", order)
		}
		if list.Counts["paused"] != 3 || list.Counts["all"] != 3 {
			t.Fatalf("counts %v", list.Counts)
		}
		got, err := f.q.SetDest(t.Context(), b.ID, Folder{Root: f.root.ID, Path: "checkpoints/SDXL"})
		if err != nil || got.Dest.Path != "checkpoints/SDXL" {
			t.Fatalf("SetDest = %+v, %v", got, err)
		}
		if _, err := f.q.SetDest(t.Context(), b.ID, Folder{Root: f.root.ID, Path: "../outside"}); err == nil {
			t.Fatal("a folder outside the library folder was taken")
		}
		if _, err := f.q.SetDest(t.Context(), b.ID, Folder{Root: "r00000000", Path: ""}); !apperr.Is(err, CodeNoFolder) {
			t.Fatalf("an unknown library folder: %v", err)
		}
	})
}

func TestConnectionsFitTheDrive(t *testing.T) {
	s := settings.Defaults().Downloads
	for _, tc := range []struct {
		kind string
		want int
	}{{"ssd", 16}, {"hdd", 2}, {"", 6}} {
		if got := connections(s, "/x", func(string) string { return tc.kind }); got != tc.want {
			t.Errorf("%q: %d connections, want %d", tc.kind, got, tc.want)
		}
	}
}

func TestSizesReadAsThePageWritesThem(t *testing.T) {
	for n, want := range map[int64]string{
		512: "512 B", 1536: "1.5 KB", 228 << 20: "228 MB", 7_400_000_000: "6.89 GB",
		1024*1024 - 1: "1 MB", 64 << 20: "64 MB", 10 << 40: "10 TB",
		// Three figures at most: from 1000 of a unit, the next one.
		999: "999 B", 1000: "0.98 KB", 999 << 10: "999 KB", 1000 << 10: "0.98 MB", 1010 << 20: "0.99 GB",
	} {
		if got := SizeText(n); got != want {
			t.Errorf("SizeText(%d) = %q, want %q", n, got, want)
		}
	}
}

// A stop while the probe or the hash of a file already there is under way is
// no failure (review of M2, 4).
func TestAStopBeforeTheTransferIsNoFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		f.hold = true
		d := f.add(t, "held.bin")
		synctest.Wait()
		got, err := f.q.Pause(t.Context(), d.ID)
		if err != nil || got.State != Paused {
			t.Fatalf("Pause = %+v, %v", got, err)
		}
		if got := f.state(t, d.ID); got.State != Paused || got.Error != nil || got.Attempts != 0 {
			t.Fatalf("paused while probing: %+v", got)
		}
		e := f.add(t, "stopping.bin")
		synctest.Wait()
		f.stop()
		got, _ = get(t.Context(), f.db.Read(), e.ID)
		if got.State != Queued || got.Error != nil || got.Attempts != 0 || got.RetryAt != nil {
			t.Fatalf("the app stopped while probing: %+v", got)
		}
		if len(f.finished) != 0 {
			t.Fatalf("told of %d endings", len(f.finished))
		}
	})
}

// Pause all leaves nothing running, even when a stopping transfer makes room
// for the next in line (review of M2, 5).
func TestPauseAllLeavesNothingRunning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		f.slowStop = "b.bin" // a stops at once and makes room; b takes a second
		ds := []Download{f.add(t, "a.bin"), f.add(t, "b.bin"), f.add(t, "c.bin")}
		f.next(t)
		f.next(t)
		if err := f.q.PauseAll(t.Context()); err != nil {
			t.Fatal(err)
		}
		f.none(t)
		for _, d := range ds {
			if got := f.state(t, d.ID); got.State != Paused {
				t.Errorf("%s: %s", got.File, got.State)
			}
		}
	})
}

// Pause all pauses a failure that is to try again by itself, as its own
// Pause does: left failed, it went back in line at its retry time and
// downloaded with everything else paused.
func TestPauseAllPausesAFailureThatWouldTryAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		d := f.add(t, "busy.bin")
		f.next(t).answer <- apperr.New(apperr.ServiceError, "busy")
		if got := f.state(t, d.ID); got.State != Failed || got.RetryAt == nil {
			t.Fatalf("after the failure: %+v", got)
		}
		if err := f.q.PauseAll(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got := f.state(t, d.ID); got.State != Paused || got.RetryAt != nil {
			t.Fatalf("after Pause all: %s, retry at %v", got.State, got.RetryAt)
		}
		time.Sleep(time.Hour)
		f.none(t)
	})
}

// A failure written after the person paused leaves the pause alone.
func TestAFailureNeverUndoesAPause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		f.hold = true
		d := f.add(t, "p.bin")
		synctest.Wait()
		if _, err := f.q.Pause(t.Context(), d.ID); err != nil {
			t.Fatal(err)
		}
		f.q.fail(t.Context(), d, apperr.New(apperr.Unreachable, "The server can't be reached."))
		if got := f.state(t, d.ID); got.State != Paused || got.Error != nil {
			t.Fatalf("%+v", got)
		}
		if len(f.finished) != 0 {
			t.Fatal("told of a failure")
		}
	})
}

// A running download keeps its bytes in its row, so a crash doesn't forget
// them; one that comes whole keeps none once stopped (review of M2, 6, 13).
func TestTheRowKeepsWhatThePartialFileHolds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		d := f.add(t, "kept.bin")
		c := f.next(t)
		c.opts.Progress(transfer.Progress{Done: 40, Size: 100, Speed: 10})
		synctest.Wait()
		if got, _ := get(t.Context(), f.db.Read(), d.ID); got.DoneBytes != 40 {
			t.Fatalf("the row says %d bytes while 40 are in", got.DoneBytes)
		}

		f.probe = func(Download) (Probe, error) { return Probe{Size: -1, Host: "cdn.test"}, nil }
		e := f.add(t, "whole.bin")
		c = f.next(t)
		c.opts.Progress(transfer.Progress{Done: 40, Size: -1, Speed: 10})
		if _, err := f.q.Pause(t.Context(), e.ID); err != nil {
			t.Fatal(err)
		}
		if got := f.state(t, e.ID); got.DoneBytes != 0 {
			t.Fatalf("a whole file paused keeps %d bytes, though its partial file is gone", got.DoneBytes)
		}
	})
}

// A download that carries on from its partial file and stops before its
// transfer has reported anything (paused at once, the network away) still
// has what the partial file holds in its row: the page shows it, and Cancel
// asks about it.
func TestADownloadStoppedBeforeItReportsKeepsItsBytesInItsRow(t *testing.T) {
	for _, tc := range []struct {
		name string
		stop func(t *testing.T, f *fixture, c *call, id int64)
	}{
		{"paused", func(t *testing.T, f *fixture, c *call, id int64) {
			if _, err := f.q.Pause(t.Context(), id); err != nil {
				t.Fatal(err)
			}
		}},
		{"a transfer that fails", func(t *testing.T, f *fixture, c *call, id int64) {
			c.answer <- apperr.New(apperr.Unreachable, "The server can't be reached.")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := start(t)
				f.mu.Lock()
				f.probe = func(Download) (Probe, error) { return Probe{Size: 1000, Ranges: true, SHA256: "abc"}, nil }
				f.mu.Unlock()
				d := f.add(t, "kept.bin")
				c := f.next(t)
				// What transfer would leave: 900 bytes kept, the resume file
				// saying so.
				sum := sha256.Sum256([]byte(c.spec.Identity))
				os.WriteFile(transfer.PartPath(c.spec.Path), make([]byte, 900), 0o644)
				os.WriteFile(transfer.ResumePath(c.spec.Path), []byte(`{"format":2,"identity":"`+hex.EncodeToString(sum[:])+
					`","size":1000,"etag":"","sha256":"abc","spans":[[0,900,true],[900,1000,false]]}`), 0o644)
				c.opts.Progress(transfer.Progress{Done: 900, Size: 1000})
				if _, err := f.q.Pause(t.Context(), d.ID); err != nil {
					t.Fatal(err)
				}
				if got := f.state(t, d.ID); got.DoneBytes != 900 {
					t.Fatalf("paused: %+v", got)
				}
				if _, err := f.q.Resume(t.Context(), d.ID); err != nil {
					t.Fatal(err)
				}
				c = f.next(t)
				tc.stop(t, f, c, d.ID)
				if got := f.state(t, d.ID); got.DoneBytes != 900 {
					t.Errorf("stopped before a report, its row says %d bytes; its partial file holds 900", got.DoneBytes)
				}
			})
		})
	}
}

// Another folder for a download being fetched: it stops, moves and carries
// on there (review of M2, 10).
func TestARunningDownloadChangesFolder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		d := f.add(t, "moving.bin")
		c := f.next(t)
		got, err := f.q.SetDest(t.Context(), d.ID, Folder{Root: f.root.ID, Path: "checkpoints"})
		if err != nil || got.State != Queued {
			t.Fatalf("SetDest = %+v, %v", got, err)
		}
		if !errors.Is(context.Cause(c.ctx), errPaused) {
			t.Fatal("the transfer wasn't stopped")
		}
		if c = f.next(t); c.spec.Path != filepath.Join(f.root.Path, "checkpoints", "moving.bin") {
			t.Fatalf("carried on at %s", c.spec.Path)
		}
	})
}

// The hash the server gives now wins over the one kept from before
// (review of M2, 11).
func TestTheServersHashNowWins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		const old, now = "1111111111111111111111111111111111111111111111111111111111111111", "2222222222222222222222222222222222222222222222222222222222222222"
		f.probe = func(Download) (Probe, error) { return Probe{Size: 100, ETag: `"e2"`, SHA256: now, Ranges: true}, nil }
		if _, err := f.q.Add(t.Context(), NewDownload{Identity: `{"url":"https://cdn.test/h.bin"}`, Source: "direct", URL: "https://cdn.test/h.bin",
			File: "h.bin", Dest: &Folder{Root: f.root.ID}, Size: 100, SHA256: old}); err != nil {
			t.Fatal(err)
		}
		if c := f.next(t); c.spec.SHA256 != now {
			t.Fatalf("expected %s", c.spec.SHA256)
		}
	})
}

// A download that has ended keeps its link without the query that may sign
// it (review of M2, 9).
func TestAnEndedDownloadForgetsItsSignedLink(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		add := func(name string) Download {
			link := "https://cdn.test/" + name + "?X-Amz-Signature=secret&token=abc"
			d, err := f.q.Add(t.Context(), NewDownload{Identity: `{"url":"` + link + `"}`, Source: "direct", URL: link,
				File: name, Dest: &Folder{Root: f.root.ID}, Size: 100})
			if err != nil {
				t.Fatal(err)
			}
			return d
		}
		done, cancelled := add("done.bin"), add("cancelled.bin")
		for _, c := range []*call{f.next(t), f.next(t)} {
			if filepath.Base(c.spec.Path) == "done.bin" {
				c.answer <- nil
			}
		}
		if _, err := f.q.Cancel(t.Context(), cancelled.ID, KeepPartial); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		for _, d := range []Download{done, cancelled} {
			got, _ := get(t.Context(), f.db.Read(), d.ID)
			if strings.Contains(got.url, "secret") || strings.Contains(got.identity, "secret") || !strings.HasPrefix(got.url, "https://cdn.test/") {
				t.Errorf("%s keeps %q, %q", got.File, got.url, got.identity)
			}
		}
	})
}

// What a download keeps of its resolved link (often tens of KB) is read for
// one download, never for a list, and is forgotten once the files beside it
// are written, or when it is cancelled (#133).
func TestADownloadsInfoIsReadAloneAndForgotten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		add := func(name string) Download {
			d, err := f.q.Add(t.Context(), NewDownload{Identity: `{"url":"https://cdn.test/` + name + `"}`, Source: "direct",
				URL: "https://cdn.test/" + name, File: name, Dest: &Folder{Root: f.root.ID, Path: "loras"}, Size: 100,
				Info: `{"about":{"text":"Calm water at night."}}`})
			if err != nil {
				t.Fatal(err)
			}
			return d
		}
		d := add("moon.safetensors")
		f.next(t).answer <- nil
		if got := f.state(t, d.ID); got.State != Done || got.Info().About.Text != "Calm water at night." {
			t.Fatalf("done: %s, info %+v", got.State, got.Info())
		}
		f.mu.Lock()
		finished := f.finished
		f.mu.Unlock()
		if len(finished) != 1 || finished[0].Info().About.Text != "Calm water at night." {
			t.Fatalf("finished without its info: %+v", finished)
		}
		for _, history := range []bool{false, true} {
			l, err := f.q.ListQueue(t.Context(), history, "", 0, 10)
			if err != nil {
				t.Fatal(err)
			}
			for _, it := range l.Items {
				if it.info != "" {
					t.Errorf("history %t: the list read %d's info", history, it.ID)
				}
			}
		}
		if err := f.q.ForgetInfo(t.Context(), d.ID); err != nil {
			t.Fatal(err)
		}
		if got := f.state(t, d.ID); got.info != "" {
			t.Errorf("kept after its files were written: %s", got.info)
		}

		f.settings(func(s *settings.Settings) { s.Downloads.StartAtOnce = false })
		c := add("lake.safetensors")
		if got := f.state(t, c.ID); got.Info().About.Text == "" {
			t.Fatal("queued without its info")
		}
		if _, err := f.q.Cancel(t.Context(), c.ID, DeletePartial); err != nil {
			t.Fatal(err)
		}
		if got := f.state(t, c.ID); got.info != "" {
			t.Errorf("kept once cancelled: %s", got.info)
		}
	})
}

// The queue and history are read in their order through their own indexes,
// and a model's downloads through theirs, which deleting a model needs to
// set their model_id to NULL without reading all of history (#133).
func TestTheListsUseTheirIndexes(t *testing.T) {
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "grimoire.db"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	plan := func(q string, args ...any) string {
		rows, err := db.Read().Query(`EXPLAIN QUERY PLAN `+q, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var plan []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			rows.Scan(&id, &parent, &notused, &detail)
			plan = append(plan, detail)
		}
		return strings.Join(plan, "\n")
	}
	for _, history := range []bool{false, true} {
		where, order, args, err := listed(history, "")
		if err != nil {
			t.Fatal(err)
		}
		want := map[bool]string{false: "INDEX downloads_queue", true: "INDEX downloads_history"}[history]
		got := plan("SELECT "+listColumns+" FROM downloads WHERE "+where+" ORDER BY "+order+" LIMIT ? OFFSET ?", append(args, 100, 0)...)
		if !strings.Contains(got, want) || strings.Contains(got, "TEMP B-TREE") {
			t.Errorf("history %t: the plan:\n%s", history, got)
		}
	}
	if got := plan(`SELECT id FROM downloads WHERE model_id = ?`, 1); !strings.Contains(got, "INDEX downloads_model") {
		t.Errorf("a model's downloads: the plan:\n%s", got)
	}
}

// A cancel that comes as the transfer places the file leaves a download
// that ends done, and that keeps its info for the files beside it: only a
// download that ends cancelled forgets it.
func TestACancelAsItFinishesKeepsItsInfo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		f.mu.Lock()
		f.lateStop = "moon.safetensors"
		f.mu.Unlock()
		d, err := f.q.Add(t.Context(), NewDownload{Identity: `{"url":"https://cdn.test/moon.safetensors"}`, Source: "direct",
			URL: "https://cdn.test/moon.safetensors", File: "moon.safetensors", Dest: &Folder{Root: f.root.ID, Path: "loras"}, Size: 100,
			Info: `{"about":{"text":"Calm water at night."}}`})
		if err != nil {
			t.Fatal(err)
		}
		f.next(t)
		if _, err := f.q.Cancel(t.Context(), d.ID, KeepPartial); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		got := f.state(t, d.ID)
		f.mu.Lock()
		finished := f.finished
		f.mu.Unlock()
		if got.State != Done || len(finished) != 1 {
			t.Fatalf("state %s, finished %d", got.State, len(finished))
		}
		if got.Info().About.Text == "" || finished[0].Info().About.Text == "" {
			t.Errorf("done without its info: row %q, told %+v", got.info, finished[0].Info())
		}
	})
}

// A folder's name can be typed in Choose a folder: the server checks it,
// whatever the page did, and says why it won't do (#222).
func TestATypedFolderIsCheckedAndRefusedWithASentence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t, func(s *settings.Settings) { s.Downloads.StartAtOnce = false })
		d := f.add(t, "a")
		generic := "That folder isn't inside its library folder."
		for _, bad := range []string{
			"loras/..", "../loras", "loras/./x", "/loras", `C:\Models`, "C:/Models", "C:loras", `\\pc\share`, `loras\Qwen`,
			"loras/CON", "loras/nul.txt", "loras/COM1", "loras/LPT9.x",
			"loras/a<b", "loras/a>b", "loras/a:b", `loras/a"b`, "loras/a|b", "loras/a?b", "loras/a*b", "loras/a\x01b",
			"loras/Qwen.", "loras/Qwen ", "loras//Qwen", "loras/Qwen/", "loras/" + strings.Repeat("a", 256),
		} {
			for name, try := range map[string]func() error{
				"SetDest": func() error { _, err := f.q.SetDest(t.Context(), d.ID, Folder{Root: f.root.ID, Path: bad}); return err },
				"Add": func() error {
					_, err := f.q.Add(t.Context(), NewDownload{Identity: "https://x.test/typed", URL: "https://x.test/typed", File: "typed", Size: 1, Dest: &Folder{Root: f.root.ID, Path: bad}})
					return err
				},
			} {
				e := apperr.From(try())
				if e == nil || e.Code != apperr.Invalid || e.Field != "dest" {
					t.Errorf("%s(%q) = %v, want it refused as invalid", name, bad, e)
					continue
				}
				if e.Message == "" || e.Message == generic || !strings.HasSuffix(e.Message, ".") {
					t.Errorf("%s(%q) says %q, want why", name, bad, e.Message)
				}
			}
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(f.root.Path), "loras")); err == nil {
			t.Error("a refused folder was made outside the library folder")
		}
		for _, good := range []string{"loras/Qwen3.8", "text_encoders/Qwen3.8/fp8", "loras/日本 語", "loras/.hidden", "loras/con2"} {
			if got, err := f.q.SetDest(t.Context(), d.ID, Folder{Root: f.root.ID, Path: good}); err != nil || got.Dest.Path != good {
				t.Errorf("SetDest(%q) = %+v, %v", good, got.Dest, err)
			}
		}
	})
}

// A download sent to a subfolder that isn't there makes it when it starts,
// not when it is chosen (#222).
func TestADownloadMakesItsNewSubfolderWhenItStarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t, func(s *settings.Settings) { s.Downloads.StartAtOnce = false })
		d := f.add(t, "qwen.safetensors")
		dir := filepath.Join(f.root.Path, "text_encoders", "Qwen3.8")
		if _, err := f.q.SetDest(t.Context(), d.ID, Folder{Root: f.root.ID, Path: "text_encoders/Qwen3.8"}); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(dir); err == nil {
			t.Fatal("the folder was made before the download started")
		}
		if _, err := f.q.Resume(t.Context(), d.ID); err != nil {
			t.Fatal(err)
		}
		c := f.next(t)
		if want := filepath.Join(dir, "qwen.safetensors"); c.spec.Path != want {
			t.Fatalf("it goes to %q, want %q", c.spec.Path, want)
		}
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			t.Fatalf("the folder isn't there: %v", err)
		}
		c.answer <- nil
		if got := f.state(t, d.ID); got.State != Done || got.Dest.Path != "text_encoders/Qwen3.8" {
			t.Fatalf("done: %+v", got)
		}
	})
}

// A download never makes a library folder that isn't there (its drive
// unplugged, a volume not mounted): made again at its path, the folder would
// be on another drive, and empty to the next scan. It fails as a disk
// failure does, to try again, and downloads once the folder is back
// (docs/spec.md, § 3 "Placement").
func TestADownloadNeverMakesALibraryFolderThatIsNotThere(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		away := f.root.Path + "-unplugged"
		if err := os.Rename(f.root.Path, away); err != nil {
			t.Fatal(err)
		}
		d := f.add(t, "moon.safetensors")
		f.none(t)
		got := f.state(t, d.ID)
		if got.State != Failed || got.Error.Code != transfer.CodeDisk || got.RetryAt == nil ||
			!strings.HasPrefix(got.Error.Message, "The library folder isn't there.") {
			t.Fatalf("with its library folder gone: %+v %+v", got, got.Error)
		}
		if _, err := os.Stat(f.root.Path); !os.IsNotExist(err) {
			t.Fatalf("the library folder was made again: %v", err)
		}
		// The drive is back: its next try downloads, into a subfolder made then.
		if err := os.Rename(away, f.root.Path); err != nil {
			t.Fatal(err)
		}
		time.Sleep(retryAfter[0])
		c := f.next(t)
		if want := filepath.Join(f.root.Path, "loras", "moon.safetensors"); c.spec.Path != want {
			t.Fatalf("it goes to %q, want %q", c.spec.Path, want)
		}
		c.answer <- nil
		if got := f.state(t, d.ID); got.State != Done {
			t.Fatalf("with the folder back: %+v", got)
		}
	})
}

// Nor does a partial file's move make one: the move is refused, and the
// partial file stays where it is.
func TestAPartialFileNeverMovesIntoALibraryFolderThatIsNotThere(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		d := f.add(t, "moon.safetensors")
		c := f.next(t)
		leavePartial(t, c.spec.Path, c.spec.Identity)
		if _, err := f.q.Pause(t.Context(), d.ID); err != nil {
			t.Fatal(err)
		}
		gone := filepath.Join(t.TempDir(), "models")
		if err := os.Mkdir(gone, 0o755); err != nil {
			t.Fatal(err)
		}
		other, err := f.q.opts.Library.AddRoot(t.Context(), gone)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(gone); err != nil {
			t.Fatal(err)
		}
		_, err = f.q.SetDest(t.Context(), d.ID, Folder{Root: other.ID, Path: "loras"})
		if !apperr.Is(err, transfer.CodeDisk) || !strings.HasPrefix(apperr.From(err).Message, "The library folder isn't there.") {
			t.Fatalf("moved into a library folder that isn't there: %v", err)
		}
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("the library folder was made again: %v", err)
		}
		if got := f.state(t, d.ID); got.Dest.Root != f.root.ID || got.State != Paused {
			t.Errorf("after the refusal: %+v", got)
		}
		if _, err := os.Stat(transfer.PartPath(c.spec.Path)); err != nil {
			t.Errorf("the partial file didn't stay: %v", err)
		}
	})
}

// A partial file moved into a folder never meets another one there: a name
// whose partial or resume file is in the folder (left by a download cancelled
// with its partial file kept) is taken, as a file of that name is. The move
// was refused instead, for a drive it wasn't on.
func TestAPartialFileMovedTakesANameNoOtherPartialFileHas(t *testing.T) {
	for _, stray := range []func(string) string{transfer.PartPath, transfer.ResumePath} {
		synctest.Test(t, func(t *testing.T) {
			f := start(t)
			d := f.add(t, "moon.safetensors")
			c := f.next(t)
			os.WriteFile(transfer.PartPath(c.spec.Path), []byte("part"), 0o644)
			os.WriteFile(transfer.ResumePath(c.spec.Path), []byte("{}"), 0o644)
			if _, err := f.q.Pause(t.Context(), d.ID); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(f.root.Path, "loras", "Kept")
			os.MkdirAll(dir, 0o755)
			other := stray(filepath.Join(dir, "moon.safetensors"))
			os.WriteFile(other, []byte("another download's"), 0o644)
			got, err := f.q.SetDest(t.Context(), d.ID, Folder{Root: f.root.ID, Path: "loras/Kept"})
			if err != nil {
				t.Fatalf("into a folder holding %s: %v", filepath.Base(other), err)
			}
			if got.File != "moon-2.safetensors" {
				t.Errorf("it is named %q, want the next free name", got.File)
			}
			if b, _ := os.ReadFile(other); string(b) != "another download's" {
				t.Errorf("the other partial file holds %q", b)
			}
			for _, p := range []string{transfer.PartPath(filepath.Join(dir, got.File)), transfer.ResumePath(filepath.Join(dir, got.File))} {
				if _, err := os.Stat(p); err != nil {
					t.Errorf("its own file didn't move with it: %v", err)
				}
			}

			// Its own partial file doesn't take its name: moved to the folder
			// it is in, it stays as it is.
			same, err := f.q.SetDest(t.Context(), d.ID, Folder{Root: f.root.ID, Path: "loras/Kept"})
			if err != nil || same.File != got.File {
				t.Fatalf("to the folder it is in: %q, %v", same.File, err)
			}
			if b, _ := os.ReadFile(transfer.PartPath(filepath.Join(dir, got.File))); string(b) != "part" {
				t.Errorf("its partial file holds %q", b)
			}
		})
	}
}

// A partial file moves into a new folder, made for it then; a move refused
// (another drive) leaves no folder behind (#222's review).
func TestAPartialFileMovesIntoANewFolderOrLeavesNone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		d := f.add(t, "moon.safetensors")
		c := f.next(t)
		os.WriteFile(transfer.PartPath(c.spec.Path), []byte("part"), 0o644)
		if _, err := f.q.Pause(t.Context(), d.ID); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(f.root.Path, "loras", "New", "fp8")
		if _, err := f.q.SetDest(t.Context(), d.ID, Folder{Root: f.root.ID, Path: "loras/New/fp8"}); err != nil {
			t.Fatal(err)
		}
		part := transfer.PartPath(filepath.Join(dir, "moon.safetensors"))
		if _, err := os.Stat(part); err != nil {
			t.Fatalf("the partial file didn't move into the new folder: %v", err)
		}

		// Another drive, where there is one to test with.
		shm, err := os.MkdirTemp("/dev/shm", "grimoire")
		if err != nil {
			t.Skip("no second drive to refuse a move with")
		}
		t.Cleanup(func() { os.RemoveAll(shm) })
		other, err := f.q.opts.Library.AddRoot(t.Context(), shm)
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.q.SetDest(t.Context(), d.ID, Folder{Root: other.ID, Path: "loras/Typed/fp8"})
		if !apperr.Is(err, apperr.Conflict) {
			t.Skipf("the move wasn't refused (one drive?): %v", err)
		}
		if _, err := os.Stat(filepath.Join(shm, "loras")); err == nil {
			t.Error("a refused move left the folders it made")
		}
		if got := f.state(t, d.ID); got.Dest.Path != "loras/New/fp8" {
			t.Errorf("after the refusal it goes to %+v", got.Dest)
		}
		if _, err := os.Stat(part); err != nil {
			t.Errorf("the partial file didn't stay: %v", err)
		}
	})
}

// A pause starts the count of a wait for the network again (docs/spec.md,
// § 4 "Network"), by Pause or Pause all, whichever way the download comes
// back. One that waited has no worker to end its wait: paused for 40
// minutes and put back by Resume all, it failed at its first try for 30
// minutes without a byte.
func TestAPauseWhileWaitingForTheNetworkStartsTheCountAgain(t *testing.T) {
	for name, pause := range map[string]func(*testing.T, *fixture, int64) error{
		"pause":     func(t *testing.T, f *fixture, id int64) error { _, err := f.q.Pause(t.Context(), id); return err },
		"pause all": func(t *testing.T, f *fixture, _ int64) error { return f.q.PauseAll(t.Context()) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := start(t, func(s *settings.Settings) { s.Downloads.AutoRetry = false })
				f.mu.Lock()
				f.probe = func(Download) (Probe, error) { return Probe{}, apperr.New(apperr.Unreachable, "gone") }
				f.mu.Unlock()
				d := f.add(t, "net.bin")
				if got := f.state(t, d.ID); got.State != Waiting {
					t.Fatalf("with no network: %+v", got)
				}
				if err := pause(t, f, d.ID); err != nil {
					t.Fatal(err)
				}
				time.Sleep(40 * time.Minute)
				if err := f.q.ResumeAll(t.Context()); err != nil {
					t.Fatal(err)
				}
				if got := f.state(t, d.ID); got.State != Waiting {
					t.Fatalf("just after Resume all: %s %+v", got.State, got.Error)
				}
			})
		})
	}
}

// A partial file and its resume file change folder as one. When the resume
// file couldn't follow (here its name in the new folder is held, by a link
// to the file itself, which doesn't take the name), the partial file went
// and its resume file stayed: the move was refused and the row kept the old
// folder, where the download then started over.
func TestAMoveRefusedPartWayPutsThePartialFileBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t, func(s *settings.Settings) { s.Downloads.StartAtOnce = false })
		d := f.add(t, "m.safetensors")
		old := filepath.Join(f.root.Path, "loras", "m.safetensors")
		os.MkdirAll(filepath.Dir(old), 0o755)
		os.WriteFile(transfer.PartPath(old), []byte("bytes"), 0o644)
		os.WriteFile(transfer.ResumePath(old), []byte("{}"), 0o644)
		other := filepath.Join(f.root.Path, "checkpoints", "m.safetensors")
		os.MkdirAll(filepath.Dir(other), 0o755)
		if err := os.Link(transfer.ResumePath(old), transfer.ResumePath(other)); err != nil {
			t.Skipf("no hard links here: %v", err)
		}
		if _, err := f.q.SetDest(t.Context(), d.ID, Folder{Root: f.root.ID, Path: "checkpoints"}); !apperr.Is(err, apperr.Conflict) {
			t.Fatalf("SetDest = %v, want it refused", err)
		}
		if got := f.state(t, d.ID); got.Dest.Path != "loras" {
			t.Fatalf("the row says %q", got.Dest.Path)
		}
		for p, want := range map[string]string{
			transfer.PartPath(old): "bytes", transfer.ResumePath(old): "{}", transfer.ResumePath(other): "{}",
		} {
			if b, err := os.ReadFile(p); err != nil || string(b) != want {
				t.Errorf("%s holds %q, %v; want %q", p, b, err, want)
			}
		}
		if exists(transfer.PartPath(other)) {
			t.Error("the partial file was left in the folder that refused it")
		}
	})
}

// With automatic retries switched off, a failure that was to try again won't
// by itself: it is a failure for good, told once (its Activity entry), with
// no retry time. Its time, kept and then past, woke the scheduler every 10 ms.
func TestRetriesSwitchedOffMakeAPendingOneAFailureForGood(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		d := f.add(t, "busy.bin")
		f.next(t).answer <- apperr.New(apperr.ServiceError, "busy")
		if got := f.state(t, d.ID); got.State != Failed || got.RetryAt == nil {
			t.Fatalf("after the failure: %+v", got)
		}
		f.settings(func(s *settings.Settings) { s.Downloads.AutoRetry = false })
		time.Sleep(2 * time.Minute) // a pass of the scheduler, and the retry's time
		synctest.Wait()
		f.mu.Lock()
		told := len(f.finished)
		f.mu.Unlock()
		if got := f.state(t, d.ID); got.State != Failed || got.RetryAt != nil || told != 1 {
			t.Fatalf("%s, retry at %v, told of %d endings; want it failed for good, told once", got.State, got.RetryAt, told)
		}
		f.mu.Lock()
		before := f.reads
		f.mu.Unlock()
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		f.mu.Lock()
		defer f.mu.Unlock()
		if n := f.reads - before; n > 50 {
			t.Errorf("the scheduler read the settings %d times in 10 minutes; it wakes each minute", n)
		}
		if len(f.finished) != 1 {
			t.Errorf("told of %d endings", len(f.finished))
		}
	})
}

// A transfer refused an address says only that; the download's service says
// what it means, as its probe does: a direct link whose host moved into the
// person's network since it was added says so, and is tried again by
// itself, as the name may move back. Where the service finds nothing to
// say, the plain refusal stays, and isn't.
func TestARefusedAddressIsExplainedByTheService(t *testing.T) {
	refused := apperr.Wrap(fmt.Errorf("dial: %w", httpx.ErrBlockedAddress), transfer.CodeDenied, "The download link leads to an address this download may not connect to.")
	for _, moved := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			f := start(t)
			probes := 0
			f.probe = func(Download) (Probe, error) {
				if probes++; probes > 1 && moved {
					return Probe{}, apperr.New(source.CodeAddAgain, "Add it again.")
				}
				return Probe{Size: 100, ETag: `"e"`, Ranges: true, Host: "cdn.test"}, nil
			}
			d := f.add(t, "moon.safetensors")
			f.next(t).answer <- refused
			got := f.state(t, d.ID)
			want := transfer.CodeDenied
			if moved {
				want = source.CodeAddAgain
			}
			if got.State != Failed || got.Error == nil || got.Error.Code != want || (got.RetryAt != nil) != moved {
				t.Fatalf("moved %v: %+v %+v", moved, got, got.Error)
			}
		})
	}
}

// A check for the network that gives up fails only a download still waiting:
// one the person resumed while its probe was out, and that runs by the time
// it answers, carries on.
func TestAWaitGivingUpLeavesADownloadResumedMeanwhile(t *testing.T) {
	gone := apperr.New(apperr.Unreachable, "gone")
	synctest.Test(t, func(t *testing.T) {
		f := start(t, func(s *settings.Settings) { s.Downloads.AutoRetry = false })
		var stall chan struct{} // when set, the next probe waits for it
		f.mu.Lock()
		f.probe = func(Download) (Probe, error) {
			f.mu.Lock()
			s := stall
			stall = nil
			f.mu.Unlock()
			if s != nil {
				<-s
			}
			return Probe{}, gone
		}
		f.mu.Unlock()
		d := f.add(t, "net.bin")
		if got := f.state(t, d.ID); got.State != Waiting {
			t.Fatalf("with no network: %+v", got)
		}
		time.Sleep(29*time.Minute + 40*time.Second)
		answer := make(chan struct{})
		f.mu.Lock()
		stall = answer
		f.mu.Unlock()
		time.Sleep(30 * time.Second) // the check that gives up is under way, its probe out
		if got := f.state(t, d.ID); got.State != Waiting {
			t.Fatalf("before the check answers: %+v", got)
		}
		f.mu.Lock()
		f.probe = func(Download) (Probe, error) {
			return Probe{Size: 100, ETag: `"e"`, Ranges: true, Host: "cdn.test"}, nil
		}
		f.mu.Unlock()
		if _, err := f.q.Resume(t.Context(), d.ID); err != nil {
			t.Fatal(err)
		}
		c := f.next(t)
		close(answer)
		if got := f.state(t, d.ID); got.State != Downloading {
			t.Fatalf("once the check gave up: %s %+v", got.State, got.Error)
		}
		c.answer <- nil
		if got := f.state(t, d.ID); got.State != Done {
			t.Fatalf("once its transfer ended: %s %+v", got.State, got.Error)
		}
		f.mu.Lock()
		finished := len(f.finished)
		f.mu.Unlock()
		if finished != 1 {
			t.Fatalf("its ending was told %d times", finished)
		}
	})
}

// A move that comes as the transfer places the file finds the download done
// once its worker has stopped: it is refused, and the row keeps the folder
// the file is in.
func TestAMoveAsItFinishesLeavesItWhereItIs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		f.mu.Lock()
		f.lateStop = "moon.safetensors"
		f.mu.Unlock()
		d := f.add(t, "moon.safetensors")
		f.next(t)
		if _, err := f.q.SetDest(t.Context(), d.ID, Folder{Root: f.root.ID, Path: "checkpoints"}); !apperr.Is(err, CodeWrongState) {
			t.Fatalf("the move: %v", err)
		}
		got := f.state(t, d.ID)
		if got.State != Done || got.Dest == nil || got.Dest.Path != "loras" {
			t.Fatalf("after the move: %s in %+v", got.State, got.Dest)
		}
		if !exists(filepath.Join(f.root.Path, "loras", "moon.safetensors")) {
			t.Fatal("the file isn't where its row says")
		}
	})
}

// A pause or a cancel that comes as the transfer places the file answers,
// and announces, the download as its worker left it: done.
func TestAPauseAsItFinishesSaysDone(t *testing.T) {
	for name, act := range map[string]func(*Queue, context.Context, int64) (Download, error){
		"pause":  (*Queue).Pause,
		"cancel": func(q *Queue, ctx context.Context, id int64) (Download, error) { return q.Cancel(ctx, id, KeepPartial) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := start(t)
				f.mu.Lock()
				f.lateStop = "moon.safetensors"
				f.mu.Unlock()
				d := f.add(t, "moon.safetensors")
				f.next(t)
				sub := f.q.hub.Subscribe(64)
				defer sub.Close()
				got, err := act(f.q, t.Context(), d.ID)
				if err != nil || got.State != Done {
					t.Fatalf("answered %s, %v", got.State, err)
				}
				synctest.Wait()
				var last Download
				for len(sub.C()) > 0 {
					if ev := <-sub.C(); ev.Type == "download.changed" {
						json.Unmarshal(ev.Data, &last)
					}
				}
				if last.State != Done {
					t.Fatalf("the last word on it: %s", last.State)
				}
			})
		})
	}
}

// A check for the network that gets no answer in its time is no answer:
// the download keeps waiting, its slot free. Taken for the network back, it
// went back in line on every check and held a download's place for its try.
func TestACheckThatTimesOutKeepsTheDownloadWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		f.mu.Lock()
		f.probe = func(Download) (Probe, error) { return Probe{}, apperr.New(apperr.Unreachable, "gone") }
		f.mu.Unlock()
		d := f.add(t, "net.bin")
		if got := f.state(t, d.ID); got.State != Waiting {
			t.Fatalf("with no network: %+v", got)
		}
		f.mu.Lock()
		// As source.RequestError says it when the check's own time ran out.
		f.probe = func(Download) (Probe, error) {
			time.Sleep(20 * time.Second)
			return Probe{}, apperr.Wrap(context.DeadlineExceeded, apperr.ServiceTimeout, "The server took too long to answer.")
		}
		f.mu.Unlock()
		time.Sleep(25 * time.Second) // the check at 2 s has had its answer
		if got := f.state(t, d.ID); got.State != Waiting {
			t.Fatalf("after a check that timed out: %s", got.State)
		}
	})
}

// Nor one that started a wait of its own since: resumed while the probe was
// out, it failed at once and waits again, its count begun afresh. The old
// check's answer is about the wait it checked, which is over.
func TestAWaitGivingUpLeavesANewWaitMeanwhile(t *testing.T) {
	gone := apperr.New(apperr.Unreachable, "gone")
	synctest.Test(t, func(t *testing.T) {
		f := start(t, func(s *settings.Settings) { s.Downloads.AutoRetry = false })
		var stall chan struct{} // when set, the next probe waits for it
		f.mu.Lock()
		f.probe = func(Download) (Probe, error) {
			f.mu.Lock()
			s := stall
			stall = nil
			f.mu.Unlock()
			if s != nil {
				<-s
			}
			return Probe{}, gone
		}
		f.mu.Unlock()
		d := f.add(t, "net.bin")
		if got := f.state(t, d.ID); got.State != Waiting {
			t.Fatalf("with no network: %+v", got)
		}
		time.Sleep(29*time.Minute + 40*time.Second)
		answer := make(chan struct{})
		f.mu.Lock()
		stall = answer
		f.mu.Unlock()
		time.Sleep(30 * time.Second) // the check that gives up is under way, its probe out
		f.mu.Lock()
		f.probe = func(Download) (Probe, error) {
			return Probe{Size: 100, ETag: `"e"`, Ranges: true, Host: "cdn.test"}, nil
		}
		f.mu.Unlock()
		if _, err := f.q.Resume(t.Context(), d.ID); err != nil {
			t.Fatal(err)
		}
		f.next(t).answer <- gone // its try finds no network: a new wait
		if got := f.state(t, d.ID); got.State != Waiting {
			t.Fatalf("after its try: %s %+v", got.State, got.Error)
		}
		close(answer)
		if got := f.state(t, d.ID); got.State != Waiting {
			t.Fatalf("a wait of seconds, once the old check gave up: %s %+v", got.State, got.Error)
		}
	})
}

// A move writes against the row as it is: a cancel that comes between its
// read and its write is kept, not written over with the download put back
// in line, hidden from the queue but fetched.
func TestAMoveKeepsACancelThatCameBeforeItsWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t, func(s *settings.Settings) { s.Downloads.StartAtOnce = false })
		d := f.add(t, "moon.safetensors")
		read := f.state(t, d.ID)
		// The writer is held, so the move reads the row and then waits for it.
		release := make(chan struct{})
		held := make(chan error, 1)
		go func() {
			held <- f.db.Write(context.Background(), func(tx *sql.Tx) error {
				<-release
				_, err := tx.Exec(`UPDATE downloads SET state = 'cancelled', finished_ms = 1, removed_ms = 1 WHERE id = ?`, d.ID)
				return err
			})
		}()
		synctest.Wait()
		moved := make(chan error, 1)
		go func() {
			_, err := f.q.SetDest(context.Background(), d.ID, Folder{Root: f.root.ID, Path: "checkpoints"})
			moved <- err
		}()
		synctest.Wait() // the move waits for the writer
		close(release)
		if err := <-held; err != nil {
			t.Fatal(err)
		}
		if err := <-moved; !apperr.Is(err, CodeWrongState) {
			t.Fatalf("the move: %v", err)
		}
		got := f.state(t, d.ID)
		if got.State != Cancelled || got.Dest == nil || got.Dest.Path != "loras" {
			t.Fatalf("after the move: %s in %+v (it was %s)", got.State, got.Dest, read.State)
		}
	})
}
