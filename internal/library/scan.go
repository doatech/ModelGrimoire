package library

// Scanning the library folders (docs/spec.md, § 6 "Folders and scanning";
// docs/architecture.md, "Library and jobs"). A scan reads what it compares
// (path, size, time, file key) once per root, compares in memory, opens only
// new and changed files and those that may be another's twin (rekeyed), and
// writes in batches: no query, folder read or goroutine per file.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/sidecar"
)

const (
	batchRows  = 500             // rows per transaction, each followed by one event
	batchBytes = 32 << 20        // or fewer, while their headers hold this much in memory
	focusEvery = 4 * time.Second // the window's focus queues a scan at most this often
	headFirst  = 256 << 10       // a header's first read; more when it needs it
	headMost   = 64 << 20        // what classify reads at most
	// What a model's Metadata tab keeps of a header's metadata.
	maxMetaValue = 2 << 10
	maxMetaKeys  = 200
)

// Scan queues a scan of every library folder as a disk job, and answers it.
// A scan waiting to start is the answer to another ask, unless the person
// asks while only a background one waits: theirs goes ahead of background
// work.
func (l *Library) Scan(ctx context.Context, byPerson bool) (jobs.Job, error) {
	l.scanMu.Lock()
	defer l.scanMu.Unlock()
	if w := l.waitingScan(ctx); w != nil && (w.ByPerson || !byPerson) {
		return *w, nil
	}
	return l.addScan(ctx, byPerson)
}

// ScanOnFocus is the page saying the window got focus: a background scan, at
// most every 4 s, and none while one waits or runs. ok is false when none was
// queued.
func (l *Library) ScanOnFocus(ctx context.Context) (j jobs.Job, ok bool, err error) {
	l.scanMu.Lock()
	defer l.scanMu.Unlock()
	now := time.Now()
	if l.scanning > 0 || l.waitingScan(ctx) != nil || now.Sub(l.lastFocus) < focusEvery {
		return jobs.Job{}, false, nil
	}
	l.lastFocus = now
	j, err = l.addScan(ctx, false)
	return j, err == nil, err
}

// waitingScan is the scan queued and not started, if it still waits: one
// stopped before it started never will. scanMu is held.
func (l *Library) waitingScan(ctx context.Context) *jobs.Job {
	if l.scanWaiting == nil {
		return nil
	}
	if j, err := l.opts.Jobs.Get(ctx, l.scanWaiting.ID); err != nil || j.State != jobs.Queued {
		l.scanWaiting = nil
	}
	return l.scanWaiting
}

// addScan adds the job. scanMu is held, so the job, which takes it as it
// starts, sees itself as the one waiting.
func (l *Library) addScan(ctx context.Context, byPerson bool) (jobs.Job, error) {
	if l.opts.Jobs == nil {
		return jobs.Job{}, apperr.New(apperr.Conflict, "The library can't be scanned here.")
	}
	j, err := l.opts.Jobs.Add(ctx, jobs.Spec{Kind: "scan", Lane: jobs.Disk, Title: "Scanning the library", ByPerson: byPerson},
		func(ctx context.Context, t *jobs.Task) error {
			l.scanMu.Lock()
			if l.scanWaiting != nil && l.scanWaiting.ID == t.ID() {
				l.scanWaiting = nil
			}
			l.scanning++
			ended, changes := l.scansEnded, l.changesEnded
			l.scanMu.Unlock()
			defer func() {
				l.scanMu.Lock()
				l.scanning--
				l.scansEnded++
				l.scanMu.Unlock()
			}()
			// A background scan gives way to the person's work: a scan, which
			// reads what is there then, or a move, rename or delete. Either
			// way this one's reading is older, and it stops.
			overtaken := func() bool {
				l.scanMu.Lock()
				defer l.scanMu.Unlock()
				return l.scansEnded != ended || l.changesEnded != changes
			}
			err := l.scan(ctx, t, overtaken)
			if errors.Is(err, errOvertaken) {
				l.scanMu.Lock()
				again := l.scansEnded == ended // only the person's other work ran: nothing read the folders since
				l.scanMu.Unlock()
				l.log.Info("a scan stopped: the library changed while it gave way", "again", again)
				if again {
					if _, err := l.Scan(context.Background(), false); err != nil {
						l.log.Warn("couldn't queue the scan again", "err", err)
					}
				}
				return nil
			}
			return err
		})
	if err != nil {
		return jobs.Job{}, err
	}
	l.scanWaiting = &j
	return j, nil
}

// known is a model as a scan compares it, and what a write keeps of it.
type known struct {
	id              int64
	root, rel, name string
	size, mtime     int64
	shards          int
	state           string
	fileKey, fp     string
	besides         string // the signature of the files beside it when last read
	identity        string
	linked          string // the file of a page it is linked to by hand; never with an identity
	linkedFile      string
	source          string
	site            string // the host of the page its details came from
	title, version  string
	triggers, note  string
	kind, kindFrom  string
	base            string
	adult           *bool
	serviceAdult    bool
	sha256          string
	sha256MTime     int64
	headerRead      int    // the reading of its header the row holds (HeaderReading)
	edits           uint64 // the person's changes of its note or adult mark counted when read (knownModel)

	found, claimed, rm bool // the walk found it; a new file took it over; it goes (hidden)
}

// hash is the model's SHA256, "" when it has none for its file as its row has
// it. A hash holds only for the size and time it was made for: whatever links
// a file to another, identifies one, checks it for an update or finds it for
// a workflow by a row's hash asks here, or hashSQL in a statement; Tend asks
// HashSQLOf. Three places outside the library read the stored hash as it is:
// an export's list (export/export.go), a restore's match of that list to the
// models here (export/restore.go) and the hash: filter (query/query.go).
func (m *known) hash() string { return m.hashOf(m.size, m.mtime) }

// hashOf is the model's SHA256 if it was made for a file of this size and
// time, "" otherwise: a scan asks it of the file it found, before the row
// says what that is. A row keeps the time its hash was made for and not the
// size, which is the row's own.
func (m *known) hashOf(size, mtime int64) string {
	if m.size != size || m.sha256MTime != mtime {
		return ""
	}
	return m.sha256
}

// hash's rule in a statement, as constants so the statements built from them
// are: a row is named m, or n where a statement joins models to itself, and
// the rule is written for each, here and nowhere else (a test holds the two
// to the same text).
const (
	// hashHeldSQL is true when the hash of the models row m is for the file
	// as the row has it.
	hashHeldSQL = `m.sha256_mtime_ms = m.mtime_ms`
	// hashSQL is hash for the models row m.
	hashSQL = `CASE WHEN ` + hashHeldSQL + ` THEN coalesce(m.sha256, '') ELSE '' END`
	// nHashHeldSQL is hashHeldSQL for the models row n.
	nHashHeldSQL = `n.sha256_mtime_ms = n.mtime_ms`
)

// HashSQLOf is hashSQL for a row of the models table named t ("" for models
// itself, "m." for one named m): the hash a statement outside the library
// reads, so that none reads the two columns and writes the rule again.
func HashSQLOf(t string) string { return strings.ReplaceAll(hashSQL, "m.", t) }

// knownCols are the columns known holds, each with the field it is read into.
// adult is NULL until the person or a file beside the model says: Scan leaves
// a pointer nil for a NULL.
var knownCols = []column[known]{
	{sql: "id", at: func(m *known) any { return &m.id }},
	{sql: "root_id", at: func(m *known) any { return &m.root }},
	{sql: "rel_path", at: func(m *known) any { return &m.rel }},
	{sql: "name", at: func(m *known) any { return &m.name }},
	{sql: "size", at: func(m *known) any { return &m.size }},
	{sql: "mtime_ms", at: func(m *known) any { return &m.mtime }},
	{sql: "shards", at: func(m *known) any { return &m.shards }},
	{sql: "state", at: func(m *known) any { return &m.state }},
	{sql: "coalesce(file_key, '')", at: func(m *known) any { return &m.fileKey }},
	{sql: "coalesce(fingerprint, '')", at: func(m *known) any { return &m.fp }, wrap: true},
	{sql: "besides", at: func(m *known) any { return &m.besides }},
	{sql: "coalesce(identity, '')", at: func(m *known) any { return &m.identity }},
	{sql: "coalesce(linked, '')", at: func(m *known) any { return &m.linked }},
	{sql: "linked_file", at: func(m *known) any { return &m.linkedFile }},
	{sql: "source", at: func(m *known) any { return &m.source }},
	{sql: "site", at: func(m *known) any { return &m.site }},
	{sql: "title", at: func(m *known) any { return &m.title }},
	{sql: "version_name", at: func(m *known) any { return &m.version }},
	{sql: "triggers", at: func(m *known) any { return &m.triggers }},
	{sql: "note", at: func(m *known) any { return &m.note }},
	{sql: "kind", at: func(m *known) any { return &m.kind }},
	{sql: "kind_source", at: func(m *known) any { return &m.kindFrom }, wrap: true},
	{sql: "base", at: func(m *known) any { return &m.base }},
	{sql: "adult", at: func(m *known) any { return &m.adult }},
	{sql: "service_adult", at: func(m *known) any { return &m.serviceAdult }},
	{sql: "coalesce(sha256, '')", at: func(m *known) any { return &m.sha256 }},
	{sql: "coalesce(sha256_mtime_ms, 0)", at: func(m *known) any { return &m.sha256MTime }},
	{sql: "header_read", at: func(m *known) any { return &m.headerRead }},
}

// knownColumns are knownCols' SQL, as every read of known selects them.
var knownColumns = columnList(knownCols)

// The reads of known whose text is fixed: every model, the one with an id, the
// one at a root's relative path, and the one with an id that no move holds.
var (
	knownAll       = `SELECT ` + knownColumns + ` FROM models`
	knownByID      = `SELECT ` + knownColumns + ` FROM models WHERE id = ?`
	knownAt        = `SELECT ` + knownColumns + ` FROM models WHERE root_id = ? AND rel_path = ?`
	knownNotMoving = `SELECT ` + knownColumns + ` FROM models
				WHERE id = ? AND NOT EXISTS (SELECT 1 FROM moves WHERE model_id = ?)`
)

// scanKnown reads a row of knownColumns.
func scanKnown(row interface{ Scan(...any) error }) (*known, error) {
	m := &known{}
	return m, row.Scan(columnValues(knownCols, m)...)
}

// knownModels reads what a scan compares of every model.
func (l *Library) knownModels(ctx context.Context) ([]*known, error) {
	edits := l.personal.allEdits() // counted before the read, as knownModel counts them
	rows, err := l.db.Read().QueryContext(ctx, knownAll)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*known
	for rows.Next() {
		m, err := scanKnown(rows)
		if err != nil {
			return nil, err
		}
		m.edits = edits[m.id]
		out = append(out, m)
	}
	return out, rows.Err()
}

// toRead is a new or changed file, and the model it was (nil when new).
type toRead struct {
	root  Root
	f     found
	m     *known
	again bool // the file is as it was: only the row's reading of it is older
}

// stepScanReading is where a scan starts reading the new and changed files,
// for tests that act then (l.step).
const stepScanReading = "scan-reading"

// stepScanWriting is where a scan writes the last of what it read, for
// tests that act then.
const stepScanWriting = "scan-writing"

// errOvertaken stops a scan another ran past while it gave way.
var errOvertaken = errors.New("library: another scan ran meanwhile")

// scan is the scan job.
func (l *Library) scan(ctx context.Context, t *jobs.Task, overtaken func() bool) error {
	roots, err := l.Roots(ctx)
	if err != nil {
		return err
	}
	hidden, err := l.hiddenSets(ctx)
	if err != nil {
		return err
	}
	// Read before the walk: a model added meanwhile (a download finishing)
	// isn't one this scan can miss.
	models, err := l.knownModels(ctx)
	if err != nil {
		return err
	}
	giveWay := func() error {
		if err := t.GiveWay(ctx); err != nil {
			return err
		}
		if overtaken() {
			return errOvertaken
		}
		return nil
	}
	results, err := l.walkAll(ctx, t, roots, hidden, giveWay)
	if err != nil {
		return err
	}
	l.mirrored(roots, results)

	byRel := map[string]map[string]*known{} // root, folded rel
	for _, m := range models {
		if byRel[m.root] == nil {
			byRel[m.root] = map[string]*known{}
		}
		byRel[m.root][fold(m.rel)] = m
		if h := hidden[m.root]; h != nil && hiddenUnder(strings.ToLower(m.rel), h) {
			m.rm = true
		}
	}
	var (
		reads            []toRead
		back             []int64
		pending, claimed []unhashed
		still            []unread
	)
	live := map[int64]bool{} // the hashing jobs asked of the runner, each once
	for _, w := range results {
		if !w.read {
			continue // an unplugged drive: its models stay as they are
		}
		keys, same := oneEach(w.files, byRel[w.root.ID])
		if len(same) > 0 {
			l.log.Info("left out files whose paths are a model's but for their case", "root", w.root.ID,
				"count", len(same), "files", same[:min(len(same), sameLogged)])
		}
		for i, f := range w.files {
			if keys[i] == "" {
				continue // its path is another file's but for its case: skipped whole
			}
			m := byRel[w.root.ID][keys[i]]
			switch {
			case m == nil:
				reads = append(reads, toRead{root: w.root, f: f})
				continue
			case m.size != f.size || m.mtime != f.mtime || m.shards != f.shards || m.fp == "" || m.besides != signature(f.besides):
				reads = append(reads, toRead{root: w.root, f: f, m: m})
			case m.headerRead < HeaderReading:
				reads = append(reads, toRead{root: w.root, f: f, m: m, again: true})
				if m.state == "missing" {
					back = append(back, m.id)
				}
			default:
				if m.state == "missing" {
					back = append(back, m.id)
				}
				still = append(still, unread{m, filepath.Join(w.root.Path, filepath.FromSlash(f.rel))})
				// The hashing another tool's file may ask for is owed until
				// a job is done with it: one stopped, or lost as the app
				// closed, is queued again here, from what the walk and the
				// row say alone (no file is read for it, and no row). A
				// sharded set is owed none: no single hash is its own.
				if m.identity == "" && m.hash() == "" && f.shards == 1 && slices.ContainsFunc(f.besides, mayClaim) {
					p := unhashed{w.root, f.rel, f.besides}
					if held, done := l.hashHeld(ctx, p, live); !held && !done {
						pending = append(pending, p)
					}
				}
			}
			m.found = true
		}
	}

	// Models not found where they were, and models missing already, are what
	// a new file may turn out to be: by its file key, else by its name and
	// fingerprint when exactly one has them.
	walkedRoot := map[string]walked{}
	for _, w := range results {
		walkedRoot[w.root.ID] = w
	}
	var gone []*known
	byKey := map[string]*known{}
	byNameFP := map[string][]*known{}
	for _, m := range models {
		if m.rm || m.found {
			continue
		}
		w, walkedIt := walkedRoot[m.root]
		lost := m.state == "present" && walkedIt && w.read && !under(strings.ToLower(m.rel), w.failed)
		if lost {
			gone = append(gone, m)
		}
		if lost || m.state == "missing" {
			if m.fileKey != "" {
				byKey[m.fileKey] = m
			}
			if m.fp != "" {
				k := strings.ToLower(m.name) + "\x00" + m.fp
				byNameFP[k] = append(byNameFP[k], m)
			}
		}
	}

	wr := l.newWriter()
	twins := twinsOf(models)
	for i, r := range reads {
		if i == 0 {
			l.at(stepScanReading)
		}
		if err := giveWay(); err != nil {
			if !errors.Is(err, errOvertaken) {
				wr.flush() // what was read holds; overtaken, it is older than what was written since
			}
			return err
		}
		t.Progress(jobs.Progress{Done: int64(i), Total: int64(len(reads)), Note: r.root.Label + "/" + r.f.rel}) // the file it is on
		abs := filepath.Join(r.root.Path, filepath.FromSlash(r.f.rel))
		x := l.inspect(abs, r.f)
		twins.add(r.f.size, x.fp, x.key)
		if r.again && x.fp == "" {
			// It was read once and can't be now (locked, a share that
			// dropped): the row keeps what that reading made of it, and its
			// older reading has the next scan try again.
			continue
		}
		w := write{m: r.m, root: r.root, f: r.f, facts: x}
		if r.m == nil {
			// A file key is reused once its file is deleted (at once on
			// Linux), so the bytes must agree too.
			if c := byKey[x.key]; x.key != "" && c != nil && !c.claimed && (c.fp == x.fp || c.size == r.f.size && c.mtime == r.f.mtime) {
				c.claimed = true
				w.m, w.moved = c, true
			} else if cs := byNameFP[strings.ToLower(r.f.name())+"\x00"+x.fp]; x.fp != "" && len(cs) == 1 && !cs[0].claimed {
				cs[0].claimed = true
				w.m, w.moved = cs[0], true
			}
		}
		w.values = l.merge(w.m, r.f, x)
		if w.values.identity == nil && w.values.sha256 == nil && r.f.shards == 1 {
			if p := (unhashed{r.root, r.f.rel, r.f.besides}); len(x.beside.claims) > 0 {
				// A job that holds it hashes the file as it is when it
				// comes to it, by the files beside it as read here; one
				// done with it hashed another file, or was owed nothing
				// by the files beside it then.
				if held, _ := l.hashHeld(ctx, p, live); held {
					l.hashing.read(p)
				} else {
					pending = append(pending, p)
				}
			} else if slices.ContainsFunc(r.f.besides, mayClaim) {
				l.hashing.done(p.key(), 0) // read just now: its files name no hash
			}
		}
		if w.values.claimed {
			claimed = append(claimed, unhashed{root: r.root, rel: r.f.rel})
		}
		wr.add(w)
		if err := wr.err; err != nil {
			return err
		}
	}
	t.Progress(jobs.Progress{Done: int64(len(reads)), Total: int64(len(reads))})
	// After the reads: a file just read may be an unchanged model's twin.
	if err := twins.rekeyed(still, giveWay, func(m *known, key string) { wr.add(write{m: m, key: key}) }); err != nil {
		if !errors.Is(err, errOvertaken) {
			wr.flush()
		}
		return err
	}
	for _, id := range back {
		wr.add(write{back: id})
	}
	for _, m := range gone {
		if !m.claimed {
			wr.add(write{missing: m.id})
		}
	}
	for _, m := range models {
		if m.rm {
			wr.add(write{remove: m.id})
		}
	}
	l.at(stepScanWriting)
	wr.flush()
	if wr.err != nil {
		return wr.err
	}
	// Once their rows are written, as the files were read: a stopped scan
	// still unlinks what it found claimed.
	for _, c := range claimed {
		late := context.WithoutCancel(ctx)
		if m, err := modelAt(late, l.db.Read(), c.root.ID, c.rel); err == nil {
			l.unlinkClaimed(late, m.id)
		}
	}
	if wr.wrote {
		l.hub.Publish("library.changed", map[string]any{"roots": rootIDs(roots)})
	}
	l.log.Info("scan done", "roots", len(roots), "read", len(reads), "changed", wr.count)
	if l.opts.Scanned != nil {
		left, err := l.leftovers(ctx, roots, models, results)
		if err != nil {
			return err
		}
		l.opts.Scanned(ctx, left)
	}
	if len(pending) > 0 {
		l.identifyByHash(pending)
	}
	// Search's names are read now, not as the person first types.
	if _, err := l.searchNames(ctx); err != nil {
		l.log.Warn("couldn't read the models' names for Search", "err", err)
	}
	return nil
}

// unread is a model whose file a scan takes as unchanged, by its size and
// time, and where that file is.
type unread struct {
	m    *known
	path string
}

// twins counts the models of each size and fingerprint, and of each file key:
// as the rows say, and as the files a scan reads are.
type twins struct {
	alike map[content]int
	keyed map[string]int
}

type content struct {
	size int64
	fp   string
}

func twinsOf(models []*known) twins {
	t := twins{alike: map[content]int{}, keyed: map[string]int{}}
	for _, m := range models {
		t.add(m.size, m.fp, m.fileKey)
	}
	return t
}

func (t twins) add(size int64, fp, key string) {
	t.alike[content{size, fp}]++
	if key != "" {
		t.keyed[key]++
	}
}

// rekeyed calls put for each model whose file is another than its row's file
// key says, though of the same size and time: a library copied to another
// drive or put back from a backup, or a duplicate another tool made a hard
// link of. The walk's listing doesn't say which file a name is of, so the
// file is opened, and only where the key is read against another model's: one
// of the same size and fingerprint (a duplicate, or a hard link), or a row
// with the same key, which a file made since may have been given.
func (t twins) rekeyed(still []unread, giveWay func() error, put func(m *known, key string)) error {
	for _, u := range still {
		if t.alike[content{u.m.size, u.m.fp}] < 2 && t.keyed[u.m.fileKey] < 2 {
			continue
		}
		if err := giveWay(); err != nil {
			return err
		}
		if key, err := heldKey(u.path); err == nil && key != u.m.fileKey {
			put(u.m, key)
		}
	}
	return nil
}

// unhashed is a model another tool's file names a Civitai identity for,
// which holds only once its SHA256 is known: a model of one file, as a
// sharded set has no hash of its own (unidentified).
type unhashed struct {
	root    Root
	rel     string
	besides []besideFile // as the walk found them
}

// key names the model among those the hashing jobs hold.
func (p unhashed) key() string { return p.root.ID + "\x00" + fold(p.rel) }

// fold is a path as the models table compares it (rel_path's NOCASE): the
// letters A to Z in lower case and every other byte as it is, so two paths
// fold to one key exactly when the table would hold them as one row. A name
// that isn't UTF-8 is kept byte for byte, as its row keeps it.
func fold(s string) string {
	for i := 0; i < len(s); i++ {
		if 'A' <= s[i] && s[i] <= 'Z' {
			b := []byte(s)
			for ; i < len(b); i++ {
				if 'A' <= b[i] && b[i] <= 'Z' {
					b[i] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}

// sameLogged is how many of the files a scan left out for their case its log
// line names.
const sameLogged = 20

// oneEach gives each file a walk found its key among its root's rows, and ""
// to all but one of the files whose paths fold to the same key, as two names
// that differ only in case do on a disk that keeps both: the table holds one
// row for them. The one is the row's own file when it is there, else the
// first by the bytes of its path, so it is the same file at every scan; same
// are the others' paths.
func oneEach(files []found, rows map[string]*known) (keys, same []string) {
	keys = make([]string, len(files))
	first := make(map[string]int, len(files)) // key: the file that has it
	for i, f := range files {
		k := fold(f.rel)
		j, taken := first[k]
		if !taken {
			first[k], keys[i] = i, k
			continue
		}
		was, m := files[j].rel, rows[k]
		if m != nil && was == m.rel || !(m != nil && f.rel == m.rel) && was < f.rel {
			same = append(same, f.rel)
			continue
		}
		same = append(same, was)
		first[k], keys[j], keys[i] = i, "", k
	}
	return keys, same
}

func rootIDs(roots []Root) []string {
	out := []string{}
	for _, r := range roots {
		out = append(out, r.ID)
	}
	return out
}

// hiddenUnder reports whether rel (lower-cased) is in one of the hidden
// folders.
func hiddenUnder(rel string, hidden map[string]bool) bool {
	for dir := rel; ; {
		i := strings.LastIndexByte(dir, '/')
		if i < 0 {
			return false
		}
		dir = dir[:i]
		if hidden[dir] {
			return true
		}
	}
}

// walkAll walks the roots: those on one drive one after another, different
// drives at once. A background scan gives way between folders.
func (l *Library) walkAll(ctx context.Context, t *jobs.Task, roots []Root, hidden map[string]map[string]bool, giveWay func() error) ([]walked, error) {
	seen := &keySet{keys: map[string]bool{}}
	var paths []string // resolved: a link into one is never followed
	for _, r := range roots {
		if k, err := fsx.PathKey(r.Path); err == nil {
			seen.keys[k] = true
		}
		p, err := filepath.EvalSymlinks(r.Path)
		if err != nil {
			p = r.Path
		}
		paths = append(paths, p)
	}
	var drives []string
	byDrive := map[string][]int{}
	for i, r := range roots {
		d := strings.ToLower(fsx.Drive(r.Path))
		if byDrive[d] == nil {
			drives = append(drives, d)
		}
		byDrive[d] = append(byDrive[d], i)
	}
	// giveWay hands the job's turn over; the walks take turns at asking.
	var turn sync.Mutex
	walkGiveWay := func() error {
		turn.Lock()
		defer turn.Unlock()
		return giveWay()
	}
	out := make([]walked, len(roots))
	errs := make([]error, len(drives))
	var wg sync.WaitGroup
	for n, d := range drives {
		wg.Go(func() {
			defer t.LowerPriority()()
			for _, i := range byDrive[d] {
				r := roots[i]
				progress := func(rel string) { t.Progress(jobs.Progress{Note: strings.TrimSuffix(r.Label+"/"+rel, "/")}) }
				w, err := walk(ctx, r, paths, hidden[r.ID], seen, walkGiveWay, progress)
				if err != nil {
					errs[n] = err
					return
				}
				if !w.read {
					l.log.Info("a library folder couldn't be read; its models are left as they are", "root", r.ID)
				}
				out[i] = w
			}
		})
	}
	wg.Wait()
	return out, errors.Join(errs...)
}

// mirrored adds the records kept in the records folder, when the settings
// keep them there, to what the walk found beside each model: one listing of
// each mirrored folder.
func (l *Library) mirrored(roots []Root, results []walked) {
	mirror := ""
	if l.opts.Records != nil {
		mirror = l.opts.Records()
	}
	if mirror == "" {
		return
	}
	var sroots []sidecar.Root
	for _, r := range roots {
		sroots = append(sroots, sidecar.Root{Label: r.Label, Path: r.Path, Main: r.Main})
	}
	listed := map[string]map[string]besideFile{} // mirrored folder: lower-cased name
	for wi := range results {
		w := &results[wi]
		for fi := range w.files {
			f := &w.files[fi]
			p, err := sidecar.MirrorPath(mirror, sroots, filepath.Join(w.root.Path, filepath.FromSlash(f.rel)))
			if err != nil {
				continue
			}
			dir := filepath.Dir(p)
			names, ok := listed[dir]
			if !ok {
				names = map[string]besideFile{}
				entries, _ := os.ReadDir(dir)
				for _, e := range entries {
					if info, err := e.Info(); err == nil && fsx.Regular(info.Mode()) {
						names[strings.ToLower(e.Name())] = besideFile{role: roleRecord, path: filepath.Join(dir, e.Name()),
							size: info.Size(), mtime: info.ModTime().UnixMilli()}
					}
				}
				listed[dir] = names
			}
			if rec, ok := names[strings.ToLower(filepath.Base(p))]; ok {
				// The mirror is where records go: one there is the record.
				f.besides = append(slices.DeleteFunc(f.besides, func(b besideFile) bool { return b.role == roleRecord }), rec)
			}
		}
	}
}
