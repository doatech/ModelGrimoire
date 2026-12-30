package modelscope

import (
	"slices"
	"strings"
	"testing"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/testserver"
	"github.com/doatech/modelgrimoire/internal/transfer"
)

type rig struct {
	ts   *testserver.Server
	svc  *Service
	qwen *testserver.File
}

func newRig(t *testing.T) *rig {
	t.Helper()
	ts := testserver.New()
	t.Cleanup(ts.Close)
	if err := ts.LoadAnswers("testdata/answers.json"); err != nil {
		t.Fatal(err)
	}
	r := &rig{ts: ts, qwen: ts.Add("qwen_tiny.safetensors", 3<<20)}
	opts := httpx.Options{RootCAs: ts.Certs()}
	r.svc = New(httpx.NewAPI(opts), httpx.NewTransfer(opts), Options{Base: ts.Service, Local: true})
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

func TestRepoAndFileLinksResolve(t *testing.T) {
	r := newRig(t)
	base := r.ts.Service
	for _, tc := range []struct {
		name, link string
		want       []string
	}{
		{"repo: several models, nothing ticked", base + "/models/Qwen/Tiny-Image", []string{".gitattributes", "README.md", "configuration.json",
			"qwen_tiny.safetensors", "vae/config.json", "vae/diffusion_pytorch_model.safetensors"}},
		{"its files page", base + "/models/Qwen/Tiny-Image/files", []string{".gitattributes", "README.md", "configuration.json",
			"qwen_tiny.safetensors", "vae/config.json", "vae/diffusion_pytorch_model.safetensors"}},
		{"a file", base + "/models/Qwen/Tiny-Image/file/view/master/qwen_tiny.safetensors", []string{"qwen_tiny.safetensors ✓"}},
		{"a file by resolve", base + "/models/Qwen/Tiny-Image/resolve/master/vae/config.json", []string{"config.json ✓"}},
		{"the API's link", base + "/api/v1/models/Qwen/Tiny-Image/repo?Revision=master&FilePath=qwen_tiny.safetensors", []string{"qwen_tiny.safetensors ✓"}},
		{"GGUF: one quantisation", "https://modelscope.cn/models/org/Tiny-GGUF", []string{"README.md", "Tiny-Q2_K.gguf", "Tiny-Q4_K_M.gguf ✓", "Tiny-Q8_0.gguf"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := r.svc.Resolve(t.Context(), tc.link)
			if err != nil {
				t.Fatal(err)
			}
			if n := names(got.Files); !slices.Equal(n, tc.want) {
				t.Fatalf("files %q\nwant  %q", n, tc.want)
			}
		})
	}
	got, err := r.svc.Resolve(t.Context(), base+"/models/Qwen/Tiny-Image/file/view/master/qwen_tiny.safetensors")
	if err != nil {
		t.Fatal(err)
	}
	f := got.Files[0]
	want := source.File{Identity: source.RepoIdentity("modelscope", "model", "Qwen/Tiny-Image", "master", "qwen_tiny.safetensors"),
		Link: base + "/models/Qwen/Tiny-Image/resolve/master/qwen_tiny.safetensors", Name: "qwen_tiny.safetensors",
		Size: 3 << 20, SHA256: r.qwen.SHA256(), Ranges: true, Host: "127.0.0.1", Local: true, Picked: true}
	if f != want {
		t.Fatalf("%+v\nwant\n%+v", f, want)
	}
	if a := got.About; a.Base != "Qwen/Qwen-Image" || a.Author != "Qwen" || a.ModelName != "Tiny-Image" || a.Text != "A small model." ||
		a.Page != base+"/models/Qwen/Tiny-Image" {
		t.Fatalf("about: %+v", a)
	}
}

func TestProbeAndLink(t *testing.T) {
	r := newRig(t)
	link := r.ts.Service + "/api/v1/models/Qwen/Tiny-Image/repo?FilePath=qwen_tiny.safetensors&Revision=master"
	p, err := r.svc.Probe(t.Context(), link)
	if err != nil || p.Size != 3<<20 || !p.Ranges || p.ETag != r.qwen.ETag() {
		t.Fatalf("Probe = %+v, %v", p, err)
	}
	// The API's form and the resolve form a file's own link takes, which
	// names the file without a query.
	for _, link := range []string{link, r.ts.Service + "/models/Qwen/Tiny-Image/resolve/master/qwen_tiny.safetensors"} {
		l, err := r.svc.Link(t.Context(), link)
		if err != nil || !strings.HasPrefix(l.URL, r.ts.CDN+"/qwen_tiny.safetensors?") {
			t.Fatalf("Link(%s) = %+v, %v", link, l, err)
		}
	}
	// A file ModelScope serves itself is its own link.
	own := r.ts.Service + "/api/v1/models/Qwen/Tiny-Image/repo?FilePath=configuration.json&Revision=master"
	if l, err := r.svc.Link(t.Context(), own); err != nil || l.URL != own {
		t.Fatalf("Link = %+v, %v", l, err)
	}
	if p, err := r.svc.Probe(t.Context(), own); err != nil || p.Size != 2 {
		t.Fatalf("Probe = %+v, %v", p, err)
	}
}

func TestRefusalsSayTheRightThing(t *testing.T) {
	r := newRig(t)
	for _, tc := range []struct {
		name, link string
		probe      bool
		code       apperr.Code
		says       string
	}{
		{"missing or private", "https://modelscope.cn/models/nobody/missing", false, source.CodeNoRepo, "It may be private"},
		{"refused", "https://modelscope.cn/models/org/locked", false, source.CodeDenied, "refused access to org/locked"},
		{"a missing file", "https://modelscope.cn/models/Qwen/Tiny-Image/file/view/master/nope.safetensors", false, source.CodeGone,
			"There's no nope.safetensors in Qwen/Tiny-Image"},
		{"a missing file, probed", "https://modelscope.cn/models/Qwen/Tiny-Image/resolve/master/nope.safetensors", true, source.CodeGone,
			"There's no nope.safetensors"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var err error
			if tc.probe {
				_, err = r.svc.Probe(t.Context(), tc.link)
			} else {
				_, err = r.svc.Resolve(t.Context(), tc.link)
			}
			if e := apperr.From(err); e.Code != tc.code || !strings.Contains(e.Message, tc.says) {
				t.Fatalf("got %s %q; want %s saying %q", e.Code, e.Message, tc.code, tc.says)
			}
			if !source.Final(err) && !transfer.Final(err) {
				t.Fatal("a refusal like this won't pass by itself")
			}
		})
	}
}
