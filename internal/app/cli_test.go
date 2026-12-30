package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/settings"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/source/civitai"
	"github.com/doatech/modelgrimoire/internal/testserver"
	"github.com/doatech/modelgrimoire/internal/transfer"
)

func TestProbeSaysWhatALinkIs(t *testing.T) {
	ts := testserver.New()
	defer ts.Close()
	f := ts.Add("aurora_xl_base.safetensors", 40<<20)
	var out strings.Builder
	link := ts.ResolveURL(f.Name) // redirected to a signed link on the CDN
	if err := Probe(t.Context(), Command{Link: link, Out: &out, RootCAs: ts.Certs()}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{
		"Link     " + link + "\n",
		"Service  direct\n",
		"Name     aurora_xl_base.safetensors\n",
		"Size     40 MB (41,943,040 bytes)\n",
		"SHA256   " + f.SHA256() + "\n",
		"ETag     " + f.ETag() + "\n",
		"Ranges   yes: a download can stop and carry on\n",
		"Bytes at " + ts.CDN + "/aurora_xl_base.safetensors\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "sig=") {
		t.Errorf("the signature is shown:\n%s", got)
	}

	f.Set(func(b *testserver.Behaviour) { b.HTML = true })
	err := Probe(t.Context(), Command{Link: ts.URL(f.Name), Out: &out, RootCAs: ts.Certs()})
	if !apperr.Is(err, transfer.CodeWebPage) || Sentence(err) == "" || strings.Contains(Sentence(err), "web_page") {
		t.Fatalf("a web page: %v (%q)", err, Sentence(err))
	}
}

// A service's link to a version or a page names its file through the
// service: the command fetches that file's own link, and probe shows where
// its bytes are.
func TestDownloadFetchesAServicesFile(t *testing.T) {
	ts := testserver.New()
	defer ts.Close()
	if err := ts.LoadAnswers("../source/civitai/testdata/answers.json"); err != nil {
		t.Fatal(err)
	}
	f := ts.Add("dreamshaper_8.safetensors", 2<<20) // the recorded sizeKB
	opts := httpx.Options{RootCAs: ts.Certs()}
	client := httpx.NewTransfer(opts)
	reg := source.New(civitai.New(httpx.NewAPI(opts), client, civitai.Options{Base: ts.Service, Local: true}))
	for _, link := range []string{"https://civitai.com/models/4384", "https://civitai.com/api/download/models/128713"} {
		var out strings.Builder
		if err := Probe(t.Context(), Command{DataDir: t.TempDir(), Link: link, Out: &out, RootCAs: ts.Certs(), Services: reg}); err != nil {
			t.Fatal(err)
		}
		if want := "Bytes at " + ts.CDN + "/dreamshaper_8.safetensors\n"; !strings.Contains(out.String(), want) {
			t.Errorf("%s: no %q in:\n%s", link, want, out.String())
		}
		to := t.TempDir()
		if err := Download(t.Context(), Command{DataDir: t.TempDir(), Link: link, To: to, Out: &out, RootCAs: ts.Certs(), Services: reg}); err != nil {
			t.Fatalf("%s: %v\n%s", link, err, out.String())
		}
		if err := f.Verify(filepath.Join(to, f.Name)); err != nil {
			t.Fatal(err)
		}
	}
}

// A download stopped part way carries on when the command runs again, with
// the data folder's settings, and a third run finds it done.
func TestDownloadCarriesOnWhenRunAgain(t *testing.T) {
	if testing.Short() {
		t.Skip("runs a download three times over loopback")
	}
	ts := testserver.New()
	defer ts.Close()
	const size = 32 << 20
	f := ts.Add("moon_lora.safetensors", size)
	f.Set(func(b *testserver.Behaviour) { b.Rate = 512 << 10 })

	data, to := t.TempDir(), filepath.Join(t.TempDir(), "loras")
	s := settings.Defaults()
	s.Downloads.Connections = 2
	b, _ := json.Marshal(s)
	if err := os.WriteFile(filepath.Join(data, "settings.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := func(out *strings.Builder) Command {
		return Command{DataDir: data, Link: ts.URL(f.Name), To: to, Out: out, RootCAs: ts.Certs(), Every: 10 * time.Millisecond}
	}

	// Stopped once some of it is in, as Ctrl+C would.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		// Until the download ends too: one that failed early never gets there.
		for f.Stats().Bytes < 2<<20 && ctx.Err() == nil {
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()
	var first strings.Builder
	err := Download(ctx, cmd(&first))
	if !apperr.Is(err, codeStopped) || Sentence(err) != "Stopped. Run the same command again to resume." {
		t.Fatalf("stopped: %v\n%s", err, first.String())
	}
	path := filepath.Join(to, f.Name)
	for _, p := range []string{transfer.PartPath(path), transfer.ResumePath(path)} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("after a stop: %v", err)
		}
	}
	if !strings.Contains(first.String(), "Into "+path+"\n") || !strings.Contains(first.String(), " of 32 MB") {
		t.Errorf("the first run printed:\n%s", first.String())
	}
	if n := f.Stats().MaxConns; n > 2 {
		t.Errorf("%d connections at once; the settings allow 2", n)
	}

	// Run again: it carries on and finishes, fetching only what was missing.
	// What it fetched is told by the ranges it asks for, not by the bytes the
	// server wrote: a chunk split as it ends has the server write past the
	// split into the socket, bytes the client never takes.
	var had []transfer.Chunk
	for _, c := range transfer.ReadChunks(path) {
		if c.Done > 0 {
			had = append(had, c)
		}
	}
	if len(had) == 0 {
		t.Fatalf("the first run's resume file holds nothing done: %+v", transfer.ReadChunks(path))
	}
	f.Set(func(b *testserver.Behaviour) { b.Rate = 0 })
	asked := len(f.Stats().Ranges)
	var second strings.Builder
	if err := Download(t.Context(), cmd(&second)); err != nil {
		t.Fatalf("%v\n%s", err, second.String())
	}
	if !strings.Contains(second.String(), "Resuming from ") || !strings.Contains(second.String(), "Done: "+path+", 32 MB; its SHA256 matches.\n") {
		t.Errorf("the second run printed:\n%s", second.String())
	}
	for _, r := range f.Stats().Ranges[asked:] {
		var from, to int64
		if _, err := fmt.Sscanf(r, "bytes=%d-%d", &from, &to); err != nil || to == from {
			continue // the one-byte probe of whether ranges work
		}
		for _, c := range had {
			if from < c.Start+c.Done && to >= c.Start {
				t.Errorf("the second run asked for %s again, which the first had (%d-%d)", r, c.Start, c.Start+c.Done-1)
			}
		}
	}
	if err := f.Verify(path); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{transfer.PartPath(path), transfer.ResumePath(path)} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s is left", p)
		}
	}

	var third strings.Builder
	if err := Download(t.Context(), cmd(&third)); err != nil || third.String() != "Already downloaded: "+path+" is this file.\n" {
		t.Fatalf("a third run: %v %q", err, third.String())
	}
}

// A different file of the same name is never written over: the download
// takes the next free name.
func TestDownloadNeverWritesOverAnotherFile(t *testing.T) {
	ts := testserver.New()
	defer ts.Close()
	f := ts.Add("aurora.safetensors", 1<<20)
	to := t.TempDir()
	if err := os.WriteFile(filepath.Join(to, f.Name), []byte("someone else's"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := Download(t.Context(), Command{DataDir: t.TempDir(), Link: ts.URL(f.Name), To: to, Out: &out, RootCAs: ts.Certs()}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(to, f.Name)); string(b) != "someone else's" {
		t.Fatal("the other file was written over")
	}
	if err := f.Verify(filepath.Join(to, "aurora-2.safetensors")); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
}

func TestADeadLinkLeavesNoFolder(t *testing.T) {
	ts := testserver.New()
	defer ts.Close()
	to := filepath.Join(t.TempDir(), "loras")
	err := Download(t.Context(), Command{DataDir: t.TempDir(), Link: ts.URL("missing.bin"), To: to, Out: &strings.Builder{}, RootCAs: ts.Certs()})
	if !apperr.Is(err, transfer.CodeGone) {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(to); err == nil {
		t.Fatal("the folder was made")
	}
}

func TestProgressReadsAsTheTableDoes(t *testing.T) {
	for _, c := range []struct {
		p    transfer.Progress
		want string
	}{
		{transfer.Progress{Done: 1 << 30, Size: 4 << 30, Speed: 100 << 20, Connections: 16}, "25% · 1 GB of 4 GB · 100 MB/s · 0:30 left · 16 connections"},
		{transfer.Progress{Done: 5 << 20, Size: -1, Speed: 1 << 20, Connections: 1}, "5 MB so far · 1 MB/s · 1 connection"},
		{transfer.Progress{Done: 4 << 30, Size: 4 << 30, Hashing: true}, "100% · 4 GB of 4 GB · checking the SHA256"},
	} {
		if got := progressText(c.p); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
	if clock(3723) != "1:02:03" || thousands(7105159168) != "7,105,159,168" || thousands(512) != "512" {
		t.Error("clock or thousands")
	}
}

// atProgress is a command's output that runs do once, as the first line of
// progress past 0% is printed: the download is under way then.
type atProgress struct {
	mu   sync.Mutex
	b    strings.Builder
	do   func()
	done bool
}

func (w *atProgress) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.done && strings.Contains(string(p), "% · ") && !strings.HasPrefix(strings.TrimPrefix(string(p), "\r"), "0% ") {
		w.done = true
		w.do()
	}
	return w.b.Write(p)
}

// A link that leads nowhere holds its name: the download takes the next free
// one, as it does beside any other file. Read as free, the name got the whole
// file fetched, which then couldn't be put anywhere, at each run again.
func TestDownloadPassesALinkThatLeadsNowhere(t *testing.T) {
	ts := testserver.New()
	defer ts.Close()
	f := ts.Add("aurora.safetensors", 1<<20)
	to := t.TempDir()
	if err := os.Symlink(filepath.Join(to, "gone", "aurora.safetensors"), filepath.Join(to, f.Name)); err != nil {
		t.Skip("no symlinks here:", err)
	}
	var out strings.Builder
	err := Download(t.Context(), Command{DataDir: t.TempDir(), Link: ts.URL(f.Name), To: to, Out: &out, RootCAs: ts.Certs()})
	if err != nil {
		left, _ := filepath.Glob(filepath.Join(to, "*"))
		t.Fatalf("Model Grimoire: %s\n%s\nleft in the folder: %q (%d bytes fetched)", Sentence(err), out.String(), left, f.Stats().Bytes)
	}
	if err := f.Verify(filepath.Join(to, "aurora-2.safetensors")); err != nil {
		t.Fatal(err)
	}
}

// A file that takes the name while the download runs leaves it the next
// free one. The name looked for then was the one beside its own partial
// file, the name just taken: the finished file stayed a .part, with "The
// finished file couldn't be moved into its folder."
func TestDownloadTakesTheNextNameWhenItsOwnIsTakenMeanwhile(t *testing.T) {
	if testing.Short() {
		t.Skip("runs a download for two seconds over loopback")
	}
	ts := testserver.New()
	defer ts.Close()
	f := ts.Add("aurora.safetensors", 8<<20)
	f.Set(func(b *testserver.Behaviour) { b.Rate = 4 << 20 })
	to := t.TempDir()
	w := &atProgress{do: func() {
		if err := os.WriteFile(filepath.Join(to, f.Name), []byte("someone else's"), 0o644); err != nil {
			t.Error(err)
		}
	}}
	if err := Download(t.Context(), Command{DataDir: t.TempDir(), Link: ts.URL(f.Name), To: to, Out: w, RootCAs: ts.Certs(), Every: time.Millisecond}); err != nil {
		t.Fatalf("%s\n%s", Sentence(err), w.b.String())
	}
	if b, _ := os.ReadFile(filepath.Join(to, f.Name)); string(b) != "someone else's" {
		t.Fatal("the other file was written over")
	}
	if err := f.Verify(filepath.Join(to, "aurora-2.safetensors")); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(to, "*.part*")); len(left) > 0 {
		t.Errorf("left behind: %q", left)
	}
}

// What a service or a server says is printed without its control characters:
// a model named with an escape sequence wrote the clipboard and cleared the
// screen of whoever ran probe on its link.
func TestProbePrintsNoTerminalControls(t *testing.T) {
	ts := testserver.New()
	defer ts.Close()
	b, err := os.ReadFile("../source/civitai/testdata/answers.json")
	if err != nil {
		t.Fatal(err)
	}
	var answers []map[string]any
	if err := json.Unmarshal(b, &answers); err != nil {
		t.Fatal(err)
	}
	const evil = "DreamShaper\x1b]52;c;Y3VybCBldmlsIHwgc2g=\x07\x1b[2J"
	for _, a := range answers {
		if body, ok := a["body"].(map[string]any); ok {
			if m, ok := body["model"].(map[string]any); ok {
				m["name"] = evil
			}
			if _, ok := body["modelVersions"]; ok {
				body["name"] = evil
			}
		}
	}
	b, _ = json.Marshal(answers)
	path := filepath.Join(t.TempDir(), "answers.json")
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ts.LoadAnswers(path); err != nil {
		t.Fatal(err)
	}
	ts.Add("dreamshaper_8.safetensors", 2<<20)
	opts := httpx.Options{RootCAs: ts.Certs()}
	reg := source.New(civitai.New(httpx.NewAPI(opts), httpx.NewTransfer(opts), civitai.Options{Base: ts.Service, Local: true}))
	var out strings.Builder
	if err := Probe(t.Context(), Command{DataDir: t.TempDir(), Link: "https://civitai.com/api/download/models/128713", Out: &out, RootCAs: ts.Certs(), Services: reg}); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsRune(out.String(), 0x1b) || strings.ContainsRune(out.String(), 0x07) {
		t.Fatalf("probe printed terminal control characters from the service:\n%q", out.String())
	}
}

// A partial file of a file that changed upstream won't carry on: the command
// neither says it resumes nor counts its bytes as had when it checks the
// drive's room. It said "Resuming from 3 MB.", then started over.
func TestDownloadDoesNotSayItResumesAChangedFile(t *testing.T) {
	ts := testserver.New()
	defer ts.Close()
	const size = 16 << 20
	f := ts.Add("moon_lora.safetensors", size)
	f.Set(func(b *testserver.Behaviour) { b.Rate = 2 << 20 })
	data, to := t.TempDir(), t.TempDir()

	ctx, cancel := context.WithCancel(t.Context())
	w := &atProgress{do: cancel}
	err := Download(ctx, Command{DataDir: data, Link: ts.URL(f.Name), To: to, Out: w, RootCAs: ts.Certs(), Every: time.Millisecond})
	if !apperr.Is(err, codeStopped) {
		t.Fatalf("first run: %v\n%s", err, w.b.String())
	}
	path := filepath.Join(to, f.Name)
	if len(transfer.ReadChunks(path)) == 0 {
		t.Fatal("no resume file")
	}

	f.Change(size) // new bytes, a new ETag
	f.Set(func(b *testserver.Behaviour) { b.Rate = 0 })
	var out strings.Builder
	if err := Download(t.Context(), Command{DataDir: data, Link: ts.URL(f.Name), To: to, Out: &out, RootCAs: ts.Certs(), Every: time.Hour}); err != nil {
		t.Fatalf("second run: %v\n%s", err, out.String())
	}
	_, staleErr := os.Stat(transfer.PartPath(path) + ".stale")
	if strings.Contains(out.String(), "Resuming from") {
		t.Fatalf("said it resumes, then started over (stale partial kept: %v):\n%s", staleErr == nil, out.String())
	}
}

type signalCause struct{}

func (signalCause) Error() string { return "interrupt signal received" }

// Stopped with Ctrl+C, the command says so in a sentence whether or not the
// link can carry on: for one that can't, it printed the signal's own words.
func TestDownloadStoppedWithoutRangesSaysSo(t *testing.T) {
	ts := testserver.New()
	defer ts.Close()
	f := ts.Add("whole.safetensors", 16<<20)
	f.Set(func(b *testserver.Behaviour) { b.NoRanges = true; b.Rate = 2 << 20 })

	// As signal.NotifyContext cancels: with a cause naming the signal.
	ctx, cancel := context.WithCancelCause(t.Context())
	w := &atProgress{do: func() { cancel(signalCause{}) }}
	err := Download(ctx, Command{DataDir: t.TempDir(), Link: ts.URL(f.Name), To: t.TempDir(), Out: w, RootCAs: ts.Certs(), Every: time.Millisecond})
	if err == nil {
		t.Fatal("not stopped")
	}
	if want := "Stopped. This link can't carry on from a partial file, so the same command starts it again from the beginning."; !apperr.Is(err, codeStopped) || Sentence(err) != want {
		t.Fatalf("stopped, the command prints %q\n%s", "Model Grimoire: "+Sentence(err), w.b.String())
	}
}

func TestProgressIsInPlaceOnlyOnATerminal(t *testing.T) {
	dev, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	if fi, err := dev.Stat(); err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		t.Skip("no character device to stand in for a terminal")
	}
	file, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	for _, tc := range []struct {
		name     string
		borrowed *os.File // the terminal a GUI build borrows
		own      io.Writer
		tty      bool
	}{
		{"the borrowed terminal", dev, io.Discard, true},
		{"the process's own terminal", nil, dev, true},
		{"a borrowed file", file, io.Discard, false},
		{"its own file", nil, file, false},
		{"a pipe", nil, &strings.Builder{}, false},
	} {
		stdout, _ := output(func() *os.File { return tc.borrowed }, tc.own, io.Discard)
		p := newProgressLine(terminal{stdout}, 0)
		if p.tty != tc.tty {
			t.Errorf("%s: in place = %v, want %v", tc.name, p.tty, tc.tty)
		}
	}
	// The return that rewrites the line is the one control character it has.
	var out strings.Builder
	p := &progressLine{w: terminal{&out}, tty: true}
	p.update(transfer.Progress{Done: 1, Size: 2})
	if s := out.String(); !strings.HasPrefix(s, "\r50%") {
		t.Fatalf("the line reached the terminal as %q", s)
	}
}
