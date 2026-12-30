package tend

// A page kept by hand (docs/spec.md, § 7 "Identify"): a model takes a
// page's details though no file there has its bytes, and nothing that
// deletes, links, downloads or replaces files reads the link as what the
// file is (issue #280's Done when).

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/sidecar"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/testserver"
)

// moonPage is version 555 (v3.0) of Civitai's model 5000, whose own file,
// 901, is its fp16 moonlit.safetensors, told from the fp32 one by name.
const moonPage = "https://civitai.com/models/5000?modelVersionId=555"

// civitaiFiles are the files the recorded answers of version 555 name.
func civitaiFiles(ts *testserver.Server) {
	for name, size := range map[string]int64{"moonlit.fp16.safetensors": 3 << 20, "moonlit.fp32.safetensors": 6 << 20, "moonlit.ckpt": 3 << 20, "training.zip": 1536} {
		ts.Add(name, size)
	}
}

// keepPage links a model by hand to the page at a link, and answers what its
// job said.
func (f *fixture) keepPage(t *testing.T, id int64, link string) string {
	t.Helper()
	j, err := f.t.LinkByHand(t.Context(), id, link)
	if err != nil || j.Lane != jobs.Network || j.Kind != "identify" || !j.ByPerson {
		t.Fatalf("the job %+v %v", j, err)
	}
	done, text := f.waitJob(t, j)
	if done.State != jobs.Done {
		t.Fatalf("the job ended %s: %+v", done.State, done.Error)
	}
	return text
}

// answerKind is the kind of the Activity entry a job answered with.
func (f *fixture) answerKind(t *testing.T, j jobs.Job) string {
	t.Helper()
	list, err := f.jobs.Activity(t.Context(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range list {
		if e.Ref["job"] == j.ID {
			return e.Kind
		}
	}
	t.Fatalf("job %d left no Activity entry", j.ID)
	return ""
}

// answerRef is the ref of the Activity entry a job answered with.
func (f *fixture) answerRef(t *testing.T, j jobs.Job) jobs.Ref {
	t.Helper()
	list, err := f.jobs.Activity(t.Context(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range list {
		if e.Ref["job"] == j.ID {
			return e.Ref
		}
	}
	t.Fatalf("job %d left no Activity entry", j.ID)
	return nil
}

// linked is the page a model's row is linked to by hand, "" for none.
func (f *fixture) linked(t testing.TB, id int64) string {
	t.Helper()
	var linked string
	if err := f.db.Read().QueryRow(`SELECT coalesce(linked, '') FROM models WHERE id = ?`, id).Scan(&linked); err != nil {
		t.Fatal(err)
	}
	return linked
}

// Where a link's files all have other bytes, the answer offers the page
// (identify.unproven), and keeping it shows the page's details on the model,
// which leaves Unidentified and keeps its own SHA256; no file but its record
// is written. A file there of its bytes is still a match, taken as one, then
// and later; Unlink puts it back on the list.
func TestAPageKeptByHandShowsItsDetailsAndLeavesUnidentified(t *testing.T) {
	f := newFixture(t)
	ts, renamed, mine := linkLibrary(t, f)
	civitaiFiles(ts)
	files := f.tree(t)

	j, err := f.t.IdentifyFrom(t.Context(), mine, moonPage)
	if err != nil {
		t.Fatal(err)
	}
	if _, text := f.waitJob(t, j); !strings.HasPrefix(text, "None of the 4 files at that link is mine.safetensors.") || f.answerKind(t, j) != "identify.unproven" {
		t.Fatalf("activity %q, of kind %s", text, f.answerKind(t, j))
	}
	sum, err := f.lib.HashModel(t.Context(), mine, nil)
	if err != nil || sum == "" {
		t.Fatal(sum, err)
	}

	text := f.keepPage(t, mine, moonPage)
	if text != "Linked mine.safetensors manually to Moonlit Lake v3.0 on Civitai. The page's details and pictures now show for it. "+
		"The file there, moonlit.fp16.safetensors, is a different file: nothing will be downloaded or replaced without asking." {
		t.Fatalf("activity %q", text)
	}
	d, err := f.lib.ModelDetail(t.Context(), mine)
	if err != nil || d.Identity != nil || !d.Linked || d.LinkedFile != "moonlit.fp16.safetensors" || d.Title != "Moonlit Lake" || d.Version != "v3.0" ||
		d.Source != source.Civitai || d.Service == nil || d.Service.Page == "" || len(d.Triggers) == 0 || d.SHA256 != sum || d.Status != "" {
		t.Fatalf("linked by hand %+v %v", d, err)
	}
	if got, want := f.linked(t, mine), source.CivitaiIdentity(555, 901); f.identity(t, mine) != "" || got != want {
		t.Fatalf("its identity is %q and its page %q, want none and %q", f.identity(t, mine), got, want)
	}
	if got := f.list(t, Unidentified, ""); len(got) != 2 || slices.ContainsFunc(got, func(it Item) bool { return it.ID == mine }) {
		t.Fatalf("Unidentified lists %+v", got)
	}
	if c := f.count(t, Unidentified); c.Count != 2 {
		t.Fatalf("Unidentified counts %+v", c)
	}
	// Only its record is new, and it holds the file's own hash.
	if got, want := f.tree(t), append(slices.Clone(files), filepath.Join(f.dir, "models", "loras", "mine.safetensors.json")); !sameFiles(got, want) {
		t.Fatalf("the files are %q, want %q", got, want)
	}
	if r, err := sidecar.ReadRecord(filepath.Join(f.dir, "models", "loras", "mine.safetensors.json")); err != nil ||
		r.Source.LinkedBy != sidecar.ByHand || r.Integrity.SHA256 != sum {
		t.Fatalf("the record %+v %v", r, err)
	}
	// The background look-up doesn't take it up again.
	if u, err := f.t.unchecked(t.Context(), nil); err != nil || u == nil || u.ID == mine {
		t.Fatalf("the next file to look up is %+v %v", u, err)
	}
	// A repository's file linked by hand is checked for no update: a newer
	// file there is told by its bytes, which were never this file's.
	if why, _, err := f.lib.Restore(t.Context(), mine); why != "" || err != nil {
		t.Fatalf("not unlinked: %q %v", why, err)
	}
	if got := f.list(t, Unidentified, ""); len(got) != 3 || f.linked(t, mine) != "" {
		t.Fatalf("unlinked, Unidentified lists %+v", got)
	}
	if text := f.keepPage(t, mine, lakeRepo); !strings.HasPrefix(text, "Linked mine.safetensors manually to moonlit/lake-lora on Hugging Face.") {
		t.Fatalf("activity %q", text)
	}
	if up, err := f.lib.Updatable(t.Context(), library.Selection{IDs: []int64{mine}}); err != nil || len(up) != 0 {
		t.Fatalf("a repository's file linked by hand is asked about: %+v %v", up, err)
	}

	// A file there of its bytes is a match, whichever was asked for.
	if text := f.keepPage(t, renamed, lakeRepo); !strings.HasPrefix(text, "Identified renamed.safetensors from the link") ||
		f.linked(t, renamed) != "" || f.identity(t, renamed) == "" {
		t.Fatalf("activity %q; identity %q, page %q", text, f.identity(t, renamed), f.linked(t, renamed))
	}
	if why, _, err := f.lib.Restore(t.Context(), renamed); why != "" || err != nil {
		t.Fatalf("not restored: %q %v", why, err)
	}
	// And one found later replaces the hand link.
	f.keepPage(t, renamed, moonPage)
	if f.linked(t, renamed) == "" {
		t.Fatal("renamed isn't linked by hand")
	}
	if text := f.identifyFrom(t, renamed, lakeRepo); !strings.HasPrefix(text, "Identified renamed.safetensors from the link") {
		t.Fatalf("activity %q", text)
	}
	if got, want := f.identity(t, renamed), source.RepoIdentity(source.HuggingFace, "model", "moonlit/lake-lora", "main", "moonlit_lake.safetensors"); got != want || f.linked(t, renamed) != "" {
		t.Fatalf("it is %q, linked to %q; want %q and no page", got, f.linked(t, renamed), want)
	}
	if d, _ := f.lib.ModelDetail(t.Context(), renamed); d.Linked || d.Title == "Moonlit Lake" || d.Source != source.HuggingFace {
		t.Fatalf("identified over the link %+v", d)
	}
}

func sameFiles(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// page is a file of Civitai model 10 as a page describes it, for the library
// to link by hand.
func page(version, file int64, versionName string) source.Known {
	return source.Known{
		Resolved: source.Resolved{Source: source.Civitai, About: source.About{ModelName: "A", VersionName: versionName, ModelID: 10, VersionID: version, Base: "SDXL"}},
		File:     source.File{Identity: source.CivitaiIdentity(version, file), Name: "a.safetensors", SHA256: strings.Repeat("ab", 32)},
	}
}

// A link by hand puts a model under no reason of Space's: its page's version
// makes it no older version, nor the newer one another is deleted for, nor
// the fp32 file of a version; two files linked to one page are no
// duplicates; and it is no large unidentified file. A plan made before the
// link refuses the delete.
func TestALinkByHandPutsAModelUnderNoReasonOfSpace(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	f.file(t, "models/loras/b.safetensors", weights("F16", 2, 64))
	f.civitai(t, "models/loras/b.safetensors", 10, 101, 1002, "v2.0", "SDXL")
	f.file(t, "models/loras/known_old.safetensors", weights("F16", 8, 64))
	f.civitai(t, "models/loras/known_old.safetensors", 10, 100, 1000, "v1.0", "SDXL")
	// Another tool's file says tool_old is v1.0 of the model: listed as
	// older, until the person links it by hand.
	f.file(t, "models/loras/tool_old.safetensors", weights("F16", 9, 64))
	f.file(t, "models/loras/tool_old.civitai.info", `{"id": 100, "modelId": 10, "name": "v1.0", "baseModel": "SDXL", "model": {"name": "A", "type": "LORA"}, "files": []}`)
	for name, data := range map[string]string{"old": weights("F16", 3, 64), "new": weights("F16", 4, 64), "twin": weights("F16", 5, 64), "wide": weights("F32", 6, 64)} {
		f.file(t, "models/loras/"+name+".safetensors", data)
	}
	big := f.file(t, "models/big.safetensors", weights("F16", 7, 64))
	if err := os.Truncate(big, 1<<30); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	f.refresh(t)
	before := []string{"older loras/known_old.safetensors", "older loras/tool_old.safetensors", "unidentified /big.safetensors"}
	if got := f.reasons(t); !slices.Equal(got, before) {
		t.Fatalf("before any link, Space lists\n%q\nwant\n%q", got, before)
	}
	plan, err := f.t.Plan(t.Context(), []Pick{{Kind: Space, ID: f.modelID(t, "tool_old.safetensors"), Fix: "delete"}})
	if err != nil || len(plan.Steps) != 1 {
		t.Fatalf("plan %+v %v", plan, err)
	}
	bigPick := []Pick{{Kind: Space, ID: f.modelID(t, "big.safetensors"), Fix: "delete"}}
	if p, err := f.t.Plan(t.Context(), bigPick); err != nil || len(p.Steps) != 1 {
		t.Fatalf("plan for the large file %+v %v", p, err)
	}

	for name, k := range map[string]source.Known{
		"old.safetensors":      page(100, 1000, "v1.0"), // its page is older than b
		"new.safetensors":      page(109, 1009, "v9.0"), // its page is newer than b
		"twin.safetensors":     page(109, 1009, "v9.0"), // the same page's file as new
		"wide.safetensors":     page(101, 1002, "v2.0"), // fp32, linked to b's version
		"big.safetensors":      page(100, 1000, "v1.0"),
		"tool_old.safetensors": page(100, 1000, "v1.0"),
	} {
		if why, err := f.lib.LinkByHand(t.Context(), f.modelID(t, name), k); why != "" || err != nil {
			t.Fatalf("%s not linked: %q %v", name, why, err)
		}
	}
	// The list as it was worked out before the links: the plan asks again.
	again, err := f.t.Plan(t.Context(), []Pick{{Kind: Space, ID: f.modelID(t, "tool_old.safetensors"), Fix: "delete"}})
	if err != nil || len(again.Steps) != 0 || len(again.Refused) != 1 {
		t.Fatalf("a delete planned for a model linked by hand since: %+v %v", again, err)
	}
	// So does the large file's: it is no unidentified file any more.
	if p, err := f.t.Plan(t.Context(), bigPick); err != nil || len(p.Steps) != 0 || len(p.Refused) != 1 {
		t.Fatalf("a delete planned for a large file linked by hand since: %+v %v", p, err)
	}
	s := space{f.t}
	large, err := s.weigh(t.Context(), bigPick[0].ID)
	if err != nil || large == nil {
		t.Fatal(large, err)
	}
	if why, err := s.holds(t.Context(), ReasonUnidentified, large, large, nil); err != nil || why != "it has been linked manually to a page since" {
		t.Fatalf("a delete of it, asked just before it runs, answers %q %v", why, err)
	}
	f.refresh(t)
	if got, want := f.reasons(t), []string{"older loras/known_old.safetensors"}; !slices.Equal(got, want) {
		t.Fatalf("with the links, Space lists\n%q\nwant\n%q", got, want)
	}
	if it := f.list(t, Space, ReasonOlder)[0]; !strings.Contains(it.Why, "v2.0") {
		t.Fatalf("known_old is older than %q, not than b's v2.0", it.Why)
	}
	// The plan made before is stale now, and deletes nothing.
	if _, err := f.t.Apply(t.Context(), plan.Confirm); err == nil {
		t.Fatal("a plan made before the link was applied")
	}
	if _, err := os.Stat(filepath.Join(f.dir, "models", "loras", "tool_old.safetensors")); err != nil {
		t.Fatal(err)
	}
}

// A newer version of the page a model is linked to is listed as that, and
// updating downloads it beside the person's file, under another name: the
// file stays as it is.
func TestAnUpdateOfALinkedPageDownloadsBeside(t *testing.T) {
	f := newFixture(t)
	ts, _ := f.withServices(t)
	civitaiFiles(ts)
	updateLibrary(t, f)
	// v4.0's file has the name of the person's own.
	ts.Add("moonlit_v4.safetensors", 3<<20)
	ts.Answer(testserver.Answer{Path: "/api/v1/model-versions/559", Status: 200, Body: json.RawMessage(`{"id": 559, "modelId": 5000, "name": "v4.0",
			"baseModel": "SDXL 1.0", "model": {"name": "Moonlit Lake", "type": "LORA", "nsfw": false}, "images": [],
			"files": [{"id": 951, "sizeKB": 3072, "name": "mine.safetensors", "type": "Model", "metadata": {"format": "SafeTensor", "fp": "fp16"},
				"hashes": {"SHA256": "{{sha256 moonlit_v4.safetensors}}"}, "primary": true}]}`)},
		testserver.Answer{Method: "HEAD", Path: "/api/download/models/559?fileId=951", Status: 307, Header: map[string]string{"Location": "{{cdn moonlit_v4.safetensors}}"}})
	mine := f.modelID(t, "mine.safetensors")
	at := filepath.Join(f.dir, "models", "loras", "mine.safetensors")
	bytesBefore, err := os.ReadFile(at)
	if err != nil {
		t.Fatal(err)
	}
	f.keepPage(t, mine, moonPage)
	if f.linked(t, mine) != source.CivitaiIdentity(555, 901) {
		t.Fatalf("mine is linked to %q", f.linked(t, mine))
	}
	f.checkAll(t)
	if got := f.found(t)["mine.safetensors"]; got != "update v4.0" {
		t.Fatalf("the check found %q of mine", got)
	}
	var it Item
	for _, i := range f.list(t, Updates, ReasonUpdate) {
		if i.ID == mine {
			it = i
		}
	}
	if it.Why != "v4.0 is available on Civitai: a newer version of the page this model is linked to manually." || !slices.Equal(it.Fixes, []string{"update", "skip"}) {
		t.Fatalf("the item %+v", it)
	}
	// Space lists no older version for the link: moon_v3 and moon_v2 are
	// older than nothing here, and mine than nothing either.
	f.refresh(t)
	for _, s := range f.list(t, Space, "") {
		if s.ID == mine {
			t.Fatalf("Space lists the linked file: %+v", s)
		}
	}
	plan, err := f.t.Plan(t.Context(), []Pick{{Kind: Updates, ID: mine, Fix: "update"}})
	if err != nil || len(plan.Steps) != 1 || plan.Steps[0].Title != "Download v4.0 of the page mine.safetensors is linked to" ||
		!strings.Contains(plan.Text, "never replaced") {
		t.Fatalf("plan %+v %v", plan, err)
	}
	if job, text := f.apply(t, plan.Confirm); job.State != jobs.Done || text != "Applied the plan: 1 step." {
		t.Fatalf("job %s %+v, activity %q", job.State, job.Error, text)
	}
	q, err := f.q.ListQueue(t.Context(), false, "", 0, 10)
	if err != nil || q.Total != 1 || q.Items[0].File == "mine.safetensors" || !strings.HasPrefix(q.Items[0].File, "mine") ||
		q.Items[0].Dest != nil && q.Items[0].Dest.Path != "loras" {
		t.Fatalf("the queue %+v %v", q, err)
	}
	if now, err := os.ReadFile(at); err != nil || string(now) != string(bytesBefore) || f.linked(t, mine) != source.CivitaiIdentity(555, 901) {
		t.Fatalf("the person's file changed, or its link: %v", err)
	}
}

// A missing model linked by hand isn't fetched as itself: Download again
// refuses, naming the page's file and the one that was here, and nothing is
// queued; the page's file is fetched only by its own fix, applied, to the
// model's folder under a free name, writing over nothing.
func TestDownloadAgainOfALinkedModelAsksForThePagesFile(t *testing.T) {
	f := newFixture(t)
	ts, _ := f.withServices(t)
	civitaiFiles(ts)
	f.root(t, "models")
	at := f.file(t, "models/loras/mine.safetensors", weights("F16", 9, 64))
	// A file of the page's file's name is in its folder already.
	theirs := f.file(t, "models/loras/moonlit.fp16.safetensors", weights("F16", 5, 64))
	f.scan(t)
	mine := f.modelID(t, "mine.safetensors")
	f.keepPage(t, mine, moonPage)
	os.Remove(at)
	f.scan(t)

	items := f.list(t, Missing, "")
	if len(items) != 1 || items[0].ID != mine || items[0].Reason != ReasonLost || !slices.Equal(items[0].Fixes, []string{"forget", "keep", "download-page"}) ||
		items[0].Why != "Linked manually to a page on Civitai with a different file" {
		t.Fatalf("Missing lists %+v", items)
	}
	queued := func() []string {
		t.Helper()
		q, err := f.q.ListQueue(t.Context(), false, "", 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, d := range q.Items {
			out = append(out, d.File)
		}
		return out
	}
	files := f.tree(t)
	// The first yes, Download again, is refused, saying which file is which.
	plan, err := f.t.Plan(t.Context(), []Pick{{Kind: Missing, ID: mine, Fix: "download"}})
	if err != nil || len(plan.Steps) != 0 || len(plan.Refused) != 1 ||
		!strings.Contains(plan.Refused[0].Why, "moonlit.fp16.safetensors, is a different file from mine.safetensors, which was here") {
		t.Fatalf("plan %+v %v", plan, err)
	}
	if why, err := f.t.downloadAgain(t.Context(), mine); err != nil || why != "its source is unknown" {
		t.Fatalf("download again answered %q, %v", why, err)
	}
	if got := queued(); len(got) != 0 {
		t.Fatalf("queued without the second yes: %q", got)
	}
	// The second: the page's file, asked for as that.
	plan, err = f.t.Plan(t.Context(), []Pick{{Kind: Missing, ID: mine, Fix: "download-page"}})
	if err != nil || len(plan.Steps) != 1 || plan.Steps[0].Op != "download-page" ||
		plan.Steps[0].Title != "Download moonlit.fp16.safetensors, the file on the page mine.safetensors was linked to" ||
		!strings.Contains(plan.Text, "It is a different file from mine.safetensors, which was here") {
		t.Fatalf("plan %+v %v", plan, err)
	}
	if got := queued(); len(got) != 0 {
		t.Fatalf("a plan queued %q", got)
	}
	if job, text := f.apply(t, plan.Confirm); job.State != jobs.Done || text != "Applied the plan: 1 step." {
		t.Fatalf("job %s %+v, activity %q", job.State, job.Error, text)
	}
	got := queued()
	if len(got) != 1 || got[0] == "moonlit.fp16.safetensors" || got[0] == "mine.safetensors" || !strings.HasPrefix(got[0], "moonlit") {
		t.Fatalf("the queue holds %q: the page's file, under a name no file there has", got)
	}
	if q, _ := f.q.ListQueue(t.Context(), false, "", 0, 10); q.Items[0].Dest == nil || q.Items[0].Dest.Path != "loras" {
		t.Fatalf("it goes to %+v", q.Items[0].Dest)
	}
	if now := f.tree(t); !slices.Equal(now, files) {
		t.Fatalf("the files changed: %q, were %q", now, files)
	}
	if b, err := os.ReadFile(theirs); err != nil || string(b) != weights("F16", 5, 64) {
		t.Fatalf("the file of the page's file's name changed: %v", err)
	}
	// An ordinary missing model has no such fix.
	if _, err := f.t.Plan(t.Context(), []Pick{{Kind: Missing, ID: mine, Fix: "fetch"}}); err == nil {
		t.Fatal("a fix there isn't was planned")
	}
	// A step made for one page doesn't fetch another's file: linked
	// otherwise since the plan, it is skipped.
	planned := source.IdentityLink(source.CivitaiIdentity(555, 901))
	if err := f.db.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), `UPDATE models SET linked = ? WHERE id = ?`, source.CivitaiIdentity(555, 902), mine)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if why, err := f.t.downloadPage(t.Context(), mine, planned); err != nil || why != "it is no longer linked to that page" {
		t.Fatalf("the page's file of a link that changed: %q %v", why, err)
	}
	if now := queued(); len(now) != 1 {
		t.Fatalf("the queue holds %q", now)
	}
}

// The page's file never takes the missing model's own name, though the two
// are named alike and no file has the name: a download landing there would
// become that model's row, with the person's note and marks on a file that
// isn't theirs. It is a model of its own, and the missing one stays missing,
// linked as it was (#280's review).
func TestThePagesFileNeverTakesTheMissingModelsOwnName(t *testing.T) {
	f := newFixture(t)
	ts, _ := f.withServices(t)
	civitaiFiles(ts)
	f.root(t, "models")
	// The person's own conversion, named as the page's file is.
	at := f.file(t, "models/loras/moonlit.fp16.safetensors", weights("F16", 9, 64))
	f.scan(t)
	mine := f.modelID(t, "moonlit.fp16.safetensors")
	if text := f.keepPage(t, mine, moonPage); !strings.Contains(text, "The file there, moonlit.fp16.safetensors, is a different file") {
		t.Fatalf("activity %q", text)
	}
	os.Remove(at)
	f.scan(t)
	plan, err := f.t.Plan(t.Context(), []Pick{{Kind: Missing, ID: mine, Fix: "download-page"}})
	if err != nil || len(plan.Steps) != 1 {
		t.Fatalf("plan %+v %v", plan, err)
	}
	if job, text := f.apply(t, plan.Confirm); job.State != jobs.Done || text != "Applied the plan: 1 step." {
		t.Fatalf("job %s %+v, activity %q", job.State, job.Error, text)
	}
	q, err := f.q.ListQueue(t.Context(), false, "", 0, 10)
	if err != nil || q.Total != 1 || q.Items[0].Dest == nil || q.Items[0].Dest.Path != "loras" {
		t.Fatalf("the queue %+v %v", q, err)
	}
	if name := q.Items[0].File; strings.EqualFold(name, "moonlit.fp16.safetensors") || !strings.HasPrefix(name, "moonlit.fp16") {
		t.Fatalf("the page's file is queued as %q, the missing model's own name", name)
	}
	if items := f.list(t, Missing, ""); len(items) != 1 || items[0].ID != mine || f.linked(t, mine) != source.CivitaiIdentity(555, 901) {
		t.Fatalf("Missing lists %+v, linked to %q", items, f.linked(t, mine))
	}
}
