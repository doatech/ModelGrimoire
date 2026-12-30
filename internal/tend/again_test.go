package tend

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/settings"
	"github.com/doatech/modelgrimoire/internal/sidecar"
	"github.com/doatech/modelgrimoire/internal/source"
)

// sites stands for Civitai on its two sites: each version answers on the
// sites it names, under that site's title, page and pictures; asked on
// another, it is gone.
type sites struct {
	site     func() string
	mu       sync.Mutex
	byHash   map[string]int64            // a file's SHA256: its version
	versions map[int64]map[string]string // a version: its title on each site that has it
	asked    []string                    // "site hash" and "site version", as asked
	// resolving, when set, is heard as a version is asked for: an error
	// is the site's answer.
	resolving func(ctx context.Context, v int64) error
}

// version is a file of one version, file id version+1000.
func (s *sites) version(v int64, sha string, titles map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sha != "" {
		s.byHash[sha] = v
	}
	s.versions[v] = titles
}

func (s *sites) known(site string, v int64, sha string) (source.Known, error) {
	title, ok := s.versions[v][site]
	if !ok {
		return source.Known{}, apperr.New(source.CodeGone, "No model with id "+strconv.FormatInt(v, 10)+" exists on "+site+".")
	}
	f := source.File{Name: title + ".safetensors", Identity: source.CivitaiIdentity(v, v+1000), SHA256: sha, Size: -1,
		Link: "https://" + site + "/api/download/models/" + strconv.FormatInt(v, 10) + "?fileId=" + strconv.FormatInt(v+1000, 10)}
	raw, _ := json.Marshal(map[string]any{"id": v, "name": title})
	r := source.Resolved{Source: source.Civitai, Title: title, Files: []source.File{f}, About: source.About{
		Page: "https://" + site + "/models/1?modelVersionId=" + strconv.FormatInt(v, 10), ModelName: title, VersionName: "v1",
		Pictures: []source.Picture{{URL: "https://image." + site + "/" + title + "-1.png", Type: "image"},
			{URL: "https://image." + site + "/" + title + "-2.png", Type: "image"}},
		Raw: raw}}
	return source.Known{Resolved: r, File: f}, nil
}

func (s *sites) Name() string { return source.Civitai }

func (s *sites) ByHash(_ context.Context, hash string) (source.Known, error) {
	site := s.site()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, site+" "+hash)
	v, ok := s.byHash[hash]
	if !ok {
		return source.Known{}, apperr.New(source.CodeGone, "No file of that hash.")
	}
	return s.known(site, v, hash)
}

func (s *sites) Resolve(ctx context.Context, link string) (source.Resolved, error) {
	site := s.site()
	u, err := url.Parse(link)
	if err != nil {
		return source.Resolved{}, err
	}
	v, _ := strconv.ParseInt(strings.TrimPrefix(u.Path, "/api/download/models/"), 10, 64)
	if s.resolving != nil {
		if err := s.resolving(ctx, v); err != nil {
			return source.Resolved{}, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, site+" "+strconv.FormatInt(v, 10))
	sha := ""
	for h, of := range s.byHash {
		if of == v {
			sha = h
		}
	}
	k, err := s.known(site, v, sha)
	return k.Resolved, err
}

func (s *sites) Search(context.Context, string) ([]source.Page, error) { return nil, nil }
func (s *sites) Probe(context.Context, string) (source.File, error) {
	return source.File{}, apperr.New(source.CodeGone, "not here")
}
func (s *sites) Link(context.Context, string) (source.Link, error) {
	return source.Link{}, apperr.New(source.CodeGone, "not here")
}

func (s *sites) questions() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.asked)
}

// fileSum is the SHA256 of a file the test wrote.
func fileSum(t testing.TB, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// After the Civitai site changes and reading again runs: a file with no
// match on the old site is looked up on the new one, and one kept off the
// list isn't; an identified model's details and pictures are the new
// site's, its note and marks as they were, its old pictures gone from the
// cache, and its details from before still there to restore; a model linked
// by hand stays linked, to the page as the new site reads it; a model the
// new site refuses keeps what it had, is counted, and isn't offered again
// (issue #279's Done when).
func TestReadingAgainFromTheNewSiteReadsWhatTheOldOneSaid(t *testing.T) {
	f := newFixture(t)
	set := settings.Defaults()
	var setMu sync.Mutex
	f.t.opts.Settings = func() settings.Settings { setMu.Lock(); defer setMu.Unlock(); return set }
	civ := &sites{site: func() string { return f.t.site() }, byHash: map[string]int64{}, versions: map[int64]map[string]string{}}
	f.t.opts.Sources = source.New(civ)
	f.root(t, "models")
	sum := map[string]string{}
	for i, name := range []string{"known", "red", "nowhere", "kept", "removed", "linked"} {
		sum[name] = fileSum(t, f.file(t, "models/loras/"+name+".safetensors", weights("F16", byte(10+i), 64+i)))
	}
	civ.version(1, sum["known"], map[string]string{"civitai.com": "Known on com", "civitai.red": "Known on red"})
	civ.version(2, sum["red"], map[string]string{"civitai.red": "Only on red"})
	civ.version(3, sum["kept"], map[string]string{"civitai.red": "Kept on red"})
	civ.version(4, sum["removed"], map[string]string{"civitai.com": "Removed from red"})
	civ.version(5, "", map[string]string{"civitai.com": "A page on com", "civitai.red": "A page on red"})
	f.scan(t)

	j, err := f.t.IdentifyAll(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if done, text := f.waitJob(t, j); done.State != jobs.Done || !strings.HasPrefix(text, "Looked up 6 files: 2 identified on Civitai") {
		t.Fatalf("identify all ended %s: %q", done.State, text)
	}
	known, linked, removed, kept := f.modelID(t, "known.safetensors"), f.modelID(t, "linked.safetensors"), f.modelID(t, "removed.safetensors"), f.modelID(t, "kept.safetensors")
	if _, err := f.t.Keep(t.Context(), Unidentified, []int64{kept}); err != nil {
		t.Fatal(err)
	}
	page, _ := civ.known("civitai.com", 5, "")
	if why, err := f.lib.LinkByHand(t.Context(), linked, page); err != nil || why != "" {
		t.Fatalf("linking by hand: %q %v", why, err)
	}
	note, mark, adult := "mine", "keep", true
	if _, err := f.lib.ChangeModel(t.Context(), known, library.ModelChange{Note: &note, Mark: &mark,
		Adult: library.Nullable[bool]{Set: true, Value: &adult}}); err != nil {
		t.Fatal(err)
	}
	if got := f.samples(t, "known.safetensors"); got != "+-" {
		t.Fatalf("known's samples on com: %q", got)
	}
	if a, err := f.t.Again(t.Context()); err != nil || a.Files != 0 || a.Models != 0 || a.Site != "civitai.com" {
		t.Fatalf("on the same site, %+v %v", a, err)
	}

	setMu.Lock()
	set.Accounts.CivitaiSite = "civitai.red"
	setMu.Unlock()
	a, err := f.t.Again(t.Context())
	if err != nil || a.Site != "civitai.red" || a.Files != 2 || a.Models != 3 {
		t.Fatalf("the offer %+v %v", a, err)
	}
	before := len(civ.questions())
	j, err = f.t.ReadAgain(t.Context())
	if err != nil || j.Kind != "civitai-again" || j.Lane != jobs.Network || !j.ByPerson || j.Title != "Refreshing from civitai.red" {
		t.Fatalf("the job %+v %v", j, err)
	}
	done, text := f.waitJob(t, j)
	if done.State != jobs.Done || text != "Refreshed from civitai.red: the details and pictures of 2 models; 2 files looked up again, 1 identified. "+
		"civitai.red doesn't have the file for 1 model, or offers it only for use on its site; that model keeps its current details and won't be asked for again." {
		t.Fatalf("the job ended %s %+v: %q", done.State, done.Error, text)
	}
	asked := civ.questions()[before:]
	for _, want := range []string{"civitai.red " + sum["red"], "civitai.red " + sum["nowhere"], "civitai.red 1", "civitai.red 4", "civitai.red 5"} {
		if !slices.Contains(asked, want) {
			t.Errorf("civitai.red wasn't asked %q: %q", want, asked)
		}
	}
	if slices.ContainsFunc(asked, func(q string) bool { return strings.HasSuffix(q, sum["kept"]) || strings.HasPrefix(q, "civitai.com") }) {
		t.Errorf("a kept file, or the old site, was asked: %q", asked)
	}

	d, err := f.lib.ModelDetail(t.Context(), known)
	if err != nil {
		t.Fatal(err)
	}
	if d.Title != "Known on red" || d.Site != "civitai.red" || d.Service == nil || !strings.HasPrefix(d.Service.Page, "https://civitai.red/") ||
		d.Note != note || d.Mark != mark || d.AdultMark == nil || !*d.AdultMark || d.Identified == nil ||
		string(d.Identity) != source.CivitaiIdentity(1, 1001) {
		t.Fatalf("known read again: %+v", d)
	}
	if got := f.samples(t, "known.safetensors"); got != "+-" {
		t.Errorf("known's samples on red: %q, want the first fetched", got)
	}
	if _, ok := f.cache.Cached("https://image.civitai.com/Known on com-1.png"); ok {
		t.Error("com's picture of known is still in the cache")
	}
	r, err := sidecar.ReadRecord(filepath.Join(f.dir, "models", "loras", "known.safetensors.json"))
	if err != nil || r.Source.ModelName != "Known on red" || !strings.HasPrefix(r.Source.Page, "https://civitai.red/") || r.Note != note ||
		r.NSFWMark == nil || !*r.NSFWMark || len(r.Previews) != 2 || !strings.Contains(r.Previews[0].URL, "civitai.red") || r.Integrity.SHA256 != sum["known"] {
		t.Fatalf("known's record %+v %v", r, err)
	}
	info, err := os.ReadFile(filepath.Join(f.dir, "models", "loras", "known.civitai.info"))
	if err != nil || !strings.Contains(string(info), "Known on red") {
		t.Fatalf("known's .civitai.info %s %v", info, err)
	}

	if d, err := f.lib.ModelDetail(t.Context(), f.modelID(t, "red.safetensors")); err != nil || d.Title != "Only on red" || d.Site != "civitai.red" {
		t.Fatalf("the file only red knows: %+v %v", d, err)
	}
	if d, err := f.lib.ModelDetail(t.Context(), linked); err != nil || !d.Linked || d.Title != "A page on red" || d.Site != "civitai.red" || d.Identity != nil {
		t.Fatalf("the model linked by hand: %+v %v", d, err)
	}
	if d, err := f.lib.ModelDetail(t.Context(), removed); err != nil || d.Title != "Removed from red" || d.Site != "civitai.com" {
		t.Fatalf("the model red refused: %+v %v", d, err)
	}
	if a, err := f.t.Again(t.Context()); err != nil || a.Files != 0 || a.Models != 0 || a.Job != 0 {
		t.Fatalf("once read, the offer %+v %v", a, err)
	}

	// What it was before it was identified is still there to go back to.
	if why, _, err := f.lib.Restore(t.Context(), known); err != nil || why != "" {
		t.Fatalf("restore: %q %v", why, err)
	}
	if d, err := f.lib.ModelDetail(t.Context(), known); err != nil || d.Identity != nil || d.Note != note || d.Site != "" || d.Source != "" {
		t.Fatalf("known restored: %+v %v", d, err)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "models", "loras", "known.civitai.info")); !os.IsNotExist(err) {
		t.Fatalf("the .civitai.info identify wrote, read again, is still there after a restore: %v", err)
	}

	// Back on the old site, what came from it is current, and what red gave
	// is offered.
	setMu.Lock()
	set.Accounts.CivitaiSite = "civitai.com"
	setMu.Unlock()
	if a, err := f.t.Again(t.Context()); err != nil || a.Models != 2 || a.Files != 1 {
		t.Fatalf("back on com, the offer %+v %v", a, err)
	}
}

// onTwoSites is a library of three models identified on civitai.com, each
// of a version both sites have, the site then changed to civitai.red; and
// how to change the site.
func onTwoSites(t *testing.T) (f *fixture, civ *sites, setSite func(string)) {
	t.Helper()
	f = newFixture(t)
	set := settings.Defaults()
	var mu sync.Mutex
	f.t.opts.Settings = func() settings.Settings { mu.Lock(); defer mu.Unlock(); return set }
	setSite = func(s string) { mu.Lock(); set.Accounts.CivitaiSite = s; mu.Unlock() }
	civ = &sites{site: func() string { return f.t.site() }, byHash: map[string]int64{}, versions: map[int64]map[string]string{}}
	f.t.opts.Sources = source.New(civ)
	f.root(t, "models")
	for i, name := range []string{"one", "two", "three"} {
		sum := fileSum(t, f.file(t, "models/loras/"+name+".safetensors", weights("F16", byte(30+i), 80+i)))
		civ.version(int64(i+1), sum, map[string]string{"civitai.com": name + " on com", "civitai.red": name + " on red"})
	}
	f.scan(t)
	j, err := f.t.IdentifyAll(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if done, text := f.waitJob(t, j); done.State != jobs.Done || !strings.HasPrefix(text, "Looked up 3 files: 3 identified") {
		t.Fatalf("identify all ended %s: %q", done.State, text)
	}
	setSite("civitai.red")
	return f, civ, setSite
}

// Only a refusal that lasts (no such version or file, or one offered only
// on its site) is kept: a 403, a block or a private address is asked again,
// and the job's end says which are which (#279's review).
func TestOnlyALastingRefusalIsntAskedAgain(t *testing.T) {
	f, civ, _ := onTwoSites(t)
	civ.resolving = func(_ context.Context, v int64) error {
		switch v {
		case 1:
			return apperr.New(source.CodeDenied, "Civitai refused access to this file.")
		case 2:
			return &apperr.Error{Code: source.CodeSiteOnly, Message: "Civitai doesn't offer this version for download, only to use on its site."}
		}
		return nil
	}
	j, err := f.t.ReadAgain(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if done, text := f.waitJob(t, j); done.State != jobs.Done || text != "Refreshed from civitai.red: the details and pictures of 1 model. "+
		"civitai.red doesn't have the file for 1 model, or offers it only for use on its site; that model keeps its current details and won't be asked for again. "+
		"1 model couldn't be refreshed: civitai.red didn't respond, or the file changed here; that model keeps its current details and can be refreshed later." {
		t.Fatalf("the job ended %s: %q", done.State, text)
	}
	var kept []int64
	rows, err := f.db.Read().Query(`SELECT model_id FROM tend_reread`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		kept = append(kept, id)
	}
	rows.Close()
	if !slices.Equal(kept, []int64{f.modelID(t, "two.safetensors")}) {
		t.Fatalf("kept as refused: %v", kept)
	}
	if a, err := f.t.Again(t.Context()); err != nil || a.Models != 1 {
		t.Fatalf("the 403 isn't offered again: %+v %v", a, err)
	}
}

// A refusal lasts only for the file it was about: a model civitai.red
// refused as one version, restored and identified on civitai.com as another
// that red has, is offered to be read again from red. The refusal was kept
// by the model's id alone, and hid it.
func TestARefusalLastsOnlyForTheFileItWasAbout(t *testing.T) {
	f, civ, setSite := onTwoSites(t)
	two := f.modelID(t, "two.safetensors")
	civ.resolving = func(_ context.Context, v int64) error {
		if v == 2 {
			return &apperr.Error{Code: source.CodeSiteOnly, Message: "Civitai doesn't offer this version for download, only to use on its site."}
		}
		return nil
	}
	j, err := f.t.ReadAgain(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if done, text := f.waitJob(t, j); done.State != jobs.Done {
		t.Fatalf("read again ended %s: %q", done.State, text)
	}

	setSite("civitai.com")
	if why, _, err := f.lib.Restore(t.Context(), two); why != "" || err != nil {
		t.Fatalf("restore: %q %v", why, err)
	}
	sum := fileSum(t, filepath.Join(f.dir, "models", "loras", "two.safetensors"))
	civ.version(6, sum, map[string]string{"civitai.com": "six on com", "civitai.red": "six on red"})
	j, err = f.t.Identify(t.Context(), library.Selection{IDs: []int64{two}}, true)
	if err != nil {
		t.Fatal(err)
	}
	f.waitJob(t, j)
	if got := f.identity(t, two); got != source.CivitaiIdentity(6, 1006) {
		t.Fatalf("identified as %q", got)
	}
	setSite("civitai.red")
	if a, err := f.t.Again(t.Context()); err != nil || a.Models != 1 {
		t.Errorf("version 6, from civitai.com, isn't offered to be read again from red: %+v %v", a, err)
	}

	// Identified as version 2 again, the refusal holds once more.
	setSite("civitai.com")
	if why, _, err := f.lib.Restore(t.Context(), two); why != "" || err != nil {
		t.Fatalf("restore: %q %v", why, err)
	}
	civ.version(2, sum, map[string]string{"civitai.com": "two on com", "civitai.red": "two on red"})
	j, err = f.t.Identify(t.Context(), library.Selection{IDs: []int64{two}}, true)
	if err != nil {
		t.Fatal(err)
	}
	f.waitJob(t, j)
	if got := f.identity(t, two); got != source.CivitaiIdentity(2, 1002) {
		t.Fatalf("identified as %q", got)
	}
	setSite("civitai.red")
	if a, err := f.t.Again(t.Context()); err != nil || a.Models != 0 {
		t.Errorf("version 2, refused by red, is offered again: %+v %v", a, err)
	}
}

// A change of site while the job runs stops it, and says so: what is left
// is still offered for the site it came back to.
func TestAChangeOfSiteStopsReadingAgain(t *testing.T) {
	f, civ, setSite := onTwoSites(t)
	civ.resolving = func(_ context.Context, v int64) error {
		if v == 1 {
			setSite("civitai.com")
		}
		return nil
	}
	j, err := f.t.ReadAgain(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	done, text := f.waitJob(t, j)
	if done.State != jobs.Done || !strings.HasPrefix(text, "Stopped: the Civitai site was changed to civitai.com. ") ||
		!strings.HasSuffix(text, " The rest can be refreshed from civitai.com in Settings › Accounts.") {
		t.Fatalf("the job ended %s: %q", done.State, text)
	}
	for _, q := range civ.questions() {
		if q == "civitai.red 2" || q == "civitai.com 2" {
			t.Fatalf("the next model was read after the change: %q", civ.questions())
		}
	}
	setSite("civitai.red")
	if a, err := f.t.Again(t.Context()); err != nil || a.Models < 2 {
		t.Fatalf("what is left isn't offered: %+v %v", a, err)
	}
}

// A job stopped by the person says so, and what is left is still offered.
func TestReadingAgainStoppedLeavesTheRestOffered(t *testing.T) {
	f, civ, _ := onTwoSites(t)
	asked := make(chan struct{})
	n := 0
	civ.resolving = func(ctx context.Context, v int64) error {
		if n++; n == 2 { // the second model asked for
			close(asked)
			<-ctx.Done()
			return context.Cause(ctx)
		}
		return nil
	}
	j, err := f.t.ReadAgain(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	<-asked
	if _, err := f.jobs.Stop(t.Context(), j.ID); err != nil {
		t.Fatal(err)
	}
	done, text := f.waitJob(t, j)
	if done.State != jobs.Cancelled || text != "Stopped. Refreshed from civitai.red: the details and pictures of 1 model. The rest can still be refreshed in Settings › Accounts." {
		t.Fatalf("the job ended %s: %q", done.State, text)
	}
	if a, err := f.t.Again(t.Context()); err != nil || a.Models != 2 || a.Job != 0 {
		t.Fatalf("the rest isn't offered: %+v %v", a, err)
	}
}

// A model another tool's .civitai.info identifies has no site known, so it
// isn't offered to be read again, on the site it came from or another
// (#279's pull request review).
func TestAModelWithNoSiteKnownIsntOffered(t *testing.T) {
	f := newFixture(t)
	set := settings.Defaults()
	f.t.opts.Settings = func() settings.Settings { return set }
	f.root(t, "models")
	f.file(t, "models/loras/thirty.safetensors", weights("F16", 50, 90))
	f.scan(t)
	id := f.modelID(t, "thirty.safetensors")
	sum, err := f.lib.HashModel(t.Context(), id, nil)
	if err != nil || sum == "" {
		t.Fatalf("not hashed: %q %v", sum, err)
	}
	f.file(t, "models/loras/thirty.civitai.info", `{"id": 300, "modelId": 30, "name": "v3.0", "model": {"name": "Thirty", "type": "LORA"},
		"files": [{"id": 903, "hashes": {"SHA256": "`+strings.ToUpper(sum)+`"}}]}`)
	f.scan(t)
	if d, err := f.lib.ModelDetail(t.Context(), id); err != nil || string(d.Identity) != source.CivitaiIdentity(300, 903) || d.Site != "" {
		t.Fatalf("the claimed model %+v %v", d, err)
	}
	for _, site := range []string{"civitai.com", "civitai.red"} {
		set.Accounts.CivitaiSite = site
		if a, err := f.t.Again(t.Context()); err != nil || a.Models != 0 {
			t.Fatalf("on %s, the offer %+v %v", site, a, err)
		}
	}
}

// A file looked up by a build from before schema 21, whose look-up keeps no
// site, isn't offered to be looked up again on either site, as a model with
// no site known isn't: the files query lacked the models query's guard, and
// counted it as one "another site didn't" identify.
func TestALookupWithNoSiteKnownIsntOffered(t *testing.T) {
	f := newFixture(t)
	set := settings.Defaults()
	f.t.opts.Settings = func() settings.Settings { return set }
	f.root(t, "models")
	f.file(t, "models/loras/old.safetensors", weights("F16", 50, 90))
	f.scan(t)
	list, err := f.lib.Unknowns(t.Context(), library.Selection{IDs: []int64{f.modelID(t, "old.safetensors")}})
	if err != nil || len(list) != 1 {
		t.Fatalf("unknowns %v %v", list, err)
	}
	if err := f.t.keepLookup(t.Context(), list[0], nil, ""); err != nil { // as migration 0021 leaves it
		t.Fatal(err)
	}
	for _, site := range []string{"civitai.com", "civitai.red"} {
		set.Accounts.CivitaiSite = site
		if a, err := f.t.Again(t.Context()); err != nil || a.Files != 0 {
			t.Errorf("on %s, the offer %+v %v", site, a, err)
		}
	}
}
