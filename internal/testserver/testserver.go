// Package testserver is for tests only: a local file server that misbehaves on
// demand, standing in for services and their CDNs (docs/architecture.md,
// "Testing").
//
// Its files are made up from their name, so a 10 GB file costs no disk and
// any range of it can be checked. It has four origins, each its own listener:
//
//   - Files (HTTPS) serves /<name> directly, as a direct link does.
//   - Service (HTTPS) gives the recorded answers of services' APIs it is
//     handed (Answer, LoadAnswers), and answers /resolve/<name> with a
//     redirect to a signed link on the CDN, as a service's download URL does.
//   - CDN (HTTPS) serves /<name> only with a valid, unexpired signature.
//   - Plain (HTTP) serves /<name> like Files, for links on the person's own
//     network.
//
// Every request is counted, with its headers, so a test can see what a
// client sent.
package testserver

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Server is the test server. Its fields are set by New and don't change.
type Server struct {
	Files, Service, CDN, Plain string // base URLs, without a trailing slash

	files, service, cdn, plain *httptest.Server
	key                        []byte

	mu       sync.Mutex
	byName   map[string]*File
	style    SignStyle
	life     time.Duration
	token    string
	requests []Request
	answers  []Answer
}

// SignStyle is how a signed link says when it expires.
type SignStyle int

const (
	AmzStyle     SignStyle = iota // X-Amz-Date and X-Amz-Expires (S3, Cloudflare R2)
	ExpiresStyle                  // Expires=<unix seconds> (CloudFront)
	ExpStyle                      // exp=<unix seconds>
	SEStyle                       // se=<RFC 3339> (Azure)
)

// Request is what the server saw of one request.
type Request struct {
	Origin string // "files", "service", "cdn" or "plain"
	Method string
	Path   string
	Query  string
	Header http.Header
	Status int
}

// New starts the server. Close it when done.
func New() *Server {
	s := &Server{byName: map[string]*File{}, key: []byte("testserver"), life: time.Hour}
	s.files = httptest.NewTLSServer(s.handler("files"))
	s.service = httptest.NewTLSServer(s.handler("service"))
	s.cdn = httptest.NewTLSServer(s.handler("cdn"))
	s.plain = httptest.NewServer(s.handler("plain"))
	s.Files, s.Service, s.CDN, s.Plain = s.files.URL, s.service.URL, s.cdn.URL, s.plain.URL
	return s
}

// Close stops every listener.
func (s *Server) Close() {
	for _, h := range []*httptest.Server{s.files, s.service, s.cdn, s.plain} {
		h.CloseClientConnections()
		h.Close()
	}
}

// Certs holds the certificate the HTTPS origins use, for a client's RootCAs.
func (s *Server) Certs() *x509.CertPool {
	pool := x509.NewCertPool()
	pool.AddCert(s.files.Certificate())
	return pool
}

// SignLinks sets how signed links say when they expire and how long they last
// (an hour to start with).
func (s *Server) SignLinks(style SignStyle, life time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.style, s.life = style, life
}

// RequireToken makes the service refuse /resolve without
// "Authorization: Bearer <token>" ("" to stop).
func (s *Server) RequireToken(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.token = token
}

// Requests returns what the server has seen, oldest first.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.requests...)
}

// URL is the direct link to a file on the Files origin.
func (s *Server) URL(name string) string { return s.Files + "/" + name }

// ResolveURL is the service's link to a file, which redirects to the CDN.
func (s *Server) ResolveURL(name string) string { return s.Service + "/resolve/" + name }

// File is one made-up file. Its bytes depend on its name and how many times it
// has changed.
type File struct {
	Name string

	mu      sync.Mutex
	size    int64
	version int
	head    []byte // the file's first bytes, when a test gives them (a model's header)
	b       Behaviour
	faults  []Fault
	stats   Stats
	sum     map[int]string // SHA256 by version, once computed
}

// Behaviour is how a file is served, until changed.
type Behaviour struct {
	NoRanges    bool   // ignore Range and answer 200 with the whole file
	NoLength    bool   // no Content-Length and no ranges (the size is unknown)
	NoHead      bool   // answer HEAD with 403, as Civitai's CDN does
	HTML        bool   // answer with a login page
	WrongStart  bool   // a Content-Range that starts after where it was asked to
	DropAfter   int64  // drop each connection after this many bytes of body
	StallAfter  int64  // after this many bytes of body, send nothing more
	Rate        int64  // bytes per second per connection; 0 is as fast as possible
	CorruptAt   int64  // serve this offset with its bits flipped; -1 for none
	SHA256      string // the hash to advertise instead of the real one
	Disposition string // a Content-Disposition header
	NoETag      bool
}

// Fault answers a request instead of the file.
type Fault struct {
	Status int
	Header map[string]string // Retry-After, Location, …
}

// Stats counts what was asked of a file.
type Stats struct {
	Requests int      // GET and HEAD, faults included
	Heads    int      // HEAD
	Ranges   []string // the Range headers of GETs, in order ("" for none)
	Bytes    int64    // body bytes sent
	Active   int      // GETs being answered now
	MaxConns int      // the most GETs answered at once
}

// Add makes a file of size bytes; it starts well behaved.
func (s *Server) Add(name string, size int64) *File {
	f := &File{Name: name, size: size, b: Behaviour{CorruptAt: -1}, sum: map[int]string{}}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.byName[name] = f
	return f
}

// Set changes how the file is served.
func (f *File) Set(change func(*Behaviour)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(&f.b)
}

// Fail answers the next n requests for the file with fault.
func (f *File) Fail(n int, fault Fault) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for range n {
		f.faults = append(f.faults, fault)
	}
}

// Change replaces the file on the server with one of size bytes: new bytes, a
// new ETag.
func (f *File) Change(size int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.size = size
	f.version++
}

// Size is the file's size now.
func (f *File) Size() int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.size
}

// ETag is the file's entity tag now, quoted.
func (f *File) ETag() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.etag()
}

func (f *File) etag() string { return fmt.Sprintf(`"%s-%d"`, f.Name, f.version) }

// Stats returns the file's counters.
func (f *File) Stats() Stats {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.stats
	st.Ranges = append([]string(nil), st.Ranges...)
	return st
}

// SHA256 is the hash of the file's bytes now, in hex. A large file takes a
// while the first time.
func (f *File) SHA256() string {
	f.mu.Lock()
	seed, size, version, head := f.seed(), f.size, f.version, f.head
	if s, ok := f.sum[version]; ok {
		f.mu.Unlock()
		return s
	}
	f.mu.Unlock()
	h := sha256.New()
	buf := make([]byte, 1<<20)
	for off := int64(0); off < size; off += int64(len(buf)) {
		p := buf[:min(int64(len(buf)), size-off)]
		fill(seed, head, off, p)
		h.Write(p)
	}
	sum := hex.EncodeToString(h.Sum(nil))
	f.mu.Lock()
	f.sum[version] = sum
	f.mu.Unlock()
	return sum
}

// AutoV1 is Civitai's quick hash of the file's bytes now, in lower-case hex:
// the SHA256 of the 64 KiB at 1 MiB, its first 8 hex. Worked out here on its
// own, so a test checks the app's against it.
func (f *File) AutoV1() string {
	f.mu.Lock()
	seed, size, head := f.seed(), f.size, f.head
	f.mu.Unlock()
	p := make([]byte, min(max(size-1<<20, 0), 64<<10))
	fill(seed, head, 1<<20, p)
	sum := sha256.Sum256(p)
	return hex.EncodeToString(sum[:4])
}

// Save writes the file's bytes now to path, as a copy the person has.
func (f *File) Save(path string) error {
	f.mu.Lock()
	seed, size, head := f.seed(), f.size, f.head
	f.mu.Unlock()
	out, err := os.Create(path)
	if err != nil {
		return err
	}
	buf := make([]byte, 1<<20)
	for off := int64(0); off < size && err == nil; off += int64(len(buf)) {
		p := buf[:min(int64(len(buf)), size-off)]
		fill(seed, head, off, p)
		_, err = out.Write(p)
	}
	return errors.Join(err, out.Close())
}

// Verify compares a file on disk with this one's bytes, naming the first
// offset that differs.
func (f *File) Verify(path string) error {
	f.mu.Lock()
	seed, size, head := f.seed(), f.size, f.head
	f.mu.Unlock()
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	fi, err := file.Stat()
	if err != nil {
		return err
	}
	if fi.Size() != size {
		return fmt.Errorf("%s is %d bytes, want %d", path, fi.Size(), size)
	}
	got, want := make([]byte, 1<<20), make([]byte, 1<<20)
	for off := int64(0); off < size; off += int64(len(got)) {
		n := min(int64(len(got)), size-off)
		if _, err := io.ReadFull(file, got[:n]); err != nil {
			return err
		}
		fill(seed, head, off, want[:n])
		for i := range n {
			if got[i] != want[i] {
				return fmt.Errorf("%s differs at byte %d", path, off+i)
			}
		}
	}
	return nil
}

// Seed is what the file's bytes are made from now, for Fill.
func (f *File) Seed() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.seed()
}

func (f *File) seed() uint64 {
	h := sha256.Sum256([]byte(f.Name + "\x00" + strconv.Itoa(f.version)))
	return binary.LittleEndian.Uint64(h[:8])
}

// SetHead makes the file start with head (a model's header, say), its other
// bytes made up as before. It changes the file's bytes, not its ETag.
func (f *File) SetHead(head []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.head = append([]byte(nil), head...)
	clear(f.sum)
}

// fill is Fill with the file's own first bytes over the made-up ones.
func fill(seed uint64, head []byte, off int64, p []byte) {
	Fill(seed, off, p)
	if off < int64(len(head)) {
		copy(p, head[off:])
	}
}

// Fill writes the bytes of the file with this seed, from offset off, into p.
// Each 8-byte word is a hash of its index, so any range is quick to make.
func Fill(seed uint64, off int64, p []byte) {
	w := uint64(off / 8)
	skip := int(off % 8)
	var word [8]byte
	for len(p) > 0 {
		if skip == 0 && len(p) >= 8 {
			binary.LittleEndian.PutUint64(p, mix(seed^w))
			p = p[8:]
		} else {
			binary.LittleEndian.PutUint64(word[:], mix(seed^w))
			n := copy(p, word[skip:])
			p = p[n:]
			skip = 0
		}
		w++
	}
}

// mix is SplitMix64's finaliser.
func mix(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ x>>30) * 0xbf58476d1ce4e5b9
	x = (x ^ x>>27) * 0x94d049bb133111eb
	return x ^ x>>31
}

func (s *Server) handler(origin string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			s.mu.Lock()
			s.requests = append(s.requests, Request{Origin: origin, Method: r.Method, Path: r.URL.Path,
				Query: r.URL.RawQuery, Header: r.Header.Clone(), Status: rec.status})
			s.mu.Unlock()
		}()
		switch origin {
		case "service":
			if !s.answer(rec, r) {
				s.resolve(rec, r)
			}
		case "cdn":
			if !s.signed(r) {
				http.Error(rec, "the signature has expired", http.StatusForbidden)
				return
			}
			s.serve(rec, r)
		default:
			s.serve(rec, r)
		}
	})
}

func (s *Server) file(name string) *File {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.byName[name]
}

// resolve redirects to a freshly signed link on the CDN.
func (s *Server) resolve(w http.ResponseWriter, r *http.Request) {
	name, ok := strings.CutPrefix(r.URL.Path, "/resolve/")
	f := s.file(name)
	if !ok || f == nil {
		http.NotFound(w, r)
		return
	}
	s.mu.Lock()
	token := s.token
	s.mu.Unlock()
	if token != "" && r.Header.Get("Authorization") != "Bearer "+token {
		http.Error(w, "a token is needed", http.StatusUnauthorized)
		return
	}
	http.Redirect(w, r, s.Sign(name, time.Now()), http.StatusFound)
}

// Sign makes a link to name on the CDN, signed at now.
func (s *Server) Sign(name string, now time.Time) string {
	s.mu.Lock()
	style, life := s.style, s.life
	s.mu.Unlock()
	now = now.UTC().Truncate(time.Second)
	end := now.Add(life)
	var q string
	switch style {
	case AmzStyle:
		q = fmt.Sprintf("X-Amz-Date=%s&X-Amz-Expires=%d", now.Format("20060102T150405Z"), int(life/time.Second))
	case ExpiresStyle:
		q = fmt.Sprintf("Expires=%d", end.Unix())
	case ExpStyle:
		q = fmt.Sprintf("exp=%d", end.Unix())
	case SEStyle:
		q = "se=" + end.Format(time.RFC3339)
	}
	return s.CDN + "/" + name + "?" + q + "&sig=" + s.sig(name, q)
}

func (s *Server) sig(name, q string) string {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte(name + "?" + q))
	return hex.EncodeToString(m.Sum(nil))[:16]
}

// signed checks a CDN link's signature and that it hasn't expired.
func (s *Server) signed(r *http.Request) bool {
	raw := r.URL.RawQuery
	i := strings.LastIndex(raw, "&sig=")
	if i < 0 {
		return false
	}
	q, sig := raw[:i], raw[i+len("&sig="):]
	if !hmac.Equal([]byte(sig), []byte(s.sig(strings.TrimPrefix(r.URL.Path, "/"), q))) {
		return false
	}
	v := r.URL.Query()
	var end time.Time
	switch {
	case v.Get("X-Amz-Date") != "":
		t, err := time.Parse("20060102T150405Z", v.Get("X-Amz-Date"))
		secs, err2 := strconv.Atoi(v.Get("X-Amz-Expires"))
		if err != nil || err2 != nil {
			return false
		}
		end = t.Add(time.Duration(secs) * time.Second)
	case v.Get("Expires") != "" || v.Get("exp") != "":
		secs, err := strconv.ParseInt(v.Get("Expires")+v.Get("exp"), 10, 64)
		if err != nil {
			return false
		}
		end = time.Unix(secs, 0)
	case v.Get("se") != "":
		t, err := time.Parse(time.RFC3339, v.Get("se"))
		if err != nil {
			return false
		}
		end = t
	default:
		return false
	}
	return time.Now().Before(end)
}

// serve answers with a file, or a part of it, as it is told to behave.
func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	f := s.file(strings.TrimPrefix(r.URL.Path, "/"))
	if f == nil || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		http.NotFound(w, r)
		return
	}
	f.mu.Lock()
	f.stats.Requests++
	if r.Method == http.MethodHead {
		f.stats.Heads++
	} else {
		f.stats.Ranges = append(f.stats.Ranges, r.Header.Get("Range"))
	}
	if len(f.faults) > 0 {
		fault := f.faults[0]
		f.faults = f.faults[1:]
		f.mu.Unlock()
		for k, v := range fault.Header {
			w.Header().Set(k, v)
		}
		w.WriteHeader(fault.Status)
		return
	}
	b, size, etag, seed, head := f.b, f.size, f.etag(), f.seed(), f.head
	f.mu.Unlock()

	if b.HTML {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, "<!doctype html><title>Sign in</title><p>Sign in to download this file.")
		return
	}
	if r.Method == http.MethodHead && b.NoHead {
		http.Error(w, "HEAD is not allowed on signed links", http.StatusForbidden)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	if !b.NoETag {
		h.Set("ETag", etag)
	}
	sum := b.SHA256
	if sum == "" && size <= 64<<20 {
		sum = f.SHA256() // advertised only where it's quick to make
	}
	if sum != "" {
		h.Set("X-Linked-Etag", `"`+sum+`"`)
	}
	if b.Disposition != "" {
		h.Set("Content-Disposition", b.Disposition)
	}
	start, end, partial := int64(0), size, false
	if !b.NoRanges && !b.NoLength {
		h.Set("Accept-Ranges", "bytes")
		if rg := r.Header.Get("Range"); rg != "" && ifRange(r, etag) {
			a, z, err := parseRange(rg, size)
			if err != nil {
				h.Set("Content-Range", fmt.Sprintf("bytes */%d", size))
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			start, end, partial = a, z, true
			if b.WrongStart {
				start = min(start+1, end)
			}
		}
	}
	if !b.NoLength {
		h.Set("Content-Length", strconv.FormatInt(end-start, 10))
	}
	if partial {
		h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end-1, size))
		w.WriteHeader(http.StatusPartialContent)
	} else {
		w.WriteHeader(http.StatusOK)
	}
	if r.Method == http.MethodHead {
		return
	}

	f.mu.Lock()
	f.stats.Active++
	f.stats.MaxConns = max(f.stats.MaxConns, f.stats.Active)
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.stats.Active--
		f.mu.Unlock()
	}()

	buf := make([]byte, 64<<10)
	if b.Rate > 0 {
		buf = buf[:max(1, min(int64(len(buf)), b.Rate/20))]
	}
	began, sent := time.Now(), int64(0)
	for off := start; off < end; {
		n := min(int64(len(buf)), end-off)
		if b.DropAfter > 0 {
			n = min(n, b.DropAfter-sent)
		}
		if b.StallAfter > 0 {
			n = min(n, b.StallAfter-sent)
		}
		if n <= 0 {
			if b.StallAfter > 0 && sent >= b.StallAfter {
				w.(http.Flusher).Flush()
				<-r.Context().Done()
				return
			}
			// Drop the connection: the client sees the body end early.
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}
		p := buf[:n]
		fill(seed, head, off, p)
		if b.CorruptAt >= off && b.CorruptAt < off+n {
			p[b.CorruptAt-off] ^= 0xFF
		}
		if _, err := w.Write(p); err != nil {
			return
		}
		off += n
		sent += n
		f.mu.Lock()
		f.stats.Bytes += n
		f.mu.Unlock()
		if b.Rate > 0 {
			if ahead := time.Duration(float64(sent)/float64(b.Rate)*float64(time.Second)) - time.Since(began); ahead > 0 {
				select {
				case <-time.After(ahead):
				case <-r.Context().Done():
					return
				}
			}
		}
	}
}

// ifRange reports whether a Range header applies: with If-Range, only while
// the ETag still matches.
func ifRange(r *http.Request, etag string) bool {
	ir := r.Header.Get("If-Range")
	return ir == "" || ir == etag
}

var errRange = errors.New("bad range")

// parseRange reads one "bytes=a-b" or "bytes=a-" range, answering [start, end).
func parseRange(s string, size int64) (int64, int64, error) {
	spec, ok := strings.CutPrefix(s, "bytes=")
	if !ok || strings.Contains(spec, ",") {
		return 0, 0, errRange
	}
	a, z, ok := strings.Cut(spec, "-")
	if !ok {
		return 0, 0, errRange
	}
	start, err := strconv.ParseInt(a, 10, 64)
	if err != nil || start < 0 || start >= size {
		return 0, 0, errRange
	}
	end := size
	if z != "" {
		last, err := strconv.ParseInt(z, 10, 64)
		if err != nil || last < start {
			return 0, 0, errRange
		}
		end = min(last+1, size)
	}
	return start, end, nil
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
