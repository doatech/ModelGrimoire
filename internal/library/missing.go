package library

// Missing models (docs/spec.md, § 7 "Missing"): the files in the library
// folders that may be a missing model's, a relink that makes one of them the
// model, and forgetting one. A scan already takes back a missing model whose
// file turns up with its file id, or its name and fingerprint; these are the
// rest, which the person decides.

import (
	"context"
	"database/sql"
	"encoding/json"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Candidate is a present model whose file may be a missing model's: the same
// bytes by fingerprint or SHA256, else the same name and size, come into the
// library after the scan that last saw the missing one. One there before is
// another model's, a copy of it, and is never offered.
type Candidate struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Folder Folder `json:"folder"`
	Size   int64  `json:"size"`
	By     string `json:"by"` // fingerprint, hash or name
}

// candidateBy ranks how a candidate was found, surest first.
var candidateBy = []string{"hash", "fingerprint", "name"}

// What makes a present model n one that may be the missing model m's: the
// same bytes by fingerprint or SHA256, else the same name and size, each
// through its index (the + keeps SQLite off the size and state indexes,
// whose values many models share); come into the library after m was last
// seen; and its source, if both name one, the same. By SHA256, n's must be
// for its file as it is; m's is the last its file had, which is gone.
const (
	byFingerprint = `n.fingerprint = m.fingerprint AND +n.size = m.size`
	byHash        = `n.sha256 = m.sha256 AND ` + nHashHeldSQL
	byName        = `n.name = m.name COLLATE NOCASE AND +n.size = m.size`
	mayBeIts      = `+n.state = 'present' AND n.added_ms > m.seen_ms AND
		(coalesce(m.identity, '') = '' OR coalesce(n.identity, '') = '' OR n.identity = m.identity)`
)

// candidatesSQL finds, for missing models (a JSON array of ids, each looked
// up by its id), the present models that may be theirs.
const candidatesSQL = `
	SELECT m.id, n.id, n.name, n.root_id, n.rel_path, n.size, 'fingerprint', n.added_ms
	FROM models m JOIN models n ON ` + byFingerprint + `
	WHERE m.id IN (SELECT value FROM json_each(?1)) AND +m.state = 'missing' AND ` + mayBeIts + `
	UNION ALL
	SELECT m.id, n.id, n.name, n.root_id, n.rel_path, n.size, 'hash', n.added_ms
	FROM models m JOIN models n ON ` + byHash + `
	WHERE m.id IN (SELECT value FROM json_each(?1)) AND +m.state = 'missing' AND ` + mayBeIts + `
	UNION ALL
	SELECT m.id, n.id, n.name, n.root_id, n.rel_path, n.size, 'name', n.added_ms
	FROM models m JOIN models n ON ` + byName + `
	WHERE m.id IN (SELECT value FROM json_each(?1)) AND +m.state = 'missing' AND ` + mayBeIts

// MayBeFoundSQL is true for a missing model, models m, that a present one may
// be, as Candidates finds them: a list's reason, without working out which.
const MayBeFoundSQL = `(EXISTS (SELECT 1 FROM models n WHERE ` + byFingerprint + ` AND ` + mayBeIts + `)
	OR EXISTS (SELECT 1 FROM models n WHERE ` + byHash + ` AND ` + mayBeIts + `)
	OR EXISTS (SELECT 1 FROM models n WHERE ` + byName + ` AND ` + mayBeIts + `))`

// Candidates finds, for each of the missing models ids, the surest file that
// may be its, and the newest of those as sure; one whose source names
// another model is left out.
func (l *Library) Candidates(ctx context.Context, ids []int64) (map[int64]Candidate, error) {
	return candidates(ctx, l.db.Read(), ids)
}

func candidates(ctx context.Context, q querier, ids []int64) (map[int64]Candidate, error) {
	out := map[int64]Candidate{}
	if len(ids) == 0 {
		return out, nil
	}
	b, _ := json.Marshal(ids)
	rows, err := q.QueryContext(ctx, candidatesSQL, string(b))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	added := map[int64]int64{}
	for rows.Next() {
		var (
			id, at   int64
			c        Candidate
			rel, how string
		)
		if err := rows.Scan(&id, &c.ID, &c.Name, &c.Folder.Root, &rel, &c.Size, &how, &at); err != nil {
			return nil, err
		}
		c.By = how
		c.Folder.Path = strings.TrimSuffix(path.Dir("/" + rel)[1:], "/")
		old, ok := out[id]
		rank, oldRank := slices.Index(candidateBy, how), slices.Index(candidateBy, old.By)
		if !ok || rank < oldRank || rank == oldRank && (at > added[id] || at == added[id] && c.ID > old.ID) {
			out[id], added[id] = c, at
		}
	}
	return out, rows.Err()
}

// Relink makes the file of model file the missing model id's: one row stays,
// the missing model's, with its id, where the file is, read as a scan would
// read it, and with what the person kept of either model merged into it (its
// note, marks, use and collections). Our record beside it names the file.
// A delete that has sent either model's files away leaves both as they are.
// It answers why it couldn't, "" when it is done.
func (l *Library) Relink(ctx context.Context, id, file int64) (string, error) {
	roots, err := l.Roots(ctx)
	if err != nil {
		return "", err
	}
	// Both models' locks, from before the merge to the record's naming: a
	// delete that has sent either's files away leaves both rows as they are.
	unlock, err := l.lockPersonal(ctx, id, file)
	if err != nil {
		return "", err
	}
	defer unlock()
	switch {
	case l.personal.isGone(id):
		return "it isn't in the library any more", nil
	case l.personal.isGone(file):
		return "the file found isn't one that may be it any more", nil
	}
	var n *known
	why := ""
	err = l.db.Write(ctx, func(tx *sql.Tx) error {
		why, n = "", nil
		// The rows as they are now, inside the write: a change since the
		// plan is merged or refuses it, never lost.
		var missing bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM models WHERE id = ? AND state = 'missing')`, id).Scan(&missing); err != nil {
			return err
		}
		if !missing {
			why = "it isn't missing any more"
			return nil
		}
		ok, err := isCandidate(ctx, tx, id, file)
		if err != nil || !ok {
			why = "the file found isn't one that may be it any more"
			return err
		}
		if n, err = scanKnown(tx.QueryRowContext(ctx, knownByID, file)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE models SET
			note = CASE WHEN n.note = '' OR n.note = models.note THEN models.note WHEN models.note = '' THEN n.note
				ELSE models.note || char(10) || char(10) || n.note END,
			mark = CASE WHEN models.mark = '' THEN n.mark ELSE models.mark END,
			adult = coalesce(models.adult, n.adult),
			used_count = models.used_count + n.used_count,
			last_used_ms = CASE WHEN models.last_used_ms IS NULL THEN n.last_used_ms WHEN n.last_used_ms IS NULL THEN models.last_used_ms
				ELSE max(models.last_used_ms, n.last_used_ms) END,
			identity = coalesce(models.identity, n.identity),
			linked = CASE WHEN coalesce(models.identity, n.identity) IS NULL THEN coalesce(models.linked, n.linked) END,
			linked_file = CASE WHEN coalesce(models.identity, n.identity) IS NOT NULL THEN ''
				WHEN models.linked IS NOT NULL THEN models.linked_file ELSE n.linked_file END
			FROM (SELECT * FROM models WHERE id = ?) n WHERE models.id = ?`, file, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO collection_models (collection_id, model_id, added_ms)
			SELECT collection_id, ?, added_ms FROM collection_models WHERE model_id = ?`, id, file); err != nil {
			return err
		}
		// The names either had go with the model kept, and so does the one it
		// is leaving.
		if _, err := tx.ExecContext(ctx, `UPDATE OR IGNORE former_names SET model_id = ? WHERE model_id = ?`, id, file); err != nil {
			return err
		}
		if err := keepFormerName(ctx, tx, id, n.root, n.rel, time.Now().UnixMilli()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM models WHERE id = ?`, file); err != nil {
			return err
		}
		// The file's own hash with it, or none: the missing model's was worked
		// out for the file it had, which one of the same size and time,
		// found by its name, need not be.
		var sum, sumFor any
		if h := n.hash(); h != "" {
			sum, sumFor = h, n.sha256MTime
		}
		_, err = tx.ExecContext(ctx, `UPDATE models SET root_id = ?, rel_path = ?, name = ?, state = 'present', size = ?, mtime_ms = ?,
			file_key = nullif(?, ''), fingerprint = nullif(?, ''), sha256 = ?, sha256_mtime_ms = ? WHERE id = ?`,
			n.root, n.rel, n.name, n.size, n.mtime, n.fileKey, n.fp, sum, sumFor, id)
		return err
	})
	if err != nil || why != "" {
		return why, err
	}
	// The note and adult mark merged go into its record, where they live;
	// then the file is read where it is, as a scan would: its header, the
	// files beside it, a hash for its size and time; then the record names
	// the file. All under its lock: a note saved between the first two would
	// be read from the record as it was, and written over in the row; one
	// saved as the record is named would be written over by the record read
	// before it.
	m, err := l.knownModel(ctx, id)
	if err != nil {
		return "", err
	}
	l.at(stepPersonal)
	l.writePersonal(ctx, m, m.note, m.adult)
	wr := l.newWriter()
	wr.add(l.movedWrite(roots, m, plan{Root: n.root, Rel: n.rel}))
	wr.flush()
	if wr.err != nil {
		return "", wr.err
	}
	if i := slices.IndexFunc(roots, func(r Root) bool { return r.ID == n.root }); i >= 0 {
		abs := filepath.Join(roots[i].Path, filepath.FromSlash(n.rel))
		record := abs + ".json"
		if mirrored := l.mirroredRecord(roots, abs); mirrored != "" {
			record = mirrored
		}
		nameRecord(plan{Record: record, Rel: n.rel}, l.log)
	}
	l.modelsWritten(nil, []int64{file})
	l.hub.Publish("library.changed", map[string]any{"roots": []string{n.root}})
	return "", nil
}

// isCandidate says whether file is any of the files that may be the missing
// model id's now, not only the surest.
func isCandidate(ctx context.Context, q querier, id, file int64) (bool, error) {
	b, _ := json.Marshal([]int64{id})
	rows, err := q.QueryContext(ctx, candidatesSQL, string(b))
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			m, n, size, at       int64
			name, root, rel, how string
		)
		if err := rows.Scan(&m, &n, &name, &root, &rel, &size, &how, &at); err != nil {
			return false, err
		}
		if n == file {
			return true, nil
		}
	}
	return false, rows.Err()
}

// Forget removes a missing model's row, with its note, marks and place in
// collections; its record, if any, stays on disk. It answers why it
// couldn't, "" when it is gone.
func (l *Library) Forget(ctx context.Context, id int64) (string, error) {
	var gone bool
	err := l.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM models WHERE id = ? AND state = 'missing'`, id)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		gone = n > 0
		return nil
	})
	if err != nil {
		return "", err
	}
	if !gone {
		return "it isn't missing any more", nil
	}
	l.modelsWritten(nil, []int64{id})
	return "", nil
}
