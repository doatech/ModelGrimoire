package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/store"
)

type fixture struct {
	l     *Library
	db    *store.Store
	jobs  *jobs.Runner
	sub   *events.Subscription
	dir   string // where the test's folders go
	cache string // the data folder's cache/
	data  string // the data folder, holding the database
}

func newFixture(t testing.TB) *fixture {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	data := t.TempDir()
	db, err := store.Open(t.Context(), filepath.Join(data, "grimoire.db"), log)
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
	f := &fixture{db: db, jobs: runner, sub: hub.Subscribe(10000), dir: t.TempDir(), cache: t.TempDir(), data: data}
	f.l = New(db, hub, log, Options{Jobs: runner, Cache: f.cache})
	// A delete would reach this machine's own Recycle Bin, and leave its files
	// there run after run: a test that deletes takes f.bin(), or sets its own.
	f.l.trash = func([]string) ([]string, error) {
		t.Error("a delete reached the Recycle Bin: take f.bin() first")
		return nil, errors.New("no Recycle Bin in a test")
	}
	t.Cleanup(func() {
		f.sub.Close()
		cancel()
		wg.Wait()
		db.Close()
	})
	return f
}

// folder makes a folder under the test's folder and returns its path.
func (f *fixture) folder(t testing.TB, rel string) string {
	t.Helper()
	p := filepath.Join(f.dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// add makes rel a root labelled by its last name: the tests find a root by
// it, and a folder called models would take the temp folder's name.
func (f *fixture) add(t testing.TB, rel string) Root {
	t.Helper()
	p := f.folder(t, rel)
	r, err := f.l.AddRootNamed(context.Background(), p, filepath.Base(p))
	if err != nil {
		t.Fatalf("adding %s: %v", rel, err)
	}
	return r
}

// addDefault makes rel a root with the label a folder gets on its own.
func (f *fixture) addDefault(t testing.TB, rel string) Root {
	t.Helper()
	r, err := f.l.AddRoot(context.Background(), f.folder(t, rel))
	if err != nil {
		t.Fatalf("adding %s: %v", rel, err)
	}
	return r
}

func (f *fixture) roots(t *testing.T) []Root {
	t.Helper()
	roots, err := f.l.Roots(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return roots
}

func (f *fixture) change(t *testing.T, id string, c RootChange) (Root, error) {
	t.Helper()
	return f.l.ChangeRoot(context.Background(), id, c)
}

// labels lists the roots as "label" or "label*" for the main one, in order.
func (f *fixture) labels(t *testing.T) string {
	t.Helper()
	var out []string
	for _, r := range f.roots(t) {
		s := r.Label
		if r.Main {
			s += "*"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

// events returns the events published so far.
func (f *fixture) events() []events.Event {
	var out []events.Event
	for {
		select {
		case e := <-f.sub.C():
			out = append(out, e)
		default:
			return out
		}
	}
}

func wantCode(t *testing.T, err error, code apperr.Code) {
	t.Helper()
	if !apperr.Is(err, code) {
		t.Fatalf("err = %v, want code %s", err, code)
	}
}

func ptr[T any](v T) *T { return &v }

func TestFirstRootIsMainAndTheRestFollowInOrder(t *testing.T) {
	f := newFixture(t)
	a := f.add(t, "ComfyUI/models")
	b := f.add(t, "Loras")
	c := f.add(t, "Big Drive")

	id := regexp.MustCompile(`^r[0-9a-f]{8}$`)
	for _, r := range []Root{a, b, c} {
		if !id.MatchString(r.ID) {
			t.Errorf("id %q", r.ID)
		}
	}
	if !a.Main || b.Main || c.Main {
		t.Fatalf("main: %v %v %v", a.Main, b.Main, c.Main)
	}
	if a.Path != filepath.Join(f.dir, "ComfyUI", "models") {
		t.Errorf("path %q", a.Path)
	}
	if got := f.labels(t); got != "models* Loras Big Drive" {
		t.Fatalf("roots %q", got)
	}
	if got := f.roots(t); !slices.Equal(got, []Root{a, b, c}) {
		t.Fatalf("roots %+v", got)
	}
}

func TestRootIDsNeverChange(t *testing.T) {
	f := newFixture(t)
	a, b := f.add(t, "a"), f.add(t, "b")
	if _, err := f.change(t, b.ID, RootChange{Label: ptr("Renamed"), Main: ptr(true), Position: ptr(0)}); err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, r := range f.roots(t) {
		ids = append(ids, r.ID)
	}
	if !slices.Equal(ids, []string{b.ID, a.ID}) {
		t.Fatalf("ids %v, want %v", ids, []string{b.ID, a.ID})
	}
}

func TestRefusesTheSameFolderTwice(t *testing.T) {
	f := newFixture(t)
	f.add(t, "Models")
	_, err := f.l.AddRoot(context.Background(), f.folder(t, "Models"))
	wantCode(t, err, CodeAlreadyAdded)
	// Spelled differently, it is still the same folder.
	_, err = f.l.AddRoot(context.Background(), f.folder(t, "Models")+string(filepath.Separator)+".")
	wantCode(t, err, CodeAlreadyAdded)
}

func TestRefusesTheSameFolderInAnotherCase(t *testing.T) {
	// On Windows these are one folder. Elsewhere they are two, made here so
	// the test runs everywhere; they are refused all the same.
	f := newFixture(t)
	f.add(t, "Models")
	_, err := f.l.AddRoot(context.Background(), f.folder(t, "MODELS"))
	wantCode(t, err, CodeAlreadyAdded)
	_, err = f.l.AddRoot(context.Background(), f.folder(t, "models/loras"))
	wantCode(t, err, CodeNested)
}

func TestRefusesAFolderInsideALibraryFolder(t *testing.T) {
	f := newFixture(t)
	f.add(t, "ComfyUI/models")
	_, err := f.l.AddRoot(context.Background(), f.folder(t, "ComfyUI/models/loras/SDXL"))
	wantCode(t, err, CodeNested)
	if got := f.labels(t); got != "models*" {
		t.Fatalf("roots %q", got)
	}
}

func TestRefusesAFolderHoldingALibraryFolder(t *testing.T) {
	f := newFixture(t)
	f.add(t, "ComfyUI/models/loras")
	_, err := f.l.AddRoot(context.Background(), f.folder(t, "ComfyUI"))
	wantCode(t, err, CodeNested)
	if !strings.Contains(err.Error(), "first, then add this folder") {
		t.Errorf("message %v", err)
	}
}

// A folder is the folder it is on disk, however its path is written: one
// reached through a link the person made is refused as the library folder it
// leads to, or as inside it or holding it, and the folder a library folder's
// own link leads to is too. Its models would be listed twice, as two models
// of one file.
func TestRefusesAFolderAlreadyAddedReachedThroughALink(t *testing.T) {
	link := func(t *testing.T, f *fixture, to, at string) string {
		t.Helper()
		p := filepath.Join(f.dir, filepath.FromSlash(at))
		if err := os.Symlink(f.folder(t, to), p); err != nil {
			t.Skip("no symbolic links here:", err)
		}
		return p
	}
	cases := []struct {
		name string
		make func(t *testing.T, f *fixture) (adding string)
		code apperr.Code
		says string
	}{
		{"a link to a library folder", func(t *testing.T, f *fixture) string {
			f.add(t, "ComfyUI/models")
			return link(t, f, "ComfyUI/models", "alias")
		}, CodeAlreadyAdded, "This folder is already the library folder “models”."},
		{"a folder through a link to a library folder", func(t *testing.T, f *fixture) string {
			f.add(t, "ComfyUI/models")
			f.folder(t, "ComfyUI/models/loras")
			return filepath.Join(link(t, f, "ComfyUI/models", "alias"), "loras")
		}, CodeNested, "This folder is inside the library folder “models”"},
		{"a link to a folder inside a library folder", func(t *testing.T, f *fixture) string {
			f.add(t, "ComfyUI/models")
			return link(t, f, "ComfyUI/models/loras/SDXL", "alias")
		}, CodeNested, "This folder is inside the library folder “models”"},
		{"a link to a folder holding a library folder", func(t *testing.T, f *fixture) string {
			f.add(t, "ComfyUI/models")
			return link(t, f, "ComfyUI", "alias")
		}, CodeNested, "This folder contains the library folder “models”."},
		{"the folder a library folder's link leads to", func(t *testing.T, f *fixture) string {
			p := link(t, f, "ComfyUI/models", "alias")
			if _, err := f.l.AddRootNamed(context.Background(), p, "alias"); err != nil {
				t.Fatal(err)
			}
			return f.folder(t, "ComfyUI/models")
		}, CodeAlreadyAdded, "This folder is already the library folder “alias”."},
		{"a folder inside the one a library folder's link leads to", func(t *testing.T, f *fixture) string {
			p := link(t, f, "ComfyUI/models", "alias")
			if _, err := f.l.AddRootNamed(context.Background(), p, "alias"); err != nil {
				t.Fatal(err)
			}
			return f.folder(t, "ComfyUI/models/loras")
		}, CodeNested, "This folder is inside the library folder “alias”"},
		{"the folder holding the one a library folder's link leads to", func(t *testing.T, f *fixture) string {
			p := link(t, f, "ComfyUI/models", "alias")
			if _, err := f.l.AddRootNamed(context.Background(), p, "alias"); err != nil {
				t.Fatal(err)
			}
			return f.folder(t, "ComfyUI")
		}, CodeNested, "This folder contains the library folder “alias”."},
		{"a link to a folder of its own", func(t *testing.T, f *fixture) string {
			f.add(t, "ComfyUI/models")
			return link(t, f, "elsewhere/loras", "alias")
		}, "", ""},
		{"a folder beside a link to a library folder", func(t *testing.T, f *fixture) string {
			f.add(t, "ComfyUI/models")
			link(t, f, "ComfyUI/models", "links/alias")
			return f.folder(t, "links/loras")
		}, "", ""},
		{"with a library folder whose drive is away", func(t *testing.T, f *fixture) string {
			f.add(t, "unplugged")
			if err := os.Remove(filepath.Join(f.dir, "unplugged")); err != nil {
				t.Fatal(err)
			}
			return f.folder(t, "models")
		}, "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			f.folder(t, "links")
			adding := c.make(t, f)
			before := len(f.roots(t))
			check := f.l.CheckRoot(context.Background(), adding)
			_, err := f.l.AddRoot(context.Background(), adding)
			if c.code == "" {
				if check != nil || err != nil || len(f.roots(t)) != before+1 {
					t.Fatalf("checked %v, added %v, %d library folders; want it added", check, err, len(f.roots(t)))
				}
				return
			}
			wantCode(t, check, c.code)
			wantCode(t, err, c.code)
			if !strings.Contains(apperr.From(err).Message, c.says) {
				t.Errorf("it says %q; want %q", apperr.From(err).Message, c.says)
			}
			if len(f.roots(t)) != before {
				t.Errorf("a library folder was added: %q", f.labels(t))
			}
		})
	}
}

func TestANeighbourWithALongerNameIsNotNested(t *testing.T) {
	f := newFixture(t)
	f.add(t, "loras")
	f.add(t, "loras-old")
	f.add(t, "lora")
	if got := f.labels(t); got != "loras* loras-old lora" {
		t.Fatalf("roots %q", got)
	}
}

func TestRefusesWhatIsNotAFolder(t *testing.T) {
	f := newFixture(t)
	file := filepath.Join(f.dir, "model.safetensors")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := f.l.AddRoot(context.Background(), file)
	wantCode(t, err, CodeNotAFolder)
	_, err = f.l.AddRoot(context.Background(), filepath.Join(f.dir, "gone"))
	wantCode(t, err, CodeNotAFolder)
	// A relative path is a bug in the caller, not something people did.
	_, err = f.l.AddRoot(context.Background(), "relative/models")
	wantCode(t, err, apperr.Internal)
	if len(f.roots(t)) != 0 {
		t.Fatal("a root was added")
	}
}

func TestDefaultLabelsAreTheFolderNameMadeUnique(t *testing.T) {
	f := newFixture(t)
	f.addDefault(t, "C/ComfyUI/models") // a models folder is named by the folder it is in
	f.addDefault(t, "D/ComfyUI/models")
	f.addDefault(t, "E/models")
	f.addDefault(t, "F/Loras")
	long := strings.Repeat("x", 70)
	f.addDefault(t, long)
	got := f.roots(t)
	want := []string{"ComfyUI", "ComfyUI 2", "E", "Loras", strings.Repeat("x", 60)}
	for i, r := range got {
		if r.Label != want[i] {
			t.Errorf("label %d = %q, want %q", i, r.Label, want[i])
		}
	}
	// A taken label at the length limit makes room for its number.
	f.addDefault(t, "F/"+long)
	if l := f.roots(t)[5].Label; l != strings.Repeat("x", 58)+" 2" {
		t.Errorf("label %q", l)
	}
}

func TestDefaultLabelOfAnOddName(t *testing.T) {
	cases := map[string]string{
		"/":                   "Library",
		"/srv/models":         "srv", // a models folder is named by the folder it is in
		"/srv/con":            "con_",
		"/srv/a:b":            "a_b",
		"/srv/trailing.":      "trailing",
		"/srv/ComfyUI/models": "ComfyUI",
		"D:/Models":           "D",
		"/models":             "models",
	}
	for path, want := range cases {
		if got := defaultLabel(path, nil); got != want {
			t.Errorf("defaultLabel(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestLabels(t *testing.T) {
	f := newFixture(t)
	a, b := f.add(t, "a"), f.add(t, "b")
	cases := []struct {
		name, label, want string
	}{
		{"plain", "Main drive", "Main drive"},
		{"trimmed", "  Loras  ", "Loras"},
		{"sixty characters", strings.Repeat("é", 60), strings.Repeat("é", 60)},
		{"its own name in another case", "B", "B"},
		{"empty", "", ""},
		{"only spaces", "   ", ""},
		{"sixty-one characters", strings.Repeat("é", 61), ""},
		{"taken ignoring case", "A", ""},
		{"a separator", "a/b", ""},
		{"a reserved name", "NUL", ""},
		{"a control character", "a\tb", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := f.change(t, b.ID, RootChange{Label: ptr(c.label)})
			if c.want == "" {
				if e := apperr.From(err); e == nil || e.Code != apperr.Invalid || e.Field != "label" {
					t.Fatalf("err = %v, want invalid label", err)
				}
				return
			}
			if err != nil || got.Label != c.want {
				t.Fatalf("got %q, %v; want %q", got.Label, err, c.want)
			}
		})
	}
	if r := f.roots(t)[0]; r.ID != a.ID || r.Label != "a" {
		t.Fatalf("the other root changed: %+v", r)
	}
}

func TestExactlyOneMainFolder(t *testing.T) {
	f := newFixture(t)
	a, b, _ := f.add(t, "a"), f.add(t, "b"), f.add(t, "c")
	got, err := f.change(t, b.ID, RootChange{Main: ptr(true)})
	if err != nil || !got.Main {
		t.Fatalf("got %+v, %v", got, err)
	}
	if got := f.labels(t); got != "a b* c" {
		t.Fatalf("roots %q", got)
	}
	// Asking again changes nothing.
	if _, err := f.change(t, b.ID, RootChange{Main: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	// The main folder can't simply stop being main.
	_, err = f.change(t, b.ID, RootChange{Main: ptr(false)})
	if e := apperr.From(err); e == nil || e.Field != "main" {
		t.Fatalf("err = %v", err)
	}
	if _, err := f.change(t, a.ID, RootChange{Main: ptr(false)}); err != nil {
		t.Fatalf("main false on another folder: %v", err)
	}
	if got := f.labels(t); got != "a b* c" {
		t.Fatalf("roots %q", got)
	}
}

func TestReorder(t *testing.T) {
	f := newFixture(t)
	a, _, c := f.add(t, "a"), f.add(t, "b"), f.add(t, "c")
	if _, err := f.change(t, c.ID, RootChange{Position: ptr(0)}); err != nil {
		t.Fatal(err)
	}
	if got := f.labels(t); got != "c a* b" {
		t.Fatalf("roots %q", got)
	}
	if _, err := f.change(t, a.ID, RootChange{Position: ptr(2)}); err != nil {
		t.Fatal(err)
	}
	if got := f.labels(t); got != "c b a*" {
		t.Fatalf("roots %q", got)
	}
	for _, p := range []int{-1, 3} {
		_, err := f.change(t, a.ID, RootChange{Position: ptr(p)})
		if e := apperr.From(err); e == nil || e.Field != "position" {
			t.Errorf("position %d: %v", p, err)
		}
	}
}

func TestAChangeIsAllOrNothing(t *testing.T) {
	f := newFixture(t)
	f.add(t, "a")
	b := f.add(t, "b")
	_, err := f.change(t, b.ID, RootChange{Label: ptr("New"), Main: ptr(true), Position: ptr(9)})
	if err == nil {
		t.Fatal("a bad position was taken")
	}
	if got := f.labels(t); got != "a* b" {
		t.Fatalf("roots %q", got)
	}
}

func TestUnknownRoot(t *testing.T) {
	f := newFixture(t)
	f.add(t, "a")
	_, err := f.change(t, "r00000000", RootChange{Label: ptr("x")})
	wantCode(t, err, apperr.NotFound)
	wantCode(t, f.l.RemoveRoot(context.Background(), "r00000000"), apperr.NotFound)
}

func TestRemoveKeepsTheFilesAndDropsWhatReferredToIt(t *testing.T) {
	f := newFixture(t)
	keep, gone := f.add(t, "keep"), f.add(t, "gone")
	model := filepath.Join(gone.Path, "loras", "moon.safetensors")
	if err := os.MkdirAll(filepath.Dir(model), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(model, []byte("weights"), 0o644); err != nil {
		t.Fatal(err)
	}
	var kept, removed int64
	err := f.db.Write(context.Background(), func(tx *sql.Tx) error {
		insert := func(root, name string) int64 {
			res, err := tx.Exec(`INSERT INTO models (root_id, rel_path, name, size, mtime_ms, added_ms, seen_ms)
				VALUES (?, ?, ?, 7, 0, 0, 0)`, root, "loras/"+name, name)
			if err != nil {
				t.Fatal(err)
			}
			id, _ := res.LastInsertId()
			return id
		}
		kept, removed = insert(keep.ID, "sun.safetensors"), insert(gone.ID, "moon.safetensors")
		for _, q := range []string{
			`INSERT INTO hidden_folders (root_id, rel_path) VALUES ('` + gone.ID + `', 'old')`,
			`INSERT INTO destinations (kind, base, root_id, rel_path) VALUES ('lora', '', '` + gone.ID + `', 'loras')`,
			`INSERT INTO downloads (state, position, identity, source, url, file_name, dest_root, dest_path, created_ms)
				VALUES ('queued', 1, '{"url":"https://example.com/a"}', 'direct', 'https://example.com/a', 'a.safetensors', '` + gone.ID + `', 'loras', 0)`,
		} {
			if _, err := tx.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	f.events()

	if err := f.l.RemoveRoot(context.Background(), gone.ID); err != nil {
		t.Fatal(err)
	}
	if got := f.labels(t); got != "keep*" {
		t.Fatalf("roots %q", got)
	}
	if b, err := os.ReadFile(model); err != nil || string(b) != "weights" {
		t.Fatalf("the model file: %q, %v", b, err)
	}
	count := func(q string, args ...any) int {
		var n int
		if err := f.db.Read().QueryRow(q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(`SELECT count(*) FROM models WHERE id = ?`, removed); n != 0 {
		t.Error("its model is still in the library")
	}
	if n := count(`SELECT count(*) FROM models WHERE id = ?`, kept); n != 1 {
		t.Error("another folder's model left the library")
	}
	if n := count(`SELECT count(*) FROM hidden_folders`) + count(`SELECT count(*) FROM destinations`); n != 0 {
		t.Error("its hidden folders or destinations are left")
	}
	if n := count(`SELECT count(*) FROM downloads WHERE dest_root IS NULL AND state = 'queued'`); n != 1 {
		t.Error("the download aimed there still has its folder")
	}

	evs := f.events()
	if len(evs) != 2 || evs[0].Type != "models.removed" || evs[1].Type != "roots.changed" {
		t.Fatalf("events %+v", evs)
	}
	var ids struct{ IDs []int64 }
	if err := json.Unmarshal(evs[0].Data, &ids); err != nil || !slices.Equal(ids.IDs, []int64{removed}) {
		t.Fatalf("models.removed %s", evs[0].Data)
	}
}

func TestRemovingTheMainFolderPassesItOn(t *testing.T) {
	f := newFixture(t)
	a, b, c := f.add(t, "a"), f.add(t, "b"), f.add(t, "c")
	if _, err := f.change(t, c.ID, RootChange{Position: ptr(0)}); err != nil {
		t.Fatal(err)
	}
	if err := f.l.RemoveRoot(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
	if got := f.labels(t); got != "c* b" {
		t.Fatalf("roots %q", got)
	}
	// Removing one that isn't main leaves the main one as it is.
	if err := f.l.RemoveRoot(context.Background(), b.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.l.RemoveRoot(context.Background(), c.ID); err != nil {
		t.Fatal(err)
	}
	if got := f.labels(t); got != "" {
		t.Fatalf("roots %q", got)
	}
	// With none left, the next one added is main again.
	if r := f.add(t, "d"); !r.Main {
		t.Fatal("the only folder isn't main")
	}
	// A removed folder can come back.
	if _, err := f.l.AddRoot(context.Background(), a.Path); err != nil {
		t.Fatal(err)
	}
}

func TestEveryChangeAnnouncesTheRoots(t *testing.T) {
	f := newFixture(t)
	a := f.add(t, "a")
	b := f.add(t, "b")
	if _, err := f.change(t, b.ID, RootChange{Label: ptr("Bee")}); err != nil {
		t.Fatal(err)
	}
	if err := f.l.RemoveRoot(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
	// A refused change announces nothing.
	f.change(t, b.ID, RootChange{Label: ptr("")})

	var got []string
	for _, e := range f.events() {
		if e.Type != "roots.changed" {
			t.Fatalf("event %s", e.Type)
		}
		var list RootList
		if err := json.Unmarshal(e.Data, &list); err != nil {
			t.Fatal(err)
		}
		var labels []string
		for _, r := range list.Items {
			labels = append(labels, r.Label)
		}
		got = append(got, strings.Join(labels, ","))
	}
	if want := []string{"a", "a,b", "a,Bee", "Bee"}; !slices.Equal(got, want) {
		t.Fatalf("roots.changed %q, want %q", got, want)
	}
	// What the last event says is what a read says.
	if r := f.roots(t); len(r) != 1 || !r[0].Main {
		t.Fatalf("roots %+v", r)
	}
}
