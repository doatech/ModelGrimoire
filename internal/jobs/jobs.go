// Package jobs runs the app's background work and keeps the Activity list
// (docs/architecture.md, "Library and jobs").
//
// A job waits its turn in a lane: one disk job at a time (walking, hashing,
// copying), one network job at a time (update checks, identify lookups), and a
// few light ones beside them. In each lane the person's jobs go ahead of
// background ones, and a background job gives way between items while one of
// the person's is waiting. A job stops at a safe point: its context is
// cancelled with a cause, and it returns once what it is doing can be left.
//
// jobs owns the jobs and activity tables. A change is written before it is
// announced, except live progress, which is kept in memory, announced a few
// times a second, and added to what the table says when jobs are read. Each
// job's goroutine is the only writer of its row, so its events go out in the
// order its row changed.
package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/store"
)

// Lane is where a job waits its turn.
type Lane string

const (
	Disk    Lane = "disk"    // one at a time: walking, hashing, copying, applying a plan
	Network Lane = "network" // one at a time: update checks, identify lookups
	Light   Lane = "light"   // beside the others, a few at once: a count, a re-check
)

// State is where a job is in its life.
type State string

const (
	Queued    State = "queued" // waiting for a turn, or giving way to the person's job
	Running   State = "running"
	Done      State = "done"
	Failed    State = "failed"
	Cancelled State = "cancelled"
)

// The causes a job's context is cancelled with.
var (
	ErrStopped     = apperr.New("stopped", "Stopped.")
	ErrAppStopping = apperr.New("app_stopping", "Stopped because Model Grimoire closed.")
)

var errClosing = apperr.New(apperr.Conflict, "Model Grimoire is closing.")

const (
	// progressEvery spaces progress events: a few a second at most
	// (docs/api.md, "Events").
	progressEvery = 250 * time.Millisecond
	// History and Activity keep the last 30 days, at most 1,000 entries each.
	keepFor = 30 * 24 * time.Hour
	keepMax = 1000
)

// Spec describes a job to add.
type Spec struct {
	Kind     string // what it does, for code: "scan", "move", "update-check"
	Lane     Lane
	Title    string // for people: "Scanning the library"
	ByPerson bool   // the person asked for it, rather than a schedule or a rule
}

// Job is a job as the API and its events show it.
type Job struct {
	ID       int64      `json:"id"`
	Kind     string     `json:"kind"`
	Lane     Lane       `json:"lane"`
	State    State      `json:"state"`
	Title    string     `json:"title"`
	ByPerson bool       `json:"byPerson"`
	Stopping bool       `json:"stopping"` // Stop was asked; it ends at its next safe point
	Progress *Progress  `json:"progress"`
	Error    *Failure   `json:"error"` // why it failed or was cancelled
	Created  time.Time  `json:"created"`
	Started  *time.Time `json:"started"`
	Finished *time.Time `json:"finished"`
}

// Progress is how far a job has got.
type Progress struct {
	Done  int64  `json:"done"`
	Total int64  `json:"total"`          // 0 while it isn't known
	Note  string `json:"note,omitempty"` // what it is on, for people
}

// Failure is the error a job ended with, or the cause it was stopped with.
type Failure struct {
	Code    apperr.Code `json:"code"`
	Message string      `json:"message"`
}

// Window is a page of jobs (docs/api.md, "Conventions").
type Window struct {
	Total  int   `json:"total"`
	Offset int   `json:"offset"`
	Items  []Job `json:"items"`
}

// Func is a job's work. Its context ends when the person stops the job or the
// app closes, with ErrStopped or ErrAppStopping as the cause. Between items it
// calls Task.GiveWay, which also returns that cause once the context has
// ended, so the job stops at a safe point by returning it. An error returned
// after the context ended cancels the job; any other error fails it, and
// apperr gives the sentence people see.
type Func func(ctx context.Context, t *Task) error

// Runner runs jobs and keeps their history and the Activity list.
type Runner struct {
	db  *store.Store
	hub *events.Hub
	log *slog.Logger

	lanes map[Lane]*lane // fixed in New
	wake  chan struct{}  // 1: progress waits to be announced

	mu     sync.Mutex
	live   map[int64]*entry // queued and running jobs
	closed bool             // the app is stopping: no new jobs
	wg     sync.WaitGroup   // a goroutine per live job, and the progress announcer
}

// lane holds one lane's turns. Guarded by Runner.mu.
type lane struct {
	size    int      // jobs that run at once
	running int      // turns taken
	waiting []*entry // the person's jobs first, then oldest first
}

// entry is a live job. Its job's id, kind, lane, title and creation time never
// change; the rest is guarded by Runner.mu.
type entry struct {
	job     Job
	cancel  context.CancelCauseFunc
	grant   chan struct{} // 1: a turn handed over while it waited
	holding bool          // it has a turn in its lane
	dirty   bool          // progress not announced yet
	gaveWay int           // turns it handed on and got back (Task.GaveWay)
}

// New returns a runner. Jobs left unfinished by the last run are marked
// failed: a job is a function in memory, so it can't go on, and its service
// queues it again if it is still needed.
func New(ctx context.Context, db *store.Store, hub *events.Hub, log *slog.Logger) (*Runner, error) {
	r := &Runner{
		db: db, hub: hub, log: log.With("component", "jobs"),
		lanes: map[Lane]*lane{Disk: {size: 1}, Network: {size: 1}, Light: {size: 4}},
		wake:  make(chan struct{}, 1),
		live:  map[int64]*entry{},
	}
	err := db.Write(ctx, func(tx *sql.Tx) error {
		ms := time.Now().UnixMilli()
		_, err := tx.ExecContext(ctx, `UPDATE jobs SET state = 'failed', error_code = 'interrupted',
			error_text = 'Model Grimoire closed before this finished.', finished_ms = ?
			WHERE state IN ('queued', 'running')`, ms)
		if err != nil {
			return err
		}
		if err := pruneJobs(ctx, tx, ms); err != nil {
			return err
		}
		return pruneActivity(ctx, tx, ms)
	})
	if err != nil {
		return nil, fmt.Errorf("tidying the job history: %w", err)
	}
	return r, nil
}

// Run announces progress until ctx ends, then stops every job and returns once
// they have all returned.
func (r *Runner) Run(ctx context.Context) error {
	r.wg.Go(func() { r.announceProgress(ctx) })
	<-ctx.Done()
	r.mu.Lock()
	r.closed = true
	for _, e := range r.live {
		e.cancel(ErrAppStopping)
	}
	r.mu.Unlock()
	r.wg.Wait()
	return nil
}

// Add queues a job and returns it. It starts when its lane has a turn for it,
// which may be at once. Jobs may be added before Run starts.
func (r *Runner) Add(ctx context.Context, spec Spec, fn Func) (Job, error) {
	if _, ok := r.lanes[spec.Lane]; !ok || spec.Kind == "" || spec.Title == "" {
		return Job{}, fmt.Errorf("jobs: incomplete spec %+v", spec)
	}
	r.mu.Lock()
	closed := r.closed
	r.mu.Unlock()
	if closed {
		return Job{}, errClosing
	}
	created := now()
	j := Job{Kind: spec.Kind, Lane: spec.Lane, State: Queued, Title: spec.Title, ByPerson: spec.ByPerson, Created: created}
	err := r.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO jobs (kind, lane, state, title, by_person, created_ms)
			VALUES (?, ?, ?, ?, ?, ?)`, j.Kind, j.Lane, j.State, j.Title, j.ByPerson, created.UnixMilli())
		if err != nil {
			return err
		}
		j.ID, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return Job{}, fmt.Errorf("adding a %s job: %w", spec.Kind, err)
	}

	r.mu.Lock()
	if r.closed {
		// The app began stopping while the row was written.
		r.mu.Unlock()
		r.end(j.ID, Cancelled, failure(ErrAppStopping), nil, now())
		return Job{}, errClosing
	}
	jctx, cancel := context.WithCancelCause(context.Background())
	e := &entry{job: j, cancel: cancel, grant: make(chan struct{}, 1)}
	r.live[j.ID] = e
	r.publish("job.added", e)
	// The turn or the place in line is taken here, so jobs keep the order
	// they were added in, whichever goroutine runs first.
	waits := r.take(e)
	// Under the lock, so before Run sees closed and starts waiting.
	r.wg.Go(func() { r.run(jctx, e, waits, fn) })
	r.mu.Unlock()
	return j, nil
}

// Stop asks a job to stop at its next safe point and returns it as it is now.
// A job that has already ended is returned as it is.
func (r *Runner) Stop(ctx context.Context, id int64) (Job, error) {
	r.mu.Lock()
	if e, ok := r.live[id]; ok {
		if !e.job.Stopping {
			e.job.Stopping = true
			r.publish("job.changed", e)
		}
		e.cancel(ErrStopped)
		j := e.job
		r.mu.Unlock()
		return j, nil
	}
	r.mu.Unlock()
	return r.Get(ctx, id)
}

// Task is a running job's side of the runner.
type Task struct {
	r *Runner
	e *entry
}

// ID is the job's id, for Activity entries that refer to it.
func (t *Task) ID() int64 { return t.e.job.ID }

// Progress records how far the job has got. Call it as often as is natural:
// it is announced a few times a second at most.
func (t *Task) Progress(p Progress) {
	r := t.r
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.live[t.e.job.ID] != t.e {
		return // ended; a goroutine the job left behind
	}
	t.e.job.Progress = &p
	t.e.dirty = true
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// LowerPriority runs the calling goroutine's thread at background priority,
// as a disk job's own goroutine runs, until end is called: for the goroutines
// a disk job starts (a walk per drive).
func (t *Task) LowerPriority() (end func()) {
	if t.e.job.Lane != Disk {
		return func() {}
	}
	end, err := lowerPriority()
	if err != nil {
		t.r.log.Warn("couldn't lower a disk job's priority", "err", err)
		return func() {}
	}
	return end
}

// GiveWay is called between items. Once the job's context has ended it returns
// the cause, which the job returns to stop. A background job hands its turn to
// a job of the person's waiting in its lane, waits until its turn comes back,
// and goes on.
func (t *Task) GiveWay(ctx context.Context) error {
	return t.giveWay(ctx, false)
}

// Yield is GiveWay for a background job that goes on for hours (identifying
// new files): it hands its turn to any job waiting in its lane, the daily
// update check too, and goes on behind them.
func (t *Task) Yield(ctx context.Context) error {
	return t.giveWay(ctx, true)
}

func (t *Task) giveWay(ctx context.Context, toAll bool) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	r, e := t.r, t.e
	l := r.lanes[e.job.Lane]
	r.mu.Lock()
	yield := !e.job.ByPerson && len(l.waiting) > 0 && (toAll || l.waiting[0].job.ByPerson)
	progress := e.job.Progress
	r.mu.Unlock()
	if !yield {
		return nil
	}
	r.save(e.job.ID, `UPDATE jobs SET state = 'queued', progress = ? WHERE id = ?`, progressJSON(progress), e.job.ID)
	r.mu.Lock()
	e.job.State = Queued
	r.publish("job.changed", e)
	if toAll {
		l.waiting = append(l.waiting, e) // behind every job waiting now
	} else {
		l.insert(e) // ahead of newer background jobs, behind the person's
	}
	r.release(e)
	r.mu.Unlock()
	if err := r.wait(ctx, e); err != nil {
		return err
	}
	r.mu.Lock()
	e.gaveWay++
	r.mu.Unlock()
	r.markRunning(e)
	return nil
}

// GaveWay counts the turns the job has handed on, by GiveWay or Yield, and
// got back. Another job ran in each: a job that keeps what it read of the
// disk from one item to the next asks here after giving way, and reads again
// when the count has moved.
func (t *Task) GaveWay() int {
	t.r.mu.Lock()
	defer t.r.mu.Unlock()
	return t.e.gaveWay
}

// run is a job's goroutine: wait for a turn, do the work, write how it ended.
func (r *Runner) run(ctx context.Context, e *entry, waits bool, fn Func) {
	err := context.Cause(ctx) // stopped before it started
	if waits {
		err = r.wait(ctx, e)
	}
	if err == nil {
		r.markRunning(e)
		if e.job.Lane == Disk {
			// Its thread at background priority, so the PC stays responsive.
			if end, berr := lowerPriority(); berr != nil {
				r.log.Warn("couldn't lower a disk job's priority", "err", berr)
			} else {
				defer end()
			}
		}
		err = call(ctx, &Task{r: r, e: e}, fn)
	}
	state, fail := Done, (*Failure)(nil)
	_, panicked := errors.AsType[panicError](err)
	switch {
	case err == nil:
	case ctx.Err() != nil && !panicked:
		state, fail = Cancelled, failure(context.Cause(ctx))
	default:
		state, fail = Failed, failure(err)
		if fail.Code == apperr.Internal {
			r.log.Error("job failed", "id", e.job.ID, "kind", e.job.Kind, "err", err)
		}
	}
	r.log.Info("job ended", "id", e.job.ID, "kind", e.job.Kind, "state", state)

	r.mu.Lock()
	progress := e.job.Progress
	r.mu.Unlock()
	finished := now()
	r.end(e.job.ID, state, fail, progress, finished)

	r.mu.Lock()
	e.job.State, e.job.Error, e.job.Finished, e.job.Stopping = state, fail, &finished, false
	delete(r.live, e.job.ID)
	r.publish("job.done", e)
	if e.holding {
		r.release(e)
	}
	r.mu.Unlock()
	e.cancel(nil)
}

// panicError is a job's panic, kept as its error: the job fails with an
// internal error and the runner carries on.
type panicError struct {
	value any
	stack []byte
}

func (p panicError) Error() string { return fmt.Sprintf("panic: %v\n%s", p.value, p.stack) }

func call(ctx context.Context, t *Task, fn Func) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = panicError{p, debug.Stack()}
		}
	}()
	return fn(ctx, t)
}

func failure(err error) *Failure {
	e := apperr.From(err)
	return &Failure{Code: e.Code, Message: e.Message}
}

// take gives e a turn if its lane has one free, or else a place in line, and
// reports whether e must wait for its turn. r.mu is held.
func (r *Runner) take(e *entry) bool {
	l := r.lanes[e.job.Lane]
	// A free turn means nobody is waiting: release hands turns on at once.
	if l.running < l.size {
		l.running++
		e.holding = true
		return false
	}
	l.insert(e)
	return true
}

// wait blocks until release hands e a turn, or ctx ends. A turn handed over
// as ctx ends is kept, and given back when the job ends.
func (r *Runner) wait(ctx context.Context, e *entry) error {
	select {
	case <-e.grant:
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		return nil
	case <-ctx.Done():
		r.mu.Lock()
		r.lanes[e.job.Lane].remove(e)
		r.mu.Unlock()
		return context.Cause(ctx)
	}
}

// release gives back e's turn and hands free turns to the first in line.
// r.mu is held.
func (r *Runner) release(e *entry) {
	l := r.lanes[e.job.Lane]
	e.holding = false
	l.running--
	for l.running < l.size && len(l.waiting) > 0 {
		next := l.waiting[0]
		l.waiting = slices.Delete(l.waiting, 0, 1)
		l.running++
		next.holding = true
		next.grant <- struct{}{} // never blocks: one turn per wait, and a job waits once at a time
	}
}

func (l *lane) insert(e *entry) {
	i := slices.IndexFunc(l.waiting, func(w *entry) bool {
		if e.job.ByPerson != w.job.ByPerson {
			return e.job.ByPerson
		}
		return e.job.ID < w.job.ID
	})
	if i < 0 {
		i = len(l.waiting)
	}
	l.waiting = slices.Insert(l.waiting, i, e)
}

func (l *lane) remove(e *entry) {
	if i := slices.Index(l.waiting, e); i >= 0 {
		l.waiting = slices.Delete(l.waiting, i, i+1)
	}
}

func (r *Runner) markRunning(e *entry) {
	started := now()
	r.save(e.job.ID, `UPDATE jobs SET state = 'running', started_ms = coalesce(started_ms, ?) WHERE id = ?`,
		started.UnixMilli(), e.job.ID)
	r.mu.Lock()
	e.job.State = Running
	if e.job.Started == nil {
		e.job.Started = &started
	}
	r.publish("job.changed", e)
	r.mu.Unlock()
}

// end writes how a job ended, and prunes the history.
func (r *Runner) end(id int64, state State, fail *Failure, progress *Progress, finished time.Time) {
	var code, text string
	if fail != nil {
		code, text = string(fail.Code), fail.Message
	}
	ctx := context.Background()
	err := r.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE jobs SET state = ?, progress = ?, error_code = ?, error_text = ?,
			finished_ms = ? WHERE id = ?`, state, progressJSON(progress), code, text, finished.UnixMilli(), id)
		if err != nil {
			return err
		}
		return pruneJobs(ctx, tx, finished.UnixMilli())
	})
	if err != nil {
		r.log.Error("saving a finished job", "id", id, "err", err)
	}
}

// save writes a change to a job's row. It doesn't take the job's context:
// that may have ended, and the history is written all the same.
func (r *Runner) save(id int64, query string, args ...any) {
	ctx := context.Background()
	err := r.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, query, args...)
		return err
	})
	if err != nil {
		r.log.Error("saving a job", "id", id, "err", err)
	}
}

// publish announces e's job; r.mu is held, so a job's events leave in the
// order its state changed.
func (r *Runner) publish(typ string, e *entry) {
	e.dirty = false
	r.hub.Publish(typ, e.job)
}

// announceProgress publishes progress as it comes, then rests, so each job
// sends a few progress events a second at most and its last progress is never
// held back for long.
func (r *Runner) announceProgress(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
		}
		r.mu.Lock()
		for _, e := range r.live {
			if e.dirty {
				r.publish("job.changed", e)
			}
		}
		r.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(progressEvery):
		}
	}
}

const jobColumns = `id, kind, lane, state, title, by_person, progress, error_code, error_text,
	created_ms, started_ms, finished_ms`

// List returns a window of jobs: running ones first, then queued ones in the
// order they will run, then finished ones, newest first.
func (r *Runner) List(ctx context.Context, offset, limit int) (Window, error) {
	tx, err := r.db.Read().BeginTx(ctx, nil)
	if err != nil {
		return Window{}, err
	}
	defer tx.Rollback()
	w := Window{Offset: offset, Items: []Job{}}
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM jobs`).Scan(&w.Total); err != nil {
		return Window{}, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+jobColumns+` FROM jobs ORDER BY
		CASE state WHEN 'running' THEN 0 WHEN 'queued' THEN 1 ELSE 2 END,
		CASE state WHEN 'queued' THEN -by_person ELSE 0 END,
		CASE WHEN state IN ('running', 'queued') THEN id ELSE -coalesce(finished_ms, 0) END,
		id DESC
		LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return Window{}, err
	}
	defer rows.Close()
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return Window{}, err
		}
		w.Items = append(w.Items, j)
	}
	if err := rows.Err(); err != nil {
		return Window{}, err
	}
	r.addLive(w.Items)
	return w, nil
}

// Get returns one job.
func (r *Runner) Get(ctx context.Context, id int64) (Job, error) {
	row := r.db.Read().QueryRowContext(ctx, `SELECT `+jobColumns+` FROM jobs WHERE id = ?`, id)
	j, err := scanJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, apperr.New(apperr.NotFound, "There is no such job.")
	}
	if err != nil {
		return Job{}, err
	}
	items := []Job{j}
	r.addLive(items)
	return items[0], nil
}

// addLive adds what only memory holds to jobs read from the table: live
// progress, and whether Stop was asked. The row's state is never older than
// memory's, as it is written first.
func (r *Runner) addLive(jobs []Job) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range jobs {
		j := &jobs[i]
		if e, ok := r.live[j.ID]; ok && (j.State == Queued || j.State == Running) {
			j.Progress, j.Stopping = e.job.Progress, e.job.Stopping
		}
	}
}

func scanJob(row interface{ Scan(...any) error }) (Job, error) {
	var (
		j                 Job
		progress          sql.NullString
		code, text        string
		created           int64
		started, finished sql.NullInt64
	)
	err := row.Scan(&j.ID, &j.Kind, &j.Lane, &j.State, &j.Title, &j.ByPerson, &progress, &code, &text,
		&created, &started, &finished)
	if err != nil {
		return Job{}, err
	}
	if progress.Valid {
		j.Progress = new(Progress)
		if err := json.Unmarshal([]byte(progress.String), j.Progress); err != nil {
			return Job{}, fmt.Errorf("job %d progress: %w", j.ID, err)
		}
	}
	if code != "" {
		j.Error = &Failure{Code: apperr.Code(code), Message: text}
	}
	j.Created = msTime(created)
	if started.Valid {
		t := msTime(started.Int64)
		j.Started = &t
	}
	if finished.Valid {
		t := msTime(finished.Int64)
		j.Finished = &t
	}
	return j, nil
}

func progressJSON(p *Progress) any {
	if p == nil {
		return nil
	}
	b, _ := json.Marshal(p)
	return string(b)
}

// pruneJobs keeps the finished jobs of the last 30 days, at most 1,000.
func pruneJobs(ctx context.Context, tx *sql.Tx, nowMS int64) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM jobs WHERE finished_ms < ? OR id IN (
		SELECT id FROM jobs WHERE finished_ms IS NOT NULL
		ORDER BY finished_ms DESC, id DESC LIMIT -1 OFFSET ?)`, nowMS-keepFor.Milliseconds(), keepMax)
	return err
}

// now is the time at the database's precision, so what is announced is what a
// read returns.
func now() time.Time { return msTime(time.Now().UnixMilli()) }

func msTime(ms int64) time.Time { return time.UnixMilli(ms).UTC() }
