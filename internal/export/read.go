package export

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/layout"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/safepath"
	"github.com/doatech/modelgrimoire/internal/source"
)

// Limits on what a file may hold, beyond its size: a real library's export
// is well inside them.
const (
	maxModels      = 100000
	maxCollections = 1000
	maxText        = 1000 // a base model, a title, in characters
	maxIdentity    = source.MaxIdentity
	maxFolder      = 16 << 10 // a model's folder, in bytes: more than a scan's deepest folder of the longest names
)

// Refused is why a file can't be restored: the field at fault, as a path
// into the file ("models[3].folder"), and a sentence for people.
type Refused struct {
	Field string
	Why   string
}

func (r *Refused) Error() string { return r.Why }

var sources = []string{"", "civitai", "huggingface", "modelscope", "direct"}

// head is a file as Read first decodes it: each model is decoded on its own,
// so a refusal names it.
type head struct {
	Format      string            `json:"format"`
	Version     int               `json:"version"`
	App         string            `json:"app"`
	Exported    time.Time         `json:"exported"`
	Collections []string          `json:"collections"`
	Models      []json.RawMessage `json:"models"`
}

// Read reads an export and checks every field; a file that fails is refused
// with the field and why. It never reads more than MaxFile.
func Read(data []byte) (*File, error) {
	if len(data) > MaxFile {
		return nil, &Refused{Why: "The file is larger than 32 MB, the most an export can be."}
	}
	var h head
	if err := strict(data, &h); err != nil {
		return nil, decodeRefusal(err, "", "")
	}
	if h.Format != Format {
		return nil, &Refused{Field: "format", Why: "This isn't a Model Grimoire library export."}
	}
	if h.Version < 1 || h.Version > Version {
		return nil, &Refused{Field: "version", Why: "This export was made by a newer version of Model Grimoire. Update Model Grimoire to restore it."}
	}
	f := File{Format: h.Format, Version: h.Version, App: h.App, Exported: h.Exported, Collections: []string{}, Models: make([]Model, len(h.Models))}
	if len(h.Collections) > maxCollections {
		return nil, &Refused{Field: "collections", Why: fmt.Sprintf("An export can hold at most %d collections.", maxCollections)}
	}
	for i, c := range h.Collections {
		name, err := tidyName(c)
		if err != nil {
			return nil, &Refused{Field: fmt.Sprintf("collections[%d]", i), Why: "Collection " + strconvQuote(c) + ": " + err.Error()}
		}
		f.Collections = append(f.Collections, name)
	}
	if len(h.Models) > maxModels {
		return nil, &Refused{Field: "models", Why: fmt.Sprintf("An export can hold at most %d models.", maxModels)}
	}
	for i, raw := range h.Models {
		m := &f.Models[i]
		if err := strict(raw, m); err != nil {
			var named struct {
				File string `json:"file"`
			}
			json.Unmarshal(raw, &named)
			return nil, decodeRefusal(err, fmt.Sprintf("models[%d].", i), fmt.Sprintf("Model %d (%s):", i+1, shortName(named.File)))
		}
		if err := checkModel(m); err != nil {
			err.Field = fmt.Sprintf("models[%d].%s", i, err.Field)
			err.Why = fmt.Sprintf("Model %d (%s): %s", i+1, shortName(m.File), err.Why)
			return nil, err
		}
	}
	return &f, nil
}

// strict decodes one JSON value, refusing fields v hasn't and anything after it.
func strict(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errTrailing
	}
	return nil
}

var errTrailing = errors.New("more after the value")

// decodeRefusal says which field a decode failed at: prefix is the path to
// what was decoded ("models[3]."), who whose it is in a sentence ("" for the
// file, "Model 4 (moon.safetensors):").
func decodeRefusal(err error, prefix, who string) error {
	it, its := who+" it", who+" its"
	if who == "" {
		it, its = "It", "Its"
	}
	if errors.Is(err, errTrailing) {
		if prefix == "" {
			return &Refused{Why: "The file has more in it after the export."}
		}
		return &Refused{Field: strings.TrimSuffix(prefix, "."), Why: it + " holds more than a model."}
	}
	if t, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
		if t.Field == "" {
			if prefix == "" {
				return &Refused{Why: "This isn't a Model Grimoire library export."}
			}
			return &Refused{Field: strings.TrimSuffix(prefix, "."), Why: it + " isn't an object."}
		}
		field := fieldPath(t.Field)
		want, got := typeName(t.Type.Kind().String()), article(t.Value)
		if want == got {
			// The same kind: a number out of range, or a fraction where a whole number goes.
			return &Refused{Field: prefix + field, Why: fmt.Sprintf("%s %s isn't a number Model Grimoire can use: it's too large, or not a whole number.", its, field)}
		}
		return &Refused{Field: prefix + field, Why: fmt.Sprintf("%s %s should be %s, not %s.", its, field, want, got)}
	}
	if msg := err.Error(); strings.HasPrefix(msg, "json: unknown field ") {
		name := strings.Trim(strings.TrimPrefix(msg, "json: unknown field "), `"`)
		return &Refused{Field: prefix + name, Why: fmt.Sprintf("%s has a field %q that exports don't use.", it, name)}
	}
	return &Refused{Why: "This isn't a Model Grimoire library export: it isn't valid JSON."}
}

// fieldPath writes the decoder's path ("collections.0") as a field's
// ("collections[0]").
func fieldPath(p string) string {
	parts := strings.Split(p, ".")
	out := parts[:0]
	for _, part := range parts {
		if _, err := strconv.Atoi(part); err == nil && len(out) > 0 {
			out[len(out)-1] += "[" + part + "]"
			continue
		}
		out = append(out, part)
	}
	return strings.Join(out, ".")
}

// article names the kind of value the decoder found ("number 1e30" is a
// number).
func article(v string) string {
	switch kind, _, _ := strings.Cut(v, " "); kind {
	case "string":
		return "text"
	case "number":
		return "a number"
	case "object", "array":
		return "an " + kind
	case "bool":
		return "true or false"
	}
	return "another kind of value"
}

func typeName(kind string) string {
	switch kind {
	case "string":
		return "text"
	case "int", "int64", "int32", "float64", "uint64":
		return "a number"
	case "bool":
		return "true or false"
	case "slice":
		return "a list"
	case "struct", "map":
		return "an object"
	case "ptr":
		return "true, false or null"
	}
	return "another kind of value"
}

// checkModel checks one model's fields, tidying none but a hash's case.
func checkModel(m *Model) *Refused {
	if !held(m.File) {
		return &Refused{Field: "file", Why: "its file name isn't a valid file name."}
	}
	if m.Size < 0 {
		return &Refused{Field: "size", Why: "its size is below 0."}
	}
	m.SHA256 = strings.ToLower(m.SHA256)
	if m.SHA256 != "" && !isHex(m.SHA256, 64) {
		return &Refused{Field: "sha256", Why: "its SHA256 isn't 64 hex digits."}
	}
	if id, ok := identity(m.Identity); !ok {
		return &Refused{Field: "identity", Why: "its identity isn't in a form any service uses."}
	} else {
		m.Identity = id
	}
	// A page linked by hand is a service's, for a model with no identity.
	// The rule a record's hand link is read by too (source.Linkable), so no
	// scan takes a link an export of it would be refused for.
	to, ok := identity(m.Linked)
	if ok && string(to) != "null" {
		ok = source.Linkable(string(to))
	}
	switch {
	case !ok:
		return &Refused{Field: "linked", Why: "the page it is linked to isn't a valid service page."}
	case string(to) == "null":
		if m.Linked = nil; m.LinkedFile != "" {
			return &Refused{Field: "linkedFile", Why: "it names a file on a page but isn't linked to a page."}
		}
	case string(m.Identity) != "null":
		return &Refused{Field: "linked", Why: "it has both an identity and a page linked manually; only a model with no identity can be linked manually."}
	default:
		m.Linked = to
	}
	if !source.LinkedFile(m.LinkedFile) {
		return &Refused{Field: "linkedFile", Why: fmt.Sprintf("the name of the file on its page is longer than %d characters or contains a control character.", source.MaxLinkedFile)}
	}
	if !slices.Contains(sources, m.Source) {
		return &Refused{Field: "source", Why: "its source isn't a service Model Grimoire knows."}
	}
	if m.Library == "" || !plainText(m.Library, 60) {
		return &Refused{Field: "library", Why: "its library folder's name is empty, longer than 60 characters, or contains a control character."}
	}
	if !heldFolder(m.Folder) {
		return &Refused{Field: "folder", Why: "its folder is outside its library folder or isn't a valid folder name."}
	}
	if !layout.Known(layout.Kind(m.Kind)) {
		return &Refused{Field: "kind", Why: fmt.Sprintf("its kind %s isn't one Model Grimoire knows.", strconvQuote(m.Kind))}
	}
	// A title or base is shown, never used as a name: what a service or
	// another tool's file gives, tabs and all, is kept as long as it is.
	if utf8.RuneCountInString(m.Base) > maxText || strings.ContainsRune(m.Base, 0) {
		return &Refused{Field: "base", Why: fmt.Sprintf("its base model is longer than %d characters or contains a null character.", maxText)}
	}
	if utf8.RuneCountInString(m.Title) > maxText || strings.ContainsRune(m.Title, 0) {
		return &Refused{Field: "title", Why: fmt.Sprintf("its title is longer than %d characters or contains a null character.", maxText)}
	}
	if len(m.Note) > library.MaxNote || !utf8.ValidString(m.Note) {
		return &Refused{Field: "note", Why: "its note is longer than 16 KB."}
	}
	if !slices.Contains([]string{"", "keep", "remove"}, m.Mark) {
		return &Refused{Field: "mark", Why: "its mark is neither keep nor remove."}
	}
	if len(m.Collections) > maxCollections {
		return &Refused{Field: "collections", Why: fmt.Sprintf("it is in more than %d collections.", maxCollections)}
	}
	for i, c := range m.Collections {
		name, err := tidyName(c)
		if err != nil {
			return &Refused{Field: fmt.Sprintf("collections[%d]", i), Why: "collection " + strconvQuote(c) + ": " + err.Error()}
		}
		m.Collections[i] = name
	}
	if m.Collections == nil {
		m.Collections = []string{}
	}
	return nil
}

// held reports whether name can be a file's or a folder's in a library
// folder, on any system the app runs on: text of at most 255 characters as
// Windows counts them, with no slash or NUL, that isn't "." or "..". A
// library holds what its folders hold, and Linux allows in a name what
// Windows refuses (a colon, a backslash, a tab, a dot at its end, a
// device's name): the library's own export reads back (docs/conventions.md,
// "Rows and jobs"), so safepath's rule for a name the app writes isn't asked
// here. A name in a file is matched against the names here and shown, never
// a path: a folder is a download's only when safepath takes it (whereTo),
// and the queue makes a file's name safe.
func held(name string) bool {
	return name != "" && name != "." && name != ".." && utf8.ValidString(name) && safepath.Len(name) <= safepath.MaxName &&
		!strings.ContainsAny(name, "/\x00")
}

// heldFolder reports whether p is a folder below a library folder, written
// with forward slashes, each part a name a folder may have (held): so never
// an absolute path, nor one with "..". "" is the library folder itself.
func heldFolder(p string) bool {
	if p == "" {
		return true
	}
	if len(p) > maxFolder {
		return false
	}
	for part := range strings.SplitSeq(p, "/") {
		if !held(part) {
			return false
		}
	}
	return true
}

// identity checks an identity and makes it canonical (sorted keys, no
// spaces), as the library keeps them: an object of at most 4 KB, as written
// and as kept, of text and whole numbers, naming its service. null stays
// null.
func identity(raw json.RawMessage) (json.RawMessage, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return json.RawMessage("null"), true
	}
	if len(raw) > maxIdentity {
		return nil, false
	}
	var id map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&id) != nil || id == nil {
		return nil, false
	}
	for _, v := range id {
		switch v := v.(type) {
		case string, bool:
		case json.Number:
			if _, err := v.Int64(); err != nil {
				return nil, false
			}
		default:
			return nil, false
		}
	}
	service, _ := id["service"].(string)
	link, _ := id["url"].(string)
	if !slices.Contains(sources[1:4], service) && (service != "" || !strings.HasPrefix(link, "https://") && !strings.HasPrefix(link, "http://")) {
		return nil, false
	}
	// What is kept is bounded, not only what was written: the canonical
	// form of a short identity can be the longer (a "<" is written in six
	// bytes).
	b, err := json.Marshal(id)
	if err != nil || len(b) > maxIdentity {
		return nil, false
	}
	return b, true
}

// tidyName tidies a collection's name and checks it by the library's own
// rule, refusing in the restore's words.
func tidyName(name string) (string, error) {
	name, err := library.CheckCollectionName(name)
	if err != nil {
		return "", fmt.Errorf("a collection's name is 1 to %d characters long", library.MaxCollectionName)
	}
	return name, nil
}

func plainText(s string, most int) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= most && !strings.ContainsFunc(s, unicode.IsControl)
}

func isHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for _, c := range s {
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}

// shortName is a file's name for a sentence a person reads (a refusal, an
// error, an Activity entry): one line, as apperr.Said makes it, cut to 80
// characters. A name is kept as it is, and may hold line breaks: in a
// sentence they would end it and begin others.
func shortName(s string) string {
	s = apperr.Said(s)
	if utf8.RuneCountInString(s) > 80 {
		return string([]rune(s)[:79]) + "…"
	}
	if s == "" {
		return "no name"
	}
	return s
}

func strconvQuote(s string) string { return "“" + shortName(s) + "”" }
