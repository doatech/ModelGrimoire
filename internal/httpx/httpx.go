// Package httpx builds the app's HTTP clients. Nothing else creates an
// http.Client or http.Transport, or uses http.DefaultClient.
//
// Every client verifies TLS 1.2+ against the system's certificates, sends our
// user agent, honours HTTPS_PROXY, and refuses to connect to loopback, private
// and other special addresses after DNS resolution, unless a request is marked
// with AllowLocal because the person aimed it at their own network; such a
// request reaches only those addresses, never through a proxy
// (docs/security.md, "The network").
package httpx

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

// Errors returned by the clients and helpers.
var (
	ErrBlockedAddress = errors.New("address not allowed")
	// ErrNotLocal is a request marked AllowLocal whose host has no address
	// on the person's own network; it is ErrBlockedAddress too.
	ErrNotLocal = fmt.Errorf("%w: not on your own network", ErrBlockedAddress)
	ErrTooLarge = errors.New("response too large")
	ErrRedirect = errors.New("redirect refused")
)

// Unreachable reports whether a request failed for want of the network: no
// DNS answer, or a connection refused, unreachable or timed out while it
// was made. An address the clients refuse (ErrBlockedAddress) is reached by
// no network, so it isn't one: waiting won't let it through.
func Unreachable(err error) bool {
	if err == nil || errors.Is(err, ErrBlockedAddress) {
		return false
	}
	if dns, ok := errors.AsType[*net.DNSError](err); ok && dns != nil {
		return true
	}
	if op, ok := errors.AsType[*net.OpError](err); ok && op.Op == "dial" {
		return true
	}
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EHOSTUNREACH)
}

// Options shared by the clients.
type Options struct {
	UserAgent string         // "ModelGrimoire/1.2.3 (+https://modelgrimoire.app)"
	RootCAs   *x509.CertPool // nil for the system's; tests set their own
	Proxy     func(*http.Request) (*url.URL, error)
	// For tests: how names are resolved and addresses dialled; nil for the
	// system's.
	Lookup func(ctx context.Context, network, host string) ([]netip.Addr, error)
	Dial   func(ctx context.Context, network, addr string) (net.Conn, error)
}

// lookup resolves names as opts say.
func (o Options) lookup() func(ctx context.Context, network, host string) ([]netip.Addr, error) {
	if o.Lookup != nil {
		return o.Lookup
	}
	return net.DefaultResolver.LookupNetIP
}

type localKey struct{}

// AllowLocal marks requests made with ctx as aimed by the person at their own
// network (a direct link they typed to a NAS), so local addresses are allowed.
func AllowLocal(ctx context.Context) context.Context {
	return context.WithValue(ctx, localKey{}, true)
}

// LocalAllowed reports whether ctx was marked by AllowLocal.
func LocalAllowed(ctx context.Context) bool {
	v, _ := ctx.Value(localKey{}).(bool)
	return v
}

// special are ranges that public services never live in.
var special = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"), // carrier-grade NAT
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	// IPv6 forms that carry an IPv4 address, so can reach IPv4 private
	// space through a tunnel or translator on this PC or its network:
	// NAT64 (global and local), 6to4, Teredo and IPv4-compatible.
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("2001::/32"),
	netip.MustParsePrefix("::/96"),
	netip.MustParsePrefix("fec0::/10"), // site-local, still used on Windows for DNS
	netip.MustParsePrefix("2001:db8::/32"),
}

// Blocked reports whether connecting to ip is refused without AllowLocal.
func Blocked(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() ||
		ip.IsMulticast() {
		return true
	}
	for _, p := range special {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// guardedDialer resolves names itself and dials only addresses that pass
// Blocked, so DNS rebinding and redirects to 127.0.0.1 are caught when the
// connection is made. The proxy a request was routed through is let
// through, as that request's proxy only; guardedProxy checks what is sent
// through it. The local pool's dialer, the other way round, dials only the
// addresses Blocked refuses: a request to the person's own network reaches
// nothing outside it.
type guardedDialer struct {
	dial   func(ctx context.Context, network, addr string) (net.Conn, error)
	lookup func(ctx context.Context, network, host string) ([]netip.Addr, error)
	local  bool // the pool of requests marked AllowLocal, which goes through no proxy
}

func (g *guardedDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	// The transport dials with the request's context values, so a request
	// sent direct to the proxy's own host:port (a loopback proxy is never
	// used for a loopback link) is checked like any other.
	if rt, _ := ctx.Value(routeKey{}).(*route); !g.local && rt != nil {
		if u := rt.Load(); u != nil && hostPort(u) == addr {
			return g.dial(ctx, network, addr)
		}
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, ok := spelled(host)
	if !ok {
		if ips, err = g.lookup(ctx, "ip", host); err != nil {
			return nil, err
		}
	}
	refused := ErrBlockedAddress
	if g.local {
		refused = ErrNotLocal
	}
	var last error = &net.OpError{Op: "dial", Net: network, Err: fmt.Errorf("%w: %s", refused, host)}
	for _, ip := range ips {
		if Blocked(ip) != g.local {
			continue
		}
		c, err := g.dial(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		if err == nil {
			return c, nil
		}
		last = err
	}
	return nil, last
}

// guardedProxy wraps proxy so a request through it is checked like a direct
// one: with a proxy the dialer only ever sees the proxy's address. The proxy
// resolves names itself, so a name is refused if any address we get for it is
// blocked; if we can't resolve it at all (some networks resolve only at the
// proxy), the request goes ahead.
func guardedProxy(proxy func(*http.Request) (*url.URL, error), lookup func(ctx context.Context, network, host string) ([]netip.Addr, error)) func(*http.Request) (*url.URL, error) {
	return func(req *http.Request) (*url.URL, error) {
		u, err := proxy(req)
		if err != nil || u == nil {
			return u, err
		}
		host := req.URL.Hostname()
		ips, ok := spelled(host)
		if !ok {
			if ips, err = lookup(req.Context(), "ip", host); err != nil {
				return u, nil // only the proxy can resolve it
			}
		}
		for _, ip := range ips {
			if Blocked(ip) {
				return nil, fmt.Errorf("%w: %s", ErrBlockedAddress, host)
			}
		}
		return u, nil
	}
}

// spelled reads host as the address it spells, in any form a system
// resolver reads as one without asking DNS, so none is taken for a name
// only the proxy can resolve: an IP address; the inet_aton forms (127.1,
// 2130706433, 0x7f.0.0.1, 0177.0.0.1); either with a final dot; and
// localhost and the names under it.
func spelled(host string) ([]netip.Addr, bool) {
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{ip}, true
	}
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	if ip, err := netip.ParseAddr(h); err == nil {
		return []netip.Addr{ip}, true
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return []netip.Addr{netip.AddrFrom4([4]byte{127, 0, 0, 1}), netip.IPv6Loopback()}, true
	}
	parts := strings.Split(h, ".")
	if len(parts) > 4 {
		return nil, false
	}
	// Each part is decimal, octal after a 0 or hex after 0x; all but the
	// last are a byte each, and the last fills the bytes left.
	var v uint64
	for i, p := range parts {
		base := 10
		if strings.HasPrefix(p, "0x") {
			base, p = 16, p[2:]
			if p == "" {
				p = "0" // as inet_aton reads it
			}
		} else if len(p) > 1 && p[0] == '0' {
			base, p = 8, p[1:]
		}
		n, err := strconv.ParseUint(p, base, 32)
		if err != nil {
			return nil, false
		}
		if i < len(parts)-1 {
			if n > 255 {
				return nil, false
			}
			v |= n << (24 - 8*i)
		} else {
			if n >= 1<<(32-8*i) {
				return nil, false
			}
			v |= n
		}
	}
	return []netip.Addr{netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})}, true
}

// route is the proxy the transport chose for a request, nil for none,
// carried in the request's context to the dialer. It is set when the
// transport asks for it, so a request on a connection already made (HTTP/2)
// costs no look-up.
type route struct{ atomic.Pointer[url.URL] }

type routeKey struct{}

// routed is the public pool's Proxy: proxy's answer, kept for the dialer.
func routed(proxy func(*http.Request) (*url.URL, error)) func(*http.Request) (*url.URL, error) {
	return func(r *http.Request) (*url.URL, error) {
		u, err := proxy(r)
		if rt, _ := r.Context().Value(routeKey{}).(*route); rt != nil && err == nil {
			rt.Store(u)
		}
		return u, err
	}
}

// hostPort is u's host and port as the transport dials it.
func hostPort(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = map[string]string{"https": "443", "http": "80", "socks5": "1080", "socks5h": "1080"}[u.Scheme]
	}
	return net.JoinHostPort(u.Hostname(), port)
}

// transport is a client's transport: requests marked AllowLocal and those
// that aren't go through pools of their own, so a connection dialled for one
// never carries the other. tune sets what the client needs of both.
func transport(opts Options, http2 bool, tune func(*http.Transport)) pools {
	return pools{public: pool(opts, http2, false, tune), local: pool(opts, http2, true, tune)}
}

func pool(opts Options, http2, local bool, tune func(*http.Transport)) *http.Transport {
	dial := opts.Dial
	if dial == nil {
		dial = (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	}
	g := &guardedDialer{dial: dial, lookup: opts.lookup(), local: local}
	// A proxy would make the connection, to wherever it resolves the name:
	// a request to the person's network goes there itself.
	var proxy func(*http.Request) (*url.URL, error)
	if !local {
		proxy = opts.Proxy
		if proxy == nil {
			proxy = http.ProxyFromEnvironment
		}
		proxy = routed(guardedProxy(proxy, opts.lookup()))
	}
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	if http2 {
		protocols.SetHTTP2(true)
	}
	t := &http.Transport{
		Proxy:                  proxy,
		DialContext:            g.DialContext,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: opts.RootCAs},
		TLSHandshakeTimeout:    15 * time.Second,
		ResponseHeaderTimeout:  30 * time.Second,
		ExpectContinueTimeout:  time.Second,
		IdleConnTimeout:        90 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
		Protocols:              protocols,
	}
	tune(t)
	return t
}

// pools sends each request through the pool its mark picks
// (docs/security.md, "The network"): the address check runs when a
// connection is dialled, and an idle connection is reused by its host and
// port alone. A public request carries a route, so the dialer knows a
// dial to the proxy's address is for that proxy.
type pools struct {
	public, local *http.Transport
}

func (p pools) RoundTrip(r *http.Request) (*http.Response, error) {
	if LocalAllowed(r.Context()) {
		return p.local.RoundTrip(r)
	}
	return p.public.RoundTrip(r.WithContext(context.WithValue(r.Context(), routeKey{}, new(route))))
}

func (p pools) CloseIdleConnections() {
	p.public.CloseIdleConnections()
	p.local.CloseIdleConnections()
}

// uaTransport adds the user agent to every request.
type uaTransport struct {
	next http.RoundTripper
	ua   string
}

func (t uaTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if t.ua != "" && r.Header.Get("User-Agent") == "" {
		r = r.Clone(r.Context())
		r.Header.Set("User-Agent", t.ua)
	}
	return t.next.RoundTrip(r)
}

// CloseIdleConnections lets http.Client.CloseIdleConnections reach the transport.
func (t uaTransport) CloseIdleConnections() {
	if c, ok := t.next.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

// checkRedirect is the redirect rule for a client that follows redirects
// itself. Each hop's address is checked again by the dialer. via holds the
// first request too, so one fewer redirect has been followed.
func checkRedirect(req *http.Request, via []*http.Request) error {
	return checkHop(req, via[0].URL, len(via)-1)
}

// checkHop is the redirect rule (docs/security.md, "The network"), for req,
// the redirect that would be followed next from first, after followed
// others: at most 10 are followed, each HTTPS, Authorization and cookies
// dropped when one changes origin.
func checkHop(req *http.Request, first *url.URL, followed int) error {
	if followed >= 10 {
		return fmt.Errorf("%w: more than 10 redirects", ErrRedirect)
	}
	if req.URL.Scheme != "https" {
		return fmt.Errorf("%w: a redirect to %s:// is not followed", ErrRedirect, req.URL.Scheme)
	}
	if origin(req.URL) != origin(first) {
		req.Header.Del("Authorization")
		req.Header.Del("Cookie")
	}
	return nil
}

func origin(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = map[string]string{"https": "443", "http": "80"}[u.Scheme]
	}
	return u.Scheme + "://" + u.Hostname() + ":" + port
}

// Doer sends one request, as an http.Client does.
type Doer interface {
	Do(*http.Request) (*http.Response, error)
}

// Follow sends req (without a body) through c, which returns redirects
// rather than following them (NewTransfer's client), and follows them by
// hand, each hop by checkHop, the rule a client's own redirects keep. It
// answers the last response; its Request.URL is where the redirects led. The
// caller closes it.
func Follow(c Doer, req *http.Request) (*http.Response, error) {
	first := req.URL
	for followed := 0; ; followed++ {
		resp, err := c.Do(req)
		if err != nil {
			return nil, err
		}
		switch resp.StatusCode {
		case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		default:
			return resp, nil
		}
		loc := resp.Header.Get("Location")
		resp.Body.Close()
		next, err := req.URL.Parse(loc)
		if err != nil || loc == "" {
			return nil, fmt.Errorf("%w: a redirect to %q", ErrRedirect, loc)
		}
		nreq := req.Clone(req.Context())
		nreq.URL, nreq.Host = next, ""
		if err := checkHop(nreq, first, followed); err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusSeeOther && req.Method != http.MethodHead {
			nreq.Method = http.MethodGet
		}
		req = nreq
	}
}

// NewAPI is the client for service APIs and resolving links: HTTP/2 allowed,
// 30 seconds per request, redirects checked hop by hop.
func NewAPI(opts Options) *http.Client {
	t := transport(opts, true, func(t *http.Transport) { t.MaxIdleConnsPerHost = 4 })
	return &http.Client{Transport: uaTransport{t, opts.UserAgent}, Timeout: 30 * time.Second, CheckRedirect: checkRedirect}
}

// NewTransfer is the client for file bytes: HTTP/1.1 only, so each connection is
// its own TCP stream; no overall timeout; no
// compression; redirects are returned to the caller, which resolves them by hand.
func NewTransfer(opts Options) *http.Client {
	t := transport(opts, false, func(t *http.Transport) {
		t.DisableCompression = true
		t.MaxIdleConnsPerHost = 64
		t.MaxConnsPerHost = 72
	})
	return &http.Client{
		Transport:     uaTransport{t, opts.UserAgent},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// NewMedia is the client for sample pictures: 60 seconds per request,
// redirects checked hop by hop: at most 5, HTTPS only, each to a host that
// allowed accepts (docs/security.md, "The network"). Callers check the first
// host themselves, and limit sizes.
func NewMedia(opts Options, allowed func(host string) bool) *http.Client {
	t := transport(opts, true, func(t *http.Transport) { t.MaxIdleConnsPerHost = 4 })
	check := func(req *http.Request, via []*http.Request) error {
		followed := len(via) - 1 // via holds the first request too
		if followed >= 5 {
			return fmt.Errorf("%w: more than 5 redirects", ErrRedirect)
		}
		if host := req.URL.Hostname(); !allowed(host) {
			return fmt.Errorf("%w: a redirect to %s, which pictures don't come from", ErrRedirect, host)
		}
		return checkHop(req, via[0].URL, followed)
	}
	return &http.Client{Transport: uaTransport{t, opts.UserAgent}, Timeout: 60 * time.Second, CheckRedirect: check}
}

// NewLoopback is the client a second launch uses to reach the running app. It
// connects only to 127.0.0.1 and ignores proxies.
func NewLoopback() *http.Client {
	d := &net.Dialer{Timeout: 2 * time.Second}
	t := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(addr)
			if err != nil || host != "127.0.0.1" {
				return nil, fmt.Errorf("%w: %s", ErrBlockedAddress, addr)
			}
			return d.DialContext(ctx, network, addr)
		},
	}
	return &http.Client{Transport: t, Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// LimitReader reads at most max bytes from r; reading more fails with
// ErrTooLarge instead of silently stopping.
func LimitReader(r io.Reader, max int64) io.Reader {
	return &limited{r: r, left: max}
}

type limited struct {
	r    io.Reader
	left int64
}

func (l *limited) Read(p []byte) (int, error) {
	if l.left < 0 {
		return 0, ErrTooLarge
	}
	if int64(len(p)) > l.left+1 {
		p = p[:l.left+1]
	}
	n, err := l.r.Read(p)
	l.left -= int64(n)
	if l.left < 0 {
		return n + int(l.left), ErrTooLarge
	}
	return n, err
}

// UserAgent is the user agent for a version.
func UserAgent(version string) string {
	return "ModelGrimoire/" + version + " (+https://modelgrimoire.app)"
}

// maxRetryAfter is the most seconds RetryAfter reads: a year. More would
// overflow a Duration, and a wait of ages would come out as none at all.
const maxRetryAfter = 365 * 24 * 60 * 60

// RetryAfter reads a Retry-After header (seconds or an HTTP date). Callers
// cap the wait they will keep to.
func RetryAfter(h http.Header, now time.Time) (time.Duration, bool) {
	v := h.Get("Retry-After")
	if v == "" {
		return 0, false
	}
	if s, err := strconv.ParseInt(v, 10, 64); (err == nil || errors.Is(err, strconv.ErrRange)) && s >= 0 {
		return time.Duration(min(s, maxRetryAfter)) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		return max(t.Sub(now), 0), true
	}
	return 0, false
}
