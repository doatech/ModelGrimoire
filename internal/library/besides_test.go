package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/sidecar"
	"github.com/doatech/modelgrimoire/internal/source"
)

// described is a model with what the files beside it gave.
type described struct {
	row
	Identity, Source, Title, Version, Triggers string
	Adult, ServiceAdult                        *bool
	HasRecord, HasPreview                      bool
	Meta                                       string
}

func (f *fixture) described(t testing.TB, rel string) described {
	t.Helper()
	d := described{row: f.byRel(t, rel)}
	var identity, meta *string
	err := f.db.Read().QueryRow(`SELECT identity, source, title, version_name, triggers, adult, service_adult, has_record, has_preview,
		(SELECT meta FROM model_details WHERE model_id = models.id) FROM models WHERE id = ?`, d.ID).Scan(&identity, &d.Source, &d.Title,
		&d.Version, &d.Triggers, &d.Adult, &d.ServiceAdult, &d.HasRecord, &d.HasPreview, &meta)
	if err != nil {
		t.Fatal(err)
	}
	if identity != nil {
		d.Identity = *identity
	}
	if meta != nil {
		d.Meta = *meta
	}
	return d
}

// fixtureFile copies one of sidecar's fixtures beside a model.
func (f *fixture) fixtureFile(t testing.TB, name, rel string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "sidecar", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	f.file(t, rel, b)
}

// waitJob waits for the next job of kind to end.
func (f *fixture) waitJob(t testing.TB, kind string) jobs.Job {
	t.Helper()
	deadline := time.After(30 * time.Second)
	for {
		select {
		case e := <-f.sub.C():
			var j jobs.Job
			if e.Type == "job.done" && json.Unmarshal(e.Data, &j) == nil && j.Kind == kind {
				return j
			}
		case <-deadline:
			t.Fatalf("no %s job ended", kind)
		}
	}
}

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestOtherToolsFilesGiveWhatTheyHold(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/loras/moonlit_lake_v3.safetensors", loraBytes(1, 64))
	f.fixtureFile(t, "moonlit_lake_v3.metadata.json", "models/loras/moonlit_lake_v3.metadata.json")
	f.file(t, "models/loras/moonlit_lake_v3.webp", []byte("RIFF\x00\x00\x00\x00WEBPVP8 "))
	f.scan(t)
	m := f.described(t, "loras/moonlit_lake_v3.safetensors")
	if m.Title != "Moonlit Lake" || m.Version != "v3.0" || m.Triggers != "moonlit lake, night sky" || m.Note != "" ||
		m.Base != "SDXL" || !m.HasPreview || m.HasRecord || m.ServiceAdult == nil || *m.ServiceAdult {
		t.Fatalf("%+v", m)
	}
	// LoRA Manager names a Civitai file by a hash this file doesn't have:
	// no identity, whatever it says.
	f.waitJob(t, "hash")
	if m := f.described(t, "loras/moonlit_lake_v3.safetensors"); m.Identity != "" || m.Source != "" || len(m.SHA256) != 64 {
		t.Fatalf("identified by another file's hash: %+v", m)
	}
	if !strings.Contains(m.Meta, `"civitai":{"Model":5000,"Version":555}`) && !strings.Contains(m.Meta, `"tools":["lora-manager"]`) {
		t.Fatalf("meta %s", m.Meta)
	}

	// Each tool's file on its own.
	for _, tc := range []struct{ fixture, as, title, triggers, base, note string }{
		{"moonlit_lake_v3.json", "a.json", "", "moonlit lake, night sky", "SDXL", ""}, // its notes stay A1111's
		{"moonlit_lake_v3.cm-info.json", "b.cm-info.json", "Moonlit Lake", "moonlit lake, night sky", "SDXL", ""},
		{"dreamshaper_8.civitai.info", "c.civitai.info", "DreamShaper", "", "SD 1.5", ""},
	} {
		model := strings.SplitN(tc.as, ".", 2)[0] + ".safetensors"
		f.file(t, "models/tools/"+model, loraBytes(2, 64))
		f.fixtureFile(t, tc.fixture, "models/tools/"+tc.as)
		f.scan(t)
		m := f.described(t, "tools/"+model)
		if m.Title != tc.title || m.Triggers != tc.triggers || m.Base != tc.base || m.Note != tc.note || m.Identity != "" {
			t.Errorf("%s: %+v", tc.fixture, m)
		}
	}
}

func TestACivitaiInfoIdentifiesOnlyTheFileItsHashNames(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	data := loraBytes(3, 64)
	f.file(t, "models/loras/lake.safetensors", data)
	info := fmt.Sprintf(`{"id": 555, "modelId": 5000, "name": "v3.0", "baseModel": "SDXL 1.0", "trainedWords": ["lake"],
		"model": {"name": "Moonlit Lake", "type": "LORA", "nsfw": false},
		"files": [{"id": 900, "hashes": {"SHA256": "%s"}}, {"id": 901, "hashes": {"SHA256": "%s"}}]}`,
		strings.Repeat("ab", 32), strings.ToUpper(sum(data)))
	f.file(t, "models/loras/lake.civitai.info", []byte(info))
	f.file(t, "models/loras/other.safetensors", loraBytes(4, 64))
	f.file(t, "models/loras/other.civitai.info", []byte(strings.Replace(info, strings.ToUpper(sum(data)), strings.Repeat("cd", 32), 1)))
	// The person's jobs hold the disk before and after the scan, so the
	// background job that hashes can't run until the test has looked.
	hold := func() chan struct{} {
		release := make(chan struct{})
		if _, err := f.jobs.Add(t.Context(), jobs.Spec{Kind: "move", Lane: jobs.Disk, Title: "Holding the disk", ByPerson: true},
			func(context.Context, *jobs.Task) error { <-release; return nil }); err != nil {
			t.Fatal(err)
		}
		return release
	}
	before := hold()
	if _, err := f.l.Scan(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	after := hold()
	close(before)
	if j := f.waitJob(t, "scan"); j.State != jobs.Done {
		t.Fatalf("the scan: %+v", j)
	}
	// Neither has a hash yet: a background job finds them, then the identity.
	if m := f.described(t, "loras/lake.safetensors"); m.Identity != "" {
		t.Fatalf("identified before its hash was known: %+v", m)
	}
	close(after)
	if j := f.waitJob(t, "hash"); j.State != jobs.Done || j.ByPerson {
		t.Fatalf("the hashing job: %+v", j)
	}
	m := f.described(t, "loras/lake.safetensors")
	if m.Identity != source.CivitaiIdentity(555, 901) || m.Source != "civitai" || m.SHA256 != sum(data) {
		t.Fatalf("lake: %+v", m)
	}
	if o := f.described(t, "loras/other.safetensors"); o.Identity != "" || o.Source != "" {
		t.Fatalf("a .civitai.info whose hash doesn't match set %+v", o)
	}
	// With the hash known, a scan identifies at once: nothing to hash.
	f.exec(t, `UPDATE models SET identity = NULL, source = '', besides = ''`)
	ev := f.scan(t)
	if m := f.described(t, "loras/lake.safetensors"); m.Identity != source.CivitaiIdentity(555, 901) {
		t.Fatalf("again: %+v (events %v)", m, ev)
	}
}

// hashJobsAdded counts the jobs that hash to identify among the events' new
// jobs.
func hashJobsAdded(ev []events.Event) int {
	n := 0
	for _, e := range ev {
		var j jobs.Job
		if e.Type == "job.added" && json.Unmarshal(e.Data, &j) == nil && j.Kind == "hash" {
			n++
		}
	}
	return n
}

// queueHold queues a job of the person's that holds the disk, once its turn
// comes, until release is closed or the test ends.
func (f *fixture) queueHold(t testing.TB) (release chan struct{}) {
	t.Helper()
	release = make(chan struct{})
	if _, err := f.jobs.Add(t.Context(), jobs.Spec{Kind: "move", Lane: jobs.Disk, Title: "Holding the disk", ByPerson: true},
		func(ctx context.Context, _ *jobs.Task) error {
			select {
			case <-release:
			case <-ctx.Done(): // the test failed while it held
			}
			return nil
		}); err != nil {
		t.Fatal(err)
	}
	return release
}

// scanBetween is a scan of the person's between two of their jobs: it runs
// once release is closed, and the job after it holds the disk until next is,
// so the background job that hashes waits until the test lets it run. It
// answers the events up to the scan's end.
func (f *fixture) scanBetween(t testing.TB, release chan struct{}) (got []events.Event, next chan struct{}) {
	t.Helper()
	j, err := f.l.Scan(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	next = f.queueHold(t)
	close(release)
	deadline := time.After(30 * time.Second)
	for {
		select {
		case e := <-f.sub.C():
			got = append(got, e)
			var done jobs.Job
			if e.Type == "job.done" && json.Unmarshal(e.Data, &done) == nil && done.ID == j.ID {
				return got, next
			}
		case <-deadline:
			t.Fatal("the scan didn't end")
		}
	}
}

// The hashing another tool's file asks for is owed until it is done: a job
// stopped before it got to a model, or lost as the app closed, is queued
// again by the next scan, and by none while a job still holds the model. A
// model hashed isn't hashed again, whether its hash matched or not, and one
// whose files name no hash never is.
func TestHashingAnotherToolsFileAsksForIsQueuedAgain(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	data := loraBytes(3, 64)
	info := fmt.Sprintf(`{"id": 555, "modelId": 5000, "name": "v3.0", "model": {"name": "Moonlit Lake", "type": "LORA"},
		"files": [{"id": 901, "hashes": {"SHA256": "%s"}}]}`, strings.ToUpper(sum(data)))
	f.file(t, "models/loras/lake.safetensors", data)
	f.file(t, "models/loras/lake.civitai.info", []byte(info))
	f.file(t, "models/loras/other.safetensors", loraBytes(4, 64))
	f.file(t, "models/loras/other.civitai.info", []byte(strings.Replace(info, strings.ToUpper(sum(data)), strings.Repeat("cd", 32), 1)))
	// A page another tool looked for and didn't find: no file, no hash.
	f.file(t, "models/loras/own.safetensors", loraBytes(5, 64))
	f.file(t, "models/loras/own.civitai.info", []byte(`{"id": "", "modelId": "", "files": []}`))

	ev, held := f.scanBetween(t, f.queueHold(t))
	if n := hashJobsAdded(ev); n != 1 {
		t.Fatalf("the first scan queued %d hashing jobs", n)
	}
	var hash jobs.Job
	for _, e := range ev {
		var j jobs.Job
		if e.Type == "job.added" && json.Unmarshal(e.Data, &j) == nil && j.Kind == "hash" {
			hash = j
		}
	}

	// A scan while that job waits queues no other.
	ev, held = f.scanBetween(t, held)
	if n := hashJobsAdded(ev); n != 0 {
		t.Fatalf("a scan queued %d hashing jobs beside the one waiting", n)
	}

	// The job is stopped before it runs: the next scan queues it again.
	if _, err := f.jobs.Stop(t.Context(), hash.ID); err != nil {
		t.Fatal(err)
	}
	if j := f.waitJob(t, "hash"); j.State != jobs.Cancelled {
		t.Fatalf("the hashing job stopped: %+v", j)
	}
	ev, held = f.scanBetween(t, held)
	if n := hashJobsAdded(ev); n != 1 {
		t.Fatalf("the scan after a stopped hashing job queued %d", n)
	}

	// The app closes before that one runs: what a job held goes with it.
	w, err := f.jobs.List(t.Context(), 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range w.Items {
		if j.Kind == "hash" && j.State == jobs.Queued {
			if _, err := f.jobs.Stop(t.Context(), j.ID); err != nil {
				t.Fatal(err)
			}
			f.waitJob(t, "hash")
		}
	}
	f.l = New(f.db, events.New("again"), slog.New(slog.DiscardHandler), Options{Jobs: f.jobs, Cache: f.cache})
	ev, held = f.scanBetween(t, held)
	if n := hashJobsAdded(ev); n != 1 {
		t.Fatalf("the first scan of the next start queued %d hashing jobs", n)
	}
	close(held)
	if j := f.waitJob(t, "hash"); j.State != jobs.Done {
		t.Fatalf("the hashing job: %+v", j)
	}
	if m := f.described(t, "loras/lake.safetensors"); m.Identity != source.CivitaiIdentity(555, 901) || m.SHA256 != sum(data) {
		t.Fatalf("lake: %+v", m)
	}
	if o := f.described(t, "loras/other.safetensors"); o.Identity != "" || len(o.SHA256) != 64 {
		t.Fatalf("a .civitai.info whose hash doesn't match: %+v", o)
	}
	if o := f.described(t, "loras/own.safetensors"); o.Identity != "" || o.SHA256 != "" {
		t.Fatalf("a model no file names a hash for was hashed: %+v", o)
	}

	// Nothing is owed now: neither the hash that matched no claim nor the
	// model nothing claims is asked for a third time.
	for range 2 {
		if n := hashJobsAdded(f.scan(t)); n != 0 {
			t.Fatalf("a scan with nothing left to hash queued %d hashing jobs", n)
		}
	}
}

// A model a waiting job holds is that job's, whatever a scan reads of it
// meanwhile: a file beside it written again queues no second job, and the
// job hashes the model once. A model nothing was owed is queued once a file
// beside it names a hash.
func TestAModelAHashingJobHoldsIsNotQueuedAgain(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	lake, own := loraBytes(3, 64), loraBytes(5, 64)
	info := func(data []byte) string {
		return fmt.Sprintf(`{"id": 555, "modelId": 5000, "name": "v3.0", "model": {"name": "Moonlit Lake", "type": "LORA"},
			"files": [{"id": 901, "hashes": {"SHA256": "%s"}}]}`, strings.ToUpper(sum(data)))
	}
	f.file(t, "models/loras/lake.safetensors", lake)
	f.file(t, "models/loras/lake.civitai.info", []byte(info(lake)))
	f.file(t, "models/loras/own.safetensors", own)
	f.file(t, "models/loras/own.civitai.info", []byte(`{"id": "", "modelId": "", "files": []}`))
	ev, held := f.scanBetween(t, f.queueHold(t))
	if n := hashJobsAdded(ev); n != 1 {
		t.Fatalf("the first scan queued %d hashing jobs", n)
	}
	// Another tool writes its file again: the same hash, a few bytes more.
	f.file(t, "models/loras/lake.civitai.info", []byte(info(lake)+"\n \n"))
	ev, held = f.scanBetween(t, held)
	if n := hashJobsAdded(ev); n != 0 {
		t.Fatalf("a scan queued %d hashing jobs for a model the waiting one holds", n)
	}
	close(held)
	if j := f.waitJob(t, "hash"); j.State != jobs.Done {
		t.Fatalf("the hashing job: %+v", j)
	}
	if m := f.described(t, "loras/lake.safetensors"); m.Identity != source.CivitaiIdentity(555, 901) || m.SHA256 != sum(lake) {
		t.Fatalf("lake: %+v", m)
	}

	// Nothing was owed the other, and now its file names its hash.
	f.file(t, "models/loras/own.civitai.info", []byte(info(own)))
	if n := hashJobsAdded(f.scan(t)); n != 1 {
		t.Fatalf("a scan that read a hash named for a model queued %d hashing jobs", n)
	}
	if j := f.waitJob(t, "hash"); j.State != jobs.Done {
		t.Fatalf("the hashing job: %+v", j)
	}
	if m := f.described(t, "loras/own.safetensors"); m.Identity != source.CivitaiIdentity(555, 901) || m.SHA256 != sum(own) {
		t.Fatalf("own: %+v", m)
	}
}

// The job that holds a model goes by the files beside it as the last scan
// read them, not as they were when it was queued: a file written there
// since, or one put in another's place, has the model hashed by that job.
func TestAHeldModelIsHashedByTheFilesBesideItNow(t *testing.T) {
	data := loraBytes(3, 64)
	named := func(format string) []byte {
		return fmt.Appendf(nil, format, fmt.Sprintf(`{"id": 555, "modelId": 5000, "name": "v3.0", "model": {"name": "Moonlit Lake", "type": "LORA"},
			"files": [{"id": 901, "hashes": {"SHA256": "%s"}}]}`, strings.ToUpper(sum(data))))
	}
	for _, tc := range []struct {
		name   string
		info   []byte // the .civitai.info the job is queued for
		starts bool   // queued by the next start's scan, by the file's name alone
		gone   bool   // the .civitai.info goes as LoRA Manager's file comes
	}{
		{"a file naming its hash is written beside it", []byte(`{"id": "", "modelId": "", "files": []}`), true, false},
		{"the file that named its hash is replaced by another tool's", named("%s"), false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.add(t, "models")
			f.file(t, "models/loras/lake.safetensors", data)
			info := f.file(t, "models/loras/lake.civitai.info", tc.info)
			if tc.starts {
				if n := hashJobsAdded(f.scan(t)); n != 0 {
					t.Fatalf("the scan that read a file naming no hash queued %d hashing jobs", n)
				}
				f.l = New(f.db, events.New("again"), slog.New(slog.DiscardHandler), Options{Jobs: f.jobs, Cache: f.cache})
			}
			ev, held := f.scanBetween(t, f.queueHold(t))
			if n := hashJobsAdded(ev); n != 1 {
				t.Fatalf("the scan queued %d hashing jobs", n)
			}
			// LoRA Manager writes its file beside the model, naming its hash.
			if tc.gone {
				if err := os.Remove(info); err != nil {
					t.Fatal(err)
				}
			}
			f.file(t, "models/loras/lake.metadata.json", named(`{"file_name": "lake", "from_civitai": true, "civitai": %s}`))
			ev, held = f.scanBetween(t, held)
			if n := hashJobsAdded(ev); n != 0 {
				t.Fatalf("a scan queued %d hashing jobs for a model the waiting one holds", n)
			}
			close(held)
			if j := f.waitJob(t, "hash"); j.State != jobs.Done {
				t.Fatalf("the hashing job: %+v", j)
			}
			if m := f.described(t, "loras/lake.safetensors"); m.Identity != source.CivitaiIdentity(555, 901) || m.SHA256 != sum(data) {
				t.Fatalf("the job that held the model left it unhashed: %+v", m)
			}
		})
	}
}

// A hashing job the person stops while a scan runs is queued again in this
// run of the app: by that scan when the job has ended before the scan asks
// the runner of it, else by the next.
func TestAHashingJobStoppedDuringAScanIsQueuedAgain(t *testing.T) {
	for _, tc := range []struct {
		name  string
		asked bool // the scan has asked the runner of the job when it is stopped
	}{
		{"before the scan asks of it", false},
		{"once the scan has asked of it", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.add(t, "models")
			data := loraBytes(3, 64)
			f.file(t, "models/loras/lake.safetensors", data)
			f.file(t, "models/loras/lake.civitai.info", fmt.Appendf(nil, `{"id": 555, "modelId": 5000, "name": "v3.0",
				"model": {"name": "Moonlit Lake", "type": "LORA"}, "files": [{"id": 901, "hashes": {"SHA256": "%s"}}]}`, strings.ToUpper(sum(data))))
			ev, held := f.scanBetween(t, f.queueHold(t))
			var hash jobs.Job
			for _, e := range ev {
				var j jobs.Job
				if e.Type == "job.added" && json.Unmarshal(e.Data, &j) == nil && j.Kind == "hash" {
					hash = j
				}
			}
			if hash.ID == 0 {
				t.Fatal("the first scan queued no hashing job")
			}
			// stop stops the waiting job, as the person does in Activity, and
			// waits until the runner has ended it.
			var once sync.Once
			stop := func() {
				once.Do(func() {
					if _, err := f.jobs.Stop(t.Context(), hash.ID); err != nil {
						t.Error(err)
					}
					for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
						if j, err := f.jobs.Get(t.Context(), hash.ID); err != nil || j.State == jobs.Cancelled || time.Now().After(deadline) {
							return
						}
					}
				})
			}
			if tc.asked {
				f.l.step = func(s string) {
					if s == stepScanWriting {
						stop()
					}
				}
			} else {
				// Between the walk and what the scan makes of it.
				f.l.opts.Records = func() string { stop(); return "" }
			}
			ev, held = f.scanBetween(t, held)
			n := hashJobsAdded(ev)
			if j, err := f.jobs.Get(t.Context(), hash.ID); err != nil || j.State != jobs.Cancelled {
				t.Fatalf("the hashing job wasn't stopped during the scan: %+v, %v", j, err)
			}
			if tc.asked {
				if n != 0 {
					t.Fatalf("the scan that had asked of the job queued %d hashing jobs", n)
				}
				ev, held = f.scanBetween(t, held)
				n = hashJobsAdded(ev)
			}
			if n != 1 {
				t.Fatalf("the hashing stopped during a scan was queued again %d times", n)
			}
			close(held)
			for {
				if j := f.waitJob(t, "hash"); j.State == jobs.Done {
					break
				}
			}
			if m := f.described(t, "loras/lake.safetensors"); m.Identity != source.CivitaiIdentity(555, 901) {
				t.Fatalf("lake: %+v", m)
			}
		})
	}
}

// A job done with a model leaves it to a later job that holds it by then,
// which still owes its hash.
func TestAHashingJobDoneWithAModelLeavesItToALaterJobs(t *testing.T) {
	h := hashJobs{by: map[string]int64{"model": 2}}
	h.done("model", 1)
	if id, ok := h.by["model"]; !ok || id != 2 {
		t.Fatalf("an earlier job took the model from the later one that holds it: %d, %v", id, ok)
	}
	h.done("model", 2)
	if id, ok := h.by["model"]; !ok || id != 0 {
		t.Fatalf("the job that holds the model is done with it, and it is still held: %d, %v", id, ok)
	}
}

// A sharded set has no single hash, so no file beside it has it hashed: not
// the scan that first reads it, nor one after, nor the next start's.
func TestASetIsNeverHashedToIdentifyIt(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	one := loraBytes(3, 64)
	f.file(t, "models/ckpt/set-00001-of-00002.safetensors", one)
	f.file(t, "models/ckpt/set-00002-of-00002.safetensors", loraBytes(4, 64))
	f.file(t, "models/ckpt/set-00001-of-00002.civitai.info", fmt.Appendf(nil, `{"id": 555, "modelId": 5000, "name": "v3.0",
		"model": {"name": "Set", "type": "Checkpoint"}, "files": [{"id": 901, "hashes": {"SHA256": "%s"}}]}`, strings.ToUpper(sum(one))))
	for start := range 2 {
		if start > 0 {
			f.l = New(f.db, events.New("again"), slog.New(slog.DiscardHandler), Options{Jobs: f.jobs, Cache: f.cache})
		}
		for scan := range 2 {
			if n := hashJobsAdded(f.scan(t)); n != 0 {
				t.Fatalf("start %d, scan %d queued %d hashing jobs for a set", start, scan, n)
			}
		}
	}
	if m := f.described(t, "ckpt/set-00001-of-00002.safetensors"); m.Shards != 2 || m.Identity != "" || m.SHA256 != "" {
		t.Fatalf("the set: %+v", m)
	}
}

func TestOurRecordRebuildsTheModel(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	data := loraBytes(5, 64)
	p := f.file(t, "models/loras/moon.safetensors", data)
	note := "mine"
	yes := true
	strength := 0.8
	rec := sidecar.Record{Filename: "moon.safetensors", DownloadedAt: "2026-10-28T14:03:11+0100",
		Source: sidecar.Source{Provider: "civitai", URL: "https://civitai.com/api/download/models/555", Page: "https://civitai.com/models/5000",
			ModelID: 5000, VersionID: 555, FileID: 901, ModelName: "Moonlit Lake", VersionName: "v3.0", About: "Calm water at night."},
		Integrity: sidecar.Integrity{SHA256: strings.ToUpper(sum(data)), Size: int64(len(data))},
		Note:      note, NSFWMark: &yes,
		Classification: sidecar.Classification{Category: "lora", Confidence: "header", ServiceCalledIt: "lora"},
		Previews:       []sidecar.Preview{{URL: "https://image.civitai.com/x/lake.jpeg", Type: "image"}},
		Usage:          sidecar.Usage{BaseModel: "Pony", TriggerWords: []string{"moonlit lake"}, NSFW: true, SuggestedStrength: &strength}}
	if _, err := sidecar.WriteRecord(p+".json", rec); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	m := f.described(t, "loras/moon.safetensors")
	if m.Identity != source.CivitaiIdentity(555, 901) || m.Source != "civitai" || m.Title != "Moonlit Lake" || m.Version != "v3.0" ||
		m.Triggers != "moonlit lake" || m.Note != "mine" || m.Adult == nil || !*m.Adult || m.ServiceAdult == nil || !*m.ServiceAdult ||
		!m.HasRecord || m.SHA256 != sum(data) || m.Base != "Pony" || m.Kind != "lora" ||
		!strings.Contains(m.Meta, `"versionId":555`) || !strings.Contains(m.Meta, `"strength":0.8`) || !strings.Contains(m.Meta, "lake.jpeg") {
		t.Fatalf("%+v", m) // the service's base wins over the header's SDXL
	}
	if m.Search != "moon safetensors moonlit lake moonlit lake mine" {
		t.Fatalf("search %q", m.Search)
	}

	// A record for a file of another size keeps no hash: it isn't this file's.
	rec.Integrity.Size++
	sidecar.WriteRecord(p+".json", rec)
	f.exec(t, `UPDATE models SET sha256 = NULL`)
	f.scan(t)
	if m := f.described(t, "loras/moon.safetensors"); m.SHA256 != "" || m.Identity == "" {
		t.Fatalf("another size: %+v", m)
	}

	// The person chose the kind: the record says so, and it stays theirs.
	rec.Classification = sidecar.Classification{Category: "embedding", Confidence: "person", ServiceCalledIt: "lora"}
	sidecar.WriteRecord(p+".json", rec)
	f.scan(t)
	if m := f.described(t, "loras/moon.safetensors"); m.Kind != "embedding" || m.From != "person" {
		t.Fatalf("the person's kind: %+v", m)
	}
}

func TestFilesBesideAnUnchangedModelAreReadWhenTheyChange(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/loras/moonlit_lake_v3.safetensors", loraBytes(6, 64))
	f.scan(t)
	if m := f.described(t, "loras/moonlit_lake_v3.safetensors"); m.Title != "" || m.HasPreview {
		t.Fatalf("%+v", m)
	}
	f.fixtureFile(t, "moonlit_lake_v3.cm-info.json", "models/loras/moonlit_lake_v3.cm-info.json")
	f.file(t, "models/loras/moonlit_lake_v3.preview.png", []byte("\x89PNG\r\n\x1a\n"))
	f.scan(t)
	if m := f.described(t, "loras/moonlit_lake_v3.safetensors"); m.Title != "Moonlit Lake" || !m.HasPreview {
		t.Fatalf("read again: %+v", m)
	}
	// Bad JSON says nothing, and what the other files said stays.
	f.file(t, "models/loras/moonlit_lake_v3.json", []byte(`{"activation text": `))
	f.scan(t)
	if m := f.described(t, "loras/moonlit_lake_v3.safetensors"); m.Title != "Moonlit Lake" || m.Triggers != "moonlit lake, night sky" {
		t.Fatalf("after a broken file: %+v", m)
	}
	// Taken away, the picture's mark goes; the model's own words stay.
	os.Remove(filepath.Join(f.dir, "models", "loras", "moonlit_lake_v3.preview.png"))
	os.Remove(filepath.Join(f.dir, "models", "loras", "moonlit_lake_v3.cm-info.json"))
	f.scan(t)
	if m := f.described(t, "loras/moonlit_lake_v3.safetensors"); m.HasPreview || m.Title != "Moonlit Lake" {
		t.Fatalf("after they went: %+v", m)
	}
}

func TestAJSONOfARecordsNameThatIsntOursIsReadAsA1111s(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(7, 64))
	f.file(t, "models/loras/moon.safetensors.json", []byte(`{"activation text": "moon", "sd version": "SD1", "notes": "theirs"}`))
	f.scan(t)
	// Other tools' base comes before the header's (docs/spec.md, § 6 "Classification").
	if m := f.described(t, "loras/moon.safetensors"); m.HasRecord || m.Triggers != "moon" || m.Note != "" || m.Base != "SD 1.5" {
		t.Fatalf("%+v", m)
	}
}

// A scan writes the note and the adult mark only as a record of ours says
// them (#132, answer 5): another tool's note, on a model the person
// gave one with records off, leaves theirs as it is.
func TestAScanLeavesThePersonsNoteToThem(t *testing.T) {
	f := newFixture(t)
	f.l.opts.WriteRecords = func() bool { return false }
	f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(7, 64))
	f.scan(t)
	id := f.byRel(t, "loras/moon.safetensors").ID
	f.changeModel(t, id, `{"note": "mine", "adult": true}`)
	f.file(t, "models/loras/moon.json", []byte(`{"activation text": "moon", "notes": "theirs"}`))
	f.file(t, "models/loras/moon.safetensors", loraBytes(8, 66)) // changed too
	f.scan(t)
	if m := f.described(t, "loras/moon.safetensors"); m.Note != "mine" || m.Adult == nil || !*m.Adult || m.Triggers != "moon" {
		t.Fatalf("%+v", m)
	}
	// Our record's word is the person's, and it comes in.
	if _, err := sidecar.SetPersonal(filepath.Join(f.dir, "models", "loras", "moon.safetensors.json"), "moon.safetensors", "from the record", nil); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	if m := f.described(t, "loras/moon.safetensors"); m.Note != "from the record" || m.Adult == nil || !*m.Adult {
		t.Fatalf("with a record: %+v", m)
	}
}

func TestRecordsInTheRecordsFolderAreRead(t *testing.T) {
	f := newFixture(t)
	mirror := t.TempDir()
	f.l.opts.Records = func() string { return mirror }
	f.add(t, "models")
	p := f.file(t, "models/loras/SDXL/moon.safetensors", loraBytes(8, 64))
	rec := sidecar.Record{Filename: "moon.safetensors", Source: sidecar.Source{Provider: "direct", URL: "https://example.com/moon.safetensors"}}
	at, _ := sidecar.MirrorPath(mirror, []sidecar.Root{{Label: "models", Path: filepath.Dir(filepath.Dir(filepath.Dir(p))), Main: true}}, p)
	if _, err := sidecar.WriteRecord(at, rec); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	if m := f.described(t, "loras/SDXL/moon.safetensors"); !m.HasRecord || m.Identity != `{"url":"https://example.com/moon.safetensors"}` {
		t.Fatalf("%+v (record at %s)", m, at)
	}
}
