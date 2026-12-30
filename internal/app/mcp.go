package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/doatech/modelgrimoire/internal/home"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/instance"
	"github.com/doatech/modelgrimoire/internal/mcp"
	"github.com/doatech/modelgrimoire/internal/version"
)

// MCP serves an assistant's tools on in and out until in ends (docs/spec.md,
// § 12 "Assistants"). Each tool asks the app running on the data folder, found
// as a second launch finds it, so the command holds nothing of its own and
// runs while the app starts, stops and starts again.
func MCP(ctx context.Context, dataDir string, in io.Reader, out io.Writer) error {
	dir, err := home.Dir(dataDir)
	if err != nil {
		return err
	}
	c := httpx.NewLoopback()
	c.Timeout = mcpWait
	return mcp.Serve(ctx, in, out, appAPI{dir: dir, client: c}, version.Version)
}

// mcpWait is the longest one tool waits for the app: finding a workflow's
// models online asks the services for each.
const mcpWait = 3 * time.Minute

// mcpAnswerMax caps an answer read from the app.
const mcpAnswerMax = 32 << 20

// appAPI is the running app's API, reached with the address and token it
// publishes in instance.json, read again for each call.
type appAPI struct {
	dir    string
	client interface {
		Do(*http.Request) (*http.Response, error)
	}
}

var errNotRunning = mcpSaid("Model Grimoire isn't running. Ask the person to open it, then try again.")

// errSlow is an app that is running but took longer than mcpWait.
var errSlow = mcpSaid("Model Grimoire didn't answer within 3 minutes. It is running: try again, asking for less.")

type mcpSaid string

func (s mcpSaid) Error() string { return string(s) }

func (a appAPI) Do(ctx context.Context, method, path string, body, out any) error {
	info, err := instance.Read(a.dir)
	if err != nil {
		return errNotRunning
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, fmt.Sprintf("http://127.0.0.1:%d%s", info.Port, path), rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("X-Grimoire-Token", info.Token)
	resp, err := a.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return errSlow
		}
		return errNotRunning // left from a crash, or stopping
	}
	defer resp.Body.Close()
	r := io.LimitReader(resp.Body, mcpAnswerMax)
	if resp.StatusCode == http.StatusUnauthorized {
		return errNotRunning // an old address: another launch has the port
	}
	if resp.StatusCode >= 400 {
		var e struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.NewDecoder(r).Decode(&e) != nil || e.Error.Message == "" {
			return mcpSaid("Model Grimoire answered " + resp.Status + ".")
		}
		return mcpSaid(e.Error.Message)
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(r).Decode(out); err != nil {
		return mcpSaid("Model Grimoire's answer couldn't be read: " + err.Error())
	}
	return nil
}
