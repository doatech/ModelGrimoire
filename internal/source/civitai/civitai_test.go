package civitai

import (
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/testserver"
	"github.com/doatech/modelgrimoire/internal/transfer"
)

type rig struct {
	ts    *testserver.Server
	svc   *Service
	key   string
	files map[string]*testserver.File
}

func newRig(t *testing.T, key string) *rig {
	t.Helper()
	ts := testserver.New()
	t.Cleanup(ts.Close)
	if err := ts.LoadAnswers("testdata/answers.json"); err != nil {
		t.Fatal(err)
	}
	r := &rig{ts: ts, key: key, files: map[string]*testserver.File{}}
	for name, size := range map[string]int64{"dreamshaper_8.safetensors": 2 << 20, "moonlit.fp16.safetensors": 3 << 20,
		"moonlit.fp32.safetensors": 6 << 20, "moonlit.ckpt": 3 << 20, "training.zip": 1536, "old.ckpt": 3 << 20,
		"old.safetensors": 3 << 20, "moonlit_v4.safetensors": 3 << 20, "moonlit_studio.safetensors": 3 << 20,
		"moonlit_members.safetensors": 3 << 20} {
		r.files[name] = ts.Add(name, size)
	}
	opts := httpx.Options{RootCAs: ts.Certs()}
	r.svc = New(httpx.NewAPI(opts), httpx.NewTransfer(opts), Options{Base: ts.Service, Token: func() string { return r.key }, Local: true})
	return r
}

func picked(files []source.File) []string {
	var out []string
	for _, f := range files {
		n := f.Name
		if f.Picked {
			n += " ✓"
		}
		out = append(out, n)
	}
	return out
}

func TestEveryFormResolves(t *testing.T) {
	r := newRig(t, "")
	dream := []string{"dreamshaper_8.safetensors ✓"}
	moon := []string{"moonlit.fp16.safetensors ✓", "moonlit.fp32.safetensors", "moonlit.ckpt", "training.zip"}
	for _, tc := range []struct {
		name, link string
		want       []string
	}{
		{"model", "https://civitai.com/models/4384", dream},
		{"model with slug", "https://civitai.com/models/4384/dreamshaper", dream},
		{"model and version", "https://civitai.com/models/4384?modelVersionId=128713", dream},
		{"no scheme", "civitai.com/models/4384/dreamshaper", dream},
		{"the mirror", "https://civitai.red/models/4384?modelVersionId=128713", dream},
		{"model version", "https://civitai.com/model-versions/128713", dream},
		{"download", "https://civitai.com/api/download/models/128713", dream},
		{"download a file", "https://civitai.com/api/download/models/128713?fileId=93211", dream},
		{"AIR", "urn:air:sd1:checkpoint:civitai:4384@128713", dream},
		{"AIR without a version", "urn:air:sd1:checkpoint:civitai:4384", dream},
		{"the test server's own link", r.ts.Service + "/model-versions/128713", dream},
		{"a page offers every file", "https://civitai.com/models/5000?modelVersionId=555", moon},
		{"a file", "https://civitai.com/models/5000?modelVersionId=555&fileId=902",
			[]string{"moonlit.fp16.safetensors", "moonlit.fp32.safetensors ✓", "moonlit.ckpt", "training.zip"}},
		{"a variant", "https://civitai.com/api/download/models/555?type=Model&format=PickleTensor",
			[]string{"moonlit.fp16.safetensors", "moonlit.fp32.safetensors", "moonlit.ckpt ✓", "training.zip"}},
		{"safetensors beats a pickle", "https://civitai.com/model-versions/556", []string{"old.ckpt", "old.safetensors ✓"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := r.svc.Resolve(t.Context(), tc.link)
			if err != nil {
				t.Fatal(err)
			}
			if p := picked(got.Files); !slices.Equal(p, tc.want) {
				t.Fatalf("files %q, want %q", p, tc.want)
			}
		})
	}
}

func TestAVersionsDescription(t *testing.T) {
	r := newRig(t, "")
	got, err := r.svc.Resolve(t.Context(), "https://civitai.com/models/5000?modelVersionId=555")
	if err != nil {
		t.Fatal(err)
	}
	f := got.Files[0]
	if f.Identity != `{"file":901,"service":"civitai","version":555}` || f.Link != r.ts.Service+"/api/download/models/555?fileId=901" ||
		f.Size != 3<<20 || f.SHA256 != r.files["moonlit.fp16.safetensors"].SHA256() ||
		f.Variant != "fp16 · pruned · safetensors" || !f.Primary || f.Pickle || f.ServiceKind != "lora" {
		t.Fatalf("%+v", f)
	}
	if ck := got.Files[2]; !ck.Pickle || ck.Variant != "fp16 · pruned · pickle" {
		t.Fatalf("%+v", ck)
	}
	if tr := got.Files[3]; tr.ServiceKind != "" || tr.Picked {
		t.Fatalf("training data: %+v", tr)
	}
	a := got.About
	if a.ModelName != "Moonlit Lake" || a.VersionName != "v3.0" || a.ModelID != 5000 || a.VersionID != 555 || a.Author != "nightowl" ||
		a.Base != "SDXL 1.0" || a.Kind != "lora" || !slices.Equal(a.Triggers, []string{"moonlit lake", "night sky"}) ||
		a.Text != "Calm water at night." || a.Settings != "Euler a, 30 steps, CFG 5" || a.Page != r.ts.Service+"/models/5000?modelVersionId=555" ||
		a.Published != "2026-10-02T10:00:00.000Z" || a.Adult || a.EarlyAccess != "" || a.Paid {
		t.Fatalf("about: %+v", a)
	}
	if len(a.Pictures) != 2 || a.Pictures[0].Type != "image" || a.Pictures[0].Adult || !strings.Contains(string(a.Pictures[0].Meta), "moonlit lake") ||
		a.Pictures[1].Type != "video" || !a.Pictures[1].Adult || a.Pictures[1].Meta != nil {
		t.Fatalf("pictures: %+v", a.Pictures)
	}
	if !strings.Contains(string(a.Raw), `"air":"urn:air:sdxl:lora:civitai:5000@555"`) {
		t.Fatalf("the raw version JSON is kept for .civitai.info: %.200s", a.Raw)
	}
	if got.Title != "Moonlit Lake v3.0" {
		t.Fatal(got.Title)
	}
	ea, err := r.svc.Resolve(t.Context(), "https://civitai.com/model-versions/777")
	if err != nil || ea.About.EarlyAccess != "2099-11-03T12:00:00.000Z" || ea.About.Paid {
		t.Fatalf("early access is said: %+v %v", ea.About, err)
	}
	if paid, err := r.svc.Resolve(t.Context(), "https://civitai.com/model-versions/778"); err != nil || !paid.About.Paid {
		t.Fatalf("a purchase is said: %+v %v", paid.About, err)
	}
}

func TestAnAnswerNamingManyPicturesKeepsTheFirst100(t *testing.T) {
	r := newRig(t, "")
	var v version
	for i := range 250 {
		v.Images = append(v.Images, image{URL: "https://image.example/" + strconv.Itoa(i) + ".jpeg"})
	}
	a := r.svc.about(v, model{}, nil)
	if len(a.Pictures) != 100 || a.Pictures[99].URL != "https://image.example/99.jpeg" {
		t.Fatalf("%d pictures kept", len(a.Pictures))
	}
}

func TestRefusalsSayTheRightThing(t *testing.T) {
	for _, tc := range []struct {
		name, key, link string
		probe           bool // through Probe, as a download would
		code            apperr.Code
		says            string
		page            bool
	}{
		{"early access", "", "https://civitai.com/api/download/models/777?fileId=971", true, source.CodeEarlyAccess,
			"early access until 3 November 2099. Get early access on the model's page, or wait for it to end.", true},
		{"a purchase", "civ_good", "https://civitai.com/api/download/models/778?fileId=981", true, source.CodePaid, "Buy it on the model's page", true},
		{"no key", "", "https://civitai.com/api/download/models/779?fileId=991", true, source.CodeTokenNeeded, "requires an API key", false},
		{"a wrong key", "civ_bad", "https://civitai.com/api/download/models/779?fileId=991", true, source.CodeTokenRejected, "rejected your API key", false},
		{"the login page", "", "https://civitai.com/api/download/models/780?fileId=992", true, source.CodeTokenNeeded, "requires an API key", false},
		{"no such version", "", "https://civitai.com/model-versions/999", false, source.CodeGone, "can't find this model or version", false},
		{"can't find this file", "", "https://civitai.com/api/download/models/128713?fileId=1", true, source.CodeGone, "can't find this file", false},
		{"no versions", "", "https://civitai.com/models/998", false, source.CodeGone, "has no versions", false},
		{"only for use on Civitai", "", "https://civitai.com/model-versions/781", false, source.CodeSiteOnly, "used only on Civitai's site", true},
		{"an id it doesn't take", "", "https://civitai.com/model-versions/996", false, source.CodeBadLink, "doesn't recognise that ID", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, tc.key)
			r.ts.Answer(testserver.Answer{Path: "/api/v1/model-versions/996", Status: 400, Body: json.RawMessage(`{"error":"Invalid id"}`)})
			var err error
			if tc.probe {
				_, err = r.svc.Probe(t.Context(), tc.link)
			} else {
				_, err = r.svc.Resolve(t.Context(), tc.link)
			}
			e := apperr.From(err)
			if e.Code != tc.code || !strings.Contains(e.Message, tc.says) || (e.Link != "") != tc.page {
				t.Fatalf("got %s %q (page %q); want %s saying %q", e.Code, e.Message, e.Link, tc.code, tc.says)
			}
			if !source.Final(err) && !transfer.Final(err) {
				t.Fatal("a refusal like this won't pass by itself")
			}
		})
	}
}

// A model's name is the service's, of any length: a refusal that names it
// is cut short (docs/security.md, "Outside content").
func TestATitleSaysTheVersionOnce(t *testing.T) {
	for _, c := range [][3]string{
		{"Moonlit Lake", "v3.0", "Moonlit Lake v3.0"},
		{"RealVisXL V5.0", "V5.0 Lightning (BakedVAE)", "RealVisXL V5.0 Lightning (BakedVAE)"},
		{"RealVisXL V5.0", "v5.0", "RealVisXL v5.0"},
		{"DreamShaper", "8", "DreamShaper 8"},
		{"V5.0", "V5.0", "V5.0 V5.0"}, // a model named only its version keeps its name
		{"Flux", "", "Flux"},
	} {
		if got := title(c[0], c[1]); got != c[2] {
			t.Errorf("title(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

func TestARefusalNamesAModelShort(t *testing.T) {
	r := newRig(t, "")
	long := strings.Repeat("Moonlit\n", 1<<17)
	r.ts.Answer(testserver.Answer{Path: "/api/v1/models/777777", Status: 200,
		Body: json.RawMessage(`{"id": 777777, "name": "` + strings.ReplaceAll(long, "\n", `\n`) + `", "modelVersions": []}`)})
	_, err := r.svc.Resolve(t.Context(), "https://civitai.com/models/777777")
	e := apperr.From(err)
	if e.Code != source.CodeGone || !strings.HasSuffix(e.Message, "… has no versions on Civitai.") || len(e.Message) > 200 || strings.Contains(e.Message, "\n") {
		t.Fatalf("got %s %q (%d bytes)", e.Code, e.Message[:min(len(e.Message), 200)], len(e.Message))
	}
}

func TestAKeyThatWorks(t *testing.T) {
	r := newRig(t, "civ_good")
	p, err := r.svc.Probe(t.Context(), "https://civitai.com/api/download/models/779?fileId=991")
	if err != nil || p.Size != 3<<20 || !p.Ranges {
		t.Fatalf("%+v %v", p, err)
	}
	for _, req := range r.ts.Requests() {
		auth := req.Header.Get("Authorization")
		if req.Origin == "service" && auth != "Bearer civ_good" || req.Origin == "cdn" && auth != "" {
			t.Errorf("%s %s on the %s origin carried %q", req.Method, req.Path, req.Origin, auth)
		}
	}
}

func TestACDNThatRefusesHEAD(t *testing.T) {
	r := newRig(t, "")
	f := r.files["moonlit.fp16.safetensors"]
	f.Set(func(b *testserver.Behaviour) { b.NoHead = true })
	link := "https://civitai.com/api/download/models/555?fileId=901"
	p, err := r.svc.Probe(t.Context(), link)
	if err != nil || p.Size != 3<<20 || !p.Ranges || p.ETag != f.ETag() || p.Identity != source.CivitaiIdentity(555, 901) {
		t.Fatalf("Probe = %+v, %v", p, err)
	}
	if st := f.Stats(); st.Heads != 1 || len(st.Ranges) != 1 || st.Ranges[0] != "bytes=0-0" {
		t.Fatalf("the CDN was asked %+v; want a HEAD, then a GET for a byte", st)
	}
	a, err := r.svc.Link(t.Context(), link)
	if err != nil || !strings.HasPrefix(a.URL, r.ts.CDN+"/moonlit.fp16.safetensors?") || a.Header != nil {
		t.Fatalf("Link = %+v %v", a, err)
	}
}

func TestTheCDNRefusingIsNoVerdict(t *testing.T) {
	r := newRig(t, "")
	f := r.files["moonlit.fp16.safetensors"]
	f.Fail(2, testserver.Fault{Status: 403})
	_, err := r.svc.Probe(t.Context(), "https://civitai.com/api/download/models/555?fileId=901")
	if !apperr.Is(err, apperr.ServiceError) {
		t.Fatalf("the CDN's 403: %v; want a service error, which may pass", err)
	}
}

func TestNamesThatCollide(t *testing.T) {
	mk := func(id int64, name, fp, size, format string) file {
		f := file{ID: id, Name: name}
		f.Metadata.FP, f.Metadata.Size, f.Metadata.Format = fp, size, format
		return f
	}
	for _, tc := range []struct {
		name  string
		files []file
		want  []string
	}{
		{"none collide", []file{mk(1, "a.safetensors", "fp16", "pruned", "SafeTensor"), mk(2, "b.safetensors", "fp16", "pruned", "SafeTensor")},
			[]string{"a.safetensors", "b.safetensors"}},
		{"precision", []file{mk(1, "m.safetensors", "fp16", "pruned", "SafeTensor"), mk(2, "m.safetensors", "fp32", "pruned", "SafeTensor")},
			[]string{"m.fp16.safetensors", "m.fp32.safetensors"}},
		{"size, when the precision is the same", []file{mk(1, "m.safetensors", "fp16", "pruned", "SafeTensor"), mk(2, "M.safetensors", "fp16", "full", "SafeTensor")},
			[]string{"m.pruned.safetensors", "M.full.safetensors"}},
		{"format", []file{mk(1, "m.bin", "fp16", "pruned", "SafeTensor"), mk(2, "m.bin", "fp16", "pruned", "PickleTensor")},
			[]string{"m.safetensors.bin", "m.pickle.bin"}},
		{"then the file id", []file{mk(7, "m.safetensors", "fp16", "pruned", "SafeTensor"), mk(8, "m.safetensors", "fp16", "pruned", "SafeTensor")},
			[]string{"m.7.safetensors", "m.8.safetensors"}},
		{"three, two alike", []file{mk(1, "m.safetensors", "fp16", "", ""), mk(2, "m.safetensors", "fp32", "", ""), mk(3, "m.safetensors", "fp16", "", "")},
			[]string{"m.fp16.1.safetensors", "m.fp32.safetensors", "m.fp16.3.safetensors"}},
		{"unsafe names", []file{mk(1, `..\evil<1>.safetensors`, "", "", "")}, []string{"evil_1_.safetensors"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Names(tc.files); !slices.Equal(got, tc.want) {
				t.Fatalf("Names = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDays(t *testing.T) {
	now := time.Date(2026, 10, 28, 0, 0, 0, 0, time.UTC)
	if got := day(time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC), now); got != "3 November" {
		t.Fatal(got)
	}
	if got := day(time.Date(2027, 1, 9, 0, 0, 0, 0, time.UTC), now); got != "9 January 2027" {
		t.Fatal(got)
	}
}

// Versions asks about many models in one request and reads each one's
// versions, their names as plain text; a model no longer listed is missing,
// and one not asked about is left out.
func TestVersionsListsEachModelsVersions(t *testing.T) {
	r := newRig(t, "")
	got, err := r.svc.Versions(t.Context(), []int64{4384, 5000, 6000})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || len(got[4384]) != 2 || len(got[5000]) != 4 {
		t.Fatalf("versions %+v", got)
	}
	if v := got[5000][0]; v.ID != 560 || v.Name != "v5.0 for Pony" || v.Base != "Pony" || !strings.Contains(v.Link, "/models/5000?modelVersionId=560") {
		t.Fatalf("the newest version %+v", v)
	}
	if _, ok := got[6000]; ok {
		t.Fatal("a model Civitai doesn't list has versions")
	}
	if m, err := r.svc.ModelOf(t.Context(), 555); m != 5000 || err != nil {
		t.Fatalf("the model of 555: %d, %v", m, err)
	}
	if _, err := r.svc.ModelOf(t.Context(), 999); !apperr.Is(err, source.CodeGone) {
		t.Fatalf("a version Civitai doesn't have: %v", err)
	}
	if _, err := r.svc.Versions(t.Context(), make([]int64, MaxModels+1)); err == nil {
		t.Fatal("asked about more models than one request takes")
	}
}

// ByHash finds a file by its SHA256, or a short hash, with the SHA256 Civitai
// has for it, which identify proves an AutoV1's match with; a hash Civitai
// doesn't know is gone, and one that isn't a hash isn't asked. Search names
// models' pages, leaving out what isn't one.
func TestAFileIsFoundByItsHash(t *testing.T) {
	r := newRig(t, "")
	fp16, fp32 := r.files["moonlit.fp16.safetensors"], r.files["moonlit.fp32.safetensors"]
	for _, tc := range []struct {
		hash string
		want *testserver.File
	}{{fp16.SHA256(), fp16}, {fp32.AutoV1(), fp32}, {strings.ToUpper(fp32.AutoV1()), fp32}} {
		k, err := r.svc.ByHash(t.Context(), tc.hash)
		if err != nil {
			t.Fatalf("%s: %v", tc.hash, err)
		}
		if k.File.Name != tc.want.Name || k.File.SHA256 != tc.want.SHA256() || k.Resolved.About.VersionID != 555 ||
			k.Resolved.About.Author == "" || k.File.Identity != k.Resolved.Files[slices.IndexFunc(k.Resolved.Files,
			func(f source.File) bool { return f.Name == tc.want.Name })].Identity {
			t.Fatalf("%s: found %+v", tc.hash, k.File)
		}
	}
	if _, err := r.svc.ByHash(t.Context(), strings.Repeat("ab", 32)); !apperr.Is(err, source.CodeGone) {
		t.Fatalf("a hash Civitai doesn't know: %v", err)
	}
	// A1111's short hashes are asked too: a checkpoint's AutoV2, a LoRA's
	// AutoV3.
	for _, h := range []string{"0123456789", "0123456789ab"} {
		before := len(r.ts.Requests())
		if _, err := r.svc.ByHash(t.Context(), h); !apperr.Is(err, source.CodeGone) || len(r.ts.Requests()) == before {
			t.Fatalf("%s, not asked: %v", h, err)
		}
	}
	before := len(r.ts.Requests())
	for _, h := range []string{"../../models/5000", "0123456789a", "0123456789xy"} {
		if _, err := r.svc.ByHash(t.Context(), h); !apperr.Is(err, apperr.Invalid) || len(r.ts.Requests()) != before {
			t.Fatalf("%s, not a hash: %v", h, err)
		}
	}
	pages, err := r.svc.Search(t.Context(), "moonlit_lake")
	if err != nil || len(pages) != 1 || pages[0].Title != "Moonlit Lake on Civitai" || !strings.HasSuffix(pages[0].URL, "/models/5000") {
		t.Fatalf("pages %+v %v", pages, err)
	}
}

// Browse finds models by words for the add box's Search: each its page,
// what it is and its newest version's base, how much it is used; a negative
// count is none, and an item with no id is left out.
func TestModelsAreFoundByWords(t *testing.T) {
	r := newRig(t, "")
	hits, err := r.svc.Browse(t.Context(), "moonlit")
	want := []source.Hit{
		{URL: r.ts.Service + "/models/5000", Title: "Moonlit Lake", By: "moonlit", Kind: "lora", Base: "SDXL", Downloads: 12345, Likes: 678},
		{URL: r.ts.Service + "/models/5001", Title: "Moonlit Nights", By: "night", Kind: "checkpoint", Adult: true},
	}
	if err != nil || !reflect.DeepEqual(hits, want) {
		t.Fatalf("hits %+v %v\nwant %+v", hits, err, want)
	}
}
