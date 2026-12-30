package workflow

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/settings"
)

// outputs is a reader of output folders over l, whose folders can change.
type outputs struct {
	*Outputs
	l       *lib
	mu      sync.Mutex
	folders []string
}

func newOutputs(t *testing.T, l *lib, folders ...string) *outputs {
	o := &outputs{l: l, folders: folders}
	o.Outputs = NewOutputs(l.db, OutputsOptions{Events: l.hub, Library: l.Library, Service: New(l, nil, nil), Jobs: l.jobs, Log: slog.New(slog.DiscardHandler),
		Settings: func() settings.Settings {
			o.mu.Lock()
			defer o.mu.Unlock()
			var s settings.Settings
			s.Pictures.OutputFolders = o.folders
			return s
		}})
	return o
}

// read reads the output folders and waits for the job to end.
func (o *outputs) read(t *testing.T) {
	t.Helper()
	sub := o.l.hub.Subscribe(1000)
	defer sub.Close()
	o.Read(t.Context())
	timeout := time.After(30 * time.Second)
	for {
		select {
		case e := <-sub.C():
			var j jobs.Job
			if e.Type == "job.done" && json.Unmarshal(e.Data, &j) == nil && j.Kind == "outputs" {
				if j.State != jobs.Done {
					t.Fatalf("the read %s: %+v", j.State, j.Error)
				}
				return
			}
		case <-timeout:
			t.Fatal("the read didn't end")
		}
	}
}

// picture writes data at rel in dir, modified at the given day.
func picture(t *testing.T, dir, rel string, data []byte, day int) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 10, day, 12, 0, 0, 0, time.UTC)
	if err := os.Chtimes(p, at, at); err != nil {
		t.Fatal(err)
	}
}

// use is a model's use count and last use, as the library holds them.
func (l *lib) use(t *testing.T, id int64) (int64, int64) {
	t.Helper()
	var n int64
	var last *int64
	if err := l.db.Read().QueryRow(`SELECT used_count, last_used_ms FROM models WHERE id = ?`, id).Scan(&n, &last); err != nil {
		t.Fatal(err)
	}
	if last == nil {
		return n, 0
	}
	return n, *last
}

func day(d int) int64 { return time.Date(2026, 10, d, 12, 0, 0, 0, time.UTC).UnixMilli() }

// Use counts and dates come from ComfyUI's and A1111's pictures alike: a
// prompt, a workflow without its nodes that are off, parameters.
func TestOutputFoldersGiveUseCountsAndDates(t *testing.T) {
	l := newLib(t)
	dir := t.TempDir()
	model(t, dir, "checkpoints/juggernautXL_v9.safetensors", 1)
	model(t, dir, "loras/detail_tweaker_xl.safetensors", 2)
	model(t, dir, "loras/add_detail.safetensors", 3)
	model(t, dir, "vae/sdxl_vae.safetensors", 4)
	root, err := l.AddRoot(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	l.scan(t)
	id := func(rel string) int64 { return l.id(t, root, rel) }
	jugg, tweaker, detail, vae := id("checkpoints/juggernautXL_v9.safetensors"), id("loras/detail_tweaker_xl.safetensors"), id("loras/add_detail.safetensors"), id("vae/sdxl_vae.safetensors")

	out := t.TempDir()
	prompt := `{"1":{"class_type":"CheckpointLoaderSimple","inputs":{"ckpt_name":"juggernautXL_v9.safetensors"}},"2":{"class_type":"VAELoader","inputs":{"vae_name":"sdxl_vae.safetensors"}}}`
	wf := `{"nodes":[{"id":1,"type":"CheckpointLoaderSimple","mode":0,"widgets_values":["juggernautXL_v9.safetensors"]},
		{"id":2,"type":"LoraLoader","mode":4,"widgets_values":["detail_tweaker_xl.safetensors",1,1]}]}`
	params := "a cat <lora:add_detail:1>\nSteps: 20, Model hash: 0123456789, Model: juggernautXL_v9"
	picture(t, out, "ComfyUI_00001_.png", pngWith(t, tEXt("prompt", prompt), tEXt("workflow", wf)), 1)
	picture(t, out, "older/ComfyUI_00002_.png", pngWith(t, tEXt("workflow", wf)), 2)
	picture(t, out, "forge/00003.jpg", jpegWith(t, a1111EXIF(params)), 3)
	picture(t, out, ".cache/hidden.png", pngWith(t, tEXt("prompt", prompt)), 9)
	picture(t, out, "notes.txt", []byte(prompt), 9)
	picture(t, out, "broken.png", []byte("\x89PNG\r\n\x1a\nnot really"), 9)

	o := newOutputs(t, l)
	if o.IsRead() {
		t.Error("read with no output folder")
	}
	o.mu.Lock()
	o.folders = []string{out}
	o.mu.Unlock()
	if o.IsRead() {
		t.Error("read before it was")
	}
	o.read(t)
	if !o.IsRead() {
		t.Error("not read")
	}
	for _, c := range []struct {
		id         int64
		count, day int64
	}{{jugg, 3, 3}, {vae, 1, 1}, {detail, 1, 3}, {tweaker, 0, 0}} {
		n, last := l.use(t, c.id)
		want := int64(0)
		if c.day > 0 {
			want = day(int(c.day))
		}
		if n != c.count || last != want {
			t.Errorf("model %d: used %d, last %d; want %d, %d", c.id, n, last, c.count, want)
		}
	}
	pics, err := o.Pictures(t.Context(), jugg, 0)
	if err != nil || len(pics) != 3 || filepath.Base(pics[0].Path) != "00003.jpg" || filepath.Base(pics[2].Path) != "ComfyUI_00001_.png" {
		t.Fatalf("pictures %+v %v", pics, err)
	}
	f, err := o.Open(t.Context(), jugg, 0, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := o.Open(t.Context(), jugg, 3, "", 0); err == nil {
		t.Error("a fourth picture opened")
	}

	// A model moved here keeps the uses made before its move.
	l.wait(t, func() (jobs.Job, error) {
		return l.Move(t.Context(), library.Selection{IDs: []int64{jugg}}, library.Dest{Folder: &library.Folder{Root: root.ID, Path: "checkpoints/XL"}})
	})
	o.read(t)
	if n, _ := l.use(t, jugg); n != 3 {
		t.Errorf("after its move, used %d", n)
	}
	// A picture gone is dropped; a changed one is read again.
	if err := os.Remove(filepath.Join(out, "forge", "00003.jpg")); err != nil {
		t.Fatal(err)
	}
	picture(t, out, "older/ComfyUI_00002_.png", pngWith(t, tEXt("prompt", `{"1":{"class_type":"VAELoader","inputs":{"vae_name":"sdxl_vae.safetensors"}}}`)), 5)
	o.read(t)
	if n, last := l.use(t, jugg); n != 1 || last != day(1) {
		t.Errorf("juggernaut used %d, last %d", n, last)
	}
	if n, last := l.use(t, vae); n != 2 || last != day(5) {
		t.Errorf("vae used %d, last %d", n, last)
	}
	if n, _ := l.use(t, detail); n != 0 {
		t.Errorf("add_detail used %d", n)
	}

	// A picture outside the output folders isn't opened.
	o.mu.Lock()
	o.folders = []string{t.TempDir()}
	o.mu.Unlock()
	if o.IsRead() {
		t.Error("read for other folders")
	}
	if _, err := o.Open(t.Context(), vae, 0, "", 0); err == nil {
		t.Error("opened a picture outside the output folders")
	}
}

// The review of #103 found these; each failed before its fix.

// lastActivity is the newest Activity entry's text.
func (l *lib) lastActivity(t *testing.T) string {
	t.Helper()
	var text string
	if err := l.db.Read().QueryRow(`SELECT text FROM activity ORDER BY id DESC LIMIT 1`).Scan(&text); err != nil {
		t.Fatal(err)
	}
	return text
}

// activities counts the Activity entries of a kind.
func (l *lib) activities(t *testing.T, kind string) int {
	t.Helper()
	var n int
	if err := l.db.Read().QueryRow(`SELECT count(*) FROM activity WHERE kind = ?`, kind).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func neonLibrary(t *testing.T) (*lib, int64, string) {
	l := newLib(t)
	dir := t.TempDir()
	model(t, dir, "loras/neon.safetensors", 1)
	root, err := l.AddRoot(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	l.scan(t)
	return l, l.id(t, root, "loras/neon.safetensors"), root.ID
}

const neonPrompt = `{"1":{"class_type":"LoraLoader","inputs":{"lora_name":"neon.safetensors"}}}`

// A folder that can't be read (a drive gone) keeps the uses it gave, and
// isn't read: Unused files aren't listed from it.
func TestAnOutputFolderGoneKeepsItsUses(t *testing.T) {
	l, neon, _ := neonLibrary(t)
	out := filepath.Join(t.TempDir(), "out")
	picture(t, out, "a.png", pngWith(t, tEXt("prompt", neonPrompt)), 1)
	picture(t, out, "sub/b.png", pngWith(t, tEXt("prompt", neonPrompt)), 2)
	o := newOutputs(t, l, out)
	o.read(t)
	if n, _ := l.use(t, neon); n != 2 || !o.IsRead() {
		t.Fatalf("used %d, read %v", n, o.IsRead())
	}
	if err := os.Rename(out, out+".away"); err != nil {
		t.Fatal(err)
	}
	o.read(t)
	if n, _ := l.use(t, neon); n != 2 {
		t.Errorf("after the drive went, used %d", n)
	}
	if o.IsRead() {
		t.Error("a folder that can't be read counts as read")
	}
	if text := l.lastActivity(t); !strings.Contains(text, "can't be read now") {
		t.Errorf("activity %q", text)
	}
	if err := os.Rename(out+".away", out); err != nil {
		t.Fatal(err)
	}
	o.read(t)
	if text := l.lastActivity(t); !o.IsRead() || !strings.HasPrefix(text, "Read the output folders: ") || strings.Contains(text, "new or changed") {
		t.Errorf("back, with nothing new: read %v, %q", o.IsRead(), l.lastActivity(t))
	}
}

// An output folder that is a link, or holds one, is read through it.
func TestAnOutputFolderThatIsALinkIsRead(t *testing.T) {
	l, neon, _ := neonLibrary(t)
	real := t.TempDir()
	picture(t, real, "a.png", pngWith(t, tEXt("prompt", neonPrompt)), 1)
	more := t.TempDir()
	picture(t, more, "b.png", pngWith(t, tEXt("prompt", neonPrompt)), 2)
	if err := os.Symlink(more, filepath.Join(real, "linked")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	link := filepath.Join(t.TempDir(), "out")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(real, "loop")); err != nil { // read once, not forever
		t.Fatal(err)
	}
	o := newOutputs(t, l, link)
	o.read(t)
	if n, _ := l.use(t, neon); n != 2 {
		t.Errorf("used %d through the link", n)
	}
}

// A read stopped before it ran leaves the next one free to run.
func TestAStoppedReadDoesntStopTheNext(t *testing.T) {
	l, _, _ := neonLibrary(t)
	o := newOutputs(t, l, t.TempDir())
	hold := make(chan struct{})
	busy, err := l.jobs.Add(t.Context(), jobs.Spec{Kind: "hold", Lane: jobs.Disk, Title: "Holding the disk"}, func(ctx context.Context, _ *jobs.Task) error {
		<-hold
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	o.Read(t.Context())
	o.mu.Lock()
	queued := o.job
	o.mu.Unlock()
	sub := l.hub.Subscribe(1000)
	defer sub.Close()
	if _, err := l.jobs.Stop(t.Context(), queued); err != nil {
		t.Fatal(err)
	}
	close(hold)
	for e := range sub.C() {
		var j jobs.Job
		if e.Type == "job.done" && json.Unmarshal(e.Data, &j) == nil && j.ID == queued {
			break
		}
	}
	_ = busy
	o.read(t) // a new read runs, and ends
}

// Two names alike but for case are one picture, as the table keeps them,
// and an unchanged one isn't read again.
func TestPicturesAreReadOnceWhateverTheirCase(t *testing.T) {
	l, _, _ := neonLibrary(t)
	out := t.TempDir()
	picture(t, out, "a.png", pngWith(t, tEXt("prompt", neonPrompt)), 1)
	picture(t, out, "A.png", pngWith(t, tEXt("prompt", neonPrompt)), 1)
	o := newOutputs(t, l, out)
	o.read(t)
	if text := l.lastActivity(t); !strings.Contains(text, "1 picture, 1 new or changed") {
		t.Errorf("first read: %q", text)
	}
	// Read again, nothing is new: a picture read again would be, and be said.
	o.read(t)
	if n := l.activities(t, "outputs.read"); n != 1 {
		t.Errorf("read again: %d entries, newest %q", n, l.lastActivity(t))
	}
}

// A model renamed here keeps the uses made before: its former name
// finds it.
func TestAModelRenamedHereKeepsItsUses(t *testing.T) {
	l, neon, _ := neonLibrary(t)
	out := t.TempDir()
	picture(t, out, "a.png", pngWith(t, tEXt("prompt", neonPrompt)), 1)
	o := newOutputs(t, l, out)
	o.read(t)
	l.wait(t, func() (jobs.Job, error) { return l.Rename(t.Context(), neon, "neon_v2.safetensors") })
	o.read(t)
	if n, _ := l.use(t, neon); n != 1 {
		t.Errorf("after its rename, used %d", n)
	}
}

// Use counts and dates against a generated set of ComfyUI and A1111
// pictures: prompts, workflows with a node bypassed, parameters in PNG and
// JPEG, and pictures that name nothing.
func TestUseCountsAgainstAGeneratedSet(t *testing.T) {
	l := newLib(t)
	dir := t.TempDir()
	const models = 12
	for i := range models {
		model(t, dir, fmt.Sprintf("loras/l%02d.safetensors", i), byte(i))
	}
	root, err := l.AddRoot(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	l.scan(t)
	out := t.TempDir()
	want := map[int]library.Use{}
	r := rand.New(rand.NewPCG(7, 103))
	for i := range 300 {
		a, b := r.IntN(models), r.IntN(models)
		d := 1 + r.IntN(28)
		var data []byte
		used := []int{a}
		switch i % 5 {
		case 0: // a ComfyUI prompt naming two
			data = pngWith(t, tEXt("prompt", fmt.Sprintf(`{"1":{"class_type":"LoraLoader","inputs":{"lora_name":"l%02d.safetensors"}},"2":{"class_type":"LoraLoader","inputs":{"lora_name":"l%02d.safetensors"}}}`, a, b)))
			used = append(used, b)
		case 1: // a workflow alone, its second LoRA bypassed
			data = pngWith(t, tEXt("workflow", fmt.Sprintf(`{"nodes":[{"id":1,"type":"LoraLoader","mode":0,"widgets_values":["l%02d.safetensors",1,1]},{"id":2,"type":"LoraLoader","mode":4,"widgets_values":["l%02d.safetensors",1,1]}]}`, a, b)))
		case 2: // A1111's PNG
			data = pngWith(t, tEXt("parameters", fmt.Sprintf("a cat <lora:l%02d:1>\nSteps: 20, Model: none", a)))
		case 3: // Forge's JPEG
			data = jpegWith(t, a1111EXIF(fmt.Sprintf("a dog <lora:l%02d:0.5>\nSteps: 20", a)))
		case 4: // a picture that names nothing
			data = pngWith(t)
			used = nil
		}
		name := fmt.Sprintf("%03d.png", i)
		if i%5 == 3 {
			name = fmt.Sprintf("%03d.jpg", i)
		}
		picture(t, out, name, data, d)
		seen := map[int]bool{}
		for _, m := range used {
			if seen[m] {
				continue
			}
			seen[m] = true
			u := want[m]
			u.Count++
			u.Last = max(u.Last, day(d))
			want[m] = u
		}
	}
	o := newOutputs(t, l, out)
	o.read(t)
	for i := range models {
		n, last := l.use(t, l.id(t, root, fmt.Sprintf("loras/l%02d.safetensors", i)))
		if n != want[i].Count || last != want[i].Last {
			t.Errorf("l%02d: used %d, last %d; want %d, %d", i, n, last, want[i].Count, want[i].Last)
		}
	}
}

// The milestone's review found these; each failed before its fix.

// A folder whose listing fails, its root or one inside, isn't read: the
// output folders don't count as read.
func TestAFolderThatCantBeListedIsntRead(t *testing.T) {
	for _, which := range []string{"", "sub"} {
		t.Run("folder "+which, func(t *testing.T) {
			l, neon, _ := neonLibrary(t)
			out := t.TempDir()
			picture(t, out, "sub/a.png", pngWith(t, tEXt("prompt", neonPrompt)), 1)
			o := newOutputs(t, l, out)
			o.read(t)
			if n, _ := l.use(t, neon); n != 1 || !o.IsRead() {
				t.Fatalf("used %d, read %v", n, o.IsRead())
			}
			denied := filepath.Join(out, which)
			o.readDir = func(dir string) ([]fs.DirEntry, error) {
				if dir == denied {
					return nil, fs.ErrPermission
				}
				return os.ReadDir(dir)
			}
			o.read(t)
			if n, _ := l.use(t, neon); n != 1 || o.IsRead() {
				t.Errorf("no access: used %d, read %v", n, o.IsRead())
			}
		})
	}
}

// A read writes only the uses that changed, and none when nothing did (#133:
// every read deleted and wrote again all of output_uses in one write).
func TestAReadWritesOnlyTheUsesThatChanged(t *testing.T) {
	l, neon, _ := neonLibrary(t)
	out := t.TempDir()
	for i := range 30 {
		picture(t, out, fmt.Sprintf("p%02d.png", i), pngWith(t, tEXt("prompt", neonPrompt)), 1+i%20)
	}
	if err := l.db.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`CREATE TABLE uses_written (n INTEGER) STRICT;
			CREATE TRIGGER uses_inserted AFTER INSERT ON output_uses BEGIN INSERT INTO uses_written VALUES (1); END;
			CREATE TRIGGER uses_updated AFTER UPDATE ON output_uses BEGIN INSERT INTO uses_written VALUES (1); END;
			CREATE TRIGGER uses_deleted AFTER DELETE ON output_uses BEGIN INSERT INTO uses_written VALUES (1); END;`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	written := func() int {
		var n int
		if err := l.db.Read().QueryRow(`SELECT count(*) FROM uses_written`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	o := newOutputs(t, l, out)
	o.read(t)
	if n, last := l.use(t, neon); n != 30 || last != day(20) || written() != 30 {
		t.Fatalf("first read: used %d, last %d, %d rows written", n, last, written())
	}
	o.read(t)
	if got := written(); got != 30 {
		t.Errorf("a read with nothing changed wrote %d rows", got-30)
	}
	// A new reader (the app started again) compares with the table.
	o = newOutputs(t, l, out)
	o.read(t)
	if got := written(); got != 30 {
		t.Errorf("a first read with nothing changed wrote %d rows", got-30)
	}
	picture(t, out, "p00.png", pngWith(t, tEXt("prompt", neonPrompt)), 25)
	o.read(t)
	if n, last := l.use(t, neon); n != 30 || last != day(25) || written() != 31 {
		t.Errorf("one picture changed: used %d, last %d, %d rows written", n, last, written()-30)
	}
}

// Uses the table lost to a model's delete are written again when the model
// comes back with the same id, as SQLite gives a deleted newest model's id
// to the next one added: a read that finds the same uses as the last isn't
// enough to skip the write.
func TestAModelDeletedAndBackGetsItsUsesAgain(t *testing.T) {
	l, neon, _ := neonLibrary(t)
	out := t.TempDir()
	picture(t, out, "a.png", pngWith(t, tEXt("prompt", neonPrompt)), 1)
	o := newOutputs(t, l, out)
	o.read(t)
	// Deleted as the Delete job does: its uses go with it.
	if err := l.db.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM models WHERE id = ?`, neon)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	l.scan(t) // the file put back
	var back int64
	if err := l.db.Read().QueryRow(`SELECT id FROM models`).Scan(&back); err != nil || back != neon {
		t.Fatalf("back as %d (was %d): %v", back, neon, err)
	}
	o.read(t)
	pics, err := o.Pictures(t.Context(), neon, 0)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := l.use(t, neon); n != 1 || len(pics) != 1 {
		t.Errorf("back: used %d, %d pictures", n, len(pics))
	}
}

// With no output folders set a read scans nothing, and Activity isn't told
// so after every scan; with one, it says what the read found.
func TestAReadWithNoOutputFoldersWritesNoEntry(t *testing.T) {
	l := newLib(t)
	o := newOutputs(t, l)
	o.read(t)
	entries := func() int {
		list, err := l.jobs.Activity(t.Context(), 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, e := range list {
			if e.Kind == "outputs.read" {
				n++
			}
		}
		return n
	}
	if n := entries(); n != 0 {
		t.Fatalf("%d entries with no output folders set", n)
	}
	out := t.TempDir()
	picture(t, out, "ComfyUI_00001_.png", pngWith(t, tEXt("workflow", `{"nodes":[]}`)), 1)
	o.mu.Lock()
	o.folders = []string{out}
	o.mu.Unlock()
	o.read(t)
	if n := entries(); n != 1 {
		t.Fatalf("%d entries once a folder is set", n)
	}
	// The last folder taken away: the pictures read there are dropped, which
	// is said, once; a read after that has nothing to do and says nothing.
	o.mu.Lock()
	o.folders = nil
	o.mu.Unlock()
	o.read(t)
	if n := entries(); n != 2 {
		t.Fatalf("%d entries once the folder is gone", n)
	}
	// It says what was dropped, not that a scan found nothing.
	list, err := l.jobs.Activity(t.Context(), 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if want := "No output folders are set, so the 1 picture read before is dropped, and the use counts from them."; list[0].Text != want {
		t.Errorf("entry %q, want %q", list[0].Text, want)
	}
	o.read(t)
	if n := entries(); n != 2 {
		t.Fatalf("%d entries with nothing to drop", n)
	}
}

// The first start: the pictures are read before the library folder is
// scanned, so they match no model; the read after the scan matches them.
// That is one entry, the read that found the pictures: the second's only
// news is the use counts, which the models show.
func TestAReadThatOnlyMatchesAgainSaysNothing(t *testing.T) {
	l := newLib(t)
	out := filepath.Join(t.TempDir(), "out")
	picture(t, out, "a.png", pngWith(t, tEXt("prompt", neonPrompt)), 1)
	o := newOutputs(t, l, out)
	o.read(t)
	dir := t.TempDir()
	model(t, dir, "loras/neon.safetensors", 1)
	root, err := l.AddRoot(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	l.scan(t)
	o.read(t)
	if n, _ := l.use(t, l.id(t, root, "loras/neon.safetensors")); n != 1 {
		t.Fatalf("used %d after the scan", n)
	}
	if n, text := l.activities(t, "outputs.read"), l.lastActivity(t); n != 1 || text != "Read the output folders: 1 picture, 1 new or changed." {
		t.Errorf("%d entries, newest %q", n, text)
	}
}

// A read runs after every scan, and a scan each time the window gets focus:
// one that finds no picture new, changed or gone says nothing in Activity,
// though a model that came is named by a picture read before. A folder that
// can't be read is said, once.
func TestAReadWithNothingNewSaysNothing(t *testing.T) {
	l := newLib(t)
	dir := t.TempDir()
	model(t, dir, "loras/neon.safetensors", 1)
	if _, err := l.AddRoot(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	l.scan(t)
	out := filepath.Join(t.TempDir(), "out")
	two := `{"1":{"class_type":"LoraLoader","inputs":{"lora_name":"neon.safetensors"}},"2":{"class_type":"LoraLoader","inputs":{"lora_name":"glow.safetensors"}}}`
	picture(t, out, "a.png", pngWith(t, tEXt("prompt", two)), 1)
	o := newOutputs(t, l, out)
	o.read(t)
	o.read(t)
	l.scan(t)
	o.read(t)
	if n := l.activities(t, "outputs.read"); n != 1 {
		t.Fatalf("%d entries for one read with something new and two without, newest %q", n, l.lastActivity(t))
	}
	model(t, dir, "loras/glow.safetensors", 2)
	l.scan(t)
	o.read(t)
	if n, text := l.activities(t, "outputs.read"), l.lastActivity(t); n != 1 {
		t.Fatalf("a model named before came: %d entries, newest %q", n, text)
	}
	o.mu.Lock()
	o.folders = []string{out, filepath.Join(t.TempDir(), "gone")}
	o.mu.Unlock()
	o.read(t)
	o.read(t)
	if n, text := l.activities(t, "outputs.read"), l.lastActivity(t); n != 2 || !strings.Contains(text, "can't be read now") {
		t.Fatalf("a folder that can't be read: %d entries, newest %q", n, text)
	}
}

// A read's sentence leaves out what is none, so it reads as words rather
// than counters.
func TestReadWordsLeaveOutNone(t *testing.T) {
	for _, c := range []struct {
		found, changed, used int
		want                 string
	}{
		{7, 0, 8, "7 pictures, 8 models used"},
		{7, 7, 0, "7 pictures, 7 new or changed"},
		{1, 1, 1, "1 picture, 1 new or changed, 1 model used"},
		{1200, 0, 0, "1,200 pictures"},
		{0, 0, 0, "no pictures"},
		{0, 0, 1, "no pictures, 1 model used"},
	} {
		if got := readWords(c.found, c.changed, c.used); got != c.want {
			t.Errorf("readWords(%d, %d, %d) = %q, want %q", c.found, c.changed, c.used, got, c.want)
		}
	}
}

// The picture the person chose to show a model by stays listed after the
// newest, however many come after it, and opens there; one of another
// model's isn't listed for it.
func TestAKeptPictureStaysListedPastTheNewest(t *testing.T) {
	l := newLib(t)
	dir := t.TempDir()
	model(t, dir, "checkpoints/juggernautXL_v9.safetensors", 1)
	model(t, dir, "vae/sdxl_vae.safetensors", 2)
	root, err := l.AddRoot(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	l.scan(t)
	jugg, vae := l.id(t, root, "checkpoints/juggernautXL_v9.safetensors"), l.id(t, root, "vae/sdxl_vae.safetensors")
	out := t.TempDir()
	prompt := `{"1":{"class_type":"CheckpointLoaderSimple","inputs":{"ckpt_name":"juggernautXL_v9.safetensors"}}}`
	for i := range Newest + 1 {
		picture(t, out, fmt.Sprintf("ComfyUI_%05d_.png", i+1), pngWith(t, tEXt("prompt", prompt)), i+1)
	}
	picture(t, out, "vae.png", pngWith(t, tEXt("prompt", `{"1":{"class_type":"VAELoader","inputs":{"vae_name":"sdxl_vae.safetensors"}}}`)), 1)
	o := newOutputs(t, l, out)
	o.read(t)

	all, err := o.Pictures(t.Context(), jugg, 0)
	if err != nil || len(all) != Newest || filepath.Base(all[Newest-1].Path) != "ComfyUI_00002_.png" {
		t.Fatalf("the newest: %d, %v", len(all), err)
	}
	var oldest int64
	o.l.db.Read().QueryRow(`SELECT id FROM outputs WHERE path LIKE '%ComfyUI_00001_.png'`).Scan(&oldest)
	kept, err := o.Pictures(t.Context(), jugg, oldest)
	if err != nil || len(kept) != Newest+1 || kept[Newest].ID != oldest {
		t.Fatalf("kept: %d, %v", len(kept), err)
	}
	f, err := o.Open(t.Context(), jugg, Newest, kept[Newest].Key(), oldest)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if again, _ := o.Pictures(t.Context(), jugg, all[0].ID); len(again) != Newest {
		t.Errorf("one among the newest listed twice: %d", len(again))
	}
	theirs, _ := o.Pictures(t.Context(), vae, 0)
	if other, _ := o.Pictures(t.Context(), jugg, theirs[0].ID); len(other) != Newest {
		t.Errorf("another model's picture listed: %d", len(other))
	}
}
