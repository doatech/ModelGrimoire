package library

// Identify (docs/spec.md, § 7 "Identify"): a file not downloaded here that a
// service knows by its bytes takes the service's word, as a download of it
// would have: our record beside it (only where a record is ours), Civitai's
// .civitai.info when the settings write one, and its row read again with the
// service's word over what the files say. What it was before is kept in
// identified, so Restore can put it back.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/doatech/modelgrimoire/internal/classify"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/layout"
	"github.com/doatech/modelgrimoire/internal/sidecar"
	"github.com/doatech/modelgrimoire/internal/source"
)

// was is what a service's word changes of a model, as identify found it.
type was struct {
	Source       string `json:"source"`
	Title        string `json:"title"`
	Version      string `json:"version"`
	Triggers     string `json:"triggers"`
	Kind         string `json:"kind"`
	KindFrom     string `json:"kindFrom"`
	Base         string `json:"base"`
	ServiceAdult bool   `json:"serviceAdult"`
	Site         string `json:"site,omitempty"` // the host of its details' page
	// Over is the page's file a hand link named when an identify, or another
	// link, kept this over it: until that one's row is written the model is
	// still linked to Over, and this is what it was before either.
	Over string `json:"over,omitempty"`
	// Keeps says it was identified on a build whose read again keeps the
	// record there before where it writes ours and identify wrote none
	// (#320). Without it a read again of v0.11 may have written ours since,
	// keeping nothing of the record before.
	Keeps bool `json:"keeps,omitempty"`
}

// of reports whether w is what model m was before it became what it is now:
// identified, or linked, as identity, or still linked to the page that was
// being replaced when the write stopped short.
func (w was) of(m *known, identity string) bool {
	return cmpOr(m.identity, m.linked) == identity || w.Over != "" && m.identity == "" && m.linked == w.Over
}

// Unknown is a model no service is known for, as identify looks it up: one
// file, present.
type Unknown struct {
	ID     int64
	Name   string
	Size   int64
	MTime  int64
	AutoV1 string
	SHA256 string   // for its size and time; "" when it isn't hashed yet
	Names  []string // what its header calls it: its model spec's title, kohya's output name, a GGUF's name
}

// Unknowns reads the models of a selection no service is known for: present
// ones of one file, by id.
func (l *Library) Unknowns(ctx context.Context, sel Selection) ([]Unknown, error) {
	where, args, err := sel.where()
	if err != nil {
		return nil, err
	}
	rows, err := l.db.Read().QueryContext(ctx, `SELECT m.id, m.name, m.size, m.mtime_ms, coalesce(m.autov1, ''),
		`+hashSQL+`,
		coalesce(json_extract(d.header, '$.meta."modelspec.title"'), ''), coalesce(json_extract(d.header, '$.meta.ss_output_name'), ''),
		coalesce(json_extract(d.header, '$.meta."general.name"'), '')
		FROM models m LEFT JOIN model_details d ON d.model_id = m.id
		WHERE m.state = 'present' AND m.identity IS NULL AND m.shards = 1 AND (`+where+`) ORDER BY m.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Unknown
	for rows.Next() {
		var u Unknown
		names := make([]string, 3)
		if err := rows.Scan(&u.ID, &u.Name, &u.Size, &u.MTime, &u.AutoV1, &u.SHA256, &names[0], &names[1], &names[2]); err != nil {
			return nil, err
		}
		for _, n := range names {
			n = source.Label(n)
			if n != "" && !slices.ContainsFunc(u.Names, func(m string) bool { return strings.EqualFold(m, n) }) {
				u.Names = append(u.Names, n)
			}
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// unidentified says why model m can't be identified as the file whose SHA256
// is sum, "" when it can.
func unidentified(m *known, sum string) string {
	switch {
	case m.state != "present":
		return "its file isn't there"
	case m.identity != "":
		return "a service is known for it already"
	case m.shards > 1:
		return "it is a sharded set, which no single hash identifies"
	case sum == "" || m.hash() != sum:
		return "its file changed since it was hashed"
	}
	return ""
}

// unlinked says why a page can't be kept by hand for model m as the file k,
// "" when it can: a file there with the model's bytes is a match, and is
// never kept as less.
func unlinked(m *known, k source.Known) string {
	switch {
	case m.state != "present":
		return "its file isn't there"
	case m.identity != "":
		return "a service is known for it already"
	case m.shards > 1:
		return "it is a sharded set, which no single file on a page stands for"
	case m.hash() != "" && k.File.SHA256 == m.hash():
		return "the file on that page has the same bytes, so it is identified by them, not linked manually"
	}
	return ""
}

// Identify fills in a model with what a service says of the file k, whose
// SHA256 is the model's own (sum, worked out for its size and time): our
// record, the .civitai.info beside it when info is set and k is Civitai's,
// and its row. A page kept for it by hand goes: its bytes say what it is now.
// It answers why it couldn't, "" when it is done.
func (l *Library) Identify(ctx context.Context, id int64, k source.Known, sum string, info bool) (string, error) {
	if !validHash(sum) || k.File.SHA256 != sum || k.File.Identity == "" {
		return "the service's file isn't this one", nil
	}
	return l.fill(ctx, id, k, info, func(m *known) string { return unidentified(m, sum) }, false, false)
}

// LinkByHand fills in a model with what a service says of the file k of a
// page the person keeps for it, though its bytes aren't k's (docs/spec.md,
// § 7 "Identify"): our record, which says so and holds the model's own
// SHA256, never k's, and its row, whose identity stays empty with k's in
// linked. No .civitai.info is written: that file says what bytes a version
// has. What the model was before is kept as Identify keeps it, so Restore
// unlinks it. It answers why it couldn't, "" when it is done.
func (l *Library) LinkByHand(ctx context.Context, id int64, k source.Known) (string, error) {
	return l.linkByHand(ctx, id, k, false)
}

// linkByHand is LinkByHand; again keeps a record of ours in step with records
// off, as ReadAgain does.
func (l *Library) linkByHand(ctx context.Context, id int64, k source.Known, again bool) (string, error) {
	if !source.Linkable(k.File.Identity) {
		return "the file at that link isn't one listed on a service's page", nil
	}
	if !source.LinkedFile(k.File.Name) {
		k.File.Name = "" // shown, never used: an odd name isn't kept
	}
	return l.fill(ctx, id, k, false, func(m *known) string { return unlinked(m, k) }, true, again)
}

// fill is Identify, or with byHand LinkByHand: can says why the model, as
// its row is at each step, can't take k's word. With again (ReadAgain), a
// record of ours that holds a service's word is written with records off
// too: a scan would read the old word back from it.
func (l *Library) fill(ctx context.Context, id int64, k source.Known, info bool, can func(*known) string, byHand, again bool) (string, error) {
	m, err := l.knownModel(ctx, id)
	if errors.Is(err, errNoModel) {
		return "it isn't in the library any more", nil
	}
	if err != nil {
		return "", err
	}
	if why := can(m); why != "" {
		return why, nil
	}
	roots, err := l.Roots(ctx)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(roots, func(r Root) bool { return r.ID == m.root })
	if i < 0 {
		return "its library folder isn't there any more", nil
	}
	abs := filepath.Join(roots[i].Path, filepath.FromSlash(m.rel))
	stale := "its file changed since it was hashed"
	if byHand {
		stale = "its file changed since the last scan"
	}
	if fi, err := os.Stat(abs); err != nil || fi.Size() != m.size || fi.ModTime().UnixMilli() != m.mtime {
		return stale, nil
	}
	// Our record, when the settings write one and the file there, if any, is
	// ours: another tool's .json of that name stays as it is.
	at, before := "", []byte(nil)
	if writes := l.opts.WriteRecords == nil || l.opts.WriteRecords(); writes || again {
		if at, err = l.recordAt(roots, abs); err != nil {
			return "", err
		}
		switch b, err := sidecar.ReadBeside(at); {
		case errors.Is(err, fs.ErrNotExist):
			if !writes {
				at = ""
			}
		case err != nil:
			return "", err
		default:
			if r, err := sidecar.ReadRecord(at); err != nil || !writes && r.Source.Provider == "" {
				at = ""
			} else {
				before = b
			}
		}
	}
	raw := []byte(nil)
	infoAt := filepath.Join(filepath.Dir(abs), sidecar.Stem(m.name)+".civitai.info")
	if _, err := os.Lstat(infoAt); info && k.Resolved.Source == source.Civitai && errors.Is(err, fs.ErrNotExist) {
		raw = k.Resolved.About.Raw
	}

	// What it was goes first, so a crash after the files are written still
	// leaves it to restore. A model linked by hand keeps what it was before
	// that link: the link's details aren't its own to go back to. What an
	// identify stopped short kept stays: the files there now are its own.
	var (
		why      string
		wrote    bool   // a hand link, or an identify stopped short, before this wrote our record
		prior    *was   // what it was before a hand link, nil with none
		keptInfo string // the .civitai.info an identify stopped short wrote, "" for none
	)
	changed := func(e *known) string {
		if why := can(e); why != "" {
			return why
		}
		if e.size != m.size || e.mtime != m.mtime || e.rel != m.rel || e.linked != m.linked {
			return stale
		}
		return ""
	}
	err = l.db.Write(ctx, func(tx *sql.Tx) error {
		why, wrote, prior, keptInfo = "", false, nil, ""
		e, err := scanKnown(tx.QueryRowContext(ctx, knownByID, id))
		if errors.Is(err, sql.ErrNoRows) {
			why = "it isn't in the library any more"
			return nil
		}
		if err != nil {
			return err
		}
		if why = changed(e); why != "" {
			return nil
		}
		// Not while it moves, as ChangeModel: its record is on its way, and
		// what is written where it is now would be left there or lost.
		if why, err = movingNow(ctx, tx, id); err != nil || why != "" {
			return err
		}
		now := was{Source: e.source, Title: e.title, Version: e.version, Triggers: e.triggers, Kind: e.kind,
			KindFrom: e.kindFrom, Base: e.base, ServiceAdult: e.serviceAdult, Site: e.site}
		record := before
		var (
			kept, keptAs, keptSum string
			keptRecord            []byte
			keptWrote             bool
			kw                    was
		)
		err = tx.QueryRowContext(ctx, `SELECT identity, record, wrote_record, info_sha256, was FROM identified WHERE model_id = ?`,
			id).Scan(&keptAs, &keptRecord, &keptWrote, &keptSum, &kept)
		if err == nil {
			err = json.Unmarshal([]byte(kept), &kw)
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		switch {
		case e.linked == "" && err == nil:
			// Kept for a model with no identity and no link: an identify
			// or a hand link stopped after this, whose files are there now.
			// What it kept is still what the model was.
			now, keptInfo = kw, keptSum
			now.Over = ""
			if keptWrote {
				record, wrote = keptRecord, true
			}
		case e.linked != "":
			// Unlinked first, in what is kept: with nothing kept of before
			// the link (a database made again from the records), it was a
			// file with no service's word.
			now, record = was{}, nil
			switch {
			case err == nil && (keptAs == e.linked || kw.Over == e.linked):
				// Kept when it was linked, or by a write over the link that
				// stopped short: what it was before the link either way.
				now, record, wrote, keptInfo = kw, keptRecord, keptWrote, keptSum
			default:
				// Nothing kept: what of the link's record isn't the page's
				// word is what it was, as Unlink with nothing kept leaves it.
				var there sidecar.Record
				if wrote = before != nil && json.Unmarshal(before, &there) == nil && there.Source.LinkedBy != ""; wrote {
					if record, err = unsaidRecord(there); err != nil {
						return err
					}
				}
			}
			// Until its row is written it is still linked to that page, and
			// Restore takes it so.
			now.Over = e.linked
			prior = &now
		}
		now.Keeps = true
		w, _ := json.Marshal(now)
		_, err = tx.ExecContext(ctx, `INSERT INTO identified (model_id, identity, record, wrote_record, info_sha256, was, identified_ms)
			VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT (model_id) DO UPDATE SET identity = excluded.identity, record = excluded.record,
			wrote_record = excluded.wrote_record, info_sha256 = excluded.info_sha256, was = excluded.was, identified_ms = excluded.identified_ms`,
			id, k.File.Identity, record, wrote || at != "", infoSum(raw, keptInfo), string(w), time.Now().UnixMilli())
		return err
	})
	if err != nil || why != "" {
		return why, err
	}
	if l.kept != nil {
		l.kept()
	}
	// Just before its files, again, as a read again looks: a move that took
	// the model since isn't written where it is leaving. What was kept
	// stays, as for an identify stopped short. (Read whatever the job's
	// context: a stop here is the row's write's to answer, as it was.) Under
	// the model's lock, with its record's and .civitai.info's writes: that
	// keeps the note it reads, which a note saved meanwhile would be written
	// over by, no move plans the model until they are written, and none is
	// written once a delete has sent its files away.
	unlock, err := l.lockPersonal(context.WithoutCancel(ctx), id)
	if err != nil {
		return "", err
	}
	if why, err := l.writableNow(context.WithoutCancel(ctx), m); err != nil || why != "" {
		unlock()
		return why, err
	}

	r := identifiedRecord(k, m.name, m.size)
	if byHand {
		// The record says what the page says, and that the file is the
		// person's own: its SHA256, when known, never the page's file's.
		r.Integrity.SHA256 = m.hash()
		r.Source.LinkedBy, r.Source.LinkedFile = sidecar.ByHand, k.File.Name
	}
	l.at(stepFilling)
	if at != "" {
		if _, err := sidecar.WriteRecord(at, r); err != nil {
			l.log.Info("couldn't write the record of a model identified", "model", id, "err", err)
			at = ""
		}
	}
	if raw != nil {
		l.at(stepFillingInfo)
		if wrote, err := sidecar.WriteIfMissing(infoAt, raw); err != nil || !wrote {
			l.log.Info("couldn't write the .civitai.info of a model identified", "model", id, "err", err)
			raw = nil
		}
	}
	unlock()

	// Its row, read as a scan would with the service's word over the files'
	// (its record may not be there to say it), against the row as it is now.
	f := found{rel: m.rel, size: m.size, mtime: m.mtime, shards: 1, head: m.size}
	f.besides = l.besidesIn(roots, filepath.Dir(abs), m.name)
	x := l.inspect(abs, f)
	x.beside.over(r, k.File.Identity)
	l.at(stepFilled)
	claimed := false
	err = l.db.Write(ctx, func(tx *sql.Tx) error {
		why, claimed = "", false
		e, err := scanKnown(tx.QueryRowContext(ctx, knownByID, id))
		if errors.Is(err, sql.ErrNoRows) {
			why = "it isn't in the library any more"
			return nil
		}
		if err != nil {
			return err
		}
		if why = changed(e); why != "" {
			return nil
		}
		// A move that took the model since the look before its files: its
		// row isn't written here, and what was kept stays, as for an
		// identify stopped short. The move writes the row itself, from the
		// files it carries: filled in when they went with it, as it was
		// when they didn't. Read with the write, nothing comes between.
		if why, err = movingNow(ctx, tx, id); err != nil || why != "" {
			return err
		}
		if prior != nil {
			// The page it was linked to says nothing of it any more, nor does
			// an update check of that page: unless it is that page again (a
			// read again), whose check and the person's skip still hold.
			kind, from := e.kind, e.kindFrom
			same := e.linked == k.File.Identity
			prior.onto(e)
			if from == "person" {
				e.kind, e.kindFrom = kind, from // chosen while it was linked, and still theirs
			}
			if !same {
				if _, err := tx.ExecContext(ctx, `UPDATE models SET update_state = '', update_to = NULL, update_skip = NULL, checked_ms = NULL
					WHERE id = ?`, id); err != nil {
					return err
				}
			}
		}
		v := l.merge(e, f, x)
		v.personalSince(e, m, l.personal.editsOf(id) != m.edits)
		claimed = v.claimed
		if _, err := l.writeModel(ctx, tx, write{m: e, root: roots[i], f: f, facts: x, values: v}, time.Now().UnixMilli()); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE identified SET wrote_record = ?, info_sha256 = ? WHERE model_id = ?`, wrote || at != "", infoSum(raw, keptInfo), id)
		return err
	})
	if err != nil || why != "" {
		return why, err
	}
	l.modelsWritten([]int64{id}, nil)
	if claimed {
		// Another tool's file beside it names its bytes: they say what it
		// is, and the page isn't kept over them.
		l.unlinkClaimed(ctx, id)
		return "a file beside it gives its hash, so it is identified by that, not linked manually", nil
	}
	return "", nil
}

// Steps of an identify, a read again or a restore, for tests that stop it
// there.
const (
	stepFilling     = "filling"      // under the model's lock, its record not yet written
	stepFillingInfo = "filling info" // an identify's record written, its .civitai.info not yet
	stepFilled      = "filled"       // its files read for its row, which isn't written yet
	stepRestoring   = "restoring"    // a restore has looked at its files; its lock isn't taken yet
)

// writableNow says, under the lock of model m, as read before it, why its
// record can't be written now, "" when it can: a delete has sent its files
// away (a record would stay beside nothing), it isn't the model read, or a
// move has it. The delete removes the row after it lets the lock go and
// clears the gone mark then, and SQLite gives a removed top id to the next
// new model, which may be a new file at the same place; so the row is asked
// of after the mark, by its id, its place and its file: no row is the model
// gone, one at another place another model or this one moved, one whose
// file isn't the one read (its size, time or file key) another file there.
// Its identity isn't asked of: its place and file pin it, and a read again
// asks of its identity itself.
func (l *Library) writableNow(ctx context.Context, m *known) (string, error) {
	if l.personal.isGone(m.id) {
		return "it isn't in the library any more", nil
	}
	e, err := scanKnown(l.db.Read().QueryRowContext(ctx, knownByID, m.id))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "it isn't in the library any more", nil
	case err != nil:
		return "", err
	case e.root != m.root || e.rel != m.rel:
		return "it isn't where it was any more", nil
	case e.size != m.size || e.mtime != m.mtime || e.fileKey != "" && m.fileKey != "" && e.fileKey != m.fileKey:
		return "its file changed since the last scan", nil
	}
	return movingNow(ctx, l.db.Read(), m.id)
}

// movingNow says why model id can't be filled in now, "" when it can: a
// move has it in its journal until its new place is written.
func movingNow(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id int64) (string, error) {
	var moving bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM moves WHERE model_id = ?)`, id).Scan(&moving); err != nil {
		return "", err
	}
	if moving {
		return "it is being moved", nil
	}
	return "", nil
}

// onto puts what a model was over its row as read, with no identity and no
// page linked by hand: a merge then takes it for the library's word.
func (w was) onto(e *known) {
	e.identity, e.linked, e.linkedFile = "", "", ""
	e.source, e.title, e.version, e.triggers = w.Source, w.Title, w.Version, w.Triggers
	e.kind, e.kindFrom, e.base, e.serviceAdult = w.Kind, w.KindFrom, w.Base, w.ServiceAdult
	e.site = w.Site
}

// Restore puts back what a model was before Identify filled it in, or
// LinkByHand did (a model's Unlink): our record as it was, with the
// person's note and mark as they are now (none, if it had none and they have
// none); no .civitai.info that Identify wrote and no one changed since; and
// its row's details, read again from its files. A model linked by hand with
// nothing kept of before (a database made again from the records) goes back
// to a file with no service's word, and one whose file is missing is
// unlinked without it (unlinkMissing). It answers why it couldn't, "" when
// it is done, and with unlink whether it was asked of a model linked by hand.
func (l *Library) Restore(ctx context.Context, id int64) (why string, unlink bool, err error) {
	why, err = l.restore(ctx, id, &unlink)
	return why, unlink, err
}

func (l *Library) restore(ctx context.Context, id int64, unlink *bool) (string, error) {
	m, err := l.knownModel(ctx, id)
	if errors.Is(err, errNoModel) {
		return "it isn't in the library any more", nil
	}
	if err != nil {
		return "", err
	}
	*unlink = m.linked != ""
	// Not while it moves, as it isn't filled in then: the record put back
	// and the .civitai.info taken away would be where it is leaving, and
	// what was kept of it, used up, couldn't be put back again.
	if why, err := movingNow(ctx, l.db.Read(), id); err != nil || why != "" {
		return why, err
	}
	var (
		identity, info, wasJSON string
		pending                 string // a read again's, stopped short
		record                  []byte
		wroteRecord             bool
		identifiedAt            int64
		w                       was
	)
	err = l.db.Read().QueryRowContext(ctx, `SELECT identity, record, wrote_record, info_sha256, info_pending, was, identified_ms
		FROM identified WHERE model_id = ?`, id).Scan(&identity, &record, &wroteRecord, &info, &pending, &wasJSON, &identifiedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows) && m.linked != "":
		identity, wroteRecord = m.linked, true // its record, if ours says the link, is the link's
	case errors.Is(err, sql.ErrNoRows):
		return "no details from before it was identified were kept", nil
	case err != nil:
		return "", err
	default:
		if err := json.Unmarshal([]byte(wasJSON), &w); err != nil {
			return "", err
		}
	}
	switch {
	case m.state != "present" && m.linked == "":
		// Its details from before are read again from its file.
		return "its file isn't there", nil
	case !w.of(m, identity):
		return "it has been identified differently since", nil
	}
	roots, err := l.Roots(ctx)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(roots, func(r Root) bool { return r.ID == m.root })
	if i < 0 {
		return "its library folder isn't there any more", nil
	}
	abs := filepath.Join(roots[i].Path, filepath.FromSlash(m.rel))
	dir := filepath.Dir(abs)
	// Missing, or gone since the last scan: a file at its place now is
	// another's until a scan says so, and isn't read.
	if _, err := os.Stat(abs); m.state != "present" || err != nil {
		if m.linked == "" {
			return "its file isn't there", nil
		}
		// Our record must be reached to take the link off it: else it says
		// the link again once the file is found.
		if !reachable(roots[i].Path, dir) {
			return "its library folder can't be reached now", nil
		}
		if !l.recordsReachable(roots, abs) {
			return "its records folder can't be reached now", nil
		}
		if wroteRecord {
			// An identify over the link stopped short wrote the record it
			// kept as the service's, not the link's.
			gone := *m
			if w.Over != "" {
				gone.identity = identity
			}
			why, err := l.restoreRecordLocked(ctx, m, func() error {
				return l.restoreRecord(roots, abs, record, wasJSON == "", "", &gone)
			})
			if errors.Is(err, errUnread) {
				return "its record can't be read", nil
			}
			if err != nil || why != "" {
				return why, err
			}
		}
		return l.unlinkMissing(ctx, m, roots, dir, identity, w, wasJSON != "")
	}
	// Its file is there, so its library folder is; the records folder may
	// not be, and its record there would say the link, or the service's
	// word an identify wrote, again once it is back.
	// Identify wrote none, but on a build from before #320 a read again may
	// have since, keeping nothing of the record before: that record
	// says the service's word, so it waits for the records folder too, and
	// only that word goes from one that names its identity and was written
	// after identify.
	v011 := m.linked == "" && !wroteRecord && !w.Keeps
	if (m.linked != "" || wroteRecord || v011) && !l.recordsReachable(roots, abs) {
		return "its records folder can't be reached now", nil
	}
	named := ""
	if v011 {
		at, err := l.recordAt(roots, abs)
		if err != nil {
			return "", err
		}
		if writtenSince(at, identifiedAt) {
			named = identity
		}
	}
	// Just before its files, again, as an identify looks: a move that took
	// the model since the first look isn't written where it is leaving.
	why, err := l.restoreRecordLocked(ctx, m, func() error {
		if !wroteRecord && named == "" {
			return nil
		}
		return l.restoreRecord(roots, abs, record, wasJSON == "", named, nil)
	})
	if err != nil {
		// A move that took the model just now has its record open,
		// which on Windows refuses the write: that is why, not an error.
		if why, merr := movingNow(context.WithoutCancel(ctx), l.db.Read(), id); merr == nil && why != "" {
			return why, nil
		}
		return "", err
	}
	if why != "" {
		return why, nil
	}
	if info != "" || pending != "" {
		// Identify's own: as it wrote it, or as a read again stopped short
		// was writing it over that.
		p := filepath.Join(dir, sidecar.Stem(m.name)+".civitai.info")
		if sum := fileSum(p, maxInfo); sum != "" && (sum == info || sum == pending) {
			if err := os.Remove(p); err != nil {
				return "", err
			}
		}
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return "its file isn't there", nil
	}
	f := found{rel: m.rel, size: fi.Size(), mtime: fi.ModTime().UnixMilli(), shards: 1, head: fi.Size()}
	f.besides = l.besidesIn(roots, dir, m.name)
	x := l.inspect(abs, f)
	l.at(stepFilled)
	err = l.db.Write(ctx, func(tx *sql.Tx) error {
		why = ""
		e, err := scanKnown(tx.QueryRowContext(ctx, knownByID, id))
		if err != nil {
			return err
		}
		if !w.of(e, identity) || e.rel != m.rel {
			why = "it has been identified differently since"
			return nil
		}
		// A move that took the model since the last look: what was kept of
		// it stays, to restore from once the move is done. Read here, with
		// the write that uses it up, no move can come between.
		if why, err = movingNow(ctx, tx, id); err != nil || why != "" {
			return err
		}
		w.onto(e)
		v := l.merge(e, f, x)
		v.personalSince(e, m, l.personal.editsOf(id) != m.edits)
		if _, err := l.writeModel(ctx, tx, write{m: e, root: roots[i], f: f, facts: x, values: v}, time.Now().UnixMilli()); err != nil {
			return err
		}
		// The service's description goes too (a write keeps one it isn't
		// given), and what an update check found of the identity that goes.
		if _, err := tx.ExecContext(ctx, `UPDATE model_details SET meta = ? WHERE model_id = ?`, v.meta, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE models SET update_state = '', update_to = NULL, update_skip = NULL, checked_ms = NULL
			WHERE id = ?`, id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM identified WHERE model_id = ?`, id)
		return err
	})
	if err != nil || why != "" {
		return why, err
	}
	l.modelsWritten([]int64{id}, nil)
	return "", nil
}

// restoreRecordLocked runs put, Restore's write of model m's record, under
// the model's lock, as Identify writes it: the note it keeps is the one there
// as it writes, and no move plans the model meanwhile. It answers why it
// didn't, "" when put ran: a move has the model.
func (l *Library) restoreRecordLocked(ctx context.Context, m *known, put func() error) (string, error) {
	l.at(stepRestoring)
	unlock, err := l.lockPersonal(ctx, m.id)
	if err != nil {
		return "", err
	}
	defer unlock()
	if why, err := l.writableNow(ctx, m); err != nil || why != "" {
		return why, err
	}
	l.at(stepFilling)
	return "", put()
}

// unlinkMissing is Unlink of a model linked by hand whose file isn't there
// (docs/spec.md, § 7 "Identify"): with no file to read again, what it was
// before the link goes back over its row as kept (with kept false, nothing
// was: the page's word goes, its kind stays but not as the page's), with
// what the files beside where it was say of its record, pictures and other
// tools' details. Our record there was put back already. Its state stays as
// it is, and the scan that finds its file reads it again whole.
func (l *Library) unlinkMissing(ctx context.Context, m *known, roots []Root, dir, identity string, w was, kept bool) (string, error) {
	b := l.readBesides(l.besidesIn(roots, dir, m.name), m.size)
	why := ""
	err := l.db.Write(ctx, func(tx *sql.Tx) error {
		why = ""
		e, err := scanKnown(tx.QueryRowContext(ctx, knownByID, m.id))
		if errors.Is(err, sql.ErrNoRows) {
			why = "it isn't in the library any more"
			return nil
		}
		if err != nil {
			return err
		}
		switch {
		case !w.of(e, identity) || e.root != m.root || e.rel != m.rel:
			why = "it has been identified differently since"
			return nil
		case m.state != "present" && e.state == "present":
			why = "its file was found again in the meantime"
			return nil
		}
		kind, from := e.kind, e.kindFrom
		w.onto(e)
		switch {
		case from == "person":
			e.kind, e.kindFrom = kind, from // chosen while it was linked, and still theirs
		case !kept:
			// What the file says of its kind and base is read again when it
			// is found; until then it keeps the kind, though not as the
			// page's word, and no base, which may be the page's.
			e.kind, e.kindFrom = kind, from
			if from == classify.FromService {
				e.kindFrom = ""
			}
		}
		_, _, thumb := l.thumbnail(e.fp)
		// header_read 0 has the scan that finds it read it again whole, as
		// a row of an older reading, though nothing beside it changed.
		if _, err := tx.ExecContext(ctx, `UPDATE models SET identity = NULL, linked = NULL, linked_file = '', source = ?, site = ?,
			title = ?, version_name = ?, version_num = ?, triggers = ?, kind = ?, kind_source = ?, base = ?, service_adult = ?,
			has_record = ?, has_preview = ?, besides = '', header_read = 0, search = ?,
			update_state = '', update_to = NULL, update_skip = NULL, checked_ms = NULL WHERE id = ?`,
			e.source, e.site, e.title, e.version, versionNumber(e.version), e.triggers, e.kind, e.kindFrom, e.base, e.serviceAdult,
			b.hasRecord, b.hasPreview || hasSamples(b.meta) || thumb, searchText(e.name, e.title, e.triggers, e.note), e.id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE model_details SET meta = ? WHERE model_id = ?`, b.meta.json(), e.id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM identified WHERE model_id = ?`, e.id)
		return err
	})
	if err != nil || why != "" {
		return why, err
	}
	l.modelsWritten([]int64{m.id}, nil)
	return "", nil
}

// isDir reports whether path is a folder that can be reached now.
func isDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

// reachable reports whether folder dir in library folder root can be told
// from here: root is a folder now, and no link or junction on the way down
// to dir leads nowhere, as one to an unplugged drive does (walk passes such
// a link by too). A folder that isn't there at all was taken away with what
// was in it.
func reachable(root, dir string) bool {
	if !isDir(root) {
		return false
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil || rel == "." {
		return err == nil
	}
	at := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		at = filepath.Join(at, part)
		fi, err := os.Lstat(at)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return true
		case err != nil:
			return false
		case fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 && !isDir(at):
			return false
		}
	}
	return true
}

// recordsReachable reports whether the folder in the records folder that the
// record of the model at abs is in, or would go in, can be told from here, as
// reachable tells a library folder's; true with no records folder.
func (l *Library) recordsReachable(roots []Root, abs string) bool {
	records := l.records()
	if records == "" {
		return true
	}
	at, err := sidecar.MirrorPath(records, sidecarRoots(roots), abs)
	if err != nil {
		return false
	}
	return reachable(records, filepath.Dir(at))
}

// errUnread is a record restoreRecord couldn't read for a model whose file
// isn't there: what it says can't be told.
var errUnread = errors.New("the record can't be read")

// restoreRecord puts back the record a model had before it was identified
// (before, nil for none), keeping the person's note and mark from the record
// there now. A record there that isn't ours is left as it is, and with
// linkOnly so is one that doesn't say a page was linked by hand: nothing was
// kept of who wrote it. With named, nothing of before was kept for the
// record there: only one that names that identity is identify's, and its
// service's word goes as linkOnly's page's word does. With gone, the model linked by hand whose file isn't
// there, only a record that says the link, or says gone.identity (an
// identify over the link that stopped short), and holds gone's own hash
// (when both have one) is the link's: another file may be at its place, with its
// record. One that can't be read is errUnread then.
func (l *Library) restoreRecord(roots []Root, abs string, before []byte, linkOnly bool, named string, gone *known) error {
	at, err := l.recordAt(roots, abs)
	if err != nil {
		return err
	}
	now, err := sidecar.ReadRecord(at)
	switch {
	case gone != nil && err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, sidecar.ErrNotOurs):
		return errUnread
	case err != nil || linkOnly && now.Source.LinkedBy == "" || named != "" && !says(now, named):
		return nil // gone, not ours, or not identify's: nothing of identify's to take back
	case gone != nil && (now.Source.LinkedBy == "" && !says(now, gone.identity) ||
		now.Integrity.SHA256 != "" && gone.sha256 != "" && !strings.EqualFold(now.Integrity.SHA256, gone.sha256)):
		return nil // not the link's, nor a stopped identify's over it
	}
	r := sidecar.Record{Filename: filepath.Base(abs)}
	if linkOnly || named != "" {
		r = unsaid(now, r.Filename)
	}
	if before != nil {
		if err := json.Unmarshal(before, &r); err != nil {
			return err
		}
		r.Filename = filepath.Base(abs) // renamed since, its record with it
	} else if now.Note == "" && now.NSFWMark == nil && r.Classification.Confidence == "" {
		return os.Remove(at)
	}
	// WriteRecord keeps the note and mark the record there holds.
	r.Note, r.NSFWMark = "", nil
	_, err = sidecar.WriteRecord(at, r)
	return err
}

// says reports whether record r names identity, as a scan reads it.
func says(r sidecar.Record, identity string) bool {
	s := r.Source
	return identity != "" && source.RecordIdentity(s.Provider, s.URL, s.VersionID, s.FileID) == identity
}

// unsaid is what record r holds that isn't a service's or a page's word:
// the file's own hash, and a kind the person chose. Its note and mark are
// the record's there when it is written.
func unsaid(r sidecar.Record, name string) sidecar.Record {
	u := sidecar.Record{Filename: name, Integrity: r.Integrity}
	if r.Classification.Confidence == "person" {
		u.Classification = sidecar.Classification{Category: r.Classification.Category, Confidence: "person"}
	}
	return u
}

// writtenSince reports whether the file at p was written at or after ms.
func writtenSince(p string, ms int64) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.ModTime().UnixMilli() >= ms
}

// leftBefore is the record to keep as the one from before for a read again
// that writes ours where identify (at ms) wrote none: b, the one at at now,
// unless a read again of v0.11 left it, naming identity, written since
// identify. Then it is what of it isn't the service's word, nil with
// nothing of the person's in it, as Restore takes the word out of it.
func leftBefore(b []byte, at, identity string, ms int64) ([]byte, error) {
	var r sidecar.Record
	if b == nil || json.Unmarshal(b, &r) != nil || !says(r, identity) || !writtenSince(at, ms) {
		return b, nil
	}
	return unsaidRecord(r)
}

// unsaidRecord is record r with the service's or a page's word taken out, as
// Restore takes it out (unsaid): nil with nothing of the person's in it.
func unsaidRecord(r sidecar.Record) ([]byte, error) {
	u := unsaid(r, r.Filename)
	if r.Note == "" && r.NSFWMark == nil && u.Classification.Confidence == "" {
		return nil, nil
	}
	return json.Marshal(u)
}

// recordAt is where a model's record is, or goes: the one it has, beside it
// or in the records folder, else where the settings keep records.
func (l *Library) recordAt(roots []Root, abs string) (string, error) {
	if mirrored := l.mirroredRecord(roots, abs); mirrored != "" {
		return mirrored, nil
	}
	at := filepath.Join(filepath.Dir(abs), sidecar.RecordName(filepath.Base(abs)))
	if _, err := os.Lstat(at); errors.Is(err, os.ErrNotExist) && l.records() != "" {
		return sidecar.MirrorPath(l.records(), sidecarRoots(roots), abs)
	}
	return at, nil
}

// Written is a file beside a model that Identify or Relink may write.
type Written struct {
	Name      string
	Role      string // record or civitai-info, as Files names them
	Elsewhere bool   // in the records folder
}

// Writes names the files Identify writes for a model when a service knows it,
// as things are now, for a plan to list: its record, when the settings write
// ours and the file of its name, if any, is ours; with info, a .civitai.info
// beside it when none is there. Relink writes the record alone.
func (l *Library) Writes(ctx context.Context, id int64, info bool) ([]Written, error) {
	m, err := l.knownModel(ctx, id)
	if err != nil {
		return nil, err
	}
	roots, err := l.Roots(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(roots, func(r Root) bool { return r.ID == m.root })
	if i < 0 {
		return nil, nil
	}
	abs := filepath.Join(roots[i].Path, filepath.FromSlash(m.rel))
	var out []Written
	if l.opts.WriteRecords == nil || l.opts.WriteRecords() {
		at, err := l.recordAt(roots, abs)
		if err != nil {
			return nil, err
		}
		if _, err := sidecar.ReadRecord(at); err == nil || errors.Is(err, fs.ErrNotExist) {
			out = append(out, Written{Name: filepath.Base(at), Role: "record", Elsewhere: filepath.Dir(at) != filepath.Dir(abs)})
		}
	}
	name := sidecar.Stem(m.name) + ".civitai.info"
	if _, err := os.Lstat(filepath.Join(filepath.Dir(abs), name)); info && errors.Is(err, fs.ErrNotExist) {
		out = append(out, Written{Name: name, Role: "civitai-info"})
	}
	return out, nil
}

// identifiedRecord is our record of a file a service knows by its bytes: what
// the service says of it, as a download's record says it, but never that it
// was downloaded here. Its link is kept without its query, on the revision
// its identity names.
func identifiedRecord(k source.Known, name string, size int64) sidecar.Record {
	a := k.Resolved.About
	link := k.File.Link
	if u, err := url.Parse(link); err == nil {
		u.RawQuery, u.Fragment = "", ""
		link = u.String()
	}
	link = source.RecordLink(link, k.File.Identity)
	r := sidecar.Record{
		Filename: name,
		Source: sidecar.Source{Provider: k.Resolved.Source, URL: link, Page: a.Page, RepoID: a.Repo, Commit: a.Commit,
			ModelID: a.ModelID, VersionID: a.VersionID, ModelName: a.ModelName, VersionName: a.VersionName,
			PublishedAt: a.Published, About: a.Text},
		Integrity:      sidecar.Integrity{SHA256: k.File.SHA256, Size: size},
		Classification: sidecar.Classification{ServiceCalledIt: k.File.ServiceKind},
		Usage: sidecar.Usage{BaseModel: a.Base, TriggerWords: a.Triggers, NSFW: a.Adult, SuggestedStrength: a.Strength,
			SuggestedSettings: a.Settings},
	}
	if k.Resolved.Source == source.Civitai {
		var id struct{ File int64 }
		json.Unmarshal([]byte(k.File.Identity), &id)
		r.Source.FileID = id.File
	}
	for _, p := range a.Pictures {
		r.Previews = append(r.Previews, sidecar.Preview{URL: p.URL, Type: p.Type, NSFW: p.Adult, Meta: p.Meta})
	}
	return r
}

// over puts a service's word (our record r of the file, of identity) over
// what the files beside a model say, as a download's is: the record may not
// be there to say it. A record of a page linked by hand names the page's
// file in linked, never as the model's identity.
func (b *besideFacts) over(r sidecar.Record, identity string) {
	s := r.Source
	b.identity, b.source, b.site = identity, s.Provider, siteOf(s.Page)
	b.linked, b.linkedFile = "", ""
	if s.LinkedBy != "" {
		b.identity, b.linked, b.linkedFile = "", identity, s.LinkedFile
	}
	b.title, b.version = cmpOr(s.ModelName, b.title), cmpOr(s.VersionName, b.version)
	if len(r.Usage.TriggerWords) > 0 {
		b.triggers = r.Usage.TriggerWords
	}
	adult := r.Usage.NSFW
	b.service = &adult
	if k := layout.Kind(r.Classification.ServiceCalledIt); layout.Known(k) {
		b.serviceKind = k
	}
	b.serviceBase = cmpOr(r.Usage.BaseModel, b.serviceBase)
	if b.meta == nil {
		b.meta = &detailMeta{}
	}
	m := b.meta
	m.Page, m.About, m.ModelID, m.VersionID, m.FileID = s.Page, s.About, s.ModelID, s.VersionID, s.FileID
	m.Repo, m.Commit, m.Published = s.RepoID, s.Commit, s.PublishedAt
	m.Strength, m.Settings, m.Pictures = r.Usage.SuggestedStrength, r.Usage.SuggestedSettings, r.Previews
	m.ServiceKind = string(b.serviceKind)
}

// hexSum is the SHA256 of b in hex, "" for none.
// maxInfo bounds a .civitai.info Identify wrote: a service's answer, which
// source.ReadJSON reads to at most 8 MiB.
const maxInfo = 8 << 20

// fileSum is the SHA256 of a plain file of at most most bytes, read as a
// stream; "" for anything else.
func fileSum(path string, most int64) string {
	f, err := fsx.OpenRead(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fsx.Regular(fi.Mode()) || fi.Size() > most {
		return ""
	}
	h := sha256.New()
	if n, err := io.Copy(h, io.LimitReader(f, most+1)); err != nil || n > most {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

// infoSum is the SHA256 identify keeps of the .civitai.info beside a model:
// raw's, the one it writes, else kept's, one an identify stopped short wrote.
func infoSum(raw []byte, kept string) string {
	if raw == nil {
		return kept
	}
	return hexSum(raw)
}

func hexSum(b []byte) string {
	if b == nil {
		return ""
	}
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}
