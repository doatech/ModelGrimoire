package server

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/layout"
	"github.com/doatech/modelgrimoire/internal/polite"
	"github.com/doatech/modelgrimoire/internal/queue"
	"github.com/doatech/modelgrimoire/internal/source"
)

// The download queue (docs/api.md, "Routes and shapes"). Folders are
// named by root id and a path inside it, never a filesystem path.

func (s *Server) getDownloads(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	list := q.Get("list")
	if list != "" && list != "queue" && list != "history" {
		return apperr.Invalidf("list", "The list must be queue or history.")
	}
	offset, err := intParam(r, "offset", 0, 0, math.MaxInt32)
	if err != nil {
		return err
	}
	limit, err := intParam(r, "limit", 200, 1, maxList)
	if err != nil {
		return err
	}
	l, err := s.opts.Queue.ListQueue(r.Context(), list == "history", q.Get("state"), int(offset), int(limit))
	if err != nil {
		return err
	}
	return ok(w, l)
}

func downloadID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, apperr.New(apperr.NotFound, "That download doesn't exist.")
	}
	return id, nil
}

func (s *Server) getDownload(w http.ResponseWriter, r *http.Request) error {
	id, err := downloadID(r)
	if err != nil {
		return err
	}
	d, err := s.opts.Queue.Detail(r.Context(), id)
	if err != nil {
		return err
	}
	return ok(w, d)
}

// patchDownload moves a download in the queue, or to another folder.
func (s *Server) patchDownload(w http.ResponseWriter, r *http.Request) error {
	id, err := downloadID(r)
	if err != nil {
		return err
	}
	var body struct {
		Position *int          `json:"position"`
		Dest     *queue.Folder `json:"dest"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	var d queue.Download
	switch {
	case body.Position != nil && body.Dest == nil:
		d, err = s.opts.Queue.Move(r.Context(), id, *body.Position)
	case body.Dest != nil && body.Position == nil:
		d, err = s.opts.Queue.SetDest(r.Context(), id, *body.Dest)
	default:
		return apperr.Invalidf("position", "Change the position or the folder, not both at once.")
	}
	if err != nil {
		return err
	}
	return ok(w, d)
}

// postDownloadAction runs pause, resume, retry, choose, cancel or remove.
func (s *Server) postDownloadAction(w http.ResponseWriter, r *http.Request) error {
	id, err := downloadID(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	var d queue.Download
	switch action := r.PathValue("action"); action {
	case "cancel":
		// keepPartial is the person's answer about the partial file; a
		// cancel that didn't ask them leaves it out, and then only a partial
		// file with none of the file in it goes.
		var body struct {
			KeepPartial *bool `json:"keepPartial"`
		}
		if err := decode(r, &body); err != nil {
			return err
		}
		partial := queue.UnaskedPartial
		if body.KeepPartial != nil {
			partial = queue.DeletePartial
			if *body.KeepPartial {
				partial = queue.KeepPartial
			}
		}
		d, err = s.opts.Queue.Cancel(ctx, id, partial)
	case "choose":
		var body struct {
			Dest queue.Folder `json:"dest"`
		}
		if err := decode(r, &body); err != nil {
			return err
		}
		d, err = s.opts.Queue.SetDest(ctx, id, body.Dest)
	case "pause", "resume", "retry", "remove":
		var body struct{}
		if err := decode(r, &body); err != nil {
			return err
		}
		do := map[string]func(int64) (queue.Download, error){
			"pause":  func(id int64) (queue.Download, error) { return s.opts.Queue.Pause(ctx, id) },
			"resume": func(id int64) (queue.Download, error) { return s.opts.Queue.Resume(ctx, id) },
			"retry":  func(id int64) (queue.Download, error) { return s.opts.Queue.Retry(ctx, id) },
			"remove": func(id int64) (queue.Download, error) { return s.opts.Queue.Remove(ctx, id) },
		}[action]
		d, err = do(id)
	default:
		return apperr.New(apperr.NotFound, "That action doesn't exist.")
	}
	if err != nil {
		return err
	}
	return ok(w, d)
}

func (s *Server) postDownloadsAll(w http.ResponseWriter, r *http.Request) error {
	var body struct{}
	if err := decode(r, &body); err != nil {
		return err
	}
	var err error
	switch r.PathValue("all") {
	case "pause-all":
		err = s.opts.Queue.PauseAll(r.Context())
	case "resume-all":
		err = s.opts.Queue.ResumeAll(r.Context())
	default:
		return apperr.New(apperr.NotFound, "That action doesn't exist.")
	}
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// postLinks finds the links in pasted or dropped text (docs/spec.md, § 3
// "Inputs"), each with its line, so the Add dialog lists the same links the
// server reads. Nothing is fetched.
func (s *Server) postLinks(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Text string `json:"text"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	found := source.Find(body.Text)
	more := len(found) > maxList
	if more {
		found = found[:maxList]
	}
	if found == nil {
		found = []source.Found{}
	}
	return ok(w, map[string]any{"items": found, "more": more})
}

// postResolve looks a pasted link up: its files, each with what it is and
// the folders it may go to, read from its header unless readHeaders is
// false. The queue keeps the answer for 30 minutes, for postDownloads to
// queue from. Only a link the page says the person typed or pasted in Add
// (typed) may reach their own network (docs/security.md, "The network"):
// one a workflow declares, or a download's own, is looked up as not typed.
func (s *Server) postResolve(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		URL         string `json:"url"`
		ReadHeaders *bool  `json:"readHeaders"`
		Typed       bool   `json:"typed"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), resolveWait)
	defer cancel()
	if body.Typed {
		ctx = source.Typed(ctx)
	}
	res, err := s.opts.Queue.Resolve(ctx, body.URL, body.ReadHeaders == nil || *body.ReadHeaders)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return apperr.Wrap(err, apperr.ServiceTimeout, "The server took too long to answer.")
		}
		return err
	}
	return ok(w, res)
}

// browser is a service the add box's Search asks.
type browser interface {
	Browse(ctx context.Context, text string) ([]source.Hit, error)
}

// postSearch asks a service for models by words, {service, text}, and
// answers {items}: the most downloaded first, each a page the add box looks
// up as any link. Only the words typed leave the app.
func (s *Server) postSearch(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Service string `json:"service"`
		Text    string `json:"text"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	text := strings.TrimSpace(body.Text)
	if text == "" || utf8.RuneCountInString(text) > maxSearch {
		return apperr.Invalidf("text", "Type up to %d characters to search for.", maxSearch)
	}
	if body.Service != source.Civitai && body.Service != source.HuggingFace {
		return apperr.Invalidf("service", "Search asks Civitai or Hugging Face.")
	}
	var b browser
	if s.opts.Sources != nil {
		if svc, err := s.opts.Sources.Named(body.Service); err == nil {
			b, _ = svc.(browser)
		}
	}
	if b == nil {
		return apperr.New(apperr.Conflict, "Models can't be searched for here.")
	}
	ctx, cancel := context.WithTimeout(r.Context(), resolveWait)
	defer cancel()
	hits, err := b.Browse(ctx, text)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return apperr.Wrap(err, apperr.ServiceTimeout, "The server took too long to answer.")
		}
		return err
	}
	return ok(w, map[string]any{"items": hits})
}

// maxSearch is the most characters a search sends.
const maxSearch = 200

// resolveWait is how long resolving a link may take, its headers read.
const resolveWait = 60 * time.Second

// postDownloads queues files of resolved links, each with its folder.
func (s *Server) postDownloads(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Items []struct {
			Resolved string        `json:"resolved"`
			File     int           `json:"file"`
			Dest     *queue.Folder `json:"dest"`
			Priority string        `json:"priority"`
			Start    *bool         `json:"start"` // nil: as the settings say
			Kind     layout.Kind   `json:"kind"`  // "": as it was read
		} `json:"items"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if len(body.Items) == 0 || len(body.Items) > maxList {
		return apperr.Invalidf("items", "Queue between 1 and %d files at a time.", maxList)
	}
	type result struct {
		OK       bool            `json:"ok,omitempty"`
		Download *queue.Download `json:"download,omitempty"`
		Error    *errorDetail    `json:"error,omitempty"`
	}
	results := make([]result, len(body.Items))
	for i, it := range body.Items {
		d, err := s.opts.Queue.AddResolved(r.Context(), it.Resolved, queue.Pick{File: it.File, Dest: it.Dest, Priority: it.Priority, Start: it.Start, Kind: it.Kind})
		if err != nil {
			e := apperr.From(err)
			if e.Code == apperr.Internal {
				s.log.Error("queueing a download failed", "err", err)
			}
			results[i] = result{Error: &errorDetail{Code: e.Code, Message: e.Message, Field: e.Field, Link: e.Link}}
			continue
		}
		results[i] = result{OK: true, Download: &d}
	}
	return ok(w, map[string]any{"results": results})
}

// errorDetail is an error as a list's result carries it.
type errorDetail struct {
	Code    apperr.Code `json:"code"`
	Message string      `json:"message"`
	Field   string      `json:"field,omitempty"`
	Link    string      `json:"link,omitempty"`
}

// getLayout lists the kinds and the folder the layout in settings keeps each
// in, for choosing where a download goes until M3 ranks folders itself.
func (s *Server) getLayout(w http.ResponseWriter, _ *http.Request) error {
	p := layout.Profile(s.opts.Settings.Get().Library.Layout)
	return ok(w, map[string]any{"profile": p, "kinds": layout.Folders(p)})
}

// getHosts says how hard each service is being asked: requests in use
// against its limit, and when a pause it asked for ends.
func (s *Server) getHosts(w http.ResponseWriter, _ *http.Request) error {
	hosts := []polite.Host{}
	if s.opts.Pacer != nil {
		hosts = s.opts.Pacer.Hosts()
	}
	return ok(w, map[string]any{"items": hosts})
}

// getPreview serves a cached sample picture with the type its first bytes
// showed; nosniff, like every answer, keeps the browser to it.
func (s *Server) getPreview(w http.ResponseWriter, r *http.Request) error {
	if s.opts.Previews == nil {
		return apperr.New(apperr.NotFound, "That picture isn't in the cache.")
	}
	f, typ, err := s.opts.Previews.Open(r.PathValue("key"))
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", typ)
	http.ServeContent(w, r, "", fi.ModTime(), f) // no name: the type is ours, never guessed
	return nil
}
