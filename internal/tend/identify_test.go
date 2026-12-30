package tend

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/settings"
	"github.com/doatech/modelgrimoire/internal/sidecar"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/testserver"
)

// save copies a file the test server serves into the library, as a file the
// person has that wasn't downloaded here.
func (f *fixture) save(t testing.TB, file *testserver.File, rel string) string {
	t.Helper()
	p := filepath.Join(f.dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := file.Save(p); err != nil {
		t.Fatal(err)
	}
	return p
}

// identifyLibrary is a library of files not downloaded here, each a case the
// recorded answers decide, and the services' test server.
func identifyLibrary(t *testing.T, f *fixture) *testserver.Server {
	t.Helper()
	ts, lake := f.withServices(t)
	f.root(t, "models")
	fp16, fp32 := ts.Add("moonlit.fp16.safetensors", 3<<20), ts.Add("moonlit.fp32.safetensors", 6<<20)
	f.save(t, fp16, "models/loras/small.safetensors") // Civitai knows its SHA256
	f.save(t, fp32, "models/loras/big.safetensors")   // and its AutoV1, a large file's
	// The same 64 KiB at 1 MiB, so the same AutoV1, but more bytes (another
	// size, so no duplicate of big's to hash).
	p := f.save(t, fp32, "models/loras/impostor.safetensors")
	file, err := os.OpenFile(p, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	file.Write([]byte("more"))
	file.Close()
	f.save(t, lake, "models/loras/moonlit_lake.safetensors")                  // Hugging Face's, by name, size and hash
	f.file(t, "models/other/moonlit_lake.safetensors", weights("F16", 5, 64)) // its name, not its bytes
	f.file(t, "models/loras/mine.safetensors", weights("F16", 9, 64))         // no one knows it
	f.scan(t)
	f.t.autoV1From = 4 << 20
	return ts
}

// A large file of another file's AutoV1 (the same 64 KiB at 1 MiB) is
// asked for by its own SHA256 too, and taken when Civitai has it.
func TestAFileOfAnotherFilesAutoV1IsAskedForByItsSHA256(t *testing.T) {
	f := newFixture(t)
	ts := identifyLibrary(t, f)
	b, err := os.ReadFile(filepath.Join(f.dir, "models", "loras", "impostor.safetensors"))
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(b)
	sum := hex.EncodeToString(h[:])
	b, err = os.ReadFile("../source/civitai/testdata/answers.json")
	if err != nil {
		t.Fatal(err)
	}
	var recorded []testserver.Answer
	if err := json.Unmarshal(b, &recorded); err != nil {
		t.Fatal(err)
	}
	// Civitai's answer for the fp32 file, as if it were the impostor's.
	for _, a := range recorded {
		if a.Path == "/api/v1/model-versions/by-hash/{{SHA256 moonlit.fp32.safetensors}}" {
			a.Path = "/api/v1/model-versions/by-hash/" + strings.ToUpper(sum)
			a.Body = json.RawMessage(strings.NewReplacer("{{SHA256 moonlit.fp32.safetensors}}", strings.ToUpper(sum),
				"{{sha256 moonlit.fp32.safetensors}}", sum).Replace(string(a.Body)))
			ts.Answer(a)
		}
	}
	id := f.modelID(t, "impostor.safetensors")
	j, err := f.t.Identify(t.Context(), library.Selection{IDs: []int64{id}}, true)
	if err != nil {
		t.Fatal(err)
	}
	if done, text := f.waitJob(t, j); done.State != jobs.Done || !strings.Contains(text, "1 identified on Civitai") {
		t.Fatalf("the job ended %s: %q", done.State, text)
	}
	if got := f.identity(t, id); got != source.CivitaiIdentity(555, 902) {
		t.Fatalf("the impostor is %q", got)
	}
}

// identity is a model's identity as its detail says it, "" for none.
func (f *fixture) identity(t testing.TB, id int64) string {
	t.Helper()
	d, err := f.lib.ModelDetail(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return string(d.Identity)
}

// Recorded answers identify a file by its SHA256, and a large one by its
// AutoV1, then proven by its SHA256: one whose AutoV1 matches but whose
// bytes don't isn't taken, nor is one of the name of a file Hugging Face has
// but not its bytes; each is offered as pages. A file Hugging Face has by
// name, size and hash is identified (issue #83's Done when).
func TestFilesAreIdentifiedByHashOrByAutoV1ThenHash(t *testing.T) {
	f := newFixture(t)
	ts := identifyLibrary(t, f)
	j, err := f.t.Identify(t.Context(), library.Selection{Query: ptr("")}, true)
	if err != nil || j.Lane != jobs.Network || j.Kind != "identify" || j.Title != "Identifying 6 files" {
		t.Fatalf("the job %+v %v", j, err)
	}
	done, text := f.waitJob(t, j)
	if done.State != jobs.Done {
		t.Fatalf("the job ended %s: %+v", done.State, done.Error)
	}
	if text != "Looked up 6 files: 2 identified on Civitai, 1 on Hugging Face, 2 with pages found by name, 1 not found on any service." {
		t.Fatalf("activity %q", text)
	}
	other := f.byPath(t, "other/moonlit_lake.safetensors")
	for _, tc := range []struct {
		id   int64
		want string
	}{
		{f.modelID(t, "small.safetensors"), source.CivitaiIdentity(555, 901)},
		{f.modelID(t, "big.safetensors"), source.CivitaiIdentity(555, 902)},
		{f.byPath(t, "loras/moonlit_lake.safetensors"), source.RepoIdentity(source.HuggingFace, "model", "moonlit/lake-lora", "main", "moonlit_lake.safetensors")},
		{f.modelID(t, "impostor.safetensors"), ""},
		{other, ""},
		{f.modelID(t, "mine.safetensors"), ""},
	} {
		if got := f.identity(t, tc.id); got != tc.want {
			t.Errorf("model %d is %q, want %q", tc.id, got, tc.want)
		}
	}
	if r, err := sidecar.ReadRecord(filepath.Join(f.dir, "models", "loras", "big.safetensors.json")); err != nil ||
		r.Source.Provider != "civitai" || r.Source.ModelName != "Moonlit Lake" || r.DownloadedAt != "" {
		t.Fatalf("the record %+v %v", r, err)
	}
	// The large file was asked by its AutoV1, never its SHA256.
	var asked []string
	for _, q := range ts.Requests() {
		if hash, ok := strings.CutPrefix(q.Path, "/api/v1/model-versions/by-hash/"); ok {
			asked = append(asked, strings.ToLower(hash))
		}
	}
	fp32 := ts.Add("moonlit.fp32.safetensors", 6<<20)
	if !slices.Contains(asked, fp32.AutoV1()) || slices.Contains(asked, fp32.SHA256()) {
		t.Fatalf("Civitai was asked %q", asked)
	}

	items := f.list(t, Unidentified, "")
	var got []string
	for _, it := range items {
		var pages []string
		for _, p := range it.Pages {
			pages = append(pages, p.Title)
		}
		got = append(got, it.Reason+" "+it.Name+" "+strings.Join(it.Fixes, ",")+" ["+strings.Join(pages, "; ")+"]")
	}
	want := []string{"pages impostor.safetensors identify,keep [Moonlit Lake v3.0 on Civitai]",
		"pages moonlit_lake.safetensors identify,keep [moonlit/lake-lora on Hugging Face; Moonlit Lake on Civitai]",
		"unknown mine.safetensors identify,keep []"}
	if !slices.Equal(got, want) {
		t.Fatalf("Unidentified lists\n%q\nwant\n%q", got, want)
	}
	if c := f.count(t, Unidentified); c.Count != 3 || len(c.Reasons) != 2 || c.Reasons[0].Reason != ReasonPages || c.Reasons[0].Count != 2 {
		t.Fatalf("count %+v", c)
	}
	// A window across two reasons, and one kept off the list.
	if w, err := f.t.List(t.Context(), Unidentified, "", 1, 2); err != nil || w.Total != 3 || len(w.Items) != 2 ||
		w.Items[0].ID != other || w.Items[1].Name != "mine.safetensors" {
		t.Fatalf("the window %+v %v", w, err)
	}
	if _, err := f.t.Keep(t.Context(), Unidentified, []int64{other}); err != nil {
		t.Fatal(err)
	}
	if c := f.count(t, Unidentified); c.Count != 2 || c.Reasons[0].Count != 1 {
		t.Fatalf("count after a keep %+v", c)
	}
}

// linkLibrary is a library of files not downloaded here for a link to name:
// the repository's file under another name, and one no repository has.
func linkLibrary(t *testing.T, f *fixture) (ts *testserver.Server, renamed, mine int64) {
	t.Helper()
	ts, lake := f.withServices(t)
	f.root(t, "models")
	f.save(t, lake, "models/loras/renamed.safetensors")
	f.file(t, "models/loras/mine.safetensors", weights("F16", 9, 64))
	// Of the size of the repository's README.md, which has no SHA256 there.
	plain := weights("F16", 3, 64)
	f.file(t, "models/loras/plain.safetensors", plain+strings.Repeat("\x00", 4917-len(plain)))
	f.scan(t)
	return ts, f.modelID(t, "renamed.safetensors"), f.modelID(t, "mine.safetensors")
}

// identifyFrom looks a model up at a link and answers what its job said.
func (f *fixture) identifyFrom(t *testing.T, id int64, link string) string {
	t.Helper()
	j, err := f.t.IdentifyFrom(t.Context(), id, link)
	if err != nil || j.Lane != jobs.Network || j.Kind != "identify" || !j.ByPerson {
		t.Fatalf("the job %+v %v", j, err)
	}
	done, text := f.waitJob(t, j)
	if done.State != jobs.Done {
		t.Fatalf("the job ended %s: %+v", done.State, done.Error)
	}
	return text
}

const lakeRepo = "https://huggingface.co/moonlit/lake-lora"

// A file under another name than the repository's file, with its bytes, is
// identified from the repository's link, and from the file's own link on
// another branch; what it was before is kept to restore (issue #269's Done
// when).
func TestAFileIsIdentifiedFromALinkByItsBytesWhateverItsName(t *testing.T) {
	f := newFixture(t)
	_, renamed, _ := linkLibrary(t, f)
	if got := f.list(t, Unidentified, ""); len(got) != 3 {
		t.Fatalf("Unidentified lists %+v", got)
	}
	text := f.identifyFrom(t, renamed, lakeRepo)
	if text != "Identified renamed.safetensors from the link: moonlit_lake.safetensors in moonlit/lake-lora on Hugging Face." {
		t.Fatalf("activity %q", text)
	}
	if got, want := f.identity(t, renamed), source.RepoIdentity(source.HuggingFace, "model", "moonlit/lake-lora", "main", "moonlit_lake.safetensors"); got != want {
		t.Fatalf("it is %q, want %q", got, want)
	}
	at := filepath.Join(f.dir, "models", "loras", "renamed.safetensors.json")
	if r, err := sidecar.ReadRecord(at); err != nil || r.Source.Provider != "huggingface" || r.Source.RepoID != "moonlit/lake-lora" ||
		!strings.HasSuffix(r.Source.URL, "/moonlit/lake-lora/resolve/main/moonlit_lake.safetensors") || r.Filename != "renamed.safetensors" || r.DownloadedAt != "" {
		t.Fatalf("the record %+v %v", r, err)
	}
	if got := f.list(t, Unidentified, ""); len(got) != 2 || got[0].Name != "mine.safetensors" {
		t.Fatalf("Unidentified lists %+v", got)
	}
	// A model a service is known for isn't looked up again.
	if _, err := f.t.IdentifyFrom(t.Context(), renamed, lakeRepo); !apperr.Is(err, apperr.Conflict) {
		t.Fatalf("identifying it again: %v", err)
	}
	if why, _, err := f.lib.Restore(t.Context(), renamed); err != nil || why != "" {
		t.Fatalf("restoring it: %q %v", why, err)
	}
	if _, err := os.Stat(at); f.identity(t, renamed) != "" || err == nil {
		t.Fatalf("restored, it is %q and its record %v", f.identity(t, renamed), err)
	}
	// The branch the link names is the one its identity keeps.
	f.identifyFrom(t, renamed, lakeRepo+"/blob/refs%2Fpr%2F3/moonlit_lake.safetensors")
	if got, want := f.identity(t, renamed), source.RepoIdentity(source.HuggingFace, "model", "moonlit/lake-lora", "refs/pr/3", "moonlit_lake.safetensors"); got != want {
		t.Fatalf("from its file's link it is %q, want %q", got, want)
	}
}

// From a link whose files all have other bytes, or that its service won't
// show, nothing about the model changes, and the job says why. A file there
// of its size that the service has no SHA256 for isn't taken either: its
// size and name prove nothing. In a repository, where a size is the file's
// own, the file is read whole only when a file there has its size; on
// Civitai, whose sizes are to the KB, whenever a file there has a SHA256.
func TestALinkWithOtherBytesChangesNothing(t *testing.T) {
	f := newFixture(t)
	ts, _, mine := linkLibrary(t, f)
	plain := f.modelID(t, "plain.safetensors")
	files := f.tree(t)
	long := strings.Repeat("Moonlit ", 1<<17)
	// Civitai's files, for the SHA256s its answer gives.
	for name, size := range map[string]int64{"moonlit.fp16.safetensors": 3 << 20, "moonlit.fp32.safetensors": 6 << 20, "moonlit.ckpt": 3 << 20, "training.zip": 1536} {
		ts.Add(name, size)
	}
	ts.Answer(testserver.Answer{Path: "/api/models/busy/repo/revision/main", Status: 503},
		testserver.Answer{Path: "/api/v1/models/777777", Status: 200, Body: json.RawMessage(`{"id": 777777, "name": "` + long + `", "modelVersions": []}`)})
	for _, tc := range []struct {
		name, link string
		id         int64
		hashed     bool
		want       string
	}{
		{"other bytes", lakeRepo, mine, false, "None of the 4 files at that link is mine.safetensors. mine.safetensors may be a converted copy of one of them, or a file from another version or branch."},
		{"one file", lakeRepo + "/blob/main/moonlit_lake.safetensors", mine, false,
			"The file at that link isn't mine.safetensors. mine.safetensors may be a converted copy of that file, or a file from another version or branch."},
		{"refused", "https://huggingface.co/nobody/private", mine, false, "The link for mine.safetensors couldn't be checked. " +
			"Hugging Face can't find nobody/private. If it's private, add an access token from an account that can see it in Settings › Accounts."},
		{"busy", "https://huggingface.co/busy/repo", mine, false,
			"Hugging Face is busy or not responding, so the link for mine.safetensors wasn't checked. Nothing was changed. Try again later."},
		{"a refusal with a long name in it", "https://civitai.com/models/777777", mine, false,
			"The link for mine.safetensors couldn't be checked. " + long[:100] + "… has no versions on Civitai."},
		{"no hash to hold it against", lakeRepo, plain, false,
			"Hugging Face doesn't give a SHA256 for README.md at that link, so there's no way to tell whether plain.safetensors is that file. Nothing was changed."},
		{"other bytes on Civitai", "https://civitai.com/models/5000?modelVersionId=555", mine, true,
			"None of the 4 files at that link is mine.safetensors. mine.safetensors may be a converted copy of one of them, or a file from another version or branch."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := f.detail(t, tc.id)
			if got := f.identifyFrom(t, tc.id, tc.link); got != tc.want {
				t.Fatalf("activity %.300q, want %.300q", got, tc.want)
			}
			if after := f.detail(t, tc.id); after != before {
				t.Fatalf("the model changed:\n%s\nwas\n%s", after, before)
			}
			if after := f.tree(t); !slices.Equal(after, files) {
				t.Fatalf("the files changed: %q, were %q", after, files)
			}
			if d, err := f.lib.ModelDetail(t.Context(), tc.id); err != nil || (d.SHA256 != "") != tc.hashed {
				t.Fatalf("its SHA256 is %q, read whole %v wanted: %v", d.SHA256, tc.hashed, err)
			}
			if got := f.list(t, Unidentified, ReasonUnchecked); len(got) != 3 {
				t.Fatalf("Unidentified lists %+v", got)
			}
		})
	}
}

// detail is a model as the inspector reads it, but its SHA256, which a
// look-up may work out and keep.
func (f *fixture) detail(t testing.TB, id int64) string {
	t.Helper()
	d, err := f.lib.ModelDetail(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	d.SHA256, d.AutoV2 = "", ""
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A link takes a file only by a hash its service has for it, so a direct
// link, which has none without the download, is refused before anything is
// asked, as is what isn't a link or a model to identify.
func TestIdentifyFromRefusesADirectLink(t *testing.T) {
	f := newFixture(t)
	ts, _, mine := linkLibrary(t, f)
	for _, tc := range []struct {
		name, link string
		id         int64
		code       apperr.Code
	}{
		{"a direct link", "https://example.com/files/moonlit_lake.safetensors", mine, apperr.Invalid},
		{"a link to a page no model is on", "https://huggingface.co/settings/tokens", mine, apperr.Invalid},
		{"a path", `C:\models\mine.safetensors`, mine, apperr.Invalid},
		{"a relative path", "loras/mine.safetensors", mine, apperr.Invalid},
		{"a repository's name alone", "moonlit/lake-lora", mine, apperr.Invalid},
		{"no link", "", mine, apperr.Invalid},
		{"no such model", lakeRepo, 99999, apperr.NotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if j, err := f.t.IdentifyFrom(t.Context(), tc.id, tc.link); !apperr.Is(err, tc.code) {
				t.Fatalf("%+v %v, want %s", j, err, tc.code)
			}
		})
	}
	if _, err := f.t.IdentifyFrom(t.Context(), mine, "https://example.com/files/moonlit_lake.safetensors"); err == nil ||
		!strings.Contains(apperr.From(err).Message, "without downloading") || apperr.From(err).Field != "url" {
		t.Fatalf("a direct link: %v", err)
	}
	if w, err := f.jobs.List(t.Context(), 0, 100); err != nil || w.Total != 1 || len(ts.Requests()) != 0 { // the scan
		t.Fatalf("a job was added, or a service asked %d times: %+v %v", len(ts.Requests()), w, err)
	}
	// An address without its scheme is still a service's, and a Civitai AIR
	// names its model.
	for _, link := range []string{"huggingface.co/moonlit/lake-lora", "urn:air:sdxl:lora:civitai:5000@555"} {
		f.identifyFrom(t, mine, link)
	}
}

// byPath is the model at a path inside the library folder.
func (f *fixture) byPath(t testing.TB, rel string) int64 {
	t.Helper()
	var id int64
	if err := f.db.Read().QueryRow(`SELECT id FROM models WHERE rel_path = ?`, rel).Scan(&id); err != nil {
		t.Fatalf("%s: %v", rel, err)
	}
	return id
}

// Identify is a fix on the Unidentified list: its plan says what it looks up
// and what a match writes; applied, it identifies what a service knows and
// says why a file stayed as it was.
func TestAPlanIdentifiesWhatItCan(t *testing.T) {
	f := newFixture(t)
	identifyLibrary(t, f)
	items := f.list(t, Unidentified, ReasonUnchecked)
	if len(items) != 6 {
		t.Fatalf("unchecked %+v", items)
	}
	var pick []Pick
	for _, it := range items {
		if it.Name == "small.safetensors" || it.Name == "mine.safetensors" {
			pick = append(pick, Pick{Kind: Unidentified, ID: it.ID, Fix: "identify"})
		}
	}
	on := settings.Defaults()
	on.Sidecars.CivitaiInfo = true
	f.t.opts.Settings = func() settings.Settings { return on }
	plan, err := f.t.Plan(t.Context(), pick)
	if err != nil || len(plan.Steps) != 2 || plan.Steps[0].Op != "identify" || len(plan.Steps[0].Checks) != 3 || plan.Before != "" {
		t.Fatalf("plan %+v %v", plan, err)
	}
	// Every file it may write is listed: the record and the .civitai.info.
	for _, s := range plan.Steps {
		var files []string
		for _, f := range s.Files {
			files = append(files, f.Name+" "+f.Role+" "+f.Does)
		}
		stem := strings.TrimSuffix(s.Name, ".safetensors")
		if want := []string{s.Name + " model identify", s.Name + ".json record write", stem + ".civitai.info civitai-info write"}; !slices.Equal(files, want) {
			t.Fatalf("%s's files %q, want %q", s.Name, files, want)
		}
	}
	job, text := f.apply(t, plan.Confirm)
	if job.State != jobs.Done || text != "Applied 1 of the plan's 2 steps. 1 step was skipped: mine.safetensors (no service recognises its SHA256)." {
		t.Fatalf("job %s %+v, activity %q", job.State, job.Error, text)
	}
	if got := f.identity(t, f.modelID(t, "small.safetensors")); got != source.CivitaiIdentity(555, 901) {
		t.Fatalf("small is %q", got)
	}
	for _, name := range []string{"small.safetensors.json", "small.civitai.info"} {
		if _, err := os.Stat(filepath.Join(f.dir, "models", "loras", name)); err != nil {
			t.Fatalf("%s wasn't written: %v", name, err)
		}
	}
	if got := f.list(t, Unidentified, ReasonUnknown); len(got) != 1 || got[0].Name != "mine.safetensors" {
		t.Fatalf("unknown %+v", got)
	}
}

// With the setting on, new files are identified in the background, one
// every so often: held back while the person's own job has the lane, then
// each looked up, and said in Activity.
func TestNewFilesAreIdentifiedInTheBackground(t *testing.T) {
	f := newFixture(t)
	ts := identifyLibrary(t, f)
	on := settings.Defaults()
	on.Background.IdentifyNew = true
	f.t.opts.Settings = func() settings.Settings { return on }
	f.t.every = 100 * time.Millisecond

	hold := make(chan struct{})
	held := true
	defer func() {
		if held {
			close(hold)
		}
	}()
	mine, err := f.jobs.Add(t.Context(), jobs.Spec{Kind: "update-check", Lane: jobs.Network, Title: "The person's", ByPerson: true},
		func(ctx context.Context, _ *jobs.Task) error { <-hold; return nil })
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	go f.t.Run(ctx)
	var bg jobs.Job
	for deadline := time.After(time.Minute); bg.ID == 0; {
		select {
		case e := <-f.sub.C():
			var j jobs.Job
			if e.Type == "job.added" && json.Unmarshal(e.Data, &j) == nil && j.Kind == "identify" {
				if j.ByPerson || j.Title != "Identifying new files" {
					t.Fatalf("the background job %+v", j)
				}
				bg = j
			}
		case <-deadline:
			t.Fatal("no background job started")
		}
	}
	time.Sleep(3 * f.t.every) // three of Run's turns, any of which would look one up
	for _, q := range ts.Requests() {
		if strings.HasPrefix(q.Path, "/api/") {
			t.Fatalf("looked up while the person's job held the lane: %s", q.Path)
		}
	}
	start := time.Now()
	close(hold)
	held = false
	f.waitJob(t, mine)
	done, text := f.waitJob(t, bg)
	if done.State != jobs.Done || !strings.HasPrefix(text, "Looked up 6 files: 2 identified on Civitai") {
		t.Fatalf("the job ended %s %+v: %q", done.State, done.Error, text)
	}
	if took := time.Since(start); took < 5*f.t.every {
		t.Fatalf("6 files in %v: not one every %v", took, f.t.every)
	}
	if c := f.count(t, Unidentified); c.Count != 3 {
		t.Fatalf("count %+v", c)
	}
}

// A background job stopped before it ran is started again at the next
// scan's end, not taken as running for good.
func TestABackgroundIdentifyStoppedBeforeItRanStartsAgain(t *testing.T) {
	f := newFixture(t)
	identifyLibrary(t, f)
	on := settings.Defaults()
	on.Background.IdentifyNew = true
	f.t.opts.Settings = func() settings.Settings { return on }

	hold := make(chan struct{})
	defer close(hold)
	if _, err := f.jobs.Add(t.Context(), jobs.Spec{Kind: "update-check", Lane: jobs.Network, Title: "The person's", ByPerson: true},
		func(ctx context.Context, _ *jobs.Task) error { <-hold; return nil }); err != nil {
		t.Fatal(err)
	}
	started := func() (ids []int64) {
		w, err := f.jobs.List(t.Context(), 0, 50)
		if err != nil {
			t.Fatal(err)
		}
		for _, j := range w.Items {
			if j.Kind == "identify" {
				ids = append(ids, j.ID)
			}
		}
		return ids
	}
	f.t.identifyNew(t.Context())
	f.t.identifyNew(t.Context())
	first := started()
	if len(first) != 1 {
		t.Fatalf("%d background jobs, want 1", len(first))
	}
	if _, err := f.jobs.Stop(t.Context(), first[0]); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
		if j, err := f.jobs.Get(t.Context(), first[0]); err == nil && j.State != jobs.Queued && j.State != jobs.Running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the job didn't stop")
		}
	}
	f.t.identifyNew(t.Context())
	if again := started(); len(again) != 2 {
		t.Fatalf("%d background jobs after one stopped, want 2", len(again))
	}
}

// The background job that finds nothing left when its turn comes (the
// person kept every file off the list meanwhile) says so in its own words:
// it spoke of "the selected models", which no one had selected.
func TestABackgroundIdentifyWithNothingLeftSaysSo(t *testing.T) {
	f := newFixture(t)
	identifyLibrary(t, f)
	on := settings.Defaults()
	on.Background.IdentifyNew = true
	f.t.opts.Settings = func() settings.Settings { return on }
	hold := make(chan struct{})
	if _, err := f.jobs.Add(t.Context(), jobs.Spec{Kind: "update-check", Lane: jobs.Network, Title: "The person's", ByPerson: true},
		func(ctx context.Context, _ *jobs.Task) error { <-hold; return nil }); err != nil {
		t.Fatal(err)
	}
	f.t.identifyNew(t.Context())
	var ids []int64
	for _, it := range f.list(t, Unidentified, "") {
		ids = append(ids, it.ID)
	}
	if _, err := f.t.Keep(t.Context(), Unidentified, ids); err != nil {
		t.Fatal(err)
	}
	close(hold)
	f.t.mu.Lock()
	id := f.t.identifyJob
	f.t.mu.Unlock()
	j, err := f.jobs.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if _, text := f.waitJob(t, j); text != "No new files were left to identify." {
		t.Errorf("the background job says %q", text)
	}
}

// The daily update check doesn't wait behind the background identify job,
// which goes on for hours in a large library: it runs between two files.
func TestTheDailyUpdateCheckRunsWhileNewFilesAreIdentified(t *testing.T) {
	f := newFixture(t)
	identifyLibrary(t, f)
	on := settings.Defaults()
	on.Background.IdentifyNew, on.Background.CheckModelUpdates = true, true
	f.t.opts.Settings = func() settings.Settings { return on }
	f.t.every = 500 * time.Millisecond // 6 files: 2.5 seconds at least

	f.t.identifyNew(t.Context())
	f.t.mu.Lock()
	bg := f.t.identifyJob
	f.t.mu.Unlock()
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(20 * time.Millisecond) { // has the lane
		if j, err := f.jobs.Get(t.Context(), bg); err == nil && j.State == jobs.Running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the identify job didn't start")
		}
	}
	f.t.rules(t.Context())
	check := f.waitKind(t, "update-check")
	if check.State != jobs.Done {
		t.Fatalf("the update check ended %s: %+v", check.State, check.Error)
	}
	if !f.t.live(t.Context(), bg) {
		t.Fatal("the update check waited for the identify job to end")
	}
	if _, err := f.jobs.Stop(t.Context(), bg); err != nil {
		t.Fatal(err)
	}
	// Queued once, though it waited.
	f.t.rules(t.Context())
	w, err := f.jobs.List(t.Context(), 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, j := range w.Items {
		if j.Kind == "update-check" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d update checks", n)
	}
}

// samples says, for a model, which of its samples are in the
// cache: "+" for one there, "-" for one not.
func (f *fixture) samples(t testing.TB, name string) string {
	t.Helper()
	list, err := f.lib.Pictures(t.Context(), f.modelID(t, name))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, p := range list.Items {
		if p.From == library.FromSample {
			b.WriteString(map[bool]string{true: "+", false: "-"}[p.Ready])
		}
	}
	return b.String()
}

// Asked for all, one job takes every unidentified model not looked up yet,
// and none looked up or identified already; when it ends the first sample
// of each model it identified is in the cache, and only the first. Asked
// again while it waits, the same job answers; with none left, a job ends at
// once with its Activity entry (issue #224's Done when).
func TestIdentifyAllTakesWhatIsntLookedUpAndFetchesFirstPictures(t *testing.T) {
	f := newFixture(t)
	ts := identifyLibrary(t, f)
	// One looked up already: not found on any service it.
	j, err := f.t.Identify(t.Context(), library.Selection{IDs: []int64{f.modelID(t, "mine.safetensors")}}, true)
	if err != nil {
		t.Fatal(err)
	}
	f.waitJob(t, j)
	before := len(ts.Requests())

	// The person's own job holds the lane, so the first press still waits.
	hold := make(chan struct{})
	if _, err := f.jobs.Add(t.Context(), jobs.Spec{Kind: "update-check", Lane: jobs.Network, Title: "The person's", ByPerson: true},
		func(ctx context.Context, _ *jobs.Task) error { <-hold; return nil }); err != nil {
		close(hold)
		t.Fatal(err)
	}
	release := sync.OnceFunc(func() { close(hold) })
	defer release()
	j, err = f.t.IdentifyAll(t.Context())
	if err != nil || j.Lane != jobs.Network || j.Kind != "identify-all" || !j.ByPerson || j.Title != "Identifying 5 files" {
		t.Fatalf("the job %+v %v", j, err)
	}
	if again, err := f.t.IdentifyAll(t.Context()); err != nil || again.ID != j.ID {
		t.Fatalf("a second press started job %d beside %d: %v", again.ID, j.ID, err)
	}
	release()
	done, text := f.waitJob(t, j)
	if done.State != jobs.Done || text != "Looked up 5 files: 2 identified on Civitai, 1 on Hugging Face, 2 with pages found by name." {
		t.Fatalf("the job ended %s %+v: %q", done.State, done.Error, text)
	}
	// The entry says how many were identified, which Activity marks as done.
	if ref := f.answerRef(t, j); ref["found"] != 3 {
		t.Fatalf("the entry's ref %v, want 3 found", ref)
	}
	for _, q := range ts.Requests()[before:] {
		if strings.Contains(q.Path+q.Query, "mine") {
			t.Fatalf("the file looked up before was asked about again: %s", q.Path)
		}
	}
	for _, name := range []string{"small.safetensors", "big.safetensors"} {
		if got := f.samples(t, name); !strings.HasPrefix(got, "+") || strings.Contains(got[1:], "+") || len(got) < 2 {
			t.Errorf("%s's samples in the cache: %q, want the first alone", name, got)
		}
	}
	if got := f.media.links(); len(got) != 1 && len(got) != 2 {
		t.Fatalf("the picture hosts were asked for %q", got)
	}

	// None left: the three still unknown were looked up.
	j, err = f.t.IdentifyAll(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if done, text := f.waitJob(t, j); done.State != jobs.Done || text != "No files are waiting to be identified." {
		t.Fatalf("with none, the job ended %s: %q", done.State, text)
	}
	if ref := f.answerRef(t, j); ref["found"] != 0 {
		t.Fatalf("with none, the entry's ref %v", ref)
	}
}

// With Fetch samples off, identifying all fetches no picture.
func TestIdentifyAllFetchesNoPictureWithFetchSamplesOff(t *testing.T) {
	f := newFixture(t)
	identifyLibrary(t, f)
	f.fetch = false
	j, err := f.t.IdentifyAll(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if done, text := f.waitJob(t, j); done.State != jobs.Done || !strings.Contains(text, "2 identified on Civitai") {
		t.Fatalf("the job ended %s: %q", done.State, text)
	}
	if got := f.media.links(); len(got) != 0 {
		t.Fatalf("pictures were fetched with Fetch samples off: %q", got)
	}
	if got := f.samples(t, "small.safetensors"); got == "" || strings.Contains(got, "+") {
		t.Fatalf("small's samples in the cache: %q", got)
	}
}

// A job's title groups its count with a comma (issue #239): Identify all
// over 1,001 files.
func TestAJobsTitleGroupsItsCount(t *testing.T) {
	f := newFixture(t)
	f.withServices(t)
	f.root(t, "models")
	for i := range 1001 {
		f.file(t, fmt.Sprintf("models/loras/%04d.safetensors", i), weights("F16", byte(i), 1+i)) // each of its own size: none to hash
	}
	f.scan(t)
	// The lane is held, so the job waits and looks nothing up.
	hold := make(chan struct{})
	defer close(hold)
	if _, err := f.jobs.Add(t.Context(), jobs.Spec{Kind: "update-check", Lane: jobs.Network, Title: "The person's", ByPerson: true},
		func(ctx context.Context, _ *jobs.Task) error { <-hold; return nil }); err != nil {
		t.Fatal(err)
	}
	j, err := f.t.IdentifyAll(t.Context())
	if err != nil || j.Title != "Identifying 1,001 files" {
		t.Fatalf("the job %+v %v", j, err)
	}
	if _, err := f.jobs.Stop(t.Context(), j.ID); err != nil {
		t.Fatal(err)
	}
}
