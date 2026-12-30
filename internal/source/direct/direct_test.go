package direct

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/testserver"
)

func service(s *testserver.Server) *Service {
	return New(httpx.NewTransfer(httpx.Options{RootCAs: s.Certs()}), Options{})
}

// local is a probe's context for a download added as local, as the queue
// hands it: the test server is on this PC.
func local(t *testing.T) context.Context { return httpx.AllowLocal(t.Context()) }

func TestProbeReadsWhatTheServerSays(t *testing.T) {
	s := testserver.New()
	defer s.Close()
	f := s.Add("moonlit_lake_v3.safetensors", 3<<20)
	got, err := service(s).Probe(local(t), s.URL(f.Name))
	if err != nil {
		t.Fatal(err)
	}
	want := source.File{Identity: `{"url":"` + s.URL(f.Name) + `"}`, Link: s.URL(f.Name), Name: f.Name, Size: 3 << 20, SHA256: f.SHA256(),
		ETag: f.ETag(), Ranges: true, Host: "127.0.0.1", Local: true}
	if got != want {
		t.Fatalf("Probe = %+v\nwant  %+v", got, want)
	}
	if st := f.Stats(); st.Heads != 1 || len(st.Ranges) != 1 || st.Ranges[0] != "bytes=0-0" || st.Bytes > 1 {
		t.Fatalf("the probe asked %+v; want one HEAD and one byte", st)
	}
}

func TestProbeAnswers(t *testing.T) {
	for _, tc := range []struct {
		name  string
		set   func(*testserver.File)
		check func(*testing.T, source.File, error)
	}{
		{"ranges ignored", func(f *testserver.File) { f.Set(func(b *testserver.Behaviour) { b.NoRanges = true }) },
			func(t *testing.T, got source.File, err error) {
				if err != nil || got.Ranges || got.Size != 1000 {
					t.Fatalf("%+v %v", got, err)
				}
			}},
		{"no HEAD", func(f *testserver.File) { f.Set(func(b *testserver.Behaviour) { b.NoHead = true }) },
			func(t *testing.T, got source.File, err error) {
				if err != nil || !got.Ranges || got.Size != 1000 || got.Name == "" {
					t.Fatalf("%+v %v", got, err)
				}
			}},
		{"size unknown", func(f *testserver.File) { f.Set(func(b *testserver.Behaviour) { b.NoLength = true }) },
			func(t *testing.T, got source.File, err error) {
				if err != nil || got.Ranges || got.Size != -1 {
					t.Fatalf("%+v %v", got, err)
				}
			}},
		{"a web page", func(f *testserver.File) { f.Set(func(b *testserver.Behaviour) { b.HTML = true }) }, wantCode("web_page")},
		{"401", func(f *testserver.File) { f.Fail(1, testserver.Fault{Status: 401}) }, wantCode(source.CodeTokenNeeded)},
		{"403", func(f *testserver.File) { f.Fail(2, testserver.Fault{Status: 403}) }, wantCode("denied")},
		{"404", func(f *testserver.File) { f.Fail(1, testserver.Fault{Status: 404}) }, wantCode("gone")},
		{"503", func(f *testserver.File) { f.Fail(1, testserver.Fault{Status: 503}) }, wantCode(apperr.ServiceError)},
		{"a name from Content-Disposition", func(f *testserver.File) {
			f.Set(func(b *testserver.Behaviour) { b.Disposition = `attachment; filename="..\\..\\evil<1>.safetensors"` })
		}, func(t *testing.T, got source.File, err error) {
			if err != nil || got.Name != "evil_1_.safetensors" {
				t.Fatalf("name %q, %v", got.Name, err)
			}
		}},
		{"a UTF-8 name", func(f *testserver.File) {
			f.Set(func(b *testserver.Behaviour) { b.Disposition = `attachment; filename*=UTF-8''mod%C3%A8le%20CON.gguf` })
		}, func(t *testing.T, got source.File, err error) {
			if err != nil || got.Name != "modèle CON.gguf" {
				t.Fatalf("name %q, %v", got.Name, err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testserver.New()
			defer s.Close()
			f := s.Add("file.bin", 1000)
			tc.set(f)
			got, err := service(s).Probe(local(t), s.URL(f.Name))
			tc.check(t, got, err)
		})
	}
}

func wantCode(code apperr.Code) func(*testing.T, source.File, error) {
	return func(t *testing.T, _ source.File, err error) {
		t.Helper()
		if !apperr.Is(err, code) {
			t.Fatalf("err = %v, want %s", err, code)
		}
	}
}

func TestRedirectsAreFollowedToTheCDN(t *testing.T) {
	s := testserver.New()
	defer s.Close()
	f := s.Add("signed.gguf", 5000)
	svc := service(s)
	got, err := svc.Probe(local(t), s.ResolveURL(f.Name))
	if err != nil || got.Size != 5000 || !got.Ranges || got.Name != "signed.gguf" {
		t.Fatalf("Probe = %+v, %v", got, err)
	}
	link, err := svc.Link(local(t), s.ResolveURL(f.Name))
	if err != nil || !strings.HasPrefix(link.URL, s.CDN+"/signed.gguf?") {
		t.Fatalf("Link = %+v, %v", link, err)
	}
	// The identity is the link the person gave, not where it led.
	if got.Identity != source.DirectIdentity(mustParse(t, s.ResolveURL(f.Name)).String()) {
		t.Fatalf("identity %s", got.Identity)
	}
}

func TestPlainHTTPOnlyOnThePersonsNetwork(t *testing.T) {
	s := testserver.New()
	defer s.Close()
	f := s.Add("nas.safetensors", 10)
	svc := service(s)
	typed := source.Typed(t.Context())
	r, err := svc.Resolve(typed, s.Plain+"/"+f.Name)
	if err != nil || !r.Files[0].Local {
		t.Fatalf("a link to this PC: %+v, %v", r, err)
	}
	if _, err := svc.Probe(local(t), s.Plain+"/"+f.Name); err != nil {
		t.Fatalf("its download's next probe: %v", err)
	}
	if _, err := svc.Resolve(typed, "http://example.com/model.bin"); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("plain HTTP to a public host: %v", err)
	}
}

func TestAServerThatIsntThere(t *testing.T) {
	_, err := New(httpx.NewTransfer(httpx.Options{}), Options{}).Probe(local(t), "http://127.0.0.1:1/x.bin")
	if !apperr.Is(err, apperr.Unreachable) {
		t.Fatalf("err = %v", err)
	}
}

func TestResolveNamesOneFile(t *testing.T) {
	s := testserver.New()
	defer s.Close()
	f := s.Add("one.safetensors", 100)
	link := s.URL(f.Name) + "?token=hf_secretsecretsecret#frag"
	r, err := service(s).Resolve(source.Typed(t.Context()), link)
	if err != nil || r.Source != "direct" || r.Link != link || r.Title != "one.safetensors" || len(r.Files) != 1 {
		t.Fatalf("Resolve = %+v, %v", r, err)
	}
	if strings.Contains(r.Files[0].Identity, "#frag") {
		t.Fatal("the identity keeps the fragment")
	}
}

// A file a scan wouldn't list is refused as it is looked up, by the name the
// server gives it and, for a .bin, its size (docs/spec.md, § 5).
func TestResolveRefusesAFileThatIsntAModel(t *testing.T) {
	for _, tc := range []struct {
		name  string
		size  int64
		set   func(*testserver.Behaviour)
		model bool
	}{
		{"notes.txt", 100, nil, false},
		{"archive.zip", 2 << 20, nil, false},
		{"tokenizer.bin", 1000, nil, false},
		{"weights.bin", 2 << 20, nil, true},
		{"weights.bin", 1000, func(b *testserver.Behaviour) { b.NoLength = true }, true}, // its name alone says
		{"Model.SafeTensors", 100, nil, true},
		{"download", 100, func(b *testserver.Behaviour) { b.Disposition = `attachment; filename="lake.gguf"` }, true},
		{"lake.safetensors", 100, func(b *testserver.Behaviour) { b.Disposition = `attachment; filename="lake.html"` }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testserver.New()
			defer s.Close()
			f := s.Add(tc.name, tc.size)
			if tc.set != nil {
				f.Set(tc.set)
			}
			_, err := service(s).Resolve(source.Typed(t.Context()), s.URL(f.Name))
			if tc.model && err != nil || !tc.model && !apperr.Is(err, source.CodeNotAModel) {
				t.Fatalf("Resolve: %v", err)
			}
		})
	}
}

func mustParse(t *testing.T, link string) *url.URL {
	t.Helper()
	u, err := source.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// A link the person didn't type reaches no address on their own network,
// nor plain HTTP, by what its host resolves to: the request is never sent.
func TestALinkNotTypedReachesNoLocalAddress(t *testing.T) {
	s := testserver.New()
	defer s.Close()
	f := s.Add("moon.safetensors", 1000)
	svc := service(s)
	if _, err := svc.Resolve(source.Typed(t.Context()), s.URL(f.Name)); err != nil {
		t.Fatalf("typed by the person: %v", err)
	}
	asked := f.Stats().Requests
	for _, link := range []string{s.URL(f.Name), strings.Replace(s.URL(f.Name), "127.0.0.1", "localhost", 1), "http://files.example/moon.safetensors"} {
		if _, err := svc.Resolve(t.Context(), link); !apperr.Is(err, source.CodeDenied) {
			t.Errorf("Resolve(%s) = %v, want it denied", link, err)
		}
	}
	if n := f.Stats().Requests; n != asked {
		t.Fatalf("the server was sent %d requests for links nobody typed", n-asked)
	}
}

// A download added as public keeps that answer: when its name leads into
// the person's network by its next probe or fresh link (DNS rebinding), no
// connection is made there, nor over plain HTTP. A queued download is told
// both ways on (add_again); a look-up, with no download yet, is refused
// plainly.
func TestADownloadAddedAsPublicReachesNoLocalAddress(t *testing.T) {
	s := testserver.New()
	defer s.Close()
	f := s.Add("moon.safetensors", 1000)
	svc := service(s)
	queued := source.Queued(t.Context())
	for _, link := range []string{strings.Replace(s.URL(f.Name), "127.0.0.1", "localhost", 1), s.URL(f.Name)} {
		if _, err := svc.Probe(queued, link); !apperr.Is(err, source.CodeAddAgain) || apperr.From(err).Message != MovedIn {
			t.Errorf("Probe(%s) = %v, want add_again", link, err)
		}
		if _, err := svc.Link(queued, link); !apperr.Is(err, source.CodeAddAgain) {
			t.Errorf("Link(%s) = %v, want add_again", link, err)
		}
		if _, err := svc.Link(t.Context(), link); !apperr.Is(err, source.CodeDenied) || apperr.Is(err, source.CodeAddAgain) {
			t.Errorf("Link(%s) at a look-up = %v, want a plain denied", link, err)
		}
	}
	if _, err := svc.Probe(queued, s.Plain+"/"+f.Name); !apperr.Is(err, source.CodeDenied) {
		t.Errorf("plain HTTP: %v, want it denied", err)
	}
	if n := f.Stats().Requests; n != 0 {
		t.Fatalf("the server was sent %d requests", n)
	}
}

// A download added as local whose name has no address on the person's
// network by its next probe reaches nothing outside it, and says what to do.
func TestADownloadAddedAsLocalReachesNothingOutside(t *testing.T) {
	var dialled []string
	opts := httpx.Options{
		Lookup: func(context.Context, string, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("2606:4700:4700::1111")}, nil
		},
		Dial: func(_ context.Context, _, addr string) (net.Conn, error) {
			dialled = append(dialled, addr)
			return nil, errors.New("dialled")
		},
	}
	svc := New(httpx.NewTransfer(opts), Options{Lookup: opts.Lookup})
	for _, link := range []string{"http://nas.test:5000/moon.safetensors", "https://nas.test/moon.safetensors"} {
		_, err := svc.Probe(source.Queued(local(t)), link)
		if !apperr.Is(err, source.CodeAddAgain) || !strings.Contains(apperr.From(err).Message, "now leads outside it") {
			t.Errorf("Probe(%s) = %v", link, err)
		}
	}
	if len(dialled) != 0 {
		t.Fatalf("dialled %v", dialled)
	}
}

// A download added as public never goes over plain HTTP, even to a public
// address: nothing is dialled.
func TestADownloadAddedAsPublicNeverGoesOverPlainHTTP(t *testing.T) {
	var dialled []string
	opts := httpx.Options{
		Proxy: func(*http.Request) (*url.URL, error) { return nil, nil },
		Lookup: func(context.Context, string, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("93.184.215.14")}, nil
		},
		Dial: func(_ context.Context, _, addr string) (net.Conn, error) {
			dialled = append(dialled, addr)
			return nil, errors.New("dialled")
		},
	}
	svc := New(httpx.NewTransfer(opts), Options{Lookup: opts.Lookup})
	if _, err := svc.Probe(t.Context(), "http://files.example.com/moon.safetensors"); !apperr.Is(err, source.CodeDenied) {
		t.Errorf("Probe = %v, want it denied", err)
	}
	if _, err := svc.Link(t.Context(), "http://files.example.com/moon.safetensors"); !apperr.Is(err, source.CodeDenied) {
		t.Errorf("Link = %v, want it denied", err)
	}
	if len(dialled) != 0 {
		t.Fatalf("dialled %v", dialled)
	}
}

// A download added as public whose link redirects into the person's network
// is refused, plainly: adding its link again would be refused the same way,
// so it isn't told to (source.CodeAddAgain is for a link's own host).
func TestARedirectIntoThePersonsNetworkIsAPlainRefusal(t *testing.T) {
	s := testserver.New()
	defer s.Close()
	f := s.Add("signed.gguf", 5000)
	at, _ := url.Parse(s.ResolveURL(f.Name))
	opts := httpx.Options{
		RootCAs: s.Certs(),
		Proxy:   func(*http.Request) (*url.URL, error) { return nil, nil },
		Lookup: func(context.Context, string, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("93.184.215.14")}, nil
		},
		// The public address stands for the service's server.
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, at.Host)
		},
	}
	svc := New(httpx.NewTransfer(opts), Options{Lookup: opts.Lookup})
	link := "https://files.example.com:" + at.Port() + at.Path
	_, err := svc.Probe(t.Context(), link)
	if !apperr.Is(err, source.CodeDenied) || apperr.Is(err, source.CodeAddAgain) {
		t.Fatalf("Probe = %v, want a plain denied", err)
	}
	if _, err := svc.Link(t.Context(), link); !apperr.Is(err, source.CodeDenied) || apperr.Is(err, source.CodeAddAgain) {
		t.Fatalf("Link = %v, want a plain denied", err)
	}
}

// A download added as local whose link redirects out of the person's
// network is refused plainly, though its host is still theirs: adding it
// again would be refused the same way. Nothing outside is dialled.
func TestALocalRedirectOutOfTheNetworkIsAPlainRefusal(t *testing.T) {
	nas := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://cdn.example.com/moon.safetensors", http.StatusFound)
	}))
	defer nas.Close()
	at, _ := url.Parse(nas.URL)
	var dialled []string
	opts := httpx.Options{
		Proxy: func(*http.Request) (*url.URL, error) { return nil, nil },
		Lookup: func(_ context.Context, _, host string) ([]netip.Addr, error) {
			if host == "nas.test" {
				return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
			}
			return []netip.Addr{netip.MustParseAddr("93.184.215.14")}, nil
		},
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			dialled = append(dialled, addr)
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
	}
	svc := New(httpx.NewTransfer(opts), Options{Lookup: opts.Lookup})
	_, err := svc.Link(source.Queued(local(t)), "http://nas.test:"+at.Port()+"/moon.safetensors")
	if !apperr.Is(err, source.CodeDenied) || apperr.Is(err, source.CodeAddAgain) {
		t.Fatalf("Link = %v, want a plain denied", err)
	}
	if !slices.Equal(dialled, []string{"127.0.0.1:" + at.Port()}) {
		t.Fatalf("dialled %v", dialled)
	}
}
