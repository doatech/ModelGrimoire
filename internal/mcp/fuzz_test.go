package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// FuzzServe reads whatever an assistant writes (security.md, "Assistants"):
// it never panics, and each line it answers is one JSON-RPC message.
func FuzzServe(f *testing.F) {
	for _, seed := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`,
		`{"jsonrpc":"2.0","id":"a","method":"tools/call","params":{"name":"search_library","arguments":{"query":"kind:lora","limit":5}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"check_workflow","arguments":{"workflow":"{}","find_online":true}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"propose_downloads","arguments":{"links":["https://civitai.com/models/1"]}}}`,
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":3}}`,
		`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`,
		`{"jsonrpc":"2.0","id":null}`,
		"not json\n\n{",
	} {
		f.Add(seed)
	}
	api := &fakeAPI{answer: func(context.Context, string, string) (any, error) { return map[string]any{}, nil }}
	f.Fuzz(func(t *testing.T, in string) {
		var out bytes.Buffer
		if err := Serve(t.Context(), strings.NewReader(in), &out, api, "1.2.3"); err != nil {
			t.Fatalf("Serve: %v", err)
		}
		sc := bufio.NewScanner(&out)
		sc.Buffer(nil, maxLine+1<<20)
		for sc.Scan() {
			var m map[string]json.RawMessage
			if err := json.Unmarshal(sc.Bytes(), &m); err != nil || string(m["jsonrpc"]) != `"2.0"` {
				t.Fatalf("answered %q (%v)", sc.Text(), err)
			}
		}
	})
}
