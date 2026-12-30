// Package tend keeps the library healthy (docs/spec.md, § 7): lists of what
// could use a look, each item with why and the fixes it takes; plans that
// say exactly what applying them does, every file each step touches and the
// checks it relies on; and the job that applies a plan, checking each step
// again just before it runs.
//
// Nothing here changes a file until a plan is applied, and then only
// through the library's methods: deletes go to the Recycle Bin, never for
// good. tend owns the tend_leftovers, tend_space and tend_kept tables; it
// asks the queue which partial files a download still uses.
package tend

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/queue"
	"github.com/doatech/modelgrimoire/internal/settings"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/store"
)

// The kinds of list, in the order the page shows them.
const (
	Leftovers = "leftovers"
)

// MaxWindow is the most items one read answers.
const MaxWindow = 1000

// Options are what Tend needs beside its database.
type Options struct {
	Library *library.Library
	Queue   *queue.Queue
	Jobs    *jobs.Runner     // applies plans; nil: none can be applied
	Sources *source.Registry // asked about updates and to identify files; nil: none are asked
	// Settings are the settings in force: whether new files are identified in
	// the background, and a .civitai.info written beside one; nil for neither.
	Settings func() settings.Settings
	// OutputsRead says whether an output folder is set and read: Space lists
	// unused files only then. nil: never.
	OutputsRead func() bool
	Log         *slog.Logger
}

// Tend is the lists, the plans made from them and their applying.
type Tend struct {
	db   *store.Store
	hub  *events.Hub
	log  *slog.Logger
	opts Options

	lists map[string]list // by kind, fixed in New
	kinds []string        // their order

	mu    sync.Mutex
	plans map[string]madePlan // by confirm: what Apply takes
	now   func() time.Time    // the clock a plan's age is read by; a test's own

	hash  hashing        // the duplicates' hash job
	space spaceList      // the Space list as last kept
	mayBe map[int64]bool // the missing models a present one may be, as Run last worked them out; nil before

	identifyJob  int64         // the background identify job, last started
	allMu        sync.Mutex    // one Identify all at a time
	identifyAll  int64         // the person's Identify all job, last started: allMu's
	againJob     int64         // the person's job reading again from Civitai, last started: allMu's
	updatesJob   int64         // the daily update check, last queued: Run's
	applying     int           // the person's plans being applied: no rule starts meanwhile
	linksDue     bool          // a scan ended: the links rule, once its duplicates are proven
	leftoversDue bool          // a scan ended: the leftovers rule
	poked        chan struct{} // Run sees to the rules
	every        time.Duration // between the background job's files: identifyEvery, less in tests
	autoV1From   int64         // a file this large is asked of Civitai by its AutoV1 first: largeFile, less in tests
}

// madePlan is a plan the person was shown, as Apply makes it again.
type madePlan struct {
	picks []Pick
	made  time.Time
}

// list is one kind of list.
type list interface {
	// kind names it.
	kind() string
	// ofModels says whether its items are models, kept off it by their ids.
	ofModels() bool
	// reasons are the reasons its items have, in the order it shows them.
	reasons() []string
	// count says how many items it holds and what they free.
	count(ctx context.Context, p *places) (Count, error)
	// window reads a window of its items, those of a reason or all.
	window(ctx context.Context, p *places, reason string, offset, limit int) ([]Item, int, error)
	// plan makes the step a fix of an item takes, or says why it can't be
	// one now; the step names the item even then, when it is on the list.
	// reason is the one the pick names, "" for none: a list that shows an
	// item under several plans it under that one alone.
	plan(ctx context.Context, p *places, id int64, fix, reason string) (Step, string, error)
	// keys are what keep items off the list for good, by id: they outlive
	// the ids. An id that isn't on the list now is left out.
	keys(ctx context.Context, p *places, ids []int64) (map[int64]string, error)
}

// New returns Tend over db.
func New(db *store.Store, hub *events.Hub, opts Options) *Tend {
	if opts.Log == nil {
		opts.Log = slog.New(slog.DiscardHandler)
	}
	t := &Tend{db: db, hub: hub, log: opts.Log.With("component", "tend"), opts: opts, plans: map[string]madePlan{}, now: time.Now,
		every: identifyEvery, autoV1From: largeFile, poked: make(chan struct{}, 1)}
	// The lists, in the page's order. A new one is added here, and outside
	// the package: a list of models (ofModels) to the tend_kept_model_gone
	// trigger, by a new migration, or its keeps pass to the next model given
	// the id, and to OF_MODELS in web/static/js/places/tidy/words.js; any
	// list to LISTS, REASONS and FIXES there.
	t.lists = map[string]list{}
	for _, l := range []list{space{t}, updates{t}, missing{t}, unidentified{t}, leftovers{t}} {
		t.lists[l.kind()] = l
		t.kinds = append(t.kinds, l.kind())
	}
	return t
}

// notKept is the condition that leaves out the models kept off the list of
// a kind, id being the model's id as the statement names it.
func notKept(kind, id string) string {
	return `NOT EXISTS (SELECT 1 FROM tend_kept k WHERE k.kind = '` + kind + `' AND k.key = CAST(` + id + ` AS TEXT))`
}

// offList is why a plan can't fix an item that left its list.
const offList = "it is no longer on the list"

// counted is a list's count from how many items each reason holds: the
// reasons that hold any, in the list's order, and their sum.
func counted(l list, by map[string]ReasonCount) Count {
	c := Count{Reasons: []ReasonCount{}}
	for _, r := range l.reasons() {
		if rc := by[r]; rc.Count > 0 {
			rc.Reason = r
			c.Reasons = append(c.Reasons, rc)
			c.Count += rc.Count
			c.Size += rc.Size
		}
	}
	return c
}

// Count is how many items a list holds and what they free, in all and by
// reason.
type Count struct {
	Kind    string        `json:"kind"`
	Count   int           `json:"count"`
	Size    int64         `json:"size"` // bytes the suggested fixes free
	Reasons []ReasonCount `json:"reasons"`
	// Checkable is, on Updates alone, how many models an update check can
	// ask about: its empty list says how many are up to date.
	Checkable int `json:"checkable,omitempty"`
}

// ReasonCount is a reason's part of a list.
type ReasonCount struct {
	Reason string `json:"reason"`
	Count  int    `json:"count"`
	Size   int64  `json:"size"`
}

// Item is one candidate on a list (docs/api.md, "Routes and shapes").
type Item struct {
	ID     int64           `json:"id"`
	Kind   string          `json:"kind"`
	Reason string          `json:"reason"`
	Name   string          `json:"name"`
	Folder *library.Folder `json:"folder"` // nil outside the library folders (the records folder)
	Place  string          `json:"place"`  // where it is, for showing only
	Why    string          `json:"why"`
	Note   string          `json:"note"`  // a short note: "hash matches", "last written 3 days ago"
	Fixes  []string        `json:"fixes"` // the first is the one suggested
	Frees  int64           `json:"frees"` // bytes the suggested fix frees
	Safe   bool            `json:"safe"`  // Select the safe ones picks it
	Time   *time.Time      `json:"time"`  // a leftover's last write
	// Pages are what a look-up found by an unidentified model's name, to
	// look at; never taken as a match.
	Pages []source.Page `json:"pages,omitempty"`
	// Model is the model an item of a list of models is, in the Library's
	// list shape, so the page shows its title and picture as the Library
	// does; nil on Leftovers.
	Model *library.Model `json:"model,omitempty"`
	// Newer is, on Updates, the newer version's name ("" for a newer file of
	// the same name, and for a gone one).
	Newer string `json:"newer,omitempty"`
}

// Window is a page of a list.
type Window struct {
	Total  int    `json:"total"`
	Offset int    `json:"offset"`
	Items  []Item `json:"items"`
}

var errNoKind = apperr.New(apperr.NotFound, "There is no such list.")

// Counts says how many items each list holds, in the page's order.
func (t *Tend) Counts(ctx context.Context) ([]Count, error) {
	p, err := t.places(ctx)
	if err != nil {
		return nil, err
	}
	out := []Count{}
	for _, k := range t.kinds {
		c, err := t.lists[k].count(ctx, p)
		if err != nil {
			return nil, err
		}
		c.Kind = k
		if c.Reasons == nil {
			c.Reasons = []ReasonCount{}
		}
		out = append(out, c)
	}
	return out, nil
}

// List answers a window of a list's items, those of one reason or all.
func (t *Tend) List(ctx context.Context, kind, reason string, offset, limit int) (Window, error) {
	l, ok := t.lists[kind]
	if !ok {
		return Window{}, errNoKind
	}
	if reason != "" && !slices.Contains(l.reasons(), reason) {
		return Window{}, apperr.Invalidf("reason", "The %s list's reasons are %s.", kind, strings.Join(l.reasons(), ", "))
	}
	if offset < 0 || limit < 0 || limit > MaxWindow {
		return Window{}, apperr.Invalidf("limit", "A window is up to %d items from an offset of 0 or more.", MaxWindow)
	}
	p, err := t.places(ctx)
	if err != nil {
		return Window{}, err
	}
	items, total, err := l.window(ctx, p, reason, offset, limit)
	if err != nil {
		return Window{}, err
	}
	if items == nil {
		items = []Item{}
	}
	if l.ofModels() && len(items) > 0 {
		ids := make([]int64, len(items))
		for i, it := range items {
			ids[i] = it.ID
		}
		models, err := t.opts.Library.ModelsByID(ctx, ids)
		if err != nil {
			return Window{}, err
		}
		for i := range items {
			if m, ok := models[items[i].ID]; ok {
				items[i].Model = &m
			}
		}
	}
	return Window{Total: total, Offset: offset, Items: items}, nil
}

// Keep takes items off a list for good, in one write and one event, and
// answers how many: an item no longer on it is passed over, and none being
// on it is 404.
func (t *Tend) Keep(ctx context.Context, kind string, ids []int64) (int, error) {
	l, ok := t.lists[kind]
	if !ok {
		return 0, errNoKind
	}
	if len(ids) == 0 || len(ids) > maxPicks {
		return 0, apperr.Invalidf("ids", "You can keep 1 to %d items at once.", maxPicks)
	}
	p, err := t.places(ctx)
	if err != nil {
		return 0, err
	}
	of, err := l.keys(ctx, p, ids)
	if err != nil {
		return 0, err
	}
	if len(of) == 0 {
		return 0, errNoItem
	}
	keys := slices.Collect(maps.Values(of))
	if err := t.keep(ctx, kind, keys...); err != nil {
		return 0, err
	}
	t.changed(kind)
	return len(keys), nil
}

func (t *Tend) keep(ctx context.Context, kind string, keys ...string) error {
	list, _ := json.Marshal(keys)
	if kind == Space {
		// Their counts go with them, and a read passes over their rows.
		t.space.mu.Lock()
		defer t.space.mu.Unlock()
		if err := t.spaceKnown(ctx); err != nil {
			return err
		}
	}
	var uncount func()
	err := t.db.Write(ctx, func(tx *sql.Tx) error {
		// WHERE true: an upsert's SELECT needs one, to be read as such.
		_, err := tx.ExecContext(ctx, `INSERT INTO tend_kept (kind, key, kept_ms) SELECT ?, value, ? FROM json_each(?) WHERE true
			ON CONFLICT DO NOTHING`, kind, time.Now().UnixMilli(), string(list))
		if err == nil && kind == Space {
			uncount, err = t.keepSpace(ctx, tx, string(list))
		}
		return err
	})
	if err == nil && uncount != nil {
		uncount()
	}
	return err
}

// readKeys reads the keys of ids, by id, with q, which takes args and then
// the ids as a JSON list: one read for them all.
func readKeys(ctx context.Context, db *store.Store, q string, ids []int64, args ...any) (map[int64]string, error) {
	list, _ := json.Marshal(ids)
	rows, err := db.Read().QueryContext(ctx, q, append(args, string(list))...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var key string
		if err := rows.Scan(&id, &key); err != nil {
			return nil, err
		}
		out[id] = key
	}
	return out, rows.Err()
}

// changed announces that a list changed.
func (t *Tend) changed(kind string) {
	t.hub.Publish("tend.changed", map[string]string{"kind": kind})
}

var errNoItem = apperr.New(apperr.NotFound, "That item is no longer on the list.")

// places is what naming where items are needs, read once per answer.
type places struct {
	roots []library.Root
	// unfinished are the files the unfinished downloads fetch, lower-cased.
	unfinished map[string]bool
	now        time.Time
	// deletes are what deleting each model a plan's Space deletes pick
	// removes, by id, read for them all at once (review finding 13).
	deletes map[int64]library.DeletePlan
	// hashed are the copies the steps of the plan made from these places
	// leave, as its run has read them: a copy several duplicates leave is
	// read once, and again after the run waited. A plan is run once, by the
	// job it was made for.
	hashed library.Hashed
	// listed are the folders the plan's leftovers are in, each read once
	// for them all; ran, the same for the plan's run, read by its first
	// step in each folder, and again by the first after the run waited
	// (Plan.waited).
	listed, ran library.Listed
}

func (t *Tend) places(ctx context.Context) (*places, error) {
	roots, err := t.opts.Library.Roots(ctx)
	if err != nil {
		return nil, err
	}
	unfinished, err := t.opts.Queue.Unfinished(ctx)
	if err != nil {
		return nil, err
	}
	return &places{roots: roots, unfinished: unfinished, now: time.Now(), hashed: library.Hashed{}, listed: library.Listed{}, ran: library.Listed{}}, nil
}

// path is where a file in a library folder is, "" when the folder is gone.
func (p *places) path(root, rel string) string {
	i := slices.IndexFunc(p.roots, func(r library.Root) bool { return r.ID == root })
	if i < 0 {
		return ""
	}
	return filepath.Join(p.roots[i].Path, filepath.FromSlash(rel))
}

// in names a folder in a library folder for people, as the page does
// (docs/design.md, "Formats"): its path spaced, "loras / SDXL", in the only
// library folder; after its library folder's label where there are several,
// "Forge › loras / SDXL"; or the label alone.
func (p *places) in(root, dir string) string {
	spaced := strings.ReplaceAll(dir, "/", " / ")
	i := slices.IndexFunc(p.roots, func(r library.Root) bool { return r.ID == root })
	if i < 0 {
		return spaced
	}
	switch {
	case dir == "":
		return p.roots[i].Label
	case len(p.roots) > 1:
		return p.roots[i].Label + " › " + spaced
	}
	return spaced
}

// count is n as people read it: "12,480".
func count(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// plural is "1 model", "12,480 models".
func plural(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return count(n) + " " + one + "s"
}
