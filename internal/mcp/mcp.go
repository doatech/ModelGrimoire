// Package mcp serves the Model Context Protocol over a stream, as the mcp
// command does on its standard input and output (docs/spec.md, § 12
// "Assistants"): tools that read the library and workflows and propose
// downloads, each a call to the running app's API.
//
// It speaks both eras of the protocol: the modern one, where each request
// names its version in _meta, and the legacy one, opened by initialize. The
// tools are fixed here, so an assistant reaches only what they ask, never the
// rest of the API the token opens.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"slices"
	"sync"
)

// API is the running app's HTTP API: Do sends body (nil for none) to path and
// decodes the answer into out (nil to drop it). Its error is a sentence an
// assistant can act on.
type API interface {
	Do(ctx context.Context, method, path string, body, out any) error
}

// The protocol versions served. A modern request names one of modern in its
// _meta; initialize opens a legacy session on one of legacy, the newest when
// the client asks for one not here.
var (
	modern = []string{"2026-07-28"}
	legacy = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}
)

const metaVersion = "io.modelcontextprotocol/protocolVersion"

// JSON-RPC's error codes, and the protocol's for a version it doesn't serve.
const (
	codeParse       = -32700
	codeInvalid     = -32600
	codeNoMethod    = -32601
	codeParams      = -32602
	codeUnsupported = -32022
)

// maxLine caps one message: a workflow's text is the largest an assistant
// sends, and the app takes 12 MiB for one.
const maxLine = 16 << 20

const instructions = "Model Grimoire keeps the person's AI image models (checkpoints, LoRAs, VAEs and the rest) " +
	"and downloads them from Civitai, Hugging Face and ModelScope. Look in the library before suggesting a " +
	"download. Downloads are only proposed: they wait in the app's add box until the person looks them up " +
	"and downloads them."

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// Serve answers the messages read from in on out, one JSON message a line,
// until in ends or ctx is done. Requests are answered as they finish, each
// in its own goroutine, so a slow lookup doesn't hold up a quick read.
func Serve(ctx context.Context, in io.Reader, out io.Writer, api API, version string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s := &server{api: api, version: version, out: out, running: map[string]context.CancelFunc{}}
	var wg sync.WaitGroup
	defer wg.Wait()
	// Reading blocks, so it has a goroutine of its own and ctx can end Serve
	// while in stays open.
	type line struct {
		b       []byte
		tooLong bool
	}
	lines := make(chan line)
	var readErr error
	go func() {
		defer close(lines)
		r := bufio.NewReaderSize(in, 64<<10)
		for {
			b, tooLong, err := readLine(r)
			if len(b) > 0 || tooLong {
				select {
				case lines <- line{b, tooLong}:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				if err != io.EOF {
					readErr = err
				}
				return
			}
		}
	}()
	for {
		var l line
		select {
		case <-ctx.Done():
			return nil
		case got, ok := <-lines:
			if !ok {
				return readErr
			}
			l = got
		}
		if l.tooLong {
			s.write(response{ID: json.RawMessage("null"), Error: &rpcError{Code: codeInvalid, Message: "That message is over 16 MiB, so it wasn't read."}})
			continue
		}
		var req request
		if err := json.Unmarshal(l.b, &req); err != nil {
			code := codeParse
			if json.Valid(l.b) {
				code = codeInvalid // a batch, or not an object
			}
			s.write(response{ID: json.RawMessage("null"), Error: &rpcError{Code: code, Message: "That isn't a JSON-RPC message."}})
			continue
		}
		if req.Method == "" {
			continue // a response: no request of ours is waiting for one
		}
		if len(req.ID) == 0 || string(req.ID) == "null" {
			s.notified(req)
			continue
		}
		rctx, rcancel := context.WithCancel(ctx)
		key := string(req.ID)
		s.mu.Lock()
		s.running[key] = rcancel
		s.mu.Unlock()
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp := s.answer(rctx, req)
			s.mu.Lock()
			delete(s.running, key)
			s.mu.Unlock()
			// A cancelled request gets no answer, as the protocol asks.
			cancelled := rctx.Err() != nil
			rcancel()
			if !cancelled {
				s.write(resp)
			}
		}()
	}
}

// readLine reads one line without its line ending. One over maxLine is read
// to its end and dropped, tooLong said, so the next is read as it should be.
func readLine(r *bufio.Reader) (b []byte, tooLong bool, err error) {
	for {
		chunk, err := r.ReadSlice('\n')
		if !tooLong {
			if len(b)+len(chunk) > maxLine+2 { // the line ending isn't counted
				tooLong, b = true, nil
			} else {
				b = append(b, chunk...)
			}
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		b = bytes.TrimSuffix(bytes.TrimSuffix(b, []byte("\n")), []byte("\r"))
		return b, tooLong, err
	}
}

type server struct {
	api     API
	version string
	wmu     sync.Mutex
	out     io.Writer
	mu      sync.Mutex
	running map[string]context.CancelFunc
}

func (s *server) write(r response) {
	r.JSONRPC = "2.0"
	b, err := json.Marshal(r)
	if err != nil {
		b, _ = json.Marshal(response{JSONRPC: "2.0", ID: r.ID, Error: &rpcError{Code: -32603, Message: err.Error()}})
	}
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.out.Write(append(b, '\n'))
}

// notified takes a notification: a cancel stops the request it names; the
// rest (initialized among them) need nothing.
func (s *server) notified(req request) {
	if req.Method != "notifications/cancelled" {
		return
	}
	var p struct {
		RequestID json.RawMessage `json:"requestId"`
	}
	if json.Unmarshal(req.Params, &p) != nil {
		return
	}
	s.mu.Lock()
	if cancel, ok := s.running[string(p.RequestID)]; ok {
		cancel()
	}
	s.mu.Unlock()
}

func (s *server) answer(ctx context.Context, req request) response {
	r := response{ID: req.ID}
	var p struct {
		Meta            map[string]json.RawMessage `json:"_meta"`
		ProtocolVersion string                     `json:"protocolVersion"`
		Name            string                     `json:"name"`
		Arguments       json.RawMessage            `json:"arguments"`
	}
	if len(req.Params) > 0 && json.Unmarshal(req.Params, &p) != nil {
		r.Error = &rpcError{Code: codeParams, Message: "Its params aren't an object."}
		return r
	}
	// A modern request names its version; one this server doesn't serve is
	// refused with the ones it does, so the client can ask again.
	if raw, ok := p.Meta[metaVersion]; ok {
		var v string
		json.Unmarshal(raw, &v)
		if !slices.Contains(modern, v) {
			r.Error = &rpcError{Code: codeUnsupported, Message: "Unsupported protocol version",
				Data: map[string]any{"supported": modern, "requested": v}}
			return r
		}
	}
	switch req.Method {
	case "initialize":
		v := p.ProtocolVersion
		if !slices.Contains(legacy, v) {
			v = legacy[0]
		}
		r.Result = map[string]any{
			"protocolVersion": v,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      s.info(),
			"instructions":    instructions,
		}
	case "server/discover":
		r.Result = map[string]any{
			"resultType":        "complete",
			"supportedVersions": modern,
			"capabilities":      map[string]any{"tools": map[string]any{}},
			"_meta":             map[string]any{"io.modelcontextprotocol/serverInfo": s.info()},
			"instructions":      instructions,
		}
	case "ping":
		r.Result = map[string]any{}
	case "tools/list":
		r.Result = map[string]any{"resultType": "complete", "tools": tools}
	case "tools/call":
		t, ok := toolNamed(p.Name)
		if !ok {
			r.Error = &rpcError{Code: codeParams, Message: "There is no tool " + p.Name + "."}
			return r
		}
		r.Result = s.call(ctx, t, p.Arguments)
	default:
		r.Error = &rpcError{Code: codeNoMethod, Message: "Model Grimoire doesn't answer " + req.Method + "."}
	}
	return r
}

func (s *server) info() map[string]string {
	return map[string]string{"name": "modelgrimoire", "title": "Model Grimoire", "version": s.version}
}

// call runs a tool. What goes wrong is the tool's result, marked an error, in
// words the assistant can act on: a bad argument, the app not running, the
// app's own refusal.
func (s *server) call(ctx context.Context, t tool, args json.RawMessage) map[string]any {
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage("{}")
	}
	out, err := t.run(ctx, s.api, args)
	text, ok := out.(string)
	if err == nil && !ok {
		var b []byte
		b, err = json.Marshal(out)
		text = string(b)
	}
	if err != nil {
		text = err.Error()
	}
	return map[string]any{"resultType": "complete", "isError": err != nil,
		"content": []map[string]string{{"type": "text", "text": text}}}
}
