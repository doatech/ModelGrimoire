package source

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/doatech/modelgrimoire/internal/apperr"
)

func TestParseTakesOnlyLinks(t *testing.T) {
	for _, tc := range []struct {
		link, want string // want "" when refused
	}{
		{"https://example.com/model.safetensors", "https://example.com/model.safetensors"},
		{"  https://example.com/a?b=c#top  ", "https://example.com/a?b=c"},
		{"http://192.168.1.20/models/x.gguf", "http://192.168.1.20/models/x.gguf"},
		{"", ""},
		{"example.com/model.bin", ""},
		{"ftp://example.com/x", ""},
		{"file:///C:/Windows/win.ini", ""},
		{"javascript:alert(1)", ""},
		{"https:///no-host", ""},
		{"https://user:pass@example.com/x", ""},
		{"https://example.com/a b", ""},
		{"https://example.com/a\nb", ""},
		{"https://example.com/" + strings.Repeat("a", 9000), ""},
	} {
		u, err := Parse(tc.link)
		switch {
		case tc.want == "" && err == nil:
			t.Errorf("Parse(%q) took it: %s", tc.link, u)
		case tc.want != "" && (err != nil || u.String() != tc.want):
			t.Errorf("Parse(%q) = %v, %v; want %s", tc.link, u, err, tc.want)
		case err != nil && !apperr.Is(err, apperr.Invalid):
			t.Errorf("Parse(%q): %v, want invalid", tc.link, err)
		}
	}
}

// FuzzParse runs every link form (seeds in testdata/fuzz/FuzzParse) through
// Parse and ParseRef, and the text around them through Find.
func FuzzParse(f *testing.F) {
	for _, s := range []string{"https://example.com/model.safetensors?x=1", "http://10.0.0.2/a", "hf.co/org/name", "https://a@b/c", "https://[::1]:8/x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, link string) {
		if u, err := Parse(link); err == nil {
			if (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
				t.Fatalf("Parse(%q) took %#v", link, u)
			}
			if strings.ContainsFunc(u.String(), func(r rune) bool { return r <= ' ' || r == 0x7f }) {
				t.Fatalf("Parse(%q) answers a link with spaces: %q", link, u)
			}
		}
		if r, err := ParseRef(link); err == nil {
			checkRef(t, link, r)
		}
		for _, f := range Find(link) {
			if l := f.Link; l == "" || f.Line != 1 && !strings.Contains(link, "\n") || strings.ContainsFunc(l, func(r rune) bool { return r <= ' ' }) {
				t.Fatalf("Find(%q) found %q", link, l)
			}
		}
	})
}

// checkRef holds what every reference read from a link must be.
func checkRef(t *testing.T, link string, r Ref) {
	t.Helper()
	switch r.Service {
	case Civitai:
		c := r.Civitai
		if c.Model < 0 || c.Version < 0 || c.File < 0 || c.Model == 0 && c.Version == 0 {
			t.Fatalf("ParseRef(%q) = %+v", link, c)
		}
	case HuggingFace, ModelScope:
		p := r.Repo
		if !bareRepo.MatchString(p.ID) || !RepoPath(p.Revision) || p.Path != "" && !RepoPath(p.Path) || !p.Folder && p.Path == "" {
			t.Fatalf("ParseRef(%q) = %+v", link, p)
		}
	case Direct:
		if r.URL == nil || r.URL.Hostname() == "" || r.URL.User != nil {
			t.Fatalf("ParseRef(%q) = %+v", link, r.URL)
		}
	default:
		t.Fatalf("ParseRef(%q) names no service: %+v", link, r)
	}
	if r.Key() == "" {
		t.Fatalf("ParseRef(%q) has no key", link)
	}
}

type fake struct {
	name string
}

func (f fake) Name() string                                { return f.name }
func (f fake) Probe(context.Context, string) (File, error) { return File{}, nil }
func (f fake) Link(context.Context, string) (Link, error)  { return Link{}, nil }
func (f fake) Resolve(_ context.Context, link string) (Resolved, error) {
	return Resolved{Source: f.name, Link: link}, nil
}

func TestALinkGoesToItsService(t *testing.T) {
	r := New(fake{name: "civitai"}, fake{name: "direct"})
	for link, want := range map[string]string{"https://civitai.com/models/1": "civitai", "https://cdn.example/x.bin": "direct"} {
		got, err := r.Resolve(t.Context(), " "+link+" ")
		if err != nil || got.Source != want || got.Link != link {
			t.Errorf("Resolve(%q) = %+v, %v; want %s", link, got, err, want)
		}
	}
	if s, err := r.Named("civitai"); err != nil || s.Name() != "civitai" {
		t.Fatalf("Named = %v, %v", s, err)
	}
	if _, err := r.Named("modelscope"); !apperr.Is(err, CodeBadLink) || !Final(err) {
		t.Fatalf("an unknown service: %v", err)
	}
	if _, err := New().For("https://x/y"); !apperr.Is(err, CodeBadLink) {
		t.Fatalf("no service: %v", err)
	}
	if _, err := r.For("https://civitai.com/models/abc"); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("a bad Civitai link: %v", err)
	}
}

type owner struct {
	fake
	host string
}

func (o owner) Owns(u *url.URL) bool { return u.Host == o.host }

func TestAServiceCanOwnItsHost(t *testing.T) {
	r := New(owner{fake{"huggingface"}, "127.0.0.1:8443"}, fake{"direct"})
	for link, want := range map[string]string{
		"https://127.0.0.1:8443/org/name":   "huggingface",
		"https://127.0.0.1:9999/org/name":   "direct",
		"https://huggingface.co/org/name":   "huggingface",
		"https://example.com/m.safetensors": "direct",
	} {
		if s, err := r.For(link); err != nil || s.Name() != want {
			t.Errorf("For(%q) = %v, %v; want %s", link, s, err, want)
		}
	}
}
