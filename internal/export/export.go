// Package export writes a library's notes, marks and collections to a file,
// and restores them from one (docs/spec.md, § 10 "Export and restore").
//
// An export lists each present or offloaded model by what finds it again on
// another PC (its file name, size, SHA256 and identity) with what the person
// said of it.
// Restore reads one sent as data, never by its path, checks every field
// (docs/security.md, "Exports and restores"), and previews what it would
// change: the models here get their notes, marks and collections, the rest
// can be downloaded. Nothing in a file is a path that is written to: a
// download's folder is a library folder's id and a relative path safepath
// takes, and a model's own file and folder names, which may be any a library
// holds, are otherwise only matched and shown.
// The library writes the rows; this package reads them and plans.
package export

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/logging"
	"github.com/doatech/modelgrimoire/internal/queue"
	"github.com/doatech/modelgrimoire/internal/store"
)

// Format names an export file; Version is the one this build writes and
// reads.
const (
	Format = "model-grimoire-library"
	// Version 2 adds a model's linked and linkedFile: a file that
	// holds them is one an older build refuses, as made by a newer one.
	Version = 2
)

// MaxFile is the largest export Restore reads (docs/security.md, "The local server", 9).
const MaxFile = 32 << 20

// File is an export (spec § 10, "Export and restore"). Format comes first, so the page
// can tell an export from a workflow by its first bytes.
type File struct {
	Format      string    `json:"format"`
	Version     int       `json:"version"`
	App         string    `json:"app"`      // the version that wrote it
	Exported    time.Time `json:"exported"` // when
	Collections []string  `json:"collections"`
	Models      []Model   `json:"models"`
}

// Model is a present or offloaded model as an export lists it.
type Model struct {
	File     string          `json:"file"`     // its file name (the first shard's)
	Size     int64           `json:"size"`     // all shards together
	SHA256   string          `json:"sha256"`   // "" when not hashed
	Identity json.RawMessage `json:"identity"` // canonical JSON, credentials stripped; null when not known
	// Linked is the file of a page the person linked the model to by hand
	//, as an identity is written, and LinkedFile its name there: only
	// for a model with no identity, and never proof of what its file is.
	Linked      json.RawMessage `json:"linked,omitempty"`
	LinkedFile  string          `json:"linkedFile,omitempty"`
	Source      string          `json:"source"`  // civitai, huggingface, modelscope, direct, or ""
	Library     string          `json:"library"` // its library folder's label
	Folder      string          `json:"folder"`  // relative, forward slashes; "" for the library folder itself
	Kind        string          `json:"kind"`
	Base        string          `json:"base"`
	Title       string          `json:"title"`
	Note        string          `json:"note"`
	Mark        string          `json:"mark"`  // keep, remove or ""
	Adult       *bool           `json:"adult"` // the person's mark; null: as the service says
	Collections []string        `json:"collections"`
}

// Options are what exports and restores need.
type Options struct {
	Library *library.Library
	Queue   *queue.Queue // nil: missing models can't be downloaded
	Jobs    *jobs.Runner
	App     string // this build's version, written into exports
	Log     *slog.Logger
}

// Service exports and restores.
type Service struct {
	db   *store.Store
	opts Options
	log  *slog.Logger

	mu       sync.Mutex
	previews map[string]kept // by confirm value
}

// kept is a previewed file Apply can take.
type kept struct {
	f    *File
	made time.Time
}

// New builds the service.
func New(db *store.Store, opts Options) *Service {
	return &Service{db: db, opts: opts, log: opts.Log.With("component", "export"), previews: map[string]kept{}}
}

// FileName is an export's name for a day: model-grimoire-library-2026-11-02.json.
func FileName(day time.Time) string {
	return "model-grimoire-library-" + day.Format("2006-01-02") + ".json"
}

// Export starts a job that writes the library's export at path, never over a
// file: a name taken takes the next free one. path is where the person
// chose in the save dialog. Its Activity entry says where it went.
func (s *Service) Export(ctx context.Context, path string) (jobs.Job, error) {
	if s.opts.Jobs == nil {
		return jobs.Job{}, apperr.New(apperr.Conflict, "The library can't be exported here.")
	}
	return s.opts.Jobs.Add(ctx, jobs.Spec{Kind: "export", Lane: jobs.Light, Title: "Exporting the library", ByPerson: true},
		func(ctx context.Context, t *jobs.Task) error { return s.export(ctx, t, path) })
}

// export is the export's job: it writes the file, and its Activity entry
// whatever happens, even when it fails or is stopped.
func (s *Service) export(ctx context.Context, t *jobs.Task, path string) error {
	text := "Exporting the library was stopped."
	written, n, left, err := s.write(ctx, path)
	switch {
	case err == nil:
		s.log.Info("library exported", "file", written, "models", n, "left", len(left))
		text = fmt.Sprintf("Exported %s to %s.", plural(n, "model"), written)
		// The file's name is a row's, of any length and on any number of
		// lines: one line of it, as an entry is.
		switch len(left) {
		case 0:
		case 1:
			text += fmt.Sprintf(" 1 model was left out, as a restore couldn't read it back (%s).", apperr.Said(left[0]))
		default:
			text += fmt.Sprintf(" %s were left out, as a restore couldn't read them back (the first, %s).", plural(len(left), "model"), apperr.Said(left[0]))
		}
	case ctx.Err() == nil:
		text = "The library couldn't be exported: " + apperr.Part(apperr.From(err).Message) + "."
	}
	if _, aerr := s.opts.Jobs.AddActivity(context.WithoutCancel(ctx), "library.exported", text, jobs.Ref{"job": t.ID()}); aerr != nil {
		if err == nil {
			return aerr
		}
		s.log.Warn("couldn't add the export to Activity", "err", aerr)
	}
	return err
}

// write writes the export at path, or under the next free name there, and
// answers the file written, how many models it lists and those it left out
// (encode).
func (s *Service) write(ctx context.Context, path string) (string, int, []string, error) {
	f, err := s.read(ctx)
	if err != nil {
		return "", 0, nil, err
	}
	data, left, err := encode(f)
	if err != nil {
		return "", 0, nil, err
	}
	if len(data) > MaxFile {
		return "", 0, nil, apperr.New("too_large", fmt.Sprintf("The export would be %d MB, larger than the 32 MB Restore can read.", len(data)>>20))
	}
	names := append([]string{filepath.Base(path)}, nextNames(filepath.Base(path))...)
	written, err := fsx.WriteNew(filepath.Dir(path), names, data)
	if err != nil {
		why := "Choose another folder."
		if errors.Is(err, fsx.ErrNamesTaken) {
			why = "Every file name for the export is already taken in that folder. Choose another folder."
		}
		return "", 0, nil, apperr.Wrap(err, "write_failed", "The export couldn't be saved in that folder. "+why)
	}
	return written, len(f.Models) - len(left), left, nil
}

// nextNames are the names after name: name-2.json, name-3.json, …
func nextNames(name string) []string {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	out := make([]string, 0, 98)
	for i := 2; i < 100; i++ {
		out = append(out, stem+"-"+strconv.Itoa(i)+ext)
	}
	return out
}

// encode writes a file a model to a line, so a diff of two exports reads.
// Each line is read back as Read reads it before it is written, so the
// library's own export always reads back (docs/conventions.md, "Rows and
// jobs"): Read takes whatever a library can hold, and should a row hold what
// it refuses the whole file for, that model is left out, and answered as its
// file's name and why.
func encode(f *File) ([]byte, []string, error) {
	models := f.Models
	head := *f
	head.Models = nil
	b, err := marshal(head)
	if err != nil {
		return nil, nil, err
	}
	var buf bytes.Buffer
	var left []string
	wrote := false
	// The head without its last "null}", then the models one per line.
	buf.Write(bytes.TrimSuffix(b, []byte("null}")))
	buf.WriteString("[")
	for _, m := range models {
		mb, err := marshal(m)
		if err != nil {
			return nil, nil, err
		}
		if why := unreadable(mb); why != "" {
			left = append(left, shortName(m.File)+": "+why)
			continue
		}
		if wrote {
			buf.WriteString(",")
		}
		wrote = true
		buf.WriteString("\n")
		buf.Write(mb)
	}
	buf.WriteString("\n]}\n")
	return buf.Bytes(), left, nil
}

// unreadable is why Read would refuse the file for a model's line, without
// its full stop; "" when it reads.
func unreadable(line []byte) string {
	var back Model
	if err := strict(line, &back); err != nil {
		return "it isn't a model as an export lists one"
	}
	if r := checkModel(&back); r != nil {
		return strings.TrimSuffix(r.Why, ".")
	}
	return ""
}

func marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// read reads the present and offloaded models, in the library folders' order, then by
// folder and name.
func (s *Service) read(ctx context.Context) (*File, error) {
	f := &File{Format: Format, Version: Version, App: s.opts.App, Exported: time.Now().UTC().Truncate(time.Second),
		Collections: []string{}, Models: []Model{}}
	db := s.db.Read()
	rows, err := db.QueryContext(ctx, `SELECT name FROM collections ORDER BY builtin = 'favourites' DESC, name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return nil, err
		}
		f.Collections = append(f.Collections, n)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	in := map[int64][]string{}
	rows, err = db.QueryContext(ctx, `SELECT cm.model_id, c.name FROM collection_models cm JOIN collections c ON c.id = cm.collection_id
		ORDER BY c.builtin = 'favourites' DESC, c.name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var n string
		if err := rows.Scan(&id, &n); err != nil {
			rows.Close()
			return nil, err
		}
		in[id] = append(in[id], n)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = db.QueryContext(ctx, `SELECT m.id, m.name, m.size, coalesce(m.sha256, ''), coalesce(m.identity, ''), coalesce(m.linked, ''),
		m.linked_file, m.source, r.label, m.dir, m.kind, m.base, m.title, m.note, m.mark, m.adult
		FROM models m JOIN roots r ON r.id = m.root_id WHERE (m.state = 'present' OR m.offloaded_ms IS NOT NULL)
		ORDER BY r.position, m.dir, m.name COLLATE NOCASE, m.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var m Model
		var id int64
		var identity, linked, linkedFile, dir string
		var adult sql.NullBool
		if err := rows.Scan(&id, &m.File, &m.Size, &m.SHA256, &identity, &linked, &linkedFile, &m.Source, &m.Library, &dir, &m.Kind, &m.Base,
			&m.Title, &m.Note, &m.Mark, &adult); err != nil {
			return nil, err
		}
		m.Folder = strings.TrimSuffix(dir, "/")
		// What a service or another tool's file gave is kept as it was, but
		// a NUL, the one thing a title or base can't carry here (Read), is
		// left out: the library's own export is always read back.
		m.Title, m.Base = strings.ReplaceAll(m.Title, "\x00", ""), strings.ReplaceAll(m.Base, "\x00", "")
		m.Identity = json.RawMessage("null")
		// An identity longer than the reader takes (a direct link of a
		// very long path) is left out, as a NUL is: the model keeps what
		// the person said of it, and has no link to download it from.
		if id := stripped(identity); id != "" && len(id) <= maxIdentity {
			m.Identity = json.RawMessage(id)
		} else if to := stripped(linked); to != "" && id == "" {
			m.Linked, m.LinkedFile = json.RawMessage(to), linkedFile
		}
		if adult.Valid {
			m.Adult = &adult.Bool
		}
		m.Collections = in[id]
		if m.Collections == nil {
			m.Collections = []string{}
		}
		f.Models = append(f.Models, m)
	}
	return f, rows.Err()
}

// stripped is an identity without credentials: a direct link's user name,
// query and fragment go, as the log writes links (the query may sign it).
// "" for none.
func stripped(identity string) string {
	if identity == "" {
		return ""
	}
	var id map[string]any
	dec := json.NewDecoder(strings.NewReader(identity))
	dec.UseNumber()
	if dec.Decode(&id) != nil {
		return ""
	}
	if link, ok := id["url"].(string); ok {
		u, err := url.Parse(link)
		if err != nil {
			return ""
		}
		id["url"] = logging.URL(u)
	}
	b, err := json.Marshal(id) // sorted keys: canonical
	if err != nil {
		return ""
	}
	return string(b)
}

// plural is "1 model", "2,000 models".
func plural(n int, one string) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if n == 1 {
		return s + " " + one
	}
	return s + " " + one + "s"
}
