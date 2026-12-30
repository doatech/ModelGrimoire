package app

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/previews"
	"github.com/doatech/modelgrimoire/internal/queue"
	"github.com/doatech/modelgrimoire/internal/safepath"
	"github.com/doatech/modelgrimoire/internal/settings"
	"github.com/doatech/modelgrimoire/internal/sidecar"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/source/civitai"
	"github.com/doatech/modelgrimoire/internal/source/direct"
	"github.com/doatech/modelgrimoire/internal/source/huggingface"
	"github.com/doatech/modelgrimoire/internal/source/modelscope"
	"github.com/doatech/modelgrimoire/internal/store"
	"github.com/doatech/modelgrimoire/internal/testserver"
	"github.com/doatech/modelgrimoire/internal/transfer"
)

// refuseAll is a client that sends nothing: a request is an error.
type refuseAll struct{}

func (refuseAll) Do(*http.Request) (*http.Response, error) {
	return nil, errors.New("no request leaves this test")
}

// besideRig downloads for real from test servers recording Civitai and
// Hugging Face, and writes the files beside each download as the app does.
type besideRig struct {
	civ, hf, ms *testserver.Server
	q           *queue.Queue
	b           besides // what the queue calls as a download ends
	runner      *jobs.Runner
	lib         *library.Library
	db          *store.Store
	sub         *events.Subscription
	root        library.Root
	cache       string
	stopJobs    func() // stops the jobs runner alone, as the app does when it stops, and waits for it

	mu  sync.Mutex
	set settings.Settings
}

func (r *besideRig) change(c func(*settings.Settings)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c(&r.set)
}

// loraHead is a kohya LoRA's header, so the files classify.
func loraHead() []byte {
	j := `{"__metadata__":{"ss_network_module":"networks.lora","ss_base_model_version":"sdxl_base_v1-0"},` +
		`"lora_unet_a.lora_down.weight":{"dtype":"F16","shape":[2,2],"data_offsets":[0,8]}}`
	return append(binary.LittleEndian.AppendUint64(nil, uint64(len(j))), j...)
}

func newBesideRig(t *testing.T) *besideRig {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	dir := t.TempDir()
	db, err := store.Open(t.Context(), filepath.Join(dir, "grimoire.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	hub := events.New("run")
	runner, err := jobs.New(t.Context(), db, hub, log)
	if err != nil {
		t.Fatal(err)
	}
	r := &besideRig{set: settings.Defaults(), cache: filepath.Join(dir, "cache", "previews"), runner: runner, db: db, sub: hub.Subscribe(10000)}
	t.Cleanup(r.sub.Close)
	lib := library.New(db, hub, log, library.Options{Jobs: runner, Records: func() string {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.set.Sidecars.RecordsFolder
	}})
	r.lib = lib
	os.Mkdir(filepath.Join(dir, "models"), 0o755)
	if r.root, err = lib.AddRoot(t.Context(), filepath.Join(dir, "models")); err != nil {
		t.Fatal(err)
	}
	r.civ, r.hf, r.ms = testserver.New(), testserver.New(), testserver.New()
	t.Cleanup(r.civ.Close)
	t.Cleanup(r.hf.Close)
	t.Cleanup(r.ms.Close)
	if err := r.civ.LoadAnswers("../source/civitai/testdata/answers.json"); err != nil {
		t.Fatal(err)
	}
	if err := r.hf.LoadAnswers("../source/huggingface/testdata/answers.json"); err != nil {
		t.Fatal(err)
	}
	if err := r.ms.LoadAnswers("../source/modelscope/testdata/answers.json"); err != nil {
		t.Fatal(err)
	}
	r.civ.Add("moonlit.fp16.safetensors", 1<<20).SetHead(loraHead())
	r.hf.Add("moonlit_lake.safetensors", 1<<20).SetHead(loraHead())
	r.civ.Add("plain.safetensors", 1<<20).SetHead(loraHead())
	r.ms.Add("qwen_tiny.safetensors", 1<<20).SetHead(loraHead())
	opts := httpx.Options{RootCAs: r.civ.Certs()}
	client := httpx.NewTransfer(opts)
	hfOpts := httpx.Options{RootCAs: r.hf.Certs()}
	msOpts := httpx.Options{RootCAs: r.ms.Certs()}
	sources := source.New(
		civitai.New(httpx.NewAPI(opts), client, civitai.Options{Base: r.civ.Service, Local: true}),
		huggingface.New(httpx.NewAPI(hfOpts), httpx.NewTransfer(hfOpts), huggingface.Options{Base: r.hf.Service, Local: true, Token: func() string { return "hf_good" }}),
		modelscope.New(httpx.NewAPI(msOpts), httpx.NewTransfer(msOpts), modelscope.Options{Base: r.ms.Service, Local: true}),
		direct.New(client, direct.Options{}))
	get := func() settings.Settings {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.set.Clone()
	}
	// Only cached pictures: a fetch is refused with an error. A nil client
	// would fault on the call, and on Windows a fault, even one the job's
	// recover catches, can write past its goroutine's stack (golang/go#81238).
	pics := previews.New(r.cache, refuseAll{}, previews.Options{})
	r.b = besides{runner: runner, lib: lib, settings: get, pictures: pics, log: log,
		forget: func(ctx context.Context, id int64) error { return r.q.ForgetInfo(ctx, id) }}
	r.q = queue.New(db, hub, queue.Options{Settings: get, Resolver: queue.Services(sources, client), Library: lib, Log: log,
		Transfer: transfer.Options{Client: client}, Finished: r.b.done})
	ctx, cancel := context.WithCancel(context.Background())
	jobsCtx, cancelJobs := context.WithCancel(ctx)
	jobsDone := make(chan struct{})
	r.stopJobs = func() { cancelJobs(); <-jobsDone }
	var wg sync.WaitGroup
	wg.Go(func() { defer close(jobsDone); runner.Run(jobsCtx) })
	wg.Go(func() { r.q.Run(ctx) })
	t.Cleanup(func() {
		cancel()
		wg.Wait()
		db.Close()
	})
	return r
}

// fetch downloads a link's ticked file into dest and waits for the files
// beside it: its record, or the job when there is none.
func (r *besideRig) fetch(t *testing.T, link, dest string) string {
	t.Helper()
	model, _ := r.fetched(t, link, dest)
	return model
}

// fetched is fetch, answering the finished download too.
func (r *besideRig) fetched(t *testing.T, link, dest string) (string, queue.Download) {
	t.Helper()
	res, err := r.q.Resolve(source.Typed(t.Context()), link, true)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(res.Files, func(f queue.Placed) bool { return f.Picked })
	d, err := r.q.AddResolved(t.Context(), res.ID, queue.Pick{File: i, Dest: &queue.Folder{Root: r.root.ID, Path: dest}})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		got, _ := r.q.Get(t.Context(), d.ID)
		if got.State == queue.Failed || time.Now().After(deadline) {
			t.Fatalf("%+v", got)
		}
		name := got.Title
		if name == "" {
			name = got.File
		}
		if got.State == queue.Done && r.written(t, name) {
			got, _ = r.q.Get(t.Context(), d.ID) // as it ended: its link kept without its query
			return filepath.Join(r.root.Path, filepath.FromSlash(dest), got.File), got
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// written says whether the job writing the files beside the download of
// this name (its title) has ended.
func (r *besideRig) written(t *testing.T, name string) bool {
	t.Helper()
	w, err := r.runner.List(t.Context(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range w.Items {
		if j.Kind == "sidecars" && strings.HasSuffix(j.Title, " "+name) && j.Finished != nil {
			return true
		}
	}
	return false
}

func readRecord(t *testing.T, path string) sidecar.Record {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var r sidecar.Record
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestTheFilesBesideACivitaiDownload(t *testing.T) {
	r := newBesideRig(t)
	r.change(func(s *settings.Settings) { s.Sidecars.TriggerText = true })
	// The first sample is in the cache already: nothing is fetched from Civitai's image host.
	pic := "https://image.civitai.com/xG1nkqKTMzGDvpLrqFT7WA/dd9b038c-bd15-43ab-86ab-66e145ad7ff2/original=true/lake.jpeg"
	os.MkdirAll(r.cache, 0o755)
	jpeg := append([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0, 0x10, 'J', 'F', 'I', 'F', 0}, make([]byte, 100)...)
	os.WriteFile(filepath.Join(r.cache, previews.Key(pic)+".jpg"), jpeg, 0o644)

	model, d := r.fetched(t, "https://civitai.com/models/5000?modelVersionId=555&fileId=901", "loras/SDXL")
	// Written from what the download kept of its link, which then goes
	//: nothing reads it again.
	var kept bool
	if err := r.db.Read().QueryRow(`SELECT info IS NOT NULL FROM downloads WHERE id = ?`, d.ID).Scan(&kept); err != nil || kept {
		t.Errorf("the download kept its info after its files were written: %v", err)
	}
	rec := readRecord(t, model+".json")
	if rec.Schema != 1 || rec.Filename != "moonlit.fp16.safetensors" || rec.DownloadedAt == "" ||
		rec.Source.Provider != "civitai" || rec.Source.ModelID != 5000 || rec.Source.VersionID != 555 || rec.Source.ModelName != "Moonlit Lake" ||
		rec.Source.VersionName != "v3.0" || rec.Source.URL != r.civ.Service+"/api/download/models/555" || rec.Source.About != "Calm water at night." ||
		rec.Integrity.Size != 1<<20 || len(rec.Integrity.SHA256) != 64 ||
		rec.Classification.Category != "lora" || rec.Classification.Confidence != "header" || rec.Classification.ServiceCalledIt != "lora" ||
		rec.Usage.BaseModel != "SDXL 1.0" || !slices.Equal(rec.Usage.TriggerWords, []string{"moonlit lake", "night sky"}) ||
		rec.Usage.Precision != "fp16" || len(rec.Previews) != 2 || !rec.Previews[1].NSFW {
		t.Fatalf("record: %+v", rec)
	}
	dir := filepath.Dir(model)
	info, err := os.ReadFile(filepath.Join(dir, "moonlit.fp16.civitai.info"))
	if err != nil || !strings.Contains(string(info), `"air":"urn:air:sdxl:lora:civitai:5000@555"`) {
		t.Fatalf(".civitai.info: %v %.100s", err, info)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "moonlit.fp16.preview.jpg")); err != nil || string(b) != string(jpeg) {
		t.Fatalf("the preview: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "moonlit.fp16.txt")); err != nil || string(b) != "moonlit lake, night sky\n" {
		t.Fatalf("the trigger words: %q %v", b, err)
	}
}

// A download that finishes as the app stops, its jobs runner closed, still
// has its record and the small files beside it: they are written as it
// finishes, not by the job (review finding 10).
func TestADownloadThatFinishesAsTheAppStopsHasItsRecord(t *testing.T) {
	r := newBesideRig(t)
	r.change(func(s *settings.Settings) { s.Sidecars.TriggerText = true })
	r.stopJobs()
	res, err := r.q.Resolve(source.Typed(t.Context()), "https://civitai.com/models/5000?modelVersionId=555&fileId=901", true)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(res.Files, func(f queue.Placed) bool { return f.Picked })
	d, err := r.q.AddResolved(t.Context(), res.ID, queue.Pick{File: i, Dest: &queue.Folder{Root: r.root.ID, Path: "loras"}})
	if err != nil {
		t.Fatal(err)
	}
	model := filepath.Join(r.root.Path, "loras", "moonlit.fp16.safetensors")
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		got, _ := r.q.Get(t.Context(), d.ID)
		if got.State == queue.Failed || time.Now().After(deadline) {
			t.Fatalf("%+v", got)
		}
		if got.State == queue.Done {
			break
		}
	}
	// Done is committed just before the files are written, one after another.
	for _, at := range []string{model + ".json", filepath.Join(r.root.Path, "loras", "moonlit.fp16.civitai.info"), filepath.Join(r.root.Path, "loras", "moonlit.fp16.txt")} {
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if _, err := os.Stat(at); err == nil {
				break
			} else if time.Now().After(deadline) {
				t.Fatal("not written:", err)
			}
		}
	}
	rec := readRecord(t, model+".json")
	if rec.Source.Provider != "civitai" || rec.Source.VersionID != 555 || rec.Integrity.Size != 1<<20 {
		t.Fatalf("record: %+v", rec)
	}
	// No job made it a model, so it kept what its service said.
	var kept bool
	if err := r.db.Read().QueryRow(`SELECT info IS NOT NULL FROM downloads WHERE id = ?`, d.ID).Scan(&kept); err != nil || !kept {
		t.Errorf("the download forgot its info, its model not made: %v", err)
	}
}

// A download whose files beside it couldn't all be written keeps what its
// service said (spec § 6): only once they are is it forgotten.
func TestADownloadWhoseRecordCantBeWrittenKeepsItsInfo(t *testing.T) {
	r := newBesideRig(t)
	r.change(func(s *settings.Settings) { s.Sidecars.Preview = false }) // its sample isn't cached
	dir := filepath.Join(r.root.Path, "loras")
	// A folder where its record goes.
	if err := os.MkdirAll(filepath.Join(dir, "moonlit.fp16.safetensors.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, d := r.fetched(t, "https://civitai.com/models/5000?modelVersionId=555&fileId=901", "loras")
	var kept bool
	if err := r.db.Read().QueryRow(`SELECT info IS NOT NULL FROM downloads WHERE id = ?`, d.ID).Scan(&kept); err != nil || !kept {
		t.Errorf("the download forgot its info, its record not written: %v", err)
	}
}

func TestSharedFilesStayWhenThereAndOff(t *testing.T) {
	r := newBesideRig(t)
	r.change(func(s *settings.Settings) { s.Sidecars.CivitaiInfo, s.Sidecars.Preview = true, false })
	dir := filepath.Join(r.root.Path, "loras")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "moonlit.fp16.civitai.info"), []byte("mine"), 0o644)
	model := r.fetch(t, "https://civitai.com/models/5000?modelVersionId=555&fileId=901", "loras")
	if b, _ := os.ReadFile(filepath.Join(dir, "moonlit.fp16.civitai.info")); string(b) != "mine" {
		t.Fatalf("another tool's .civitai.info was written over: %.60s", b)
	}
	entries, _ := os.ReadDir(dir)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if want := []string{"moonlit.fp16.civitai.info", "moonlit.fp16.safetensors", "moonlit.fp16.safetensors.json"}; !slices.Equal(names, want) {
		t.Fatalf("beside it: %q, want %q (no preview, no .txt: their settings are off)", names, want)
	}
	if _, err := os.Stat(model + ".json"); err != nil {
		t.Fatal(err)
	}
}

func TestRecordsOfHuggingFaceAndDirectDownloads(t *testing.T) {
	r := newBesideRig(t)
	mirror := t.TempDir()
	model := r.fetch(t, r.hf.Service+"/moonlit/lake-lora/blob/main/moonlit_lake.safetensors", "loras/SDXL")
	rec := readRecord(t, model+".json")
	if rec.Source.Provider != "huggingface" || rec.Source.RepoID != "moonlit/lake-lora" || rec.Source.Commit != "1965e17d2e745fcbf8f4004bdbdf603421ef37a8" ||
		rec.Source.Page != r.hf.Service+"/moonlit/lake-lora" || rec.Usage.BaseModel != "stabilityai/stable-diffusion-xl-base-1.0" {
		t.Fatalf("Hugging Face record: %+v", rec)
	}

	// A direct link signed in its query; its record is in the mirror folder.
	r.change(func(s *settings.Settings) { s.Sidecars.RecordsFolder = mirror })
	signed := r.civ.URL("plain.safetensors") + "?X-Amz-Signature=secretsecret&token=hf_secretsecretsecretsecretsecret"
	model = r.fetch(t, signed, "loras/SDXL/night")
	rec = readRecord(t, filepath.Join(mirror, "loras", "SDXL", "night", "plain.safetensors.json"))
	if rec.Source.Provider != "direct" || rec.Source.URL != r.civ.URL("plain.safetensors") {
		t.Fatalf("direct record: %+v", rec)
	}
	if _, err := os.Stat(model + ".json"); err == nil {
		t.Fatal("a record beside the model as well as in the mirror")
	}
	// Nor does the library's model keep the signed query (it is shown).
	if id := r.identities(t)["loras/SDXL/night/plain.safetensors"]; id == "" || strings.Contains(id, "secret") {
		t.Errorf("the model's identity %q", id)
	}
	for _, top := range []string{r.root.Path, mirror} {
		filepath.WalkDir(top, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || strings.HasSuffix(p, ".safetensors") {
				return err
			}
			if b, _ := os.ReadFile(p); strings.Contains(string(b), "secret") || strings.Contains(string(b), "hf_good") {
				t.Errorf("%s holds a token or a signed query", p)
			}
			return nil
		})
	}
}

// A record holds enough to rebuild its download's identity, for every
// service, once the database is gone (issue #58).
func TestARecordRebuildsItsDownloadsIdentity(t *testing.T) {
	r := newBesideRig(t)
	for _, tc := range []struct{ name, link, dest string }{
		{"Civitai: a version with several files", "https://civitai.com/models/5000?modelVersionId=555&fileId=901", "loras"},
		{"Hugging Face", r.hf.Service + "/moonlit/lake-lora/blob/main/moonlit_lake.safetensors", "loras/hf"},
		{"ModelScope", r.ms.Service + "/models/Qwen/Tiny-Image/file/view/master/qwen_tiny.safetensors", "loras/ms"},
		{"direct, signed in its query", r.civ.URL("plain.safetensors") + "?X-Amz-Signature=secretsecret", "loras/direct"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model, d := r.fetched(t, tc.link, tc.dest)
			rec := readRecord(t, model+".json")
			got := source.RecordIdentity(rec.Source.Provider, rec.Source.URL, rec.Source.VersionID, rec.Source.FileID)
			if got == "" || got != d.Identity() {
				t.Fatalf("rebuilt from the record: %s\nthe download's:       %s", got, d.Identity())
			}
			if strings.Contains(got, "secret") {
				t.Fatalf("the identity holds the link's query: %s", got)
			}
		})
	}
}

// identities is each model's identity, by its path in the root.
func (r *besideRig) identities(t *testing.T) map[string]string {
	t.Helper()
	rows, err := r.db.Read().Query(`SELECT rel_path, coalesce(identity, '') FROM models`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var rel, id string
		rows.Scan(&rel, &id)
		out[rel] = id
	}
	return out
}

// scan scans the library and waits for it, answering the model events it sent.
func (r *besideRig) scan(t *testing.T) []string {
	t.Helper()
	j, err := r.lib.Scan(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	var changed []string
	deadline := time.After(30 * time.Second)
	for {
		select {
		case e := <-r.sub.C():
			switch e.Type {
			case "models.changed", "models.removed":
				changed = append(changed, e.Type+" "+string(e.Data))
			case "job.done":
				var done jobs.Job
				if json.Unmarshal(e.Data, &done) == nil && done.ID == j.ID {
					return changed
				}
			}
		case <-deadline:
			t.Fatal("the scan didn't end")
		}
	}
}

func (r *besideRig) drain() {
	for {
		select {
		case <-r.sub.C():
		default:
			return
		}
	}
}

const modelRow = `SELECT json_array(id, name, size, mtime_ms, kind, kind_source, base, identity, source, title, version_name,
	triggers, sha256, besides, search, has_record) FROM models WHERE rel_path = ?`

// A finished download is a model at once, with its identity, and a scan
// afterwards finds nothing to change (issue #50).
func TestADownloadIsAModelAtOnce(t *testing.T) {
	r := newBesideRig(t)
	r.change(func(s *settings.Settings) { s.Sidecars.Preview = false }) // no picture is fetched here
	model, d := r.fetched(t, "https://civitai.com/models/5000?modelVersionId=555&fileId=901", "loras/SDXL")
	rel := "loras/SDXL/" + filepath.Base(model)
	var title, source, kind, sum string
	if err := r.db.Read().QueryRow(`SELECT title, source, kind, coalesce(sha256, '') FROM models WHERE rel_path = ?`, rel).Scan(&title, &source, &kind, &sum); err != nil {
		t.Fatalf("no model before a scan: %v", err)
	}
	if got := r.identities(t)[rel]; got != d.Identity() || title != "Moonlit Lake" || source != "civitai" || kind != "lora" || sum != d.SHA256 {
		t.Fatalf("the model: %s %q %q %q %q", got, title, source, kind, sum)
	}
	var before, after string
	r.db.Read().QueryRow(modelRow, rel).Scan(&before)
	r.drain()
	if changed := r.scan(t); len(changed) != 0 {
		t.Fatalf("a scan after the download changed %v", changed)
	}
	r.db.Read().QueryRow(modelRow, rel).Scan(&after)
	if after != before {
		t.Fatalf("the scan changed the model:\n%s\n%s", before, after)
	}
}

// With the database emptied, a scan rebuilds each downloaded model's
// identity from its record (issues #50, #58).
func TestAnEmptiedLibraryIsRebuiltFromTheRecords(t *testing.T) {
	r := newBesideRig(t)
	r.change(func(s *settings.Settings) { s.Sidecars.Preview = false }) // no picture is fetched here
	want := map[string]string{}
	for _, tc := range []struct{ link, dest string }{
		{"https://civitai.com/models/5000?modelVersionId=555&fileId=901", "loras"},
		{r.hf.Service + "/moonlit/lake-lora/blob/main/moonlit_lake.safetensors", "loras/hf"},
		{r.ms.Service + "/models/Qwen/Tiny-Image/file/view/master/qwen_tiny.safetensors", "loras/ms"},
		{r.civ.URL("plain.safetensors") + "?X-Amz-Signature=secretsecret", "loras/direct"},
	} {
		model, d := r.fetched(t, tc.link, tc.dest)
		want[tc.dest+"/"+filepath.Base(model)] = d.Identity()
	}
	if err := r.db.Write(t.Context(), func(tx *sql.Tx) error { _, err := tx.Exec(`DELETE FROM models`); return err }); err != nil {
		t.Fatal(err)
	}
	r.scan(t)
	if got := r.identities(t); !maps.Equal(got, want) {
		t.Fatalf("identities %v\nwant %v", got, want)
	}
}

// A file whose name is past the length limit downloads under a name that
// leaves room for its partial and resume files and its record, and another
// file of that name takes -2 (#59).
func TestANameAtTheLengthLimitDownloadsWithItsRecord(t *testing.T) {
	r := newBesideRig(t)
	long := strings.Repeat("n", 250) + ".safetensors"
	r.civ.Add(long, 1<<20).SetHead(loraHead())
	r.hf.Add(long, 1<<20).SetHead(loraHead())
	first := r.fetch(t, r.civ.URL(long), "loras")
	if len(filepath.Base(first)) != safepath.MaxModel || !strings.HasSuffix(first, ".safetensors") {
		t.Fatalf("the first: %d characters, %q", len(filepath.Base(first)), filepath.Base(first))
	}
	if rec := readRecord(t, first+".json"); rec.Filename != filepath.Base(first) {
		t.Fatalf("its record names %q", rec.Filename)
	}
	_, d := r.fetched(t, r.hf.URL(long), "loras")
	second := filepath.Join(filepath.Dir(first), d.File)
	if len(d.File) != safepath.MaxModel || !strings.HasSuffix(d.File, "-2.safetensors") {
		t.Fatalf("the second: %q", d.File)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(second + ".json"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the second's record wasn't written")
		}
	}
}

// A newer version of a model in the library is offered that model's folder
// first, and goes there (docs/spec.md, § 3 "Placement").
func TestANewerVersionGoesWhereTheModelIs(t *testing.T) {
	r := newBesideRig(t)
	dir := filepath.Join(r.root.Path, "loras", "Moonlit")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "old.safetensors"), append(loraHead(), make([]byte, 8)...), 0o644)
	os.WriteFile(filepath.Join(dir, "old.civitai.info"), []byte(`{"id":556,"modelId":5000,"name":"v2.0","model":{"name":"Moonlit Lake","type":"LORA"}}`), 0o644)
	r.scan(t)

	res, err := r.q.Resolve(source.Typed(t.Context()), "https://civitai.com/models/5000?modelVersionId=555&fileId=901", true)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(res.Files, func(f queue.Placed) bool { return f.Picked })
	first := res.Files[i].Folders[0]
	if first.Folder.Path != "loras/Moonlit" || first.Reasons[0] != "v2.0 is in this folder" {
		t.Fatalf("offered first: %+v", res.Files[i].Folders)
	}
	model := r.fetch(t, "https://civitai.com/models/5000?modelVersionId=555&fileId=901", first.Folder.Path)
	if filepath.Dir(model) != dir {
		t.Fatalf("it went to %s", model)
	}
}

// A repository's config files and readme come with its model but are none:
// they stay in the folder and out of the library, with no record, so a scan
// afterwards finds nothing missing.
func TestARepositorysReadmeIsNoModel(t *testing.T) {
	r := newBesideRig(t)
	dir := filepath.Join(r.root.Path, "loras", "SDXL")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Moonlit Lake\n"), 0o644)
	// Its row as the queue keeps a finished one, with its link's description.
	if err := r.db.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO downloads (id, state, position, identity, source, url, file_name, info, created_ms)
			VALUES (7, 'done', 1, '{}', 'huggingface', 'https://huggingface.co/moonlit/lake-lora', 'README.md', '{"about": {"text": "Moonlit Lake"}}', 1)`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	r.b.done(queue.Download{ID: 7, State: queue.Done, Title: "moonlit/lake-lora", File: "README.md",
		Dest: &queue.Folder{Root: r.root.ID, Path: "loras/SDXL"}, Source: source.HuggingFace})
	var info sql.NullString
	if err := r.db.Read().QueryRow(`SELECT info FROM downloads WHERE id = 7`).Scan(&info); err != nil || info.Valid {
		t.Errorf("the readme's download keeps %q (%v)", info.String, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "README.md.json")); err == nil {
		t.Error("a record beside the readme")
	}
	w, err := r.runner.List(t.Context(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(w.Items, func(j jobs.Job) bool { return j.Kind == "sidecars" }) {
		t.Fatal("files are written beside the readme")
	}
	r.drain()
	if changed := r.scan(t); len(changed) != 0 {
		t.Fatalf("a scan after the readme changed %v", changed)
	}
	var n int
	r.db.Read().QueryRow(`SELECT count(*) FROM models`).Scan(&n)
	if n != 0 {
		t.Fatalf("the library holds %d models", n)
	}
}
