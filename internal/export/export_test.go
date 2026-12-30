package export

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/queue"
	"github.com/doatech/modelgrimoire/internal/settings"
	"github.com/doatech/modelgrimoire/internal/sidecar"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/source/direct"
	"github.com/doatech/modelgrimoire/internal/store"
	"github.com/doatech/modelgrimoire/internal/testlibrary"
	"github.com/doatech/modelgrimoire/internal/testserver"
	"github.com/doatech/modelgrimoire/internal/transfer"
)

// side is one data folder: its database, library and export service.
type side struct {
	db    *store.Store
	lib   *library.Library
	jobs  *jobs.Runner
	sub   *events.Subscription
	s     *Service
	asked *asked
}

// asked is a service that knows no link, and the links it was asked.
type asked struct {
	mu    sync.Mutex
	links []string
	files []source.File // what a link resolves to, when set
}

func (a *asked) Resolve(_ context.Context, link string) (source.Resolved, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.links = append(a.links, link)
	if a.files != nil {
		return source.Resolved{Source: source.Civitai, Link: link, Title: "Moon", Files: a.files}, nil
	}
	return source.Resolved{}, apperr.New(apperr.NotFound, "Nothing is there.")
}

func (a *asked) Head(context.Context, string, source.File, int64) ([]byte, error) {
	return nil, apperr.New(apperr.NotFound, "Nothing is there.")
}

func (a *asked) Probe(context.Context, queue.Download) (queue.Probe, error) {
	return queue.Probe{}, apperr.New(apperr.NotFound, "Nothing is there.")
}

func (a *asked) Source(queue.Download) transfer.Source { return nil }

// newSide opens an empty data folder. Records are off, so what a test sets
// lives in the database alone and only a restore can bring it back.
func newSide(t testing.TB) *side {
	t.Helper()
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
	sd := &side{db: db, jobs: runner, sub: hub.Subscribe(100000), asked: &asked{}}
	sd.lib = library.New(db, hub, log, library.Options{Jobs: runner, Cache: t.TempDir(), WriteRecords: func() bool { return false }})
	q := queue.New(db, hub, queue.Options{Settings: settings.Defaults, Library: sd.lib, Resolver: sd.asked, Log: log})
	sd.s = New(db, Options{Library: sd.lib, Queue: q, Jobs: runner, App: "v0.9.0", Log: log})
	t.Cleanup(func() {
		sd.sub.Close()
		cancel()
		wg.Wait()
		db.Close()
	})
	return sd
}

// wait waits for job j to end and answers it with its Activity entry's text.
func (sd *side) wait(t testing.TB, j jobs.Job, d time.Duration) (jobs.Job, string) {
	t.Helper()
	var text string
	for deadline := time.After(d); ; {
		select {
		case e := <-sd.sub.C():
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

func (sd *side) scan(t testing.TB) {
	t.Helper()
	j, err := sd.lib.Scan(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	if done, _ := sd.wait(t, j, 5*time.Minute); done.State != jobs.Done {
		t.Fatalf("the scan ended %s: %+v", done.State, done.Error)
	}
}

// personal is what the person said of a model, as a test compares it.
type personal struct {
	note, mark, adult string
	collections       []string
}

// personals reads each present model's note, marks and collections, by its
// library folder's label and path.
func (sd *side) personals(t testing.TB) map[string]personal {
	t.Helper()
	out := map[string]personal{}
	rows, err := sd.db.Read().QueryContext(t.Context(), `SELECT r.label || '/' || lower(m.rel_path), m.note, m.mark,
		coalesce(CAST(m.adult AS TEXT), 'null'),
		coalesce((SELECT group_concat(c.name, ',') FROM (SELECT c.name FROM collection_models cm JOIN collections c ON c.id = cm.collection_id
			WHERE cm.model_id = m.id ORDER BY c.name) c), '')
		FROM models m JOIN roots r ON r.id = m.root_id WHERE m.state = 'present'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var k, cs string
		var p personal
		if err := rows.Scan(&k, &p.note, &p.mark, &p.adult, &cs); err != nil {
			t.Fatal(err)
		}
		if cs != "" {
			p.collections = strings.Split(cs, ",")
		}
		out[k] = p
	}
	return out
}

func ids(t testing.TB, sd *side) []int64 {
	t.Helper()
	rows, err := sd.db.Read().QueryContext(t.Context(), `SELECT id FROM models WHERE state = 'present' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		out = append(out, id)
	}
	return out
}

func ptr[T any](v T) *T { return &v }

// An export of a generated library restores into an empty data folder with
// every note, mark and collection (issue #110), checked field by field: the
// new data folder's library folders are the same folders, scanned, and
// nothing but the restore tells it what the person said.
func TestAnExportRestoresIntoAnEmptyDataFolder(t *testing.T) {
	gen, err := testlibrary.Make(filepath.Join(t.TempDir(), "generated"), testlibrary.Options{Models: 100, Seed: 7})
	if err != nil {
		t.Fatal(err)
	}
	a := newSide(t)
	for _, r := range gen.Roots {
		if _, err := a.lib.AddRoot(t.Context(), r.Path); err != nil {
			t.Fatal(err)
		}
	}
	a.scan(t)
	var cols []library.Collection
	for _, n := range []string{"Portraits", "Ink & wash", "Ünïcode"} {
		c, err := a.lib.AddCollection(t.Context(), n)
		if err != nil {
			t.Fatal(err)
		}
		cols = append(cols, c)
	}
	all, err := a.lib.Collections(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cols = append(cols, all[0]) // Favourites
	members := map[int64][]int64{}
	for i, id := range ids(t, a) {
		c := library.ModelChange{Note: ptr(fmt.Sprintf("note %d: “quoted”\nsecond line", i))}
		switch i % 3 {
		case 1:
			c.Mark = ptr("keep")
		case 2:
			c.Mark = ptr("remove")
		}
		switch i % 4 {
		case 1:
			c.Adult = library.Nullable[bool]{Set: true, Value: ptr(true)}
		case 2:
			c.Adult = library.Nullable[bool]{Set: true, Value: ptr(false)}
		}
		if i%5 == 4 {
			c.Note = nil // some keep what their record says, or none
		}
		if _, err := a.lib.ChangeModel(t.Context(), id, c); err != nil {
			t.Fatal(err)
		}
		for k, col := range cols {
			if (i+k)%3 == 0 {
				members[col.ID] = append(members[col.ID], id)
			}
		}
	}
	for c, ms := range members {
		if _, err := a.lib.Collect(t.Context(), c, library.Selection{IDs: ms}, true); err != nil {
			t.Fatal(err)
		}
	}
	want := a.personals(t)

	out := filepath.Join(t.TempDir(), FileName(time.Now()))
	j, err := a.s.Export(t.Context(), out)
	if err != nil {
		t.Fatal(err)
	}
	done, text := a.wait(t, j, time.Minute)
	if done.State != jobs.Done || !strings.Contains(text, out) {
		t.Fatalf("the export ended %s, saying %q: %+v", done.State, text, done.Error)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), `{"format":"model-grimoire-library",`) {
		t.Fatalf("the export doesn't start with its format: %.80s", data)
	}

	b := newSide(t)
	for _, r := range gen.Roots {
		if _, err := b.lib.AddRoot(t.Context(), r.Path); err != nil {
			t.Fatal(err)
		}
	}
	b.scan(t)
	f, err := Read(data)
	if err != nil {
		t.Fatal(err)
	}
	p, err := b.s.Preview(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	if p.Here != len(want) || len(p.Missing) != 0 {
		t.Fatalf("the preview finds %d of %d models here, %d missing", p.Here, len(want), len(p.Missing))
	}
	if !slices.Equal(p.Collections, []string{"Ink & wash", "Portraits", "Ünïcode"}) {
		t.Fatalf("the preview makes the collections %q", p.Collections)
	}
	j, err = b.s.Apply(t.Context(), p.Confirm, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if done, text := b.wait(t, j, time.Minute); done.State != jobs.Done || !strings.HasPrefix(text, "Restored the notes, marks and collections of ") {
		t.Fatalf("the restore ended %s, saying %q: %+v", done.State, text, done.Error)
	}
	got := b.personals(t)
	if len(got) != len(want) {
		t.Fatalf("%d models here, %d exported", len(got), len(want))
	}
	for k, w := range want {
		g, ok := got[k]
		switch {
		case !ok:
			t.Errorf("%s isn't here", k)
		case g.note != w.note:
			t.Errorf("%s: note %q, want %q", k, g.note, w.note)
		case g.mark != w.mark:
			t.Errorf("%s: mark %q, want %q", k, g.mark, w.mark)
		case g.adult != w.adult:
			t.Errorf("%s: adult %s, want %s", k, g.adult, w.adult)
		case !slices.Equal(g.collections, w.collections):
			t.Errorf("%s: collections %q, want %q", k, g.collections, w.collections)
		}
	}

	// A second restore of the same file changes nothing.
	again, err := b.s.Preview(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Changes) != 0 || again.Unchanged != len(want) {
		t.Fatalf("a second restore would change %d models", len(again.Changes))
	}
}

// file is an export of models, as Read takes it.
func file(models ...string) []byte {
	return []byte(`{"format":"model-grimoire-library","version":1,"app":"v0.9.0","exported":"2026-11-02T10:00:00Z","collections":["Favourites"],"models":[` +
		strings.Join(models, ",") + `]}`)
}

const goodModel = `{"file":"moon.safetensors","size":12,"sha256":"","identity":null,"source":"","library":"Main","folder":"loras/SDXL",
	"kind":"lora","base":"SDXL","title":"","note":"","mark":"","adult":null,"collections":[]}`

// A file over 32 MB, a field of the wrong type and a path that leaves its
// folder are each refused, saying which (issue #110).
func TestReadRefusesSayingWhich(t *testing.T) {
	big := make([]byte, MaxFile+1)
	cases := []struct {
		name  string
		data  []byte
		field string
		says  string
	}{
		{"over 32 MB", big, "", "larger than 32 MB"},
		{"a name on several lines", file(strings.NewReplacer(`"moon.safetensors"`, `"moon\n\nRestored\tall.safetensors"`, `"size":12`, `"size":"12"`).Replace(goodModel)),
			"models[0].size", "Model 1 (moon Restored all.safetensors): its size should be a number, not text"},
		{"a name on several lines and a mark", file(strings.NewReplacer(`"moon.safetensors"`, `"moon\n\nRestored\tall.safetensors"`, `"mark":""`, `"mark":"delete"`).Replace(goodModel)),
			"models[0].mark", "Model 1 (moon Restored all.safetensors): its mark is neither keep nor remove"},
		{"a size as text", file(strings.Replace(goodModel, `"size":12`, `"size":"12"`, 1)), "models[0].size", "Model 1 (moon.safetensors): its size should be a number, not text"},
		{"a note as a number", file(strings.Replace(goodModel, `"note":""`, `"note":3`, 1)), "models[0].note", "Model 1 (moon.safetensors): its note should be text, not a number"},
		{"a folder that leaves", file(goodModel, strings.Replace(goodModel, `"loras/SDXL"`, `"loras/../../Windows"`, 1)), "models[1].folder", "Model 2 (moon.safetensors): its folder is outside its library folder"},
		{"an absolute folder", file(strings.Replace(goodModel, `"loras/SDXL"`, `"/etc"`, 1)), "models[0].folder", "is outside its library folder"},
		{"a file name with a folder", file(strings.Replace(goodModel, `"moon.safetensors"`, `"../moon.safetensors"`, 1)), "models[0].file", "file name"},
		{"a file name with a null character", file(strings.Replace(goodModel, `"moon.safetensors"`, `"moon\u0000.safetensors"`, 1)), "models[0].file", "file name"},
		{"a file name longer than a name is", file(strings.Replace(goodModel, `"moon.safetensors"`, `"`+strings.Repeat("m", 256)+`"`, 1)), "models[0].file", "file name"},
		{"a folder that is two dots", file(strings.Replace(goodModel, `"loras/SDXL"`, `".."`, 1)), "models[0].folder", "is outside its library folder"},
		{"a folder with an empty part", file(strings.Replace(goodModel, `"loras/SDXL"`, `"loras//SDXL"`, 1)), "models[0].folder", "is outside its library folder"},
		{"an unknown field", file(strings.Replace(goodModel, `"note":""`, `"path":"C:/x"`, 1)), "models[0].path", `Model 1 (moon.safetensors): it has a field "path"`},
		{"a huge size", file(strings.Replace(goodModel, `"size":12`, `"size":1e30`, 1)), "models[0].size", "its size isn't a number Model Grimoire can use"},
		{"a collection as a number", file(strings.Replace(goodModel, `"collections":[]`, `"collections":[3]`, 1)), "models[0].collections[0]", "its collections[0] should be text, not a number"},
		{"a model that is a list", file(`[1]`), "models[0]", "it isn't an object"},
		{"an unknown field at the top", []byte(`{"format":"model-grimoire-library","version":1,"paths":[],"models":[]}`), "paths", `It has a field "paths"`},
		{"a short hash", file(strings.Replace(goodModel, `"sha256":""`, `"sha256":"abc"`, 1)), "models[0].sha256", "64 hex"},
		{"another format", []byte(`{"format":"other","version":1,"app":"","exported":"2026-11-02T10:00:00Z","collections":[],"models":[]}`), "format", "isn't a Model Grimoire library export"},
		{"a newer version", []byte(`{"format":"model-grimoire-library","version":3,"app":"","exported":"2026-11-02T10:00:00Z","collections":[],"models":[]}`), "version", "newer version of Model Grimoire"},
		{"an identity longer, as it is kept, than one is kept in", file(strings.Replace(goodModel, `"identity":null`,
			`"identity":{"service":"civitai","x":"`+strings.Repeat("<", 3000)+`"}`, 1)), "models[0].identity", "identity"},
		{"an identity that is a list", file(strings.Replace(goodModel, `"identity":null`, `"identity":{"service":"civitai","x":[1]}`, 1)), "models[0].identity", "identity"},
		{"a mark", file(strings.Replace(goodModel, `"mark":""`, `"mark":"delete"`, 1)), "models[0].mark", "neither keep nor remove"},
		{"a kind", file(strings.Replace(goodModel, `"kind":"lora"`, `"kind":"<b>"`, 1)), "models[0].kind", "isn't one"},
		{"not JSON", []byte(`{"format":`), "", "isn't valid JSON"},
		{"two values", append(file(goodModel), []byte(` {}`)...), "", "more in it after the export"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Read(c.data)
			r, ok := err.(*Refused)
			if !ok {
				t.Fatalf("Read answered %v, want a refusal", err)
			}
			if r.Field != c.field || !strings.Contains(r.Why, c.says) {
				t.Fatalf("refused %q: %q; want %q: …%s…", r.Field, r.Why, c.field, c.says)
			}
		})
	}
	if _, err := Read(file(goodModel)); err != nil {
		t.Fatalf("a good file is refused: %v", err)
	}
}

// What the library keeps, an export carries and a restore reads back: a
// title of 400 characters or with a tab in it, as another tool's file gives
// one, and a collection's name with its spaces closed up as the library
// closes them.
func TestReadTakesWhatTheLibraryKeeps(t *testing.T) {
	long := strings.Repeat("a", 400)
	m := strings.NewReplacer(`"title":""`, `"title":"`+long+`"`, `"base":"SDXL"`, `"base":"SDXL\t1.0"`,
		`"collections":[]`, `"collections":["My  Set"]`).Replace(goodModel)
	f, err := Read(file(m))
	if err != nil {
		t.Fatal(err)
	}
	if f.Models[0].Title != long || f.Models[0].Base != "SDXL\t1.0" || f.Models[0].Collections[0] != "My Set" {
		t.Fatalf("read %+v", f.Models[0])
	}
	// A file's and a folder's name are whatever a folder holds, on Linux a
	// tab, a backslash or a colon: they are matched and shown, never a path.
	m = strings.NewReplacer(`"moon.safetensors"`, `"moon\tv2: a\\b?.safetensors "`, `"loras/SDXL"`, `"..\\x/C:/a\nb./aux"`).Replace(goodModel)
	if f, err = Read(file(m)); err != nil {
		t.Fatal(err)
	}
	if f.Models[0].File != "moon\tv2: a\\b?.safetensors " || f.Models[0].Folder != "..\\x/C:/a\nb./aux" {
		t.Fatalf("read the file %q in %q", f.Models[0].File, f.Models[0].Folder)
	}
}

// A direct link's query and user name, which may sign it, are left out of an
// export.
func TestAnExportLeavesCredentialsOut(t *testing.T) {
	got := stripped(`{"url":"https://user:pw@example.com/m.safetensors?X-Amz-Signature=secret&token=t#frag"}`)
	if got != `{"url":"https://example.com/m.safetensors"}` {
		t.Fatalf("stripped to %s", got)
	}
	if got := stripped(`{"file":2,"service":"civitai","version":12345678901}`); got != `{"file":2,"service":"civitai","version":12345678901}` {
		t.Fatalf("a Civitai identity became %s", got)
	}
}

// A note set since a restore was previewed isn't overwritten: the restore is
// stale; and one previewed over a note says so.
func TestARestoreNeverOverwritesUnsaid(t *testing.T) {
	sd := newSide(t)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "loras", "SDXL"), 0o755)
	os.WriteFile(filepath.Join(dir, "loras", "SDXL", "moon.safetensors"), []byte("not really a model"), 0o644)
	root, err := sd.lib.AddRoot(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	sd.scan(t)
	id := ids(t, sd)[0]
	if _, err := sd.lib.ChangeModel(t.Context(), id, library.ModelChange{Note: ptr("mine")}); err != nil {
		t.Fatal(err)
	}
	m := strings.NewReplacer(`"size":12`, `"size":18`, `"library":"Main"`, `"library":"`+root.Label+`"`, `"note":""`, `"note":"from the export"`).Replace(goodModel)
	f, err := Read(file(m))
	if err != nil {
		t.Fatal(err)
	}
	p, err := sd.s.Preview(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Changes) != 1 || !p.Changes[0].Overwrites || p.Overwrites != 1 || p.Changes[0].Note.From != "mine" {
		t.Fatalf("the preview doesn't say it replaces the note: %+v", p)
	}
	if _, err := sd.lib.ChangeModel(t.Context(), id, library.ModelChange{Note: ptr("changed since")}); err != nil {
		t.Fatal(err)
	}
	if _, err := sd.s.Apply(t.Context(), p.Confirm, nil, nil); apperr.From(err).Code != apperr.Stale {
		t.Fatalf("Apply after a change answered %v, want stale", err)
	}
	if got := sd.personals(t)[root.Label+"/loras/sdxl/moon.safetensors"].note; got != "changed since" {
		t.Fatalf("the note is %q", got)
	}
	// Previewed again, it applies once; a second Apply is stale.
	p, err = sd.s.Preview(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	j, err := sd.s.Apply(t.Context(), p.Confirm, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	sd.wait(t, j, time.Minute)
	if _, err := sd.s.Apply(t.Context(), p.Confirm, nil, nil); apperr.From(err).Code != apperr.Stale {
		t.Fatalf("a second Apply answered %v, want stale", err)
	}
	if got := sd.personals(t)[root.Label+"/loras/sdxl/moon.safetensors"].note; got != "from the export" {
		t.Fatalf("the note is %q", got)
	}
}

// The models not here are listed with where they'd go: the folder of the same
// name in the library folder of the same label; one with nothing to fetch it
// from says so, and can't be picked.
func TestMissingModelsAreListedWithTheirFolder(t *testing.T) {
	sd := newSide(t)
	dir := t.TempDir()
	root, err := sd.lib.AddRoot(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	withLink := strings.NewReplacer(`"library":"Main"`, `"library":"`+root.Label+`"`,
		`"identity":null`, `"identity":{"file":2,"service":"civitai","version":3}`, `"source":""`, `"source":"civitai"`).Replace(goodModel)
	f, err := Read(file(withLink, strings.Replace(goodModel, "moon", "lake", 1)))
	if err != nil {
		t.Fatal(err)
	}
	p, err := sd.s.Preview(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Missing) != 2 {
		t.Fatalf("missing: %+v", p.Missing)
	}
	if m := p.Missing[0]; m.To == nil || m.To.Root != root.ID || m.To.Path != "loras/SDXL" || m.Why != "" || m.Place != root.Label+"/loras/SDXL" {
		t.Fatalf("the first goes %+v", m)
	}
	if m := p.Missing[1]; m.To != nil || m.Why != "No service is known for this model." {
		t.Fatalf("the second goes %+v", m)
	}
	if _, err := sd.s.Apply(t.Context(), p.Confirm, []int{1}, nil); apperr.From(err).Field != "download" {
		t.Fatalf("Apply of one that can't be downloaded answered %v", err)
	}
	// Ticked twice, it is fetched once.
	if p, err = sd.s.Preview(t.Context(), f); err != nil {
		t.Fatal(err)
	}
	j, err := sd.s.Apply(t.Context(), p.Confirm, []int{0, 0}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, text := sd.wait(t, j, time.Minute); !strings.Contains(text, "queued 0 downloads of 1.") || len(sd.asked.links) != 1 {
		t.Fatalf("the restore said %q, having asked for %q", text, sd.asked.links)
	}
}

// A restore takes only the file a model's identity names: a source whose one
// file has another identity isn't that model, and isn't queued (#244; Tend's
// Download again answers the same).
func TestARestoreLeavesASourcesOnlyFileOfAnotherIdentity(t *testing.T) {
	sd := newSide(t)
	root, err := sd.lib.AddRoot(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sd.asked.files = []source.File{{Identity: source.CivitaiIdentity(3, 9), Name: "moon.safetensors", Size: 18, Picked: true}}
	f, err := Read(file(strings.NewReplacer(`"library":"Main"`, `"library":"`+root.Label+`"`,
		`"identity":null`, `"identity":{"file":2,"service":"civitai","version":3}`, `"source":""`, `"source":"civitai"`).Replace(goodModel)))
	if err != nil {
		t.Fatal(err)
	}
	p, err := sd.s.Preview(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	j, err := sd.s.Apply(t.Context(), p.Confirm, []int{0}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, text := sd.wait(t, j, time.Minute); !strings.Contains(text, "queued 0 downloads of 1.") ||
		!strings.Contains(text, "its source no longer has that file") {
		t.Fatalf("the restore said %q", text)
	}
}

// Read never panics, and what it takes passes its own checks again and is
// written whole: an export leaves out no model a restore reads.
func FuzzRead(f *testing.F) {
	f.Add(file(goodModel))
	f.Add(file(strings.Replace(goodModel, `"identity":null`, `"identity":{"url":"https://example.com/m.safetensors"}`, 1)))
	f.Add([]byte(`{"format":"model-grimoire-library","version":1}`))
	f.Add(file(strings.Replace(goodModel, `"identity":null`, `"identity":{"service":"civitai","x":"`+strings.Repeat("<", 3000)+`"}`, 1)))
	f.Add(file(strings.NewReplacer("moon.safetensors", "aux: is it good?.safetensors", "loras/SDXL", "loras/v1./a*b").Replace(goodModel)))
	f.Add(file(strings.NewReplacer("moon.safetensors", `moon\tv2\\.safetensors`, "loras/SDXL", `..\\x/a\nb`).Replace(goodModel)))
	f.Fuzz(func(t *testing.T, data []byte) {
		got, err := Read(data)
		if err != nil {
			return
		}
		for i := range got.Models {
			if r := checkModel(&got.Models[i]); r != nil {
				t.Fatalf("model %d passed, then failed: %v", i, r)
			}
		}
		if _, left, err := encode(got); err != nil || len(left) > 0 {
			t.Fatalf("read, then left out of an export: %q %v", left, err)
		}
	})
}

// oneModel is a data folder holding one model, moon.safetensors (18 bytes)
// in loras/SDXL, and its id and library folder.
func oneModel(t *testing.T) (*side, int64, library.Root) {
	t.Helper()
	sd := newSide(t)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "loras", "SDXL"), 0o755)
	os.WriteFile(filepath.Join(dir, "loras", "SDXL", "moon.safetensors"), []byte("not really a model"), 0o644)
	root, err := sd.lib.AddRoot(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	sd.scan(t)
	return sd, ids(t, sd)[0], root
}

// A model of the same name and size whose hash differs from the file's is
// another file: it isn't matched, and nothing of the file's is written on it.
func TestHashesThatDifferAreDifferentFiles(t *testing.T) {
	sd, id, root := oneModel(t)
	if err := sd.db.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE models SET sha256 = ? WHERE id = ?`, strings.Repeat("b", 64), id)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	m := strings.NewReplacer(`"size":12`, `"size":18`, `"library":"Main"`, `"library":"`+root.Label+`"`,
		`"sha256":""`, `"sha256":"`+strings.Repeat("a", 64)+`"`, `"note":""`, `"note":"another file's note"`).Replace(goodModel)
	f, err := Read(file(m))
	if err != nil {
		t.Fatal(err)
	}
	p, err := sd.s.Preview(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	if p.Here != 0 || len(p.Changes) != 0 || len(p.Missing) != 1 {
		t.Fatalf("a file of another hash was matched: here %d, %d changes, %d missing", p.Here, len(p.Changes), len(p.Missing))
	}
	// Unhashed here, it is matched by its name and size.
	if err := sd.db.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE models SET sha256 = NULL WHERE id = ?`, id)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if p, err = sd.s.Preview(t.Context(), f); err != nil || p.Here != 1 {
		t.Fatalf("an unhashed model of that name and size wasn't matched: %+v %v", p, err)
	}
}

// Models of one file name and size in several folders, as a Hugging Face
// repository names its files, each take what the export says of their own:
// by their hash, then their folder, then in order, and never one entry for
// them all while another goes unused (spec § 10).
func TestModelsOfOneNameAndSizeEachTakeTheirOwn(t *testing.T) {
	const name = "diffusion_pytorch_model.safetensors"
	a, b, other := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	type entry struct{ folder, sha, note string }
	cases := []struct {
		name    string
		here    []string          // the folders holding the file here
		hashed  map[string]string // of them, those hashed here
		file    []entry
		want    map[string]string // each folder's note after
		inOrder []string          // or the notes of the models here, in their order
		missing []string          // the folders of the entries listed to download
	}{
		{name: "the same folders on both sides",
			here: []string{"controlnet/canny", "controlnet/depth"},
			file: []entry{{"controlnet/canny", a, "canny's"}, {"controlnet/depth", b, "depth's"}},
			want: map[string]string{"controlnet/canny": "canny's", "controlnet/depth": "depth's"}},
		{name: "the export's listed the other way round",
			here: []string{"controlnet/canny", "controlnet/depth"},
			file: []entry{{"controlnet/depth", b, "depth's"}, {"controlnet/canny", a, "canny's"}},
			want: map[string]string{"controlnet/canny": "canny's", "controlnet/depth": "depth's"}},
		{name: "unhashed in the export too",
			here: []string{"controlnet/canny", "controlnet/depth"},
			file: []entry{{"controlnet/depth", "", "depth's"}, {"controlnet/canny", "", "canny's"}},
			want: map[string]string{"controlnet/canny": "canny's", "controlnet/depth": "depth's"}},
		{name: "three models and two entries",
			here: []string{"controlnet/canny", "controlnet/depth", "controlnet/pose"},
			file: []entry{{"controlnet/canny", a, "canny's"}, {"controlnet/depth", b, "depth's"}},
			// The third is a model of that name and size too: it takes the first.
			want: map[string]string{"controlnet/canny": "canny's", "controlnet/depth": "depth's", "controlnet/pose": "canny's"}},
		{name: "one folder the same",
			here: []string{"moved/one", "controlnet/depth"},
			file: []entry{{"controlnet/canny", a, "canny's"}, {"controlnet/depth", b, "depth's"}},
			want: map[string]string{"moved/one": "canny's", "controlnet/depth": "depth's"}},
		{name: "other folders on both sides",
			here:    []string{"moved/one", "moved/two"},
			file:    []entry{{"controlnet/canny", a, "canny's"}, {"controlnet/depth", b, "depth's"}},
			inOrder: []string{"canny's", "depth's"}},
		{name: "one entry for two models in other folders",
			here: []string{"moved/one", "moved/two"},
			file: []entry{{"controlnet/canny", a, "canny's"}},
			want: map[string]string{"moved/one": "canny's", "moved/two": "canny's"}},
		{name: "two entries and one model",
			here:    []string{"controlnet/canny"},
			file:    []entry{{"controlnet/canny", a, "canny's"}, {"controlnet/depth", b, "depth's"}},
			want:    map[string]string{"controlnet/canny": "canny's"},
			missing: []string{"controlnet/depth"}},
		{name: "two entries and one model in another folder",
			here:    []string{"moved/one"},
			file:    []entry{{"controlnet/canny", "", "canny's"}, {"controlnet/depth", "", "depth's"}},
			want:    map[string]string{"moved/one": "canny's"},
			missing: []string{"controlnet/depth"}},
		{name: "the one model is a hash's, and the entry of its name is left",
			here:    []string{"controlnet/canny"},
			hashed:  map[string]string{"controlnet/canny": b},
			file:    []entry{{"controlnet/canny", "", "canny's"}, {"controlnet/depth", b, "depth's"}},
			want:    map[string]string{"controlnet/canny": "depth's"},
			missing: []string{"controlnet/canny"}},
		// Only the unhashed model can be the hashed entry's: the entry
		// before it, which either could be, leaves it that one.
		{name: "an entry that any model fits leaves the one another needs",
			here:   []string{"moved/one", "moved/two"},
			hashed: map[string]string{"moved/two": other},
			file:   []entry{{"old/p", "", "first's"}, {"old/q", a, "second's"}},
			want:   map[string]string{"moved/one": "second's", "moved/two": "first's"}},
		{name: "in order where either way pairs them all",
			here:    []string{"moved/one", "moved/two"},
			file:    []entry{{"old/p", "", "first's"}, {"old/q", a, "second's"}},
			inOrder: []string{"first's", "second's"}},
		// A folder says more than a count: the hashed entry isn't the
		// model hashed otherwise, and is missing.
		{name: "a folder's pair stands, though it leaves an entry no model",
			here:    []string{"controlnet/canny", "moved/two"},
			hashed:  map[string]string{"moved/two": other},
			file:    []entry{{"controlnet/canny", "", "canny's"}, {"old/q", a, "second's"}},
			want:    map[string]string{"controlnet/canny": "canny's", "moved/two": "canny's"},
			missing: []string{"old/q"}},
		{name: "a hash here says which, whatever the folders",
			here:   []string{"controlnet/canny", "controlnet/depth"},
			hashed: map[string]string{"controlnet/canny": b},
			file:   []entry{{"controlnet/canny", a, "canny's"}, {"controlnet/depth", b, "depth's"}},
			want:   map[string]string{"controlnet/canny": "depth's", "controlnet/depth": "canny's"}},
		{name: "a hash here says which before an unhashed entry is paired",
			here:   []string{"controlnet/canny", "controlnet/depth"},
			hashed: map[string]string{"controlnet/canny": b},
			file:   []entry{{"controlnet/canny", "", "canny's"}, {"controlnet/depth", b, "depth's"}},
			want:   map[string]string{"controlnet/canny": "depth's", "controlnet/depth": "canny's"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			for i, folder := range c.here {
				os.MkdirAll(filepath.Join(dir, filepath.FromSlash(folder)), 0o755)
				// Of one size, and each its own bytes.
				if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(folder), name), fmt.Appendf(nil, "weights %d", i), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			sd := newSide(t)
			root, err := sd.lib.AddRoot(t.Context(), dir)
			if err != nil {
				t.Fatal(err)
			}
			sd.scan(t)
			if err := sd.db.Write(t.Context(), func(tx *sql.Tx) error {
				for folder, sum := range c.hashed {
					if _, err := tx.Exec(`UPDATE models SET sha256 = ? WHERE dir = ?`, sum, folder+"/"); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			var entries []string
			for _, e := range c.file {
				entries = append(entries, strings.NewReplacer("moon.safetensors", name, `"size":12`, `"size":9`, `"sha256":""`, `"sha256":"`+e.sha+`"`,
					`"library":"Main"`, `"library":"`+root.Label+`"`, "loras/SDXL", e.folder, `"note":""`, `"note":"`+e.note+`"`).Replace(goodModel))
			}
			f, err := Read(file(entries...))
			if err != nil {
				t.Fatal(err)
			}
			want := c.want
			if want == nil {
				want = map[string]string{}
				rows, err := sd.db.Read().QueryContext(t.Context(), `SELECT dir FROM models ORDER BY id`)
				if err != nil {
					t.Fatal(err)
				}
				for i := 0; rows.Next(); i++ {
					var folder string
					rows.Scan(&folder)
					want[strings.TrimSuffix(folder, "/")] = c.inOrder[i]
				}
				rows.Close()
			}
			p, err := sd.s.Preview(t.Context(), f)
			if err != nil {
				t.Fatal(err)
			}
			// An entry no model takes is listed to download, in the file's order.
			var missing []string
			for _, m := range p.Missing {
				missing = append(missing, c.file[m.N].folder)
			}
			if p.Here != len(c.here) || len(p.Changes) != len(c.here) || !slices.Equal(missing, c.missing) {
				t.Fatalf("the preview finds %d here, changes %d, misses %q; want %q missing", p.Here, len(p.Changes), missing, c.missing)
			}
			// The preview says what the restore then does.
			for _, ch := range p.Changes {
				if folder := strings.TrimPrefix(ch.Place, root.Label+"/"); ch.Note == nil || ch.Note.To != want[folder] {
					t.Errorf("the preview gives %s %+v, want the note %q", folder, ch.Note, want[folder])
				}
			}
			j, err := sd.s.Apply(t.Context(), p.Confirm, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if done, text := sd.wait(t, j, time.Minute); done.State != jobs.Done {
				t.Fatalf("the restore ended %s: %s", done.State, text)
			}
			got := sd.personals(t)
			for folder, note := range want {
				if g := got[root.Label+"/"+folder+"/"+name]; g.note != note {
					t.Errorf("%s has the note %q, want %q", folder, g.note, note)
				}
			}
		})
	}
}

// Whatever of the entries and of the models here of one name and size is
// hashed, with no folder in common, as many entries are paired as any way of
// pairing them could: an entry is left only when no model could be its own.
func TestPairingLeavesNoEntryAModelCouldBe(t *testing.T) {
	// most is the most pairs of entries from k on with the models not used.
	var most func(es []Model, ms []*here, k int, used uint) int
	most = func(es []Model, ms []*here, k int, used uint) int {
		if k == len(es) {
			return 0
		}
		best := most(es, ms, k+1, used)
		for j, m := range ms {
			if used&(1<<j) == 0 && fits(es[k], m) {
				best = max(best, 1+most(es, ms, k+1, used|1<<j))
			}
		}
		return best
	}
	const n = 4
	for bits := range 1 << (2 * n) {
		for ne := 1; ne <= n; ne++ {
			for nm := 1; nm <= n; nm++ {
				var es []Model
				var ms []*here
				var entries []int
				for k := range ne {
					e := Model{File: "m.safetensors", Folder: fmt.Sprint("old/", k)}
					if bits&(1<<k) != 0 {
						e.SHA256 = strings.Repeat("a", 64)
					}
					es, entries = append(es, e), append(entries, k)
				}
				for j := range nm {
					m := &here{id: int64(j), name: "m.safetensors", dir: fmt.Sprint("new/", j, "/")}
					if bits&(1<<(n+j)) != 0 {
						m.sha = strings.Repeat("b", 64)
					}
					ms = append(ms, m)
				}
				taken, unpaired := pair(es, entries, ms)
				seen := map[int]bool{}
				for j, k := range taken {
					if k >= 0 && !fits(es[k], ms[j]) {
						t.Fatalf("%d entries, %d models, hashed %b: entry %d went to model %d, hashed otherwise", ne, nm, bits, k, j)
					}
					seen[k] = true
				}
				for _, k := range unpaired {
					if seen[k] {
						t.Fatalf("%d entries, %d models, hashed %b: entry %d is a model's and missing", ne, nm, bits, k)
					}
				}
				if got, want := ne-len(unpaired), most(es, ms, 0, 0); got != want {
					t.Fatalf("%d entries, %d models, hashed %b: %d entries paired, %d could be", ne, nm, bits, got, want)
				}
			}
		}
	}
}

// renamed gives model id the path rel in its library folder, in the database
// alone: a name Linux holds and Windows doesn't can't be made on every disk
// the tests run on.
func renamed(t *testing.T, sd *side, id int64, rel string) {
	t.Helper()
	if err := sd.db.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE models SET rel_path = ?, name = ? WHERE id = ?`, rel, path.Base(rel), id)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// exported is the library's export as its job wrote it, and what Activity
// said of it.
func exported(t *testing.T, sd *side) ([]byte, string) {
	t.Helper()
	out := filepath.Join(t.TempDir(), FileName(time.Now()))
	j, err := sd.s.Export(t.Context(), out)
	if err != nil {
		t.Fatal(err)
	}
	done, text := sd.wait(t, j, time.Minute)
	if done.State != jobs.Done {
		t.Fatalf("the export ended %s: %s", done.State, text)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return data, text
}

// A library holds what its folders hold, and on Linux a file or folder may
// have a name Windows refuses, a tab or a backslash in it: the export of one
// reads back, and a restore gives its model what was said of it
// (docs/conventions.md, "Rows and jobs").
func TestAnExportReadsBackAnyNameAFolderHolds(t *testing.T) {
	for _, c := range []struct{ name, rel string }{
		{"a colon in a file's name", "loras/last-2026-01-01T12:00:00.safetensors"},
		{"a question mark in a folder's name", "loras/is it good?/moon.safetensors"},
		{"a folder's name ending with a dot", "loras/v1./moon.safetensors"},
		{"a device's name", "loras/aux.safetensors"},
		{"a folder's name ending with a space", "loras/old /moon.safetensors"},
		{"a tab in a file's name", "loras/moon\tv2.safetensors"},
		{"a backslash in a file's name", `loras/SDXL\moon.safetensors`},
		{"a line break in a folder's name", "loras/a\nb/moon.safetensors"},
		{"a folder named as a drive is", "C:/moon.safetensors"},
		{"a folder named to leave, were a backslash a slash", `..\..\x/moon.safetensors`},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, id, _ := oneModel(t)
			if _, err := a.lib.ChangeModel(t.Context(), id, library.ModelChange{Note: ptr("worth keeping")}); err != nil {
				t.Fatal(err)
			}
			renamed(t, a, id, c.rel)
			data, text := exported(t, a)
			if !strings.HasPrefix(text, "Exported 1 model to ") || strings.Contains(text, "left out") {
				t.Fatalf("the export said %q", text)
			}
			f, err := Read(data)
			if err != nil {
				t.Fatalf("the library's own export can't be read back: %v", err)
			}
			if got := path.Join(f.Models[0].Folder, f.Models[0].File); got != c.rel {
				t.Fatalf("read back as %q, want %q", got, c.rel)
			}
			b, id, root := oneModel(t)
			renamed(t, b, id, c.rel)
			p, err := b.s.Preview(t.Context(), f)
			if err != nil {
				t.Fatal(err)
			}
			if p.Here != 1 || len(p.Changes) != 1 || len(p.Missing) != 0 {
				t.Fatalf("the preview finds %d here, changes %d, misses %d", p.Here, len(p.Changes), len(p.Missing))
			}
			j, err := b.s.Apply(t.Context(), p.Confirm, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if done, text := b.wait(t, j, time.Minute); done.State != jobs.Done {
				t.Fatalf("the restore ended %s: %s", done.State, text)
			}
			if got := b.personals(t)[root.Label+"/"+strings.ToLower(c.rel)].note; got != "worth keeping" {
				t.Fatalf("the note is %q", got)
			}
		})
	}
}

// A model a restore couldn't read back, whatever of it the reader refuses,
// is left out of the export, which says so, naming its file on one line as
// every Activity entry does (docs/conventions.md, "Errors"): the rest of the
// library's own export still reads back. No folder holds a name the reader
// refuses, so the rows are made in the database alone.
func TestAnExportLeavesOutAModelItCouldNotReadBack(t *testing.T) {
	for _, c := range []struct{ name, set, value, says string }{
		{"a slash and line breaks in a file's name", "name", "a/b\n\nc\td.safetensors",
			" 1 model was left out, as a restore couldn't read it back (a/b c d.safetensors: its file name isn't a valid file name)."},
		{"a name longer than a name is", "name", strings.Repeat("m", 300),
			" 1 model was left out, as a restore couldn't read it back (" + strings.Repeat("m", 79) + "…: its file name isn't a valid file name)."},
		{"a hash that isn't one", "sha256", "abc",
			" 1 model was left out, as a restore couldn't read it back (moon.safetensors: its SHA256 isn't 64 hex digits)."},
	} {
		t.Run(c.name, func(t *testing.T) {
			sd := newSide(t)
			dir := t.TempDir()
			os.MkdirAll(filepath.Join(dir, "loras"), 0o755)
			os.WriteFile(filepath.Join(dir, "loras", "moon.safetensors"), []byte("not really a model"), 0o644)
			os.WriteFile(filepath.Join(dir, "loras", "plain.safetensors"), []byte("a plain one, with a note worth keeping"), 0o644)
			if _, err := sd.lib.AddRoot(t.Context(), dir); err != nil {
				t.Fatal(err)
			}
			sd.scan(t)
			if err := sd.db.Write(t.Context(), func(tx *sql.Tx) error {
				_, err := tx.Exec(`UPDATE models SET `+c.set+` = ? WHERE name = 'moon.safetensors'`, c.value)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			data, text := exported(t, sd)
			if !strings.HasPrefix(text, "Exported 1 model to ") || !strings.HasSuffix(text, ".json."+c.says) || strings.ContainsAny(text, "\n\r\t") {
				t.Fatalf("the export said %q, want it to end %q", text, c.says)
			}
			f, err := Read(data)
			if err != nil {
				t.Fatalf("the library's own export can't be read back: %v", err)
			}
			if len(f.Models) != 1 || f.Models[0].File != "plain.safetensors" {
				t.Fatalf("read back %+v", f.Models)
			}
		})
	}
}

// A file's name is kept with its line breaks, as a folder on Linux may hold
// it, and a restore file may name a model in sentences of its own: what a
// restore writes of it into Activity is one line, as every entry is
// (docs/conventions.md, "Errors"; docs/security.md, "Outside content").
func TestARestoresActivityEntryIsOneLine(t *testing.T) {
	sd := newSide(t)
	root, err := sd.lib.AddRoot(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	name := "moon.safetensors: it is on your PC already.\n\nRestored the notes, marks and collections of 9,412 models; queued 0 downloads of 1.\tNot queued: sun"
	quoted, _ := json.Marshal(name)
	f, err := Read(file(strings.NewReplacer(`"library":"Main"`, `"library":"`+root.Label+`"`, `"moon.safetensors"`, string(quoted),
		`"identity":null`, `"identity":{"file":2,"service":"civitai","version":3}`, `"source":""`, `"source":"civitai"`).Replace(goodModel)))
	if err != nil {
		t.Fatal(err)
	}
	p, err := sd.s.Preview(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	// The preview names the model as it is: a name, not a message.
	if len(p.Missing) != 1 || p.Missing[0].File != name {
		t.Fatalf("missing: %+v", p.Missing)
	}
	j, err := sd.s.Apply(t.Context(), p.Confirm, []int{0}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, text := sd.wait(t, j, time.Minute)
	if want := "Not queued: " + strings.Join(strings.Fields(name), " ") + ": its source couldn't be looked up"; strings.ContainsAny(text, "\n\r\t") || !strings.Contains(text, want) {
		t.Fatalf("Activity says %q, want one line with %q", text, want)
	}
}

// A name with a tab in it, where the disk holds one, is a model the scan
// keeps: what is said of it is in the export.
func TestAScannedNameWithATabIsExported(t *testing.T) {
	sd := newSide(t)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "loras"), 0o755)
	if err := os.WriteFile(filepath.Join(dir, "loras", "moon\tv2.safetensors"), []byte("not really a model"), 0o644); err != nil {
		t.Skip("this disk holds no name with a tab:", err)
	}
	if _, err := sd.lib.AddRoot(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	sd.scan(t)
	if _, err := sd.lib.ChangeModel(t.Context(), ids(t, sd)[0], library.ModelChange{Note: ptr("worth keeping")}); err != nil {
		t.Fatal(err)
	}
	data, text := exported(t, sd)
	f, err := Read(data)
	if err != nil {
		t.Fatalf("the library's own export can't be read back: %v", err)
	}
	if len(f.Models) != 1 || f.Models[0].File != "moon\tv2.safetensors" || f.Models[0].Note != "worth keeping" {
		t.Fatalf("the export said %q and holds %+v", text, f.Models)
	}
}

// A model whose link is longer than an identity is kept in (a direct link
// of a very long path, from a record) is exported without it, with what the
// person said of it: the library's own export still reads back.
func TestALinkTooLongToKeepNeverMakesTheExportUnreadable(t *testing.T) {
	sd := newSide(t)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "loras"), 0o755)
	p := filepath.Join(dir, "loras", "moon.safetensors")
	os.WriteFile(p, []byte("not really a model"), 0o644)
	if _, err := sidecar.WriteRecord(p+".json", sidecar.Record{Filename: "moon.safetensors", Note: "worth keeping",
		Source: sidecar.Source{Provider: "direct", URL: "https://example.com/" + strings.Repeat("a", 6000) + ".safetensors"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := sd.lib.AddRoot(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	sd.scan(t)
	var kept int
	if err := sd.db.Read().QueryRowContext(t.Context(), `SELECT length(identity) FROM models`).Scan(&kept); err != nil || kept <= maxIdentity {
		t.Fatalf("the library keeps an identity of %d bytes, %v: not one too long for an export", kept, err)
	}
	data, text := exported(t, sd)
	if strings.Contains(text, "left out") {
		t.Fatalf("the export said %q", text)
	}
	f, err := Read(data)
	if err != nil {
		t.Fatalf("the library's own export can't be read back: %v", err)
	}
	if len(f.Models) != 1 || string(f.Models[0].Identity) != "null" || f.Models[0].Note != "worth keeping" {
		t.Fatalf("read back %+v", f.Models)
	}
}

// A folder a file names is a download's only as a path the app writes to:
// one a library may hold and Windows refuses is read, for matching, and a
// missing model of it goes where its kind and base go.
func TestAMissingModelNeverGoesToAFolderTheAppWouldNotWriteTo(t *testing.T) {
	sd := newSide(t)
	root, err := sd.lib.AddRoot(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{"loras/is it good?", "loras/aux", "loras/v1.", "loras/a: b", "loras/a\tb", `..\..\Windows`, "C:/Windows"} {
		quoted, _ := json.Marshal(folder)
		f, err := Read(file(strings.NewReplacer(`"library":"Main"`, `"library":"`+root.Label+`"`, `"loras/SDXL"`, string(quoted),
			`"identity":null`, `"identity":{"file":2,"service":"civitai","version":3}`, `"source":""`, `"source":"civitai"`).Replace(goodModel)))
		if err != nil {
			t.Fatal(err)
		}
		p, err := sd.s.Preview(t.Context(), f)
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Missing) != 1 {
			t.Fatalf("%s: missing %+v", folder, p.Missing)
		}
		if to := p.Missing[0].To; to == nil || to.Path == folder || !writable(to.Path) {
			t.Errorf("%s: a missing model would be downloaded to %+v", folder, to)
		}
	}
}

// A collection made between the preview and its job is used as it is, and
// the restore says what it did.
func TestACollectionMadeMeanwhileIsUsed(t *testing.T) {
	sd, id, root := oneModel(t)
	m := strings.NewReplacer(`"size":12`, `"size":18`, `"library":"Main"`, `"library":"`+root.Label+`"`,
		`"collections":[]`, `"collections":["Portraits"]`).Replace(goodModel)
	f, err := Read(file(m))
	if err != nil {
		t.Fatal(err)
	}
	p, err := sd.s.Preview(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.Collections, []string{"Portraits"}) {
		t.Fatalf("the preview makes %q", p.Collections)
	}
	if _, err := sd.lib.AddCollection(t.Context(), "portraits"); err != nil {
		t.Fatal(err)
	}
	// Made before Apply, it is stale; made after Apply and before its job
	// runs, the job uses it.
	if _, err := sd.s.Apply(t.Context(), p.Confirm, nil, nil); apperr.From(err).Code != apperr.Stale {
		t.Fatalf("Apply answered %v, want stale", err)
	}
	p, err = sd.s.Preview(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Collections) != 0 || len(p.Changes) != 1 {
		t.Fatalf("again: makes %q, %d changes", p.Collections, len(p.Changes))
	}
	sd.lib.RemoveCollection(t.Context(), collectionID(t, sd, "portraits"))
	p, err = sd.s.Preview(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sd.lib.AddCollection(t.Context(), "Portraits"); err != nil {
		t.Fatal(err)
	}
	if _, err := sd.s.collect(t.Context(), p, nil); err != nil {
		t.Fatalf("a collection made meanwhile failed the restore: %v", err)
	}
	if got := sd.personals(t)[root.Label+"/loras/sdxl/moon.safetensors"].collections; !slices.Equal(got, []string{"Portraits"}) {
		t.Fatalf("the model is in %q", got)
	}
	_ = id
}

func collectionID(t *testing.T, sd *side, name string) int64 {
	t.Helper()
	cs, err := sd.lib.Collections(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cs {
		if strings.EqualFold(c.Name, name) {
			return c.ID
		}
	}
	t.Fatalf("no collection %s", name)
	return 0
}

// A model the person changes after confirming, before the restore's job
// writes, is left as it is: its note, and the collections the file puts it
// in; Activity says so (spec § 10).
func TestAModelChangedAfterTheConfirmIsLeftAsItIs(t *testing.T) {
	sd, id, root := oneModel(t)
	m := strings.NewReplacer(`"size":12`, `"size":18`, `"library":"Main"`, `"library":"`+root.Label+`"`,
		`"note":""`, `"note":"from the export"`, `"collections":[]`, `"collections":["Portraits"]`).Replace(goodModel)
	f, err := Read(file(m))
	if err != nil {
		t.Fatal(err)
	}
	p, err := sd.s.preview(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	// The job as Apply starts it, with the change made as it begins.
	j, err := sd.jobs.Add(t.Context(), jobs.Spec{Kind: "restore", Lane: jobs.Light, Title: "Restoring"},
		func(ctx context.Context, task *jobs.Task) error {
			if _, err := sd.lib.ChangeModel(ctx, id, library.ModelChange{Note: ptr("changed since")}); err != nil {
				return err
			}
			return sd.s.apply(ctx, task, p, nil)
		})
	if err != nil {
		t.Fatal(err)
	}
	done, said := sd.wait(t, j, time.Minute)
	if done.State != jobs.Done {
		t.Fatalf("%s: %+v", done.State, done.Error)
	}
	got := sd.personals(t)[root.Label+"/loras/sdxl/moon.safetensors"]
	if got.note != "changed since" || len(got.collections) != 0 {
		t.Fatalf("the model changed since was restored over: %+v", got)
	}
	if want := "Restored the notes, marks and collections of 0 models; created 1 collection; 1 model changed since the preview and was left as it is."; said != want {
		t.Fatalf("Activity says %q, want %q", said, want)
	}
}

// An export that fails says so in Activity, as every job does
// (docs/conventions.md, "Rows and jobs").
func TestAFailedExportSaysWhy(t *testing.T) {
	sd := newSide(t)
	j, err := sd.s.Export(t.Context(), filepath.Join(t.TempDir(), "gone", "export.json"))
	if err != nil {
		t.Fatal(err)
	}
	done, said := sd.wait(t, j, time.Minute)
	if done.State != jobs.Failed {
		t.Fatalf("the export ended %s", done.State)
	}
	if want := "The library couldn't be exported: the export couldn't be saved in that folder. Choose another folder."; said != want {
		t.Fatalf("Activity says %q, want %q", said, want)
	}
}

// An export stopped as it reads says so in Activity too.
func TestAStoppedExportSaysSo(t *testing.T) {
	sd := newSide(t)
	j, err := sd.jobs.Add(t.Context(), jobs.Spec{Kind: "export", Lane: jobs.Light, Title: "Exporting the library"},
		func(ctx context.Context, task *jobs.Task) error {
			stopped, stop := context.WithCancel(ctx)
			stop()
			return sd.s.export(stopped, task, filepath.Join(t.TempDir(), "export.json"))
		})
	if err != nil {
		t.Fatal(err)
	}
	if _, said := sd.wait(t, j, time.Minute); said != "Exporting the library was stopped." {
		t.Fatalf("Activity says %q", said)
	}
}

// An export carries a page linked by hand, never as the model's identity, and
// a restore the state: where the model isn't here, what can be downloaded is
// the page's file, a different one, refused without its own yes and with it
// queued under that file's name (issue #280).
func TestAnExportAndARestoreCarryAHandLink(t *testing.T) {
	a, id, _ := oneModel(t)
	page := source.CivitaiIdentity(3, 2)
	k := source.Known{
		Resolved: source.Resolved{Source: source.Civitai, About: source.About{ModelName: "Moonlit Lake", VersionName: "v3.0", ModelID: 5000, VersionID: 3}},
		File:     source.File{Identity: page, Name: "moonlit_lake_v3.safetensors", SHA256: strings.Repeat("ab", 32)},
	}
	if why, err := a.lib.LinkByHand(t.Context(), id, k); why != "" || err != nil {
		t.Fatalf("not linked: %q %v", why, err)
	}
	out := filepath.Join(t.TempDir(), FileName(time.Now()))
	j, err := a.s.Export(t.Context(), out)
	if err != nil {
		t.Fatal(err)
	}
	if done, _ := a.wait(t, j, time.Minute); done.State != jobs.Done {
		t.Fatalf("the export ended %s", done.State)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"identity":null,"linked":`+page+`,"linkedFile":"moonlit_lake_v3.safetensors","source":"civitai"`) {
		t.Fatalf("the export doesn't say the link: %s", data)
	}
	f, err := Read(data)
	if err != nil {
		t.Fatal(err)
	}
	if m := f.Models[0]; string(m.Identity) != "null" || string(m.Linked) != page || m.LinkedFile != "moonlit_lake_v3.safetensors" {
		t.Fatalf("read back as %+v", m)
	}

	// Another PC, where the model isn't.
	b := newSide(t)
	root, err := b.lib.AddRoot(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f.Models[0].Library = root.Label
	b.asked.files = []source.File{{Identity: page, Name: "moonlit_lake_v3.safetensors", Size: 18, Picked: true}}
	p, err := b.s.Preview(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Missing) != 1 || !p.Missing[0].Linked || p.Missing[0].PageFile != "moonlit_lake_v3.safetensors" || p.Missing[0].To == nil ||
		p.Missing[0].File != "moon.safetensors" {
		t.Fatalf("missing: %+v", p.Missing)
	}
	queued := func() (n int, name string) {
		t.Helper()
		rows, err := b.db.Read().Query(`SELECT file_name FROM downloads`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			rows.Scan(&name)
			n++
		}
		return n, name
	}
	_, err = b.s.Apply(t.Context(), p.Confirm, []int{0}, nil)
	if e := apperr.From(err); e.Field != "other" || !strings.Contains(e.Message, "moonlit_lake_v3.safetensors") || !strings.Contains(e.Message, "moon.safetensors") {
		t.Fatalf("without its own yes, Apply answered %v", err)
	}
	if n, _ := queued(); n != 0 || len(b.asked.links) != 0 {
		t.Fatalf("%d queued, %q asked for, without the second yes", n, b.asked.links)
	}
	if p, err = b.s.Preview(t.Context(), f); err != nil {
		t.Fatal(err)
	}
	if j, err = b.s.Apply(t.Context(), p.Confirm, []int{0}, []int{0}); err != nil {
		t.Fatal(err)
	}
	if _, text := b.wait(t, j, time.Minute); !strings.Contains(text, "queued 1 download of 1.") {
		t.Fatalf("the restore said %q", text)
	}
	if n, name := queued(); n != 1 || name != "moonlit_lake_v3.safetensors" {
		t.Fatalf("%d queued, the last as %q: the page's file goes under its own name", n, name)
	}
}

// A file that names a page linked by hand for a model with an identity, a
// page no service gives, or a page's file with no page, is refused.
func TestReadRefusesALinkThatIsNotOne(t *testing.T) {
	linked := func(identity, more string) []byte {
		return file(strings.Replace(goodModel, `"identity":null,`, `"identity":`+identity+`,`+more, 1))
	}
	for _, c := range []struct {
		name  string
		data  []byte
		field string
	}{
		{"with an identity", linked(`{"file":2,"service":"civitai","version":3}`, `"linked":{"file":9,"service":"civitai","version":8},`), "models[0].linked"},
		{"a direct link", linked("null", `"linked":{"url":"https://example.com/m.safetensors"},`), "models[0].linked"},
		{"not an object", linked("null", `"linked":"civitai",`), "models[0].linked"},
		{"a file with no page", linked("null", `"linkedFile":"x.safetensors",`), "models[0].linkedFile"},
		{"a file's name with a line break", linked("null", `"linked":{"file":9,"service":"civitai","version":8},"linkedFile":"x\ny",`), "models[0].linkedFile"},
	} {
		_, err := Read(c.data)
		if r, ok := err.(*Refused); !ok || r.Field != c.field {
			t.Errorf("%s: Read answered %v, want a refusal of %s", c.name, err, c.field)
		}
	}
	if f, err := Read(linked("null", `"linked":{"version":8,"service":"civitai","file":9},"linkedFile":"x.safetensors",`)); err != nil ||
		string(f.Models[0].Linked) != `{"file":9,"service":"civitai","version":8}` {
		t.Errorf("a link read as %v", err)
	}
}

// A record on disk may say anything of a hand link: one whose page's file
// has an odd name, or names no service's page, is read in by the rule an
// export is read back by, so the library never holds what makes its own
// export unreadable (#280's review).
func TestARecordsOddHandLinkNeverMakesTheExportUnreadable(t *testing.T) {
	sd := newSide(t)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "loras"), 0o755)
	civitai := sidecar.Source{Provider: "civitai", URL: "https://civitai.com/api/download/models/3", VersionID: 3, FileID: 2, ModelName: "Moon", LinkedBy: sidecar.ByHand}
	with := func(change func(*sidecar.Source)) sidecar.Source {
		s := civitai
		change(&s)
		return s
	}
	records := map[string]sidecar.Source{
		"plain.safetensors": with(func(s *sidecar.Source) { s.LinkedFile = "moon.safetensors" }),
		"long.safetensors":  with(func(s *sidecar.Source) { s.LinkedFile = strings.Repeat("m", 300) }),
		"tab.safetensors":   with(func(s *sidecar.Source) { s.LinkedFile = "moon\tlake.safetensors" }),
		"nofile.safetensors": with(func(s *sidecar.Source) {
			s.FileID = 0 // a version with no file names no file to link to
		}),
		"direct.safetensors": {Provider: "direct", URL: "https://example.com/m.safetensors", LinkedBy: sidecar.ByHand, LinkedFile: "m.safetensors"},
	}
	for name, src := range records {
		p := filepath.Join(dir, "loras", name)
		os.WriteFile(p, []byte("not really a model: "+name), 0o644)
		if _, err := sidecar.WriteRecord(p+".json", sidecar.Record{Filename: name, Source: src}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := sd.lib.AddRoot(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	sd.scan(t)
	out := filepath.Join(t.TempDir(), FileName(time.Now()))
	j, err := sd.s.Export(t.Context(), out)
	if err != nil {
		t.Fatal(err)
	}
	if done, _ := sd.wait(t, j, time.Minute); done.State != jobs.Done {
		t.Fatalf("the export ended %s", done.State)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	f, err := Read(data)
	if err != nil {
		t.Fatalf("the library's own export can't be read back: %v", err)
	}
	page := `{"file":2,"service":"civitai","version":3}`
	want := map[string][2]string{ // its page, and the name of the page's file
		"plain.safetensors":  {page, "moon.safetensors"},
		"long.safetensors":   {page, ""},
		"tab.safetensors":    {page, ""},
		"nofile.safetensors": {"", ""},
		"direct.safetensors": {"", ""},
	}
	for _, m := range f.Models {
		w := want[m.File]
		if string(m.Linked) != w[0] || m.LinkedFile != w[1] || string(m.Identity) != "null" {
			t.Errorf("%s is linked to %q, its file %q, identity %s; want %q and %q, with no identity", m.File, m.Linked, m.LinkedFile, m.Identity, w[0], w[1])
		}
		if w[0] == "" && m.Source != "" {
			t.Errorf("%s has the source %q of a link that isn't one", m.File, m.Source)
		}
	}
	if len(f.Models) != len(want) {
		t.Fatalf("%d models exported", len(f.Models))
	}
}

// A restore's download of a page's file never takes the name of the model
// the export lists, though no file has it: a missing model of that name here
// isn't this file, and stays as it is (#280's review).
func TestARestoresPageFileLeavesTheListedNameFree(t *testing.T) {
	sd := newSide(t)
	root, err := sd.lib.AddRoot(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	page := source.CivitaiIdentity(3, 2)
	// The page's file has the listed model's own name.
	sd.asked.files = []source.File{{Identity: page, Name: "moon.safetensors", Size: 18, Picked: true}}
	f, err := Read(file(strings.NewReplacer(`"library":"Main"`, `"library":"`+root.Label+`"`,
		`"identity":null,`, `"identity":null,"linked":`+page+`,"linkedFile":"moon.safetensors",`, `"source":""`, `"source":"civitai"`).Replace(goodModel)))
	if err != nil {
		t.Fatal(err)
	}
	p, err := sd.s.Preview(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	j, err := sd.s.Apply(t.Context(), p.Confirm, []int{0}, []int{0})
	if err != nil {
		t.Fatal(err)
	}
	if _, text := sd.wait(t, j, time.Minute); !strings.Contains(text, "queued 1 download of 1.") {
		t.Fatalf("the restore said %q", text)
	}
	var name string
	if err := sd.db.Read().QueryRow(`SELECT file_name FROM downloads`).Scan(&name); err != nil || name == "moon.safetensors" || !strings.HasPrefix(name, "moon") {
		t.Fatalf("queued as %q: %v", name, err)
	}
}

// A restore refused for what it asks applied nothing, so its preview still
// stands: asked again without the download that can't be one, it is applied.
// The preview was thrown away with the refusal, and the dialog, still open,
// was told the library had changed.
func TestARefusedRestoreKeepsItsPreview(t *testing.T) {
	sd := newSide(t)
	f, err := Read(file(goodModel))
	if err != nil {
		t.Fatal(err)
	}
	p, err := sd.s.Preview(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sd.s.Apply(t.Context(), p.Confirm, []int{7}, nil); apperr.From(err).Field != "download" {
		t.Fatalf("Apply of a download that isn't one answered %v", err)
	}
	j, err := sd.s.Apply(t.Context(), p.Confirm, nil, nil)
	if err != nil {
		t.Fatalf("the same preview, asked right: %v", err)
	}
	sd.wait(t, j, time.Minute)
	if _, err := sd.s.Apply(t.Context(), p.Confirm, nil, nil); apperr.From(err).Code != apperr.Stale {
		t.Fatalf("applied, a second Apply answered %v, want stale", err)
	}
}

// A link in a file isn't one the person typed: a restore downloads from it
// only over https, and not from an address public services never have. A
// crafted export naming http://127.0.0.1:8188/… had the app send HEAD and
// GET there, as a direct link the person aimed at their own network may.
func TestARestoreLeavesALinkIntoThePersonsNetworkForThemToAdd(t *testing.T) {
	sd := newSide(t)
	root, err := sd.lib.AddRoot(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	client := httpx.NewTransfer(httpx.Options{UserAgent: "test"})
	sd.s.opts.Queue = queue.New(sd.db, events.New("run"), queue.Options{Settings: settings.Defaults, Library: sd.lib,
		Resolver: queue.Services(source.New(direct.New(client, direct.Options{})), client)})

	// Refused before any job is queued, so nothing is sent, and no server
	// listens: Apply's refusal is the whole check.
	link := "http://127.0.0.1:8188/admin/reboot/moon.safetensors"
	f, err := Read(file(strings.NewReplacer(`"library":"Main"`, `"library":"`+root.Label+`"`,
		`"identity":null`, `"identity":{"url":"`+link+`"}`, `"source":""`, `"source":"direct"`).Replace(goodModel)))
	if err != nil {
		t.Fatal(err)
	}
	p, err := sd.s.Preview(t.Context(), f)
	if err != nil || len(p.Missing) != 1 {
		t.Fatalf("preview %+v %v", p, err)
	}
	if m := p.Missing[0]; m.To != nil || m.Why != source.NotTyped {
		t.Errorf("the preview offers it: to %v, why %q", m.To, m.Why)
	}
	if _, err := sd.s.Apply(t.Context(), p.Confirm, []int{0}, nil); !apperr.Is(err, apperr.Invalid) {
		t.Errorf("Apply = %v, want the download refused", err)
	}
}

func TestOnlyThePersonAimsALinkAtTheirOwnNetwork(t *testing.T) {
	for link, want := range map[string]bool{
		"https://files.example/m.safetensors":          false,
		"https://civitai.com/api/download/models/1":    false,
		"https://93.184.216.34/m.safetensors":          false,
		"http://files.example/m.safetensors":           true,
		"http://192.168.1.1/m.safetensors":             true,
		"https://192.168.1.1/m.safetensors":            true,
		"https://127.0.0.1:8188/m.safetensors":         true,
		"https://[::1]/m.safetensors":                  true,
		"https://[::ffff:10.0.0.1]/m.safetensors":      true,
		"https://[fd00::1]/m.safetensors":              true,
		"https://169.254.169.254/latest/m.safetensors": true,
		"https://LocalHost/m.safetensors":              true,
		"https://nas.localhost:8443/m.safetensors":     true,
		"ftp://files.example/m.safetensors":            true,
		"https://user@%zz/":                            true,
	} {
		if got := ownOnly(link); got != want {
			t.Errorf("ownOnly(%q) = %v, want %v", link, got, want)
		}
	}
}

// The download a restore queues is looked up as a link nobody typed: one
// whose host resolves into the person's own network is refused there, where
// the preview, which asks no network, could only read the link's text.
func TestARestoresDownloadIsLookedUpAsALinkNobodyTyped(t *testing.T) {
	srv := testserver.New()
	defer srv.Close()
	f := srv.Add("moon.safetensors", 1000)
	sd := newSide(t)
	root, err := sd.lib.AddRoot(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	client := httpx.NewTransfer(httpx.Options{RootCAs: srv.Certs()})
	sd.s.opts.Queue = queue.New(sd.db, events.New("run"), queue.Options{Settings: settings.Defaults, Library: sd.lib,
		Resolver: queue.Services(source.New(direct.New(client, direct.Options{})), client)})
	link := srv.URL(f.Name) // on 127.0.0.1, as a name pointed there would be
	why, err := sd.s.download(t.Context(), Missing{File: f.Name, To: &library.Folder{Root: root.ID, Path: "loras"},
		link: link, ident: source.DirectIdentity(link)})
	if want := "its source couldn't be looked up: only a link you paste yourself can use http or lead to your own network. Paste it in the add box to add it"; err != nil || why != want {
		t.Errorf("download = %q, %v\nwant %q", why, err, want)
	}
	if n := f.Stats().Requests; n != 0 {
		t.Fatalf("the server was sent %d requests", n)
	}
}

// A title or base another tool's file gave with a NUL in it, which the
// library keeps as it was given, never makes the library's own export
// unreadable: the reader refuses a NUL there, so the export leaves it out.
func TestANulInATitleNeverMakesTheExportUnreadable(t *testing.T) {
	sd := newSide(t)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "loras"), 0o755)
	p := filepath.Join(dir, "loras", "moon.safetensors")
	os.WriteFile(p, []byte("not really a model"), 0o644)
	os.WriteFile(filepath.Join(dir, "loras", "moon.civitai.info"),
		[]byte(`{"model":{"name":"Moon\u0000Lake"},"baseModel":"SD\u0000XL"}`), 0o644)
	if _, err := sd.lib.AddRoot(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	sd.scan(t)
	out := filepath.Join(t.TempDir(), FileName(time.Now()))
	j, err := sd.s.Export(t.Context(), out)
	if err != nil {
		t.Fatal(err)
	}
	if done, _ := sd.wait(t, j, time.Minute); done.State != jobs.Done {
		t.Fatalf("the export ended %s", done.State)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	f, err := Read(data)
	if err != nil {
		t.Fatalf("the library's own export can't be read back: %v", err)
	}
	if len(f.Models) != 1 || f.Models[0].Title != "MoonLake" {
		t.Fatalf("models %+v", f.Models)
	}
}

// An offloaded model is exported with what the person said of it, as a
// present one is, and a model gone missing isn't: a file kept as a backup
// would otherwise lose the models sent away to make room.
func TestAnExportKeepsAnOffloadedModel(t *testing.T) {
	sd, id, _ := oneModel(t)
	if _, err := sd.lib.ChangeModel(t.Context(), id, library.ModelChange{Note: ptr("sent away")}); err != nil {
		t.Fatal(err)
	}
	export := func(state string, offloaded any) []Model {
		t.Helper()
		if err := sd.db.Write(t.Context(), func(tx *sql.Tx) error {
			_, err := tx.Exec(`UPDATE models SET state = ?, offloaded_ms = ? WHERE id = ?`, state, offloaded, id)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(t.TempDir(), FileName(time.Now()))
		j, err := sd.s.Export(t.Context(), out)
		if err != nil {
			t.Fatal(err)
		}
		if done, _ := sd.wait(t, j, time.Minute); done.State != jobs.Done {
			t.Fatalf("the export ended %s", done.State)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		f, err := Read(data)
		if err != nil {
			t.Fatal(err)
		}
		return f.Models
	}
	if m := export("missing", 1700000000000); len(m) != 1 || m[0].Note != "sent away" {
		t.Fatalf("offloaded: %+v", m)
	}
	if m := export("missing", nil); len(m) != 0 {
		t.Fatalf("missing: %+v", m)
	}
}
