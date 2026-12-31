package main

// The update check the Release workflow runs once a release is out (#114): the previous release, started over a data folder of its
// own, finds this release on GitHub, installs it and restarts into it, as a
// person's Install and restart does. Then a broken build is staged beside it,
// and the next start rolls it back with the database copy taken before it.

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/instance"
	"github.com/doatech/modelgrimoire/internal/selfupdate"
)

// running is the line a headless app prints once it serves: its address,
// which comes without its token down a pipe. The token is read from the data
// folder's instance.json, written before the line is.
var running = regexp.MustCompile(`running at (http://127\.0\.0\.1:(\d+))/`)

// launched is an exe started headless over a data folder.
type launched struct {
	cmd  *exec.Cmd
	data string
	r    *os.File
	out  io.Writer // the output, the exe's lines and ours, one at a time
	// served has each address printed: the exe's, then the one of any exe
	// it hands over to, which writes to the same output.
	served chan app
	ended  chan struct{} // the output closed: every exe writing it ended
	done   bool          // stopped
}

// app is a running app's address and token.
type app struct{ addr, token string }

// launch starts exe with -no-gui over data, on a free port.
func launch(exe, data string, out io.Writer) (*launched, error) {
	cmd := exec.Command(exe, "-no-gui", "-data", data, "-port", "0")
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.Stdout, cmd.Stderr = w, w
	if err := cmd.Start(); err != nil {
		r.Close()
		w.Close()
		return nil, err
	}
	w.Close()
	l := &launched{cmd: cmd, data: data, r: r, out: &lockedWriter{w: out}, served: make(chan app, 4), ended: make(chan struct{})}
	go func() {
		defer close(l.ended)
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			fmt.Fprintln(l.out, sc.Text())
			if m := running.FindStringSubmatch(sc.Text()); m != nil {
				info, err := instance.Read(data)
				if err != nil || strconv.Itoa(info.Port) != m[2] {
					fmt.Fprintf(l.out, "no token for %s in %s: instance.json is of port %d (%v)\n", m[1], data, info.Port, err)
					continue
				}
				select {
				case l.served <- app{m[1], info.Token}:
				default:
				}
			}
		}
	}()
	go cmd.Wait()
	return l, nil
}

// next waits up to d for the next address printed.
func (l *launched) next(d time.Duration) (app, error) {
	select {
	case a := <-l.served:
		return a, nil
	case <-l.ended:
		select {
		case a := <-l.served:
			return a, nil
		default:
		}
		return app{}, errors.New("it ended without serving")
	case <-time.After(d):
		return app{}, fmt.Errorf("it didn't serve in %s", d)
	}
}

// stop ends the exe started, and the one holding the data folder when it
// handed over, and waits until the folder is free and the output is read.
func (l *launched) stop() error {
	if l.done {
		return nil
	}
	l.done = true
	l.cmd.Process.Kill()
	if info, err := instance.Read(l.data); err == nil {
		if p, err := os.FindProcess(info.PID); err == nil {
			p.Kill()
		}
	}
	defer func() {
		l.r.Close()
		<-l.ended
	}()
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(100 * time.Millisecond) {
		lock, err := instance.Acquire(l.data)
		if err == nil {
			lock.Release()
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the data folder is still held: %w", err)
		}
	}
}

// lockedWriter writes one line at a time from the goroutines that share it.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (w *lockedWriter) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.w.Write(b)
}

// apiError is an API answer other than 2xx.
type apiError struct {
	Status     int
	Code, Text string
}

func (e *apiError) Error() string { return e.Text }

// do sends an API request with a JSON body (nil for none) and decodes the
// answer into v (when v isn't nil).
func (a app) do(method, path string, body, v any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, a.addr+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("X-Grimoire-Token", a.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := httpx.NewLoopback().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		var e struct {
			Error struct{ Code, Message string }
		}
		json.Unmarshal(b, &e)
		return &apiError{Status: resp.StatusCode, Code: e.Error.Code, Text: fmt.Sprintf("%s %s answered %d: %s", method, path, resp.StatusCode, bytes.TrimSpace(b))}
	}
	if v == nil || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	return json.Unmarshal(b, v)
}

func (a app) version() (string, error) {
	var info struct{ Version string }
	err := a.do("GET", "/api/app", nil, &info)
	return info.Version, err
}

// activity is the last 50 entries' text, newest first.
func (a app) activity() ([]string, error) {
	var act struct{ Items []struct{ Text string } }
	if err := a.do("GET", "/api/activity?limit=50", nil, &act); err != nil {
		return nil, err
	}
	var out []string
	for _, e := range act.Items {
		out = append(out, e.Text)
	}
	return out, nil
}

// waitActivity waits up to a minute for an Activity entry holding text.
func (a app) waitActivity(text string) error {
	var seen []string
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		var err error
		if seen, err = a.activity(); err != nil {
			return err
		}
		for _, s := range seen {
			if strings.Contains(s, text) {
				return nil
			}
		}
	}
	return fmt.Errorf("activity doesn't say %q; it says:\n  %s", text, strings.Join(seen, "\n  "))
}

func (a app) hasCollection(name string) error {
	var cols struct{ Items []struct{ Name string } }
	if err := a.do("GET", "/api/collections", nil, &cols); err != nil {
		return err
	}
	var names []string
	for _, c := range cols.Items {
		if c.Name == name {
			return nil
		}
		names = append(names, c.Name)
	}
	return fmt.Errorf("the collection %q is gone; there are %q", name, names)
}

// updateStatus is what GET /api/update answers, as far as the check reads it.
type updateStatus struct {
	Available *struct{ Version string }
	Error     string
	Why       string
}

// updateFrom starts previous over a new data folder, has it find version on
// GitHub, install it and restart into it, then rolls back the broken build
// beside it (rollBackBroken). With next, version's exe before it is out, it
// asks GitHub nothing: next is staged as an install would leave it, and
// previous started again over it.
func updateFrom(previous, version, next, broken string, out io.Writer) error {
	if next == "" {
		gh := github{base: selfupdate.Releases, client: httpx.NewAPI(httpx.Options{UserAgent: httpx.UserAgent("release-check")})}
		if err := gh.published(context.Background(), version, out); err != nil {
			return err
		}
	}
	dir, err := os.MkdirTemp("", "grimoire-update-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	data, exe := filepath.Join(dir, "data"), filepath.Join(dir, "app", selfupdate.ExeName)
	if err := copyExe(previous, exe); err != nil {
		return err
	}
	l, err := launch(exe, data, out)
	if err != nil {
		return err
	}
	defer func() { l.stop() }()
	a, err := l.next(2 * time.Minute)
	if err != nil {
		return fmt.Errorf("the previous release: %w", err)
	}
	from, err := a.version()
	if err != nil {
		return err
	}
	const kept = "Kept through the update"
	if err := a.do("POST", "/api/collections", map[string]string{"name": kept}, nil); err != nil {
		return err
	}
	how := "found %s on GitHub, installed it and restarted into it"
	if next != "" {
		how = "started again into %s, staged beside it"
		if err := l.stop(); err != nil {
			return err
		}
		if err := stage(data, exe, next, from, version); err != nil {
			return err
		}
		again, err := launch(exe, data, out)
		if err != nil {
			return err
		}
		l = again
	} else {
		if err := find(a, version); err != nil {
			return fmt.Errorf("%s: %w", from, err)
		}
		if err := a.do("POST", "/api/update/install", map[string]bool{"restart": true}, nil); err != nil {
			return err
		}
	}
	// The download, its checks, the restart and the swap.
	b, err := l.next(5 * time.Minute)
	if err != nil {
		said, _ := a.activity()
		return fmt.Errorf("%s didn't start %s: %w; Activity said:\n  %s", from, version, err, strings.Join(said, "\n  "))
	}
	if v, err := b.version(); err != nil || v != version {
		return fmt.Errorf("after the update %s serves, not %s (%v)", v, version, err)
	}
	if err := b.waitActivity(fmt.Sprintf("updated to %s from %s", version, from)); err != nil {
		return err
	}
	if err := b.hasCollection(kept); err != nil {
		return err
	}
	if err := reportedIn(data, version, time.Minute); err != nil {
		return err
	}
	fmt.Fprintf(l.out, "%s "+how+"\n", from, version)
	if err := l.stop(); err != nil {
		return err
	}
	return rollBackBroken(exe, data, version, broken, out)
}

// reportedIn waits up to d until version, swapped in over data, has reported
// that it started (selfupdate.Started) and removed the swap's journal. It
// serves, and says in Activity that it was updated, a moment before: stopped
// in between, it hadn't started, and the old exe is rightly put back.
func reportedIn(data, version string, d time.Duration) error {
	update := filepath.Join(data, "update")
	for deadline := time.Now().Add(d); ; time.Sleep(20 * time.Millisecond) {
		report, err := os.ReadFile(filepath.Join(update, "started"))
		_, journal := os.Stat(filepath.Join(update, "applying.json"))
		if err == nil && strings.TrimSpace(string(report)) == "started "+version && errors.Is(journal, os.ErrNotExist) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s serves but didn't report in within %s: its report is %q (%v), its journal %v", version, d, report, err, journal)
		}
	}
}

// github asks GitHub's API what the app asks it: anonymously, as an app
// without a token does.
type github struct {
	base   string // the releases URL: selfupdate.Releases
	client httpx.Doer
	// every is the time between asks: 30 s when 0, so the check, with the
	// app's own asks after it, stays inside GitHub's 60 anonymous requests
	// an hour (at most 25 here, 19 in find).
	every time.Duration
	// tagFor is how long the release may stay unseen, latestFor how long
	// releases/latest may lag behind it once seen: 2 and 10 minutes when 0.
	tagFor, latestFor time.Duration
}

// release asks for path under base: its status, and the tag and whether it
// is a draft when GitHub answers 200, or the requests left this hour when it
// doesn't (a 403 may be the limit).
func (g github) release(ctx context.Context, path string) (status int, tag, left string, draft bool, err error) {
	req, err := http.NewRequestWithContext(ctx, "GET", g.base+path, nil)
	if err != nil {
		return 0, "", "", false, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := g.client.Do(req)
	if err != nil {
		return 0, "", "", false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, "", resp.Header.Get("X-RateLimit-Remaining"), false, nil
	}
	var r struct {
		Tag   string `json:"tag_name"`
		Draft bool   `json:"draft"`
	}
	if err := json.NewDecoder(httpx.LimitReader(resp.Body, 1<<20)).Decode(&r); err != nil {
		return resp.StatusCode, "", "", false, fmt.Errorf("GitHub's answer for %s can't be read: %w", path, err)
	}
	return resp.StatusCode, r.Tag, "", r.Draft, nil
}

// published waits until GitHub shows version, published, to an anonymous
// asker, then until releases/latest names it (#126). The app reads a 404
// from releases/latest as "no release yet", so a release it can't see (the
// repository is private, the release a draft) would otherwise read as
// "nothing newer"; and latest may lag a release just made. Each answer that
// differs from the last is written to out, so a failure says what GitHub
// answered.
func (g github) published(ctx context.Context, version string, out io.Writer) error {
	every, tagFor, latestFor := cmp.Or(g.every, 30*time.Second), cmp.Or(g.tagFor, 2*time.Minute), cmp.Or(g.latestFor, 10*time.Minute)
	start, said := time.Now(), "" // start: of the ask for the tag, then for latest
	say := func(s string) {
		if s != said {
			fmt.Fprintln(out, "GitHub:", s)
			said = s
		}
	}
	for seen := false; ; time.Sleep(every) {
		path := "/latest"
		if !seen {
			path = "/tags/" + version
		}
		status, tag, left, draft, err := g.release(ctx, path)
		switch {
		case err != nil:
			say(fmt.Sprintf("releases%s: %v", path, err))
		case !seen && status == http.StatusOK && !draft:
			say(fmt.Sprintf("releases%s is published", path))
			seen, start = true, time.Now()
			continue
		case status == http.StatusOK:
			say(fmt.Sprintf("releases%s answers 200: %s, draft %t", path, tag, draft))
			if seen && tag == version {
				return nil
			}
		case left != "":
			say(fmt.Sprintf("releases%s answers %d, with %s anonymous requests left this hour", path, status, left))
		default:
			say(fmt.Sprintf("releases%s answers %d", path, status))
		}
		switch since := time.Since(start); {
		case !seen && since > tagFor:
			if status == http.StatusNotFound {
				return fmt.Errorf("GitHub answers 404 to an anonymous request for %s, as it does to the app: the repository is private, or the release is a draft or missing", version)
			}
			return fmt.Errorf("GitHub doesn't show %s, published, to an anonymous request: %s", version, said)
		case seen && since > latestFor:
			return fmt.Errorf("GitHub's releases/latest didn't name %s in %s: %s", version, latestFor, said)
		}
	}
}

// find asks for the latest release until it is version: GitHub's answer to
// the app may be a minute behind the one published saw.
func find(a app, version string) error {
	var st updateStatus
	for deadline := time.Now().Add(3 * time.Minute); ; time.Sleep(10 * time.Second) {
		var started struct{ Job int64 }
		err := a.do("POST", "/api/update/check", struct{}{}, &started)
		if err == nil {
			err = a.waitJob(started.Job)
		}
		// Busy: a check of its own runs, and this one asks again after it.
		if e, ok := errors.AsType[*apiError](err); err != nil && !(ok && e.Code == "busy") {
			return err
		}
		if err := a.do("GET", "/api/update", nil, &st); err != nil {
			return err
		}
		if st.Available != nil && st.Available.Version == version {
			return nil
		}
		if time.Now().After(deadline) {
			found := "nothing newer"
			if st.Available != nil {
				found = st.Available.Version
			}
			if st.Error != "" {
				found += "; the last check failed: " + st.Error
			}
			return fmt.Errorf("its check for updates found %s, not %s", found, version)
		}
	}
}

// waitJob waits up to a minute for a job to end, done or failed.
func (a app) waitJob(id int64) error {
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		var win struct {
			Items []struct {
				ID    int64
				State string
			}
		}
		if err := a.do("GET", "/api/jobs?limit=100", nil, &win); err != nil {
			return err
		}
		for _, j := range win.Items {
			if j.ID == id && (j.State == "done" || j.State == "failed") {
				return nil
			}
		}
	}
	return fmt.Errorf("job %d didn't end in a minute", id)
}

// rollBackBroken stages broken as the update to exe's version, as an install
// would, and starts exe over data: the broken build changes the database and
// exits before it reports in, and exe must be back, serving the library as
// it was before.
func rollBackBroken(exe, data, version, broken string, out io.Writer) error {
	l, err := launch(exe, data, out)
	if err != nil {
		return err
	}
	a, err := l.next(2 * time.Minute)
	if err != nil {
		l.stop()
		return err
	}
	const kept = "Kept through a rollback"
	err = a.do("POST", "/api/collections", map[string]string{"name": kept}, nil)
	if serr := l.stop(); err == nil {
		err = serr
	}
	if err != nil {
		return err
	}
	to := version + "+broken"
	if err := stage(data, exe, broken, version, to); err != nil {
		return err
	}
	l, err = launch(exe, data, out)
	if err != nil {
		return err
	}
	defer l.stop()
	b, err := l.next(5 * time.Minute)
	if err != nil {
		return fmt.Errorf("after the broken build: %w", err)
	}
	if v, err := b.version(); err != nil || v != version {
		return fmt.Errorf("after the broken build %s serves, not %s (%v)", v, version, err)
	}
	if !sameFile(exe+".broken", broken) {
		return errors.New("the broken build isn't beside the exe as .broken")
	}
	if err := b.hasCollection(kept); err != nil {
		return fmt.Errorf("the database copy wasn't put back: %w", err)
	}
	if err := b.waitActivity(fmt.Sprintf("%s didn't start: it closed during startup (exit code 3). %s was restored", to, version)); err != nil {
		return err
	}
	fmt.Fprintf(l.out, "%s rolled back a broken build, with the database copy from before it\n", version)
	return nil
}

// stage writes what an install leaves: next beside exe as <exe>.new, and the
// note naming it (internal/selfupdate's staged). Only this check writes one
// without the checks an install makes.
func stage(data, exe, next, from, to string) error {
	b, err := os.ReadFile(next)
	if err != nil {
		return err
	}
	if err := os.WriteFile(exe+".new", b, 0o755); err != nil {
		return err
	}
	sum := sha256.Sum256(b)
	note, _ := json.Marshal(map[string]string{"from": from, "to": to, "exe": exe + ".new", "sha256": hex.EncodeToString(sum[:])})
	if err := os.MkdirAll(filepath.Join(data, "update"), 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(data, "update", "staged.json"), note, 0o644)
}

// buildBroken builds the stand-in for a new build that doesn't start
// (internal/app/testdata/broken) into dir.
func buildBroken(dir string) (string, error) {
	exe := filepath.Join(dir, "broken"+filepath.Ext(selfupdate.ExeName))
	cmd := exec.Command("go", "build", "-o", exe, "./internal/app/testdata/broken")
	if b, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("building the broken build: %v\n%s", err, b)
	}
	return exe, nil
}

func copyExe(from, to string) error {
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	return os.WriteFile(to, b, 0o755)
}

func sameFile(a, b string) bool {
	x, err1 := os.ReadFile(a)
	y, err2 := os.ReadFile(b)
	return err1 == nil && err2 == nil && bytes.Equal(x, y)
}
