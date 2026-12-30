package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/doatech/modelgrimoire/internal/previews"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/polite"
	"github.com/doatech/modelgrimoire/internal/queue"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/source/civitai"
	"github.com/doatech/modelgrimoire/internal/source/direct"
	"github.com/doatech/modelgrimoire/internal/testserver"
)

func (f *fixture) download(t *testing.T, name string) (queue.Download, string) {
	t.Helper()
	roots, _ := f.library.Roots(t.Context())
	root := ""
	if len(roots) == 0 {
		r, err := f.library.AddRoot(t.Context(), mkdir(t, t.TempDir()+"/models"))
		if err != nil {
			t.Fatal(err)
		}
		root = r.ID
	} else {
		root = roots[0].ID
	}
	d, err := f.queue.Add(t.Context(), queue.NewDownload{Identity: `{"url":"https://cdn.test/` + name + `"}`, Source: "direct",
		URL: "https://cdn.test/" + name + "?token=secret", Title: name, File: name, Dest: &queue.Folder{Root: root, Path: "loras"}, Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	return d, root
}

func downloadOf(t *testing.T, w interface{ Bytes() []byte }) queue.Download {
	t.Helper()
	var d queue.Download
	if err := json.Unmarshal(w.Bytes(), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestTheDownloadsList(t *testing.T) {
	f := newFixture(t)
	w := f.do(t, req{path: "/api/downloads"})
	if w.Code != http.StatusOK || w.Body.String() == "" {
		t.Fatalf("empty list: %d %s", w.Code, w.Body.String())
	}
	a, _ := f.download(t, "a.safetensors")
	f.download(t, "b.safetensors")
	w = f.do(t, req{path: "/api/downloads?list=queue&state=queued"})
	var l queue.List
	if err := json.Unmarshal(w.Body.Bytes(), &l); err != nil || l.Total != 2 || l.Items[0].ID != a.ID || l.Counts["queued"] != 2 {
		t.Fatalf("list: %+v %v", l, err)
	}
	if l.Items[0].Link != "https://cdn.test/a.safetensors" {
		t.Fatalf("the link shows its query: %q", l.Items[0].Link)
	}
	w = f.do(t, req{path: "/api/downloads/" + strconv.FormatInt(a.ID, 10)})
	var det queue.Detail
	if err := json.Unmarshal(w.Body.Bytes(), &det); err != nil || det.ID != a.ID || det.PartFile == "" {
		t.Fatalf("detail: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"chunks":[],"chunkSize":0,`) {
		t.Fatalf("no chunks yet, so no chunk size: %s", w.Body.String())
	}
	for _, q := range []string{"/api/downloads?list=other", "/api/downloads?state=nope", "/api/downloads?limit=5000"} {
		if w := f.do(t, req{path: q}); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", q, w.Code)
		}
	}
	if w := f.do(t, req{path: "/api/downloads/999"}); w.Code != http.StatusNotFound {
		t.Fatalf("an unknown download: %d", w.Code)
	}
}

func TestDownloadActions(t *testing.T) {
	f := newFixture(t)
	d, root := f.download(t, "m.gguf")
	at := "/api/downloads/" + strconv.FormatInt(d.ID, 10)
	for _, step := range []struct {
		method, path, body string
		code               int
		state              queue.State
	}{
		{"POST", at + "/pause", `{}`, 200, queue.Paused},
		{"POST", at + "/retry", `{}`, 409, ""}, // only a failed one
		{"POST", at + "/resume", `{}`, 200, queue.Queued},
		{"PATCH", at, `{"position": 0}`, 200, queue.Queued},
		{"PATCH", at, `{"dest": {"root": "` + root + `", "path": "checkpoints"}}`, 200, queue.Queued},
		{"POST", at + "/remove", `{}`, 409, ""}, // only a finished one
		{"POST", at + "/cancel", `{"keepPartial": true}`, 200, queue.Cancelled},
		{"POST", at + "/resume", `{}`, 409, ""},
		{"POST", at + "/explode", `{}`, 404, ""},
	} {
		w := f.do(t, req{method: step.method, path: step.path, body: step.body})
		if w.Code != step.code {
			t.Fatalf("%s %s: %d %s", step.method, step.path, w.Code, w.Body.String())
		}
		if step.state != "" {
			if got := downloadOf(t, w.Body); got.State != step.state {
				t.Fatalf("%s %s: state %s, want %s", step.method, step.path, got.State, step.state)
			}
		}
	}
	for _, all := range []string{"pause-all", "resume-all"} {
		if w := f.do(t, req{method: "POST", path: "/api/downloads/" + all, body: `{}`}); w.Code != http.StatusNoContent {
			t.Fatalf("%s: %d", all, w.Code)
		}
	}
}

// A cancel's body says what the person answered about the partial file, and
// one that leaves it out didn't ask: then a partial file with some of the
// file in it stays.
func TestACancelRemovesThePartialFileOnlyAsThePersonAnswered(t *testing.T) {
	for _, tc := range []struct {
		body  string
		stays bool
	}{
		{`{}`, true},
		{`{"keepPartial": true}`, true},
		{`{"keepPartial": false}`, false},
	} {
		t.Run(tc.body, func(t *testing.T) {
			f := newFixture(t)
			d, _ := f.download(t, "moon.safetensors")
			roots, _ := f.library.Roots(t.Context())
			path := filepath.Join(roots[0].Path, "loras", "moon.safetensors")
			// What a stopped transfer of this download leaves: 6 of its 10 bytes.
			sum := sha256.Sum256([]byte(`{"url":"https://cdn.test/moon.safetensors"}`))
			mkdir(t, filepath.Dir(path))
			for p, b := range map[string]string{
				path + ".part":      "partial",
				path + ".part.json": `{"format":2,"identity":"` + hex.EncodeToString(sum[:]) + `","size":10,"spans":[[0,6,true],[6,10,false]]}`,
			} {
				if err := os.WriteFile(p, []byte(b), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			w := f.do(t, req{method: "POST", path: "/api/downloads/" + strconv.FormatInt(d.ID, 10) + "/cancel", body: tc.body})
			if w.Code != http.StatusOK || downloadOf(t, w.Body).State != queue.Cancelled {
				t.Fatalf("cancel: %d %s", w.Code, w.Body.String())
			}
			if _, err := os.Stat(path + ".part"); tc.stays != (err == nil) {
				t.Errorf("the partial file: %v, want it to stay: %v", err, tc.stays)
			}
		})
	}
}

func TestADownloadsFolderIsNeverAPath(t *testing.T) {
	f := newFixture(t)
	d, root := f.download(t, "x.bin")
	at := "/api/downloads/" + strconv.FormatInt(d.ID, 10)
	for _, body := range []string{
		`{"dest": "C:\\Windows"}`,
		`{"dest": {"root": "` + root + `", "path": "../outside"}}`,
		`{"dest": {"root": "` + root + `", "path": "C:/Windows"}}`,
		`{"dest": {"root": "` + root + `", "path": "a\\b"}}`,
		`{"dest": {"root": "` + root + `", "path": "x"}, "position": 1}`,
		`{"dest": {"root": "` + root + `", "path": "x"}, "file": "C:/evil.exe"}`,
	} {
		if w := f.do(t, req{method: "PATCH", path: at, body: body}); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", body, w.Code, w.Body.String())
		}
	}
	if w := f.do(t, req{method: "POST", path: at + "/choose", body: `{"dest": {"root": "r99999999", "path": ""}}`}); w.Code != http.StatusConflict {
		t.Fatalf("an unknown library folder: %d %s", w.Code, w.Body.String())
	}
}

func TestResolveAndQueueADirectLink(t *testing.T) {
	f := newFixture(t)
	ts := testserver.New()
	defer ts.Close()
	file := ts.Add("aurora_xl.safetensors", 4096)
	client := httpx.NewTransfer(httpx.Options{RootCAs: ts.Certs()})
	f.use(source.New(direct.New(client, direct.Options{})), client)
	_, root := f.download(t, "other.bin") // makes a library folder

	w := f.do(t, req{method: "POST", path: "/api/resolve", body: `{"url": "` + ts.URL(file.Name) + `?token=hf_secretsecretsecret", "typed": true}`})
	var res struct {
		ID     string `json:"id"`
		Source string `json:"source"`
		Files  []struct {
			Name   string `json:"name"`
			Size   int64  `json:"size"`
			SHA256 string `json:"sha256"`
			Ranges bool   `json:"ranges"`
		} `json:"files"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &res) != nil || res.ID == "" || res.Source != "direct" ||
		len(res.Files) != 1 || res.Files[0].Name != file.Name || res.Files[0].Size != 4096 || !res.Files[0].Ranges || res.Files[0].SHA256 != file.SHA256() {
		t.Fatalf("resolve: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "secret") {
		t.Fatal("the link's token came back")
	}

	queueIt := `{"items": [{"resolved": "` + res.ID + `", "file": 0, "dest": {"root": "` + root + `", "path": "checkpoints"}, "priority": "next"}]}`
	w = f.do(t, req{method: "POST", path: "/api/downloads", body: queueIt})
	var out struct {
		Results []struct {
			OK       bool            `json:"ok"`
			Download *queue.Download `json:"download"`
			Error    *errorDetail    `json:"error"`
		} `json:"results"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &out) != nil || !out.Results[0].OK || out.Results[0].Download.State != queue.Queued {
		t.Fatalf("queue: %d %s", w.Code, w.Body.String())
	}
	if d := out.Results[0].Download; d.File != file.Name || d.Dest.Path != "checkpoints" || *d.Size != 4096 {
		t.Fatalf("queued %+v", d)
	}
	if !strings.Contains(w.Body.String(), `"state":"queued"`) {
		t.Fatalf("started: %s", w.Body.String())
	}
	// Queued again: refused, as an item's result.
	w = f.do(t, req{method: "POST", path: "/api/downloads", body: queueIt})
	if json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Results[0].Error == nil || out.Results[0].Error.Code != queue.CodeAlreadyQueued {
		t.Fatalf("twice: %s", w.Body.String())
	}
	for body, code := range map[string]string{
		`{"items": [{"resolved": "nope", "file": 0}]}`:                     "expired",
		`{"items": [{"resolved": "` + res.ID + `", "file": 3}]}`:           "invalid",
		`{"items": [{"resolved": "` + res.ID + `", "priority": "soon"}]}`:  "invalid",
		`{"items": [{"resolved": "` + res.ID + `", "kind": "spaceship"}]}`: "invalid",
	} {
		w := f.do(t, req{method: "POST", path: "/api/downloads", body: body})
		if json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Results[0].Error == nil || string(out.Results[0].Error.Code) != code {
			t.Errorf("%s: %s", body, w.Body.String())
		}
	}
	for body, status := range map[string]int{
		`{"items": [{"resolved": "` + res.ID + `", "file": 0, "dest": "C:\\Models"}]}`: http.StatusBadRequest,
		`{"items": []}`:                     http.StatusBadRequest,
		`{"items": [{"path": "C:/x.exe"}]}`: http.StatusBadRequest,
	} {
		if w := f.do(t, req{method: "POST", path: "/api/downloads", body: body}); w.Code != status {
			t.Errorf("%s: %d %s", body, w.Code, w.Body.String())
		}
	}
}

// A file its service refused when its header was read is answered with that
// refusal as the item's error, its page link with it, whoever asks to queue it.
func TestARefusedFileIsAnsweredWithItsRefusal(t *testing.T) {
	f := newFixture(t)
	ts := testserver.New()
	defer ts.Close()
	if err := ts.LoadAnswers("../source/civitai/testdata/answers.json"); err != nil {
		t.Fatal(err)
	}
	ts.Add("moonlit_v4.safetensors", 3<<20)
	opts := httpx.Options{RootCAs: ts.Certs()}
	client := httpx.NewTransfer(opts)
	f.use(source.New(civitai.New(httpx.NewAPI(opts), client, civitai.Options{Base: ts.Service, Local: true})), client)
	_, root := f.download(t, "other.bin")

	w := f.do(t, req{method: "POST", path: "/api/resolve", body: `{"url": "https://civitai.com/model-versions/777"}`})
	var res struct {
		ID    string `json:"id"`
		Files []struct {
			Refused *errorDetail `json:"refused"`
		} `json:"files"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &res) != nil || len(res.Files) != 1 || res.Files[0].Refused == nil {
		t.Fatalf("resolve: %d %s", w.Code, w.Body.String())
	}
	w = f.do(t, req{method: "POST", path: "/api/downloads", body: `{"items": [{"resolved": "` + res.ID + `", "file": 0, "dest": {"root": "` + root + `", "path": "loras"}}]}`})
	var out struct {
		Results []map[string]json.RawMessage `json:"results"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &out) != nil || len(out.Results) != 1 {
		t.Fatalf("queue: %d %s", w.Code, w.Body.String())
	}
	var e map[string]string
	if _, ok := out.Results[0]["ok"]; ok || json.Unmarshal(out.Results[0]["error"], &e) != nil || len(e) != 3 ||
		e["code"] != string(source.CodeEarlyAccess) || e["message"] != res.Files[0].Refused.Message ||
		e["link"] != res.Files[0].Refused.Link || !strings.Contains(e["link"], "/models/5000") {
		t.Fatalf("the item's error: %s", w.Body.String())
	}
	if l, err := f.queue.ListQueue(t.Context(), false, "", 0, 10); err != nil || l.Total != 1 {
		t.Fatalf("queued %+v %v, want only the other", l, err)
	}
}

func TestLinksAreFoundInText(t *testing.T) {
	f := newFixture(t)
	w := f.do(t, req{method: "POST", path: "/api/links", body: `{"text": "a: https://civitai.com/models/4384?modelVersionId=128713\nb: civitai.red/model-versions/128713\n\nmodelgrimoire://add?url=https%3A%2F%2Fexample.com%2Fz.gguf\nhttps://civitai.com/models/abc"}`})
	var got struct {
		Items []source.Found `json:"items"`
		More  bool           `json:"more"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	want := []source.Found{
		{Link: "https://civitai.com/models/4384?modelVersionId=128713", Line: 1, Service: "civitai", Key: got.Items[0].Key},
		{Link: "https://example.com/z.gguf", Line: 4, Service: "direct", Key: got.Items[1].Key},
		{Link: "https://civitai.com/models/abc", Line: 5, Key: "https://civitai.com/models/abc"},
	}
	if !slices.Equal(got.Items, want) || got.More {
		t.Fatalf("found %+v, want %+v", got.Items, want)
	}
	if w := f.do(t, req{method: "POST", path: "/api/links", body: `{"text": ""}`}); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"items":[]`) {
		t.Fatalf("nothing: %d %s", w.Code, w.Body.String())
	}
}

func TestResolveRefusesWhatIsntAFile(t *testing.T) {
	f := newFixture(t)
	ts := testserver.New()
	defer ts.Close()
	gone := ts.Add("gone.bin", 10)
	gone.Fail(2, testserver.Fault{Status: 404})
	client := httpx.NewTransfer(httpx.Options{RootCAs: ts.Certs()})
	f.use(source.New(direct.New(client, direct.Options{})), client)
	for body, want := range map[string]int{
		`{"url": "ftp://example.com/x"}`:                      http.StatusBadRequest,
		`{"url": "` + ts.URL(gone.Name) + `", "typed": true}`: http.StatusConflict,
		`{"url": "https://user:pw@example.com/x"}`:            http.StatusBadRequest,
	} {
		if w := f.do(t, req{method: "POST", path: "/api/resolve", body: body}); w.Code != want {
			t.Errorf("%s: %d %s", body, w.Code, w.Body.String())
		}
	}
}

// A link the page doesn't say the person typed in Add (a workflow's, a
// download's own) is looked up as not typed: one into the person's own
// network is refused, and nothing is asked of it.
func TestAResolveNotTypedReachesNoLocalAddress(t *testing.T) {
	f := newFixture(t)
	ts := testserver.New()
	defer ts.Close()
	file := ts.Add("aurora_xl.safetensors", 4096)
	client := httpx.NewTransfer(httpx.Options{RootCAs: ts.Certs()})
	f.use(source.New(direct.New(client, direct.Options{})), client)
	for _, body := range []string{`{"url": "` + ts.URL(file.Name) + `"}`, `{"url": "` + ts.Plain + "/" + file.Name + `", "typed": false}`} {
		w := f.do(t, req{method: "POST", path: "/api/resolve", body: body})
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"denied"`) || !strings.Contains(w.Body.String(), "Paste it in the add box") {
			t.Errorf("%s: %d %s", body, w.Code, w.Body.String())
		}
	}
	if n := file.Stats().Requests; n != 0 {
		t.Fatalf("the server was sent %d requests", n)
	}
	if w := f.do(t, req{method: "POST", path: "/api/resolve", body: `{"url": "` + ts.URL(file.Name) + `", "typed": true}`}); w.Code != http.StatusOK {
		t.Fatalf("typed: %d %s", w.Code, w.Body.String())
	}
}

func TestTheLayoutsFolders(t *testing.T) {
	f := newFixture(t)
	w := f.do(t, req{path: "/api/layout"})
	var got struct {
		Profile string `json:"profile"`
		Kinds   []struct{ Kind, Label, Folder string }
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Profile != "comfyui" || got.Kinds[0].Folder != "checkpoints" {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestTheHostsLimits(t *testing.T) {
	f := newFixture(t)
	w := f.do(t, req{path: "/api/hosts"})
	var got struct{ Items []polite.Host }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got.Items) != 3 ||
		got.Items[0] != (polite.Host{Host: "civitai", Limit: 2}) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestACachedPictureIsServed(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	f.srv.opts.Previews = previews.New(dir, nil, previews.Options{})
	png := append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), make([]byte, 64)...)
	key := previews.Key("https://image.civitai.com/x/lake.jpeg")
	if err := os.WriteFile(filepath.Join(dir, key+".png"), png, 0o644); err != nil {
		t.Fatal(err)
	}
	w := f.do(t, req{path: "/api/previews/" + key})
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("X-Content-Type-Options") != "nosniff" ||
		!bytes.Equal(w.Body.Bytes(), png) {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	none := ""
	if w := f.do(t, req{path: "/api/previews/" + key, token: &none}); w.Code != http.StatusUnauthorized {
		t.Fatalf("without the token: %d", w.Code)
	}
	for path, code := range map[string]int{
		"/api/previews/" + strings.Repeat("0", 64): http.StatusNotFound,
		"/api/previews/..%2Fsettings.json":         http.StatusBadRequest,
		"/api/previews/" + strings.ToUpper(key):    http.StatusBadRequest,
	} {
		if w := f.do(t, req{path: path}); w.Code != code {
			t.Errorf("%s: %d, want %d", path, w.Code, code)
		}
	}
}

// browsing is a service the add box's Search asks: it answers what it was
// asked for, or its error.
type browsing struct {
	source.Service
	name  string
	asked []string
	err   error
}

func (b *browsing) Name() string { return b.name }

func (b *browsing) Browse(_ context.Context, text string) ([]source.Hit, error) {
	b.asked = append(b.asked, text)
	return []source.Hit{{URL: "https://civitai.com/models/1", Title: text}}, b.err
}

// Search asks the service named for the words, trimmed; words that aren't
// any, too many, or a service Search doesn't ask are refused before any is
// asked, and a service that fails says so.
func TestSearchAsksTheServiceNamed(t *testing.T) {
	civ := &browsing{name: source.Civitai}
	f := newFixture(t, civ)
	w := f.do(t, req{method: "POST", path: "/api/search", body: `{"service": "civitai", "text": "  moonlit  "}`})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"title":"moonlit"`) || !slices.Equal(civ.asked, []string{"moonlit"}) {
		t.Fatalf("%d %s, asked %q", w.Code, w.Body.String(), civ.asked)
	}
	for body, want := range map[string]int{
		`{"service": "civitai", "text": "   "}`:                              http.StatusBadRequest,
		`{"service": "civitai", "text": "` + strings.Repeat("a", 201) + `"}`: http.StatusBadRequest,
		`{"service": "modelscope", "text": "moonlit"}`:                       http.StatusBadRequest,
		`{"service": "huggingface", "text": "moonlit"}`:                      http.StatusConflict, // none here
	} {
		if w := f.do(t, req{method: "POST", path: "/api/search", body: body}); w.Code != want {
			t.Errorf("%.60s: %d %s", body, w.Code, w.Body.String())
		}
	}
	if len(civ.asked) != 1 {
		t.Fatalf("asked %q", civ.asked)
	}
	civ.err = apperr.New(apperr.ServiceError, "Civitai is down.")
	if w := f.do(t, req{method: "POST", path: "/api/search", body: `{"service": "civitai", "text": "moonlit"}`}); w.Code != http.StatusBadGateway && w.Code < 500 {
		t.Fatalf("a service that fails: %d %s", w.Code, w.Body.String())
	}
}
