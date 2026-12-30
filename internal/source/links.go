package source

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/logging"
)

// Services' names, as downloads and identities name them.
const (
	Civitai     = "civitai"
	HuggingFace = "huggingface"
	ModelScope  = "modelscope"
	Direct      = "direct"
)

// Ref is what a link names, read before any request is made (docs/spec.md,
// § 3 "Inputs"). Only the part for its service is set.
type Ref struct {
	Service string
	Civitai CivitaiRef
	Repo    RepoRef  // Hugging Face and ModelScope
	URL     *url.URL // a direct link, as Parse reads it
}

// CivitaiRef names a model, a version or a file on Civitai; 0 where the link
// doesn't say. The filters come from a download link's query and pick a
// version's file when it names none.
type CivitaiRef struct {
	Model, Version, File   int64
	Type, Format, Size, FP string
}

// RepoRef names a repository on Hugging Face or ModelScope, and a file or
// folder in it.
type RepoRef struct {
	Type     string // "model", "dataset" or "space"
	ID       string // "org/name"
	Revision string // a branch, tag, commit or refs/pr/N; the default branch when the link names none
	Path     string // a file or folder in the repo, "" for its root
	Folder   bool   // a folder (a tree link or the repo itself), not one file
	Quant    string // hf.co/org/name:QUANT picks a GGUF quantisation
}

// Default branches.
const (
	hfBranch = "main"
	msBranch = "master"
)

// Key says what a reference names, so the same file named two ways (two
// Civitai hosts, a blob link and a resolve link) counts once.
func (r Ref) Key() string {
	switch r.Service {
	case Civitai:
		c := r.Civitai
		if c.Version != 0 {
			c.Model = 0 // a version names its model
		}
		return canonical(map[string]any{"service": Civitai, "model": c.Model, "version": c.Version, "file": c.File,
			"type": c.Type, "format": c.Format, "size": c.Size, "fp": c.FP})
	case HuggingFace, ModelScope:
		p := r.Repo
		return canonical(map[string]any{"service": r.Service, "type": p.Type, "repo": p.ID, "revision": p.Revision,
			"path": p.Path, "folder": p.Folder, "quant": p.Quant})
	}
	return r.URL.String()
}

// CivitaiIdentity is a Civitai file's identity: its version and file id, the
// same whichever host named it.
func CivitaiIdentity(version, file int64) string {
	return canonical(map[string]any{"service": Civitai, "version": version, "file": file})
}

// RepoIdentity is the identity of a file in a Hugging Face or ModelScope
// repository.
func RepoIdentity(service, repoType, repo, revision, path string) string {
	return canonical(map[string]any{"service": service, "type": repoType, "repo": repo, "revision": revision, "path": path})
}

// HuggingFaceFile is the link to a file of a Hugging Face repository on a
// revision (a branch, a tag or a commit), as its own pages name it: what the
// service's Probe takes.
func HuggingFaceFile(repoType, repo, revision, path string) string {
	pre := ""
	if repoType != "" && repoType != "model" {
		pre = repoType + "s/"
	}
	parts := strings.Split(path, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return "https://huggingface.co/" + pre + repo + "/resolve/" + url.PathEscape(revision) + "/" + strings.Join(parts, "/")
}

// IdentityLink is a link that fetches exactly the file an identity names, as
// its service's own links read: a Civitai version's file, a Hugging Face or
// ModelScope repository's file on its revision, a direct link. "" when the
// identity names none.
func IdentityLink(identity string) string {
	var id struct {
		Service  string `json:"service"`
		Version  int64  `json:"version"`
		File     int64  `json:"file"`
		Type     string `json:"type"`
		Repo     string `json:"repo"`
		Revision string `json:"revision"`
		Path     string `json:"path"`
		URL      string `json:"url"`
	}
	if json.Unmarshal([]byte(identity), &id) != nil {
		return ""
	}
	switch {
	case id.Service == Civitai && id.Version > 0 && id.File > 0:
		return "https://civitai.com/api/download/models/" + strconv.FormatInt(id.Version, 10) + "?fileId=" + strconv.FormatInt(id.File, 10)
	case id.Service == HuggingFace && id.Repo != "" && id.Path != "":
		return HuggingFaceFile(id.Type, id.Repo, id.Revision, id.Path)
	case id.Service == ModelScope && (id.Type == "" || id.Type == "model") && id.Repo != "" && id.Path != "":
		parts := strings.Split(id.Path, "/")
		for i, p := range parts {
			parts[i] = url.PathEscape(p)
		}
		return "https://modelscope.cn/models/" + id.Repo + "/resolve/" + url.PathEscape(id.Revision) + "/" + strings.Join(parts, "/")
	case id.Service == "" && id.URL != "":
		return id.URL
	}
	return ""
}

// RecordLink is the link a record keeps for a file fetched through link:
// a Hugging Face file's on the revision its identity names, though it was
// fetched at the commit that revision was at when it was queued, so
// the identity the record rebuilds is the download's. Any other link, or one
// that wouldn't rebuild it, is kept as it is.
func RecordLink(link, identity string) string {
	var id struct{ Service, Revision string }
	if json.Unmarshal([]byte(identity), &id) != nil || id.Service != HuggingFace || id.Revision == "" {
		return link
	}
	i := strings.Index(link, "/resolve/")
	if i < 0 {
		return link
	}
	head, tail := link[:i+len("/resolve/")], link[i+len("/resolve/"):]
	_, rest, ok := strings.Cut(tail, "/")
	if !ok {
		return link
	}
	out := head + url.PathEscape(id.Revision) + "/" + rest
	if RecordIdentity(HuggingFace, out, 0, 0) != identity {
		return link
	}
	return out
}

// MaxIdentity is the most bytes an identity is kept in, here and in an export.
const MaxIdentity = 4 << 10

// MaxLinkedFile is the most characters kept of the name of a page's file
// that a model is linked to by hand.
const MaxLinkedFile = 255

// Linkable reports whether identity names a file a model may be linked to
// by hand: a service's, which IdentityLink can
// fetch, never a direct link's, within MaxIdentity. It is the one rule for
// every way a hand link comes in: from the person's link, from a record on
// disk and from an export, so none takes what another refuses.
func Linkable(identity string) bool {
	if identity == "" || len(identity) > MaxIdentity {
		return false
	}
	var id struct {
		Service string `json:"service"`
	}
	if json.Unmarshal([]byte(identity), &id) != nil {
		return false
	}
	switch id.Service {
	case Civitai, HuggingFace, ModelScope:
		return IdentityLink(identity) != ""
	}
	return false
}

// LinkedFile reports whether name can be kept as the name of a hand link's
// page's file: plain text of at most MaxLinkedFile characters, as it is
// shown and never used as a path. "" is no name, which is one.
func LinkedFile(name string) bool {
	return utf8.ValidString(name) && utf8.RuneCountInString(name) <= MaxLinkedFile && !strings.ContainsFunc(name, unicode.IsControl)
}

// DirectIdentity is a direct link's identity: the link, without its fragment.
func DirectIdentity(link string) string {
	return canonical(map[string]any{"url": link})
}

// RecordIdentity rebuilds a download's identity from what its record keeps
// (docs/spec.md, § 6 "Files beside a model"): a Civitai file's version and
// file ids; a Hugging Face or ModelScope file's repo, revision and path, read
// from its link; a direct link without its query, as a finished download
// keeps it. "" when the record holds too little: a Civitai record from before
// file ids were kept, or a link that can't be read.
func RecordIdentity(provider, link string, version, file int64) string {
	if provider == Civitai {
		if version <= 0 || file <= 0 {
			return ""
		}
		return CivitaiIdentity(version, file)
	}
	u, err := Parse(link)
	if err != nil {
		return ""
	}
	switch provider {
	case HuggingFace, ModelScope:
		r, err := ParseAs(provider, u)
		if err != nil || r.Repo.Folder {
			return ""
		}
		return RepoIdentity(provider, r.Repo.Type, r.Repo.ID, r.Repo.Revision, r.Repo.Path)
	case Direct:
		return DirectIdentity(logging.URL(u))
	}
	return ""
}

// canonical is v as canonical JSON: keys sorted, no spaces, so equal
// identities are equal strings (docs/architecture.md, "Storage").
func canonical(v map[string]any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// Hosts that name a service, without "www.".
var (
	civitaiHosts = []string{"civitai.com", "civitai.red"}
	hfHosts      = []string{"huggingface.co", "hf.co"}
	msHosts      = []string{"modelscope.cn", "modelscope.ai"}
)

func hostOf(u *url.URL) string {
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

func isHost(host string, hosts []string) bool {
	for _, h := range hosts {
		if host == h {
			return true
		}
	}
	return false
}

// bareRepo is "org/name" on a line of its own: a Hugging Face repository.
var bareRepo = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,95}/[A-Za-z0-9_.-]{1,96}$`)

// BareRepo reports whether link is an "org/name" with no host, which ParseRef
// reads as a Hugging Face repository. A relative path reads the same
// ("loras/a.safetensors"), so a caller that takes addresses only refuses it.
func BareRepo(link string) bool {
	link = strings.TrimSpace(link)
	host, _, _ := strings.Cut(link, "/")
	return bareRepo.MatchString(link) && !strings.Contains(host, ".")
}

// ParseRef reads a link the person gave into what it names, for its service,
// without asking anyone: Civitai and its AIR URNs, Hugging Face (with a bare
// "org/name"), ModelScope, and any other link as a direct one. A link to a
// service in a form it doesn't have is refused, never guessed at.
func ParseRef(link string) (Ref, error) {
	link = strings.TrimSpace(link)
	if len(link) > maxLink {
		return Ref{}, notLink()
	}
	if strings.HasPrefix(strings.ToLower(link), "urn:air:") {
		return parseAIR(link)
	}
	if !strings.Contains(link, "://") {
		host, _, _ := strings.Cut(link, "/")
		host = strings.TrimPrefix(strings.ToLower(host), "www.")
		switch {
		case isHost(host, civitaiHosts) || isHost(host, hfHosts) || isHost(host, msHosts):
			link = "https://" + link // "with or without a scheme"
		case BareRepo(link):
			return Ref{Service: HuggingFace, Repo: RepoRef{Type: "model", ID: link, Revision: hfBranch, Folder: true}}, nil
		}
	}
	u, err := Parse(link)
	if err != nil {
		return Ref{}, err
	}
	switch host := hostOf(u); {
	case isHost(host, civitaiHosts):
		return parseCivitai(u)
	case isHost(host, hfHosts):
		return parseHF(u)
	case isHost(host, msHosts):
		return parseModelScope(u)
	}
	return Ref{Service: Direct, URL: u}, nil
}

// ParseAs reads u as a link of service, whatever its host, so a service
// tested against a local server reads its own links there.
func ParseAs(service string, u *url.URL) (Ref, error) {
	switch service {
	case Civitai:
		return parseCivitai(u)
	case HuggingFace:
		return parseHF(u)
	case ModelScope:
		return parseModelScope(u)
	}
	return Ref{Service: Direct, URL: u}, nil
}

func notLink() error {
	return apperr.Invalidf("url", "That isn't a link Model Grimoire can use.")
}

// badLink refuses a link to a service in a form Model Grimoire doesn't know.
func badLink(service string) error {
	return apperr.Invalidf("url", "That isn't a link to a model, file or folder on %s.", service)
}

// id reads a numeric id; anything else is a bad link, never a guess.
func id(s string) (int64, bool) {
	if s == "" || len(s) > 18 || strings.TrimLeft(s, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil && n > 0
}

// segments splits a link's path into its parts, each decoded, without the
// empty ones that leading, trailing or doubled slashes leave.
func segments(u *url.URL) []string {
	var out []string
	// Split as written, then each part decoded: a revision's escaped
	// slash (feature%2Fx) is part of its name, not a separator.
	for s := range strings.SplitSeq(u.EscapedPath(), "/") {
		if s == "" {
			continue
		}
		if d, err := url.PathUnescape(s); err == nil {
			s = d
		}
		out = append(out, s)
	}
	return out
}

// parseCivitai reads /models/<id>[/slug][?modelVersionId=][&fileId=],
// /model-versions/<id> and /api/download/models/<version>[?fileId=|type=&format=&size=&fp=].
func parseCivitai(u *url.URL) (Ref, error) {
	seg, q := segments(u), u.Query()
	bad := badLink("Civitai")
	var c CivitaiRef
	var ok bool
	optional := func(name string) (int64, bool) {
		if !q.Has(name) {
			return 0, true
		}
		return id(q.Get(name))
	}
	switch {
	case len(seg) >= 2 && len(seg) <= 3 && seg[0] == "models":
		if c.Model, ok = id(seg[1]); !ok {
			return Ref{}, bad
		}
		if c.Version, ok = optional("modelVersionId"); !ok {
			return Ref{}, bad
		}
		if c.File, ok = optional("fileId"); !ok {
			return Ref{}, bad
		}
	case len(seg) == 2 && seg[0] == "model-versions":
		if c.Version, ok = id(seg[1]); !ok {
			return Ref{}, bad
		}
	case len(seg) == 4 && seg[0] == "api" && seg[1] == "download" && seg[2] == "models":
		if c.Version, ok = id(seg[3]); !ok {
			return Ref{}, bad
		}
		if c.File, ok = optional("fileId"); !ok {
			return Ref{}, bad
		}
		c.Type, c.Format, c.Size, c.FP = q.Get("type"), q.Get("format"), q.Get("size"), q.Get("fp")
		for _, v := range []string{c.Type, c.Format, c.Size, c.FP} {
			if len(v) > 40 {
				return Ref{}, bad
			}
		}
	default:
		return Ref{}, bad
	}
	return Ref{Service: Civitai, Civitai: c}, nil
}

// parseAIR reads urn:air:<eco>:<type>:civitai:<model>[@<version>].
func parseAIR(s string) (Ref, error) {
	bad := apperr.Invalidf("url", "Model Grimoire can't read that AIR. An AIR looks like urn:air:sdxl:lora:civitai:328553@368189.")
	parts := strings.Split(s, ":")
	if len(parts) != 6 || parts[2] == "" || parts[3] == "" {
		return Ref{}, bad
	}
	if !strings.EqualFold(parts[4], Civitai) {
		return Ref{}, apperr.Invalidf("url", "Model Grimoire can read AIRs from Civitai only.")
	}
	model, version, hasVersion := strings.Cut(parts[5], "@")
	var c CivitaiRef
	var ok bool
	if c.Model, ok = id(model); !ok {
		return Ref{}, bad
	}
	if hasVersion {
		if c.Version, ok = id(version); !ok {
			return Ref{}, bad
		}
	}
	return Ref{Service: Civitai, Civitai: c}, nil
}

// quant is a GGUF quantisation as hf.co/org/name:QUANT names it.
var quant = regexp.MustCompile(`^[A-Za-z0-9_]{1,24}$`)

// parseHF reads [datasets/|spaces/]org/name[:QUANT] and
// org/name/{blob,resolve,tree,raw}/<revision>[/<path>], where a revision may be
// refs/pr/N.
func parseHF(u *url.URL) (Ref, error) {
	seg := segments(u)
	bad := badLink("Hugging Face")
	r := RepoRef{Type: "model", Revision: hfBranch}
	if len(seg) > 0 && (seg[0] == "datasets" || seg[0] == "spaces") {
		r.Type = strings.TrimSuffix(seg[0], "s")
		seg = seg[1:]
	}
	if len(seg) < 2 {
		return Ref{}, bad
	}
	name, q, hasQuant := strings.Cut(seg[1], ":")
	r.ID = seg[0] + "/" + name
	if !bareRepo.MatchString(r.ID) || reservedHF[seg[0]] {
		return Ref{}, bad
	}
	if hasQuant {
		if len(seg) != 2 || r.Type != "model" || !quant.MatchString(q) {
			return Ref{}, bad
		}
		r.Quant = q
	}
	rest := seg[2:]
	if len(rest) == 0 {
		r.Folder = true
		return Ref{Service: HuggingFace, Repo: r}, nil
	}
	kind := rest[0]
	if kind != "blob" && kind != "resolve" && kind != "tree" && kind != "raw" || len(rest) < 2 {
		return Ref{}, bad
	}
	rest = rest[1:]
	r.Revision = rest[0]
	if len(rest) >= 3 && rest[0] == "refs" && rest[1] == "pr" {
		if _, ok := id(rest[2]); !ok {
			return Ref{}, bad
		}
		r.Revision, rest = "refs/pr/"+rest[2], rest[2:]
	}
	r.Path = strings.Join(rest[1:], "/")
	r.Folder = kind == "tree"
	if !r.Folder && r.Path == "" || !RepoPath(r.Revision) || r.Path != "" && !RepoPath(r.Path) {
		return Ref{}, bad
	}
	return Ref{Service: HuggingFace, Repo: r}, nil
}

// reservedHF are first parts of a Hugging Face path that name its own pages,
// never an owner.
var reservedHF = map[string]bool{"api": true, "docs": true, "models": true, "settings": true, "login": true,
	"join": true, "blog": true, "papers": true, "collections": true, "organizations": true, "pricing": true}

// RepoPath checks a path in a repository, from a link or a service's answer,
// part by part: no empty, "." or ".." part, no backslash or control character
// (docs/security.md, "Files on disk").
func RepoPath(p string) bool {
	if p == "" || len(p) > 1024 || strings.ContainsFunc(p, func(r rune) bool { return r < ' ' || r == 0x7f || r == '\\' }) {
		return false
	}
	for s := range strings.SplitSeq(p, "/") {
		if s == "" || s == "." || s == ".." {
			return false
		}
	}
	return true
}

// parseModelScope reads /models/org/name[/summary|/files],
// /models/org/name/{file/view,resolve}/<revision>/<path> and
// /api/v1/models/org/name/repo?Revision=&FilePath=.
func parseModelScope(u *url.URL) (Ref, error) {
	seg := segments(u)
	bad := badLink("ModelScope")
	r := RepoRef{Type: "model", Revision: msBranch}
	if len(seg) == 6 && seg[0] == "api" && seg[1] == "v1" && seg[2] == "models" && seg[5] == "repo" {
		q := u.Query()
		r.ID = seg[3] + "/" + seg[4]
		if v := q.Get("Revision"); v != "" {
			r.Revision = v
		}
		r.Path = strings.TrimPrefix(q.Get("FilePath"), "/")
		if !bareRepo.MatchString(r.ID) || !RepoPath(r.Revision) || !RepoPath(r.Path) {
			return Ref{}, bad
		}
		return Ref{Service: ModelScope, Repo: r}, nil
	}
	if len(seg) < 3 || seg[0] != "models" {
		return Ref{}, bad
	}
	r.ID = seg[1] + "/" + seg[2]
	if !bareRepo.MatchString(r.ID) {
		return Ref{}, bad
	}
	rest := seg[3:]
	switch {
	case len(rest) == 0, len(rest) == 1 && (rest[0] == "summary" || rest[0] == "files"):
		r.Folder = true
		return Ref{Service: ModelScope, Repo: r}, nil
	case len(rest) >= 3 && rest[0] == "resolve":
		rest = rest[1:]
	case len(rest) >= 4 && rest[0] == "file" && rest[1] == "view":
		rest = rest[2:]
	default:
		return Ref{}, bad
	}
	r.Revision, r.Path = rest[0], strings.Join(rest[1:], "/")
	if !RepoPath(r.Revision) || !RepoPath(r.Path) {
		return Ref{}, bad
	}
	return Ref{Service: ModelScope, Repo: r}, nil
}

// AddLink reads the link out of modelgrimoire://add?url=<link>, which the
// Add dialog only shows (docs/spec.md, § 3 "Inputs"); ok is false for
// anything else, and for a "link" with spaces or control characters, which
// no link has.
func AddLink(s string) (link string, ok bool) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || !strings.EqualFold(u.Scheme, "modelgrimoire") {
		return "", false
	}
	// modelgrimoire://add?… has "add" as its host; modelgrimoire:add?… as opaque.
	if what := u.Host + u.Opaque + strings.Trim(u.Path, "/"); !strings.EqualFold(what, "add") {
		return "", false
	}
	link = strings.TrimSpace(u.Query().Get("url"))
	if strings.ContainsFunc(link, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		return "", false
	}
	return link, link != "" && len(link) <= maxLink
}

// starts are what a link in text begins with.
var starts = []string{"https://", "http://", "urn:air:", "modelgrimoire:"}

// Found is a link found in text: on which line (from 1), the service it
// names ("" when it can't be read), and its key, which is the same for two
// links naming one thing.
type Found struct {
	Link    string `json:"url"`
	Line    int    `json:"line"`
	Service string `json:"service"`
	Key     string `json:"key"`
}

// Find picks the links out of pasted or dropped text, in order: anything that
// starts like a link, a service's host without a scheme, or an "org/name" on
// a line of its own. Trailing punctuation is stripped, and duplicates go: two
// links naming the same thing (as Key says) count once. A link that can't be
// read stays in, so the person sees why.
func Find(text string) []Found {
	var out []Found
	seen := map[string]bool{}
	n := 0
	add := func(link string) {
		f := Found{Link: link, Line: n, Key: link}
		if r, err := ParseRef(link); err == nil {
			f.Key, f.Service = r.Key(), r.Service
		}
		if !seen[f.Key] {
			seen[f.Key] = true
			out = append(out, f)
		}
	}
	for line := range strings.Lines(text) {
		n++
		line = strings.TrimSpace(line)
		if bareRepo.MatchString(line) && !strings.Contains(strings.SplitN(line, "/", 2)[0], ".") {
			add(line)
			continue
		}
		for _, word := range strings.FieldsFunc(line, func(r rune) bool {
			return r <= ' ' || r == '"' || r == '<' || r == '>' || r == '`' || r == '\'' || r == '|'
		}) {
			link := linkIn(word)
			if inner, ok := AddLink(link); ok {
				link = inner // the link a modelgrimoire:// link carries is shown like any other
			}
			if link != "" {
				add(link)
			}
		}
	}
	return out
}

// linkIn is the link that starts somewhere in word, trimmed of what follows
// a link in prose; "" when there is none.
func linkIn(word string) string {
	lower := asciiLower(word)
	at := -1
	for _, s := range starts {
		if i := strings.Index(lower, s); i >= 0 && (at < 0 || i < at) {
			at = i
		}
	}
	if at < 0 {
		for _, hosts := range [][]string{civitaiHosts, hfHosts, msHosts} {
			for _, h := range hosts {
				for _, p := range []string{h + "/", "www." + h + "/"} {
					if i := strings.Index(lower, p); i >= 0 && (i == 0 || !hostRune(rune(lower[i-1]))) && (at < 0 || i < at) {
						at = i
					}
				}
			}
		}
	}
	if at < 0 {
		return ""
	}
	link := word[at:]
	for link != "" {
		last := link[len(link)-1]
		switch {
		case strings.IndexByte(".,;:!?*", last) >= 0:
		case last == ')' && strings.Count(link, "(") < strings.Count(link, ")"),
			last == ']' && strings.Count(link, "[") < strings.Count(link, "]"),
			last == '}' && strings.Count(link, "{") < strings.Count(link, "}"):
		default:
			return link
		}
		link = link[:len(link)-1]
	}
	return ""
}

// asciiLower lowers ASCII letters only, so indexes into it are indexes into s
// (strings.ToLower may change the length of text that isn't valid UTF-8).
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

func hostRune(r rune) bool {
	return r == '.' || r == '-' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9'
}
