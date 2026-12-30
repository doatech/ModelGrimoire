package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/store"
)

type fixture struct {
	r    *Runner
	db   *store.Store
	sub  *events.Subscription
	seen []events.Event
	stop func() // ends Run and waits for it
}

// start opens a database and runs a runner on it until the test ends. Call it
// inside a synctest bubble.
func start(t *testing.T) *fixture {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "grimoire.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	hub := events.New("run")
	r, err := New(t.Context(), db, hub, log)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{r: r, db: db, sub: hub.Subscribe(10000)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		r.Run(ctx)
		close(done)
	}()
	var once sync.Once
	f.stop = func() { once.Do(func() { cancel(); <-done }) }
	t.Cleanup(func() {
		f.stop()
		f.sub.Close()
		db.Close()
	})
	return f
}

func (f *fixture) add(t *testing.T, spec Spec, fn Func) Job {
	t.Helper()
	j, err := f.r.Add(context.Background(), spec, fn)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func (f *fixture) get(t *testing.T, j Job) Job {
	t.Helper()
	got, err := f.r.Get(context.Background(), j.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (f *fixture) wantStates(t *testing.T, jobs []Job, want ...State) {
	t.Helper()
	var got []State
	for _, j := range jobs {
		got = append(got, f.get(t, j).State)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("states %v, want %v", got, want)
	}
}

// jobEvents returns the events published so far about job id.
func (f *fixture) jobEvents(t *testing.T, id int64) (types []string, jobs []Job) {
	t.Helper()
	for drained := false; !drained; {
		select {
		case ev := <-f.sub.C():
			f.seen = append(f.seen, ev)
		default:
			drained = true
		}
	}
	for _, ev := range f.seen {
		if !strings.HasPrefix(ev.Type, "job.") {
			continue
		}
		var j Job
		if err := json.Unmarshal(ev.Data, &j); err != nil {
			t.Fatal(err)
		}
		if j.ID == id {
			types, jobs = append(types, ev.Type), append(jobs, j)
		}
	}
	return types, jobs
}

// trail records what jobs did, in order.
type trail struct {
	mu    sync.Mutex
	steps []string
}

func (tr *trail) add(s string) {
	tr.mu.Lock()
	tr.steps = append(tr.steps, s)
	tr.mu.Unlock()
}

func (tr *trail) want(t *testing.T, want ...string) {
	t.Helper()
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if !slices.Equal(tr.steps, want) {
		t.Fatalf("steps %q, want %q", tr.steps, want)
	}
}

// work is a job of items that take a second each, giving way between them.
func work(tr *trail, name string, items int) Func {
	return func(ctx context.Context, t *Task) error {
		for i := range items {
			if err := t.GiveWay(ctx); err != nil {
				return err
			}
			tr.add(fmt.Sprintf("%s %d", name, i+1))
			time.Sleep(time.Second)
			t.Progress(Progress{Done: int64(i + 1), Total: int64(items)})
		}
		return nil
	}
}

func background(lane Lane, title string) Spec { return Spec{Kind: "test", Lane: lane, Title: title} }
func person(lane Lane, title string) Spec {
	return Spec{Kind: "test", Lane: lane, Title: title, ByPerson: true}
}

func TestOneDiskJobAndOneNetworkJobAtATimeWithLightOnesBeside(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		var tr trail
		var jobs []Job
		for _, s := range []Spec{
			background(Disk, "disk A"), background(Disk, "disk B"),
			background(Network, "net A"), background(Network, "net B"),
			background(Light, "light 1"), background(Light, "light 2"), background(Light, "light 3"),
			background(Light, "light 4"), background(Light, "light 5"),
		} {
			jobs = append(jobs, f.add(t, s, work(&tr, s.Title, 1)))
		}
		synctest.Wait()
		f.wantStates(t, jobs, Running, Queued, Running, Queued, Running, Running, Running, Running, Queued)

		time.Sleep(time.Second)
		synctest.Wait()
		f.wantStates(t, jobs, Done, Running, Done, Running, Done, Done, Done, Done, Running)

		time.Sleep(time.Second)
		synctest.Wait()
		f.wantStates(t, jobs, Done, Done, Done, Done, Done, Done, Done, Done, Done)
	})
}

func TestAPersonsJobGoesAheadOfBackgroundOnes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		var tr trail
		f.add(t, background(Disk, "first"), work(&tr, "first", 1))
		synctest.Wait()
		f.add(t, background(Disk, "background"), work(&tr, "background", 1))
		f.add(t, person(Disk, "person"), work(&tr, "person", 1))

		w, err := f.r.List(context.Background(), 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		var titles []string
		for _, j := range w.Items {
			titles = append(titles, j.Title)
		}
		if want := []string{"first", "person", "background"}; !slices.Equal(titles, want) || w.Total != 3 {
			t.Fatalf("list %q (total %d), want running first, then in the order they will run", titles, w.Total)
		}

		time.Sleep(3 * time.Second)
		synctest.Wait()
		tr.want(t, "first 1", "person 1", "background 1")
	})
}

func TestABackgroundJobGivesWayBetweenItems(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		var tr trail
		scan := f.add(t, background(Disk, "scan"), work(&tr, "scan", 3))
		time.Sleep(500 * time.Millisecond)
		move := f.add(t, person(Disk, "move"), work(&tr, "move", 1))
		synctest.Wait()
		// The item in hand isn't interrupted.
		f.wantStates(t, []Job{scan, move}, Running, Queued)

		time.Sleep(time.Second)
		synctest.Wait()
		f.wantStates(t, []Job{scan, move}, Queued, Running)
		if p := f.get(t, scan).Progress; p == nil || p.Done != 1 || p.Total != 3 {
			t.Fatalf("progress while giving way: %+v", p)
		}

		time.Sleep(10 * time.Second)
		synctest.Wait()
		tr.want(t, "scan 1", "move 1", "scan 2", "scan 3")
		f.wantStates(t, []Job{scan, move}, Done, Done)

		_, jobs := f.jobEvents(t, scan.ID)
		var states []State
		for _, j := range jobs {
			if len(states) == 0 || states[len(states)-1] != j.State {
				states = append(states, j.State)
			}
		}
		if want := []State{Queued, Running, Queued, Running, Done}; !slices.Equal(states, want) {
			t.Fatalf("scan's states in events %v, want %v", states, want)
		}
	})
}

func TestOnlyBackgroundJobsGiveWayAndOnlyToThePersons(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		var tr trail
		f.add(t, person(Disk, "a"), work(&tr, "a", 2))
		time.Sleep(500 * time.Millisecond)
		f.add(t, person(Disk, "b"), work(&tr, "b", 1))
		time.Sleep(10 * time.Second)
		synctest.Wait()
		tr.want(t, "a 1", "a 2", "b 1")
	})
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		var tr trail
		f.add(t, background(Disk, "x"), work(&tr, "x", 2))
		time.Sleep(500 * time.Millisecond)
		f.add(t, background(Disk, "y"), work(&tr, "y", 1))
		time.Sleep(10 * time.Second)
		synctest.Wait()
		tr.want(t, "x 1", "x 2", "y 1")
	})
}

// A background job that goes on for hours yields to another background job
// too, and goes on after it.
func TestALongBackgroundJobYieldsToAnyJob(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		var tr trail
		f.add(t, background(Network, "x"), func(ctx context.Context, t *Task) error {
			for i := range 3 {
				if err := t.Yield(ctx); err != nil {
					return err
				}
				tr.add(fmt.Sprintf("x %d", i+1))
				time.Sleep(time.Second)
			}
			return nil
		})
		time.Sleep(500 * time.Millisecond)
		f.add(t, background(Network, "y"), work(&tr, "y", 1))
		f.add(t, background(Network, "z"), work(&tr, "z", 1))
		time.Sleep(10 * time.Second)
		synctest.Wait()
		tr.want(t, "x 1", "y 1", "z 1", "x 2", "x 3")
	})
}

// A job is told the turns it handed on and got back, as it is what another
// job ran in: none while no job it gives way to waits, one more each time it
// gave way, by GiveWay or by Yield. A job that doesn't give way hands on none.
func TestAJobCountsTheTurnsItHandedOn(t *testing.T) {
	// counted is a job of items that take a second each, noting after each
	// ask to give way how many turns it has handed on.
	counted := func(tr *trail, name string, items int, ask func(*Task, context.Context) error) Func {
		return func(ctx context.Context, t *Task) error {
			for range items {
				if err := ask(t, ctx); err != nil {
					return err
				}
				tr.add(fmt.Sprintf("%s %d", name, t.GaveWay()))
				time.Sleep(time.Second)
			}
			return nil
		}
	}
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		var tr trail
		f.add(t, background(Disk, "x"), counted(&tr, "x", 3, (*Task).GiveWay))
		time.Sleep(500 * time.Millisecond)
		f.add(t, person(Disk, "a"), counted(&tr, "a", 2, (*Task).GiveWay))
		time.Sleep(2 * time.Second)
		f.add(t, person(Disk, "b"), counted(&tr, "b", 1, (*Task).GiveWay)) // behind a: no turn of x's
		time.Sleep(10 * time.Second)
		synctest.Wait()
		tr.want(t, "x 0", "a 0", "a 0", "b 0", "x 1", "x 1")
	})
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		var tr trail
		f.add(t, background(Network, "x"), counted(&tr, "x", 3, (*Task).Yield))
		time.Sleep(500 * time.Millisecond)
		f.add(t, background(Network, "y"), work(&trail{}, "y", 1))
		time.Sleep(2 * time.Second)
		f.add(t, background(Network, "z"), work(&trail{}, "z", 1))
		time.Sleep(10 * time.Second)
		synctest.Wait()
		tr.want(t, "x 0", "x 1", "x 2")
	})
}

func TestStopEndsAJobAtASafePoint(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		var moved atomic.Int32
		var cause error
		move := f.add(t, person(Disk, "move"), func(ctx context.Context, t *Task) error {
			for range 10 {
				if err := t.GiveWay(ctx); err != nil {
					cause = context.Cause(ctx)
					return fmt.Errorf("moving: %w", err)
				}
				time.Sleep(time.Second) // a file moves whole or not at all
				moved.Add(1)
			}
			return nil
		})
		time.Sleep(1500 * time.Millisecond)
		got, err := f.r.Stop(context.Background(), move.ID)
		if err != nil || !got.Stopping || got.State != Running {
			t.Fatalf("Stop = %+v, %v", got, err)
		}
		synctest.Wait()
		if j := f.get(t, move); j.State != Running || !j.Stopping {
			t.Fatalf("while finishing the file in hand: %+v", j)
		}

		time.Sleep(time.Second)
		synctest.Wait()
		if n := moved.Load(); n != 2 {
			t.Fatalf("moved %d files, want 2: the one in hand finishes, no more start", n)
		}
		if cause != ErrStopped {
			t.Fatalf("cause %v", cause)
		}
		j := f.get(t, move)
		if j.State != Cancelled || j.Stopping || j.Error == nil || j.Error.Code != "stopped" || j.Finished == nil {
			t.Fatalf("stopped job %+v", j)
		}
		if again, err := f.r.Stop(context.Background(), move.ID); err != nil || again.State != Cancelled {
			t.Fatalf("stopping an ended job: %+v, %v", again, err)
		}
	})
}

func TestStoppingAQueuedJobMeansItNeverRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		var tr trail
		first := f.add(t, background(Disk, "first"), work(&tr, "first", 1))
		later := f.add(t, background(Disk, "later"), work(&tr, "later", 1))
		if _, err := f.r.Stop(context.Background(), later.ID); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		tr.want(t, "first 1")
		f.wantStates(t, []Job{first, later}, Done, Cancelled)
		if j := f.get(t, later); j.Started != nil {
			t.Fatalf("a stopped queued job started: %+v", j)
		}
		if _, err := f.r.Stop(context.Background(), 999); !apperr.Is(err, apperr.NotFound) {
			t.Fatalf("unknown job: %v", err)
		}
	})
}

func TestHistoryIsKept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		count := f.add(t, background(Light, "Counting"), func(ctx context.Context, t *Task) error {
			t.Progress(Progress{Done: 3, Total: 3, Note: "loras"})
			return nil
		})
		check := f.add(t, person(Network, "Checking for updates"), func(context.Context, *Task) error {
			return apperr.New(apperr.ServiceError, "Civitai didn't answer.")
		})
		synctest.Wait()

		// The next run of the app reads the same history.
		r2, err := New(context.Background(), f.db, events.New("run2"), slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		w, err := r2.List(context.Background(), 0, 10)
		if err != nil || w.Total != 2 || len(w.Items) != 2 {
			t.Fatalf("list %+v, %v", w, err)
		}
		got, ok := w.Items[0], w.Items[1] // newest first
		if got.ID != check.ID || got.State != Failed || !got.ByPerson || got.Lane != Network ||
			got.Error == nil || got.Error.Code != apperr.ServiceError || got.Error.Message != "Civitai didn't answer." {
			t.Fatalf("failed job %+v", got)
		}
		if ok.ID != count.ID || ok.State != Done || ok.Error != nil || ok.Title != "Counting" ||
			ok.Progress == nil || *ok.Progress != (Progress{Done: 3, Total: 3, Note: "loras"}) ||
			ok.Started == nil || ok.Finished == nil || ok.Created.IsZero() {
			t.Fatalf("done job %+v", ok)
		}
	})
}

func TestJobsLeftUnfinishedAreMarkedInterrupted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		var id int64
		err := f.db.Write(context.Background(), func(tx *sql.Tx) error {
			res, err := tx.Exec(`INSERT INTO jobs (kind, lane, state, title, by_person, created_ms, started_ms)
				VALUES ('scan', 'disk', 'running', 'Scanning', 0, 1, 2)`)
			if err != nil {
				return err
			}
			id, err = res.LastInsertId()
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		r2, err := New(context.Background(), f.db, events.New("run2"), slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		j, err := r2.Get(context.Background(), id)
		if err != nil || j.State != Failed || j.Error == nil || j.Error.Code != "interrupted" || j.Finished == nil {
			t.Fatalf("left-over job %+v, %v", j, err)
		}
	})
}

func TestHistoryKeepsThirtyDaysAndAThousandJobs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		quick := func(context.Context, *Task) error { return nil }
		finish := func(title string) Job {
			j := f.add(t, background(Light, title), quick)
			synctest.Wait()
			return j
		}
		old := finish("old")
		time.Sleep(20 * 24 * time.Hour)
		mid := finish("mid")
		time.Sleep(11 * 24 * time.Hour)
		newest := finish("newest")
		if _, err := f.r.Get(context.Background(), old.ID); !apperr.Is(err, apperr.NotFound) {
			t.Fatalf("a job finished 31 days ago is kept: %v", err)
		}
		f.get(t, mid)

		// A thousand more finished yesterday; the next one to finish pushes
		// out the oldest.
		err := f.db.Write(context.Background(), func(tx *sql.Tx) error {
			ms := time.Now().Add(-24 * time.Hour).UnixMilli()
			for range keepMax {
				_, err := tx.Exec(`INSERT INTO jobs (kind, lane, state, title, by_person, created_ms, finished_ms)
					VALUES ('test', 'light', 'done', 'bulk', 0, ?, ?)`, ms, ms)
				if err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		last := finish("last")
		w, err := f.r.List(context.Background(), 0, 1)
		if err != nil || w.Total != keepMax {
			t.Fatalf("total %d, %v; want %d", w.Total, err, keepMax)
		}
		if _, err := f.r.Get(context.Background(), mid.ID); !apperr.Is(err, apperr.NotFound) {
			t.Fatalf("the oldest job is kept past %d: %v", keepMax, err)
		}
		f.get(t, newest)
		f.get(t, last)
	})
}

func TestAPanickingJobFailsAndTheRunnerCarriesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		var tr trail
		boom := f.add(t, background(Disk, "boom"), func(context.Context, *Task) error { panic("boom") })
		next := f.add(t, background(Disk, "next"), work(&tr, "next", 1))
		time.Sleep(2 * time.Second)
		synctest.Wait()
		j := f.get(t, boom)
		if j.State != Failed || j.Error == nil || j.Error.Code != apperr.Internal || strings.Contains(j.Error.Message, "boom") {
			t.Fatalf("panicked job %+v", j)
		}
		tr.want(t, "next 1")
		f.wantStates(t, []Job{next}, Done)
	})
}

func TestProgressIsThrottled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		hash := f.add(t, background(Light, "hash"), func(ctx context.Context, t *Task) error {
			for i := range 200 {
				t.Progress(Progress{Done: int64(i + 1), Total: 200})
				time.Sleep(10 * time.Millisecond)
			}
			time.Sleep(time.Second)
			return nil
		})
		time.Sleep(3 * time.Second)
		synctest.Wait()
		types, jobs := f.jobEvents(t, hash.ID)
		var progress []int64
		for i, j := range jobs {
			if types[i] == "job.changed" && j.Progress != nil {
				progress = append(progress, j.Progress.Done)
			}
		}
		// 2 seconds of progress at a few events a second.
		if len(progress) < 5 || len(progress) > 10 {
			t.Fatalf("%d progress events for 200 updates: %v", len(progress), progress)
		}
		if last := progress[len(progress)-1]; last != 200 {
			t.Fatalf("last progress announced %d, want 200", last)
		}
	})
}

func TestEventsFollowTheCommit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		order := map[State]int{Queued: 0, Running: 1, Done: 2, Failed: 2, Cancelled: 2}
		var behind []string
		checked := make(chan struct{})
		go func() {
			defer close(checked)
			for ev := range f.sub.C() {
				var j Job
				json.Unmarshal(ev.Data, &j)
				got, err := f.r.Get(context.Background(), j.ID)
				if err != nil || order[got.State] < order[j.State] || (ev.Type == "job.done" && got.State != j.State) {
					behind = append(behind, fmt.Sprintf("%s %s, read %s (%v)", ev.Type, j.State, got.State, err))
				}
				if ev.Type == "job.done" {
					return
				}
			}
		}()
		var tr trail
		f.add(t, person(Disk, "scan"), work(&tr, "scan", 3))
		<-checked
		if len(behind) > 0 {
			t.Fatalf("a read after an event didn't see it: %q", behind)
		}
	})
}

func TestClosingStopsJobsAndRefusesNewOnes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		var tr trail
		running := f.add(t, background(Disk, "running"), work(&tr, "running", 5))
		synctest.Wait()
		queued := f.add(t, person(Disk, "queued"), work(&tr, "queued", 1))
		time.Sleep(500 * time.Millisecond)
		f.stop() // returns once both have ended
		for _, j := range []Job{running, queued} {
			if got := f.get(t, j); got.State != Cancelled || got.Error == nil || got.Error.Code != "app_stopping" {
				t.Fatalf("after closing: %+v", got)
			}
		}
		tr.want(t, "running 1")
		if _, err := f.r.Add(context.Background(), background(Disk, "late"), work(&tr, "late", 1)); !apperr.Is(err, apperr.Conflict) {
			t.Fatalf("adding while closed: %v", err)
		}
	})
}

func TestAddNeedsAKindALaneAndATitle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		quick := func(context.Context, *Task) error { return nil }
		for _, s := range []Spec{
			{Kind: "scan", Lane: "gpu", Title: "Scanning"},
			{Kind: "scan", Lane: Disk},
			{Lane: Disk, Title: "Scanning"},
		} {
			if _, err := f.r.Add(context.Background(), s, quick); err == nil {
				t.Errorf("%+v was accepted", s)
			}
		}
	})
}
