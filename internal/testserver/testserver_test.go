package testserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/httpx"
)

func client(s *Server) *http.Client {
	return httpx.NewTransfer(httpx.Options{RootCAs: s.Certs()})
}

func get(t *testing.T, s *Server, method, url string, header ...string) (*http.Response, []byte, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(httpx.AllowLocal(context.Background()), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := client(s).Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return resp, body, err
}

func TestServesAFileAndItsRanges(t *testing.T) {
	s := New()
	defer s.Close()
	f := s.Add("model.safetensors", 3<<20+5)

	resp, whole, err := get(t, s, "GET", s.URL(f.Name))
	if err != nil || resp.StatusCode != 200 || int64(len(whole)) != f.Size() {
		t.Fatalf("whole file: %v %v, %d bytes", resp.Status, err, len(whole))
	}
	sum := sha256.Sum256(whole)
	if got := hex.EncodeToString(sum[:]); got != f.SHA256() || resp.Header.Get("X-Linked-Etag") != `"`+got+`"` {
		t.Fatalf("SHA256 %s, file says %s, header %s", got, f.SHA256(), resp.Header.Get("X-Linked-Etag"))
	}
	name := filepath.Join(t.TempDir(), "copy")
	if err := os.WriteFile(name, whole, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.Verify(name); err != nil {
		t.Fatal(err)
	}
	whole[12345] ^= 1
	os.WriteFile(name, whole, 0o600)
	if err := f.Verify(name); err == nil || !strings.Contains(err.Error(), "12345") {
		t.Fatalf("Verify of a changed copy: %v", err)
	}
	whole[12345] ^= 1

	for _, rg := range []struct {
		header     string
		start, end int
	}{{"bytes=0-0", 0, 1}, {"bytes=100-199", 100, 200}, {"bytes=3145000-", 3145000, len(whole)}, {"bytes=7-9999999999", 7, len(whole)}} {
		resp, part, err := get(t, s, "GET", s.URL(f.Name), "Range", rg.header)
		if err != nil || resp.StatusCode != 206 {
			t.Fatalf("%s: %v %v", rg.header, resp.Status, err)
		}
		if !bytes.Equal(part, whole[rg.start:rg.end]) {
			t.Fatalf("%s: wrong bytes", rg.header)
		}
		want := "bytes " + strconv.Itoa(rg.start) + "-" + strconv.Itoa(rg.end-1) + "/" + strconv.Itoa(len(whole))
		if got := resp.Header.Get("Content-Range"); got != want {
			t.Fatalf("%s: Content-Range %q, want %q", rg.header, got, want)
		}
	}
	resp, _, _ = get(t, s, "GET", s.URL(f.Name), "Range", "bytes=9999999-")
	if resp.StatusCode != 416 {
		t.Fatalf("a range past the end: %s, want 416", resp.Status)
	}
	if st := f.Stats(); st.Requests != 6 || st.Ranges[1] != "bytes=0-0" || st.Bytes < int64(len(whole)) {
		t.Fatalf("stats %+v", st)
	}
}

func TestIfRangeAfterAChangeGivesTheWholeFile(t *testing.T) {
	s := New()
	defer s.Close()
	f := s.Add("a.bin", 1000)
	old := f.ETag()
	f.Change(2000)
	if f.ETag() == old || f.Size() != 2000 {
		t.Fatal("Change kept the ETag or size")
	}
	resp, body, err := get(t, s, "GET", s.URL(f.Name), "Range", "bytes=10-19", "If-Range", old)
	if err != nil || resp.StatusCode != 200 || len(body) != 2000 {
		t.Fatalf("If-Range with an old ETag: %v %v, %d bytes", resp.Status, err, len(body))
	}
}

func TestMisbehaviours(t *testing.T) {
	s := New()
	defer s.Close()
	for _, tc := range []struct {
		name   string
		set    func(*Behaviour)
		fault  *Fault
		method string
		header []string
		check  func(t *testing.T, resp *http.Response, body []byte, err error)
	}{
		{"ranges ignored", func(b *Behaviour) { b.NoRanges = true }, nil, "GET", []string{"Range", "bytes=10-19"},
			func(t *testing.T, resp *http.Response, body []byte, err error) {
				if resp.StatusCode != 200 || len(body) != 1<<20 || resp.Header.Get("Accept-Ranges") != "" {
					t.Fatalf("%s, %d bytes", resp.Status, len(body))
				}
			}},
		{"size unknown", func(b *Behaviour) { b.NoLength = true }, nil, "GET", nil,
			func(t *testing.T, resp *http.Response, body []byte, err error) {
				if resp.ContentLength != -1 || len(body) != 1<<20 {
					t.Fatalf("length %d, %d bytes", resp.ContentLength, len(body))
				}
			}},
		{"login page", func(b *Behaviour) { b.HTML = true }, nil, "GET", nil,
			func(t *testing.T, resp *http.Response, body []byte, err error) {
				if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
					t.Fatalf("Content-Type %q", resp.Header.Get("Content-Type"))
				}
			}},
		{"wrong start", func(b *Behaviour) { b.WrongStart = true }, nil, "GET", []string{"Range", "bytes=10-19"},
			func(t *testing.T, resp *http.Response, body []byte, err error) {
				if got := resp.Header.Get("Content-Range"); resp.StatusCode != 206 || !strings.HasPrefix(got, "bytes 11-") {
					t.Fatalf("%s %q", resp.Status, got)
				}
			}},
		{"no HEAD", func(b *Behaviour) { b.NoHead = true }, nil, "HEAD", nil,
			func(t *testing.T, resp *http.Response, body []byte, err error) {
				if resp.StatusCode != 403 {
					t.Fatal(resp.Status)
				}
			}},
		{"429 with Retry-After", nil, &Fault{Status: 429, Header: map[string]string{"Retry-After": "7"}}, "GET", nil,
			func(t *testing.T, resp *http.Response, body []byte, err error) {
				if resp.StatusCode != 429 || resp.Header.Get("Retry-After") != "7" {
					t.Fatal(resp.Status, resp.Header)
				}
			}},
		{"dropped", func(b *Behaviour) { b.DropAfter = 100 << 10 }, nil, "GET", nil,
			func(t *testing.T, resp *http.Response, body []byte, err error) {
				if err == nil || len(body) != 100<<10 {
					t.Fatalf("%v after %d bytes", err, len(body))
				}
			}},
		{"stalled", func(b *Behaviour) { b.StallAfter = 10 << 10 }, nil, "GET", nil,
			func(t *testing.T, resp *http.Response, body []byte, err error) {
				if !errors.Is(err, context.DeadlineExceeded) || len(body) != 10<<10 {
					t.Fatalf("%v after %d bytes", err, len(body))
				}
			}},
		{"corrupt", func(b *Behaviour) { b.CorruptAt = 500 }, nil, "GET", nil,
			func(t *testing.T, resp *http.Response, body []byte, err error) {
				sum := sha256.Sum256(body)
				if resp.StatusCode != 200 || hex.EncodeToString(sum[:]) == strings.Trim(resp.Header.Get("X-Linked-Etag"), `"`) {
					t.Fatal("a corrupt file has the right hash")
				}
			}},
		{"rate", func(b *Behaviour) { b.Rate = 4 << 20 }, nil, "GET", nil,
			func(t *testing.T, resp *http.Response, body []byte, err error) {
				// 1 MiB at 4 MiB/s; checked loosely, it's a sleep.
				if len(body) != 1<<20 {
					t.Fatalf("%d bytes", len(body))
				}
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := s.Add(strings.ReplaceAll(tc.name, " ", "-"), 1<<20)
			if tc.set != nil {
				f.Set(tc.set)
			}
			if tc.fault != nil {
				f.Fail(1, *tc.fault)
			}
			timeout := 5 * time.Second
			if tc.name == "stalled" {
				timeout = 300 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(httpx.AllowLocal(context.Background()), timeout)
			defer cancel()
			req, _ := http.NewRequestWithContext(ctx, tc.method, s.URL(f.Name), nil)
			for i := 0; i+1 < len(tc.header); i += 2 {
				req.Header.Set(tc.header[i], tc.header[i+1])
			}
			began := time.Now()
			resp, err := client(s).Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			tc.check(t, resp, body, err)
			if tc.name == "rate" && time.Since(began) < 200*time.Millisecond {
				t.Fatalf("1 MiB at 4 MiB/s took %v", time.Since(began))
			}
		})
	}
}

func TestSignedLinks(t *testing.T) {
	for _, style := range []SignStyle{AmzStyle, ExpiresStyle, ExpStyle, SEStyle} {
		t.Run(strconv.Itoa(int(style)), func(t *testing.T) {
			s := New()
			defer s.Close()
			f := s.Add("model.gguf", 1000)
			s.SignLinks(style, time.Minute)

			// The service redirects to the CDN, another origin.
			req, _ := http.NewRequestWithContext(httpx.AllowLocal(context.Background()), "GET", s.ResolveURL(f.Name), nil)
			resp, err := client(s).Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			link := resp.Header.Get("Location")
			if resp.StatusCode != 302 || !strings.HasPrefix(link, s.CDN+"/model.gguf?") {
				t.Fatalf("resolve: %s to %q", resp.Status, link)
			}
			if resp, body, err := get(t, s, "GET", link); err != nil || resp.StatusCode != 200 || len(body) != 1000 {
				t.Fatalf("signed link: %v %v", resp.Status, err)
			}
			changed := link[:len(link)-1] + map[bool]string{true: "1", false: "0"}[link[len(link)-1] == '0']
			if resp, _, _ := get(t, s, "GET", changed); resp.StatusCode != 403 {
				t.Fatalf("a changed signature: %s", resp.Status)
			}
			if resp, _, _ := get(t, s, "GET", s.Sign(f.Name, time.Now().Add(-2*time.Minute))); resp.StatusCode != 403 {
				t.Fatalf("an expired link: %s", resp.Status)
			}
			if resp, _, _ := get(t, s, "GET", s.CDN+"/model.gguf"); resp.StatusCode != 403 {
				t.Fatalf("an unsigned link: %s", resp.Status)
			}
		})
	}
}

func TestRequireTokenAndRequestsSeen(t *testing.T) {
	s := New()
	defer s.Close()
	f := s.Add("m.bin", 10)
	s.RequireToken("t0ken")
	if resp, _, _ := get(t, s, "GET", s.ResolveURL(f.Name)); resp.StatusCode != 401 {
		t.Fatalf("without a token: %s", resp.Status)
	}
	if resp, _, err := get(t, s, "GET", s.ResolveURL(f.Name), "Authorization", "Bearer t0ken"); err != nil || resp.StatusCode != 302 {
		t.Fatalf("with the token: %v %v", resp.Status, err)
	}
	reqs := s.Requests()
	if len(reqs) != 2 || reqs[1].Origin != "service" || reqs[1].Header.Get("Authorization") != "Bearer t0ken" || reqs[1].Status != 302 {
		t.Fatalf("requests %+v", reqs)
	}
	if resp, _, err := get(t, s, "GET", s.Plain+"/m.bin"); err != nil || resp.StatusCode != 200 {
		t.Fatalf("plain: %v %v", resp.Status, err)
	}
}

func TestCountsConnectionsAtOnce(t *testing.T) {
	s := New()
	defer s.Close()
	f := s.Add("slow.bin", 256<<10)
	f.Set(func(b *Behaviour) { b.Rate = 1 << 20 })
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() { get(t, s, "GET", s.URL(f.Name)) })
	}
	wg.Wait()
	if st := f.Stats(); st.MaxConns != 4 || st.Active != 0 {
		t.Fatalf("stats %+v", st)
	}
}

func TestFillAnyRange(t *testing.T) {
	whole := make([]byte, 100)
	Fill(42, 0, whole)
	for start := range 20 {
		for end := start; end < 40; end++ {
			p := make([]byte, end-start)
			Fill(42, int64(start), p)
			if !bytes.Equal(p, whole[start:end]) {
				t.Fatalf("Fill(%d, %d) differs", start, end)
			}
		}
	}
}

// BenchmarkServe measures how fast the server serves, so it is known never to
// limit a throughput test.
func BenchmarkServe(b *testing.B) {
	s := New()
	defer s.Close()
	const size = 256 << 20
	f := s.Add("big.bin", size)
	c := httpx.NewTransfer(httpx.Options{})
	buf := make([]byte, 1<<20)
	b.SetBytes(size)
	for b.Loop() {
		req, _ := http.NewRequestWithContext(httpx.AllowLocal(context.Background()), "GET", s.Plain+"/"+f.Name, nil)
		resp, err := c.Do(req)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := io.CopyBuffer(io.Discard, resp.Body, buf); err != nil {
			b.Fatal(err)
		}
		resp.Body.Close()
	}
}

func TestServiceGivesRecordedAnswers(t *testing.T) {
	s := New()
	defer s.Close()
	f := s.Add("model.safetensors", 4096)
	path := filepath.Join(t.TempDir(), "answers.json")
	os.WriteFile(path, []byte(`[
		{"path": "/api/models/org/name/tree/main?recursive=true&expand=true", "token": "none", "status": 401,
		 "header": {"X-Error-Code": "GatedRepo"}, "body": "Access is restricted."},
		{"path": "/api/models/org/name/tree/main?expand=true&recursive=true", "status": 200,
		 "body": [{"path": "model.safetensors", "size": "{{size model.safetensors}}", "lfs": {"oid": "{{sha256 model.safetensors}}"}}]},
		{"method": "HEAD", "path": "/org/name/resolve/main/model.safetensors", "status": 302,
		 "header": {"Location": "{{cdn model.safetensors}}", "X-Linked-Etag": "\"{{sha256 model.safetensors}}\""}}
	]`), 0o600)
	if err := s.LoadAnswers(path); err != nil {
		t.Fatal(err)
	}

	resp, body, err := get(t, s, "GET", s.Service+"/api/models/org/name/tree/main?recursive=true&expand=true")
	if err != nil || resp.StatusCode != 401 || resp.Header.Get("X-Error-Code") != "GatedRepo" || string(body) != "Access is restricted." {
		t.Fatalf("without a token: %v %v %q", resp.Status, err, body)
	}
	resp, body, err = get(t, s, "GET", s.Service+"/api/models/org/name/tree/main?recursive=true&expand=true", "Authorization", "Bearer hf_x")
	want := `[{"path":"model.safetensors","size":4096,"lfs":{"oid":"` + f.SHA256() + `"}}]`
	if err != nil || resp.StatusCode != 200 || strings.ReplaceAll(strings.ReplaceAll(string(body), " ", ""), "\n", "") != want ||
		!strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("with a token: %v %v %s", resp.Status, err, body)
	}
	resp, _, err = get(t, s, "HEAD", s.Service+"/org/name/resolve/main/model.safetensors")
	if err != nil || resp.StatusCode != 302 || !strings.HasPrefix(resp.Header.Get("Location"), s.CDN+"/model.safetensors?") {
		t.Fatalf("redirect: %v %v %v", resp.Status, err, resp.Header)
	}
	resp, body, err = get(t, s, "GET", resp.Header.Get("Location"))
	if err != nil || resp.StatusCode != 200 || len(body) != 4096 {
		t.Fatalf("the signed link: %v %v", resp.Status, err)
	}
	if resp, _, _ := get(t, s, "GET", s.Service+"/api/models/org/other/tree/main"); resp.StatusCode != 404 {
		t.Fatalf("no recording: %v", resp.Status)
	}
	if resp, _, _ := get(t, s, "GET", s.ResolveURL(f.Name)); resp.StatusCode != 302 {
		t.Fatalf("/resolve still works: %v", resp.Status)
	}
}

func TestRecordingsMustBeScrubbed(t *testing.T) {
	s := New()
	defer s.Close()
	for _, leak := range []string{
		`[{"path": "/x", "status": 200, "header": {"Authorization": "Bearer hf_abcdefghijklmnopqrstuvwxyzABCDEF12"}}]`,
		`[{"path": "/x", "status": 302, "header": {"Location": "https://cdn.example/a?X-Amz-Signature=deadbeef"}}]`,
		`[{"path": "/x", "status": 302, "header": {"Location": "https://us.aws.cdn.hf.co/a?Expires=1&Signature=MEUCIQ"}}]`,
		`[{"path": "/api/download/models/1?token=abc123", "status": 200}]`,
	} {
		path := filepath.Join(t.TempDir(), "leak.json")
		os.WriteFile(path, []byte(leak), 0o600)
		if err := s.LoadAnswers(path); err == nil {
			t.Errorf("took %s", leak)
		}
	}
}

func TestAFileCanStartWithItsOwnBytes(t *testing.T) {
	s := New()
	defer s.Close()
	f := s.Add("lora.safetensors", 2<<20)
	before := f.SHA256()
	head := []byte("\x10\x00\x00\x00\x00\x00\x00\x00{\"__metadata__\":{}}")
	f.SetHead(head)
	resp, body, err := get(t, s, "GET", s.URL(f.Name))
	if err != nil || resp.StatusCode != 200 || !bytes.HasPrefix(body, head) {
		t.Fatalf("%v %v %q", resp.Status, err, body[:40])
	}
	sum := sha256.Sum256(body)
	if f.SHA256() == before || f.SHA256() != hex.EncodeToString(sum[:]) {
		t.Fatal("the hash didn't follow the new bytes")
	}
	resp, part, err := get(t, s, "GET", s.URL(f.Name), "Range", "bytes=8-12")
	if err != nil || resp.StatusCode != 206 || string(part) != `{"__m` {
		t.Fatalf("a range of the head: %v %q", resp.Status, part)
	}
	path := filepath.Join(t.TempDir(), f.Name)
	os.WriteFile(path, body, 0o600)
	if err := f.Verify(path); err != nil {
		t.Fatal(err)
	}
}
