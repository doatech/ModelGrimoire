package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeAPI answers as the app would, and keeps what was asked.
type fakeAPI struct {
	mu     sync.Mutex
	asked  []string
	bodies []any
	answer func(ctx context.Context, method, path string) (any, error)
}

func (f *fakeAPI) Do(ctx context.Context, method, path string, body, out any) error {
	f.mu.Lock()
	f.asked = append(f.asked, method+" "+path)
	f.bodies = append(f.bodies, body)
	f.mu.Unlock()
	if f.answer == nil {
		return nil
	}
	v, err := f.answer(ctx, method, path)
	if err != nil || out == nil {
		return err
	}
	b, _ := json.Marshal(v)
	return json.Unmarshal(b, out)
}

// session runs Serve over pipes: send writes a line, next reads the answer.
type session struct {
	t    *testing.T
	in   *io.PipeWriter
	out  *bufio.Scanner
	done chan error
}

func start(t *testing.T, api API) *session {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	s := &session{t: t, in: inW, out: bufio.NewScanner(outR), done: make(chan error, 1)}
	s.out.Buffer(nil, 1<<20)
	go func() {
		s.done <- Serve(t.Context(), inR, outW, api, "1.2.3")
		outW.Close()
	}()
	t.Cleanup(func() { inW.Close() })
	return s
}

func (s *session) send(line string) {
	s.t.Helper()
	if _, err := io.WriteString(s.in, line+"\n"); err != nil {
		s.t.Fatal(err)
	}
}

type answer struct {
	ID     json.RawMessage `json:"id"`
	Result map[string]any  `json:"result"`
	Error  *rpcError       `json:"error"`
}

func (s *session) next() answer {
	s.t.Helper()
	got := make(chan answer, 1)
	go func() {
		var a answer
		if s.out.Scan() {
			if err := json.Unmarshal(s.out.Bytes(), &a); err != nil {
				a.Error = &rpcError{Message: "not JSON: " + s.out.Text()}
			}
		}
		got <- a
	}()
	select {
	case a := <-got:
		return a
	case <-time.After(5 * time.Second):
		s.t.Fatal("no answer")
		return answer{}
	}
}

func (s *session) call(id int, method, params string) answer {
	s.t.Helper()
	s.send(`{"jsonrpc":"2.0","id":` + itoa(id) + `,"method":"` + method + `","params":` + params + `}`)
	a := s.next()
	if string(a.ID) != itoa(id) {
		s.t.Fatalf("answered %s for %d", a.ID, id)
	}
	return a
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

const meta = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}`

// A legacy client opens with initialize and gets the version it asked for,
// or the newest legacy one; a modern one asks server/discover, and one that
// names a version not served is told the ones that are.
func TestBothErasAreServed(t *testing.T) {
	s := start(t, &fakeAPI{})
	a := s.call(1, "initialize", `{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"c","version":"1"}}`)
	if a.Error != nil || a.Result["protocolVersion"] != "2025-06-18" || a.Result["serverInfo"].(map[string]any)["version"] != "1.2.3" {
		t.Fatalf("initialize: %+v", a)
	}
	s.send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if a := s.call(2, "initialize", `{"protocolVersion":"2099-01-01"}`); a.Result["protocolVersion"] != "2025-11-25" {
		t.Fatalf("an unknown version: %+v", a)
	}
	a = s.call(3, "server/discover", `{`+meta+`}`)
	if a.Error != nil || a.Result["resultType"] != "complete" || a.Result["supportedVersions"].([]any)[0] != "2026-07-28" {
		t.Fatalf("discover: %+v", a)
	}
	a = s.call(4, "tools/list", `{"_meta":{"io.modelcontextprotocol/protocolVersion":"1900-01-01"}}`)
	if a.Error == nil || a.Error.Code != codeUnsupported || !strings.Contains(string(mustJSON(a.Error.Data)), `"supported":["2026-07-28"]`) {
		t.Fatalf("an unsupported version: %+v", a)
	}
	if a := s.call(5, "resources/list", `{`+meta+`}`); a.Error == nil || a.Error.Code != codeNoMethod {
		t.Fatalf("an unknown method: %+v", a)
	}
	if a := s.call(6, "ping", `{}`); a.Error != nil || a.Result == nil {
		t.Fatalf("ping: %+v", a)
	}
	s.send(`not json`)
	if a := s.next(); a.Error == nil || a.Error.Code != codeParse || string(a.ID) != "null" {
		t.Fatalf("not JSON: %+v", a)
	}
	s.send(`[{"jsonrpc":"2.0","id":7,"method":"ping"}]`)
	if a := s.next(); a.Error == nil || a.Error.Code != codeInvalid {
		t.Fatalf("a batch: %+v", a)
	}
	a = s.call(8, "tools/list", `{`+meta+`}`)
	var names []string
	for _, t := range a.Result["tools"].([]any) {
		names = append(names, t.(map[string]any)["name"].(string))
	}
	if strings.Join(names, " ") != "search_library get_model check_workflow search_online propose_downloads" {
		t.Fatalf("tools %q", names)
	}
	s.in.Close()
	if err := <-s.done; err != nil {
		t.Fatal(err)
	}
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

func text(t *testing.T, a answer) (string, bool) {
	t.Helper()
	if a.Error != nil {
		t.Fatalf("a protocol error: %+v", a.Error)
	}
	c := a.Result["content"].([]any)[0].(map[string]any)
	return c["text"].(string), a.Result["isError"].(bool)
}

// Each tool asks the app's API for what it reads, and answers only the
// parts an assistant needs.
func TestToolsAskTheApp(t *testing.T) {
	api := &fakeAPI{answer: func(ctx context.Context, method, path string) (any, error) {
		switch {
		case strings.HasPrefix(path, "/api/models?"):
			return map[string]any{"total": 41, "size": 9, "items": []any{map[string]any{"id": 7, "name": "Moon", "preview": true, "lead": "x"}}}, nil
		case path == "/api/models/7":
			return map[string]any{"id": 7, "name": "Moon", "triggers": []string{"moonlit"}, "service": map[string]any{"page": "https://civitai.com/models/1", "modelId": 1}, "identified": nil}, nil
		case path == "/api/workflows/find":
			return map[string]any{"from": "workflow", "fixed": true, "items": []any{map[string]any{"name": "a.safetensors", "state": "missing", "host": "x", "found": map[string]any{"state": "found"}}}}, nil
		}
		return nil, nil
	}}
	s := start(t, api)
	got, isErr := text(t, s.call(1, "tools/call", `{"name":"search_library","arguments":{"query":"kind:lora moon","limit":5}}`))
	if isErr || got != `{"bytes":9,"models":[{"id":7,"name":"Moon"}],"total":41}` {
		t.Fatalf("search_library: %s", got)
	}
	got, _ = text(t, s.call(2, "tools/call", `{"name":"get_model","arguments":{"id":7}}`))
	if got != `{"id":7,"name":"Moon","service":{"page":"https://civitai.com/models/1"},"triggers":["moonlit"]}` {
		t.Fatalf("get_model: %s", got)
	}
	got, _ = text(t, s.call(3, "tools/call", `{"name":"check_workflow","arguments":{"workflow":"{}","find_online":true}}`))
	if got != `{"from":"workflow","models":[{"found":{"state":"found"},"name":"a.safetensors","state":"missing"}]}` {
		t.Fatalf("check_workflow: %s", got)
	}
	want := []string{"GET /api/models?limit=5&q=kind%3Alora+moon", "GET /api/models/7", "POST /api/workflows/find"}
	if strings.Join(api.asked, "\n") != strings.Join(want, "\n") {
		t.Fatalf("asked %q", api.asked)
	}
}

// Proposed links go to the add box as one hand-over, and only https links,
// one each: anything else proposes nothing and says why.
func TestProposedLinksAreHandedOver(t *testing.T) {
	api := &fakeAPI{}
	s := start(t, api)
	for i, args := range []string{
		`{"links":[]}`,
		`{"links":["http://example.com/a.safetensors"]}`,
		`{"links":["https://civitai.com/models/1", "https://a.example/x https://b.example/y"]}`,
		`{"links":["file:///C:/Windows/win.ini"]}`,
		`{"links":"https://civitai.com/models/1"}`,
		`{"urls":["https://civitai.com/models/1"]}`,
	} {
		if got, isErr := text(t, s.call(i+1, "tools/call", `{"name":"propose_downloads","arguments":`+args+`}`)); !isErr {
			t.Fatalf("%s was taken: %s", args, got)
		}
	}
	if len(api.asked) != 0 {
		t.Fatalf("asked %q", api.asked)
	}
	got, isErr := text(t, s.call(9, "tools/call", `{"name":"propose_downloads","arguments":{"links":[" https://civitai.com/models/1 ","https://huggingface.co/a/b"]}}`))
	if isErr || !strings.HasPrefix(got, "2 links wait") {
		t.Fatalf("proposed: %s", got)
	}
	if len(api.asked) != 1 || api.asked[0] != "POST /api/app/open" ||
		string(mustJSON(api.bodies[0])) != `{"link":"https://civitai.com/models/1\nhttps://huggingface.co/a/b"}` {
		t.Fatalf("asked %q %s", api.asked, mustJSON(api.bodies))
	}
	if a := s.call(10, "tools/call", `{"name":"delete_models","arguments":{}}`); a.Error == nil || a.Error.Code != codeParams {
		t.Fatalf("an unknown tool: %+v", a)
	}
}

// What the app says goes back to the assistant as the tool's error, and a
// request the client cancels gets no answer while the next one does.
func TestTheAppsWordsAndACancel(t *testing.T) {
	started := make(chan struct{})
	api := &fakeAPI{answer: func(ctx context.Context, method, path string) (any, error) {
		if path == "/api/search" {
			close(started)
			<-ctx.Done() // only the cancel ends it
			return nil, said("Civitai didn't answer.")
		}
		return nil, said("Model Grimoire isn't running.")
	}}
	s := start(t, api)
	if got, isErr := text(t, s.call(1, "tools/call", `{"name":"get_model","arguments":{"id":3}}`)); !isErr || got != "Model Grimoire isn't running." {
		t.Fatalf("got %q", got)
	}
	s.send(`{"jsonrpc":"2.0","id":"slow","method":"tools/call","params":{"name":"search_online","arguments":{"service":"civitai","text":"moon"}}}`)
	<-started
	s.send(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"slow"}}`)
	if a := s.call(2, "ping", `{}`); a.Error != nil {
		t.Fatalf("ping: %+v", a)
	}
	// Serve waits for the cancelled request before it returns, so every
	// answer it would give is out by the end of the output.
	s.in.Close()
	for s.out.Scan() {
		t.Errorf("after the cancel: %s", s.out.Text())
	}
	if err := <-s.done; err != nil {
		t.Fatal(err)
	}
}

// A message over the limit is refused and the next is still answered, and
// Serve ends when its context does, though its input stays open.
func TestALongMessageAndTheEnd(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	s := &session{t: t, in: inW, out: bufio.NewScanner(outR), done: make(chan error, 1)}
	go func() {
		s.done <- Serve(ctx, inR, outW, &fakeAPI{}, "1.2.3")
		outW.Close()
	}()
	t.Cleanup(func() { inW.Close() })
	go func() {
		io.WriteString(inW, `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":"`+strings.Repeat("a", maxLine)+`"}}`+"\n")
	}()
	if a := s.next(); a.Error == nil || a.Error.Code != codeInvalid || string(a.ID) != "null" {
		t.Fatalf("the long message: %+v", a)
	}
	if a := s.call(2, "ping", `{}`); a.Error != nil {
		t.Fatalf("the next: %+v", a)
	}
	cancel()
	select {
	case err := <-s.done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve went on after its context ended")
	}
}
