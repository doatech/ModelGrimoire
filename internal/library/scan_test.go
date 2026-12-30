package library

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/jobs"
)

// loraBytes is a small kohya LoRA for SDXL, its tensor data filled with seed
// so two seeds are two files.
func loraBytes(seed byte, data int) []byte {
	j := fmt.Sprintf(`{"__metadata__":{"ss_network_module":"networks.lora","ss_base_model_version":"sdxl_base_v1-0","ss_network_dim":"16"},`+
		`"lora_unet_a.lora_down.weight":{"dtype":"F16","shape":[%d],"data_offsets":[0,%d]}}`, data/2, data)
	b := append(binary.LittleEndian.AppendUint64(nil, uint64(len(j))), j...)
	for i := range data {
		b = append(b, seed+byte(i))
	}
	return b
}

// file writes a file under the test's folder, its folders made first.
func (f *fixture) file(t testing.TB, rel string, data []byte) string {
	t.Helper()
	p := filepath.Join(f.dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// sparse makes a file of size bytes under the test's folder that takes no room.
func (f *fixture) sparse(t testing.TB, rel string, size int64) {
	t.Helper()
	p := f.file(t, rel, nil)
	file, err := os.OpenFile(p, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := fsx.Allocate(file, size); err != nil {
		t.Fatal(err)
	}
}

// scan runs a scan for the person and waits for it, and answers the events it
// sent.
func (f *fixture) scan(t testing.TB) []events.Event {
	t.Helper()
	return f.scanWithin(t, time.Minute)
}

// scanWithin is scan waiting up to d: a first scan of a large library reads
// every header.
func (f *fixture) scanWithin(t testing.TB, d time.Duration) []events.Event {
	t.Helper()
	f.events() // what came before
	j, err := f.l.Scan(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	var got []events.Event
	deadline := time.After(d)
	for {
		select {
		case e := <-f.sub.C():
			got = append(got, e)
			if e.Type != "job.done" {
				continue
			}
			var done jobs.Job
			json.Unmarshal(e.Data, &done)
			if done.ID != j.ID {
				continue
			}
			if done.State != jobs.Done {
				t.Fatalf("the scan ended %s: %+v", done.State, done.Error)
			}
			return got
		case <-deadline:
			t.Fatal("the scan didn't end")
		}
	}
}

// row is a model as a test looks at it.
type row struct {
	ID       int64
	Root     string
	Rel      string
	State    string
	Kind     string
	From     string
	Base     string
	Format   string
	Prec     string
	Dim      int64
	Size     int64
	Shards   int
	FP       string
	AutoV1   string
	Key      string
	SHA256   string
	Note     string
	Search   string
	Disagree bool
}

func (f *fixture) rows(t testing.TB) []row {
	t.Helper()
	rows, err := f.db.Read().Query(`SELECT id, root_id, rel_path, state, kind, kind_source, base, format, precision,
		coalesce(dim, 0), size, shards, coalesce(fingerprint, ''), coalesce(autov1, ''), coalesce(file_key, ''),
		coalesce(sha256, ''), note, search, kind_disagrees FROM models ORDER BY rel_path`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.ID, &r.Root, &r.Rel, &r.State, &r.Kind, &r.From, &r.Base, &r.Format, &r.Prec, &r.Dim, &r.Size,
			&r.Shards, &r.FP, &r.AutoV1, &r.Key, &r.SHA256, &r.Note, &r.Search, &r.Disagree); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func (f *fixture) rels(t testing.TB) []string {
	t.Helper()
	var out []string
	for _, r := range f.rows(t) {
		s := r.Rel
		if r.State != "present" {
			s += " (" + r.State + ")"
		}
		out = append(out, s)
	}
	return out
}

func (f *fixture) byRel(t testing.TB, rel string) row {
	t.Helper()
	for _, r := range f.rows(t) {
		if r.Rel == rel {
			return r
		}
	}
	t.Fatalf("no model at %s; there are %q", rel, f.rels(t))
	return row{}
}

func (f *fixture) exec(t testing.TB, q string, args ...any) {
	t.Helper()
	if err := f.db.Write(context.Background(), func(tx *sql.Tx) error { _, err := tx.Exec(q, args...); return err }); err != nil {
		t.Fatal(err)
	}
}

// A library folder removed while a scan reads it: what the scan read there is
// left out, and the rest is written.
func TestAFolderRemovedWhileScanningIsLeftOut(t *testing.T) {
	f := newFixture(t)
	gone, kept := f.add(t, "gone"), f.add(t, "kept")
	wr := f.l.newWriter()
	for _, r := range []Root{gone, kept} {
		abs := f.file(t, r.Label+"/a.safetensors", loraBytes(1, 64))
		fi, err := os.Stat(abs)
		if err != nil {
			t.Fatal(err)
		}
		fd := found{rel: "a.safetensors", size: fi.Size(), mtime: fi.ModTime().UnixMilli(), shards: 1, head: fi.Size()}
		x := f.l.inspect(abs, fd)
		wr.add(write{root: r, f: fd, facts: x, values: f.l.merge(nil, fd, x)})
	}
	if err := f.l.RemoveRoot(t.Context(), gone.ID); err != nil {
		t.Fatal(err)
	}
	wr.flush()
	if wr.err != nil {
		t.Fatalf("the scan's writes failed: %v", wr.err)
	}
	if rows := f.rows(t); len(rows) != 1 || rows[0].Root != kept.ID {
		t.Fatalf("models %+v", rows)
	}
}

// A sharded set downloaded file by file is one model, named by its first
// shard, whichever order the shards finish in; a scan afterwards changes
// nothing.
func TestADownloadedShardedSetIsOneModel(t *testing.T) {
	f := newFixture(t)
	root := f.add(t, "models")
	for _, n := range []int{2, 1, 3} {
		name := fmt.Sprintf("qwen_3.5_9b-%05d-of-00003.safetensors", n)
		f.file(t, "models/text_encoders/"+name, loraBytes(byte(n), 64))
		if _, err := f.l.AddDownloaded(t.Context(), Downloaded{Folder: Folder{Root: root.ID, Path: "text_encoders"}, File: name}); err != nil {
			t.Fatal(err)
		}
	}
	rel := "text_encoders/qwen_3.5_9b-00001-of-00003.safetensors"
	if got := f.rels(t); len(got) != 1 || got[0] != rel {
		t.Fatalf("models %q", got)
	}
	if m := f.byRel(t, rel); m.Shards != 3 || m.Size != 3*int64(len(loraBytes(1, 64))) {
		t.Fatalf("the set: %d shards, %d bytes", m.Shards, m.Size)
	}
	for _, e := range f.scan(t) {
		if e.Type == "models.changed" || e.Type == "models.removed" {
			t.Fatalf("a scan after the downloads sent %s %s", e.Type, e.Data)
		}
	}
	if got := f.rels(t); len(got) != 1 || got[0] != rel {
		t.Fatalf("after a scan: %q", got)
	}
}

// A model removed while a scan reads its changed file is left out, and the
// rest of the batch is written.
func TestAModelRemovedWhileScanningIsLeftOut(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/loras/gone.safetensors", loraBytes(1, 64))
	f.file(t, "models/loras/kept.safetensors", loraBytes(2, 64))
	f.scan(t)
	models, err := f.l.knownModels(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	root := f.roots(t)[0]
	wr := f.l.newWriter()
	for _, m := range models {
		abs := f.file(t, "models/"+m.rel, loraBytes(9, 80)) // changed
		fi, _ := os.Stat(abs)
		fd := found{rel: m.rel, size: fi.Size(), mtime: fi.ModTime().UnixMilli(), shards: 1, head: fi.Size()}
		x := f.l.inspect(abs, fd)
		wr.add(write{m: m, root: root, f: fd, facts: x, values: f.l.merge(m, fd, x)})
	}
	f.exec(t, `DELETE FROM models WHERE rel_path = 'loras/gone.safetensors'`)
	wr.flush()
	if wr.err != nil {
		t.Fatalf("the scan's writes failed: %v", wr.err)
	}
	if rows := f.rows(t); len(rows) != 1 || rows[0].Rel != "loras/kept.safetensors" || rows[0].Size != int64(len(loraBytes(9, 80))) {
		t.Fatalf("models %+v", rows)
	}
}

// mixedBytes is a model of two tensors, one of each type, n bytes each.
func mixedBytes(a, b string, n int) []byte {
	j := fmt.Sprintf(`{"m.a.weight":{"dtype":"%s","shape":[%d],"data_offsets":[0,%d]},"m.b.weight":{"dtype":"%s","shape":[%d],"data_offsets":[%d,%d]}}`,
		a, n/2, n, b, n, n, 2*n)
	return append(append(binary.LittleEndian.AppendUint64(nil, uint64(len(j))), j...), make([]byte, 2*n)...)
}

// A mixed-precision file lists by its lowest type and what it is mixed with,
// and prec: finds it by the first, where the plain file beside it is found
// by its own (#246).
func TestAMixedFileListsByItsLowestType(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/unet/qwen_bf16.safetensors", mixedBytes("BF16", "BF16", 64))
	f.file(t, "models/unet/qwen_w4a8.safetensors", mixedBytes("BF16", "I8", 64))
	f.scan(t)
	found := func(q string) []string {
		t.Helper()
		w, err := f.l.Models(t.Context(), q+" sort:name", 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, m := range w.Items {
			out = append(out, m.File+" "+m.Precision)
		}
		return out
	}
	for q, want := range map[string][]string{
		"":           {"qwen_bf16.safetensors bf16", "qwen_w4a8.safetensors int8 + bf16"},
		"prec:int8":  {"qwen_w4a8.safetensors int8 + bf16"},
		"prec:bf16":  {"qwen_bf16.safetensors bf16"},
		"prec:mixed": {"qwen_w4a8.safetensors int8 + bf16"},
	} {
		if got := found(q); !slices.Equal(got, want) {
			t.Errorf("%q finds %q, want %q", q, got, want)
		}
	}
}

// A row an older build read is read again, though its file is as it was:
// what that build made of the header isn't what this one does (#246).
func TestARowOfAnOlderReadingIsReadAgain(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/unet/qwen_w4a8.safetensors", mixedBytes("BF16", "I8", 64))
	f.file(t, "models/unet/qwen_bf16.safetensors", mixedBytes("BF16", "BF16", 64))
	f.scan(t)
	f.exec(t, `UPDATE models SET precision = 'bf16', header_read = 0, note = 'mine' WHERE name = 'qwen_w4a8.safetensors'`)
	f.exec(t, `UPDATE models SET precision = 'kept' WHERE name = 'qwen_bf16.safetensors'`)
	f.scan(t)
	if r := f.byRel(t, "unet/qwen_w4a8.safetensors"); r.Prec != "int8 + bf16" || r.Note != "mine" {
		t.Errorf("the older row reads %q with the note %q, want it read again and its note kept", r.Prec, r.Note)
	}
	if r := f.byRel(t, "unet/qwen_bf16.safetensors"); r.Prec != "kept" {
		t.Errorf("a row of this reading was read again: %q", r.Prec)
	}
}

// A file read again only because its row's reading is older, and that can't
// be opened this time, keeps what the row had: the scan doesn't put a guess
// from its name over a header that was read (the backend review's finding).
func TestARowReadAgainKeepsWhatItHadWhenItsFileCannotBeOpened(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	p := f.file(t, "models/loras/a.safetensors", loraBytes(1, 64))
	f.scan(t)
	was := f.byRel(t, "loras/a.safetensors")
	f.exec(t, `UPDATE models SET header_read = 0`)
	f.l.step = func(s string) {
		if s == stepScanReading {
			os.Remove(p) // found by the walk, gone before it is read
		}
	}
	f.scan(t)
	f.l.step = nil
	if got := f.byRel(t, "loras/a.safetensors"); got != was {
		t.Fatalf("the row is\n%+v\nwant it as it was\n%+v", got, was)
	}
	var read int
	if err := f.db.Read().QueryRow(`SELECT header_read FROM models`).Scan(&read); err != nil || read != 0 {
		t.Fatalf("its reading is %d (%v), want it left behind for the next scan", read, err)
	}
}

// A file named as a pickle that a build before this one read gets its mark
// from the next scan, though the file is as it was: that build went by the
// file's first bytes, this one by its name.
func TestAFileNamedAsAPickleAnEarlierBuildReadGetsItsMark(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/checkpoints/named.ckpt", loraBytes(3, 64))
	f.scan(t)
	id := f.byRel(t, "checkpoints/named.ckpt").ID
	// The row as that build left it.
	f.exec(t, `UPDATE model_details SET header = json_remove(header, '$.canRunCode')`)
	f.exec(t, `UPDATE models SET header_read = 1`)
	f.scan(t)
	h, err := f.l.ModelHeader(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	var header struct {
		Format     string
		CanRunCode bool
	}
	if json.Unmarshal(h, &header) != nil || header.Format != "safetensors" || !header.CanRunCode {
		t.Fatalf("after a scan its header is %s, want it marked as able to run code", h)
	}
}

// A note changed and changed back while a scan reads the model is still the
// person's: the files it read in between said the other (#355).
func TestANoteChangedBackWhileAScanReadsStays(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	rel := "models/loras/moon.safetensors"
	f.file(t, rel, loraBytes(1, 64<<10))
	f.withRecord(t, rel, "mine")
	f.scan(t)
	id := f.byRel(t, "loras/moon.safetensors").ID
	f.file(t, rel, loraBytes(2, 66<<10)) // changed: the scan reads it again
	f.l.step = func(s string) {
		switch s {
		case stepScanReading:
			f.changeAsPerson(t, id, `{"note": "B"}`)
		case stepScanWriting:
			f.changeAsPerson(t, id, `{"note": "mine"}`)
		}
	}
	f.scan(t)
	f.l.step = nil
	if d, err := f.l.ModelDetail(t.Context(), id); err != nil || d.Note != "mine" {
		t.Errorf("its row: note %q, %v", d.Note, err)
	}
	f.changeModel(t, id, `{"adult": true}`)
	f.recordIsRow(t, id, "loras/moon.safetensors")
}
