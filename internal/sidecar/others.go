package sidecar

// Other tools' files beside a model, read and never written (docs/spec.md,
// § 6 "Files beside a model"). Each is outside content: read through the
// size limit, decoded loosely, and every value checked before use.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Tools whose files are read, as Other.Tool names them.
const (
	A1111            = "a1111"            // <stem>.json, the Extra Networks editor's
	LoraManager      = "lora-manager"     // <stem>.metadata.json, ComfyUI LoRA Manager's
	StabilityMatrix  = "stability-matrix" // <stem>.cm-info.json
	CivitaiInfo      = "civitai-info"     // <stem>.civitai.info, Civitai's version JSON as tools keep it
	maxText          = 16 << 10           // what is kept of a note or description
	maxPictures      = 100                // the sample pictures kept of those a file names
	maxTriggers      = 64
	maxTriggerLength = 512
)

// Other is what another tool's file beside a model says. Empty fields say
// nothing.
type Other struct {
	Tool        string
	Title       string // the model's name
	Version     string
	Triggers    []string
	Base        string // as the tool spells it
	Kind        string // Civitai's model type ("LORA"), when the file holds one
	Strength    *float64
	Adult       *bool
	Civitai     CivitaiIDs
	SHA256      string        // the model's hash, as the tool computed it
	Files       []CivitaiFile // a Civitai version's files, each with its hash
	Pictures    []Preview
	Description string // the service's, as plain text when the caller makes it so
}

// CivitaiIDs are a Civitai model's and version's ids; 0 where not known.
type CivitaiIDs struct {
	Model, Version int64
}

// CivitaiFile is a file of a Civitai version: its id and SHA256 (lower case).
type CivitaiFile struct {
	ID     int64
	SHA256 string
}

// readJSON decodes at most maxRecord bytes of r into v.
func readJSON(r io.Reader, v any) error {
	b, err := io.ReadAll(io.LimitReader(r, maxRecord+1))
	if err != nil {
		return err
	}
	if len(b) > maxRecord {
		return fmt.Errorf("over %d bytes", maxRecord)
	}
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")) // a byte order mark, as Windows tools write
	return json.Unmarshal(b, v)
}

// ReadA1111 reads A1111's and Forge's Extra Networks file, <stem>.json:
// {"description", "sd version", "activation text", "preferred weight", …}
// (its "notes" stay the tool's). A file of ours (it has "schema")
// isn't one.
func ReadA1111(r io.Reader) (Other, error) {
	var f struct {
		Schema      json.RawMessage `json:"schema"`
		Description loose           `json:"description"`
		SDVersion   loose           `json:"sd version"`
		Activation  loose           `json:"activation text"`
		Weight      loose           `json:"preferred weight"`
	}
	if err := readJSON(r, &f); err != nil {
		return Other{}, err
	}
	if f.Schema != nil {
		return Other{}, errors.New("a record of ours, not A1111's")
	}
	o := Other{Tool: A1111, Triggers: splitTriggers(f.Activation.text()),
		Description: clip(f.Description.text(), maxText)}
	switch strings.ToUpper(strings.TrimSpace(f.SDVersion.text())) {
	case "SD1":
		o.Base = "SD 1.5"
	case "SD2":
		o.Base = "SD 2.x"
	case "SDXL":
		o.Base = "SDXL"
	}
	o.Strength = f.Weight.number()
	return o, nil
}

// civitaiVersion is Civitai's version JSON, as .civitai.info keeps it and
// LoRA Manager keeps it under "civitai".
type civitaiVersion struct {
	ID           loose   `json:"id"`
	ModelID      loose   `json:"modelId"`
	Name         loose   `json:"name"`
	BaseModel    loose   `json:"baseModel"`
	TrainedWords []loose `json:"trainedWords"`
	Description  loose   `json:"description"`
	Model        struct {
		Name loose `json:"name"`
		Type loose `json:"type"`
		NSFW loose `json:"nsfw"`
	} `json:"model"`
	Files []struct {
		ID     loose `json:"id"`
		Hashes struct {
			SHA256 loose `json:"SHA256"`
		} `json:"hashes"`
	} `json:"files"`
	Images []struct {
		URL       loose           `json:"url"`
		Type      loose           `json:"type"`
		NSFWLevel loose           `json:"nsfwLevel"`
		Meta      json.RawMessage `json:"meta"`
	} `json:"images"`
}

func (v civitaiVersion) into(o *Other) {
	o.Civitai = CivitaiIDs{Model: v.ModelID.id(), Version: v.ID.id()}
	o.Title = clip(v.Model.Name.text(), 512)
	o.Version = clip(v.Name.text(), 512)
	o.Base = clip(v.BaseModel.text(), 128)
	o.Kind = clip(v.Model.Type.text(), 64)
	o.Description = clip(v.Description.text(), maxText)
	if b, ok := v.Model.NSFW.boolean(); ok {
		o.Adult = &b
	}
	for _, w := range v.TrainedWords {
		o.Triggers = append(o.Triggers, splitTriggers(w.text())...)
	}
	o.Triggers = tidyTriggers(o.Triggers)
	for _, f := range v.Files {
		if id, sum := f.ID.id(), hash(f.Hashes.SHA256.text()); id != 0 && sum != "" {
			o.Files = append(o.Files, CivitaiFile{ID: id, SHA256: sum})
		}
	}
	for _, p := range v.Images {
		if len(o.Pictures) == maxPictures {
			break
		}
		u := p.URL.text()
		if !strings.HasPrefix(u, "https://") || len(u) > 2048 {
			continue
		}
		typ := "image"
		if p.Type.text() == "video" {
			typ = "video"
		}
		level, _ := p.NSFWLevel.int()
		var meta json.RawMessage
		if len(p.Meta) > 0 && len(p.Meta) <= maxText && json.Valid(p.Meta) && p.Meta[0] == '{' {
			meta = p.Meta
		}
		o.Pictures = append(o.Pictures, Preview{URL: u, Type: typ, NSFW: level >= 4, Meta: meta}) // Civitai's level 4 and up is adult
	}
}

// ReadCivitaiInfo reads <stem>.civitai.info: Civitai's version JSON. Its
// files name the hashes it is about; the caller sets an identity from it
// only for the file whose hash is the model's.
func ReadCivitaiInfo(r io.Reader) (Other, error) {
	var v civitaiVersion
	if err := readJSON(r, &v); err != nil {
		return Other{}, err
	}
	o := Other{Tool: CivitaiInfo}
	v.into(&o)
	return o, nil
}

// ReadLoraManager reads ComfyUI LoRA Manager's <stem>.metadata.json: its
// own fields (model_name, sha256, base_model, usage_tips; its notes stay the
// tool's) and the Civitai version it found, under "civitai".
func ReadLoraManager(r io.Reader) (Other, error) {
	var f struct {
		ModelName loose           `json:"model_name"`
		SHA256    loose           `json:"sha256"`
		BaseModel loose           `json:"base_model"`
		UsageTips loose           `json:"usage_tips"`
		Civitai   *civitaiVersion `json:"civitai"`
	}
	if err := readJSON(r, &f); err != nil {
		return Other{}, err
	}
	o := Other{Tool: LoraManager}
	if f.Civitai != nil {
		f.Civitai.into(&o)
	}
	if t := clip(f.ModelName.text(), 512); t != "" && o.Title == "" {
		o.Title = t
	}
	if b := clip(f.BaseModel.text(), 128); b != "" {
		o.Base = b
	}
	o.SHA256 = hash(f.SHA256.text())
	// usage_tips is JSON in a string: {"strength": 0.8}.
	var tips struct {
		Strength loose `json:"strength"`
	}
	if json.Unmarshal([]byte(f.UsageTips.text()), &tips) == nil {
		o.Strength = tips.Strength.number()
	}
	return o, nil
}

// ReadStabilityMatrix reads Stability Matrix's <stem>.cm-info.json, its
// ConnectedModelInfo: ModelId, ModelName, VersionId, VersionName, BaseModel,
// ModelType, Nsfw, TrainedWords and Hashes. It names no file id.
func ReadStabilityMatrix(r io.Reader) (Other, error) {
	var f struct {
		ModelID      loose   `json:"ModelId"`
		ModelName    loose   `json:"ModelName"`
		VersionID    loose   `json:"VersionId"`
		VersionName  loose   `json:"VersionName"`
		BaseModel    loose   `json:"BaseModel"`
		ModelType    loose   `json:"ModelType"`
		NSFW         loose   `json:"Nsfw"`
		TrainedWords []loose `json:"TrainedWords"`
		Description  loose   `json:"ModelDescription"`
		Hashes       struct {
			SHA256 loose `json:"SHA256"`
		} `json:"Hashes"`
	}
	if err := readJSON(r, &f); err != nil {
		return Other{}, err
	}
	o := Other{Tool: StabilityMatrix, Civitai: CivitaiIDs{Model: f.ModelID.id(), Version: f.VersionID.id()},
		Title: clip(f.ModelName.text(), 512), Version: clip(f.VersionName.text(), 512), Base: clip(f.BaseModel.text(), 128),
		Kind: clip(f.ModelType.text(), 64), SHA256: hash(f.Hashes.SHA256.text()), Description: clip(f.Description.text(), maxText)}
	if b, ok := f.NSFW.boolean(); ok {
		o.Adult = &b
	}
	for _, w := range f.TrainedWords {
		o.Triggers = append(o.Triggers, splitTriggers(w.text())...)
	}
	o.Triggers = tidyTriggers(o.Triggers)
	return o, nil
}

// loose is a JSON value of whatever type another tool wrote: read as text,
// a number or a boolean when it is one, and nothing otherwise.
type loose struct{ raw json.RawMessage }

func (l *loose) UnmarshalJSON(b []byte) error {
	l.raw = append(json.RawMessage(nil), b...)
	return nil
}

func (l loose) text() string {
	var s string
	if json.Unmarshal(l.raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	return ""
}

func (l loose) number() *float64 {
	var f float64
	if json.Unmarshal(l.raw, &f) != nil {
		if s := l.text(); s != "" {
			var err error
			if f, err = strconv.ParseFloat(s, 64); err != nil {
				return nil
			}
		} else {
			return nil
		}
	}
	if f != f || f < -100 || f > 100 { // NaN, or not a weight
		return nil
	}
	return &f
}

func (l loose) int() (int64, bool) {
	var n json.Number
	if json.Unmarshal(l.raw, &n) != nil {
		return 0, false
	}
	i, err := n.Int64()
	return i, err == nil
}

// id is a positive id, from a number or a string of digits.
func (l loose) id() int64 {
	if i, ok := l.int(); ok && i > 0 && i < 1<<53 {
		return i
	}
	if i, err := strconv.ParseInt(l.text(), 10, 64); err == nil && i > 0 && i < 1<<53 {
		return i
	}
	return 0
}

func (l loose) boolean() (bool, bool) {
	var b bool
	err := json.Unmarshal(l.raw, &b)
	return b, err == nil
}

// hash is a SHA256 in lower case, or "" for anything else.
func hash(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) != 64 || strings.Trim(s, "0123456789abcdef") != "" {
		return ""
	}
	return s
}

// splitTriggers splits trigger words written as one comma-separated text.
func splitTriggers(s string) []string {
	return tidyTriggers(strings.Split(s, ","))
}

// tidyTriggers trims each, drops empty ones and repeats, and keeps a
// bounded number of bounded words.
func tidyTriggers(words []string) []string {
	var out []string
	for _, w := range words {
		w = clip(strings.Join(strings.Fields(w), " "), maxTriggerLength)
		if w == "" || len(out) >= maxTriggers {
			continue
		}
		dup := false
		for _, o := range out {
			if strings.EqualFold(o, w) {
				dup = true
			}
		}
		if !dup {
			out = append(out, w)
		}
	}
	return out
}

// clip cuts s to at most n bytes, on a character's edge.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}
