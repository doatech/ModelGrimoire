package library

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/sidecar"
	"github.com/doatech/modelgrimoire/internal/source"
)

// known is a file as Civitai would describe it, of the given SHA256.
func knownFile(sum string) source.Known {
	return source.Known{
		Resolved: source.Resolved{Source: source.Civitai, About: source.About{Page: "https://civitai.com/models/5000?modelVersionId=555",
			ModelName: "Moonlit Lake", VersionName: "v3.0", ModelID: 5000, VersionID: 555, Base: "SDXL 1.0",
			Triggers: []string{"moonlit lake"}, Text: "Calm water at night.", Raw: []byte(`{"id":555}`)}},
		File: source.File{Identity: source.CivitaiIdentity(555, 901), Link: "https://civitai.com/api/download/models/555?fileId=901",
			SHA256: sum, ServiceKind: "lora"},
	}
}

// hashed is a model of a file just scanned, and its SHA256.
func (f *fixture) hashed(t testing.TB, rel string) (int64, string) {
	t.Helper()
	id := f.byRel(t, rel).ID
	sum, err := f.l.HashModel(t.Context(), id, nil)
	if err != nil || sum == "" {
		t.Fatalf("not hashed: %q %v", sum, err)
	}
	return id, sum
}

// Identify fills in a model's record, keeping the person's note, and writes
// the .civitai.info beside it; a scan afterwards keeps it identified. Restore
// brings back what it was: its record as it was, with the person's note as
// it is now, no .civitai.info, no identity, and a scan keeps it so (issue
// #83's Done when).
func TestIdentifyFillsTheRecordAndRestoreBringsBackWhatItWas(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	p := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
	f.withRecord(t, "models/loras/moon.safetensors", "mine")
	f.scan(t)
	id, sum := f.hashed(t, "loras/moon.safetensors")
	before, err := f.l.ModelDetail(t.Context(), id)
	if err != nil || before.Identity != nil || before.Identified != nil {
		t.Fatalf("before %+v %v", before, err)
	}

	if why, err := f.l.Identify(t.Context(), id, knownFile(sum), sum, true); why != "" || err != nil {
		t.Fatalf("not identified: %q %v", why, err)
	}
	f.scan(t) // the files beside it say the same
	d, err := f.l.ModelDetail(t.Context(), id)
	if err != nil || string(d.Identity) != source.CivitaiIdentity(555, 901) || d.Title != "Moonlit Lake" || d.Version != "v3.0" ||
		d.Note != "mine" || !d.Record || d.Identified == nil || d.Service == nil || d.Service.VersionID != 555 || d.Source != source.Civitai {
		t.Fatalf("identified %+v %v", d, err)
	}
	r, err := sidecar.ReadRecord(p + ".json")
	if err != nil || r.Source.Provider != "civitai" || r.Source.FileID != 901 || r.Source.URL != "https://civitai.com/api/download/models/555" ||
		r.Note != "mine" || r.DownloadedAt != "" || r.Integrity.SHA256 != sum {
		t.Fatalf("the record %+v %v", r, err)
	}
	if b, err := os.ReadFile(filepath.Join(filepath.Dir(p), "moon.civitai.info")); err != nil || string(b) != `{"id":555}` {
		t.Fatalf("the .civitai.info %q %v", b, err)
	}
	if why, _ := f.l.Identify(t.Context(), id, knownFile(sum), sum, true); why != "a service is known for it already" {
		t.Fatalf("identified twice: %q", why)
	}

	note := "mine, and since"
	if _, err := f.l.ChangeModel(t.Context(), id, ModelChange{Note: &note}); err != nil {
		t.Fatal(err)
	}
	if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
		t.Fatalf("not restored: %q %v", why, err)
	}
	f.scan(t)
	d, err = f.l.ModelDetail(t.Context(), id)
	if err != nil || d.Identity != nil || d.Identified != nil || d.Title != before.Title || d.Version != before.Version ||
		d.Kind != before.Kind || d.Base != before.Base || d.Source != "" || d.Service != nil || d.Note != note {
		t.Fatalf("restored %+v %v", d, err)
	}
	if r, err := sidecar.ReadRecord(p + ".json"); err != nil || r.Source.Provider != "" || r.Note != note {
		t.Fatalf("the record restored %+v %v", r, err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(p), "moon.civitai.info")); !os.IsNotExist(err) {
		t.Fatalf("the .civitai.info stays: %v", err)
	}
	if why, _, _ := f.l.Restore(t.Context(), id); why != "no details from before it was identified were kept" {
		t.Fatalf("restored twice: %q", why)
	}
}

// A service's answer may be up to 8 MiB, past a record's limit: Restore
// still knows the .civitai.info it wrote, and takes it away (#129).
func TestRestoreTakesAwayALargeCivitaiInfo(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	p := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
	f.scan(t)
	id, sum := f.hashed(t, "loras/moon.safetensors")
	k := knownFile(sum)
	k.Resolved.About.Raw = []byte(`{"id":555,"pad":"` + strings.Repeat("x", 5<<20) + `"}`)
	if why, err := f.l.Identify(t.Context(), id, k, sum, true); why != "" || err != nil {
		t.Fatalf("not identified: %q %v", why, err)
	}
	info := filepath.Join(filepath.Dir(p), "moon.civitai.info")
	if fi, err := os.Stat(info); err != nil || fi.Size() < 5<<20 {
		t.Fatalf("the .civitai.info: %v", err)
	}
	if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
		t.Fatalf("not restored: %q %v", why, err)
	}
	if _, err := os.Stat(info); !os.IsNotExist(err) {
		t.Fatalf("the .civitai.info Identify wrote stays: %v", err)
	}
}

// hugeBound is what reading a huge file through its limit may allocate:
// each read through the 4 MiB limit costs about 10 MiB as io.ReadAll grows,
// and Identify reads it three times (more under -race). A whole read is more
// than the 256 MiB file.
const hugeBound = 128 << 20

// huge makes path a sparse 256 MiB file, and answers how many bytes act
// allocates while it runs: a file beside a model is read through its limit,
// never whole (#129).
func huge(t *testing.T, path string, act func()) uint64 {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(256 << 20); err != nil {
		t.Fatal(err)
	}
	f.Close()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	act()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// Identify reads a .json beside the model only as far as a record's limit:
// a huge one is another tool's, left as it is, and the model is identified.
func TestIdentifyDoesNotReadAHugeJSONWhole(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	p := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
	f.scan(t)
	id, sum := f.hashed(t, "loras/moon.safetensors")
	var why string
	var err error
	got := huge(t, p+".json", func() { why, err = f.l.Identify(t.Context(), id, knownFile(sum), sum, true) })
	if why != "" || err != nil {
		t.Fatalf("not identified: %q %v", why, err)
	}
	if got > hugeBound {
		t.Errorf("Identify allocated %d MiB beside a 256 MiB .json", got>>20)

	}
	if fi, err := os.Stat(p + ".json"); err != nil || fi.Size() != 256<<20 {
		t.Fatalf("the other tool's .json changed: %v", err)
	}
}

// Restore checks the .civitai.info it wrote through maxInfo: one grown past
// it since isn't read whole, and isn't the one it wrote, so it stays.
func TestRestoreDoesNotReadAHugeCivitaiInfoWhole(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	p := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
	f.scan(t)
	id, sum := f.hashed(t, "loras/moon.safetensors")
	if why, err := f.l.Identify(t.Context(), id, knownFile(sum), sum, true); why != "" || err != nil {
		t.Fatalf("not identified: %q %v", why, err)
	}
	info := filepath.Join(filepath.Dir(p), "moon.civitai.info")
	var why string
	var err error
	got := huge(t, info, func() { why, _, err = f.l.Restore(t.Context(), id) })
	if why != "" || err != nil {
		t.Fatalf("not restored: %q %v", why, err)
	}
	if got > hugeBound {
		t.Errorf("Restore allocated %d MiB beside a 256 MiB .civitai.info", got>>20)
	}
	if fi, err := os.Stat(info); err != nil || fi.Size() != 256<<20 {
		t.Fatalf("a .civitai.info Restore didn't write was taken: %v", err)
	}
}

// Another tool's files of the names identify would write are left as they
// are, then and at Restore, and the row still takes the service's word; a
// file changed since it was hashed isn't identified.
func TestIdentifyLeavesOtherToolsFilesAlone(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	p := f.file(t, "models/loras/lake.safetensors", loraBytes(2, 64<<10))
	theirs := map[string]string{p + ".json": `{"activation text": "lake"}`,
		filepath.Join(filepath.Dir(p), "lake.civitai.info"): `{"id": 1, "files": []}`}
	for at, text := range theirs {
		if err := os.WriteFile(at, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f.scan(t)
	id, sum := f.hashed(t, "loras/lake.safetensors")
	same := func(when string) {
		t.Helper()
		for at, text := range theirs {
			if b, err := os.ReadFile(at); err != nil || string(b) != text {
				t.Fatalf("%s, %s is %q: %v", when, filepath.Base(at), b, err)
			}
		}
	}
	if why, err := f.l.Identify(t.Context(), id, knownFile(sum), sum, true); why != "" || err != nil {
		t.Fatalf("not identified: %q %v", why, err)
	}
	same("identified")
	if d, _ := f.l.ModelDetail(t.Context(), id); string(d.Identity) != source.CivitaiIdentity(555, 901) || d.Title != "Moonlit Lake" ||
		d.Service == nil || d.Service.Page == "" {
		t.Fatalf("identified %+v", d)
	}
	var wrote bool
	var info string
	f.db.Read().QueryRow(`SELECT wrote_record, info_sha256 FROM identified WHERE model_id = ?`, id).Scan(&wrote, &info)
	if wrote || info != "" {
		t.Fatalf("it says it wrote a record %v or a .civitai.info %q", wrote, info)
	}
	if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
		t.Fatalf("not restored: %q %v", why, err)
	}
	same("restored")
	if d, _ := f.l.ModelDetail(t.Context(), id); d.Identity != nil {
		t.Fatalf("restored %+v", d)
	}

	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(p, later, later); err != nil {
		t.Fatal(err)
	}
	if why, _ := f.l.Identify(t.Context(), id, knownFile(sum), sum, false); why != "its file changed since it was hashed" {
		t.Fatalf("a changed file identified: %q", why)
	}
	if why, _ := f.l.Identify(t.Context(), id, knownFile("ab"), sum, false); why != "the service's file isn't this one" {
		t.Fatalf("another file's word taken: %q", why)
	}
}

// Identify, a hand link or a read again while a move across drives places
// the model (its copies synced, the originals not yet gone) is refused, as a
// note is: they wrote our record and a .civitai.info where the model was
// leaving, the record lost with the originals and the .civitai.info left
// behind in the folder it moved out of.
func TestNothingIsFilledInWhileTheModelMoves(t *testing.T) {
	for _, how := range []string{"identify", "link", "read again"} {
		t.Run(how, func(t *testing.T) {
			f := newFixture(t)
			f.l.volumes = func(string, string) bool { return false }
			root := f.add(t, "models")
			f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
			f.withRecord(t, "models/loras/moon.safetensors", "mine")
			f.scan(t)
			id, sum := f.hashed(t, "loras/moon.safetensors")
			want := []string{"loras/SDXL/moon.safetensors", "loras/SDXL/moon.safetensors.json"}
			if how == "read again" {
				if why, err := f.l.Identify(t.Context(), id, knownFile(sum), sum, true); why != "" || err != nil {
					t.Fatalf("not identified: %q %v", why, err)
				}
				want = []string{"loras/SDXL/moon.civitai.info", "loras/SDXL/moon.safetensors", "loras/SDXL/moon.safetensors.json"}
			}
			synced, goOn := make(chan struct{}), make(chan struct{})
			f.l.step = func(s string) {
				if s == stepSynced {
					close(synced)
					<-goOn
				}
			}
			f.events()
			job, err := f.l.Move(t.Context(), ids(id), to(root, "loras/SDXL"))
			if err != nil {
				t.Fatal(err)
			}
			<-synced
			var why string
			switch how {
			case "identify":
				why, err = f.l.Identify(t.Context(), id, knownFile(sum), sum, true)
			case "link":
				why, err = f.l.LinkByHand(t.Context(), id, pageFile())
			default:
				why, err = f.l.ReadAgain(t.Context(), id, redFile(sum), true)
			}
			close(goOn)
			got := f.waitMove(t, job)
			f.l.step = nil
			if why != "it is being moved" || err != nil {
				t.Errorf("while it moves: %q %v", why, err)
			}
			if got.text != "Moved 1 model to loras / SDXL." {
				t.Fatalf("the move: %q", got.text)
			}
			if files := f.files(t, "models"); !slices.Equal(files, want) {
				t.Errorf("files %q, want %q", files, want)
			}
			r, err := sidecar.ReadRecord(filepath.Join(f.dir, "models/loras/SDXL/moon.safetensors.json"))
			if err != nil || r.Note != "mine" || how == "read again" && r.Source.Page != knownFile(sum).Resolved.About.Page ||
				how != "read again" && r.Source.Provider != "" {
				t.Errorf("the record that moved: %+v %v", r.Source, err)
			}
		})
	}
}

// pageFile is a file of a page as Civitai would describe it, with other
// bytes than the model's: what the person links by hand.
func pageFile() source.Known {
	k := knownFile(strings.Repeat("ab", 32))
	k.File.Name = "moonlit_lake_v3.safetensors"
	return k
}

// linkedRow is what a model's row holds of who it is.
func (f *fixture) linkedRow(t testing.TB, id int64) (identity, linked, file string) {
	t.Helper()
	if err := f.db.Read().QueryRow(`SELECT coalesce(identity, ''), coalesce(linked, ''), linked_file FROM models WHERE id = ?`, id).
		Scan(&identity, &linked, &file); err != nil {
		t.Fatal(err)
	}
	return identity, linked, file
}

// A page kept by hand shows its details, never as the model's identity: the
// row's identity stays empty, the record says the link and holds the file's
// own SHA256, and no .civitai.info is written. A scan keeps it so; Unlink
// (Restore) puts back what it was (issue #280's Done when).
func TestLinkByHandShowsThePagesDetailsAndUnlinkRestoresWhatItWas(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	p := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
	f.withRecord(t, "models/loras/moon.safetensors", "mine")
	f.scan(t)
	id, sum := f.hashed(t, "loras/moon.safetensors")
	before, err := f.l.ModelDetail(t.Context(), id)
	if err != nil || before.Status != "unidentified" || before.Linked {
		t.Fatalf("before %+v %v", before, err)
	}
	k := pageFile()
	if why, err := f.l.LinkByHand(t.Context(), id, k); why != "" || err != nil {
		t.Fatalf("not linked: %q %v", why, err)
	}
	linked := func(when string) {
		t.Helper()
		d, err := f.l.ModelDetail(t.Context(), id)
		if err != nil || d.Identity != nil || !d.Linked || d.LinkedFile != "moonlit_lake_v3.safetensors" || d.Status != "" ||
			d.Title != "Moonlit Lake" || d.Version != "v3.0" || d.Source != source.Civitai || d.Service == nil || d.Service.VersionID != 555 ||
			len(d.Triggers) != 1 || d.Note != "mine" || d.SHA256 != sum || d.Identified == nil {
			t.Fatalf("%s: %+v %v", when, d, err)
		}
		if identity, link, file := f.linkedRow(t, id); identity != "" || link != k.File.Identity || file != "moonlit_lake_v3.safetensors" {
			t.Fatalf("%s: the row's identity %q, linked %q, file %q", when, identity, link, file)
		}
	}
	linked("linked")
	r, err := sidecar.ReadRecord(p + ".json")
	if err != nil || r.Source.LinkedBy != sidecar.ByHand || r.Source.LinkedFile != "moonlit_lake_v3.safetensors" || r.Source.VersionID != 555 ||
		r.Integrity.SHA256 != sum || r.Note != "mine" {
		t.Fatalf("the record %+v %v", r, err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(p), "moon.civitai.info")); !os.IsNotExist(err) {
		t.Fatalf("a .civitai.info says what bytes a version has, and one was written: %v", err)
	}
	f.scan(t)
	linked("scanned")
	// The record alone says it: a row read again from the files is linked by
	// hand, never identified.
	f.exec(t, `UPDATE models SET linked = NULL, linked_file = '', besides = '' WHERE id = ?`, id)
	f.scan(t)
	linked("read again from its record")
	if n := f.count(t, "state:unidentified"); n != 0 {
		t.Errorf("%d unidentified, with the one model linked by hand", n)
	}
	if n := f.count(t, "state:linked"); n != 1 {
		t.Errorf("state:linked finds %d", n)
	}

	if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
		t.Fatalf("not unlinked: %q %v", why, err)
	}
	f.scan(t)
	d, err := f.l.ModelDetail(t.Context(), id)
	if err != nil || d.Identity != nil || d.Linked || d.LinkedFile != "" || d.Status != "unidentified" || d.Title != before.Title ||
		d.Version != before.Version || d.Source != "" || d.Service != nil || d.Note != "mine" || d.Identified != nil || d.SHA256 != sum {
		t.Fatalf("unlinked %+v %v", d, err)
	}
	if r, err := sidecar.ReadRecord(p + ".json"); err != nil || r.Source.Provider != "" || r.Source.LinkedBy != "" || r.Note != "mine" {
		t.Fatalf("the record unlinked %+v %v", r, err)
	}
}

// A model linked by hand whose file has gone is unlinked all the same: its
// row has no page, no source and the title it had, it stays missing, and our
// record beside where it was no longer says the link, so a scan that finds
// the file again reads it as unidentified (issue #292's Done when). A missing
// model identified by its bytes still can't be restored: that reads its file.
func TestUnlinkTakesTheLinkOffAMissingModel(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	p := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
	f.withRecord(t, "models/loras/moon.safetensors", "mine")
	f.scan(t)
	id, sum := f.hashed(t, "loras/moon.safetensors")
	before, err := f.l.ModelDetail(t.Context(), id)
	if err != nil || before.Status != "unidentified" {
		t.Fatalf("before %+v %v", before, err)
	}
	if why, err := f.l.LinkByHand(t.Context(), id, pageFile()); why != "" || err != nil {
		t.Fatalf("not linked: %q %v", why, err)
	}
	f.exec(t, `UPDATE models SET update_state = 'update', update_to = '{"link":"https://civitai.com/models/5000?modelVersionId=556","name":"v4.0"}' WHERE id = ?`, id)
	away := filepath.Join(f.dir, "away.safetensors")
	if err := os.Rename(p, away); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	if r := f.byRel(t, "loras/moon.safetensors"); r.State != "missing" {
		t.Fatalf("not missing: %+v", r)
	}

	why, unlink, err := f.l.Restore(t.Context(), id)
	if why != "" || !unlink || err != nil {
		t.Fatalf("not unlinked: %q %v %v", why, unlink, err)
	}
	d, err := f.l.ModelDetail(t.Context(), id)
	if err != nil || d.Linked || d.LinkedFile != "" || d.Identity != nil || d.Source != "" || d.Service != nil || d.Title != before.Title ||
		d.Version != before.Version || len(d.Triggers) != 0 || d.Update != nil || d.Identified != nil || d.Note != "mine" || d.SHA256 != sum {
		t.Fatalf("unlinked %+v %v", d, err)
	}
	if identity, linked, file := f.linkedRow(t, id); identity != "" || linked != "" || file != "" {
		t.Fatalf("the row's identity %q, linked %q, file %q", identity, linked, file)
	}
	if r := f.byRel(t, "loras/moon.safetensors"); r.State != "missing" {
		t.Fatalf("unlinked, it isn't missing: %+v", r)
	}
	if n := f.count(t, "state:linked"); n != 0 {
		t.Errorf("state:linked finds %d", n)
	}
	r, err := sidecar.ReadRecord(p + ".json")
	if err != nil || r.Source.Provider != "" || r.Source.LinkedBy != "" || r.Source.VersionID != 0 || r.Note != "mine" {
		t.Fatalf("the record unlinked %+v %v", r, err)
	}

	if err := os.Rename(away, p); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	d, err = f.l.ModelDetail(t.Context(), id)
	if err != nil || d.Linked || d.Status != "unidentified" || d.Source != "" || d.Service != nil || d.Title != before.Title || d.Note != "mine" {
		t.Fatalf("found again %+v %v", d, err)
	}

	if why, err := f.l.Identify(t.Context(), id, knownFile(sum), sum, false); why != "" || err != nil {
		t.Fatalf("not identified: %q %v", why, err)
	}
	if err := os.Rename(p, away); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	if why, unlink, err := f.l.Restore(t.Context(), id); why != "its file isn't there" || unlink || err != nil {
		t.Fatalf("a missing model identified by its bytes restored: %q %v %v", why, unlink, err)
	}
	if identity, _, _ := f.linkedRow(t, id); identity != source.CivitaiIdentity(555, 901) {
		t.Fatalf("refused, its identity is %q", identity)
	}
}

// Unlink of a model whose file isn't there takes the link off our record or
// does nothing: with its library folder out of reach it refuses, keeping what
// was kept; a file gone since the last scan is unlinked as a missing one; a
// record at its place that isn't the link's is left as it is (the review of
// issue #292).
func TestUnlinkWithoutItsFileTouchesOnlyTheLinksRecord(t *testing.T) {
	setup := func(t *testing.T) (*fixture, int64, string) {
		f := newFixture(t)
		f.add(t, "models")
		p := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
		f.scan(t)
		id, _ := f.hashed(t, "loras/moon.safetensors")
		if why, err := f.l.LinkByHand(t.Context(), id, pageFile()); why != "" || err != nil {
			t.Fatalf("not linked: %q %v", why, err)
		}
		return f, id, p
	}
	stillLinked := func(t *testing.T, f *fixture, id int64, p string) {
		t.Helper()
		if _, linked, _ := f.linkedRow(t, id); linked == "" {
			t.Fatal("unlinked")
		}
		if r, err := sidecar.ReadRecord(p + ".json"); err != nil || r.Source.LinkedBy == "" {
			t.Fatalf("the record %+v %v", r, err)
		}
		var n int
		if err := f.db.Read().QueryRow(`SELECT count(*) FROM identified WHERE model_id = ?`, id).Scan(&n); err != nil || n != 1 {
			t.Fatalf("what was kept: %d %v", n, err)
		}
	}
	out := func(t *testing.T, f *fixture) func() {
		root, away := filepath.Join(f.dir, "models"), filepath.Join(f.dir, "unplugged")
		if err := os.Rename(root, away); err != nil {
			t.Fatal(err)
		}
		return func() {
			if err := os.Rename(away, root); err != nil {
				t.Fatal(err)
			}
		}
	}

	t.Run("missing, its library folder out of reach", func(t *testing.T) {
		f, id, p := setup(t)
		if err := os.Rename(p, filepath.Join(f.dir, "away.safetensors")); err != nil {
			t.Fatal(err)
		}
		f.scan(t)
		back := out(t, f)
		if why, unlink, err := f.l.Restore(t.Context(), id); why != "its library folder can't be reached now" || !unlink || err != nil {
			t.Fatalf("unlinked out of reach: %q %v %v", why, unlink, err)
		}
		back()
		stillLinked(t, f, id, p)
	})
	t.Run("present, its library folder out of reach", func(t *testing.T) {
		f, id, p := setup(t)
		back := out(t, f)
		f.scan(t)
		if r := f.byRel(t, "loras/moon.safetensors"); r.State != "present" {
			t.Fatalf("an unplugged drive's model is %s", r.State)
		}
		if why, _, _ := f.l.Restore(t.Context(), id); why != "its library folder can't be reached now" {
			t.Fatalf("unlinked out of reach: %q", why)
		}
		back()
		stillLinked(t, f, id, p)
	})
	t.Run("gone since the last scan", func(t *testing.T) {
		f, id, p := setup(t)
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
		if why, unlink, err := f.l.Restore(t.Context(), id); why != "" || !unlink || err != nil {
			t.Fatalf("not unlinked: %q %v %v", why, unlink, err)
		}
		if _, linked, _ := f.linkedRow(t, id); linked != "" {
			t.Fatal("the row is still linked")
		}
		if _, err := os.Stat(p + ".json"); !os.IsNotExist(err) {
			t.Fatalf("the link's record stays: %v", err)
		}
		f.scan(t)
		if r := f.byRel(t, "loras/moon.safetensors"); r.State != "missing" {
			t.Fatalf("not missing: %+v", r)
		}
	})
	t.Run("another file's record at its place", func(t *testing.T) {
		f, id, p := setup(t)
		if err := os.Rename(p, filepath.Join(f.dir, "away.safetensors")); err != nil {
			t.Fatal(err)
		}
		f.scan(t)
		f.file(t, "models/loras/moon.safetensors", loraBytes(9, 64<<10))
		theirs := sidecar.Record{Filename: "moon.safetensors", Source: sidecar.Source{Provider: source.Civitai, VersionID: 42}}
		if _, err := sidecar.WriteRecord(p+".json", theirs); err != nil {
			t.Fatal(err)
		}
		if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
			t.Fatalf("not unlinked: %q %v", why, err)
		}
		if r, err := sidecar.ReadRecord(p + ".json"); err != nil || r.Source.VersionID != 42 {
			t.Fatalf("another file's record was changed: %+v %v", r, err)
		}
		if _, linked, _ := f.linkedRow(t, id); linked != "" {
			t.Fatal("the row is still linked")
		}
	})
	t.Run("missing, behind a link to an unplugged drive", func(t *testing.T) {
		f := newFixture(t)
		f.add(t, "models")
		f.file(t, "drive/loras/moon.safetensors", loraBytes(1, 64<<10))
		if err := os.Symlink(filepath.Join(f.dir, "drive", "loras"), filepath.Join(f.dir, "models", "loras")); err != nil {
			t.Skip(err)
		}
		f.scan(t)
		id, _ := f.hashed(t, "loras/moon.safetensors")
		if why, err := f.l.LinkByHand(t.Context(), id, pageFile()); why != "" || err != nil {
			t.Fatalf("not linked: %q %v", why, err)
		}
		drive, away := filepath.Join(f.dir, "drive"), filepath.Join(f.dir, "unplugged")
		if err := os.Rename(drive, away); err != nil {
			t.Fatal(err)
		}
		f.scan(t)
		if why, unlink, err := f.l.Restore(t.Context(), id); why != "its library folder can't be reached now" || !unlink || err != nil {
			t.Fatalf("unlinked behind a link that leads nowhere: %q %v %v", why, unlink, err)
		}
		if err := os.Rename(away, drive); err != nil {
			t.Fatal(err)
		}
		stillLinked(t, f, id, filepath.Join(drive, "loras", "moon.safetensors"))
	})
}

// Unlink of a model whose record is in the records folder refuses while the
// folder its record is in there can't be reached (the records folder itself,
// or a link or junction on the way to it that leads nowhere), its file there
// or not, as the record would say the link again once it is back; with it
// back, Unlink takes the link off it (issue #312).
func TestUnlinkWaitsForTheRecordsFolder(t *testing.T) {
	for _, c := range []struct {
		name          string
		link, missing bool
	}{
		{"present, the records folder unplugged", false, false},
		{"present, behind a link in the records folder to an unplugged drive", true, false},
		{"missing, the records folder unplugged", false, true},
		{"missing, behind a link in the records folder to an unplugged drive", true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			mirror := filepath.Join(f.dir, "records")
			f.l.opts.Records = func() string { return mirror }
			unplug := mirror // what the drive taken away holds
			if c.link {
				unplug = filepath.Join(f.dir, "drive")
				if err := os.MkdirAll(filepath.Join(unplug, "loras"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(mirror, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(unplug, "loras"), filepath.Join(mirror, "loras")); err != nil {
					t.Skip(err)
				}
			}
			f.add(t, "models")
			p := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
			f.scan(t)
			id, _ := f.hashed(t, "loras/moon.safetensors")
			if why, err := f.l.LinkByHand(t.Context(), id, pageFile()); why != "" || err != nil {
				t.Fatalf("not linked: %q %v", why, err)
			}
			at, err := sidecar.MirrorPath(mirror, []sidecar.Root{{Label: "models", Path: filepath.Join(f.dir, "models"), Main: true}}, p)
			if err != nil {
				t.Fatal(err)
			}
			if r, err := sidecar.ReadRecord(at); err != nil || r.Source.LinkedBy == "" {
				t.Fatalf("the link's record in the records folder: %+v %v", r, err)
			}
			if c.missing {
				if err := os.Rename(p, filepath.Join(f.dir, "away.safetensors")); err != nil {
					t.Fatal(err)
				}
				f.scan(t)
			}
			away := filepath.Join(f.dir, "unplugged")
			if err := os.Rename(unplug, away); err != nil {
				t.Fatal(err)
			}
			if why, unlink, err := f.l.Restore(t.Context(), id); why != "its records folder can't be reached now" || !unlink || err != nil {
				t.Fatalf("unlinked with its records folder out of reach: %q %v %v", why, unlink, err)
			}
			if _, linked, _ := f.linkedRow(t, id); linked == "" {
				t.Fatal("the row was unlinked")
			}
			var n int
			if err := f.db.Read().QueryRow(`SELECT count(*) FROM identified WHERE model_id = ?`, id).Scan(&n); err != nil || n != 1 {
				t.Fatalf("what was kept: %d %v", n, err)
			}
			if _, err := os.Stat(unplug); !os.IsNotExist(err) {
				t.Fatalf("the unplugged folder was made again: %v", err)
			}

			if err := os.Rename(away, unplug); err != nil {
				t.Fatal(err)
			}
			if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
				t.Fatalf("not unlinked with its records folder back: %q %v", why, err)
			}
			if _, linked, _ := f.linkedRow(t, id); linked != "" {
				t.Fatal("the row is still linked")
			}
			if _, err := os.Stat(at); !os.IsNotExist(err) {
				t.Fatalf("the link's record stays: %v", err)
			}
			f.scan(t)
			if _, linked, _ := f.linkedRow(t, id); linked != "" {
				t.Fatal("a scan linked it again")
			}
		})
	}
}

// A model identified by its bytes whose record is in the records folder
// isn't restored while that folder can't be reached: its record there would
// say the service's word again once the folder is back. One whose identify
// wrote no record (records off then) is restored all the same (issue #316).
func TestRestoreWaitsForTheRecordsFolder(t *testing.T) {
	for _, c := range []struct {
		name          string
		link, noWrite bool
	}{
		{"the records folder unplugged", false, false},
		{"behind a link in the records folder to an unplugged drive", true, false},
		{"no record written, the records folder unplugged", false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			mirror := filepath.Join(f.dir, "records")
			f.l.opts.Records = func() string { return mirror }
			unplug := mirror
			if c.link {
				unplug = filepath.Join(f.dir, "drive")
				if err := os.MkdirAll(filepath.Join(unplug, "loras"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(mirror, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(unplug, "loras"), filepath.Join(mirror, "loras")); err != nil {
					t.Skip(err)
				}
			}
			if c.noWrite {
				f.l.opts.WriteRecords = func() bool { return false }
				if err := os.Mkdir(mirror, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			f.add(t, "models")
			p := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
			f.scan(t)
			id, sum := f.hashed(t, "loras/moon.safetensors")
			if why, err := f.l.Identify(t.Context(), id, knownFile(sum), sum, true); why != "" || err != nil {
				t.Fatalf("not identified: %q %v", why, err)
			}
			at, err := sidecar.MirrorPath(mirror, []sidecar.Root{{Label: "models", Path: filepath.Join(f.dir, "models"), Main: true}}, p)
			if err != nil {
				t.Fatal(err)
			}
			if r, err := sidecar.ReadRecord(at); c.noWrite != (err != nil) || !c.noWrite && r.Source.Provider != "civitai" {
				t.Fatalf("the record in the records folder: %+v %v", r, err)
			}
			if _, err := os.Stat(p + ".json"); !os.IsNotExist(err) {
				t.Fatalf("a record beside it: %v", err)
			}
			away := filepath.Join(f.dir, "unplugged")
			if err := os.Rename(unplug, away); err != nil {
				t.Fatal(err)
			}
			if c.noWrite {
				if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
					t.Fatalf("not restored with no record written: %q %v", why, err)
				}
				if identity, _, _ := f.linkedRow(t, id); identity != "" {
					t.Fatal("still identified")
				}
				return
			}
			if why, unlink, err := f.l.Restore(t.Context(), id); why != "its records folder can't be reached now" || unlink || err != nil {
				t.Fatalf("restored with its records folder out of reach: %q %v %v", why, unlink, err)
			}
			if identity, _, _ := f.linkedRow(t, id); identity != source.CivitaiIdentity(555, 901) {
				t.Fatalf("the row changed: %q", identity)
			}
			var n int
			if err := f.db.Read().QueryRow(`SELECT count(*) FROM identified WHERE model_id = ?`, id).Scan(&n); err != nil || n != 1 {
				t.Fatalf("what was kept: %d %v", n, err)
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(p), "moon.civitai.info")); err != nil {
				t.Fatalf("the .civitai.info went: %v", err)
			}
			if _, err := os.Stat(unplug); !os.IsNotExist(err) {
				t.Fatalf("the unplugged folder was made again: %v", err)
			}

			if err := os.Rename(away, unplug); err != nil {
				t.Fatal(err)
			}
			if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
				t.Fatalf("not restored with its records folder back: %q %v", why, err)
			}
			if r, err := sidecar.ReadRecord(at); err == nil && r.Source.Provider != "" {
				t.Fatalf("the record still says the service: %+v", r)
			}
			f.scan(t)
			if identity, _, _ := f.linkedRow(t, id); identity != "" {
				t.Fatalf("a scan identified it again: %q", identity)
			}
		})
	}
}

// With nothing kept of before the link, a missing model unlinked and found
// again has its kind and base from its file, as one unlinked while present
// does, not the page's (the review of issue #292).
func TestAMissingModelUnlinkedWithNothingKeptIsReadAgainWhenFound(t *testing.T) {
	for _, missing := range []bool{false, true} {
		f := newFixture(t)
		f.add(t, "models")
		p := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
		f.scan(t)
		id, _ := f.hashed(t, "loras/moon.safetensors")
		before := f.byRel(t, "loras/moon.safetensors")
		k := pageFile()
		k.Resolved.About.Base, k.File.ServiceKind = "Pony", "checkpoint"
		if why, err := f.l.LinkByHand(t.Context(), id, k); why != "" || err != nil {
			t.Fatalf("not linked: %q %v", why, err)
		}
		f.exec(t, `DELETE FROM identified`)
		if r := f.byRel(t, "loras/moon.safetensors"); r.Base == before.Base && r.Kind == before.Kind {
			t.Fatalf("the page's base and kind weren't taken: %+v", r)
		}
		away := filepath.Join(f.dir, "away.safetensors")
		if missing {
			if err := os.Rename(p, away); err != nil {
				t.Fatal(err)
			}
			f.scan(t)
		}
		if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
			t.Fatalf("not unlinked: %q %v", why, err)
		}
		if missing {
			if err := os.Rename(away, p); err != nil {
				t.Fatal(err)
			}
		}
		f.scan(t)
		f.scan(t)
		if r := f.byRel(t, "loras/moon.safetensors"); r.State != "present" || r.Kind != before.Kind || r.From != before.From || r.Base != before.Base {
			t.Fatalf("missing %v: %+v, before the link %+v", missing, r, before)
		}
	}
}

// A page isn't kept by hand for a file its bytes prove, for one a service
// knows, nor for a file that changed; and a database made again from the
// records, with nothing kept of before, still unlinks.
func TestLinkByHandRefusesWhatItCantStandFor(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	p := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
	f.scan(t)
	id, sum := f.hashed(t, "loras/moon.safetensors")
	same := pageFile()
	same.File.SHA256 = sum
	if why, _ := f.l.LinkByHand(t.Context(), id, same); !strings.Contains(why, "has the same bytes") {
		t.Fatalf("a file of its bytes linked by hand: %q", why)
	}
	unnamed := pageFile()
	unnamed.File.Identity = ""
	if why, _ := f.l.LinkByHand(t.Context(), id, unnamed); why == "" {
		t.Fatal("a file with no identity linked")
	}
	if why, err := f.l.LinkByHand(t.Context(), id, pageFile()); why != "" || err != nil {
		t.Fatalf("not linked: %q %v", why, err)
	}
	// With nothing kept of before: the link goes, and the record with it.
	f.exec(t, `DELETE FROM identified`)
	if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
		t.Fatalf("not unlinked with nothing kept: %q %v", why, err)
	}
	if identity, linked, file := f.linkedRow(t, id); identity != "" || linked != "" || file != "" {
		t.Fatalf("unlinked: identity %q, linked %q, file %q", identity, linked, file)
	}
	if d, _ := f.l.ModelDetail(t.Context(), id); d.Title != "" || d.Source != "" || d.Service != nil || d.Status != "unidentified" {
		t.Fatalf("unlinked %+v", d)
	}
	if _, err := os.Stat(p + ".json"); !os.IsNotExist(err) {
		t.Fatalf("the link's record stays: %v", err)
	}

	if why, err := f.l.Identify(t.Context(), id, knownFile(sum), sum, false); why != "" || err != nil {
		t.Fatalf("not identified: %q %v", why, err)
	}
	if why, _ := f.l.LinkByHand(t.Context(), id, pageFile()); why != "a service is known for it already" {
		t.Fatalf("an identified model linked by hand: %q", why)
	}
}

// A model linked by hand with nothing kept of before the link (a database
// made again from the records), read again from the other site or
// identified over the link, then restored: its record keeps the note, its
// hash and the kind the person chose, as Unlink alone keeps them. The write
// over the link kept no record from before, so Restore left the note alone.
func TestRestoreAfterAWriteOverALinkWithNothingKeptKeepsTheHash(t *testing.T) {
	for _, how := range []string{"unlink", "read again", "identify"} {
		t.Run(how, func(t *testing.T) {
			f := newFixture(t)
			f.add(t, "models")
			p := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
			f.withRecord(t, "models/loras/moon.safetensors", "mine")
			f.scan(t)
			id, sum := f.hashed(t, "loras/moon.safetensors")
			if why, err := f.l.LinkByHand(t.Context(), id, pageFile()); why != "" || err != nil {
				t.Fatalf("not linked: %q %v", why, err)
			}
			r, err := sidecar.ReadRecord(p + ".json")
			if err != nil {
				t.Fatal(err)
			}
			r.Classification = sidecar.Classification{Category: "checkpoint", Confidence: "person"}
			if _, err := sidecar.WriteRecord(p+".json", r); err != nil {
				t.Fatal(err)
			}
			f.exec(t, `DELETE FROM identified WHERE model_id = ?`, id) // made again from the records
			switch how {
			case "read again":
				red := pageFile()
				red.Resolved.About.Page = "https://civitai.red/models/5000?modelVersionId=555"
				if why, err := f.l.ReadAgain(t.Context(), id, red, true); why != "" || err != nil {
					t.Fatalf("not read again: %q %v", why, err)
				}
			case "identify":
				if why, err := f.l.Identify(t.Context(), id, knownFile(sum), sum, false); why != "" || err != nil {
					t.Fatalf("not identified: %q %v", why, err)
				}
			}
			if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
				t.Fatalf("not restored: %q %v", why, err)
			}
			r, err = sidecar.ReadRecord(p + ".json")
			if err != nil || r.Note != "mine" || r.Integrity.SHA256 != sum || r.Source.Provider != "" ||
				r.Classification.Category != "checkpoint" || r.Classification.Confidence != "person" {
				t.Errorf("restored, the record holds hash %q (want %q), note %q, provider %q, kind %+v: %v",
					r.Integrity.SHA256, sum, r.Note, r.Source.Provider, r.Classification, err)
			}
		})
	}
}

// A later match by its bytes replaces the hand link: the model is identified
// in the ordinary way, its record says so, and Restore goes back to what it
// was before the link, not to the link.
func TestAMatchByBytesReplacesTheHandLink(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	p := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
	f.scan(t)
	id, sum := f.hashed(t, "loras/moon.safetensors")
	if why, err := f.l.LinkByHand(t.Context(), id, pageFile()); why != "" || err != nil {
		t.Fatalf("not linked: %q %v", why, err)
	}
	f.exec(t, `UPDATE models SET update_state = 'update', update_to = '{"link":"https://civitai.com/models/5000?modelVersionId=556","name":"v4.0"}' WHERE id = ?`, id)
	k := knownFile(sum)
	k.File.Identity = source.CivitaiIdentity(777, 902)
	k.Resolved.About.ModelName, k.Resolved.About.VersionName, k.Resolved.About.VersionID, k.Resolved.About.Triggers = "River", "v1.0", 777, nil
	if why, err := f.l.Identify(t.Context(), id, k, sum, false); why != "" || err != nil {
		t.Fatalf("not identified: %q %v", why, err)
	}
	f.scan(t)
	d, err := f.l.ModelDetail(t.Context(), id)
	if err != nil || string(d.Identity) != source.CivitaiIdentity(777, 902) || d.Linked || d.LinkedFile != "" || d.Title != "River" ||
		d.Version != "v1.0" || len(d.Triggers) != 0 || d.Update != nil {
		t.Fatalf("identified over the link %+v %v", d, err)
	}
	if identity, linked, file := f.linkedRow(t, id); identity != source.CivitaiIdentity(777, 902) || linked != "" || file != "" {
		t.Fatalf("the row's identity %q, linked %q, file %q", identity, linked, file)
	}
	if r, err := sidecar.ReadRecord(p + ".json"); err != nil || r.Source.LinkedBy != "" || r.Source.VersionID != 777 || r.Integrity.SHA256 != sum {
		t.Fatalf("the record %+v %v", r, err)
	}
	if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
		t.Fatalf("not restored: %q %v", why, err)
	}
	if d, _ := f.l.ModelDetail(t.Context(), id); d.Identity != nil || d.Linked || d.Title != "" || d.Source != "" {
		t.Fatalf("restored to the link, not to what it was: %+v", d)
	}
	if _, err := os.Stat(p + ".json"); !os.IsNotExist(err) {
		t.Fatalf("it had no record before the link, and has one now: %v", err)
	}

	// Another tool's file that names its hash identifies it too, at a scan.
	if why, err := f.l.LinkByHand(t.Context(), id, pageFile()); why != "" || err != nil {
		t.Fatalf("not linked again: %q %v", why, err)
	}
	f.file(t, "models/loras/moon.civitai.info", []byte(`{"id": 888, "modelId": 6000, "files": [{"id": 903, "hashes": {"SHA256": "`+sum+`"}}]}`))
	f.scan(t)
	if identity, linked, _ := f.linkedRow(t, id); identity != source.CivitaiIdentity(888, 903) || linked != "" {
		t.Fatalf("a hash another tool's file names: identity %q, linked %q", identity, linked)
	}
}

// claimInfo is another tool's .civitai.info that names a file's SHA256 as
// file 903 of version 300 of Civitai's model 30.
func claimInfo(sum string) []byte {
	return []byte(`{"id": 300, "modelId": 30, "name": "v3.0", "baseModel": "Pony", "trainedWords": ["thirty"],
		"model": {"name": "Thirty", "type": "LORA", "nsfw": false}, "files": [{"id": 903, "hashes": {"SHA256": "` + strings.ToUpper(sum) + `"}}]}`)
}

// A hash another tool's file names identifies a model linked by hand only
// by unlinking it first: nothing of the page stays under the new identity,
// in the row, in what an update check asks, or in our record. With its hash
// known the scan does it; with none yet, the hash job (#280's review).
func TestAHashAnotherToolsFileNamesUnlinksAHandLinkFirst(t *testing.T) {
	for _, hashed := range []bool{true, false} {
		name := "its hash known"
		if !hashed {
			name = "hashed by the job"
		}
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.add(t, "models")
			data := loraBytes(1, 64<<10)
			p := f.file(t, "models/loras/old.safetensors", data)
			f.scan(t)
			id := f.byRel(t, "loras/old.safetensors").ID
			if hashed {
				f.hashed(t, "loras/old.safetensors")
			}
			if why, err := f.l.LinkByHand(t.Context(), id, pageFile()); why != "" || err != nil {
				t.Fatalf("not linked: %q %v", why, err)
			}
			// As an update check of the page left it.
			f.exec(t, `UPDATE models SET update_state = 'update', update_to = '{"link":"https://civitai.com/models/5000?modelVersionId=556","name":"v4.0"}' WHERE id = ?`, id)
			f.file(t, "models/loras/old.civitai.info", claimInfo(sum(data)))
			f.scan(t)
			if !hashed {
				if j := f.waitJob(t, "hash"); j.State != jobs.Done {
					t.Fatalf("the hashing job: %+v", j)
				}
			}
			claim := source.CivitaiIdentity(300, 903)
			if identity, linked, file := f.linkedRow(t, id); identity != claim || linked != "" || file != "" {
				t.Fatalf("the row's identity %q, linked %q, file %q", identity, linked, file)
			}
			d, err := f.l.ModelDetail(t.Context(), id)
			if err != nil || d.Linked || d.Title != "Thirty" || d.Version != "v3.0" || d.Base != "Pony" || strings.Join(d.Triggers, ",") != "thirty" ||
				d.Update != nil || d.Source != source.Civitai || d.Service != nil && (d.Service.ModelID == 5000 || d.Service.Page != "") {
				t.Fatalf("the page's word stays under the claim's identity: %+v (service %+v) %v", d, d.Service, err)
			}
			up, err := f.l.Updatable(t.Context(), Selection{IDs: []int64{id}})
			if err != nil || len(up) != 1 || up[0].Version != 300 || up[0].Model != 30 || up[0].Linked || up[0].VersionName != "v3.0" {
				t.Fatalf("an update check would ask %+v %v", up, err)
			}
			if _, err := os.Stat(p + ".json"); !os.IsNotExist(err) {
				t.Fatalf("the hand link's record stays: %v", err)
			}
			var kept int
			f.db.Read().QueryRow(`SELECT count(*) FROM identified WHERE model_id = ?`, id).Scan(&kept)
			if why, _, _ := f.l.Restore(t.Context(), id); kept != 0 || why != "no details from before it was identified were kept" {
				t.Fatalf("%d rows kept of the link; Restore answers %q", kept, why)
			}
			// A scan afterwards changes nothing.
			f.scan(t)
			if identity, linked, _ := f.linkedRow(t, id); identity != claim || linked != "" {
				t.Fatalf("after a scan: identity %q, linked %q", identity, linked)
			}
		})
	}
}

// A page isn't kept by hand over a file's own bytes: with another tool's
// file beside it that names its hash, the model is identified by that.
func TestLinkByHandGivesWayToAHashAFileBesideItNames(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	data := loraBytes(1, 64<<10)
	f.file(t, "models/loras/old.safetensors", data)
	f.scan(t)
	id, _ := f.hashed(t, "loras/old.safetensors")
	// Come since the scan, which would have taken it.
	f.file(t, "models/loras/old.civitai.info", claimInfo(sum(data)))
	why, err := f.l.LinkByHand(t.Context(), id, pageFile())
	if err != nil || !strings.Contains(why, "gives its hash") {
		t.Fatalf("linked over a hash a file beside it names: %q %v", why, err)
	}
	if identity, linked, _ := f.linkedRow(t, id); identity != source.CivitaiIdentity(300, 903) || linked != "" {
		t.Fatalf("identity %q, linked %q", identity, linked)
	}
	if d, _ := f.l.ModelDetail(t.Context(), id); d.Title != "Thirty" || d.Linked {
		t.Fatalf("it is %+v", d)
	}
}

// stopped runs act with the library stopped (as a kill would) once it has
// kept what a model was, before it writes anything else.
func (f *fixture) stopped(t testing.TB, act func()) {
	t.Helper()
	f.l.kept = func() { panic("stopped") }
	defer func() {
		f.l.kept = nil
		if recover() == nil {
			t.Fatal("it wasn't stopped")
		}
	}()
	act()
}

// An identify over a hand link that is stopped once it has kept what the
// model was leaves it to restore: the model is still linked, Unlink takes
// it back to what it was before the link, and trying again keeps that too,
// not an empty past (#280's review).
func TestAnIdentifyStoppedOverAHandLinkLeavesItToRestore(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	p := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
	f.withRecord(t, "models/loras/moon.safetensors", "mine")
	f.scan(t)
	id, sum := f.hashed(t, "loras/moon.safetensors")
	before, _ := f.l.ModelDetail(t.Context(), id)
	link := func() {
		t.Helper()
		if why, err := f.l.LinkByHand(t.Context(), id, pageFile()); why != "" || err != nil {
			t.Fatalf("not linked: %q %v", why, err)
		}
	}
	k := knownFile(sum)
	k.File.Identity = source.CivitaiIdentity(777, 902)

	link()
	f.stopped(t, func() { f.l.Identify(t.Context(), id, k, sum, false) })
	d, err := f.l.ModelDetail(t.Context(), id)
	if err != nil || !d.Linked || d.Identity != nil || d.Identified == nil {
		t.Fatalf("stopped, it is %+v %v: linked still, and to be restored", d, err)
	}
	if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
		t.Fatalf("not unlinked after the stop: %q %v", why, err)
	}
	if d, _ := f.l.ModelDetail(t.Context(), id); d.Linked || d.Identity != nil || d.Title != before.Title || d.Source != "" || d.Note != "mine" {
		t.Fatalf("unlinked %+v", d)
	}
	if r, err := sidecar.ReadRecord(p + ".json"); err != nil || r.Source.Provider != "" || r.Note != "mine" {
		t.Fatalf("the record %+v %v", r, err)
	}

	// Stopped, then tried again: what it was before the link is still kept.
	link()
	f.stopped(t, func() { f.l.Identify(t.Context(), id, k, sum, false) })
	if why, err := f.l.Identify(t.Context(), id, k, sum, false); why != "" || err != nil {
		t.Fatalf("not identified at the second try: %q %v", why, err)
	}
	var kind string
	var record bool
	if err := f.db.Read().QueryRow(`SELECT json_extract(was, '$.kind'), record IS NOT NULL FROM identified WHERE model_id = ?`, id).
		Scan(&kind, &record); err != nil || kind != before.Kind || !record {
		t.Fatalf("it keeps kind %q and a record %v of before, want %q and one: %v", kind, record, before.Kind, err)
	}
	if d, _ := f.l.ModelDetail(t.Context(), id); string(d.Identity) != source.CivitaiIdentity(777, 902) || d.Linked || d.Identified == nil {
		t.Fatalf("identified %+v", d)
	}
	if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
		t.Fatalf("not restored: %q %v", why, err)
	}
	if d, _ := f.l.ModelDetail(t.Context(), id); d.Linked || d.Identity != nil || d.Title != before.Title || d.Source != "" {
		t.Fatalf("restored %+v", d)
	}
}

// An identify over a hand link stopped once it wrote its record, before its
// row, leaves a record that says the service's file, not the link: Unlink of
// the model, missing or present, puts back the record from before all the
// same, so the file found again isn't identified by it (the review of #292).
func TestUnlinkAfterAnIdentifyStoppedAtItsRecord(t *testing.T) {
	for _, missing := range []bool{false, true} {
		f := newFixture(t)
		f.add(t, "models")
		p := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
		f.withRecord(t, "models/loras/moon.safetensors", "mine")
		f.scan(t)
		id, sum := f.hashed(t, "loras/moon.safetensors")
		if why, err := f.l.LinkByHand(t.Context(), id, pageFile()); why != "" || err != nil {
			t.Fatalf("not linked: %q %v", why, err)
		}
		k := knownFile(sum)
		f.stopped(t, func() { f.l.Identify(t.Context(), id, k, sum, false) })
		// As Identify writes it next, before its row.
		fi, _ := os.Stat(p)
		r := identifiedRecord(k, "moon.safetensors", fi.Size())
		r.Integrity.SHA256 = sum
		if _, err := sidecar.WriteRecord(p+".json", r); err != nil {
			t.Fatal(err)
		}
		away := filepath.Join(f.dir, "away.safetensors")
		if missing {
			if err := os.Rename(p, away); err != nil {
				t.Fatal(err)
			}
			f.scan(t)
		}
		if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
			t.Fatalf("missing %v: not unlinked: %q %v", missing, why, err)
		}
		if r, err := sidecar.ReadRecord(p + ".json"); err != nil || r.Source.Provider != "" || r.Source.VersionID != 0 || r.Note != "mine" {
			t.Fatalf("missing %v: the record %+v %v", missing, r.Source, err)
		}
		if missing {
			if err := os.Rename(away, p); err != nil {
				t.Fatal(err)
			}
		}
		f.scan(t)
		if d, _ := f.l.ModelDetail(t.Context(), id); d.Identity != nil || d.Linked || d.Source != "" || d.Note != "mine" {
			t.Fatalf("missing %v: found again %+v", missing, d)
		}
	}
}

// An identify stopped once its record and .civitai.info are written, before
// its row, then tried again before a scan: the second took the files the
// first wrote for what the model was, keeping its record over the one from
// before and no .civitai.info, so Restore put back nothing. What the first
// kept stays, and Restore takes the model back to it.
func TestAnIdentifyStoppedAfterItsFilesAndTriedAgainLeavesItToRestore(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	p := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
	f.withRecord(t, "models/loras/moon.safetensors", "mine")
	f.scan(t)
	id, sum := f.hashed(t, "loras/moon.safetensors")

	ctx, cancel := context.WithCancel(t.Context())
	f.l.kept = cancel // stopped once what it was is kept: its files are written, its row isn't
	why, err := f.l.Identify(ctx, id, knownFile(sum), sum, true)
	f.l.kept = nil
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("the first identify wasn't stopped at its row: %q %v", why, err)
	}
	if r, _ := sidecar.ReadRecord(p + ".json"); r.Source.Provider != "civitai" {
		t.Fatalf("the stop came before the record was written: %+v", r.Source)
	}
	if identity, _, _ := f.linkedRow(t, id); identity != "" {
		t.Fatalf("the row was written: %q", identity)
	}

	if why, err := f.l.Identify(t.Context(), id, knownFile(sum), sum, true); why != "" || err != nil {
		t.Fatalf("not identified the second time: %q %v", why, err)
	}
	if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
		t.Fatalf("not restored: %q %v", why, err)
	}
	if r, err := sidecar.ReadRecord(p + ".json"); err != nil || r.Source.Provider != "" || r.Note != "mine" {
		t.Errorf("restored, the record says provider %q model %q, note %q: %v", r.Source.Provider, r.Source.ModelName, r.Note, err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(p), "moon.civitai.info")); !os.IsNotExist(err) {
		t.Errorf("restored, the .civitai.info identify wrote is there: %v", err)
	}
	f.scan(t)
	if d, _ := f.l.ModelDetail(t.Context(), id); d.Identity != nil || d.Source != "" || d.Note != "mine" {
		t.Errorf("restored and scanned: %+v", d)
	}
}

// A missing model linked by hand that is relinked to a file keeps its page
// while neither has an identity, and gives it up for the file's identity:
// its row never holds both.
func TestRelinkingAModelLinkedByHandKeepsOrGivesUpItsPage(t *testing.T) {
	for _, identified := range []bool{false, true} {
		name := "to a file no service knows"
		if identified {
			name = "to a file a service knows"
		}
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.add(t, "models")
			f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
			f.scan(t)
			m := f.byRel(t, "loras/moon.safetensors").ID
			if why, err := f.l.LinkByHand(t.Context(), m, pageFile()); why != "" || err != nil {
				t.Fatalf("not linked: %q %v", why, err)
			}
			f.moveAway(t, "models/loras/moon.safetensors", "models/other/moonlight.safetensors")
			f.scan(t)
			if _, linked, _ := f.linkedRow(t, m); f.byRel(t, "loras/moon.safetensors").State != "missing" || linked == "" {
				t.Fatalf("missing, it is linked to %q", linked)
			}
			n := f.byRel(t, "other/moonlight.safetensors").ID
			theirs := source.CivitaiIdentity(777, 902)
			if identified {
				f.exec(t, `UPDATE models SET identity = ?, source = 'civitai' WHERE id = ?`, theirs, n)
			}
			if why, err := f.l.Relink(t.Context(), m, n); why != "" || err != nil {
				t.Fatalf("not relinked: %q %v", why, err)
			}
			identity, linked, file := f.linkedRow(t, m)
			switch {
			case identified && (identity != theirs || linked != "" || file != ""):
				t.Fatalf("relinked to an identified file: identity %q, linked %q, file %q", identity, linked, file)
			case !identified && (identity != "" || linked != pageFile().File.Identity || file != "moonlit_lake_v3.safetensors"):
				t.Fatalf("relinked to an unidentified file: identity %q, linked %q, file %q", identity, linked, file)
			}
		})
	}
}

// Restore waits for a move too: its record put back and the .civitai.info
// it took away were where the model was leaving, so the moved model kept
// the service's word, and what was kept of before, used up, was gone.
func TestNothingIsRestoredWhileTheModelMoves(t *testing.T) {
	f := newFixture(t)
	f.l.volumes = func(string, string) bool { return false }
	root := f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
	f.withRecord(t, "models/loras/moon.safetensors", "mine")
	f.scan(t)
	id, sum := f.hashed(t, "loras/moon.safetensors")
	if why, err := f.l.Identify(t.Context(), id, knownFile(sum), sum, true); why != "" || err != nil {
		t.Fatalf("not identified: %q %v", why, err)
	}
	synced, goOn := make(chan struct{}), make(chan struct{})
	f.l.step = func(s string) {
		if s == stepSynced {
			close(synced)
			<-goOn
		}
	}
	f.events()
	job, err := f.l.Move(t.Context(), ids(id), to(root, "loras/SDXL"))
	if err != nil {
		t.Fatal(err)
	}
	<-synced
	why, _, err := f.l.Restore(t.Context(), id)
	close(goOn)
	f.waitMove(t, job)
	f.l.step = nil
	if why != "it is being moved" || err != nil {
		t.Errorf("Restore while it moves: %q, %v", why, err)
	}
	// Moved, it is restored as it would have been.
	f.scan(t)
	if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
		t.Fatalf("Restore after the move: %q, %v", why, err)
	}
	r, err := sidecar.ReadRecord(filepath.Join(f.dir, "models/loras/SDXL/moon.safetensors.json"))
	if err != nil || r.Source.Provider != "" || r.Note != "mine" {
		t.Errorf("its record after: provider %q, note %q, %v", r.Source.Provider, r.Note, err)
	}
	if identity, _, _ := f.linkedRow(t, id); identity != "" {
		t.Errorf("it is still identified: %q", identity)
	}
}

// A move that takes the model after an identify looked, and before it writes
// its files, stops it too: the journal is read again just before the files.
// Identified again once the move is done, it restores to what it was.
func TestAMoveThatStartsAsAnIdentifyRunsStopsIt(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
	f.withRecord(t, "models/loras/moon.safetensors", "mine")
	f.scan(t)
	id, sum := f.hashed(t, "loras/moon.safetensors")
	f.l.kept = func() { f.exec(t, `INSERT INTO moves (model_id, plan, phase) VALUES (?, '{}', 'copying')`, id) }
	why, err := f.l.Identify(t.Context(), id, knownFile(sum), sum, true)
	f.l.kept = nil
	if why != "it is being moved" || err != nil {
		t.Fatalf("as a move takes it: %q %v", why, err)
	}
	if files := f.files(t, "models"); !slices.Equal(files, []string{"loras/moon.safetensors", "loras/moon.safetensors.json"}) {
		t.Errorf("files written while it moves: %q", files)
	}
	f.exec(t, `DELETE FROM moves WHERE model_id = ?`, id)
	if why, err := f.l.Identify(t.Context(), id, knownFile(sum), sum, true); why != "" || err != nil {
		t.Fatalf("after the move: %q %v", why, err)
	}
	if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
		t.Fatalf("Restore: %q %v", why, err)
	}
	if r, err := sidecar.ReadRecord(filepath.Join(f.dir, "models/loras/moon.safetensors.json")); err != nil || r.Source.Provider != "" || r.Note != "mine" {
		t.Errorf("restored, its record: provider %q, note %q, %v", r.Source.Provider, r.Note, err)
	}
}

// Restore looks for a move again just before its files, as an identify
// does: one that took the model after its first look had the record put
// back where the model was leaving, and what was kept used up.
func TestAMoveThatStartsAsARestoreRunsStopsIt(t *testing.T) {
	f := newFixture(t)
	f.l.volumes = func(string, string) bool { return false }
	root := f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
	f.withRecord(t, "models/loras/moon.safetensors", "mine")
	f.scan(t)
	id, sum := f.hashed(t, "loras/moon.safetensors")
	if why, err := f.l.Identify(t.Context(), id, knownFile(sum), sum, true); why != "" || err != nil {
		t.Fatalf("not identified: %q %v", why, err)
	}
	synced, goOn := make(chan struct{}), make(chan struct{})
	f.l.step = func(s string) {
		if s == stepSynced {
			close(synced)
			<-goOn
		}
	}
	f.events()
	var started atomic.Bool
	var job jobs.Job
	// Restore asks for the records folder after its look for a move and
	// before its files: the move starts there, and gets to its copies.
	f.l.opts.Records = func() string {
		if started.CompareAndSwap(false, true) {
			j, err := f.l.Move(t.Context(), ids(id), to(root, "loras/SDXL"))
			if err != nil {
				t.Error(err)
				return ""
			}
			job = j
			<-synced
		}
		return ""
	}
	why, _, err := f.l.Restore(t.Context(), id)
	f.l.opts.Records = nil
	close(goOn)
	f.waitMove(t, job)
	f.l.step = nil
	t.Logf("Restore as a move starts after its look: why=%q err=%v", why, err)
	f.scan(t)
	r, rerr := sidecar.ReadRecord(filepath.Join(f.dir, "models/loras/SDXL/moon.safetensors.json"))
	t.Logf("the moved model's record: provider %q, note %q, %v", r.Source.Provider, r.Note, rerr)
	identity, _, _ := f.linkedRow(t, id)
	t.Logf("the moved model's identity after a scan: %q", identity)
	why2, _, err2 := f.l.Restore(t.Context(), id)
	t.Logf("Restore after the move: why=%q err=%v", why2, err2)
	if why == "" && (r.Source.Provider != "" || identity != "") {
		t.Errorf("Restore answered done, and the moved model has the service's word: provider %q identity %q; Restore again: %q",
			r.Source.Provider, identity, why2)
	}
}

// And a move that starts later still, as Restore reads its files again for
// its row, stops its row: the move is looked for in the write that uses up
// what was kept, so that stays to restore from once the move is done. (One
// that starts as Restore writes its files waits for the model's lock.)
func TestAMoveThatStartsAsARestoreWritesStopsItsRow(t *testing.T) {
	f := newFixture(t)
	f.l.volumes = func(string, string) bool { return false }
	root := f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
	f.withRecord(t, "models/loras/moon.safetensors", "mine")
	f.scan(t)
	id, sum := f.hashed(t, "loras/moon.safetensors")
	if why, err := f.l.Identify(t.Context(), id, knownFile(sum), sum, true); why != "" || err != nil {
		t.Fatalf("not identified: %q %v", why, err)
	}
	synced, goOn := make(chan struct{}), make(chan struct{})
	f.l.step = func(s string) {
		if s == stepSynced {
			close(synced)
			<-goOn
		}
	}
	f.events()
	var calls atomic.Int32
	var job jobs.Job
	f.l.opts.Records = func() string {
		if calls.Add(1) == 3 { // recordsReachable's, before the second look, then the record's, under the lock
			j, err := f.l.Move(t.Context(), ids(id), to(root, "loras/SDXL"))
			if err != nil {
				t.Error(err)
				return ""
			}
			job = j
			<-synced
		}
		return ""
	}
	why, _, err := f.l.Restore(t.Context(), id)
	f.l.opts.Records = nil
	close(goOn)
	m := f.waitMove(t, job)
	f.l.step = nil
	if why != "it is being moved" || err != nil || !strings.HasPrefix(m.text, "Moved 1 model") {
		t.Fatalf("Restore: %q, %v; the move: %q", why, err, m.text)
	}
	// What was kept is still there: restored once the move is done.
	f.scan(t)
	if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
		t.Fatalf("Restore after the move: %q, %v", why, err)
	}
	r, err := sidecar.ReadRecord(filepath.Join(f.dir, "models/loras/SDXL/moon.safetensors.json"))
	if err != nil || r.Source.Provider != "" || r.Note != "mine" {
		t.Errorf("its record after: provider %q, note %q, %v", r.Source.Provider, r.Note, err)
	}
	if identity, _, _ := f.linkedRow(t, id); identity != "" {
		t.Errorf("it is still identified: %q", identity)
	}
}

// An identify looks for a move in the write of its row too. One that took
// the model after the files were written carries them, and writes the row
// from them itself: the identify answers that it is being moved, nothing is
// written twice or lost, and Restore still goes back to what it was.
func TestAMoveThatStartsAsAnIdentifyWritesItsRowStopsIt(t *testing.T) {
	f := newFixture(t)
	f.l.volumes = func(string, string) bool { return false }
	root := f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
	f.withRecord(t, "models/loras/moon.safetensors", "mine")
	f.scan(t)
	id, sum := f.hashed(t, "loras/moon.safetensors")
	synced, goOn := make(chan struct{}), make(chan struct{})
	f.l.step = func(s string) {
		if s == stepSynced {
			close(synced)
			<-goOn
		}
	}
	f.events()
	var calls atomic.Int32
	var job jobs.Job
	// The first read of the records folder is before its files, the second
	// (the files beside it, read for its row) after: the move starts there.
	f.l.opts.Records = func() string {
		if calls.Add(1) == 2 {
			j, err := f.l.Move(t.Context(), ids(id), to(root, "loras/SDXL"))
			if err != nil {
				t.Error(err)
				return ""
			}
			job = j
			<-synced
		}
		return ""
	}
	why, err := f.l.Identify(t.Context(), id, knownFile(sum), sum, true)
	f.l.opts.Records = nil
	close(goOn)
	m := f.waitMove(t, job)
	f.l.step = nil
	if why != "it is being moved" || err != nil || !strings.HasPrefix(m.text, "Moved 1 model") {
		t.Fatalf("Identify: %q, %v; the move: %q", why, err, m.text)
	}
	r, err := sidecar.ReadRecord(filepath.Join(f.dir, "models/loras/SDXL/moon.safetensors.json"))
	identity, _, _ := f.linkedRow(t, id)
	if err != nil || (r.Source.Provider != "") != (identity != "") {
		t.Errorf("the row and the record disagree: identity %q, record provider %q, %v", identity, r.Source.Provider, err)
	}
	if identity != "" {
		if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
			t.Fatalf("Restore: %q, %v", why, err)
		}
		if r, err := sidecar.ReadRecord(filepath.Join(f.dir, "models/loras/SDXL/moon.safetensors.json")); err != nil || r.Source.Provider != "" || r.Note != "mine" {
			t.Errorf("restored, its record: provider %q, note %q, %v", r.Source.Provider, r.Note, err)
		}
	}
}

// A note saved while an identify, a read again or a restore fills in the
// model is what its row and its record say afterwards: one saved as its
// record is written waits for that write, which would keep the note it read
// before; one saved after its files are read for its row isn't put back by
// them (#355).
func TestANoteSavedWhileAModelIsFilledInStays(t *testing.T) {
	fills := map[string]func(t *testing.T, f *fixture) (id int64, fill func()){
		"identify": func(t *testing.T, f *fixture) (int64, func()) {
			f.add(t, "models")
			f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
			f.withRecord(t, "models/loras/moon.safetensors", "mine")
			f.scan(t)
			id, sum := f.hashed(t, "loras/moon.safetensors")
			return id, func() {
				if why, err := f.l.Identify(t.Context(), id, knownFile(sum), sum, true); why != "" || err != nil {
					t.Errorf("not identified: %q %v", why, err)
				}
			}
		},
		"read again": func(t *testing.T, f *fixture) (int64, func()) {
			id, sum, _ := f.identified(t)
			f.changeModel(t, id, `{"note": "mine"}`)
			return id, func() {
				if why := f.readAgain(t, id, redFile(sum)); why != "" {
					t.Errorf("not read again: %q", why)
				}
			}
		},
		"restore": func(t *testing.T, f *fixture) (int64, func()) {
			id, _, _ := f.identified(t)
			f.changeModel(t, id, `{"note": "mine"}`)
			return id, func() {
				if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
					t.Errorf("not restored: %q %v", why, err)
				}
			}
		},
	}
	for name, setUp := range fills {
		for _, step := range []string{stepFilling, stepFilled} {
			t.Run(name+" at "+step, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					f := newFixture(t)
					id, fill := setUp(t, f)
					early, errs := f.heldAt(t, step, fill, func() error {
						_, err := f.l.ChangeModel(context.Background(), id, ModelChange{Note: ptr("newer"), Adult: Nullable[bool]{Set: true, Value: ptr(true)}})
						return err
					})
					if errs[0] != nil {
						t.Fatal(errs[0])
					}
					if step == stepFilling && early != 0 {
						t.Error("the note was saved while the record was being written")
					}
					f.recordIsRow(t, id, "loras/moon.safetensors")
					if d, err := f.l.ModelDetail(t.Context(), id); err != nil || d.Note != "newer" || d.AdultMark == nil || !*d.AdultMark {
						t.Errorf("its row: note %q, adult %v, %v", d.Note, d.AdultMark, err)
					}
				})
			})
		}
	}
}

// A note changed and changed back while an identify, a read again or a
// restore fills in the model is still the person's: the files it read in
// between said the other, and the row says the last (#355).
func TestANoteChangedBackWhileAModelIsFilledInStays(t *testing.T) {
	rel := "models/loras/moon.safetensors"
	fills := map[string]func(t *testing.T, f *fixture) (id int64, fill func()){
		"identify": func(t *testing.T, f *fixture) (int64, func()) {
			f.add(t, "models")
			f.file(t, rel, loraBytes(1, 64<<10))
			f.withRecord(t, rel, "mine")
			f.scan(t)
			id, sum := f.hashed(t, "loras/moon.safetensors")
			f.l.kept = func() { f.l.kept = nil; f.changeModel(t, id, `{"note": "B"}`) }
			return id, func() {
				if why, err := f.l.Identify(t.Context(), id, knownFile(sum), sum, true); why != "" || err != nil {
					t.Errorf("not identified: %q %v", why, err)
				}
			}
		},
		"read again": func(t *testing.T, f *fixture) (int64, func()) {
			id, sum, _ := f.identified(t)
			f.changeModel(t, id, `{"note": "mine"}`)
			f.l.kept = func() { f.l.kept = nil; f.changeModel(t, id, `{"note": "B"}`) }
			return id, func() {
				if why := f.readAgain(t, id, redFile(sum)); why != "" {
					t.Errorf("not read again: %q", why)
				}
			}
		},
		"restore": func(t *testing.T, f *fixture) (int64, func()) {
			id, _, _ := f.identified(t)
			f.changeModel(t, id, `{"note": "mine"}`)
			// No step comes before restore's lock but the one under it: a
			// change saved just before the lock was taken, as ChangeModel
			// writes it.
			f.l.step = func(s string) {
				if s != stepFilling {
					return
				}
				f.l.personal.edited(id)
				if err := f.l.db.Write(t.Context(), func(tx *sql.Tx) error {
					_, err := tx.Exec(`UPDATE models SET note = 'B' WHERE id = ?`, id)
					return err
				}); err != nil {
					t.Error(err)
				}
				if _, err := sidecar.SetPersonal(filepath.Join(f.dir, rel+".json"), "moon.safetensors", "B", nil); err != nil {
					t.Error(err)
				}
			}
			return id, func() {
				if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
					t.Errorf("not restored: %q %v", why, err)
				}
			}
		},
	}
	for name, setUp := range fills {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			id, fill := setUp(t, f)
			before := f.l.step
			f.l.step = func(s string) {
				if before != nil {
					before(s)
				}
				if s == stepFilled {
					f.l.step = nil
					f.changeModel(t, id, `{"note": "mine"}`)
				}
			}
			fill()
			f.l.step, f.l.kept = nil, nil
			if d, err := f.l.ModelDetail(t.Context(), id); err != nil || d.Note != "mine" {
				t.Errorf("its row: note %q, %v", d.Note, err)
			}
			f.recordIsRow(t, id, "loras/moon.safetensors")
		})
	}
}

// A selection marked adult, or a restore's change, is counted as the
// person's: changed and changed back by them while a read again fills in the
// model, it is still theirs (#355).
func TestMarksAndRestoresChangedBackWhileAModelIsFilledInStay(t *testing.T) {
	changes := map[string]func(t *testing.T, f *fixture, id int64, back bool){
		"a selection marked adult": func(t *testing.T, f *fixture, id int64, back bool) {
			if _, err := f.l.MarkAdult(t.Context(), Selection{IDs: []int64{id}}, !back); err != nil {
				t.Error(err)
			}
		},
		"a restore": func(t *testing.T, f *fixture, id int64, back bool) {
			was, to := Personal{Note: "mine", Adult: ptr(false)}, Personal{Note: "B", Adult: ptr(true)}
			if back {
				was, to = to, was
			}
			if skipped, err := f.l.SetPersonal(t.Context(), []PersonalChange{{ID: id, Was: was, To: to}}); err != nil || len(skipped) > 0 {
				t.Errorf("skipped %v, %v", skipped, err)
			}
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			id, sum, _ := f.identified(t)
			f.changeModel(t, id, `{"note": "mine", "adult": false}`)
			f.l.kept = func() { f.l.kept = nil; change(t, f, id, false) }
			f.l.step = func(s string) {
				if s == stepFilled {
					f.l.step = nil
					change(t, f, id, true)
				}
			}
			if why := f.readAgain(t, id, redFile(sum)); why != "" {
				t.Fatalf("not read again: %q", why)
			}
			f.l.step, f.l.kept = nil, nil
			d, err := f.l.ModelDetail(t.Context(), id)
			if err != nil || d.AdultMark == nil || *d.AdultMark {
				t.Errorf("its row: adult %v, %v", d.AdultMark, err)
			}
			if name == "a restore" && d.Note != "mine" {
				t.Errorf("its row: note %q", d.Note)
			}
			f.recordIsRow(t, id, "loras/moon.safetensors")
		})
	}
}

// A note and a mark our record gained outside the app since the last scan
// are read by an identify, a read again or a restore as a scan reads them:
// the row says them, and a change of the mark alone afterwards keeps the
// note in the record (#355).
func TestARecordsNoteFromOutsideIsReadWhenAModelIsFilledIn(t *testing.T) {
	record := "models/loras/moon.safetensors.json"
	outside := func(t *testing.T, f *fixture) {
		t.Helper()
		if _, err := sidecar.SetPersonal(filepath.Join(f.dir, record), "moon.safetensors", "from the record", ptr(false)); err != nil {
			t.Fatal(err)
		}
	}
	fills := map[string]func(t *testing.T, f *fixture) int64{
		"identify": func(t *testing.T, f *fixture) int64 {
			f.add(t, "models")
			f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
			f.scan(t)
			id, sum := f.hashed(t, "loras/moon.safetensors")
			outside(t, f)
			if why, err := f.l.Identify(t.Context(), id, knownFile(sum), sum, true); why != "" || err != nil {
				t.Fatalf("not identified: %q %v", why, err)
			}
			return id
		},
		"read again": func(t *testing.T, f *fixture) int64 {
			id, sum, _ := f.identified(t)
			outside(t, f)
			if why := f.readAgain(t, id, redFile(sum)); why != "" {
				t.Fatalf("not read again: %q", why)
			}
			return id
		},
		"restore": func(t *testing.T, f *fixture) int64 {
			id, _, _ := f.identified(t)
			outside(t, f)
			if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
				t.Fatalf("not restored: %q %v", why, err)
			}
			return id
		},
	}
	for name, fill := range fills {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			id := fill(t, f)
			f.scan(t)
			f.recordIsRow(t, id, "loras/moon.safetensors")
			f.changeModel(t, id, `{"adult": true}`)
			f.recordIsRow(t, id, "loras/moon.safetensors")
			if d, err := f.l.ModelDetail(t.Context(), id); err != nil || d.Note != "from the record" {
				t.Errorf("its note: %q, %v", d.Note, err)
			}
		})
	}
}
