// Package server is the local HTTP server behind the UI: the JSON API, the
// event stream and the embedded UI files.
//
// It listens on loopback only (127.0.0.1, and ::1 beside it so that nobody
// else answers at localhost) and has no login, so every request passes the
// guards in guard.go (docs/security.md, "The local server"): the Host must name
// this server, a cross-site request is refused, and every /api/ request carries
// the per-launch token, which this server never serves. The API never takes a
// filesystem path: models are named by id, folders by root id and a relative
// path. Routes are listed in one table, in routes.go.
package server

import (
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/doatech/modelgrimoire/internal/comfy"
	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/export"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/logging"
	"github.com/doatech/modelgrimoire/internal/polite"
	"github.com/doatech/modelgrimoire/internal/previews"
	"github.com/doatech/modelgrimoire/internal/queue"
	"github.com/doatech/modelgrimoire/internal/secrets"
	"github.com/doatech/modelgrimoire/internal/selfupdate"
	"github.com/doatech/modelgrimoire/internal/settings"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/tend"
	"github.com/doatech/modelgrimoire/internal/workflow"
)

// AppInfo describes the running app to the page.
type AppInfo struct {
	Version  string `json:"version"`
	Run      string `json:"run"`
	Platform string `json:"platform"`
	Dev      bool   `json:"dev"`
	Debug    bool   `json:"debug"`
	// SettingsBroken and SecretsUnreadable tell the page to explain why it
	// shows defaults or asks for tokens again.
	SettingsBroken    bool `json:"settingsBroken"`
	SecretsUnreadable bool `json:"secretsUnreadable"`
	// DataFolder is for showing only. DataFolderShared asks the page to warn
	// that other users can change it, until the person keeps it there anyway.
	DataFolder       string `json:"dataFolder"`
	DataFolderShared bool   `json:"dataFolderShared"`
	// Exe is the running program, for showing only: the command an
	// assistant starts to reach the app (spec § 12 "Assistants").
	Exe string `json:"exe"`
}

// Options are what the server needs.
type Options struct {
	Port     int
	Token    string
	UI       fs.FS // the UI's files, rooted at static/
	Info     AppInfo
	Events   *events.Hub
	Settings *settings.Service
	Secrets  *secrets.Store
	Jobs     *jobs.Runner
	Library  *library.Library
	Queue    *queue.Queue
	Tend     *tend.Tend
	Export   *export.Service
	Update   *selfupdate.Updater // nil: this build doesn't update itself
	// Restart stops the app and starts it again, which installs an update
	// staged; nil where it can't.
	Restart  func()
	Pacer    *polite.Pacer // how hard each service is being asked; nil in tests that don't need it
	Previews *previews.Cache
	Sources  *source.Registry // the services the add box's Search asks; nil: none
	Chooser  FolderChooser    // nil without a window: folders can't be chosen
	Comfy    *comfy.Finder
	// Workflows matches what workflows name to the library; it keeps nothing.
	Workflows *workflow.Service
	Outputs   *workflow.Outputs // the person's own pictures; nil: none
	LogRing   *logging.Ring
	State     StateStore // the page's state across restarts; nil keeps none
	Log       *slog.Logger
	OnOpen    func(link string) error // a second launch handed over its link
	// Link is the modelgrimoire:// link the app was started with, held until
	// the page asks for it once it has loaded (#205).
	Link    string
	OpenURL func(url string) error
	Reveal  func(path string) error // shows a file selected in Explorer; nil without a window
	// KeepDataFolder remembers that the person keeps a shared data folder
	// where it is, so the warning isn't given for it again.
	KeepDataFolder func() error
}

// Server is the HTTP side of the app.
type Server struct {
	opts   Options
	log    *slog.Logger
	dialog sync.Mutex  // held while a folder dialog is open: one at a time
	kept   atomic.Bool // the person keeps the shared data folder where it is
	// picks are folders the person chose in the folder dialog for Move's
	// preview, kept by a token for the move that follows: the API
	// never takes a path.
	picksMu sync.Mutex
	picks   map[string]picked
	// launch is Options.Link, and the links handed over while no page
	// listened, until a page has taken them.
	launchMu sync.Mutex
	launch   string
	// pages counts the event streams open: the hub's other subscribers (Tend
	// listens for the app's whole life) are no page.
	pages atomic.Int32
	// bodyWait is the constant of that name; a test shortens it.
	bodyWait time.Duration
}

// New builds a server; Handler gives its http.Handler.
func New(opts Options) *Server {
	return &Server{opts: opts, log: opts.Log.With("component", "server"), launch: opts.Link, bodyWait: bodyWait}
}

// Handler is the whole server: guards, API routes, the event stream and the UI.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, r := range s.routes() {
		mux.Handle(r.pattern, s.api(r))
	}
	mux.Handle("/api/", s.api(route{pattern: "/api/", handler: s.notFound}))
	mux.Handle("/", s.ui())
	return s.guard(mux)
}

// maxConns is how many connections the server serves at once. A browser
// opens at most six to one host, the event stream among them, so this is
// room for the window, several browsers and an assistant's command together;
// and it is few enough that, all held by someone without the token, they
// leave the app the files it may have open for its own work. Each address
// holds one more, accepted and waiting for a slot.
const maxConns = 128

// Listen binds to the loopback addresses, 127.0.0.1 and ::1, on port: the
// name localhost leads to either, so the app holds both and nobody else
// answers there in its place. A computer without IPv6 has 127.0.0.1 alone,
// which the log says. When the port is taken on either address it tries
// port+100, port+200 and so on, since Windows reserves ports in blocks of
// 100, and then any port free on both. The listener's address is
// 127.0.0.1's, and it serves maxConns connections at once, whichever
// address they come to.
func Listen(port int, log *slog.Logger) (net.Listener, error) {
	hosts := []string{"127.0.0.1"}
	if err := absent("[::1]:0"); err != nil {
		log.Info("no IPv6 loopback on this computer: serving on 127.0.0.1 alone", "err", err)
	} else {
		hosts = append(hosts, "::1")
	}
	return listen(port, hosts)
}

// absent is why this computer doesn't have the address of addr (a host and
// a port to try it on, 0 for any), or nil when it has it. Only the system
// saying the address or its family isn't there counts: after any other
// failure to listen (someone holds the port, or every port of it) the
// address is still one the app must hold, and the search for a port goes on
// as it does past a port taken.
func absent(addr string) error {
	l, err := net.Listen("tcp", addr)
	if err == nil {
		l.Close()
		return nil
	}
	if missing(err) {
		return err
	}
	return nil
}

// listen is Listen on hosts, the first of which gives the listener its
// address.
func listen(port int, hosts []string) (net.Listener, error) {
	for i := range 12 {
		p := port + 100*i
		if p > 65535 {
			break
		}
		if ls, err := bind(p, hosts); err == nil {
			return capConns(maxConns, ls...), nil
		}
	}
	// The system picks a port free on the first address; another may hold
	// it on the next, so this asks again a few times.
	var err error
	for range 12 {
		var ls []net.Listener
		if ls, err = bind(0, hosts); err == nil {
			return capConns(maxConns, ls...), nil
		}
	}
	return nil, err
}

// bind takes one port on every host, or none: port, or with 0 the port the
// system gave the first.
func bind(port int, hosts []string) ([]net.Listener, error) {
	var ls []net.Listener
	for _, h := range hosts {
		l, err := net.Listen("tcp", net.JoinHostPort(h, strconv.Itoa(port)))
		if err != nil {
			for _, held := range ls {
				held.Close()
			}
			return nil, err
		}
		ls = append(ls, l)
		port = l.Addr().(*net.TCPAddr).Port
	}
	return ls, nil
}

// capped is one listener over several TCP listeners, which serves only so
// many connections at once, whichever of them they come to. With that many
// open, each listener holds one more, accepted and waiting for a slot; the
// rest wait in the system's queue, where they are neither held nor dropped.
// A slot is free again when a connection closes.
type capped struct {
	inner []net.Listener // the first gives Addr
	slots chan struct{}  // one held for each connection Accept has given and not closed; its capacity is the cap
	conns chan net.Conn  // no buffer: a connection with its slot waits in its feed for Accept
	errs  chan error     // no buffer: so does an error, which paces a feed that keeps failing
	done  chan struct{}  // closed by Close: the feeds and a waiting Accept end
	once  sync.Once
	feeds sync.WaitGroup
}

// capConns caps TCP listeners at n connections between them.
func capConns(n int, ls ...net.Listener) net.Listener {
	l := &capped{inner: ls, slots: make(chan struct{}, n), conns: make(chan net.Conn), errs: make(chan error), done: make(chan struct{})}
	for _, in := range ls {
		l.feeds.Go(func() { l.feed(in) })
	}
	return l
}

// feed accepts in's connections for Accept, one at a time: each waits here
// for a slot, so a listener nothing comes to holds none, and with every slot
// held the connections after this one stay in the system's queue.
func (l *capped) feed(in net.Listener) {
	for {
		c, err := in.Accept()
		if err != nil {
			select {
			case l.errs <- err:
				continue
			case <-l.done:
				return
			}
		}
		select {
		case l.slots <- struct{}{}:
		case <-l.done:
			c.Close()
			return
		}
		// A listener that isn't TCP's is a mistake in this package.
		held := &heldConn{tcpConn: c.(tcpConn), free: sync.OnceFunc(func() { <-l.slots })}
		select {
		case l.conns <- held:
		case <-l.done:
			held.Close()
			return
		}
	}
}

func (l *capped) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case err := <-l.errs:
		return nil, err
	case <-l.done:
		return nil, net.ErrClosed
	}
}

// Close closes every listener and waits for the feeds to end.
func (l *capped) Close() (err error) {
	l.once.Do(func() {
		close(l.done)
		for _, in := range l.inner {
			err = errors.Join(err, in.Close())
		}
		l.feeds.Wait()
	})
	return err
}

func (l *capped) Addr() net.Addr { return l.inner[0].Addr() }

// tcpConn is what net/http uses of a TCP connection: beyond net.Conn it
// asks for CloseWrite, to end an answer whose request it didn't read so
// that the answer arrives, and for ReadFrom, to send a file without
// copying it. A connection wrapped as a plain net.Conn would lose both.
type tcpConn interface {
	net.Conn
	io.ReaderFrom
	CloseWrite() error
}

// heldConn is an accepted connection: it gives its slot back as it closes.
type heldConn struct {
	tcpConn
	free func() // once
}

func (c *heldConn) Close() error {
	err := c.tcpConn.Close()
	c.free()
	return err
}
