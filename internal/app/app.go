// Package app builds the app from its data folder, runs it, and stops it in
// order (docs/architecture.md, "Start and stop"). It is the only package that
// knows every other one.
package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/comfy"
	"github.com/doatech/modelgrimoire/internal/desktop"
	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/export"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/home"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/instance"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/logging"
	"github.com/doatech/modelgrimoire/internal/polite"
	"github.com/doatech/modelgrimoire/internal/previews"
	"github.com/doatech/modelgrimoire/internal/queue"
	"github.com/doatech/modelgrimoire/internal/secrets"
	"github.com/doatech/modelgrimoire/internal/selfupdate"
	"github.com/doatech/modelgrimoire/internal/server"
	"github.com/doatech/modelgrimoire/internal/settings"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/store"
	"github.com/doatech/modelgrimoire/internal/tend"
	"github.com/doatech/modelgrimoire/internal/transfer"
	"github.com/doatech/modelgrimoire/internal/version"
	"github.com/doatech/modelgrimoire/internal/workflow"
	"github.com/doatech/modelgrimoire/web"
)

// Mode is how the UI is shown.
type Mode int

const (
	// Window opens the app's own window; where there is none (another system,
	// no WebView2), the default browser.
	Window Mode = iota
	// Browser opens the default browser at the app's address.
	Browser
	// Headless only prints the address, with its token.
	Headless
)

// Options for one run.
type Options struct {
	Port    int
	DataDir string // "" lets package home decide
	Mode    Mode
	Debug   bool   // debug logs and the window's dev tools
	Dev     bool   // serve the UI from web/static on disk
	Link    string // a modelgrimoire:// link to open, or hand to a running app
	// Libraries are folders to add as library folders as the app starts, as
	// -library names them where there is no folder dialog (spec § 12).
	Libraries []string
	Stdout    io.Writer
}

// envNames are the services that take a token, each with the environment
// variable that overrides the saved one. The secrets store and the API's
// accounts know of no others.
var envNames = map[string]string{source.HuggingFace: "HF_TOKEN", source.Civitai: "CIVITAI_TOKEN"}

const (
	stopGrace    = 5 * time.Second
	stopDeadline = 10 * time.Second
	handOffWait  = 20 * time.Second // a first launch may still be migrating its database
)

// Output is where the app prints and where errors go: the process's own
// standard output and error, or the terminal that started it, which a GUI
// build (-H windowsgui) has to borrow on Windows. It is borrowed only when
// something is printed: once attached, the terminal's Ctrl+C and closing stop
// the app too, so a window started from a terminal leaves it alone.
func Output() (stdout, stderr io.Writer) {
	return output(desktop.Console, os.Stdout, os.Stderr)
}

func output(attach func() *os.File, stdout, stderr io.Writer) (io.Writer, io.Writer) {
	c := &console{attach: attach}
	return consoleWriter{c, stdout}, consoleWriter{c, stderr}
}

// console is the terminal, borrowed on the first write to either output.
type console struct {
	attach func() *os.File
	once   sync.Once
	f      *os.File // nil: the process has outputs of its own, or no terminal
}

type consoleWriter struct {
	c   *console
	own io.Writer
}

func (w consoleWriter) Write(p []byte) (int, error) {
	w.c.once.Do(func() { w.c.f = w.c.attach() })
	if w.c.f != nil {
		return w.c.f.Write(p)
	}
	return w.own.Write(p)
}

// IsTerminal borrows the terminal as a write would: only a command about to
// print asks.
func (w consoleWriter) IsTerminal() bool {
	w.c.once.Do(func() { w.c.f = w.c.attach() })
	if w.c.f != nil {
		return isTerminal(w.c.f)
	}
	return isTerminal(w.own)
}

// Run runs the app until ctx ends or its window closes. When another instance
// already uses the data folder, Run hands it the link and returns nil.
func Run(ctx context.Context, opts Options) (err error) {
	out := opts.Stdout
	if out == nil {
		out = io.Discard
	}
	dir, err := home.Dir(opts.DataDir)
	if err != nil {
		return err
	}
	// A start that fails is said in Windows' box, as a refused one is; once
	// the app serves, a failure is the log's alone. Whether an update
	// started this exe is read now: a swap stopped half way that this start
	// finishes sets the same mark for itself, with no old build waiting.
	st := starting{update: os.Getenv(selfupdate.EnvReport) != ""}
	defer func() { sayFailed(ctx, opts.Mode, err, dir, st) }()
	// An exe a new one handed back to runs from <exe>.old until it puts
	// itself back.
	exe, _ := os.Executable()
	exe, back := selfupdate.HandedBack(exe)
	// A data folder from a newer build is left as it is: refused before
	// anything is written or a window opens. stop says the start ends here.
	newer := func() (stop bool, err error) {
		r, err := refusalOf(dir)
		if err != nil {
			return true, err
		}
		if r == nil {
			return false, nil
		}
		// A newer build running on it takes the launch, as any second
		// launch is handed over; reaching it writes nothing.
		if tryHandOff(ctx, dir, opts.Link) == nil {
			alreadyRunning(out, dir)
			return true, nil
		}
		if opts.Mode != Headless {
			showRefusal(r.lead, r.text, dir)
		}
		return true, r
	}
	// Not yet in an exe handed back to: the library is the one the new
	// build migrated until the swap below has put its copy back.
	if !back {
		if stop, err := newer(); stop {
			return err
		}
	}
	// A data folder made here is the person's alone (0700; Windows gives it
	// the access of the folder above). One that is there keeps its access.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	// A restart asked for (to install an update) starts the exe again once
	// everything below has stopped and the lock is free: the exe at the path
	// this one started from, whichever build is there by then.
	var restart atomic.Bool
	relaunch := selfupdate.Relaunch
	defer func() {
		if restart.Load() && err == nil && exe != "" {
			if rerr := relaunch(exe, os.Args[1:], own(os.Stdout), own(os.Stderr)); rerr != nil {
				err = fmt.Errorf("starting again: %w", rerr)
			}
		}
	}()
	// Deferred first, so it runs last: the stop deadline below covers closing
	// the store and the log and releasing the lock too.
	stopped := make(chan struct{})
	defer close(stopped)

	lock, err := instance.Acquire(dir)
	if errors.Is(err, instance.ErrHeld) {
		// Handed over, or the other app stopped meanwhile and this one goes on.
		if lock, err = handOff(ctx, dir, opts.Link, out); lock == nil && err == nil {
			if len(opts.Libraries) > 0 {
				fmt.Fprintln(out, "-library is taken only as the app starts: stop it, then start it again with -library.")
			}
			return nil
		}
	}
	if err != nil {
		return err
	}
	// The lock held last: a swap below lets it go, and takes it again unless
	// it handed the data folder to the new exe (nil then).
	defer func() {
		if lock != nil {
			lock.Release()
		}
	}()

	var console io.Writer
	if opts.Mode == Headless || opts.Dev {
		console = out
	}
	logs := filepath.Join(dir, "logs")
	lg, err := logging.New(logging.Options{Dir: logs, Debug: opts.Debug, Console: console})
	if err != nil {
		return err
	}
	defer lg.Close()
	log := lg.With("component", "app")
	// The GUI build has no console, so a failure to start is found in the log.
	defer func() {
		if err != nil {
			log.Error("stopped with an error", "err", err)
		}
	}()
	st.logged = true // the box that says a failed start names the log from here on
	if f, err := os.OpenFile(filepath.Join(logs, "crash.txt"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
		debug.SetCrashOutput(f, debug.CrashOptions{})
		f.Close() // SetCrashOutput keeps its own copy
		// Let go of that copy too: Windows won't delete or move an open file.
		defer debug.SetCrashOutput(nil, debug.CrashOptions{})
	}
	log.Info("starting", "version", version.Version, "data", dir, "platform", runtime.GOOS+"/"+runtime.GOARCH)

	// An update staged by the last run is swapped in now, before anything
	// opens the database (docs/architecture.md, "Self-update").
	swapped, err := swap(ctx, dir, exe, back, lg.Logger, &lock)
	if err != nil {
		return err
	}
	switch {
	case swapped.Handed:
		log.Info("the new version started; this one ends", "to", swapped.To)
		return nil
	case swapped.HandBack:
		log.Info("this version hadn't started; the old one puts itself back", "from", swapped.From)
		restart.Store(true)
		relaunch = selfupdate.HandBack
		return nil
	case swapped.Restart:
		log.Info("starting the exe in its place again", "from", swapped.From, "to", swapped.To)
		restart.Store(true)
		return nil
	}
	// An exe handed back to has ended above: it starts again in its place,
	// and that start is refused as any other. Were one to carry on, it
	// opens nothing a newer build saved.
	if back {
		if stop, err := newer(); stop {
			return err
		}
	}
	// A library from before the baseline is refused here, reading it only:
	// after an update stopped half way had its chance to hand back to the
	// older build, which opens it, and before the settings or the library
	// are touched.
	if older, by, err := store.Older(filepath.Join(dir, "grimoire.db")); err != nil {
		return err
	} else if older {
		r := olderWords(by)
		if opts.Mode != Headless {
			showRefusal(r.lead, r.text, dir)
		}
		return r
	}

	set, setRes, err := settings.Load(filepath.Join(dir, "settings.json"), lg.Logger)
	if err != nil {
		return err
	}
	sec, secRes, err := secrets.Open(filepath.Join(dir, "secrets.dat"), envNames)
	if err != nil {
		return err
	}
	if secRes.Unreadable {
		log.Warn("saved tokens couldn't be read (another user or PC?); they were kept as secrets.dat.broken")
	}
	userHome, _ := os.UserHomeDir()
	sec.SetLogin(source.HuggingFace, func() string { return secrets.HFLogin(os.Getenv, userHome, time.Now()) })
	lg.Redactor.SetSecrets(sec.Values())
	sec.OnChange(func() { lg.Redactor.SetSecrets(sec.Values()) })

	db, err := store.Open(ctx, filepath.Join(dir, "grimoire.db"), lg.Logger)
	if err != nil {
		return err
	}
	defer func() {
		if err := db.Close(); err != nil {
			log.Error("closing the database", "err", err)
		}
	}()

	shared := sharedWarning(ctx, db, dir, log)

	run := rand.Text()[:10]
	hub := events.New(run)
	lg.Ring.OnAppend(func(e logging.Entry) { hub.Publish("log.line", e) })
	runner, err := jobs.New(ctx, db, hub, lg.Logger)
	if err != nil {
		return err
	}
	netOpts := httpx.Options{UserAgent: httpx.UserAgent(version.Version)}
	files := httpx.NewTransfer(netOpts)
	pacer := polite.New(hub.Publish)
	// Made here, private as the data folder is: the pictures of the person's
	// models go in folders made inside it.
	if err := os.MkdirAll(filepath.Join(dir, "cache"), 0o700); err != nil {
		return err
	}
	pictures := previews.New(filepath.Join(dir, "cache", "previews"), httpx.NewMedia(netOpts, previews.Allowed), previews.Options{})
	var tender *tend.Tend         // set below, before the first scan
	var outputs *workflow.Outputs // likewise
	lib := library.New(db, hub, lg.Logger, library.Options{Jobs: runner, Cache: filepath.Join(dir, "cache"), Samples: pictures,
		Scanned: func(ctx context.Context, s library.Scanned) {
			tender.Scanned(ctx, s)
			outputs.Read(ctx) // what the pictures used is matched again to the library as it is
		},
		Records: func() string { return set.Get().Sidecars.RecordsFolder },
		Pictures: func() (bool, bool) {
			p := set.Get().Pictures
			return p.FetchSamples, p.CoverAdult
		},
		MoveSidecars: func() bool { return set.Get().Library.MoveSidecars },
		WriteRecords: func() bool { return set.Get().Sidecars.Records }})
	// A move the app was stopped in the middle of is finished or undone
	// before anything reads the library.
	if err := lib.Recover(ctx); err != nil {
		log.Warn("couldn't finish the moves under way when the app last stopped", "err", err)
	}
	sources := services(httpx.NewAPI(netOpts), files, pacer, func(name string) string { v, _ := sec.Get(name); return v },
		func() string { return set.Get().Accounts.CivitaiSite })
	var win *desktop.Window // set below, before the queue runs
	var downloads *queue.Queue
	forget := func(ctx context.Context, id int64) error { return downloads.ForgetInfo(ctx, id) }
	downloads = queue.New(db, hub, queue.Options{
		Settings: set.Get, Resolver: queue.Services(sources, files), Library: lib, Log: lg.Logger,
		Transfer: transfer.Options{Client: files, Limiter: transfer.NewLimiter()},
		Metered:  desktop.Metered,
		Finished: downloadEnded(runner, lib, log, func(title, text string) {
			if win != nil && set.Get().Downloads.Notify {
				win.Notify(title, text) // only while the window isn't in front
			}
		}, besides{runner: runner, lib: lib, settings: set.Get, pictures: pictures, log: log, forget: forget}.done),
	})
	finder := comfy.New(nil, lg.Logger)
	workflows := workflow.New(lib, finder, sources)
	outputs = workflow.NewOutputs(db, workflow.OutputsOptions{Events: hub, Library: lib, Service: workflows, Jobs: runner, Settings: set.Get, Log: lg.Logger})
	tender = tend.New(db, hub, tend.Options{Library: lib, Queue: downloads, Jobs: runner, Sources: sources, Settings: set.Get, OutputsRead: outputs.IsRead, Log: lg.Logger})
	exporter := export.New(db, export.Options{Library: lib, Queue: downloads, Jobs: runner, App: version.Version, Log: lg.Logger})
	updater := selfupdate.New(selfupdate.Options{Releases: selfupdate.Releases, API: httpx.NewAPI(netOpts), Files: files,
		ByHand: runtime.GOOS != "windows", Key: selfupdate.PublicKey(selfupdate.ReleaseKey), Version: version.Version, Dir: dir, Exe: exe, Jobs: runner, Events: hub,
		Check: func() bool { return set.Get().Background.CheckAppUpdates }, Log: lg.Logger})
	if err := swapped.tell(ctx, runner); err != nil {
		log.Warn("couldn't add the update to Activity", "err", err)
	}
	folders := newFoldersHeard(set.Snapshot())
	set.OnChange(func(s settings.Snapshot) {
		hub.Publish("settings.changed", s)
		downloads.Kick() // limits, files at once, the window
		if folders.changed(s) {
			outputs.Read(ctx) // the output folders changed: read them
		}
	})

	ui, err := uiFiles(opts.Dev, log)
	if err != nil {
		return err
	}
	l, err := server.Listen(opts.Port, log)
	if err != nil {
		return err
	}
	port := l.Addr().(*net.TCPAddr).Port
	token := rand.Text()
	addr := fmt.Sprintf("http://127.0.0.1:%d/#token=%s", port, token)

	// Windows may end the session with the window open: the window waits, in
	// EndSession, until the app has stopped its work.
	endSession := make(chan struct{}, 1)
	servicesStopped := make(chan struct{})
	profile := filepath.Join(dir, "webview2")
	if opts.Mode == Window {
		// The page's address, with its token, ends up in the profile (history,
		// session storage), so it is private even in a shared data folder.
		if err := fsx.MkdirPrivate(profile); err != nil {
			log.Warn("couldn't keep the window's profile private; opening the browser instead", "err", err)
			opts.Mode = Browser
		}
	}
	if opts.Mode == Window {
		var place *desktop.Place
		var saved desktop.Place
		if loadState(ctx, db, "window", &saved) {
			place = &saved
		}
		offer := &copiedOffer{on: func() bool { return set.Get().Downloads.OfferCopied }, publish: hub.Publish}
		win, err = desktop.OpenWindow(desktop.WindowOptions{
			URL: addr, Profile: profile, Place: place, Debug: opts.Debug, Log: lg.Logger, Copied: offer.copied,
			EndSession: func() {
				select {
				case endSession <- struct{}{}:
				default:
				}
				select {
				case <-servicesStopped:
				case <-time.After(stopDeadline):
				}
			},
		})
		switch {
		case errors.Is(err, desktop.ErrNoWindow):
			log.Info("no window on this system; opening the browser")
			opts.Mode = Browser
		case err != nil:
			log.Warn("no window; opening the browser instead", "err", err)
			opts.Mode = Browser
		}
	}

	// Folders are chosen, and fixed workflows saved, only in the window's own
	// dialogs; without it, none can be.
	var _ server.FileSaver = win
	var chooser server.FolderChooser
	if win != nil {
		chooser = win
	}
	openBrowser := func() {
		if err := desktop.OpenURL(addr); err != nil {
			log.Warn("couldn't open the browser", "err", err)
			fmt.Fprintf(out, "Open this address in your browser: %s\n", printed(out, addr))
		}
	}
	var stopping atomic.Bool
	restartNow := make(chan struct{}, 1)
	srv := server.New(server.Options{
		Port: port, Token: token, UI: ui,
		Info: server.AppInfo{
			Version: version.Version, Run: run, Platform: runtime.GOOS + "/" + runtime.GOARCH,
			Dev: opts.Dev, Debug: opts.Debug,
			SettingsBroken: setRes.Broken, SecretsUnreadable: secRes.Unreadable,
			DataFolder: dir, DataFolderShared: shared, Exe: exe,
		},
		Events: hub, Settings: set, Secrets: sec, Jobs: runner, Library: lib, Queue: downloads, Tend: tender, Export: exporter, Update: updater, Pacer: pacer, Previews: pictures, Sources: sources, Comfy: finder, Workflows: workflows, Outputs: outputs, LogRing: lg.Ring, Log: lg.Logger,
		Chooser: chooser, Link: opts.Link,
		OnOpen: func(link string) error {
			if stopping.Load() {
				return apperr.New(apperr.Conflict, "Model Grimoire is stopping.")
			}
			hub.Publish("app.open", map[string]string{"link": link})
			reopen(win, opts.Mode, openBrowser)
			return nil
		},
		Restart: func() {
			restart.Store(true)
			select {
			case restartNow <- struct{}{}:
			default:
			}
		},
		OpenURL:        desktop.OpenURL,
		Reveal:         desktop.Reveal,
		KeepDataFolder: func() error { return saveState(db, keptSharedKey, dir) },
		State:          appState{db},
	})
	base, cancelBase := context.WithCancel(context.Background())
	defer cancelBase()
	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(lg.Handler(), slog.LevelWarn),
		BaseContext:       func(net.Listener) context.Context { return base },
	}
	if err := lock.Publish(instance.Info{PID: os.Getpid(), Port: port, Token: token, Started: time.Now().UTC()}); err != nil {
		return err
	}

	var wg sync.WaitGroup
	// Services run on their own context, cancelled first when stopping, so
	// they stop before the server does.
	services, stopServices := context.WithCancel(context.Background())
	defer stopServices()
	jobsDone, queueDone := make(chan struct{}), make(chan struct{})
	wg.Go(func() {
		defer close(jobsDone)
		if err := runner.Run(services); err != nil {
			log.Error("jobs stopped", "err", err)
		}
	})
	// Unfinished downloads carry on from their .part files.
	wg.Go(func() {
		defer close(queueDone)
		if err := downloads.Run(services); err != nil {
			log.Error("the download queue stopped", "err", err)
		}
	})
	// Tend works its Space list out as the models change, and the library
	// counts the views.
	wg.Go(func() { tender.Run(services) })
	wg.Go(func() { lib.CountViews(services) })
	wg.Go(func() { updater.Run(services) })
	served := make(chan error, 1)
	wg.Go(func() { served <- httpSrv.Serve(l) })
	st.serving = true

	log.Info("serving", "port", port)
	// The page paints what the database holds while the scan looks for what
	// changed since (docs/spec.md, § 6 "Folders and scanning").
	for _, p := range opts.Libraries {
		addLibrary(services, lib, p, out, log)
	}
	scanAtStart(services, lib, outputs, log)
	switch opts.Mode {
	case Headless:
		fmt.Fprintf(out, "Model Grimoire is running at %s\n", printed(out, addr))
	case Browser:
		openBrowser()
	}
	// Serving: an update that started this exe hears it has.
	selfupdate.Started(dir, func(from, to string) {
		log.Info("updated", "from", from, "to", to)
		if _, err := runner.AddActivity(ctx, "update.done", fmt.Sprintf("Model Grimoire was updated to %s from %s.", to, from), nil); err != nil {
			log.Warn("couldn't add the update to Activity", "err", err)
		}
	})

	var serveErr error
	shown := win // win itself stays set: OnOpen reads it from other goroutines
	var closed <-chan struct{}
	if shown != nil {
		closed = shown.Done()
	}
wait:
	for {
		select {
		case <-ctx.Done():
		case serveErr = <-served:
		case <-endSession:
		case <-restartNow:
			log.Info("restarting to install an update")
		case <-closed:
			if err := shown.Err(); err != nil {
				log.Warn("the window couldn't show the page; opening the browser instead", "err", err)
				shown, closed = nil, nil
				openBrowser()
				continue
			}
		}
		break wait
	}
	// A launch from now on waits for the lock and starts afresh, rather than
	// handing over to an app on its way out.
	stopping.Store(true)
	if err := lock.Unpublish(); err != nil {
		log.Warn("couldn't withdraw the app's address", "err", err)
	}
	if shown != nil {
		if err := saveState(db, "window", shown.Place()); err != nil {
			log.Warn("couldn't remember the window's place", "err", err)
		}
		shown.Close() // first, so the app is gone from the screen while it stops
	}
	log.Info("stopping")
	go func() {
		// The last resort: whatever is still running after the deadline is
		// abandoned so the process can end.
		select {
		case <-stopped:
		case <-time.After(stopDeadline):
			log.Error("stop deadline passed; exiting anyway")
			os.Exit(1)
		}
	}()
	cancelBase() // ends event streams, so Shutdown doesn't wait on them
	stopServices()
	shutdown, cancel := context.WithTimeout(context.Background(), stopGrace)
	defer cancel()
	for name, done := range map[string]chan struct{}{"jobs": jobsDone, "downloads": queueDone} {
		select {
		case <-done:
		case <-shutdown.Done():
			log.Warn(name + " didn't stop in time")
		}
	}
	if err := httpSrv.Shutdown(shutdown); err != nil {
		log.Warn("server didn't stop cleanly", "err", err)
	}
	close(servicesStopped)
	if win != nil {
		<-win.Done()
	}
	wg.Wait()
	if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
		return serveErr
	}
	return nil
}

// uiFiles is the embedded UI, or with dev the files in web/static on disk.
func uiFiles(dev bool, log *slog.Logger) (fs.FS, error) {
	if dev {
		if fi, err := os.Stat(filepath.Join("web", "static")); err == nil && fi.IsDir() {
			log.Info("serving the UI from web/static on disk")
			return os.DirFS(filepath.Join("web", "static")), nil
		}
		log.Warn("-dev: web/static not found in the working folder; serving the embedded UI")
	}
	return web.Static(), nil
}

// errNotReady marks a hand-off worth trying again: the running app may still be
// starting (it writes instance.json once it serves), or the file is left from
// a crash and the new one isn't written yet.
var errNotReady = errors.New("not ready")

// alreadyRunning tells a second launch's console where the running app is.
// It was asked to show itself, but one with no window or browser (-no-gui,
// Linux) can only be reached at its address.
func alreadyRunning(out io.Writer, dir string) {
	if info, err := instance.Read(dir); err == nil {
		fmt.Fprintf(out, "Model Grimoire is already running at %s\n", printed(out, fmt.Sprintf("http://127.0.0.1:%d/#token=%s", info.Port, info.Token)))
		return
	}
	fmt.Fprintln(out, "Model Grimoire is already running.")
}

// handOff gives the running app this launch's link and asks it to show
// itself. If that app stops meanwhile, this launch takes the lock and answers
// it, to start in its place; a nil lock and error mean the link was handed over.
func handOff(ctx context.Context, dir, link string, out io.Writer) (*instance.Lock, error) {
	ctx, cancel := context.WithTimeout(ctx, handOffWait)
	defer cancel()
	for {
		err := tryHandOff(ctx, dir, link)
		if err == nil {
			alreadyRunning(out, dir)
			return nil, nil
		}
		if !errors.Is(err, errNotReady) {
			return nil, err
		}
		if lock, aerr := instance.Acquire(dir); aerr == nil {
			return lock, nil
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("another copy of Model Grimoire is using %s but isn't responding: %w", dir, err)
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// reopen shows the app to a second launch: its window when it is open, else
// the browser at the app's address (browser mode, or a window that failed).
func reopen(win *desktop.Window, mode Mode, openBrowser func()) {
	if win != nil {
		select {
		case <-win.Done():
		default:
			win.Show()
			return
		}
	}
	if mode != Headless {
		openBrowser()
	}
}

func tryHandOff(ctx context.Context, dir, link string) error {
	info, err := instance.Read(dir)
	if err != nil {
		return fmt.Errorf("%w: reading its address: %w", errNotReady, err)
	}
	// The running app may bring its window to the front only if this launch,
	// the program the person just started, lets it.
	desktop.AllowForeground(info.PID)
	body, _ := json.Marshal(map[string]string{"link": link})
	url := fmt.Sprintf("http://127.0.0.1:%d/api/app/open", info.Port)
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Grimoire-Token", info.Token)
	resp, err := httpx.NewLoopback().Do(req)
	if err != nil {
		return fmt.Errorf("%w: %w", errNotReady, err)
	}
	resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent:
		return nil
	case http.StatusUnauthorized:
		return fmt.Errorf("%w: an old address", errNotReady)
	case http.StatusConflict:
		return fmt.Errorf("%w: it is stopping", errNotReady)
	default:
		return fmt.Errorf("another copy of Model Grimoire is using %s and didn't accept this launch (%s)", dir, resp.Status)
	}
}

// keptSharedKey names, in app_state, the data folder the person keeps where it
// is although other users can change it. A copy of the folder elsewhere is a
// different folder, and warns again.
const keptSharedKey = "keptSharedDataFolder"

// sharedWarning says whether to warn that other users can change the data
// folder (security.md, "Files on disk"): they can, and the person hasn't
// chosen to keep it there anyway.
func sharedWarning(ctx context.Context, db *store.Store, dir string, log *slog.Logger) bool {
	others, err := fsx.OthersCanChange(dir)
	if err != nil {
		log.Warn("couldn't read who may change the data folder", "err", err)
		return false
	}
	if !others {
		return false
	}
	log.Warn("other users of this PC can change the data folder", "data", dir)
	var kept string
	return !loadState(ctx, db, keptSharedKey, &kept) || kept != dir
}

// appState is app_state for the server, which keeps the page's layout there.
type appState struct{ db *store.Store }

func (a appState) Load(ctx context.Context, key string, v any) bool {
	return loadState(ctx, a.db, key, v)
}

// Save has its own short deadline, as saveState does.
func (a appState) Save(_ context.Context, key string, v any) error { return saveState(a.db, key, v) }

// loadState reads the app_state value under key into v, a pointer, and says
// whether there was one. A missing or unreadable value leaves v as it was:
// it is decoded into a copy first, as a failed decode stops half way.
func loadState(ctx context.Context, db *store.Store, key string, v any) bool {
	var raw string
	if db.Read().QueryRowContext(ctx, "SELECT value FROM app_state WHERE key = ?", key).Scan(&raw) != nil {
		return false
	}
	dst := reflect.ValueOf(v).Elem()
	tmp := reflect.New(dst.Type())
	tmp.Elem().Set(dst)
	if json.Unmarshal([]byte(raw), tmp.Interface()) != nil {
		return false
	}
	dst.Set(tmp.Elem())
	return true
}

// saveState keeps v under key in app_state. It runs while the app stops, so it
// has its own short deadline rather than the run's context.
func saveState(db *store.Store, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO app_state (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value", key, string(raw))
		return err
	})
}

// scanAtStart queues the start's scan, then a read of the output folders
// behind it in the disk lane. The scan's end asks for a read, which the one
// still waiting answers, so the folders are read once; and a scan stopped or
// failed before its end has them read all the same.
func scanAtStart(ctx context.Context, lib *library.Library, outputs *workflow.Outputs, log *slog.Logger) {
	if _, err := lib.Scan(ctx, false); err != nil {
		log.Warn("couldn't queue the scan at start", "err", err)
	}
	outputs.Read(ctx)
}

// addLibrary adds a folder -library names as a library folder, before the
// scan at start finds its models. One already added is left as it is; one
// that can't be says why, as the folder dialog's would.
func addLibrary(ctx context.Context, lib *library.Library, path string, out io.Writer, log *slog.Logger) {
	abs, err := libraryPath(path)
	if err == nil {
		var r library.Root
		r, err = lib.AddRoot(ctx, abs)
		if err == nil {
			log.Info("library folder added from -library", "root", r.ID)
			return
		}
	}
	if !apperr.Is(err, library.CodeAlreadyAdded) {
		log.Warn("couldn't add a library folder from -library", "path", path, "err", err)
		fmt.Fprintf(out, "%s wasn't added as a library folder: %s\n", path, Sentence(err))
	}
}

// libraryPath is p as -library names it, made absolute against the working
// folder. A leading ~ is the home folder: the shell leaves it as typed after
// -library=.
func libraryPath(p string) (string, error) {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		h, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		p = filepath.Join(h, p[1:])
	}
	return filepath.Abs(p)
}

// foldersHeard is the output folders as the newest settings told have them.
type foldersHeard struct {
	mu      sync.Mutex
	rev     uint64
	folders []string
}

func newFoldersHeard(s settings.Snapshot) *foldersHeard {
	return &foldersHeard{rev: s.Revision, folders: slices.Clone(s.Settings.Pictures.OutputFolders)}
}

// changed reports whether s, told of a saved change, has other output
// folders than the newest heard. Changes are told in any order: one older
// than the newest heard changes nothing.
func (h *foldersHeard) changed(s settings.Snapshot) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s.Revision <= h.rev {
		return false
	}
	changed := !slices.Equal(s.Settings.Pictures.OutputFolders, h.folders)
	h.rev, h.folders = s.Revision, slices.Clone(s.Settings.Pictures.OutputFolders)
	return changed
}
