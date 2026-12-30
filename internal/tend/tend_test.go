package tend

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/previews"
	"github.com/doatech/modelgrimoire/internal/queue"
	"github.com/doatech/modelgrimoire/internal/settings"
	"github.com/doatech/modelgrimoire/internal/store"
)

type fixture struct {
	t      *Tend
	lib    *library.Library
	q      *queue.Queue
	db     *store.Store
	jobs   *jobs.Runner
	hub    *events.Hub
	sub    *events.Subscription
	dir    string          // where the test's folders go
	mirror string          // the records folder, when records are kept apart
	trash  string          // where the trash keeps what goes to it, on Linux
	media  *media          // the picture hosts: what was asked of them
	cache  *previews.Cache // the samples fetched
	fetch  bool            // Pictures › Fetch samples
}

// media stands for the services' picture hosts: every link answers a PNG.
type media struct {
	mu    sync.Mutex
	asked []string
}

func (m *media) Do(req *http.Request) (*http.Response, error) {
	m.mu.Lock()
	m.asked = append(m.asked, req.URL.String())
	m.mu.Unlock()
	return &http.Response{StatusCode: http.StatusOK, Request: req, Body: io.NopCloser(strings.NewReader("\x89PNG\r\n\x1a\n picture"))}, nil
}

func (m *media) links() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.asked)
}

func newFixture(t testing.TB) *fixture {
	t.Helper()
	// The trash, on Linux, is the test's own: the folders are on its drive.
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	log := slog.New(slog.DiscardHandler)
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "grimoire.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	hub := events.New("run")
	runner, err := jobs.New(t.Context(), db, hub, log)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() { runner.Run(ctx) })
	f := &fixture{db: db, jobs: runner, hub: hub, sub: hub.Subscribe(10000), dir: t.TempDir(), trash: filepath.Join(data, "Trash", "files"),
		media: &media{}, fetch: true}
	f.cache = previews.New(t.TempDir(), f.media, previews.Options{})
	f.lib = library.New(db, hub, log, library.Options{Jobs: runner, Cache: t.TempDir(),
		Samples:  f.cache,
		Pictures: func() (bool, bool) { return f.fetch, true },
		Records:  func() string { return f.mirror },
		Scanned:  func(ctx context.Context, s library.Scanned) { f.t.Scanned(ctx, s) }})
	// The queue isn't run: its rows say what downloads there are.
	f.q = queue.New(db, hub, queue.Options{Settings: settings.Defaults, Library: f.lib, Log: log})
	// Run isn't run: a test reads the Space list as worked out at once
	// (refresh).
	f.t = New(db, hub, Options{Library: f.lib, Queue: f.q, Jobs: runner, Log: log})
	t.Cleanup(func() {
		f.sub.Close()
		cancel()
		wg.Wait()
		db.Close()
	})
	return f
}

// file writes a file under the test's folder, its folders made first.
func (f *fixture) file(t testing.TB, rel string, data string) string {
	t.Helper()
	p := filepath.Join(f.dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// aged makes a file look last written d ago.
func aged(t testing.TB, p string, d time.Duration) {
	t.Helper()
	at := time.Now().Add(-d)
	if err := os.Chtimes(p, at, at); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) root(t testing.TB, rel string) library.Root {
	t.Helper()
	p := filepath.Join(f.dir, filepath.FromSlash(rel))
	os.MkdirAll(p, 0o755)
	// Labelled by rel's last name: the tests find a root by it, and a folder
	// called models would take the temp folder's name.
	r, err := f.lib.AddRootNamed(t.Context(), p, filepath.Base(p))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// waitJob waits for the job j to end, and answers it with its Activity
// entry's text.
func (f *fixture) waitJob(t testing.TB, j jobs.Job) (jobs.Job, string) {
	t.Helper()
	return f.waitJobWithin(t, j, time.Minute)
}

// waitJobWithin is waitJob waiting up to d: a first scan of a large library
// reads every header.
func (f *fixture) waitJobWithin(t testing.TB, j jobs.Job, d time.Duration) (jobs.Job, string) {
	t.Helper()
	var text string
	for deadline := time.After(d); ; {
		select {
		case e := <-f.sub.C():
			switch e.Type {
			case "activity.added":
				var a jobs.Entry
				if json.Unmarshal(e.Data, &a) == nil && a.Ref["job"] == j.ID {
					text = a.Text
				}
			case "job.done":
				var done jobs.Job
				if json.Unmarshal(e.Data, &done) == nil && done.ID == j.ID {
					return done, text
				}
			}
		case <-deadline:
			t.Fatalf("job %d didn't end", j.ID)
		}
	}
}

func (f *fixture) scan(t testing.TB) {
	t.Helper()
	f.scanWithin(t, time.Minute)
}

func (f *fixture) scanWithin(t testing.TB, d time.Duration) {
	t.Helper()
	j, err := f.lib.Scan(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	if done, _ := f.waitJobWithin(t, j, d); done.State != jobs.Done {
		t.Fatalf("the scan ended %s: %+v", done.State, done.Error)
	}
}

// refresh works the Space list out from the models as they are, rather
// than wait for Run to.
func (f *fixture) refresh(t testing.TB) {
	t.Helper()
	if _, err := f.t.refreshSpace(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) list(t testing.TB, kind, reason string) []Item {
	t.Helper()
	if kind == Space {
		f.refresh(t)
	}
	w, err := f.t.List(t.Context(), kind, reason, 0, MaxWindow)
	if err != nil {
		t.Fatal(err)
	}
	if w.Total != len(w.Items) {
		t.Fatalf("%d items of %d", len(w.Items), w.Total)
	}
	return w.Items
}

func (f *fixture) count(t testing.TB, kind string) Count {
	t.Helper()
	f.refresh(t)
	counts, err := f.t.Counts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range counts {
		if c.Kind == kind {
			return c
		}
	}
	t.Fatalf("no count for %s in %+v", kind, counts)
	return Count{}
}

// picks picks every item for the fix.
func picks(items []Item, fix string) []Pick {
	var out []Pick
	for _, it := range items {
		out = append(out, Pick{Kind: it.Kind, ID: it.ID, Fix: fix})
	}
	return out
}

// tree lists every file under the test's folder, the records folder too.
func (f *fixture) tree(t testing.TB) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(f.dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			out = append(out, p)
		}
		return nil
	})
	slices.Sort(out)
	return out
}

// apply applies a plan and waits for it, answering the job and its entry.
func (f *fixture) apply(t testing.TB, confirm string) (jobs.Job, string) {
	t.Helper()
	j, err := f.t.Apply(t.Context(), confirm)
	if err != nil {
		t.Fatal(err)
	}
	return f.waitJob(t, j)
}

// hold keeps the disk lane busy until the answer is called, so a job added
// meanwhile waits behind it.
func (f *fixture) hold(t testing.TB) (release func()) {
	t.Helper()
	started, done := make(chan struct{}), make(chan struct{})
	_, err := f.jobs.Add(t.Context(), jobs.Spec{Kind: "hold", Lane: jobs.Disk, Title: "Holding the lane", ByPerson: true},
		func(ctx context.Context, _ *jobs.Task) error {
			close(started)
			<-done
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	return func() { close(done) }
}

// leftoverLibrary is a library holding each kind of leftover, beside a model
// and the files that are its own, and answers the leftovers' paths.
func leftoverLibrary(t testing.TB, f *fixture) []string {
	t.Helper()
	f.mirror = filepath.Join(f.dir, "records")
	f.root(t, "models")
	f.file(t, "models/loras/a.safetensors", "a model")
	f.file(t, "models/loras/a.civitai.info", "{}")
	f.file(t, "models/loras/config.json", "{}")
	f.file(t, "records/loras/a.safetensors.json", `{"schema":1,"filename":"a.safetensors"}`)
	var left []string
	for _, rel := range []string{
		"models/loras/b.safetensors.part", "models/loras/b.safetensors.part.json", "models/loras/c.safetensors.part.stale",
		"models/loras/gone.civitai.info", "models/loras/gone.preview.png", "models/loras/x.safetensors.moving",
	} {
		left = append(left, f.file(t, rel, "left over: "+rel))
	}
	left = append(left, f.file(t, "records/loras/never.safetensors.json", `{"schema":1,"filename":"never.safetensors"}`))
	slices.Sort(left)
	return left
}

// A plan over every kind of leftover lists each file it deletes, and
// applying it sends exactly those files to the Recycle Bin and nothing else.
func TestAPlanChangesExactlyTheFilesItLists(t *testing.T) {
	f := newFixture(t)
	left := leftoverLibrary(t, f)
	f.scan(t)

	items := f.list(t, Leftovers, "")
	if len(items) != len(left) {
		t.Fatalf("listed %d leftovers: %+v", len(items), items)
	}
	for _, it := range items {
		if it.Model != nil {
			t.Fatalf("a leftover names a model: %+v", it)
		}
	}
	c := f.count(t, Leftovers)
	if c.Count != len(left) || len(c.Reasons) != 4 {
		t.Fatalf("count %+v", c)
	}
	plan, err := f.t.Plan(t.Context(), picks(items, "delete"))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Steps) != len(left) || len(plan.Refused) != 0 || plan.Files != len(left) || plan.Confirm == "" || plan.Before != beforeEach ||
		!strings.Contains(plan.Text, beforeEach) {
		t.Fatalf("plan %+v", plan)
	}
	var named []string
	var frees int64
	for _, s := range plan.Steps {
		if s.Op != "delete" || len(s.Checks) != 1 {
			t.Fatalf("step %+v", s)
		}
		for _, file := range s.Files {
			if file.Does != "trash" {
				t.Fatalf("file %+v", file)
			}
			named = append(named, file.Place+"/"+file.Name)
			frees += file.Size
		}
	}
	if frees != plan.Frees || frees == 0 {
		t.Fatalf("frees %d, the files %d", plan.Frees, frees)
	}
	var want []string
	for _, p := range left {
		rel, _ := filepath.Rel(f.dir, p)
		rel = filepath.ToSlash(rel)
		if dir, ok := strings.CutPrefix(rel, "records/"); ok {
			want = append(want, "Records folder/"+dir)
		} else {
			want = append(want, rel[len("models/"):])
		}
	}
	slices.Sort(named)
	slices.Sort(want)
	if !slices.Equal(named, want) {
		t.Fatalf("the plan names\n%q\nwant\n%q", named, want)
	}

	before := f.tree(t)
	job, text := f.apply(t, plan.Confirm)
	if job.State != jobs.Done || text != "Applied the plan: 7 steps, freeing "+queue.SizeText(plan.Frees)+"." {
		t.Fatalf("job %s %+v, activity %q", job.State, job.Error, text)
	}
	after := f.tree(t)
	gone := slices.DeleteFunc(slices.Clone(before), func(p string) bool { return slices.Contains(after, p) })
	if !slices.Equal(gone, left) || len(after) != len(before)-len(left) {
		t.Fatalf("gone\n%q\nwant\n%q", gone, left)
	}
	// To the trash, not deleted for good.
	if trashed, _ := os.ReadDir(f.trash); len(trashed) != len(left) && runtime.GOOS != "windows" {
		t.Fatalf("the trash holds %d files", len(trashed))
	}
	if n := f.count(t, Leftovers).Count; n != 0 {
		t.Fatalf("%d leftovers left", n)
	}
	// Applied once.
	if _, err := f.t.Apply(t.Context(), plan.Confirm); !apperr.Is(err, apperr.Stale) {
		t.Fatalf("applied twice: %v", err)
	}
}

// resumeFileOf is a resume file as a stopped transfer of the download named
// by identity leaves it: a download takes a name with a partial file beside
// it only when its resume file names it (docs/spec.md, § 3 "Placement").
func resumeFileOf(identity string) string {
	sum := sha256.Sum256([]byte(identity))
	return `{"format":2,"identity":"` + hex.EncodeToString(sum[:]) + `"}`
}

// A step whose checks no longer hold when it runs is skipped, and Activity
// says which and why; the rest of the plan carries on. A partial download a
// download carries on from meanwhile is one, a file written to since is
// another.
func TestAStepWhoseChecksFailIsSkipped(t *testing.T) {
	f := newFixture(t)
	r := f.root(t, "models")
	part := f.file(t, "models/loras/b.safetensors.part", "partial")
	stale := f.file(t, "models/loras/c.part.stale", "set aside")
	beside := f.file(t, "models/loras/gone.civitai.info", "{}")
	f.scan(t)
	plan, err := f.t.Plan(t.Context(), picks(f.list(t, Leftovers, ""), "delete"))
	if err != nil || len(plan.Steps) != 3 {
		t.Fatalf("plan %+v %v", plan, err)
	}

	release := f.hold(t)
	j, err := f.t.Apply(t.Context(), plan.Confirm)
	if err != nil {
		t.Fatal(err)
	}
	// While the plan waits its turn, a download carries on from the partial
	// file, which its resume file says is its own, and the one set aside is
	// written to.
	os.WriteFile(part+".json", []byte(resumeFileOf(`{"url":"https://example.com/b"}`)), 0o644)
	no := false
	if _, err := f.q.Add(t.Context(), queue.NewDownload{Identity: `{"url":"https://example.com/b"}`, Source: "direct",
		URL: "https://example.com/b", File: "b.safetensors", Dest: &queue.Folder{Root: r.ID, Path: "loras"}, Size: 7,
		Start: &no}); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(stale, []byte("written to again"), 0o644)
	release()

	job, text := f.waitJob(t, j)
	want := "Applied 1 of the plan's 3 steps, freeing 2 B. 2 steps were skipped: " +
		"b.safetensors.part (a download is writing to it now); c.part.stale (it changed since the plan was made)."
	if job.State != jobs.Done || text != want {
		t.Fatalf("job %s, activity\n%q\nwant\n%q", job.State, text, want)
	}
	for p, there := range map[string]bool{part: true, stale: true, beside: false} {
		if _, err := os.Lstat(p); (err == nil) != there {
			t.Fatalf("%s: %v", p, err)
		}
	}
	// The partial file a download fetches isn't listed any more; the one
	// written to still is, as it is.
	items := f.list(t, Leftovers, "")
	if len(items) != 1 || items[0].Name != "c.part.stale" {
		t.Fatalf("listed %+v", items)
	}
}

// A plan whose items changed since it was made is refused as stale, and
// nothing of it is done.
func TestAStalePlanIsRefused(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	p := f.file(t, "models/loras/b.safetensors.part", "partial")
	f.scan(t)
	plan, err := f.t.Plan(t.Context(), picks(f.list(t, Leftovers, ""), "delete"))
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(p, []byte("written to since"), 0o644)
	if _, err := f.t.Apply(t.Context(), plan.Confirm); !apperr.Is(err, apperr.Stale) {
		t.Fatalf("a stale plan: %v", err)
	}
	if _, err := f.t.Apply(t.Context(), "made up"); !apperr.Is(err, apperr.Stale) {
		t.Fatalf("a plan never made: %v", err)
	}
	if _, err := os.Lstat(p); err != nil {
		t.Fatal(err)
	}
}

// A plan is applied for 30 minutes after it was made (planLife): one
// made 31 minutes ago is stale though nothing changed, and nothing of it is
// done (issue #239).
func TestAPlanOlderThanItsLifeIsRefused(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	p := f.file(t, "models/loras/b.safetensors.part", "partial")
	f.scan(t)
	at := time.Now()
	f.t.now = func() time.Time { return at }
	plan, err := f.t.Plan(t.Context(), picks(f.list(t, Leftovers, ""), "delete"))
	if err != nil {
		t.Fatal(err)
	}
	at = at.Add(31 * time.Minute)
	if _, err := f.t.Apply(t.Context(), plan.Confirm); !apperr.Is(err, apperr.Stale) {
		t.Fatalf("a plan made 31 minutes ago: %v", err)
	}
	if _, err := os.Lstat(p); err != nil {
		t.Fatal(err)
	}
	// Made again, it is applied 29 minutes on.
	if plan, err = f.t.Plan(t.Context(), picks(f.list(t, Leftovers, ""), "delete")); err != nil {
		t.Fatal(err)
	}
	at = at.Add(29 * time.Minute)
	j, err := f.t.Apply(t.Context(), plan.Confirm)
	if err != nil {
		t.Fatalf("a plan made 29 minutes ago: %v", err)
	}
	f.waitJob(t, j)
	if _, err := os.Lstat(p); !os.IsNotExist(err) {
		t.Fatalf("the leftover after its plan: %v", err)
	}
}

// Counts people read are grouped with commas (design.md, "Text").
func TestCountsAreGroupedWithCommas(t *testing.T) {
	for n, want := range map[int]string{0: "0 files", 1: "1 file", 999: "999 files", 1000: "1,000 files", 12480: "12,480 files", 1234567: "1,234,567 files"} {
		if got := plural(n, "file"); got != want {
			t.Errorf("plural(%d) = %q, not %q", n, got, want)
		}
	}
}

// Picks are checked: a list or fix there isn't refuses the plan; an item not
// on the list any more, or whose file is gone, is listed as refused, why
// said.
func TestAPlanSaysWhatItCantDo(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	gone := f.file(t, "models/loras/b.safetensors.part", "partial")
	f.file(t, "models/loras/c.safetensors.part", "partial")
	f.scan(t)
	items := f.list(t, Leftovers, "")
	for _, bad := range [][]Pick{nil, {{Kind: "nothing", ID: items[0].ID, Fix: "delete"}}, {{Kind: Leftovers, ID: items[0].ID, Fix: "link"}}} {
		if _, err := f.t.Plan(t.Context(), bad); !apperr.Is(err, apperr.Invalid) {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
	os.Remove(gone)
	plan, err := f.t.Plan(t.Context(), append(picks(items, "delete"), Pick{Kind: Leftovers, ID: 999, Fix: "delete"}, Pick{Kind: Leftovers, ID: items[1].ID, Fix: "keep"}))
	if err != nil {
		t.Fatal(err)
	}
	var whys []string
	for _, r := range plan.Refused {
		whys = append(whys, r.Why)
	}
	if !slices.Equal(whys, []string{"it is already gone", "it is no longer on the list"}) || len(plan.Steps) != 1 {
		t.Fatalf("plan %+v", plan)
	}
}

// Many items are kept off at once, in one write and with one event, those
// no longer on the list passed over (review finding 24: the page kept each
// with a request of its own, and each change read the list again).
func TestManyItemsAreKeptAtOnce(t *testing.T) {
	f := newFixture(t)
	left := leftoverLibrary(t, f)
	f.scan(t)
	items := f.list(t, Leftovers, "")
	if len(items) != len(left) {
		t.Fatalf("listed %d leftovers", len(items))
	}
	var ids []int64
	for _, it := range items {
		ids = append(ids, it.ID, it.ID) // a pick named twice is kept once
	}
	sub := f.hub.Subscribe(100)
	defer sub.Close()
	n, err := f.t.Keep(t.Context(), Leftovers, append(ids, 999))
	if err != nil || n != len(left) {
		t.Fatalf("kept %d of %d: %v", n, len(left), err)
	}
	var events int
	for len(sub.C()) > 0 {
		if e := <-sub.C(); e.Type == "tend.changed" {
			events++
		}
	}
	if events != 1 {
		t.Errorf("%d tend.changed events", events)
	}
	if c := f.count(t, Leftovers); c.Count != 0 {
		t.Fatalf("count %+v", c)
	}
	for _, ids := range [][]int64{nil, make([]int64, maxPicks+1)} {
		if _, err := f.t.Keep(t.Context(), Leftovers, ids); apperr.From(err).Field != "ids" {
			t.Errorf("keeping %d ids: %v", len(ids), err)
		}
	}
}

// Keep takes an item off its list for good: a scan finds it again, and it
// stays off.
func TestKeepTakesAnItemOffItsList(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	f.file(t, "models/loras/b.safetensors.part", "partial")
	f.file(t, "models/loras/gone.civitai.info", "{}")
	f.scan(t)
	items := f.list(t, Leftovers, library.LeftPartial)
	if len(items) != 1 {
		t.Fatalf("partial %+v", items)
	}
	if _, err := f.t.Keep(t.Context(), Leftovers, []int64{items[0].ID}); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	if left := f.list(t, Leftovers, ""); len(left) != 1 || left[0].Reason != library.LeftBeside {
		t.Fatalf("listed %+v", left)
	}
	if c := f.count(t, Leftovers); c.Count != 1 {
		t.Fatalf("count %+v", c)
	}
	if _, err := f.t.Keep(t.Context(), Leftovers, []int64{999}); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("keeping what isn't there: %v", err)
	}
	if _, err := f.t.List(t.Context(), "nothing", "", 0, 10); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("a list there isn't: %v", err)
	}
	if _, err := f.t.List(t.Context(), Leftovers, "nothing", 0, 10); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("a reason there isn't: %v", err)
	}
}

// Keep counts only what is on the list: one kept already, or never on it, is
// passed over, and none on it is 404 and writes nothing (the reviews of #137:
// a stale pick was counted, and a model kept off a list it wasn't on stayed
// off once it was).
func TestKeepPassesOverWhatIsntOnTheList(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	f.file(t, "models/loras/b.safetensors.part", "partial")
	f.file(t, "models/loras/a.safetensors", weights("F16", 1, 64))
	f.scan(t)
	f.refresh(t)
	left := f.list(t, Leftovers, "")
	a := f.modelID(t, "a.safetensors")
	if len(left) != 1 || f.count(t, Space).Count != 0 || f.count(t, Unidentified).Count != 1 {
		t.Fatalf("the fixture: %+v", left)
	}
	for _, k := range []struct {
		kind string
		id   int64
	}{{Leftovers, left[0].ID}, {Unidentified, a}} {
		if n, err := f.t.Keep(t.Context(), k.kind, []int64{k.id}); n != 1 || err != nil {
			t.Fatalf("keeping it off %s: %d %v", k.kind, n, err)
		}
		if n, err := f.t.Keep(t.Context(), k.kind, []int64{k.id}); !apperr.Is(err, apperr.NotFound) {
			t.Errorf("keeping it off %s again: %d %v", k.kind, n, err)
		}
	}
	for _, kind := range []string{Space, Missing, Updates} {
		if n, err := f.t.Keep(t.Context(), kind, []int64{a}); !apperr.Is(err, apperr.NotFound) {
			t.Errorf("keeping it off %s, not on it: %d %v", kind, n, err)
		}
	}
	var kept int
	if err := f.db.Read().QueryRow(`SELECT count(*) FROM tend_kept`).Scan(&kept); err != nil || kept != 2 {
		t.Fatalf("%d kept: %v", kept, err)
	}
}

// A partial file an unfinished download fetches into isn't a leftover: not
// when a scan finds it, nor once a download carries on from one.
func TestAPartialADownloadFetchesIsntLeftOver(t *testing.T) {
	f := newFixture(t)
	r := f.root(t, "models")
	f.file(t, "models/loras/b.safetensors.part", "partial")
	f.file(t, "models/loras/b.safetensors.part.json", resumeFileOf(`{"url":"https://example.com/b"}`))
	f.file(t, "models/loras/c.safetensors.part", "partial")
	f.scan(t)
	all := f.list(t, Leftovers, "")
	if len(all) != 3 {
		t.Fatalf("%d leftovers", len(all))
	}
	no := false
	if _, err := f.q.Add(t.Context(), queue.NewDownload{Identity: `{"url":"https://example.com/b"}`, Source: "direct",
		URL: "https://example.com/b", File: "b.safetensors", Dest: &queue.Folder{Root: r.ID, Path: "loras"}, Size: 7,
		Start: &no}); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		if items := f.list(t, Leftovers, ""); len(items) != 1 || items[0].Name != "c.safetensors.part" {
			t.Fatalf("listed %+v", items)
		}
		if c := f.count(t, Leftovers); c.Count != 1 || c.Size != 7 {
			t.Fatalf("count %+v", c)
		}
	}
	check()
	// Nor can it be kept off the list it isn't shown on.
	i := slices.IndexFunc(all, func(it Item) bool { return it.Name == "b.safetensors.part" })
	if _, err := f.t.Keep(t.Context(), Leftovers, []int64{all[i].ID}); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("keeping the partial a download fetches: %v", err)
	}
	f.scan(t)
	check()
}

// A leftover is listed with when it was last written, and is safe once it is
// a day old.
func TestALeftoverIsSafeOnceADayOld(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	aged(t, f.file(t, "models/loras/old.safetensors.part", "partial"), 25*time.Hour)
	f.file(t, "models/loras/new.safetensors.part", "partial")
	f.scan(t)
	items := f.list(t, Leftovers, "")
	if len(items) != 2 || items[0].Name != "old.safetensors.part" || !items[0].Safe || items[1].Safe || items[0].Time == nil ||
		time.Since(*items[0].Time) < 25*time.Hour-time.Minute {
		t.Fatalf("listed %+v", items)
	}
	if items[0].Folder == nil || items[0].Folder.Path != "loras" || items[0].Place != "loras" || items[0].Why == "" ||
		!slices.Equal(items[0].Fixes, []string{"delete", "keep"}) {
		t.Fatalf("the item %+v", items[0])
	}
}

// A leftover is listed as a scan read it, how long ago it was written too: a
// file written at its name since isn't the one listed, and a plan refuses it
// until a scan has read it again.
func TestALeftoverWrittenSinceItsScanIsNotPlanned(t *testing.T) {
	for _, tc := range []struct {
		name  string
		write func(t *testing.T, p string)
	}{
		{"of another size", func(t *testing.T, p string) {
			if err := os.WriteFile(p, []byte("another app's download, nearly done"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"of the same size", func(t *testing.T, p string) {
			if err := os.WriteFile(p, []byte("PARTIAL"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.root(t, "models")
			part := f.file(t, "models/loras/b.safetensors.part", "partial")
			aged(t, part, 40*24*time.Hour)
			f.scan(t)
			tc.write(t, part)
			items := f.list(t, Leftovers, "")
			if len(items) != 1 || !items[0].Safe {
				t.Fatalf("listed %+v", items)
			}
			plan, err := f.t.Plan(t.Context(), picks(items, "delete"))
			if err != nil {
				t.Fatal(err)
			}
			if len(plan.Steps) != 0 || len(plan.Refused) != 1 || plan.Refused[0].Name != "b.safetensors.part" || plan.Refused[0].Why != "it changed since the last scan" {
				t.Fatalf("plan %+v", plan)
			}
			if _, err := os.Lstat(part); err != nil {
				t.Fatal(err)
			}
			// Read again, it is listed as it is now: written today.
			f.scan(t)
			items = f.list(t, Leftovers, "")
			if len(items) != 1 || items[0].Safe {
				t.Fatalf("listed after a scan %+v", items)
			}
			if plan, err = f.t.Plan(t.Context(), picks(items, "delete")); err != nil || len(plan.Steps) != 1 {
				t.Fatalf("plan after a scan %+v %v", plan, err)
			}
		})
	}
}

// A plan of leftovers reads each folder once for them all, and its run reads
// it again for itself: a model that came back while the job waited its turn,
// whatever its name's case, keeps the files named after it.
func TestARunOfLeftoversReadsTheirFolderForItself(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	f.file(t, "models/loras/a.safetensors", weights("F16", 1, 64))
	info := f.file(t, "models/loras/gone.civitai.info", "{}")
	picture := f.file(t, "models/loras/gone.preview.png", "png")
	other := f.file(t, "models/loras/other.civitai.info", "{}")
	f.scan(t)
	plan, err := f.t.Plan(t.Context(), picks(f.list(t, Leftovers, ""), "delete"))
	if err != nil || len(plan.Steps) != 3 {
		t.Fatalf("plan %+v %v", plan, err)
	}
	release := f.hold(t)
	j, err := f.t.Apply(t.Context(), plan.Confirm)
	if err != nil {
		t.Fatal(err)
	}
	f.file(t, "models/loras/GONE.SafeTensors", weights("F16", 2, 64))
	release()
	job, text := f.waitJob(t, j)
	want := "Applied 1 of the plan's 3 steps, freeing 2 B. 2 steps were skipped: " +
		"gone.civitai.info (a model it is named after is in its folder); gone.preview.png (a model it is named after is in its folder)."
	if job.State != jobs.Done || text != want {
		t.Fatalf("job %s, activity\n%q\nwant\n%q", job.State, text, want)
	}
	for p, there := range map[string]bool{info: true, picture: true, other: false} {
		if _, err := os.Lstat(p); (err == nil) != there {
			t.Fatalf("%s: there %t, want %t", filepath.Base(p), err == nil, there)
		}
	}
}

// A rule's job hands its turn to the person's jobs between its steps. What
// its run read of a folder before it waited isn't what its next step goes by:
// a model the person's job put there meanwhile, spelled unlike the leftover,
// keeps the files named after it.
func TestARunReadsItsFoldersAgainAfterItWaited(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	f.file(t, "models/loras/a.safetensors", weights("F16", 1, 64))
	first := f.file(t, "models/loras/gone.civitai.info", "{}")
	later := f.file(t, "models/loras/realvis_v4.civitai.info", "{}")
	// A file, no model and no leftover, with a name as long as the model's:
	// it goes as the model comes, so the folder's size holds too.
	filler := f.file(t, "models/loras/"+strings.Repeat("x", len("RealVis_V4.safetensors")), "")
	f.scan(t)
	items := f.list(t, Leftovers, "")
	if len(items) != 2 || items[0].Name != "gone.civitai.info" {
		t.Fatalf("listed %+v", items)
	}
	plan, err := f.t.plan(t.Context(), picks(items, "delete")) // as a rule's job makes its plan
	if err != nil || len(plan.Steps) != 2 {
		t.Fatalf("plan %+v %v", plan, err)
	}
	// Once the first step has read the folder and done its work, a job of
	// the person's waits for the lane: it puts the model back. The folder
	// is left looking as it did, its time and size where they were, as on a
	// file system that keeps time coarsely: only that the run waited tells.
	step := plan.Steps[0].run
	plan.Steps[0].run = func(ctx context.Context, task *jobs.Task) (string, error) {
		why, err := step(ctx, task)
		if _, err := f.jobs.Add(ctx, jobs.Spec{Kind: "restore", Lane: jobs.Disk, Title: "Putting a model back", ByPerson: true},
			func(context.Context, *jobs.Task) error {
				dir := filepath.Dir(first)
				was, err := os.Stat(dir)
				if err != nil {
					return err
				}
				f.file(t, "models/loras/RealVis_V4.safetensors", weights("F16", 2, 64))
				if err := os.Remove(filler); err != nil {
					return err
				}
				if err := os.Chtimes(dir, was.ModTime(), was.ModTime()); err != nil {
					return err
				}
				if now, err := os.Stat(dir); err != nil || now.Size() != was.Size() || !now.ModTime().Equal(was.ModTime()) {
					t.Errorf("the folder doesn't look as it did: %v, %v", now, err)
				}
				return nil
			}); err != nil {
			t.Error(err)
		}
		return why, err
	}
	j, err := f.jobs.Add(t.Context(), jobs.Spec{Kind: "rule", Lane: jobs.Disk, Title: "Removing old leftovers"},
		func(ctx context.Context, task *jobs.Task) error { return f.t.apply(ctx, task, plan, "tend.rule", "") })
	if err != nil {
		t.Fatal(err)
	}
	job, text := f.waitJob(t, j)
	want := "Applied 1 of the plan's 2 steps, freeing 2 B. 1 step was skipped: realvis_v4.civitai.info (a model it is named after is in its folder)."
	if job.State != jobs.Done || text != want {
		t.Fatalf("job %s, activity\n%q\nwant\n%q", job.State, text, want)
	}
	for p, there := range map[string]bool{first: false, later: true} {
		if _, err := os.Lstat(p); (err == nil) != there {
			t.Fatalf("%s: there %t, want %t", filepath.Base(p), err == nil, there)
		}
	}
}

// A model can come into a folder with no job of ours at work: a download
// that finishes, another program. A run's reading of a folder holds only
// while the folder looks as it did when read, so the step after reads it
// again, and the files named after the model stay, however it is spelled.
func TestARunSeesAModelThatCameBetweenItsSteps(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	f.file(t, "models/loras/a.safetensors", weights("F16", 1, 64))
	first := f.file(t, "models/loras/gone.civitai.info", "{}")
	later := f.file(t, "models/loras/realvis_v4.civitai.info", "{}")
	f.scan(t)
	items := f.list(t, Leftovers, "")
	if len(items) != 2 || items[0].Name != "gone.civitai.info" {
		t.Fatalf("listed %+v", items)
	}
	plan, err := f.t.plan(t.Context(), picks(items, "delete")) // as Apply makes it again
	if err != nil || len(plan.Steps) != 2 {
		t.Fatalf("plan %+v %v", plan, err)
	}
	// Between the two steps, with nothing waiting: the run doesn't give way.
	step := plan.Steps[0].run
	plan.Steps[0].run = func(ctx context.Context, task *jobs.Task) (string, error) {
		why, err := step(ctx, task)
		f.file(t, "models/loras/RealVis_V4.safetensors", weights("F16", 2, 64))
		// The folder's time moves with it. Set here, as a file system that
		// keeps time by the tick moves it only when the tick is over.
		moved := time.Now().Add(time.Minute)
		if err := os.Chtimes(filepath.Dir(first), moved, moved); err != nil {
			t.Error(err)
		}
		return why, err
	}
	j, err := f.jobs.Add(t.Context(), jobs.Spec{Kind: "apply", Lane: jobs.Disk, Title: "Applying a plan", ByPerson: true},
		func(ctx context.Context, task *jobs.Task) error {
			return f.t.apply(ctx, task, plan, "tend.applied", "")
		})
	if err != nil {
		t.Fatal(err)
	}
	job, text := f.waitJob(t, j)
	want := "Applied 1 of the plan's 2 steps, freeing 2 B. 1 step was skipped: realvis_v4.civitai.info (a model it is named after is in its folder)."
	if job.State != jobs.Done || text != want {
		t.Fatalf("job %s, activity\n%q\nwant\n%q", job.State, text, want)
	}
	for p, there := range map[string]bool{first: false, later: true} {
		if _, err := os.Lstat(p); (err == nil) != there {
			t.Fatalf("%s: there %t, want %t", filepath.Base(p), err == nil, there)
		}
	}
}

// A step that reads nothing of its folder (a partial file's) takes its file
// out too, and the folder's time moves for it. A model that came before that
// step isn't hidden by it: the run's reading no longer held, so the step
// after reads the folder again, and the files named after the model stay.
func TestARunSeesAModelThatCameBeforeAStepThatReadsNothing(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	f.file(t, "models/loras/a.safetensors", weights("F16", 1, 64))
	first := f.file(t, "models/loras/gone.civitai.info", "{}")
	part := f.file(t, "models/loras/old.safetensors.part", "xx")
	later := f.file(t, "models/loras/realvis_v4.civitai.info", "{}")
	f.scan(t)
	byName := map[string]Item{}
	for _, it := range f.list(t, Leftovers, "") {
		byName[it.Name] = it
	}
	if len(byName) != 3 {
		t.Fatalf("listed %+v", byName)
	}
	ordered := []Item{byName["gone.civitai.info"], byName["old.safetensors.part"], byName["realvis_v4.civitai.info"]}
	plan, err := f.t.plan(t.Context(), picks(ordered, "delete"))
	if err != nil || len(plan.Steps) != 3 {
		t.Fatalf("plan %+v %v", plan, err)
	}
	// After the first step, with nothing waiting: the run doesn't give way.
	step := plan.Steps[0].run
	plan.Steps[0].run = func(ctx context.Context, task *jobs.Task) (string, error) {
		why, err := step(ctx, task)
		f.file(t, "models/loras/RealVis_V4.safetensors", weights("F16", 2, 64))
		moved := time.Now().Add(time.Minute)
		if err := os.Chtimes(filepath.Dir(first), moved, moved); err != nil {
			t.Error(err)
		}
		return why, err
	}
	j, err := f.jobs.Add(t.Context(), jobs.Spec{Kind: "apply", Lane: jobs.Disk, Title: "Applying a plan", ByPerson: true},
		func(ctx context.Context, task *jobs.Task) error {
			return f.t.apply(ctx, task, plan, "tend.applied", "")
		})
	if err != nil {
		t.Fatal(err)
	}
	job, text := f.waitJob(t, j)
	want := "Applied 2 of the plan's 3 steps, freeing 4 B. 1 step was skipped: realvis_v4.civitai.info (a model it is named after is in its folder)."
	if job.State != jobs.Done || text != want {
		t.Fatalf("job %s, activity\n%q\nwant\n%q", job.State, text, want)
	}
	for p, there := range map[string]bool{first: false, part: false, later: true} {
		if _, err := os.Lstat(p); (err == nil) != there {
			t.Fatalf("%s: there %t, want %t", filepath.Base(p), err == nil, there)
		}
	}
}

// A plan applied twice at once (a double press) starts one job: the other
// is stale.
func TestAPlanIsAppliedOnce(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir()) // the trash, on Linux
	f := newFixture(t)
	f.root(t, "models")
	f.file(t, "models/loras/b.safetensors.part", "partial")
	f.scan(t)
	plan, err := f.t.Plan(t.Context(), picks(f.list(t, Leftovers, ""), "delete"))
	if err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := f.t.Apply(t.Context(), plan.Confirm)
			errs <- err
		}()
	}
	var started, stale int
	for range 2 {
		switch err := <-errs; {
		case err == nil:
			started++
		case apperr.Is(err, apperr.Stale):
			stale++
		default:
			t.Fatal(err)
		}
	}
	if started != 1 || stale != 1 {
		t.Fatalf("%d jobs started, %d refused", started, stale)
	}
}

// A model kept off a list is kept by its id; once its row goes, the keep
// goes too, so a new model given that id isn't kept off (the backend
// review's finding: SQLite reuses the highest id).
func TestAKeepGoesWithItsModel(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	f.file(t, "models/a.safetensors", weights("F16", 1, 64))
	f.file(t, "models/b.safetensors", weights("F16", 2, 64))
	f.scan(t)
	b := f.modelID(t, "b.safetensors")
	if _, err := f.t.Keep(t.Context(), Unidentified, []int64{b}); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(f.dir, "models", "b.safetensors"))
	f.scan(t)
	if why, err := f.lib.Forget(t.Context(), b); why != "" || err != nil {
		t.Fatalf("not forgotten: %q %v", why, err)
	}
	f.file(t, "models/c.safetensors", weights("F16", 3, 64))
	f.scan(t)
	c := f.modelID(t, "c.safetensors")
	if c != b {
		t.Skipf("c took id %d, not b's %d: SQLite didn't reuse it here", c, b)
	}
	if got := f.list(t, Unidentified, ""); len(got) != 2 {
		t.Fatalf("c, given b's id, is kept off: %+v", got)
	}
}

// Where the space goes sums the present models by kind and base from one
// covering index, reading no row (#133: the state index made it a lookup
// per model).
func TestTheSpaceByKindIsSummedFromAnIndex(t *testing.T) {
	f := newFixture(t)
	for q, want := range map[string]string{
		byKindBase: "SCAN models USING COVERING INDEX models_present_kind_base",
		// By folder, through an index of the present models only: the missing
		// ones aren't read, neither in the sum nor row by row to take them off
		// (2,000 of 20,000 took 15 ms of its 32). dir is worked out from the row.
		byFolder: "SCAN models USING INDEX models_present_dir",
		// The largest models, read in size order and stopped at the limit.
		largest: "SCAN models USING INDEX models_size\nUSE TEMP B-TREE FOR LAST TERM OF ORDER BY",
	} {
		var args []any
		if strings.Contains(q, "?") {
			args = []any{20} // the limit
		}
		rows, err := f.db.Read().Query(`EXPLAIN QUERY PLAN `+q, args...)
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			rows.Scan(&id, &parent, &notused, &detail)
			plan = append(plan, detail)
		}
		rows.Close()
		if all := strings.Join(plan, "\n"); all != want {
			t.Errorf("the plan of %s:\n%s", q, all)
		}
	}
}

// A list is stated once: Tend's map and its order hold the same lists, each
// under its own kind and with reasons, and a reason of another list is
// refused by List, for every list alike.
func TestEveryListIsStatedOnce(t *testing.T) {
	f := newFixture(t)
	if len(f.t.kinds) != len(f.t.lists) {
		t.Fatalf("%d kinds in order, %d lists", len(f.t.kinds), len(f.t.lists))
	}
	for _, k := range f.t.kinds {
		l, ok := f.t.lists[k]
		if !ok || l.kind() != k {
			t.Fatalf("the list of %q: %v, %v", k, l, ok)
		}
		if len(l.reasons()) == 0 {
			t.Errorf("%s has no reasons", k)
		}
		for _, r := range l.reasons() {
			if _, err := f.t.List(t.Context(), k, r, 0, 10); err != nil {
				t.Errorf("%s, %s: %v", k, r, err)
			}
		}
	}
	for _, k := range f.t.kinds {
		for _, other := range f.t.kinds {
			for _, r := range f.t.lists[other].reasons() {
				if slices.Contains(f.t.lists[k].reasons(), r) {
					continue // Space and the Unidentified list both have "unidentified"
				}
				_, err := f.t.List(t.Context(), k, r, 0, 10)
				var e *apperr.Error
				if !errors.As(err, &e) || e.Code != apperr.Invalid || e.Field != "reason" ||
					e.Message != "The "+k+" list's reasons are "+strings.Join(f.t.lists[k].reasons(), ", ")+"." {
					t.Errorf("%s asked for %s's %q: %v", k, other, r, err)
				}
			}
		}
	}
}

// The trigger that takes a removed model's keeps names the lists of models,
// all of them: a new one left out of it would keep the next model given the
// id off its list, so it fails here until a migration adds it.
func TestTheKeepTriggerNamesEveryListOfModels(t *testing.T) {
	f := newFixture(t)
	var text string
	if err := f.db.Read().QueryRowContext(t.Context(),
		`SELECT sql FROM sqlite_master WHERE type = 'trigger' AND name = 'tend_kept_model_gone'`).Scan(&text); err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`kind IN \(([^)]*)\) AND key = CAST\(old\.id AS TEXT\)`).FindStringSubmatch(text)
	if m == nil {
		t.Fatalf("the trigger doesn't read as it did: %s", text)
	}
	var named []string
	for _, k := range strings.Split(m[1], ",") {
		named = append(named, strings.Trim(strings.TrimSpace(k), "'"))
	}
	var ofModels []string
	for _, k := range f.t.kinds {
		if f.t.lists[k].ofModels() {
			ofModels = append(ofModels, k)
		}
	}
	slices.Sort(named)
	slices.Sort(ofModels)
	if !slices.Equal(named, ofModels) {
		t.Errorf("the trigger names %v, the lists of models are %v", named, ofModels)
	}
}

// A folder is named in the server's words as the page names it: its path
// spaced in the only library folder, after its library folder's label where
// there are several, the label alone for the library folder itself.
func TestPlacesAreNamedAsThePageNamesThem(t *testing.T) {
	one := &places{roots: []library.Root{{ID: "r1", Label: "Main", Main: true}}}
	two := &places{roots: []library.Root{{ID: "r1", Label: "Main", Main: true}, {ID: "r2", Label: "Forge"}}}
	for _, c := range []struct {
		p         *places
		root, dir string
		want      string
	}{
		{one, "r1", "loras/SDXL", "loras / SDXL"},
		{one, "r1", "", "Main"},
		{two, "r1", "loras/SDXL", "Main › loras / SDXL"},
		{two, "r2", "loras/SDXL", "Forge › loras / SDXL"},
		{two, "r2", "", "Forge"},
		{two, "gone", "loras", "loras"},
	} {
		if got := c.p.in(c.root, c.dir); got != c.want {
			t.Errorf("in(%q, %q) = %q, want %q", c.root, c.dir, got, c.want)
		}
	}
}
