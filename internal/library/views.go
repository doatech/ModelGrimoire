package library

import (
	"context"
	"database/sql"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/doatech/modelgrimoire/internal/apperr"
)

// View is a query of the library saved under a name, listed in the Library's
// sidebar (docs/design.md, "Library").
type View struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Query string `json:"query"`
	Count *int   `json:"count"` // the models its query matches now; null for a query that can't be read
}

// ViewChange changes a view; nil fields stay as they are.
type ViewChange struct {
	Name  *string `json:"name"`
	Query *string `json:"query"`
}

// ViewList is the views as the API answers: by name.
type ViewList struct {
	Items []View `json:"items"`
}

// NewView is a view to add.
type NewView struct {
	Name  string `json:"name"`
	Query string `json:"query"`
}

const (
	maxViewName = 60
	maxQuery    = 2000 // characters; a query is typed, never pasted in bulk
)

var errNoView = apperr.New(apperr.NotFound, "There is no such view.")

// Views returns the saved views by name, each with the count of models its query matched when last counted.
func (l *Library) Views(ctx context.Context) ([]View, error) {
	views, err := listViews(ctx, l.db.Read())
	if err != nil {
		return nil, err
	}
	for i := range views {
		if views[i].Count, err = l.countOf(ctx, views[i].Query); err != nil {
			return nil, err
		}
	}
	return views, nil
}

// viewCounts are the views' counts, kept by query and counted again after
// the library changes, not on each read: ten views over
// 20,000 models counted one after another took 80 ms, and the page asked
// every second while a scan ran.
type viewCounts struct {
	mu      sync.Mutex
	by      map[string]*int // by query; nil for one that can't be read
	stale   bool            // the library changed since they were counted
	running bool            // CountViews counts them; without it a read does
	poke    chan struct{}   // the library changed
	every   time.Duration   // countsEvery; tests shorten it
	soon    time.Duration   // countsSoon; tests shorten it
}

// How soon the views are counted again after a change: a moment after the
// first, so a burst is one, and no sooner than countsEvery after the last
// time, so a scan's many writes cost a few. A query of a time ago
// (added:<12h) moves with the clock, so they are counted every countsClock
// too.
const (
	countsSoon  = 250 * time.Millisecond
	countsEvery = 2 * time.Second
	countsClock = 5 * time.Minute
)

// countsChanged says the library changed what a view may count.
func (l *Library) countsChanged() {
	c := &l.counts
	c.mu.Lock()
	c.stale = true
	c.mu.Unlock()
	select {
	case c.poke <- struct{}{}:
	default:
	}
}

// countOf is a query's count as last counted. One not counted yet is
// counted now (a new view, or the first read after start), and so is a
// stale one while nothing counts them in the background.
func (l *Library) countOf(ctx context.Context, q string) (*int, error) {
	c := &l.counts
	c.mu.Lock()
	n, ok := c.by[q]
	ok = ok && (c.running || !c.stale)
	c.mu.Unlock()
	if ok {
		return n, nil
	}
	n, err := l.count(ctx, q, time.Now())
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.running || !c.stale {
		c.by[q] = n
	}
	c.mu.Unlock()
	return n, nil
}

// CountViews keeps the views' counts as the library changes, until ctx
// ends: once at start, then a moment after each change. A count that
// changed is announced in views.counted, with every view's.
func (l *Library) CountViews(ctx context.Context) {
	c := &l.counts
	c.mu.Lock()
	c.running = true
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.running = false
		c.mu.Unlock()
	}()
	clock := time.NewTicker(countsClock)
	defer clock.Stop()
	due := time.After(0)
	var last time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-clock.C:
		case <-c.poke:
		case <-due:
			due, last = nil, time.Now()
			if err := l.recount(ctx); err != nil && ctx.Err() == nil {
				l.log.Warn("couldn't count the views", "err", err)
			}
			continue
		}
		if due == nil {
			due = time.After(max(c.soon, time.Until(last.Add(c.every))))
		}
	}
}

// ViewCount is a view's count, as views.counted announces it.
type ViewCount struct {
	ID    int64  `json:"id"`
	Query string `json:"query"`
	Count *int   `json:"count"`
}

// recount counts every view's query again and keeps the counts, announcing
// them when one changed.
func (l *Library) recount(ctx context.Context) error {
	c := &l.counts
	c.mu.Lock()
	c.stale = false // a change from here on is counted next time
	c.mu.Unlock()
	views, err := listViews(ctx, l.db.Read())
	if err != nil {
		return err
	}
	now := time.Now()
	by := map[string]*int{}
	for _, v := range views {
		if _, ok := by[v.Query]; ok {
			continue
		}
		if by[v.Query], err = l.count(ctx, v.Query, now); err != nil {
			return err
		}
	}
	c.mu.Lock()
	changed := false
	for q, n := range by {
		was, ok := c.by[q]
		changed = changed || !ok || !sameCount(was, n)
	}
	c.by = by
	c.mu.Unlock()
	if changed {
		out := make([]ViewCount, len(views))
		for i, v := range views {
			out[i] = ViewCount{v.ID, v.Query, by[v.Query]}
		}
		l.hub.Publish("views.counted", map[string]any{"items": out})
	}
	return nil
}

func sameCount(a, b *int) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

// count is how many models a query matches; nil for one that can't be read.
func (l *Library) count(ctx context.Context, q string, now time.Time) (*int, error) {
	c, err := compile(q, now)
	if err != nil {
		return nil, nil
	}
	var n int
	if err := l.db.Read().QueryRowContext(ctx, `SELECT count(*) FROM models WHERE `+c.Where, c.Args...).Scan(&n); err != nil {
		return nil, err
	}
	return &n, nil
}

// checkViewName tidies and checks a view's name: 1 to 60 characters, none of
// them control characters (the database measures a name up to a NUL in it).
func checkViewName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > maxViewName {
		return "", apperr.Invalidf("name", "A view name must be 1 to %d characters long.", maxViewName)
	}
	if strings.ContainsFunc(name, unicode.IsControl) {
		return "", apperr.Invalidf("name", "A view name can't contain a tab, a line break or another control character.")
	}
	return name, nil
}

// ChangeView renames a view and changes its query, both at once. A query
// that can't be read is refused with its *query.Error, never saved half read.
func (l *Library) ChangeView(ctx context.Context, id int64, c ViewChange) (View, error) {
	if c.Name != nil {
		name, err := checkViewName(*c.Name)
		if err != nil {
			return View{}, err
		}
		c.Name = &name
	}
	if c.Query != nil {
		if utf8.RuneCountInString(*c.Query) > maxQuery {
			return View{}, apperr.Invalidf("query", "A query can be at most %d characters long.", maxQuery)
		}
		if err := CheckQuery(*c.Query); err != nil {
			return View{}, err
		}
	}
	err := l.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE views SET name = coalesce(?, name), query = coalesce(?, query) WHERE id = ? AND saved = 1`,
			c.Name, c.Query, id)
		if err != nil {
			return err
		}
		return oneRow(res)
	})
	if err != nil {
		return View{}, err
	}
	return l.viewByID(ctx, id)
}

// RemoveView removes a view.
func (l *Library) RemoveView(ctx context.Context, id int64) error {
	return l.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM views WHERE id = ? AND saved = 1`, id)
		if err != nil {
			return err
		}
		return oneRow(res)
	})
}

func (l *Library) viewByID(ctx context.Context, id int64) (View, error) {
	views, err := l.Views(ctx)
	if err != nil {
		return View{}, err
	}
	for _, v := range views {
		if v.ID == id {
			return v, nil
		}
	}
	return View{}, errNoView
}

// AddView saves a view.
func (l *Library) AddView(ctx context.Context, v NewView) (View, error) {
	name, err := checkViewName(v.Name)
	if err != nil {
		return View{}, err
	}
	if utf8.RuneCountInString(v.Query) > maxQuery {
		return View{}, apperr.Invalidf("query", "A query can be at most %d characters long.", maxQuery)
	}
	if err := CheckQuery(v.Query); err != nil {
		return View{}, err
	}
	out := View{Name: name, Query: v.Query}
	err = l.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO views (name, query, saved, created_ms) VALUES (?, ?, 1, ?)`,
			out.Name, out.Query, time.Now().UnixMilli())
		if err != nil {
			return err
		}
		out.ID, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return View{}, err
	}
	out.Count, err = l.countOf(ctx, out.Query)
	return out, err
}

// oneRow is nil when res changed a view, else errNoView.
func oneRow(res sql.Result) error {
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return errNoView
	}
	return err
}

// dropTabs takes away what the old UI's view tabs left: the unsaved views,
// which lived only as long as their tab, and the saved ones' places among the
// tabs. The views table keeps its columns, so the data folder's schema is
// what an older build reads.
func (l *Library) dropTabs(ctx context.Context) error {
	return l.db.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM views WHERE saved = 0`); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE views SET tab_position = NULL WHERE tab_position IS NOT NULL`)
		return err
	})
}

// listViews lists the saved views by name; an unsaved one an older build
// kept as a tab isn't one.
func listViews(ctx context.Context, q querier) ([]View, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, name, query FROM views WHERE saved = 1 ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []View{}
	for rows.Next() {
		var v View
		if err := rows.Scan(&v.ID, &v.Name, &v.Query); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
