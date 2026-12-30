package selfupdate

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/store"
)

// release is what a test's release server serves.
type release struct {
	tag             string
	zip, sums, sig  []byte
	assetsElsewhere bool // its files' links redirect, as GitHub's do
}

// makeZip makes a release's zip of files, name to content.
func makeZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, name := range []string{ExeName, VersionName, "LICENSE", "NOTICE", "THIRD-PARTY-NOTICES.txt", "../evil.exe", "extra.dll"} {
		body, ok := files[name]
		if !ok {
			continue
		}
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(body))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// signed is a release of zip signed with key: its sums name zip's hash.
func signed(key ed25519.PrivateKey, tag string, z []byte) release {
	sum := sha256.Sum256(z)
	sums := []byte(hex.EncodeToString(sum[:]) + "  " + ZipName + "\n")
	return release{tag: tag, zip: z, sums: sums, sig: []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(key, sums)) + "\n")}
}

// fixture is an updater of v0.9.0 against a release server of its own.
type fixture struct {
	t    *testing.T
	jobs *jobs.Runner
	u    *Updater
	srv  *httptest.Server
	dir  string
	exe  string
	sub  *events.Subscription
	mu   sync.Mutex
	rel  release
	key  ed25519.PrivateKey
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(nil)
	f := &fixture{t: t, dir: t.TempDir(), key: priv}
	f.exe = filepath.Join(t.TempDir(), ExeName)
	os.WriteFile(f.exe, []byte("the running exe"), 0o755)
	f.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		rel := f.rel
		f.mu.Unlock()
		base := "https://" + r.Host
		switch r.URL.Path {
		case "/releases/latest":
			asset := func(name string) map[string]any {
				link := base + "/files/" + name
				if rel.assetsElsewhere {
					link = base + "/download/" + name
				}
				return map[string]any{"name": name, "browser_download_url": link, "size": 1}
			}
			json.NewEncoder(w).Encode(map[string]any{"tag_name": rel.tag, "body": "What changed.", "published_at": "2026-11-02T10:00:00Z",
				"html_url": "https://github.com/doatech/ModelGrimoire/releases/tag/" + rel.tag,
				"assets":   []any{asset(ZipName), asset(SumsName), asset(SigName)}})
		case "/download/" + ZipName, "/download/" + SumsName, "/download/" + SigName:
			http.Redirect(w, r, base+"/files/"+strings.TrimPrefix(r.URL.Path, "/download/"), http.StatusFound)
		case "/files/" + ZipName:
			w.Write(rel.zip)
		case "/files/" + SumsName:
			w.Write(rel.sums)
		case "/files/" + SigName:
			w.Write(rel.sig)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	pool := x509.NewCertPool()
	pool.AddCert(f.srv.Certificate())
	log := slog.New(slog.DiscardHandler)
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "grimoire.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	hub := events.New("run")
	f.sub = hub.Subscribe(1000)
	runner, err := jobs.New(t.Context(), db, hub, log)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() { runner.Run(ctx) })
	t.Cleanup(func() {
		f.sub.Close()
		cancel()
		wg.Wait()
		db.Close()
	})
	f.jobs = runner
	opts := httpx.Options{RootCAs: pool}
	f.u = New(Options{Releases: f.srv.URL + "/releases", API: httpx.NewAPI(opts), Files: httpx.NewTransfer(opts), Key: pub,
		Version: "v0.9.0", Dir: f.dir, Exe: f.exe, Jobs: runner, Events: hub, Local: true, Log: log})
	return f
}

func (f *fixture) serve(r release) {
	f.mu.Lock()
	f.rel = r
	f.mu.Unlock()
}

// run runs a job the updater started and answers it and its Activity text.
func (f *fixture) run(j jobs.Job, err error) (jobs.Job, string) {
	t := f.t
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	var text string
	for deadline := time.After(time.Minute); ; {
		select {
		case e := <-f.sub.C():
			switch e.Type {
			case "activity.added":
				var a jobs.Entry
				if json.Unmarshal(e.Data, &a) == nil && a.Ref["job"] == j.ID {
					text = a.Text
				}
			case "job.done":
				var done jobs.Job
				if json.Unmarshal(e.Data, &done) == nil && done.ID == j.ID {
					return done, text
				}
			}
		case <-deadline:
			t.Fatalf("job %d didn't end", j.ID)
		}
	}
}

var goodFiles = map[string]string{ExeName: "the new exe", VersionName: "v0.9.1\n", "LICENSE": "GPL", "NOTICE": "n", "THIRD-PARTY-NOTICES.txt": "t"}

// A good update is found, downloaded, checked and staged beside the exe,
// links that redirect followed; the swap at the next start finds it.
func TestAGoodUpdateInstalls(t *testing.T) {
	f := newFixture(t)
	r := signed(f.key, "v0.9.1", makeZip(t, goodFiles))
	r.assetsElsewhere = true
	f.serve(r)
	if done, text := f.run(f.u.CheckNow(t.Context(), true)); done.State != jobs.Done || text != "Model Grimoire v0.9.1 is available. Install it from Settings › About." {
		t.Fatalf("the check ended %s, saying %q: %+v", done.State, text, done.Error)
	}
	st := f.u.Status()
	if st.Available == nil || st.Available.Version != "v0.9.1" || st.Available.Notes != "What changed." {
		t.Fatalf("status %+v", st)
	}
	restarted := false
	done, text := f.run(f.u.Install(t.Context(), func() { restarted = true }))
	if done.State != jobs.Done || !strings.Contains(text, "v0.9.1 is downloaded") || !restarted {
		t.Fatalf("the install ended %s, saying %q, restarted %v: %+v", done.State, text, restarted, done.Error)
	}
	if b, _ := os.ReadFile(f.exe + ".new"); string(b) != "the new exe" {
		t.Fatalf("the new exe holds %q", b)
	}
	if b, _ := os.ReadFile(f.exe); string(b) != "the running exe" {
		t.Fatalf("the running exe was touched: %q", b)
	}
	s, err := readStaged(f.dir)
	if err != nil || s.From != "v0.9.0" || s.To != "v0.9.1" || s.Exe != f.exe+".new" {
		t.Fatalf("staged %+v %v", s, err)
	}
	if f.u.Status().Staged != "v0.9.1" {
		t.Fatalf("status %+v", f.u.Status())
	}
	if _, err := os.Stat(filepath.Join(f.dir, "update", ZipName)); err == nil {
		t.Fatal("the zip was kept")
	}
}

// The exe an install writes is taken from the zip it checked, through the
// reader that checked it: a zip under the release's name in the update folder
// isn't read, and the hash staged is the checked exe's.
func TestAnInstallUnpacksTheZipItChecked(t *testing.T) {
	f := newFixture(t)
	good := makeZip(t, map[string]string{ExeName: "the signed exe", VersionName: "v0.9.1\n"})
	r := signed(f.key, "v0.9.1", good)
	released, _ := ParseVersion("v0.9.1")
	running, _ := ParseVersion("v0.9.0")
	v, zr, err := verify(f.u.opts.Key, r.sums, r.sig, bytes.NewReader(good), int64(len(good)), released, running)
	if err != nil {
		t.Fatalf("the signed zip was refused: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(f.dir, "update"), 0o755); err != nil {
		t.Fatal(err)
	}
	other := makeZip(t, map[string]string{ExeName: "another exe", VersionName: "v0.9.1\n"})
	if err := os.WriteFile(filepath.Join(f.dir, "update", ZipName), other, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := f.u.writeExe(zr, v); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(f.exe + ".new"); string(b) != "the signed exe" {
		t.Fatalf("the new exe holds %q", b)
	}
	sum := sha256.Sum256([]byte("the signed exe"))
	if s, err := readStaged(f.dir); err != nil || s.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("staged %+v %v, not the checked exe's hash", s, err)
	}
}

// An install writes its download to no name in the update folder: a link
// under the release zip's name is removed, and the file it leads to is left
// as it is.
func TestAnInstallWritesNoZipByName(t *testing.T) {
	f := newFixture(t)
	f.serve(signed(f.key, "v0.9.1", makeZip(t, goodFiles)))
	kept := filepath.Join(t.TempDir(), "kept")
	if err := os.WriteFile(kept, []byte("the person's file"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(f.dir, "update"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(f.dir, "update", ZipName)
	if err := os.Symlink(kept, link); err != nil {
		t.Skip(err)
	}
	f.run(f.u.CheckNow(t.Context(), true))
	if done, text := f.run(f.u.Install(t.Context(), nil)); done.State != jobs.Done {
		t.Fatalf("the install ended %s, saying %q: %+v", done.State, text, done.Error)
	}
	if b, _ := os.ReadFile(kept); string(b) != "the person's file" {
		t.Fatalf("the file the link leads to holds %d bytes of something else", len(b))
	}
	if b, _ := os.ReadFile(f.exe + ".new"); string(b) != "the new exe" {
		t.Fatalf("the new exe holds %q", b)
	}
	if _, err := os.Lstat(link); err == nil {
		t.Fatal("the link was kept")
	}
}

// A zip the checks passed that has no exe is refused, not unpacked.
func TestAZipWithoutAnExeIsNotUnpacked(t *testing.T) {
	f := newFixture(t)
	b := makeZip(t, map[string]string{VersionName: "v0.9.1\n"})
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	v, _ := ParseVersion("v0.9.1")
	if err := f.u.writeExe(zr, v); apperr.From(err).Code != CodeBadZip {
		t.Fatalf("writeExe answered %v", err)
	}
	if _, err := os.Stat(f.exe + ".new"); err == nil {
		t.Fatal("an exe was written")
	}
}

// A bad signature, a wrong hash, an older version and a zip entry that
// leaves its folder are each refused, saying which (issue #111), and nothing
// is staged.
func TestABadUpdateIsRefusedSayingWhich(t *testing.T) {
	_, other, _ := ed25519.GenerateKey(nil)
	cases := []struct {
		name string
		make func(f *fixture) release
		code apperr.Code
		says string
	}{
		{"a bad signature", func(f *fixture) release { return signed(other, "v0.9.1", makeZip(t, goodFiles)) }, CodeBadSignature, "isn’t signed with Model Grimoire’s key"},
		{"a wrong hash", func(f *fixture) release {
			r := signed(f.key, "v0.9.1", makeZip(t, goodFiles))
			r.zip = makeZip(t, map[string]string{ExeName: "something else", VersionName: "v0.9.1"})
			return r
		}, CodeBadHash, "doesn’t match its signed hash"},
		{"an older version in a newer release", func(f *fixture) release {
			return signed(f.key, "v0.9.1", makeZip(t, map[string]string{ExeName: "old", VersionName: "v0.8.0"}))
		}, CodeBadZip, `is version "v0.8.0", not v0.9.1`},
		{"an entry that leaves its folder", func(f *fixture) release {
			return signed(f.key, "v0.9.1", makeZip(t, map[string]string{ExeName: "x", VersionName: "v0.9.1", "../evil.exe": "x"}))
		}, CodeBadZip, `"../evil.exe", a path outside its folder`},
		{"an entry a release doesn't hold", func(f *fixture) release {
			return signed(f.key, "v0.9.1", makeZip(t, map[string]string{ExeName: "x", VersionName: "v0.9.1", "extra.dll": "x"}))
		}, CodeBadZip, `"extra.dll", which no release contains`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			f.serve(c.make(f))
			f.run(f.u.CheckNow(t.Context(), true))
			done, text := f.run(f.u.Install(t.Context(), nil))
			if done.State != jobs.Failed || done.Error.Code != c.code || !strings.Contains(done.Error.Message, c.says) || !strings.Contains(text, c.says) {
				t.Fatalf("ended %s %+v, saying %q; want %s …%s…", done.State, done.Error, text, c.code, c.says)
			}
			// A refusal reads once, as a sentence: no "wasn't installed" twice.
			if c.code == CodeBadSignature && text != "v0.9.1 wasn’t installed: the update isn’t signed with Model Grimoire’s key." {
				t.Fatalf("Activity says %q", text)
			}
			if _, err := os.Stat(f.exe + ".new"); err == nil {
				t.Fatal("a refused update's exe was written")
			}
			if _, err := readStaged(f.dir); err == nil {
				t.Fatal("a refused update was staged")
			}
		})
	}
}

// An older or the same release isn't offered; a newer one is, once.
func TestOnlyANewerReleaseIsOffered(t *testing.T) {
	for _, tag := range []string{"v0.8.9", "v0.9.0", "v0.9.0-rc.1"} {
		f := newFixture(t)
		f.serve(signed(f.key, tag, makeZip(t, goodFiles)))
		if done, text := f.run(f.u.CheckNow(t.Context(), true)); done.State != jobs.Done || text != "Checked for Model Grimoire updates: this version is the latest." || f.u.Status().Available != nil {
			t.Fatalf("%s: %s %q %+v", tag, done.State, text, f.u.Status())
		}
		if _, err := f.u.Install(t.Context(), nil); apperr.From(err).Code != apperr.Conflict {
			t.Fatalf("%s: Install with nothing found answered %v", tag, err)
		}
	}
}

// The checks run in order, the version last: Verify refuses a release no
// newer than the one running.
func TestVerifyRefusesAVersionNoNewer(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	r := signed(priv, "v0.9.0", makeZip(t, map[string]string{ExeName: "x", VersionName: "v0.9.0"}))
	p := filepath.Join(t.TempDir(), ZipName)
	os.WriteFile(p, r.zip, 0o644)
	v090, _ := ParseVersion("v0.9.0")
	_, err := Verify(pub, r.sums, r.sig, p, v090, v090)
	if apperr.From(err).Code != CodeNotNewer || !strings.Contains(err.Error(), "not newer than v0.9.0") {
		t.Fatalf("Verify answered %v", err)
	}
}

func TestVersionsCompareAsSemVer(t *testing.T) {
	order := []string{"v0.9.0-alpha", "v0.9.0-alpha.1", "v0.9.0-alpha.beta", "v0.9.0-beta.2", "v0.9.0-beta.11", "v0.9.0-rc.1", "v0.9.0", "0.9.1", "v0.10.0", "v1.0.0"}
	for i := range order {
		for j := range order {
			a, ok1 := ParseVersion(order[i])
			b, ok2 := ParseVersion(order[j])
			if !ok1 || !ok2 {
				t.Fatalf("%s or %s isn't read", order[i], order[j])
			}
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			if got := a.Compare(b); got != want {
				t.Errorf("%s vs %s: %d, want %d", order[i], order[j], got, want)
			}
		}
	}
	for _, bad := range []string{"", "v1", "v1.2", "v1.2.x", "v01.2.3", "1.2.3.4"} {
		if _, ok := ParseVersion(bad); ok {
			t.Errorf("%q was read", bad)
		}
	}
}

// A development build, or one without the key, doesn't update itself.
func TestABuildWithoutTheKeyDoesntUpdate(t *testing.T) {
	for _, c := range []struct {
		version string
		key     ed25519.PublicKey
		byHand  bool // the Linux build: the release's zip would put a Windows exe in its place
	}{
		{"0.0.0-dev", make(ed25519.PublicKey, ed25519.PublicKeySize), false},
		{"v0.9.0", nil, false},
		{"v0.9.0", make(ed25519.PublicKey, ed25519.PublicKeySize), true},
	} {
		u := New(Options{Version: c.version, Key: c.key, ByHand: c.byHand, Dir: t.TempDir(), Log: slog.New(slog.DiscardHandler)})
		if u.Status().Why == "" {
			t.Errorf("%s with key %v updates itself", c.version, c.key != nil)
		}
		if _, err := u.CheckNow(t.Context(), true); apperr.From(err).Code != apperr.Conflict {
			t.Errorf("%s: a check answered %v", c.version, err)
		}
		if _, err := u.Install(t.Context(), nil); err == nil {
			t.Errorf("%s: an install was taken", c.version)
		}
	}
	if PublicKey(ReleaseKey) == nil && ReleaseKey != "" {
		t.Fatal("ReleaseKey isn't an Ed25519 public key in base64")
	}
}

// A second install while one waits its turn is refused; one stopped before
// it ran doesn't hold the next back.
func TestOneInstallAtATime(t *testing.T) {
	f := newFixture(t)
	f.serve(signed(f.key, "v0.9.1", makeZip(t, goodFiles)))
	f.run(f.u.CheckNow(t.Context(), true))
	// The network lane is held, so the install waits its turn.
	hold := make(chan struct{})
	held, err := f.jobs.Add(t.Context(), jobs.Spec{Kind: "hold", Lane: jobs.Network, Title: "Holding the lane", ByPerson: true},
		func(ctx context.Context, _ *jobs.Task) error { <-hold; return nil })
	if err != nil {
		t.Fatal(err)
	}
	first, err := f.u.Install(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.u.Install(t.Context(), nil); apperr.From(err).Code != apperr.Busy {
		t.Fatalf("a second install answered %v", err)
	}
	if _, err := f.u.CheckNow(t.Context(), true); err != nil {
		t.Fatalf("a check beside an install: %v", err)
	}
	if _, err := f.u.CheckNow(t.Context(), true); apperr.From(err).Code != apperr.Busy {
		t.Fatalf("a second check answered %v", err)
	}
	if _, err := f.jobs.Stop(t.Context(), first.ID); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
		if j, _ := f.jobs.Get(t.Context(), first.ID); j.State == jobs.Cancelled {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the install wasn't stopped")
		}
	}
	if _, err := f.u.Install(t.Context(), nil); err != nil {
		t.Fatalf("an install after one stopped before it ran: %v", err)
	}
	close(hold)
	_ = held
}

// A check that fails tells the page, so About says why.
func TestAFailedCheckTellsThePage(t *testing.T) {
	f := newFixture(t)
	f.srv.Close()
	j, err := f.u.CheckNow(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.After(time.Minute); ; {
		select {
		case e := <-f.sub.C():
			if e.Type != "update.changed" {
				continue
			}
			var st Status
			json.Unmarshal(e.Data, &st)
			if st.Error == "" {
				t.Fatalf("update.changed without the error: %+v", st)
			}
			f.run(j, nil)
			return
		case <-deadline:
			t.Fatal("no update.changed after a failed check")
		}
	}
}

// A check that fails, and one that finds nothing new, each say so in
// Activity; a release is said to be out once, across restarts.
func TestEveryCheckSaysWhatItFound(t *testing.T) {
	f := newFixture(t)
	f.serve(signed(f.key, "v0.9.1", makeZip(t, goodFiles)))
	if _, text := f.run(f.u.CheckNow(t.Context(), true)); text != "Model Grimoire v0.9.1 is available. Install it from Settings › About." {
		t.Fatalf("first: %q", text)
	}
	// A new run of the same data folder.
	u := New(f.u.opts)
	f.u = u
	if _, text := f.run(f.u.CheckNow(t.Context(), false)); text != "Checked for Model Grimoire updates: v0.9.1, found earlier, is still the latest." {
		t.Fatalf("after a restart: %q", text)
	}
	f.srv.Close()
	if done, text := f.run(f.u.CheckNow(t.Context(), true)); done.State != jobs.Failed || !strings.HasPrefix(text, "Couldn’t check for Model Grimoire updates: GitHub couldn’t be reached") {
		t.Fatalf("failed: %s %q", done.State, text)
	}
}

// A zip without VERSION says so.
func TestAZipWithoutAVersionSaysSo(t *testing.T) {
	if err := checkEntries(entriesOf(t, map[string]string{ExeName: "x"})); err == nil || apperr.From(err).Message != "The update’s zip doesn’t contain VERSION." {
		t.Fatalf("%v", err)
	}
}

func entriesOf(t *testing.T, files map[string]string) []*zip.File {
	t.Helper()
	b := makeZip(t, files)
	r, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	return r.File
}

// The parsers of what a release server sends never panic, and a version read
// writes back as it was read.
func FuzzParseVersion(f *testing.F) {
	for _, s := range []string{"v0.9.1", "1.2.3-rc.1+build", "v01.2.3", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		v, ok := ParseVersion(s)
		if !ok {
			return
		}
		if w, ok := ParseVersion(v.String()); !ok || w.Compare(v) != 0 {
			t.Fatalf("%q read as %v, which reads back as %v", s, v, w)
		}
	})
}

func FuzzSumOf(f *testing.F) {
	f.Add([]byte(strings.Repeat("a", 64) + "  " + ZipName + "\n"))
	f.Add([]byte(strings.Repeat("A", 64) + " *" + ZipName))
	f.Fuzz(func(t *testing.T, sums []byte) {
		if sum, ok := sumOf(sums, ZipName); ok && len(sum) != 64 {
			t.Fatalf("a sum of %d characters", len(sum))
		}
	})
}
