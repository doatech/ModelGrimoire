package library

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/jobs"
)

func TestTheWalkTakesModelFilesByExtension(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	for _, rel := range []string{"a.safetensors", "b.sft", "c.ckpt", "d.pt", "e.pth", "f.gguf", "g.onnx", "UPPER.SAFETENSORS"} {
		f.file(t, "models/"+rel, loraBytes(1, 64))
	}
	f.sparse(t, "models/big.bin", 1<<20)
	f.sparse(t, "models/small.bin", 1<<20-1) // a tokenizer or config, not a model
	for _, rel := range []string{"config.json", "notes.txt", "model.yaml", "a.safetensors.json", "x.part", "x.safetensors.part"} {
		f.file(t, "models/"+rel, []byte("{}"))
	}
	f.scan(t)
	want := []string{"a.safetensors", "b.sft", "big.bin", "c.ckpt", "d.pt", "e.pth", "f.gguf", "g.onnx", "UPPER.SAFETENSORS"}
	if got := f.rels(t); !slices.Equal(got, want) {
		t.Fatalf("models %q\nwant   %q", got, want)
	}
}

func TestTheWalkSkipsHiddenOthersAndDeepFolders(t *testing.T) {
	f := newFixture(t)
	r := f.add(t, "models")
	deep := strings.Repeat("d/", 16)                  // 16 folders down: walked
	deeper := strings.Repeat("d/", 16) + "seventeen/" // past the limit
	for _, rel := range []string{"loras/a.safetensors", ".cache/b.safetensors", "__pycache__/c.safetensors",
		"x/node_modules/d.safetensors", "loras/old/e.safetensors", deep + "f.safetensors", deeper + "g.safetensors"} {
		f.file(t, "models/"+rel, loraBytes(2, 64))
	}
	if _, err := f.l.SetHiddenFolders(t.Context(), []Folder{{Root: r.ID, Path: "LORAS/old"}}); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	want := []string{deep + "f.safetensors", "loras/a.safetensors"}
	if got := f.rels(t); !slices.Equal(got, want) {
		t.Fatalf("models %q\nwant   %q", got, want)
	}
}

// A library folder may be a drive's root, or hold a folder a drive is mounted
// at: what Windows keeps there for itself (the files sent to the Recycle Bin,
// under names of its own) is no model of the library's.
func TestTheWalkSkipsWindowsOwnFolders(t *testing.T) {
	f := newFixture(t)
	f.add(t, "D")
	bin := "$RECYCLE.BIN/S-1-5-21-1111111111-222222222-333333333-1001/"
	for _, rel := range []string{"loras/a.safetensors", bin + "$RAB001.safetensors", bin + "$IAB001.safetensors",
		"$Recycle.Bin/b.safetensors", "System Volume Information/c.safetensors", "system volume information/d.safetensors",
		"mounted/$RECYCLE.BIN/e.safetensors", "mounted/System Volume Information/f.safetensors", "mounted/g.safetensors"} {
		f.file(t, "D/"+rel, loraBytes(2, 64))
	}
	f.scan(t)
	want := []string{"loras/a.safetensors", "mounted/g.safetensors"}
	if got := f.rels(t); !slices.Equal(got, want) {
		t.Fatalf("models %q\nwant   %q", got, want)
	}
}

// changes counts the events that say models changed or went.
func changes(ev []events.Event) int {
	n := 0
	for _, e := range ev {
		if e.Type == "models.changed" || e.Type == "models.removed" {
			n++
		}
	}
	return n
}

// The table holds one row for two paths that differ only in the case of the
// letters A to Z, and a disk may hold both files: one is the model, the same
// one at every scan, and the other is left out whole and logged.
func TestTwoFilesWhosePathsDifferOnlyInCaseAreOneModel(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	var logged bytes.Buffer
	f.l.log = slog.New(slog.NewTextHandler(&logged, nil))
	f.file(t, "models/loras/Detail.safetensors", loraBytes(1, 64))
	lower := f.file(t, "models/loras/detail.safetensors", loraBytes(2, 128))
	if _, err := os.Stat(filepath.Join(f.dir, "models", "loras", "DETAIL.safetensors")); err == nil {
		t.Skip("this disk keeps one of two names that differ only in case")
	}
	// Two folders too.
	f.file(t, "models/SDXL/a.safetensors", loraBytes(3, 64))
	f.file(t, "models/sdxl/a.safetensors", loraBytes(4, 128))
	for n := range 3 {
		logged.Reset()
		ev := f.scan(t)
		if got, want := f.rels(t), []string{"loras/Detail.safetensors", "SDXL/a.safetensors"}; !slices.Equal(got, want) {
			t.Fatalf("scan %d: models %q, want %q", n, got, want)
		}
		if m := f.byRel(t, "loras/Detail.safetensors"); m.Size != int64(len(loraBytes(1, 64))) {
			t.Fatalf("scan %d: the row holds the other file's size: %+v", n, m)
		}
		if n > 0 && changes(ev) > 0 {
			t.Fatalf("scan %d changed rows with nothing changed on disk: %v", n, ev)
		}
		if got := strings.Count(logged.String(), "left out files"); got != 1 ||
			!strings.Contains(logged.String(), "loras/detail.safetensors") || !strings.Contains(logged.String(), "sdxl/a.safetensors") {
			t.Fatalf("scan %d: the files left out are logged %d times: %s", n, got, &logged)
		}
	}

	// A row stays its own file's when another, first by its name, turns up.
	if err := os.Remove(filepath.Join(f.dir, "models", "loras", "Detail.safetensors")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(lower); err != nil {
		t.Fatal(err)
	}
	f.file(t, "models/loras/moon.safetensors", loraBytes(5, 128))
	f.scan(t)
	was := f.byRel(t, "loras/moon.safetensors")
	f.file(t, "models/loras/MOON.safetensors", loraBytes(6, 64))
	for n := range 2 {
		ev := f.scan(t)
		if m := f.byRel(t, "loras/moon.safetensors"); m.ID != was.ID || m.Size != was.Size || m.FP != was.FP {
			t.Fatalf("scan %d: a file named in another case took the row: %+v, was %+v", n, m, was)
		}
		if changes(ev) > 0 {
			t.Fatalf("scan %d changed rows for a file it leaves out: %v", n, ev)
		}
	}
}

// Names the table keeps apart are two models: only the letters A to Z are
// compared without their case, and a name that isn't UTF-8 is kept byte for
// byte.
func TestNamesTheTableKeepsApartAreTwoModels(t *testing.T) {
	for _, tc := range []struct{ name, a, b string }{
		{"a letter outside A to Z", "İ.safetensors", "i.safetensors"},
		{"an accented capital", "Élan.safetensors", "élan.safetensors"},
		{"not UTF-8", "bad\xffname.safetensors", "bad\xfename.safetensors"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.add(t, "models")
			dir := f.folder(t, "models/loras")
			for i, name := range []string{tc.a, tc.b} {
				if err := os.WriteFile(filepath.Join(dir, name), loraBytes(byte(i+1), 64*(i+1)), 0o644); err != nil {
					t.Skipf("this disk can't hold the name: %v", err)
				}
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
				t.Skipf("this disk keeps one of the two names: %v, %v", entries, err)
			}
			for n := range 3 {
				ev := f.scan(t)
				rows := f.rows(t)
				if len(rows) != 2 || rows[0].State != "present" || rows[1].State != "present" || rows[0].Size == rows[1].Size {
					t.Fatalf("scan %d: models %+v", n, rows)
				}
				f.byRel(t, "loras/"+tc.a)
				f.byRel(t, "loras/"+tc.b)
				if n > 0 && changes(ev) > 0 {
					t.Fatalf("scan %d changed rows with nothing changed on disk: %v", n, ev)
				}
			}
		})
	}
}

// fold compares two paths as the table's rel_path does, whatever they hold.
func TestFoldComparesAsTheTableDoes(t *testing.T) {
	f := newFixture(t)
	paths := []string{"loras/Detail.safetensors", "LORAS/DETAIL.SAFETENSORS", "loras/detail.safetensors", "loras/detail.safetensor",
		"İ.safetensors", "i.safetensors", "I.safetensors", "ı.safetensors", "Élan.pt", "élan.pt", "ÉLAN.pt", "K.pt", "\u212a.pt",
		"bad\xffname.pt", "bad\xfename.pt", "BAD\xffNAME.pt", "ſ.pt", "s.pt", ""}
	for _, a := range paths {
		for _, b := range paths {
			var same bool
			if err := f.db.Read().QueryRow(`SELECT ?1 = ?2 COLLATE NOCASE`, a, b).Scan(&same); err != nil {
				t.Fatal(err)
			}
			if got := fold(a) == fold(b); got != same {
				t.Errorf("fold says %q and %q are the same: %v; the table says %v", a, b, got, same)
			}
		}
	}
}

func TestALinkLoopIsEnteredOnce(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/loras/a.safetensors", loraBytes(3, 64))
	f.file(t, "elsewhere/b.safetensors", loraBytes(4, 64))
	for _, l := range [][2]string{
		{"models/loras/again", "models/loras"}, // a loop
		{"models/up", "models"},                // the root through a link
		{"models/more", "elsewhere"},           // the person's models on another drive
		{"models/loras/more-too", "elsewhere"}, // the same folder twice
	} {
		if err := os.Symlink(filepath.Join(f.dir, l[1]), filepath.Join(f.dir, l[0])); err != nil {
			t.Skipf("can't make a link here: %v", err)
		}
	}
	f.scan(t)
	got := f.rels(t)
	if len(got) != 2 || got[0] != "loras/a.safetensors" || !strings.HasSuffix(got[1], "/b.safetensors") {
		t.Fatalf("models %q: each once", got)
	}
}

func TestAShardedSetIsOneModel(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	var want int64
	for i, n := range []int{100, 200, 300} {
		b := loraBytes(byte(i), n)
		want += int64(len(b))
		f.file(t, fmt.Sprintf("models/diffusion_models/wan-%05d-of-00003.safetensors", i+1), b)
	}
	f.file(t, "models/diffusion_models/other-00001-of-00002.safetensors", loraBytes(9, 64)) // its second part missing
	f.scan(t)
	if rows := f.rows(t); len(rows) != 2 {
		t.Fatalf("models %q", f.rels(t))
	}
	set := f.byRel(t, "diffusion_models/wan-00001-of-00003.safetensors")
	if set.Shards != 3 || set.Size != want {
		t.Fatalf("the set: %d shards, %d bytes; want 3 and %d", set.Shards, set.Size, want)
	}
}

func TestANewFileIsClassifiedAndFingerprinted(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/loras/Moonlit_Lake-v3.safetensors", loraBytes(5, 64))
	ev := f.scan(t)
	m := f.byRel(t, "loras/Moonlit_Lake-v3.safetensors")
	if m.Kind != "lora" || m.From != "header" || m.Base != "SDXL" || m.Format != "safetensors" || m.Prec != "fp16" || m.Dim != 16 ||
		len(m.FP) != 64 || len(m.AutoV1) != 8 || m.Key == "" || m.State != "present" || m.Search != "moonlit lake v3 safetensors" {
		t.Fatalf("model %+v", m)
	}
	var header string
	f.db.Read().QueryRow(`SELECT header FROM model_details WHERE model_id = ?`, m.ID).Scan(&header)
	if !strings.Contains(header, `"ss_network_module":"networks.lora"`) || !strings.Contains(header, `"kind":"lora"`) {
		t.Fatalf("details %s", header)
	}
	if !slices.ContainsFunc(ev, func(e events.Event) bool {
		return e.Type == "models.changed" && string(e.Data) == fmt.Sprintf(`{"ids":[%d]}`, m.ID)
	}) || !slices.ContainsFunc(ev, func(e events.Event) bool { return e.Type == "library.changed" }) {
		t.Fatalf("events %v", ev)
	}
	// Nothing changed: nothing is written, nothing announced.
	if ev := f.scan(t); slices.ContainsFunc(ev, func(e events.Event) bool {
		return strings.HasPrefix(e.Type, "models.") || e.Type == "library.changed"
	}) {
		t.Fatalf("a scan with nothing new sent %v", ev)
	}
}

func TestAHeadersThumbnailIsKeptInTheCache(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	png := "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
	j := `{"__metadata__":{"modelspec.architecture":"stable-diffusion-xl-v1-base/lora","modelspec.thumbnail":"data:image/png;base64,` + png +
		`"},"lora_unet_a.lora_down.weight":{"dtype":"F16","shape":[2],"data_offsets":[0,4]}}`
	f.file(t, "models/loras/thumb.safetensors", append(append(binary.LittleEndian.AppendUint64(nil, uint64(len(j))), j...), 1, 2, 3, 4))
	f.scan(t)
	m := f.byRel(t, "loras/thumb.safetensors")
	if _, err := os.Stat(filepath.Join(f.cache, "thumbnails", m.FP+".png")); err != nil {
		t.Fatal(err)
	}
	var header string
	f.db.Read().QueryRow(`SELECT header FROM model_details WHERE model_id = ?`, m.ID).Scan(&header)
	if strings.Contains(header, png[:20]) {
		t.Fatal("the thumbnail is in the database")
	}
}

func TestAModelMovedOutsideTheAppKeepsItsRow(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	other := f.add(t, "other")
	a := f.file(t, "models/loras/a.safetensors", loraBytes(6, 64))
	f.scan(t)
	was := f.byRel(t, "loras/a.safetensors")
	f.exec(t, `UPDATE models SET note = 'mine', sha256 = 'abc', sha256_mtime_ms = mtime_ms WHERE id = ?`, was.ID)

	// Moved and renamed: the file key follows it.
	os.MkdirAll(filepath.Join(f.dir, "models", "loras", "SDXL"), 0o755)
	if err := os.Rename(a, filepath.Join(f.dir, "models", "loras", "SDXL", "b.safetensors")); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	now := f.byRel(t, "loras/SDXL/b.safetensors")
	if now.ID != was.ID || now.Note != "mine" || now.SHA256 != "abc" || len(f.rows(t)) != 1 {
		t.Fatalf("moved: %+v, was %+v; models %q", now, was, f.rels(t))
	}
	// Into another library folder too.
	if err := os.Rename(filepath.Join(f.dir, "models", "loras", "SDXL", "b.safetensors"), filepath.Join(f.dir, "other", "b.safetensors")); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	if now := f.byRel(t, "b.safetensors"); now.ID != was.ID || now.Root != other.ID {
		t.Fatalf("moved to another root: %+v", now)
	}
}

func TestACopyTakesAMissingModelsPlaceByNameAndFingerprint(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	data := loraBytes(7, 64)
	a := f.file(t, "models/loras/a.safetensors", data)
	f.scan(t)
	was := f.byRel(t, "loras/a.safetensors")
	f.exec(t, `UPDATE models SET note = 'mine' WHERE id = ?`, was.ID)
	os.Remove(a)
	f.scan(t)
	if m := f.byRel(t, "loras/a.safetensors"); m.State != "missing" {
		t.Fatalf("removed: %+v", m)
	}
	// The same bytes under the same name come back elsewhere: another file
	// (another key), but the same model.
	f.file(t, "models/loras/SDXL/a.safetensors", data)
	f.scan(t)
	if m := f.byRel(t, "loras/SDXL/a.safetensors"); m.ID != was.ID || m.State != "present" || m.Note != "mine" || len(f.rows(t)) != 1 {
		t.Fatalf("came back: %+v; models %q", m, f.rels(t))
	}

	// Two missing models with that name and fingerprint: neither is guessed at.
	b := f.file(t, "models/x/a.safetensors", data)
	c := f.file(t, "models/y/a.safetensors", data)
	f.scan(t)
	// Moved out of the library rather than deleted, so their file keys aren't
	// reused for the next file.
	out := t.TempDir()
	os.Rename(b, filepath.Join(out, "b"))
	os.Rename(c, filepath.Join(out, "c"))
	f.scan(t)
	f.file(t, "models/z/a.safetensors", data)
	f.scan(t)
	if got := f.rels(t); !slices.Equal(got, []string{"loras/SDXL/a.safetensors", "x/a.safetensors (missing)", "y/a.safetensors (missing)", "z/a.safetensors"}) {
		t.Fatalf("models %q", got)
	}
}

func TestAChangedFileIsReadAgainAndLosesItsHash(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	p := f.file(t, "models/loras/a.safetensors", loraBytes(8, 64))
	f.scan(t)
	was := f.byRel(t, "loras/a.safetensors")
	f.exec(t, `UPDATE models SET sha256 = 'abc', sha256_mtime_ms = mtime_ms, kind = 'vae', kind_source = 'person' WHERE id = ?`, was.ID)
	os.WriteFile(p, loraBytes(8, 128), 0o644)
	f.scan(t)
	now := f.byRel(t, "loras/a.safetensors")
	if now.ID != was.ID || now.FP == was.FP || now.Size == was.Size || now.SHA256 != "" {
		t.Fatalf("changed: %+v, was %+v", now, was)
	}
	if now.Kind != "vae" || now.From != "person" {
		t.Fatalf("the person's kind went: %+v", now)
	}
}

func TestARemovedFileIsMissingAndComesBack(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	p := f.file(t, "models/loras/a.safetensors", loraBytes(9, 64))
	f.scan(t)
	was := f.byRel(t, "loras/a.safetensors")
	hold := filepath.Join(f.dir, "held.safetensors")
	os.Rename(p, hold)
	ev := f.scan(t)
	if m := f.byRel(t, "loras/a.safetensors"); m.State != "missing" || m.ID != was.ID {
		t.Fatalf("removed: %+v", m)
	}
	if !slices.ContainsFunc(ev, func(e events.Event) bool { return e.Type == "models.changed" }) {
		t.Fatalf("events %v", ev)
	}
	os.Rename(hold, p)
	f.scan(t)
	if m := f.byRel(t, "loras/a.safetensors"); m.State != "present" || m.ID != was.ID {
		t.Fatalf("back: %+v", m)
	}
}

func TestAnUnpluggedLibraryFolderIsLeftAlone(t *testing.T) {
	f := newFixture(t)
	f.add(t, "D")
	f.file(t, "D/loras/a.safetensors", loraBytes(10, 64))
	f.scan(t)
	away := filepath.Join(t.TempDir(), "unplugged")
	if err := os.Rename(filepath.Join(f.dir, "D"), away); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	if m := f.byRel(t, "loras/a.safetensors"); m.State != "present" {
		t.Fatalf("the drive went: %+v", m)
	}
	// A folder inside that can't be read is left alone too.
	if err := os.Rename(away, filepath.Join(f.dir, "D")); err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(f.dir, "D", "loras")
	os.Chmod(locked, 0)
	defer os.Chmod(locked, 0o755)
	if _, err := os.ReadDir(locked); err == nil {
		t.Skip("folders can't be locked here (running as root, or on Windows)")
	}
	f.scan(t)
	if m := f.byRel(t, "loras/a.safetensors"); m.State != "present" {
		t.Fatalf("a folder that couldn't be read: %+v", m)
	}
}

// A folder linked from another drive that is unplugged now: its models are
// left as they are, as an unplugged library folder's are.
func TestALinkToAnUnpluggedDriveIsLeftAlone(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "external/loras/x.safetensors", loraBytes(11, 64))
	if err := os.Symlink(filepath.Join(f.dir, "external", "loras"), filepath.Join(f.dir, "models", "loras")); err != nil {
		t.Skipf("can't make a link here: %v", err)
	}
	f.scan(t)
	if err := os.Rename(filepath.Join(f.dir, "external"), filepath.Join(t.TempDir(), "unplugged")); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	if m := f.byRel(t, "loras/x.safetensors"); m.State != "present" {
		t.Fatalf("the drive behind the link went: %+v", m)
	}
}

// A model file that is itself a link to a drive unplugged now is left as it
// is too, and one linked so before the library first saw it is no model yet:
// either way the files named after it aren't left over.
func TestAFileLinkToAnUnpluggedDriveIsLeftAlone(t *testing.T) {
	f := newFixture(t)
	got := f.leftovers()
	f.add(t, "models")
	for _, name := range []string{"x", "new"} {
		target := f.file(t, "external/"+name+".safetensors", loraBytes(11, 64))
		f.file(t, "models/loras/"+name+".preview.png", []byte("\x89PNG\r\n\x1a\n"))
		f.file(t, "models/loras/"+name+".civitai.info", []byte("{}"))
		if err := os.Symlink(target, filepath.Join(f.dir, "models", "loras", name+".safetensors")); err != nil {
			t.Skipf("can't make a link here: %v", err)
		}
	}
	// The library has seen one of them.
	hold := filepath.Join(f.dir, "new.safetensors")
	if err := os.Rename(filepath.Join(f.dir, "external", "new.safetensors"), hold); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	if got := f.rels(t); !slices.Equal(got, []string{"loras/x.safetensors"}) {
		t.Fatalf("models %q", got)
	}
	if _, left := got.last(t); len(left) > 0 {
		t.Fatalf("files named after a model whose link leads nowhere are left over: %q", left)
	}
	if err := os.Rename(hold, filepath.Join(f.dir, "external", "new.safetensors")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(f.dir, "external"), filepath.Join(t.TempDir(), "unplugged")); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	if got := f.rels(t); !slices.Equal(got, []string{"loras/x.safetensors"}) {
		t.Fatalf("the drive behind the files' links went: models %q", got)
	}
	if _, left := got.last(t); len(left) > 0 {
		t.Fatalf("files named after a model whose link leads nowhere are left over: %q", left)
	}
}

// A file the folder lists but the disk won't describe (a share that dropped
// between the two) is unknown, not gone: its model is left as it is.
func TestAFileThatCannotBeLookedAtIsLeftAlone(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	p := f.file(t, "models/loras/a.safetensors", loraBytes(10, 64))
	f.scan(t)
	// Listed, not searched: the folder gives its names and nothing of them.
	locked := filepath.Dir(p)
	os.Chmod(locked, 0o444)
	defer os.Chmod(locked, 0o755)
	if _, err := os.ReadDir(locked); err != nil {
		t.Skipf("the folder can't be listed so here: %v", err)
	}
	if _, err := os.Lstat(p); err == nil {
		t.Skip("folders can't be locked here (running as root, or on Windows)")
	}
	f.scan(t)
	if m := f.byRel(t, "loras/a.safetensors"); m.State != "present" {
		t.Fatalf("a file that couldn't be looked at: %+v", m)
	}
}

// A link from one library folder into another is never followed: the
// folder is its own library folder's, whichever is walked first, so a scan
// in another order moves nothing.
func TestALinkIntoAnotherLibraryFolderIsntFollowed(t *testing.T) {
	f := newFixture(t)
	a, b := f.add(t, "A"), f.add(t, "B")
	f.file(t, "A/loras/Krea2/x.safetensors", loraBytes(12, 64))
	if err := os.MkdirAll(filepath.Join(f.dir, "B", "loras"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(f.dir, "A", "loras", "Krea2"), filepath.Join(f.dir, "B", "loras", "linked")); err != nil {
		t.Skipf("can't make a link here: %v", err)
	}
	f.scan(t)
	// B first now.
	if _, err := f.change(t, b.ID, RootChange{Position: ptr(0)}); err != nil {
		t.Fatal(err)
	}
	for _, e := range f.scan(t) {
		if e.Type == "models.changed" || e.Type == "models.removed" {
			t.Fatalf("a scan in another order sent %s %s", e.Type, e.Data)
		}
	}
	if rows := f.rows(t); len(rows) != 1 || rows[0].Root != a.ID || rows[0].Rel != "loras/Krea2/x.safetensors" {
		t.Fatalf("models %+v", rows)
	}
}

func TestHidingAFolderDropsItsModels(t *testing.T) {
	f := newFixture(t)
	r := f.add(t, "models")
	f.file(t, "models/loras/a.safetensors", loraBytes(11, 64))
	f.file(t, "models/loras/old/b.safetensors", loraBytes(12, 64))
	f.file(t, "models/loras/oldest/c.safetensors", loraBytes(13, 64)) // not in old/
	f.scan(t)
	gone := f.byRel(t, "loras/old/b.safetensors")
	kept, err := f.l.SetHiddenFolders(t.Context(), []Folder{{Root: r.ID, Path: "loras/old"}, {Root: r.ID, Path: "Loras/OLD"}})
	if err != nil || !slices.Equal(kept, []Folder{{Root: r.ID, Path: "loras/old"}}) {
		t.Fatalf("SetHiddenFolders = %v, %v", kept, err)
	}
	ev := f.scan(t)
	if got := f.rels(t); !slices.Equal(got, []string{"loras/a.safetensors", "loras/oldest/c.safetensors"}) {
		t.Fatalf("models %q", got)
	}
	if !slices.ContainsFunc(ev, func(e events.Event) bool {
		return e.Type == "models.removed" && string(e.Data) == fmt.Sprintf(`{"ids":[%d]}`, gone.ID)
	}) {
		t.Fatalf("events %v", ev)
	}
	// Shown again, it comes back.
	if _, err := f.l.SetHiddenFolders(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	if len(f.rows(t)) != 3 {
		t.Fatalf("models %q", f.rels(t))
	}
	for _, bad := range [][]Folder{{{Root: "r00000000", Path: "x"}}, {{Root: r.ID, Path: ""}}, {{Root: r.ID, Path: "../x"}},
		{{Root: r.ID, Path: `C:\x`}}, {{Root: r.ID, Path: "/x"}}} {
		if _, err := f.l.SetHiddenFolders(t.Context(), bad); err == nil {
			t.Errorf("hid %v", bad)
		}
	}
}

func TestAScanWritesInBatchesOfFiveHundred(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	for i := range 1200 {
		f.file(t, fmt.Sprintf("models/loras/m%04d.safetensors", i), loraBytes(byte(i), 16))
	}
	var sizes []int
	for _, e := range f.scan(t) {
		if e.Type == "models.changed" {
			var d struct{ IDs []int64 }
			json.Unmarshal(e.Data, &d)
			sizes = append(sizes, len(d.IDs))
		}
	}
	if !slices.Equal(sizes, []int{500, 500, 200}) {
		t.Fatalf("models.changed events of %v", sizes)
	}
}

// Headers of megabytes (kohya's tags, a picture) go fewer to a batch, so a
// scan's memory stays near what its budget allows.
func TestBigHeadersGoFewerToABatch(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	const header = 256 << 10
	f.l.batchHeld = 4 << 20 // 16 of these headers, of the 40
	tags := strings.Repeat("x", header)
	for i := range 40 {
		j := fmt.Sprintf(`{"__metadata__":{"ss_network_module":"networks.lora","ss_tag_frequency":%q},`+
			`"lora_unet_a.lora_down.weight":{"dtype":"F16","shape":[2],"data_offsets":[0,4]}}`, tags)
		f.file(t, fmt.Sprintf("models/loras/m%02d.safetensors", i), append(append(binary.LittleEndian.AppendUint64(nil, uint64(len(j))), j...), 1, 2, 3, byte(i)))
	}
	var sizes []int
	for _, e := range f.scan(t) {
		if e.Type == "models.changed" {
			var d struct{ IDs []int64 }
			json.Unmarshal(e.Data, &d)
			sizes = append(sizes, len(d.IDs))
		}
	}
	if len(sizes) < 3 || slices.Max(sizes)*header > f.l.batchHeld+header {
		t.Fatalf("models.changed events of %v", sizes)
	}
}

// A background scan that gives way to the person's stops: the person's read
// what is there, and what the background one had read is older. Each model
// is written once.
func TestAScanOvertakenWhileItGaveWayStops(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	const n = 1500
	for i := range n {
		f.file(t, fmt.Sprintf("models/loras/s%04d/m.safetensors", i), loraBytes(byte(i), 16))
	}
	f.events()
	bg, err := f.l.Scan(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	var person jobs.Job
	written := map[int64]int{}
	ended := 0
	for deadline := time.After(time.Minute); ended < 2; {
		select {
		case e := <-f.sub.C():
			var j jobs.Job
			switch {
			case e.Type == "job.changed" && person.ID == 0 && json.Unmarshal(e.Data, &j) == nil && j.ID == bg.ID && j.State == jobs.Running:
				if person, err = f.l.Scan(t.Context(), true); err != nil {
					t.Fatal(err)
				}
			case e.Type == "models.changed":
				var d struct{ IDs []int64 }
				json.Unmarshal(e.Data, &d)
				for _, id := range d.IDs {
					written[id]++
				}
			case e.Type == "job.done" && json.Unmarshal(e.Data, &j) == nil && (j.ID == bg.ID || j.ID == person.ID):
				if j.State != jobs.Done {
					t.Fatalf("a scan ended %s: %+v", j.State, j.Error)
				}
				ended++
			}
		case <-deadline:
			t.Fatal("the scans didn't end")
		}
	}
	if len(written) != n {
		t.Fatalf("%d models written, want %d", len(written), n)
	}
	for id, times := range written {
		if times > 1 {
			t.Fatalf("model %d written %d times", id, times)
		}
	}
}

func TestScansOnFocusAreSpacedOut(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	// The person's move holds the disk lane, so the scans wait.
	release := make(chan struct{})
	defer close(release)
	if _, err := f.jobs.Add(t.Context(), jobs.Spec{Kind: "move", Lane: jobs.Disk, Title: "Moving", ByPerson: true},
		func(ctx context.Context, _ *jobs.Task) error { <-release; return nil }); err != nil {
		t.Fatal(err)
	}
	bg, ok, err := f.l.ScanOnFocus(t.Context())
	if !ok || err != nil {
		t.Fatalf("the first: %v %v", ok, err)
	}
	if _, ok, _ := f.l.ScanOnFocus(t.Context()); ok {
		t.Fatal("a second while one waits")
	}
	// The person's ask isn't left behind a background scan: theirs goes ahead
	// of background work. Asked again, it is the one waiting.
	a, err := f.l.Scan(t.Context(), true)
	if err != nil || a.ID == bg.ID || !a.ByPerson {
		t.Fatalf("the person's: %+v, %v", a, err)
	}
	if b, _ := f.l.Scan(t.Context(), true); b.ID != a.ID {
		t.Fatalf("two of the person's scans waiting: %d and %d", a.ID, b.ID)
	}
	if b, _ := f.l.Scan(t.Context(), false); b.ID != a.ID {
		t.Fatalf("a background ask while the person's waits: %d, not %d", b.ID, a.ID)
	}
}

func TestTheTreeCountsEachFolderAndBelow(t *testing.T) {
	f := newFixture(t)
	r := f.add(t, "models")
	empty := f.add(t, "empty")
	a := f.file(t, "models/loras/SDXL/a.safetensors", loraBytes(14, 64))
	f.file(t, "models/loras/SDXL/b.safetensors", loraBytes(15, 64))
	f.file(t, "models/loras/c.safetensors", loraBytes(16, 64))
	f.file(t, "models/vae/d.safetensors", loraBytes(17, 64))
	f.file(t, "models/e.safetensors", loraBytes(18, 64))
	f.scan(t)
	os.Remove(a)
	f.scan(t) // a missing model still counts: it is listed
	tree, err := f.l.Tree(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	n := int64(len(loraBytes(0, 64)))
	got, _ := json.Marshal(tree)
	want, _ := json.Marshal([]TreeRoot{
		{ID: r.ID, Label: r.Label, Main: true, Count: 5, Size: 5 * n, Folders: []TreeFolder{
			{Name: "loras", Path: "loras", Count: 3, Size: 3 * n, Folders: []TreeFolder{
				{Name: "SDXL", Path: "loras/SDXL", Count: 2, Size: 2 * n, Folders: []TreeFolder{}}}},
			{Name: "vae", Path: "vae", Count: 1, Size: n, Folders: []TreeFolder{}}}},
		{ID: empty.ID, Label: "empty", Folders: []TreeFolder{}},
	})
	if string(got) != string(want) {
		t.Fatalf("tree %s\nwant %s", got, want)
	}
}
