// Package sidecar writes the files that go beside a model: our record, and
// the files other tools share (docs/spec.md, § 6 "Files beside a model").
//
// Our record, <model file name>.json, is rewritten only when its content
// changes, and keeps what the person put in it (a note, an adult mark) and
// when it was first downloaded. The shared files (.civitai.info, a preview
// picture, trigger words in a .txt) are other tools' too: each is written only
// when missing, never over a file. Nothing written holds a token or a signed
// link: the caller hands over links without their query. Reading other
// tools' files is the library's scan (M4).
package sidecar

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/safepath"
)

// Schema is the record's shape this build writes.
const Schema = 1

// Record is our record of a model (docs/spec.md, § 6 "Files beside a model").
type Record struct {
	Schema         int            `json:"schema"`
	Filename       string         `json:"filename"`
	DownloadedAt   string         `json:"downloaded_at"` // RFC 3339 with the local offset; set once
	Source         Source         `json:"source"`
	Integrity      Integrity      `json:"integrity"`
	Note           string         `json:"note"`
	NSFWMark       *bool          `json:"nsfw_mark"` // the person's mark; null: as the service says
	Classification Classification `json:"classification"`
	Previews       []Preview      `json:"previews"`
	Usage          Usage          `json:"usage"`
}

// Source is where the model came from.
type Source struct {
	Provider    string `json:"provider"` // civitai, huggingface, modelscope, direct
	URL         string `json:"url"`      // without its query, which may sign it
	Page        string `json:"page"`
	RepoID      string `json:"repo_id"`
	Commit      string `json:"commit"`
	ModelID     int64  `json:"model_id"`
	VersionID   int64  `json:"version_id"`
	FileID      int64  `json:"file_id"` // Civitai's: with the version, the file's identity; 0 elsewhere, and in older records
	ModelName   string `json:"model_name"`
	VersionName string `json:"version_name"`
	PublishedAt string `json:"published_at"`
	About       string `json:"about"`
	// LinkedBy is "hand" in the record of a file the person linked to this
	// page though its bytes aren't the page's file, whose name there is
	// LinkedFile: the record then says what the page says, never what the file
	// is. Left out of every other record.
	LinkedBy   string `json:"linked_by,omitempty"`
	LinkedFile string `json:"linked_file,omitempty"`
}

// ByHand is Source.LinkedBy for a page the person linked a file to by hand.
const ByHand = "hand"

// Integrity is the file's hash and size.
type Integrity struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// Classification is what the model was placed as, and why.
type Classification struct {
	Category        string `json:"category"`
	Confidence      string `json:"confidence"` // what the kind came from: header, service, folder, name
	Reason          string `json:"reason"`
	ServiceCalledIt string `json:"service_called_it"`
}

// Preview is one of the service's sample pictures.
type Preview struct {
	URL  string          `json:"url"`
	Type string          `json:"type"`
	NSFW bool            `json:"nsfw"`
	Meta json.RawMessage `json:"meta,omitempty"`
}

// Usage is how to use the model, as the service suggests.
type Usage struct {
	BaseModel         string   `json:"base_model"`
	TriggerWords      []string `json:"trigger_words"`
	Precision         string   `json:"precision"`
	NSFW              bool     `json:"nsfw"`
	SuggestedStrength *float64 `json:"suggested_strength"`
	SuggestedSettings string   `json:"suggested_settings"`
}

// maxRecord caps a record read back (docs/security.md, "Outside content").
const maxRecord = 4 << 20

// ErrNotOurs is a .json beside a model that isn't a record of ours: another
// tool's, left as it is.
var ErrNotOurs = errors.New("not a record of ours")

// ReadBeside reads a file beside a model through the record's size limit; a
// larger one is not read whole, and is answered with more than maxRecord
// bytes, so whoever checks its length refuses it.
func ReadBeside(path string) ([]byte, error) {
	// Shared for delete, so Explorer or another tool can still rename it.
	f, err := fsx.OpenRead(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fsx.Regular(fi.Mode()) {
		return nil, fmt.Errorf("%s isn't a plain file", path)
	}
	return io.ReadAll(io.LimitReader(f, maxRecord+1))
}

// ReadRecord reads our record at path, through the size limit. A file that
// isn't one of ours (no schema) is ErrNotOurs; a record from before a field
// was added reads with that field empty.
func ReadRecord(path string) (Record, error) {
	b, err := ReadBeside(path)
	if err != nil {
		return Record{}, err
	}
	var r Record
	if len(b) > maxRecord || json.Unmarshal(b, &r) != nil || r.Schema < 1 {
		return Record{}, fmt.Errorf("%s: %w", path, ErrNotOurs)
	}
	r.tidy()
	return r, nil
}

// tidy keeps a record read back within what another tool's file may hold:
// whoever wrote it last, it is outside content (docs/security.md).
func (r *Record) tidy() {
	s := &r.Source
	s.ModelName, s.VersionName = clip(s.ModelName, 512), clip(s.VersionName, 512)
	s.LinkedFile = clip(s.LinkedFile, 512)
	s.Page = Page(s.Page)
	s.About, r.Note = clip(s.About, maxText), clip(r.Note, maxText)
	r.Usage.BaseModel = clip(r.Usage.BaseModel, 128)
	r.Usage.TriggerWords = tidyTriggers(r.Usage.TriggerWords)
	r.Usage.SuggestedSettings = clip(r.Usage.SuggestedSettings, maxText)
	r.Previews = slices.DeleteFunc(r.Previews, func(p Preview) bool {
		return !strings.HasPrefix(p.URL, "https://") || len(p.URL) > 2048
	})
	r.Previews = Pictures(r.Previews)
	for i := range r.Previews {
		if m := r.Previews[i].Meta; len(m) > maxText || len(m) > 0 && m[0] != '{' {
			r.Previews[i].Meta = nil
		}
	}
}

// Page is a record's page as it is kept: an https:// address of at most
// 2,048 characters, "" for anything else. It is outside content that a
// browser is sent to.
func Page(page string) string {
	if !strings.HasPrefix(page, "https://") || len(page) > 2048 {
		return ""
	}
	return page
}

// Pictures are the sample pictures kept of those named: the first 100.
func Pictures(named []Preview) []Preview { return named[:min(len(named), maxPictures)] }

// RecordName is a model's record's name: its own name and ".json".
func RecordName(model string) string { return model + ".json" }

// WriteRecord writes r at path, keeping what the record there already holds
// that isn't the service's to say: when it was downloaded, the note and the
// adult mark. It writes only when the content changes, and never over a file
// that isn't our record (another tool's .json of that name), and answers
// whether it wrote.
func WriteRecord(path string, r Record) (bool, error) {
	r.Schema = Schema
	old, err := ReadBeside(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return false, err
	case len(old) > maxRecord:
		return false, fmt.Errorf("%s is too large to be our record; it is left as it is", path)
	default:
		var was Record
		if json.Unmarshal(old, &was) != nil || was.Schema < 1 {
			return false, fmt.Errorf("%s isn't a record of ours; it is left as it is", path)
		}
		if was.DownloadedAt != "" {
			r.DownloadedAt = was.DownloadedAt
		}
		if was.Note != "" {
			r.Note = was.Note
		}
		if was.NSFWMark != nil {
			r.NSFWMark = was.NSFWMark
		}
	}
	if r.Previews == nil {
		r.Previews = []Preview{}
	}
	if r.Usage.TriggerWords == nil {
		r.Usage.TriggerWords = []string{}
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return false, err
	}
	b = append(b, '\n')
	if bytes.Equal(b, old) {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	return true, fsx.WriteFileAtomic(path, b, 0o644)
}

// SetPersonal writes the person's note and adult mark into our record at
// path, keeping everything else it holds. With no record there it makes one
// for the model filename that holds only them: a record with no source says
// nothing for the service. It never writes over a file that isn't our record,
// and answers whether it wrote.
func SetPersonal(path, filename, note string, adult *bool) (bool, error) {
	var r Record
	old, err := ReadBeside(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		r = Record{Filename: filename, Previews: []Preview{}, Usage: Usage{TriggerWords: []string{}}}
	case err != nil:
		return false, err
	case len(old) > maxRecord || json.Unmarshal(old, &r) != nil || r.Schema < 1:
		return false, fmt.Errorf("%s isn't a record of ours; it is left as it is", path)
	}
	r.Schema, r.Note, r.NSFWMark = Schema, note, adult
	if r.Previews == nil {
		r.Previews = []Preview{}
	}
	if r.Usage.TriggerWords == nil {
		r.Usage.TriggerWords = []string{}
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return false, err
	}
	b = append(b, '\n')
	if bytes.Equal(b, old) {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	return true, fsx.WriteFileAtomic(path, b, 0o644)
}

// Root is a library folder, as the mirror needs it.
type Root struct {
	Label string
	Path  string
	Main  bool
}

// MirrorPath is where a model's record goes in a mirror folder: the main
// folder's tree at the top, other library folders under @roots/<label>/,
// and a file outside them under @outside/<its folder's name>/.
func MirrorPath(mirror string, roots []Root, model string) (string, error) {
	name := RecordName(filepath.Base(model))
	for _, r := range roots {
		if !safepath.Within(r.Path, model) || r.Path == "" {
			continue
		}
		rel, err := filepath.Rel(r.Path, filepath.Dir(model))
		if err != nil {
			return "", err
		}
		if r.Main {
			return filepath.Join(mirror, rel, name), nil
		}
		return filepath.Join(mirror, "@roots", safepath.CleanName(r.Label), rel, name), nil
	}
	return filepath.Join(mirror, "@outside", safepath.CleanName(filepath.Base(filepath.Dir(model))), name), nil
}

// Stem is a model's file name without its extension, which the shared files
// are named after.
func Stem(model string) string {
	base := filepath.Base(model)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

// WriteIfMissing writes data at path only when nothing is there: another
// tool's file of that name is theirs. It answers whether it wrote.
func WriteIfMissing(path string, data []byte) (bool, error) {
	if _, err := os.Lstat(path); err == nil {
		return false, nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name()) // gone once renamed; else left behind no more
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return false, err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	// The rename never replaces: a file made meanwhile stays.
	if err := fsx.RenameNoReplace(tmp.Name(), path); err != nil {
		if _, serr := os.Lstat(path); serr == nil {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// TriggerText is the trigger words, comma-separated, for <stem>.txt.
func TriggerText(words []string) []byte {
	var kept []string
	for _, w := range words {
		w = strings.Join(strings.Fields(w), " ")
		if w != "" {
			kept = append(kept, w)
		}
	}
	return []byte(strings.Join(kept, ", ") + "\n")
}
