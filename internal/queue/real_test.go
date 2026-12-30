package queue

import (
	"context"
	"database/sql"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/settings"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/source/civitai"
	"github.com/doatech/modelgrimoire/internal/source/direct"
	"github.com/doatech/modelgrimoire/internal/source/huggingface"
	"github.com/doatech/modelgrimoire/internal/source/modelscope"
	"github.com/doatech/modelgrimoire/internal/store"
	"github.com/doatech/modelgrimoire/internal/testserver"
	"github.com/doatech/modelgrimoire/internal/transfer"
)

// A direct link from paste to file, with the real transfer and the test
// server: resolved, queued, fetched, checked and in its folder.
func TestADirectLinkDownloadsForReal(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "grimoire.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	hub := events.New("run")
	sub := hub.Subscribe(10000)
	defer sub.Close()
	lib := library.New(db, hub, log, library.Options{})
	root, err := lib.AddRoot(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ts := testserver.New()
	defer ts.Close()
	f := ts.Add("aurora_xl_base.safetensors", 40<<20)
	client := httpx.NewTransfer(httpx.Options{RootCAs: ts.Certs()})
	sources := source.New(direct.New(client, direct.Options{}))
	q := New(db, hub, Options{Settings: settings.Defaults, Resolver: Services(sources, client), Library: lib, Log: log,
		Transfer: transfer.Options{Client: client}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go q.Run(ctx)

	r, err := q.Resolve(source.Typed(t.Context()), ts.URL(f.Name), true)
	if err != nil {
		t.Fatal(err)
	}
	d, err := q.AddResolved(t.Context(), r.ID, Pick{Dest: &Folder{Root: root.ID, Path: "checkpoints/SDXL"}})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		got, _ := q.Get(t.Context(), d.ID)
		if got.State == Done {
			if got.SHA256 != f.SHA256() || got.DoneBytes != f.Size() {
				t.Fatalf("done: %+v", got)
			}
			break
		}
		if got.State == Failed || time.Now().After(deadline) {
			t.Fatalf("%+v", got)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := f.Verify(filepath.Join(root.Path, "checkpoints", "SDXL", f.Name)); err != nil {
		t.Fatal(err)
	}
	// Its details name the model the library made of the file, found by its
	// place, once there is one: Downloads opens it.
	model := func() *int64 {
		t.Helper()
		det, err := q.Detail(t.Context(), d.ID)
		if err != nil {
			t.Fatal(err)
		}
		return det.Model
	}
	if m := model(); m != nil {
		t.Fatalf("model %d before the library has the file", *m)
	}
	var id int64
	err = db.Write(t.Context(), func(tx *sql.Tx) error {
		return tx.QueryRowContext(t.Context(), `INSERT INTO models (root_id, rel_path, name, size, mtime_ms, kind, format, precision, added_ms, seen_ms, search)
			VALUES (?, 'Checkpoints/SDXL/AURORA_XL_BASE.safetensors', ?, ?, 0, 'checkpoint', 'safetensors', 'fp16', 0, 0, '') RETURNING id`,
			root.ID, f.Name, f.Size()).Scan(&id)
	})
	if err != nil {
		t.Fatal(err)
	}
	if m := model(); m == nil || *m != id {
		t.Fatalf("model %v, not %d: a place is matched as Windows matches names, whatever their case", m, id)
	}
	// It was announced: added, changed as it went, progress, done.
	seen := map[string]bool{}
	for {
		select {
		case ev := <-sub.C():
			seen[ev.Type] = true
			continue
		default:
		}
		break
	}
	for _, want := range []string{"download.added", "download.changed"} {
		if !seen[want] {
			t.Errorf("no %s event; saw %v", want, seen)
		}
	}
}

// realQueue runs a queue over a fresh database with one library folder,
// resolving through sources and fetching with client, with the default
// settings or those set gives.
func realQueue(t *testing.T, sources *source.Registry, client *http.Client, set ...func() settings.Settings) (*Queue, library.Root) {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "grimoire.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	hub := events.New("run")
	lib := library.New(db, hub, log, library.Options{})
	root, err := lib.AddRoot(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	get := settings.Defaults
	if len(set) > 0 {
		get = set[0]
	}
	q := New(db, hub, Options{Settings: get, Resolver: Services(sources, client), Library: lib, Log: log,
		Transfer: transfer.Options{Client: client}})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		q.Run(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
		db.Close()
	})
	return q, root
}

// fetch resolves link, queues its picked file into dest and waits for it.
func fetch(t *testing.T, q *Queue, link string, dest Folder) Download {
	t.Helper()
	r, err := q.Resolve(source.Typed(t.Context()), link, true)
	if err != nil {
		t.Fatal(err)
	}
	file := slices.IndexFunc(r.Files, func(f Placed) bool { return f.Picked })
	d, err := q.AddResolved(t.Context(), r.ID, Pick{File: file, Dest: &dest})
	if err != nil {
		t.Fatal(err)
	}
	return waitDone(t, q, d.ID)
}

// waitDone waits for a download to finish, and fails the test if it doesn't.
func waitDone(t *testing.T, q *Queue, id int64) Download {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		got, _ := q.Get(t.Context(), id)
		if got.State == Done {
			return got
		}
		if got.State == Failed || time.Now().After(deadline) {
			t.Fatalf("%+v", got)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A Hugging Face file, from the recorded answers to the test server's CDN:
// queued, fetched and checked, the token sent to Hugging Face only.
func TestAHuggingFaceFileDownloadsForReal(t *testing.T) {
	ts := testserver.New()
	defer ts.Close()
	if err := ts.LoadAnswers("../source/huggingface/testdata/answers.json"); err != nil {
		t.Fatal(err)
	}
	f := ts.Add("moonlit_lake.safetensors", 24<<20)
	opts := httpx.Options{RootCAs: ts.Certs()}
	client := httpx.NewTransfer(opts)
	sources := source.New(huggingface.New(httpx.NewAPI(opts), client, huggingface.Options{
		Base: ts.Service, Token: func() string { return "hf_good" }, Local: true}))
	q, root := realQueue(t, sources, client)
	got := fetch(t, q, ts.Service+"/moonlit/lake-lora/blob/main/moonlit_lake.safetensors", Folder{Root: root.ID, Path: "loras/SDXL"})
	if got.SHA256 != f.SHA256() || got.Source != "huggingface" {
		t.Fatalf("done: %+v", got)
	}
	if err := f.Verify(filepath.Join(root.Path, "loras", "SDXL", f.Name)); err != nil {
		t.Fatal(err)
	}
	tokenOnlyTo(t, ts, "Bearer hf_good")
	// Probed and fetched at the commit main was at when it was queued, and
	// still main's file.
	pinned := 0
	for _, req := range ts.Requests() {
		if strings.Contains(req.Path, "/resolve/1965e17d2e745fcbf8f4004bdbdf603421ef37a8/") {
			pinned++
		}
	}
	if pinned < 2 || !strings.Contains(got.Identity(), `"revision":"main"`) {
		t.Fatalf("%d requests at the commit; identity %s", pinned, got.Identity())
	}
}

// A Civitai file whose CDN refuses HEAD, as Civitai's does, the key sent to
// Civitai only.
func TestACivitaiFileDownloadsForReal(t *testing.T) {
	ts := testserver.New()
	defer ts.Close()
	if err := ts.LoadAnswers("../source/civitai/testdata/answers.json"); err != nil {
		t.Fatal(err)
	}
	f := ts.Add("moonlit_members.safetensors", 3<<20)
	f.Set(func(b *testserver.Behaviour) { b.NoHead = true })
	opts := httpx.Options{RootCAs: ts.Certs()}
	client := httpx.NewTransfer(opts)
	sources := source.New(civitai.New(httpx.NewAPI(opts), client, civitai.Options{
		Base: ts.Service, Token: func() string { return "civ_good" }, Local: true}))
	q, root := realQueue(t, sources, client)
	got := fetch(t, q, "https://civitai.com/model-versions/779", Folder{Root: root.ID, Path: "loras/SDXL"})
	if got.SHA256 != f.SHA256() || got.Source != "civitai" || got.File != "moonlit_members.safetensors" {
		t.Fatalf("done: %+v", got)
	}
	if err := f.Verify(filepath.Join(root.Path, "loras", "SDXL", f.Name)); err != nil {
		t.Fatal(err)
	}
	tokenOnlyTo(t, ts, "Bearer civ_good")
}

// A ModelScope file whose link redirects to the test server's CDN.
func TestAModelScopeFileDownloadsForReal(t *testing.T) {
	ts := testserver.New()
	defer ts.Close()
	if err := ts.LoadAnswers("../source/modelscope/testdata/answers.json"); err != nil {
		t.Fatal(err)
	}
	f := ts.Add("qwen_tiny.safetensors", 8<<20)
	opts := httpx.Options{RootCAs: ts.Certs()}
	client := httpx.NewTransfer(opts)
	sources := source.New(modelscope.New(httpx.NewAPI(opts), client, modelscope.Options{Base: ts.Service, Local: true}))
	q, root := realQueue(t, sources, client)
	got := fetch(t, q, "https://modelscope.cn/models/Qwen/Tiny-Image/file/view/master/qwen_tiny.safetensors",
		Folder{Root: root.ID, Path: "diffusion_models"})
	if got.SHA256 != f.SHA256() || got.Source != "modelscope" {
		t.Fatalf("done: %+v", got)
	}
	if err := f.Verify(filepath.Join(root.Path, "diffusion_models", f.Name)); err != nil {
		t.Fatal(err)
	}
}

// tokenOnlyTo checks that every request to the service carried auth and none
// to its CDN did, and that the bytes came from the CDN.
func tokenOnlyTo(t *testing.T, ts *testserver.Server, auth string) {
	t.Helper()
	cdn := 0
	for _, req := range ts.Requests() {
		got := req.Header.Get("Authorization")
		switch req.Origin {
		case "service":
			if got != auth {
				t.Errorf("%s %s to the service without the token", req.Method, req.Path)
			}
		case "cdn":
			cdn++
			if got != "" {
				t.Errorf("%s %s to the CDN carried the token", req.Method, req.Path)
			}
		}
	}
	if cdn == 0 {
		t.Fatal("the bytes didn't come from the CDN")
	}
}

// An expanded row's chunk size is the planned one: the transfer's while it
// runs, its resume file's once paused, and none for a file fetched whole;
// a finished one's chunks are the planned ones, every one done.
func TestTheDetailsGiveThePlannedChunkSize(t *testing.T) {
	ts := testserver.New()
	defer ts.Close()
	client := httpx.NewTransfer(httpx.Options{RootCAs: ts.Certs()})
	q, root := realQueue(t, source.New(direct.New(client, direct.Options{})), client)
	queueIt := func(f *testserver.File) Download {
		t.Helper()
		r, err := q.Resolve(source.Typed(t.Context()), ts.URL(f.Name), false)
		if err != nil {
			t.Fatal(err)
		}
		d, err := q.AddResolved(t.Context(), r.ID, Pick{Dest: &Folder{Root: root.ID, Path: "loras"}})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(30 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("waited for %s", what)
			}
		}
	}
	detail := func(id int64) Detail {
		t.Helper()
		det, err := q.Detail(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		return det
	}

	big := ts.Add("big.safetensors", 64<<20) // 64 MiB / 512, clamped to 8 MiB
	big.Set(func(b *testserver.Behaviour) { b.Rate = 256 << 10 })
	d := queueIt(big)
	until("it to run", func() bool { det := detail(d.ID); return det.State == Downloading && len(det.Chunks) > 0 })
	if det := detail(d.ID); det.ChunkSize != 8<<20 || len(det.Chunks) != 8 {
		t.Fatalf("running: %d × %d", len(det.Chunks), det.ChunkSize)
	}
	if _, err := q.Pause(t.Context(), d.ID); err != nil {
		t.Fatal(err)
	}
	until("its resume file", func() bool { det := detail(d.ID); return det.State == Paused && len(det.Chunks) > 0 })
	det := detail(d.ID)
	var sum int64
	for _, c := range det.Chunks {
		if c.End-c.Start > 8<<20 {
			t.Fatalf("a chunk larger than planned: %+v", c)
		}
		sum += c.End - c.Start
	}
	if det.ChunkSize != 8<<20 || len(det.Chunks) != 8 || sum != 64<<20 {
		t.Fatalf("paused: %d × %d, %d bytes: %+v", len(det.Chunks), det.ChunkSize, sum, det.Chunks)
	}

	// Finished, the resume file is gone and the last map read had chunks
	// in progress: the details give the planned chunks, each done.
	if _, err := q.Resume(t.Context(), d.ID); err != nil {
		t.Fatal(err)
	}
	big.Set(func(b *testserver.Behaviour) { b.Rate = 0 })
	waitDone(t, q, d.ID)
	allDone := func(what string, det Detail, n int, size int64) {
		t.Helper()
		var sum int64
		for _, c := range det.Chunks {
			if c.Done != c.End-c.Start || c.Active {
				t.Fatalf("%s: a chunk not done: %+v", what, c)
			}
			sum += c.Done
		}
		if det.ChunkSize != 8<<20 || len(det.Chunks) != n || sum != size {
			t.Fatalf("%s: %d × %d, %d bytes", what, len(det.Chunks), det.ChunkSize, sum)
		}
	}
	done := detail(d.ID)
	allDone("finished", done, 8, 64<<20)
	// Its partial and resume file are gone, so the details name neither:
	// they name the file.
	if done.PartFile != "" || done.ResumeFile != "" {
		t.Fatalf("finished, it names files that are gone: %q, %q", done.PartFile, done.ResumeFile)
	}
	if want := filepath.Join(root.Path, "loras", "big.safetensors"); done.Path != want {
		t.Fatalf("finished, its file is %q, not %q", done.Path, want)
	}
	if det.PartFile == "" || det.ResumeFile == "" || det.Path != "" {
		t.Fatalf("paused, it names %q, %q and %q", det.PartFile, det.ResumeFile, det.Path)
	}

	whole := ts.Add("whole.safetensors", 1<<20)
	whole.Set(func(b *testserver.Behaviour) { b.NoLength = true; b.Rate = 2 << 20 })
	w := queueIt(whole)
	var running Detail
	until("the whole file to run", func() bool { running = detail(w.ID); return running.State == Downloading })
	if running.ChunkSize != 0 || len(running.Chunks) != 0 {
		t.Fatalf("fetched whole: %d × %d", len(running.Chunks), running.ChunkSize)
	}
	waitDone(t, q, w.ID)
	allDone("fetched whole, finished", detail(w.ID), 1, 1<<20)
}

// addedPublic answers a look-up as for a name that resolved to public
// addresses when the link was added.
type addedPublic struct{ Resolver }

func (a addedPublic) Resolve(ctx context.Context, link string) (source.Resolved, error) {
	r, err := a.Resolver.Resolve(ctx, link)
	for i := range r.Files {
		r.Files[i].Local = false
	}
	return r, err
}

// A direct link added as public whose name leads into the person's network
// by its next probe (DNS rebinding) reaches nothing there: the download keeps
// the answer it was added with, and stops as denied.
func TestADownloadAddedAsPublicReachesNoLocalAddress(t *testing.T) {
	ts := testserver.New()
	defer ts.Close()
	f := ts.Add("aurora_xl_base.safetensors", 1<<20)
	client := httpx.NewTransfer(httpx.Options{RootCAs: ts.Certs()})
	q, root := realQueue(t, source.New(direct.New(client, direct.Options{})), client)
	q.opts.Resolver = addedPublic{q.opts.Resolver}
	// Its address stands in for what the name resolves to by then.
	r, err := q.Resolve(source.Typed(t.Context()), ts.URL(f.Name), false)
	if err != nil {
		t.Fatal(err)
	}
	// The look-up's connection, dialled as local, stays idle in the
	// client's pool, and must carry nothing for a download added as public.
	asked := f.Stats().Requests
	d, err := q.AddResolved(t.Context(), r.ID, Pick{Dest: &Folder{Root: root.ID, Path: "checkpoints"}})
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		got, _ := q.Get(t.Context(), d.ID)
		if got.State == Failed {
			if got.Error == nil || got.Error.Code != source.CodeAddAgain {
				t.Fatalf("failed with %+v, want denied", got.Error)
			}
			break
		}
		if got.State == Done || time.Now().After(deadline) {
			t.Fatalf("%+v", got)
		}
	}
	if n := f.Stats().Requests; n != asked {
		t.Fatalf("the server was sent %d requests after the link was added", n-asked)
	}
}

// waitFor waits for download id to reach state, failing on another end.
func waitFor(t *testing.T, q *Queue, id int64, state State) Download {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		got, _ := q.Get(t.Context(), id)
		if got.State == state {
			return got
		}
		if got.State == Done || got.State == Failed || time.Now().After(deadline) {
			t.Fatalf("waiting for %s: %+v, %+v", state, got, got.Error)
		}
	}
}

// A NAS on a LAN with global IPv6 has a private address and a public one: a
// link typed to it over plain HTTP is local, and downloads from the private
// address alone, the global one never dialled.
func TestADualStackNASDownloadsFromItsPrivateAddress(t *testing.T) {
	ts := testserver.New()
	defer ts.Close()
	f := ts.Add("aurora_xl_base.safetensors", 1<<20)
	global := netip.MustParseAddr("2606:4700:4700::1111")
	lookup := func(_ context.Context, _, host string) ([]netip.Addr, error) {
		if host != "nas.test" {
			return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
		}
		return []netip.Addr{global, netip.MustParseAddr("127.0.0.1")}, nil
	}
	var mu sync.Mutex
	var dialled []string
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		mu.Lock()
		dialled = append(dialled, addr)
		mu.Unlock()
		if host, _, _ := net.SplitHostPort(addr); host != "127.0.0.1" {
			return nil, &net.OpError{Op: "dial", Net: network, Err: syscall.ENETUNREACH}
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	client := httpx.NewTransfer(httpx.Options{RootCAs: ts.Certs(), Lookup: lookup, Dial: dial})
	q, root := realQueue(t, source.New(direct.New(client, direct.Options{Lookup: lookup})), client)
	r, err := q.Resolve(source.Typed(t.Context()), strings.Replace(ts.Plain, "127.0.0.1", "nas.test", 1)+"/"+f.Name, false)
	if err != nil {
		t.Fatal(err)
	}
	d, err := q.AddResolved(t.Context(), r.ID, Pick{Dest: &Folder{Root: root.ID, Path: "checkpoints"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := waitFor(t, q, d.ID, Done); got.DoneBytes != f.Size() {
		t.Fatalf("done: %+v", got)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, a := range dialled {
		if host, _, _ := net.SplitHostPort(a); host != "127.0.0.1" {
			t.Fatalf("dialled %v, the global address among them", dialled)
		}
	}
}

// An https download from before schema 23 counts as not local: one to the
// person's own network says to cancel it and add its link again in Add, and
// the link added again downloads.
func TestADownloadFromBeforeSchema23IsAddedAgain(t *testing.T) {
	ts := testserver.New()
	defer ts.Close()
	f := ts.Add("aurora_xl_base.safetensors", 1<<20)
	client := httpx.NewTransfer(httpx.Options{RootCAs: ts.Certs()})
	q, root := realQueue(t, source.New(direct.New(client, direct.Options{})), client)
	to := &Folder{Root: root.ID, Path: "checkpoints"}
	no := false
	r, err := q.Resolve(source.Typed(t.Context()), ts.URL(f.Name), false)
	if err != nil {
		t.Fatal(err)
	}
	d, err := q.AddResolved(t.Context(), r.ID, Pick{Dest: to, Start: &no})
	if err != nil {
		t.Fatal(err)
	}
	// As the migration leaves an https row.
	if err := q.db.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE downloads SET local = 0 WHERE id = ?`, d.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Resume(t.Context(), d.ID); err != nil {
		t.Fatal(err)
	}
	failed := waitFor(t, q, d.ID, Failed)
	// It was added to the person's network before the column could say so:
	// told it wasn't added as such a link, not that its link moved there.
	if failed.Error == nil || failed.Error.Code != source.CodeAddAgain || !strings.HasPrefix(failed.Error.Message, "The download wasn't added as a link to your own network") {
		t.Fatalf("failed with %+v", failed.Error)
	}
	if _, err := q.Cancel(t.Context(), d.ID, DeletePartial); err != nil {
		t.Fatal(err)
	}
	r, err = q.Resolve(source.Typed(t.Context()), ts.URL(f.Name), false)
	if err != nil {
		t.Fatal(err)
	}
	again, err := q.AddResolved(t.Context(), r.ID, Pick{Dest: to})
	if err != nil {
		t.Fatal(err)
	}
	if got := waitFor(t, q, again.ID, Done); got.DoneBytes != f.Size() {
		t.Fatalf("done: %+v", got)
	}
}

// A download added as public whose name has a private address too by the
// time it runs is fetched from its public one alone: the kept answer goes
// to the transfer as well as the probe.
func TestADownloadAddedAsPublicIsFetchedFromItsPublicAddress(t *testing.T) {
	ts := testserver.New()
	defer ts.Close()
	f := ts.Add("aurora_xl_base.safetensors", 1<<20)
	at, _ := url.Parse(ts.URL(f.Name))
	port := at.Port()
	public := netip.MustParseAddr("93.184.215.14")
	var mu sync.Mutex
	addrs := []netip.Addr{public}
	var private int
	lookup := func(context.Context, string, string) ([]netip.Addr, error) {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(addrs), nil
	}
	// The public address stands for the test server; 127.0.0.1 is the
	// private one the name gains.
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, _ := net.SplitHostPort(addr)
		if host != public.String() {
			mu.Lock()
			private++
			mu.Unlock()
		}
		return (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort("127.0.0.1", port))
	}
	client := httpx.NewTransfer(httpx.Options{RootCAs: ts.Certs(), Lookup: lookup, Dial: dial,
		Proxy: func(*http.Request) (*url.URL, error) { return nil, nil }})
	q, root := realQueue(t, source.New(direct.New(client, direct.Options{Lookup: lookup})), client)
	no := false
	r, err := q.Resolve(source.Typed(t.Context()), "https://files.example.com:"+port+"/"+f.Name, false)
	if err != nil {
		t.Fatal(err)
	}
	d, err := q.AddResolved(t.Context(), r.ID, Pick{Dest: &Folder{Root: root.ID, Path: "checkpoints"}, Start: &no})
	if err != nil {
		t.Fatal(err)
	}
	client.CloseIdleConnections()
	mu.Lock()
	addrs = []netip.Addr{netip.MustParseAddr("127.0.0.1"), public}
	mu.Unlock()
	if _, err := q.Resume(t.Context(), d.ID); err != nil {
		t.Fatal(err)
	}
	if got := waitFor(t, q, d.ID, Done); got.DoneBytes != f.Size() {
		t.Fatalf("done: %+v", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if private != 0 {
		t.Fatalf("the private address was dialled %d times", private)
	}
}

// Behind a captive portal or a DNS filter every name answers with a private
// address for a while: a download added as public is refused there, before
// any connection, and tried again, not dropped. Once the name answers as
// before, Retry downloads it.
func TestADownloadBehindAPortalDownloadsOnceTheNameIsBack(t *testing.T) {
	ts := testserver.New()
	defer ts.Close()
	f := ts.Add("aurora_xl_base.safetensors", 1<<20)
	at, _ := url.Parse(ts.URL(f.Name))
	public, portal := netip.MustParseAddr("93.184.215.14"), netip.MustParseAddr("10.0.0.1")
	var mu sync.Mutex
	answer := public
	lookup := func(context.Context, string, string) ([]netip.Addr, error) {
		mu.Lock()
		defer mu.Unlock()
		return []netip.Addr{answer}, nil
	}
	// The public address stands for the test server; the portal's is never
	// dialled, as it is refused first.
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		if host, _, _ := net.SplitHostPort(addr); host != public.String() {
			t.Errorf("dialled %s", addr)
		}
		return (&net.Dialer{}).DialContext(ctx, network, at.Host)
	}
	client := httpx.NewTransfer(httpx.Options{RootCAs: ts.Certs(), Lookup: lookup, Dial: dial,
		Proxy: func(*http.Request) (*url.URL, error) { return nil, nil }})
	q, root := realQueue(t, source.New(direct.New(client, direct.Options{Lookup: lookup})), client)
	no := false
	r, err := q.Resolve(source.Typed(t.Context()), "https://files.example.com:"+at.Port()+"/"+f.Name, false)
	if err != nil {
		t.Fatal(err)
	}
	d, err := q.AddResolved(t.Context(), r.ID, Pick{Dest: &Folder{Root: root.ID, Path: "checkpoints"}, Start: &no})
	if err != nil {
		t.Fatal(err)
	}
	client.CloseIdleConnections()
	mu.Lock()
	answer = portal
	mu.Unlock()
	if _, err := q.Resume(t.Context(), d.ID); err != nil {
		t.Fatal(err)
	}
	failed := waitFor(t, q, d.ID, Failed)
	if failed.Error == nil || failed.Error.Code != source.CodeAddAgain || failed.RetryAt == nil {
		t.Fatalf("behind the portal: %+v %+v", failed, failed.Error)
	}
	mu.Lock()
	answer = public
	mu.Unlock()
	if _, err := q.Retry(t.Context(), d.ID); err != nil {
		t.Fatal(err)
	}
	if got := waitFor(t, q, d.ID, Done); got.DoneBytes != f.Size() {
		t.Fatalf("done: %+v", got)
	}
}
