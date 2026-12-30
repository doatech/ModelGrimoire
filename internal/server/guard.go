package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/http"
	"path"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/query"
)

// securityHeaders go on every response (docs/security.md).
var securityHeaders = map[string]string{
	"Content-Security-Policy": "default-src 'none'; script-src 'self'; style-src 'self'; " +
		"img-src 'self' blob:; media-src 'self' blob:; font-src 'self'; connect-src 'self'; " +
		"base-uri 'none'; form-action 'none'; frame-ancestors 'none'",
	"X-Content-Type-Options":       "nosniff",
	"Referrer-Policy":              "no-referrer",
	"Cross-Origin-Opener-Policy":   "same-origin",
	"Cross-Origin-Resource-Policy": "same-origin",
	"Permissions-Policy":           "camera=(), microphone=(), geolocation=(), usb=(), serial=(), hid=()",
}

// guard checks what applies to every request: the Host, the origin and the
// fetch metadata, and gives its body a time to arrive in. The token is
// checked per API route, in api.
func (s *Server) guard(next http.Handler) http.Handler {
	p := strconv.Itoa(s.opts.Port)
	hosts := map[string]bool{"127.0.0.1:" + p: true, "localhost:" + p: true}
	origins := map[string]bool{"http://127.0.0.1:" + p: true, "http://localhost:" + p: true}
	cop := http.NewCrossOriginProtection()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		for k, v := range securityHeaders {
			h.Set(k, v)
		}
		// A body has a time to arrive in, whatever answers the request:
		// net/http waits for a body's end itself when a handler didn't read
		// it, and with no deadline a body that never comes holds the
		// connection open.
		if r.ContentLength != 0 {
			bodyDeadline(w, time.Now().Add(s.bodyWait))
		}
		// DNS rebinding: a page's own domain pointed at 127.0.0.1 sends its
		// own name as the Host.
		if !hosts[r.Host] {
			hangUp(w)
			http.Error(w, "unknown host", http.StatusMisdirectedRequest)
			return
		}
		if o := r.Header.Get("Origin"); o != "" && !origins[o] {
			hangUp(w)
			writeError(w, apperr.New(apperr.CrossOrigin, "Requests from other websites aren't accepted."))
			return
		}
		if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
			hangUp(w)
			writeError(w, apperr.New(apperr.CrossOrigin, "Requests from other websites aren't accepted."))
			return
		}
		// What cop.Handler does, with the connection closed on its refusal.
		if err := cop.Check(r); err != nil {
			hangUp(w)
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// bodyWait is how long a request's body has to arrive, for each MiB its
// route takes: long enough for an export through a tunnel's slow line, and
// an end to a body that stops coming.
const bodyWait = 30 * time.Second

// bodyDeadline sets when the reading of the request's body ends. Reading the
// body's last byte lifts it (net/http's own rule), so an answer may take
// longer than its body.
func bodyDeadline(w http.ResponseWriter, t time.Time) {
	// Only a writer that isn't a connection's (a test's recorder) can't.
	_ = http.NewResponseController(w).SetReadDeadline(t)
}

// hangUp has the answer about to be written close its connection, without a
// wait for the request's body: a request refused before its body is read
// isn't one of the page's, and nothing it promised is waited for.
func hangUp(w http.ResponseWriter) {
	w.Header().Set("Connection", "close")
	// net/http reads for the body's end before it closes too: a deadline
	// already past ends that at once.
	bodyDeadline(w, time.Now())
}

// route is one entry of the route table.
type route struct {
	pattern string
	handler func(http.ResponseWriter, *http.Request) error
	maxBody int64 // 0 means defaultBody
}

const defaultBody = 1 << 20

// api wraps an API handler: the token, no caching, the body limit and a
// larger body's longer time, the event sequence header, errors as JSON and
// panics as internal errors.
func (s *Server) api(rt route) http.Handler {
	want := []byte(s.opts.Token)
	limit := rt.maxBody
	if limit == 0 {
		limit = defaultBody
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		got := []byte(r.Header.Get("X-Grimoire-Token"))
		if len(want) == 0 || subtle.ConstantTimeCompare(got, want) != 1 {
			hangUp(w)
			writeError(w, apperr.New(apperr.Unauthorized, "This request needs the token from Model Grimoire's own window."))
			return
		}
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, limit)
		}
		if r.ContentLength != 0 && limit > defaultBody {
			bodyDeadline(w, time.Now().Add(s.bodyWait*time.Duration(limit/defaultBody)))
		}
		if s.opts.Events != nil {
			w.Header().Set("X-Grimoire-Seq", strconv.FormatUint(s.opts.Events.Seq(), 10))
		}
		defer func() {
			if p := recover(); p != nil {
				if p == http.ErrAbortHandler {
					panic(p)
				}
				s.log.Error("handler panicked", "route", rt.pattern, "panic", p, "stack", string(debug.Stack()))
				writeError(w, apperr.New(apperr.Internal, "Something went wrong inside Model Grimoire. The details are in the log."))
			}
		}()
		if err := rt.handler(w, r); err != nil {
			if qe, ok := errors.AsType[*query.Error](err); ok {
				writeQueryError(w, queryField(r), qe)
				return
			}
			e := apperr.From(err)
			if e.Code == apperr.Internal {
				s.log.Error("request failed", "route", rt.pattern, "err", err)
			}
			if e.Code == apperr.NotJSON {
				hangUp(w) // refused by its type, before its body was read
			}
			writeError(w, e)
		}
	})
}

// queryField names where a request carries its search, for the answer to
// one that can't be read: q in a GET's query string, query in a JSON body
// (docs/api.md, "Errors").
func queryField(r *http.Request) string {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return "q"
	}
	return "query"
}

func (s *Server) notFound(http.ResponseWriter, *http.Request) error {
	return apperr.New(apperr.NotFound, "There is no such API route.")
}

// ui serves the embedded files, each with an ETag of its bytes: a load asks
// whether each file changed and is answered 304, not sent all of them
// again (embedded files carry no time for Last-Modified). The test page
// exists only with -dev.
func (s *Server) ui() http.Handler {
	files := http.FileServerFS(s.opts.UI)
	var tags sync.Map // a file's name → its ETag; embedded files never change
	etag := func(name string) string {
		if t, ok := tags.Load(name); ok {
			return t.(string)
		}
		b, err := fs.ReadFile(s.opts.UI, name)
		if err != nil {
			return "" // a folder, or nothing: the file server answers it
		}
		sum := sha256.Sum256(b)
		t := `"` + hex.EncodeToString(sum[:8]) + `"`
		if !s.opts.Info.Dev { // with -dev they are read from disk, and change
			tags.Store(name, t)
		}
		return t
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		// The tests and the component gallery are for -dev only.
		if !s.opts.Info.Dev && (r.URL.Path == "/test.html" || r.URL.Path == "/gallery.html" || strings.HasPrefix(r.URL.Path, "/js/test/")) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		if t := etag(name); t != "" {
			w.Header().Set("ETag", t) // the file server answers If-None-Match by it
		}
		files.ServeHTTP(w, r)
	})
}
