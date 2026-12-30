package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/source/direct"
	"github.com/doatech/modelgrimoire/internal/source/huggingface"
	"github.com/doatech/modelgrimoire/internal/tend"
	"github.com/doatech/modelgrimoire/internal/testserver"
)

// Tend's lists are counted and paged, a plan is made from picks, and applied
// with its confirm value only: one that changed, or was never made, is 409.
func TestTendListsPlansAndApplies(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir()) // the trash, on Linux
	f := newFixture(t)
	dir := t.TempDir()
	if _, err := f.library.AddRoot(t.Context(), mkdir(t, filepath.Join(dir, "models"))); err != nil {
		t.Fatal(err)
	}
	part := filepath.Join(dir, "models", "loras", "a.safetensors.part")
	mkdir(t, filepath.Dir(part))
	os.WriteFile(part, []byte("partial"), 0o644)
	f.scanned(t)

	counts := decodeInto[struct{ Kinds []tend.Count }](t, f.do(t, req{path: "/api/tend"}).Body.Bytes())
	if len(counts.Kinds) != 5 || counts.Kinds[4].Kind != "leftovers" || counts.Kinds[4].Count != 1 || counts.Kinds[4].Size != 7 {
		t.Fatalf("counts %+v", counts)
	}
	list := decodeInto[tend.Window](t, f.do(t, req{path: "/api/tend/leftovers?reason=partial&limit=10"}).Body.Bytes())
	if list.Total != 1 || len(list.Items) != 1 || list.Items[0].Name != "a.safetensors.part" {
		t.Fatalf("list %+v", list)
	}
	id := strconv.FormatInt(list.Items[0].ID, 10)
	for path, code := range map[string]int{
		"/api/tend/nothing": http.StatusNotFound, "/api/tend/leftovers?limit=1001": http.StatusBadRequest,
		"/api/tend/leftovers?reason=nothing": http.StatusBadRequest,
	} {
		if w := f.do(t, req{path: path}); w.Code != code {
			t.Fatalf("GET %s: %d %s", path, w.Code, w.Body)
		}
	}
	for body, code := range map[string]int{
		`{"items": []}`: http.StatusBadRequest,
		`{"items": [{"kind": "leftovers", "id": ` + id + `, "fix": "link"}]}`:                http.StatusBadRequest,
		`{"items": [{"kind": "leftovers", "id": ` + id + `, "fix": "delete", "path": "/"}]}`: http.StatusBadRequest,
	} {
		if w := f.do(t, req{method: "POST", path: "/api/tend/plan", body: body}); w.Code != code {
			t.Fatalf("POST /api/tend/plan %s: %d %s", body, w.Code, w.Body)
		}
	}
	w := f.do(t, req{method: "POST", path: "/api/tend/plan", body: `{"items": [{"kind": "leftovers", "id": ` + id + `, "fix": "delete"}]}`})
	plan := decodeInto[tend.Plan](t, w.Body.Bytes())
	if w.Code != http.StatusOK || len(plan.Steps) != 1 || plan.Steps[0].Files[0].Name != "a.safetensors.part" || plan.Text == "" {
		t.Fatalf("plan %d %s", w.Code, w.Body)
	}
	if w := f.do(t, req{method: "POST", path: "/api/tend/apply", body: `{"confirm": "made up"}`}); w.Code != http.StatusConflict {
		t.Fatalf("a plan never made: %d %s", w.Code, w.Body)
	}
	w = f.do(t, req{method: "POST", path: "/api/tend/apply", body: `{"confirm": "` + plan.Confirm + `"}`})
	if w.Code != http.StatusAccepted {
		t.Fatalf("apply: %d %s", w.Code, w.Body)
	}
	if j := f.waitJob(t, w.Body); j.State != jobs.Done {
		t.Fatalf("the plan ended %s %+v", j.State, j.Error)
	}
	if _, err := os.Lstat(part); err == nil {
		t.Fatal("the leftover is still there")
	}
	for body, code := range map[string]int{`{"ids": [` + id + `]}`: http.StatusNotFound, `{"ids": []}`: http.StatusBadRequest, `{"id": 1}`: http.StatusBadRequest} {
		if w := f.do(t, req{method: "POST", path: "/api/tend/leftovers/keep", body: body}); w.Code != code {
			t.Fatalf("keeping %s: %d %s", body, w.Code, w.Body)
		}
	}
	os.WriteFile(part, []byte("partial"), 0o644)
	f.scanned(t)
	list = decodeInto[tend.Window](t, f.do(t, req{path: "/api/tend/leftovers?limit=10"}).Body.Bytes())
	if len(list.Items) != 1 {
		t.Fatalf("the leftover again: %+v", list)
	}
	if w := f.do(t, req{method: "POST", path: "/api/tend/leftovers/keep", body: `{"ids": [999, ` + strconv.FormatInt(list.Items[0].ID, 10) + `]}`}); w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"kept":1}` {
		t.Fatalf("keeping one gone and one there: %d %s", w.Code, w.Body)
	}
}

// Where the space goes and Space's list answer in their shapes.
func TestTendSaysWhereTheSpaceGoes(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	root, err := f.library.AddRoot(t.Context(), mkdir(t, filepath.Join(dir, "models")))
	if err != nil {
		t.Fatal(err)
	}
	lora(t, filepath.Join(dir, "models", "loras", "a.safetensors"))
	f.scanned(t)
	w := f.do(t, req{path: "/api/tend/space/where"})
	where := decodeInto[tend.Where](t, w.Body.Bytes())
	if w.Code != http.StatusOK || where.Total.Count != 1 || len(where.Roots) != 1 || where.Roots[0].Label != root.Label ||
		len(where.Folders) != 1 || where.Folders[0].Folder.Path != "loras" || len(where.Largest) != 1 {
		t.Fatalf("where %d %s", w.Code, w.Body)
	}
	if w := f.do(t, req{path: "/api/tend/space?reason=duplicate"}); w.Code != http.StatusOK || decodeInto[tend.Window](t, w.Body.Bytes()).Total != 0 {
		t.Fatalf("space: %d %s", w.Code, w.Body)
	}
}

// Update checks are a job for a selection (a query is checked whole, in one
// job); a model's update is queued or skipped by its id, and one without an
// update is refused.
func TestUpdateRoutes(t *testing.T) {
	f := newFixture(t)
	f.scannedLibrary(t)
	w := f.do(t, req{method: "POST", path: "/api/models/update-check", body: `{"query": ""}`})
	if w.Code != http.StatusAccepted {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if j := f.waitJob(t, w.Body); j.State != jobs.Done || j.Kind != "update-check" || !j.ByPerson {
		t.Fatalf("the job %+v", j)
	}
	if w := f.do(t, req{method: "POST", path: "/api/models/update-check", body: `{"query": "kind:"}`}); w.Code != http.StatusBadRequest {
		t.Fatalf("a query that can't be read: %d %s", w.Code, w.Body)
	}
	page, err := f.library.Models(t.Context(), "", 0, 1)
	if err != nil || len(page.Items) == 0 {
		t.Fatalf("models %+v %v", page, err)
	}
	id := strconv.FormatInt(page.Items[0].ID, 10)
	for _, action := range []string{"update", "skip-update"} {
		if w := f.do(t, req{method: "POST", path: "/api/models/" + id + "/" + action, body: `{}`}); w.Code != http.StatusConflict {
			t.Fatalf("%s of a model with no update: %d %s", action, w.Code, w.Body)
		}
	}
}

// Identify is a network job for the person over a selection; Restore of a
// model identify never filled in is 409, saying why.
func TestIdentifyRoutes(t *testing.T) {
	f := newFixture(t)
	f.scannedLibrary(t)
	w := f.do(t, req{method: "POST", path: "/api/models/identify", body: `{"query": ""}`})
	if w.Code != http.StatusAccepted {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if j := f.waitJob(t, w.Body); j.State != jobs.Done || j.Kind != "identify" || j.Lane != jobs.Network || !j.ByPerson {
		t.Fatalf("the job %+v", j)
	}
	w = f.do(t, req{method: "POST", path: "/api/models/identify", body: `{"all": true}`})
	if w.Code != http.StatusAccepted {
		t.Fatalf("all: %d %s", w.Code, w.Body)
	}
	if j := f.waitJob(t, w.Body); j.State != jobs.Done || j.Kind != "identify-all" || !j.ByPerson {
		t.Fatalf("the job for all %+v", j)
	}
	if w := f.do(t, req{method: "POST", path: "/api/models/identify", body: `{"query": "kind:"}`}); w.Code != http.StatusBadRequest {
		t.Fatalf("a query that can't be read: %d %s", w.Code, w.Body)
	}
	page, err := f.library.Models(t.Context(), "", 0, 1)
	if err != nil || len(page.Items) == 0 {
		t.Fatalf("models %+v %v", page, err)
	}
	w = f.do(t, req{method: "POST", path: "/api/models/" + strconv.FormatInt(page.Items[0].ID, 10) + "/restore", body: `{}`})
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "no details from before it was identified were kept") {
		t.Fatalf("restoring what wasn't identified: %d %s", w.Code, w.Body)
	}
}

// Identify from a link takes a model's id and the address of a service's
// page: 202 {job}, a network job for the person. A body that names a path, a
// path given as the link (a relative one too, which reads as a repository's
// "org/name"), a link whose host is no service's and what isn't a link are
// 400, and ask no one (security.md, "Outside content"); a model that isn't
// there is 404.
func TestIdentifyFromALinkTakesAnIdAndAServicesLink(t *testing.T) {
	ts := testserver.New()
	t.Cleanup(ts.Close)
	if err := ts.LoadAnswers("../source/huggingface/testdata/answers.json"); err != nil {
		t.Fatal(err)
	}
	ts.Add("moonlit_lake.safetensors", 3<<20)
	opts := httpx.Options{RootCAs: ts.Certs()}
	api, files := httpx.NewAPI(opts), httpx.NewTransfer(opts)
	f := newFixture(t, huggingface.New(api, files, huggingface.Options{Base: ts.Service, Local: true}), direct.New(files, direct.Options{}))
	f.scannedLibrary(t)
	page, err := f.library.Models(t.Context(), "", 0, 1)
	if err != nil || len(page.Items) == 0 {
		t.Fatalf("models %+v %v", page, err)
	}
	const repo = "https://huggingface.co/moonlit/lake-lora"
	model := "/api/models/" + strconv.FormatInt(page.Items[0].ID, 10)
	// Keeping the page by hand (link) reads its body and its link the same way.
	for _, route := range []string{"/identify", "/link"} {
		at := model + route
		for body, field := range map[string]string{
			`{"url": "` + repo + `", "path": "C:\\models\\moon.safetensors"}`: "",
			`{"path": "/models/loras/moon.safetensors"}`:                      "",
			`{"ids": [1], "url": "` + repo + `"}`:                             "",
			`{}`:                                                              "url",
			`{"url": "C:\\models\\moon.safetensors"}`:                         "url",
			`{"url": "loras/moon.safetensors"}`:                               "url",
			`{"url": "file:///C:/models/moon.safetensors"}`:                   "url",
			`{"url": "https://example.com/moon.safetensors"}`:                 "url",
			`{"url": "https://huggingface.co.example.com/moonlit/lake-lora"}`: "url",
			`{"url": "http://127.0.0.1:7788/moonlit/lake-lora"}`:              "url",
		} {
			w := f.do(t, req{method: "POST", path: at, body: body})
			got := decodeInto[struct{ Error struct{ Field string } }](t, w.Body.Bytes())
			if w.Code != http.StatusBadRequest || got.Error.Field != field {
				t.Errorf("%s %s: %d %s", route, body, w.Code, w.Body)
			}
		}
		if w := f.do(t, req{method: "POST", path: "/api/models/99999" + route, body: `{"url": "` + repo + `"}`}); w.Code != http.StatusNotFound {
			t.Fatalf("%s for a model that isn't there: %d %s", route, w.Code, w.Body)
		}
	}
	if list, err := f.jobs.List(t.Context(), 0, 100); err != nil || len(ts.Requests()) != 0 ||
		slices.ContainsFunc(list.Items, func(j jobs.Job) bool { return j.Kind == "identify" }) {
		t.Fatalf("what was refused asked %d times and left jobs %+v %v", len(ts.Requests()), list.Items, err)
	}
	w := f.do(t, req{method: "POST", path: model + "/identify", body: `{"url": "` + repo + `"}`})
	if w.Code != http.StatusAccepted {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if j := f.waitJob(t, w.Body); j.State != jobs.Done || j.Kind != "identify" || j.Lane != jobs.Network || !j.ByPerson {
		t.Fatalf("the job %+v", j)
	}
	if len(ts.Requests()) == 0 {
		t.Fatal("the link wasn't looked up")
	}
	// No file there has its bytes: the page is kept for it by hand, which a
	// list and the inspector say, and Unlink (restore) takes back.
	type linked struct {
		Linked     bool
		LinkedFile string
		Identity   json.RawMessage
		Status     string
	}
	if got := decodeInto[linked](t, f.do(t, req{path: model}).Body.Bytes()); got.Linked || got.Status != "unidentified" {
		t.Fatalf("looked up, it is %+v", got)
	}
	w = f.do(t, req{method: "POST", path: model + "/link", body: `{"url": "` + repo + `"}`})
	if w.Code != http.StatusAccepted {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if j := f.waitJob(t, w.Body); j.State != jobs.Done || j.Kind != "identify" || !j.ByPerson {
		t.Fatalf("the job %+v", j)
	}
	if got := decodeInto[linked](t, f.do(t, req{path: model}).Body.Bytes()); !got.Linked || got.LinkedFile == "" || string(got.Identity) != "null" || got.Status != "" {
		t.Fatalf("linked by hand, it is %+v", got)
	}
	w = f.do(t, req{method: "POST", path: model + "/restore", body: `{}`})
	if got := decodeInto[linked](t, w.Body.Bytes()); w.Code != http.StatusOK || got.Linked || got.Status != "unidentified" {
		t.Fatalf("unlinked: %d %s", w.Code, w.Body)
	}
}

// The rules say when each last ran: none yet.
func TestTendRulesRoute(t *testing.T) {
	f := newFixture(t)
	w := f.do(t, req{path: "/api/tend/rules"})
	got := decodeInto[struct{ Rules []tend.Rule }](t, w.Body.Bytes())
	if w.Code != http.StatusOK || len(got.Rules) != 3 || got.Rules[0].Rule != "updates" || got.Rules[0].Ran != nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}
