package previews

import (
	"context"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/httpx"
)

func TestAllowed(t *testing.T) {
	for host, want := range map[string]bool{
		"image.civitai.com":          true,
		"civitai.com":                true,
		"civitai.red":                true,
		"cdn-uploads.huggingface.co": true,
		"huggingface.co":             true,
		"cas-bridge.xethub.hf.co":    true,
		"resouces.modelscope.cn":     true,
		"www.modelscope.ai":          true,
		"IMAGE.CIVITAI.COM.":         true,
		"civitai.com.evil.example":   false,
		"evilcivitai.com":            false,
		"hf.co.uk":                   false,
		"example.com":                false,
		"127.0.0.1":                  false,
		"":                           false,
	} {
		if got := Allowed(host); got != want {
			t.Errorf("Allowed(%q) = %v, want %v", host, got, want)
		}
	}
}

// local allows only the test server, which listens on 127.0.0.1.
func local(host string) bool { return host == "127.0.0.1" }

// picServer serves pictures on paths of its own, counting requests.
func picServer(t *testing.T) (*httptest.Server, *Cache, *atomic.Int32) {
	t.Helper()
	var n atomic.Int32
	big := append([]byte(pngHead), make([]byte, MaxSize)...)
	away := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("a host not allowed was asked")
	}))
	t.Cleanup(away.Close)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		switch r.URL.Path {
		case "/a.webp":
			w.Header().Set("Content-Type", "text/plain") // the server's type is never trusted
			io.WriteString(w, webpHead+"rest")
		case "/clip":
			io.WriteString(w, mp4Head)
		case "/hop":
			http.Redirect(w, r, "/a.webp", http.StatusFound)
		case "/away":
			http.Redirect(w, r, strings.Replace(away.URL, "127.0.0.1", "localhost", 1)+"/x.png", http.StatusFound)
		case "/page.png":
			w.Header().Set("Content-Type", "image/png")
			io.WriteString(w, "<!doctype html><title>Sign in</title>")
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, "<!doctype html><title>Sign in</title>")
		case "/x.svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			io.WriteString(w, `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
		case "/x.zip":
			io.WriteString(w, "PK\x03\x04\x14\x00\x00\x00")
		case "/big.png":
			w.Write(big)
		case "/gone.png":
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	c := New(t.TempDir(), httpx.NewMedia(httpx.Options{RootCAs: pool}, local), Options{Allowed: local})
	return srv, c, &n
}

func ctx(t *testing.T) context.Context { return httpx.AllowLocal(t.Context()) }

func cached(t *testing.T, c *Cache) []string {
	t.Helper()
	entries, err := os.ReadDir(c.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestFetchKeepsAPictureAndHitsTheCacheAfter(t *testing.T) {
	srv, c, n := picServer(t)
	link := srv.URL + "/a.webp"
	p, err := c.Fetch(ctx(t), link)
	if err != nil {
		t.Fatal(err)
	}
	want := Picture{Key: Key(link), Type: "image/webp", Ext: ".webp", Size: int64(len(webpHead) + 4)}
	if p != want {
		t.Fatalf("picture = %+v, want %+v", p, want)
	}
	if got := cached(t, c); len(got) != 1 || got[0] != p.Key+".webp" {
		t.Fatalf("cache holds %q", got)
	}
	// A second fetch, even through another Cache on the same folder, asks no one.
	again := New(c.dir, c.client, Options{Allowed: local})
	if p2, err := again.Fetch(ctx(t), link); err != nil || p2 != want {
		t.Fatalf("second fetch = %+v, %v", p2, err)
	}
	if n.Load() != 1 {
		t.Fatalf("%d requests, want 1", n.Load())
	}
}

func TestFetchFollowsARedirectOnAnAllowedHost(t *testing.T) {
	srv, c, _ := picServer(t)
	p, err := c.Fetch(ctx(t), srv.URL+"/hop")
	if err != nil || p.Type != "image/webp" || p.Key != Key(srv.URL+"/hop") {
		t.Fatalf("picture = %+v, %v", p, err)
	}
	if p, err := c.Fetch(ctx(t), srv.URL+"/clip"); err != nil || p.Type != "video/mp4" || p.Ext != ".mp4" {
		t.Fatalf("video = %+v, %v", p, err)
	}
}

func TestFetchRefuses(t *testing.T) {
	srv, c, n := picServer(t)
	cases := []struct {
		name, link string
		code       apperr.Code
		asked      bool
	}{
		{"a host not on the list", "https://example.com/x.png", codeHostNotAllowed, false},
		{"plain http", "http://127.0.0.1/x.png", codeHostNotAllowed, false},
		{"a user name", strings.Replace(srv.URL, "https://", "https://me@", 1) + "/a.webp", codeHostNotAllowed, false},
		{"not a link", "https://%zz", codeHostNotAllowed, false},
		{"a redirect to a host not on the list", srv.URL + "/away", apperr.ServiceError, true},
		{"a web page sent as a png", srv.URL + "/page.png", codeNotPicture, true},
		{"a web page", srv.URL + "/page", codeNotPicture, true},
		{"svg", srv.URL + "/x.svg", codeNotPicture, true},
		{"a zip", srv.URL + "/x.zip", codeNotPicture, true},
		{"a picture over 24 MiB", srv.URL + "/big.png", apperr.TooLarge, true},
		{"a missing picture", srv.URL + "/gone.png", apperr.ServiceError, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := n.Load()
			_, err := c.Fetch(ctx(t), tc.link)
			if !apperr.Is(err, tc.code) {
				t.Fatalf("err = %v, want %s", err, tc.code)
			}
			if asked := n.Load() != before; asked != tc.asked {
				t.Fatalf("asked the server: %v, want %v", asked, tc.asked)
			}
		})
	}
	// Nothing kept, not even a temporary file.
	if got := cached(t, c); len(got) != 0 {
		t.Fatalf("refused pictures left %q in the cache", got)
	}
}

func TestFetchWithTheRealRuleRefusesLocalHosts(t *testing.T) {
	srv, c, n := picServer(t)
	c = New(c.dir, c.client, Options{})
	if _, err := c.Fetch(ctx(t), srv.URL+"/a.webp"); !apperr.Is(err, codeHostNotAllowed) {
		t.Fatalf("err = %v", err)
	}
	if n.Load() != 0 {
		t.Fatal("the server was asked")
	}
}

func TestFetchUnreachable(t *testing.T) {
	_, c, _ := picServer(t)
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	link := srv.URL + "/a.png"
	srv.Close()
	if _, err := c.Fetch(ctx(t), link); !apperr.Is(err, apperr.Unreachable) {
		t.Fatalf("err = %v", err)
	}
}

func TestOpenServesTheDetectedType(t *testing.T) {
	srv, c, _ := picServer(t)
	for _, path := range []string{"/a.webp", "/clip"} {
		p, err := c.Fetch(ctx(t), srv.URL+path)
		if err != nil {
			t.Fatal(err)
		}
		f, typ, err := c.Open(p.Key)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(f)
		f.Close()
		if typ != p.Type || int64(len(b)) != p.Size {
			t.Fatalf("%s: opened %s, %d bytes; fetched %+v", path, typ, len(b), p)
		}
	}
}

func TestOpenRefusesBadKeys(t *testing.T) {
	srv, c, _ := picServer(t)
	p, err := c.Fetch(ctx(t), srv.URL+"/a.webp")
	if err != nil {
		t.Fatal(err)
	}
	// Something beside the cache that a bad key might reach.
	if err := os.WriteFile(filepath.Join(filepath.Dir(c.dir), "x.png"), []byte(pngHead), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, key string
		code      apperr.Code
	}{
		{"empty", "", apperr.Invalid},
		{"a path out", "../x", apperr.Invalid},
		{"a path out at the right length", "../x" + strings.Repeat("0", 60), apperr.Invalid},
		{"too short", p.Key[:63], apperr.Invalid},
		{"too long", p.Key + "0", apperr.Invalid},
		{"upper case", strings.ToUpper(p.Key), apperr.Invalid},
		{"with its extension", p.Key + ".webp", apperr.Invalid},
		{"not hex", strings.Repeat("g", 64), apperr.Invalid},
		{"a separator", p.Key[:32] + "/" + p.Key[33:], apperr.Invalid},
		{"not cached", Key("https://image.civitai.com/other.png"), apperr.NotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, _, err := c.Open(tc.key)
			if f != nil {
				f.Close()
			}
			if !apperr.Is(err, tc.code) {
				t.Fatalf("err = %v, want %s", err, tc.code)
			}
		})
	}
}
