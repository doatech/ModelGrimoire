package library

// Reading a model file and what sits beside it, and writing what they say
// over what the library had: the scan's per-file work, which a finished
// download goes through too (docs/spec.md, § 6).

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/classify"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/hashing"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/layout"
	"github.com/doatech/modelgrimoire/internal/previews"
	"github.com/doatech/modelgrimoire/internal/query"
	"github.com/doatech/modelgrimoire/internal/safepath"
	"github.com/doatech/modelgrimoire/internal/sidecar"
	"github.com/doatech/modelgrimoire/internal/source"
)

// facts is what reading a new or changed file found.
type facts struct {
	key, fp, autoV1 string
	header          *classify.Header // nil when it couldn't be read
	beside          besideFacts
}

// inspect reads a model file: its key, header, fingerprint and AutoV1, and
// the files beside it. A file that can't be opened is known by its folder,
// name and those files alone, and read again by the next scan.
func (l *Library) inspect(abs string, f found) facts {
	x := facts{beside: l.readBesides(f.besides, f.size)}
	file, err := fsx.OpenRead(abs)
	if err != nil {
		l.log.Info("couldn't read a model file", "file", abs, "err", err)
		return x
	}
	defer file.Close()
	x.key, _ = fsx.FileKey(file)
	x.header = readHeader(file, f.head, f.name())
	if x.fp, err = hashing.Fingerprint(file, f.head); err != nil {
		l.log.Info("couldn't fingerprint a model file", "file", abs, "err", err)
	}
	x.autoV1, _ = hashing.AutoV1(file, f.head)
	return x
}

// readHeader reads a file's header: its first 256 KiB, then as much as the
// header says it needs, up to classify's cap. nil when it isn't one classify
// reads.
func readHeader(r io.ReaderAt, size int64, name string) *classify.Header {
	n := min(size, headFirst)
	for {
		buf := make([]byte, n)
		k, err := r.ReadAt(buf, 0)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil
		}
		h, err := classify.Parse(buf[:k], size, name)
		var short *classify.ShortError
		if errors.As(err, &short) && short.Need > n && short.Need <= headMost && int64(k) == n {
			n = short.Need
			continue
		}
		if err != nil {
			return nil
		}
		return &h
	}
}

// values are a model's columns as a write sets them.
type values struct {
	name                    string
	shards                  int
	size, mtime             int64
	fileKey, fp, autoV1     any
	kind, kindFrom          string
	disagrees               bool
	base, format, precision string
	dim                     any
	sha256, sha256MTime     any
	identity                any
	linked                  any // a hand link's file: set only with no identity
	linkedFile              string
	// claimed says another tool's file names the hash of a model linked by
	// hand: the link stays in these values, and whoever writes them unlinks
	// the model first (Library.unlinkClaimed), which then takes the claim.
	claimed                bool
	source, title, version string
	site                   string // the host of the page its details came from
	versionNum             any
	triggers, note         string
	adult                  any
	serviceAdult           bool
	hasRecord, hasPreview  bool
	besides, search        string
	header, meta           any // model_details: nil keeps what is there
}

// HeaderReading counts the readings of a header a row can hold: it goes up
// when a build makes something else of the same file, so that a scan reads
// again the rows an older build wrote (models.header_read; 0 is a row from
// before they were counted). 1 names a mixed-precision file by its lowest
// type and what it is mixed with; 2 marks a file named as a pickle as able
// to run code, whatever its first bytes read as.
const HeaderReading = 2

// valueCols are the columns a write sets, each with its value in values.
// header and meta are model_details', and aren't here.
var valueCols = []column[values]{
	{sql: "name", at: func(v *values) any { return v.name }},
	{sql: "shards", at: func(v *values) any { return v.shards }},
	{sql: "size", at: func(v *values) any { return v.size }},
	{sql: "mtime_ms", at: func(v *values) any { return v.mtime }},
	{sql: "file_key", at: func(v *values) any { return v.fileKey }},
	{sql: "fingerprint", at: func(v *values) any { return v.fp }},
	{sql: "autov1", at: func(v *values) any { return v.autoV1 }},
	{sql: "kind", at: func(v *values) any { return v.kind }},
	{sql: "kind_source", at: func(v *values) any { return v.kindFrom }},
	{sql: "kind_disagrees", at: func(v *values) any { return v.disagrees }},
	{sql: "base", at: func(v *values) any { return v.base }, wrap: true},
	{sql: "format", at: func(v *values) any { return v.format }},
	{sql: "precision", at: func(v *values) any { return v.precision }},
	{sql: "header_read", at: func(*values) any { return HeaderReading }},
	{sql: "dim", at: func(v *values) any { return v.dim }},
	{sql: "sha256", at: func(v *values) any { return v.sha256 }},
	{sql: "sha256_mtime_ms", at: func(v *values) any { return v.sha256MTime }},
	{sql: "identity", at: func(v *values) any { return v.identity }},
	{sql: "linked", at: func(v *values) any { return v.linked }},
	{sql: "linked_file", at: func(v *values) any { return v.linkedFile }},
	{sql: "source", at: func(v *values) any { return v.source }},
	{sql: "site", at: func(v *values) any { return v.site }},
	{sql: "title", at: func(v *values) any { return v.title }},
	{sql: "version_name", at: func(v *values) any { return v.version }},
	{sql: "version_num", at: func(v *values) any { return v.versionNum }},
	{sql: "triggers", at: func(v *values) any { return v.triggers }},
	{sql: "note", at: func(v *values) any { return v.note }, wrap: true},
	{sql: "adult", at: func(v *values) any { return v.adult }},
	{sql: "service_adult", at: func(v *values) any { return v.serviceAdult }},
	{sql: "has_record", at: func(v *values) any { return v.hasRecord }},
	{sql: "has_preview", at: func(v *values) any { return v.hasPreview }},
	{sql: "besides", at: func(v *values) any { return v.besides }},
	{sql: "search", at: func(v *values) any { return v.search }},
}

// valueColumns are valueCols' names, and valueSet is "name = ?, shards = ?, …"
// for them.
var (
	valueColumns = columnList(valueCols)
	valueSet     = func() string {
		var parts []string
		for _, c := range valueCols {
			parts = append(parts, c.sql+" = ?")
		}
		return strings.Join(parts, ", ")
	}()
)

// args are the values of valueCols, in order.
func (v values) args() []any { return columnValues(valueCols, &v) }

// The statements that write a model's values: a new row, and over a row.
var (
	insertModel = `INSERT INTO models (root_id, rel_path, added_ms, seen_ms, ` + valueColumns + `)
			VALUES (?, ?, ?, ?` + strings.Repeat(", ?", len(valueCols)) + `) RETURNING id`
	updateModel = `UPDATE models SET state = 'present', seen_ms = ?, ` + valueSet + ` WHERE id = ?`
)

// merge is what a model is once read: what the file and the files beside it
// say, over what the library had (e, nil for a new model). Our record is the
// service's word and the person's; other tools' files fill what it leaves
// empty; what neither says stays as it was. A kind the person gave stays
// theirs; a hash stays only for the size and time it was computed for.
func (l *Library) merge(e *known, f found, x facts) values {
	if e == nil {
		e = &known{}
	}
	b := x.beside
	v := values{name: f.name(), shards: f.shards, size: f.size, mtime: f.mtime, fileKey: nullable(x.key), fp: nullable(x.fp),
		autoV1: nullable(x.autoV1), hasRecord: b.hasRecord, hasPreview: b.hasPreview, besides: b.sig}

	// The hash is asked of the file found, not of the row: its size and time
	// are the row's only once this is written.
	sum := e.hashOf(f.size, f.mtime)
	if sum == "" {
		sum = b.sha256
	}
	if sum != "" {
		v.sha256, v.sha256MTime = sum, f.mtime
	}
	id, src := b.identity, b.source
	if id == "" {
		switch c := b.claimFor(sum); {
		case c != "" && (b.linked != "" || e.linked != ""):
			// A hash another tool's file names identifies a model linked by
			// hand only once it is unlinked: its row and our record hold the
			// page's word, which must go with the link, never stay under the
			// claim's identity. Until then it is linked as it was.
			v.claimed = true
		case c != "":
			id, src = c, source.Civitai
		case e.identity != "":
			id = e.identity
		}
	}
	v.identity = nullable(id)
	// A page kept by hand holds only while nothing proves what the
	// file is: an identity, however it came, takes its place.
	if id == "" {
		if b.linked != "" {
			v.linked, v.linkedFile = b.linked, b.linkedFile
		} else if e.linked != "" {
			v.linked, v.linkedFile = e.linked, e.linkedFile
		}
	}
	v.source = cmpOr(src, e.source)
	// What the details came from goes with them: our record's page, else
	// what the row says (other tools' files name no site, and change none).
	v.site = cmpOr(b.site, e.site)
	v.title = cmpOr(b.title, e.title)
	v.version = cmpOr(b.version, e.version)
	v.versionNum = versionNumber(v.version)
	v.triggers = cmpOr(strings.Join(b.triggers, ", "), e.triggers)
	v.note = cmpOr(b.note, e.note)
	if a := cmpPtr(b.adult, e.adult); a != nil {
		v.adult = *a
	}
	v.serviceAdult = e.serviceAdult
	if b.service != nil {
		v.serviceAdult = *b.service
	}

	in := classify.Input{Header: x.header, Name: f.name(), Folder: f.dir(), ServiceKind: b.serviceKind,
		ServiceBase: b.serviceBase, SidecarBase: b.sidecarBase}
	if in.ServiceKind == "" && e.kindFrom == classify.FromService {
		in.ServiceKind = layout.Kind(e.kind)
	}
	if in.ServiceBase == "" && e.source != "" {
		in.ServiceBase = e.base // what the service said when it was downloaded
	}
	res := classify.Classify(in)
	v.kind, v.kindFrom, v.disagrees, v.base = string(res.Kind), res.From, res.Disagrees, res.Base
	switch {
	case b.personKind != "":
		v.kind, v.kindFrom = string(b.personKind), "person"
	case e.kindFrom == "person":
		v.kind, v.kindFrom = e.kind, "person"
	}
	if x.header != nil {
		v.format = string(x.header.Format)
	}
	v.precision = res.Summary.Name()
	if res.Summary.Dim > 0 {
		v.dim = res.Summary.Dim
	}
	v.search = searchText(v.name, v.title, v.triggers, v.note)
	v.header = detailOf(x.header, res)
	v.meta = b.meta.json()
	thumb := false
	if pic := res.Summary.Thumbnail; len(pic) > 0 && x.fp != "" {
		thumb = l.keepThumbnail(x.fp, pic)
	}
	// Any picture to show: one beside it, its samples, its header's.
	v.hasPreview = b.hasPreview || hasSamples(b.meta) || thumb
	return v
}

// siteOf is the host of a service's page, as a model's site: civitai.com or
// civitai.red for Civitai's, whichever the app asked; "" for none.
func siteOf(page string) string {
	u, err := url.Parse(page)
	if err != nil || u.Scheme != "https" {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func cmpPtr[T any](a, b *T) *T {
	if a != nil {
		return a
	}
	return b
}

// versionWords reads a version's number from its name: "v1.2", "ver 2",
// "version 2.1", or a name that is only a number.
var versionWords = regexp.MustCompile(`(?i)(?:^|[^a-z])(?:v|ver\.?|version)\s*(\d+(?:\.\d+)?)|^\s*(\d+(?:\.\d+)?)\s*$`)

// versionNumber is a version name's number, nil when it has none: its
// parts as whole numbers, the minor in thousandths, so v1.10 is after v1.9
// (1.010, 1.009), as people number versions.
func versionNumber(name string) any {
	m := versionWords.FindStringSubmatch(name)
	if m == nil {
		return nil
	}
	major, minor, _ := strings.Cut(cmpOr(m[1], m[2]), ".")
	a, err := strconv.Atoi(major)
	if err != nil {
		return nil
	}
	b := 0
	if minor != "" {
		if b, err = strconv.Atoi(minor); err != nil {
			return nil
		}
	}
	return float64(a) + float64(min(b, 999))/1000
}

// keepThumbnail writes a header's embedded picture to the cache, named by the
// model's fingerprint, unless it is there or isn't a picture we keep, and
// reports whether it is there.
func (l *Library) keepThumbnail(fp string, pic []byte) bool {
	if l.opts.Cache == "" {
		return false
	}
	typ, ext, ok := previews.Sniff(pic)
	if !ok || !strings.HasPrefix(typ, "image/") || len(pic) > previews.MaxSize {
		return false
	}
	dir := filepath.Join(l.opts.Cache, "thumbnails")
	p := filepath.Join(dir, fp+ext)
	if _, err := os.Stat(p); err == nil {
		return true
	}
	err := os.MkdirAll(dir, 0o700)
	if err == nil {
		err = fsx.WriteFileAtomic(p, pic, 0o600)
	}
	if err != nil {
		l.log.Warn("couldn't keep a header's thumbnail", "err", err)
		return false
	}
	return true
}

// headerDetail is what model_details keeps of a header, for a model's
// Metadata tab.
type headerDetail struct {
	Format     classify.Format   `json:"format"`
	Tensors    int64             `json:"tensors"`
	CanRunCode bool              `json:"canRunCode,omitempty"`
	Meta       map[string]string `json:"meta,omitempty"`    // safetensors' __metadata__ or a GGUF's key/values, each cut short
	Entries    []string          `json:"entries,omitempty"` // a zipped pickle's
	Summary    classify.Summary  `json:"summary"`
	Kind       string            `json:"kind,omitempty"` // what the header says, and why
	Reason     string            `json:"reason,omitempty"`
}

func detailOf(h *classify.Header, res classify.Result) any {
	if h == nil {
		return nil
	}
	d := headerDetail{Format: h.Format, Tensors: h.TensorCount, CanRunCode: h.CanRunCode, Summary: res.Summary,
		Kind: string(res.HeaderKind)}
	if res.From == classify.FromHeader {
		d.Reason = res.Reason
	}
	if d.Tensors == 0 {
		d.Tensors = int64(len(h.Tensors))
	}
	var keys []string
	for k := range h.Meta {
		if k != "modelspec.thumbnail" { // a picture: a file in the cache
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	for _, k := range keys[:min(len(keys), maxMetaKeys)] {
		if d.Meta == nil {
			d.Meta = map[string]string{}
		}
		v := h.Meta[k]
		if len(v) > maxMetaValue {
			v = clip(v, maxMetaValue) + "…"
		}
		d.Meta[k] = v
	}
	d.Entries = h.Entries[:min(len(h.Entries), maxMetaKeys)]
	b, _ := json.Marshal(d)
	return string(b)
}

// clip cuts s to at most n bytes, on a character's edge.
func clip(s string, n int) string {
	for n > 0 && n < len(s) && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:min(n, len(s))]
}

// searchText is what plain words search in a model: its name, title,
// trigger words and note, folded (docs/spec.md, § 6 "Searching").
func searchText(name, title, triggers, note string) string {
	return query.Fold(strings.Join([]string{name, title, triggers, note}, " "))
}

// write is one change a scan makes to a model.
type write struct {
	m      *known // the model it was; nil for a new one
	moved  bool   // m was elsewhere: the new file is it
	root   Root
	f      found
	facts  facts
	values values
	// Or a change of state only.
	back, missing, remove int64
	// Or its file key only: m's file is another than its row says, of the
	// same size and time (rekeyed).
	key string
	// journal is a moved model's id: its move's journal row goes with this
	// write, in the same transaction (move.go).
	journal int64
}

// writer writes a scan's changes in transactions of up to 500 rows, each
// followed by one event. Each row keeps its file's header, which a row
// found at its place meanwhile is read again with; a header of kohya's tags
// or a picture holds megabytes, so fewer rows go while their headers are big.
type writer struct {
	l     *Library
	rows  []write
	held  int // about how many bytes the rows' headers hold
	err   error
	wrote bool
	count int
	// within, when set, is how long a row is held at most: a move or a
	// delete goes a model at a time, and a model done shows as done.
	within time.Duration
	since  time.Time // when the oldest row held was added
}

func (l *Library) newWriter() *writer { return &writer{l: l} }

// newTimedWriter is a writer for a move or a delete: its rows also go once
// the oldest has waited l.heldFor (a second), at the next add or due.
func (l *Library) newTimedWriter() *writer { return &writer{l: l, within: l.heldFor} }

func (w *writer) add(r write) {
	if len(w.rows) == 0 {
		w.since = time.Now()
	}
	w.rows = append(w.rows, r)
	w.held += weight(r.facts.header)
	if len(w.rows) >= batchRows || w.held >= w.l.batchHeld {
		w.flush()
		return
	}
	w.due()
}

// due writes what is held once the oldest row has waited its time; a long
// step (a copy across drives) asks as it goes.
func (w *writer) due() {
	if w.within > 0 && len(w.rows) > 0 && time.Since(w.since) >= w.within {
		w.flush()
	}
}

// weight is about how many bytes a read header holds.
func weight(h *classify.Header) int {
	if h == nil {
		return 0
	}
	n := 0
	for k, v := range h.Meta {
		n += len(k) + len(v)
	}
	for _, t := range h.Tensors {
		n += len(t.Name) + 64 // its type and shape
	}
	for _, e := range h.Entries {
		n += len(e)
	}
	return n
}

// flush writes what is held. A failure stops the scan; the batches before it
// stay written. It runs to the end even when the job was stopped, so what was
// read isn't lost.
func (w *writer) flush() {
	if len(w.rows) == 0 || w.err != nil {
		w.rows, w.held = w.rows[:0], 0
		return
	}
	ctx := context.Background()
	var changed, removed []int64
	now := time.Now().UnixMilli()
	err := w.l.db.Write(ctx, func(tx *sql.Tx) error {
		changed, removed = changed[:0], removed[:0]
		roots, err := listRoots(ctx, tx)
		if err != nil {
			return err
		}
		live := map[string]bool{}
		for _, r := range roots {
			live[r.ID] = true
		}
		for _, r := range w.rows {
			if r.journal != 0 {
				if _, err := tx.ExecContext(ctx, `DELETE FROM moves WHERE model_id = ?`, r.journal); err != nil {
					return err
				}
			}
			switch {
			case r.journal != 0 && r.m == nil && r.remove == 0:
				// A move undone or tidied: only its journal row goes.
			case r.remove != 0:
				if _, err := tx.ExecContext(ctx, `DELETE FROM models WHERE id = ?`, r.remove); err != nil {
					return err
				}
				removed = append(removed, r.remove)
			case r.missing != 0:
				if _, err := tx.ExecContext(ctx, `UPDATE models SET state = 'missing' WHERE id = ? AND state = 'present'`, r.missing); err != nil {
					return err
				}
				changed = append(changed, r.missing)
			case r.back != 0:
				if _, err := tx.ExecContext(ctx, `UPDATE models SET state = 'present', seen_ms = ? WHERE id = ?`, now, r.back); err != nil {
					return err
				}
				changed = append(changed, r.back)
			case r.key != "":
				// Not over a key written since the scan read the row (a link
				// made, a move to another drive): that one is newer.
				res, err := tx.ExecContext(ctx, `UPDATE models SET file_key = ? WHERE id = ? AND coalesce(file_key, '') = ?`, r.key, r.m.id, r.m.fileKey)
				if err != nil {
					return err
				}
				if n, _ := res.RowsAffected(); n > 0 {
					changed = append(changed, r.m.id)
				}
			case !live[r.root.ID] || r.m != nil && !live[r.m.root]:
				// Its library folder was removed while the scan ran; were it
				// moved, the next scan finds it. A model moved into a folder
				// removed meanwhile left the library with it.
				if r.journal != 0 && r.m != nil && live[r.m.root] {
					if _, err := tx.ExecContext(ctx, `DELETE FROM models WHERE id = ?`, r.m.id); err != nil {
						return err
					}
					removed = append(removed, r.m.id)
				}
			default:
				if r.m != nil {
					e, err := scanKnown(tx.QueryRowContext(ctx, knownByID, r.m.id))
					if errors.Is(err, sql.ErrNoRows) {
						continue // removed since the scan read it; the next scan finds the file
					}
					if err != nil {
						return err
					}
					// Changed since the scan read it, or its note or adult
					// mark changed by the person (even back to what they
					// were): merged again, inside the write (a moved row
					// is, in writeModel).
					edited := w.l.personal.editsOf(r.m.id) != r.m.edits
					if !r.moved && (edited || !sameKnown(e, r.m)) {
						r.values = w.l.remerge(e, r, edited)
					}
				}
				id, err := w.l.writeModel(ctx, tx, r, now)
				if err != nil {
					return fmt.Errorf("writing %s: %w", r.f.rel, err)
				}
				changed = append(changed, id)
			}
		}
		return nil
	})
	w.rows, w.held = w.rows[:0], 0
	if err != nil {
		w.err = err
		return
	}
	// A delete's models are gone no longer once their rows are: SQLite gives
	// a removed top id to the next new model.
	w.l.personal.setGone(false, removed...)
	w.wrote = true
	w.count += len(changed) + len(removed)
	w.l.modelsWritten(changed, removed)
}

// personalSince takes the note and adult mark of the row as it is in the
// write, e, when they changed since it was read as m: a change saved since is
// newer than what the files said of them when read, even one back to what
// they were (edited, by the count of the person's changes). Else what was
// read of the files stays, as a scan reads them.
func (v *values) personalSince(e, m *known, edited bool) {
	if edited || e.note != m.note || !sameBool(e.adult, m.adult) {
		v.note, v.adult = e.note, nullBool(e.adult)
		v.search = searchText(v.name, v.title, v.triggers, v.note)
	}
}

// remerge is a changed row's values merged again with the row as it is now,
// e, not as the scan read it: what changed since (an identity, a restore)
// stays. A note or adult mark the person set since (edited, even back to
// what they were) is newer than what the files beside it said when they were
// read, so it stays as set.
func (l *Library) remerge(e *known, r write, edited bool) values {
	v := l.merge(e, r.f, r.facts)
	v.personalSince(e, r.m, edited)
	return v
}

// sameKnown reports whether two reads of a model's row hold the same.
func sameKnown(a, b *known) bool {
	x, y := *a, *b
	if !sameBool(x.adult, y.adult) {
		return false
	}
	x.adult, y.adult = nil, nil
	x.found, x.claimed, x.rm, x.edits = false, false, false, 0
	y.found, y.claimed, y.rm, y.edits = false, false, false, 0
	return x == y
}

// writeModel writes a new, changed or moved model, and answers its id. A row
// at the new file's place already (a download that finished meanwhile) takes
// what was read, merged with what it had; a model that was moved there is
// then left to go missing.
func (l *Library) writeModel(ctx context.Context, tx *sql.Tx, r write, now int64) (int64, error) {
	var id int64
	v := r.values
	switch {
	case r.m != nil && r.moved:
		var taken bool
		// Itself in another case (a rename in case) doesn't take the place.
		err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM models WHERE root_id = ? AND rel_path = ? AND id != ?)`,
			r.root.ID, r.f.rel, r.m.id).Scan(&taken)
		if err != nil {
			return 0, err
		}
		if !taken {
			if err := keepFormerName(ctx, tx, r.m.id, r.root.ID, r.f.rel, now); err != nil {
				return 0, err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE models SET root_id = ?, rel_path = ? WHERE id = ?`, r.root.ID, r.f.rel, r.m.id); err != nil {
				return 0, err
			}
			id = r.m.id
			// Merged with the row as it is now, not as the move read it: a
			// note or mark set while it moved stays, newer than what the
			// files beside it said when they were read.
			e, err := scanKnown(tx.QueryRowContext(ctx, knownByID, id))
			if err != nil {
				return 0, err
			}
			v = l.merge(e, r.f, r.facts)
			v.personalSince(e, r.m, l.personal.editsOf(id) != r.m.edits)
		}
	case r.m != nil:
		id = r.m.id
	}
	if id == 0 {
		e, err := modelAt(ctx, tx, r.root.ID, r.f.rel)
		switch {
		case err == nil:
			id, v = e.id, l.merge(e, r.f, r.facts)
		case !errors.Is(err, sql.ErrNoRows):
			return 0, err
		}
	}
	if id == 0 {
		args := append([]any{r.root.ID, r.f.rel, now, now}, v.args()...)
		err := tx.QueryRowContext(ctx, insertModel, args...).Scan(&id)
		if err != nil {
			return 0, err
		}
	} else if _, err := tx.ExecContext(ctx, updateModel,
		append(append([]any{now}, v.args()...), id)...); err != nil {
		return 0, err
	}
	if v.header != nil || v.meta != nil {
		if _, err := tx.ExecContext(ctx, `INSERT INTO model_details (model_id, header, meta) VALUES (?, ?, ?)
			ON CONFLICT (model_id) DO UPDATE SET header = coalesce(excluded.header, header), meta = coalesce(excluded.meta, meta)`,
			id, v.header, v.meta); err != nil {
			return 0, err
		}
	}
	return id, nil
}

// modelAt is the model at a root's relative path.
func modelAt(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, root, rel string) (*known, error) {
	return scanKnown(q.QueryRowContext(ctx, knownAt, root, rel))
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// besidesOf picks a model's files from its folder's other files, by
// lower-cased name, in a stable order.
func besidesOf(model, dir string, others map[string]fs.DirEntry) []besideFile {
	var out []besideFile
	lower := strings.ToLower(model)
	for _, name := range companionNames(lower) {
		e, ok := others[name]
		if !ok {
			continue
		}
		info, err := e.Info()
		if err != nil || !fsx.Regular(info.Mode()) {
			continue
		}
		out = append(out, besideFile{role: roleOf(lower, name), path: filepath.Join(dir, e.Name()), size: info.Size(), mtime: info.ModTime().UnixMilli()})
	}
	return out
}

// companionNames are the names a model's files beside it may have,
// lower-cased.
func companionNames(model string) []string {
	stem := strings.TrimSuffix(model, filepath.Ext(model))
	names := []string{model + ".json", stem + ".json", stem + ".metadata.json", stem + ".cm-info.json", stem + ".civitai.info"}
	for _, ext := range pictureExts {
		names = append(names, stem+ext, stem+".preview"+ext)
	}
	return names
}

// readDir lists a folder for a model's page's reads and a move's plans; tests
// count them. A folder of a flat loras/ may hold 10,000 files, so each request
// (and a move's preview) lists it once.
var readDir = os.ReadDir

// besidesIn lists the files beside one model in dir, its record in the
// records folder included.
func (l *Library) besidesIn(roots []Root, dir, model string) []besideFile {
	entries, _ := readDir(dir)
	return l.besidesListed(roots, dir, model, entries)
}

// besidesListed is besidesIn from a listing of dir already read.
func (l *Library) besidesListed(roots []Root, dir, model string, entries []os.DirEntry) []besideFile {
	others := map[string]fs.DirEntry{}
	for _, e := range entries {
		others[strings.ToLower(e.Name())] = e
	}
	files := besidesOf(model, dir, others)
	if l.opts.Records == nil || l.opts.Records() == "" {
		return files
	}
	var sroots []sidecar.Root
	for _, r := range roots {
		sroots = append(sroots, sidecar.Root{Label: r.Label, Path: r.Path, Main: r.Main})
	}
	p, err := sidecar.MirrorPath(l.opts.Records(), sroots, filepath.Join(dir, model))
	if err != nil {
		return files
	}
	if info, err := os.Stat(p); err == nil && fsx.Regular(info.Mode()) {
		files = append(slices.DeleteFunc(files, func(b besideFile) bool { return b.role == roleRecord }),
			besideFile{role: roleRecord, path: p, size: info.Size(), mtime: info.ModTime().UnixMilli()})
	}
	return files
}

// Downloaded is a download that finished, as the library takes it: what the
// download knew of the file.
type Downloaded struct {
	Folder   Folder
	File     string
	Identity string
	Source   string
	Title    string
	Version  string
	Kind     string
	KindFrom string // what the kind came from: header, service, …, or person when the person chose it
	Base     string
	SHA256   string
	Triggers []string
	Adult    bool
	Page     string // the page it came from: the site its details are of, with records off too
}

// AddDownloaded makes a finished download a model at once, without waiting
// for a scan: the file and the files beside it are read as a scan reads
// them, with what the download knew over them, so a scan afterwards finds
// nothing changed. It answers the model's id.
func (l *Library) AddDownloaded(ctx context.Context, d Downloaded) (int64, error) {
	roots, err := l.Roots(ctx)
	if err != nil {
		return 0, err
	}
	i := slices.IndexFunc(roots, func(r Root) bool { return r.ID == d.Folder.Root })
	if i < 0 {
		return 0, errNoRoot
	}
	root := roots[i]
	dir, err := safepath.Join(root.Path, d.Folder.Path)
	if err != nil {
		return 0, err
	}
	info, err := os.Stat(filepath.Join(dir, d.File))
	if err != nil {
		return 0, err
	}
	f := found{rel: path.Join(d.Folder.Path, d.File), size: info.Size(), mtime: info.ModTime().UnixMilli(), shards: 1, head: info.Size()}
	// A shard is its set's model, as a scan finds the set now; where an
	// earlier, partial set was named by another shard, that row is this one.
	var others []string
	if m := shardName.FindStringSubmatch(d.File); m != nil {
		if set, o, ok := shardSet(dir, d.Folder.Path, m); ok {
			f, others = set, o
		}
	}
	f.besides = l.besidesIn(roots, dir, f.name())
	abs := filepath.Join(dir, f.name())
	x := l.inspect(abs, f)
	b := &x.beside
	b.identity, b.source = d.Identity, d.Source
	b.title, b.version = cmpOr(d.Title, b.title), cmpOr(d.Version, b.version)
	if len(b.triggers) == 0 {
		b.triggers = d.Triggers
	}
	if d.KindFrom == "person" && layout.Known(layout.Kind(d.Kind)) {
		b.personKind = layout.Kind(d.Kind)
	}
	if b.serviceBase == "" {
		b.serviceBase = d.Base
	}
	if b.service == nil {
		b.service = &d.Adult
	}
	if b.sha256 == "" && validHash(d.SHA256) {
		b.sha256 = strings.ToLower(d.SHA256)
	}
	b.site = cmpOr(siteOf(d.Page), b.site)
	now := time.Now().UnixMilli()
	var (
		id      int64
		removed []int64
	)
	err = l.db.Write(ctx, func(tx *sql.Tx) error {
		removed = removed[:0]
		e, err := modelAt(ctx, tx, root.ID, f.rel)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err != nil {
			e = nil
		}
		if id, err = l.writeModel(ctx, tx, write{m: e, root: root, f: f, facts: x, values: l.merge(e, f, x)}, now); err != nil {
			return err
		}
		for _, rel := range others {
			var gone int64
			err := tx.QueryRowContext(ctx, `DELETE FROM models WHERE root_id = ? AND rel_path = ? RETURNING id`, root.ID, rel).Scan(&gone)
			switch {
			case err == nil:
				removed = append(removed, gone)
			case !errors.Is(err, sql.ErrNoRows):
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	l.modelsWritten([]int64{id}, removed)
	l.hub.Publish("library.changed", map[string]any{"roots": []string{root.ID}})
	return id, nil
}

// shardSet is the sharded set a shard named as m belongs to, as the walk
// finds it in dir (folder inside its root) now, and its other shards' paths;
// ok is false when none can be read.
func shardSet(dir, folder string, m []string) (set found, others []string, ok bool) {
	key := strings.ToLower(m[1] + "\x00" + m[3] + "\x00" + m[4])
	entries, _ := os.ReadDir(dir)
	var parts []found
	for _, e := range entries {
		n := shardName.FindStringSubmatch(e.Name())
		if n == nil || strings.ToLower(n[1]+"\x00"+n[3]+"\x00"+n[4]) != key {
			continue
		}
		info, err := os.Stat(filepath.Join(dir, e.Name()))
		if err != nil || !fsx.Regular(info.Mode()) || !fsx.Local(info) {
			continue
		}
		parts = append(parts, found{rel: path.Join(folder, e.Name()), size: info.Size(), mtime: info.ModTime().UnixMilli(),
			shards: 1, head: info.Size()})
	}
	if len(parts) == 0 {
		return found{}, nil, false
	}
	set = sets(parts)[0]
	for _, p := range parts {
		if p.rel != set.rel {
			others = append(others, p.rel)
		}
	}
	return set, others, true
}

// hashJobs is the hashing other tools' files asked for, as this run of the
// app queued it: each model's job, by unhashed.key, and 0 once nothing is
// owed it in this run. A scan asks before it queues a model again; whether a
// job still waits or runs is the runner's to say, not this map's.
type hashJobs struct {
	mu sync.Mutex
	by map[string]int64
	// since are the files beside a model a job holds, as a scan read them
	// after the job was queued: the job goes by them, not by the list it was
	// queued with.
	since map[string][]besideFile
}

// done says nothing is owed the model at key in this run: job is done with
// it, hashed or not, unless a later job holds it by now; or, with no job, a
// scan read its files and they name no hash.
func (h *hashJobs) done(key string, job int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if job != 0 && h.by[key] != job {
		return
	}
	if h.by == nil {
		h.by = map[string]int64{}
	}
	h.by[key] = 0
	delete(h.since, key)
}

// read hands the job that holds p the files beside it as a scan has just
// read them.
func (h *hashJobs) read(p unhashed) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.since == nil {
		h.since = map[string][]besideFile{}
	}
	h.since[p.key()] = p.besides
}

// now is the files beside p as the last scan to read them found them: p's
// own, unless a scan read them again while a job held p.
func (h *hashJobs) now(p unhashed) []besideFile {
	h.mu.Lock()
	defer h.mu.Unlock()
	if b, ok := h.since[p.key()]; ok {
		return b
	}
	return p.besides
}

// mayClaim reports whether a file beside a model is one that names a Civitai
// version's files by their hashes: a .civitai.info or LoRA Manager's file.
// Whether it names any is known only once it is read.
func mayClaim(b besideFile) bool {
	return b.role == sidecar.CivitaiInfo || b.role == sidecar.LoraManager
}

// hashHeld reports whether a job that holds p still waits or runs (held;
// live keeps the runner's answer for each job, for one scan), and whether
// nothing is owed p in this run of the app (done): a file that can't be
// hashed is so tried once a run, not by every scan.
func (l *Library) hashHeld(ctx context.Context, p unhashed, live map[int64]bool) (held, done bool) {
	l.hashing.mu.Lock()
	id, ok := l.hashing.by[p.key()]
	l.hashing.mu.Unlock()
	if !ok || id == 0 {
		return false, ok
	}
	is, asked := live[id]
	if !asked {
		j, err := l.opts.Jobs.Get(ctx, id)
		is = err == nil && (j.State == jobs.Queued || j.State == jobs.Running)
		live[id] = is
	}
	return is, false
}

// identifyByHash hashes, as a background disk job, the models another tool's
// file names a Civitai identity for, and sets each identity that holds for
// the hash (docs/spec.md, § 6 "Files beside a model").
func (l *Library) identifyByHash(pending []unhashed) {
	if l.opts.Jobs == nil {
		return
	}
	// Held until the models are the job's: the job, which takes it as it is
	// done with each, finds them so.
	l.hashing.mu.Lock()
	defer l.hashing.mu.Unlock()
	j, err := l.opts.Jobs.Add(context.Background(), jobs.Spec{Kind: "hash", Lane: jobs.Disk, Title: "Hashing files to identify them"},
		func(ctx context.Context, t *jobs.Task) error {
			for i, p := range pending {
				if err := t.GiveWay(ctx); err != nil {
					return err
				}
				t.Progress(jobs.Progress{Done: int64(i), Total: int64(len(pending)), Note: p.root.Label + "/" + p.rel})
				// The files beside it as they are listed now, not as they
				// were when this was queued: a scan may have read them since.
				p.besides = l.hashing.now(p)
				if err := l.hashAndIdentify(ctx, p); err != nil {
					if ctx.Err() != nil {
						return context.Cause(ctx)
					}
					l.log.Info("couldn't hash a model to identify it", "file", p.rel, "err", err)
				}
				l.hashing.done(p.key(), t.ID())
			}
			return nil
		})
	if err != nil {
		l.log.Warn("couldn't queue hashing to identify models", "err", err)
		return
	}
	if l.hashing.by == nil {
		l.hashing.by = map[string]int64{}
	}
	for _, p := range pending {
		l.hashing.by[p.key()] = j.ID
		delete(l.hashing.since, p.key()) // a list read for a job that is gone
	}
}

func (l *Library) hashAndIdentify(ctx context.Context, p unhashed) error {
	abs := filepath.Join(p.root.Path, filepath.FromSlash(p.rel))
	before, err := os.Stat(abs)
	if err != nil {
		return err
	}
	// A scan that queues a model again goes by its files' names: only a
	// model one of them names a hash for is hashed.
	if len(l.readBesides(slices.DeleteFunc(slices.Clone(p.besides), func(b besideFile) bool { return !mayClaim(b) }), before.Size()).claims) == 0 {
		return nil
	}
	sum, err := hashing.File(ctx, abs, nil)
	if err != nil {
		return err
	}
	if after, err := os.Stat(abs); err != nil || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return apperr.New(apperr.Conflict, "The file changed while it was being hashed.")
	}
	roots, err := l.Roots(ctx)
	if err != nil {
		return err
	}
	b := l.readBesides(l.besidesIn(roots, filepath.Dir(abs), filepath.Base(abs)), before.Size())
	identity := nullable(b.claimFor(sum))
	var (
		id     int64
		linked bool
	)
	// A model linked by hand takes its hash alone here: the claim is its
	// identity only once it is unlinked, below.
	err = l.db.Write(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `UPDATE models SET sha256 = ?1, sha256_mtime_ms = ?2,
			source = CASE WHEN identity IS NULL AND linked IS NULL AND ?3 IS NOT NULL THEN 'civitai' ELSE source END,
			identity = CASE WHEN linked IS NULL THEN coalesce(identity, ?3) ELSE identity END
			WHERE root_id = ?4 AND rel_path = ?5 AND size = ?6 AND mtime_ms = ?2 RETURNING id, linked IS NOT NULL`,
			sum, before.ModTime().UnixMilli(), identity, p.root.ID, p.rel, before.Size()).Scan(&id, &linked)
		if errors.Is(err, sql.ErrNoRows) {
			return nil // changed or gone meanwhile; the next scan sees it
		}
		return err
	})
	if err != nil || id == 0 {
		return err
	}
	l.modelsWritten([]int64{id}, nil)
	if linked && identity != nil {
		l.unlinkClaimed(ctx, id)
	}
	return nil
}

// unlinkClaimed unlinks a model linked by hand whose SHA256 another tool's
// file names (docs/spec.md, § 7 "Identify"): the link goes as Unlink takes
// it, with the page's word in the row and in our record, and reading the
// files again, Restore's last step, takes the claim for its identity. One
// that can't be unlinked now stays linked as it was, never half of each.
func (l *Library) unlinkClaimed(ctx context.Context, id int64) {
	why, _, err := l.Restore(ctx, id)
	if err != nil || why != "" {
		l.log.Info("couldn't unlink a model another tool's file identifies", "model", id, "why", why, "err", err)
	}
}

// keepFormerName keeps the path model id has as one of its former names, in
// the write that moves it to root and rel: a
// workflow made before still finds it. A path it had before and has again is
// no longer a former one; a change of case alone is no change.
func keepFormerName(ctx context.Context, tx *sql.Tx, id int64, root, rel string, now int64) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO former_names (model_id, root_id, rel_path, name, left_ms)
		SELECT id, root_id, rel_path, name, ? FROM models WHERE id = ? AND NOT (root_id = ? AND rel_path = ?)
		ON CONFLICT (model_id, root_id, rel_path) DO UPDATE SET left_ms = excluded.left_ms`, now, id, root, rel); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM former_names WHERE model_id = ? AND root_id = ? AND rel_path = ?`, id, root, rel)
	return err
}
