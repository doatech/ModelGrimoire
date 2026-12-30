package library

// The files beside a model (docs/spec.md, § 6 "Files beside a model"): our
// record, other tools' files, a same-named picture. A scan finds them in the
// listing it reads anyway, keeps a signature of their names, sizes and times,
// and reads them again only when that changes.

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash/fnv"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/layout"
	"github.com/doatech/modelgrimoire/internal/sidecar"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/source/civitai"
)

// pictureExts are the pictures a same-named picture may be.
var pictureExts = []string{".png", ".jpg", ".jpeg", ".webp", ".gif", ".avif"}

// Roles of the files beside a model.
const (
	roleRecord  = "record"
	rolePicture = "picture"
)

// besideFile is a file beside a model, as a listing gave it.
type besideFile struct {
	role  string // roleRecord, a sidecar tool, or rolePicture
	path  string
	size  int64
	mtime int64
}

// roleOf says what file name is to the model named model, both lower-cased:
// "" when it isn't one of its files.
func roleOf(model, name string) string {
	stem := strings.TrimSuffix(model, filepath.Ext(model))
	switch name {
	case model + ".json":
		return roleRecord
	case stem + ".json":
		return sidecar.A1111
	case stem + ".metadata.json":
		return sidecar.LoraManager
	case stem + ".cm-info.json":
		return sidecar.StabilityMatrix
	case stem + ".civitai.info":
		return sidecar.CivitaiInfo
	}
	for _, ext := range pictureExts {
		if name == stem+ext || name == stem+".preview"+ext {
			return rolePicture
		}
	}
	return ""
}

// signature is what a model's files beside it were: their roles, sizes and
// times, hashed. "" for none.
func signature(files []besideFile) string {
	if len(files) == 0 {
		return ""
	}
	h := fnv.New64a()
	for _, f := range files {
		h.Write([]byte(f.role + "\x00" + filepath.Base(f.path) + "\x00" + strconv.FormatInt(f.size, 10) + "\x00" + strconv.FormatInt(f.mtime, 10) + "\n"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// besideFacts is what the files beside a model say, merged: our record first
// (the service's word, and the person's), then other tools' files in the
// order of sidecarOrder, each filling what the ones before left empty.
type besideFacts struct {
	sig         string
	hasRecord   bool
	hasPreview  bool
	identity    string // our record's, rebuilt (source.RecordIdentity)
	linked      string // in its place, from a record of a page linked by hand: never proof of the file
	linkedFile  string // that page's file's name
	source      string
	site        string // the host of the page our record names; other tools' files name none
	title       string
	version     string
	triggers    []string
	note        string // the person's, from our record alone
	adult       *bool  // the person's mark, from our record
	service     *bool  // the service's adult flag
	serviceKind layout.Kind
	serviceBase string // the service's, from our record
	sidecarBase string // other tools'
	personKind  layout.Kind
	sha256      string  // our record's, for a file of the size it names
	claims      []claim // Civitai identities other tools' files claim, each for a file's hash
	meta        *detailMeta
}

// claim is a Civitai identity another tool's file names for the file whose
// SHA256 is its hash: it holds only for a model with that hash.
type claim struct {
	identity, sha256 string
}

// detailMeta is what model_details.meta keeps of the service's description
// for a model's page: where it came from, and its samples.
type detailMeta struct {
	Page      string              `json:"page,omitempty"`
	About     string              `json:"about,omitempty"`
	ModelID   int64               `json:"modelId,omitempty"`
	VersionID int64               `json:"versionId,omitempty"`
	FileID    int64               `json:"fileId,omitempty"`
	Repo      string              `json:"repo,omitempty"`
	Commit    string              `json:"commit,omitempty"`
	Published string              `json:"published,omitempty"`
	Strength  *float64            `json:"strength,omitempty"`
	Settings  string              `json:"settings,omitempty"`
	Pictures  []sidecar.Preview   `json:"pictures,omitempty"`
	Tools     []string            `json:"tools,omitempty"`   // other tools' files read
	Sidecar   *sidecar.CivitaiIDs `json:"civitai,omitempty"` // Civitai ids another tool's file names, for identifying it later
	// ServiceKind is the service's reading of what the model is, shown beside
	// the header's while they disagree.
	ServiceKind string `json:"serviceKind,omitempty"`
}

// sidecarOrder is the order other tools' files fill what our record leaves
// empty: the person's own words in A1111's editor first, then the managers'
// copies of the service's, then the service's JSON itself.
var sidecarOrder = []string{sidecar.A1111, sidecar.LoraManager, sidecar.StabilityMatrix, sidecar.CivitaiInfo}

// readBesides reads the files beside a model of size bytes. A file that can't
// be read says nothing and is logged; the model stays as the rest say.
func (l *Library) readBesides(files []besideFile, size int64) besideFacts {
	b := besideFacts{sig: signature(files)}
	var others []sidecar.Other
	for _, f := range files {
		switch f.role {
		case rolePicture:
			b.hasPreview = true
			continue
		case roleRecord:
			r, err := sidecar.ReadRecord(f.path)
			if err == nil {
				b.record(r, size)
				continue
			}
			if !errors.Is(err, sidecar.ErrNotOurs) {
				l.log.Info("couldn't read a record", "file", f.path, "err", err)
				continue
			}
			// A .json of that name that isn't ours is another tool's, if it is one.
			f.role = sidecar.A1111
		}
		o, err := readOther(f)
		if err != nil {
			l.log.Info("couldn't read another tool's file beside a model", "file", f.path, "err", err)
			continue
		}
		others = append(others, o)
	}
	slices.SortStableFunc(others, func(a, c sidecar.Other) int {
		return slices.Index(sidecarOrder, a.Tool) - slices.Index(sidecarOrder, c.Tool)
	})
	for _, o := range others {
		b.other(o)
	}
	if b.meta != nil {
		b.meta.ServiceKind = string(b.serviceKind)
	}
	return b
}

func readOther(f besideFile) (sidecar.Other, error) {
	file, err := fsx.OpenRead(f.path)
	if err != nil {
		return sidecar.Other{}, err
	}
	defer file.Close()
	switch f.role {
	case sidecar.A1111:
		return sidecar.ReadA1111(file)
	case sidecar.LoraManager:
		return sidecar.ReadLoraManager(file)
	case sidecar.StabilityMatrix:
		return sidecar.ReadStabilityMatrix(file)
	}
	return sidecar.ReadCivitaiInfo(file)
}

// record takes what our record says. One with no source was made for the
// person's note and mark alone (sidecar.SetPersonal): it says nothing for the
// service, and other tools' files say that.
func (b *besideFacts) record(r sidecar.Record, size int64) {
	s := r.Source
	b.hasRecord = true
	identity := source.RecordIdentity(s.Provider, s.URL, s.VersionID, s.FileID)
	// A record that says a page was linked by hand, but names none a hand
	// link can be to (a direct link, a page with no file's ids: a record
	// changed by hand), says nothing for any service, as one with no source.
	if s.Provider == "" || s.LinkedBy != "" && !source.Linkable(identity) {
		b.note, b.adult = r.Note, r.NSFWMark
		if c := r.Classification; layout.Known(layout.Kind(c.Category)) && c.Confidence == "person" {
			b.personKind = layout.Kind(c.Category)
		}
		if r.Integrity.Size == size && validHash(r.Integrity.SHA256) {
			b.sha256 = strings.ToLower(r.Integrity.SHA256)
		}
		return
	}
	b.identity = identity
	if s.LinkedBy != "" {
		// The page's file isn't this one, whatever else the record says. Its
		// name is kept only as one an export takes (source.LinkedFile).
		b.identity, b.linked = "", identity
		if source.LinkedFile(s.LinkedFile) {
			b.linkedFile = s.LinkedFile
		}
	}
	switch s.Provider {
	case source.Civitai, source.HuggingFace, source.ModelScope, source.Direct:
		b.source = s.Provider
	}
	b.site = siteOf(s.Page)
	b.title, b.version = s.ModelName, s.VersionName
	b.triggers = r.Usage.TriggerWords
	b.note = r.Note
	b.adult = r.NSFWMark
	adult := r.Usage.NSFW
	b.service = &adult
	c := r.Classification
	if layout.Known(layout.Kind(c.Category)) && c.Confidence == "person" {
		b.personKind = layout.Kind(c.Category)
	}
	if layout.Known(layout.Kind(c.ServiceCalledIt)) {
		b.serviceKind = layout.Kind(c.ServiceCalledIt)
	}
	b.serviceBase = r.Usage.BaseModel
	if r.Integrity.Size == size && validHash(r.Integrity.SHA256) {
		b.sha256 = strings.ToLower(r.Integrity.SHA256)
	}
	b.meta = &detailMeta{Page: s.Page, About: s.About, ModelID: s.ModelID, VersionID: s.VersionID, FileID: s.FileID,
		Repo: s.RepoID, Commit: s.Commit, Published: s.PublishedAt, Strength: r.Usage.SuggestedStrength,
		Settings: r.Usage.SuggestedSettings, Pictures: r.Previews}
}

// other fills what is still empty from another tool's file.
func (b *besideFacts) other(o sidecar.Other) {
	if b.title == "" {
		b.title = o.Title
	}
	if b.version == "" {
		b.version = o.Version
	}
	if len(b.triggers) == 0 {
		b.triggers = o.Triggers
	}
	if b.service == nil {
		b.service = o.Adult
	}
	if b.serviceKind == "" {
		b.serviceKind = layout.Kind(civitai.KindOf(o.Kind))
	}
	if b.sidecarBase == "" {
		b.sidecarBase = o.Base
	}
	if b.meta == nil {
		b.meta = &detailMeta{}
	}
	m := b.meta
	m.Tools = append(m.Tools, o.Tool)
	if m.Strength == nil {
		m.Strength = o.Strength
	}
	if len(m.Pictures) == 0 {
		m.Pictures = o.Pictures
	}
	if m.About == "" {
		m.About = source.PlainText(o.Description)
	}
	if o.Civitai.Version != 0 && m.Sidecar == nil {
		ids := o.Civitai
		m.Sidecar = &ids
	}
	for _, f := range o.Files {
		b.claims = append(b.claims, claim{identity: source.CivitaiIdentity(o.Civitai.Version, f.ID), sha256: f.SHA256})
	}
}

// claimFor is the identity other tools' files claim for a model whose
// SHA256 is sum, "" for none.
func (b besideFacts) claimFor(sum string) string {
	if sum == "" {
		return ""
	}
	for _, c := range b.claims {
		if c.sha256 == sum && c.identity != "" {
			return c.identity
		}
	}
	return ""
}

// held is m with its page and its pictures as a file beside a model may say
// them (sidecar.Page, sidecar.Pictures). A row is held as it is written and
// as it is read: a scan reads a model's files again only when they change,
// so a row may be older than a rule.
func (m detailMeta) held() detailMeta {
	m.Page, m.Pictures = sidecar.Page(m.Page), sidecar.Pictures(m.Pictures)
	return m
}

// metaOf reads what a row keeps (model_details.meta), held.
func metaOf(meta string) detailMeta {
	var m detailMeta
	json.Unmarshal([]byte(meta), &m)
	return m.held()
}

func (m *detailMeta) json() any {
	if m == nil {
		return nil
	}
	b, _ := json.Marshal(m.held())
	return string(b)
}

func validHash(s string) bool {
	return len(s) == 64 && strings.Trim(strings.ToLower(s), "0123456789abcdef") == ""
}
