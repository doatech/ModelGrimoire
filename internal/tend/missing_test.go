package tend

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/queue"
	"github.com/doatech/modelgrimoire/internal/settings"
	"github.com/doatech/modelgrimoire/internal/sidecar"
	"github.com/doatech/modelgrimoire/internal/source"
)

// The Missing list holds a model whose file moved where a scan can't follow
// (found: relink), one its source can fetch again (download) and one with
// neither (forget); each fix through a plan does what the plan says.
func TestMissingModelsAreRelinkedDownloadedAgainOrForgotten(t *testing.T) {
	f := newFixture(t)
	f.withServices(t)
	f.root(t, "models")
	moon := f.file(t, "models/loras/moon.safetensors", weights("F16", 1, 64<<10))
	f.file(t, "models/loras/lake.safetensors", weights("F16", 2, 64))
	f.repo(t, "models/loras/lake.safetensors", "https://huggingface.co/moonlit/lake-lora/resolve/main/moonlit_lake.safetensors")
	gone := f.file(t, "models/loras/gone.safetensors", weights("F16", 3, 64))
	f.scan(t)
	// moon is copied away under another name, its file gone; lake and gone
	// just go.
	b, _ := os.ReadFile(moon)
	f.file(t, "models/other/moonlight.safetensors", string(b))
	for _, p := range []string{moon, filepath.Join(f.dir, "models", "loras", "lake.safetensors"), gone} {
		os.Remove(p)
	}
	f.scan(t)

	items := f.list(t, Missing, "")
	var got []string
	for _, it := range items {
		got = append(got, it.Reason+" "+it.Name+" "+strings.Join(it.Fixes, ","))
	}
	want := []string{"lost gone.safetensors forget,keep", "source lake.safetensors download,forget,keep", "found moon.safetensors relink,forget,keep"}
	if !slices.Equal(got, want) {
		t.Fatalf("Missing lists\n%q\nwant\n%q", got, want)
	}
	if c := f.count(t, Missing); c.Count != 3 || len(c.Reasons) != 3 {
		t.Fatalf("count %+v", c)
	}
	plan, err := f.t.Plan(t.Context(), []Pick{{Kind: Missing, ID: items[2].ID, Fix: "relink"}, {Kind: Missing, ID: items[1].ID, Fix: "download"},
		{Kind: Missing, ID: items[0].ID, Fix: "forget"}})
	if err != nil || len(plan.Steps) != 3 {
		t.Fatalf("plan %+v %v", plan, err)
	}
	var titles []string
	for _, s := range plan.Steps {
		titles = append(titles, s.Title)
	}
	if !slices.Equal(titles, []string{"Relink moon.safetensors to moonlight.safetensors in other", "Download lake.safetensors again", "Forget gone.safetensors"}) ||
		!strings.Contains(plan.Text, "Becomes the missing model: moonlight.safetensors in other (model, ") ||
		!strings.Contains(plan.Text, "May be written: moonlight.safetensors.json in other (record, ") {
		t.Fatalf("steps %q\n%s", titles, plan.Text)
	}
	if job, text := f.apply(t, plan.Confirm); job.State != jobs.Done || text != "Applied the plan: 3 steps." {
		t.Fatalf("job %s %+v, activity %q", job.State, job.Error, text)
	}
	if id := f.modelID(t, "moonlight.safetensors"); id != items[2].ID {
		t.Fatalf("moonlight is model %d, not the missing one's %d", id, items[2].ID)
	}
	q, err := f.q.ListQueue(t.Context(), false, "", 0, 10)
	if err != nil || q.Total != 1 || q.Items[0].File != "lake.safetensors" || q.Items[0].Dest == nil || q.Items[0].Dest.Path != "loras" {
		t.Fatalf("the queue %+v %v", q, err)
	}
	if left := f.list(t, Missing, ""); len(left) != 1 || left[0].Name != "lake.safetensors" {
		t.Fatalf("still missing %+v", left)
	}
}

// Run works Missing's reasons out as the models change: a file that may be
// a missing model's, come into the library, makes it found.
func TestMissingsReasonsFollowTheModels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t)
		f.root(t, "models")
		moon := f.file(t, "models/loras/moon.safetensors", weights("F16", 1, 64<<10))
		f.scan(t)
		b, _ := os.ReadFile(moon)
		// Moved out of the library, not deleted: a deleted file's key (its inode
		// on Linux) is given to the next file made, and with the same bytes the
		// scan would rightly follow moonlight as moon moved.
		if err := os.Rename(moon, filepath.Join(t.TempDir(), "moon.safetensors")); err != nil {
			t.Fatal(err)
		}
		f.scan(t)
		ctx, cancel := context.WithCancel(t.Context())
		ran := make(chan struct{})
		go func() {
			f.t.Run(ctx)
			close(ran)
		}()
		t.Cleanup(func() {
			cancel()
			<-ran
		})
		reason := func() string {
			t.Helper()
			w, err := f.t.List(t.Context(), Missing, "", 0, 10)
			if err != nil || len(w.Items) != 1 {
				t.Fatalf("Missing %+v %v", w, err)
			}
			return w.Items[0].Reason
		}
		for deadline := time.Now().Add(time.Minute); reason() != ReasonLost || f.t.mayBeKept() == nil; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("Missing's reasons weren't worked out at start")
			}
		}
		// The bubble's clock stands still while the scans work: a file comes
		// in after the model was last seen, as a moment later it would.
		time.Sleep(time.Millisecond)
		f.file(t, "models/other/moonlight.safetensors", string(b))
		f.scan(t)
		// The window works out those it shows; the count follows once Run has.
		if reason() != ReasonFound {
			t.Fatalf("still %s after its file came into the library", reason())
		}
		for deadline := time.Now().Add(time.Minute); ; time.Sleep(20 * time.Millisecond) {
			if c := f.count(t, Missing); len(c.Reasons) == 1 && c.Reasons[0].Reason == ReasonFound {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("count %+v", f.count(t, Missing))
			}
		}
	})
}

// mayBeKept is what Run last worked out of Missing's reasons.
func (t *Tend) mayBeKept() map[int64]bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.mayBe
}

// Download again takes only the file the model's identity names: a source
// whose one file has another identity (a version's file replaced) isn't the
// model again, and nothing is queued (#244; a restore answers the same).
func TestDownloadAgainLeavesASourcesOnlyFileOfAnotherIdentity(t *testing.T) {
	f := newFixture(t)
	f.withServices(t)
	f.root(t, "models")
	p := f.file(t, "models/checkpoints/dream.safetensors", weights("F16", 1, 64))
	f.civitai(t, "models/checkpoints/dream.safetensors", 4384, 128713, 1, "8", "SD 1.5")
	f.scan(t)
	os.Remove(p)
	f.scan(t)
	items := f.list(t, Missing, "")
	if len(items) != 1 || !slices.Contains(items[0].Fixes, "download") {
		t.Fatalf("Missing lists %+v", items)
	}
	why, err := f.t.downloadAgain(t.Context(), items[0].ID)
	if err != nil || why != "its source no longer has that file" {
		t.Fatalf("download again answered %q, %v", why, err)
	}
	if q, err := f.q.ListQueue(t.Context(), false, "", 0, 10); err != nil || q.Total != 0 {
		t.Fatalf("the queue %+v %v", q, err)
	}
}

// A service's refusal may hold a name from outside, of any length: Download
// again's result, and the plan's Activity entry that says it, keep one line
// of it, cut short (docs/security.md, "Outside content").
func TestARefusalALinkGetsIsCutShortInAPlan(t *testing.T) {
	f := newFixture(t)
	long := strings.Repeat("Moonlit\nLake ", 1<<16)
	civ := &sites{site: func() string { return "civitai.com" }, byHash: map[string]int64{}, versions: map[int64]map[string]string{},
		resolving: func(context.Context, int64) error { return apperr.New(source.CodeGone, long+" has gone.") }}
	f.q = queue.New(f.db, f.hub, queue.Options{Settings: settings.Defaults, Resolver: queue.Services(source.New(civ), httpx.NewTransfer(httpx.Options{})), Library: f.lib})
	f.t.opts.Queue = f.q
	f.root(t, "models")
	p := f.file(t, "models/checkpoints/dream.safetensors", weights("F16", 1, 64))
	f.civitai(t, "models/checkpoints/dream.safetensors", 4384, 128713, 1, "8", "SD 1.5")
	f.scan(t)
	os.Remove(p)
	f.scan(t)
	items := f.list(t, Missing, "")
	if len(items) != 1 || !slices.Contains(items[0].Fixes, "download") {
		t.Fatalf("Missing lists %+v", items)
	}
	why, err := f.t.downloadAgain(t.Context(), items[0].ID)
	if err != nil || !strings.HasPrefix(why, "its source couldn't be looked up: moonlit Lake Moonlit") || !strings.HasSuffix(why, "…") ||
		len([]rune(why)) > apperr.MaxSaid+50 {
		t.Fatalf("download again answered %q (%d bytes), %v", why[:min(len(why), 400)], len(why), err)
	}
	plan, err := f.t.Plan(t.Context(), []Pick{{Kind: Missing, ID: items[0].ID, Fix: "download"}})
	if err != nil {
		t.Fatal(err)
	}
	_, text := f.apply(t, plan.Confirm)
	if !strings.HasPrefix(text, "None of the plan's steps were done. 1 step was skipped: dream.safetensors (its source couldn't be looked up: moonlit Lake") ||
		strings.Contains(text, "\n") || len([]rune(text)) > apperr.MaxSaid+200 {
		t.Fatalf("the plan's entry %q (%d bytes)", text[:min(len(text), 400)], len(text))
	}
}

// A ModelScope file no longer in its repository is gone (#343): the update
// check, which asks only Civitai and Hugging Face, leaves the model as it is,
// and Download again says the file isn't there and queues nothing.
func TestAModelScopeFileGoneIsNeitherCheckedNorDownloadedAgain(t *testing.T) {
	f := newFixture(t)
	ts, _ := f.withServices(t)
	ts.Add("qwen_tiny.safetensors", 3<<20) // the repository's file its answers name
	f.root(t, "models")
	p := f.file(t, "models/loras/nope.safetensors", weights("F16", 1, 64))
	if _, err := sidecar.WriteRecord(p+".json", sidecar.Record{Filename: "nope.safetensors",
		Source: sidecar.Source{Provider: "modelscope", URL: "https://modelscope.cn/models/Qwen/Tiny-Image/resolve/master/nope.safetensors"}}); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	if text := f.checkAll(t); text != "No model could be checked, as none comes from Civitai or Hugging Face." {
		t.Fatalf("activity %q", text)
	}
	if got := f.found(t); got["nope.safetensors"] != "" {
		t.Fatalf("the check found %q", got["nope.safetensors"])
	}
	os.Remove(p)
	f.scan(t)
	items := f.list(t, Missing, "")
	if len(items) != 1 || !slices.Contains(items[0].Fixes, "download") {
		t.Fatalf("Missing lists %+v", items)
	}
	why, err := f.t.downloadAgain(t.Context(), items[0].ID)
	if err != nil || why != "its source couldn't be looked up: there's no nope.safetensors in Qwen/Tiny-Image at revision master" {
		t.Fatalf("download again answered %q, %v", why, err)
	}
	if q, err := f.q.ListQueue(t.Context(), false, "", 0, 10); err != nil || q.Total != 0 {
		t.Fatalf("the queue %+v %v", q, err)
	}
}

// Download again looks a model's direct link up as one the person didn't
// type: one that leads into their own network is asked nothing and queued
// nowhere, and the plan's result says to paste it in the add box if it's theirs.
func TestDownloadAgainReachesNoLocalAddress(t *testing.T) {
	f := newFixture(t)
	ts, lake := f.withServices(t)
	f.root(t, "models")
	p := f.file(t, "models/loras/lake.safetensors", weights("F16", 2, 64))
	if _, err := sidecar.WriteRecord(p+".json", sidecar.Record{Filename: "lake.safetensors",
		Source: sidecar.Source{Provider: "direct", URL: ts.URL(lake.Name)}}); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	os.Remove(p)
	f.scan(t)
	items := f.list(t, Missing, "")
	if len(items) != 1 || !slices.Contains(items[0].Fixes, "download") {
		t.Fatalf("Missing lists %+v", items)
	}
	plan, err := f.t.Plan(t.Context(), []Pick{{Kind: Missing, ID: items[0].ID, Fix: "download"}})
	if err != nil {
		t.Fatal(err)
	}
	job, text := f.apply(t, plan.Confirm)
	if job.State != jobs.Done || !strings.Contains(text, "only a link you paste yourself can use http or lead to your own network. Paste it in the add box") {
		t.Fatalf("job %s %+v, activity %q", job.State, job.Error, text)
	}
	if q, err := f.q.ListQueue(t.Context(), false, "", 0, 10); err != nil || q.Total != 0 {
		t.Fatalf("the queue %+v %v", q, err)
	}
	if n := lake.Stats().Requests; n != 0 {
		t.Fatalf("the server was sent %d requests", n)
	}
}

// An offloaded model isn't a problem: Missing doesn't list it, and Bring
// back queues its file from its source, as Download again does.
func TestAnOffloadedModelIsBroughtBackNotListed(t *testing.T) {
	f := newFixture(t)
	f.withServices(t)
	f.root(t, "models")
	lake := f.file(t, "models/loras/lake.safetensors", weights("F16", 2, 64))
	f.repo(t, "models/loras/lake.safetensors", "https://huggingface.co/moonlit/lake-lora/resolve/main/moonlit_lake.safetensors")
	f.scan(t)
	os.Remove(lake)
	f.scan(t)
	id := f.modelID(t, "lake.safetensors")
	f.exec(t, `UPDATE models SET offloaded_ms = 1 WHERE id = ?`, id)
	if items := f.list(t, Missing, ""); len(items) != 0 {
		t.Fatalf("Missing lists %+v", items)
	}
	if c := f.count(t, Missing); c.Count != 0 {
		t.Fatalf("Missing counts %+v", c)
	}
	j, err := f.t.BringBack(t.Context(), []int64{id, id + 100})
	if err != nil {
		t.Fatal(err)
	}
	if done, text := f.waitJob(t, j); done.State != jobs.Done || text != "Queued 1 model to bring back." {
		t.Fatalf("job %s, %q", done.State, text)
	}
	q, err := f.q.ListQueue(t.Context(), false, "", 0, 10)
	if err != nil || q.Total != 1 || q.Items[0].File != "lake.safetensors" || q.Items[0].Dest == nil || q.Items[0].Dest.Path != "loras" {
		t.Fatalf("the queue %+v %v", q, err)
	}
	// Asked again while it downloads: the queue refuses a second, and the
	// entry says why, by the model's name.
	j, err = f.t.BringBack(t.Context(), []int64{id})
	if err != nil {
		t.Fatal(err)
	}
	if done, text := f.waitJob(t, j); done.State != jobs.Done || !strings.HasPrefix(text, "Queued nothing to bring back. 1 wasn’t: lake.safetensors, as ") {
		t.Fatalf("job %s, %q", done.State, text)
	}
}
