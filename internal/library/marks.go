package library

// What the person says of a model (docs/spec.md, § 6 "Working with models"):
// a note, an adult mark that overrides the service's flag, a keep or remove
// mark. The note and the adult mark go into our record too, so they travel
// with the file and rebuild the model once the database is gone; the keep or
// remove mark is the database's, and the export's.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"sync"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/sidecar"
)

// MaxNote is the longest note, in bytes.
const MaxNote = 16 << 10

// stepPersonal is between a change's commit and its record's write.
const stepPersonal = "personal"

var errBeingMoved = apperr.New(apperr.Conflict, "The model is being moved. Change it once the move finishes.")

// Nullable is a field that may be left out, set, or set to null.
type Nullable[T any] struct {
	Set   bool
	Value *T // nil for null
}

func (n *Nullable[T]) UnmarshalJSON(b []byte) error {
	n.Set = true
	if string(b) == "null" {
		n.Value = nil
		return nil
	}
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	n.Value = &v
	return nil
}

// ModelChange is what the person changes of a model; a field left out stays.
type ModelChange struct {
	Note  *string        `json:"note"`
	Adult Nullable[bool] `json:"adult"` // null: as the service says
	Mark  *string        `json:"mark"`  // keep, remove, or "" for none
}

// ChangeModel writes what the person changed of a model, and answers it as
// its page reads it. Its note and adult mark go into our record too
// (beside it, or in the records folder), one made for them when it has none,
// unless the settings keep records off or another tool's file has its name.
func (l *Library) ChangeModel(ctx context.Context, id int64, c ModelChange) (ModelDetail, error) {
	if c.Note != nil && len(*c.Note) > MaxNote {
		return ModelDetail{}, apperr.Invalidf("note", "A note can be at most 16 KB.")
	}
	if c.Mark != nil && !slices.Contains([]string{"", "keep", "remove"}, *c.Mark) {
		return ModelDetail{}, apperr.Invalidf("mark", "A model is marked to keep, to remove, or not at all.")
	}
	// Read inside the write, so what is kept of it (its note when only the
	// mark changes, the words searched) is what it is now. Not while it
	// moves (its journal row is there until its new place is written): its
	// record is on its way, and would be written where it was.
	var (
		m     *known
		note  string
		adult *bool
	)
	unlock, err := l.lockPersonal(ctx, id)
	if err != nil {
		return ModelDetail{}, err
	}
	if l.personal.isGone(id) {
		unlock()
		return ModelDetail{}, errNoModel
	}
	err = l.db.Write(ctx, func(tx *sql.Tx) error {
		var err error
		m, err = scanKnown(tx.QueryRowContext(ctx, knownByID, id))
		if errors.Is(err, sql.ErrNoRows) {
			return errNoModel
		}
		if err != nil {
			return err
		}
		var moving bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM moves WHERE model_id = ?)`, id).Scan(&moving); err != nil {
			return err
		}
		if moving {
			return errBeingMoved
		}
		note, adult = m.note, m.adult
		if c.Note != nil {
			note = *c.Note
		}
		if c.Adult.Set {
			adult = c.Adult.Value
		}
		if c.Note != nil || c.Adult.Set {
			l.personal.edited(id)
		}
		_, err = tx.ExecContext(ctx, `UPDATE models SET note = ?, adult = ?, search = ?, mark = coalesce(?, mark) WHERE id = ?`,
			note, nullBool(adult), searchText(m.name, m.title, m.triggers, note), c.Mark, id)
		return err
	})
	if err == nil && (c.Note != nil || c.Adult.Set) && m.state == "present" {
		l.at(stepPersonal)
		l.writePersonal(ctx, m, note, adult)
	}
	unlock()
	if err != nil {
		return ModelDetail{}, err
	}
	l.modelsWritten([]int64{id}, nil)
	return l.ModelDetail(ctx, id)
}

// Lead is the picture the person chose to show a model by, as PictureID
// names it; "" for none.
func (l *Library) Lead(ctx context.Context, id int64) (string, error) {
	var lead string
	err := l.db.Read().QueryRowContext(ctx, `SELECT lead FROM models WHERE id = ?`, id).Scan(&lead)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errNoModel
	}
	return lead, err
}

// SetLead keeps the picture the person chose to show a model by, as
// PictureID names it, or none for "": its pictures then start with it, and
// its row's and tile's picture is it.
func (l *Library) SetLead(ctx context.Context, id int64, lead string) error {
	err := l.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE models SET lead = ? WHERE id = ?`, lead, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errNoModel
		}
		return nil
	})
	if err != nil {
		return err
	}
	l.modelsWritten([]int64{id}, nil)
	return nil
}

// personalLocks is a lock for each model, held from before a change of its
// note or adult mark is committed until its record is written, and by a move
// from its plan to its journal row. One model's lock holds up no other's.
type personalLocks struct {
	mu   sync.Mutex
	held map[int64]chan struct{} // closed as it is let go; a channel, so a test's bubble sees a wait
	// gone are the models whose files a delete sent away, marked under their
	// locks, until their rows are removed: a change of one would write a
	// record of ours where its files were.
	gone map[int64]bool
	// edits counts the person's changes of each model's note or adult mark
	// in this run, made under its lock inside their write: an identify
	// tells by it that the person changed them since it read the model,
	// even back to what they were.
	edits map[int64]uint64
}

// edited counts a change of the models' notes or adult marks.
func (k *personalLocks) edited(ids ...int64) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, id := range ids {
		k.edits[id]++
	}
}

// allEdits is a copy of every model's count of changes.
func (k *personalLocks) allEdits() map[int64]uint64 {
	k.mu.Lock()
	defer k.mu.Unlock()
	return maps.Clone(k.edits)
}

// editsOf is how many times the person changed model id's note or adult
// mark in this run.
func (k *personalLocks) editsOf(id int64) uint64 {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.edits[id]
}

// isGone reports whether a delete sent model id's files away, its row not
// yet removed. Asked under the model's lock.
func (k *personalLocks) isGone(id int64) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.gone[id]
}

// setGone marks the model gone, or no longer, as its row is removed.
func (k *personalLocks) setGone(gone bool, ids ...int64) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, id := range ids {
		if gone {
			k.gone[id] = true
		} else {
			delete(k.gone, id)
		}
	}
}

// lockPersonal takes the locks of the models ids names, in the order of
// their ids so two that lock some of the same never wait for each other. The
// unlock it answers lets them go.
func (l *Library) lockPersonal(ctx context.Context, ids ...int64) (unlock func(), err error) {
	ids = slices.Clone(ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	k := &l.personal
	unlock = func() {
		k.mu.Lock()
		defer k.mu.Unlock()
		for _, id := range ids {
			if ch, ok := k.held[id]; ok {
				close(ch)
				delete(k.held, id)
			}
		}
	}
	for i, id := range ids {
		for {
			k.mu.Lock()
			ch, ok := k.held[id]
			if !ok {
				k.held[id] = make(chan struct{})
				k.mu.Unlock()
				break
			}
			k.mu.Unlock()
			select {
			case <-ch:
			case <-ctx.Done():
				ids = ids[:i]
				unlock()
				return nil, ctx.Err()
			}
		}
	}
	return sync.OnceFunc(unlock), nil
}

// writePersonal writes a note and an adult mark into a model's record: the
// one it has, else a new one where the settings keep records. A record that
// can't be written leaves them in the database alone, and is logged.
func (l *Library) writePersonal(ctx context.Context, m *known, note string, adult *bool) {
	if l.opts.WriteRecords != nil && !l.opts.WriteRecords() {
		return
	}
	roots, err := l.Roots(ctx)
	if err != nil {
		return
	}
	i := slices.IndexFunc(roots, func(r Root) bool { return r.ID == m.root })
	if i < 0 {
		return
	}
	at, err := l.recordAt(roots, filepath.Join(roots[i].Path, filepath.FromSlash(m.rel)))
	if err != nil {
		return
	}
	if _, err := sidecar.SetPersonal(at, m.name, note, adult); err != nil {
		l.log.Info("couldn't write a note or mark into a model's record", "model", m.id, "err", err)
	}
}

func nullBool(b *bool) any {
	if b == nil {
		return nil
	}
	return *b
}

// Mark sets the keep or remove mark ("" for none) of the models a selection
// names, in one statement and one event, and answers how many changed. A
// query that can't be read is refused with its *query.Error.
func (l *Library) Mark(ctx context.Context, sel Selection, mark string) (int, error) {
	if !slices.Contains([]string{"", "keep", "remove"}, mark) {
		return 0, apperr.Invalidf("mark", "A model is marked to keep, to remove, or not at all.")
	}
	where, args, err := sel.where()
	if err != nil {
		return 0, err
	}
	var changed []int64
	err = l.db.Write(ctx, func(tx *sql.Tx) error {
		changed = changed[:0]
		rows, err := tx.QueryContext(ctx, `UPDATE models SET mark = ? WHERE mark != ? AND (`+where+`) RETURNING id`,
			append([]any{mark, mark}, args...)...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return err
			}
			changed = append(changed, id)
		}
		return rows.Err()
	})
	if err != nil {
		return 0, err
	}
	if len(changed) > 0 {
		l.modelsWritten(changed, nil)
	}
	return len(changed), nil
}

// MarkAdult marks the models a selection names adult or not, in one
// transaction and one event, and answers how many changed. A model already
// so, moving (its record is on its way) or being deleted is left as it is. The marks go
// into the models' records too, as ChangeModel writes them.
func (l *Library) MarkAdult(ctx context.Context, sel Selection, adult bool) (int, error) {
	where, args, err := sel.where()
	if err != nil {
		return 0, err
	}
	// The models it would change are locked first, and only those are
	// changed: one that comes to match meanwhile is left as it is.
	const changing = `coalesce(adult, service_adult, 0) != ? AND NOT EXISTS (SELECT 1 FROM moves WHERE model_id = models.id)`
	var locked []int64
	rows, err := l.db.Read().QueryContext(ctx, `SELECT id FROM models WHERE `+changing+` AND (`+where+`)`, append([]any{adult}, args...)...)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		locked = append(locked, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	unlock, err := l.lockPersonal(ctx, locked...)
	if err != nil {
		return 0, err
	}
	defer unlock()
	locked = slices.DeleteFunc(locked, l.personal.isGone)
	lockedList, _ := json.Marshal(locked)
	var changed []*known
	err = l.db.Write(ctx, func(tx *sql.Tx) error {
		changed = changed[:0]
		rows, err := tx.QueryContext(ctx, `SELECT `+knownColumns+` FROM models
			WHERE `+changing+` AND id IN (SELECT value FROM json_each(?))
			AND (`+where+`)`, append([]any{adult, string(lockedList)}, args...)...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			m, err := scanKnown(rows)
			if err != nil {
				return err
			}
			m.adult = &adult
			changed = append(changed, m)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		ids := make([]int64, 0, len(changed))
		for _, m := range changed {
			ids = append(ids, m.id)
		}
		l.personal.edited(ids...)
		list, _ := json.Marshal(ids)
		_, err = tx.ExecContext(ctx, `UPDATE models SET adult = ? WHERE id IN (SELECT value FROM json_each(?))`, adult, string(list))
		return err
	})
	if err != nil {
		return 0, err
	}
	ids := make([]int64, 0, len(changed))
	for _, m := range changed {
		ids = append(ids, m.id)
		if m.state == "present" {
			l.at(stepPersonal)
			l.writePersonal(ctx, m, m.note, m.adult)
		}
	}
	for i := 0; i < len(ids); i += batchRows {
		l.modelsWritten(ids[i:min(i+batchRows, len(ids))], nil)
	}
	return len(ids), nil
}

// Personal is what the person says of a model, as a restore sets it: its
// note, keep or remove mark and adult mark (nil: as the service says).
type Personal struct {
	Note  string
	Mark  string
	Adult *bool
}

// PersonalChange sets a model's note and marks from what they were when the
// change was shown to the person.
type PersonalChange struct {
	ID      int64
	Was, To Personal
}

// SetPersonal writes the changes in one transaction and one event, each only
// while its model's note and marks are still as Was says: a model changed
// since, moving or gone is skipped, and answered. Notes and adult marks go
// into the models' records too, as ChangeModel writes them.
func (l *Library) SetPersonal(ctx context.Context, changes []PersonalChange) (skipped []int64, err error) {
	for _, c := range changes {
		if len(c.To.Note) > MaxNote {
			return nil, apperr.Invalidf("note", "A note can be at most 16 KB.")
		}
		if !slices.Contains([]string{"", "keep", "remove"}, c.To.Mark) {
			return nil, apperr.Invalidf("mark", "A model is marked to keep, to remove, or not at all.")
		}
	}
	lock := make([]int64, 0, len(changes))
	for _, c := range changes {
		lock = append(lock, c.ID)
	}
	unlock, err := l.lockPersonal(ctx, lock...)
	if err != nil {
		return nil, err
	}
	defer unlock()
	var changed []*known
	err = l.db.Write(ctx, func(tx *sql.Tx) error {
		changed, skipped = changed[:0], skipped[:0]
		for _, c := range changes {
			m, err := scanKnown(tx.QueryRowContext(ctx, knownNotMoving, c.ID, c.ID))
			if errors.Is(err, sql.ErrNoRows) || err == nil && l.personal.isGone(c.ID) {
				skipped = append(skipped, c.ID)
				continue
			}
			if err != nil {
				return err
			}
			var mark string
			if err := tx.QueryRowContext(ctx, `SELECT mark FROM models WHERE id = ?`, c.ID).Scan(&mark); err != nil {
				return err
			}
			if m.note != c.Was.Note || mark != c.Was.Mark || !sameBool(m.adult, c.Was.Adult) {
				skipped = append(skipped, c.ID)
				continue
			}
			if _, err := tx.ExecContext(ctx, `UPDATE models SET note = ?, mark = ?, adult = ?, search = ? WHERE id = ?`,
				c.To.Note, c.To.Mark, nullBool(c.To.Adult), searchText(m.name, m.title, m.triggers, c.To.Note), c.ID); err != nil {
				return err
			}
			if m.note != c.To.Note || !sameBool(m.adult, c.To.Adult) {
				l.personal.edited(c.ID)
				m.note, m.adult = c.To.Note, c.To.Adult
			} else {
				m.state = "" // nothing for its record
			}
			changed = append(changed, m)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(changed))
	for _, m := range changed {
		ids = append(ids, m.id)
		if m.state == "present" {
			l.at(stepPersonal)
			l.writePersonal(ctx, m, m.note, m.adult)
		}
	}
	for i := 0; i < len(ids); i += batchRows {
		l.modelsWritten(ids[i:min(i+batchRows, len(ids))], nil)
	}
	return skipped, nil
}

func sameBool(a, b *bool) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
