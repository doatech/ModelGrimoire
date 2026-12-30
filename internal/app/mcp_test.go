package app

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/instance"
)

// The mcp command reaches the app as a second launch does: by the address
// and token in instance.json, read for each call, so it carries on as the
// app stops and starts. What the app refuses comes back in its words, and an
// app too slow to answer isn't called stopped.
func TestTheMCPCommandAsksTheRunningApp(t *testing.T) {
	dir := t.TempDir()
	api := appAPI{dir: dir, client: httpx.NewLoopback()}
	ctx := t.Context()
	var out map[string]any
	if err := api.Do(ctx, "GET", "/api/models", nil, &out); err != errNotRunning {
		t.Fatalf("with no app: %v", err)
	}

	var asked []string
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		asked = append(asked, r.Method+" "+r.URL.String()+" "+r.Header.Get("X-Grimoire-Token")+" "+r.Header.Get("Content-Type")+" "+string(b))
		switch {
		case r.Header.Get("X-Grimoire-Token") != "secret":
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Path == "/api/models/9":
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"error":{"code":"not_found","message":"That model isn't in the library."}}`)
		case r.URL.Path == "/api/slow":
			<-r.Context().Done()
		case r.URL.Path == "/api/broken":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			io.WriteString(w, `{"total":3}`)
		}
	}))
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv.Listener = l
	srv.Start()
	defer srv.Close()
	lock, err := instance.Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	port := l.Addr().(*net.TCPAddr).Port
	publish := func(token string) {
		if err := lock.Publish(instance.Info{Port: port, Token: token, Started: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}

	publish("secret")
	if err := api.Do(ctx, "POST", "/api/models?q=x", map[string]string{"a": "b"}, &out); err != nil || out["total"] != 3.0 {
		t.Fatalf("answered %v, %v", out, err)
	}
	if want := `POST /api/models?q=x secret application/json {"a":"b"}`; asked[0] != want {
		t.Fatalf("asked %q, want %q", asked[0], want)
	}
	if err := api.Do(ctx, "GET", "/api/models/9", nil, nil); err == nil || err.Error() != "That model isn't in the library." {
		t.Fatalf("a refusal: %v", err)
	}
	if err := api.Do(ctx, "GET", "/api/broken", nil, nil); err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("a fault: %v", err)
	}
	impatient := httpx.NewLoopback()
	impatient.Timeout = 50 * time.Millisecond
	if err := (appAPI{dir: dir, client: impatient}).Do(ctx, "GET", "/api/slow", nil, nil); err != errSlow {
		t.Fatalf("a slow answer: %v", err)
	}
	publish("old") // left by an app since stopped, whose port another has
	if err := api.Do(ctx, "GET", "/api/models", nil, nil); err != errNotRunning {
		t.Fatalf("an old token: %v", err)
	}
	lock.Unpublish()
	if err := api.Do(ctx, "GET", "/api/models", nil, nil); err != errNotRunning {
		t.Fatalf("a stopping app: %v", err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	publish("secret")
	if err := api.Do(cctx, "GET", "/api/models", nil, nil); err != context.Canceled {
		t.Fatalf("cancelled: %v", err)
	}
}
