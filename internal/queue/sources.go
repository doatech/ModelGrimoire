package queue

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"sync"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/layout"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/transfer"
)

// Services is the Resolver the app gives the queue: each download asks its
// own service, by name, and headers are read through files, the transfer
// client.
func Services(r *source.Registry, files httpx.Doer) Resolver { return services{r, files} }

type services struct {
	r     *source.Registry
	files httpx.Doer
}

func (s services) Resolve(ctx context.Context, link string) (source.Resolved, error) {
	return s.r.Resolve(ctx, link)
}

// Head reads the first n bytes of a file through a fresh link to it: a range
// request, read no further than n whatever the server sends.
func (s services) Head(ctx context.Context, service string, f source.File, n int64) ([]byte, error) {
	svc, err := s.r.Named(service)
	if err != nil {
		return nil, err
	}
	if f.Local {
		ctx = httpx.AllowLocal(ctx)
	}
	l, err := svc.Link(ctx, f.Link)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, l.URL, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range l.Header {
		req.Header[k] = v
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", n-1))
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := httpx.Follow(s.files, req)
	if err != nil {
		return nil, source.RequestError(ctx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return nil, apperr.New(apperr.ServiceError, fmt.Sprintf("The file's server returned HTTP %d when its first bytes were requested.", resp.StatusCode))
	}
	if mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); mt == "text/html" || mt == "application/xhtml+xml" {
		return nil, apperr.New(source.CodeWebPage, "The link opens a web page, not a file.")
	}
	return io.ReadAll(io.LimitReader(resp.Body, n))
}

// serviceWait bounds a download's probe and each fresh link: a service that
// asked to be left alone for longer answers busy at once, which passes by
// itself, so the download tries again later instead of holding its place
// while it waits (docs/spec.md, § 4 "Being polite").
const serviceWait = 2 * time.Minute

func (s services) Probe(ctx context.Context, d Download) (Probe, error) {
	svc, err := s.r.Named(d.Source)
	if err != nil {
		return Probe{}, err
	}
	if d.local {
		ctx = httpx.AllowLocal(ctx)
	}
	ctx, cancel := context.WithTimeout(source.Queued(ctx), serviceWait)
	defer cancel()
	f, err := svc.Probe(ctx, d.url)
	if err != nil {
		return Probe{}, err
	}
	return Probe{Size: f.Size, ETag: f.ETag, SHA256: f.SHA256, Ranges: f.Ranges, Host: f.Host}, nil
}

func (s services) Source(d Download) transfer.Source {
	svc, err := s.r.Named(d.Source)
	return linkSource{svc: svc, err: err, link: d.url}
}

// SourceOf is where transfer gets the bytes of a service's link: the
// service's fresh links, for the download command.
func SourceOf(svc source.Service, link string) transfer.Source {
	return linkSource{svc: svc, link: link}
}

// linkSource hands transfer the service's fresh links.
type linkSource struct {
	svc  source.Service
	err  error
	link string
}

func (l linkSource) Link(ctx context.Context) (transfer.Link, error) {
	if l.err != nil {
		return transfer.Link{}, l.err
	}
	ctx, cancel := context.WithTimeout(ctx, serviceWait)
	defer cancel()
	k, err := l.svc.Link(ctx, l.link)
	return transfer.Link{URL: k.URL, Header: k.Header}, err
}

// keepResolved is how long a resolved link waits for the person (spec § 3).
const keepResolved = 30 * time.Minute

// resolvedLinks are links the person has pasted and not queued yet.
type resolvedLinks struct {
	mu    sync.Mutex
	links map[string]resolvedLink
}

type resolvedLink struct {
	r  Resolution
	at time.Time
}

// keep holds a resolution for 30 minutes, and answers its id.
func (q *Queue) keep(r Resolution) string {
	q.resolved.mu.Lock()
	defer q.resolved.mu.Unlock()
	if q.resolved.links == nil {
		q.resolved.links = map[string]resolvedLink{}
	}
	now := time.Now()
	for id, l := range q.resolved.links {
		if now.Sub(l.at) > keepResolved {
			delete(q.resolved.links, id)
		}
	}
	id := rand.Text()[:16]
	r.ID = id
	q.resolved.links[id] = resolvedLink{r: r, at: now}
	return id
}

// Resolved answers a resolution kept by Resolve.
func (q *Queue) Resolved(id string) (Resolution, error) {
	q.resolved.mu.Lock()
	defer q.resolved.mu.Unlock()
	l, ok := q.resolved.links[id]
	if !ok || time.Since(l.at) > keepResolved {
		return Resolution{}, apperr.New(CodeExpired, "That link was looked up more than 30 minutes ago. Add it again.")
	}
	return l.r, nil
}

// Info is what a download keeps of its resolved link, for the files written
// beside it when it finishes: the service's description and raw answer, and
// what it was placed as.
type Info struct {
	About     source.About    `json:"about"`
	Raw       json.RawMessage `json:"raw,omitempty"`
	Kind      string          `json:"kind"`
	Base      string          `json:"base"`
	Reading   Reading         `json:"reading"`
	Precision string          `json:"precision"`
}

// Info reads what a download kept of its resolved link; the zero Info when
// it kept nothing.
func (d Download) Info() Info {
	var in Info
	json.Unmarshal([]byte(d.info), &in)
	return in
}

// Identity is what the download is, as canonical JSON (docs/spec.md, § 2);
// a finished one's link in it, if it has one, is without its query.
func (d Download) Identity() string { return d.identity }

// Pick is what the person chose for a file of a kept resolution.
type Pick struct {
	File     int         // its index in the resolution's files
	Dest     *Folder     // nil: "needs you"
	Priority string      // "normal", "next" or "last"; "" is normal
	Start    *bool       // whether it starts once queued; nil: as the settings say
	Kind     layout.Kind // what the person says it is, when not what it was read as; "" keeps that
	Name     string      // the name it is saved as, when not the service's: a missing model downloaded again keeps its own
	// Avoid is a name in its folder the file must not take, though it is
	// free on disk: that of a missing model the file isn't, whose row a
	// download landing there would become.
	Avoid string
}

// AddResolved queues a file of a kept resolution as the person picked it.
// The variant picked is remembered for its base model.
func (q *Queue) AddResolved(ctx context.Context, id string, p Pick) (Download, error) {
	r, err := q.Resolved(id)
	if err != nil {
		return Download{}, err
	}
	file := p.File
	if file < 0 || file >= len(r.Files) {
		return Download{}, apperr.Invalidf("file", "That link has only %d files.", len(r.Files))
	}
	switch p.Priority {
	case "", "normal", "next", "last":
	default:
		return Download{}, apperr.Invalidf("priority", "The priority must be normal, next or last.")
	}
	if p.Kind != "" && !layout.Known(p.Kind) {
		return Download{}, apperr.Invalidf("kind", "There's no kind named %q.", p.Kind)
	}
	f := r.Files[file]
	if f.Refused != nil {
		// As it was when looked up: access gained since is read by looking
		// the link up again.
		return Download{}, &apperr.Error{Code: f.Refused.Code, Message: f.Refused.Message, Link: f.Refused.Link}
	}
	if p.Kind != "" && p.Kind != f.Kind {
		// The person's word wins over the header's and the service's, and
		// says so, so the record and the library keep it as theirs.
		f.Kind = p.Kind
		f.Reading.From, f.Reading.Reason = "person", "You chose it."
	}
	link := f.Link
	if link == "" {
		link = r.link
	}
	info, _ := json.Marshal(Info{About: r.About, Raw: r.About.Raw, Kind: string(f.Kind), Base: f.Base, Reading: f.Reading, Precision: f.Precision})
	reading := f.Reading
	var version string
	if r.About.VersionID != 0 { // a version of its own, as Civitai's are; a branch isn't one
		version = r.About.VersionName
	}
	var variant string
	if r.Source == source.Civitai { // only Civitai's variants are remembered (Resolve)
		variant = f.Variant
	}
	name := f.Name
	if p.Name != "" {
		name = p.Name // made safe as any name is, by Add
	}
	return q.Add(ctx, NewDownload{Identity: f.Identity, Source: r.Source, URL: link, Title: r.Title, File: name,
		Dest: p.Dest, Size: f.Size, SHA256: f.SHA256, ETag: f.ETag, Info: string(info), Priority: p.Priority,
		Kind: string(f.Kind), Base: f.Base, Reading: &reading, Version: version, Variant: variant, Start: p.Start, Avoid: p.Avoid, Local: f.Local})
}
