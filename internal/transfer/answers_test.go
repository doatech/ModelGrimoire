package transfer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/testserver"
)

// counted is a Source that counts how often it is asked.
type counted struct {
	Source
	n *atomic.Int32
}

func (c counted) Link(ctx context.Context) (Link, error) {
	c.n.Add(1)
	return c.Source.Link(ctx)
}

// Each row of spec § 4, "What the server's answer means".
func TestWhatTheServersAnswerMeans(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		conns int
		setup func(*testserver.File, *Spec)
		code  apperr.Code // "" when the download goes through
		links int32       // at least this many links fetched
	}{
		{"206 from where it was asked", 4, nil, "", 1},
		{"206 with a total other than the known size: the file changed", 1, func(f *testserver.File, s *Spec) {
			f.Set(func(b *testserver.Behaviour) { b.NoETag = true })
			s.ETag = ""
			f.Change(s.Size + 10)
		}, CodeChanged, 1},
		{"200 to a part: nothing written, a fresh link, then whole", 4, func(f *testserver.File, s *Spec) {
			f.Set(func(b *testserver.Behaviour) { b.NoRanges = true })
		}, "", 2},
		{"a web page: stop", 2, func(f *testserver.File, s *Spec) {
			f.Set(func(b *testserver.Behaviour) { b.HTML = true })
		}, CodeWebPage, 1},
		{"a web page with an error status goes by its status: try again", 1, func(f *testserver.File, s *Spec) {
			f.Fail(1, testserver.Fault{Status: 503, Header: map[string]string{"Content-Type": "text/html; charset=utf-8"}})
		}, "", 1},
		{"403: the signature expired, a fresh link", 1, func(f *testserver.File, s *Spec) {
			f.Fail(1, testserver.Fault{Status: 403})
		}, "", 2},
		{"401 to a fresh link too: denied", 1, func(f *testserver.File, s *Spec) {
			f.Fail(5, testserver.Fault{Status: 401})
		}, CodeDenied, 2},
		{"404 once, then a fresh link works", 1, func(f *testserver.File, s *Spec) {
			f.Fail(1, testserver.Fault{Status: 404})
		}, "", 2},
		{"404 after a fresh link: gone", 1, func(f *testserver.File, s *Spec) {
			f.Fail(5, testserver.Fault{Status: 404})
		}, CodeGone, 2},
		{"408, 429 and 5xx: back off and try again", 1, func(f *testserver.File, s *Spec) {
			f.Fail(1, testserver.Fault{Status: 408})
			f.Fail(1, testserver.Fault{Status: 429})
			f.Fail(1, testserver.Fault{Status: 503})
		}, "", 1},
		{"416: stop", 1, func(f *testserver.File, s *Spec) {
			f.Fail(1, testserver.Fault{Status: 416})
		}, CodeRangeRefused, 1},
		{"a redirect: a fresh link, once", 1, func(f *testserver.File, s *Spec) {
			f.Fail(1, testserver.Fault{Status: 302, Header: map[string]string{"Location": "/elsewhere"}})
		}, "", 2},
		{"a second redirect: stop", 1, func(f *testserver.File, s *Spec) {
			f.Fail(2, testserver.Fault{Status: 302, Header: map[string]string{"Location": "/elsewhere"}})
		}, CodeRedirected, 2},
		{"a redirect to a whole file: a fresh link, once", 1, func(f *testserver.File, s *Spec) {
			s.Ranges = false
			f.Fail(1, testserver.Fault{Status: 302, Header: map[string]string{"Location": "/elsewhere"}})
		}, "", 2},
		{"a second redirect to a whole file: stop", 1, func(f *testserver.File, s *Spec) {
			s.Ranges = false
			f.Fail(2, testserver.Fault{Status: 302, Header: map[string]string{"Location": "/elsewhere"}})
		}, CodeRedirected, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			f := r.s.Add("answer.safetensors", 20*mib)
			spec := r.spec(f, tc.conns)
			spec.SHA256 = f.SHA256()
			if tc.setup != nil {
				tc.setup(f, &spec)
			}
			var asked atomic.Int32
			spec.Source = counted{spec.Source, &asked}
			_, err := Run(ctx(t), spec, r.opts)
			if tc.code == "" {
				if err != nil {
					t.Fatal(err)
				}
				if err := f.Verify(spec.Path); err != nil {
					t.Fatal(err)
				}
			} else if !apperr.Is(err, tc.code) {
				t.Fatalf("Run = %v, want %s", err, tc.code)
			}
			if asked.Load() < tc.links {
				t.Fatalf("%d links fetched, want at least %d", asked.Load(), tc.links)
			}
		})
	}
}

// A part that carries another strong ETag than the download's is of a file
// that changed, as a whole answer with one is: a server that passes over
// If-Range sends it all the same, and written it would splice two versions
// into one file. Only two strong tags are compared: a weak one, or none,
// says nothing either way (docs/spec.md, § 4 "What the server's answer
// means").
func TestAPartWithAnotherETagIsAChangedFile(t *testing.T) {
	t.Parallel()
	const size = 16 * mib // two chunks
	for _, tc := range []struct {
		name        string
		known, then string // the download's ETag, and the one on the parts after the first
		code        apperr.Code
	}{
		{"another strong tag: the file changed", `"version-a"`, `"version-b"`, CodeChanged},
		{"the same tag", `"version-a"`, `"version-a"`, ""},
		{"no tag on the part", `"version-a"`, "", ""},
		{"a weak tag on the part", `"version-a"`, `W/"version-b"`, ""},
		{"a strong tag where the download has none", "", `"version-b"`, ""},
		{"a strong tag where the download's is weak", `W/"version-a"`, `"version-b"`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var parts []int64 // where each part that was sent began
			c := clientFunc(func(req *http.Request) (*http.Response, error) {
				from, to := asked(req)
				mu.Lock()
				parts = append(parts, from)
				mu.Unlock()
				fill, etag := byte('a'), tc.known
				if from > 0 {
					fill, etag = 'b', tc.then
				}
				resp := part(req, size, io.NopCloser(bytes.NewReader(bytes.Repeat([]byte{fill}, int(to-from+1)))))
				if etag != "" {
					resp.Header.Set("ETag", etag)
				}
				return resp, nil
			})
			spec := Spec{Path: filepath.Join(t.TempDir(), "model.safetensors"), Identity: `{"url":"https://files.example/model.safetensors"}`,
				Size: size, ETag: tc.known, Ranges: true, Connections: 1, Source: direct{url: "https://files.example/model.safetensors"}}
			_, err := Run(t.Context(), spec, Options{Client: c})
			if tc.code == "" {
				if err != nil {
					t.Fatalf("Run = %v, want the download to finish as before", err)
				}
				if fi, err := os.Stat(spec.Path); err != nil || fi.Size() != size {
					t.Fatalf("the file: %v", err)
				}
				return
			}
			if !apperr.Is(err, tc.code) || !Final(err) {
				t.Fatalf("Run = %v, want %s", err, tc.code)
			}
			if _, err := os.Stat(spec.Path); !os.IsNotExist(err) {
				t.Errorf("a file of two versions was placed: %v", err)
			}
			// Nothing of the other version was written into the partial file.
			got, err := os.ReadFile(PartPath(spec.Path))
			if err != nil {
				t.Fatal(err)
			}
			if n := bytes.Count(got, []byte{'b'}); n != 0 {
				t.Errorf("%d bytes of the other version are in the partial file (parts sent from %v)", n, parts)
			}
		})
	}
}

// A fresh link that worked for a while and then expired is renewed again,
// not taken for one refused twice.
func TestARenewedLinkThatExpiresLaterIsRenewedAgain(t *testing.T) {
	if testing.Short() {
		t.Skip("downloads over loopback for seconds")
	}
	t.Parallel()
	r := newRig(t)
	f := r.s.Add("long.safetensors", 20*mib)
	f.Set(func(b *testserver.Behaviour) { b.Rate = 8 * mib })
	f.Fail(1, testserver.Fault{Status: 403}) // the first link has expired
	spec := r.spec(f, 1)
	var asked atomic.Int32
	spec.Source = counted{spec.Source, &asked}
	var once sync.Once
	r.opts.Progress = func(p Progress) {
		if p.Done > 0 {
			// The fresh link expires too, an hour later.
			once.Do(func() { f.Fail(1, testserver.Fault{Status: 403}) })
		}
	}
	if _, err := Run(ctx(t), spec, r.opts); err != nil {
		t.Fatal(err)
	}
	if err := f.Verify(spec.Path); err != nil {
		t.Fatal(err)
	}
	if n := asked.Load(); n < 3 {
		t.Fatalf("%d links fetched, want 3", n)
	}
}

// blip is a Source whose second link fails for a moment.
type blip struct {
	Source
	n *atomic.Int32
}

func (b blip) Link(ctx context.Context) (Link, error) {
	if b.n.Add(1) == 2 {
		return Link{}, apperr.New(apperr.ServiceError, "The server's answer couldn't be read.")
	}
	return b.Source.Link(ctx)
}

// A renewal that fails for a moment retries the chunk; it is no verdict.
func TestARenewalThatFailsForAMomentIsTriedAgain(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	f := r.s.Add("blip.safetensors", 4*mib)
	f.Fail(1, testserver.Fault{Status: 403})
	spec := r.spec(f, 1)
	var n atomic.Int32
	spec.Source = blip{spec.Source, &n}
	if _, err := Run(ctx(t), spec, r.opts); err != nil {
		t.Fatal(err)
	}
	if err := f.Verify(spec.Path); err != nil {
		t.Fatal(err)
	}
}

// oneBlip is a Source whose first link fails for a moment.
type oneBlip struct {
	Source
	n *atomic.Int32
}

func (b oneBlip) Link(ctx context.Context) (Link, error) {
	if b.n.Add(1) == 1 {
		return Link{}, apperr.New(apperr.Busy, "The service is busy.")
	}
	return b.Source.Link(ctx)
}

// A whole-file download rides out a link that can't be had for a moment, as
// one in chunks does; a link refused is still a verdict.
func TestAWholeFileWaitsOutALinkThatFailsForAMoment(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	f := r.s.Add("whole-blip.bin", 3*mib)
	f.Set(func(b *testserver.Behaviour) { b.NoRanges = true })
	spec := r.spec(f, 1)
	spec.Ranges = false
	var n atomic.Int32
	spec.Source = oneBlip{spec.Source, &n}
	if _, err := Run(ctx(t), spec, r.opts); err != nil {
		t.Fatal(err)
	}
	if err := f.Verify(spec.Path); err != nil {
		t.Fatal(err)
	}
	if got := n.Load(); got != 2 {
		t.Fatalf("%d links asked for, want 2", got)
	}

	denied := r.spec(r.s.Add("whole-denied.bin", mib), 1)
	denied.Ranges = false
	denied.Source = refused{}
	if _, err := Run(ctx(t), denied, r.opts); !apperr.Is(err, CodeDenied) {
		t.Fatalf("Run = %v, want the source's own denied", err)
	}
	if _, err := os.Stat(PartPath(denied.Path)); !os.IsNotExist(err) {
		t.Fatal("a refused download left its partial file")
	}
}

// refused is a Source the service won't give a link to.
type refused struct{}

func (refused) Link(context.Context) (Link, error) {
	return Link{}, apperr.New(CodeDenied, "The service refused access to the file.")
}

func TestRangesIgnoredAfterProgressStopTheDownload(t *testing.T) {
	if testing.Short() {
		t.Skip("downloads over loopback for seconds")
	}
	t.Parallel()
	r := newRig(t)
	f := r.s.Add("half.safetensors", 32*mib)
	spec := r.spec(f, 4)
	had := interrupt(t, r, f, spec)
	f.Set(func(b *testserver.Behaviour) { b.NoRanges = true })
	_, err := Run(ctx(t), spec, r.opts)
	if !apperr.Is(err, CodeNoRanges) || !Final(err) {
		t.Fatalf("Run = %v, want a final no_ranges", err)
	}
	// The partial file keeps what it had: a whole answer wrote nothing over it.
	res, _ := readResume(ResumePath(spec.Path))
	if res == nil {
		t.Fatal("the resume file went")
	}
	f.Set(func(b *testserver.Behaviour) { b.NoRanges = false })
	checkSpans(t, f, PartPath(spec.Path), res.Spans)
	if had == 0 {
		t.Fatal("nothing was on disk to keep")
	}
}

func TestTwentyAttemptsInARowWithoutProgressFail(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	f := r.s.Add("flaky.bin", 10*mib)
	f.Fail(30, testserver.Fault{Status: 500})
	_, err := Run(ctx(t), r.spec(f, 1), r.opts)
	if !apperr.Is(err, CodeKeptFailing) || Final(err) {
		t.Fatalf("Run = %v, want kept_failing, to be tried again later", err)
	}
	if st := f.Stats(); st.Requests != 20 {
		t.Fatalf("%d requests, want 20", st.Requests)
	}
}

func TestRetryAfterIsHonoured(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	f := r.s.Add("busy.bin", 10*mib)
	f.Fail(1, testserver.Fault{Status: 429, Header: map[string]string{"Retry-After": "1"}})
	began := time.Now()
	if _, err := Run(ctx(t), r.spec(f, 1), r.opts); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(began); d < time.Second {
		t.Fatalf("tried again after %v; the server asked for 1 s", d)
	}
}

func TestAServerThatCantBeReachedIsTheNetworkGone(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	spec := Spec{Path: r.dir + "/x.bin", Identity: "x", Size: 10 * mib, Ranges: true, Connections: 4,
		Source: direct{url: "http://127.0.0.1:1/x.bin"}} // nothing listens there
	_, err := Run(ctx(t), spec, r.opts)
	if !apperr.Is(err, apperr.Unreachable) || Final(err) {
		t.Fatalf("Run = %v, want unreachable", err)
	}
}

// A link to an address the client refuses is no outage: waiting for the
// network would never let it through, so the download stops as denied,
// whole or ranged, either way round. What to do is its service's to say,
// not the transfer's, which knows no service.
func TestABlockedAddressIsNoOutage(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	f := r.s.Add("private.bin", 10*mib)
	for _, ranged := range []bool{true, false} {
		spec := r.spec(f, 4)
		spec.Ranges = ranged
		_, err := Run(t.Context(), spec, r.opts) // not AllowLocal: 127.0.0.1 is refused
		if !apperr.Is(err, CodeDenied) || !Final(err) || strings.Contains(apperr.From(err).Message, "Add") {
			t.Fatalf("ranged %v: Run = %v, want denied", ranged, err)
		}
	}
	// A request marked local whose name has no local address now.
	opts := r.opts
	opts.Client = httpx.NewTransfer(httpx.Options{
		Lookup: func(context.Context, string, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("2606:4700:4700::1111")}, nil
		},
		Dial: func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("dialled") },
	})
	spec := r.spec(f, 4)
	spec.Source = direct{url: "https://nas.test/private.bin"}
	_, err := Run(ctx(t), spec, opts)
	if !apperr.Is(err, CodeDenied) || !Final(err) || strings.Contains(apperr.From(err).Message, "Add") {
		t.Fatalf("added as local: Run = %v, want denied", err)
	}
}

// A link is renewed a quarter of its life before it expires, within a
// tick of the monitor's (4 s here: 0.75 to 1 s ahead), so on the real clock
// only a runner stalled for most of a second sends a request on an expired
// one. TestTheMonitorRenewsALinkAheadOfItsExpiry times the renewal itself.
func TestLinksAreRenewedBeforeTheyExpire(t *testing.T) {
	if testing.Short() {
		t.Skip("downloads over loopback for seconds")
	}
	t.Parallel()
	r := newRig(t)
	r.s.SignLinks(testserver.AmzStyle, 4*time.Second)
	f := r.s.Add("long.gguf", 16*mib)
	f.Set(func(b *testserver.Behaviour) { b.Rate = 2 * mib }) // two 8 MiB chunks, at least 4 s
	asked := 0
	spec := r.spec(f, 4)
	spec.Source = signed{s: r.s, name: f.Name, client: r.opts.Client, asked: &asked}
	if _, err := Run(ctx(t), spec, r.opts); err != nil {
		t.Fatal(err)
	}
	if asked < 2 {
		t.Fatalf("the link was fetched %d times; it expires in 4 s", asked)
	}
	for _, q := range r.s.Requests() {
		if q.Origin == "cdn" && q.Status == 403 {
			t.Fatalf("a request used an expired link: %s?%s", q.Path, q.Query)
		}
	}
}

// expiring is a Source whose every link lasts life from when it is
// fetched, and which notes when each was.
type expiring struct {
	life time.Duration
	mu   sync.Mutex
	at   []time.Time
}

func (e *expiring) Link(context.Context) (Link, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := time.Now()
	e.at = append(e.at, now)
	return Link{URL: "https://cdn/x", expires: now.Add(e.life)}, nil
}

// The monitor renews a link a quarter of its life, at most a minute, before
// it expires, within one of its ticks: on the bubble's clock, exactly.
func TestTheMonitorRenewsALinkAheadOfItsExpiry(t *testing.T) {
	t.Parallel()
	for _, life := range []time.Duration{2 * time.Second, time.Hour} {
		synctest.Test(t, func(t *testing.T) {
			src := &expiring{life: life}
			opts := Options{Checkpoint: 100 * time.Hour}.withDefaults()
			tr := &transfer{opts: opts, log: opts.Log, links: &links{src: src, backoff: opts.Backoff}, table: newTable(mib, false), conns: map[int]*watch{}}
			if _, _, err := tr.links.get(t.Context()); err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			go func() {
				time.Sleep(3*life + time.Second)
				close(done)
			}()
			tr.monitor(t.Context(), done, func(error) {})
			ahead := min(time.Minute, life/4)
			if len(src.at) < 3 {
				t.Fatalf("a link of %v fetched %d times in %v", life, len(src.at), 3*life)
			}
			for i := 1; i < len(src.at); i++ {
				before := src.at[i-1].Add(life).Sub(src.at[i])
				if before > ahead || before < ahead-250*time.Millisecond {
					t.Fatalf("a link of %v renewed %v before it expired, want %v at most a tick less", life, before, ahead)
				}
			}
		})
	}
}

// A link that says it expired before it was fetched (a clock ahead of the
// service's by more than its life) isn't renewed ahead of an expiry this
// clock can't tell: it was renewed on every tick of the monitor, the
// service asked 4 times a second for the whole download.
func TestALinkExpiredWhenFetchedIsNotRenewedAhead(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		src := &expiring{life: -time.Hour}
		opts := Options{Checkpoint: 100 * time.Hour}.withDefaults()
		tr := &transfer{opts: opts, log: opts.Log, links: &links{src: src, backoff: opts.Backoff}, table: newTable(mib, false), conns: map[int]*watch{}}
		if _, _, err := tr.links.get(t.Context()); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() {
			time.Sleep(10 * time.Second)
			close(done)
		}()
		tr.monitor(t.Context(), done, func(error) {})
		if len(src.at) != 1 {
			t.Fatalf("fetched %d times in 10 s", len(src.at))
		}
	})
}

// failing is a Source whose first link lasts life, and which fails every
// time after, as a service that is down does.
type failing struct {
	life  time.Duration
	mu    sync.Mutex
	asked int
}

func (f *failing) Link(context.Context) (Link, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked++
	if f.asked == 1 {
		return Link{URL: "https://cdn/x", expires: time.Now().Add(f.life)}, nil
	}
	return Link{}, apperr.New(apperr.ServiceError, "The service is failing.")
}

// A renewal that fails is tried again after a backoff that grows, not on
// every tick of the monitor: it asked the service about 4 times a second.
func TestARenewalThatKeepsFailingBacksOff(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		src := &failing{life: 4 * time.Minute} // due a minute before it expires
		opts := Options{Checkpoint: 100 * time.Hour}.withDefaults()
		tr := &transfer{opts: opts, log: opts.Log, links: &links{src: src, backoff: opts.Backoff}, table: newTable(mib, false), conns: map[int]*watch{}}
		if _, _, err := tr.links.get(t.Context()); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() {
			time.Sleep(3*time.Minute + 45*time.Second)
			close(done)
		}()
		tr.monitor(t.Context(), done, func(error) {})
		// Due for 45 s: tries after about 1, 2, 4, 8 and 16 s, each ±30%.
		if renewals := src.asked - 1; renewals < 3 || renewals > 8 {
			t.Fatalf("%d renewals in the 45 s the link was due", renewals)
		}
	})
}

func TestSlowAndIdleConnectionsAreDropped(t *testing.T) {
	if testing.Short() {
		t.Skip("downloads over loopback for seconds")
	}
	t.Parallel()
	for _, tc := range []struct {
		name string
		set  func(*testserver.Behaviour)
	}{
		{"slow", func(b *testserver.Behaviour) { b.Rate = 16 << 10 }},
		{"idle", func(b *testserver.Behaviour) { b.StallAfter = 64 << 10 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.opts.Floor = 64 << 10
			r.opts.SlowGrace, r.opts.SlowWindow, r.opts.Idle = 300*time.Millisecond, 500*time.Millisecond, 400*time.Millisecond
			f := r.s.Add(tc.name+".bin", 16*mib)
			f.Set(tc.set)
			var dropped atomic.Int32
			r.opts.Progress = func(p Progress) {
				dropped.Store(int32(p.Dropped))
				if p.Dropped > 0 {
					f.Set(func(b *testserver.Behaviour) { b.Rate, b.StallAfter = 0, 0 })
				}
			}
			if _, err := Run(ctx(t), r.spec(f, 2), r.opts); err != nil {
				t.Fatal(err)
			}
			if err := f.Verify(r.spec(f, 2).Path); err != nil {
				t.Fatal(err)
			}
			if dropped.Load() == 0 {
				t.Fatal("no connection was dropped")
			}
		})
	}
}

// A connection half again as fast as the floor is kept, though the floor
// over a window is less than one buffer: its bytes count as they arrive.
// Counted a buffer at a time, the first MiB is its first sample; once that
// falls out of the window and before the second MiB arrives, the window
// shows nothing and it is dropped. The file is 3 MiB so it is still running
// then. The grace and the window are 2 s, and the first MiB can't arrive
// before 2.6 s. The floor counts from the first byte, so a slow handshake
// under -race doesn't eat the grace.
func TestAConnectionOverTheFloorIsKept(t *testing.T) {
	if testing.Short() {
		t.Skip("downloads over loopback for seconds")
	}
	t.Parallel()
	r := newRig(t)
	r.opts.Floor = 256 << 10
	r.opts.SlowGrace, r.opts.SlowWindow = 2*time.Second, 2*time.Second // 512 KiB at the floor
	f := r.s.Add("steady.bin", 3*mib)
	f.Set(func(b *testserver.Behaviour) { b.Rate = 384 << 10 })
	var dropped atomic.Int32
	r.opts.Progress = func(p Progress) { dropped.Store(int32(max(dropped.Load(), int32(p.Dropped)))) }
	spec := r.spec(f, 1)
	if _, err := Run(ctx(t), spec, r.opts); err != nil {
		t.Fatal(err)
	}
	if err := f.Verify(spec.Path); err != nil {
		t.Fatal(err)
	}
	if n, st := dropped.Load(), f.Stats(); n != 0 || len(st.Ranges) != 1 {
		t.Fatalf("%d dropped, %d requests; want the one connection kept", n, len(st.Ranges))
	}
}

// Under a limit two downloads share, the floor counts the connections of
// both: with only one download's counted, about half of them were dropped as
// slow for keeping to their share. TestTheFloorIsHalfAShare holds the rule
// with no timers; this holds the wiring, that every connection of every
// download sharing the limit is counted while it reads, and no longer. (Timing
// the drops end to end failed on busy CI runners, whose stalls drop
// connections of their own.)
func TestTheFloorCountsEveryDownloadSharingALimit(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.opts.Limiter = NewLimiter()
	r.opts.Limiter.SetRate(1 * mib) // 64 KB/s for each of 16 connections
	c, cancel := context.WithCancel(ctx(t))
	var wg sync.WaitGroup
	for _, name := range []string{"a.bin", "b.bin"} {
		f := r.s.Add(name, 128*mib) // over 64 MiB the test server hashes nothing first
		wg.Go(func() { Run(c, r.spec(f, 8), r.opts) })
	}
	users := func() int {
		r.opts.Limiter.mu.Lock()
		defer r.opts.Limiter.mu.Unlock()
		return r.opts.Limiter.users
	}
	deadline := time.Now().Add(20 * time.Second)
	for users() < 16 {
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("%d connections share the limit; want both downloads' 16", users())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if share := r.opts.Limiter.share(); share != 64<<10 {
		t.Errorf("each connection's share is %d, want 64 KiB/s", share)
	}
	cancel()
	wg.Wait()
	if n := users(); n != 0 {
		t.Fatalf("%d connections still counted after both stopped", n)
	}
}

// The floor under a limit is half a connection's share of it, counting the
// connections of every download that shares the limit: judged at a set time,
// with no network and no timers.
func TestTheFloorIsHalfAShare(t *testing.T) {
	t.Parallel()
	l := NewLimiter()
	l.SetRate(1 * mib)
	for range 16 { // two downloads, 8 connections each: 64 KiB/s a connection
		l.join()
	}
	tr := &transfer{opts: Options{Floor: 64 << 10, Limiter: l, SlowGrace: 8 * time.Second, SlowWindow: 15 * time.Second,
		Idle: 30 * time.Second}, conns: map[int]*watch{}}
	start := time.Unix(1_800_000_000, 0)
	conn := func(rate int64) (*watch, *atomic.Bool) {
		dropped := new(atomic.Bool)
		w := &watch{began: start, first: start, active: true, cancel: func(error) { dropped.Store(true) }}
		for s := int64(1); s <= 20; s++ {
			w.samples = append(w.samples, sample{at: start.Add(time.Duration(s) * time.Second), bytes: rate * s})
		}
		w.bytes, w.last = rate*20, start.Add(20*time.Second)
		tr.conns[len(tr.conns)] = w
		return w, dropped
	}
	_, fair := conn(64 << 10)   // its share
	_, half := conn(33 << 10)   // just over half its share
	_, slow := conn(31 << 10)   // under half: slower than the limit makes it
	_, unfair := conn(60 << 10) // a little under its share
	tr.judge(start.Add(20 * time.Second))
	if fair.Load() || half.Load() || unfair.Load() || !slow.Load() {
		t.Fatalf("dropped: at its share %v, over half %v, a little under %v, under half %v; want only the last",
			fair.Load(), half.Load(), unfair.Load(), slow.Load())
	}
}

// Under a limit of less than a byte a second for each connection there is no
// floor: half a share is nothing. The share rounded to 0, which reads as no
// limit, so the floor stayed whole and every connection that kept to the
// limit was dropped as slow.
func TestALimitUnderAByteAConnectionHasNoFloor(t *testing.T) {
	t.Parallel()
	l := NewLimiter()
	l.SetRate(8)
	for range 16 {
		l.join()
	}
	tr := &transfer{opts: Options{Floor: 64 << 10, Limiter: l, SlowGrace: 8 * time.Second, SlowWindow: 15 * time.Second,
		Idle: 30 * time.Second}, conns: map[int]*watch{}}
	start := time.Unix(1_800_000_000, 0)
	dropped := new(atomic.Bool)
	w := &watch{began: start, first: start, active: true, cancel: func(error) { dropped.Store(true) }}
	for s := int64(1); s <= 20; s++ { // a byte every other second: its share
		w.samples = append(w.samples, sample{at: start.Add(time.Duration(s) * time.Second), bytes: s / 2})
	}
	w.bytes, w.last = 10, start.Add(20*time.Second)
	tr.conns[0] = w
	tr.judge(start.Add(20 * time.Second))
	if dropped.Load() {
		t.Fatal("a connection reading its share of an 8 B/s limit was dropped as slow")
	}
}

// A Take that is cancelled while it waits read nothing, so it gives back the
// slice it charged: kept, every connection a pause stopped made the others
// wait for bytes nobody read.
func TestACancelledTakeGivesItsSliceBack(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := NewLimiter()
		l.SetRate(1000)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			_, err := l.Take(ctx, 1000) // a second's worth, paid for by waiting
			done <- err
		}()
		synctest.Wait()
		cancel()
		if err := <-done; err == nil {
			t.Fatal("a cancelled wait didn't end")
		}
		began := time.Now()
		if n, err := l.Take(t.Context(), 1000); n != 1000 || err != nil {
			t.Fatalf("Take = %d, %v", n, err)
		}
		if d := time.Since(began); d != time.Second {
			t.Fatalf("the next 1000 bytes at 1000 B/s waited %v, want 1s: the cancelled Take kept its slice", d)
		}
	})
}

// A connection is not called slow for the time before its first byte: a TLS
// handshake, or a server that takes a while to answer, is the idle rule's,
// not the floor's. The floor's grace and window start at the first byte, so
// a slow first second is still inside the grace and a fast one after it is
// kept.
func TestTheFloorWaitsForTheFirstByte(t *testing.T) {
	t.Parallel()
	tr := &transfer{opts: Options{Floor: 256 << 10, Limiter: NewLimiter(), SlowGrace: 2 * time.Second,
		SlowWindow: 2 * time.Second, Idle: 30 * time.Second}, conns: map[int]*watch{}}
	start := time.Unix(1_800_000_000, 0)
	dropped := new(atomic.Bool)
	// The request began a second before its first byte: a slow handshake.
	w := &watch{began: start, first: start.Add(time.Second), active: true, cancel: func(error) { dropped.Store(true) }}
	// The first second is slow; the second catches up. Judged from the
	// request, 128 KiB over 1 s is under the floor; judged from the first
	// byte, the grace still has a second to run.
	w.samples = []sample{{start.Add(time.Second), 0}, {start.Add(2 * time.Second), 128 << 10}}
	w.bytes, w.last = 128<<10, start.Add(2*time.Second)
	tr.conns[0] = w
	tr.judge(start.Add(2 * time.Second))
	if dropped.Load() {
		t.Fatal("dropped before the first byte's grace was up")
	}
	// 700 KiB over the two seconds since the first byte is over the floor;
	// over the three since the request it is under it.
	w.samples = append(w.samples, sample{start.Add(3 * time.Second), 700 << 10})
	w.bytes, w.last = 700<<10, start.Add(3*time.Second)
	tr.judge(start.Add(3 * time.Second))
	if dropped.Load() {
		t.Fatal("dropped a connection over the floor")
	}
}

func TestTheSpeedLimitHolds(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	// The app's checkpoint, not the rig's tenth of a second: on Windows a
	// file's sync can hold up writes to it, which timed the disk, not the
	// limit. TestTheLimiterSharesItsRate times the limiter alone.
	r.opts.Checkpoint = 5 * time.Second
	r.opts.Limiter = NewLimiter()
	r.opts.Limiter.SetRate(4e6)
	f := r.s.Add("limited.bin", 2e6)
	began := time.Now()
	if _, err := Run(ctx(t), r.spec(f, 16), r.opts); err != nil {
		t.Fatal(err)
	}
	// 2 MB at 4 MB/s: never faster than the limit (less the first tenth of a
	// second's worth). Slower is what a busy runner adds (#121: a second more
	// beside the other packages), so only a gross miss, a limit applied
	// several times over, fails.
	if d := time.Since(began).Seconds(); d < 0.4 || d > 10 {
		t.Fatalf("2 MB under 4 MB/s took %.2f s, want about 0.5", d)
	}
}

func TestANewLimitAppliesAtOnce(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.opts.Limiter = NewLimiter()
	r.opts.Limiter.SetRate(256 << 10)
	f := r.s.Add("unlimited.bin", 24*mib)
	go func() {
		time.Sleep(300 * time.Millisecond)
		r.opts.Limiter.SetRate(0)
	}()
	began := time.Now()
	if _, err := Run(ctx(t), r.spec(f, 8), r.opts); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(began); d > 10*time.Second {
		t.Fatalf("took %v; at 256 KB/s it would take over a minute, so the new limit came late", d)
	}
}

func TestExpiryIsReadFromTheLink(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 10, 28, 15, 4, 5, 0, time.UTC)
	for _, tc := range []struct {
		url  string
		want time.Time
	}{
		{"https://cdn/x?X-Amz-Date=20261028T150405Z&X-Amz-Expires=3600&X-Amz-Signature=s", at.Add(time.Hour)},
		{"https://cdn/x?x-amz-date=20261028T150405Z&x-amz-expires=60", at.Add(time.Minute)},
		{"https://cdn/x?Expires=1793200000&Signature=s", time.Unix(1793200000, 0)},
		{"https://cdn/x?exp=1793200000", time.Unix(1793200000, 0)},
		{"https://cdn/x?se=2026-10-28T16%3A04%3A05Z&sig=s", at.Add(time.Hour)},
		{"https://cdn/x?exp=12", time.Time{}}, // not a time
		{"https://cdn/x", time.Time{}},
	} {
		if got := expiry(tc.url); !got.Equal(tc.want) {
			t.Errorf("expiry(%q) = %v, want %v", tc.url, got, tc.want)
		}
	}
}

// On the bubble's clock the limit holds exactly, both ways: a busy runner
// can't slow it.
func TestTheLimiterSharesItsRate(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := NewLimiter()
		if n, err := l.Take(t.Context(), 1<<20); n != 1<<20 || err != nil {
			t.Fatalf("no limit: Take = %d, %v", n, err)
		}
		l.SetRate(1 << 20)
		if l.rate != 1<<20 {
			t.Fatal("rate")
		}
		began := time.Now()
		var got int
		for got < 1<<20 {
			n, err := l.Take(t.Context(), 256<<10)
			if err != nil {
				t.Fatal(err)
			}
			got += n
		}
		// What was taken, at the rate, to a hundredth: each Take waits for
		// its own slice, so the last one's wait is in it.
		want := time.Duration(float64(got) / (1 << 20) * float64(time.Second))
		if d := time.Since(began); d < want*99/100 || d > want*101/100 {
			t.Fatalf("%d bytes at 1 MiB/s took %v, want %v", got, d, want)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		l.SetRate(1)
		if _, err := l.Take(ctx, 1<<20); err == nil {
			t.Fatal("a cancelled wait didn't end")
		}
	})
}

// Under a limit low for the connections that share it, each still reads
// about once a second. With 16 KiB slices at 16 KiB/s, each of two downloads'
// 32 connections waited 32 s for its turn: it read nothing over the floor's
// 15 s window, nor in the idle rule's 30 s, and was dropped for keeping to
// the limit, its slice paid for and never read.
func TestALowLimitGivesEveryConnectionATurnEachSecond(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		const rate, conns = 16 << 10, 32
		l := NewLimiter()
		l.SetRate(rate)
		ctx, cancel := context.WithCancel(t.Context())
		var wg sync.WaitGroup
		var mu sync.Mutex
		var total int
		var longest time.Duration
		for range conns {
			l.join()
			wg.Go(func() {
				defer l.leave()
				last := time.Now()
				for {
					n, err := l.Take(ctx, bufSize)
					if err != nil {
						return
					}
					mu.Lock()
					total += n
					longest = max(longest, time.Since(last))
					mu.Unlock()
					last = time.Now()
				}
			})
		}
		time.Sleep(time.Minute)
		cancel()
		wg.Wait()
		if longest > 2*time.Second {
			t.Errorf("a connection waited %v for its turn; the floor's window is 15 s", longest)
		}
		// The limit holds all the same: a minute's worth, and the slices
		// taken on credit as it ended.
		if total < 59*rate || total > 62*rate {
			t.Errorf("%d bytes in a minute at %d B/s", total, rate)
		}
	})
}

// silence answers every chunk request with the part asked for, and then
// sends none of it.
type silence struct {
	size  int64
	asked atomic.Int32
}

func (s *silence) Do(req *http.Request) (*http.Response, error) {
	s.asked.Add(1)
	var from, to int64
	fmt.Sscanf(req.Header.Get("Range"), "bytes=%d-%d", &from, &to)
	h := http.Header{"Content-Range": {fmt.Sprintf("bytes %d-%d/%d", from, to, s.size)}}
	return &http.Response{StatusCode: http.StatusPartialContent, Header: h, Body: nothing{req.Context()}, Request: req}, nil
}

// nothing is a body that sends nothing until its request is cut off.
type nothing struct{ ctx context.Context }

func (n nothing) Read([]byte) (int, error) { <-n.ctx.Done(); return 0, context.Cause(n.ctx) }
func (n nothing) Close() error             { return nil }

// A connection dropped for sending nothing spends an attempt when it brought
// no byte, and waits its backoff: a server that answers and then sends
// nothing was asked again every 30 s for ever, the download never failing.
// On the bubble's clock, with the real timings.
func TestAServerThatSendsNothingFailsTheDownload(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		s := &silence{size: 16 * mib}
		spec := Spec{Path: filepath.Join(dir, "silent.bin"), Identity: `{"url":"https://files.example/silent.bin"}`,
			Size: s.size, Ranges: true, Connections: 2, Source: direct{url: "https://files.example/silent.bin"}}
		_, err := Run(t.Context(), spec, Options{Client: s})
		if !apperr.Is(err, CodeKeptFailing) {
			t.Fatalf("Run = %v, want %s", err, CodeKeptFailing)
		}
		// Two connections, 20 attempts each at most, the first to spend them
		// ending the download.
		if n := s.asked.Load(); n < 20 || n > 40 {
			t.Errorf("the server was asked %d times; want 20 by one connection, and the other's meanwhile", n)
		}
		if _, err := os.Stat(ResumePath(spec.Path)); err != nil {
			t.Errorf("no resume file was left to carry on from: %v", err)
		}
	})
}

// silentAtFirst sends nothing for the range starting at 0 the first few times
// it is asked, and every other range slowly: a connection the server keeps
// silent while the others bring the file in.
type silentAtFirst struct {
	data   []byte
	silent atomic.Int32 // how many more times the range at 0 is silent
}

func (s *silentAtFirst) Do(req *http.Request) (*http.Response, error) {
	from, to := asked(req)
	if from == 0 && s.silent.Add(-1) >= 0 {
		return part(req, int64(len(s.data)), nothing{req.Context()}), nil
	}
	return part(req, int64(len(s.data)), &trickle{ctx: req.Context(), rest: s.data[from : to+1], piece: 64 << 10, every: 16 * time.Second}), nil
}

// asked is the range a chunk request asks for.
func asked(req *http.Request) (from, to int64) {
	fmt.Sscanf(req.Header.Get("Range"), "bytes=%d-%d", &from, &to)
	return from, to
}

// part answers req with the range it asked for of a file of size bytes.
func part(req *http.Request, size int64, body io.ReadCloser) *http.Response {
	from, to := asked(req)
	h := http.Header{"Content-Range": {fmt.Sprintf("bytes %d-%d/%d", from, to, size)}}
	return &http.Response{StatusCode: http.StatusPartialContent, Header: h, Body: body, Request: req}
}

// refuse answers req with an error status and no body.
func refuse(req *http.Request, code int, h http.Header) *http.Response {
	if h == nil {
		h = http.Header{}
	}
	return &http.Response{StatusCode: code, Header: h, Body: http.NoBody, Request: req}
}

// zeros answers every chunk with its range, of zeros, 1 MiB at a time.
func zeros(req *http.Request, size int64) *http.Response {
	from, to := asked(req)
	return part(req, size, &trickle{ctx: req.Context(), left: to - from + 1, piece: mib})
}

// trickle sends rest, or left zeros, piece bytes after each wait of every,
// and then ends early when short is set; done is called as the last zeros go.
type trickle struct {
	ctx   context.Context
	rest  []byte
	left  int64
	piece int
	every time.Duration
	short bool
	done  func()
}

func (b *trickle) Read(p []byte) (int, error) {
	if len(b.rest) == 0 && b.left == 0 {
		if b.short {
			return 0, io.ErrUnexpectedEOF
		}
		return 0, io.EOF
	}
	if b.every > 0 {
		select {
		case <-b.ctx.Done():
			return 0, context.Cause(b.ctx)
		case <-time.After(b.every):
		}
	}
	p = p[:min(len(p), b.piece)]
	if b.rest != nil {
		n := copy(p, b.rest)
		b.rest = b.rest[n:]
		return n, nil
	}
	n := int(min(int64(len(p)), b.left))
	clear(p[:n])
	b.left -= int64(n)
	if b.left == 0 && b.done != nil {
		b.done()
	}
	return n, nil
}

func (b *trickle) Close() error { return nil }

type clientFunc func(*http.Request) (*http.Response, error)

func (f clientFunc) Do(r *http.Request) (*http.Response, error) { return f(r) }

type sourceFunc func(context.Context) (Link, error)

func (f sourceFunc) Link(ctx context.Context) (Link, error) { return f(ctx) }

// A chunk's 20 attempts in a row end the download only when no byte came on
// any connection meanwhile: a range the server keeps silent past 20 drops
// doesn't end a download the other connection is bringing in. The other's
// chunk outlasts the old count, so the code before failed every run.
// On the bubble's clock, with the real timings.
func TestOneSilentRangeDoesNotEndTheDownload(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		s := &silentAtFirst{data: make([]byte, 32*mib)}
		for i := range s.data {
			s.data[i] = byte(i*7 + i>>12)
		}
		s.silent.Store(22)
		spec := Spec{Path: filepath.Join(dir, "one-silent.bin"), Identity: `{"url":"https://files.example/one-silent.bin"}`,
			Size: int64(len(s.data)), Ranges: true, Connections: 2, Source: direct{url: "https://files.example/one-silent.bin"}}
		if _, err := Run(t.Context(), spec, Options{Client: s}); err != nil {
			t.Fatalf("Run = %v, want the download to finish", err)
		}
		if n := s.silent.Load(); n >= 0 {
			t.Fatalf("the range at 0 was asked %d times fewer than it was silent", n+1)
		}
		got, err := os.ReadFile(spec.Path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, s.data) {
			t.Fatal("the file isn't what the server sent")
		}
	})
}

// paced answers the range at 0 with bad, and every other range slowly, 64 KiB
// every 6 s (an 8 MiB chunk takes 13 min, longer than a chunk's 20 attempts
// with their backoff), calling rest once the last byte of the file is sent.
func paced(size int64, bad func(*http.Request) *http.Response, rest func()) Client {
	return clientFunc(func(req *http.Request) (*http.Response, error) {
		from, to := asked(req)
		if from == 0 {
			return bad(req), nil
		}
		b := &trickle{ctx: req.Context(), left: to - from + 1, piece: 64 << 10, every: 6 * time.Second}
		if to == size-1 {
			b.done = rest
		}
		return part(req, size, b), nil
	})
}

// A range that always fails doesn't end the download while the other
// connection brings bytes: at its 20th attempt it counts again, its backoff
// still growing, and it ends the download once it is all that is left.
// On the bubble's clock, with the real timings.
func TestABadRangeBacksOffAndEndsTheDownloadLast(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		const size = 16 * mib
		var mu sync.Mutex
		var at []time.Time
		var rest atomic.Bool
		began := time.Now()
		c := paced(size, func(req *http.Request) *http.Response {
			mu.Lock()
			at = append(at, time.Now())
			mu.Unlock()
			return refuse(req, http.StatusServiceUnavailable, nil)
		}, func() { rest.Store(true) })
		spec := Spec{Path: filepath.Join(dir, "bad-range.bin"), Identity: `{"url":"https://files.example/bad-range.bin"}`,
			Size: size, Ranges: true, Connections: 2, Source: direct{url: "https://files.example/bad-range.bin"}}
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Hour)
		defer cancel()
		_, err := Run(ctx, spec, Options{Client: c})
		if !apperr.Is(err, CodeKeptFailing) {
			t.Fatalf("Run = %v, want %s", err, CodeKeptFailing)
		}
		if !rest.Load() {
			t.Fatalf("the download ended at %v, the bad range asked %d times, while the other connection was bringing the file in: %v", time.Since(began), len(at), err)
		}
		if len(at) <= 21 {
			t.Fatalf("the bad range was asked %d times; want its 20, and more while the rest came", len(at))
		}
		// Backoff(21) is at least 21 s; one started again would be Backoff(1).
		if d := at[21].Sub(at[20]); d < 15*time.Second {
			t.Errorf("after its count started again the bad range was asked again in %v: its backoff started again too", d)
		}
	})
}

// Bytes arriving on another connection restart the download's count of
// failed renewals too: a fresh link that won't come for one chunk (refused,
// 403, by the server) doesn't end a download the old link still brings in.
func TestFailedRenewalsGoOnWhileBytesArrive(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		const size = 16 * mib
		var links atomic.Int32
		src := sourceFunc(func(context.Context) (Link, error) {
			if links.Add(1) == 1 {
				return Link{URL: "https://files.example/renewals.bin"}, nil
			}
			time.Sleep(100 * time.Millisecond)
			return Link{}, apperr.New(apperr.ServiceError, "The service is having problems.")
		})
		var rest atomic.Bool
		c := paced(size, func(req *http.Request) *http.Response {
			return refuse(req, http.StatusForbidden, nil)
		}, func() { rest.Store(true) })
		spec := Spec{Path: filepath.Join(dir, "renewals.bin"), Identity: `{"url":"https://files.example/renewals.bin"}`,
			Size: size, Ranges: true, Connections: 2, Source: src}
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Hour)
		defer cancel()
		_, err := Run(ctx, spec, Options{Client: c})
		if !apperr.Is(err, CodeKeptFailing) {
			t.Fatalf("Run = %v, want %s", err, CodeKeptFailing)
		}
		if !rest.Load() {
			t.Fatalf("the download ended after %d link fetches, while the other connection was bringing the file in", links.Load())
		}
	})
}

// A chunk's run of failures begins at its first failure: what the attempt
// that opens it brought before failing doesn't restart the count at 20.
func TestARunOfFailuresBeginsAtItsFirstFailure(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		const size = 16 * mib
		var n atomic.Int32
		c := clientFunc(func(req *http.Request) (*http.Response, error) {
			if n.Add(1) == 1 {
				return part(req, size, &trickle{ctx: req.Context(), left: mib, piece: mib, short: true}), nil
			}
			return refuse(req, http.StatusServiceUnavailable, nil), nil
		})
		spec := Spec{Path: filepath.Join(dir, "first.bin"), Identity: `{"url":"https://files.example/first.bin"}`,
			Size: size, Ranges: true, Connections: 1, Source: direct{url: "https://files.example/first.bin"}}
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Hour)
		defer cancel()
		_, err := Run(ctx, spec, Options{Client: c})
		if !apperr.Is(err, CodeKeptFailing) {
			t.Fatalf("Run = %v, want %s", err, CodeKeptFailing)
		}
		if got := n.Load(); got != 20 {
			t.Errorf("%d requests; want 20: the one that brought 1 MiB and failed, and 19 more", got)
		}
	})
}

// A failed fetch of a fresh link is the download's attempt, not the chunk's:
// a chunk's ten 503s and then ten failed renewals are no 20 in a row.
func TestAFailedRenewalIsNoAttemptOfTheChunk(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		const size = 8 * mib
		var links, n atomic.Int32
		src := sourceFunc(func(context.Context) (Link, error) {
			if links.Add(1) == 1 {
				return Link{URL: "https://files.example/renewal.bin"}, nil
			}
			return Link{}, apperr.New(apperr.ServiceError, "The service is having problems.")
		})
		c := clientFunc(func(req *http.Request) (*http.Response, error) {
			if n.Add(1) <= 10 {
				return refuse(req, http.StatusServiceUnavailable, nil), nil
			}
			return refuse(req, http.StatusForbidden, nil), nil
		})
		spec := Spec{Path: filepath.Join(dir, "renewal.bin"), Identity: `{"url":"https://files.example/renewal.bin"}`,
			Size: size, Ranges: true, Connections: 1, Source: src}
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Hour)
		defer cancel()
		_, err := Run(ctx, spec, Options{Client: c})
		if !apperr.Is(err, CodeKeptFailing) {
			t.Fatalf("Run = %v, want %s", err, CodeKeptFailing)
		}
		// 10 503s, then 20 refusals, each renewal failing.
		if got, renewals := n.Load(), links.Load()-1; got != 30 || renewals != 20 {
			t.Errorf("%d requests and %d failed renewals; want 30 and 20", got, renewals)
		}
	})
}

// A connection waiting for a fresh link is neither dropped nor active: the
// link expires mid-download (every new request refused, 403) while the
// service fails, at once as a pause too long to wait out does, or after a
// moment. No connection is slow or idle, so none is counted as dropped.
func TestAConnectionWaitingForALinkIsNotDropped(t *testing.T) {
	t.Parallel()
	for _, took := range []time.Duration{0, 300 * time.Millisecond} {
		for _, conns := range []int{2, 16} {
			t.Run(fmt.Sprintf("failing after %v, %d connections", took, conns), func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				synctest.Test(t, func(t *testing.T) {
					size := int64(conns) * 8 * mib
					var links atomic.Int32
					src := sourceFunc(func(context.Context) (Link, error) {
						if links.Add(1) == 1 {
							return Link{URL: "https://files.example/expires.bin"}, nil
						}
						time.Sleep(took)
						return Link{}, apperr.New(apperr.Busy, "The service asked to slow down.")
					})
					began := time.Now()
					c := clientFunc(func(req *http.Request) (*http.Response, error) {
						from, to := asked(req)
						// The requests in flight as the link expires go on, at
						// 256 KiB every 3 s: over the floor and never idle.
						if from != 0 && time.Since(began) < time.Second {
							return part(req, size, &trickle{ctx: req.Context(), left: to - from + 1, piece: 256 << 10, every: 3 * time.Second}), nil
						}
						return refuse(req, http.StatusForbidden, nil), nil
					})
					var dropped, active atomic.Int32
					progress := func(p Progress) {
						dropped.Store(max(dropped.Load(), int32(p.Dropped)))
						if time.Since(began) > 5*time.Minute { // the requests in flight are done
							active.Store(max(active.Load(), int32(p.Connections)))
						}
					}
					spec := Spec{Path: filepath.Join(dir, "expires.bin"), Identity: `{"url":"https://files.example/expires.bin"}`,
						Size: size, Ranges: true, Connections: conns, Source: src}
					ctx, cancel := context.WithTimeout(t.Context(), 3*time.Hour)
					defer cancel()
					_, err := Run(ctx, spec, Options{Client: c, Progress: progress, Floor: 64 << 10})
					if !apperr.Is(err, CodeKeptFailing) {
						t.Fatalf("Run = %v, want %s", err, CodeKeptFailing)
					}
					if n := dropped.Load(); n != 0 {
						t.Errorf("%d connections dropped; none was slow or idle", n)
					}
					if n := active.Load(); n != 0 {
						t.Errorf("%d connections shown active while all of them waited for a link", n)
					}
				})
			})
		}
	}
}

// Connections that slept to the end of the backoff get the failure of the
// fetch one of them made then, rather than sleeping through the next backoff
// too: each asks the service again only when its own try comes round.
func TestWaitersGetTheFailureOfTheFetchTheyWokeTo(t *testing.T) {
	t.Parallel()
	for range 20 {
		synctest.Test(t, func(t *testing.T) {
			var fetches atomic.Int32
			src := sourceFunc(func(context.Context) (Link, error) {
				fetches.Add(1)
				return Link{}, apperr.New(apperr.Busy, "The service asked to slow down.")
			})
			l := &links{src: src, backoff: func(int) time.Duration { return time.Second }}
			if _, _, err := l.renew(t.Context(), 0); err == nil {
				t.Fatal("the first fetch didn't fail")
			}
			var wg sync.WaitGroup
			for range 16 {
				wg.Go(func() {
					if _, _, err := l.renew(t.Context(), 0); !apperr.Is(err, apperr.Busy) {
						t.Errorf("renew = %v, want the failure", err)
					}
				})
			}
			wg.Wait()
			if n := fetches.Load(); n != 2 {
				t.Fatalf("%d fetches; want the first and one when the backoff ended", n)
			}
		})
	}
}

// A link service that keeps failing is given up on after 20 failed fetches,
// in about as long at 64 connections as at 1, whether it fails at once or
// after 30 s: the failures are the download's, and it is asked again only
// after the backoff, however many connections want a link.
func TestAFailingLinkServiceIsGivenUpOnAtAnyConnections(t *testing.T) {
	t.Parallel()
	for _, slow := range []time.Duration{100 * time.Millisecond, 30 * time.Second} {
		for _, conns := range []int{1, 64} {
			t.Run(fmt.Sprintf("failing after %v, %d connections", slow, conns), func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				synctest.Test(t, func(t *testing.T) {
					size := int64(conns) * 8 * mib
					var links atomic.Int32
					src := sourceFunc(func(context.Context) (Link, error) {
						links.Add(1)
						time.Sleep(slow)
						return Link{}, apperr.New(apperr.ServiceTimeout, "The service took too long to answer.")
					})
					c := clientFunc(func(req *http.Request) (*http.Response, error) { return zeros(req, size), nil })
					spec := Spec{Path: filepath.Join(dir, "no-link.bin"), Identity: `{"url":"https://files.example/no-link.bin"}`,
						Size: size, Ranges: true, Connections: conns, Source: src}
					ctx, cancel := context.WithTimeout(t.Context(), 3*time.Hour)
					defer cancel()
					began := time.Now()
					_, err := Run(ctx, spec, Options{Client: c})
					took := time.Since(began)
					if !apperr.Is(err, CodeKeptFailing) {
						t.Fatalf("Run = %v, want %s", err, CodeKeptFailing)
					}
					if n := links.Load(); n != 20 {
						t.Errorf("the service was asked %d times; want 20", n)
					}
					// 19 backoffs: 5 to 10 min, and 20 fetches.
					if lo, hi := 5*time.Minute+20*slow, 10*time.Minute+20*slow; took < lo || took > hi {
						t.Errorf("gave up after %v; want %v to %v", took, lo, hi)
					}
				})
			})
		}
	}
}

// An outage every connection sees, or a link service that can't answer for
// a while, is waited out as long as it was with one connection: the
// connections' failures at the same moment don't add up, and one failed
// renewal is one attempt however many connections waited on it.
func TestASharedOutageIsWaitedOut(t *testing.T) {
	if testing.Short() {
		t.Skip("eight downloads of up to 192 MiB: about 3 s run one at a time")
	}
	t.Parallel()
	link := func(name string) Source { return direct{url: "https://files.example/" + name} }
	cases := []struct {
		name string
		do   func(began time.Time, req *http.Request, size int64) *http.Response
		src  func(began time.Time, name string) Source
	}{
		{name: "503 for 12 s", do: func(began time.Time, req *http.Request, size int64) *http.Response {
			if time.Since(began) < 12*time.Second {
				return refuse(req, http.StatusServiceUnavailable, nil)
			}
			return zeros(req, size)
		}},
		{name: "429 with Retry-After for 30 s", do: func(began time.Time, req *http.Request, size int64) *http.Response {
			if time.Since(began) < 30*time.Second {
				return refuse(req, http.StatusTooManyRequests, http.Header{"Retry-After": {"20"}})
			}
			return zeros(req, size)
		}},
		{name: "link service busy for 12 s", src: func(began time.Time, name string) Source {
			return sourceFunc(func(context.Context) (Link, error) {
				time.Sleep(100 * time.Millisecond)
				if time.Since(began) < 12*time.Second {
					return Link{}, apperr.New(apperr.Busy, "The service asked to slow down.")
				}
				return Link{URL: "https://files.example/" + name}, nil
			})
		}},
		{name: "one link fetch fails", src: func(began time.Time, name string) Source {
			var n atomic.Int32
			return sourceFunc(func(context.Context) (Link, error) {
				time.Sleep(100 * time.Millisecond)
				if n.Add(1) == 1 {
					return Link{}, apperr.New(apperr.ServiceError, "The service is having problems.")
				}
				return Link{URL: "https://files.example/" + name}, nil
			})
		}},
	}
	for _, tc := range cases {
		for _, conns := range []int{16, 24} {
			t.Run(fmt.Sprintf("%s, %d connections", tc.name, conns), func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				synctest.Test(t, func(t *testing.T) {
					size := int64(conns) * 8 * mib
					began := time.Now()
					c := clientFunc(func(req *http.Request) (*http.Response, error) {
						if tc.do != nil {
							return tc.do(began, req, size), nil
						}
						return zeros(req, size), nil
					})
					name := fmt.Sprintf("outage-%d.bin", conns)
					src := link(name)
					if tc.src != nil {
						src = tc.src(began, name)
					}
					spec := Spec{Path: filepath.Join(dir, name), Identity: `{"url":"https://files.example/` + name + `"}`,
						Size: size, Ranges: true, Connections: conns, Source: src}
					if _, err := Run(t.Context(), spec, Options{Client: c}); err != nil {
						t.Fatalf("Run = %v, want the download to finish", err)
					}
				})
			})
		}
	}
}

func TestTheFileLeavesNoTraceWhenAWebPageAnswers(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	f := r.s.Add("login.bin", 10*mib)
	f.Set(func(b *testserver.Behaviour) { b.HTML = true })
	spec := r.spec(f, 1)
	spec.Size, spec.Ranges = -1, false
	if _, err := Run(ctx(t), spec, r.opts); !apperr.Is(err, CodeWebPage) {
		t.Fatalf("Run = %v", err)
	}
	if _, err := os.Stat(PartPath(spec.Path)); !os.IsNotExist(err) {
		t.Fatal("a .part is left from a web page")
	}
}
