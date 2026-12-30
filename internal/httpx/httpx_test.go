package httpx

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestBlocked(t *testing.T) {
	blocked := []string{
		"127.0.0.1", "127.8.9.10", "::1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254",
		"0.0.0.0", "100.64.1.1", "224.0.0.1", "255.255.255.255", "fc00::1", "fe80::1", "::",
		"::ffff:127.0.0.1", "::ffff:192.168.0.1", "64:ff9b::a00:1", "198.18.0.5", "240.0.0.1",
		// IPv6 forms that carry an IPv4 address, or a local network, inside:
		// local NAT64, 6to4, Teredo, IPv4-compatible and site-local.
		"64:ff9b:1::a00:1", "2002:c0a8:101::1", "2002:7f00:1::1", "2001:0:4136:e378:8000:63bf:3fff:fdd2",
		"::7f00:1", "::c0a8:101", "fec0::1", "fec0:0:0:ffff::1",
	}
	for _, s := range blocked {
		if !Blocked(netip.MustParseAddr(s)) {
			t.Errorf("%s should be blocked", s)
		}
	}
	allowed := []string{"104.18.2.3", "8.8.8.8", "2606:4700::1111", "185.199.108.153"}
	for _, s := range allowed {
		if Blocked(netip.MustParseAddr(s)) {
			t.Errorf("%s should be allowed", s)
		}
	}
}

// The network is down when a name has no answer or a connection can't be
// made; an address the clients refuse is not the network.
func TestUnreachable(t *testing.T) {
	c := NewTransfer(Options{})
	get := func(ctx context.Context, u string) error {
		req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
		resp, err := c.Do(req)
		if err == nil {
			resp.Body.Close()
		}
		return err
	}
	srv := httptest.NewServer(http.HandlerFunc(hello))
	defer srv.Close()
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"nothing listens", get(AllowLocal(context.Background()), "http://127.0.0.1:1/"), true},
		{"no such name", &net.DNSError{Err: "no such host", Name: "nowhere.invalid", IsNotFound: true}, true},
		{"refused", fmt.Errorf("dial: %w", syscall.ECONNREFUSED), true},
		{"a blocked address", get(context.Background(), srv.URL), false},
		{"a blocked address behind the proxy", fmt.Errorf("%w: 10.0.0.1", ErrBlockedAddress), false},
		{"another failure", io.ErrUnexpectedEOF, false},
		{"none", nil, false},
	} {
		if got := Unreachable(tc.err); got != tc.want {
			t.Errorf("%s: Unreachable(%v) = %v, want %v", tc.name, tc.err, got, tc.want)
		}
	}
}

func hello(w http.ResponseWriter, r *http.Request) {
	io.WriteString(w, r.Proto+" "+r.Header.Get("User-Agent"))
}

func TestLocalAddressesNeedAllowLocal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(hello))
	defer srv.Close()
	c := NewAPI(Options{UserAgent: "test/1"})

	_, err := c.Get(srv.URL)
	if !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("err = %v, want ErrBlockedAddress", err)
	}

	req, _ := http.NewRequestWithContext(AllowLocal(context.Background()), "GET", srv.URL, nil)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if !strings.HasSuffix(string(b), "test/1") {
		t.Fatalf("user agent not sent: %q", b)
	}
}

// A connection dialled for a request marked AllowLocal is never reused by
// one that isn't: idle connections are kept by host and port alone, and the
// address check runs only when one is dialled (#357).
func TestALocalConnectionCarriesNoOtherRequest(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		hello(w, r)
	}))
	defer srv.Close()
	for _, c := range []*http.Client{NewAPI(Options{}), NewTransfer(Options{}), NewMedia(Options{}, func(string) bool { return true })} {
		asked.Store(0)
		req, _ := http.NewRequestWithContext(AllowLocal(t.Context()), "GET", srv.URL, nil)
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close() // its connection is idle, kept for the next request
		req, _ = http.NewRequestWithContext(t.Context(), "GET", srv.URL, nil)
		if _, err := c.Do(req); !errors.Is(err, ErrBlockedAddress) {
			t.Errorf("not marked: err = %v, want ErrBlockedAddress", err)
		}
		if n := asked.Load(); n != 1 {
			t.Errorf("the server was asked %d times, want once", n)
		}
	}
}

// dualStack is a name that resolves to a global IPv6 address and to the test
// server's 127.0.0.1, as a NAS on a LAN with global IPv6 does, and a dialler
// that records each address dialled and reaches only 127.0.0.1.
func dualStack(t *testing.T, srv *httptest.Server) (opts Options, link string, dialled func() []string) {
	t.Helper()
	u, _ := url.Parse(srv.URL)
	var mu sync.Mutex
	var got []string
	opts = Options{
		// No proxy, whatever the environment says: the dials are the test.
		Proxy: func(*http.Request) (*url.URL, error) { return nil, nil },
		Lookup: func(_ context.Context, _, host string) ([]netip.Addr, error) {
			if host != "nas.test" {
				return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
			}
			return []netip.Addr{netip.MustParseAddr("2606:4700:4700::1111"), netip.MustParseAddr("127.0.0.1")}, nil
		},
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			mu.Lock()
			got = append(got, addr)
			mu.Unlock()
			if host, _, _ := net.SplitHostPort(addr); host != "127.0.0.1" {
				return nil, &net.OpError{Op: "dial", Net: network, Err: syscall.ENETUNREACH}
			}
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
	}
	return opts, "http://nas.test:" + u.Port() + "/", func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(got)
	}
}

// A request marked AllowLocal connects only to the person's own network: of a
// name's addresses, only those Blocked refuses are dialled, and a name with
// none of them is refused. One not marked dials only the others.
func TestALocalRequestReachesOnlyThePersonsNetwork(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(hello))
	defer srv.Close()
	opts, link, dialled := dualStack(t, srv)
	port := link[len("http://nas.test:") : len(link)-1]
	c := NewTransfer(opts)
	req, _ := http.NewRequestWithContext(AllowLocal(t.Context()), "GET", link, nil)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := dialled(); !slices.Equal(got, []string{"127.0.0.1:" + port}) {
		t.Fatalf("marked: dialled %v, want only 127.0.0.1", got)
	}

	c = NewTransfer(opts)
	req, _ = http.NewRequestWithContext(t.Context(), "GET", link, nil)
	if _, err := c.Do(req); err == nil {
		t.Fatal("not marked: the request went through")
	}
	if got := dialled()[1:]; !slices.Equal(got, []string{"[2606:4700:4700::1111]:" + port}) {
		t.Fatalf("not marked: dialled %v, want only the global address", got)
	}

	opts.Lookup = func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("2606:4700:4700::1111")}, nil
	}
	before := len(dialled())
	req, _ = http.NewRequestWithContext(AllowLocal(t.Context()), "GET", link, nil)
	if _, err := NewTransfer(opts).Do(req); !errors.Is(err, ErrNotLocal) || Unreachable(err) {
		t.Fatalf("marked, a name with no local address: err = %v, want ErrNotLocal", err)
	}
	if got := dialled()[before:]; len(got) != 0 {
		t.Fatalf("dialled %v", got)
	}
}

func tlsServer(t *testing.T) (*httptest.Server, *x509.CertPool) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(hello))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	return srv, pool
}

func TestTransferIsHTTP1APIMayBeHTTP2(t *testing.T) {
	srv, pool := tlsServer(t)
	ctx := AllowLocal(context.Background())
	get := func(c *http.Client) string {
		req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL, nil)
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return string(b)
	}
	if got := get(NewTransfer(Options{RootCAs: pool})); !strings.HasPrefix(got, "HTTP/1.1") {
		t.Fatalf("transfer used %q", got)
	}
	if got := get(NewAPI(Options{RootCAs: pool})); !strings.HasPrefix(got, "HTTP/2") {
		t.Fatalf("API used %q", got)
	}
}

func TestTransferReturnsRedirects(t *testing.T) {
	srv := httptest.NewServer(http.RedirectHandler("https://cdn.example/x", http.StatusFound))
	defer srv.Close()
	req, _ := http.NewRequestWithContext(AllowLocal(context.Background()), "GET", srv.URL, nil)
	resp, err := NewTransfer(Options{}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("status = %d; transfers resolve redirects by hand", resp.StatusCode)
	}
}

func mustReq(t *testing.T, raw string) *http.Request {
	t.Helper()
	req, err := http.NewRequest("GET", raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func TestCheckRedirect(t *testing.T) {
	first := mustReq(t, "https://civitai.com/api/download/models/1")
	next := mustReq(t, "https://civitai.com/other")
	next.Header.Set("Authorization", "Bearer x")
	if err := checkRedirect(next, []*http.Request{first}); err != nil || next.Header.Get("Authorization") == "" {
		t.Fatalf("same origin: err %v, auth %q", err, next.Header.Get("Authorization"))
	}
	cdn := mustReq(t, "https://cdn.example.com/f")
	cdn.Header.Set("Authorization", "Bearer x")
	cdn.Header.Set("Cookie", "a=b")
	if err := checkRedirect(cdn, []*http.Request{first}); err != nil {
		t.Fatal(err)
	}
	if cdn.Header.Get("Authorization") != "" || cdn.Header.Get("Cookie") != "" {
		t.Fatal("credentials kept across origins")
	}
	if err := checkRedirect(mustReq(t, "http://cdn.example.com/f"), []*http.Request{first}); !errors.Is(err, ErrRedirect) {
		t.Fatalf("downgrade to http: %v", err)
	}
	// via holds the first request and one for each redirect followed.
	via := make([]*http.Request, 11)
	for i := range via {
		via[i] = first
	}
	if err := checkRedirect(mustReq(t, "https://civitai.com/again"), via[:10]); err != nil {
		t.Fatalf("the 10th redirect: %v", err)
	}
	if err := checkRedirect(mustReq(t, "https://civitai.com/again"), via); !errors.Is(err, ErrRedirect) {
		t.Fatalf("the 11th redirect: %v", err)
	}
}

// A redirect is followed ten times and no more, whoever follows it: Follow
// by hand, and the API client by itself. The media client stops at five.
func TestRedirectLimitIsOneCount(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/r") { // each /r is one more redirect
			http.Redirect(w, r, strings.TrimPrefix(r.URL.Path, "/r"), http.StatusFound)
			return
		}
		io.WriteString(w, "here")
	}))
	defer srv.Close()
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	opts := Options{RootCAs: pool}
	transfer := NewTransfer(opts)
	for _, tc := range []struct {
		name  string
		limit int
		do    func(*http.Request) (*http.Response, error)
	}{
		{"Follow", 10, func(req *http.Request) (*http.Response, error) { return Follow(transfer, req) }},
		{"NewAPI", 10, NewAPI(opts).Do},
		{"NewMedia", 5, NewMedia(opts, func(string) bool { return true }).Do},
	} {
		get := func(redirects int) (string, error) {
			req, _ := http.NewRequestWithContext(AllowLocal(t.Context()), "GET", srv.URL+strings.Repeat("/r", redirects)+"/", nil)
			resp, err := tc.do(req)
			if err != nil {
				return "", err
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			return string(body), err
		}
		if body, err := get(tc.limit); err != nil || body != "here" {
			t.Errorf("%s, %d redirects: body %q, err %v; want them followed to the end", tc.name, tc.limit, body, err)
		}
		if _, err := get(tc.limit + 1); !errors.Is(err, ErrRedirect) {
			t.Errorf("%s, %d redirects: err = %v, want ErrRedirect", tc.name, tc.limit+1, err)
		}
	}
}

func TestLoopbackOnlyReaches127(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(hello))
	defer srv.Close()
	resp, err := NewLoopback().Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if _, err := NewLoopback().Get("http://localhost.invalid:1/"); !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("err = %v", err)
	}
}

func TestLimitReader(t *testing.T) {
	b, err := io.ReadAll(LimitReader(strings.NewReader("12345"), 5))
	if err != nil || string(b) != "12345" {
		t.Fatalf("exactly the limit: %q, %v", b, err)
	}
	b, err = io.ReadAll(LimitReader(strings.NewReader("123456"), 5))
	if !errors.Is(err, ErrTooLarge) || len(b) > 5 {
		t.Fatalf("over the limit: %q, %v", b, err)
	}
	b, err = io.ReadAll(LimitReader(bytes.NewReader(make([]byte, 1<<20)), 1000))
	if !errors.Is(err, ErrTooLarge) || len(b) > 1000 {
		t.Fatalf("big body: %d bytes, %v", len(b), err)
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)
	h := http.Header{}
	if _, ok := RetryAfter(h, now); ok {
		t.Fatal("no header")
	}
	h.Set("Retry-After", "120")
	if d, ok := RetryAfter(h, now); !ok || d != 2*time.Minute {
		t.Fatalf("seconds: %v", d)
	}
	h.Set("Retry-After", now.Add(30*time.Second).Format(http.TimeFormat))
	if d, ok := RetryAfter(h, now); !ok || d != 30*time.Second {
		t.Fatalf("date: %v", d)
	}
	h.Set("Retry-After", "soon")
	if _, ok := RetryAfter(h, now); ok {
		t.Fatal("garbage accepted")
	}
	// More seconds than a Duration holds are a long wait, not a wait of
	// nothing or less: 9223372037 s overflowed to a negative one.
	for _, v := range []string{"9223372037", "18446744074", "99999999999999999999999"} {
		h.Set("Retry-After", v)
		if d, ok := RetryAfter(h, now); !ok || d != 365*24*time.Hour {
			t.Fatalf("%s seconds: %v, %v; want a year", v, d, ok)
		}
	}
	h.Set("Retry-After", "-5")
	if _, ok := RetryAfter(h, now); ok {
		t.Fatal("a negative wait accepted")
	}
}

// proxyAt is a stand-in proxy that answers 200 to what it is asked for and
// records each request's host and each connection made to it.
func proxyAt(t *testing.T) (srv *httptest.Server, asked func() []string, conns *atomic.Int32) {
	t.Helper()
	var mu sync.Mutex
	var hosts []string
	conns = new(atomic.Int32)
	srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hosts = append(hosts, r.Host)
		mu.Unlock()
		io.WriteString(w, "proxied")
	}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			conns.Add(1)
		}
	}
	srv.Start()
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(hosts)
	}, conns
}

// A company proxy on the person's network is reached for what is sent
// through it, though its address is one the dialer refuses otherwise.
func TestAProxyOnThePrivateNetworkIsReached(t *testing.T) {
	srv, asked, _ := proxyAt(t)
	opts := Options{
		Proxy: func(*http.Request) (*url.URL, error) { return url.Parse("http://10.0.0.5:3128") },
		Lookup: func(context.Context, string, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("93.184.215.14")}, nil
		},
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if addr != "10.0.0.5:3128" {
				return nil, fmt.Errorf("dialled %s", addr)
			}
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		},
	}
	for _, c := range []*http.Client{NewAPI(opts), NewTransfer(opts)} {
		resp, err := c.Get("http://files.example/x")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	if got := asked(); !slices.Equal(got, []string{"files.example", "files.example"}) {
		t.Fatalf("the proxy was asked for %v", got)
	}
}

// The proxy's own address is let through only for a request sent through
// the proxy: a link or a redirect to that address, which the proxy settings
// send direct (a loopback address always is), is checked like any other
// (#359).
func TestTheProxyIsNoTargetOfItsOwn(t *testing.T) {
	srv, asked, conns := proxyAt(t)
	pu, _ := url.Parse(srv.URL)
	// A public server whose file has moved to the proxy's address.
	redirect := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://"+pu.Host+"/file", http.StatusFound)
	}))
	defer redirect.Close()
	roots := x509.NewCertPool()
	roots.AddCert(redirect.Certificate())
	opts := Options{
		RootCAs: roots,
		// As ProxyFromEnvironment does with NO_PROXY=www.example.com: a
		// loopback address, and that host, are never sent through the proxy.
		Proxy: func(r *http.Request) (*url.URL, error) {
			if h := r.URL.Hostname(); h == "www.example.com" || net.ParseIP(h).IsLoopback() {
				return nil, nil
			}
			return pu, nil
		},
		Lookup: func(context.Context, string, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("93.184.215.14")}, nil
		},
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if addr == "93.184.215.14:443" {
				addr = redirect.Listener.Addr().String()
			}
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
	}
	for _, c := range []*http.Client{NewAPI(opts), NewTransfer(opts)} {
		for _, link := range []string{srv.URL + "/file", "https://" + pu.Host + "/file"} {
			resp, err := c.Get(link)
			if err == nil {
				resp.Body.Close()
			}
			if !errors.Is(err, ErrBlockedAddress) {
				t.Errorf("%s: err = %v, want ErrBlockedAddress", link, err)
			}
		}
		req, _ := http.NewRequestWithContext(t.Context(), "GET", "https://www.example.com/moved", nil)
		if _, err := Follow(c, req); !errors.Is(err, ErrBlockedAddress) {
			t.Errorf("a redirect to the proxy: err = %v, want ErrBlockedAddress", err)
		}
	}
	if n := conns.Load(); n != 0 {
		t.Fatalf("the proxy's listener saw %d connections", n)
	}

	for _, c := range []*http.Client{NewAPI(opts), NewTransfer(opts)} {
		resp, err := c.Get("http://proxied.example/x")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	if got := asked(); !slices.Equal(got, []string{"proxied.example", "proxied.example"}) {
		t.Fatalf("the proxy was asked for %v", got)
	}
}

// A request that reuses a connection through the proxy makes no look-up:
// its route is decided only when the transport needs a connection.
func TestAReusedConnectionMakesNoLookUp(t *testing.T) {
	target := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, r.Proto) }))
	target.EnableHTTP2 = true
	target.StartTLS()
	defer target.Close()
	// A CONNECT proxy that tunnels every request to target.
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up, err := net.Dial("tcp", target.Listener.Addr().String())
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		c, _, _ := w.(http.Hijacker).Hijack()
		io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\n")
		go func() { io.Copy(up, c); up.Close() }()
		go func() { io.Copy(c, up); c.Close() }()
	}))
	defer proxy.Close()
	pu, _ := url.Parse(proxy.URL)
	roots := x509.NewCertPool()
	roots.AddCert(target.Certificate())
	var lookups atomic.Int32
	c := NewAPI(Options{
		RootCAs: roots,
		Proxy:   http.ProxyURL(pu),
		Lookup: func(context.Context, string, string) ([]netip.Addr, error) {
			lookups.Add(1)
			return []netip.Addr{netip.MustParseAddr("93.184.215.14")}, nil
		},
	})
	for range 5 {
		resp, err := c.Get("https://example.com/x")
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(b) != "HTTP/2.0" {
			t.Fatalf("answered over %q, want HTTP/2.0", b)
		}
	}
	if n := lookups.Load(); n != 1 {
		t.Fatalf("%d look-ups for 5 requests on one connection, want 1", n)
	}
}

// A host that spells a loopback address in a form DNS doesn't answer for
// is read as that address, never sent through the proxy as a name only it
// can resolve (#359).
func TestOddSpellingsOfLoopbackAreRefused(t *testing.T) {
	srv, asked, conns := proxyAt(t)
	pu, _ := url.Parse(srv.URL)
	opts := Options{
		// As ProxyFromEnvironment does: only the plain spellings of
		// loopback go direct.
		Proxy: func(r *http.Request) (*url.URL, error) {
			if h := r.URL.Hostname(); h == "localhost" || net.ParseIP(h).IsLoopback() {
				return nil, nil
			}
			return pu, nil
		},
		// As Go's resolver on Linux: none of these spellings is a name.
		Lookup: func(_ context.Context, _, host string) ([]netip.Addr, error) {
			return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
		},
	}
	for _, c := range []*http.Client{NewAPI(opts), NewTransfer(opts)} {
		for _, host := range []string{
			"localhost.", "LocalHost", "app.localhost", "127.1", "127.0.1", "2130706433",
			"0x7f.0.0.1", "0x7f000001", "0177.0.0.1", "127.0.0.1.", "[::ffff:127.0.0.1]", "0",
		} {
			for _, scheme := range []string{"http", "https"} {
				link := scheme + "://" + host + ":" + pu.Port() + "/file"
				resp, err := c.Get(link)
				if err == nil {
					resp.Body.Close()
				}
				if !errors.Is(err, ErrBlockedAddress) {
					t.Errorf("%s: err = %v, want ErrBlockedAddress", link, err)
				}
			}
		}
	}
	if got, n := asked(), conns.Load(); len(got) != 0 || n != 0 {
		t.Fatalf("the proxy was asked for %v, in %d connections", got, n)
	}
}

func TestSpelled(t *testing.T) {
	for host, want := range map[string]string{
		"127.1": "127.0.0.1", "10.258": "10.0.1.2", "192.168.65535": "192.168.255.255", "3232235777": "192.168.1.1",
		"0xC0.0xa8.1.1": "192.168.1.1", "0300.0250.01.01": "192.168.1.1", "0x": "0.0.0.0", "8.8.8.8.": "8.8.8.8",
		"::1": "::1", "LOCALHOST.": "127.0.0.1",
	} {
		if got, ok := spelled(host); !ok || got[0].String() != want {
			t.Errorf("spelled(%q) = %v, %v; want %s", host, got, ok, want)
		}
	}
	for _, host := range []string{"example.com", "1.2.3.4.5", "256.1.1.1", "1.65536.1", "4294967296", "1..1", "08.0.0.1", "0x1g", "localhost.example", ""} {
		if got, ok := spelled(host); ok {
			t.Errorf("spelled(%q) = %v, want no address", host, got)
		}
	}
}

func TestProxyIsNotAWayIn(t *testing.T) {
	// A stand-in proxy that records what it was asked to reach.
	var asked []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Host)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()
	pu, _ := url.Parse(proxy.URL)
	c := NewAPI(Options{Proxy: http.ProxyURL(pu)})

	for _, target := range []string{"https://10.0.0.1/", "https://169.254.169.254/latest", "https://[::1]/", "https://localhost/"} {
		req, _ := http.NewRequestWithContext(t.Context(), "GET", target, nil)
		if _, err := c.Do(req); !errors.Is(err, ErrBlockedAddress) {
			t.Errorf("%s through the proxy: err = %v", target, err)
		}
	}
	if len(asked) != 0 {
		t.Fatalf("the proxy was asked for %v", asked)
	}

	// A request to the person's own network goes there itself, never through
	// the proxy, which would connect wherever it resolves the name.
	req, _ := http.NewRequestWithContext(AllowLocal(t.Context()), "GET", "http://127.0.0.1:1/", nil)
	if _, err := c.Do(req); !Unreachable(err) {
		t.Fatalf("AllowLocal: err = %v, want 127.0.0.1:1 dialled and refused", err)
	}
	if len(asked) != 0 {
		t.Fatalf("the proxy was asked for %v", asked)
	}
}

func TestFollowGoesByHandAndDropsCredentials(t *testing.T) {
	var seen []string
	var other *httptest.Server
	same := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, "same "+r.URL.Path+" "+r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/a":
			http.Redirect(w, r, "/b", http.StatusFound) // same origin: the token stays
		case "/b":
			http.Redirect(w, r, other.URL+"/c", http.StatusTemporaryRedirect)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/plain":
			http.Redirect(w, r, "http://example.com/x", http.StatusFound)
		}
	}))
	defer same.Close()
	other = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, "other "+r.URL.Path+" "+r.Header.Get("Authorization"))
		io.WriteString(w, "here")
	}))
	defer other.Close()
	pool := x509.NewCertPool()
	pool.AddCert(same.Certificate())
	c := NewTransfer(Options{RootCAs: pool})
	get := func(path string) (*http.Response, error) {
		req, _ := http.NewRequestWithContext(AllowLocal(context.Background()), "GET", same.URL+path, nil)
		req.Header.Set("Authorization", "Bearer t")
		return Follow(c, req)
	}
	resp, err := get("/a")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Request.URL.String() != other.URL+"/c" {
		t.Fatalf("ended at %s with %d", resp.Request.URL, resp.StatusCode)
	}
	want := []string{"same /a Bearer t", "same /b Bearer t", "other /c "}
	if strings.Join(seen, "|") != strings.Join(want, "|") {
		t.Fatalf("requests %q, want %q", seen, want)
	}
	if _, err := get("/loop"); !errors.Is(err, ErrRedirect) {
		t.Fatalf("a redirect loop: %v", err)
	}
	if _, err := get("/plain"); !errors.Is(err, ErrRedirect) {
		t.Fatalf("a redirect to plain HTTP: %v", err)
	}
}

func TestMediaFollowsOnlyAllowedHostsAndFiveHops(t *testing.T) {
	var away *httptest.Server
	var awaySeen atomic.Bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/away":
			http.Redirect(w, r, strings.Replace(away.URL, "127.0.0.1", "localhost", 1)+"/x", http.StatusFound)
		case r.URL.Path == "/plain":
			http.Redirect(w, r, "http://127.0.0.1/x", http.StatusFound)
		case strings.HasPrefix(r.URL.Path, "/r"): // each /r is one more hop
			http.Redirect(w, r, strings.TrimPrefix(r.URL.Path, "/r"), http.StatusFound)
		default:
			io.WriteString(w, "here")
		}
	}))
	defer srv.Close()
	away = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { awaySeen.Store(true) }))
	defer away.Close()
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	c := NewMedia(Options{RootCAs: pool}, func(host string) bool { return host == "127.0.0.1" })
	get := func(path string) error {
		req, _ := http.NewRequestWithContext(AllowLocal(t.Context()), "GET", srv.URL+path, nil)
		resp, err := c.Do(req)
		if err == nil {
			resp.Body.Close()
		}
		return err
	}
	if err := get(strings.Repeat("/r", 5) + "/"); err != nil {
		t.Fatalf("5 hops: %v", err)
	}
	for _, path := range []string{strings.Repeat("/r", 6) + "/", "/away", "/plain"} {
		if err := get(path); !errors.Is(err, ErrRedirect) {
			t.Errorf("%s: err = %v, want ErrRedirect", path, err)
		}
	}
	if awaySeen.Load() {
		t.Fatal("a host not allowed was asked")
	}
}
