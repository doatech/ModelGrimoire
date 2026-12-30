package transfer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/testserver"
)

// direct is a Source that always answers the same link.
type direct struct {
	url    string
	header http.Header
}

func (d direct) Link(context.Context) (Link, error) { return Link{URL: d.url, Header: d.header}, nil }

// signed is a Source that asks the test service for a fresh signed link.
type signed struct {
	s      *testserver.Server
	name   string
	client Client
	asked  *int
}

func (src signed) Link(ctx context.Context) (Link, error) {
	*src.asked++
	req, _ := http.NewRequestWithContext(ctx, "GET", src.s.ResolveURL(src.name), nil)
	resp, err := src.client.Do(req)
	if err != nil {
		return Link{}, err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		return Link{}, apperr.New(CodeDenied, "the service refused: "+resp.Status)
	}
	return Link{URL: resp.Header.Get("Location")}, nil
}

type rig struct {
	s    *testserver.Server
	dir  string
	opts Options
}

func newRig(t *testing.T) *rig {
	t.Helper()
	s := testserver.New()
	t.Cleanup(s.Close)
	return &rig{s: s, dir: t.TempDir(), opts: Options{
		Client:     httpx.NewTransfer(httpx.Options{RootCAs: s.Certs()}),
		Checkpoint: 100 * time.Millisecond,
		Backoff:    func(int) time.Duration { return 10 * time.Millisecond },
	}}
}

func (r *rig) spec(f *testserver.File, conns int) Spec {
	return Spec{
		Path: filepath.Join(r.dir, f.Name), Identity: `{"url":"` + r.s.URL(f.Name) + `"}`,
		Size: f.Size(), ETag: f.ETag(), Ranges: true, Connections: conns, CheckHash: true,
		Source: direct{url: r.s.URL(f.Name)},
	}
}

func ctx(t *testing.T) context.Context { return httpx.AllowLocal(t.Context()) }

// left lists what is in dir.
func left(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// open is a Client that counts the requests it has open at once, each from
// its send to its body's close: the connections the transfer holds. The
// test server's own count isn't that: after a split it writes on into the
// socket while the client has closed it and asked for the next chunk.
type open struct {
	Client
	mu        sync.Mutex
	now, most int
}

func (o *open) Do(req *http.Request) (*http.Response, error) {
	o.mu.Lock()
	o.now++
	o.most = max(o.most, o.now)
	o.mu.Unlock()
	resp, err := o.Client.Do(req)
	if err != nil {
		o.closed()
		return nil, err
	}
	resp.Body = closer{resp.Body, sync.OnceFunc(o.closed)}
	return resp, nil
}

func (o *open) closed() {
	o.mu.Lock()
	o.now--
	o.mu.Unlock()
}

type closer struct {
	io.ReadCloser
	done func()
}

func (c closer) Close() error {
	defer c.done()
	return c.ReadCloser.Close()
}

func TestDownloadsAFileOverManyConnections(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for _, conns := range []int{1, 16, 64} {
		f := r.s.Add(strings.Repeat("x", conns)+".safetensors", 40*mib+3)
		spec := r.spec(f, conns)
		spec.SHA256 = f.SHA256()
		var last Progress
		opts := r.opts
		counter := &open{Client: opts.Client}
		opts.Client = counter
		opts.Progress = func(p Progress) { last = p }
		res, err := Run(ctx(t), spec, opts)
		if err != nil {
			t.Fatalf("%d connections: %v", conns, err)
		}
		if res.Path != spec.Path || res.Size != f.Size() || res.SHA256 != f.SHA256() {
			t.Fatalf("%d connections: result %+v", conns, res)
		}
		if err := f.Verify(spec.Path); err != nil {
			t.Fatal(err)
		}
		chunks := int((f.Size() + 8*mib - 1) / (8 * mib))
		if counter.most > min(conns, chunks) {
			t.Errorf("%d connections asked for: %d at once, more than %d", conns, counter.most, min(conns, chunks))
		}
		if _, err := os.Stat(PartPath(spec.Path)); !os.IsNotExist(err) {
			t.Error("the .part is left")
		}
		if _, err := os.Stat(ResumePath(spec.Path)); !os.IsNotExist(err) {
			t.Error("the resume file is left")
		}
		_ = last
	}
}

func TestEveryChunkRequestAsksForItsPartOfThisVersion(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	f := r.s.Add("m.bin", 20*mib)
	if _, err := Run(ctx(t), r.spec(f, 4), r.opts); err != nil {
		t.Fatal(err)
	}
	for _, q := range r.s.Requests() {
		if !strings.HasPrefix(q.Header.Get("Range"), "bytes=") || q.Header.Get("If-Range") != f.ETag() || q.Header.Get("Accept-Encoding") != "identity" {
			t.Fatalf("a chunk request without Range, If-Range or identity encoding: %v", q.Header)
		}
	}
}

// interrupt runs a transfer of f until a third of it has come, then stops
// it as Pause does, and answers how much the resume file holds. It goes by
// the transfer's progress, not by reading the resume file meanwhile: on
// Windows a file open for reading can't be replaced, so that would hold up
// the checkpoints it waits for.
func interrupt(t *testing.T, r *rig, f *testserver.File, spec Spec) int64 {
	t.Helper()
	// Each request stalls half way through its chunk, so the transfer can't
	// end before the pause, however late a busy runner reports progress:
	// with the rate alone, a Windows runner fetched the whole file first
	// (#124).
	f.Set(func(b *testserver.Behaviour) { b.Rate, b.StallAfter = 2*mib, chunkSize(spec.Size)/2 })
	c, cancel := context.WithCancelCause(ctx(t))
	paused := errors.New("paused")
	opts := r.opts
	opts.Progress = func(p Progress) {
		if p.Done >= spec.Size/3 {
			cancel(paused)
		}
	}
	if _, err := Run(c, spec, opts); !errors.Is(err, paused) {
		t.Fatalf("a paused transfer ended with %v", err)
	}
	f.Set(func(b *testserver.Behaviour) { b.Rate, b.StallAfter = 0, 0 })
	res, err := readResume(ResumePath(spec.Path))
	if err != nil || res == nil {
		t.Fatalf("no resume file after a pause: %v", err)
	}
	var n int64
	for _, s := range res.Spans {
		if s.Done {
			n += s.End - s.Start
		}
	}
	return n
}

func TestResumesFromTheResumeFile(t *testing.T) {
	if testing.Short() {
		t.Skip("downloads over loopback for seconds")
	}
	t.Parallel()
	r := newRig(t)
	f := r.s.Add("resume.gguf", 64*mib)
	spec := r.spec(f, 8)
	spec.SHA256 = f.SHA256()
	spec.Identity = `{"url":"` + r.s.URL(f.Name) + `?token=hf_secretsecretsecretsecret"}`
	had := interrupt(t, r, f, spec)
	// The resume file names the identity by its hash: no token is kept.
	if b, err := os.ReadFile(ResumePath(spec.Path)); err != nil {
		t.Fatal(err)
	} else if strings.Contains(string(b), "secret") || strings.Contains(string(b), "token") {
		t.Fatalf("the resume file holds the link's token: %s", b)
	}
	before := f.Stats().Bytes
	if _, err := Run(ctx(t), spec, r.opts); err != nil {
		t.Fatal(err)
	}
	if err := f.Verify(spec.Path); err != nil {
		t.Fatal(err)
	}
	if again := f.Stats().Bytes - before; again > spec.Size-had+8*mib {
		t.Fatalf("resumed with %d of %d bytes on disk, yet fetched %d again", had, spec.Size, again)
	}
}

// A partial file says whose it is from the first: its resume file is written
// as it is made, claiming none of the file, so one that ends before its first
// checkpoint (a first sync that fails, a kill in its first seconds) is still
// its download's, to carry on from, to remove at Cancel, and never another's
// to take. Where the resume file can't be written, no partial file is left
// (docs/spec.md, § 4 "Resume"). On the bubble's clock, with the real timings.
func TestAPartialFileSaysWhoseItIsFromTheFirst(t *testing.T) {
	t.Parallel()
	const size = 32 * mib
	// A mebibyte a second.
	client := clientFunc(func(req *http.Request) (*http.Response, error) {
		from, to := asked(req)
		return part(req, size, &trickle{ctx: req.Context(), left: to - from + 1, piece: mib, every: time.Second}), nil
	})
	specIn := func(dir string) Spec {
		return Spec{Path: filepath.Join(dir, "first.bin"), Identity: `{"url":"https://files.example/first.bin"}`,
			Size: size, ETag: `"v1"`, Ranges: true, Connections: 1, Source: direct{url: "https://files.example/first.bin"}}
	}
	t.Run("a first sync that fails", func(t *testing.T) {
		dir := t.TempDir()
		synctest.Test(t, func(t *testing.T) {
			spec := specIn(dir)
			opts := Options{Client: client}
			opts.flush = func(f *os.File) error { return &os.PathError{Op: "sync", Path: f.Name(), Err: syscall.EIO} }
			if _, err := Run(t.Context(), spec, opts); !apperr.Is(err, CodeDisk) {
				t.Fatalf("Run = %v, want a disk failure", err)
			}
			if !Resumes(spec.Path, spec.Identity) {
				t.Fatalf("nothing says whose the partial file is: %v left", left(t, dir))
			}
			if n := Carried(spec); n != 0 {
				t.Errorf("the resume file claims %d bytes, none of them synced", n)
			}
			// Its next try carries on in the same partial file: none is set aside.
			if _, err := Run(t.Context(), spec, Options{Client: client}); err != nil {
				t.Fatalf("the next try: %v", err)
			}
			if names := left(t, dir); !slices.Equal(names, []string{"first.bin"}) {
				t.Errorf("after the next try the folder holds %v", names)
			}
		})
	})
	t.Run("stopped as it starts", func(t *testing.T) {
		dir := t.TempDir()
		spec := specIn(dir)
		at := make(chan struct{})
		c, cancel := context.WithCancelCause(t.Context())
		stopped := errors.New("stopped")
		go func() { <-at; cancel(stopped) }()
		opts := Options{Client: clientFunc(func(req *http.Request) (*http.Response, error) {
			// The partial file is made by now, and no checkpoint has come.
			if !Resumes(spec.Path, spec.Identity) {
				t.Errorf("at the first request nothing says whose the partial file is: %v there", left(t, dir))
			}
			close(at)
			<-req.Context().Done()
			return nil, context.Cause(req.Context())
		})}
		if _, err := Run(c, spec, opts); !errors.Is(err, stopped) {
			t.Fatalf("Run = %v", err)
		}
	})
	t.Run("a resume file that can't be written leaves no partial file", func(t *testing.T) {
		dir := t.TempDir()
		spec := specIn(dir)
		// A folder at the resume file's name: nothing is written over it.
		if err := os.Mkdir(ResumePath(spec.Path), 0o755); err != nil {
			t.Fatal(err)
		}
		sent := 0
		opts := Options{Client: clientFunc(func(req *http.Request) (*http.Response, error) {
			sent++
			return refuse(req, http.StatusRequestedRangeNotSatisfiable, nil), nil
		})}
		if _, err := Run(t.Context(), spec, opts); !apperr.Is(err, CodeDisk) || sent != 0 {
			t.Fatalf("Run = %v after %d requests, want a disk failure before any", err, sent)
		}
		if _, err := os.Stat(PartPath(spec.Path)); !os.IsNotExist(err) {
			t.Errorf("a partial file is left that nothing names: %v", left(t, dir))
		}
	})
	t.Run("before it is given its size", func(t *testing.T) {
		dir := t.TempDir()
		spec := specIn(dir)
		// The resume file is there before the partial file is; a partial
		// file that can't be made full length leaves neither.
		opts := Options{Client: client, Allocate: func(*os.File, int64) (bool, error) {
			if !Resumes(spec.Path, spec.Identity) {
				t.Errorf("the partial file was made before anything said whose it is: %v there", left(t, dir))
			}
			return false, &os.PathError{Op: "truncate", Path: PartPath(spec.Path), Err: syscall.ENOSPC}
		}}
		if _, err := Run(t.Context(), spec, opts); !apperr.Is(err, CodeNoSpace) {
			t.Fatalf("Run = %v, want no space", err)
		}
		if names := left(t, dir); len(names) != 0 {
			t.Errorf("after a partial file that couldn't be made the folder holds %v", names)
		}
	})
	t.Run("a resume file whose partial file was never made", func(t *testing.T) {
		dir := t.TempDir()
		synctest.Test(t, func(t *testing.T) {
			spec := specIn(dir)
			// As a kill between the two leaves it.
			tr := &transfer{spec: spec, resume: ResumePath(spec.Path)}
			if err := tr.saveResume(unwritten(spec.Size)); err != nil {
				t.Fatal(err)
			}
			if _, err := Run(t.Context(), spec, Options{Client: client}); err != nil {
				t.Fatal(err)
			}
			if names := left(t, dir); !slices.Equal(names, []string{"first.bin"}) {
				t.Errorf("the folder holds %v", names)
			}
		})
	})
}

// The resume file is written before the partial file is made, whichever way
// the file comes, so a kill between the two leaves no partial file without
// it; and a partial file that can't be made leaves no resume file either.
func TestTheResumeFileIsThereBeforeThePartialFileIsMade(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		ranges bool
	}{
		{"a file that comes in chunks", true},
		{"a file that comes whole", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			spec := Spec{Path: filepath.Join(dir, "order.bin"), Identity: `{"url":"https://files.example/order.bin"}`,
				Size: 8 * mib, ETag: `"v1"`, Ranges: tc.ranges, Connections: 1, Source: direct{url: "https://files.example/order.bin"}}
			sent, made := 0, 0
			opts := Options{Client: clientFunc(func(req *http.Request) (*http.Response, error) {
				sent++
				return refuse(req, http.StatusServiceUnavailable, nil), nil
			})}
			opts.make = func(name string) (*os.File, error) {
				made++
				if name != PartPath(spec.Path) || exists(name) {
					t.Errorf("asked to make %s, there already: %v", name, exists(name))
				}
				if !Resumes(spec.Path, spec.Identity) {
					t.Errorf("the partial file is made with nothing yet saying whose it is: %v there", left(t, dir))
				}
				return nil, &os.PathError{Op: "open", Path: name, Err: syscall.EACCES}
			}
			if _, err := Run(t.Context(), spec, opts); !apperr.Is(err, CodeDisk) || made != 1 || sent != 0 {
				t.Fatalf("Run = %v after %d partial files and %d requests, want a disk failure at the one, before any request", err, made, sent)
			}
			if names := left(t, dir); len(names) != 0 {
				t.Errorf("a partial file that couldn't be made leaves %v", names)
			}
		})
	}
}

// A partial file that won't be removed (open in another app, on Windows)
// keeps the file that says whose it is.
func TestAPartialFileThatWontGoKeepsItsResumeFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "held.bin")
	tr := &transfer{spec: Spec{Path: path, Identity: "held", Size: 8}, part: PartPath(path), resume: ResumePath(path),
		log: slog.New(slog.DiscardHandler)}
	// A folder with a file in it stands in for one that can't be removed.
	if err := os.MkdirAll(filepath.Join(tr.part, "held"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := tr.saveResume(unwritten(8)); err != nil {
		t.Fatal(err)
	}
	tr.drop()
	if !Resumes(path, "held") {
		t.Fatalf("the partial file stayed without its resume file: %v left", left(t, dir))
	}
	if err := os.RemoveAll(tr.part); err != nil {
		t.Fatal(err)
	}
	tr.drop()
	if names := left(t, dir); len(names) != 0 {
		t.Errorf("with the partial file gone, %v is left", names)
	}
}

// A file that comes whole (no ranges, or no size) has a partial file too,
// and it is no more without its resume file than one that comes in chunks:
// from the first, claiming none of it, and gone with it at a stop.
func TestAFileThatComesWholeSaysWhoseItsPartialFileIs(t *testing.T) {
	t.Parallel()
	data := bytes.Repeat([]byte("moon"), 1<<10)
	for _, tc := range []struct {
		name string
		size int64
	}{
		{"of a known size", int64(len(data))},
		{"of no known size", -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			spec := Spec{Path: filepath.Join(dir, "whole.bin"), Identity: `{"url":"https://files.example/whole.bin"}`,
				Size: tc.size, Connections: 1, Source: direct{url: "https://files.example/whole.bin"}}
			c, cancel := context.WithCancelCause(t.Context())
			stopped := errors.New("stopped")
			opts := Options{Client: clientFunc(func(req *http.Request) (*http.Response, error) {
				if !exists(PartPath(spec.Path)) || !Resumes(spec.Path, spec.Identity) {
					t.Errorf("at the first request nothing says whose the partial file is: %v there", left(t, dir))
				}
				if slices.ContainsFunc(ReadChunks(spec.Path), func(c Chunk) bool { return c.Done > 0 }) {
					t.Errorf("the resume file claims bytes: %+v", ReadChunks(spec.Path))
				}
				cancel(stopped)
				return nil, context.Cause(req.Context())
			})}
			if _, err := Run(c, spec, opts); !errors.Is(err, stopped) {
				t.Fatalf("Run = %v", err)
			}
			if names := left(t, dir); len(names) != 0 {
				t.Errorf("stopped, it leaves %v", names)
			}

			// Left by a kill, the two are its own: it starts over at its
			// name, what was there set aside.
			if err := os.WriteFile(PartPath(spec.Path), data[:100], 0o644); err != nil {
				t.Fatal(err)
			}
			tr := &transfer{spec: spec, resume: ResumePath(spec.Path)}
			if err := tr.saveResume(unwritten(spec.Size)); err != nil {
				t.Fatal(err)
			}
			opts = Options{Client: clientFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, ContentLength: int64(len(data)),
					Body: io.NopCloser(bytes.NewReader(data)), Request: req}, nil
			})}
			if _, err := Run(t.Context(), spec, opts); err != nil {
				t.Fatal(err)
			}
			if names := left(t, dir); !slices.Equal(names, []string{"whole.bin", "whole.bin.part.stale"}) {
				t.Errorf("done, the folder holds %v", names)
			}
			if got, _ := os.ReadFile(spec.Path); !bytes.Equal(got, data) {
				t.Errorf("the file holds %d bytes, not the %d sent", len(got), len(data))
			}
		})
	}
}

// A checkpoint whose sync fails ends the download as a disk failure, and no
// resume file is written after it, at the stop either: the system reports a
// failed write once for an open file, so the syncs after it pass whatever
// became of the bytes, and a resume file written then would claim bytes that
// may not be on the disk (docs/spec.md, § 4 "Resume"). On the bubble's
// clock, with the real timings.
func TestAFailedSyncEndsTheDownloadAtItsLastGoodCheckpoint(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		const size = 32 * mib
		spec := Spec{Path: filepath.Join(dir, "unsynced.bin"), Identity: `{"url":"https://files.example/unsynced.bin"}`,
			Size: size, Ranges: true, Connections: 1, Source: direct{url: "https://files.example/unsynced.bin"}}
		// A mebibyte a second: about 5 by the first checkpoint, 10 by the second.
		opts := Options{Client: clientFunc(func(req *http.Request) (*http.Response, error) {
			from, to := asked(req)
			return part(req, size, &trickle{ctx: req.Context(), left: to - from + 1, piece: mib, every: time.Second}), nil
		})}
		// The second sync fails, and those after it pass, as a real disk's do.
		var syncs int
		var good []byte // the resume file as the failed sync found it: the last good checkpoint's
		opts.flush = func(f *os.File) error {
			if syncs++; syncs == 2 {
				good, _ = os.ReadFile(ResumePath(spec.Path))
				return &os.PathError{Op: "sync", Path: f.Name(), Err: syscall.EIO}
			}
			return f.Sync()
		}
		_, err := Run(t.Context(), spec, opts)
		if !apperr.Is(err, CodeDisk) || Final(err) {
			t.Fatalf("Run = %v after %d syncs, want a disk failure that tries again", err, syncs)
		}
		if _, err := os.Stat(spec.Path); !os.IsNotExist(err) {
			t.Errorf("the file was placed: %v", err)
		}
		now, err := os.ReadFile(ResumePath(spec.Path))
		if err != nil || len(good) == 0 || !bytes.Equal(now, good) {
			t.Fatalf("the resume file was written after the failed sync (%v):\n%s\nat the last good checkpoint:\n%s", err, now, good)
		}
		res, err := readResume(ResumePath(spec.Path))
		if err != nil {
			t.Fatal(err)
		}
		var done int64
		for _, s := range res.Spans {
			if s.Done {
				done += s.End - s.Start
			}
		}
		if done == 0 || done > 5*mib {
			t.Errorf("the resume file claims %d bytes; 5 MiB at most were written by the last good sync", done)
		}
	})
}

// On a drive without sparse files (FAT32, exFAT) the partial file is only as
// long as what has been written; it still carries on.
func TestResumesOnADriveWithoutSparseFiles(t *testing.T) {
	if testing.Short() {
		t.Skip("downloads over loopback for seconds")
	}
	t.Parallel()
	r := newRig(t)
	r.opts.Allocate = func(*os.File, int64) (bool, error) { return false, nil }
	f := r.s.Add("resume.gguf", 64*mib)
	spec := r.spec(f, 8)
	spec.SHA256 = f.SHA256()
	had := interrupt(t, r, f, spec)
	if fi, err := os.Stat(PartPath(spec.Path)); err != nil || fi.Size() >= spec.Size {
		t.Fatalf("the partial file is %v long (%v); this test needs it short", fi.Size(), err)
	}
	before := f.Stats().Bytes
	if _, err := Run(ctx(t), spec, r.opts); err != nil {
		t.Fatal(err)
	}
	if err := f.Verify(spec.Path); err != nil {
		t.Fatal(err)
	}
	if again := f.Stats().Bytes - before; again > spec.Size-had+8*mib {
		t.Fatalf("resumed with %d of %d bytes on disk, yet fetched %d again", had, spec.Size, again)
	}
	if got := left(t, r.dir); len(got) != 1 {
		t.Fatalf("left beside it: %v", got)
	}
}

func TestAPartialFileThatIsntThisOneIsKeptAside(t *testing.T) {
	if testing.Short() {
		t.Skip("downloads over loopback for seconds")
	}
	t.Parallel()
	for _, tc := range []struct {
		name   string
		change func(*testserver.File, *Spec)
	}{
		{"a new ETag and size on the server", func(f *testserver.File, s *Spec) {
			f.Change(40 * mib)
			s.Size, s.ETag, s.SHA256 = f.Size(), f.ETag(), f.SHA256()
		}},
		{"another download's identity", func(f *testserver.File, s *Spec) { s.Identity = `{"url":"https://elsewhere/x"}` }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			f := r.s.Add("model.safetensors", 48*mib)
			spec := r.spec(f, 4)
			interrupt(t, r, f, spec)
			tc.change(f, &spec)
			if _, err := Run(ctx(t), spec, r.opts); err != nil {
				t.Fatal(err)
			}
			if err := f.Verify(spec.Path); err != nil {
				t.Fatal(err)
			}
			if got := left(t, r.dir); len(got) != 2 || got[1] != "model.safetensors.part.stale" {
				t.Fatalf("the folder holds %v; want the file and the old partial kept aside", got)
			}
		})
	}
}

// A partial file its resume file fits, but that can't be opened now (held
// by another app without sharing, read-only), is a disk's failure, which
// passes: it stays as it is for the next try, not set aside for a fresh
// start that would drop what it holds.
func TestAPartialFileThatCantBeOpenedStaysAsItIs(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	f := r.s.Add("held.safetensors", 4*mib)
	spec := r.spec(f, 1)
	half := spec.Size / 2
	if err := writeResume(ResumePath(spec.Path), resume{Format: resumeFormat, Identity: identityHash(spec.Identity), Size: spec.Size,
		ETag: spec.ETag, Spans: []span{{0, half, true}, {half, spec.Size, false}}}); err != nil {
		t.Fatal(err)
	}
	// A folder in its place can't be opened to write, as a held file can't.
	if err := os.MkdirAll(filepath.Join(PartPath(spec.Path), "in the way"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := Run(ctx(t), spec, r.opts)
	if !apperr.Is(err, CodeDisk) {
		t.Fatalf("Run = %v, want a disk's failure", err)
	}
	if got := left(t, r.dir); !slices.Equal(got, []string{"held.safetensors.part", "held.safetensors.part.json"}) {
		t.Fatalf("the folder holds %v; want the partial file and its resume file as they were", got)
	}
}

// A whole file of a known size whose body, sent with no length, runs past
// it has changed on the server: it stops at the first byte too many, not at
// the body's end, which may never come before the drive is full.
func TestAWholeFileLongerThanItsSizeHasChanged(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	f := r.s.Add("longer.safetensors", 3*mib)
	f.Set(func(b *testserver.Behaviour) { b.NoLength = true })
	spec := r.spec(f, 1)
	spec.Size, spec.Ranges, spec.ETag = 2*mib, false, ""
	_, err := Run(ctx(t), spec, r.opts)
	if !apperr.Is(err, CodeChanged) {
		t.Fatalf("Run = %v, want the file changed", err)
	}
	if st := f.Stats(); st.Requests != 1 {
		t.Fatalf("asked %d times", st.Requests)
	}
	if got := left(t, r.dir); len(got) != 0 {
		t.Fatalf("left %v", got)
	}
}

func TestUnverifiedPartialIsKeptAside(t *testing.T) {
	r := newRig(t)
	f := r.s.Add("changed.bin", 2*mib)
	f.Set(func(b *testserver.Behaviour) { b.NoETag = true })
	spec := r.spec(f, 2)
	spec.ETag = ""
	part := PartPath(spec.Path)
	if err := os.WriteFile(part, make([]byte, spec.Size), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeResume(ResumePath(spec.Path), resume{Format: resumeFormat, Identity: identityHash(spec.Identity),
		Size: spec.Size, Spans: []span{{0, mib, true}, {mib, spec.Size, false}}}); err != nil {
		t.Fatal(err)
	}
	if got := Carried(spec); got != 0 {
		t.Fatalf("carried %d unverified bytes", got)
	}
	if _, err := Run(ctx(t), spec, r.opts); err != nil {
		t.Fatal(err)
	}
	if err := f.Verify(spec.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(part + ".stale"); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyResumeNeedsAStrongTag(t *testing.T) {
	spec := Spec{Identity: "url", Size: 2, SHA256: "aa"}
	r := resume{Format: 1, Identity: identityHash(spec.Identity), Size: spec.Size,
		SHA256: "aa", Spans: []span{{0, 1, true}, {1, 2, false}}}
	if r.fits(spec) {
		t.Fatal("trusted a possibly cached hash from format 1")
	}
	r.ETag, spec.ETag = `"v1"`, `"v1"`
	if !r.fits(spec) {
		t.Fatal("discarded a format 1 partial with a matching strong tag")
	}
}

func TestResumeFitsRequiresSharedValidator(t *testing.T) {
	for _, tt := range []struct {
		name                             string
		oldTag, newTag, oldHash, newHash string
		want                             bool
	}{
		{"both missing", "", "", "", "", false},
		{"no shared validator", "v1", "", "", "aa", false},
		{"same tag", `"v1"`, `"v1"`, "", "aa", true},
		{"opaque tag", `"v1"`, `"V1"`, "", "", false},
		{"unquoted", "unknown", "unknown", "", "", false},
		{"wildcard", "*", "*", "", "", false},
		{"weak", `W/"v1"`, `W/"v1"`, "", "", false},
		{"invalid space", `"a b"`, `"a b"`, "", "", false},
		{"same hash", "v1", "", "AA", "aa", true},
		{"tag conflict", `"v1"`, `"v2"`, "aa", "aa", false},
		{"hash conflict", `"v1"`, `"v1"`, "aa", "bb", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			spec := Spec{Identity: "url", Size: 2, ETag: tt.newTag, SHA256: tt.newHash}
			r := resume{Format: resumeFormat, Identity: identityHash(spec.Identity), Size: spec.Size,
				ETag: tt.oldTag, SHA256: tt.oldHash, Spans: []span{{0, 1, true}, {1, 2, false}}}
			if got := r.fits(spec); got != tt.want {
				t.Fatalf("fits = %v, want %v", got, tt.want)
			}
		})
	}
}

// A file changed upstream at the same size, from a server that sends no
// ETag, is told apart by its hash: the partial file is never carried on into
// a mix of the two.
func TestAPartialFileOfAnotherHashIsKeptAside(t *testing.T) {
	if testing.Short() {
		t.Skip("downloads over loopback for seconds")
	}
	t.Parallel()
	r := newRig(t)
	f := r.s.Add("retrained.safetensors", 48*mib)
	f.Set(func(b *testserver.Behaviour) { b.NoETag = true })
	spec := r.spec(f, 4)
	spec.ETag, spec.SHA256 = "", f.SHA256()
	interrupt(t, r, f, spec)
	f.Change(48 * mib)
	spec.SHA256 = strings.ToUpper(f.SHA256()) // a service may give it in capitals
	if _, err := Run(ctx(t), spec, r.opts); err != nil {
		t.Fatal(err)
	}
	if err := f.Verify(spec.Path); err != nil {
		t.Fatal(err)
	}
	if got := left(t, r.dir); len(got) != 2 || got[1] != "retrained.safetensors.part.stale" {
		t.Fatalf("the folder holds %v; want the file and the old partial kept aside", got)
	}
}

func TestAWrongHashKeepsTheDataAside(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	f := r.s.Add("bad.safetensors", 10*mib)
	f.Set(func(b *testserver.Behaviour) { b.CorruptAt = 5 * mib })
	spec := r.spec(f, 2)
	spec.SHA256 = f.SHA256() // the real file's; the server sends a flipped byte
	_, err := Run(ctx(t), spec, r.opts)
	if !apperr.Is(err, CodeHashMismatch) || !Final(err) {
		t.Fatalf("Run = %v, want a final hash_mismatch", err)
	}
	if got := left(t, r.dir); len(got) != 1 || got[0] != "bad.safetensors.part.corrupt" {
		t.Fatalf("the folder holds %v", got)
	}
}

func TestTheFinishedFileNeverReplacesAnother(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	f := r.s.Add("taken.safetensors", 10*mib)
	spec := r.spec(f, 2)
	if err := os.WriteFile(spec.Path, []byte("someone else's"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Run(ctx(t), spec, r.opts)
	if !apperr.Is(err, CodeNameTaken) || res.Path != PartPath(spec.Path) || res.SHA256 == "" {
		t.Fatalf("Run = %+v, %v; want name_taken with the finished partial", res, err)
	}
	if b, _ := os.ReadFile(spec.Path); string(b) != "someone else's" {
		t.Fatal("the file already there was changed")
	}
	other := filepath.Join(r.dir, "taken-2.safetensors")
	if err := Place(res.Path, other); err != nil {
		t.Fatal(err)
	}
	if err := f.Verify(other); err != nil {
		t.Fatal(err)
	}
	if got := left(t, r.dir); len(got) != 2 {
		t.Fatalf("the folder holds %v", got)
	}
}

// A size is the server's word, and a file over MaxSize is refused before
// anything is made for it, for good: no partial file of that length, no
// chunk table for it, no request (docs/spec.md, § 4 "One file").
func TestAFileNoDriveCouldHoldIsRefusedBeforeAnythingIsMade(t *testing.T) {
	t.Parallel()
	if err := TooLarge(MaxSize); err != nil {
		t.Fatalf("a file of MaxSize: %v", err)
	}
	for _, tc := range []struct {
		name   string
		size   int64
		ranges bool
	}{
		{"a byte over, in ranges", MaxSize + 1, true},
		{"a byte over, whole", MaxSize + 1, false},
		{"the largest number, in ranges", math.MaxInt64, true},
		{"the largest number, whole", math.MaxInt64, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			sent := 0
			c := clientFunc(func(req *http.Request) (*http.Response, error) {
				sent++
				return refuse(req, http.StatusRequestedRangeNotSatisfiable, nil), nil
			})
			spec := Spec{Path: filepath.Join(dir, "huge.bin"), Identity: `{"url":"https://files.example/huge.bin"}`,
				Size: tc.size, Ranges: tc.ranges, Connections: 1, Source: direct{url: "https://files.example/huge.bin"}}
			// A drive that would take any length, as some do: nothing is asked of it.
			allocated := false
			opts := Options{Client: c, Allocate: func(*os.File, int64) (bool, error) { allocated = true; return true, nil }}
			_, err := Run(t.Context(), spec, opts)
			if !apperr.Is(err, CodeTooLarge) || !Final(err) {
				t.Errorf("Run = %v, want it refused for good as too large", err)
			}
			if names := left(t, dir); sent != 0 || allocated || len(names) != 0 {
				t.Errorf("%d requests sent, allocated %v, and %v left in the folder", sent, allocated, names)
			}
		})
	}
}

func TestAFileOfUnknownSizeComesWhole(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	f := r.s.Add("whole.bin", 3*mib)
	f.Set(func(b *testserver.Behaviour) { b.NoLength = true })
	spec := r.spec(f, 16)
	spec.Size, spec.Ranges = -1, false
	res, err := Run(ctx(t), spec, r.opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Verify(spec.Path); err != nil || res.SHA256 != f.SHA256() {
		t.Fatalf("%v; SHA256 %s", err, res.SHA256)
	}
	if st := f.Stats(); st.MaxConns != 1 || st.Ranges[0] != "" {
		t.Fatalf("a file of unknown size: %+v", st)
	}
}

// A file of unknown size whose answer is cut off is never taken for the
// whole file.
func TestAWholeFileCutOffIsNeverPlaced(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.opts.MaxAttempts = 3
	f := r.s.Add("cut.bin", 3*mib)
	f.Set(func(b *testserver.Behaviour) { b.NoLength, b.DropAfter = true, 1*mib })
	spec := r.spec(f, 1)
	spec.Size, spec.Ranges = -1, false
	if _, err := Run(ctx(t), spec, r.opts); !apperr.Is(err, CodeKeptFailing) {
		t.Fatalf("Run = %v", err)
	}
	if _, err := os.Stat(spec.Path); !os.IsNotExist(err) {
		t.Fatal("a cut-off file was put in place")
	}
	f.Set(func(b *testserver.Behaviour) { b.DropAfter = 0 })
	if _, err := Run(ctx(t), spec, r.opts); err != nil {
		t.Fatal(err)
	}
	if err := f.Verify(spec.Path); err != nil {
		t.Fatal(err)
	}
}

// A whole read whose server stops sending is cut off once it is idle, and
// tried again like one that ends early, not held for good.
func TestAWholeReadThatStallsIsTriedAgain(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.opts.Idle, r.opts.MaxAttempts = 300*time.Millisecond, 3
	f := r.s.Add("stalls.bin", 3*mib)
	f.Set(func(b *testserver.Behaviour) { b.NoLength, b.StallAfter = true, 1*mib })
	spec := r.spec(f, 1)
	spec.Size, spec.Ranges = -1, false
	c, cancel := context.WithTimeout(ctx(t), 20*time.Second)
	defer cancel()
	if _, err := Run(c, spec, r.opts); !apperr.Is(err, CodeKeptFailing) {
		t.Fatalf("Run = %v", err)
	}
	if st := f.Stats(); st.Requests != 3 {
		t.Fatalf("%d requests; want one for each of the 3 attempts", st.Requests)
	}
}

// endsOnStop is a client whose bodies end in io.EOF once their request is
// stopped, as net/http's now and then do: a read cut off looks like the end.
type endsOnStop struct{ Client }

func (c endsOnStop) Do(req *http.Request) (*http.Response, error) {
	resp, err := c.Client.Do(req)
	if err == nil {
		resp.Body = endsBody{resp.Body, req.Context()}
	}
	return resp, err
}

type endsBody struct {
	io.ReadCloser
	ctx context.Context
}

func (b endsBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && b.ctx.Err() != nil {
		err = io.EOF
	}
	return n, err
}

// A whole read stopped by its caller (a pause, a cancel, the app stopping)
// that ends in io.EOF is no whole file: with no size and no hash to judge it
// by, it would be placed.
func TestAWholeReadStoppedIsNotPlaced(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.opts.Client = endsOnStop{r.opts.Client}
	f := r.s.Add("stopped.bin", 3*mib)
	f.Set(func(b *testserver.Behaviour) { b.NoLength, b.StallAfter = true, 1*mib })
	spec := r.spec(f, 1)
	spec.Size, spec.Ranges, spec.SHA256, spec.CheckHash = -1, false, "", false
	c, cancel := context.WithCancel(ctx(t))
	defer cancel()
	time.AfterFunc(time.Second, cancel)
	if _, err := Run(c, spec, r.opts); err == nil {
		t.Fatal("Run placed a file stopped partway")
	}
	if _, err := os.Stat(spec.Path); err == nil {
		t.Fatal("the part that came is in the file's place")
	}
}

func TestSignedLinksFromAService(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	f := r.s.Add("signed.gguf", 24*mib)
	asked := 0
	spec := r.spec(f, 4)
	spec.Source = signed{s: r.s, name: f.Name, client: r.opts.Client, asked: &asked}
	if _, err := Run(ctx(t), spec, r.opts); err != nil {
		t.Fatal(err)
	}
	if err := f.Verify(spec.Path); err != nil {
		t.Fatal(err)
	}
	if asked != 1 {
		t.Fatalf("the service was asked for a link %d times; every connection should share one", asked)
	}
}

func TestResumesKnowsItsOwnPartialFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "a.safetensors")
	const mine, theirs = `{"url":"https://x/a"}`, `{"url":"https://y/a"}`
	if Resumes(path, mine) {
		t.Fatal("no partial file at all")
	}
	if err := writeResume(ResumePath(path), resume{Format: resumeFormat, Identity: identityHash(mine), Size: 10, Spans: []span{{0, 10, false}}}); err != nil {
		t.Fatal(err)
	}
	if !Resumes(path, mine) || Resumes(path, theirs) {
		t.Fatal("Resumes names the wrong download")
	}
}

// A finished file is logged once, by the queue, with its note: the
// transfer's own line is a detail below Info, so the Log doesn't show a
// download done twice.
func TestAFinishedFileIsNotLoggedDoneHere(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	f := r.s.Add("logged.safetensors", 3*mib)
	var buf bytes.Buffer
	opts := r.opts
	opts.Log = slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if _, err := Run(ctx(t), r.spec(f, 2), opts); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "done") {
		t.Errorf("the transfer logged the download done at Info:\n%s", buf.String())
	}
}
