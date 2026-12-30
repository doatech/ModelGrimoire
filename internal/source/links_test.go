package source

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/doatech/modelgrimoire/internal/apperr"
)

// Every link form of docs/spec.md, § 3 "Inputs", with what it names.
func TestParseRefReadsEveryForm(t *testing.T) {
	civ := func(model, version, file int64) Ref {
		return Ref{Service: Civitai, Civitai: CivitaiRef{Model: model, Version: version, File: file}}
	}
	hf := func(typ, id, rev, path string, folder bool) Ref {
		return Ref{Service: HuggingFace, Repo: RepoRef{Type: typ, ID: id, Revision: rev, Path: path, Folder: folder}}
	}
	ms := func(id, rev, path string, folder bool) Ref {
		return Ref{Service: ModelScope, Repo: RepoRef{Type: "model", ID: id, Revision: rev, Path: path, Folder: folder}}
	}
	for _, tc := range []struct {
		name, link string
		want       Ref
	}{
		// Civitai, on either host, with or without www. or a scheme.
		{"model", "https://civitai.com/models/4384", civ(4384, 0, 0)},
		{"model with slug", "https://civitai.com/models/4384/dreamshaper", civ(4384, 0, 0)},
		{"model with a version", "https://civitai.com/models/4384/dreamshaper?modelVersionId=128713", civ(4384, 128713, 0)},
		{"model with a version and file", "https://civitai.com/models/4384?modelVersionId=128713&fileId=93211", civ(4384, 128713, 93211)},
		{"www", "https://www.civitai.com/models/4384", civ(4384, 0, 0)},
		{"no scheme", "civitai.com/models/4384/dreamshaper", civ(4384, 0, 0)},
		{"no scheme, www", "www.civitai.com/model-versions/128713", civ(0, 128713, 0)},
		{"the mirror", "https://civitai.red/models/4384?modelVersionId=128713", civ(4384, 128713, 0)},
		{"plain http", "http://civitai.com/models/4384", civ(4384, 0, 0)},
		{"model version", "https://civitai.com/model-versions/128713", civ(0, 128713, 0)},
		{"download", "https://civitai.com/api/download/models/128713", civ(0, 128713, 0)},
		{"download a file", "https://civitai.com/api/download/models/128713?fileId=93211", civ(0, 128713, 93211)},
		{"download by variant", "https://civitai.com/api/download/models/128713?type=Model&format=SafeTensor&size=pruned&fp=fp16",
			Ref{Service: Civitai, Civitai: CivitaiRef{Version: 128713, Type: "Model", Format: "SafeTensor", Size: "pruned", FP: "fp16"}}},
		{"AIR", "urn:air:sdxl:lora:civitai:328553@368189", civ(328553, 368189, 0)},
		{"AIR without a version", "urn:air:sd1:checkpoint:civitai:4384", civ(4384, 0, 0)},
		{"AIR in capitals", "URN:AIR:SDXL:LORA:CIVITAI:328553@368189", civ(328553, 368189, 0)},

		// Hugging Face.
		{"repo", "https://huggingface.co/black-forest-labs/FLUX.1-dev", hf("model", "black-forest-labs/FLUX.1-dev", "main", "", true)},
		{"repo, trailing slash", "https://huggingface.co/org/name/", hf("model", "org/name", "main", "", true)},
		{"bare repo", "stabilityai/stable-diffusion-xl-base-1.0", hf("model", "stabilityai/stable-diffusion-xl-base-1.0", "main", "", true)},
		{"no scheme", "huggingface.co/org/name", hf("model", "org/name", "main", "", true)},
		{"short host", "https://hf.co/org/name", hf("model", "org/name", "main", "", true)},
		{"dataset", "https://huggingface.co/datasets/org/data", hf("dataset", "org/data", "main", "", true)},
		{"space", "https://huggingface.co/spaces/org/app/blob/main/app.py", hf("space", "org/app", "main", "app.py", false)},
		{"blob", "https://huggingface.co/org/name/blob/main/unet/model.safetensors", hf("model", "org/name", "main", "unet/model.safetensors", false)},
		{"resolve", "https://huggingface.co/org/name/resolve/v1.0/model.safetensors?download=true", hf("model", "org/name", "v1.0", "model.safetensors", false)},
		{"raw", "https://huggingface.co/org/name/raw/main/config.json", hf("model", "org/name", "main", "config.json", false)},
		{"tree", "https://huggingface.co/org/name/tree/main/vae", hf("model", "org/name", "main", "vae", true)},
		{"tree of a revision", "https://huggingface.co/org/name/tree/main", hf("model", "org/name", "main", "", true)},
		{"commit", "https://huggingface.co/org/name/resolve/8ce6aa4a1d/model.gguf", hf("model", "org/name", "8ce6aa4a1d", "model.gguf", false)},
		{"pull request", "https://huggingface.co/org/name/blob/refs/pr/12/model.safetensors", hf("model", "org/name", "refs/pr/12", "model.safetensors", false)},
		{"pull request, escaped", "https://huggingface.co/org/name/resolve/refs%2Fpr%2F3/x.gguf", hf("model", "org/name", "refs/pr/3", "x.gguf", false)},
		{"quant", "hf.co/unsloth/Qwen3-8B-GGUF:Q4_K_M", Ref{Service: HuggingFace,
			Repo: RepoRef{Type: "model", ID: "unsloth/Qwen3-8B-GGUF", Revision: "main", Folder: true, Quant: "Q4_K_M"}}},
		{"an escaped name", "https://huggingface.co/org/name/resolve/main/my%20model.safetensors", hf("model", "org/name", "main", "my model.safetensors", false)},
		{"a branch with a slash, escaped", "https://huggingface.co/org/name/resolve/feature%2Fx/model.safetensors",
			hf("model", "org/name", "feature/x", "model.safetensors", false)},

		// ModelScope.
		{"ModelScope repo", "https://modelscope.cn/models/Qwen/Qwen-Image", ms("Qwen/Qwen-Image", "master", "", true)},
		{"ModelScope files", "https://www.modelscope.cn/models/Qwen/Qwen-Image/files", ms("Qwen/Qwen-Image", "master", "", true)},
		{"ModelScope summary", "modelscope.cn/models/Qwen/Qwen-Image/summary", ms("Qwen/Qwen-Image", "master", "", true)},
		{"ModelScope file view", "https://modelscope.cn/models/Qwen/Qwen-Image/file/view/master/vae/diffusion_pytorch_model.safetensors",
			ms("Qwen/Qwen-Image", "master", "vae/diffusion_pytorch_model.safetensors", false)},
		{"ModelScope resolve", "https://modelscope.ai/models/org/name/resolve/v2/model.gguf", ms("org/name", "v2", "model.gguf", false)},
		{"ModelScope, a branch with a slash, escaped", "https://modelscope.cn/models/org/name/resolve/release%2Fv1/model.gguf",
			ms("org/name", "release/v1", "model.gguf", false)},
		{"ModelScope API", "https://modelscope.cn/api/v1/models/org/name/repo?Revision=v2&FilePath=sub/model.safetensors",
			ms("org/name", "v2", "sub/model.safetensors", false)},
		{"ModelScope API, default branch", "https://modelscope.cn/api/v1/models/org/name/repo?FilePath=model.safetensors",
			ms("org/name", "master", "model.safetensors", false)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseRef(tc.link)
			if err != nil {
				t.Fatalf("ParseRef(%q): %v", tc.link, err)
			}
			if got.Service != tc.want.Service || got.Civitai != tc.want.Civitai || got.Repo != tc.want.Repo {
				t.Fatalf("ParseRef(%q) =\n %+v\nwant\n %+v", tc.link, got, tc.want)
			}
			checkRef(t, tc.link, got)
		})
	}
}

func TestParseRefKeepsOtherLinksDirect(t *testing.T) {
	for _, link := range []string{
		"https://example.com/models/model.safetensors?X-Amz-Signature=abc",
		"https://cdn-lfs.huggingface.co.example.net/x.bin", // not Hugging Face's host
		"http://192.168.1.20/models/x.gguf",
		"https://notcivitai.com/models/1",
	} {
		r, err := ParseRef(link)
		if err != nil || r.Service != Direct || r.URL.String() != link {
			t.Errorf("ParseRef(%q) = %+v, %v; want it direct", link, r, err)
		}
	}
}

func TestParseRefRefusesBadLinks(t *testing.T) {
	for _, link := range []string{
		"https://civitai.com/models/abc",
		"https://civitai.com/models/12abc/name",
		"https://civitai.com/models/4384?modelVersionId=latest",
		"https://civitai.com/models/4384?fileId=",
		"https://civitai.com/models/0",
		"https://civitai.com/models/-4",
		"https://civitai.com/models/99999999999999999999",
		"https://civitai.com/model-versions/v2",
		"https://civitai.com/api/download/models/x",
		"https://civitai.com/images/123",
		"https://civitai.com/",
		"urn:air:sdxl:lora:civitai:abc",
		"urn:air:sdxl:lora:civitai:328553@",
		"urn:air:sdxl:lora:civitai:328553@x",
		"urn:air:sdxl:lora:civitai",
		"urn:air:sdxl:lora:huggingface:org/name",
		"urn:air:::civitai:1",
		"https://huggingface.co/org",
		"https://huggingface.co/models?search=flux",
		"https://huggingface.co/org/name/discussions/3",
		"https://huggingface.co/org/name/blob/main",
		"https://huggingface.co/org/name/resolve/main/../secret",
		"https://huggingface.co/org/name/resolve/refs/pr/x/a.bin",
		"https://huggingface.co/org/name:Q4/tree/main",
		"https://huggingface.co/datasets/org/name:Q4_K_M",
		"https://modelscope.cn/datasets/org/name",
		"https://modelscope.cn/models/org",
		"https://modelscope.cn/models/org/name/file/view/master",
		"https://modelscope.cn/api/v1/models/org/name/repo",
		"https://user:pass@example.com/x",
		"ftp://example.com/x",
		"model.safetensors",
		"example.com/model.safetensors",
		"one/two/three",
	} {
		if r, err := ParseRef(link); !apperr.Is(err, apperr.Invalid) {
			t.Errorf("ParseRef(%q) = %+v, %v; want it refused", link, r, err)
		}
	}
}

func TestTheSameThingNamedTwoWaysHasOneKey(t *testing.T) {
	for _, pair := range [][2]string{
		{"https://civitai.com/models/4384?modelVersionId=128713", "https://civitai.red/model-versions/128713"},
		{"https://civitai.com/api/download/models/128713?fileId=9", "civitai.com/models/4384?modelVersionId=128713&fileId=9"},
		{"urn:air:sd1:checkpoint:civitai:4384@128713", "https://www.civitai.com/model-versions/128713"},
		{"https://huggingface.co/org/name/blob/main/a.safetensors", "https://hf.co/org/name/resolve/main/a.safetensors?download=true"},
		{"org/name", "https://huggingface.co/org/name/tree/main"},
	} {
		a, err := ParseRef(pair[0])
		if err != nil {
			t.Fatal(err)
		}
		b, err := ParseRef(pair[1])
		if err != nil {
			t.Fatal(err)
		}
		if a.Key() != b.Key() {
			t.Errorf("%q and %q have different keys:\n%s\n%s", pair[0], pair[1], a.Key(), b.Key())
		}
	}
	a, _ := ParseRef("https://huggingface.co/org/name/blob/main/a.safetensors")
	b, _ := ParseRef("https://modelscope.cn/models/org/name/resolve/main/a.safetensors")
	if a.Key() == b.Key() {
		t.Error("a Hugging Face file and a ModelScope one share a key")
	}
}

func TestIdentitiesAreCanonical(t *testing.T) {
	for _, tc := range []struct{ got, want string }{
		{CivitaiIdentity(128713, 93211), `{"file":93211,"service":"civitai","version":128713}`},
		{RepoIdentity(HuggingFace, "model", "org/name", "main", "unet/a.safetensors"),
			`{"path":"unet/a.safetensors","repo":"org/name","revision":"main","service":"huggingface","type":"model"}`},
	} {
		if tc.got != tc.want {
			t.Errorf("identity %s, want %s", tc.got, tc.want)
		}
	}
}

func TestARecordRebuildsItsDownloadsIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, provider, link string
		version, file        int64
		want                 string
	}{
		{"Civitai: the version and file ids, whatever the link", Civitai, "https://civitai.com/api/download/models/128713", 128713, 93211,
			CivitaiIdentity(128713, 93211)},
		{"Civitai, from before file ids were kept", Civitai, "https://civitai.com/api/download/models/128713", 128713, 0, ""},
		{"Hugging Face", HuggingFace, "https://huggingface.co/org/name/resolve/main/unet/a.safetensors", 0, 0,
			RepoIdentity(HuggingFace, "model", "org/name", "main", "unet/a.safetensors")},
		{"Hugging Face: a pull request's revision, escaped whole", HuggingFace, "https://huggingface.co/datasets/org/name/resolve/refs%2Fpr%2F3/a.gguf", 0, 0,
			RepoIdentity(HuggingFace, "dataset", "org/name", "refs/pr/3", "a.gguf")},
		{"Hugging Face, on another host (a test server)", HuggingFace, "https://127.0.0.1:4431/org/name/resolve/v1.0/a.safetensors", 0, 0,
			RepoIdentity(HuggingFace, "model", "org/name", "v1.0", "a.safetensors")},
		{"ModelScope's resolve link", ModelScope, "https://modelscope.cn/models/Qwen/Tiny-Image/resolve/master/vae/b.safetensors", 0, 0,
			RepoIdentity(ModelScope, "model", "Qwen/Tiny-Image", "master", "vae/b.safetensors")},
		{"direct: without its query", Direct, "https://example.com/files/m.safetensors?X-Amz-Signature=abc", 0, 0,
			`{"url":"https://example.com/files/m.safetensors"}`},
		{"a folder isn't a file", HuggingFace, "https://huggingface.co/org/name/tree/main/unet", 0, 0, ""},
		{"a link that can't be read", HuggingFace, "not a link", 0, 0, ""},
		{"no service", "", "https://example.com/m.safetensors", 0, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := RecordIdentity(tc.provider, tc.link, tc.version, tc.file); got != tc.want {
				t.Fatalf("RecordIdentity = %s, want %s", got, tc.want)
			}
		})
	}
}

// A Hugging Face download is fetched at a commit; its record names the
// revision its identity does, so the identity it rebuilds is the download's.
func TestARecordKeepsTheRevisionNotTheCommit(t *testing.T) {
	const commit = "1965e17d2e745fcbf8f4004bdbdf603421ef37a8"
	for _, tc := range []struct{ name, link, identity, want string }{
		{"a branch", "https://huggingface.co/org/name/resolve/" + commit + "/unet/a.safetensors",
			RepoIdentity(HuggingFace, "model", "org/name", "main", "unet/a.safetensors"),
			"https://huggingface.co/org/name/resolve/main/unet/a.safetensors"},
		{"a pull request, escaped whole", "https://127.0.0.1:4431/datasets/org/name/resolve/" + commit + "/a.gguf",
			RepoIdentity(HuggingFace, "dataset", "org/name", "refs/pr/3", "a.gguf"),
			"https://127.0.0.1:4431/datasets/org/name/resolve/refs%2Fpr%2F3/a.gguf"},
		{"a link already on its revision", "https://huggingface.co/org/name/resolve/main/a.safetensors",
			RepoIdentity(HuggingFace, "model", "org/name", "main", "a.safetensors"),
			"https://huggingface.co/org/name/resolve/main/a.safetensors"},
		{"another file's identity: kept as it is", "https://huggingface.co/org/name/resolve/" + commit + "/a.safetensors",
			RepoIdentity(HuggingFace, "model", "org/name", "main", "b.safetensors"),
			"https://huggingface.co/org/name/resolve/" + commit + "/a.safetensors"},
		{"ModelScope: as it is", "https://modelscope.cn/models/Qwen/Tiny/resolve/master/a.safetensors",
			RepoIdentity(ModelScope, "model", "Qwen/Tiny", "master", "a.safetensors"),
			"https://modelscope.cn/models/Qwen/Tiny/resolve/master/a.safetensors"},
		{"direct: as it is", "https://example.com/resolve/x/a.safetensors", DirectIdentity("https://example.com/resolve/x/a.safetensors"),
			"https://example.com/resolve/x/a.safetensors"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := RecordLink(tc.link, tc.identity); got != tc.want {
				t.Fatalf("RecordLink = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestFindPicksLinksOutOfText(t *testing.T) {
	text := `Grab these for the workflow:
1. The checkpoint (https://civitai.com/models/4384/dreamshaper?modelVersionId=128713), it's great.
2. Its LoRA: urn:air:sdxl:lora:civitai:328553@368189.
3. VAE at <https://huggingface.co/stabilityai/sdxl-vae/blob/main/sdxl_vae.safetensors>!
   Same one again: https://hf.co/stabilityai/sdxl-vae/resolve/main/sdxl_vae.safetensors?download=true;
stabilityai/stable-diffusion-xl-base-1.0
See [the upscaler](https://example.com/files/4x_ultrasharp.pth) and civitai.red/model-versions/128713, which is the first one.
Wikipedia: https://en.wikipedia.org/wiki/Diffusion_(model)), and "https://modelscope.cn/models/Qwen/Qwen-Image".
Broken: https://civitai.com/models/abc and modelgrimoire://add?url=https%3A%2F%2Fexample.com%2Fz.gguf
not/a link because it is prose, and example.com/x isn't one either.
`
	want := []string{
		"https://civitai.com/models/4384/dreamshaper?modelVersionId=128713",
		"urn:air:sdxl:lora:civitai:328553@368189",
		"https://huggingface.co/stabilityai/sdxl-vae/blob/main/sdxl_vae.safetensors",
		"stabilityai/stable-diffusion-xl-base-1.0",
		"https://example.com/files/4x_ultrasharp.pth",
		"https://en.wikipedia.org/wiki/Diffusion_(model)",
		"https://modelscope.cn/models/Qwen/Qwen-Image",
		"https://civitai.com/models/abc",
		"https://example.com/z.gguf",
	}
	var got []string
	var at []int
	var services []string
	found := Find(text)
	for _, f := range found {
		got, at, services = append(got, f.Link), append(at, f.Line), append(services, f.Service)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Find found\n%s\nwant\n%s", lines(got), lines(want))
	}
	if want := []int{2, 3, 4, 6, 7, 8, 8, 9, 9}; !slices.Equal(at, want) {
		t.Errorf("lines %v, want %v", at, want)
	}
	if want := []string{Civitai, Civitai, HuggingFace, HuggingFace, Direct, Direct, ModelScope, "", Direct}; !slices.Equal(services, want) {
		t.Errorf("services %q, want %q", services, want)
	}
	if k := found[0].Key; k == "" || k == found[0].Link {
		t.Errorf("a link's key is what it names, not the link: %q", k)
	}
	if k := found[7].Key; k != found[7].Link {
		t.Errorf("an unreadable link's key is the link: %q", k)
	}
	if got := Find(""); len(got) != 0 {
		t.Fatalf("Find in nothing: %v", got)
	}
}

func lines(s []string) string {
	out := ""
	for i, l := range s {
		out += strconv.Itoa(i+1) + ". " + l + "\n"
	}
	return out
}

func TestAddLinkReadsOnlyItsLink(t *testing.T) {
	for in, want := range map[string]string{
		"modelgrimoire://add?url=https%3A%2F%2Fcivitai.com%2Fmodels%2F4384": "https://civitai.com/models/4384",
		"modelgrimoire://add/?url=org/name":                                 "org/name",
		"MODELGRIMOIRE://ADD?url=https://x.example/a.gguf":                  "https://x.example/a.gguf",
		"modelgrimoire://add":                                               "",
		"modelgrimoire://remove?url=https://x.example/a":                    "",
		"https://example.com/add?url=https://x":                             "",
		"modelgrimoire:Add?url=h+000":                                       "", // a space: no link
	} {
		got, ok := AddLink(in)
		if got != want || ok != (want != "") {
			t.Errorf("AddLink(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
}

// The fuzz seeds are kept as files, one per link form, so they double as a
// list of the forms.
func TestFuzzSeedsCoverEveryForm(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "fuzz", "FuzzParse", "*"))
	if err != nil || len(files) < 20 {
		t.Fatalf("%d seed files, %v", len(files), err)
	}
	services := map[string]bool{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var link string
		if _, err := fmt.Sscanf(string(b), "go test fuzz v1\nstring(%q)", &link); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if r, err := ParseRef(link); err == nil {
			services[r.Service] = true
		}
	}
	for _, s := range []string{Civitai, HuggingFace, ModelScope, Direct} {
		if !services[s] {
			t.Errorf("no seed reads as a %s link", s)
		}
	}
}

// An identity's link reads back as the same file: what downloading a missing
// model again fetches.
func TestIdentityLinkReadsBack(t *testing.T) {
	for _, identity := range []string{
		CivitaiIdentity(128713, 93211),
		RepoIdentity(HuggingFace, "model", "moonlit/lake-lora", "main", "moonlit_lake.safetensors"),
		RepoIdentity(ModelScope, "model", "moonlit/lake-lora", "master", "loras/moonlit lake.safetensors"),
	} {
		r, err := ParseRef(IdentityLink(identity))
		if err != nil || RecordIdentity(r.Service, IdentityLink(identity), r.Civitai.Version, r.Civitai.File) != identity {
			t.Fatalf("%s: %s, %+v %v", identity, IdentityLink(identity), r, err)
		}
	}
	if got := IdentityLink(DirectIdentity("https://example.com/a.safetensors")); got != "https://example.com/a.safetensors" {
		t.Fatalf("a direct link: %q", got)
	}
	if IdentityLink(`{"service":"civitai","version":1}`) != "" || IdentityLink("not json") != "" {
		t.Fatal("a link for an identity that names no file")
	}
}

// A file's link made from its identity's parts reads back as the same file.
func TestHuggingFaceFileReadsBack(t *testing.T) {
	for _, tc := range []struct{ typ, repo, rev, path string }{
		{"model", "moonlit/lake-lora", "main", "moonlit_lake.safetensors"},
		{"dataset", "org/data", "refs/pr/3", "sub folder/a b.safetensors"},
	} {
		r, err := ParseRef(HuggingFaceFile(tc.typ, tc.repo, tc.rev, tc.path))
		if err != nil || r.Repo.Type != tc.typ || r.Repo.ID != tc.repo || r.Repo.Revision != tc.rev || r.Repo.Path != tc.path || r.Repo.Folder {
			t.Fatalf("%+v: %+v, %v", tc, r.Repo, err)
		}
	}
}
