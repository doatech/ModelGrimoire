// Package transfer moves the bytes of one file: chunks over parallel ranged
// connections into a sparse <name>.part, hashed as it lands, checkpointed in
// <name>.part.json so a crash costs seconds, then renamed into place
// (docs/spec.md, § 4; docs/architecture.md, "Downloads").
//
// It knows nothing about services: a Source hands it links. It never writes
// over a file without proof: a partial file is carried on only when its
// resume file matches, and the finished file is renamed into place with
// fsx.RenameNoReplace.
package transfer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"log/slog"
	"math/rand/v2"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/httpx"
)

// Codes of the failures a transfer ends with. Final ones can't succeed by
// trying again; the rest the queue retries by itself.
const (
	CodeWebPage      apperr.Code = "web_page"
	CodeDenied       apperr.Code = "denied"
	CodeGone         apperr.Code = "gone"
	CodeChanged      apperr.Code = "changed"
	CodeNoRanges     apperr.Code = "no_ranges"
	CodeRangeRefused apperr.Code = "range_refused"
	CodeRedirected   apperr.Code = "redirected"
	CodeHashMismatch apperr.Code = "hash_mismatch"
	CodeSizeMismatch apperr.Code = "size_mismatch"
	CodeNoSpace      apperr.Code = "no_space"
	CodeDisk         apperr.Code = "disk"
	CodeKeptFailing  apperr.Code = "kept_failing"
	CodeNameTaken    apperr.Code = "name_taken"
	CodeTooLarge     apperr.Code = "file_too_large" // not apperr.TooLarge, a request's
	// apperr.Unreachable: the network is gone; the queue waits for it.
)

var final = []apperr.Code{CodeWebPage, CodeDenied, CodeGone, CodeChanged, CodeNoRanges,
	CodeRangeRefused, CodeHashMismatch, CodeSizeMismatch, CodeNoSpace, CodeTooLarge}

// Final reports whether err can't succeed by trying again (docs/spec.md, § 4
// "The queue": access denied, a web page, a checksum mismatch, no space, no
// ranges, the file changed, a file over MaxSize).
func Final(err error) bool {
	for _, c := range final {
		if apperr.Is(err, c) {
			return true
		}
	}
	return false
}

// MaxSize is the largest file a transfer fetches: 1 TiB, many times the size
// of any model file. A size comes from outside, and everything a transfer
// plans is in proportion to it (the partial file's length, a chunk for every
// 64 MiB): one no drive could hold is refused before anything is made for it
// (docs/spec.md, § 4 "One file").
const MaxSize = 1 << 40

// TooLarge is the failure of a file of size bytes that is over MaxSize, and
// nil for any other. It is final: the size is the server's, and won't change
// by asking again.
func TooLarge(size int64) error {
	if size <= MaxSize {
		return nil
	}
	return apperr.New(CodeTooLarge, "The server says this file is larger than 1 TB, which is more than Model Grimoire downloads. Check that the link leads to a model file.")
}

// Spec is one file to fetch.
type Spec struct {
	Path        string // where the finished file goes; <Path>.part and <Path>.part.json sit beside it
	Identity    string // canonical JSON; a resume file must name the same
	Size        int64  // -1 when the server won't say
	ETag        string // from the probe; "" when unknown
	SHA256      string // expected, lower-case hex; "" when unknown
	CachedHash  bool   // SHA256 came from an earlier probe, for the final check only
	Ranges      bool   // the server takes ranges; the first answers confirm it
	Connections int    // the most to use at once
	CheckHash   bool   // compare the SHA256 at the end (downloads.checkHashes)
	Source      Source
}

// Client sends a request: httpx.NewTransfer's client.
type Client interface {
	Do(*http.Request) (*http.Response, error)
}

// Options are what every transfer shares, and the timings, which tests shorten.
type Options struct {
	Client   Client   // from httpx.NewTransfer
	Limiter  *Limiter // the shared speed limit; nil for none
	Log      *slog.Logger
	Progress func(Progress) // at most twice a second, from one goroutine
	Floor    int64          // the slow-connection floor in bytes per second; 0 drops none

	Checkpoint  time.Duration // 5 s: how often the resume file is written
	SlowGrace   time.Duration // 8 s: a connection is judged only after this
	SlowWindow  time.Duration // 15 s: over how long
	Idle        time.Duration // 30 s: a read idle this long ends the connection
	MaxAttempts int           // a chunk's 20 in a row, with no byte anywhere meanwhile, fail the download
	Backoff     func(n int) time.Duration
	// Allocate makes the partial file full length, sparse where it can:
	// fsx.Allocate; tests stand in a drive without sparse files.
	Allocate func(f *os.File, size int64) (sparse bool, err error)
	// flush puts what was written of the partial file on the disk before a
	// checkpoint says it is there: (*os.File).Sync. It is a field only so a
	// test can stand in a disk whose sync fails, which no test can make a
	// real one do.
	flush func(f *os.File) error
	// make opens a new partial file, never one that is there: os.OpenFile
	// with O_EXCL. It is a field only so a test can look at the folder as
	// the partial file is made, and stand in one that can't be.
	make func(name string) (*os.File, error)
}

func (o Options) withDefaults() Options {
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.Limiter == nil {
		o.Limiter = NewLimiter()
	}
	if o.Progress == nil {
		o.Progress = func(Progress) {}
	}
	set := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	set(&o.Checkpoint, 5*time.Second)
	set(&o.SlowGrace, 8*time.Second)
	set(&o.SlowWindow, 15*time.Second)
	set(&o.Idle, 30*time.Second)
	if o.MaxAttempts <= 0 {
		o.MaxAttempts = 20
	}
	if o.Backoff == nil {
		o.Backoff = Backoff
	}
	if o.Allocate == nil {
		o.Allocate = fsx.Allocate
	}
	if o.flush == nil {
		o.flush = (*os.File).Sync
	}
	if o.make == nil {
		o.make = func(name string) (*os.File, error) {
			return os.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o644)
		}
	}
	return o
}

// Backoff is the wait after the nth failed attempt in a row:
// min(30 s, 0.5 s × 2^n) × (0.7–1.3).
func Backoff(n int) time.Duration {
	d := min(30*time.Second, time.Duration(float64(500*time.Millisecond)*float64(uint64(1)<<min(n, 10))))
	return time.Duration(float64(d) * (0.7 + 0.6*rand.Float64()))
}

// Progress is how a transfer is getting on.
type Progress struct {
	Done        int64     `json:"doneBytes"`
	Size        int64     `json:"size"`
	Speed       int64     `json:"speed"`  // bytes per second over the last few seconds
	Hashed      int64     `json:"hashed"` // how far the hash has got
	Connections int       `json:"connections"`
	Chunks      []Chunk   `json:"chunks"`
	ChunkSize   int64     `json:"chunkSize"` // the planned size; 0 for a file fetched whole
	Sparse      bool      `json:"sparse"`    // false: chunks in file order on a disk that can't leave gaps
	Renewed     time.Time `json:"renewed"`   // when the link in use was fetched
	Splits      int       `json:"splits"`
	Dropped     int       `json:"dropped"` // slow connections dropped
	Hashing     bool      `json:"hashing"` // the bytes are in; the hash is catching up
}

// Result is a finished file.
type Result struct {
	Path   string
	Size   int64
	SHA256 string
}

// Paths of the files beside a download.
func PartPath(path string) string   { return path + ".part" }
func ResumePath(path string) string { return path + ".part.json" }

// bufSize is what a connection reads and writes at a time.
const bufSize = 1 << 20

var buffers = sync.Pool{New: func() any { b := make([]byte, bufSize); return &b }}

// Errors a connection ends a request with, to be dealt with by its loop.
var (
	errSlow = errors.New("connection too slow")
	errIdle = errors.New("connection idle")
)

// Run fetches spec's file. It returns when the file is in place, when it
// fails, or when ctx is cancelled (with its cause), having written a last
// checkpoint.
func Run(ctx context.Context, spec Spec, opts Options) (Result, error) {
	if err := TooLarge(spec.Size); err != nil {
		return Result{}, err
	}
	opts = opts.withDefaults()
	t := &transfer{spec: spec, opts: opts, log: opts.Log.With("file", spec.Path), part: PartPath(spec.Path), resume: ResumePath(spec.Path)}
	t.links = &links{src: spec.Source, backoff: opts.Backoff, max: opts.MaxAttempts, arrived: t.arrived.Load}
	if spec.Size < 0 || !spec.Ranges {
		return t.whole(ctx)
	}
	return t.ranged(ctx)
}

type transfer struct {
	spec   Spec
	opts   Options
	links  *links
	log    *slog.Logger
	part   string
	resume string

	file   *os.File
	table  *table
	sparse bool
	kick   chan struct{} // tells the hasher the written prefix may have grown
	// unsynced is why a sync of the file failed, which ends its checkpoints
	// (checkpoint). The monitor's, then Run's once the monitor has ended.
	unsynced error

	mu       sync.Mutex
	conns    map[int]*watch
	refusals map[int]string // why the link of each generation was refused
	worked   map[int]bool   // the link of each generation sent part of the file
	dropped  int
	hashed   int64

	arrived atomic.Int64 // bytes read on every connection, written or not
}

// watch is what the monitor knows about a connection's request.
type watch struct {
	began   time.Time
	first   time.Time // the first byte; the floor's grace starts here
	last    time.Time // the last byte
	bytes   int64
	samples []sample
	cancel  context.CancelCauseFunc
	active  bool // a request is under way; otherwise it waits to try again
	netDown bool // its last attempt couldn't reach the server
}

type sample struct {
	at    time.Time
	bytes int64
}

// ranged fetches a file of known size over ranged connections.
func (t *transfer) ranged(parent context.Context) (Result, error) {
	if err := t.openPart(); err != nil {
		return Result{}, err
	}
	n := 0
	for _, c := range t.table.chunks {
		if c.left() > 0 {
			n++
		}
	}
	conns := min(max(t.spec.Connections, 1), max(n, 1))
	t.conns = map[int]*watch{}
	t.kick = make(chan struct{}, 1)

	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	var wg, side sync.WaitGroup
	sum := make(chan string, 1)
	side.Go(func() { sum <- t.hash(ctx) })
	monitorDone := make(chan struct{})
	side.Go(func() { t.monitor(ctx, monitorDone, cancel) })
	var errOnce sync.Once
	var failure error
	for id := 1; id <= conns; id++ {
		wg.Go(func() {
			if err := t.connection(ctx, id); err != nil {
				errOnce.Do(func() { failure = err })
				cancel(err)
			}
		})
	}
	wg.Wait()
	close(monitorDone)

	if failure == nil && ctx.Err() == nil && t.table.complete() {
		got := <-sum // the hasher reads the last bytes, then answers
		cancel(nil)
		side.Wait()
		return t.finish(got)
	}
	cancel(failure)
	side.Wait()
	err := failure
	if err == nil {
		err = context.Cause(ctx)
	}
	if err == nil {
		err = apperr.New(apperr.Internal, "The download stopped with parts of the file still missing.")
	}
	if errors.Is(err, errFallBack) && parent.Err() == nil {
		// The server ignores ranges and nothing was written: start again whole.
		t.file.Close()
		t.drop()
		t.log.Info("the server ignores ranges; downloading over one connection")
		return t.whole(parent)
	}
	if cerr := t.checkpoint(); cerr != nil {
		t.log.Warn("last checkpoint failed", "err", cerr)
	}
	t.file.Close()
	if errors.Is(err, errChanged) {
		err = apperr.New(CodeChanged, "The file changed on the server after the download started. Choose Retry to download it again.")
	}
	return Result{}, err
}

// holds reports whether a partial file of length n holds every span its
// resume file says is done.
func holds(n, size int64, spans []span) bool {
	if n > size {
		return false
	}
	for _, s := range spans {
		if s.Done && s.End > n {
			return false
		}
	}
	return true
}

var (
	errFallBack = errors.New("ranges ignored before any byte")
	errChanged  = errors.New("file changed")
)

// openPart opens the partial file and the chunk table: from the resume file
// when it fits, else a new sparse file, moving any other partial file aside.
func (t *transfer) openPart() error {
	r, err := readResume(t.resume)
	if err != nil {
		t.log.Warn("unreadable resume file", "err", err)
	}
	if r != nil && r.fits(t.spec) {
		f, err := os.OpenFile(t.part, os.O_RDWR, 0)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			// There, but not to be opened now (held by another app, read-only):
			// what it holds is kept for a try that can, not set aside.
			return diskError(err)
		}
		if err == nil {
			// Full length when it was allocated; on a drive without sparse
			// files, as long as what was written in order.
			if fi, err := f.Stat(); err == nil && holds(fi.Size(), t.spec.Size, r.Spans) {
				sparse, err := t.opts.Allocate(f, t.spec.Size)
				if err != nil {
					f.Close()
					return diskError(err)
				}
				t.file, t.sparse = f, sparse
				t.table = fromSpans(t.spec.Size, r.Spans, !sparse)
				t.log.Info("resuming", "done", t.table.doneBytes(), "size", t.spec.Size)
				return nil
			}
			f.Close()
		}
	}
	if r != nil || exists(t.part) {
		if err := t.stale(); err != nil {
			return err
		}
	}
	f, err := t.create()
	if err != nil {
		return err
	}
	sparse, err := t.opts.Allocate(f, t.spec.Size)
	if err != nil {
		f.Close()
		t.drop()
		return diskError(err)
	}
	t.file, t.sparse = f, sparse
	t.table = newTable(t.spec.Size, !sparse)
	return nil
}

// create makes the partial file, after the resume file that says whose it
// is: a partial file is never without one, wherever the download is stopped
// or the app killed (before the first checkpoint, a first sync that fails, a
// file that comes whole). It claims none of the file, so it waits for no
// sync. Where either can't be written neither stays.
func (t *transfer) create() (*os.File, error) {
	if err := t.saveResume(unwritten(t.spec.Size)); err != nil {
		return nil, diskError(err)
	}
	f, err := t.opts.make(t.part)
	if err != nil {
		os.Remove(t.resume)
		return nil, diskError(err)
	}
	return f, nil
}

// drop removes the partial file, closed by now, and then its resume file:
// in the order that never leaves the first without the second, which stays
// with a partial file that won't go.
func (t *transfer) drop() {
	if err := os.Remove(t.part); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.log.Warn("partial file left behind", "err", err)
		return
	}
	os.Remove(t.resume)
}

// stale moves a partial file that isn't this download's aside, as
// <name>.part.stale, and drops its resume file (docs/spec.md, § 4 "Resume").
func (t *transfer) stale() error {
	if exists(t.part) {
		to, err := aside(t.part, ".stale")
		if err != nil {
			return diskError(err)
		}
		t.log.Info("partial file doesn't match; kept aside", "as", to)
	}
	if err := os.Remove(t.resume); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return diskError(err)
	}
	return nil
}

// aside renames name to name+suffix, or name+suffix-2, -3, … when taken, and
// never over another file.
func aside(name, suffix string) (string, error) {
	for i := 1; ; i++ {
		to := name + suffix
		if i > 1 {
			to += "-" + strconv.Itoa(i)
		}
		err := fsx.RenameNoReplace(name, to)
		if err == nil {
			return to, nil
		}
		if !errors.Is(err, fs.ErrExist) || i == 100 {
			return "", err
		}
	}
}

func exists(name string) bool {
	_, err := os.Lstat(name)
	return err == nil
}

// connection claims chunks and fetches them until there are none left. A
// chunk that fails is asked again by the same connection after its backoff,
// and its attempts in a row end the download only while no byte arrives on
// any connection (docs/spec.md, § 4 "Chunks and connections").
func (t *transfer) connection(ctx context.Context, id int) error {
	defer t.forget(id)
	netFails := 0 // tries in a row that couldn't reach the server, which spend no attempt
	redirects := 0
	for {
		c := t.table.claim(id)
		if c == nil {
			return nil
		}
		fails := 0      // the chunk's attempts in a row without progress
		tries := 0      // its failures in a row, for the backoff: others' bytes restart fails, not this
		var since int64 // the download's bytes when this run of fails began
		for {
			before := t.table.doneBytesOf(c)
			err := t.fetch(ctx, id, c)
			if err == nil {
				netFails, redirects = 0, 0
				break
			}
			if ctx.Err() != nil {
				t.table.release(c)
				return context.Cause(ctx)
			}
			progressed := t.table.doneBytesOf(c) > before
			if progressed {
				fails, tries = 0, 0
			}
			var wait time.Duration
			spent, why := false, ""
			e, _ := errors.AsType[*retry](err)
			switch {
			case errors.Is(err, errSlow), errors.Is(err, errIdle):
				t.log.Info("dropped a connection", "why", err, "chunk", c.start)
				// A drop that brought nothing is an attempt without progress,
				// as a failed request is: a server that answers and then
				// sends nothing is asked again after a backoff, not for ever.
				if spent = !progressed; spent {
					tries++
					wait = t.opts.Backoff(tries)
				}
				why = "The server kept answering without sending any of the file, so the download stopped. Model Grimoire will try again later."
			case e != nil:
				if e.redirect {
					redirects++
					if redirects > 1 {
						t.table.release(c)
						return apperr.New(CodeRedirected, "The server kept redirecting the download to another address.")
					}
				} else {
					redirects = 0
				}
				switch {
				case e.network:
					if t.allDown(id) {
						t.table.release(c)
						return apperr.Wrap(err, apperr.Unreachable, "The server can't be reached. The download will continue when the network is back.")
					}
					netFails++
					wait = t.opts.Backoff(netFails)
				case !e.now:
					// A failed renewal is spent from the download's count, not
					// the chunk's (links.spent), but it still backs off.
					tries++
					wait = t.opts.Backoff(tries)
				}
				spent = !e.free
				why = "The server kept returning errors, so the download stopped. Model Grimoire will try again later."
			default:
				t.table.release(c)
				return err
			}
			if spent {
				// The run begins at its first failure: what that attempt
				// brought before failing isn't progress during the run.
				if fails == 0 {
					since = t.arrived.Load()
				}
				fails++
				if fails >= t.opts.MaxAttempts {
					if t.arrived.Load() == since {
						t.table.release(c)
						return apperr.Wrap(err, CodeKeptFailing, why)
					}
					// Bytes came on other connections meanwhile: the
					// download is progressing, so this chunk counts again.
					fails = 0
				}
			}
			if e != nil {
				if e.now {
					wait = 0
				} else {
					wait = max(wait, e.after)
				}
				t.log.Info("retrying a chunk", "why", e.Error(), "chunk", c.start, "attempt", tries, "wait", wait.Round(time.Millisecond))
			}
			if wait > 0 {
				timer := time.NewTimer(wait)
				select {
				case <-ctx.Done():
					timer.Stop()
					t.table.release(c)
					return context.Cause(ctx)
				case <-timer.C:
				}
			}
		}
		t.table.release(c)
	}
}

// retry is a failed request worth trying again.
type retry struct {
	why      string
	after    time.Duration // at least this long (Retry-After)
	now      bool          // without waiting: a fresh link answers it
	free     bool          // spends no attempt
	network  bool          // the server couldn't be reached at all
	redirect bool
	err      error
}

func (r *retry) Error() string {
	if r.err != nil {
		return r.why + ": " + r.err.Error()
	}
	return r.why
}

func (r *retry) Unwrap() error { return r.err }

// fetch asks for the rest of chunk c and writes what arrives, until the chunk
// is done or the request fails.
func (t *transfer) fetch(ctx context.Context, id int, c *chunk) error {
	link, gen, err := t.links.get(ctx)
	if err != nil {
		return linkError(ctx, err)
	}
	at, end := t.table.pos(c)
	if at >= end {
		return nil
	}
	rctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	w := t.watchConn(id, cancel)
	defer t.unwatch(id, w)

	req, err := http.NewRequestWithContext(rctx, http.MethodGet, link.URL, nil)
	if err != nil {
		return apperr.Wrap(err, CodeGone, "The download link can't be used.")
	}
	for k, v := range link.Header {
		req.Header[k] = v
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", at, end-1))
	if t.spec.ETag != "" {
		req.Header.Set("If-Range", t.spec.ETag)
	}
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := t.opts.Client.Do(req)
	if err != nil {
		if cause := context.Cause(rctx); errors.Is(cause, errSlow) || errors.Is(cause, errIdle) {
			return cause
		}
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		if errors.Is(err, httpx.ErrBlockedAddress) {
			return blocked(err)
		}
		return &retry{why: "no answer", network: httpx.Unreachable(err), free: httpx.Unreachable(err), err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		// The answer is in and no part of the file comes with it: a fresh
		// link waited for now is neither a slow connection nor an active one.
		t.answered(w)
	}
	if err := t.answer(ctx, resp, at, gen); err != nil {
		return err
	}
	t.setNetDown(id, false)
	return t.receive(rctx, ctx, resp.Body, c, w)
}

// linkError says what a Source's failure to give a link means: its own
// verdict when it has one (no access, no such file), else a try for later.
// The network or the service failing for a moment is no verdict: a blip
// during a renewal retries the chunk, as it would on any request.
func linkError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if e, ok := errors.AsType[*apperr.Error](err); ok && !passing(e.Code) {
		return err
	}
	// Its failures are the download's count, not a chunk's (links.spent).
	gone := httpx.Unreachable(err) || apperr.Is(err, apperr.Unreachable)
	return &retry{why: "no fresh link", network: gone, free: true, err: err}
}

// passing reports whether a service's failure may pass by itself.
func passing(c apperr.Code) bool {
	return c == apperr.Unreachable || c == apperr.ServiceError || c == apperr.ServiceTimeout || c == apperr.Busy
}

// answer decides what a chunk request's answer means (docs/spec.md, § 4
// "What the server's answer means"). nil means read the body.
func (t *transfer) answer(ctx context.Context, resp *http.Response, at int64, gen int) error {
	if ok := resp.StatusCode >= 200 && resp.StatusCode < 300; ok && webPage(resp) {
		return apperr.New(CodeWebPage, "The server returned a web page instead of the file. It may require you to sign in or accept terms in a browser.")
	}
	switch s := resp.StatusCode; {
	case s == http.StatusPartialContent:
		start, total, ok := contentRange(resp.Header.Get("Content-Range"))
		if ok && total >= 0 && total != t.spec.Size {
			return errChanged
		}
		// A part of another version, from a server that passes over
		// If-Range. Only two strong tags say so: a weak one or none says
		// nothing either way (resume.fits reads them the same).
		if etag := resp.Header.Get("ETag"); strongETag(etag) && strongETag(t.spec.ETag) && etag != t.spec.ETag {
			return errChanged
		}
		if !ok || start != at {
			return &retry{why: fmt.Sprintf("the server sent the wrong part (%q)", resp.Header.Get("Content-Range"))}
		}
		t.mu.Lock()
		if t.worked == nil {
			t.worked = map[int]bool{}
		}
		t.worked[gen] = true
		t.mu.Unlock()
		return nil
	case s == http.StatusOK:
		if etag := resp.Header.Get("ETag"); etag != "" && t.spec.ETag != "" && etag != t.spec.ETag {
			return errChanged
		}
		// Write nothing; a fresh link may be served by a server that takes
		// ranges. One that ignores them too won't.
		if t.refusedTwice(gen, "ranges") {
			if t.table.doneBytes() == 0 {
				return errFallBack
			}
			return apperr.New(CodeNoRanges, noRanges)
		}
		if _, _, err := t.links.renew(ctx, gen); err != nil {
			return linkError(ctx, err)
		}
		return &retry{why: "the server ignored the range; trying a fresh link", now: true, free: true}
	case s == http.StatusUnauthorized || s == http.StatusForbidden:
		if t.refusedTwice(gen, "auth") {
			return apperr.New(CodeDenied, "The server refused access to the file.")
		}
		if _, _, err := t.links.renew(ctx, gen); err != nil {
			return linkError(ctx, err)
		}
		return &retry{why: fmt.Sprintf("%d: the link has expired; fetched a fresh one", s), now: true, free: true}
	case s == http.StatusNotFound || s == http.StatusGone:
		if t.refusedTwice(gen, "gone") {
			return apperr.New(CodeGone, "The file isn't on the server any more.")
		}
		if _, _, err := t.links.renew(ctx, gen); err != nil {
			return linkError(ctx, err)
		}
		return &retry{why: fmt.Sprintf("%d: trying a fresh link", s), now: true, free: true}
	case s == http.StatusRequestedRangeNotSatisfiable:
		return apperr.New(CodeRangeRefused, "The server refused the requested part of the file.")
	case s >= 300 && s < 400:
		if _, _, err := t.links.renew(ctx, gen); err != nil {
			return linkError(ctx, err)
		}
		return &retry{why: fmt.Sprintf("%d: redirected; fetched a fresh link", s), now: true, redirect: true}
	case s == http.StatusRequestTimeout || s == http.StatusTooManyRequests || s >= 500:
		after, _ := httpx.RetryAfter(resp.Header, time.Now())
		return &retry{why: fmt.Sprintf("%d from the server", s), after: min(after, 10*time.Minute)}
	}
	return &retry{why: fmt.Sprintf("unexpected answer %d", resp.StatusCode)}
}

// noRanges is why a partial file can't be finished once the server won't
// send parts: the whole file never writes over one with progress.
const noRanges = "The server no longer sends parts of the file, so the download can't continue from where it stopped. To start over, cancel the download, delete the partial file and add the link again."

// refusedTwice reports whether the link of generation gen was itself fetched
// after the same refusal and refused before it ever worked: a fresh link
// refused again won't be let in. One that worked for a while and then
// expired is renewed like the first.
func (t *transfer) refusedTwice(gen int, kind string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.refusals == nil {
		t.refusals = map[int]string{}
	}
	if gen > 1 && t.refusals[gen-1] == kind && !t.worked[gen] {
		return true
	}
	t.refusals[gen] = kind
	return false
}

// receive writes the body into c, from its write position on, until the chunk
// is done. Bytes are counted as they arrive and written a buffer at a time:
// the slow-connection floor over its window is less than one buffer.
func (t *transfer) receive(rctx, ctx context.Context, body io.Reader, c *chunk, w *watch) error {
	body = arriving{body, func(n int) {
		t.arrived.Add(int64(n))
		t.saw(w, int64(n))
	}}
	bp := buffers.Get().(*[]byte)
	defer buffers.Put(bp)
	buf := *bp
	for {
		at, end := t.table.pos(c)
		if at >= end {
			return nil // done, or split and this half is done
		}
		want := int(min(int64(len(buf)), end-at))
		want, err := t.opts.Limiter.Take(rctx, want)
		if err != nil {
			if cause := context.Cause(rctx); errors.Is(cause, errSlow) || errors.Is(cause, errIdle) {
				return cause
			}
			return context.Cause(ctx)
		}
		n, rerr := io.ReadFull(body, buf[:want])
		if n > 0 {
			if err := t.write(c, buf[:n]); err != nil {
				return err
			}
		}
		if rerr != nil {
			if at, end := t.table.pos(c); at >= end {
				return nil
			}
			if cause := context.Cause(rctx); errors.Is(cause, errSlow) || errors.Is(cause, errIdle) {
				return cause
			}
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			return &retry{why: "the connection ended early", err: rerr}
		}
	}
}

// write puts bytes read for c at its write position, as many as are still c's.
func (t *transfer) write(c *chunk, p []byte) error {
	at, _ := t.table.pos(c)
	n := t.table.reserve(c, int64(len(p)))
	if n <= 0 {
		return nil
	}
	if _, err := t.file.WriteAt(p[:n], at); err != nil {
		t.table.commit(c, 0)
		return diskError(err)
	}
	t.table.commit(c, n)
	select {
	case t.kick <- struct{}{}:
	default:
	}
	return nil
}

// blocked is a link to an address the transfer client refuses: no network
// reaches it, and no try will. What to do about it is the service's to say
// (the queue asks it).
func blocked(err error) error {
	return apperr.Wrap(err, CodeDenied, "The download link leads to an address this download may not connect to.")
}

func diskError(err error) error {
	if errors.Is(err, syscall.ENOSPC) || isDiskFull(err) {
		return apperr.Wrap(err, CodeNoSpace, "The drive is full. Free some space, then retry.")
	}
	return apperr.Wrap(err, CodeDisk, "The file couldn't be written.")
}

// webPage reports whether an answer is a web page: a login or consent page,
// not the file.
func webPage(resp *http.Response) bool {
	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	return mt == "text/html" || mt == "application/xhtml+xml"
}

// contentRange reads "bytes a-b/total"; total is -1 for "*".
func contentRange(v string) (start, total int64, ok bool) {
	rest, ok := strings.CutPrefix(v, "bytes ")
	if !ok {
		return 0, 0, false
	}
	rg, tot, ok := strings.Cut(rest, "/")
	a, _, ok2 := strings.Cut(rg, "-")
	if !ok || !ok2 {
		return 0, 0, false
	}
	start, err := strconv.ParseInt(a, 10, 64)
	if err != nil {
		return 0, 0, false
	}
	total = -1
	if tot != "*" {
		if total, err = strconv.ParseInt(tot, 10, 64); err != nil {
			return 0, 0, false
		}
	}
	return start, total, true
}

// hash reads the written prefix back as it grows, so the hash is nearly done
// when the last byte lands. It answers the SHA256 once every byte is hashed,
// or "" if ctx ends first.
func (t *transfer) hash(ctx context.Context) string {
	h := sha256.New()
	buf := make([]byte, 4<<20)
	var at int64
	for {
		p := t.table.prefix()
		for at < p {
			n, err := t.file.ReadAt(buf[:min(int64(len(buf)), p-at)], at)
			if err != nil && !(errors.Is(err, io.EOF) && n > 0) {
				t.log.Warn("hashing stopped", "err", err)
				return ""
			}
			h.Write(buf[:n])
			at += int64(n)
			t.mu.Lock()
			t.hashed = at
			t.mu.Unlock()
			if ctx.Err() != nil {
				return ""
			}
		}
		if at == t.spec.Size {
			return hex.EncodeToString(h.Sum(nil))
		}
		select {
		case <-ctx.Done():
			return ""
		case <-t.kick:
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// finish checks the finished file and renames it into place.
func (t *transfer) finish(sum string) (Result, error) {
	// Every span done, so a stop before the rename only checks the hash again.
	if err := t.checkpoint(); err != nil {
		t.file.Close()
		return Result{}, diskError(err)
	}
	fi, err := t.file.Stat()
	t.file.Close()
	if err != nil {
		return Result{}, diskError(err)
	}
	if sum == "" {
		return Result{}, apperr.New(CodeDisk, "The downloaded file couldn't be read to check it.")
	}
	return t.place(fi.Size(), sum)
}

// place checks size and hash, then renames the partial file into place. A
// wrong hash keeps the data as <name>.part.corrupt.
func (t *transfer) place(size int64, sum string) (Result, error) {
	if t.spec.Size >= 0 && size != t.spec.Size {
		aside(t.part, ".corrupt")
		os.Remove(t.resume)
		return Result{}, apperr.New(CodeSizeMismatch, fmt.Sprintf("The file is %d bytes, but the server said it would be %d bytes.", size, t.spec.Size))
	}
	if t.spec.CheckHash && t.spec.SHA256 != "" && !strings.EqualFold(sum, t.spec.SHA256) {
		to, _ := aside(t.part, ".corrupt")
		os.Remove(t.resume)
		t.log.Warn("hash mismatch", "want", t.spec.SHA256, "got", sum, "kept", to)
		return Result{}, apperr.New(CodeHashMismatch, "The file's SHA256 doesn't match the one the service listed, so the file was kept aside as .part.corrupt. Choose Retry to download it again.")
	}
	if err := fsx.RenameNoReplace(t.part, t.spec.Path); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return Result{Path: t.part, Size: size, SHA256: sum},
				apperr.Wrap(err, CodeNameTaken, "A file with this name appeared in the folder while the download was running.")
		}
		return Result{}, diskError(err)
	}
	if err := os.Remove(t.resume); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.log.Warn("resume file left behind", "err", err)
	}
	// The queue logs the download done, with its note; this is the step.
	t.log.Debug("all bytes written", "bytes", size)
	return Result{Path: t.spec.Path, Size: size, SHA256: sum}, nil
}

// Place renames a finished partial file, which Run left at part because its
// name was taken, to path instead (the queue picks the new name).
func Place(part, path string) error {
	if err := fsx.RenameNoReplace(part, path); err != nil {
		return err
	}
	os.Remove(strings.TrimSuffix(part, ".part") + ".part.json")
	return nil
}

// errUnsynced is a checkpoint that wrote nothing because a sync of the file
// failed, now or before.
var errUnsynced = errors.New("the partial file couldn't be synced")

// checkpoint syncs the file, then writes what is on the disk to the resume
// file. The spans are read first, so they never claim bytes the sync missed.
// A sync that fails is the transfer's last: the system reports a failed
// write once for an open file, so a later sync that passes says nothing of
// the bytes written before it, and no resume file is written after it. The
// one from the last good sync stays (docs/spec.md, § 4 "Resume").
func (t *transfer) checkpoint() error {
	if t.unsynced != nil {
		return t.unsynced
	}
	spans := t.table.spans()
	if err := t.opts.flush(t.file); err != nil {
		t.unsynced = fmt.Errorf("%w: %w", errUnsynced, err)
		return t.unsynced
	}
	return t.saveResume(spans)
}

// saveResume writes the resume file with spans, which must be on the disk.
func (t *transfer) saveResume(spans []span) error {
	return writeResume(t.resume, resume{Format: resumeFormat, Identity: identityHash(t.spec.Identity), Size: t.spec.Size,
		ETag: t.spec.ETag, SHA256: t.spec.resumeHash(), Spans: spans})
}

// monitor writes checkpoints, renews links before they expire, drops slow and
// idle connections, and reports progress. A checkpoint whose sync fails ends
// the transfer through fail, as a disk failure.
func (t *transfer) monitor(ctx context.Context, done <-chan struct{}, fail context.CancelCauseFunc) {
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	var renewing sync.WaitGroup
	defer renewing.Wait()
	lastCheckpoint, lastReport := time.Now(), time.Time{}
	var history []sample
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case now := <-tick.C:
			if now.Sub(lastCheckpoint) >= t.opts.Checkpoint {
				err := t.checkpoint()
				if errors.Is(err, errUnsynced) {
					// What came since the last checkpoint may not be on the
					// disk, and nothing fetched from here on could be kept.
					fail(diskError(err))
					return
				}
				if err != nil {
					t.log.Warn("checkpoint failed", "err", err)
				}
				lastCheckpoint = now
			}
			if gen, due := t.links.due(now); due {
				renewing.Go(func() {
					if _, _, err := t.links.renew(ctx, gen); err == nil {
						t.log.Info("renewed the link before it expired")
					}
				})
			}
			t.judge(now)
			written := t.table.doneBytes()
			history = append(history, sample{now, written})
			for len(history) > 1 && now.Sub(history[0].at) > 5*time.Second {
				history = history[1:]
			}
			if now.Sub(lastReport) >= 500*time.Millisecond {
				lastReport = now
				t.opts.Progress(t.progress(written, speedOf(history)))
			}
		}
	}
}

func speedOf(h []sample) int64 {
	if len(h) < 2 {
		return 0
	}
	first, last := h[0], h[len(h)-1]
	if d := last.at.Sub(first.at).Seconds(); d > 0 {
		return int64(float64(last.bytes-first.bytes) / d)
	}
	return 0
}

func (t *transfer) progress(done, speed int64) Progress {
	t.mu.Lock()
	active, dropped, hashed := 0, t.dropped, t.hashed
	for _, w := range t.conns {
		if w.active && !w.netDown {
			active++
		}
	}
	t.mu.Unlock()
	t.table.mu.Lock()
	splits := t.table.splits
	t.table.mu.Unlock()
	return Progress{Done: done, Size: t.spec.Size, Speed: speed, Hashed: hashed, Connections: active,
		Chunks: t.table.snapshot(), ChunkSize: t.table.step, Sparse: t.sparse, Renewed: t.links.renewedAt(), Splits: splits,
		Dropped: dropped, Hashing: done == t.spec.Size && hashed < done}
}

// judge drops a connection slower than the floor over the window, judged
// after its grace, and one idle too long (docs/spec.md, § 4 "Chunks and
// connections"). Under a speed limit the floor is lowered to fit it.
func (t *transfer) judge(now time.Time) {
	floor := t.opts.Floor
	// Under a limit, half a connection's share of it, counting the other
	// downloads' connections too: the limit, not the server, holds them back.
	if share := t.opts.Limiter.share(); share > 0 {
		floor = min(floor, share/2)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, w := range t.conns {
		if !w.active {
			continue
		}
		if w.last.IsZero() {
			w.last = w.began
		}
		if now.Sub(w.last) >= t.opts.Idle {
			w.cancel(errIdle)
			t.dropped++
			continue
		}
		if floor <= 0 || w.first.IsZero() || now.Sub(w.first) < t.opts.SlowGrace {
			continue
		}
		from := sample{w.first, 0}
		for _, s := range w.samples {
			if now.Sub(s.at) <= t.opts.SlowWindow {
				break
			}
			from = s
		}
		if d := now.Sub(from.at).Seconds(); d > 0 && float64(w.bytes-from.bytes)/d < float64(floor) {
			w.cancel(errSlow)
			t.dropped++
		}
	}
}

func (t *transfer) watchConn(id int, cancel context.CancelCauseFunc) *watch {
	t.opts.Limiter.join()
	t.mu.Lock()
	defer t.mu.Unlock()
	w := &watch{began: time.Now(), cancel: cancel, active: true}
	if old := t.conns[id]; old != nil {
		w.netDown = old.netDown
	}
	t.conns[id] = w
	return w
}

func (t *transfer) unwatch(id int, w *watch) {
	t.opts.Limiter.leave()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.conns[id] == w {
		w.active = false // kept, so allDown sees a connection waiting to try again
	}
}

// answered stops judging and counting a request whose answer brings no bytes.
func (t *transfer) answered(w *watch) {
	t.mu.Lock()
	defer t.mu.Unlock()
	w.active = false
}

// forget drops a connection that has nothing left to fetch.
func (t *transfer) forget(id int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.conns, id)
}

// saw records n bytes received on a connection.
func (t *transfer) saw(w *watch, n int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	if w.first.IsZero() {
		w.first = now
	}
	w.bytes += n
	w.last = now
	w.netDown = false
	if k := len(w.samples); k == 0 || now.Sub(w.samples[k-1].at) >= time.Second {
		w.samples = append(w.samples, sample{now, w.bytes})
		if len(w.samples) > 64 {
			w.samples = w.samples[1:]
		}
	}
}

func (t *transfer) setNetDown(id int, down bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if w := t.conns[id]; w != nil {
		w.netDown = down
	}
}

// allDown marks connection id as unable to reach the server, and reports
// whether every connection now is: then the network is gone, not one server.
func (t *transfer) allDown(id int) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if w := t.conns[id]; w != nil {
		w.netDown = true
	}
	for _, w := range t.conns {
		if !w.netDown {
			return false
		}
	}
	return true
}

// whole fetches a file of unknown size, or from a server that won't do
// ranges, over one connection with no resume: its resume file says whose the
// partial file is and never that any of it is written, and goes with it at
// a stop. It never writes over a partial file that has progress.
func (t *transfer) whole(ctx context.Context) (Result, error) {
	if r, _ := readResume(t.resume); r != nil && r.fits(t.spec) {
		for _, s := range r.Spans {
			if s.Done {
				return Result{}, apperr.New(CodeNoRanges, noRanges)
			}
		}
	}
	if exists(t.part) || exists(t.resume) {
		if err := t.stale(); err != nil {
			return Result{}, err
		}
	}
	f, err := t.create()
	if err != nil {
		return Result{}, err
	}
	t.file = f
	fails, gen, redirects := 0, 0, 0
	for {
		h := sha256.New()
		var n int64
		n, gen, err = t.wholeOnce(ctx, h, gen)
		if err == nil {
			if err := f.Sync(); err != nil {
				f.Close()
				return Result{}, diskError(err)
			}
			f.Close()
			return t.place(n, hex.EncodeToString(h.Sum(nil)))
		}
		var r *retry
		if ctx.Err() != nil || !errors.As(err, &r) || r.network {
			f.Close()
			t.drop() // nothing in it can be carried on
			if errors.Is(err, errChanged) {
				err = apperr.New(CodeChanged, "The file changed on the server after the download started. Choose Retry to download it again.")
			}
			if r != nil && r.network {
				err = apperr.Wrap(err, apperr.Unreachable, "The server can't be reached. The download will continue when the network is back.")
			}
			if ctx.Err() != nil {
				err = context.Cause(ctx)
			}
			return Result{}, err
		}
		// A second redirect in a row stops, as a ranged download's does.
		if !r.redirect {
			redirects = 0
		} else if redirects++; redirects > 1 {
			f.Close()
			t.drop()
			return Result{}, apperr.New(CodeRedirected, "The server kept redirecting the download to another address.")
		}
		if !r.free {
			fails++
		}
		if fails >= t.opts.MaxAttempts {
			f.Close()
			t.drop()
			return Result{}, apperr.Wrap(err, CodeKeptFailing, "The server kept returning errors, so the download stopped. Model Grimoire will try again later.")
		}
		wait := time.Duration(0)
		if !r.now {
			wait = max(t.opts.Backoff(fails), r.after)
		}
		t.log.Info("retrying from the start", "why", r.Error(), "attempt", fails, "wait", wait.Round(time.Millisecond))
		select {
		case <-ctx.Done():
			f.Close()
			t.drop()
			return Result{}, context.Cause(ctx)
		case <-time.After(wait):
		}
		if err := f.Truncate(0); err != nil {
			f.Close()
			return Result{}, diskError(err)
		}
	}
}

// fill reads into p until it is full or the body ends. Unlike io.ReadFull it
// keeps the body's own error: io.EOF is the answer's end, while a body cut
// off (a chunked answer that stops early) is io.ErrUnexpectedEOF.
func fill(r io.Reader, p []byte) (int, error) {
	n := 0
	for n < len(p) {
		k, err := r.Read(p[n:])
		n += k
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

// wholeOnce is one attempt at the whole file.
func (t *transfer) wholeOnce(ctx context.Context, h hash.Hash, gen int) (int64, int, error) {
	link, g, err := t.links.get(ctx)
	if err != nil {
		return 0, gen, linkError(ctx, err)
	}
	gen = g
	// A body that stops sending is cut off like one that ends early: nothing
	// else bounds it (httpx's transfer client has no read deadline).
	rctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	req, err := http.NewRequestWithContext(rctx, http.MethodGet, link.URL, nil)
	if err != nil {
		return 0, gen, apperr.Wrap(err, CodeGone, "The download link can't be used.")
	}
	for k, v := range link.Header {
		req.Header[k] = v
	}
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := t.opts.Client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, gen, context.Cause(ctx)
		}
		if errors.Is(err, httpx.ErrBlockedAddress) {
			return 0, gen, blocked(err)
		}
		return 0, gen, &retry{why: "no answer", network: httpx.Unreachable(err), err: err}
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusOK:
		if webPage(resp) {
			return 0, gen, apperr.New(CodeWebPage, "The server returned a web page instead of the file. It may require you to sign in or accept terms in a browser.")
		}
		if t.spec.Size >= 0 && resp.ContentLength >= 0 && resp.ContentLength != t.spec.Size {
			return 0, gen, errChanged
		}
	case resp.StatusCode == http.StatusPartialContent:
		return 0, gen, &retry{why: "a part where the whole file was asked for"}
	default:
		err := t.answer(ctx, resp, 0, gen)
		if err == nil {
			err = &retry{why: fmt.Sprintf("unexpected answer %d", resp.StatusCode)}
		}
		return 0, gen, err
	}
	idle := time.AfterFunc(t.opts.Idle, func() { cancel(errIdle) })
	defer idle.Stop()
	body := arriving{resp.Body, func(n int) {
		t.arrived.Add(int64(n))
		idle.Reset(t.opts.Idle)
	}}
	bp := buffers.Get().(*[]byte)
	defer buffers.Put(bp)
	buf := *bp
	var n int64
	began := time.Now()
	lastReport := time.Time{}
	for {
		want, err := t.opts.Limiter.Take(ctx, len(buf))
		if err != nil {
			return n, gen, context.Cause(ctx)
		}
		k, rerr := fill(body, buf[:want])
		// A body with no length that runs past the known size is of a file
		// that changed, stopped at the first byte too many: one that never
		// ends would fill the drive.
		if t.spec.Size >= 0 && n+int64(k) > t.spec.Size {
			return n, gen, errChanged
		}
		if k > 0 {
			if _, err := t.file.WriteAt(buf[:k], n); err != nil {
				return n, gen, diskError(err)
			}
			h.Write(buf[:k])
			n += int64(k)
		}
		if now := time.Now(); now.Sub(lastReport) >= 500*time.Millisecond {
			lastReport = now
			speed := int64(0)
			if d := now.Sub(began).Seconds(); d > 0 {
				speed = int64(float64(n) / d)
			}
			t.opts.Progress(Progress{Done: n, Size: t.spec.Size, Speed: speed, Hashed: n, Connections: 1})
		}
		// Even an end of the body: once the read was cut off, by its caller
		// or for idling, what came last can't be told from the whole file.
		if rerr != nil && ctx.Err() != nil {
			return n, gen, context.Cause(ctx)
		}
		if rerr != nil && errors.Is(context.Cause(rctx), errIdle) {
			return n, gen, &retry{why: "nothing came for " + t.opts.Idle.String(), err: errIdle}
		}
		if rerr == io.EOF {
			if t.spec.Size >= 0 && n != t.spec.Size || resp.ContentLength >= 0 && n != resp.ContentLength {
				return n, gen, &retry{why: "the connection ended early", err: rerr}
			}
			return n, gen, nil
		}
		if rerr != nil {
			return n, gen, &retry{why: "the connection ended early", err: rerr}
		}
	}
}

// arriving hands each Read's bytes to seen as they arrive, not once a whole
// buffer has filled: a connection is judged by what it sends.
type arriving struct {
	r    io.Reader
	seen func(n int)
}

func (c arriving) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 {
		c.seen(n)
	}
	return n, err
}
