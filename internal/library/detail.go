package library

// One model in full, for its page (docs/design.md, "A model"): its Overview,
// Metadata, Files and Versions tabs, each read on its own, one model at a time.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/classify"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/hashing"
	"github.com/doatech/modelgrimoire/internal/safepath"
)

// ModelDetail is everything about one model the Info tab shows: the list
// shape and the rest of what the library keeps of it.
type ModelDetail struct {
	Model
	Path         string          `json:"path"`     // inside its library folder, with forward slashes
	Title        string          `json:"title"`    // its name at its source, "" for none
	KindFrom     string          `json:"kindFrom"` // what said its kind: header, service, folder, name or person
	Readings     *Readings       `json:"readings"` // both readings, while header and service disagree
	Format       string          `json:"format"`
	Parameters   int64           `json:"parameters"`
	Training     *Training       `json:"training"`
	AutoV2       string          `json:"autov2"`
	Triggers     []string        `json:"triggers"`
	Note         string          `json:"note"`
	Mark         string          `json:"mark"`      // keep, remove, or ""
	AdultMark    *bool           `json:"adultMark"` // the person's; null: as the service says
	ServiceAdult bool            `json:"serviceAdult"`
	LastUsed     *time.Time      `json:"lastUsed"`
	Strength     *float64        `json:"strength"` // the service's suggested strength
	Identity     json.RawMessage `json:"identity"` // the ids its source knows it by; null when unidentified, or linked by hand
	// LinkedFile names the file of the page a model is linked to by hand
	// (Linked), which isn't this one; "" otherwise.
	LinkedFile string       `json:"linkedFile"`
	Service    *ServiceInfo `json:"service"` // the service's description, as kept
	Record     bool         `json:"record"`  // our record is beside it
	Tools      []string     `json:"tools"`   // the other tools' files read beside it
	Update     *Update      `json:"update"`  // what the last update check found, null when current
	// Site is the host of the page its details came from (civitai.com or
	// civitai.red for Civitai's), "" for none known.
	Site string `json:"site"`
	// Identified is when identify filled it in here, or the person linked it
	// by hand, so its details from before can be restored; null when neither.
	Identified *time.Time `json:"identified"`
	// Files and Versions count what its Files and Versions tabs list, for
	// the tabs' names; 0 when they couldn't be read.
	Files    int `json:"files"`
	Versions int `json:"versions"`
	// Collections are the ids of the collections it is in, Favourites
	// among them, for its page's Collections and Add to collection.
	Collections []int64 `json:"collections"`
}

// Update is what the last update check found of a model: a newer version
// ("update", with its name, "" for a newer file of the same name) or that
// its service no longer lists it ("gone").
type Update struct {
	State string `json:"state"`
	Name  string `json:"name"`
}

// Readings are what a model's header and its service each say it is.
type Readings struct {
	Header  string `json:"header"`
	Service string `json:"service"`
}

// Training is what a LoRA's trainer wrote into its header.
type Training struct {
	Resolution string `json:"resolution,omitempty"`
	Images     int64  `json:"images,omitempty"`
	Epochs     int64  `json:"epochs,omitempty"`
}

// ServiceInfo is the service's description of a model, as kept with it.
type ServiceInfo struct {
	Page      string `json:"page"`
	About     string `json:"about"` // plain text
	ModelID   int64  `json:"modelId,omitempty"`
	VersionID int64  `json:"versionId,omitempty"`
	FileID    int64  `json:"fileId,omitempty"`
	Repo      string `json:"repo,omitempty"`
	Commit    string `json:"commit,omitempty"`
	Published string `json:"published,omitempty"`
	Settings  string `json:"settings,omitempty"`
}

// ModelDetail reads one model in full.
func (l *Library) ModelDetail(ctx context.Context, id int64) (ModelDetail, error) {
	var (
		d                      ModelDetail
		r                      modelRow
		triggers               string
		disagrees              bool
		adult                  sql.NullBool
		lastUsed, identified   sql.NullInt64
		identity, header, meta sql.NullString
	)
	var updateTo string
	row := l.db.Read().QueryRowContext(ctx, `SELECT `+modelColumns+`, kind_source, kind_disagrees, format, triggers, note, mark,
		adult, service_adult, last_used_ms, identity, linked_file, site, has_record, d.header, d.meta, coalesce(update_to, ''),
		(SELECT i.identified_ms FROM identified i WHERE i.model_id = models.id
			AND (i.identity = coalesce(models.identity, models.linked) OR json_extract(i.was, '$.over') = models.linked))
		FROM models LEFT JOIN model_details d ON d.model_id = models.id WHERE models.id = ?`, id)
	err := row.Scan(append(r.targets(), &d.KindFrom, &disagrees, &d.Format, &triggers, &d.Note, &d.Mark, &adult, &d.ServiceAdult,
		&lastUsed, &identity, &d.LinkedFile, &d.Site, &d.Record, &header, &meta, &updateTo, &identified)...)
	if errors.Is(err, sql.ErrNoRows) {
		return ModelDetail{}, errNoModel
	} else if err != nil {
		return ModelDetail{}, err
	}
	d.Model, d.Path, d.Title = r.model(), r.rel, r.title
	switch r.update {
	case "update":
		var to UpdateTo
		json.Unmarshal([]byte(updateTo), &to)
		d.Update = &Update{State: "update", Name: to.Name}
	case "gone":
		d.Update = &Update{State: "gone"}
	}
	d.AutoV2 = hashing.AutoV2(d.SHA256)
	d.Triggers = []string{}
	for t := range strings.SplitSeq(triggers, ",") {
		if t = strings.TrimSpace(t); t != "" {
			d.Triggers = append(d.Triggers, t)
		}
	}
	if adult.Valid {
		d.AdultMark = &adult.Bool
	}
	if lastUsed.Valid {
		t := time.UnixMilli(lastUsed.Int64).UTC()
		d.LastUsed = &t
	}
	if identity.Valid {
		d.Identity = json.RawMessage(identity.String)
	}
	if identified.Valid {
		t := time.UnixMilli(identified.Int64).UTC()
		d.Identified = &t
	}
	var h headerDetail
	if header.Valid {
		json.Unmarshal([]byte(header.String), &h)
		d.Parameters = h.Summary.Parameters
		d.Training = trainingOf(h)
	}
	d.Tools = []string{}
	if meta.Valid {
		m := metaOf(meta.String)
		d.Strength = m.Strength
		d.Tools = append(d.Tools, m.Tools...)
		s := ServiceInfo{Page: m.Page, About: m.About, ModelID: m.ModelID, VersionID: m.VersionID, FileID: m.FileID, Repo: m.Repo,
			Commit: m.Commit, Published: m.Published, Settings: m.Settings}
		if m.Sidecar != nil {
			s.ModelID = cmp0(s.ModelID, m.Sidecar.Model)
			s.VersionID = cmp0(s.VersionID, m.Sidecar.Version)
		}
		if s != (ServiceInfo{}) {
			d.Service = &s
		}
		if disagrees && h.Kind != "" && m.ServiceKind != "" {
			d.Readings = &Readings{Header: h.Kind, Service: m.ServiceKind}
		}
	}
	if files, err := l.ModelFiles(ctx, id); err == nil {
		d.Files = len(files)
	}
	if d.Collections, err = l.collectionsOf(ctx, id); err != nil {
		return ModelDetail{}, err
	}
	if where, args, err := l.versionsOf(ctx, id, nil); err == nil {
		// As many as the Versions tab lists, counted, not read.
		l.db.Read().QueryRowContext(ctx, `SELECT count(*) FROM (SELECT 1 FROM models WHERE `+where+` LIMIT ?)`,
			append(args, MaxWindow)...).Scan(&d.Versions)
	}
	return d, nil
}

// collectionsOf lists the ids of the collections a model is in, in order.
func (l *Library) collectionsOf(ctx context.Context, id int64) ([]int64, error) {
	rows, err := l.db.Read().QueryContext(ctx, `SELECT collection_id FROM collection_models WHERE model_id = ? ORDER BY collection_id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var c int64
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		ids = append(ids, c)
	}
	return ids, rows.Err()
}

func cmp0(a, b int64) int64 {
	if a != 0 {
		return a
	}
	return b
}

// trainingOf reads what kohya's trainer, or the model spec, says of training.
func trainingOf(h headerDetail) *Training {
	t := Training{Resolution: h.Summary.ModelSpec["resolution"]}
	if r := h.Meta["ss_resolution"]; r != "" {
		// "(1024, 1024)" or "1024,1024"
		parts := strings.FieldsFunc(r, func(c rune) bool { return c == '(' || c == ')' || c == ',' || c == ' ' })
		t.Resolution = strings.Join(parts, "×")
	}
	t.Images, _ = strconv.ParseInt(h.Meta["ss_num_train_images"], 10, 64)
	for _, k := range []string{"ss_num_epochs", "ss_epoch"} {
		if n, err := strconv.ParseInt(h.Meta[k], 10, 64); err == nil && n > 0 {
			t.Epochs = n
			break
		}
	}
	if t == (Training{}) {
		return nil
	}
	return &t
}

// ModelHeader is a model's header as the scan kept it: safetensors'
// __metadata__ or a GGUF's key/values, the tensor count, what it says the
// model is, and whether loading it can run code. Nil when it couldn't be
// read, unless the file is named as a pickle: then it is that mark alone,
// with no format, as the name gives the mark whatever the bytes are.
func (l *Library) ModelHeader(ctx context.Context, id int64) (json.RawMessage, error) {
	var (
		rel    string
		header sql.NullString
	)
	err := l.db.Read().QueryRowContext(ctx, `SELECT models.rel_path, d.header FROM models LEFT JOIN model_details d ON d.model_id = models.id
		WHERE models.id = ?`, id).Scan(&rel, &header)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, errNoModel
	case err != nil:
		return nil, err
	case header.Valid:
		return json.RawMessage(header.String), nil
	case classify.PickleName(rel):
		return json.RawMessage(`{"canRunCode":true}`), nil
	}
	return nil, nil
}

// ModelFile is one of a model's files: the model (or a shard of it) or one
// beside it.
type ModelFile struct {
	Name      string `json:"name"`
	Role      string `json:"role"` // model, shard, record, picture, triggers, or another tool's: a1111, lora-manager, stability-matrix, civitai-info
	Size      int64  `json:"size"`
	Missing   bool   `json:"missing,omitempty"`   // the model's file isn't there
	Elsewhere bool   `json:"elsewhere,omitempty"` // in the records folder, not beside it
	path      string // where it is, for showing it in Explorer; never sent
}

// Roles of a model's files in the Files tab, beside the ones the scan reads.
const (
	roleModel    = "model"
	roleShard    = "shard"
	roleTriggers = "triggers" // <stem>.txt, the trigger words as some tools keep them
)

// ModelFiles lists a model's files from one listing of its folder: the model,
// or each of its shards, then the files beside it.
func (l *Library) ModelFiles(ctx context.Context, id int64) ([]ModelFile, error) {
	var (
		root, rel string
		size      int64
	)
	err := l.db.Read().QueryRowContext(ctx, `SELECT root_id, rel_path, size FROM models WHERE id = ?`, id).Scan(&root, &rel, &size)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNoModel
	} else if err != nil {
		return nil, err
	}
	roots, err := l.Roots(ctx)
	if err != nil {
		return nil, err
	}
	abs, err := l.modelPath(ctx, root, rel)
	if err != nil {
		return nil, err
	}
	dir, name := filepath.Split(abs)
	dir = filepath.Clean(dir)
	entries, _ := readDir(dir)
	sizeOf := func(e os.DirEntry) int64 {
		if info, err := e.Info(); err == nil {
			return info.Size()
		}
		return 0
	}
	out := []ModelFile{}
	if m := shardName.FindStringSubmatch(name); m != nil {
		for _, e := range entries {
			s := shardName.FindStringSubmatch(e.Name())
			if s != nil && strings.EqualFold(s[1], m[1]) && s[3] == m[3] && strings.EqualFold(s[4], m[4]) && fsx.Regular(e.Type()) {
				out = append(out, ModelFile{Name: e.Name(), Role: roleShard, Size: sizeOf(e), path: filepath.Join(dir, e.Name())})
			}
		}
		slices.SortFunc(out, func(a, b ModelFile) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	} else if i := slices.IndexFunc(entries, func(e os.DirEntry) bool { return e.Name() == name }); i >= 0 {
		out = append(out, ModelFile{Name: name, Role: roleModel, Size: sizeOf(entries[i]), path: abs})
	}
	if len(out) == 0 {
		out = append(out, ModelFile{Name: name, Role: roleModel, Size: size, Missing: true, path: abs})
	}
	for _, b := range l.besidesListed(roots, dir, name, entries) {
		out = append(out, ModelFile{Name: filepath.Base(b.path), Role: b.role, Size: b.size, Elsewhere: filepath.Dir(b.path) != dir, path: b.path})
	}
	stem := strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))
	for _, e := range entries {
		if strings.ToLower(e.Name()) == stem+".txt" && fsx.Regular(e.Type()) {
			out = append(out, ModelFile{Name: e.Name(), Role: roleTriggers, Size: sizeOf(e), path: filepath.Join(dir, e.Name())})
		}
	}
	return out, nil
}

// VersionList is the versions of a model the library holds.
type VersionList struct {
	Items []Model `json:"items"` // newest version first, the model itself among them
	// Newer is the version newer than the model that its last update check
	// found, which the library doesn't hold; null for none.
	Newer *Update `json:"newer"`
	By    string  `json:"by"`  // what ties them: "civitai" (a Civitai model), "huggingface" or "modelscope" (a repository), "" for the model alone
	Key   string  `json:"key"` // the Civitai model's id, or the repository
}

// CivitaiModelSQL is the id of the Civitai model a row of model_details
// describes: our record's, else another tool's file's. It is the text of its
// index (store/migrations/0023_baseline.sql) character for character, or a
// statement stops going by the index and nothing says so; a statement that
// joins the table names no other column meta.
const CivitaiModelSQL = `coalesce(json_extract(meta, '$.modelId'), json_extract(meta, '$.civitai.Model'))`

// The models of one Civitai model, and of one repository: each as its index
// (store/migrations/0023_baseline.sql) has it.
const (
	byCivitaiModel = `id IN (SELECT model_id FROM model_details
		WHERE ` + CivitaiModelSQL + ` = ?)`
	byRepo = `json_extract(identity, '$.service') = ? AND json_extract(identity, '$.repo') = ?`
)

// ModelVersions lists the models in the library that are versions of the same
// model as id: files of the same Civitai model, or of the same repository.
func (l *Library) ModelVersions(ctx context.Context, id int64) (VersionList, error) {
	out := VersionList{Items: []Model{}}
	where, args, err := l.versionsOf(ctx, id, &out)
	if err != nil {
		return out, err
	}
	rows, err := l.db.Read().QueryContext(ctx, `SELECT `+modelColumns+` FROM models WHERE `+where+`
		ORDER BY version_num IS NULL, version_num DESC, added_ms DESC, id LIMIT ?`, append(args, MaxWindow)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		m, err := scanModel(rows)
		if err != nil {
			return out, err
		}
		out.Items = append(out.Items, m)
	}
	return out, rows.Err()
}

// versionsOf answers what picks the versions of model id out of models, and
// fills in out, when given, what ties them and the newer version found.
func (l *Library) versionsOf(ctx context.Context, id int64, out *VersionList) (string, []any, error) {
	var (
		civitai              sql.NullInt64
		service, repo        sql.NullString
		update, updateTo     string
		where, args, by, key = `id = ?`, []any{id}, "", ""
	)
	err := l.db.Read().QueryRowContext(ctx, `SELECT `+CivitaiModelSQL+`,
		json_extract(m.identity, '$.service'), json_extract(m.identity, '$.repo'), m.update_state, coalesce(m.update_to, '')
		FROM models m LEFT JOIN model_details d ON d.model_id = m.id WHERE m.id = ?`, id).Scan(&civitai, &service, &repo, &update, &updateTo)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, errNoModel
	} else if err != nil {
		return "", nil, err
	}
	switch {
	case civitai.Valid && civitai.Int64 > 0:
		by, key = "civitai", strconv.FormatInt(civitai.Int64, 10)
		where, args = byCivitaiModel, []any{civitai.Int64}
	case service.Valid && repo.Valid && repo.String != "":
		by, key = service.String, repo.String
		where, args = byRepo, []any{service.String, repo.String}
	}
	if out != nil {
		out.By, out.Key = by, key
		if update == "update" {
			var to UpdateTo
			json.Unmarshal([]byte(updateTo), &to)
			out.Newer = &Update{State: "update", Name: to.Name}
		}
	}
	return where, args, nil
}

// FolderLocation is where a folder in a library folder is, for showing it in
// Explorer: named by the library folder's id and a path inside it.
func (l *Library) FolderLocation(ctx context.Context, f Folder) (string, error) {
	roots, err := l.Roots(ctx)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(roots, func(r Root) bool { return r.ID == f.Root })
	if i < 0 {
		return "", apperr.Invalidf("root", "There is no such library folder.")
	}
	rel, err := safepath.Rel(f.Path)
	if err != nil {
		return "", apperr.Invalidf("path", "A folder is named by a path inside its library folder.")
	}
	dir, err := safepath.Join(roots[i].Path, rel)
	if err != nil {
		return "", apperr.Invalidf("path", "A folder is named by a path inside its library folder.")
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return "", apperr.New(apperr.NotFound, "That folder no longer exists.")
	}
	return dir, nil
}

// ModelFileLocation is where one of a model's files is, for showing it in
// Explorer: named as ModelFiles names it, and found only in that listing, so
// the page can't name any other file. The listing holds only files that
// are there, the model's own aside: one gone since it was read is refused,
// and the model's own file gone answers its folder.
func (l *Library) ModelFileLocation(ctx context.Context, id int64, name string) (string, error) {
	files, err := l.ModelFiles(ctx, id)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(files, func(f ModelFile) bool { return f.Name == name })
	if i < 0 {
		return "", apperr.Invalidf("file", "That isn't one of the model's files.")
	}
	for _, p := range []string{files[i].path, filepath.Dir(files[i].path)} {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", apperr.New(apperr.NotFound, "The file and its folder no longer exist.")
}

// ModelLocation is where a model's file is, for showing it in Explorer; its
// folder when the file isn't there.
func (l *Library) ModelLocation(ctx context.Context, id int64) (string, error) {
	var root, rel string
	err := l.db.Read().QueryRowContext(ctx, `SELECT root_id, rel_path FROM models WHERE id = ?`, id).Scan(&root, &rel)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errNoModel
	} else if err != nil {
		return "", err
	}
	abs, err := l.modelPath(ctx, root, rel)
	if err != nil {
		return "", err
	}
	for _, p := range []string{abs, filepath.Dir(abs)} {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", apperr.New(apperr.NotFound, "The model's file and its folder no longer exist.")
}
