package huggingface

import (
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/polite"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/testserver"
	"github.com/doatech/modelgrimoire/internal/transfer"
)

// rig is the test server with Hugging Face's recorded answers, and the
// service pointed at it with a token.
type rig struct {
	ts    *testserver.Server
	svc   *Service
	token string
	lora  *testserver.File
	quant *testserver.File
}

func newRig(t *testing.T, token string) *rig {
	return newPacedRig(t, token, nil)
}

func newPacedRig(t *testing.T, token string, pacer *polite.Pacer) *rig {
	t.Helper()
	ts := testserver.New()
	t.Cleanup(ts.Close)
	if err := ts.LoadAnswers("testdata/answers.json"); err != nil {
		t.Fatal(err)
	}
	r := &rig{ts: ts, token: token}
	r.lora = ts.Add("moonlit_lake.safetensors", 3<<20)
	r.quant = ts.Add("tiny-Q4_K_M.gguf", 2<<20)
	opts := httpx.Options{RootCAs: ts.Certs()}
	r.svc = New(httpx.NewAPI(opts), httpx.NewTransfer(opts), Options{
		Base: ts.Service, Token: func() string { return r.token }, Pacer: pacer, Local: true,
	})
	return r
}

func names(files []source.File) []string {
	var out []string
	for _, f := range files {
		p := f.Name
		if f.Dir != "" {
			p = f.Dir + "/" + p
		}
		if f.Picked {
			p += " ✓"
		}
		out = append(out, p)
	}
	return out
}

func TestEveryFormResolves(t *testing.T) {
	r := newRig(t, "")
	base := r.ts.Service
	// A file is fetched at the commit its branch was at when it was resolved,
	// and is still the branch's file.
	lora := source.File{Identity: source.RepoIdentity("huggingface", "model", "moonlit/lake-lora", "main", "moonlit_lake.safetensors"),
		Link: base + "/moonlit/lake-lora/resolve/1965e17d2e745fcbf8f4004bdbdf603421ef37a8/moonlit_lake.safetensors", Name: "moonlit_lake.safetensors", Size: 3 << 20,
		SHA256: r.lora.SHA256(), Ranges: true, Host: "127.0.0.1", Local: true, Picked: true}
	for _, tc := range []struct {
		name, link string
		files      []string
		check      func(*testing.T, source.Resolved)
	}{
		{"repo", base + "/moonlit/lake-lora",
			[]string{".gitattributes", "README.md ✓", "moonlit_lake.safetensors ✓", "samples/lake.png ✓"},
			func(t *testing.T, got source.Resolved) {
				f := got.Files[2]
				f.ServiceKind = ""
				if f != lora {
					t.Fatalf("the LoRA:\n%+v\nwant\n%+v", f, lora)
				}
				if got.Files[2].ServiceKind != "lora" || got.Files[1].ServiceKind != "" {
					t.Fatalf("kinds: %q %q", got.Files[2].ServiceKind, got.Files[1].ServiceKind)
				}
				a := got.About
				if a.Base != "stabilityai/stable-diffusion-xl-base-1.0" || a.Repo != "moonlit/lake-lora" || a.Author != "moonlit" ||
					a.ModelName != "lake-lora" || a.Commit != "1965e17d2e745fcbf8f4004bdbdf603421ef37a8" || a.Page != base+"/moonlit/lake-lora" {
					t.Fatalf("about: %+v", a)
				}
				if got.Title != "moonlit/lake-lora" || got.Source != "huggingface" {
					t.Fatalf("%+v", got)
				}
			}},
		{"bare org/name", "moonlit/lake-lora", []string{".gitattributes", "README.md ✓", "moonlit_lake.safetensors ✓", "samples/lake.png ✓"}, nil},
		{"tree of the revision", base + "/moonlit/lake-lora/tree/main", []string{".gitattributes", "README.md ✓", "moonlit_lake.safetensors ✓", "samples/lake.png ✓"}, nil},
		{"blob", base + "/moonlit/lake-lora/blob/main/moonlit_lake.safetensors", []string{"moonlit_lake.safetensors ✓"},
			func(t *testing.T, got source.Resolved) {
				if f := got.Files[0]; f.Size != 3<<20 || f.SHA256 != r.lora.SHA256() || f.Host != "127.0.0.1" || f.Link != lora.Link {
					t.Fatalf("%+v", f)
				}
			}},
		{"resolve", base + "/moonlit/lake-lora/resolve/main/moonlit_lake.safetensors?download=true", []string{"moonlit_lake.safetensors ✓"}, nil},
		{"raw: a small file", base + "/moonlit/lake-lora/raw/main/README.md", []string{"README.md ✓"},
			func(t *testing.T, got source.Resolved) {
				if f := got.Files[0]; f.Size != 4917 || f.SHA256 != "" || f.ETag == "" {
					t.Fatalf("git's SHA1 is no SHA256: %+v", f)
				}
			}},
		{"a pull request", base + "/moonlit/lake-lora/blob/refs/pr/3/moonlit_lake.safetensors", []string{"moonlit_lake.safetensors ✓"},
			func(t *testing.T, got source.Resolved) {
				if f := got.Files[0]; !strings.Contains(f.Link, "/resolve/3a7f0c2e9b1d4f6a8c0e2b4d6f8a1c3e5b7d9f0a/") || !strings.Contains(f.Identity, `"revision":"refs/pr/3"`) {
					t.Fatalf("%+v", f)
				}
			}},
		{"GGUF over two pages", base + "/unsloth/Tiny-GGUF", []string{".gitattributes", "README.md", "Tiny-BF16.gguf", "Tiny-Q2_K.gguf", "Tiny-Q3_K_M.gguf",
			"Tiny-Q4_K_M.gguf ✓", "Tiny-Q4_K_S.gguf", "Tiny-Q8_0.gguf", "mmproj-F16.gguf", "config.json"},
			func(t *testing.T, got source.Resolved) {
				if got.About.Base != "Qwen/Qwen3-0.6B" || got.Files[5].Variant != "Q4_K_M" || got.Files[5].ServiceKind != "llm" {
					t.Fatalf("%+v %+v", got.About, got.Files[5])
				}
			}},
		{":QUANT", "hf.co/unsloth/Tiny-GGUF:Q8_0", []string{".gitattributes", "README.md", "Tiny-BF16.gguf", "Tiny-Q2_K.gguf", "Tiny-Q3_K_M.gguf",
			"Tiny-Q4_K_M.gguf", "Tiny-Q4_K_S.gguf", "Tiny-Q8_0.gguf ✓", "mmproj-F16.gguf", "config.json"}, nil},
		{"several models: nothing ticked", base + "/org/sdxl", []string{".gitattributes", "model_index.json", "sd_xl_base_1.0.safetensors",
			"sd_xl_base_1.0_0.9vae.safetensors", "vae/config.json", "vae/diffusion_pytorch_model.safetensors"}, nil},
		{"a folder of one model", base + "/org/sdxl/tree/main/vae", []string{"config.json ✓", "diffusion_pytorch_model.safetensors ✓"}, nil},
		{"dataset", base + "/datasets/org/data", []string{"README.md ✓", "data/train.parquet ✓"},
			func(t *testing.T, got source.Resolved) {
				if f := got.Files[1]; !strings.Contains(f.Identity, `"type":"dataset"`) || f.Link != base+"/datasets/org/data/resolve/cccc5e17d2e745fcbf8f4004bdbdf603421ef37a/data/train.parquet" {
					t.Fatalf("%+v", f)
				}
			}},
		{"space", base + "/spaces/org/app/blob/main/app.py", []string{"app.py ✓"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := r.svc.Resolve(t.Context(), tc.link)
			if err != nil {
				t.Fatal(err)
			}
			if n := names(got.Files); !slices.Equal(n, tc.files) {
				t.Fatalf("files %q\nwant  %q", n, tc.files)
			}
			if tc.check != nil {
				tc.check(t, got)
			}
		})
	}
}

func TestRefusalsSayTheRightThing(t *testing.T) {
	for _, tc := range []struct {
		name, token, link string
		code              apperr.Code
		says              string
		page              bool
	}{
		{"gated, no token", "", "/meta-llama/Gated-1B/blob/main/model.safetensors", source.CodeTokenNeeded, "requires an access token", true},
		{"gated, terms not accepted", "hf_good", "/meta-llama/Gated-1B/blob/main/model.safetensors", source.CodeGated, "Accept its terms", true},
		{"gated, a wrong token", "hf_bad", "/meta-llama/Gated-1B/blob/main/model.safetensors", source.CodeTokenRejected, "rejected your access token", true},
		{"private or missing, no token", "", "/nobody/private", source.CodeNoRepo, "If it's private, add an access token", false},
		{"private or missing, with a token", "hf_good", "/nobody/private", source.CodeNoRepo, "the account your access token belongs to can't see it", false},
		{"private or missing, a wrong token", "hf_bad", "/nobody/private", source.CodeTokenRejected, "rejected your access token", true},
		{"a missing file", "", "/moonlit/lake-lora/blob/main/nope.safetensors", source.CodeGone, "There's no nope.safetensors in moonlit/lake-lora", false},
		{"a missing revision", "", "/moonlit/lake-lora/tree/v9", source.CodeGone, "has no revision v9", false},
		{"an unknown quant", "", "hf.co/unsloth/Tiny-GGUF:Q3_K_S", source.CodeNoQuant, "It has Q4_K_M, Q2_K, Q3_K_M, Q4_K_S, Q8_0, BF16.", false},
		{"paging elsewhere", "", "/org/wanders", apperr.ServiceError, "continues at another address", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, tc.token)
			link := tc.link
			if strings.HasPrefix(link, "/") {
				link = r.ts.Service + link
			}
			_, err := r.svc.Resolve(t.Context(), link)
			e := apperr.From(err)
			if e.Code != tc.code || !strings.Contains(e.Message, tc.says) || (e.Link != "") != tc.page {
				t.Fatalf("got %s %q (link %q); want %s saying %q", e.Code, e.Message, e.Link, tc.code, tc.says)
			}
			if tc.page && e.Link != r.ts.Service+"/meta-llama/Gated-1B" && e.Link != r.ts.Service+"/nobody/private" {
				t.Fatalf("page %q", e.Link)
			}
			if !source.Final(err) && !transfer.Final(err) && tc.code != apperr.ServiceError {
				t.Fatal("a refusal like this won't pass by itself")
			}
		})
	}
}

func TestTheTokenStaysWithHuggingFace(t *testing.T) {
	r := newRig(t, "hf_good")
	link := r.ts.Service + "/moonlit/lake-lora/resolve/main/moonlit_lake.safetensors"
	if _, err := r.svc.Resolve(t.Context(), r.ts.Service+"/moonlit/lake-lora"); err != nil {
		t.Fatal(err)
	}
	p, err := r.svc.Probe(t.Context(), link)
	if err != nil || p.Size != 3<<20 || p.SHA256 != r.lora.SHA256() {
		t.Fatalf("Probe = %+v, %v", p, err)
	}
	l, err := r.svc.Link(t.Context(), link)
	if err != nil || !strings.HasPrefix(l.URL, r.ts.CDN+"/moonlit_lake.safetensors?") || l.Header.Get("Authorization") != "" {
		t.Fatalf("Link = %+v, %v; want the CDN without the token", l, err)
	}
	small, err := r.svc.Link(t.Context(), r.ts.Service+"/moonlit/lake-lora/resolve/main/README.md")
	if err != nil || !strings.HasPrefix(small.URL, r.ts.Service+"/api/resolve-cache/") || small.Header.Get("Authorization") != "Bearer hf_good" {
		t.Fatalf("a file Hugging Face serves itself: %+v, %v", small, err)
	}
	sent := 0
	for _, req := range r.ts.Requests() {
		auth := req.Header.Get("Authorization")
		switch {
		case req.Origin == "service" && auth == "Bearer hf_good":
			sent++
		case auth != "":
			t.Errorf("%s %s on the %s origin carried %q", req.Method, req.Path, req.Origin, auth)
		}
	}
	if sent == 0 {
		t.Fatal("the token never reached Hugging Face")
	}
	for _, req := range r.ts.Requests() {
		if req.Origin == "cdn" {
			t.Errorf("Link asked the CDN itself: %s %s", req.Method, req.Path)
		}
	}
}

func TestProbeIsOneRequest(t *testing.T) {
	r := newRig(t, "")
	before := len(r.ts.Requests())
	if _, err := r.svc.Probe(t.Context(), r.ts.Service+"/moonlit/lake-lora/resolve/main/moonlit_lake.safetensors"); err != nil {
		t.Fatal(err)
	}
	if got := r.ts.Requests()[before:]; len(got) != 1 || got[0].Method != http.MethodHead {
		t.Fatalf("Probe asked %d times: %+v", len(got), got)
	}
	if _, err := r.svc.Probe(t.Context(), r.ts.Service+"/moonlit/lake-lora"); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("probing a folder: %v", err)
	}
	if _, err := r.svc.Probe(t.Context(), "https://civitai.com/models/1"); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("someone else's link: %v", err)
	}
}

func TestRequestsToHuggingFaceArePaced(t *testing.T) {
	var seen []polite.Host
	var mu sync.Mutex
	pacer := polite.New(func(_ string, data any) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, data.(polite.Host))
	})
	r := newPacedRig(t, "", pacer)
	if _, err := r.svc.Link(t.Context(), r.ts.Service+"/moonlit/lake-lora/resolve/main/moonlit_lake.safetensors"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 || seen[0].Host != "huggingface" || seen[0].InUse != 1 || seen[1].InUse != 0 {
		t.Fatalf("pacer saw %+v; want one request to Hugging Face, none to its CDN", seen)
	}
}

// Browse finds repositories by words for the add box's Search: each its
// page, what it is and its base from the plain base_model tag; what a search
// answers that isn't a repository is left out.
func TestModelsAreFoundByWords(t *testing.T) {
	r := newRig(t, "")
	hits, err := r.svc.Browse(t.Context(), "moonlit")
	want := []source.Hit{
		{URL: r.ts.Service + "/moonlit/lake-lora", Title: "lake-lora", By: "moonlit", Kind: "lora", Base: "SDXL", Downloads: 1234, Likes: 56},
		{URL: r.ts.Service + "/moonlit/night-model", Title: "night-model", By: "moonlit", Downloads: 10, Likes: 2},
	}
	if err != nil || !reflect.DeepEqual(hits, want) {
		t.Fatalf("hits %+v %v\nwant %+v", hits, err, want)
	}
}

// Find lists the files of a name, with their sizes, the SHA256s Hugging
// Face has for them and their repositories' pages, from the repositories a
// search for its stem finds; what a search answers that isn't a repository
// is left out.
func TestAFileIsFoundByName(t *testing.T) {
	r := newRig(t, "")
	found, err := r.svc.Find(t.Context(), "moonlit_lake.safetensors")
	if err != nil || len(found) != 1 || found[0].File.SHA256 != r.lora.SHA256() || found[0].File.Size != r.lora.Size() ||
		found[0].File.Identity != source.RepoIdentity(source.HuggingFace, "model", "moonlit/lake-lora", "main", "moonlit_lake.safetensors") ||
		found[0].Page.Title != "moonlit/lake-lora on Hugging Face" || found[0].Page.URL != r.ts.Service+"/moonlit/lake-lora" {
		t.Fatalf("found %+v: %v", found, err)
	}
	if found, err := r.svc.Find(t.Context(), "mine.safetensors"); err != nil || len(found) != 0 {
		t.Fatalf("nothing: %+v %v", found, err)
	}
	pages, err := r.svc.Search(t.Context(), "moonlit_lake")
	if err != nil || len(pages) != 1 || pages[0].URL != r.ts.Service+"/moonlit/lake-lora" {
		t.Fatalf("pages %+v %v", pages, err)
	}
	for _, q := range r.ts.Requests() {
		if strings.Contains(q.Path, "whoami") {
			t.Fatalf("followed what isn't a repository: %s", q.Path)
		}
	}
}
