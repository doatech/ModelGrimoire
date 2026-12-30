package library

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/sidecar"
	"github.com/doatech/modelgrimoire/internal/source"
)

// redFile is knownFile as civitai.red describes it.
func redFile(sum string) source.Known {
	k := knownFile(sum)
	k.Resolved.About.Page = "https://civitai.red/models/5000?modelVersionId=555"
	k.Resolved.About.ModelName = "Moonlit Lake on red"
	k.Resolved.About.Raw = []byte(`{"id":555,"site":"red"}`)
	k.Resolved.About.Pictures = []source.Picture{{URL: "https://image.civitai.red/moon.png", Type: "image"}}
	k.File.Link = "https://civitai.red/api/download/models/555?fileId=901"
	return k
}

// identified is a model of a file identified on civitai.com, with the
// .civitai.info identify wrote, and that file's path.
func (f *fixture) identified(t testing.TB) (id int64, sum, p string) {
	t.Helper()
	f.add(t, "models")
	p = f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
	f.scan(t)
	id, sum = f.hashed(t, "loras/moon.safetensors")
	if why, err := f.l.Identify(t.Context(), id, knownFile(sum), sum, true); why != "" || err != nil {
		t.Fatalf("not identified: %q %v", why, err)
	}
	return id, sum, p
}

func (f *fixture) readAgain(t testing.TB, id int64, k source.Known) string {
	t.Helper()
	why, err := f.l.ReadAgain(t.Context(), id, k, true)
	if err != nil {
		t.Fatal(err)
	}
	return why
}

func infoOf(t testing.TB, p string) string {
	t.Helper()
	b, err := os.ReadFile(strings.TrimSuffix(p, ".safetensors") + ".civitai.info")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return string(b)
}

// Read again, a model takes the new site's word, and its record keeps
// what isn't the service's: the file's hash and size, the kind the person
// chose and why, the precision. The .civitai.info identify wrote is
// written over, and Restore still takes it away and the site with it.
func TestReadAgainKeepsWhatIsntTheServicesAndRestoreGoesBack(t *testing.T) {
	f := newFixture(t)
	id, sum, p := f.identified(t)
	r, err := sidecar.ReadRecord(p + ".json")
	if err != nil {
		t.Fatal(err)
	}
	r.Classification = sidecar.Classification{Category: "checkpoint", Confidence: "person", Reason: "mine"}
	r.Usage.Precision = "fp8"
	if _, err := sidecar.WriteRecord(p+".json", r); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	if d, _ := f.l.ModelDetail(t.Context(), id); d.Site != "civitai.com" || d.Kind != "checkpoint" {
		t.Fatalf("before %+v", d)
	}
	if why := f.readAgain(t, id, redFile(sum)); why != "" {
		t.Fatalf("not read again: %q", why)
	}
	r, err = sidecar.ReadRecord(p + ".json")
	if err != nil || r.Source.ModelName != "Moonlit Lake on red" || r.Integrity.SHA256 != sum || r.Integrity.Size == 0 ||
		r.Classification.Category != "checkpoint" || r.Classification.Confidence != "person" || r.Classification.Reason != "mine" || r.Usage.Precision != "fp8" {
		t.Fatalf("the record %+v %v", r, err)
	}
	if got := infoOf(t, p); got != `{"id":555,"site":"red"}` {
		t.Fatalf("the .civitai.info %q", got)
	}
	f.scan(t)
	if d, _ := f.l.ModelDetail(t.Context(), id); d.Site != "civitai.red" || d.Title != "Moonlit Lake on red" || d.Kind != "checkpoint" {
		t.Fatalf("read again %+v", d)
	}
	if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
		t.Fatalf("restore %q %v", why, err)
	}
	if d, _ := f.l.ModelDetail(t.Context(), id); d.Identity != nil || d.Source != "" || d.Site != "" {
		t.Fatalf("restored, it is %+v: no site with no service's word", d)
	}
	if got := infoOf(t, p); got != "" {
		t.Fatalf("the .civitai.info stays after Restore: %q", got)
	}
}

// A .civitai.info that isn't identify's as it wrote it is never written
// over: one changed since, and one a download wrote (no identify kept it).
func TestReadAgainWritesOverOnlyIdentifysOwnCivitaiInfo(t *testing.T) {
	f := newFixture(t)
	id, sum, p := f.identified(t)
	info := strings.TrimSuffix(p, ".safetensors") + ".civitai.info"
	if err := os.WriteFile(info, []byte(`{"id":555,"mine":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if why := f.readAgain(t, id, redFile(sum)); why != "" {
		t.Fatalf("not read again: %q", why)
	}
	if got := infoOf(t, p); got != `{"id":555,"mine":true}` {
		t.Fatalf("a .civitai.info changed since was written over: %q", got)
	}

	// A download's: nothing kept says it is ours.
	f.exec(t, `DELETE FROM identified WHERE model_id = ?`, id)
	if err := os.WriteFile(info, []byte(`{"id":555}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if why := f.readAgain(t, id, redFile(sum)); why != "" {
		t.Fatalf("not read again: %q", why)
	}
	if got := infoOf(t, p); got != `{"id":555}` {
		t.Fatalf("a download's .civitai.info was written over: %q", got)
	}
}

// A model whose file changed since the library read it, or whose row
// changed while it was read again, isn't: its row stays as it was.
func TestReadAgainRefusesAModelThatChanged(t *testing.T) {
	f := newFixture(t)
	id, sum, p := f.identified(t)
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(p, later, later); err != nil {
		t.Fatal(err)
	}
	if why := f.readAgain(t, id, redFile(sum)); why != "its file changed since the last scan" {
		t.Fatalf("a file changed since: %q", why)
	}
	if r, _ := sidecar.ReadRecord(p + ".json"); r.Source.ModelName != "Moonlit Lake" {
		t.Fatalf("its record was written: %+v", r)
	}

	// Changed while it is read again, after its files are written: the
	// records folder is asked as the files beside it are listed.
	for _, change := range []struct{ sql, why string }{
		{`UPDATE models SET mtime_ms = mtime_ms + 1 WHERE id = ?`, "its file changed since the last scan"},
		{`UPDATE models SET identity = NULL, source = '' WHERE id = ?`, "it isn't that service's file any more"},
	} {
		f := newFixture(t)
		id, sum, p := f.identified(t)
		f.l.opts.Records = func() string {
			if strings.Contains(infoOf(t, p), "red") {
				f.l.opts.Records = nil
				f.exec(t, change.sql, id)
			}
			return ""
		}
		if why := f.readAgain(t, id, redFile(sum)); why != change.why {
			t.Fatalf("%s: %q", change.sql, why)
		}
		if d, _ := f.l.ModelDetail(t.Context(), id); d.Title != "Moonlit Lake" || d.Site != "civitai.com" {
			t.Fatalf("%s: the row was written %+v", change.sql, d)
		}
	}
}

// Stopped once the new .civitai.info is written, before the row is, a
// model still has its file kept for Restore, which takes it away; a scan
// then doesn't read it as another tool's (#279's review).
func TestReadAgainStoppedAfterItsFilesLeavesThemToRestore(t *testing.T) {
	f := newFixture(t)
	id, sum, p := f.identified(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f.l.opts.Records = func() string {
		if strings.Contains(infoOf(t, p), "red") {
			cancel()
		}
		return ""
	}
	if _, err := f.l.ReadAgain(ctx, id, redFile(sum), true); err == nil {
		t.Fatal("not stopped")
	}
	f.l.opts.Records = nil
	if got := infoOf(t, p); !strings.Contains(got, "red") {
		t.Fatalf("the .civitai.info %q", got)
	}
	if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
		t.Fatalf("restore %q %v", why, err)
	}
	if got := infoOf(t, p); got != "" {
		t.Fatalf("the new site's .civitai.info stays after Restore: %q", got)
	}
	f.scan(t)
	if d, _ := f.l.ModelDetail(t.Context(), id); d.Identity != nil {
		t.Fatalf("identified again from a file left behind: %+v", d)
	}
}

// With records off: a download's row keeps the site it came from, and a
// record of ours already there is kept in step, so a scan doesn't read the
// old site's word back.
func TestTheSiteHoldsWithRecordsOff(t *testing.T) {
	f := newFixture(t)
	f.l.opts.WriteRecords = func() bool { return false }
	root := f.add(t, "models")
	f.file(t, "models/loras/fetched.safetensors", loraBytes(2, 64<<10))
	id, err := f.l.AddDownloaded(t.Context(), Downloaded{Folder: Folder{Root: root.ID, Path: "loras"}, File: "fetched.safetensors",
		Identity: source.CivitaiIdentity(555, 902), Source: source.Civitai, Title: "Moonlit", Page: "https://civitai.red/models/5000?modelVersionId=555"})
	if err != nil {
		t.Fatal(err)
	}
	if d, _ := f.l.ModelDetail(t.Context(), id); d.Site != "civitai.red" {
		t.Fatalf("a download with records off has site %q", d.Site)
	}

	f = newFixture(t)
	id, sum, p := f.identified(t)
	f.l.opts.WriteRecords = func() bool { return false }
	if why := f.readAgain(t, id, redFile(sum)); why != "" {
		t.Fatalf("not read again: %q", why)
	}
	f.file(t, "models/loras/moon.preview.png", []byte("\x89PNG\r\n\x1a\n picture"))
	f.scan(t)
	if d, _ := f.l.ModelDetail(t.Context(), id); d.Site != "civitai.red" || d.Title != "Moonlit Lake on red" {
		t.Fatalf("after a scan, %+v", d)
	}
	if r, err := sidecar.ReadRecord(p + ".json"); err != nil || r.Source.ModelName != "Moonlit Lake on red" {
		t.Fatalf("the record %+v %v", r, err)
	}
}

// A sharded set is no one file of a service's: it isn't read again.
func TestReadAgainRefusesASetOfFiles(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/checkpoints/big-00001-of-00002.safetensors", loraBytes(3, 64<<10))
	f.file(t, "models/checkpoints/big-00002-of-00002.safetensors", loraBytes(4, 64<<10))
	f.scan(t)
	var id int64
	var shards int
	if err := f.db.Read().QueryRow(`SELECT id, shards FROM models`).Scan(&id, &shards); err != nil || shards != 2 {
		t.Fatalf("the set: %d shards, %v", shards, err)
	}
	f.exec(t, `UPDATE models SET identity = ?, source = 'civitai' WHERE id = ?`, source.CivitaiIdentity(555, 901), id)
	if why := f.readAgain(t, id, redFile(strings.Repeat("a", 64))); why != "it is a sharded set, which no single file on a service stands for" {
		t.Fatalf("a set: %q", why)
	}
}

// Another tool rewrites the .civitai.info after ReadAgain checked it and
// before it writes: the edit stays (#279's pull request review).
func TestReadAgainLeavesACivitaiInfoEditedAfterItsCheck(t *testing.T) {
	f := newFixture(t)
	id, sum, p := f.identified(t)
	info := strings.TrimSuffix(p, ".safetensors") + ".civitai.info"
	f.l.kept = func() {
		if err := os.WriteFile(info, []byte(`{"edited":"by another tool"}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if why := f.readAgain(t, id, redFile(sum)); why != "" {
		t.Fatalf("not read again: %q", why)
	}
	f.l.kept = nil
	if got := infoOf(t, p); got != `{"edited":"by another tool"}` {
		t.Fatalf("the edit made after the check was written over: %q", got)
	}
}

// A Restore that lands while ReadAgain is between its read of the row and
// its writes isn't undone: no file is written, and a scan finds the model
// as Restore left it.
func TestARestoreWhileReadingAgainIsntUndone(t *testing.T) {
	f := newFixture(t)
	id, sum, p := f.identified(t)
	f.l.kept = func() {
		f.l.kept = nil
		if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
			t.Fatalf("restore %q %v", why, err)
		}
	}
	why := f.readAgain(t, id, redFile(sum))
	t.Logf("ReadAgain answered %q", why)
	r, err := sidecar.ReadRecord(p + ".json")
	t.Logf("record after: provider=%q model=%q err=%v", r.Source.Provider, r.Source.ModelName, err)
	t.Logf(".civitai.info after: %q", infoOf(t, p))
	f.scan(t)
	d, _ := f.l.ModelDetail(t.Context(), id)
	if d.Identity != nil {
		t.Fatalf("restored, then after a scan it is identified again: %s, title %q", d.Identity, d.Title)
	}
}

// Killed after ReadAgain kept the new .civitai.info's hash and before it
// wrote the file: Restore still takes identify's old .civitai.info, which
// names the file's SHA256, so a scan doesn't identify the model by it.
func TestReadAgainStoppedBeforeItsFilesLeavesRestoreTheOldOne(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	p := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
	f.scan(t)
	id, sum := f.hashed(t, "loras/moon.safetensors")
	k := knownFile(sum)
	k.Resolved.About.Raw = []byte(`{"id":555,"modelId":5000,"name":"v3.0","model":{"name":"Moonlit Lake","type":"LORA"},"files":[{"id":901,"hashes":{"SHA256":"` + sum + `"}}]}`)
	if why, err := f.l.Identify(t.Context(), id, k, sum, true); why != "" || err != nil {
		t.Fatalf("not identified: %q %v", why, err)
	}
	old := infoOf(t, p)
	done := make(chan struct{})
	f.l.kept = func() { runtime.Goexit() } // the process ends here
	go func() {
		defer close(done)
		f.l.ReadAgain(t.Context(), id, redFile(sum), true)
	}()
	<-done
	f.l.kept = nil
	if got := infoOf(t, p); got != old {
		t.Fatalf("the .civitai.info changed: %q", got)
	}
	if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
		t.Fatalf("restore %q %v", why, err)
	}
	t.Logf(".civitai.info after Restore: %q", infoOf(t, p))
	f.scan(t)
	if d, _ := f.l.ModelDetail(t.Context(), id); d.Identity != nil {
		t.Fatalf("restored, then after a scan it is identified again: %s", d.Identity)
	}
}

// Identified with records off, then read again with records on: the read
// again writes our record, in the records folder, so it keeps the record
// there before for Restore, as identify does. Restore puts that back (the
// person's own, or none) and waits for the records folder as it waits for
// an identify's record (issue #320).
func TestRestoreTakesBackTheRecordAReadAgainWrote(t *testing.T) {
	for _, unplugged := range []bool{false, true} {
		t.Run(map[bool]string{false: "reachable", true: "unplugged"}[unplugged], func(t *testing.T) {
			f := newFixture(t)
			mirror := filepath.Join(f.dir, "records")
			f.l.opts.Records = func() string { return mirror }
			on := false
			f.l.opts.WriteRecords = func() bool { return on }
			if err := os.Mkdir(mirror, 0o755); err != nil {
				t.Fatal(err)
			}
			f.add(t, "models")
			p := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
			at, err := sidecar.MirrorPath(mirror, []sidecar.Root{{Label: "models", Path: filepath.Join(f.dir, "models"), Main: true}}, p)
			if err != nil {
				t.Fatal(err)
			}
			mine := !unplugged // a record of the person's own words, there before
			if mine {
				if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
					t.Fatal(err)
				}
				if _, err := sidecar.WriteRecord(at, sidecar.Record{Filename: "moon.safetensors", Note: "mine",
					Classification: sidecar.Classification{Category: "checkpoint", Confidence: "person"}}); err != nil {
					t.Fatal(err)
				}
			}
			f.scan(t)
			id, sum := f.hashed(t, "loras/moon.safetensors")
			if why, err := f.l.Identify(t.Context(), id, knownFile(sum), sum, true); why != "" || err != nil {
				t.Fatalf("not identified: %q %v", why, err)
			}
			on = true
			if why := f.readAgain(t, id, redFile(sum)); why != "" {
				t.Fatalf("not read again: %q", why)
			}
			if r, err := sidecar.ReadRecord(at); err != nil || r.Source.Provider != "civitai" {
				t.Fatalf("the record read again wrote: %+v %v", r, err)
			}

			if unplugged {
				away := filepath.Join(f.dir, "unplugged")
				if err := os.Rename(mirror, away); err != nil {
					t.Fatal(err)
				}
				if why, _, err := f.l.Restore(t.Context(), id); why != "its records folder can't be reached now" || err != nil {
					t.Fatalf("restored with its records folder out of reach: %q %v", why, err)
				}
				if identity, _, _ := f.linkedRow(t, id); identity != source.CivitaiIdentity(555, 901) {
					t.Fatalf("the row changed: %q", identity)
				}
				var n int
				if err := f.db.Read().QueryRow(`SELECT count(*) FROM identified WHERE model_id = ?`, id).Scan(&n); err != nil || n != 1 {
					t.Fatalf("what was kept: %d %v", n, err)
				}
				if _, err := os.Stat(mirror); !os.IsNotExist(err) {
					t.Fatalf("the unplugged folder was made again: %v", err)
				}
				if err := os.Rename(away, mirror); err != nil {
					t.Fatal(err)
				}
			}
			if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
				t.Fatalf("not restored: %q %v", why, err)
			}
			r, err := sidecar.ReadRecord(at)
			switch {
			case mine && (err != nil || r.Source.Provider != "" || r.Note != "mine" || r.Classification.Confidence != "person"):
				t.Fatalf("the record from before isn't back: %+v %v", r, err)
			case !mine && !os.IsNotExist(err):
				t.Fatalf("a record stays where there was none: %+v %v", r, err)
			}
			if identity, _, _ := f.linkedRow(t, id); identity != "" {
				t.Fatalf("still identified: %q", identity)
			}
			f.scan(t)
			if identity, _, _ := f.linkedRow(t, id); identity != "" {
				t.Fatalf("a scan identified it again: %q", identity)
			}
		})
	}
}

// Read again with its records folder out of reach (a drive through a link,
// unplugged before it starts, the process killed after it kept what it
// found; or unplugged just after): no record is written, so none is kept as
// the read again's to take back. Restore isn't
// held back for that folder, and the person's own record there stays
// through Restore once the drive is back (the review of issue #320).
func TestAReadAgainThatCouldntWriteTheRecordLeavesItToThePerson(t *testing.T) {
	for _, c := range []struct {
		name          string
		during, stops bool
	}{{"before, killed", false, false}, {"just after", true, false}, {"just after, stopped", true, true}} {
		during := c.during
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			disk := filepath.Join(f.dir, "disk")
			drive := filepath.Join(f.dir, "drive")
			if err := os.Mkdir(disk, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(disk, drive); err != nil {
				t.Skip(err)
			}
			mirror := filepath.Join(drive, "records")
			f.l.opts.Records = func() string { return mirror }
			on := false
			f.l.opts.WriteRecords = func() bool { return on }
			f.add(t, "models")
			p := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
			at, err := sidecar.MirrorPath(mirror, []sidecar.Root{{Label: "models", Path: filepath.Join(f.dir, "models"), Main: true}}, p)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
				t.Fatal(err)
			}
			if _, err := sidecar.WriteRecord(at, sidecar.Record{Filename: "moon.safetensors",
				Classification: sidecar.Classification{Category: "checkpoint", Confidence: "person"}}); err != nil {
				t.Fatal(err)
			}
			f.scan(t)
			id, sum := f.hashed(t, "loras/moon.safetensors")
			if why, err := f.l.Identify(t.Context(), id, knownFile(sum), sum, true); why != "" || err != nil {
				t.Fatalf("not identified: %q %v", why, err)
			}
			away := filepath.Join(f.dir, "unplugged")
			unplug := func() {
				if err := os.Rename(disk, away); err != nil {
					t.Fatal(err)
				}
			}
			on = true
			if c.stops {
				// The job is stopped then: what it kept is still taken back.
				ctx, stop := context.WithCancel(t.Context())
				f.l.kept = func() { f.l.kept = nil; unplug(); stop() }
				if _, err := f.l.ReadAgain(ctx, id, redFile(sum), true); !errors.Is(err, context.Canceled) {
					t.Fatalf("not stopped: %v", err)
				}
			} else if during {
				f.l.kept = func() { f.l.kept = nil; unplug() }
				if why := f.readAgain(t, id, redFile(sum)); why != "" {
					t.Fatalf("not read again: %q", why)
				}
			} else {
				unplug()
				done := make(chan struct{})
				f.l.kept = func() { runtime.Goexit() } // the process ends here
				go func() {
					defer close(done)
					f.l.ReadAgain(t.Context(), id, redFile(sum), true)
				}()
				<-done
				f.l.kept = nil
			}
			var wrote bool
			if err := f.db.Read().QueryRow(`SELECT wrote_record FROM identified WHERE model_id = ?`, id).Scan(&wrote); err != nil || wrote {
				t.Fatalf("kept as written, though no record was: %v %v", wrote, err)
			}
			if during {
				if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
					t.Fatalf("held back for a records folder nothing was written to: %q %v", why, err)
				}
			}
			if err := os.Rename(away, disk); err != nil {
				t.Fatal(err)
			}
			if !during {
				if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
					t.Fatalf("not restored: %q %v", why, err)
				}
			}
			if r, err := sidecar.ReadRecord(at); err != nil || r.Classification.Confidence != "person" {
				t.Fatalf("the person's record: %+v %v", r, err)
			}
		})
	}
}

// A read again of v0.11 wrote our record where identify wrote none and kept
// nothing of the record there before: the record holds the service's word,
// while what was kept says identify wrote none. Restore takes only the
// service's word out of it, keeping the person's note and kind; a read again
// on this build keeps that as the record from before. Restore waits for the
// records folder either way: the record there may say the service's word
// (issue #322, and the reviews of it).
func TestRestoreTakesTheServicesWordOutOfARecordAReadAgainLeft(t *testing.T) {
	for _, state := range []string{"restore", "restore, unplugged first", "read again, then restore", "read again, then restore, unplugged first"} {
		for _, mine := range []bool{true, false} {
			t.Run(state+map[bool]string{true: ", the person's record", false: ", none before"}[mine], func(t *testing.T) {
				f := newFixture(t)
				mirror := filepath.Join(f.dir, "records")
				f.l.opts.Records = func() string { return mirror }
				on := false
				f.l.opts.WriteRecords = func() bool { return on }
				if err := os.Mkdir(mirror, 0o755); err != nil {
					t.Fatal(err)
				}
				f.add(t, "models")
				p := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
				at, err := sidecar.MirrorPath(mirror, []sidecar.Root{{Label: "models", Path: filepath.Join(f.dir, "models"), Main: true}}, p)
				if err != nil {
					t.Fatal(err)
				}
				if mine {
					if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
						t.Fatal(err)
					}
					if _, err := sidecar.WriteRecord(at, sidecar.Record{Filename: "moon.safetensors", Note: "mine",
						Classification: sidecar.Classification{Category: "checkpoint", Confidence: "person"}}); err != nil {
						t.Fatal(err)
					}
				}
				f.scan(t)
				id, sum := f.hashed(t, "loras/moon.safetensors")
				if why, err := f.l.Identify(t.Context(), id, knownFile(sum), sum, true); why != "" || err != nil {
					t.Fatalf("not identified: %q %v", why, err)
				}
				on = true
				if why := f.readAgain(t, id, redFile(sum)); why != "" {
					t.Fatalf("not read again: %q", why)
				}
				// As v0.11 left it, read again a while after it was identified.
				f.exec(t, `UPDATE identified SET wrote_record = 0, record = NULL, identified_ms = identified_ms - 60000,
					was = json_remove(was, '$.keeps') WHERE model_id = ?`, id)
				if strings.HasPrefix(state, "read again") {
					if why := f.readAgain(t, id, redFile(sum)); why != "" {
						t.Fatalf("not read again: %q", why)
					}
					var wrote bool
					if err := f.db.Read().QueryRow(`SELECT wrote_record FROM identified WHERE model_id = ?`, id).Scan(&wrote); err != nil || !wrote {
						t.Fatalf("not kept as written, though the record was: %v %v", wrote, err)
					}
				}
				if r, err := sidecar.ReadRecord(at); err != nil || r.Source.Provider != "civitai" {
					t.Fatalf("the record read again wrote: %+v %v", r, err)
				}
				if strings.HasSuffix(state, "unplugged first") {
					away := filepath.Join(f.dir, "unplugged")
					if err := os.Rename(mirror, away); err != nil {
						t.Fatal(err)
					}
					if why, _, err := f.l.Restore(t.Context(), id); why != "its records folder can't be reached now" || err != nil {
						t.Fatalf("restored with its records folder out of reach: %q %v", why, err)
					}
					if err := os.Rename(away, mirror); err != nil {
						t.Fatal(err)
					}
				}

				if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
					t.Fatalf("not restored: %q %v", why, err)
				}
				r, err := sidecar.ReadRecord(at)
				switch {
				case mine && (err != nil || r.Source.Provider != "" || r.Note != "mine" ||
					r.Classification.Category != "checkpoint" || r.Classification.Confidence != "person"):
					t.Fatalf("the person's record isn't back: %+v %v", r, err)
				case !mine && !os.IsNotExist(err):
					t.Fatalf("a record stays where there was none: %+v %v", r, err)
				}
				if identity, _, _ := f.linkedRow(t, id); identity != "" {
					t.Fatalf("still identified: %q", identity)
				}
				f.scan(t)
				if identity, _, _ := f.linkedRow(t, id); identity != "" {
					t.Fatalf("a scan identified it again: %q", identity)
				}
			})
		}
	}
}

// A record of ours that names the model's identity, there before it was
// identified though no scan read it (copied back after the scan), is put
// back as it was: it is the record from before, not one a read again of
// v0.11 left, though records were turned on since and the app wrote it again
// for a note, or a read again kept it (the reviews of issue #322).
func TestRestorePutsBackARecordThatNamedItBefore(t *testing.T) {
	for _, c := range []struct {
		name            string
		on, note, again bool
	}{
		{"records on", true, false, false},
		{"records off", false, false, false},
		{"records off, then on and a note", false, true, false},
		{"records off, then on, a note and a read again", false, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			on := c.on
			f.l.opts.WriteRecords = func() bool { return on }
			f.add(t, "models")
			p := f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
			f.scan(t)
			id, sum := f.hashed(t, "loras/moon.safetensors")
			at := filepath.Join(filepath.Dir(p), sidecar.RecordName(filepath.Base(p)))
			if _, err := sidecar.WriteRecord(at, sidecar.Record{Filename: "moon.safetensors", Note: "mine",
				Source: sidecar.Source{Provider: "civitai", URL: "https://civitai.com/api/download/models/555", ModelID: 5000,
					VersionID: 555, FileID: 901, ModelName: "Moonlit Lake"}}); err != nil {
				t.Fatal(err)
			}
			old := time.Now().Add(-time.Hour) // a backup's, as it was copied
			if err := os.Chtimes(at, old, old); err != nil {
				t.Fatal(err)
			}
			if why, err := f.l.Identify(t.Context(), id, knownFile(sum), sum, true); why != "" || err != nil {
				t.Fatalf("not identified: %q %v", why, err)
			}
			note := "mine"
			if c.note {
				// A while after it was identified.
				f.exec(t, `UPDATE identified SET identified_ms = identified_ms - 60000 WHERE model_id = ?`, id)
				on, note = true, "mine, later"
				if _, err := f.l.ChangeModel(t.Context(), id, ModelChange{Note: &note}); err != nil {
					t.Fatal(err)
				}
			}
			if c.again {
				if why := f.readAgain(t, id, redFile(sum)); why != "" {
					t.Fatalf("not read again: %q", why)
				}
			}
			if why, _, err := f.l.Restore(t.Context(), id); why != "" || err != nil {
				t.Fatalf("not restored: %q %v", why, err)
			}
			r, err := sidecar.ReadRecord(at)
			if err != nil || r.Source.Provider != "civitai" || r.Source.VersionID != 555 || r.Source.ModelName != "Moonlit Lake" || r.Note != note {
				t.Fatalf("the record from before isn't back as it was: %+v %v", r, err)
			}
		})
	}
}

// A model linked by hand to a Civitai page, read again from the other site:
// the page and its file are the same, so what an update check of it found
// and the person's skip stay with the model (spec § 7, "Updates"). The read
// again went through LinkByHand, which dropped them as for another page.
func TestReadingAgainALinkedModelKeepsItsUpdateAndSkip(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
	f.scan(t)
	id, _ := f.hashed(t, "loras/moon.safetensors")
	if why, err := f.l.LinkByHand(t.Context(), id, pageFile()); why != "" || err != nil {
		t.Fatalf("not linked: %q %v", why, err)
	}
	skip := `{"link":"https://civitai.com/models/5000?modelVersionId=600","version":"v4.0"}`
	to := `{"link":"https://civitai.com/models/5000?modelVersionId=700","version":"v5.0"}`
	f.exec(t, `UPDATE models SET update_state = 'update', update_to = ?, update_skip = ?, checked_ms = 1 WHERE id = ?`, to, skip, id)

	red := pageFile()
	red.Resolved.About.Page = "https://civitai.red/models/5000?modelVersionId=555"
	if why, err := f.l.ReadAgain(t.Context(), id, red, true); why != "" || err != nil {
		t.Fatalf("not read again: %q %v", why, err)
	}
	var state, gotTo, gotSkip, site string
	var checked int64
	if err := f.db.Read().QueryRow(`SELECT update_state, coalesce(update_to, ''), coalesce(update_skip, ''), coalesce(checked_ms, 0), site
		FROM models WHERE id = ?`, id).Scan(&state, &gotTo, &gotSkip, &checked, &site); err != nil {
		t.Fatal(err)
	}
	if site != "civitai.red" {
		t.Fatalf("not read from red: site %q", site)
	}
	if state != "update" || gotTo != to || gotSkip != skip || checked != 1 {
		t.Errorf("read again, its update check is %q to %q, skip %q, checked %d", state, gotTo, gotSkip, checked)
	}
}
