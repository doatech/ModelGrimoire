package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/doatech/modelgrimoire/internal/library"
)

// memState is app_state in memory.
type memState struct {
	mu sync.Mutex
	m  map[string][]byte
}

func (s *memState) Load(_ context.Context, key string, v any) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.m[key]
	return ok && json.Unmarshal(b, v) == nil
}

func (s *memState) Save(_ context.Context, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.m[key] = b
	s.mu.Unlock()
	return nil
}

func uiStateOf(t *testing.T, f *fixture) UIState {
	t.Helper()
	w := f.do(t, req{path: "/api/ui-state"})
	var u UIState
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &u) != nil {
		t.Fatalf("GET /api/ui-state: %d %s", w.Code, w.Body.String())
	}
	return u
}

// list is n JSON strings, each made by item(i).
func list(n int, item func(i int) string) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = strconv.Quote(item(i))
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func TestUIStateIsKept(t *testing.T) {
	f := newFixture(t)
	if got := uiStateOf(t, f); !reflect.DeepEqual(got, defaultUIState()) {
		t.Fatalf("a fresh install: %+v", got)
	}
	if w := f.do(t, req{path: "/api/ui-state"}); w.Body.String() != `{"route":"","recent":[],"pinned":[],"folded":[],"display":{},"used":{}}`+"\n" {
		t.Fatalf("the defaults read %s", w.Body.String())
	}
	body := `{"route": "#/library/kind/lora", "recent": ["model:12", "folder:1/loras"]}`
	if w := f.do(t, req{method: "PUT", path: "/api/ui-state", body: body}); w.Code != http.StatusOK {
		t.Fatalf("PUT: %d %s", w.Code, w.Body.String())
	}
	// What the body leaves out is its default.
	want := UIState{Route: "#/library/kind/lora", Recent: []string{"model:12", "folder:1/loras"},
		Pinned: []string{}, Folded: []string{}, Display: map[string]Display{}, Used: map[string]int{}}
	if got := uiStateOf(t, f); !reflect.DeepEqual(got, want) {
		t.Fatalf("read back %+v, want %+v", got, want)
	}
	body = `{"route": "#/downloads/history", "recent": [], "pinned": ["view:3", "kind:lora"], "folded": ["library.folders", "tend.auto"],
		"display": {"all": {"layout": "pictures", "group": "kind", "order": "used", "height": "compact", "show": ["version", "size"], "version": 1},
			"view:3": {"layout": "list", "group": "none", "order": "name", "height": "comfortable", "show": []}},
		"used": {"add.link": 3, "tidy.open": 1}}`
	if w := f.do(t, req{method: "PUT", path: "/api/ui-state", body: body}); w.Code != http.StatusOK {
		t.Fatalf("PUT: %d %s", w.Code, w.Body.String())
	}
	want = UIState{Route: "#/downloads/history", Recent: []string{}, Pinned: []string{"view:3", "kind:lora"}, Folded: []string{"library.folders", "tend.auto"},
		Display: map[string]Display{
			"all":    {Layout: "pictures", Group: "kind", Order: "used", Height: "compact", Show: []string{"version", "size"}, Version: 1},
			"view:3": {Layout: "list", Group: "none", Order: "name", Height: "comfortable", Show: []string{}},
		}, Used: map[string]int{"add.link": 3, "tidy.open": 1}}
	if got := uiStateOf(t, f); !reflect.DeepEqual(got, want) {
		t.Fatalf("read back %+v, want %+v", got, want)
	}

	long := strings.Repeat("é", maxName+1) // characters, not bytes, are counted
	display := func(d string) string { return `{"display": {"all": ` + d + `}}` }
	ok := `"layout": "list", "group": "added", "order": "newest", "height": "comfortable"`
	for body, field := range map[string]string{
		`{"route": "` + long + `"}`:                           "route",
		`{"recent": [""]}`:                                    "recent",
		`{"recent": ["` + long + `"]}`:                        "recent",
		`{"recent": ` + list(maxRecent+1, strconv.Itoa) + `}`: "recent",
		`{"pinned": [""]}`:                                    "pinned",
		`{"pinned": ` + list(maxPinned+1, strconv.Itoa) + `}`: "pinned",
		`{"folded": ["Library"]}`:                             "folded",
		`{"folded": ["1abc"]}`:                                "folded",
		`{"folded": ` + list(maxFolded+1, func(i int) string { return "g" + strconv.Itoa(i) }) + `}`:                  "folded",
		`{"display": {"": {` + ok + `, "show": []}}}`:                                                                 "display",
		`{"display": {"` + long + `": {` + ok + `, "show": []}}}`:                                                     "display",
		display(`{"layout": "grid", "group": "added", "order": "newest", "height": "comfortable"}`):                   "display",
		display(`{"layout": "list", "group": "date", "order": "newest", "height": "comfortable"}`):                    "display",
		display(`{"layout": "list", "group": "added", "order": "random", "height": "comfortable"}`):                   "display",
		display(`{"layout": "list", "group": "added", "order": "newest", "height": "tall"}`):                          "display",
		display(`{"layout": "list", "group": "added", "order": "newest"}`):                                            "display",
		display(`{` + ok + `, "show": ["Size"]}`):                                                                     "display",
		display(`{` + ok + `, "show": ["size", "size"]}`):                                                             "display",
		display(`{` + ok + `, "show": [], "version": -1}`):                                                            "display",
		display(`{` + ok + `, "show": [], "version": 1001}`):                                                          "display",
		display(`{` + ok + `, "show": ` + list(maxShow+1, func(i int) string { return "p" + strconv.Itoa(i) }) + `}`): "display",
		`{"used": {"Add link": 1}}`:                                                                                   "used",
		`{"used": {"add.link": 0}}`:                                                                                   "used",
		`{"used": {"add.link": 1000001}}`:                                                                             "used",
	} {
		w := f.do(t, req{method: "PUT", path: "/api/ui-state", body: body})
		if code, got := errorCode(t, w); w.Code != http.StatusBadRequest || code != "invalid" || got != field {
			t.Errorf("%.120s: %d %s %s", body, w.Code, code, got)
		}
	}
	many := map[string]Display{}
	for i := range maxDisplays + 1 {
		many["view:"+strconv.Itoa(i)] = Display{Layout: "list", Group: "none", Order: "name", Height: "compact"}
	}
	b, _ := json.Marshal(map[string]any{"display": many})
	if w := f.do(t, req{method: "PUT", path: "/api/ui-state", body: string(b)}); w.Code != http.StatusBadRequest {
		t.Errorf("display for %d views: %d", len(many), w.Code)
	}
	used := map[string]int{}
	for i := range maxUsed + 1 {
		used["a"+strconv.Itoa(i)] = 1
	}
	b, _ = json.Marshal(map[string]any{"used": used})
	if w := f.do(t, req{method: "PUT", path: "/api/ui-state", body: string(b)}); w.Code != http.StatusBadRequest {
		t.Errorf("%d actions counted: %d", len(used), w.Code)
	}
	// The old UI's fields are gone.
	for _, body := range []string{`{"theme": "dark"}`, `{"inspector": 320}`, `{"columns": []}`, `{"view": 4}`, `{"display": "cards"}`} {
		if w := f.do(t, req{method: "PUT", path: "/api/ui-state", body: body}); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, w.Code)
		}
	}
	if got := uiStateOf(t, f); !reflect.DeepEqual(got, want) {
		t.Errorf("a refused PUT changed it: %+v", got)
	}

	// A value no build would save gives the defaults rather than an error.
	f.state.m[uiStateKey] = []byte(`{"recent": [""]}`)
	if got := uiStateOf(t, f); !reflect.DeepEqual(got, defaultUIState()) {
		t.Errorf("an unusable saved state: %+v", got)
	}
}

// A state the old UI saved, under its own key, isn't read: the page starts
// from the defaults.
func TestUIStateOfAnOlderBuildIsntRead(t *testing.T) {
	f := newFixture(t)
	f.state.m["ui"] = []byte(`{"inspector": 344, "inspectorOpen": true, "view": 4, "recent": ["view.new"], "columns": [], "display": "table", "theme": "dark"}`)
	if got := uiStateOf(t, f); !reflect.DeepEqual(got, defaultUIState()) {
		t.Fatalf("got %+v, want the defaults", got)
	}
}

func TestViewRoutes(t *testing.T) {
	f := newFixture(t)
	views := func() []library.View {
		t.Helper()
		w := f.do(t, req{path: "/api/views"})
		var list library.ViewList
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &list) != nil || list.Items == nil {
			t.Fatalf("GET /api/views: %d %s", w.Code, w.Body.String())
		}
		return list.Items
	}
	if got := views(); len(got) != 0 {
		t.Fatalf("a fresh install has views: %+v", got)
	}
	w := f.do(t, req{method: "POST", path: "/api/views", body: `{"name": "LoRAs", "query": "kind:lora"}`})
	var v library.View
	if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &v) != nil || v.Name != "LoRAs" ||
		w.Body.String() != fmt.Sprintf(`{"id":%d,"name":"LoRAs","query":"kind:lora","count":0}`+"\n", v.ID) {
		t.Fatalf("POST: %d %s", w.Code, w.Body.String())
	}
	if got := views(); len(got) != 1 || got[0].ID != v.ID {
		t.Fatalf("views: %+v", got)
	}
	for _, body := range []string{`{"name": ""}`, `{"name": "Tab", "open": true}`, `{"name": "Saved", "saved": true}`} {
		if w := f.do(t, req{method: "POST", path: "/api/views", body: body}); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, w.Code)
		}
	}
	// There are no tabs to open or close.
	for _, path := range []string{fmt.Sprintf("/api/views/%d/open", v.ID), fmt.Sprintf("/api/views/%d/close", v.ID)} {
		if w := f.do(t, req{method: "POST", path: path, body: `{}`}); w.Code != http.StatusNotFound && w.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
}

func TestUIStateOfAnotherShapeGivesTheDefaults(t *testing.T) {
	f := newFixture(t)
	// memState decodes straight into the value it is given, so a value of the
	// wrong shape is read half way, as encoding/json does, before it fails.
	f.state.m[uiStateKey] = []byte(`{"route": "#/activity", "display": "cards"}`)
	if got := uiStateOf(t, f); !reflect.DeepEqual(got, defaultUIState()) {
		t.Fatalf("got %+v, want the defaults", got)
	}
}
