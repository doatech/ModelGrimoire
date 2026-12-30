package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// Ref names what an Activity entry is about: {"download": 12}, {"model": 41}.
type Ref map[string]int64

// Entry is one line of the Activity list: something worth knowing, such as a
// download that finished, an update found or a rule applied.
type Entry struct {
	ID   int64     `json:"id"`
	Time time.Time `json:"time"`
	Kind string    `json:"kind"` // for code: "download.done", "update.found"
	Text string    `json:"text"` // a sentence for people
	Ref  Ref       `json:"ref"`
}

// AddActivity adds an entry to the Activity list and announces it. The list
// keeps the last 30 days, at most 1,000 entries.
func (r *Runner) AddActivity(ctx context.Context, kind, text string, ref Ref) (Entry, error) {
	if kind == "" || text == "" {
		return Entry{}, fmt.Errorf("jobs: an activity entry needs a kind and a text")
	}
	e := Entry{Time: now(), Kind: kind, Text: text}
	var refJSON any
	if len(ref) > 0 {
		e.Ref = ref
		b, _ := json.Marshal(ref) // sorted keys: canonical
		refJSON = string(b)
	}
	err := r.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO activity (time_ms, kind, text, ref) VALUES (?, ?, ?, ?)`,
			e.Time.UnixMilli(), e.Kind, e.Text, refJSON)
		if err != nil {
			return err
		}
		if e.ID, err = res.LastInsertId(); err != nil {
			return err
		}
		return pruneActivity(ctx, tx, e.Time.UnixMilli())
	})
	if err != nil {
		return Entry{}, fmt.Errorf("adding to the activity list: %w", err)
	}
	r.hub.Publish("activity.added", e)
	return e, nil
}

// Activity returns up to limit entries older than the entry before (all of
// them when before is 0), newest first.
func (r *Runner) Activity(ctx context.Context, before int64, limit int) ([]Entry, error) {
	rows, err := r.db.Read().QueryContext(ctx, `SELECT id, time_ms, kind, text, ref FROM activity
		WHERE ? = 0 OR id < ? ORDER BY id DESC LIMIT ?`, before, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Entry{}
	for rows.Next() {
		var (
			e   Entry
			ms  int64
			ref sql.NullString
		)
		if err := rows.Scan(&e.ID, &ms, &e.Kind, &e.Text, &ref); err != nil {
			return nil, err
		}
		e.Time = msTime(ms)
		if ref.Valid {
			if err := json.Unmarshal([]byte(ref.String), &e.Ref); err != nil {
				return nil, fmt.Errorf("activity %d ref: %w", e.ID, err)
			}
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// pruneActivity keeps the entries of the last 30 days, at most 1,000.
func pruneActivity(ctx context.Context, tx *sql.Tx, nowMS int64) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM activity WHERE time_ms < ?
		OR id <= (SELECT id FROM activity ORDER BY id DESC LIMIT 1 OFFSET ?)`, nowMS-keepFor.Milliseconds(), keepMax)
	return err
}
