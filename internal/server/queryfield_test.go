package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/query"
)

// A search that can't be read is answered in one place, the wrapper, which
// names the field that route's request carries it in: q in a GET's query
// string, query in a JSON body (docs/api.md, "Errors").
func TestASearchThatCantBeReadNamesTheFieldItCameIn(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	root, err := f.library.AddRoot(t.Context(), mkdir(t, filepath.Join(dir, "models")))
	if err != nil {
		t.Fatal(err)
	}
	lora(t, filepath.Join(dir, "models", "loras", "moon.safetensors"))
	f.scanned(t)
	w := f.do(t, req{method: "POST", path: "/api/views", body: `{"name": "LoRAs", "query": "path:loras"}`})
	view := "/api/views/" + strconv.FormatInt(decodeInto[library.View](t, w.Body.Bytes()).ID, 10)
	w = f.do(t, req{method: "POST", path: "/api/collections", body: `{"name": "Night"}`})
	coll := "/api/collections/" + strconv.FormatInt(decodeInto[library.Collection](t, w.Body.Bytes()).ID, 10)

	const bad = "moon colour:red"
	answer := func(field string) string {
		return `{"error":{"code":"invalid","message":"“colour:” isn't a filter. The filters are kind, base, path, root, state, source, format, prec, size, dim, used, added, unused, collection, is, has, hash, sort.","field":"` + field + `","at":{"start":5,"length":7}}}` + "\n"
	}
	dest := `"dest": {"root": "` + root.ID + `", "path": "x"}`
	for _, tc := range []struct{ method, path, more, field string }{
		{"GET", "/api/models?q=" + url.QueryEscape(bad), "", "q"},
		{"POST", "/api/views", `, "name": "Bad"`, "query"},
		{"PATCH", view, "", "query"},
		{"POST", coll + "/add", "", "query"},
		{"POST", coll + "/remove", "", "query"},
		{"POST", "/api/models/move", ", " + dest, "query"},
		{"POST", "/api/models/move/preview", ", " + dest, "query"},
		{"POST", "/api/models/delete/preview", "", "query"},
		{"POST", "/api/models/delete", `, "confirm": "x"`, "query"},
		{"POST", "/api/models/mark", `, "mark": "keep"`, "query"},
		{"POST", "/api/models/adult", `, "adult": true`, "query"},
		{"POST", "/api/models/places", "", "query"},
		{"POST", "/api/models/kind-folder", `, "root": "` + root.ID + `"`, "query"},
		{"POST", "/api/models/update-check", "", "query"},
		{"POST", "/api/models/identify", "", "query"},
	} {
		body := ""
		if tc.method != "GET" {
			body = `{"query": "` + bad + `"` + tc.more + `}`
		}
		w := f.do(t, req{method: tc.method, path: tc.path, body: body})
		if w.Code != http.StatusBadRequest || w.Body.String() != answer(tc.field) {
			t.Errorf("%s %s: %d %s", tc.method, tc.path, w.Code, w.Body.String())
		}
	}
}

// A handler only returns the error: the wrapper answers it, wrapped or not.
func TestTheWrapperAnswersASearchAHandlerOnlyReturns(t *testing.T) {
	f := newFixture(t)
	qe := &query.Error{Message: "“colour:” isn't a filter.", Start: 5, Length: 7}
	for _, tc := range []struct {
		method, field string
		err           error
	}{
		{"GET", "q", qe},
		{"HEAD", "q", qe},
		{"POST", "query", qe},
		{"PATCH", "query", qe},
		{"PUT", "query", qe},
		{"DELETE", "query", qe},
		{"POST", "query", fmt.Errorf("checking: %w", qe)},
	} {
		h := f.srv.api(route{pattern: tc.method + " /api/search", handler: func(http.ResponseWriter, *http.Request) error { return tc.err }})
		r := httptest.NewRequest(tc.method, "/api/search", nil)
		r.Header.Set("X-Grimoire-Token", testToken)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		want := `{"error":{"code":"invalid","message":"“colour:” isn't a filter.","field":"` + tc.field + `","at":{"start":5,"length":7}}}` + "\n"
		if w.Code != http.StatusBadRequest || w.Body.String() != want {
			t.Errorf("%s: %d %s", tc.method, w.Code, w.Body.String())
		}
		if ct := w.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
			t.Errorf("%s: sent as %q", tc.method, ct)
		}
	}
}
