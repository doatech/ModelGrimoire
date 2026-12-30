// Package civitai is the service for Civitai models, versions and files
// (docs/spec.md, § 5 "Civitai").
//
// Every request goes to the site in settings (civitai.com or its mirror
// civitai.red), whatever host the link named: a file's identity is its
// version and file id, so the two hosts are one. A file's bytes come from a
// signed CDN link the download endpoint redirects to; the key goes to Civitai
// and never to the CDN.
package civitai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/classify"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/polite"
	"github.com/doatech/modelgrimoire/internal/safepath"
	"github.com/doatech/modelgrimoire/internal/source"
)

// Options are where the service is and how it signs in.
type Options struct {
	Site  func() string // "civitai.com" or "civitai.red", from settings
	Base  string        // tests: the test server's origin, in place of the site
	Token func() string // the API key in force, "" for none
	Pacer *polite.Pacer
	Local bool // tests: Base is on this machine
}

// Service resolves Civitai links.
type Service struct {
	api   httpx.Doer // follows redirects, checked hop by hop (httpx.NewAPI)
	files httpx.Doer // returns redirects, followed by hand (httpx.NewTransfer)
	opts  Options
	now   func() time.Time
}

// New returns the service, asking its API through api and its downloads
// through files, both paced by opts.Pacer.
func New(api, files httpx.Doer, opts Options) *Service {
	if opts.Site == nil {
		opts.Site = func() string { return "civitai.com" }
	}
	if opts.Token == nil {
		opts.Token = func() string { return "" }
	}
	s := &Service{api: api, files: files, opts: opts, now: time.Now}
	if opts.Pacer != nil {
		s.api = opts.Pacer.Client(source.Civitai, s.Owns, api)
		s.files = opts.Pacer.Client(source.Civitai, s.Owns, files)
	}
	return s
}

func (*Service) Name() string { return source.Civitai }

// base is where requests go now.
func (s *Service) base() *url.URL {
	raw := s.opts.Base
	if raw == "" {
		raw = "https://" + s.opts.Site()
	}
	u, err := url.Parse(raw)
	if err != nil {
		panic("civitai: a bad base: " + raw)
	}
	return u
}

// Owns says whether u is Civitai's own (either site, or the test server),
// where the key goes and requests are paced; its CDN is neither.
func (s *Service) Owns(u *url.URL) bool {
	if s.opts.Base != "" {
		b := s.base()
		return strings.EqualFold(u.Scheme, b.Scheme) && strings.EqualFold(u.Host, b.Host)
	}
	h := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	return u.Scheme == "https" && (h == "civitai.com" || h == "civitai.red")
}

func (s *Service) allow(ctx context.Context) context.Context {
	if s.opts.Local {
		return httpx.AllowLocal(ctx)
	}
	return ctx
}

// ref reads a link of this service's, on the test server's host too.
func (s *Service) ref(link string) (source.CivitaiRef, error) {
	var r source.Ref
	var err error
	if u, perr := source.Parse(link); perr == nil && s.opts.Base != "" && s.Owns(u) {
		r, err = source.ParseAs(source.Civitai, u)
	} else if r, err = source.ParseRef(link); err == nil && r.Service != source.Civitai {
		err = apperr.Invalidf("url", "That isn't a Civitai link.")
	}
	return r.Civitai, err
}

// fileLink is a file's own link: the download endpoint with its file id.
func (s *Service) fileLink(version, file int64) string {
	return s.base().String() + "/api/download/models/" + strconv.FormatInt(version, 10) + "?fileId=" + strconv.FormatInt(file, 10)
}

// page is a version's page on the site in settings.
func (s *Service) page(model, version int64) string {
	p := s.base().String() + "/models/" + strconv.FormatInt(model, 10)
	if version != 0 {
		p += "?modelVersionId=" + strconv.FormatInt(version, 10)
	}
	return p
}

// send asks c for u, with the key when u is Civitai's own, and says whether
// the key went.
func (s *Service) send(ctx context.Context, c httpx.Doer, method string, u *url.URL, header http.Header) (*http.Response, bool, error) {
	req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		return nil, false, apperr.Wrap(err, apperr.Internal, "The link couldn't be made into a request.")
	}
	for k, v := range header {
		req.Header[k] = v
	}
	key := ""
	if s.Owns(u) {
		key = s.opts.Token()
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, false, source.RequestError(ctx, err)
	}
	return resp, key != "", nil
}

// The API's answers, the parts read here.
type (
	version struct {
		ID          int64           `json:"id"`
		ModelID     int64           `json:"modelId"`
		Name        string          `json:"name"`
		BaseModel   string          `json:"baseModel"`
		Published   string          `json:"publishedAt"`
		Words       []string        `json:"trainedWords"`
		Description string          `json:"description"`
		Available   string          `json:"availability"`
		EarlyUntil  string          `json:"earlyAccessEndsAt"`
		EarlyConfig json.RawMessage `json:"earlyAccessConfig"`
		PaidAccess  json.RawMessage `json:"paidAccess"`
		Usage       string          `json:"usageControl"`
		Model       struct {
			Name string `json:"name"`
			Type string `json:"type"`
			NSFW bool   `json:"nsfw"`
		} `json:"model"`
		Files  []file  `json:"files"`
		Images []image `json:"images"`
	}
	file struct {
		ID       int64   `json:"id"`
		Name     string  `json:"name"`
		SizeKB   float64 `json:"sizeKB"`
		Type     string  `json:"type"`
		Primary  bool    `json:"primary"`
		Metadata struct {
			FP     string `json:"fp"`
			Size   string `json:"size"`
			Format string `json:"format"`
		} `json:"metadata"`
		Hashes map[string]string `json:"hashes"`
	}
	image struct {
		URL   string          `json:"url"`
		Type  string          `json:"type"`
		NSFW  int             `json:"nsfwLevel"`
		Meta  json.RawMessage `json:"meta"`
		Width int             `json:"width"`
	}
	model struct {
		ID          int64  `json:"id"`
		Name        string `json:"name"`
		Type        string `json:"type"`
		NSFW        bool   `json:"nsfw"`
		Description string `json:"description"`
		Creator     struct {
			Username string `json:"username"`
		} `json:"creator"`
		Versions []struct {
			ID int64 `json:"id"`
		} `json:"modelVersions"`
	}
)

// get reads one of the API's answers into v, and answers its bytes.
func (s *Service) get(ctx context.Context, p string, v any) ([]byte, error) {
	u := s.base().JoinPath(strings.Split(p, "/")...)
	resp, sent, err := s.send(ctx, s.api, http.MethodGet, u, http.Header{"Accept": {"application/json"}})
	if err != nil {
		return nil, err
	}
	defer source.Close(resp)
	if resp.StatusCode != http.StatusOK {
		return nil, s.refused(ctx, resp, sent, 0, 0)
	}
	var raw json.RawMessage
	if err := source.ReadJSON(resp, &raw); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return nil, apperr.Wrap(err, apperr.ServiceError, "Civitai's response couldn't be read.")
	}
	return raw, nil
}

// MaxModels is how many models one Versions call asks about.
const MaxModels = 100

// maxPictures is how many of a version's sample pictures are kept.
const maxPictures = 100

// Versions lists the versions of up to MaxModels models as Civitai lists
// them now, newest first, in one request (/api/v1/models?ids=…), for update
// checks. A model Civitai no longer lists is missing from the answer.
func (s *Service) Versions(ctx context.Context, models []int64) (map[int64][]source.ModelVersion, error) {
	out := map[int64][]source.ModelVersion{}
	if len(models) == 0 {
		return out, nil
	}
	if len(models) > MaxModels {
		return nil, apperr.Invalidf("ids", "Civitai can be asked about at most %d models at a time.", MaxModels)
	}
	ids := make([]string, len(models))
	for i, m := range models {
		ids[i] = strconv.FormatInt(m, 10)
	}
	var answer struct {
		Items []struct {
			ID       int64 `json:"id"`
			Versions []struct {
				ID        int64  `json:"id"`
				Name      string `json:"name"`
				BaseModel string `json:"baseModel"`
			} `json:"modelVersions"`
		} `json:"items"`
	}
	if err := s.models(ctx, url.Values{"ids": {strings.Join(ids, ",")}, "limit": {strconv.Itoa(MaxModels)}, "nsfw": {"true"}}, &answer); err != nil {
		return nil, err
	}
	asked := map[int64]bool{}
	for _, m := range models {
		asked[m] = true
	}
	for _, m := range answer.Items {
		if !asked[m.ID] { // only what was asked: the answer is outside content
			continue
		}
		list := []source.ModelVersion{}
		for _, v := range m.Versions {
			if v.ID > 0 {
				list = append(list, source.ModelVersion{ID: v.ID, Name: source.Label(v.Name), Base: source.Label(v.BaseModel), Link: s.page(m.ID, v.ID)})
			}
		}
		out[m.ID] = list
	}
	return out, nil
}

// models reads the API's list of models (/api/v1/models?…) into v.
func (s *Service) models(ctx context.Context, q url.Values, v any) error {
	u := s.base().JoinPath("api", "v1", "models")
	u.RawQuery = q.Encode()
	resp, sent, err := s.send(s.allow(ctx), s.api, http.MethodGet, u, http.Header{"Accept": {"application/json"}})
	if err != nil {
		return err
	}
	defer source.Close(resp)
	if resp.StatusCode != http.StatusOK {
		return s.refused(ctx, resp, sent, 0, 0)
	}
	return source.ReadJSON(resp, v)
}

// hashKey is the name Civitai gives a hash it keeps, by its length in hex:
// a SHA256; an AutoV1 (the 64 KiB at 1 MiB, its first 8 hex); an AutoV2 (the
// SHA256's first 10 hex, A1111's Model hash); an AutoV3 (12 hex of a
// safetensors file's tensors, A1111's Lora hashes).
var hashKey = map[int]string{64: "SHA256", 8: "AutoV1", 10: "AutoV2", 12: "AutoV3"}

// ByHash looks a file up by its SHA256, or a short hash Civitai keeps (for
// identify, which proves an AutoV1 match with a full hash: 8 hex of a slice
// of the file name many files; for a workflow's missing models, whose short
// hashes are all a picture keeps): the version it is of, described as Resolve describes it, and
// the file itself, with the SHA256 Civitai has for it. An error matching
// source.CodeGone says Civitai knows no file by that hash.
func (s *Service) ByHash(ctx context.Context, hash string) (source.Known, error) {
	key := hashKey[len(hash)]
	if key == "" || strings.Trim(strings.ToLower(hash), "0123456789abcdef") != "" {
		return source.Known{}, apperr.Invalidf("hash", "That isn't a hash Civitai keeps.")
	}
	ctx = s.allow(ctx)
	var v version
	raw, err := s.get(ctx, "api/v1/model-versions/by-hash/"+strings.ToUpper(hash), &v)
	if err != nil {
		return source.Known{}, err
	}
	var m model
	if v.ModelID > 0 {
		if _, err := s.get(ctx, "api/v1/models/"+strconv.FormatInt(v.ModelID, 10), &m); err != nil && !apperr.Is(err, source.CodeGone) {
			return source.Known{}, err
		}
	}
	files, _ := s.list(v, source.CivitaiRef{})
	for i, f := range v.Files {
		if strings.EqualFold(f.Hashes[key], hash) {
			r := source.Resolved{Source: source.Civitai, Link: files[i].Link, Title: title(v.Model.Name, v.Name), Files: files, About: s.about(v, m, raw)}
			return source.Known{Resolved: r, File: files[i]}, nil
		}
	}
	return source.Known{}, apperr.New(source.CodeGone, "Civitai has no file with that hash.")
}

// Search finds models by a name, for the pages identify offers when no
// service knows a file's hash: at most 3, each its page and name.
func (s *Service) Search(ctx context.Context, name string) ([]source.Page, error) {
	var answer struct {
		Items []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"items"`
	}
	if err := s.models(ctx, url.Values{"query": {name}, "limit": {"3"}, "nsfw": {"true"}}, &answer); err != nil {
		return nil, err
	}
	out := []source.Page{}
	for _, m := range answer.Items[:min(3, len(answer.Items))] {
		if m.ID > 0 {
			out = append(out, source.Page{Title: source.Label(m.Name) + " on Civitai", URL: s.page(m.ID, 0)})
		}
	}
	return out, nil
}

// Browse finds models by words, the most downloaded first, for the add
// box's Search tab: each its page, what it is and how much it is used.
func (s *Service) Browse(ctx context.Context, text string) ([]source.Hit, error) {
	var answer struct {
		Items []struct {
			model
			Stats struct {
				Downloads int64 `json:"downloadCount"`
				Likes     int64 `json:"thumbsUpCount"`
			} `json:"stats"`
			Latest []struct {
				Base string `json:"baseModel"`
			} `json:"modelVersions"`
		} `json:"items"`
	}
	q := url.Values{"query": {text}, "limit": {strconv.Itoa(source.MaxHits)}, "nsfw": {"true"}, "sort": {"Most Downloaded"}}
	if err := s.models(ctx, q, &answer); err != nil {
		return nil, err
	}
	out := []source.Hit{}
	for _, m := range answer.Items[:min(source.MaxHits, len(answer.Items))] {
		if m.ID <= 0 {
			continue
		}
		h := source.Hit{URL: s.page(m.ID, 0), Title: source.Label(m.Name), By: source.Label(m.Creator.Username), Kind: KindOf(m.Type),
			Downloads: max(m.Stats.Downloads, 0), Likes: max(m.Stats.Likes, 0), Adult: m.NSFW}
		if len(m.Latest) > 0 {
			// Folded as the library names a base: "SDXL 1.0" is SDXL there.
			h.Base = classify.FoldBase(source.Label(m.Latest[0].Base))
		}
		out = append(out, h)
	}
	return out, nil
}

// ModelOf answers the model a version is of (/api/v1/model-versions/…), for
// a file whose record names only its version; 0 with an error matching
// source.CodeGone when Civitai has no such version.
func (s *Service) ModelOf(ctx context.Context, versionID int64) (int64, error) {
	var v version
	if _, err := s.get(s.allow(ctx), "api/v1/model-versions/"+strconv.FormatInt(versionID, 10), &v); err != nil {
		return 0, err
	}
	if v.ModelID <= 0 {
		return 0, apperr.New(apperr.ServiceError, "Civitai's response doesn't name a model.")
	}
	return v.ModelID, nil
}

// Resolve finds the version a link names (a model's newest when it names
// none), lists its files with the one to start with ticked, and describes it.
func (s *Service) Resolve(ctx context.Context, link string) (source.Resolved, error) {
	ctx = s.allow(ctx)
	ref, err := s.ref(link)
	if err != nil {
		return source.Resolved{}, err
	}
	var m model
	if ref.Version == 0 {
		if _, err := s.get(ctx, "api/v1/models/"+strconv.FormatInt(ref.Model, 10), &m); err != nil {
			return source.Resolved{}, err
		}
		if len(m.Versions) == 0 {
			return source.Resolved{}, apperr.New(source.CodeGone, source.Label(m.Name)+" has no versions on Civitai.")
		}
		ref.Version = m.Versions[0].ID // newest first
	}
	var v version
	raw, err := s.get(ctx, "api/v1/model-versions/"+strconv.FormatInt(ref.Version, 10), &v)
	if err != nil {
		return source.Resolved{}, err
	}
	if m.ID == 0 {
		// The version doesn't name its author: the model does.
		if _, err := s.get(ctx, "api/v1/models/"+strconv.FormatInt(v.ModelID, 10), &m); err != nil {
			return source.Resolved{}, err
		}
	}
	if v.Usage != "" && v.Usage != "Download" {
		return source.Resolved{}, &apperr.Error{Code: source.CodeSiteOnly, Link: s.page(v.ModelID, v.ID),
			Message: "Civitai doesn't offer this version for download. It can be used only on Civitai's site."}
	}
	files, named := s.list(v, ref)
	if len(files) == 0 {
		return source.Resolved{}, apperr.New(source.CodeGone, "This version has no files on Civitai.")
	}
	return source.Resolved{Source: source.Civitai, Link: link, Title: title(v.Model.Name, v.Name), Files: files,
		About: s.about(v, m, raw), Chosen: named}, nil
}

// title is a version's name with its model's: "Moonlit Lake v3.0". A model
// named with its version already ("RealVisXL V5.0", version "V5.0
// Lightning") doesn't say it twice: "RealVisXL V5.0 Lightning".
func title(model, ver string) string {
	m := strings.Fields(model)
	if v := strings.Fields(ver); len(m) > 1 && len(v) > 0 && strings.EqualFold(m[len(m)-1], v[0]) {
		model = strings.Join(m[:len(m)-1], " ")
	}
	return strings.TrimSpace(model + " " + ver)
}

// list is a version's files, named so none collide, with the one to start
// with ticked: the one the link names, else the primary one, a safetensors
// before a pickle. named says whether the link named it.
func (s *Service) list(v version, ref source.CivitaiRef) (out []source.File, named bool) {
	kind := KindOf(v.Model.Type)
	names := Names(v.Files)
	out = make([]source.File, 0, len(v.Files))
	for i, f := range v.Files {
		sf := source.File{
			Identity: source.CivitaiIdentity(v.ID, f.ID),
			Link:     s.fileLink(v.ID, f.ID),
			Name:     names[i],
			Size:     int64(math.Round(f.SizeKB * 1024)),
			Ranges:   true,
			Host:     s.base().Hostname(),
			Local:    s.opts.Local,
			Variant:  variant(f),
			Primary:  f.Primary,
			Pickle:   f.Metadata.Format == "PickleTensor" || classify.PickleName(f.Name),
		}
		if h := strings.ToLower(f.Hashes["SHA256"]); len(h) == 64 && strings.Trim(h, "0123456789abcdef") == "" {
			sf.SHA256 = h
		}
		switch f.Type {
		case "Model", "Pruned Model":
			sf.ServiceKind = kind
		case "VAE":
			sf.ServiceKind = "vae"
		}
		out = append(out, sf)
	}
	pick := -1
	named = ref.File != 0 || ref.Type != "" || ref.Format != "" || ref.Size != "" || ref.FP != ""
	for i, f := range v.Files {
		switch {
		case ref.File != 0:
			if f.ID == ref.File {
				pick = i
			}
		case ref.Type != "" || ref.Format != "" || ref.Size != "" || ref.FP != "":
			if (ref.Type == "" || strings.EqualFold(ref.Type, f.Type)) && (ref.Format == "" || strings.EqualFold(ref.Format, f.Metadata.Format)) &&
				(ref.Size == "" || strings.EqualFold(ref.Size, f.Metadata.Size)) && (ref.FP == "" || strings.EqualFold(ref.FP, f.Metadata.FP)) && pick < 0 {
				pick = i
			}
		case f.Primary:
			pick = i
		}
	}
	if pick < 0 && ref.File == 0 && len(out) > 0 {
		pick = 0
	}
	// safetensors beats a pickle, unless the link asked for the pickle: the
	// same file as safetensors, if there is one.
	if pick >= 0 && !named && out[pick].Pickle {
		for i, f := range v.Files {
			p := v.Files[pick]
			if !out[i].Pickle && f.Type == p.Type && f.Metadata.FP == p.Metadata.FP && f.Metadata.Size == p.Metadata.Size {
				pick = i
				break
			}
		}
	}
	if pick >= 0 {
		out[pick].Picked = true
	}
	return out, named
}

// formats names Civitai's formats as people know them.
var formats = map[string]string{"SafeTensor": "safetensors", "PickleTensor": "pickle", "GGUF": "gguf", "Diffusers": "diffusers", "ONNX": "onnx"}

// variant is how a file differs from the version's others: its precision,
// size and format.
func variant(f file) string {
	var parts []string
	for _, p := range []string{f.Metadata.FP, f.Metadata.Size, formatName(f.Metadata.Format)} {
		if p != "" && !strings.EqualFold(p, "other") {
			parts = append(parts, strings.ToLower(p))
		}
	}
	return strings.Join(parts, " · ")
}

func formatName(f string) string {
	if n, ok := formats[f]; ok {
		return n
	}
	return f
}

// Names are a version's file names, made safe and kept apart (docs/spec.md,
// § 5 "Civitai"): names that collide get the precision, size or format that
// tells them apart before the extension (model.fp16.safetensors); names that
// still collide, the file id.
func Names(files []file) []string {
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = safepath.CleanName(path.Base(strings.ReplaceAll(f.Name, `\`, "/")))
	}
	groups := map[string][]int{}
	for i, n := range names {
		groups[strings.ToLower(n)] = append(groups[strings.ToLower(n)], i)
	}
	for _, g := range groups {
		if len(g) < 2 {
			continue
		}
		for _, attr := range []func(file) string{
			func(f file) string { return f.Metadata.FP },
			func(f file) string { return f.Metadata.Size },
			func(f file) string { return formatName(f.Metadata.Format) },
		} {
			seen := map[string]bool{}
			for _, i := range g {
				seen[strings.ToLower(attr(files[i]))] = true
			}
			if len(seen) < 2 {
				continue // the same for all of them: it tells nothing apart
			}
			for _, i := range g {
				if a := strings.ToLower(attr(files[i])); a != "" {
					names[i] = insert(names[i], a)
				}
			}
			break
		}
	}
	taken := map[string]int{}
	for _, n := range names {
		taken[strings.ToLower(n)]++
	}
	for i, n := range names {
		if taken[strings.ToLower(n)] > 1 {
			names[i] = insert(n, strconv.FormatInt(files[i].ID, 10))
		}
	}
	return names
}

// insert puts part before a name's extension: model.safetensors, fp16 →
// model.fp16.safetensors.
func insert(name, part string) string {
	ext := path.Ext(name)
	return safepath.CleanName(strings.TrimSuffix(name, ext) + "." + part + ext)
}

// kinds maps Civitai's model types to kinds; the ones it has no word for
// (poses, wildcards, workflows) give none.
var kinds = map[string]string{
	"Checkpoint": "checkpoint", "TextualInversion": "embedding", "Hypernetwork": "hypernetwork",
	"LORA": "lora", "LoCon": "lora", "DoRA": "lora", "Controlnet": "controlnet", "Upscaler": "upscaler",
	"MotionModule": "motion_module", "VAE": "vae", "Detection": "detection",
}

// KindOf is the kind Civitai's model type names ("LORA" is a LoRA), or "".
func KindOf(t string) string { return kinds[t] }

// about describes a version: what the record and the Add dialog show.
func (s *Service) about(v version, m model, raw []byte) source.About {
	a := source.About{
		Page: s.page(v.ModelID, v.ID), ModelName: v.Model.Name, VersionName: v.Name, ModelID: v.ModelID, VersionID: v.ID,
		Author: m.Creator.Username, Published: v.Published, Base: v.BaseModel, Kind: KindOf(v.Model.Type),
		Triggers: []string{}, Pictures: []source.Picture{}, Adult: v.Model.NSFW || m.NSFW,
	}
	var compact bytes.Buffer
	if json.Compact(&compact, raw) == nil {
		a.Raw = compact.Bytes()
	}
	if a.ModelName == "" {
		a.ModelName = m.Name
	}
	for _, w := range v.Words {
		if w = strings.TrimSpace(w); w != "" {
			a.Triggers = append(a.Triggers, w)
		}
	}
	text := v.Description
	if strings.TrimSpace(text) == "" {
		text = m.Description
	}
	a.Text = source.PlainText(text)
	for _, im := range v.Images {
		if len(a.Pictures) == maxPictures {
			break
		}
		u, err := url.Parse(im.URL)
		if err != nil || u.Scheme != "https" {
			continue
		}
		typ := "image"
		if im.Type == "video" {
			typ = "video"
		}
		meta := im.Meta
		if len(meta) == 0 || string(meta) == "null" {
			meta = nil
		}
		// Civitai's levels: 1 for all, 2 suggestive, 4 and above adult.
		a.Pictures = append(a.Pictures, source.Picture{URL: im.URL, Type: typ, Adult: im.NSFW >= 4, Meta: meta})
	}
	a.Settings = settingsOf(v.Images)
	if s.early(v) {
		a.EarlyAccess = v.EarlyUntil
	}
	a.Paid = paid(v)
	return a
}

// settingsOf words the settings the first sample was made with, which is
// what Civitai suggests: "DPM++ SDE Karras, 28 steps, CFG 7, clip skip 2".
func settingsOf(images []image) string {
	for _, im := range images {
		var m struct {
			Sampler  string      `json:"sampler"`
			Steps    json.Number `json:"steps"`
			CFG      json.Number `json:"cfgScale"`
			ClipSkip json.Number `json:"clipSkip"`
		}
		if json.Unmarshal(im.Meta, &m) != nil {
			continue
		}
		var parts []string
		if m.Sampler != "" {
			parts = append(parts, m.Sampler)
		}
		if m.Steps != "" {
			parts = append(parts, m.Steps.String()+" steps")
		}
		if m.CFG != "" {
			parts = append(parts, "CFG "+m.CFG.String())
		}
		if m.ClipSkip != "" {
			parts = append(parts, "clip skip "+m.ClipSkip.String())
		}
		if len(parts) > 0 {
			return strings.Join(parts, ", ")
		}
	}
	return ""
}

// early says whether a version is in early access now.
func (s *Service) early(v version) bool {
	if v.Available == "EarlyAccess" {
		return true
	}
	t, err := time.Parse(time.RFC3339, v.EarlyUntil)
	return err == nil && t.After(s.now())
}

// paid says whether a version's files must be bought.
func paid(v version) bool {
	if len(v.PaidAccess) > 0 && string(v.PaidAccess) != "null" {
		return true
	}
	var c struct {
		Charge bool `json:"chargeForDownload"`
	}
	return json.Unmarshal(v.EarlyConfig, &c) == nil && c.Charge
}

// Probe asks what a file's link answers now: Civitai's download endpoint for
// a fresh link (where a refusal of access shows), then the CDN for the size
// and ranges, with GET for one byte, since the CDN refuses HEAD on its signed
// links.
func (s *Service) Probe(ctx context.Context, link string) (source.File, error) {
	ctx = s.allow(ctx)
	ref, err := s.ref(link)
	if err != nil {
		return source.File{}, err
	}
	if ref.Version == 0 || ref.File == 0 {
		return source.File{}, apperr.Invalidf("url", "That Civitai link doesn't point to a single file.")
	}
	at, err := s.locate(ctx, ref)
	if err != nil {
		return source.File{}, err
	}
	f := source.File{Identity: source.CivitaiIdentity(ref.Version, ref.File), Link: s.fileLink(ref.Version, ref.File),
		Size: -1, Host: at.Hostname(), Local: s.opts.Local}
	head, _, err := s.send(ctx, s.files, http.MethodHead, at, http.Header{"Accept-Encoding": {"identity"}})
	if err != nil {
		return f, err
	}
	source.Close(head)
	resp := head
	if head.StatusCode != http.StatusOK {
		part, _, err := s.send(ctx, s.files, http.MethodGet, at, http.Header{"Accept-Encoding": {"identity"}, "Range": {"bytes=0-0"}})
		if err != nil {
			return f, err
		}
		source.Close(part)
		resp = part
	}
	switch resp.StatusCode {
	case http.StatusOK:
		f.Size = max(resp.ContentLength, -1)
	case http.StatusPartialContent:
		f.Ranges = true
		if _, total, ok := strings.Cut(resp.Header.Get("Content-Range"), "/"); ok {
			if n, err := strconv.ParseInt(total, 10, 64); err == nil && n >= 0 {
				f.Size = n
			}
		}
	default:
		// Only Civitai itself says who may have a file; the CDN failing to
		// serve a link it was just given is a hitch that may pass.
		return f, apperr.New(apperr.ServiceError, fmt.Sprintf("Civitai's file server returned an error (HTTP %d). Model Grimoire will try again later.", resp.StatusCode))
	}
	if head.StatusCode == http.StatusOK && resp.Header.Get("Accept-Ranges") == "bytes" {
		f.Ranges = true
	}
	if e := resp.Header.Get("ETag"); e != "" && !strings.HasPrefix(e, "W/") {
		f.ETag = e
	}
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		if _, params, err := mime.ParseMediaType(cd); err == nil && params["filename"] != "" {
			f.Name = safepath.CleanName(path.Base(strings.ReplaceAll(params["filename"], `\`, "/")))
		}
	}
	return f, nil
}

// Link answers a fresh signed link to a file's bytes, each time it is asked:
// transfer renews links before they expire and after a refusal.
func (s *Service) Link(ctx context.Context, link string) (source.Link, error) {
	ctx = s.allow(ctx)
	ref, err := s.ref(link)
	if err != nil {
		return source.Link{}, err
	}
	if ref.Version == 0 || ref.File == 0 {
		return source.Link{}, apperr.Invalidf("url", "That Civitai link doesn't point to a single file.")
	}
	at, err := s.locate(ctx, ref)
	if err != nil {
		return source.Link{}, err
	}
	return source.Link{URL: at.String()}, nil
}

// locate asks the download endpoint where a file is, without following it
// there.
func (s *Service) locate(ctx context.Context, ref source.CivitaiRef) (*url.URL, error) {
	u, _ := url.Parse(s.fileLink(ref.Version, ref.File))
	resp, sent, err := s.send(ctx, s.files, http.MethodHead, u, nil)
	if err != nil {
		return nil, err
	}
	source.Close(resp)
	switch resp.StatusCode {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		next, err := u.Parse(resp.Header.Get("Location"))
		switch {
		case err != nil || resp.Header.Get("Location") == "":
			return nil, apperr.New(apperr.ServiceError, "Civitai's response couldn't be read.")
		case s.Owns(next) && strings.HasPrefix(next.Path, "/login"):
			// Civitai sends people who must sign in to its login page.
			return nil, s.keyRefused(sent)
		case next.Scheme != "https" && !s.opts.Local:
			return nil, apperr.New(apperr.ServiceError, "Civitai redirected the download to an address that isn't https://, which Model Grimoire doesn't follow.")
		}
		return next, nil
	case http.StatusOK:
		return nil, apperr.New(apperr.ServiceError, "Civitai returned a web page instead of the file. Try again later.")
	}
	return nil, s.refused(ctx, resp, sent, ref.Version, ref.File)
}

// refused says what Civitai's refusal means (docs/spec.md, § 5 "Civitai"):
// 401 asks for the key or rejects it; 403 is early access or a purchase,
// with the page; 404 is no such model, version or file.
func (s *Service) refused(ctx context.Context, resp *http.Response, sent bool, versionID, file int64) error {
	switch st := resp.StatusCode; {
	case st == http.StatusUnauthorized:
		return s.keyRefused(sent)
	case st == http.StatusForbidden:
		return s.forbidden(ctx, versionID)
	case st == http.StatusNotFound:
		what := "model or version"
		if file != 0 {
			what = "file"
		}
		return apperr.New(source.CodeGone, "Civitai can't find this "+what+". It may have been removed.")
	case st == http.StatusBadRequest:
		return &apperr.Error{Code: source.CodeBadLink, Field: "url", Message: "Civitai doesn't recognise that ID."} // final: trying again changes nothing
	case st == http.StatusTooManyRequests || st >= 500:
		return source.Busy("Civitai", st)
	}
	return apperr.New(apperr.ServiceError, fmt.Sprintf("Civitai returned an unexpected response (HTTP %d).", resp.StatusCode))
}

func (s *Service) keyRefused(sent bool) error {
	if sent {
		return &apperr.Error{Code: source.CodeTokenRejected,
			Message: "Civitai rejected your API key. It may be mistyped or revoked. Check it in Settings › Accounts, or create a new one in your Civitai account settings."}
	}
	return &apperr.Error{Code: source.CodeTokenNeeded,
		Message: "Civitai requires an API key for this model. Add one in Settings › Accounts."}
}

// forbidden words a 403: early access until a date, or a purchase, with the
// page that sells it. What it is comes from the version, asked again.
func (s *Service) forbidden(ctx context.Context, id int64) error {
	e := &apperr.Error{Code: source.CodeDenied, Message: "Civitai refused access to this file."}
	if id == 0 {
		return e
	}
	var v version
	if _, err := s.get(ctx, "api/v1/model-versions/"+strconv.FormatInt(id, 10), &v); err != nil {
		return e
	}
	e.Link = s.page(v.ModelID, v.ID)
	switch {
	case s.early(v):
		e.Code = source.CodeEarlyAccess
		e.Message = "Civitai says this is early access"
		if t, err := time.Parse(time.RFC3339, v.EarlyUntil); err == nil {
			e.Message += " until " + day(t.Local(), s.now())
		}
		e.Message += ". Get early access on the model's page, or wait for it to end."
	case paid(v):
		e.Code = source.CodePaid
		e.Message = "This file is for sale on Civitai. Buy it on the model's page, then try again."
	default:
		e.Message = "Civitai refused access to this file. The model's page on Civitai may say why."
	}
	return e
}

// day writes a date as people say it: "3 November", with the year when it
// isn't this one.
func day(t, now time.Time) string {
	if t.Year() != now.Year() {
		return t.Format("2 January 2006")
	}
	return t.Format("2 January")
}
