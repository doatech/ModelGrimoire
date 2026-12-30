package server

import (
	"net/http"
	"path/filepath"
	"testing"
)

// Settings › Advanced shows the data folder or its logs by name; the page
// never sends a path.
func TestAppRevealNamesOnlyItsTwoFolders(t *testing.T) {
	f := newFixture(t)
	data := f.srv.opts.Info.DataFolder
	for _, c := range []struct{ body, want string }{
		{`{"folder": "data"}`, data},
		{`{"folder": "logs"}`, filepath.Join(data, "logs")},
	} {
		if w := f.do(t, req{method: "POST", path: "/api/app/reveal", body: c.body}); w.Code != http.StatusNoContent {
			t.Fatalf("%s: %d %s", c.body, w.Code, w.Body.String())
		}
		if got := f.revealed[len(f.revealed)-1]; got != c.want {
			t.Errorf("%s showed %q, want %q", c.body, got, c.want)
		}
	}
	for _, body := range []string{`{"folder": "C:\\Windows"}`, `{"folder": "../data"}`, `{}`} {
		if w := f.do(t, req{method: "POST", path: "/api/app/reveal", body: body}); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", body, w.Code)
		}
	}
	if len(f.revealed) != 2 {
		t.Errorf("revealed %v", f.revealed)
	}
}
