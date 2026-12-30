package sidecar

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestARecordIsRewrittenOnlyWhenItChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "loras", "moon.safetensors.json")
	r := Record{Filename: "moon.safetensors", DownloadedAt: "2026-10-28T14:03:11+0100",
		Source: Source{Provider: "civitai", ModelName: "Moon"}, Integrity: Integrity{SHA256: "ab", Size: 3}}
	if wrote, err := WriteRecord(path, r); err != nil || !wrote {
		t.Fatalf("first write: %v %v", wrote, err)
	}
	r.DownloadedAt = "2026-11-01T09:00:00+0100" // a later run: the first time stays
	if wrote, err := WriteRecord(path, r); err != nil || wrote {
		t.Fatalf("unchanged: wrote %v, %v", wrote, err)
	}
	// What the person put in it stays when the service's part changes.
	b, _ := os.ReadFile(path)
	os.WriteFile(path, []byte(strings.Replace(string(b), `"note": ""`, `"note": "my favourite"`, 1)), 0o644)
	r.Source.ModelName = "Moon, renamed"
	if wrote, err := WriteRecord(path, r); err != nil || !wrote {
		t.Fatalf("changed: %v %v", wrote, err)
	}
	got, _ := os.ReadFile(path)
	for _, want := range []string{`"downloaded_at": "2026-10-28T14:03:11+0100"`, `"note": "my favourite"`, `"model_name": "Moon, renamed"`,
		`"schema": 1`, `"previews": []`, `"trigger_words": []`, `"nsfw_mark": null`} {
		if !strings.Contains(string(got), want) {
			t.Errorf("the record lacks %s:\n%s", want, got)
		}
	}
}

func TestARecordFromBeforeFileIDsStillReads(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "moon.safetensors.json")
	os.WriteFile(path, []byte(`{"schema": 1, "filename": "moon.safetensors", "downloaded_at": "2026-10-28T14:03:11+0100",
  "source": {"provider": "civitai", "url": "https://civitai.com/api/download/models/555", "model_id": 5000, "version_id": 555},
  "integrity": {"sha256": "ab", "size": 3}, "note": "mine", "nsfw_mark": null, "previews": [], "usage": {"trigger_words": []}}`), 0o644)
	r, err := ReadRecord(path)
	if err != nil || r.Source.VersionID != 555 || r.Source.FileID != 0 || r.Note != "mine" {
		t.Fatalf("ReadRecord = %+v, %v", r, err)
	}
	// Written again, it gains the field and keeps the note.
	r.Source.FileID = 901
	if wrote, err := WriteRecord(path, r); err != nil || !wrote {
		t.Fatalf("%v %v", wrote, err)
	}
	if r, err = ReadRecord(path); err != nil || r.Source.FileID != 901 || r.Note != "mine" {
		t.Fatalf("again: %+v, %v", r, err)
	}

	for name, body := range map[string]string{"another tool's": `{"description": "x"}`, "not JSON": `{`, "schema 0": `{"schema": 0}`} {
		p := filepath.Join(dir, name+".json")
		os.WriteFile(p, []byte(body), 0o644)
		if _, err := ReadRecord(p); !errors.Is(err, ErrNotOurs) {
			t.Errorf("%s: %v, want ErrNotOurs", name, err)
		}
	}
	big := filepath.Join(dir, "big.json")
	os.WriteFile(big, append([]byte(`{"schema": 1, "note": "`), make([]byte, maxRecord)...), 0o644)
	if _, err := ReadRecord(big); !errors.Is(err, ErrNotOurs) {
		t.Errorf("a record over the limit: %v", err)
	}
}

// A record's page is outside content, opened in a browser: only an https://
// address is kept (docs/security.md, "Outside content").
func TestARecordsPageIsKeptOnlyAsHTTPS(t *testing.T) {
	for page, want := range map[string]string{
		"https://civitai.com/models/5000?modelVersionId=555": "https://civitai.com/models/5000?modelVersionId=555",
		"http://192.168.1.1/cgi-bin/reboot":                  "",
		"javascript:alert(1)":                                "",
		"ms-msdt:/id PCWDiagnostic":                          "",
		" https://civitai.com/models/5000":                   "",
		"https://civitai.com/" + strings.Repeat("a", 2048):   "",
	} {
		path := filepath.Join(t.TempDir(), "moon.safetensors.json")
		b, _ := json.Marshal(map[string]any{"schema": 1, "filename": "moon.safetensors",
			"source": map[string]any{"provider": "civitai", "page": page}})
		os.WriteFile(path, b, 0o644)
		if r, err := ReadRecord(path); err != nil || r.Source.Page != want {
			t.Errorf("page %.40q read as %.60q, %v; want %.60q", page, r.Source.Page, err, want)
		}
	}
}

// A file beside a model is outside content: however many pictures it names,
// the first 100 are kept.
func TestAFileBesideAModelNamesAtMost100Pictures(t *testing.T) {
	var previews, images []map[string]any
	for i := range 250 {
		u := fmt.Sprintf("https://image.civitai.com/x/%d.jpeg", i)
		previews = append(previews, map[string]any{"url": u})
		images = append(images, map[string]any{"url": u})
	}
	path := filepath.Join(t.TempDir(), "moon.safetensors.json")
	b, _ := json.Marshal(map[string]any{"schema": 1, "filename": "moon.safetensors", "previews": previews})
	os.WriteFile(path, b, 0o644)
	if r, err := ReadRecord(path); err != nil || len(r.Previews) != 100 || r.Previews[99].URL != "https://image.civitai.com/x/99.jpeg" {
		t.Errorf("our record: %d previews, %v", len(r.Previews), err)
	}
	b, _ = json.Marshal(map[string]any{"id": 555, "modelId": 5000, "images": images})
	if o, err := ReadCivitaiInfo(bytes.NewReader(b)); err != nil || len(o.Pictures) != 100 || o.Pictures[99].URL != "https://image.civitai.com/x/99.jpeg" {
		t.Errorf(".civitai.info: %d pictures, %v", len(o.Pictures), err)
	}
}

func TestAnotherToolsJSONIsLeftAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "moon.safetensors.json")
	os.WriteFile(path, []byte(`{"description": "someone else's"}`), 0o644)
	if wrote, err := WriteRecord(path, Record{Filename: "moon.safetensors"}); err == nil || wrote {
		t.Fatalf("wrote over another tool's file: %v %v", wrote, err)
	}
	if b, _ := os.ReadFile(path); string(b) != `{"description": "someone else's"}` {
		t.Fatalf("changed: %s", b)
	}
}

// A .json beside a model too large to be our record is not read whole to
// find that out (docs/security.md, "Outside content": a 4 MiB limit).
func TestAHugeJSONBesideAModelIsNotReadWhole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "moon.safetensors.json")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	f.Truncate(256 << 20)
	f.Close()
	read := func(name string, write func() (bool, error)) {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		wrote, err := write()
		runtime.ReadMemStats(&after)
		if err == nil || wrote {
			t.Errorf("%s wrote over a huge file: %v %v", name, wrote, err)
		}
		if got := after.TotalAlloc - before.TotalAlloc; got > 64<<20 {
			t.Errorf("%s allocated %d MiB to refuse a 256 MiB file", name, got>>20)
		}
	}
	read("WriteRecord", func() (bool, error) { return WriteRecord(path, Record{Filename: "moon.safetensors"}) })
	read("SetPersonal", func() (bool, error) { return SetPersonal(path, "moon.safetensors", "a note", nil) })
	if fi, _ := os.Stat(path); fi.Size() != 256<<20 {
		t.Fatalf("changed: %d bytes", fi.Size())
	}
}

func TestMirrorPaths(t *testing.T) {
	dir := t.TempDir()
	main, other := filepath.Join(dir, "ComfyUI", "models"), filepath.Join(dir, "D", "more")
	roots := []Root{{Label: "Main", Path: main, Main: true}, {Label: "More: models", Path: other}}
	mirror := filepath.Join(dir, "records")
	for model, want := range map[string]string{
		filepath.Join(main, "loras", "SDXL", "moon.safetensors"):  filepath.Join(mirror, "loras", "SDXL", "moon.safetensors.json"),
		filepath.Join(main, "x.gguf"):                             filepath.Join(mirror, "x.gguf.json"),
		filepath.Join(other, "vae", "ae.safetensors"):             filepath.Join(mirror, "@roots", "More_ models", "vae", "ae.safetensors.json"),
		filepath.Join(dir, "Downloads", "stray.safetensors"):      filepath.Join(mirror, "@outside", "Downloads", "stray.safetensors.json"),
		filepath.Join(dir, "ComfyUI", "models2", "s.safetensors"): filepath.Join(mirror, "@outside", "models2", "s.safetensors.json"),
	} {
		got, err := MirrorPath(mirror, roots, model)
		if err != nil || got != want {
			t.Errorf("MirrorPath(%s) = %s, %v; want %s", model, got, err, want)
		}
	}
}

func TestSharedFilesAreWrittenOnlyWhenMissing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "moon.civitai.info")
	if wrote, err := WriteIfMissing(path, []byte(`{"id":1}`)); err != nil || !wrote {
		t.Fatalf("%v %v", wrote, err)
	}
	if wrote, err := WriteIfMissing(path, []byte(`{"id":2}`)); err != nil || wrote {
		t.Fatalf("wrote over it: %v %v", wrote, err)
	}
	if b, _ := os.ReadFile(path); string(b) != `{"id":1}` {
		t.Fatalf("%s", b)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("left behind: %v", entries)
	}
}

func TestTriggerText(t *testing.T) {
	if got := string(TriggerText([]string{" moonlit  lake ", "", "night sky"})); got != "moonlit lake, night sky\n" {
		t.Fatalf("%q", got)
	}
	if Stem(filepath.Join("a", "moon.v3.safetensors")) != "moon.v3" {
		t.Fatal(Stem("moon.v3.safetensors"))
	}
}

// The person's note and adult mark go into the record there, keeping the
// rest of it, or into one made for them alone; never into another tool's
// file of that name.
func TestThePersonsNoteAndMarkGoIntoTheRecord(t *testing.T) {
	dir := t.TempDir()
	adult := true
	made := filepath.Join(dir, "new.safetensors.json")
	if wrote, err := SetPersonal(made, "new.safetensors", "a note", &adult); err != nil || !wrote {
		t.Fatalf("made: %v, %v", wrote, err)
	}
	r, err := ReadRecord(made)
	if err != nil || r.Filename != "new.safetensors" || r.Note != "a note" || r.NSFWMark == nil || !*r.NSFWMark || r.Source.Provider != "" {
		t.Fatalf("made %+v, %v", r, err)
	}
	if wrote, _ := SetPersonal(made, "new.safetensors", "a note", &adult); wrote {
		t.Fatal("rewritten with nothing changed")
	}

	kept := filepath.Join(dir, "kept.safetensors.json")
	WriteRecord(kept, Record{Filename: "kept.safetensors", Note: "old", Source: Source{Provider: "civitai", VersionID: 5}})
	if _, err := SetPersonal(kept, "kept.safetensors", "", nil); err != nil {
		t.Fatal(err)
	}
	if r, _ := ReadRecord(kept); r.Note != "" || r.NSFWMark != nil || r.Source.VersionID != 5 {
		t.Fatalf("kept %+v", r)
	}

	theirs := filepath.Join(dir, "theirs.safetensors.json")
	os.WriteFile(theirs, []byte(`{"description": "A1111's"}`), 0o644)
	if _, err := SetPersonal(theirs, "theirs.safetensors", "mine", nil); err == nil {
		t.Fatal("wrote into another tool's file")
	}
	if b, _ := os.ReadFile(theirs); string(b) != `{"description": "A1111's"}` {
		t.Fatalf("another tool's file: %s", b)
	}
}
