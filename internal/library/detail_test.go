package library

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/sidecar"
)

// trainedLoRA is a LoRA whose header says how it was trained.
func trainedLoRA(seed byte) []byte {
	j := `{"__metadata__":{"ss_network_module":"networks.lora","ss_base_model_version":"sdxl_base_v1-0","ss_network_dim":"32",` +
		`"ss_resolution":"(1024, 1024)","ss_num_train_images":"40","ss_num_epochs":"10"},` +
		`"lora_unet_a.lora_down.weight":{"dtype":"F16","shape":[32],"data_offsets":[0,64]}}`
	b := append(binary.LittleEndian.AppendUint64(nil, uint64(len(j))), j...)
	for i := range 64 {
		b = append(b, seed+byte(i))
	}
	return b
}

// civitaiRecord writes our record for a Civitai version beside a model.
func civitaiRecord(t *testing.T, model string, version int64, name string) {
	t.Helper()
	strength := 0.8
	rec := sidecar.Record{Filename: filepath.Base(model),
		Source: sidecar.Source{Provider: "civitai", URL: "https://civitai.com/api/download/models/1", Page: "https://civitai.com/models/100",
			ModelID: 100, VersionID: version, FileID: version + 1000, ModelName: "Moonlit Lake", VersionName: name, About: "A lake by moonlight."},
		Usage:          sidecar.Usage{BaseModel: "SDXL", TriggerWords: []string{"moonlit", "lake"}, SuggestedStrength: &strength},
		Classification: sidecar.Classification{Category: "lora", Confidence: "header", ServiceCalledIt: "checkpoint"},
		Note:           "a note"}
	if _, err := sidecar.WriteRecord(model+".json", rec); err != nil {
		t.Fatal(err)
	}
}

// inspectorLibrary is a library holding two versions of a Civitai LoRA with
// records, a LoRA with nothing beside it, and a sharded model.
func inspectorLibrary(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	f.add(t, "models")
	v3 := f.file(t, "models/loras/moonlit_lake_v3.safetensors", trainedLoRA(1))
	civitaiRecord(t, v3, 300, "v3.0")
	f.file(t, "models/loras/moonlit_lake_v3.preview.png", []byte(pngBytes+"x"))
	f.file(t, "models/loras/moonlit_lake_v3.txt", []byte("moonlit, lake"))
	f.file(t, "models/loras/moonlit_lake_v3.civitai.info", []byte(`{"id":300,"modelId":100,"name":"v3.0","model":{"name":"Moonlit Lake","type":"LORA"},"files":[]}`))
	v2 := f.file(t, "models/loras/old/moonlit_lake_v2.safetensors", trainedLoRA(2))
	civitaiRecord(t, v2, 200, "v2.0")
	f.file(t, "models/loras/plain.safetensors", loraBytes(3, 64))
	f.file(t, "models/unet/big-00001-of-00002.safetensors", loraBytes(4, 64))
	f.file(t, "models/unet/big-00002-of-00002.safetensors", []byte("the second shard"))
	f.scan(t)
	return f
}

func TestTheInspectorReadsAModelWithARecord(t *testing.T) {
	f := inspectorLibrary(t)
	ctx := t.Context()
	id := f.byRel(t, "loras/moonlit_lake_v3.safetensors").ID
	d, err := f.l.ModelDetail(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "Moonlit Lake" || d.Title != "Moonlit Lake" || d.Version != "v3.0" || d.Path != "loras/moonlit_lake_v3.safetensors" ||
		d.Folder.Path != "loras" || d.Kind != "lora" || d.Format != "safetensors" || d.Note != "a note" || !d.Record {
		t.Fatalf("detail %+v", d)
	}
	if strings.Join(d.Triggers, "|") != "moonlit|lake" || d.Strength == nil || *d.Strength != 0.8 || d.Dim == nil || *d.Dim != 32 {
		t.Fatalf("triggers %q, strength %v, dim %v", d.Triggers, d.Strength, d.Dim)
	}
	if d.Training == nil || *d.Training != (Training{Resolution: "1024×1024", Images: 40, Epochs: 10}) {
		t.Fatalf("training %+v", d.Training)
	}
	if d.Service == nil || d.Service.ModelID != 100 || d.Service.VersionID != 300 || d.Service.FileID != 1300 ||
		d.Service.Page != "https://civitai.com/models/100" || d.Service.About != "A lake by moonlight." {
		t.Fatalf("service %+v", d.Service)
	}
	var ids map[string]any
	if json.Unmarshal(d.Identity, &ids) != nil || ids["service"] != "civitai" || ids["version"] != float64(300) {
		t.Fatalf("identity %s", d.Identity)
	}
	// The header and the service disagree: both readings are shown.
	if d.Readings == nil || *d.Readings != (Readings{Header: "lora", Service: "checkpoint"}) {
		t.Fatalf("readings %+v (kind from %s)", d.Readings, d.KindFrom)
	}
	if !strings.Contains(strings.Join(d.Tools, ","), "civitai-info") {
		t.Fatalf("tools %q", d.Tools)
	}

	h, err := f.l.ModelHeader(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var header struct {
		Format  string
		Tensors int64
		Meta    map[string]string
		Kind    string
	}
	if json.Unmarshal(h, &header) != nil || header.Format != "safetensors" || header.Tensors != 1 || header.Meta["ss_num_epochs"] != "10" || header.Kind != "lora" {
		t.Fatalf("header %s", h)
	}

	files, err := f.l.ModelFiles(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, x := range files {
		got = append(got, x.Role+":"+x.Name)
	}
	want := "model:moonlit_lake_v3.safetensors record:moonlit_lake_v3.safetensors.json civitai-info:moonlit_lake_v3.civitai.info " +
		"picture:moonlit_lake_v3.preview.png triggers:moonlit_lake_v3.txt"
	if strings.Join(got, " ") != want || files[0].Size != int64(len(trainedLoRA(1))) {
		t.Fatalf("files %s", strings.Join(got, " "))
	}

	// Both versions here, the newest first; the plain LoRA is alone.
	v, err := f.l.ModelVersions(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if v.By != "civitai" || v.Key != "100" || len(v.Items) != 2 || v.Items[0].Version != "v3.0" || v.Items[1].Version != "v2.0" {
		t.Fatalf("versions %+v", v)
	}
	// The tabs' names count what they list.
	if d, err := f.l.ModelDetail(ctx, id); err != nil || d.Files != 5 || d.Versions != 2 {
		t.Fatalf("counts %d files, %d versions, %v", d.Files, d.Versions, err)
	}
	if p, err := f.l.ModelLocation(ctx, id); err != nil || filepath.Base(p) != "moonlit_lake_v3.safetensors" {
		t.Fatalf("location %s, %v", p, err)
	}
}

// Each file the Files tab lists is shown in Explorer where it is, named as the
// listing names it; a record in the records folder is found there.
func TestTheFilesTabsFilesAreFoundByTheirListing(t *testing.T) {
	f := newFixture(t)
	mirror := t.TempDir()
	f.l.opts.Records = func() string { return mirror }
	f.add(t, "models")
	moon := f.file(t, "models/loras/moon.safetensors", loraBytes(3, 64))
	picture := f.file(t, "models/loras/moon.preview.png", []byte(pngBytes))
	rec := filepath.Join(mirror, "loras", "moon.safetensors.json")
	os.MkdirAll(filepath.Dir(rec), 0o755)
	sidecar.WriteRecord(rec, sidecar.Record{Filename: "moon.safetensors"})
	f.scan(t)
	ctx := t.Context()
	id := f.byRel(t, "loras/moon.safetensors").ID

	for name, want := range map[string]string{"moon.safetensors": moon, "moon.preview.png": picture, "moon.safetensors.json": rec} {
		if p, err := f.l.ModelFileLocation(ctx, id, name); err != nil || p != want {
			t.Errorf("%s: %s, %v", name, p, err)
		}
	}
	// Only a name the listing has: not another file in the folder, nor a path.
	f.file(t, "models/loras/other.safetensors", loraBytes(4, 64))
	for _, name := range []string{"other.safetensors", "", ".", "../loras/moon.safetensors", moon, "moon.preview.png/..", "MOON.safetensors"} {
		if _, err := f.l.ModelFileLocation(ctx, id, name); !apperr.Is(err, apperr.Invalid) {
			t.Errorf("%q: %v", name, err)
		}
	}
	if _, err := f.l.ModelFileLocation(ctx, 999, "moon.safetensors"); !apperr.Is(err, apperr.NotFound) {
		t.Errorf("no such model: %v", err)
	}
}

func TestTheInspectorReadsAModelWithNothingBesideIt(t *testing.T) {
	f := inspectorLibrary(t)
	ctx := t.Context()
	id := f.byRel(t, "loras/plain.safetensors").ID
	d, err := f.l.ModelDetail(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "plain" || d.Title != "" || d.Record || d.Service != nil || d.Identity != nil || d.Readings != nil ||
		d.Strength != nil || len(d.Triggers) != 0 || d.Tools == nil || d.Status != "unidentified" {
		t.Fatalf("detail %+v", d)
	}
	if d.Collections == nil || len(d.Collections) != 0 {
		t.Fatalf("collections %v: an empty list, never null", d.Collections)
	}
	// The collections it is in, by id, in order: Favourites and one made.
	set, err := f.l.AddCollection(ctx, "Set")
	if err != nil {
		t.Fatal(err)
	}
	cols, _ := f.l.Collections(ctx)
	for _, c := range []int64{set.ID, cols[0].ID} {
		if _, err := f.l.Collect(ctx, c, Selection{IDs: []int64{id}}, true); err != nil {
			t.Fatal(err)
		}
	}
	if d, _ = f.l.ModelDetail(ctx, id); len(d.Collections) != 2 || d.Collections[0] != cols[0].ID || d.Collections[1] != set.ID || !d.Favourite {
		t.Fatalf("collections %v (Favourites %d, Set %d), favourite %v", d.Collections, cols[0].ID, set.ID, d.Favourite)
	}
	if _, err := f.l.Collect(ctx, set.ID, Selection{IDs: []int64{id}}, false); err != nil {
		t.Fatal(err)
	}
	if d, _ = f.l.ModelDetail(ctx, id); len(d.Collections) != 1 || d.Collections[0] != cols[0].ID {
		t.Fatalf("collections after taking it out of Set %v", d.Collections)
	}
	if files, _ := f.l.ModelFiles(ctx, id); len(files) != 1 || files[0].Role != "model" {
		t.Fatalf("files %+v", files)
	}
	if v, _ := f.l.ModelVersions(ctx, id); v.By != "" || len(v.Items) != 1 || v.Items[0].ID != id {
		t.Fatalf("versions %+v", v)
	}

	// A sharded set lists its shards.
	big := f.byRel(t, "unet/big-00001-of-00002.safetensors").ID
	files, err := f.l.ModelFiles(ctx, big)
	if err != nil || len(files) != 2 || files[0].Role != "shard" || files[1].Name != "big-00002-of-00002.safetensors" || files[1].Size != 16 {
		t.Fatalf("shards %+v, %v", files, err)
	}

	// A model whose file went: listed as missing; Explorer shows its folder.
	os.Remove(filepath.Join(f.dir, "models", "loras", "plain.safetensors"))
	if files, _ := f.l.ModelFiles(ctx, id); len(files) != 1 || !files[0].Missing {
		t.Fatalf("a missing file %+v", files)
	}
	if p, err := f.l.ModelLocation(ctx, id); err != nil || filepath.Base(p) != "loras" {
		t.Fatalf("location %s, %v", p, err)
	}

	for _, read := range []func() error{
		func() error { _, err := f.l.ModelDetail(ctx, 999); return err },
		func() error { _, err := f.l.ModelHeader(ctx, 999); return err },
		func() error { _, err := f.l.ModelFiles(ctx, 999); return err },
		func() error { _, err := f.l.ModelVersions(ctx, 999); return err },
		func() error { _, err := f.l.ModelLocation(ctx, 999); return err },
	} {
		if err := read(); !apperr.Is(err, apperr.NotFound) {
			t.Errorf("no such model: %v", err)
		}
	}
}

// A file named as a pickle whose header can't be read is still marked as able
// to run code, and nothing is kept of a header that wasn't read: its row has
// no format, and a header read before stays as it was.
func TestAFileNamedAsAPickleIsMarkedWhenItsHeaderCannotBeRead(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	// A safetensors header that says it runs past the end of its file.
	cut := append(binary.LittleEndian.AppendUint64(nil, 1<<20), `{"__metadata__":{`...)
	f.file(t, "models/checkpoints/cut.ckpt", cut)
	f.file(t, "models/checkpoints/cut.safetensors", cut)
	was := f.file(t, "models/checkpoints/was.ckpt", loraBytes(1, 64))
	f.scan(t)
	if err := os.WriteFile(was, cut, 0o644); err != nil {
		t.Fatal(err)
	}
	f.scan(t)

	header := func(rel string) string {
		h, err := f.l.ModelHeader(t.Context(), f.byRel(t, rel).ID)
		if err != nil {
			t.Fatal(err)
		}
		return string(h)
	}
	if got := header("checkpoints/cut.ckpt"); got != `{"canRunCode":true}` {
		t.Errorf("named as a pickle, its header is %s, want the mark alone", got)
	}
	if r := f.byRel(t, "checkpoints/cut.ckpt"); r.Format != "" {
		t.Errorf("its row's format is %q, want none", r.Format)
	}
	if got := header("checkpoints/cut.safetensors"); got != "" {
		t.Errorf("not named as a pickle, its header is %s, want none", got)
	}
	var read struct {
		Format     string
		CanRunCode bool
	}
	if got := header("checkpoints/was.ckpt"); json.Unmarshal([]byte(got), &read) != nil || read.Format != "safetensors" || !read.CanRunCode {
		t.Errorf("the header read before is %s, want it kept", got)
	}
}

// The Versions tab finds a model's other files through an index, not a walk
// over every model.
func TestTheVersionsUseTheirIndexes(t *testing.T) {
	f := newFixture(t)
	for where, want := range map[string]string{
		byCivitaiModel: "INDEX model_details_civitai_model",
		byRepo:         "INDEX models_repo",
	} {
		rows, err := f.db.Read().Query(`EXPLAIN QUERY PLAN SELECT `+modelColumns+` FROM models WHERE `+where, 1, 2)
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
		if all := strings.Join(plan, "\n"); !strings.Contains(all, want) {
			t.Errorf("the plan lacks %q:\n%s", want, all)
		}
	}
}
