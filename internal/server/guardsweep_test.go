package server

import (
	"net/http"
	"strings"
	"testing"
)

type sample struct {
	method, path string
	limit        int64
}

// routeSamples turns each route of the table into a request path, its
// wildcards filled in, so the sweeps below reach every route as the page would.
func routeSamples(f *fixture) (out []sample) {
	for _, rt := range f.srv.routes() {
		method, p, _ := strings.Cut(rt.pattern, " ")
		for _, w := range []string{"{id}", "{service}", "{action}", "{all}", "{key}", "{n}", "{kind}"} {
			fill := "1"
			switch w {
			case "{service}":
				fill = "civitai"
			case "{action}":
				fill = "pause"
				if strings.HasPrefix(p, "/api/collections/") {
					fill = "add"
				}
			case "{all}":
				fill = "pause-all"
			case "{kind}":
				fill = "duplicates"
			}
			p = strings.ReplaceAll(p, w, fill)
		}
		limit := rt.maxBody
		if limit == 0 {
			limit = defaultBody
		}
		out = append(out, sample{method, p, limit})
	}
	return out
}

// From outside, every route is refused without the token, and every route
// that changes something refuses a body that isn't JSON: a plain HTML form
// (text/plain, urlencoded, multipart) can't reach it (security.md, "The
// local server", 3 and 7).
func TestEveryRouteKeepsTheGuards(t *testing.T) {
	f := newFixture(t)
	for _, s := range routeSamples(f) {
		if w := f.do(t, req{method: s.method, path: s.path, token: ptr("")}); w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without the token: %d, want 401", s.method, s.path, w.Code)
		}
		// A DELETE carries no body, and a form can't send one; the token
		// and the preflight a browser needs for it keep other pages out.
		if s.method == "GET" || s.method == "DELETE" {
			continue
		}
		for _, ct := range []string{"text/plain", "application/x-www-form-urlencoded", "multipart/form-data; boundary=x"} {
			w := f.do(t, req{method: s.method, path: s.path, body: "{}", contentType: ct})
			if w.Code != http.StatusUnsupportedMediaType {
				t.Errorf("%s %s as %s: %d, want 415", s.method, s.path, ct, w.Code)
			}
		}
		// A body over the route's limit is refused before it is used.
		big := `{"x":"` + strings.Repeat("a", int(s.limit)) + `"}`
		if w := f.do(t, req{method: s.method, path: s.path, body: big}); w.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("%s %s with %d bytes: %d, want 413", s.method, s.path, len(big), w.Code)
		}
		// No body at all is not JSON either.
		if w := f.do(t, req{method: s.method, path: s.path}); w.Code != http.StatusUnsupportedMediaType {
			t.Errorf("%s %s with no body: %d, want 415", s.method, s.path, w.Code)
		}
	}
}
