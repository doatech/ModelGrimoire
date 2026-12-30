// Package direct is the service for any other link: a file on a web server
// (docs/spec.md, § 5 "ModelScope and direct links"). Its identity is the link
// itself; a token in it stays out of records, exports and logs.
package direct

import (
	"context"
	"errors"
	"fmt"
	"math"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/safepath"
	"github.com/doatech/modelgrimoire/internal/source"
)

// Service resolves direct links.
type Service struct {
	client httpx.Doer // httpx.NewTransfer's: redirects are followed by hand
	lookup func(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Options are the service's settings.
type Options struct {
	// Lookup resolves names, as the client's httpx.Options.Lookup does; nil
	// for the system's (tests set their own).
	Lookup func(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// New returns the service, asking through client.
func New(client httpx.Doer, opts Options) *Service {
	s := &Service{client: client, lookup: opts.Lookup}
	if s.lookup == nil {
		s.lookup = net.DefaultResolver.LookupNetIP
	}
	return s
}

func (*Service) Name() string { return source.Direct }

// Resolve probes the link at once, so a dead link fails before it is queued.
// Whether it may reach the person's own network is decided here, once: the
// download keeps the answer, and hands it to each later probe and fresh link
// as httpx.AllowLocal.
func (s *Service) Resolve(ctx context.Context, link string) (source.Resolved, error) {
	u, err := source.Parse(link)
	if err != nil {
		return source.Resolved{}, err
	}
	if ctx, err = s.decide(ctx, u); err != nil {
		return source.Resolved{}, err
	}
	f, err := s.probe(ctx, link)
	if err != nil {
		return source.Resolved{}, err
	}
	// A file a scan wouldn't list is no model: refused before it is
	// queued. A size the server won't say leaves it to the name.
	size := f.Size
	if size < 0 {
		size = math.MaxInt64
	}
	if !source.IsWeights(f.Name, size) {
		return source.Resolved{}, apperr.New(source.CodeNotAModel, "The link's file, "+f.Name+", isn't a model. Copy the link to the model's file instead.")
	}
	f.Picked = true // its one file
	return source.Resolved{Source: s.Name(), Link: link, Title: f.Name, Files: []source.File{f}}, nil
}

// Probe asks what a download's link answers now, as probe does.
func (s *Service) Probe(ctx context.Context, link string) (source.File, error) {
	f, err := s.probe(ctx, link)
	return f, s.queued(ctx, link, err)
}

// probe asks what the link answers: HEAD for the file's size, name and hash,
// then GET with "Range: bytes=0-0", since only a 206 proves ranges.
func (s *Service) probe(ctx context.Context, link string) (source.File, error) {
	u, err := source.Parse(link)
	if err != nil {
		return source.File{}, err
	}
	local, err := kept(ctx, u)
	if err != nil {
		return source.File{}, err
	}
	f := source.File{Identity: source.DirectIdentity(u.String()), Link: link, Size: -1, Local: local}
	head, err := s.ask(ctx, http.MethodHead, u, "")
	if err != nil {
		return f, err
	}
	head.Body.Close()
	if err := refused(head); err != nil && !headRefused(head.StatusCode) {
		return f, err
	} else if err == nil {
		read(&f, head, u)
	}
	// A server may refuse HEAD (Civitai's CDN does) or not say whether it
	// takes ranges: one byte, asked for, says.
	part, err := s.ask(ctx, http.MethodGet, u, "bytes=0-0")
	if err != nil {
		return f, err
	}
	defer part.Body.Close()
	if err := refused(part); err != nil {
		return f, err
	}
	if f.Name == "" { // HEAD said nothing
		read(&f, part, u)
	}
	f.Ranges = part.StatusCode == http.StatusPartialContent
	if total := totalOf(part.Header.Get("Content-Range")); f.Ranges && total >= 0 {
		f.Size = total
	}
	return f, nil
}

// Link follows the link's redirects by hand to where its bytes are, never
// with a Range header (some CDNs sign the range into the link).
func (s *Service) Link(ctx context.Context, link string) (source.Link, error) {
	u, err := source.Parse(link)
	if err != nil {
		return source.Link{}, err
	}
	if _, err := kept(ctx, u); err != nil {
		return source.Link{}, err
	}
	resp, err := s.ask(ctx, http.MethodHead, u, "")
	if err != nil {
		return source.Link{}, s.queued(ctx, link, err)
	}
	resp.Body.Close()
	// Where the redirects led is the link, whatever HEAD got there: a CDN
	// that refuses HEAD still serves GET.
	return source.Link{URL: resp.Request.URL.String()}, nil
}

// ask sends one request, following redirects by hand.
func (s *Service) ask(ctx context.Context, method string, u *url.URL, rng string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		return nil, apperr.Invalidf("url", "That isn't a link Model Grimoire can use.")
	}
	req.Header.Set("Accept-Encoding", "identity")
	if rng != "" {
		req.Header.Set("Range", rng)
	}
	resp, err := httpx.Follow(s.client, req)
	if err != nil {
		return nil, source.RequestError(ctx, err)
	}
	return resp, nil
}

// headRefused is a HEAD answer that may only mean HEAD isn't allowed.
func headRefused(status int) bool {
	return status == http.StatusForbidden || status == http.StatusMethodNotAllowed || status == http.StatusNotImplemented
}

// refused turns a refusal into what it means for people (spec § 5).
func refused(resp *http.Response) error {
	switch s := resp.StatusCode; {
	case s >= 200 && s < 300:
		if mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); mt == "text/html" || mt == "application/xhtml+xml" {
			return apperr.New(source.CodeWebPage, "The link opens a web page, not a file. Copy the file's download link instead.")
		}
		return nil
	case s == http.StatusUnauthorized:
		return apperr.New(source.CodeTokenNeeded, "The server requires you to sign in to download this file.")
	case s == http.StatusForbidden:
		return apperr.New(source.CodeDenied, "The server refused access to this file.")
	case s == http.StatusNotFound || s == http.StatusGone:
		return apperr.New(source.CodeGone, "There's no file at this link.")
	case s == http.StatusTooManyRequests || s >= 500:
		return apperr.New(apperr.ServiceError, fmt.Sprintf("The server is busy or having problems (HTTP %d). Try again later.", s))
	}
	return apperr.New(apperr.ServiceError, fmt.Sprintf("The server returned HTTP %d instead of the file.", resp.StatusCode))
}

var sha256Hex = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

// read takes the file's name, size, ETag and hash from an answer.
func read(f *source.File, resp *http.Response, u *url.URL) {
	if f.Name == "" {
		f.Name = nameOf(resp.Header.Get("Content-Disposition"), resp.Request.URL, u)
	}
	if resp.StatusCode == http.StatusOK && resp.ContentLength >= 0 {
		f.Size = resp.ContentLength
	}
	// A weak ETag can't carry a resume (If-Range needs a strong one).
	if e := resp.Header.Get("ETag"); e != "" && !strings.HasPrefix(e, "W/") {
		f.ETag = e
	}
	if h := strings.Trim(resp.Header.Get("X-Linked-Etag"), `"`); sha256Hex.MatchString(h) {
		f.SHA256 = strings.ToLower(h)
	}
	f.Host = resp.Request.URL.Hostname()
}

// nameOf is the file's name: from Content-Disposition, else the last part
// of the link's path (where redirects led, then as given), made safe.
func nameOf(disposition string, final, given *url.URL) string {
	if _, params, err := mime.ParseMediaType(disposition); err == nil && params["filename"] != "" {
		return safepath.CleanName(path.Base(strings.ReplaceAll(params["filename"], `\`, "/")))
	}
	for _, u := range []*url.URL{given, final} {
		if base := path.Base(u.Path); base != "/" && base != "." && base != "" {
			return safepath.CleanName(base)
		}
	}
	return "download"
}

// totalOf reads the total of "bytes 0-0/1234"; -1 when it doesn't say.
func totalOf(cr string) int64 {
	_, total, ok := strings.Cut(cr, "/")
	if !ok {
		return -1
	}
	n, err := strconv.ParseInt(total, 10, 64)
	if err != nil || n < 0 {
		return -1
	}
	return n
}

// decide is whether a link being looked up may reach the person's own
// network (docs/security.md, "The network"): only one they typed
// (source.Typed) whose host is there as they add it. Plain HTTP goes nowhere
// else.
func (s *Service) decide(ctx context.Context, u *url.URL) (context.Context, error) {
	// By the name's addresses now, not the link's text: a name of anyone's
	// may point into the person's network.
	local := s.isLocal(ctx, u.Hostname())
	switch {
	case !source.WasTyped(ctx) && (local || u.Scheme == "http"):
		return ctx, apperr.New(source.CodeDenied, source.NotTyped)
	case u.Scheme == "http" && !local:
		return ctx, apperr.Invalidf("url", "Links outside your own network need https://.")
	case local:
		return httpx.AllowLocal(ctx), nil
	}
	return ctx, nil
}

// kept is the answer decide gave when the download was added, which comes
// back with each probe and fresh link (httpx.AllowLocal), never from what the
// name resolves to now: a link added as public that now leads into the
// person's network is refused when it connects (httpx.Blocked).
func kept(ctx context.Context, u *url.URL) (bool, error) {
	local := httpx.LocalAllowed(ctx)
	if u.Scheme == "http" && !local {
		return false, apperr.New(source.CodeDenied, "The link isn't an https link, and the download wasn't added as one to your own network. If it is yours, cancel the download and add its link again in Add.")
	}
	return local, nil
}

// isLocal reports whether host is on the person's own network: an address
// public services never have, or a name with one. Its requests then dial
// only such addresses (httpx.AllowLocal): a NAS on a dual-stack LAN is
// reached at its private address, never its global one.
func (s *Service) isLocal(ctx context.Context, host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return httpx.Blocked(ip)
	}
	ips, err := s.lookup(ctx, "ip", host)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(ips, httpx.Blocked)
}

// What a queued download is told when its link's host has moved since it
// was added (source.CodeAddAgain): both ways on, as a name can move back.
const (
	MovedOut = "The download was added as a link to your own network, and its link now leads outside it. Retry if that changes, or, if it has moved for good, cancel the download and add its link again in Add."
	MovedIn  = "The download wasn't added as a link to your own network, and its link now leads there. Retry if that changes, or, if the address is yours, cancel the download and add its link again in Add."
)

// queued says what a queued download's refused address means
// (source.Queued; a look-up has no download to say it of). Where the link's
// own host has moved into the person's network, or out of it, since the
// download was added, it says both ways on (source.CodeAddAgain): tried
// again once the link leads where it did, or added again in Add, decided
// afresh; a redirect refused stays a plain refusal, as adding the link
// again would change nothing.
func (s *Service) queued(ctx context.Context, link string, err error) error {
	if !errors.Is(err, httpx.ErrBlockedAddress) || !source.WasQueued(ctx) {
		return err
	}
	u, perr := source.Parse(link)
	if perr != nil {
		return err
	}
	local, now := httpx.LocalAllowed(ctx), s.isLocal(ctx, u.Hostname())
	switch {
	case local && !now:
		return apperr.Wrap(err, source.CodeAddAgain, MovedOut)
	case !local && now:
		return apperr.Wrap(err, source.CodeAddAgain, MovedIn)
	}
	return err
}
