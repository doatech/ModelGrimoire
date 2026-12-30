package app

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/home"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/logging"
	"github.com/doatech/modelgrimoire/internal/polite"
	"github.com/doatech/modelgrimoire/internal/queue"
	"github.com/doatech/modelgrimoire/internal/secrets"
	"github.com/doatech/modelgrimoire/internal/settings"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/transfer"
	"github.com/doatech/modelgrimoire/internal/version"
)

// The download and probe commands (docs/spec.md, § 12 "Command line"): a link
// fetched or looked at without the UI, with the app's settings and transfer,
// printed to the terminal that started them. They read settings.json and
// nothing else of the data folder, so they run beside the app.

const codeStopped apperr.Code = "stopped"

// Sentence is what a command prints for err: the sentence the UI would show,
// or, for a fault of ours, the fault itself, as there is no log to point to.
func Sentence(err error) string {
	if e, ok := errors.AsType[*apperr.Error](err); ok {
		return e.Message
	}
	return err.Error()
}

// Command is what the download and probe commands take.
type Command struct {
	DataDir string // "" lets package home decide; only settings.json is read
	Link    string
	To      string // download: the folder; "" is the working folder
	Out     io.Writer

	// For tests: the test server's certificate, how often progress is
	// printed when Out isn't a terminal, and services answering from the
	// test server (nil: the app's).
	RootCAs  *x509.CertPool
	Every    time.Duration
	Services *source.Registry
}

// settings reads the data folder's settings.json: the defaults when it has
// none, or when it can't be read (with why).
func (c Command) settings() (settings.Settings, error) {
	dir, err := home.Dir(c.DataDir)
	if err != nil {
		return settings.Defaults(), nil
	}
	s, err := settings.Read(filepath.Join(dir, "settings.json"))
	if err != nil {
		return settings.Defaults(), err
	}
	return s, nil
}

// services are the app's, with the tokens from the environment or hf's own
// sign-in: the commands read nothing of the data folder but its settings.
func (c Command) services(s settings.Settings) *source.Registry {
	if c.Services != nil {
		return c.Services
	}
	opts := httpx.Options{UserAgent: httpx.UserAgent(version.Version), RootCAs: c.RootCAs}
	userHome, _ := os.UserHomeDir()
	return services(httpx.NewAPI(opts), httpx.NewTransfer(opts), polite.New(nil), func(name string) string {
		if v := os.Getenv(envNames[name]); v != "" {
			return v
		}
		if name == source.HuggingFace {
			return secrets.HFLogin(os.Getenv, userHome, time.Now())
		}
		return ""
	}, func() string { return s.Accounts.CivitaiSite })
}

// Probe prints what a link resolves to: each file's name, size, hash and
// ETag, whether ranges work, and where the redirects lead, without the
// query that may sign the link.
func Probe(ctx context.Context, c Command) error {
	s, _ := c.settings() // the Civitai site; the defaults do without
	reg := c.services(s)
	svc, err := reg.For(c.Link)
	if err != nil {
		return err
	}
	// The person typed the link, as in Add.
	res, err := svc.Resolve(source.Typed(ctx), strings.TrimSpace(c.Link))
	if err != nil {
		return err
	}
	w := terminal{c.Out}
	fmt.Fprintf(w, "Link     %s\nService  %s\n", logging.URLString(c.Link), res.Source)
	if res.Title != "" && (len(res.Files) != 1 || res.Title != res.Files[0].Name) {
		fmt.Fprintf(w, "Title    %s\n", oneLine(res.Title))
	}
	for i, f := range res.Files {
		if len(res.Files) > 1 {
			fmt.Fprintf(w, "\nFile %d of %d\n", i+1, len(res.Files))
		}
		size := "not given: it comes whole, in one go"
		if f.Size >= 0 {
			size = fmt.Sprintf("%s (%s bytes)", queue.SizeText(f.Size), thousands(f.Size))
		}
		fmt.Fprintf(w, "Name     %s\nSize     %s\nSHA256   %s\nETag     %s\nRanges   %s\n",
			oneLine(f.Name), size, oneLine(or(f.SHA256, "not given")), oneLine(or(f.ETag, "none")), yesNo(f.Ranges && f.Size >= 0,
				"yes: a download can stop and carry on", "no: a download starts again from the beginning"))
	}
	// The bytes of one file: through its own link, which a page or a
	// repository's link isn't.
	if len(res.Files) != 1 {
		return nil
	}
	if res.Files[0].Local {
		ctx = httpx.AllowLocal(ctx)
	}
	if link, err := svc.Link(ctx, or(res.Files[0].Link, strings.TrimSpace(c.Link))); err == nil {
		where := logging.URLString(link.URL)
		if where == logging.URLString(c.Link) {
			where = "the link itself, no redirects"
		}
		fmt.Fprintf(w, "Bytes at %s\n", where)
	}
	return nil
}

// Download fetches a link's file into a folder, printing its progress.
// Running it again carries on from its partial file.
func Download(ctx context.Context, c Command) error {
	w := terminal{c.Out}
	s, err := c.settings()
	if err != nil {
		fmt.Fprintf(w, "The settings couldn't be read (%v), so the default settings are used.\n", err)
	}
	dl := s.Downloads

	to, err := filepath.Abs(or(c.To, "."))
	if err != nil {
		return err
	}

	reg := c.services(s)
	svc, err := reg.For(c.Link)
	if err != nil {
		return err
	}
	link := strings.TrimSpace(c.Link)
	res, err := svc.Resolve(source.Typed(ctx), link) // typed, as in Add
	if err != nil {
		return err
	}
	if len(res.Files) != 1 {
		return apperr.New(apperr.Conflict, fmt.Sprintf("This link points to %d files, and this command downloads only a link to a single file. Add it in the app instead.", len(res.Files)))
	}
	f := res.Files[0]
	// Made once the link has answered, so a dead link leaves no folder.
	if err := os.MkdirAll(to, 0o755); err != nil {
		return apperr.Wrap(err, transfer.CodeDisk, "The folder couldn't be created.")
	}
	path, done, err := pathFor(ctx, to, f)
	if err != nil {
		return err
	}
	if done {
		fmt.Fprintf(w, "Already downloaded: %s is this file.\n", path)
		return nil
	}
	fmt.Fprintf(w, "%s (%s) from %s\nInto %s\n", oneLine(f.Name), sizeOr(f.Size), oneLine(f.Host), path)
	spec := transfer.Spec{
		Path: path, Identity: f.Identity, Size: f.Size, ETag: f.ETag, SHA256: strings.ToLower(f.SHA256), Ranges: f.Ranges,
		Connections: queue.Connections(dl, to), CheckHash: dl.CheckHashes, Source: queue.SourceOf(svc, or(f.Link, link)),
	}
	if f.Size >= 0 {
		// What the partial file holds counts only if it carries on, as the
		// queue counts it: a file changed upstream starts afresh, and needs
		// room for all of it.
		var have int64
		if f.Ranges {
			have = min(transfer.Carried(spec), f.Size)
		}
		if have > 0 {
			fmt.Fprintf(w, "Resuming from %s.\n", queue.SizeText(have))
		}
		if err := queue.RoomFor(to, f.Size-have); err != nil {
			return err
		}
	}

	limiter := transfer.NewLimiter()
	limiter.SetRate(queue.SpeedLimit(dl, time.Now()))
	// The timed limit starts and ends while a long download runs.
	stopLimits := tick(ctx, time.Minute, func() { limiter.SetRate(queue.SpeedLimit(dl, time.Now())) })
	defer stopLimits()

	show := newProgressLine(w, c.Every)
	opts := transfer.Options{
		Client:   httpx.NewTransfer(httpx.Options{UserAgent: httpx.UserAgent(version.Version), RootCAs: c.RootCAs}),
		Limiter:  limiter,
		Log:      slog.New(slog.DiscardHandler),
		Floor:    dl.SlowFloor,
		Progress: show.update,
	}
	if f.Local {
		ctx = httpx.AllowLocal(ctx)
	}
	r, err := transfer.Run(ctx, spec, opts)
	show.end()
	if apperr.Is(err, transfer.CodeNameTaken) {
		// A file took the name while this one came: the next free one.
		next, nerr := freeFor(to, f, path)
		if nerr == nil {
			nerr = transfer.Place(r.Path, next)
		}
		if nerr != nil {
			return apperr.Wrap(nerr, transfer.CodeDisk, "The finished file couldn't be moved into its folder.")
		}
		r.Path, err = next, nil
	}
	if err != nil {
		switch {
		case ctx.Err() == nil:
			return err
		case f.Size >= 0 && f.Ranges:
			return apperr.New(codeStopped, "Stopped. Run the same command again to resume.")
		}
		// Never the signal's own words (the context's cause).
		return apperr.New(codeStopped, "Stopped. This link can't carry on from a partial file, so the same command starts it again from the beginning.")
	}
	checked := "no SHA256 was given to check it against"
	if spec.SHA256 != "" && spec.CheckHash {
		checked = "its SHA256 matches"
	}
	fmt.Fprintf(w, "Done: %s, %s; %s.\n", r.Path, queue.SizeText(r.Size), checked)
	return nil
}

// pathFor finds where a file goes in dir: beside its own partial file, else
// at the first free name (its name, then -2, -3, …). done is true when the
// same file is there already.
func pathFor(ctx context.Context, dir string, f source.File) (path string, done bool, err error) {
	for _, try := range queue.Names(f.Name, "") {
		p := filepath.Join(dir, try)
		if transfer.Resumes(p, f.Identity) {
			return p, false, nil
		}
		if fi, err := os.Stat(p); err == nil {
			same, err := queue.SameFile(ctx, p, fi.Size(), f.Size, strings.ToLower(f.SHA256))
			if err != nil || same {
				return p, same, err
			}
			continue
		}
		// A link that leads nowhere holds the name too, though no file is
		// behind it to compare.
		if exists(p) {
			continue
		}
		// Another download's partial file: never ours to touch.
		if exists(transfer.PartPath(p)) || exists(transfer.ResumePath(p)) {
			continue
		}
		return p, false, nil
	}
	return "", false, apperr.New(apperr.Conflict, "Every name this file could have is already taken in that folder.")
}

// freeFor finds the name a finished file takes in dir when its own was
// taken while it came: the first one nothing holds, not a file nor another
// download's partial file. Its own partial file, at was, holds no name.
func freeFor(dir string, f source.File, was string) (string, error) {
	for _, try := range queue.Names(f.Name, "") {
		p := filepath.Join(dir, try)
		if exists(p) || p != was && (exists(transfer.PartPath(p)) || exists(transfer.ResumePath(p))) {
			continue
		}
		return p, nil
	}
	return "", apperr.New(apperr.Conflict, "Every name this file could have is already taken in that folder.")
}

// terminal is the command's output with the control characters taken out
// of what it prints, but line ends, tabs and a line's return: a
// service's title or a server's header is outside text, and a terminal acts
// on an escape sequence in it (the clipboard written, the screen cleared).
type terminal struct{ w io.Writer }

func (t terminal) Write(p []byte) (int, error) {
	clean := bytes.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' {
			return -1
		}
		return r
	}, p)
	if _, err := t.w.Write(clean); err != nil {
		return 0, err
	}
	return len(p), nil
}

// IsTerminal passes the question on to the output it cleans.
func (t terminal) IsTerminal() bool { return isTerminal(t.w) }

// isTerminal says whether w prints to a terminal: a character device, asked
// through the writers wrapped around it.
func isTerminal(w io.Writer) bool {
	switch w := w.(type) {
	case interface{ IsTerminal() bool }:
		return w.IsTerminal()
	case *os.File:
		fi, err := w.Stat()
		return err == nil && fi.Mode()&os.ModeCharDevice != 0
	}
	return false
}

// printed is the app's address as out may show it: whole on a terminal,
// which the person alone reads; without its token anywhere else (a file, a
// service's journal), which others may read, with how to see it there.
func printed(out io.Writer, addr string) string {
	if isTerminal(out) {
		return addr
	}
	bare, _, _ := strings.Cut(addr, "#")
	return bare + "\nTo see it with its token, run modelgrimoire again in a terminal, with the same -data if this one was given it."
}

// oneLine is a text from outside as one line of the output: a line end in
// it would start a line that reads as the command's own.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// tick runs fn every d until ctx ends or the returned stop is called.
func tick(ctx context.Context, d time.Duration, fn func()) (stop func()) {
	t := time.NewTicker(d)
	quit := make(chan struct{})
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-quit:
				return
			case <-t.C:
				fn()
			}
		}
	}()
	return func() {
		t.Stop()
		close(quit)
	}
}

// progressLine prints a transfer's progress: rewritten in place on a
// terminal, else a line every so often.
type progressLine struct {
	w     io.Writer
	tty   bool
	every time.Duration
	last  time.Time
	shown bool
}

func newProgressLine(w io.Writer, every time.Duration) *progressLine {
	if every == 0 {
		every = 5 * time.Second
	}
	p := &progressLine{w: w, every: every}
	if isTerminal(w) {
		p.tty, p.every = true, 0
	}
	return p
}

func (p *progressLine) update(pr transfer.Progress) {
	if time.Since(p.last) < p.every {
		return
	}
	p.last = time.Now()
	line := progressText(pr)
	if p.tty {
		fmt.Fprintf(p.w, "\r%-78.78s", line)
		p.shown = true
		return
	}
	fmt.Fprintln(p.w, line)
}

// end ends a line rewritten in place.
func (p *progressLine) end() {
	if p.shown {
		fmt.Fprintln(p.w)
	}
}

// progressText says how far a transfer has got, as the Downloads table does.
func progressText(pr transfer.Progress) string {
	parts := []string{}
	if pr.Size > 0 {
		parts = append(parts, fmt.Sprintf("%d%%", pr.Done*100/pr.Size), queue.SizeText(pr.Done)+" of "+queue.SizeText(pr.Size))
	} else {
		parts = append(parts, queue.SizeText(pr.Done)+" so far")
	}
	if pr.Hashing {
		parts = append(parts, "checking the SHA256")
	} else if pr.Speed > 0 {
		parts = append(parts, queue.SizeText(pr.Speed)+"/s")
		if pr.Size > 0 {
			parts = append(parts, clock((pr.Size-pr.Done)/pr.Speed)+" left")
		}
	}
	switch {
	case pr.Connections == 1:
		parts = append(parts, "1 connection")
	case pr.Connections > 1:
		parts = append(parts, strconv.Itoa(pr.Connections)+" connections")
	}
	return strings.Join(parts, " · ")
}

// clock writes seconds as 0:58, 6:08 or 1:02:03.
func clock(s int64) string {
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s%3600/60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// thousands writes 7105159168 as 7,105,159,168.
func thousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func sizeOr(n int64) string {
	if n < 0 {
		return "size not given"
	}
	return queue.SizeText(n)
}

func or(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func yesNo(b bool, yes, no string) string {
	if b {
		return yes
	}
	return no
}
