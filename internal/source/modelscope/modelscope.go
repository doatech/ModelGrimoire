// Package modelscope is the service for ModelScope model repositories, their
// folders and files (docs/spec.md, § 5 "ModelScope and direct links").
//
// It works like Hugging Face: a repository's files are listed with their
// sizes and SHA256s through the API, and a file's link is followed by hand.
// ModelScope takes no token here: a private repository reads as missing.
package modelscope

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/classify"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/polite"
	"github.com/doatech/modelgrimoire/internal/safepath"
	"github.com/doatech/modelgrimoire/internal/source"
)

// Options are where the service is.
type Options struct {
	Base  string // "https://modelscope.cn"; a test server's origin in tests
	Pacer *polite.Pacer
	Local bool // tests: Base is on this machine
}

// Service resolves ModelScope links.
type Service struct {
	api   httpx.Doer // follows redirects, checked hop by hop (httpx.NewAPI)
	files httpx.Doer // returns redirects, followed by hand (httpx.NewTransfer)
	base  *url.URL
	local bool
}

// New returns the service, asking its API through api and its files through
// files, both paced by opts.Pacer.
func New(api, files httpx.Doer, opts Options) *Service {
	if opts.Base == "" {
		opts.Base = "https://modelscope.cn"
	}
	base, err := url.Parse(opts.Base)
	if err != nil {
		panic("modelscope: a bad base: " + opts.Base)
	}
	s := &Service{api: api, files: files, base: base, local: opts.Local}
	if opts.Pacer != nil {
		s.api = opts.Pacer.Client(source.ModelScope, s.Owns, api)
		s.files = opts.Pacer.Client(source.ModelScope, s.Owns, files)
	}
	return s
}

func (*Service) Name() string { return source.ModelScope }

// Owns says whether u is on ModelScope's own host, for the registry and the
// pacer.
func (s *Service) Owns(u *url.URL) bool {
	return strings.EqualFold(u.Scheme, s.base.Scheme) && strings.EqualFold(u.Host, s.base.Host)
}

func (s *Service) allow(ctx context.Context) context.Context {
	if s.local {
		return httpx.AllowLocal(ctx)
	}
	return ctx
}

// ref reads a link of this service's, on its own host too (tests).
func (s *Service) ref(link string) (source.RepoRef, error) {
	if u, err := source.Parse(link); err == nil && s.Owns(u) {
		r, err := source.ParseAs(source.ModelScope, u)
		return r.Repo, err
	}
	r, err := source.ParseRef(link)
	if err == nil && r.Service != source.ModelScope {
		err = apperr.Invalidf("url", "That isn't a ModelScope link.")
	}
	return r.Repo, err
}

// fileLink is a file's own link: the API's, which serves its bytes.
func (s *Service) fileLink(r source.RepoRef, p string) string {
	q := url.Values{"Revision": {r.Revision}, "FilePath": {p}}
	return s.base.String() + "/api/v1/models/" + r.ID + "/repo?" + q.Encode()
}

func (s *Service) page(r source.RepoRef) string { return s.base.String() + "/models/" + r.ID }

// keptLink is a file's link as a download keeps it: the resolve form, whose
// path names the file, as the API's names it only in its query, which a
// finished download's link loses (it may sign the link).
func (s *Service) keptLink(r source.RepoRef, p string) string {
	parts := []string{s.base.String(), "models", r.ID, "resolve", url.PathEscape(r.Revision)}
	for _, seg := range strings.Split(p, "/") {
		parts = append(parts, url.PathEscape(seg))
	}
	return strings.Join(parts, "/")
}

func (s *Service) send(ctx context.Context, c httpx.Doer, method string, u *url.URL) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.Internal, "The link couldn't be made into a request.")
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, source.RequestError(ctx, err)
	}
	return resp, nil
}

// answer is the API's envelope.
type answer struct {
	Code    int             `json:"Code"`
	Message string          `json:"Message"`
	Data    json.RawMessage `json:"Data"`
}

// get reads one of the API's answers into data; isFile says whether a 404
// means a missing file rather than a missing repository.
func (s *Service) get(ctx context.Context, r source.RepoRef, u *url.URL, data any, isFile bool) error {
	resp, err := s.send(ctx, s.api, http.MethodGet, u)
	if err != nil {
		return err
	}
	defer source.Close(resp)
	if resp.StatusCode != http.StatusOK {
		return s.refused(resp, r, isFile)
	}
	var a answer
	if err := source.ReadJSON(resp, &a); err != nil {
		return err
	}
	if a.Code != 0 && a.Code != http.StatusOK {
		return apperr.New(apperr.ServiceError, fmt.Sprintf("ModelScope returned an error (code %d).", a.Code))
	}
	if err := json.Unmarshal(a.Data, data); err != nil {
		return apperr.Wrap(err, apperr.ServiceError, "ModelScope's response couldn't be read.")
	}
	return nil
}

type info struct {
	Name     string   `json:"Name"`
	Owner    string   `json:"Path"`
	Base     []string `json:"BaseModel"`
	Tags     []string `json:"Tags"`
	Modified int64    `json:"LastUpdatedTime"`
	Tasks    []struct {
		Name string `json:"Name"`
	} `json:"Tasks"`
	Description string `json:"Description"`
}

type entry struct {
	Path   string `json:"Path"`
	Type   string `json:"Type"` // "blob" or "tree"
	Size   int64  `json:"Size"`
	SHA256 string `json:"Sha256"`
}

// maxFiles caps a listing.
const maxFiles = 50_000

var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Resolve lists the files a link names, ticking what the spec says to start
// with, and describes the repository.
func (s *Service) Resolve(ctx context.Context, link string) (source.Resolved, error) {
	ctx = s.allow(ctx)
	r, err := s.ref(link)
	if err != nil {
		return source.Resolved{}, err
	}
	var in info
	if err := s.get(ctx, r, s.base.JoinPath("api", "v1", "models", r.ID), &in, false); err != nil {
		return source.Resolved{}, err
	}
	var list struct {
		Files []entry `json:"Files"`
	}
	u := s.base.JoinPath("api", "v1", "models", r.ID, "repo", "files")
	u.RawQuery = url.Values{"Revision": {r.Revision}, "Recursive": {"True"}}.Encode()
	if err := s.get(ctx, r, u, &list, false); err != nil {
		return source.Resolved{}, err
	}
	if len(list.Files) > maxFiles {
		return source.Resolved{}, apperr.New(apperr.ServiceError, "This repository has too many files to list.")
	}
	var files []source.File
	for _, e := range list.Files {
		if e.Type != "blob" || !source.RepoPath(e.Path) {
			continue
		}
		rel := e.Path
		if r.Folder && r.Path != "" {
			var ok bool
			if rel, ok = strings.CutPrefix(e.Path, r.Path+"/"); !ok {
				continue
			}
		} else if !r.Folder {
			if e.Path != r.Path {
				continue
			}
			rel = path.Base(e.Path) // one file keeps no folder
		}
		files = append(files, s.file(r, e, rel))
	}
	if len(files) == 0 {
		if !r.Folder {
			return source.Resolved{}, apperr.New(source.CodeGone, "There's no "+r.Path+" in "+r.ID+" at revision "+r.Revision+".")
		}
		return source.Resolved{}, apperr.New(source.CodeGone, "There are no files in that folder.")
	}
	if r.Folder {
		if err := source.Pick(files, ""); err != nil {
			return source.Resolved{}, err
		}
	} else {
		files[0].Picked = true
	}
	kind := ""
	for _, t := range in.Tasks {
		if t.Name == "text-generation" {
			kind = "llm"
		}
	}
	for i := range files {
		if source.IsWeights(files[i].Name, files[i].Size) {
			files[i].ServiceKind = kind
		}
	}
	org, name, _ := strings.Cut(r.ID, "/")
	about := source.About{Page: s.page(r), ModelName: name, VersionName: r.Revision, Repo: r.ID, Author: org, Kind: kind,
		Triggers: []string{}, Pictures: []source.Picture{}, Text: source.PlainText(in.Description)}
	if len(in.Base) == 1 {
		about.Base = in.Base[0]
	}
	return source.Resolved{Source: source.ModelScope, Link: link, Title: r.ID, Files: files, About: about}, nil
}

// file is a listed file: its folder relative to the folder linked.
func (s *Service) file(r source.RepoRef, e entry, rel string) source.File {
	dir := path.Dir(rel)
	if dir == "." {
		dir = ""
	}
	if dir != "" {
		parts := strings.Split(dir, "/")
		for i, p := range parts {
			parts[i] = safepath.CleanName(p)
		}
		dir = strings.Join(parts, "/")
	}
	f := source.File{
		Identity: source.RepoIdentity(source.ModelScope, r.Type, r.ID, r.Revision, e.Path),
		Link:     s.keptLink(r, e.Path),
		Name:     safepath.CleanName(path.Base(e.Path)),
		Dir:      dir,
		Size:     max(e.Size, -1),
		Ranges:   true,
		Host:     s.base.Hostname(),
		Local:    s.local,
	}
	if h := strings.ToLower(e.SHA256); sha256Hex.MatchString(h) {
		f.SHA256 = h
	}
	f.Pickle = classify.PickleName(f.Name)
	return f
}

// Probe asks what a file's link answers now: GET of one byte, which gives
// its size and whether ranges work.
func (s *Service) Probe(ctx context.Context, link string) (source.File, error) {
	ctx = s.allow(ctx)
	r, err := s.ref(link)
	if err != nil {
		return source.File{}, err
	}
	if r.Folder {
		return source.File{}, apperr.Invalidf("url", "That link is to a folder, not a file.")
	}
	at, err := s.locate(ctx, r)
	if err != nil {
		return source.File{}, err
	}
	f := source.File{Identity: source.RepoIdentity(source.ModelScope, r.Type, r.ID, r.Revision, r.Path), Link: s.keptLink(r, r.Path),
		Name: safepath.CleanName(path.Base(r.Path)), Size: -1, Host: at.Hostname(), Local: s.local}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, at.String(), nil)
	if err != nil {
		return f, apperr.Wrap(err, apperr.Internal, "The link couldn't be made into a request.")
	}
	req.Header.Set("Range", "bytes=0-0")
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := s.files.Do(req)
	if err != nil {
		return f, source.RequestError(ctx, err)
	}
	source.Close(resp)
	switch resp.StatusCode {
	case http.StatusPartialContent:
		f.Ranges = true
		if _, total, ok := strings.Cut(resp.Header.Get("Content-Range"), "/"); ok {
			var n int64
			if _, err := fmt.Sscan(total, &n); err == nil && n >= 0 {
				f.Size = n
			}
		}
	case http.StatusOK:
		f.Size = max(resp.ContentLength, -1)
	default:
		return f, s.refused(resp, r, true)
	}
	if e := resp.Header.Get("ETag"); e != "" && !strings.HasPrefix(e, "W/") {
		f.ETag = e
	}
	return f, nil
}

// Link answers where a file's bytes are: where its link redirects, or the
// link itself when ModelScope serves them.
func (s *Service) Link(ctx context.Context, link string) (source.Link, error) {
	ctx = s.allow(ctx)
	r, err := s.ref(link)
	if err != nil {
		return source.Link{}, err
	}
	if r.Folder {
		return source.Link{}, apperr.Invalidf("url", "That link is to a folder, not a file.")
	}
	at, err := s.locate(ctx, r)
	if err != nil {
		return source.Link{}, err
	}
	return source.Link{URL: at.String()}, nil
}

// locate follows a file's link by hand while it stays on ModelScope, and
// stops at the first redirect that leaves, without asking there.
func (s *Service) locate(ctx context.Context, r source.RepoRef) (*url.URL, error) {
	at, err := url.Parse(s.fileLink(r, r.Path))
	if err != nil {
		return nil, apperr.Wrap(err, apperr.Internal, "The link couldn't be made.")
	}
	for hop := 0; hop <= 10; hop++ {
		resp, err := s.send(ctx, s.files, http.MethodHead, at)
		if err != nil {
			return nil, err
		}
		source.Close(resp)
		switch resp.StatusCode {
		case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
			next, err := at.Parse(resp.Header.Get("Location"))
			if err != nil || resp.Header.Get("Location") == "" || next.Scheme != "https" && !s.Owns(next) {
				return nil, apperr.New(apperr.ServiceError, "ModelScope redirected the download to an address Model Grimoire doesn't follow.")
			}
			if !s.Owns(next) {
				return next, nil
			}
			at = next
			continue
		case http.StatusOK, http.StatusPartialContent:
			return at, nil
		}
		return nil, s.refused(resp, r, true)
	}
	return nil, apperr.New(apperr.ServiceError, "ModelScope redirected too many times.")
}

// refused says what ModelScope's refusal means for people.
func (s *Service) refused(resp *http.Response, r source.RepoRef, isFile bool) error {
	switch st := resp.StatusCode; {
	case st == http.StatusNotFound && isFile:
		return apperr.New(source.CodeGone, "There's no "+r.Path+" in "+r.ID+" at revision "+r.Revision+".")
	case st == http.StatusNotFound, st == http.StatusUnauthorized:
		return apperr.New(source.CodeNoRepo, "ModelScope can't find "+r.ID+". It may be private, and Model Grimoire can't open private ModelScope repositories.")
	case st == http.StatusForbidden:
		return &apperr.Error{Code: source.CodeDenied, Link: s.page(r), Message: "ModelScope refused access to " + r.ID + ". The repository's page on ModelScope may say why."}
	case st == http.StatusTooManyRequests || st >= 500:
		return source.Busy("ModelScope", st)
	}
	return apperr.New(apperr.ServiceError, fmt.Sprintf("ModelScope returned an unexpected response (HTTP %d).", resp.StatusCode))
}
