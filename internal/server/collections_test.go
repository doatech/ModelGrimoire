package server

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/doatech/modelgrimoire/internal/library"
)

// scannedLibrary is a library of three models: two LoRAs and a VAE.
func (f *fixture) scannedLibrary(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if _, err := f.library.AddRoot(t.Context(), mkdir(t, filepath.Join(dir, "models"))); err != nil {
		t.Fatal(err)
	}
	lora(t, filepath.Join(dir, "models", "loras", "moon.safetensors"))
	lora(t, filepath.Join(dir, "models", "loras", "lake.safetensors"))
	lora(t, filepath.Join(dir, "models", "vae", "ae.safetensors"))
	f.scanned(t)
}

func decodeInto[T any](t *testing.T, body []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("%s: %v", body, err)
	}
	return v
}

func TestViewsAreChangedAndRemoved(t *testing.T) {
	f := newFixture(t)
	f.scannedLibrary(t)
	w := f.do(t, req{method: "POST", path: "/api/views", body: `{"name": "LoRAs", "query": "path:loras"}`})
	v := decodeInto[library.View](t, w.Body.Bytes())
	if w.Code != http.StatusCreated || v.Count == nil || *v.Count != 2 {
		t.Fatalf("POST: %d %s", w.Code, w.Body.String())
	}
	at := "/api/views/" + strconv.FormatInt(v.ID, 10)
	w = f.do(t, req{method: "PATCH", path: at, body: `{"name": "All", "query": ""}`})
	if v = decodeInto[library.View](t, w.Body.Bytes()); w.Code != http.StatusOK || v.Name != "All" || *v.Count != 3 {
		t.Fatalf("PATCH: %d %s", w.Code, w.Body.String())
	}
	if w := f.do(t, req{path: "/api/views"}); !strings.Contains(w.Body.String(), `"count":3`) {
		t.Fatalf("GET: %s", w.Body.String())
	}
	// A query that can't be read is refused where it goes wrong, and kept out.
	w = f.do(t, req{method: "PATCH", path: at, body: `{"query": "path:loras \"open"}`})
	if code, field := errorCode(t, w); w.Code != http.StatusBadRequest || code != "invalid" || field != "query" ||
		!strings.Contains(w.Body.String(), `"at":{"start":11,"length":5}`) {
		t.Fatalf("a bad query: %d %s", w.Code, w.Body.String())
	}
	w = f.do(t, req{method: "POST", path: "/api/views", body: `{"name": "Bad", "query": "colour:red"}`})
	if _, field := errorCode(t, w); w.Code != http.StatusBadRequest || field != "query" {
		t.Fatalf("a bad new view: %d %s", w.Code, w.Body.String())
	}
	for _, bad := range []struct {
		method, path, body string
		status             int
	}{
		{"PATCH", at, `{"saved": false}`, http.StatusBadRequest},
		{"PATCH", at, `{"name": ""}`, http.StatusBadRequest},
		{"PATCH", at, `{"colour": "red"}`, http.StatusBadRequest},
		{"PATCH", "/api/views/999", `{"name": "x"}`, http.StatusNotFound},
		{"PATCH", "/api/views/x", `{"name": "x"}`, http.StatusNotFound},
		{"DELETE", "/api/views/999", "", http.StatusNotFound},
	} {
		if w := f.do(t, req{method: bad.method, path: bad.path, body: bad.body}); w.Code != bad.status {
			t.Errorf("%s %s %s: %d %s", bad.method, bad.path, bad.body, w.Code, w.Body.String())
		}
	}
	if w := f.do(t, req{method: "DELETE", path: at}); w.Code != http.StatusNoContent {
		t.Fatalf("DELETE: %d", w.Code)
	}
	if w := f.do(t, req{path: "/api/views"}); w.Body.String() != `{"items":[]}`+"\n" {
		t.Fatalf("after DELETE: %s", w.Body.String())
	}
}

func TestCollectionRoutes(t *testing.T) {
	f := newFixture(t)
	f.scannedLibrary(t)
	list := decodeInto[struct{ Items []library.Collection }](t, f.do(t, req{path: "/api/collections"}).Body.Bytes())
	if len(list.Items) != 1 || !list.Items[0].Favourites {
		t.Fatalf("GET: %+v", list)
	}
	fav := "/api/collections/" + strconv.FormatInt(list.Items[0].ID, 10)
	w := f.do(t, req{method: "POST", path: "/api/collections", body: `{"name": "Night"}`})
	c := decodeInto[library.Collection](t, w.Body.Bytes())
	if w.Code != http.StatusCreated || c.Name != "Night" {
		t.Fatalf("POST: %d %s", w.Code, w.Body.String())
	}
	at := "/api/collections/" + strconv.FormatInt(c.ID, 10)
	if w := f.do(t, req{method: "PATCH", path: at, body: `{"name": "Night shots"}`}); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"Night shots"`) {
		t.Fatalf("PATCH: %d %s", w.Code, w.Body.String())
	}
	// By query, then by ids; the counts follow.
	if w := f.do(t, req{method: "POST", path: at + "/add", body: `{"query": "path:loras"}`}); w.Body.String() != `{"changed":2}`+"\n" {
		t.Fatalf("add by query: %d %s", w.Code, w.Body.String())
	}
	models := decodeInto[library.ModelWindow](t, f.do(t, req{path: "/api/models?q=path:vae"}).Body.Bytes())
	body := `{"ids": [` + strconv.FormatInt(models.Items[0].ID, 10) + `]}`
	if w := f.do(t, req{method: "POST", path: fav + "/add", body: body}); w.Body.String() != `{"changed":1}`+"\n" {
		t.Fatalf("add by id: %d %s", w.Code, w.Body.String())
	}
	if w := f.do(t, req{path: "/api/models?q=is:favourite"}); !strings.Contains(w.Body.String(), `"total":1`) || !strings.Contains(w.Body.String(), `"favourite":true`) {
		t.Fatalf("is:favourite: %s", w.Body.String())
	}
	if w := f.do(t, req{method: "POST", path: at + "/remove", body: `{"query": "moon"}`}); w.Body.String() != `{"changed":1}`+"\n" {
		t.Fatalf("remove by query: %d %s", w.Code, w.Body.String())
	}
	if w := f.do(t, req{path: "/api/collections"}); !strings.Contains(w.Body.String(), `"name":"Favourites","favourites":true,"count":1`) ||
		!strings.Contains(w.Body.String(), `"name":"Night shots","favourites":false,"count":1`) {
		t.Fatalf("counts: %s", w.Body.String())
	}
	for _, bad := range []struct {
		method, path, body string
		status             int
		field              string
	}{
		{"POST", "/api/collections", `{"name": "night SHOTS"}`, http.StatusBadRequest, "name"},
		{"POST", "/api/collections", `{"name": ""}`, http.StatusBadRequest, "name"},
		{"PATCH", fav, `{"name": "Best"}`, http.StatusConflict, ""},
		{"DELETE", fav, "", http.StatusConflict, ""},
		{"POST", at + "/add", `{"query": "colour:red"}`, http.StatusBadRequest, "query"},
		{"POST", at + "/add", `{}`, http.StatusBadRequest, "ids"},
		{"POST", at + "/add", `{"ids": [1], "query": "x"}`, http.StatusBadRequest, "ids"},
		{"POST", at + "/add", `{"ids": [1], "except": [2]}`, http.StatusBadRequest, "except"},
		{"POST", at + "/move", `{"ids": [1]}`, http.StatusNotFound, ""},
		{"POST", "/api/collections/999/add", `{"ids": [1]}`, http.StatusNotFound, ""},
	} {
		w := f.do(t, req{method: bad.method, path: bad.path, body: bad.body})
		if w.Code != bad.status {
			t.Errorf("%s %s %s: %d %s", bad.method, bad.path, bad.body, w.Code, w.Body.String())
			continue
		}
		if _, field := errorCode(t, w); field != bad.field {
			t.Errorf("%s %s %s: field %q", bad.method, bad.path, bad.body, field)
		}
	}
	if w := f.do(t, req{method: "DELETE", path: at}); w.Code != http.StatusNoContent {
		t.Fatalf("DELETE: %d", w.Code)
	}
}
