package sidecar

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func open(t testing.TB, name string) io.Reader {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(b)
}

const lakeHash = "9f2c41e0b5a8f3d1c6e7a2b4d9f0e1c3a5b7d9e1f3a5c7e9b1d3f5a7c9e1b3d5"

func TestA1111sFile(t *testing.T) {
	o, err := ReadA1111(open(t, "moonlit_lake_v3.json"))
	if err != nil {
		t.Fatal(err)
	}
	if o.Tool != A1111 || o.Base != "SDXL" || !slices.Equal(o.Triggers, []string{"moonlit lake", "night sky"}) ||
		o.Strength == nil || *o.Strength != 0.7 ||
		!strings.HasPrefix(o.Description, "Calm water") || o.Civitai != (CivitaiIDs{}) {
		t.Fatalf("%+v", o)
	}
	// A record of ours isn't A1111's.
	if _, err := ReadA1111(strings.NewReader(`{"schema": 1, "notes": "x"}`)); err == nil {
		t.Fatal("read our record as A1111's")
	}
	// Its "sd version" may say nothing useful.
	o, _ = ReadA1111(strings.NewReader(`{"sd version": "Unknown", "activation text": 5, "preferred weight": "0.5"}`))
	if o.Base != "" || o.Triggers != nil || o.Strength == nil || *o.Strength != 0.5 {
		t.Fatalf("%+v", o)
	}
}

func TestLoraManagersFile(t *testing.T) {
	o, err := ReadLoraManager(open(t, "moonlit_lake_v3.metadata.json"))
	if err != nil {
		t.Fatal(err)
	}
	if o.Tool != LoraManager || o.Title != "Moonlit Lake" || o.Version != "v3.0" || o.Base != "SDXL 1.0" || o.Kind != "LORA" ||
		o.SHA256 != lakeHash || o.Strength == nil || *o.Strength != 0.8 ||
		o.Civitai != (CivitaiIDs{Model: 5000, Version: 555}) || !slices.Equal(o.Files, []CivitaiFile{{901, lakeHash}}) ||
		!slices.Equal(o.Triggers, []string{"moonlit lake", "night sky"}) || o.Adult == nil || *o.Adult {
		t.Fatalf("%+v", o)
	}
	if len(o.Pictures) != 2 || o.Pictures[0].NSFW || !o.Pictures[1].NSFW || o.Pictures[1].Type != "video" || o.Pictures[0].Meta == nil {
		t.Fatalf("pictures %+v", o.Pictures)
	}
}

func TestStabilityMatrixsFile(t *testing.T) {
	o, err := ReadStabilityMatrix(open(t, "moonlit_lake_v3.cm-info.json"))
	if err != nil {
		t.Fatal(err)
	}
	if o.Tool != StabilityMatrix || o.Title != "Moonlit Lake" || o.Version != "v3.0" || o.Base != "SDXL 1.0" || o.Kind != "LORA" ||
		o.SHA256 != lakeHash || o.Civitai != (CivitaiIDs{Model: 5000, Version: 555}) || o.Files != nil ||
		!slices.Equal(o.Triggers, []string{"moonlit lake", "night sky"}) || o.Adult == nil || *o.Adult {
		t.Fatalf("%+v", o)
	}
}

func TestACivitaiInfo(t *testing.T) {
	o, err := ReadCivitaiInfo(open(t, "dreamshaper_8.civitai.info"))
	if err != nil {
		t.Fatal(err)
	}
	if o.Tool != CivitaiInfo || o.Title != "DreamShaper" || o.Version != "8" || o.Base != "SD 1.5" || o.Kind != "Checkpoint" ||
		o.Civitai != (CivitaiIDs{Model: 4384, Version: 128713}) || len(o.Pictures) != 2 ||
		!slices.Equal(o.Files, []CivitaiFile{{93211, "879db523c30d3b9017143d56705015e15a2cb5628762c11d086fed9538abd7fd"}}) {
		t.Fatalf("%+v", o)
	}
}

func TestOtherToolsFilesThatCantBeReadSayNothing(t *testing.T) {
	readers := map[string]func(io.Reader) (Other, error){"a1111": ReadA1111, "lora manager": ReadLoraManager,
		"stability matrix": ReadStabilityMatrix, "civitai info": ReadCivitaiInfo}
	for name, read := range readers {
		for _, bad := range []string{"", "{", "[1,2]", "null x", `"text"`} {
			if _, err := read(strings.NewReader(bad)); err == nil && bad != "" {
				t.Errorf("%s read %q", name, bad)
			}
		}
		big := `{"notes": "` + strings.Repeat("x", maxRecord) + `"}`
		if _, err := read(strings.NewReader(big)); err == nil {
			t.Errorf("%s read a file over the limit", name)
		}
		// Wrong types and hostile values are dropped, not trusted.
		o, err := read(strings.NewReader(`{"id": "x", "modelId": -4, "ModelId": 1e300, "sha256": "not a hash", "files": [{"id": 0, "hashes": {"SHA256": "ab"}}],
			"images": [{"url": "javascript:alert(1)"}, {"url": "http://example.com/a.png"}], "preferred weight": 1e309}`))
		if err == nil && (o.Civitai != (CivitaiIDs{}) || o.SHA256 != "" || o.Files != nil || o.Pictures != nil || o.Strength != nil) {
			t.Errorf("%s trusted %+v", name, o)
		}
	}
}

// Fuzzing: every reader of another tool's file, and our record's.

func fuzzReader(f *testing.F, read func(io.Reader) (Other, error), seeds ...string) {
	for _, s := range seeds {
		b, _ := os.ReadFile("testdata/" + s)
		f.Add(b)
	}
	f.Add([]byte(`{"civitai": {"files": [{"id": 1, "hashes": {"SHA256": "` + strings.Repeat("a", 64) + `"}}]}}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		o, err := read(bytes.NewReader(b))
		if err != nil {
			return
		}
		for _, f := range o.Files {
			if f.ID <= 0 || len(f.SHA256) != 64 {
				t.Fatalf("a file kept: %+v", f)
			}
		}
		for _, p := range o.Pictures {
			if !strings.HasPrefix(p.URL, "https://") {
				t.Fatalf("a picture kept: %q", p.URL)
			}
		}
		if len(o.Triggers) > maxTriggers || len(o.Description) > maxText || o.SHA256 != "" && len(o.SHA256) != 64 {
			t.Fatalf("unbounded: %d triggers, %d of description", len(o.Triggers), len(o.Description))
		}
	})
}

func FuzzReadA1111(f *testing.F) { fuzzReader(f, ReadA1111, "moonlit_lake_v3.json") }
func FuzzReadLoraManager(f *testing.F) {
	fuzzReader(f, ReadLoraManager, "moonlit_lake_v3.metadata.json")
}
func FuzzReadStabilityMatrix(f *testing.F) {
	fuzzReader(f, ReadStabilityMatrix, "moonlit_lake_v3.cm-info.json")
}
func FuzzReadCivitaiInfo(f *testing.F) { fuzzReader(f, ReadCivitaiInfo, "dreamshaper_8.civitai.info") }

func FuzzReadRecord(f *testing.F) {
	f.Add([]byte(`{"schema": 1, "filename": "m.safetensors", "source": {"provider": "civitai", "version_id": 555, "file_id": 901}}`))
	f.Add([]byte(`{"schema": "1"}`))
	dir := f.TempDir()
	f.Fuzz(func(t *testing.T, b []byte) {
		p := dir + "/m.safetensors.json"
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		r, err := ReadRecord(p)
		if err == nil && r.Schema < 1 {
			t.Fatalf("read a file without a schema as ours: %+v", r)
		}
		for _, pic := range r.Previews {
			if !strings.HasPrefix(pic.URL, "https://") {
				t.Fatalf("a picture kept: %q", pic.URL)
			}
		}
		if len(r.Usage.TriggerWords) > maxTriggers || len(r.Note) > maxText || len(r.Source.About) > maxText || len(r.Source.ModelName) > 512 {
			t.Fatalf("unbounded: %d triggers, %d of note", len(r.Usage.TriggerWords), len(r.Note))
		}
	})
}

// A record read back is outside content too: it is cut down as another
// tool's file is (docs/security.md, "Outside content").
func TestARecordReadBackIsKeptWithinBounds(t *testing.T) {
	long := strings.Repeat("ä", 40<<10)
	var words []string
	for i := range 100 {
		words = append(words, fmt.Sprintf("word %d %s", i, strings.Repeat("x", 600)))
	}
	r := map[string]any{"schema": 1, "note": long, "source": map[string]any{"model_name": long, "about": long},
		"usage": map[string]any{"trigger_words": words, "base_model": long},
		"previews": []map[string]any{{"url": "http://example.com/a.png"}, {"url": "https://image.civitai.com/b.png", "meta": "[1]"},
			{"url": "https://image.civitai.com/c.png", "meta": map[string]string{"prompt": "lake"}}}}
	b, _ := json.Marshal(r)
	p := filepath.Join(t.TempDir(), "m.safetensors.json")
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ReadRecord(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Note) > maxText || len(got.Source.About) > maxText || len(got.Source.ModelName) > 512 || len(got.Usage.BaseModel) > 128 ||
		!utf8.ValidString(got.Note) {
		t.Errorf("text kept: note %d, about %d, name %d, base %d", len(got.Note), len(got.Source.About), len(got.Source.ModelName),
			len(got.Usage.BaseModel))
	}
	if len(got.Usage.TriggerWords) != maxTriggers || len(got.Usage.TriggerWords[0]) > maxTriggerLength {
		t.Errorf("%d trigger words kept, the first %d long", len(got.Usage.TriggerWords), len(got.Usage.TriggerWords[0]))
	}
	if len(got.Previews) != 2 || got.Previews[0].Meta != nil || string(got.Previews[1].Meta) != `{"prompt":"lake"}` {
		t.Errorf("pictures kept: %+v", got.Previews)
	}
}
