package logging

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newTestLog(t *testing.T) (*Log, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	l, err := New(Options{Console: &buf, Ring: 4})
	if err != nil {
		t.Fatal(err)
	}
	return l, &buf
}

func TestRedactsKnownSecretsEverywhere(t *testing.T) {
	l, buf := newTestLog(t)
	secret := "civitai-0123456789abcdef"
	l.Redactor.SetSecrets([]string{secret, "short"})
	l.Info("sending "+secret, "header", "Bearer "+secret, "err", fmt.Errorf("401 for %s", secret))
	out := buf.String()
	if strings.Contains(out, secret) {
		t.Fatalf("secret leaked: %s", out)
	}
	if strings.Count(out, redacted) != 3 {
		t.Fatalf("want 3 redactions: %s", out)
	}
	// Values under 8 characters are not treated as secrets.
	l.Info("a short word")
	if !strings.Contains(buf.String(), "a short word") {
		t.Fatal("short values must not be redacted")
	}
}

func TestRedactsSensitiveKeysAndTokenShapes(t *testing.T) {
	l, buf := newTestLog(t)
	l.Info("request",
		"Authorization", "Bearer abc",
		"token", "xyz",
		"note", "hf_abcdefghijklmnopqrstuvwxyz0123456789",
		"link", "https://cdn.example/f?X-Amz-Signature=deadbeef&ok=1")
	out := buf.String()
	for _, leak := range []string{"Bearer abc", "xyz", "hf_abcdef", "deadbeef"} {
		if strings.Contains(out, leak) {
			t.Errorf("%q leaked: %s", leak, out)
		}
	}
	if !strings.Contains(out, "https://cdn.example/f?[redacted]") {
		t.Errorf("a link's query should go: %s", out)
	}
}

// A secret goes under the names services give one, alone or after other
// words, as an attribute's key, as name=value and in JSON, and after
// "Bearer" when its value isn't known. A name that only ends like one, and
// the text around a secret, stay readable.
func TestRedactsSecretsUnderTheNamesServicesUse(t *testing.T) {
	text := []struct {
		name, in string
		want     string
	}{
		{"a bearer value it wasn't told", "server echoed Authorization: Bearer AbCdEf0123456789-._~+/xyz=", "server echoed Authorization: Bearer [redacted]"},
		{"a token and an API key in JSON", `body: {"token":"t0kenvalue","api_key": "k3yvalue","id":7}`, `body: {"token":"[redacted]","api_key":"[redacted]","id":7}`},
		{"a JSON value with a quote in it", `{"access_token":"ab\"cd","next":"x"}`, `{"access_token":"[redacted]","next":"x"}`},
		{"access_token in a form", "body: access_token=f0rmvalue&expires_in=3600", "body: access_token=[redacted]&expires_in=3600"},
		{"api_key and apikey", "query api_key=k3yvalue and apikey=k3yvalue2 sent", "query api_key=[redacted] and apikey=[redacted] sent"},
		{"a header's name", "x-api-key=k3yvalue X_API_KEY=k3yvalue2 hf_token=t0kenvalue", "x-api-key=[redacted] X_API_KEY=[redacted] hf_token=[redacted]"},
		{"a link's fragment", "link https://example.com/file#access_token=fr4gment", "link https://example.com/file#access_token=[redacted]"},
		{"names that only end like one", `file_key=loras/a.safetensors monkey=1 keys=3 tokens=77 sha256=0f3a {"file_key":"a","key":"b","tokenizer":"clip_l"}`,
			`file_key=loras/a.safetensors monkey=1 keys=3 tokens=77 sha256=0f3a {"file_key":"a","key":"b","tokenizer":"clip_l"}`},
		{"the word bearer", "the bearer of this link; Bearer authentication is required", "the bearer of this link; Bearer authentication is required"},
	}
	r := NewRedactor()
	for _, c := range text {
		t.Run(c.name, func(t *testing.T) {
			if got := r.Redact(c.in); got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}

	l, buf := newTestLog(t)
	keys := []string{"token", "Authorization", "Set-Cookie", "apikey", "api_key", "hf_token", "access_token", "x-api-key", "X_Api_Key", "client_secret", "X-Amz-Signature"}
	for _, k := range keys {
		l.Info("by key", k, "the-value-kept-out")
	}
	if out := buf.String(); strings.Contains(out, "the-value-kept-out") || strings.Count(out, redacted) != len(keys) {
		t.Errorf("a key's value leaked: %s", out)
	}
	buf.Reset()
	l.Info("by key", "file_key", "kept-1", "tokenizer", "kept-2", "keys", "kept-3", "monkey", "kept-4", "sha256", "kept-5", "tokens", "kept-6")
	for i := 1; i <= 6; i++ {
		if !strings.Contains(buf.String(), fmt.Sprintf("kept-%d", i)) {
			t.Errorf("an ordinary key's value went: %s", buf.String())
		}
	}
}

// The quick look that spares plain text the patterns never spares text they
// would match.
func FuzzNoTokenIsSparedTheSearch(f *testing.F) {
	for _, s := range []string{"download done", "TOKEN=abcdefgh", `{"Api-Key":"abcdefgh"}`, "BEARER abcdefghijklmnopqrstuvwxyz", "hf_abcdefghijklmnopqrstuvwxyz0123456789",
		"ſig=abcdefgh", "paſſword=abcdefgh", "Key=abcdefgh", "X-Amz-Credential=abcdefgh", "file_key=a monkey=b"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if !mayHoldToken(s) && tokenPatterns.MatchString(s) {
			t.Errorf("%q is matched, and was spared the search", s)
		}
	})
}

// A link's query goes from log text under any name, as Go's HTTP client
// quotes it in its errors.
func TestLinksAreLoggedWithoutTheirQuery(t *testing.T) {
	r := NewRedactor()
	in := `retrying a chunk: no answer: Get "https://dl.example/f.bin?access_token=abc123&rlkey=xyz789": EOF; see http://nas.local/x?a=1`
	got := r.Redact(in)
	for _, leak := range []string{"abc123", "xyz789", "a=1"} {
		if strings.Contains(got, leak) {
			t.Errorf("%q leaked: %s", leak, got)
		}
	}
	want := `retrying a chunk: no answer: Get "https://dl.example/f.bin?[redacted]": EOF; see http://nas.local/x?[redacted]`
	if got != want {
		t.Errorf("got %s", got)
	}
}

func TestURLDropsQueryAndUserInfo(t *testing.T) {
	u, _ := url.Parse("https://user:pass@cdn.example.com/models/x.safetensors?sig=abc#frag")
	if got := URL(u); got != "https://cdn.example.com/models/x.safetensors" {
		t.Fatalf("URL = %q", got)
	}
	l, buf := newTestLog(t)
	l.Info("fetch", "url", u)
	if strings.Contains(buf.String(), "pass") || strings.Contains(buf.String(), "sig=") {
		t.Fatalf("URL attr leaked: %s", buf.String())
	}
	if URLString("://bad") != "[unreadable URL]" {
		t.Fatal("unparseable URLs should not be logged as they are")
	}
}

func TestRingKeepsTheLastLines(t *testing.T) {
	l, _ := newTestLog(t)
	var seen []Entry
	l.Ring.OnAppend(func(e Entry) { seen = append(seen, e) })
	log := l.With("component", "queue")
	for i := range 6 {
		log.Info("line", "n", i)
	}
	all := l.Ring.After(0)
	if len(all) != 4 {
		t.Fatalf("ring holds %d entries, want 4", len(all))
	}
	if all[0].Seq != 3 || all[3].Seq != 6 {
		t.Fatalf("want seqs 3..6 oldest first, got %d..%d", all[0].Seq, all[3].Seq)
	}
	if all[0].Component != "queue" || all[0].Attrs["n"] != "2" {
		t.Fatalf("entry = %+v", all[0])
	}
	if got := l.Ring.After(5); len(got) != 1 || got[0].Seq != 6 {
		t.Fatalf("After(5) = %+v", got)
	}
	if len(seen) != 6 {
		t.Fatalf("OnAppend called %d times", len(seen))
	}
	if tm := seen[0].Time; tm.Location() != time.UTC || tm.Nanosecond()%int(time.Millisecond) != 0 {
		t.Fatalf("time = %v; want UTC with milliseconds", tm)
	}
}

func TestRingHandsOnLinesInOrder(t *testing.T) {
	// The page drops a line older than the last it showed, so lines logged at
	// once from many goroutines must still leave the ring in sequence order.
	l, _ := newTestLog(t)
	var last uint64
	var outOfOrder atomic.Int64
	l.Ring.OnAppend(func(e Entry) {
		if e.Seq != last+1 {
			outOfOrder.Add(1)
		}
		last = e.Seq
	})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 500 {
				l.Info("line")
			}
		})
	}
	wg.Wait()
	if n := outOfOrder.Load(); n != 0 || last != 4000 {
		t.Fatalf("%d lines out of order; last seq %d", n, last)
	}
}

func TestDebugOnlyWhenAsked(t *testing.T) {
	l, buf := newTestLog(t)
	l.Debug("hidden")
	if strings.Contains(buf.String(), "hidden") {
		t.Fatal("debug lines without Debug")
	}
	var dbg bytes.Buffer
	l2, err := New(Options{Console: &dbg, Debug: true})
	if err != nil {
		t.Fatal(err)
	}
	l2.Debug("shown")
	if !strings.Contains(dbg.String(), "shown") {
		t.Fatal("no debug lines with Debug")
	}
}

func TestRotatorKeepsThreeFiles(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "grimoire.log")
	r, err := NewRotator(name, 100, 3)
	if err != nil {
		t.Fatal(err)
	}
	line := []byte(strings.Repeat("x", 39) + "\n")
	for range 20 {
		if _, err := r.Write(line); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 3 {
		t.Fatalf("files: %v", entries)
	}
	for _, e := range entries {
		fi, _ := e.Info()
		if fi.Size() > 100 {
			t.Fatalf("%s is %d bytes, over the limit", e.Name(), fi.Size())
		}
	}
	if _, err := r.Write(line); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("write after close: %v", err)
	}
}

// A rotation that can't start a new file (a full disk) loses the lines
// written meanwhile, not the rest of the run's.
func TestRotatorCarriesOnAfterARotationFails(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "grimoire.log")
	r, err := NewRotator(name, 100, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	line := []byte(strings.Repeat("x", 59) + "\n")
	if _, err := r.Write(line); err != nil {
		t.Fatal(err)
	}
	// A folder in the file's place can't be removed or opened as the log.
	// Its handle goes first, as Windows won't remove an open file.
	r.f.Close()
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(name, "in the way"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Write(line); err == nil {
		t.Fatal("a write with no file to write to succeeded")
	}
	if err := os.RemoveAll(name); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Write([]byte("after\n")); err != nil {
		t.Fatalf("a write once the file can be made again: %v", err)
	}
	if b, err := os.ReadFile(name); err != nil || string(b) != "after\n" {
		t.Fatalf("the log after the failed rotation: %q, %v", b, err)
	}
}

func TestFileLog(t *testing.T) {
	dir := t.TempDir()
	l, err := New(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	l.Info("hello", "component", "app")
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "grimoire.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "msg=hello component=app") {
		t.Fatalf("log file: %s", b)
	}
}
