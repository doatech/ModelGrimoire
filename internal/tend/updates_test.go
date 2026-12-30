package tend

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/queue"
	"github.com/doatech/modelgrimoire/internal/settings"
	"github.com/doatech/modelgrimoire/internal/sidecar"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/source/civitai"
	"github.com/doatech/modelgrimoire/internal/source/direct"
	"github.com/doatech/modelgrimoire/internal/source/huggingface"
	"github.com/doatech/modelgrimoire/internal/source/modelscope"
	"github.com/doatech/modelgrimoire/internal/testserver"
)

// withServices points Tend, and the queue it adds downloads to, at a test
// server answering as Civitai, Hugging Face and ModelScope do, from their
// recorded answers.
func (f *fixture) withServices(t *testing.T) (*testserver.Server, *testserver.File) {
	t.Helper()
	ts := testserver.New()
	t.Cleanup(ts.Close)
	for _, p := range []string{"../source/civitai/testdata/answers.json", "../source/huggingface/testdata/answers.json", "../source/modelscope/testdata/answers.json"} {
		if err := ts.LoadAnswers(p); err != nil {
			t.Fatal(err)
		}
	}
	lake := ts.Add("moonlit_lake.safetensors", 3<<20)
	opts := httpx.Options{RootCAs: ts.Certs()}
	api, files := httpx.NewAPI(opts), httpx.NewTransfer(opts)
	reg := source.New(civitai.New(api, files, civitai.Options{Base: ts.Service, Local: true}),
		huggingface.New(api, files, huggingface.Options{Base: ts.Service, Local: true}),
		modelscope.New(api, files, modelscope.Options{Base: ts.Service, Local: true}), direct.New(files, direct.Options{}))
	f.q = queue.New(f.db, f.hub, queue.Options{Settings: settings.Defaults, Resolver: queue.Services(reg, files), Library: f.lib})
	f.t.opts.Sources, f.t.opts.Queue = reg, f.q
	return ts, lake
}

// repo writes our record of a file from a Hugging Face repository beside it.
func (f *fixture) repo(t testing.TB, rel, link string) {
	t.Helper()
	p := filepath.Join(f.dir, filepath.FromSlash(rel))
	if _, err := sidecar.WriteRecord(p+".json", sidecar.Record{Filename: filepath.Base(p),
		Source: sidecar.Source{Provider: "huggingface", URL: link}}); err != nil {
		t.Fatal(err)
	}
}

// updateLibrary is a library of models from Civitai and Hugging Face, each
// a case the recorded answers decide: a file name and what a check finds.
func updateLibrary(t *testing.T, f *fixture) map[string]string {
	t.Helper()
	f.root(t, "models")
	want := map[string]string{}
	civ := func(name string, model, version int64, versionName, base, found string) {
		f.file(t, "models/loras/"+name, weights("F16", byte(version), 64))
		f.civitai(t, "models/loras/"+name, model, version, 9000+version, versionName, base)
		want[name] = found
	}
	civ("moon_v3.safetensors", 5000, 555, "v3.0", "SDXL", "update v4.0")
	civ("moon_v2.safetensors", 5000, 556, "v2.0", "SDXL", "update v4.0")
	civ("dream.safetensors", 4384, 128713, "8", "SD 1.5", "")
	civ("moon_v1.safetensors", 5000, 554, "v1.0", "SDXL", "gone")  // a version Civitai no longer lists
	civ("unlisted.safetensors", 6000, 600, "v1.0", "SDXL", "gone") // a model it no longer lists
	hf := func(name, rev, path, found string) {
		f.file(t, "models/loras/"+name, weights("F16", byte(len(name)), 64))
		f.repo(t, "models/loras/"+name, "https://huggingface.co/moonlit/lake-lora/resolve/"+rev+"/"+path)
		want[name] = found
	}
	hf("lake.safetensors", "main", "moonlit_lake.safetensors", "update")
	hf("lake_pr.safetensors", "refs%2Fpr%2F3", "moonlit_lake.safetensors", "")
	hf("nope.safetensors", "main", "nope.safetensors", "gone")
	hf("pinned.safetensors", "1965e17d2e745fcbf8f4004bdbdf603421ef37a8", "moonlit_lake.safetensors", "")
	f.file(t, "models/loras/mine.safetensors", weights("F16", 99, 64)) // not found on any service it: not asked
	f.scan(t)
	for _, name := range []string{"lake.safetensors", "nope.safetensors"} {
		if _, err := f.lib.HashModel(t.Context(), f.modelID(t, name), nil); err != nil {
			t.Fatal(err)
		}
	}
	return want
}

// found is what the last update check found of each model, as the
// library's detail says it.
func (f *fixture) found(t testing.TB) map[string]string {
	t.Helper()
	w, err := f.lib.Models(t.Context(), "", 0, library.MaxWindow)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, m := range w.Items {
		d, err := f.lib.ModelDetail(t.Context(), m.ID)
		if err != nil {
			t.Fatal(err)
		}
		out[m.File] = ""
		if d.Update != nil {
			out[m.File] = strings.TrimSpace(d.Update.State + " " + d.Update.Name)
		}
	}
	return out
}

// checkAll checks every model in one job, as U on a selection by query does,
// and answers its Activity entry.
func (f *fixture) checkAll(t *testing.T) string {
	t.Helper()
	text, _ := f.checkAllRef(t)
	return text
}

// checkAllRef is checkAll answering the entry's ref too.
func (f *fixture) checkAllRef(t *testing.T) (string, jobs.Ref) {
	t.Helper()
	j, err := f.t.CheckUpdates(t.Context(), library.Selection{Query: ptr("")}, true)
	if err != nil {
		t.Fatal(err)
	}
	if j.Lane != jobs.Network || j.Kind != "update-check" {
		t.Fatalf("the job %+v", j)
	}
	done, text := f.waitJob(t, j)
	if done.State != jobs.Done {
		t.Fatalf("the check ended %s: %+v", done.State, done.Error)
	}
	return text, f.answerRef(t, j)
}

// An update check asks Civitai about every model of one selection in one
// request, and Hugging Face about each file on its branch, and marks exactly
// the models behind, gone or current (issue #81's Done when).
func TestAnUpdateCheckMarksWhatIsBehindGoneOrCurrent(t *testing.T) {
	f := newFixture(t)
	ts, lake := f.withServices(t)
	want := updateLibrary(t, f)
	// lake_pr's hash is the one Hugging Face has now: current.
	f.exec(t, `UPDATE models SET sha256 = ?, sha256_mtime_ms = mtime_ms WHERE id = ?`, lake.SHA256(), f.modelID(t, "lake_pr.safetensors"))
	text, ref := f.checkAllRef(t)
	want["mine.safetensors"] = ""
	if got := f.found(t); !mapsEqual(got, want) {
		t.Fatalf("found\n%v\nwant\n%v", got, want)
	}
	if text != "Checked 9 models for updates: 3 have a newer version, 3 are no longer available on their service." {
		t.Fatalf("activity %q", text)
	}
	// The entry says how many have a newer version, which Activity marks as
	// news.
	if ref["updates"] != 3 {
		t.Fatalf("the entry's ref %v, want 3 updates", ref)
	}
	var asked int
	for _, r := range ts.Requests() {
		if r.Path == "/api/v1/models" {
			asked++
		}
	}
	if asked != 1 {
		t.Fatalf("Civitai was asked about models %d times", asked)
	}
	// The 9 a check asks about, so 3 of them are up to date.
	if c := f.count(t, Updates); c.Count != 6 || len(c.Reasons) != 2 || c.Reasons[0].Count != 3 || c.Checkable != 9 {
		t.Fatalf("count %+v", c)
	}
}

// An update check that can't read its models says so in Activity.
func TestAnUpdateCheckThatCantStartSaysSo(t *testing.T) {
	f := newFixture(t)
	f.withServices(t)
	updateLibrary(t, f)
	hold := make(chan struct{})
	if _, err := f.jobs.Add(t.Context(), jobs.Spec{Kind: "update-check", Lane: jobs.Network, Title: "Ahead", ByPerson: true},
		func(ctx context.Context, _ *jobs.Task) error { <-hold; return nil }); err != nil {
		t.Fatal(err)
	}
	j, err := f.t.CheckUpdates(t.Context(), library.Selection{Query: new(string)}, false)
	if err != nil {
		t.Fatal(err)
	}
	// Its models can't be read when it runs.
	f.exec(t, `ALTER TABLE model_details RENAME TO model_details_gone`)
	close(hold)
	done, text := f.waitJob(t, j)
	if done.State != jobs.Failed || !strings.HasPrefix(text, "Daily update check: the check couldn't run: ") {
		t.Fatalf("the job ended %s: %q", done.State, text)
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

// A Civitai version is behind one of the same base model with a higher
// number, unless that one was skipped: a skip holds for the older versions
// too, and one newer than it is an update again. An unnumbered version is
// never behind.
func TestASkipHoldsForTheOlderVersionsToo(t *testing.T) {
	v := func(id int64, name, base string) source.ModelVersion {
		return source.ModelVersion{ID: id, Name: name, Base: base, Link: "v" + name}
	}
	four := 4.0
	mine := library.Updatable{ID: 1, Version: 3}
	list := []source.ModelVersion{v(5, "v4.0", "SDXL 1.0"), v(4, "v3.5", "SDXL 1.0"), v(3, "v3.0", "SDXL 1.0"), v(6, "v9", "Pony")}
	for _, tc := range []struct {
		name string
		u    library.Updatable
		list []source.ModelVersion
		want string
	}{
		{"behind", mine, list, "update v4.0"},
		{"skipped, and the older ones", library.Updatable{ID: 1, Version: 3, Skip: &library.UpdateTo{Number: &four}}, list, ""},
		{"newer than the skip", library.Updatable{ID: 1, Version: 3, Skip: &library.UpdateTo{Number: &four}},
			append([]source.ModelVersion{v(7, "v4.5", "SDXL 1.0")}, list...), "update v4.5"},
		{"unnumbered", library.Updatable{ID: 1, Version: 8}, append([]source.ModelVersion{v(8, "final", "SDXL 1.0")}, list...), ""},
		{"no longer listed", library.Updatable{ID: 1, Version: 2}, list, "gone"},
	} {
		c := civitaiFinding(tc.u, tc.list, true)
		got := c.State
		if c.To != nil {
			got += " " + c.To.Name
		}
		if got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// The Updates list holds what is behind (update or skip) and what is gone
// (keep); a skip through a plan takes the model off the list and holds at
// the next check, and an update through a plan queues the newer file.
func TestUpdatesAreSkippedOrQueuedThroughPlans(t *testing.T) {
	f := newFixture(t)
	f.withServices(t)
	updateLibrary(t, f)
	f.checkAll(t)
	items := f.list(t, Updates, "")
	var got []string
	for _, it := range items {
		got = append(got, it.Reason+" "+it.Name+" "+strings.Join(it.Fixes, ","))
	}
	want := []string{"update lake.safetensors update,skip", "gone moon_v1.safetensors keep", "update moon_v2.safetensors update,skip",
		"update moon_v3.safetensors update,skip", "gone nope.safetensors keep", "gone unlisted.safetensors keep"}
	if !slices.Equal(got, want) {
		t.Fatalf("Updates lists\n%q\nwant\n%q", got, want)
	}
	byName := map[string]Item{}
	for _, it := range items {
		byName[it.Name] = it
	}
	if it := byName["moon_v3.safetensors"]; it.Why != "v4.0 is available on Civitai." || it.Note != "v3.0 in the library" || it.Newer != "v4.0" {
		t.Fatalf("the item %+v", it)
	}
	// Each item names its model as the Library's rows do, with the version
	// here beside the newer one; a gone one names no newer version.
	for _, it := range items {
		if it.Model == nil || it.Model.ID != it.ID || it.Model.File != it.Name {
			t.Fatalf("%s's model %+v", it.Name, it.Model)
		}
	}
	if it := byName["moon_v3.safetensors"]; it.Model.Version != "v3.0" || it.Model.Status != "update" {
		t.Fatalf("moon_v3's model %+v", it.Model)
	}
	if it := byName["nope.safetensors"]; it.Newer != "" {
		t.Fatalf("a gone model names a newer version: %+v", it)
	}

	// A fix the item doesn't offer is refused with a reason, never planned.
	if p, err := f.t.Plan(t.Context(), []Pick{{Kind: Updates, ID: byName["moon_v3.safetensors"].ID, Fix: "keep"}}); err != nil ||
		len(p.Steps) != 0 || len(p.Refused) != 1 || p.Refused[0].Why == "" {
		t.Fatalf("keep, not offered: %+v %v", p, err)
	}

	plan, err := f.t.Plan(t.Context(), []Pick{{Kind: Updates, ID: byName["moon_v3.safetensors"].ID, Fix: "skip"},
		{Kind: Updates, ID: byName["lake.safetensors"].ID, Fix: "update"}})
	if err != nil || len(plan.Steps) != 2 || plan.Steps[0].Title != "Skip v4.0 of moon_v3.safetensors" ||
		plan.Steps[1].Title != "Download the newer file of lake.safetensors" {
		t.Fatalf("plan %+v %v", plan, err)
	}
	if job, text := f.apply(t, plan.Confirm); job.State != jobs.Done || text != "Applied the plan: 2 steps." {
		t.Fatalf("job %s %+v, activity %q", job.State, job.Error, text)
	}
	if got := f.found(t)["moon_v3.safetensors"]; got != "" {
		t.Fatalf("skipped, it is %q", got)
	}
	list, err := f.q.ListQueue(t.Context(), false, "", 0, 10)
	if err != nil || list.Total != 1 || list.Items[0].File != "moonlit_lake.safetensors" {
		t.Fatalf("the queue %+v %v", list, err)
	}
	f.checkAll(t)
	if got := f.found(t)["moon_v3.safetensors"]; got != "" {
		t.Fatalf("the skip didn't hold: %q", got)
	}
}
