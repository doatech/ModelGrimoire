// Package selfupdate finds, checks and installs a new release of the
// portable build (docs/spec.md, § 12 "Self-update"; docs/security.md,
// "Self-update archives" and "Releases").
//
// A check asks GitHub for the latest release and compares its version. An
// install downloads its zip, SHA256SUMS and SHA256SUMS.sig, and refuses them
// unless the signature is valid for the key built into the exe, the zip's
// hash is the one the sums name, every entry of the zip is one of a
// release's files, and the version the zip holds is the one released and
// newer than this one. Only then is the new exe written, from the bytes that
// were checked, beside the running one, as <exe>.new, and staged: it is
// swapped in when the app next starts, by the old exe, which waits for the
// new one to report in and puts itself and the database copy back when it
// doesn't (swap.go). User data is never touched but for that copy.
package selfupdate

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/jobs"
)

// Limits on what a release may send (docs/security.md, "The network").
const (
	maxZip     = 100 << 20
	maxSums    = 64 << 10
	maxSig     = 1 << 10
	maxAnswer  = 1 << 20 // GitHub's answer about the release
	maxNotes   = 8 << 10
	checkEvery = 24 * time.Hour
	firstCheck = time.Minute // after start, so it doesn't slow it
)

// Options are what the updater needs.
type Options struct {
	// Releases is the repository's releases API:
	// https://api.github.com/repos/doatech/ModelGrimoire/releases. Tests point
	// it at a server of their own.
	Releases string
	API      httpx.Doer // GitHub's API: NewAPI
	Files    httpx.Doer // the release's files: NewTransfer, redirects followed by hand
	Key      ed25519.PublicKey
	Version  string // the running one
	Dir      string // the data folder: the staged note goes in its update folder
	Exe      string // the running exe; the new one is written beside it
	Jobs     *jobs.Runner
	Events   *events.Hub
	Check    func() bool // whether to check by itself, every day (Settings › About)
	Local    bool        // tests: the release server is on 127.0.0.1
	// ByHand says releases are installed by hand here: an update is the
	// Windows zip, so a build for another system doesn't update itself.
	ByHand bool
	Log    *slog.Logger
}

// Release is a release newer than this one.
type Release struct {
	Version   string    `json:"version"`
	Notes     string    `json:"notes"`
	Published time.Time `json:"published"`
	Page      string    `json:"page"` // its page on GitHub
	zip, sums string
	sig       string
}

// Status is what Settings › About shows (`GET /api/update`).
type Status struct {
	Current   string     `json:"current"`
	Available *Release   `json:"available"` // a newer release, null for none
	Staged    string     `json:"staged"`    // the version installed when the app next starts; "" for none
	Checked   *time.Time `json:"checked"`   // the last check that answered, null for none
	Error     string     `json:"error"`     // why the last check failed; "" when it didn't
	// Why says why this build can't update itself ("" when it can): a
	// development build, or one without the release key.
	Why string `json:"why"`
}

// Updater checks for and installs new releases.
type Updater struct {
	opts Options
	log  *slog.Logger

	mu     sync.Mutex
	status Status
	told   string // the version Activity was told is out (update/told, kept across runs)
	// starting serializes starting a job, and holds the last check's and
	// install's job, which the runner says is still queued or running.
	starting             sync.Mutex
	checkJob, installJob int64
}

// New builds an updater; Run checks every day.
func New(opts Options) *Updater {
	u := &Updater{opts: opts, log: opts.Log.With("component", "selfupdate")}
	u.status.Current = opts.Version
	if b, err := os.ReadFile(toldPath(opts.Dir)); err == nil {
		u.told = strings.TrimSpace(string(b))
	}
	if s, err := readStaged(opts.Dir); err == nil && s.From == opts.Version {
		u.status.Staged = s.To
	}
	switch _, ok := ParseVersion(opts.Version); {
	case !ok || strings.Contains(opts.Version, "-dev"):
		u.status.Why = "This is a development build, so it can’t update itself."
	case len(opts.Key) != ed25519.PublicKeySize:
		u.status.Why = "This build has no key to verify updates with, so it can’t update itself."
	case opts.ByHand:
		u.status.Why = "This build doesn’t update itself: download a new release from GitHub."
	}
	return u
}

// Status answers what is known now.
func (u *Updater) Status() Status {
	u.mu.Lock()
	defer u.mu.Unlock()
	s := u.status
	if s.Available != nil {
		r := *s.Available
		s.Available = &r
	}
	return s
}

// Run checks a minute after start, then every day, while the setting is on.
func (u *Updater) Run(ctx context.Context) {
	wait := firstCheck
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = checkEvery
		if u.opts.Check != nil && !u.opts.Check() || u.Status().Why != "" {
			continue
		}
		if _, err := u.CheckNow(ctx, false); err != nil {
			u.log.Warn("couldn't start the update check", "err", err)
		}
	}
}

// CheckNow starts a check for a newer release: a network job.
func (u *Updater) CheckNow(ctx context.Context, byPerson bool) (jobs.Job, error) {
	if why := u.Status().Why; why != "" {
		return jobs.Job{}, apperr.New(apperr.Conflict, why)
	}
	u.starting.Lock()
	defer u.starting.Unlock()
	if u.live(ctx, u.checkJob) {
		return jobs.Job{}, apperr.New(apperr.Busy, "Model Grimoire is already checking for updates.")
	}
	j, err := u.opts.Jobs.Add(ctx, jobs.Spec{Kind: "app-update-check", Lane: jobs.Network, Title: "Checking for Model Grimoire updates", ByPerson: byPerson},
		func(ctx context.Context, t *jobs.Task) error {
			r, err := u.latest(ctx)
			now := time.Now().UTC()
			u.mu.Lock()
			if err != nil {
				u.status.Error = apperr.From(err).Message
			} else {
				u.status.Error, u.status.Checked, u.status.Available = "", &now, r
			}
			news := r != nil && r.Version != u.told && r.Version != u.status.Staged
			if news {
				u.told = r.Version
			}
			u.mu.Unlock()
			// Its Activity entry is written whatever it found, even nothing,
			// even when it failed; a release is said to be out once.
			say := func(text string) {
				if _, aerr := u.opts.Jobs.AddActivity(context.WithoutCancel(ctx), "update.checked", text, jobs.Ref{"job": t.ID()}); aerr != nil {
					u.log.Warn("couldn't add the update check to Activity", "err", aerr)
				}
			}
			if err != nil {
				u.changed() // the page says the check failed
				if ctx.Err() == nil {
					say("Couldn’t check for Model Grimoire updates: " + lower(apperr.From(err).Message) + ".")
				}
				return err
			}
			if news {
				os.MkdirAll(updateDir(u.opts.Dir), 0o700)
				if err := fsx.WriteFileAtomic(toldPath(u.opts.Dir), []byte(r.Version+"\n"), 0o600); err != nil {
					u.log.Warn("couldn't remember the release Activity was told of", "err", err)
				}
			}
			if r != nil && u.opts.Events != nil {
				u.opts.Events.Publish("update.available", map[string]string{"version": r.Version, "notes": r.Notes})
			}
			u.changed()
			switch {
			case r == nil:
				say("Checked for Model Grimoire updates: this version is the latest.")
			case news:
				if _, err := u.opts.Jobs.AddActivity(context.WithoutCancel(ctx), "update.found",
					fmt.Sprintf("Model Grimoire %s is available. Install it from Settings › About.", r.Version), jobs.Ref{"job": t.ID()}); err != nil {
					u.log.Warn("couldn't add the update to Activity", "err", err)
				}
			default:
				say(fmt.Sprintf("Checked for Model Grimoire updates: %s, found earlier, is still the latest.", r.Version))
			}
			return nil
		})
	if err == nil {
		u.checkJob = j.ID
	}
	return j, err
}

// live says whether job id is still queued or running, as the runner says: a
// job stopped before it ran never runs its function (docs/conventions.md).
func (u *Updater) live(ctx context.Context, id int64) bool {
	if id == 0 {
		return false
	}
	j, err := u.opts.Jobs.Get(ctx, id)
	return err == nil && (j.State == jobs.Queued || j.State == jobs.Running)
}

// changed tells the page the status changed.
func (u *Updater) changed() {
	if u.opts.Events != nil {
		u.opts.Events.Publish("update.changed", u.Status())
	}
}

// githubRelease is what GitHub's API says of a release.
type githubRelease struct {
	Tag        string    `json:"tag_name"`
	Body       string    `json:"body"`
	Draft      bool      `json:"draft"`
	Prerelease bool      `json:"prerelease"`
	Published  time.Time `json:"published_at"`
	Page       string    `json:"html_url"`
	Assets     []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
		Size int64  `json:"size"`
	} `json:"assets"`
}

// latest asks for the latest release; nil when it isn't newer than this
// one.
func (u *Updater) latest(ctx context.Context) (*Release, error) {
	if u.opts.Local {
		ctx = httpx.AllowLocal(ctx)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", u.opts.Releases+"/latest", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := u.opts.API.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		return nil, apperr.Wrap(err, apperr.Unreachable, "GitHub couldn’t be reached to check for updates. Check your network connection.")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil // no release yet
	}
	if resp.StatusCode != http.StatusOK {
		return nil, apperr.New(apperr.ServiceError, fmt.Sprintf("GitHub returned an unexpected response (HTTP %d) for the latest release.", resp.StatusCode))
	}
	var g githubRelease
	if err := json.NewDecoder(httpx.LimitReader(resp.Body, maxAnswer)).Decode(&g); err != nil {
		return nil, apperr.Wrap(err, apperr.ServiceError, "GitHub’s response about the latest release couldn’t be read.")
	}
	v, ok := ParseVersion(g.Tag)
	running, _ := ParseVersion(u.opts.Version)
	if !ok || g.Draft || g.Prerelease || v.Compare(running) <= 0 {
		return nil, nil
	}
	r := &Release{Version: v.String(), Notes: cut(g.Body, maxNotes), Published: g.Published.UTC()}
	if p, err := url.Parse(g.Page); err == nil && p.Scheme == "https" {
		r.Page = p.String()
	}
	for _, a := range g.Assets {
		p, err := url.Parse(a.URL)
		if err != nil || p.Scheme != "https" {
			continue
		}
		switch a.Name {
		case ZipName:
			r.zip = a.URL
		case SumsName:
			r.sums = a.URL
		case SigName:
			r.sig = a.URL
		}
	}
	if r.zip == "" || r.sums == "" || r.sig == "" {
		return nil, apperr.New(apperr.ServiceError, fmt.Sprintf("Release %s is missing its zip, SHA256SUMS or signature, so it can’t be installed.", r.Version))
	}
	return r, nil
}

// Install starts a job that downloads the release a check found, checks it,
// and stages it: it is swapped in when the app next starts. done runs once it
// is staged (the app restarts then, when the person asked to).
func (u *Updater) Install(ctx context.Context, done func()) (jobs.Job, error) {
	st := u.Status()
	switch {
	case st.Why != "":
		return jobs.Job{}, apperr.New(apperr.Conflict, st.Why)
	case st.Available == nil && st.Staged == "":
		return jobs.Job{}, apperr.New(apperr.Conflict, "There’s no update to install. Check for updates first.")
	}
	u.starting.Lock()
	defer u.starting.Unlock()
	if u.live(ctx, u.installJob) {
		return jobs.Job{}, apperr.New(apperr.Busy, "The update is already being installed.")
	}
	j, err := u.opts.Jobs.Add(ctx, jobs.Spec{Kind: "app-update", Lane: jobs.Network, Title: "Installing the Model Grimoire update", ByPerson: true},
		func(ctx context.Context, t *jobs.Task) error {
			if st.Available == nil || st.Available.Version == st.Staged {
				_, err := u.opts.Jobs.AddActivity(context.WithoutCancel(ctx), "update.ready",
					fmt.Sprintf("Model Grimoire %s is already downloaded. It’s installed the next time Model Grimoire starts.", st.Staged), jobs.Ref{"job": t.ID()})
				if done != nil {
					done() // staged already: only the restart is left
				}
				return err
			}
			r := *st.Available
			err := u.stage(ctx, t, r)
			if err != nil {
				text := fmt.Sprintf("%s wasn’t installed: %s.", r.Version, lower(apperr.From(err).Message))
				if ctx.Err() != nil {
					text = fmt.Sprintf("Installing %s was stopped.", r.Version)
				}
				u.opts.Jobs.AddActivity(context.WithoutCancel(ctx), "update.refused", text, jobs.Ref{"job": t.ID()})
				return err
			}
			u.mu.Lock()
			u.status.Staged = r.Version
			u.mu.Unlock()
			u.changed()
			_, err = u.opts.Jobs.AddActivity(context.WithoutCancel(ctx), "update.ready",
				fmt.Sprintf("Model Grimoire %s is downloaded. It’s installed the next time Model Grimoire starts.", r.Version), jobs.Ref{"job": t.ID()})
			if done != nil {
				done()
			}
			return err
		})
	if err == nil {
		u.installJob = j.ID
	}
	return j, err
}

// stage downloads r's files, checks them, and writes the new exe beside the
// running one. The zip is held in memory from its download to the exe's
// writing, never in a file: the bytes unpacked are the bytes checked.
func (u *Updater) stage(ctx context.Context, t *jobs.Task, r Release) error {
	if u.opts.Local {
		ctx = httpx.AllowLocal(ctx)
	}
	dir := filepath.Join(u.opts.Dir, "update")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	os.Remove(filepath.Join(dir, ZipName)) // one an earlier build's install left
	sums, err := u.fetch(ctx, r.sums, maxSums, nil)
	if err != nil {
		return err
	}
	sig, err := u.fetch(ctx, r.sig, maxSig, nil)
	if err != nil {
		return err
	}
	var z bytes.Buffer // maxZip at most
	if _, err := u.fetch(ctx, r.zip, maxZip, &progressWriter{w: &z, t: t}); err != nil {
		return err
	}
	released, _ := ParseVersion(r.Version)
	running, _ := ParseVersion(u.opts.Version)
	v, zr, err := verify(u.opts.Key, sums, sig, bytes.NewReader(z.Bytes()), int64(z.Len()), released, running)
	if err != nil {
		u.log.Warn("an update was refused", "version", r.Version, "err", err)
		return err
	}
	return u.writeExe(zr, v)
}

// writeExe writes the exe of the zip that was checked beside the running
// one, as <exe>.new, and records it as staged with its hash.
func (u *Updater) writeExe(zr *zip.Reader, v Version) error {
	var exe *zip.File
	for _, f := range zr.File {
		if f.Name == ExeName {
			exe = f
		}
	}
	if exe == nil {
		return apperr.New(CodeBadZip, "The update’s zip doesn’t contain "+ExeName+".")
	}
	if exe.UncompressedSize64 > 4*maxZip {
		return apperr.New(CodeBadZip, "The update’s exe is too large.")
	}
	in, err := exe.Open()
	if err != nil {
		return apperr.Wrap(err, CodeBadZip, "The update’s zip can’t be read.")
	}
	defer in.Close()
	next := u.opts.Exe + ".new"
	os.Remove(next) // ours, from an install before
	out, err := os.OpenFile(next, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		return apperr.Wrap(err, "exe_folder", "Model Grimoire can’t write to the folder it runs from, so it can’t update itself. Move ModelGrimoire.exe to a folder you can write to, such as one in your user profile.")
	}
	// One pass writes the exe and works out its hash.
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(out, h), io.LimitReader(in, 4*maxZip))
	if serr := out.Sync(); err == nil {
		err = serr
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(next)
		return err
	}
	return writeStaged(u.opts.Dir, staged{From: u.opts.Version, To: v.String(), Exe: next, SHA256: hex.EncodeToString(h.Sum(nil))})
}

// fetch reads a release file of at most most bytes, following redirects
// (HTTPS only) by hand: into w when given, else answered.
func (u *Updater) fetch(ctx context.Context, link string, most int64, w io.Writer) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", link, nil)
	if err != nil {
		return nil, err
	}
	resp, err := httpx.Follow(u.opts.Files, req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		return nil, apperr.Wrap(err, apperr.Unreachable, "The update couldn’t be downloaded. Check your network connection.")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, apperr.New(apperr.ServiceError, fmt.Sprintf("GitHub returned an unexpected response (HTTP %d) for one of the update’s files.", resp.StatusCode))
	}
	if resp.ContentLength > most {
		return nil, apperr.New(apperr.TooLarge, "One of the update’s files is larger than any release file can be.")
	}
	body := httpx.LimitReader(resp.Body, most)
	if w != nil {
		_, err = io.Copy(w, body)
		return nil, readErr(ctx, err)
	}
	b, err := io.ReadAll(body)
	return b, readErr(ctx, err)
}

func readErr(ctx context.Context, err error) error {
	switch {
	case err == nil:
		return nil
	case ctx.Err() != nil:
		return context.Cause(ctx)
	case errors.Is(err, httpx.ErrTooLarge):
		return apperr.New(apperr.TooLarge, "One of the update’s files is larger than any release file can be.")
	}
	return apperr.Wrap(err, apperr.Unreachable, "The update’s download was interrupted. Try again.")
}

// progressWriter writes the zip and says how far it has got.
type progressWriter struct {
	w    io.Writer
	t    *jobs.Task
	done int64
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	p.done += int64(n)
	p.t.Progress(jobs.Progress{Done: p.done, Note: "downloading"})
	return n, err
}

// cut keeps at most n bytes of s, whole runes.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n] + "…"
}

// lower is a sentence as part of another: its first letter lower case
// (but a name's), its full stop gone.
func lower(s string) string {
	s = strings.TrimSuffix(s, ".")
	if strings.HasPrefix(s, "GitHub") || strings.HasPrefix(s, "Model Grimoire") {
		return s
	}
	if len(s) > 1 && s[0] >= 'A' && s[0] <= 'Z' && !(s[1] >= 'A' && s[1] <= 'Z') {
		s = strings.ToLower(s[:1]) + s[1:]
	}
	return s
}

func toldPath(dir string) string { return filepath.Join(updateDir(dir), "told") }

// PublicKey reads a key written as base64; nil when there is none.
func PublicKey(b64 string) ed25519.PublicKey {
	b, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil
	}
	return ed25519.PublicKey(b)
}

// staged is an update written beside the exe, waiting for the next start.
type staged struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Exe    string `json:"exe"`
	SHA256 string `json:"sha256"`
}

func stagedPath(dir string) string { return filepath.Join(dir, "update", "staged.json") }

func readStaged(dir string) (staged, error) {
	var s staged
	b, err := os.ReadFile(stagedPath(dir))
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(b, &s)
}

func writeStaged(dir string, s staged) error {
	b, _ := json.Marshal(s)
	return fsx.WriteFileAtomic(stagedPath(dir), b, 0o600)
}
