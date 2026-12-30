package tend

// Space to free (docs/spec.md, § 7 "Space"): proven duplicates, older
// versions beside a newer one, fp32 copies beside an fp16 or bf16 of the same
// model, models marked remove, and large unidentified files. Working the
// list out reads much of the models table, so it is done off the read path:
// after the models change, at most every few seconds, into tend_space, which
// a read windows by an index. A plan reads the item there and checks what
// put it on the list still holds; Tend changes a model only through the
// library. A duplicate is listed once its SHA256 is proven to be another's;
// the hashes are worked out by a background disk job after each scan, a file
// at a time.

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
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
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/queue"
	"github.com/doatech/modelgrimoire/internal/store"
)

// Space is the list of models whose files may free space.
const Space = "space"

// Space's reasons, in the order a model with several is listed by. Hard
// links free nothing more: they are listed to separate, under their reason
// alone, and aren't counted with the rest; nor are unused files and large
// unidentified ones (spaceApart).
const (
	ReasonDuplicate    = "duplicate"
	ReasonFP32         = "fp32"
	ReasonOlder        = "older"
	ReasonMarked       = "marked"
	ReasonUnidentified = "unidentified"
	ReasonUnused       = "unused"
	ReasonLinked       = "linked"
)

var spaceReasons = []string{ReasonDuplicate, ReasonFP32, ReasonOlder, ReasonMarked, ReasonUnidentified, ReasonUnused, ReasonLinked}

// spaceApart are the reasons listed only when the list shows them alone,
// left out of the whole list and of what it could free (spec § 7): a large
// unidentified file is a working model no service is known for, a question
// rather than spare bytes; most of a large library may be unused; and a hard
// link frees nothing more.
var spaceApart = map[string]bool{ReasonUnidentified: true, ReasonUnused: true, ReasonLinked: true}

// unusedFor is how long no picture has used a model, counted from when it
// was added, before Space lists it (spec § 7).
const unusedFor = 90 * 24 * time.Hour

// largeFile is how large an unidentified file is before it is listed.
const largeFile = 1 << 30

type space struct{ t *Tend }

// weighed is a model as Space weighs it.
type weighed struct {
	id                    int64
	root, rel, name       string
	size, mtime           int64
	fileKey, fp           string
	sha                   string // its SHA256 by the library's rule: "" unless made for the file as it is now
	record                bool
	added                 int64
	kind, base, precision string
	version               string
	versionNum            sql.NullFloat64
	identity              string
	linked                bool // to a page, by hand: its version and its page say nothing of its bytes
	mark                  string
	lastUsed              int64 // the newest picture that used it, Unix ms; 0 for none
	read                  int   // the reading of its header the row holds (library.HeaderReading)
	shards                int   // 1 but for a set, whose row holds its files' sizes together
}

// readNow reports whether this build read the row's header: an older one's
// precision may name one type of a mixed file.
func (m *weighed) readNow() bool { return m.read >= library.HeaderReading }

// weighedOf are weighed's columns of the models table named t ("" for
// models itself).
func weighedOf(t string) string {
	return strings.ReplaceAll(`@id, @root_id, @rel_path, @name, @size, @mtime_ms, coalesce(@file_key, ''), coalesce(@fingerprint, ''),
	`+library.HashSQLOf("@")+`, @has_record, @added_ms, @kind, @base, @precision, @version_name,
	@version_num, coalesce(@identity, ''), @linked IS NOT NULL, @mark, coalesce(@last_used_ms, 0), @header_read, @shards`, "@", t)
}

var weighedColumns = weighedOf("")

func scanWeighed(row interface{ Scan(...any) error }) (*weighed, error) {
	m := &weighed{}
	err := row.Scan(&m.id, &m.root, &m.rel, &m.name, &m.size, &m.mtime, &m.fileKey, &m.fp, &m.sha, &m.record,
		&m.added, &m.kind, &m.base, &m.precision, &m.version, &m.versionNum, &m.identity, &m.linked, &m.mark, &m.lastUsed, &m.read, &m.shards)
	return m, err
}

// proven reports whether a model's SHA256 is for its file as it is now: the
// library says (library.HashSQLOf, which weighedOf reads), not a rule here.
func (m *weighed) proven() bool { return m.sha != "" }

// volume is the drive a model's file is on, from its file key ("" unknown).
func (m *weighed) volume() string {
	v, _, _ := strings.Cut(m.fileKey, "-")
	return v
}

func (m *weighed) dir() string { return path.Dir("/" + m.rel)[1:] }

// spaced is a model on the Space list: its reasons, each with why and the
// model it is weighed against (a duplicate's keeper, a newer version, an
// fp16 copy).
type spaced struct {
	m        *weighed
	reasons  []string
	why      map[string]string
	of       map[string]*weighed
	note     string
	frees    int64
	safe     bool // an fp32 copy of the same version as its fp16 one
	linkable bool // a duplicate that can be a hard link to the copy kept
	lookup   bool // a large unidentified file the Unidentified list could look up
}

// row is one of a model's reasons as tend_space keeps it.
func (it *spaced) row(reason string) (fixes []string, frees int64, note string, safe bool) {
	switch {
	case reason == ReasonLinked:
		return []string{"separate", "keep"}, -it.m.size, "hard link", false
	case reason == ReasonDuplicate && it.linkable:
		return []string{"link", "delete", "keep"}, it.frees, it.note, true
	}
	if reason == ReasonUnused {
		return []string{"delete", "keep"}, it.frees, it.note, it.m.mark == "remove"
	}
	// A large unidentified file is looked up first, where the Unidentified
	// list could (one file, not kept off it): deleting it is the person's
	// choice, never what a pick suggests.
	if reason == ReasonUnidentified {
		if it.lookup {
			return []string{"identify", "delete", "keep"}, it.frees, it.note, false
		}
		return []string{"delete", "keep"}, it.frees, it.note, false
	}
	return []string{"delete", "keep"}, it.frees, it.note, reason == ReasonFP32 && it.safe
}

func (s *spaced) add(reason, why string, of *weighed) {
	if slices.Contains(s.reasons, reason) {
		return
	}
	s.reasons = append(s.reasons, reason)
	s.why[reason] = why
	if of != nil {
		s.of[reason] = of
	}
}

// queryer is the database or a read transaction of it.
type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// readWeighed runs a query of weighed models.
func readWeighed(ctx context.Context, q queryer, where string, args ...any) ([]*weighed, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+weighedColumns+` FROM models WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*weighed
	for rows.Next() {
		m, err := scanWeighed(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// candidates are the models of the same size and fingerprint as another,
// grouped: duplicates once their hashes are proven equal.
func candidates(ctx context.Context, q queryer) ([][]*weighed, error) {
	ms, err := readWeighed(ctx, q, `fingerprint IN (SELECT fingerprint FROM models WHERE fingerprint IS NOT NULL
		GROUP BY fingerprint HAVING count(*) > 1) AND state = 'present' AND shards = 1 ORDER BY id`)
	if err != nil {
		return nil, err
	}
	groups := map[string][]*weighed{}
	for _, m := range ms {
		k := strconv.FormatInt(m.size, 10) + "/" + m.fp
		groups[k] = append(groups[k], m)
	}
	var out [][]*weighed
	for _, k := range slices.Sorted(maps.Keys(groups)) {
		if len(groups[k]) > 1 {
			out = append(out, groups[k])
		}
	}
	return out, nil
}

// keeperFirst orders a group of duplicates, the one kept first: the one our
// record is beside, then one in the main library folder, then the oldest.
func keeperFirst(main string) func(a, b *weighed) int {
	return func(a, b *weighed) int {
		if a.record != b.record {
			if a.record {
				return -1
			}
			return 1
		}
		if (a.root == main) != (b.root == main) {
			if a.root == main {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(a.added, b.added), cmp.Compare(a.id, b.id))
	}
}

// readNowSQL holds for a row whose header this build read, as readNow does.
var readNowSQL = "header_read >= " + strconv.Itoa(library.HeaderReading)

// precisionWords are how a file's name says its precision.
var precisionWords = regexp.MustCompile(`(?i)[-_. ]?(fp32|fp16|bf16|float32|float16|bfloat16|f32|f16|full|half)\b`)

// sansPrecision is a file's name without its extension or what says its
// precision: a model's fp32 and fp16 files are named alike but for that.
func sansPrecision(name string) string {
	stem := strings.TrimSuffix(name, path.Ext(name))
	return strings.ToLower(precisionWords.ReplaceAllString(stem, ""))
}

// civitaiVersion and repo are what a model's identity names.
func identityOf(identity string) (service string, version int64, repo, revision string) {
	var id struct {
		Service  string `json:"service"`
		Version  int64  `json:"version"`
		Repo     string `json:"repo"`
		Revision string `json:"revision"`
	}
	if json.Unmarshal([]byte(identity), &id) != nil {
		return "", 0, "", ""
	}
	return id.Service, id.Version, id.Repo, id.Revision
}

// halfKey is what an fp32 model and its fp16 or bf16 copy share: the same
// kind, and the same Civitai version, or the same file of a repository but
// for its precision words (its folder there too: a diffusers repo's unet and
// vae files share a name). "" when its service says neither.
func halfKey(m *weighed) string {
	service, version, repo, revision := identityOf(m.identity)
	switch {
	case service == "civitai" && version > 0:
		return "v/" + strconv.FormatInt(version, 10) + "/" + m.kind
	case repo != "":
		var id struct {
			Path string `json:"path"`
		}
		json.Unmarshal([]byte(m.identity), &id)
		return "r/" + service + "/" + repo + "@" + revision + "/" + path.Dir(id.Path) + "/" + sansPrecision(path.Base(id.Path)) + "/" + m.kind
	}
	return ""
}

// work works the Space list out as the models are now, in its order (what
// each frees, most first, then by name), each item with why and a note.
func (s space) work(ctx context.Context, p *places) ([]*spaced, error) {
	// One read transaction: the list is of the models at one moment.
	tx, err := s.t.db.Read().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	byID := map[int64]*spaced{}
	item := func(m *weighed) *spaced {
		it := byID[m.id]
		if it == nil {
			it = &spaced{m: m, why: map[string]string{}, of: map[string]*weighed{}}
			byID[m.id] = it
		}
		return it
	}
	main := ""
	for _, r := range p.roots {
		if r.Main {
			main = r.ID
		}
	}

	// The names files share. A symbolic link the person made has its
	// target's key, but isn't a name of its bytes: it frees nothing, and
	// keeps nothing, so it is neither a duplicate nor the copy one leaves.
	// One that leads to another model's file is found here, by the key the
	// two share; one that leads out of the library, among the files proven
	// the same, below.
	shared, symlinks := map[string]bool{}, map[int64]bool{}
	links, err := readWeighed(ctx, tx, `state = 'present' AND file_key IN (
		SELECT file_key FROM models WHERE file_key IS NOT NULL GROUP BY file_key HAVING count(*) > 1) ORDER BY id`)
	if err != nil {
		return nil, err
	}
	names := map[string][]*weighed{}
	for _, m := range links {
		if fi, err := os.Lstat(p.path(m.root, m.rel)); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
			symlinks[m.id] = true
			continue
		}
		names[m.fileKey] = append(names[m.fileKey], m)
	}

	// Duplicates: the same size and fingerprint, then the same SHA256.
	groups, err := candidates(ctx, tx)
	if err != nil {
		return nil, err
	}
	for _, g := range groups {
		bySum := map[string][]*weighed{}
		for _, m := range g {
			if m.proven() && !symlinks[m.id] {
				bySum[m.sha] = append(bySum[m.sha], m)
			}
		}
		for _, same := range bySum {
			if len(same) < 2 {
				continue
			}
			same = slices.DeleteFunc(same, func(m *weighed) bool {
				if fi, err := os.Lstat(p.path(m.root, m.rel)); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
					symlinks[m.id] = true
				}
				return symlinks[m.id]
			})
			if len(same) < 2 {
				continue
			}
			slices.SortFunc(same, keeperFirst(main))
			keeper := same[0]
			for _, m := range same[1:] {
				if m.fileKey != "" && m.fileKey == keeper.fileKey {
					continue // a hard link to it: no bytes of its own
				}
				// Under "Exact duplicates", a row names the copy kept; one that
				// can't be linked says why, as it is offered no Link.
				it := item(m)
				// The row shows its own folder: a copy kept in that folder is
				// said to be beside it, not named in it a second time.
				why := "Copy of " + keeper.name + " " + placeOf(p, m, keeper)
				if not := linkWhyNot(p, m, keeper); not != "" {
					why += "; can't be linked: " + not
				} else {
					it.linkable = true
				}
				it.add(ReasonDuplicate, why, keeper)
				it.note = "hash matches"
			}
		}
	}

	// fp32 beside an fp16 or bf16 of the same model: the same Civitai
	// version, the same file of a repository but for its precision, or the
	// same name but for its precision in one folder. Only the halves that
	// could pair with an fp32 file are read.
	// A mixed file's precision names every type it holds ("int8 + bf16"), so
	// neither side is one: a half is fp16 or bf16 throughout. A
	// row an older build read may be a mixed file under one type's name,
	// and isn't either side until a scan has read it again.
	fp32s, err := readWeighed(ctx, tx, `state = 'present' AND precision = 'fp32' AND `+readNowSQL)
	if err != nil {
		return nil, err
	}
	var halves []*weighed
	if len(fp32s) > 0 {
		halves, err = readWeighed(ctx, tx, `state = 'present' AND precision IN ('fp16', 'bf16') AND `+readNowSQL+` AND (
			(root_id, dir, kind) IN (SELECT root_id, dir, kind FROM models WHERE state = 'present' AND precision = 'fp32')
			OR json_extract(identity, '$.version') IN (SELECT json_extract(identity, '$.version') FROM models
				WHERE state = 'present' AND precision = 'fp32' AND json_extract(identity, '$.service') = 'civitai')
			OR (json_extract(identity, '$.service'), json_extract(identity, '$.repo')) IN (
				SELECT json_extract(identity, '$.service'), json_extract(identity, '$.repo') FROM models
				WHERE state = 'present' AND precision = 'fp32' AND json_extract(identity, '$.repo') IS NOT NULL))`)
		if err != nil {
			return nil, err
		}
	}
	type key struct{ a, b string }
	half := map[key]*weighed{}
	for _, m := range halves {
		if k := halfKey(m); k != "" {
			half[key{"s", k}] = m
		}
		half[key{"n", m.root + "/" + strings.ToLower(m.dir()) + "/" + m.kind + "/" + sansPrecision(m.name)}] = m
	}
	for _, m := range fp32s {
		var of *weighed
		same := false // the same version or file, proven by the service's word
		if k := halfKey(m); k != "" && half[key{"s", k}] != nil {
			of, same = half[key{"s", k}], true
		} else {
			of = half[key{"n", m.root + "/" + strings.ToLower(m.dir()) + "/" + m.kind + "/" + sansPrecision(m.name)}]
		}
		if of == nil {
			continue
		}
		// Under "Full-precision copies", a row says where the half-size copy
		// is, and when it is only of the same name.
		it := item(m)
		what := ""
		if !same {
			what = " of the same name"
		}
		it.add(ReasonFP32, fmt.Sprintf("%s copy%s %s", of.precision, what, placeOf(p, m, of)), of)
		// Safe only beside its copy (spec § 7, Select the safe ones).
		it.safe = it.safe || same && of.root == m.root && of.dir() == m.dir()
		if it.note == "" {
			it.note = of.precision + " copy kept"
		}
	}

	// Older versions: the same Civitai model or repository, and base model,
	// a lower version number.
	versions, err := versioned(ctx, tx)
	if err != nil {
		return nil, err
	}
	for _, g := range versions {
		for _, m := range g {
			var newest *weighed
			for _, o := range g {
				if o.id != m.id && o.base == m.base && o.versionNum.Float64 > m.versionNum.Float64 &&
					(newest == nil || o.versionNum.Float64 > newest.versionNum.Float64) {
					newest = o
				}
			}
			if newest == nil {
				continue
			}
			// Under "Old versions", a row says where the newer one is.
			it := item(m)
			it.add(ReasonOlder, fmt.Sprintf("%s is %s", cmp.Or(newest.version, "A newer version"), placeOf(p, m, newest)), newest)
			if it.note == "" {
				it.note = newest.version + " also in library"
			}
		}
	}

	// Marked remove, and large unidentified files.
	marked, err := readWeighed(ctx, tx, `state = 'present' AND mark = 'remove'`)
	if err != nil {
		return nil, err
	}
	for _, m := range marked {
		item(m).add(ReasonMarked, "", nil) // its group's head says it
	}
	large, err := readWeighed(ctx, tx, `state = 'present' AND identity IS NULL AND linked IS NULL AND size >= ?`, largeFile)
	if err != nil {
		return nil, err
	}
	// Identify takes one of them as the Unidentified list would: a single
	// file not kept off that list; a set of shards, or one Ignored there,
	// is listed to delete or keep alone.
	lookable := map[int64]bool{}
	ids, err := tx.QueryContext(ctx, `SELECT m.id FROM models m WHERE `+unknownModel+` AND m.size >= ? AND `+notKeptUnknown, largeFile)
	if err != nil {
		return nil, err
	}
	for ids.Next() {
		var id int64
		if err := ids.Scan(&id); err != nil {
			ids.Close()
			return nil, err
		}
		lookable[id] = true
	}
	ids.Close()
	if err := ids.Err(); err != nil {
		return nil, err
	}
	for _, m := range large {
		it := item(m)
		it.lookup = lookable[m.id]
		it.add(ReasonUnidentified, "", nil) // its head says it, its size column how large
	}
	// Unused: only once an output folder is set and read, and safe only when
	// marked remove.
	if s.t.opts.OutputsRead != nil && s.t.opts.OutputsRead() {
		since := time.Now().Add(-unusedFor).UnixMilli()
		unused, err := readWeighed(ctx, tx, `state = 'present' AND added_ms < ? AND coalesce(last_used_ms, 0) < ?`, since, since)
		if err != nil {
			return nil, err
		}
		for _, m := range unused {
			// Its head says 90 days; a row says only what more it knows.
			why := ""
			if m.lastUsed == 0 {
				why = "Never used"
			}
			item(m).add(ReasonUnused, why, nil)
		}
	}

	// Hard links: the names of one file, but the one kept. What each of them
	// frees otherwise is nothing while another name holds its bytes.
	for k, same := range names {
		if len(same) < 2 {
			continue
		}
		shared[k] = true
		slices.SortFunc(same, keeperFirst(main))
		for _, m := range same[1:] {
			item(m).add(ReasonLinked, fmt.Sprintf("A hard link to the same file as %s, %s.", same[0].name, placeOf(p, m, same[0])), same[0])
		}
	}
	list := slices.Collect(maps.Values(byID))
	for _, it := range list {
		slices.SortFunc(it.reasons, func(a, b string) int { return slices.Index(spaceReasons, a) - slices.Index(spaceReasons, b) })
		it.frees = it.m.size
		switch {
		case symlinks[it.m.id]:
			it.frees = 0
			it.note = "a link to another file, so it holds no bytes"
		case shared[it.m.fileKey]:
			it.frees = 0
			it.note = "shares its bytes through a hard link"
		}
	}
	slices.SortFunc(list, func(a, b *spaced) int {
		return cmp.Or(cmp.Compare(b.frees, a.frees), strings.Compare(strings.ToLower(a.m.name), strings.ToLower(b.m.name)), cmp.Compare(a.m.id, b.m.id))
	})
	return list, nil
}

// linkWhyNot says why a duplicate can't be made a hard link to the copy
// kept, "" when it can: both on one drive, as their file keys say, and both
// plain files here, not a cloud file or a link.
func linkWhyNot(p *places, m, keeper *weighed) string {
	if m.volume() == "" || m.volume() != keeper.volume() {
		return "on another drive"
	}
	for _, w := range []*weighed{m, keeper} {
		if fi, err := os.Lstat(p.path(w.root, w.rel)); err != nil || !fi.Mode().IsRegular() {
			return "one is a cloud file or a link"
		}
	}
	return ""
}

// unproven are the models a hash would prove duplicates or not, by id.
func (s space) unproven(ctx context.Context) ([]*weighed, error) {
	groups, err := candidates(ctx, s.t.db.Read())
	if err != nil {
		return nil, err
	}
	var out []*weighed
	for _, g := range groups {
		for _, m := range g {
			if !m.proven() {
				out = append(out, m)
			}
		}
	}
	slices.SortFunc(out, func(a, b *weighed) int { return cmp.Compare(a.id, b.id) })
	return out, nil
}

// placeOf says where another model is, as seen from m: "beside it" in its
// folder, else its folder.
func placeOf(p *places, m, other *weighed) string {
	if other.root == m.root && strings.EqualFold(other.dir(), m.dir()) {
		return "beside it"
	}
	return "in " + p.in(other.root, other.dir())
}

// versioned are the models with a version number, grouped by their Civitai
// model (as our record or another tool's file names it, kept with its
// description) or else their repository, only groups of more than one. A
// model linked by hand is in none, as the older version or the newer: its
// version is its page's, which says nothing of its bytes.
func versioned(ctx context.Context, q queryer) ([][]*weighed, error) {
	groups := map[string][]*weighed{}
	seen := map[int64]bool{}
	read := func(query, prefix string) error {
		rows, err := q.QueryContext(ctx, query)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			m := &weighed{}
			var group any
			err := rows.Scan(&m.id, &m.root, &m.rel, &m.name, &m.size, &m.mtime, &m.fileKey, &m.fp, &m.sha, &m.record,
				&m.added, &m.kind, &m.base, &m.precision, &m.version, &m.versionNum, &m.identity, &m.linked, &m.mark, &m.lastUsed, &m.read, &m.shards, &group)
			if err != nil {
				return err
			}
			k := ""
			switch g := group.(type) {
			case int64:
				k = strconv.FormatInt(g, 10)
			case float64:
				k = strconv.FormatFloat(g, 'f', -1, 64)
			case string:
				k = g
			}
			if k != "" && !seen[m.id] {
				seen[m.id] = true
				groups[prefix+k] = append(groups[prefix+k], m)
			}
		}
		return rows.Err()
	}
	if err := read(`SELECT `+weighedOf("m.")+`, d.c FROM models m JOIN (
		SELECT model_id, `+library.CivitaiModelSQL+` AS c FROM model_details WHERE c IN (
			SELECT `+library.CivitaiModelSQL+` AS c FROM model_details WHERE c IS NOT NULL GROUP BY c HAVING count(*) > 1)) d ON d.model_id = m.id
		WHERE m.state = 'present' AND m.version_num IS NOT NULL AND m.linked IS NULL`, "c/"); err != nil {
		return nil, err
	}
	if err := read(`SELECT `+weighedColumns+`, json_extract(identity, '$.service') || '/' || json_extract(identity, '$.repo') FROM models
		WHERE state = 'present' AND version_num IS NOT NULL AND (json_extract(identity, '$.service'), json_extract(identity, '$.repo')) IN (
			SELECT json_extract(identity, '$.service') AS s, json_extract(identity, '$.repo') AS r FROM models
			WHERE r IS NOT NULL GROUP BY s, r HAVING count(*) > 1)`, "r/"); err != nil {
		return nil, err
	}
	var out [][]*weighed
	for _, k := range slices.Sorted(maps.Keys(groups)) {
		if len(groups[k]) > 1 {
			out = append(out, groups[k])
		}
	}
	return out, nil
}

// spaceList is the Space list as last kept in tend_space, and its counts.
type spaceList struct {
	work sync.Mutex // one work-out at a time
	// mu holds the counts, kept and sum together: a work-out sets them once
	// its rows are written, and a keep takes models off.
	mu     sync.Mutex
	sum    [32]byte               // of what was last worked out; zero before the first time, or after a keep
	counts map[string]ReasonCount // by reason, and "" for the whole list; nil before they are known
	// kept are the models kept off the list whose rows the next work-out
	// takes out; a read passes over them till then. Taking them out in the
	// keep's own write cost 0.15 s for 10,000.
	kept map[int64]bool
}

// spaceKey and spaceRow are a row of tend_space.
type (
	spaceKey struct {
		id     int64
		reason string
	}
	spaceRow struct {
		first            bool
		of               int64 // 0 for none
		why, note, fixes string
		frees            int64
		safe             bool
		lname            string
	}
)

// spaceBatch is the most rows one write changes: a work-out that changes
// many (the first, or once the output folders are read) lets other writes
// in between.
const spaceBatch = 2000

// refreshSpace works the Space list out again and keeps it, writing only
// the rows that changed, and answers whether the list or its counts
// changed.
func (t *Tend) refreshSpace(ctx context.Context) (bool, error) {
	t.space.work.Lock()
	defer t.space.work.Unlock()
	p, err := t.places(ctx)
	if err != nil {
		return false, err
	}
	list, err := space{t}.work(ctx, p)
	if err != nil {
		return false, err
	}
	want := map[spaceKey]spaceRow{}
	h := sha256.New()
	for _, it := range list {
		lname := strings.ToLower(it.m.name)
		shown := false
		for _, r := range it.reasons {
			fixes, frees, note, safe := it.row(r)
			// The reasons apart are listed under their reason alone (spec
			// § 7): the first of the others is the row the whole list shows.
			first := !shown && !spaceApart[r]
			shown = shown || first
			row := spaceRow{first: first, of: ofID(it.of[r]), why: it.why[r], note: note,
				fixes: strings.Join(fixes, ","), frees: frees, safe: safe, lname: lname}
			want[spaceKey{it.m.id, r}] = row
			fmt.Fprintf(h, "%d\x00%s\x00%t\x00%d\x00%q\x00%q\x00%q\x00%d\x00%t\x00%q\x00", it.m.id, r, row.first, row.of, row.why,
				row.note, row.fixes, row.frees, row.safe, row.lname)
		}
	}
	var sum [32]byte
	h.Sum(sum[:0])
	t.space.mu.Lock()
	same := sum == t.space.sum
	t.space.mu.Unlock()
	if same {
		return false, nil
	}
	// The rows are read and written without t.space.mu, which every read
	// takes: the writes of many rows take seconds. A read meanwhile
	// answers the counts as last kept, and the rows written so far.
	kept, err := keptOffSpace(ctx, t.db.Read(), `SELECT CAST(key AS INTEGER) FROM tend_kept WHERE kind = 'space'`)
	if err != nil {
		return false, err
	}
	for k := range want {
		if kept[k.id] {
			delete(want, k)
		}
	}
	have, err := readSpace(ctx, t.db.Read())
	if err != nil {
		return false, err
	}
	var gone, put []spaceKey
	for k := range have {
		if _, ok := want[k]; !ok {
			gone = append(gone, k)
		}
	}
	for k, row := range want {
		if was, ok := have[k]; !ok || was != row {
			put = append(put, k)
		}
	}
	// In the table's order: a write of many rows fills its pages in turn.
	byKey := func(a, b spaceKey) int { return cmp.Or(cmp.Compare(a.id, b.id), strings.Compare(a.reason, b.reason)) }
	slices.SortFunc(gone, byKey)
	slices.SortFunc(put, byKey)
	wrote := len(gone) + len(put)
	for len(gone)+len(put) > 0 {
		n := min(len(gone), spaceBatch)
		m := min(len(put), spaceBatch-n)
		if err := writeSpace(ctx, t.db, gone[:n], put[:m], want); err != nil {
			return false, err
		}
		gone, put = gone[n:], put[m:]
	}
	t.space.mu.Lock()
	defer t.space.mu.Unlock()
	// A model kept since the kept ones were read above may have rows yet:
	// it stays off the counts, a read passes over it, and the next work-out,
	// which the keep asked for, takes its rows out.
	var since map[int64]bool
	for id := range t.space.kept {
		if !kept[id] {
			if since == nil {
				since = map[int64]bool{}
			}
			since[id] = true
		}
	}
	for k := range want {
		if since[k.id] {
			delete(want, k)
		}
	}
	if since == nil {
		t.space.sum = sum
	}
	counts := tally(want)
	changed := wrote > 0 || t.space.counts == nil || !maps.Equal(counts, t.space.counts)
	t.space.counts, t.space.kept = counts, since
	return changed, nil
}

// keptOffSpace reads the ids of models kept off the Space list with query.
func keptOffSpace(ctx context.Context, q queryer, query string) (map[int64]bool, error) {
	rows, err := q.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// readSpace reads tend_space whole.
func readSpace(ctx context.Context, q queryer) (map[spaceKey]spaceRow, error) {
	rows, err := q.QueryContext(ctx, `SELECT model_id, reason, first, coalesce(of_id, 0), why, note, fixes, frees, safe, lname FROM tend_space`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[spaceKey]spaceRow{}
	for rows.Next() {
		var k spaceKey
		var r spaceRow
		if err := rows.Scan(&k.id, &k.reason, &r.first, &r.of, &r.why, &r.note, &r.fixes, &r.frees, &r.safe, &r.lname); err != nil {
			return nil, err
		}
		out[k] = r
	}
	return out, rows.Err()
}

// writeSpace deletes the rows gone and writes the rows put as want has
// them, in one write.
func writeSpace(ctx context.Context, db *store.Store, gone, put []spaceKey, want map[spaceKey]spaceRow) error {
	return db.Write(ctx, func(tx *sql.Tx) error {
		del, err := tx.PrepareContext(ctx, `DELETE FROM tend_space WHERE model_id = ? AND reason = ?`)
		if err != nil {
			return err
		}
		defer del.Close()
		for _, k := range gone {
			if _, err := del.ExecContext(ctx, k.id, k.reason); err != nil {
				return err
			}
		}
		// A model gone since the list was worked out is left out: the next
		// time puts it right.
		ins, err := tx.PrepareContext(ctx, `INSERT INTO tend_space (model_id, reason, first, of_id, why, note, fixes, frees, safe, lname)
			SELECT ?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10 WHERE EXISTS (SELECT 1 FROM models WHERE id = ?1)
			AND (?4 IS NULL OR EXISTS (SELECT 1 FROM models WHERE id = ?4))
			ON CONFLICT (model_id, reason) DO UPDATE SET first = excluded.first, of_id = excluded.of_id, why = excluded.why,
			note = excluded.note, fixes = excluded.fixes, frees = excluded.frees, safe = excluded.safe, lname = excluded.lname`)
		if err != nil {
			return err
		}
		defer ins.Close()
		for _, k := range put {
			r := want[k]
			var of any
			if r.of != 0 {
				of = r.of
			}
			if _, err := ins.ExecContext(ctx, k.id, k.reason, r.first, of, r.why, r.note, r.fixes, r.frees, r.safe, r.lname); err != nil {
				return err
			}
		}
		return nil
	})
}

// tally counts rows by reason, and the whole list by the rows it shows.
func tally(rows map[spaceKey]spaceRow) map[string]ReasonCount {
	out := map[string]ReasonCount{}
	for k, r := range rows {
		countRow(out, k.reason, r.first, 1, r.frees)
	}
	return out
}

// countRow adds n rows of a reason, of size bytes, to counts, to the whole
// list's too when they are its first; less than 0 takes them off, and a
// count left at none goes.
func countRow(counts map[string]ReasonCount, reason string, first bool, n int, size int64) {
	for _, r := range []string{reason, ""} {
		if r == "" && !first {
			continue
		}
		c := counts[r]
		c.Reason, c.Count, c.Size = r, c.Count+n, c.Size+size
		counts[r] = c
		if c.Count == 0 {
			delete(counts, r)
		}
	}
}

// keepSpace takes models kept off the list off its counts, in the keep's
// write (ids, a JSON list of them), and answers what does so once it is
// written: their rows stay till the next work-out, which it asks for. The
// caller holds t.space.mu, and the counts are known.
func (t *Tend) keepSpace(ctx context.Context, tx *sql.Tx, ids string) (func(), error) {
	rows, err := tx.QueryContext(ctx, `SELECT model_id, reason, first, frees FROM tend_space
		WHERE model_id IN (SELECT CAST(value AS INTEGER) FROM json_each(?))`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type row struct {
		id     int64
		reason string
		first  bool
		frees  int64
	}
	var gone []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.reason, &r.first, &r.frees); err != nil {
			return nil, err
		}
		if !t.space.kept[r.id] {
			gone = append(gone, r)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return func() {
		if t.space.kept == nil {
			t.space.kept = map[int64]bool{}
		}
		for _, r := range gone {
			countRow(t.space.counts, r.reason, r.first, -1, -r.frees)
			t.space.kept[r.id] = true
		}
		t.space.sum = [32]byte{} // the list is the same: its rows aren't
		t.poke()
	}, nil
}

// spaceKnown reads the counts from the table when they aren't known, as
// before the first work-out since the start, passing over the models kept
// off it since it was last worked out. The caller holds t.space.mu.
func (t *Tend) spaceKnown(ctx context.Context) error {
	if t.space.counts != nil {
		return nil
	}
	kept, err := keptOffSpace(ctx, t.db.Read(), `SELECT DISTINCT s.model_id FROM tend_kept k
		JOIN tend_space s ON s.model_id = CAST(k.key AS INTEGER) WHERE k.kind = 'space'`)
	if err != nil {
		return err
	}
	have, err := readSpace(ctx, t.db.Read())
	if err != nil {
		return err
	}
	for k := range have {
		if kept[k.id] {
			delete(have, k)
		}
	}
	t.space.counts, t.space.kept = tally(have), kept
	return nil
}

// spaceShown is what leaves out of a read of tend_space s the rows of
// models kept off the list since it was last worked out, and its
// argument: a JSON list of their ids, nil for none. It answers the counts
// too, as they are with those models left out.
func (t *Tend) spaceShown(ctx context.Context) (string, []any, map[string]ReasonCount, error) {
	t.space.mu.Lock()
	defer t.space.mu.Unlock()
	if err := t.spaceKnown(ctx); err != nil {
		return "", nil, nil, err
	}
	counts := maps.Clone(t.space.counts)
	if len(t.space.kept) == 0 {
		return `1`, nil, counts, nil
	}
	list, _ := json.Marshal(slices.Collect(maps.Keys(t.space.kept)))
	return `s.model_id NOT IN (SELECT value FROM json_each(?))`, []any{string(list)}, counts, nil
}

// spaceCounts are the Space list's counts as last kept.
func (t *Tend) spaceCounts(ctx context.Context) (Count, error) {
	t.space.mu.Lock()
	defer t.space.mu.Unlock()
	if err := t.spaceKnown(ctx); err != nil {
		return Count{}, err
	}
	// The whole list's, not the reasons' sum: a model is counted once.
	c, all := counted(space{t}, t.space.counts), t.space.counts[""]
	c.Count, c.Size = all.Count, all.Size
	return c, nil
}

func ofID(m *weighed) int64 {
	if m == nil {
		return 0
	}
	return m.id
}

// spaceEvents are the events after which the Space list is worked out again.
// A read of the output folders may make Unused files listed, or not.
var spaceEvents = map[string]bool{"models.changed": true, "models.removed": true, "roots.changed": true, "outputs.read": true}

// How soon the Space list is worked out after a change: a moment after the
// first event, so a burst is one, and no sooner than spaceEvery after the
// last time, so a scan's many writes cost a few.
const (
	spaceSoon  = 250 * time.Millisecond
	spaceEvery = 5 * time.Second
)

// Run keeps the Space list, and Missing's reasons, worked out as the models
// change, until ctx ends: once at start, then after each change.
func (t *Tend) Run(ctx context.Context) {
	sub := t.hub.Subscribe(256)
	defer func() { sub.Close() }()
	due := time.After(0)
	var last time.Time
	// Every hour the daily update check is looked at, and the list worked
	// out again: Unused follows the clock, with no model changed.
	hourly := time.NewTicker(time.Hour)
	defer hourly.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-hourly.C:
			if due == nil {
				due = time.After(max(spaceSoon, time.Until(last.Add(spaceEvery))))
			}
		case <-t.poked:
			if due == nil {
				due = time.After(max(spaceSoon, time.Until(last.Add(spaceEvery))))
			}
		case e, ok := <-sub.C():
			if !ok {
				// It fell behind: listen again, and work the list out to be
				// sure of it.
				sub = t.hub.Subscribe(256)
			} else if e.Type == "settings.changed" {
				t.identifyNew(ctx)
				continue
			} else if !spaceEvents[e.Type] {
				continue
			}
			if due == nil {
				due = time.After(max(spaceSoon, time.Until(last.Add(spaceEvery))))
			}
		case <-due:
			due, last = nil, time.Now()
			if changed, err := t.refreshMissing(ctx); err != nil && ctx.Err() == nil {
				t.log.Warn("couldn't work Missing's reasons out", "err", err)
			} else if changed {
				t.changed(Missing)
			}
			// The rules run even so: the hour's update check isn't Space's.
			changed, err := t.refreshSpace(ctx)
			switch {
			case err != nil && ctx.Err() != nil:
				continue
			case err != nil:
				t.log.Warn("couldn't work the Space list out", "err", err)
			case changed:
				t.changed(Space)
			}
			t.identifyNew(ctx)
			t.rules(ctx)
		}
	}
}

func (space) kind() string      { return Space }
func (space) ofModels() bool    { return true }
func (space) reasons() []string { return spaceReasons }

func (s space) count(ctx context.Context, p *places) (Count, error) {
	return s.t.spaceCounts(ctx)
}

// window reads a window of the list: a reason's rows, or each model's first.
func (s space) window(ctx context.Context, p *places, reason string, offset, limit int) ([]Item, int, error) {
	// Each model's first row, or a reason's rows, the most freed first, then
	// by name. Hard links free nothing more, so they go by name alone.
	where, args, order := `s.first = 1`, []any{}, `s.frees DESC, s.lname, s.model_id`
	if reason != "" {
		where, args = `s.reason = ?`, []any{reason}
	}
	if reason == ReasonLinked {
		order = `s.lname, s.model_id`
	}
	// Its total is the reason's count as kept (or the whole list's, ""), not
	// a count of the table's rows on each read.
	shown, also, counts, err := s.t.spaceShown(ctx)
	if err != nil {
		return nil, 0, err
	}
	where, args = where+` AND `+shown, append(args, also...)
	total := counts[reason].Count
	db := s.t.db.Read()
	// The window's rows are found in the index alone, then read: the rows
	// before it are passed over without reading each (review finding 12).
	rows, err := db.QueryContext(ctx, `WITH w AS MATERIALIZED (SELECT s.model_id, s.reason FROM tend_space s WHERE `+where+`
		ORDER BY `+order+` LIMIT ? OFFSET ?)
		SELECT s.model_id, s.reason, s.why, s.note, s.fixes, s.frees, s.safe, m.name, m.root_id, m.dir
		FROM w JOIN tend_space s ON s.model_id = w.model_id AND s.reason = w.reason JOIN models m ON m.id = s.model_id
		ORDER BY `+order, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Item
	for rows.Next() {
		it := Item{Kind: Space, Folder: &library.Folder{}}
		var dir, fixes string
		if err := rows.Scan(&it.ID, &it.Reason, &it.Why, &it.Note, &fixes, &it.Frees, &it.Safe, &it.Name, &it.Folder.Root, &dir); err != nil {
			return nil, 0, err
		}
		it.Fixes = strings.Split(fixes, ",")
		it.Folder.Path = strings.TrimSuffix(dir, "/")
		it.Place = p.in(it.Folder.Root, it.Folder.Path)
		out = append(out, it)
	}
	return out, total, rows.Err()
}

func (s space) keys(ctx context.Context, p *places, ids []int64) (map[int64]string, error) {
	shown, also, _, err := s.t.spaceShown(ctx)
	if err != nil {
		return nil, err
	}
	return readKeys(ctx, s.t.db, `SELECT DISTINCT s.model_id, CAST(s.model_id AS TEXT) FROM tend_space s
		WHERE `+shown+` AND s.model_id IN (SELECT value FROM json_each(?))`, ids, also...)
}

// weigh reads one model as Space weighs it, nil when it is gone.
func (s space) weigh(ctx context.Context, id int64) (*weighed, error) {
	m, err := scanWeighed(s.t.db.Read().QueryRowContext(ctx, `SELECT `+weighedColumns+` FROM models WHERE id = ? AND state = 'present'`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return m, err
}

// spaceFixes are the fixes Space's items take, and how a refusal says one
// isn't an item's.
var spaceFixes = map[string]string{
	"identify": "it is no longer listed as unidentified",
	"link":     "it can't be hard-linked to the copy kept",
	"separate": "it isn't a hard link, so there's nothing to separate",
	"delete":   "delete isn't offered for it on this list",
	"keep":     "",
}

// unlisted says why a pick made on a row of a reason can't be a step when
// its model isn't listed under that reason now.
var unlisted = map[string]string{
	ReasonDuplicate:    "it is no longer listed as a copy of another file",
	ReasonFP32:         "it is no longer listed as an fp32 file beside an fp16 or bf16 copy",
	ReasonOlder:        "it is no longer listed as an older version",
	ReasonMarked:       "it is no longer marked to remove",
	ReasonUnidentified: "it is no longer listed as unidentified",
	ReasonUnused:       "it is no longer listed as unused",
	ReasonLinked:       "it is no longer listed as a hard link",
}

// plan makes a fix of a model on the list, by what tend_space says put it
// there, checked against the models as they are now. A pick that names its
// reason, the one of the row it was made on, is planned under that reason
// alone: with the fixes its row offers, relying on nothing else, and refused
// when the model isn't listed under it now, whatever else it is listed
// under. A pick that names none stands for the one the list shows its model
// under, the first of those it holds (spec § 7, "Plans"): when that reason
// doesn't hold now the pick is refused with its why, never planned under
// another that does.
func (s space) plan(ctx context.Context, p *places, id int64, fix, reason string) (Step, string, error) {
	if _, ok := spaceFixes[fix]; !ok {
		return Step{}, "", apperr.Invalidf("items", "Space's fixes are identify, link, separate, delete and keep.")
	}
	if _, ok := unlisted[reason]; !ok && reason != "" {
		return Step{}, "", apperr.Invalidf("items", "Space has no reason called %q.", reason)
	}
	shown, also, _, err := s.t.spaceShown(ctx)
	if err != nil {
		return Step{}, "", err
	}
	rows, err := s.t.db.Read().QueryContext(ctx, `SELECT reason, coalesce(of_id, 0), fixes, frees FROM tend_space s
		WHERE `+shown+` AND model_id = ?`, append(also, id)...)
	if err != nil {
		return Step{}, "", err
	}
	listed := map[string]int64{}
	frees := map[string]int64{}
	offers := map[string]string{}
	for rows.Next() {
		var r, fixes string
		var of, n int64
		if err := rows.Scan(&r, &of, &fixes, &n); err != nil {
			rows.Close()
			return Step{}, "", err
		}
		listed[r], frees[r], offers[r] = of, n, fixes
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Step{}, "", err
	}
	m, err := s.weigh(ctx, id)
	if err != nil {
		return Step{}, "", err
	}
	if len(listed) == 0 || m == nil {
		return Step{}, offList, nil
	}
	if reason != "" {
		// Its row of that reason, and nothing of its others.
		of, ok := listed[reason]
		if !ok {
			return Step{Name: m.name}, unlisted[reason], nil
		}
		listed = map[string]int64{reason: of}
	}
	offered := map[string]bool{}
	for r := range listed {
		for _, f := range strings.Split(offers[r], ",") {
			offered[f] = true
		}
	}
	if !offered[fix] {
		return Step{Name: m.name}, spaceFixes[fix], nil
	}
	if fix == "keep" {
		return keepStep(s.t, Space, m.name, strconv.FormatInt(id, 10)), "", nil
	}
	// A large unidentified file is looked up as the Unidentified list's
	// are; one that list no longer holds is no longer unidentified.
	if fix == "identify" {
		step, why, err := unidentified(s).plan(ctx, p, id, fix, "")
		if why == offList {
			return Step{Name: m.name}, spaceFixes[fix], err
		}
		return step, why, err
	}
	var reasons []string
	of := map[string]*weighed{}
	for _, r := range spaceReasons {
		ofID, ok := listed[r]
		if !ok || !reliesOn(fix, r) {
			continue
		}
		if ofID != 0 {
			if of[r], err = s.weigh(ctx, ofID); err != nil {
				return Step{}, "", err
			}
			if of[r] == nil {
				// Its row is there, as the list's row goes with it, but it
				// isn't present: holds says so by its name.
				name, err := s.named(ctx, ofID)
				if err != nil {
					return Step{}, "", err
				}
				if name == "" {
					return Step{Name: m.name}, "the reason it was listed no longer applies", nil
				}
				of[r] = &weighed{id: ofID, name: name}
			}
		}
		why, err := s.holds(ctx, r, m, m, of[r])
		if err != nil {
			return Step{}, "", err
		}
		switch {
		case why == "":
			reasons = append(reasons, r)
		case len(reasons) == 0 || ofID != 0:
			// The reason the list shows it under; or one that says a copy
			// of it stays, which the pick may have been made on (the list
			// shows a model under each of its reasons, as one pick).
			return Step{Name: m.name}, why, nil
		}
	}
	switch {
	case fix == "link" && slices.Contains(reasons, ReasonDuplicate):
		return s.linkStep(p, m, of[ReasonDuplicate], frees[ReasonDuplicate])
	case fix == "separate" && slices.Contains(reasons, ReasonLinked):
		return s.separateStep(p, m, of[ReasonLinked])
	case fix == "delete" && len(reasons) > 0:
		return s.deleteStep(ctx, p, m, reasons, of)
	}
	return Step{Name: m.name}, "the reason it was listed no longer applies", nil
}

// reliesOn reports whether a fix of a model relies on a reason it is listed
// with: a link on its being a duplicate, a separate on its being a hard link,
// a delete on every other (a hard link is a reason to separate, not to
// delete).
func reliesOn(fix, reason string) bool {
	switch fix {
	case "link":
		return reason == ReasonDuplicate
	case "separate":
		return reason == ReasonLinked
	}
	return reason != ReasonLinked
}

// named is the name of a model whatever its state, "" when its row is gone.
func (s space) named(ctx context.Context, id int64) (string, error) {
	var name string
	err := s.t.db.Read().QueryRowContext(ctx, `SELECT name FROM models WHERE id = ?`, id).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return name, err
}

// linkStep makes a duplicate another name of the copy kept (a hard link): its
// own bytes go, while its name, the files beside it and its row stay. The
// library checks again just before it runs, the duplicate's bytes hashed
// anew; frees is what the list says it frees.
func (s space) linkStep(p *places, m, keeper *weighed, frees int64) (Step, string, error) {
	if why := linkWhyNot(p, m, keeper); why != "" {
		return Step{Name: m.name}, "it can't be hard-linked: " + why, nil
	}
	kept := p.in(keeper.root, keeper.dir())
	step := Step{Op: "link", Name: m.name, Title: fmt.Sprintf("Link %s to the copy kept in %s", m.name, kept), Frees: frees,
		keeps: map[int64]string{keeper.id: keeper.name},
		To:    kept + "/" + keeper.name,
		Files: []File{{Name: m.name, Place: p.in(m.root, m.dir()), Role: "model", Size: m.size, Does: "link"}},
		Checks: []Check{
			{Check: "same-hash", Text: "Both files are identical (checked again just before linking)."},
		},
		sum: fmt.Sprintf("%d\x00%d\x00%d\x00%s\x00%d\x00%d\x00%d", m.id, m.size, m.mtime, keeper.sha, keeper.id, keeper.size, keeper.mtime)}
	step.run = func(ctx context.Context, _ *jobs.Task) (string, error) {
		now, err := s.weigh(ctx, m.id)
		if err != nil || now == nil {
			return "it is already gone from the library", err
		}
		if now.size != m.size || now.mtime != m.mtime {
			return "it changed since the plan was made", nil
		}
		if why, err := s.holds(ctx, ReasonDuplicate, m, now, keeper); why != "" || err != nil {
			return why, err
		}
		return s.t.opts.Library.Link(ctx, m.id, keeper.id, keeper.sha, nil)
	}
	return step, "", nil
}

// separateStep gives a hard link a copy of its own again: it takes the
// space its bytes need, which its drive must have.
func (s space) separateStep(p *places, m, of *weighed) (Step, string, error) {
	path := p.path(m.root, m.rel)
	if free, err := fsx.FreeSpace(filepath.Dir(path)); err == nil && free < m.size {
		return Step{Name: m.name}, "its drive doesn't have room for a separate copy", nil
	}
	step := Step{Op: "separate", Name: m.name, Title: fmt.Sprintf("Separate %s from %s", m.name, of.name), Frees: -m.size,
		Files: []File{{Name: m.name, Place: p.in(m.root, m.dir()), Role: "model", Size: m.size, Does: "separate"}},
		Checks: []Check{
			{Check: "linked", Text: fmt.Sprintf("It is a hard link to %s, %s.", of.name, placeOf(p, m, of))},
			{Check: "room", Text: fmt.Sprintf("Its drive has room for a separate copy (%s).", queue.SizeText(m.size))},
			{Check: "same-hash", Text: "The copy is checked to be identical to it."},
		},
		sum: fmt.Sprintf("%d\x00%d\x00%d\x00%s\x00%d", m.id, m.size, m.mtime, m.fileKey, of.id)}
	step.run = func(ctx context.Context, _ *jobs.Task) (string, error) {
		now, err := s.weigh(ctx, m.id)
		if err != nil || now == nil {
			return "it is already gone from the library", err
		}
		if now.size != m.size || now.mtime != m.mtime {
			return "it changed since the plan was made", nil
		}
		if why, err := s.holds(ctx, ReasonLinked, m, now, of); why != "" || err != nil {
			return why, err
		}
		return s.t.opts.Library.Separate(ctx, m.id, nil)
	}
	return step, "", nil
}

// deleteStep deletes a model on the Space list as a delete does: the model,
// the files beside it as a move takes them, its record in the records
// folder, to the Recycle Bin. It relies on what put the model on the list,
// each reason with the model it is weighed against: checked again, with its
// files, just before it runs. A duplicate's bytes, and those of the copy it
// leaves, are then read whole and must be the same.
func (s space) deleteStep(ctx context.Context, p *places, m *weighed, reasons []string, of map[string]*weighed) (Step, string, error) {
	named := Step{Name: m.name}
	if why := s.goes(ctx, m); why != "" {
		return named, why, nil
	}
	prev := p.deletes[m.id] // read with the plan's other deletes
	if len(prev.Models) == 0 || len(prev.Models[0].Files) == 0 {
		return named, "its file isn't there", nil
	}
	if prev.ForGood > 0 {
		return named, "its drive has no Recycle Bin, and Tidy up never deletes files permanently", nil
	}
	pm := prev.Models[0]
	// Every file it sends to the Recycle Bin, but bytes a hard link keeps.
	step := Step{Op: "delete", Name: m.name, Title: "Delete " + m.name, Frees: prev.Frees, sum: prev.Confirm, removes: m.id, keeps: map[int64]string{}}
	for _, f := range pm.Files {
		place := p.in(pm.Folder.Root, pm.Folder.Path)
		if f.Elsewhere {
			place = "Records folder"
		}
		step.Files = append(step.Files, File{Name: f.Name, Place: place, Role: f.Role, Size: f.Size, Does: "trash"})
	}
	for _, reason := range reasons {
		of := of[reason]
		switch reason {
		case ReasonDuplicate:
			step.Checks = append(step.Checks, Check{Check: "same-hash", Text: fmt.Sprintf("It is identical to %s (both files are read again just before it is deleted).", of.name)})
			step.sum += fmt.Sprintf("\x00%d\x00%s\x00%d\x00%d", of.id, of.sha, of.size, of.mtime)
			step.keeps[of.id] = of.name
		case ReasonFP32:
			step.Checks = append(step.Checks, Check{Check: "kept", Text: fmt.Sprintf("Its %s copy, %s, stays.", of.precision, of.name)})
			step.sum += fmt.Sprintf("\x00%d", of.id)
			step.keeps[of.id] = of.name
		case ReasonOlder:
			step.Checks = append(step.Checks, Check{Check: "kept", Text: fmt.Sprintf("%s, %s, stays.", of.version, of.name)})
			step.sum += fmt.Sprintf("\x00%d", of.id)
			step.keeps[of.id] = of.name
		case ReasonMarked:
			step.Checks = append(step.Checks, Check{Check: "marked", Text: "It is marked to remove."})
		case ReasonUnidentified:
			step.Checks = append(step.Checks, Check{Check: "unidentified", Text: "It is unidentified."})
		case ReasonUnused:
			step.Checks = append(step.Checks, Check{Check: "unused", Text: "No picture in the output folders has used it in 90 days."})
		}
	}
	confirm := prev.Confirm
	step.run = func(ctx context.Context, _ *jobs.Task) (string, error) {
		now, err := s.weigh(ctx, m.id)
		if err != nil {
			return "", err
		}
		if now == nil {
			return "it is already gone from the library", nil
		}
		if why := s.goes(ctx, now); why != "" {
			return why, nil
		}
		for _, reason := range reasons {
			why, err := s.holds(ctx, reason, m, now, of[reason])
			if err != nil || why != "" {
				return why, err
			}
		}
		// A duplicate goes on proof, not on its row's word: both files are
		// read just before, the one that goes while it is held.
		if k := of[ReasonDuplicate]; k != nil && slices.Contains(reasons, ReasonDuplicate) {
			return s.t.opts.Library.DeleteDuplicate(ctx, m.id, confirm, k.id, k.sha, p.hashed)
		}
		return s.t.opts.Library.DeleteChecked(ctx, m.id, confirm)
	}
	return step, "", nil
}

// holds says why a reason a model was planned for doesn't hold now, "" when
// it does: was is the model as planned, now as it is, of what it was weighed
// against as planned.
func (s space) holds(ctx context.Context, reason string, was, now, of *weighed) (string, error) {
	switch reason {
	case ReasonDuplicate:
		k, err := s.weigh(ctx, of.id)
		if err != nil {
			return "", err
		}
		if k == nil || !k.proven() || k.sha != of.sha || k.size != of.size || k.mtime != of.mtime {
			return fmt.Sprintf("the copy it leaves, %s, changed or is gone", of.name), nil
		}
		if !now.proven() || now.sha != was.sha || now.sha != k.sha {
			return "its SHA256 no longer matches the plan", nil
		}
		// On disk, both as their hashes were worked out for: the file that
		// goes, and the copy it leaves, each a file of its own and not a
		// link to anything (a link is no duplicate: it holds no bytes).
		if fi, err := os.Lstat(s.path(ctx, now)); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
			return "it is now a link to another file, which holds no bytes of its own", nil
		}
		if why := s.goes(ctx, now); why != "" {
			return why, nil
		}
		switch s.stays(ctx, now, k, false) {
		case staysLink:
			return fmt.Sprintf("the copy it leaves, %s, is now a link, not a copy of its own", of.name), nil
		case staysSame:
			return fmt.Sprintf("the copy it leaves, %s, is now the same file as it, not a copy", of.name), nil
		case staysUnread:
			return fmt.Sprintf("the copy it leaves, %s, can't be read now", of.name), nil
		case staysGone, staysChanged:
			return fmt.Sprintf("the copy it leaves, %s, changed or is gone", of.name), nil
		}
	case ReasonFP32, ReasonOlder:
		k, err := s.weigh(ctx, of.id)
		if err != nil {
			return "", err
		}
		// Its row may outlive its file until the next scan: one deleted in
		// File Explorer since the list was made would leave neither copy.
		// Only that it is there, every shard of a set: a set's row holds
		// its shards' sizes together, and no hash is kept to here.
		if k == nil {
			return fmt.Sprintf("%s, the copy that would stay, is gone", of.name), nil
		}
		if k.shards > 1 {
			if there, err := s.t.opts.Library.OnDisk(ctx, k.id); err != nil {
				return "", err
			} else if !there {
				return fmt.Sprintf("%s, the copy that would stay, is gone", of.name), nil
			}
		} else {
			// One file: there as its row has it, and not the file that goes
			// under another name. A link the person made is followed, as the
			// scan that read its row followed it.
			switch s.stays(ctx, now, k, true) {
			case staysGone:
				return fmt.Sprintf("%s, the copy that would stay, is gone", of.name), nil
			case staysChanged:
				return fmt.Sprintf("%s, the copy that would stay, changed since the last scan", of.name), nil
			case staysSame:
				return fmt.Sprintf("%s, the copy that would stay, is now the same file as it, not a copy", of.name), nil
			case staysUnread:
				return fmt.Sprintf("%s, the copy that would stay, can't be read now", of.name), nil
			}
		}
		// A page linked by hand since says nothing of either's bytes: it
		// makes no model an older version, nor the newer one that stays.
		if reason == ReasonOlder && (now.linked || k.linked) {
			return "one of the two is now linked manually to a page, which doesn't prove which version its file is", nil
		}
		// It is still fp32, and the copy kept still a half-precision one of
		// the same kind, each as this build reads its header: a list worked
		// out by an older build may pair it with a mixed file.
		if reason == ReasonFP32 && (now.precision != "fp32" || !now.readNow()) {
			return "it is no longer known to be entirely fp32", nil
		}
		if reason == ReasonFP32 && (k.precision != "fp16" && k.precision != "bf16" || !k.readNow() || k.kind != now.kind) {
			return fmt.Sprintf("%s is no longer an fp16 or bf16 copy of it", of.name), nil
		}
	case ReasonLinked:
		k, err := s.weigh(ctx, of.id)
		if err != nil {
			return "", err
		}
		if k == nil || now.fileKey == "" || k.fileKey != now.fileKey {
			return fmt.Sprintf("it is no longer a hard link to %s", of.name), nil
		}
	case ReasonMarked:
		if now.mark != "remove" {
			return "it is no longer marked to remove", nil
		}
	case ReasonUnidentified:
		if now.identity != "" {
			return "it has been identified since", nil
		}
		if now.linked {
			return "it has been linked manually to a page since", nil
		}
	case ReasonUnused:
		if s.t.opts.OutputsRead == nil || !s.t.opts.OutputsRead() {
			return "the output folders aren't scanned now", nil
		}
		if since := time.Now().Add(-unusedFor).UnixMilli(); now.lastUsed >= since {
			return "a picture has used it since", nil
		}
	}
	return "", nil
}

// goes says why the file a step takes isn't the one its row is of, "" when
// it is: on disk, of the size and time everything a scan read of it, and its
// hash, was made for. A link the person made is followed, as the scan
// followed it: its row is of the file it leads to. A set's row holds its
// files' sizes together, so a set is checked by its delete alone, each file
// as the plan listed it.
func (s space) goes(ctx context.Context, m *weighed) string {
	if m.shards > 1 {
		return ""
	}
	path := s.path(ctx, m)
	fi, err := os.Lstat(path)
	if err == nil && fi.Mode()&fs.ModeSymlink != 0 {
		fi, err = os.Stat(path)
	}
	switch {
	case err != nil:
		return "its file isn't there"
	case fi.Size() != m.size || fi.ModTime().UnixMilli() != m.mtime:
		return "it changed since the last scan"
	}
	return ""
}

// How the copy a step leaves is on disk (stays).
const (
	staysThere   = iota // as its row has it, a file of its own
	staysGone           // nothing is at its name
	staysChanged        // not of its row's size and time, or not a plain file
	staysSame           // the file that goes, reached another way
	staysUnread         // one of the two can't be opened to tell them apart
	staysLink           // a link, where the copy must be a file of its own
)

// stays looks on disk at the copy k that a step taking the model goes
// leaves, both of one file: k is there, of its row's size and time, and
// isn't the file that goes under another name (a link to it put in its
// place, the same file through another library folder), which would leave
// no copy. Rows that say the two are names of one file, hard links, are the
// list's to tell, where k is a name of its own: it keeps the bytes of the
// other. followed lets k be a link the person made, its row being of the
// file it leads to; a duplicate's kept copy is never one (spec § 7).
func (s space) stays(ctx context.Context, goes, k *weighed, followed bool) int {
	path := s.path(ctx, k)
	fi, err := os.Lstat(path)
	link := err == nil && fi.Mode()&fs.ModeSymlink != 0
	if link && followed {
		fi, err = os.Stat(path)
	}
	switch {
	case err != nil:
		return staysGone
	case link && !followed:
		return staysLink
	case !fsx.Regular(fi.Mode()) || fi.Size() != k.size || fi.ModTime().UnixMilli() != k.mtime:
		return staysChanged
	}
	if !link && goes.fileKey != "" && goes.fileKey == k.fileKey {
		return staysThere
	}
	a, err := fsx.PathKey(s.path(ctx, goes))
	if err != nil {
		return staysUnread
	}
	b, err := fsx.PathKey(path)
	switch {
	case err != nil:
		return staysUnread
	case a == b:
		return staysSame
	}
	return staysThere
}

// path is where a model's file is, "" when its library folder is gone.
func (s space) path(ctx context.Context, m *weighed) string {
	roots, err := s.t.opts.Library.Roots(ctx)
	if err != nil {
		return ""
	}
	for _, r := range roots {
		if r.ID == m.root {
			return filepath.Join(r.Path, filepath.FromSlash(m.rel))
		}
	}
	return ""
}

// hashing is the duplicates' hash job while it waits or runs.
type hashing struct {
	mu   sync.Mutex
	job  int64 // 0 when none
	busy bool  // its work isn't done: the links rule waits for it
}

// hashDuplicates queues a background disk job that works out the SHA256 of
// the models a hash would prove duplicates or not, unless one is waiting or
// running: after each scan. The job reads which they are as it goes, so it
// hashes what a scan that ended meanwhile found too (issue #260). What it
// writes changes the models, after which the list is worked out again.
func (t *Tend) hashDuplicates(ctx context.Context) {
	if t.opts.Jobs == nil {
		return
	}
	if ms, err := (space{t}).unproven(ctx); err != nil || len(ms) == 0 {
		return
	}
	t.hash.mu.Lock()
	defer t.hash.mu.Unlock()
	// busy too: a job that read nothing left to hash has ended for a scan,
	// though its state says it runs a moment more.
	if t.hash.busy && t.live(ctx, t.hash.job) {
		return
	}
	j, err := t.opts.Jobs.Add(ctx, jobs.Spec{Kind: "hash", Lane: jobs.Disk, Title: "Hashing files to find duplicates"},
		func(ctx context.Context, task *jobs.Task) error {
			defer func() {
				t.hash.mu.Lock()
				t.hash.busy = false
				t.hash.mu.Unlock()
				t.poke()
			}()
			// A file is tried once as it is: one that can't be hashed, or
			// changed since its scan, doesn't keep the job going.
			type file struct{ id, size, mtime int64 }
			tried := map[file]bool{}
			for {
				// Read and, with nothing left, done under the lock a scan's
				// end takes: a scan either ended before this read, which
				// then sees its models, or finds the job done and queues
				// another.
				t.hash.mu.Lock()
				ms, err := space{t}.unproven(ctx)
				ms = slices.DeleteFunc(ms, func(m *weighed) bool { return tried[file{m.id, m.size, m.mtime}] })
				if err != nil || len(ms) == 0 {
					t.hash.busy = false
				}
				t.hash.mu.Unlock()
				switch {
				case ctx.Err() != nil:
					return context.Cause(ctx)
				case err != nil:
					t.log.Warn("couldn't read which models to hash to find duplicates", "err", err)
					return nil
				case len(ms) == 0:
					return nil
				}
				done := len(tried)
				for i, m := range ms {
					if err := task.GiveWay(ctx); err != nil {
						return err
					}
					task.Progress(jobs.Progress{Done: int64(done + i), Total: int64(done + len(ms))})
					tried[file{m.id, m.size, m.mtime}] = true
					if _, err := t.opts.Library.HashModel(ctx, m.id, nil); err != nil {
						if ctx.Err() != nil {
							return context.Cause(ctx)
						}
						t.log.Info("couldn't hash a model to find its duplicates", "model", m.id, "err", err)
					}
				}
			}
		})
	if err != nil {
		t.log.Warn("couldn't queue hashing to find duplicates", "err", err)
		return
	}
	t.hash.job, t.hash.busy = j.ID, true
}
