// Package source is the services' common shape and the registry that picks
// the service for a link (docs/architecture.md, "Packages").
//
// A service resolves a link to files, probes a file again before it is
// fetched, and hands out fresh links to the file's bytes. It knows nothing
// about chunks or resuming: transfer never imports a source, and queue joins
// the two. Every answer from outside is checked: names are made safe, sizes
// and hashes are read strictly.
package source

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/doatech/modelgrimoire/internal/apperr"
)

// Codes a service answers with, besides transfer's (denied, gone, web_page).
const (
	CodeBadLink     apperr.Code = "bad_link"
	CodeTokenNeeded apperr.Code = "token_needed"
	// CodeAddAgain is a direct download whose link's host has moved into the
	// person's own network, or out of it, since it was added. A name can
	// move back (a captive portal, a DNS filter, a VPN), so it passes: tried
	// again, it downloads once the link leads where it did; if the new place
	// is right, its link is added again in Add, decided afresh.
	CodeAddAgain apperr.Code = "add_again"
)

// File is one file a link resolves to.
type File struct {
	Identity    string `json:"-"`      // canonical JSON: the same file, whatever link named it
	Link        string `json:"-"`      // the file's own link, which Probe and Link take; may hold a token
	Name        string `json:"name"`   // made safe for Windows
	Dir         string `json:"dir"`    // the folder it sits in, in a repository; kept when a whole repo comes
	Size        int64  `json:"size"`   // -1 when the server won't say
	SHA256      string `json:"sha256"` // lower-case hex, "" when not known
	ETag        string `json:"-"`
	Ranges      bool   `json:"ranges"` // the server takes ranges (a 206 proves it)
	Host        string `json:"host"`   // where the bytes come from, after redirects
	Local       bool   `json:"-"`      // the person typed the link to their own network, where local addresses may be reached
	Picked      bool   `json:"picked"` // ticked to start with (docs/spec.md, § 3 "Resolving")
	Variant     string `json:"variant"`
	Primary     bool   `json:"primary"`     // the version's own file, on Civitai
	Pickle      bool   `json:"pickle"`      // a pickle, which can run code
	ServiceKind string `json:"serviceKind"` // the service's label for the file, as a kind; "" when it gives none
}

// NotTyped is the refusal of a direct link the person didn't type that is
// plain HTTP or leads to their own network, wherever it is said: Add,
// Download again, a restore's preview and its downloads, an update.
const NotTyped = "Only a link you paste yourself can use http or lead to your own network. Paste it in the add box to add it."

type queuedKey struct{}

// Queued marks requests made with ctx as for a download in the queue, whose
// service may say what to do with it (cancel it, add it again); a look-up
// has no download yet.
func Queued(ctx context.Context) context.Context {
	return context.WithValue(ctx, queuedKey{}, true)
}

// WasQueued reports whether ctx was marked by Queued.
func WasQueued(ctx context.Context) bool {
	v, _ := ctx.Value(queuedKey{}).(bool)
	return v
}

type typedKey struct{}

// Typed marks a look-up made with ctx as of a link the person typed or
// pasted in Add (or gave the download command). Only such a direct link
// reaches plain HTTP and their own network, as it is when added; nothing
// else counts as typed: a link read back from a model's row, a record or an
// export (docs/security.md, "The network").
func Typed(ctx context.Context) context.Context {
	return context.WithValue(ctx, typedKey{}, true)
}

// WasTyped reports whether ctx was marked by Typed.
func WasTyped(ctx context.Context) bool {
	v, _ := ctx.Value(typedKey{}).(bool)
	return v
}

// Resolved is what a link resolves to.
type Resolved struct {
	Source string `json:"source"` // the service's name
	Link   string `json:"-"`      // as the person gave it; may hold a token
	Title  string `json:"title"`
	Files  []File `json:"files"`
	About  About  `json:"about"`
	Chosen bool   `json:"-"` // the link named its file: no other variant is ticked in its place
}

// Link is where to fetch a file's bytes from, with the headers to send there
// (a token only for the service's own host).
type Link struct {
	URL    string
	Header http.Header
}

// Service is one service: Civitai, Hugging Face, ModelScope, or any direct
// link.
type Service interface {
	// Name is how downloads and identities name the service: Civitai,
	// HuggingFace, ModelScope or Direct.
	Name() string
	// Resolve finds the files a link names.
	Resolve(ctx context.Context, link string) (Resolved, error)
	// Probe asks again what a file's link (File.Link) answers, before it is
	// fetched.
	Probe(ctx context.Context, link string) (File, error)
	// Link answers a fresh link to the file's bytes.
	Link(ctx context.Context, link string) (Link, error)
}

// Registry picks the service for a link, by what ParseRef reads it as.
type Registry struct {
	services []Service
}

// New returns a registry of the services.
func New(services ...Service) *Registry {
	return &Registry{services: services}
}

// Owner is a service that knows its own host, wherever it is: one pointed at
// a test server owns that server's links too.
type Owner interface {
	Owns(u *url.URL) bool
}

// For finds the service a link is for. A link no service's form claims is
// direct, unless a service owns its host.
func (r *Registry) For(link string) (Service, error) {
	ref, err := ParseRef(link)
	if err != nil {
		return nil, err
	}
	if ref.Service == Direct {
		for _, s := range r.services {
			if o, ok := s.(Owner); ok && o.Owns(ref.URL) {
				return s, nil
			}
		}
	}
	return r.Named(ref.Service)
}

// Named finds a service by its name.
func (r *Registry) Named(name string) (Service, error) {
	for _, s := range r.services {
		if s.Name() == name {
			return s, nil
		}
	}
	return nil, apperr.New(CodeBadLink, "Model Grimoire can't fetch links from "+name+".")
}

// Resolve finds the files a link names, through its service.
func (r *Registry) Resolve(ctx context.Context, link string) (Resolved, error) {
	s, err := r.For(link)
	if err != nil {
		return Resolved{}, err
	}
	return s.Resolve(ctx, strings.TrimSpace(link))
}

// maxLink is the longest link taken.
const maxLink = 8 << 10

// Parse reads a link the person gave: http or https, with a host, no spaces
// or control characters, at most 8 KiB. A trailing fragment is dropped; the
// rest is kept as given, query and all.
func Parse(link string) (*url.URL, error) {
	link = strings.TrimSpace(link)
	if link == "" {
		return nil, apperr.Invalidf("url", "Paste a link first.")
	}
	if len(link) > maxLink || strings.ContainsFunc(link, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		return nil, apperr.Invalidf("url", "That isn't a link Model Grimoire can use.")
	}
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.Hostname() == "" {
		return nil, apperr.Invalidf("url", "Enter a link that starts with https://.")
	}
	if u.User != nil {
		return nil, apperr.Invalidf("url", "Links that contain a user name and password can't be used. Add the service's API key or access token in Settings › Accounts instead.")
	}
	u.Fragment, u.RawFragment = "", ""
	return u, nil
}

// Final reports whether a service's refusal can't change by trying again: a
// bad link, a token it needs or won't take, terms to accept, a repository it
// doesn't show, early access or a purchase, a version only for its site.
func Final(err error) bool {
	for _, c := range []apperr.Code{CodeBadLink, CodeTokenNeeded, CodeTokenRejected, CodeGated, CodeNoRepo, CodeEarlyAccess, CodePaid, CodeNoQuant, CodeSiteOnly} {
		if apperr.Is(err, c) {
			return true
		}
	}
	return false
}
