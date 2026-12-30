// Package huggingface is the service for Hugging Face repositories: models,
// datasets and spaces, their folders and files (docs/spec.md, § 5 "Hugging
// Face").
//
// A folder is listed through the API's tree; a file is fetched from its
// resolve link, whose redirects are followed by hand to the CDN. The token
// goes only to Hugging Face's own host, never after a redirect leaves it.
package huggingface

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/classify"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/polite"
	"github.com/doatech/modelgrimoire/internal/safepath"
	"github.com/doatech/modelgrimoire/internal/source"
)

// Options are where the service is and how it signs in.
type Options struct {
	Base  string        // "https://huggingface.co"; a test server's origin in tests
	Token func() string // the token in force, "" for none
	Pacer *polite.Pacer
	Local bool // tests: Base is on this machine, where addresses are otherwise refused
}

// Service resolves Hugging Face links.
type Service struct {
	api   httpx.Doer // follows redirects, checked hop by hop (httpx.NewAPI)
	files httpx.Doer // returns redirects, followed by hand (httpx.NewTransfer)
	base  *url.URL
	token func() string
	local bool
}

// New returns the service, asking its API through api and its files through
// files, both paced by opts.Pacer.
func New(api, files httpx.Doer, opts Options) *Service {
	if opts.Base == "" {
		opts.Base = "https://huggingface.co"
	}
	base, err := url.Parse(opts.Base)
	if err != nil {
		panic("huggingface: a bad base: " + opts.Base)
	}
	if opts.Token == nil {
		opts.Token = func() string { return "" }
	}
	s := &Service{base: base, token: opts.Token, local: opts.Local, api: api, files: files}
	if opts.Pacer != nil {
		s.api = opts.Pacer.Client(source.HuggingFace, s.own, api)
		s.files = opts.Pacer.Client(source.HuggingFace, s.own, files)
	}
	return s
}

func (*Service) Name() string { return source.HuggingFace }

// Owns says whether a link is on Hugging Face's host, for the registry.
func (s *Service) Owns(u *url.URL) bool { return s.own(u) }

// own says whether u is on Hugging Face's own host, where the token goes and
// requests are paced; its CDN is neither.
func (s *Service) own(u *url.URL) bool {
	return strings.EqualFold(u.Scheme, s.base.Scheme) && strings.EqualFold(u.Host, s.base.Host)
}

// ref reads a link of this service's, on its own host too (tests).
func (s *Service) ref(link string) (source.Ref, error) {
	if u, err := source.Parse(link); err == nil && s.own(u) {
		return source.ParseAs(source.HuggingFace, u)
	}
	r, err := source.ParseRef(link)
	if err == nil && r.Service != source.HuggingFace {
		err = apperr.Invalidf("url", "That isn't a Hugging Face link.")
	}
	return r, err
}

// prefix is the part of a path before a repo: "", "datasets/" or "spaces/".
func prefix(typ string) string {
	if typ == "model" {
		return ""
	}
	return typ + "s/"
}

// escape escapes each part of a path in a repository.
func escape(p string) string {
	parts := strings.Split(p, "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}

// fileLink is a file's own link: /<repo>/resolve/<rev>/<path>, the revision
// escaped whole (refs%2Fpr%2F1).
func (s *Service) fileLink(r source.RepoRef, p string) string {
	return s.base.String() + "/" + prefix(r.Type) + r.ID + "/resolve/" + url.PathEscape(r.Revision) + "/" + escape(p)
}

// page is the repository's page.
func (s *Service) page(r source.RepoRef) string {
	return s.base.String() + "/" + prefix(r.Type) + r.ID
}

func (s *Service) allow(ctx context.Context) context.Context {
	if s.local {
		return httpx.AllowLocal(ctx)
	}
	return ctx
}

// send asks c for u, with the token when u is Hugging Face's own, and says
// whether the token went.
func (s *Service) send(ctx context.Context, c httpx.Doer, method string, u *url.URL) (*http.Response, bool, error) {
	req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		return nil, false, apperr.Wrap(err, apperr.Internal, "The link couldn't be made into a request.")
	}
	token := ""
	if s.own(u) {
		token = s.token()
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, false, source.RequestError(ctx, err)
	}
	return resp, token != "", nil
}

// info is what the API says of a repository at a revision.
type info struct {
	ID       string          `json:"id"`
	Author   string          `json:"author"`
	SHA      string          `json:"sha"`
	Modified string          `json:"lastModified"`
	Tags     []string        `json:"tags"`
	Pipeline string          `json:"pipeline_tag"`
	Card     json.RawMessage `json:"cardData"`
}

// apiURL is /api/<type>s/<repo>/<what>/<revision>[/<path>], the revision
// escaped whole as the API wants it (refs%2Fpr%2F1).
func (s *Service) apiURL(r source.RepoRef, what, p string) *url.URL {
	raw := s.base.String() + "/api/" + r.Type + "s/" + r.ID + "/" + what + "/" + url.PathEscape(r.Revision)
	if p != "" {
		raw += "/" + escape(p)
	}
	u, err := url.Parse(raw)
	if err != nil {
		panic("huggingface: a bad API link: " + raw) // the parts were checked when the link was read
	}
	return u
}

func (s *Service) info(ctx context.Context, r source.RepoRef) (info, error) {
	u := s.apiURL(r, "revision", "")
	var in info
	resp, sent, err := s.send(ctx, s.api, http.MethodGet, u)
	if err != nil {
		return in, err
	}
	defer source.Close(resp)
	if resp.StatusCode != http.StatusOK {
		return in, s.refused(ctx, resp, sent, r)
	}
	return in, source.ReadJSON(resp, &in)
}

// entry is one item of the API's tree.
type entry struct {
	Type string `json:"type"`
	Path string `json:"path"`
	Size int64  `json:"size"`
	LFS  *struct {
		OID  string `json:"oid"`
		Size int64  `json:"size"`
	} `json:"lfs"`
}

// Limits on a listing: pages followed, and files kept.
const (
	maxPages = 200
	maxFiles = 50_000
)

// tree lists the files of a folder, following the API's pages on its own
// origin only. Their links name the revision at, their identities r's.
func (s *Service) tree(ctx context.Context, r source.RepoRef, at string) ([]source.File, error) {
	u := s.apiURL(r, "tree", r.Path)
	u.RawQuery = "recursive=true&expand=true"
	var files []source.File
	for page := 0; ; page++ {
		resp, sent, err := s.send(ctx, s.api, http.MethodGet, u)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			err := s.refused(ctx, resp, sent, r)
			source.Close(resp)
			return nil, err
		}
		var entries []entry
		err = source.ReadJSON(resp, &entries)
		next := source.NextLink(resp.Header)
		source.Close(resp)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if e.Type != "file" {
				continue
			}
			f, ok := s.file(r, at, e)
			if ok {
				files = append(files, f)
			}
		}
		if next == "" {
			return files, nil
		}
		nu, err := u.Parse(next)
		if err != nil || !s.own(nu) {
			return nil, apperr.New(apperr.ServiceError, "Hugging Face's file list continues at another address, which Model Grimoire doesn't follow.")
		}
		if page+1 >= maxPages || len(files) >= maxFiles {
			return nil, apperr.New(apperr.ServiceError, "This folder has too many files to list. Use a link to a folder inside it.")
		}
		u = nu
	}
}

var (
	sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)
	commitHex = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// pinned is r at the commit its revision is at now, as the API said:
// r itself when the API named no commit.
func pinned(r source.RepoRef, in info) source.RepoRef {
	if sha := strings.ToLower(in.SHA); commitHex.MatchString(sha) {
		r.Revision = sha
	}
	return r
}

// file is a tree entry as a file: its folder relative to the folder linked
// (kept when the files come), size from LFS, SHA256 from the LFS oid. Its
// link names the revision at; its identity, r's.
func (s *Service) file(r source.RepoRef, at string, e entry) (source.File, bool) {
	if !source.RepoPath(e.Path) {
		return source.File{}, false
	}
	rel := e.Path
	if r.Path != "" {
		var ok bool
		if rel, ok = strings.CutPrefix(e.Path, r.Path+"/"); !ok {
			return source.File{}, false
		}
	}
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
		Identity: source.RepoIdentity(source.HuggingFace, r.Type, r.ID, r.Revision, e.Path),
		Link:     s.fileLink(source.RepoRef{Type: r.Type, ID: r.ID, Revision: at}, e.Path),
		Name:     safepath.CleanName(path.Base(e.Path)),
		Dir:      dir,
		Size:     e.Size,
		Ranges:   true,
		Host:     s.base.Hostname(),
		Local:    s.local,
	}
	if e.LFS != nil {
		f.Size = e.LFS.Size
		if oid := strings.ToLower(e.LFS.OID); sha256Hex.MatchString(oid) {
			f.SHA256 = oid
		}
	}
	if f.Size < 0 {
		f.Size = -1
	}
	f.Pickle = classify.PickleName(f.Name)
	return f, true
}

// Resolve lists the files a link names, ticking what the spec says to start
// with, and describes the repository. Each file's link names the commit its
// revision is at now, so a download fetches that commit's bytes however the
// branch moves meanwhile; its identity keeps the revision linked.
func (s *Service) Resolve(ctx context.Context, link string) (source.Resolved, error) {
	ctx = s.allow(ctx)
	ref, err := s.ref(link)
	if err != nil {
		return source.Resolved{}, err
	}
	r := ref.Repo
	in, err := s.info(ctx, r)
	if err != nil {
		return source.Resolved{}, err
	}
	pin := pinned(r, in)
	var files []source.File
	if r.Folder {
		if files, err = s.tree(ctx, r, pin.Revision); err != nil {
			return source.Resolved{}, err
		}
		if len(files) == 0 {
			return source.Resolved{}, apperr.New(source.CodeGone, "There are no files in that folder.")
		}
		if err := source.Pick(files, r.Quant); err != nil {
			return source.Resolved{}, err
		}
	} else {
		f, err := s.probe(ctx, r)
		if err != nil {
			return source.Resolved{}, err
		}
		f.Picked = true
		f.Link = s.fileLink(pin, r.Path)
		files = []source.File{f}
	}
	kind := s.kind(in)
	for i := range files {
		if source.IsWeights(files[i].Name, files[i].Size) {
			files[i].ServiceKind = kind
		}
	}
	org, name, _ := strings.Cut(r.ID, "/")
	about := source.About{
		Page: s.page(r), ModelName: name, VersionName: r.Revision, Repo: r.ID, Commit: in.SHA,
		Author: org, Published: in.Modified, Base: baseOf(in.Card), Kind: kind, Triggers: []string{}, Pictures: []source.Picture{},
	}
	return source.Resolved{Source: source.HuggingFace, Link: link, Title: r.ID, Files: files, About: about}, nil
}

// maxFound is how many repositories a search looks in, for identify.
const maxFound = 5

// search finds models' repositories by a text: at most maxFound, their ids
// checked as a link's would be.
func (s *Service) search(ctx context.Context, text string) ([]string, error) {
	u := s.base.JoinPath("api", "models")
	u.RawQuery = url.Values{"search": {text}, "limit": {strconv.Itoa(maxFound)}}.Encode()
	resp, _, err := s.send(ctx, s.api, http.MethodGet, u)
	if err != nil {
		return nil, err
	}
	defer source.Close(resp)
	switch st := resp.StatusCode; {
	case st == http.StatusTooManyRequests || st >= 500:
		return nil, source.Busy("Hugging Face", st)
	case st != http.StatusOK:
		return nil, apperr.New(apperr.ServiceError, fmt.Sprintf("Hugging Face search returned an unexpected response (HTTP %d).", st))
	}
	var answer []struct {
		ID string `json:"id"`
	}
	if err := source.ReadJSON(resp, &answer); err != nil {
		return nil, err
	}
	var out []string
	for _, m := range answer[:min(maxFound, len(answer))] {
		if r, err := source.ParseRef(m.ID); err == nil && r.Service == source.HuggingFace && r.Repo.Folder {
			out = append(out, r.Repo.ID)
		}
	}
	return out, nil
}

// Find looks for a file by its name, for identify: the files of that name on
// the main branch of each repository a search for its stem finds, each with
// its size and the SHA256 Hugging Face has for it (a match only when both are
// the file's), and its repository's page.
func (s *Service) Find(ctx context.Context, name string) ([]source.Named, error) {
	ctx = s.allow(ctx)
	repos, err := s.search(ctx, strings.TrimSuffix(name, path.Ext(name)))
	if err != nil {
		return nil, err
	}
	var out []source.Named
	for _, id := range repos {
		r := source.RepoRef{Type: "model", ID: id, Revision: "main", Folder: true}
		files, err := s.tree(ctx, r, r.Revision)
		if err != nil {
			if ctx.Err() != nil {
				return nil, context.Cause(ctx)
			}
			continue // one it can't list, gated or too large, holds no match
		}
		for _, f := range files {
			if strings.EqualFold(f.Name, name) {
				out = append(out, source.Named{File: f, Page: source.Page{Title: id + " on Hugging Face", URL: s.page(r)}})
			}
		}
	}
	return out, nil
}

// Search finds models' repositories by a name, for the pages identify
// offers when no service knows a file.
func (s *Service) Search(ctx context.Context, name string) ([]source.Page, error) {
	repos, err := s.search(s.allow(ctx), name)
	if err != nil {
		return nil, err
	}
	out := []source.Page{}
	for _, id := range repos {
		out = append(out, source.Page{Title: id + " on Hugging Face", URL: s.page(source.RepoRef{Type: "model", ID: id})})
	}
	return out, nil
}

// Browse finds model repositories by words, the most downloaded first, for
// the add box's Search tab: each its page, what it is and how much it is
// used. A base model is read from the base_model tag a repo's card gives.
func (s *Service) Browse(ctx context.Context, text string) ([]source.Hit, error) {
	u := s.base.JoinPath("api", "models")
	u.RawQuery = url.Values{"search": {text}, "sort": {"downloads"}, "direction": {"-1"}, "limit": {strconv.Itoa(source.MaxHits)}}.Encode()
	resp, _, err := s.send(s.allow(ctx), s.api, http.MethodGet, u)
	if err != nil {
		return nil, err
	}
	defer source.Close(resp)
	switch st := resp.StatusCode; {
	case st == http.StatusTooManyRequests || st >= 500:
		return nil, source.Busy("Hugging Face", st)
	case st != http.StatusOK:
		return nil, apperr.New(apperr.ServiceError, fmt.Sprintf("Hugging Face search returned an unexpected response (HTTP %d).", st))
	}
	var answer []struct {
		info
		Downloads int64 `json:"downloads"`
		Likes     int64 `json:"likes"`
	}
	if err := source.ReadJSON(resp, &answer); err != nil {
		return nil, err
	}
	out := []source.Hit{}
	for _, m := range answer[:min(source.MaxHits, len(answer))] {
		r, err := source.ParseRef(m.ID)
		if err != nil || r.Service != source.HuggingFace || !r.Repo.Folder {
			continue
		}
		owner, name, _ := strings.Cut(r.Repo.ID, "/")
		h := source.Hit{URL: s.page(source.RepoRef{Type: "model", ID: r.Repo.ID}), Title: source.Label(name), By: source.Label(owner),
			Kind: s.kind(m.info), Downloads: max(m.Downloads, 0), Likes: max(m.Likes, 0)}
		for _, t := range m.Tags {
			if b, ok := strings.CutPrefix(t, "base_model:"); ok && !strings.Contains(b, ":") {
				// "base_model:adapter:org/name" and the like say how, not what.
				// Folded as the library names a base (stable-diffusion-xl-base-1.0
				// is SDXL), else the repository's own name.
				h.Base = classify.FoldBase(source.Label(b))
				break
			}
		}
		out = append(out, h)
	}
	return out, nil
}

// kind is the service's label for what a repo holds, from its tags: only
// what they say plainly.
func (s *Service) kind(in info) string {
	for _, t := range in.Tags {
		if strings.EqualFold(t, "lora") {
			return "lora"
		}
	}
	if in.Pipeline == "text-generation" {
		return "llm"
	}
	return ""
}

// baseOf reads the model card's base_model, when it names one.
func baseOf(card json.RawMessage) string {
	var c struct {
		Base json.RawMessage `json:"base_model"`
	}
	if json.Unmarshal(card, &c) != nil {
		return ""
	}
	var one string
	if json.Unmarshal(c.Base, &one) == nil {
		return strings.TrimSpace(one)
	}
	var many []string
	if json.Unmarshal(c.Base, &many) == nil && len(many) == 1 {
		return strings.TrimSpace(many[0])
	}
	return ""
}

// Probe asks what a file's link answers now: one request to Hugging Face,
// whose redirect carries the size (X-Linked-Size) and hash (X-Linked-Etag).
func (s *Service) Probe(ctx context.Context, link string) (source.File, error) {
	ctx = s.allow(ctx)
	ref, err := s.ref(link)
	if err != nil {
		return source.File{}, err
	}
	if ref.Repo.Folder {
		return source.File{}, apperr.Invalidf("url", "That link is to a folder, not a file.")
	}
	return s.probe(ctx, ref.Repo)
}

func (s *Service) probe(ctx context.Context, r source.RepoRef) (source.File, error) {
	resp, last, at, err := s.locate(ctx, r)
	if err != nil {
		return source.File{}, err
	}
	f := source.File{
		Identity: source.RepoIdentity(source.HuggingFace, r.Type, r.ID, r.Revision, r.Path),
		Link:     s.fileLink(r, r.Path),
		Name:     safepath.CleanName(path.Base(r.Path)),
		Size:     -1,
		Ranges:   true, // its CDN, or Hugging Face itself for a small file
		Host:     at.Hostname(),
		Local:    s.local,
		Pickle:   classify.PickleName(r.Path),
	}
	if n, err := strconv.ParseInt(resp.Header.Get("X-Linked-Size"), 10, 64); err == nil && n >= 0 {
		f.Size = n
	}
	// Only X-Linked-Etag is a hash, and only when it has 64 hex digits: a
	// small file's is git's SHA1, and a CDN's ETag is no hash at all.
	if h := strings.ToLower(strings.Trim(resp.Header.Get("X-Linked-Etag"), `"`)); sha256Hex.MatchString(h) {
		f.SHA256 = h
	}
	if last != nil {
		if f.Size < 0 && last.ContentLength >= 0 {
			f.Size = last.ContentLength
		}
		if e := last.Header.Get("ETag"); e != "" && !strings.HasPrefix(e, "W/") {
			f.ETag = e
		}
	}
	return f, nil
}

// Link answers where the file's bytes are now: the CDN link Hugging Face
// redirects to, without the token, or Hugging Face itself, with it.
func (s *Service) Link(ctx context.Context, link string) (source.Link, error) {
	ctx = s.allow(ctx)
	ref, err := s.ref(link)
	if err != nil {
		return source.Link{}, err
	}
	if ref.Repo.Folder {
		return source.Link{}, apperr.Invalidf("url", "That link is to a folder, not a file.")
	}
	_, _, at, err := s.locate(ctx, ref.Repo)
	if err != nil {
		return source.Link{}, err
	}
	l := source.Link{URL: at.String()}
	if t := s.token(); t != "" && s.own(at) {
		l.Header = http.Header{"Authorization": {"Bearer " + t}}
	}
	return l, nil
}

// locate asks for a file with HEAD, following redirects by hand while they
// stay on Hugging Face's host (a small file's resolve-cache), and stops at
// the first that leaves it, without asking there. It answers the answer that
// carried the file's details, the 200 of a file Hugging Face serves itself
// (nil when the bytes are elsewhere), and where its bytes are.
func (s *Service) locate(ctx context.Context, r source.RepoRef) (details, last *http.Response, at *url.URL, err error) {
	at, err = url.Parse(s.fileLink(r, r.Path))
	if err != nil {
		return nil, nil, nil, apperr.Wrap(err, apperr.Internal, "The link couldn't be made.")
	}
	for hop := 0; hop <= 10; hop++ {
		resp, sent, err := s.send(ctx, s.files, http.MethodHead, at)
		if err != nil {
			return nil, nil, nil, err
		}
		source.Close(resp)
		if details == nil || resp.Header.Get("X-Linked-Size") != "" {
			details = resp
		}
		switch resp.StatusCode {
		case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
			next, err := at.Parse(resp.Header.Get("Location"))
			if err != nil || resp.Header.Get("Location") == "" || next.Scheme != "https" && !s.own(next) {
				return nil, nil, nil, apperr.New(apperr.ServiceError, "Hugging Face redirected the download to an address Model Grimoire doesn't follow.")
			}
			if !s.own(next) {
				return details, nil, next, nil
			}
			at = next
			continue
		case http.StatusOK:
			return details, resp, at, nil
		}
		return nil, nil, nil, s.refused(ctx, resp, sent, r)
	}
	return nil, nil, nil, apperr.New(apperr.ServiceError, "Hugging Face redirected too many times.")
}

// refused says what Hugging Face's refusal means for people, from its
// X-Error-Code (docs/spec.md, § 5 "Hugging Face").
func (s *Service) refused(ctx context.Context, resp *http.Response, sent bool, r source.RepoRef) error {
	code := resp.Header.Get("X-Error-Code")
	page := s.page(r)
	switch st := resp.StatusCode; {
	case code == "GatedRepo" && st == http.StatusUnauthorized && !sent:
		return &apperr.Error{Code: source.CodeTokenNeeded, Link: page,
			Message: r.ID + " is a gated repo. Hugging Face requires an access token from an account that has accepted the repo's terms. Add one in Settings › Accounts."}
	case code == "GatedRepo" && st == http.StatusUnauthorized:
		return s.rejected(page)
	case code == "GatedRepo":
		return &apperr.Error{Code: source.CodeGated, Link: page,
			Message: r.ID + " is a gated repo. Accept its terms on the repo's page, signed in with the account your access token belongs to, then try again."}
	case code == "EntryNotFound":
		return apperr.New(source.CodeGone, "There's no "+orRoot(r.Path)+" in "+r.ID+" at revision "+r.Revision+".")
	case code == "RevisionNotFound":
		return apperr.New(source.CodeGone, r.ID+" has no revision "+r.Revision+".")
	case st == http.StatusUnauthorized || st == http.StatusNotFound || code == "RepoNotFound":
		if sent && !s.tokenWorks(ctx) {
			return s.rejected(page)
		}
		if sent {
			return apperr.New(source.CodeNoRepo, "Hugging Face can't find "+r.ID+". It may be private, and the account your access token belongs to can't see it.")
		}
		return apperr.New(source.CodeNoRepo, "Hugging Face can't find "+r.ID+". If it's private, add an access token from an account that can see it in Settings › Accounts.")
	case st == http.StatusForbidden:
		return apperr.New(source.CodeDenied, "Hugging Face refused access to "+r.ID+".")
	case st == http.StatusTooManyRequests || st >= 500:
		return source.Busy("Hugging Face", st)
	}
	return apperr.New(apperr.ServiceError, fmt.Sprintf("Hugging Face returned an unexpected response (HTTP %d).", resp.StatusCode))
}

func orRoot(p string) string {
	if p == "" {
		return "such folder"
	}
	return p
}

func (s *Service) rejected(page string) error {
	return &apperr.Error{Code: source.CodeTokenRejected, Link: page,
		Message: "Hugging Face rejected your access token. It may be mistyped or revoked. Check it in Settings › Accounts, or create a new one in your Hugging Face settings."}
}

// tokenWorks asks Hugging Face whether the token is one it knows, to tell a
// wrong token from a repository it hides.
func (s *Service) tokenWorks(ctx context.Context) bool {
	resp, _, err := s.send(ctx, s.api, http.MethodGet, s.base.JoinPath("api", "whoami-v2"))
	if err != nil {
		return true // can't tell: don't blame the token
	}
	source.Close(resp)
	return resp.StatusCode != http.StatusUnauthorized
}
