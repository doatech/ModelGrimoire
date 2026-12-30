// Package queue is the download queue: a state machine kept in the downloads
// table, workers for the files-at-once setting, retries, waiting for the
// network, the speed limit and its time window, and recovery after a restart
// (docs/spec.md, § 4; docs/architecture.md, "Downloads").
//
// queue owns the downloads table. It moves bytes through transfer and asks a
// Resolver, backed by the services, what a download's link answers. A change
// is written before it is announced.
package queue

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/settings"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/store"
	"github.com/doatech/modelgrimoire/internal/transfer"
)

// State is where a download is (docs/spec.md, § 4 "The queue").
type State string

const (
	Queued      State = "queued"
	NeedsYou    State = "needs_you"
	Downloading State = "downloading"
	Waiting     State = "waiting" // for the network
	Paused      State = "paused"
	Failed      State = "failed"
	Done        State = "done"
	Cancelled   State = "cancelled"
)

// Codes of the queue's own refusals and failures.
const (
	CodeAlreadyQueued apperr.Code = "already_queued"
	CodeNoFolder      apperr.Code = "no_folder"
	CodeWrongState    apperr.Code = "wrong_state"
	CodeExpired       apperr.Code = "expired"
)

// Retry schedule and limits (docs/spec.md, § 4).
var retryAfter = []time.Duration{30 * time.Second, 2 * time.Minute, 10 * time.Minute}

// networkChecks is when a host is looked at again while waiting for the
// network: after 2, 5, 10 and 20 s, then every 30 s.
var networkChecks = []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second, 20 * time.Second, 30 * time.Second}

const (
	networkGiveUp = 30 * time.Minute // waiting this long without progress fails the download
	spareSpace    = 64 << 20         // free beyond what is left to fetch
)

// Folder is a library folder and a path in it, as the API names folders.
type Folder struct {
	Root string `json:"root"`
	Path string `json:"path"`
}

// Failure is why a download stopped.
type Failure struct {
	Code    apperr.Code `json:"code"`
	Message string      `json:"message"`
}

// Download is one row of the queue, as the API shows it. Speed, ETA and
// connections are live; the rest is the table.
type Download struct {
	ID          int64      `json:"id"`
	State       State      `json:"state"`
	Position    float64    `json:"position"` // the order; lower comes first
	Title       string     `json:"title"`
	File        string     `json:"file"`
	Dest        *Folder    `json:"dest"` // nil while it needs a folder
	Size        *int64     `json:"size"` // nil when the server won't say
	DoneBytes   int64      `json:"doneBytes"`
	Speed       int64      `json:"speed"`
	ETA         int64      `json:"eta"` // milliseconds; 0 when not known
	Connections int        `json:"connections"`
	Source      string     `json:"source"`
	Host        string     `json:"host"`
	Link        string     `json:"link"` // where it comes from, without query or user info
	SHA256      string     `json:"sha256"`
	Checked     bool       `json:"checked"` // done, its SHA256 compared with the one its service gave
	Note        string     `json:"note"`
	Kind        string     `json:"kind"`    // what it was placed as
	Base        string     `json:"base"`    // its base model, folded
	Reading     *Reading   `json:"reading"` // how its header and its service read it; nil for none
	Error       *Failure   `json:"error"`
	Attempts    int        `json:"attempts"`
	RetryAt     *time.Time `json:"retryAt"`
	Created     time.Time  `json:"created"`
	Started     *time.Time `json:"started"`
	Finished    *time.Time `json:"finished"`
	Removed     *time.Time `json:"removed"`

	identity string
	url      string
	etag     string
	info     string
	version  string
	local    bool // the person typed its link to their own network, as Add found it: only then are local addresses reached
}

// Detail is one download with what its expanded row shows.
type Detail struct {
	Download
	Chunks     []transfer.Chunk `json:"chunks"`
	ChunkSize  int64            `json:"chunkSize"`  // planned, from the transfer or its resume file; 0 for a file fetched whole
	PartFile   string           `json:"partFile"`   // for showing only; "" once finished, when it is gone
	ResumeFile string           `json:"resumeFile"` // as PartFile
	Path       string           `json:"path"`       // the finished file, for showing only; "" until then
	Sparse     bool             `json:"sparse"`
	Disk       string           `json:"disk"` // "ssd", "hdd" or ""
	Renewed    *time.Time       `json:"renewed"`
	Splits     int              `json:"splits"`
	Dropped    int              `json:"dropped"`
	Hashing    bool             `json:"hashing"`
	// Model is the library's model at the finished file's place, for
	// Downloads' Open; nil until the library has it, or once it is moved
	// or gone.
	Model *int64 `json:"model"`
}

// Probe is what a download's link answers now.
type Probe struct {
	Size   int64 // -1 when the server won't say
	ETag   string
	SHA256 string
	Ranges bool
	Host   string
}

// Resolver connects the queue to the services: what a link names, the first
// bytes of a file (its header), what a download's link answers, and where
// transfer gets its bytes. Its failures are apperr codes; apperr.Unreachable
// means the network is gone.
type Resolver interface {
	Resolve(ctx context.Context, link string) (source.Resolved, error)
	Head(ctx context.Context, service string, f source.File, n int64) ([]byte, error)
	Probe(ctx context.Context, d Download) (Probe, error)
	Source(d Download) transfer.Source
}

// Options are the queue's dependencies.
type Options struct {
	Settings func() settings.Settings
	Resolver Resolver
	Library  *library.Library
	Transfer transfer.Options // the client, the shared limiter, the log
	Log      *slog.Logger

	// For tests: how a file is fetched, and how much room a drive has.
	Run       func(context.Context, transfer.Spec, transfer.Options) (transfer.Result, error)
	FreeSpace func(dir string) (int64, error)
	DriveKind func(path string) string
	// Finished hears of a download that ended done (with a Note when the
	// same file was there already), or failed for good.
	Finished func(Download)
	// Metered says whether the network is metered now (Windows' word); nil
	// for never.
	Metered func() bool
}

// Queue is the download queue.
type Queue struct {
	db   *store.Store
	hub  *events.Hub
	opts Options
	log  *slog.Logger
	kick chan struct{} // wakes the scheduler; capacity 1, a pending wake is enough

	mu       sync.Mutex
	running  map[int64]*worker
	waiting  map[int64]wait // downloads waiting for the network, by id
	forgot   int            // waits ended so far (endWait): a check reads it before the rows
	checking map[int64]bool // a network check is under way
	wg       sync.WaitGroup
	resolved resolvedLinks
	held     string // why nothing downloads now: HeldWindow, HeldMetered or ""
}

// Why the whole queue waits.
const (
	HeldWindow  = "window"  // outside the download hours
	HeldMetered = "metered" // the network is metered, and the setting says to wait
)

// Held says why the whole queue waits now, "" when it doesn't.
func (q *Queue) Held() string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.held
}

// wait is how long a download has waited for the network.
type wait struct {
	since time.Time // its last byte, or its first failure when none came
	// When a check that found the host answering put it back in line; zero
	// once it starts. The time it spends in line is no wait (start).
	lined time.Time
}

// worker is a download being fetched.
type worker struct {
	cancel   context.CancelCauseFunc
	done     chan struct{}
	progress transfer.Progress
	lastByte time.Time // when its bytes last grew; zero before any came
	// The drive it fetches to, once its size is known, and the bytes it
	// had then: what it still needs there is reserved (reserve).
	drive     string
	size, had int64
}

// New returns the queue kept in db. Run starts it.
func New(db *store.Store, hub *events.Hub, opts Options) *Queue {
	if opts.Log == nil {
		opts.Log = slog.New(slog.DiscardHandler)
	}
	if opts.Run == nil {
		opts.Run = transfer.Run
	}
	if opts.FreeSpace == nil {
		opts.FreeSpace = fsx.FreeSpace
	}
	if opts.DriveKind == nil {
		opts.DriveKind = fsx.DriveKind
	}
	if opts.Finished == nil {
		opts.Finished = func(Download) {}
	}
	if opts.Transfer.Limiter == nil {
		opts.Transfer.Limiter = transfer.NewLimiter()
	}
	log := opts.Log.With("component", "queue")
	opts.Transfer.Log = log
	return &Queue{db: db, hub: hub, opts: opts, log: log, kick: make(chan struct{}, 1),
		running: map[int64]*worker{}, waiting: map[int64]wait{}, checking: map[int64]bool{}}
}

// Kick wakes the scheduler: settings changed, or a timer may have.
func (q *Queue) Kick() {
	select {
	case q.kick <- struct{}{}:
	default:
	}
}

// Stop causes: why a running download was stopped.
var (
	errPaused     = errors.New("paused")
	errCancelled  = errors.New("cancelled")
	errOutside    = errors.New("outside the download window")
	errMetered    = errors.New("the network is metered")
	errAppStopped = errors.New("the app is stopping")
	errFewer      = errors.New("fewer files at once")
)

// Run schedules downloads until ctx ends, then stops them at a safe point
// (a last checkpoint) and returns once every worker has.
func (q *Queue) Run(ctx context.Context) error {
	if err := q.recover(ctx); err != nil {
		return err
	}
	defer q.wg.Wait()
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		next := q.schedule(ctx)
		timer.Reset(max(time.Until(next), 10*time.Millisecond))
		select {
		case <-ctx.Done():
			q.stopAll(errAppStopped)
			return nil
		case <-q.kick:
		case <-timer.C:
		}
	}
}

// recover puts downloads the last run left fetching back in the queue; they
// carry on from their .part files (docs/spec.md, § 4).
func (q *Queue) recover(ctx context.Context) error {
	return q.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE downloads SET state = 'queued', retry_at = NULL
			WHERE state IN ('downloading', 'waiting')`)
		return err
	})
}

// stopAll stops every running download with cause and waits for them.
func (q *Queue) stopAll(cause error) {
	q.mu.Lock()
	ws := make([]*worker, 0, len(q.running))
	for _, w := range q.running {
		w.cancel(cause)
		ws = append(ws, w)
	}
	q.mu.Unlock()
	for _, w := range ws {
		<-w.done
	}
}

// schedule starts what may start now, and answers when to look again.
func (q *Queue) schedule(ctx context.Context) time.Time {
	now := time.Now()
	next := now.Add(time.Minute) // window edges and clock changes
	s := q.opts.Settings().Downloads
	limit, allowed, edge := window(s, now)
	q.opts.Transfer.Limiter.SetRate(limit)
	if !edge.IsZero() && edge.Before(next) {
		next = edge
	}

	if err := q.retryDue(ctx, now); err != nil {
		q.log.Warn("couldn't requeue failed downloads", "err", err)
	}
	if t, err := q.nextRetry(ctx); err == nil && !t.IsZero() && t.Before(next) {
		next = t
	}
	if t := q.checkNetwork(ctx, now); !t.IsZero() && t.Before(next) {
		next = t
	}

	held := ""
	switch {
	case !allowed:
		held = HeldWindow
	case s.PauseMetered && q.opts.Metered != nil && q.opts.Metered():
		held = HeldMetered
	}
	q.mu.Lock()
	running := len(q.running)
	was := q.held
	q.held = held
	q.mu.Unlock()
	if held != was {
		q.hub.Publish("downloads.held", map[string]string{"held": held})
	}
	if held != "" {
		if running > 0 {
			q.stopAll(map[string]error{HeldWindow: errOutside, HeldMetered: errMetered}[held])
		}
		return next
	}
	if running > s.FilesAtOnce {
		q.stopFewer(running - s.FilesAtOnce)
		return next
	}
	if running == s.FilesAtOnce {
		return next
	}
	ids, err := q.nextQueued(ctx, s.FilesAtOnce-running)
	if err != nil {
		q.log.Warn("couldn't read the queue", "err", err)
		return next
	}
	for _, id := range ids {
		q.start(ctx, id)
	}
	return next
}

// stopFewer stops the last n running downloads in queue order, after files
// at once was lowered; they go back to the queue.
func (q *Queue) stopFewer(n int) {
	ids, err := q.runningByPosition(context.Background())
	if err != nil {
		return
	}
	for i := len(ids) - 1; i >= 0 && n > 0; i-- {
		q.mu.Lock()
		if w := q.running[ids[i]]; w != nil {
			w.cancel(errFewer)
			n--
		}
		q.mu.Unlock()
	}
}

// SpeedLimit is the limit in force at now: the speed limit, or the timed
// one in its hours; 0 for none.
func SpeedLimit(s settings.Downloads, now time.Time) int64 {
	limit, _, _ := window(s, now)
	return limit
}

// window says what the speed limit is now, whether downloads may run, and
// when that next changes (the zero time when it doesn't).
func window(s settings.Downloads, now time.Time) (limit int64, allowed bool, edge time.Time) {
	limit, allowed = s.SpeedLimit, true
	if s.Timed.Mode == "off" {
		return limit, allowed, time.Time{}
	}
	in, edge := inWindow(s.Timed.Start, s.Timed.End, now)
	switch s.Timed.Mode {
	case "limit":
		if in {
			limit = s.Timed.Limit
		}
	case "window":
		allowed = in
	}
	return limit, allowed, edge
}

// inWindow reports whether now (local time) is in the daily window from start
// to end, "HH:MM", which may cross midnight, and when it next opens or closes.
func inWindow(start, end string, now time.Time) (bool, time.Time) {
	at := func(hhmm string, day time.Time) time.Time {
		var h, m int
		fmt.Sscanf(hhmm, "%d:%d", &h, &m)
		return time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, now.Location())
	}
	s, e := at(start, now), at(end, now)
	if !e.After(s) { // crosses midnight: the window that began yesterday may still be open
		if now.Before(e) {
			return true, e
		}
		e = e.AddDate(0, 0, 1)
	}
	switch {
	case now.Before(s):
		return false, s
	case now.Before(e):
		return true, e
	default:
		return false, s.AddDate(0, 0, 1)
	}
}

func nowMS() int64 { return time.Now().UnixMilli() }
