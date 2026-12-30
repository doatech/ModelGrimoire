package library

// Reading a model again (docs/spec.md, § 5 "Civitai"): what Civitai
// says of a file shows on one site and not always on the other, so a change
// of site reads a model's details and pictures again from the new one. The
// file stays the one its identity names; only the service's word changes,
// in our record, Identify's own .civitai.info and its row. What it was before
// it was identified stays kept, for Restore.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/sidecar"
	"github.com/doatech/modelgrimoire/internal/source"
)

// ReadAgain fills in a model with what its service says now of its file, k,
// whose identity is the model's own, or the page's file it is linked to by
// hand: our record, where it is ours, with the person's note and marks as
// they are; with info, the .civitai.info beside it where Identify wrote it
// and no one changed it since, or none is there; its row; and of its sample
// pictures, those k names, the cached ones it no longer names dropped. A
// model linked by hand is linked again as LinkByHand links it. It answers why
// it couldn't, "" when it is done.
func (l *Library) ReadAgain(ctx context.Context, id int64, k source.Known, info bool) (string, error) {
	m, err := l.knownModel(ctx, id)
	if errors.Is(err, errNoModel) {
		return "it isn't in the library any more", nil
	}
	if err != nil {
		return "", err
	}
	old := l.samplesOf(ctx, id)
	why := ""
	switch {
	case m.linked != "" && m.linked != k.File.Identity:
		why = "it is linked to another page now"
	case m.linked != "":
		why, err = l.linkByHand(ctx, id, k, true)
	default:
		why, err = l.readAgain(ctx, m, k, info)
	}
	if err != nil || why != "" {
		return why, err
	}
	l.dropSamples(ctx, id, old)
	return "", nil
}

// readAgain is ReadAgain for a model identified, here or by its download.
func (l *Library) readAgain(ctx context.Context, m *known, k source.Known, info bool) (string, error) {
	switch {
	case m.state != "present":
		return "its file isn't there", nil
	case m.identity == "" || m.identity != k.File.Identity:
		return "it isn't that service's file any more", nil
	case m.shards > 1:
		return "it is a sharded set, which no single file on a service stands for", nil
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
	const stale = "its file changed since the last scan"
	if fi, err := os.Stat(abs); err != nil || fi.Size() != m.size || fi.ModTime().UnixMilli() != m.mtime {
		return stale, nil
	}

	// Our record, as Identify writes it, but what isn't the service's to
	// say stays: the file's hash, the kind and why, the precision. With
	// records off none is made, but one of ours that holds a service's word
	// is kept in step: a scan would read the old site's back from it.
	r := identifiedRecord(k, m.name, m.size)
	if h := m.hash(); h != "" {
		r.Integrity.SHA256 = h
	}
	writes := l.opts.WriteRecords == nil || l.opts.WriteRecords()
	at, err := l.recordAt(roots, abs)
	if err != nil {
		return "", err
	}
	switch was, err := sidecar.ReadRecord(at); {
	case errors.Is(err, fs.ErrNotExist):
		if !writes {
			at = ""
		}
	case err != nil, !writes && was.Source.Provider == "":
		at = "" // another tool's .json of that name, or one for the person's words alone
	default:
		if was.Integrity.SHA256 != "" {
			r.Integrity = was.Integrity
		}
		r.Classification.Category, r.Classification.Confidence, r.Classification.Reason =
			was.Classification.Category, was.Classification.Confidence, was.Classification.Reason
		r.Usage.Precision = was.Usage.Precision
	}

	// The .civitai.info: Identify's own, as it wrote it, is written over;
	// another's (a download's is the download's) stays; none is written
	// where the settings write one. Identify's own is the file of the SHA256
	// it kept, or of the one a read again stopped short was writing.
	var (
		raw         []byte
		replace     bool
		was, next   string
		ours        bool   // Identify filled it in here
		wroteRecord bool   // and wrote our record, or a read again since did
		kept        []byte // the record it kept from before
		keptAt      int64  // when it was identified
		keptWas     string // what it was, as kept
		identityNow = m.identity
	)
	err = l.db.Read().QueryRowContext(ctx, `SELECT info_sha256, info_pending, wrote_record, record, identified_ms, was FROM identified
		WHERE model_id = ? AND identity = ?`, m.id, identityNow).Scan(&was, &next, &wroteRecord, &kept, &keptAt, &keptWas)
	var keptAs struct{ Keeps bool } // of what was kept: was's
	switch {
	case err == nil:
		ours = true
		if err := json.Unmarshal([]byte(keptWas), &keptAs); err != nil {
			return "", err
		}
	case !errors.Is(err, sql.ErrNoRows):
		return "", err
	}
	// Our record written where Identify wrote none (records off then): the
	// one there now is what it was before, for Restore to put back. Not
	// with its records folder out of reach: none can be written there, and
	// "none there" can't be told from it.
	var before []byte
	keepRecord := ours && !wroteRecord && at != ""
	if keepRecord && !l.recordsReachable(roots, abs) {
		at, keepRecord = "", false
	}
	if keepRecord {
		switch before, err = sidecar.ReadBeside(at); {
		case errors.Is(err, fs.ErrNotExist):
			before = nil
		case err != nil:
			return "", err
		}
		// Identified before #320, one a read again of v0.11 left isn't the
		// record from before: what of it isn't the service's word is.
		if !keptAs.Keeps {
			if before, err = leftBefore(before, at, identityNow, keptAt); err != nil {
				return "", err
			}
		}
	}
	infoAt := filepath.Join(filepath.Dir(abs), sidecar.Stem(m.name)+".civitai.info")
	mine := func() bool {
		sum := fileSum(infoAt, maxInfo)
		return ours && sum != "" && (sum == was || sum == next)
	}
	if info && k.Resolved.Source == source.Civitai && len(k.Resolved.About.Raw) > 0 {
		_, err := os.Lstat(infoAt)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			raw = k.Resolved.About.Raw
		case err == nil && mine():
			raw, replace = k.Resolved.About.Raw, true
		}
	}

	// changed says why the model, as its row is now, isn't the one read
	// at the start, "" when it is; with ours, Identify's word must still be
	// kept for it (a Restore meanwhile takes it).
	changed := func(q interface {
		QueryRowContext(context.Context, string, ...any) *sql.Row
	}) (string, error) {
		e, err := scanKnown(q.QueryRowContext(ctx, knownByID, m.id))
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return "it isn't in the library any more", nil
		case err != nil:
			return "", err
		case e.identity != m.identity || e.state != "present" || e.shards != m.shards:
			return "it isn't that service's file any more", nil
		case e.size != m.size || e.mtime != m.mtime || e.rel != m.rel:
			return stale, nil
		}
		if !ours {
			return "", nil
		}
		var n int
		if err := q.QueryRowContext(ctx, `SELECT count(*) FROM identified WHERE model_id = ? AND identity = ?`, m.id, identityNow).Scan(&n); err != nil {
			return "", err
		}
		if n == 0 {
			return "its details from before it was identified were restored in the meantime", nil
		}
		return "", nil
	}
	// pend keeps the SHA256 of the file being written beside the one there,
	// so that whatever a stop leaves, Restore takes the file there; settle
	// then keeps the one written, if it was, and drops the other.
	pend := func(tx *sql.Tx, sum string) error {
		_, err := tx.ExecContext(ctx, `UPDATE identified SET info_pending = ? WHERE model_id = ? AND identity = ?`, sum, m.id, identityNow)
		return err
	}
	// unkeep and settle run on a stopped job too: what it left mustn't stay.
	undo := context.WithoutCancel(ctx)
	// unkeep takes back what the first transaction kept of the record, when
	// none was written: Restore has nothing of the read again's to take back.
	unkeep := func() error {
		if !keepRecord {
			return nil
		}
		return l.db.Write(undo, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(undo, `UPDATE identified SET record = ?, wrote_record = 0 WHERE model_id = ? AND identity = ?`,
				kept, m.id, identityNow)
			return err
		})
	}
	settle := func(wrote bool) error {
		return l.db.Write(undo, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(undo, `UPDATE identified SET info_sha256 = CASE WHEN ? THEN info_pending ELSE info_sha256 END, info_pending = ''
				WHERE model_id = ? AND identity = ? AND info_pending != ''`, wrote, m.id, identityNow)
			return err
		})
	}

	// First, as Identify does, in a transaction that checks the model.
	why := ""
	err = l.db.Write(ctx, func(tx *sql.Tx) error {
		var err error
		if why, err = changed(tx); err != nil || why != "" {
			return err
		}
		if why, err = movingNow(ctx, tx, m.id); err != nil || why != "" {
			return err
		}
		if keepRecord {
			if _, err := tx.ExecContext(ctx, `UPDATE identified SET record = ?, wrote_record = 1 WHERE model_id = ? AND identity = ?`,
				before, m.id, identityNow); err != nil {
				return err
			}
		}
		if raw != nil && ours {
			return pend(tx, hexSum(raw))
		}
		return nil
	})
	if err != nil || why != "" {
		return why, err
	}
	if l.kept != nil {
		l.kept()
	}
	// Then, just before its files are written, as it is now: a Restore
	// meanwhile isn't undone, and a model a move took meanwhile isn't
	// written where it is leaving. Under the model's lock, with its record's
	// write, as Identify.
	unlock, err := l.lockPersonal(undo, m.id)
	if err != nil {
		return "", err
	}
	why, err = changed(l.db.Read())
	if err == nil && why == "" {
		why, err = l.writableNow(ctx, m)
	}
	if err != nil || why != "" {
		unlock()
		if raw != nil && ours {
			err = errors.Join(err, settle(false))
		}
		return why, errors.Join(err, unkeep())
	}

	l.at(stepFilling)
	if at != "" {
		if _, err := sidecar.WriteRecord(at, r); err != nil {
			l.log.Info("couldn't write the record of a model read again", "model", m.id, "err", err)
			if err := unkeep(); err != nil {
				unlock()
				return "", err
			}
		}
	}
	if raw != nil {
		var err error
		wrote := true
		switch {
		case replace && !mine():
			// Changed since it was read: it is someone else's now.
			wrote = false
		case replace:
			err = fsx.WriteFileAtomic(infoAt, raw, 0o644)
		default:
			wrote, err = sidecar.WriteIfMissing(infoAt, raw)
		}
		if err != nil || !wrote {
			l.log.Info("didn't write the .civitai.info of a model read again", "model", m.id, "err", err)
		}
		if ours {
			if err := settle(err == nil && wrote); err != nil {
				unlock()
				return "", err
			}
		}
	}
	unlock()

	// Its row, read as Identify reads it, against the row as it is now.
	f := found{rel: m.rel, size: m.size, mtime: m.mtime, shards: 1, head: m.size}
	f.besides = l.besidesIn(roots, filepath.Dir(abs), m.name)
	x := l.inspect(abs, f)
	x.beside.over(r, k.File.Identity)
	l.at(stepFilled)
	err = l.db.Write(ctx, func(tx *sql.Tx) error {
		var err error
		if why, err = changed(tx); err != nil || why != "" {
			return err
		}
		e, err := scanKnown(tx.QueryRowContext(ctx, knownByID, m.id))
		if err != nil {
			return err
		}
		v := l.merge(e, f, x)
		v.personalSince(e, m, l.personal.editsOf(m.id) != m.edits)
		_, err = l.writeModel(ctx, tx, write{m: e, root: roots[i], f: f, facts: x, values: v}, time.Now().UnixMilli())
		return err
	})
	if err != nil || why != "" {
		return why, err
	}
	l.modelsWritten([]int64{m.id}, nil)
	return "", nil
}

// samplesOf is the links of a model's samples as its row keeps them: every
// one, not only those shown, as they name what the cache may drop.
func (l *Library) samplesOf(ctx context.Context, id int64) []string {
	var meta sql.NullString
	if err := l.db.Read().QueryRowContext(ctx, `SELECT meta FROM model_details WHERE model_id = ?`, id).Scan(&meta); err != nil || !meta.Valid {
		return nil
	}
	var m detailMeta
	json.Unmarshal([]byte(meta.String), &m)
	var out []string
	for _, p := range m.Pictures {
		out = append(out, p.URL)
	}
	return out
}

// dropSamples drops from the cache the samples of old a model's row no
// longer names, so what shows is what its service names now.
func (l *Library) dropSamples(ctx context.Context, id int64, old []string) {
	if l.opts.Samples == nil || len(old) == 0 {
		return
	}
	now := l.samplesOf(ctx, id)
	for _, u := range old {
		if slices.Contains(now, u) {
			continue
		}
		if err := l.opts.Samples.Forget(u); err != nil {
			l.log.Info("couldn't drop a sample picture from the cache", "model", id, "err", err)
		}
	}
}
