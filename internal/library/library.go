// Package library is the person's library: its folders (roots), the models a
// scan finds in them, collections and views (docs/architecture.md, "Library
// and jobs").
//
// library owns the roots, hidden_folders, destinations, models, model_details,
// collections, collection_models, views and moves tables; other packages go
// through its methods. A change is written before it is announced.
//
// A root's path comes only from a folder the person chose (a native dialog, or
// an install they ticked on first run). The API names roots by id and never
// hands this package a path.
package library

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/previews"
	"github.com/doatech/modelgrimoire/internal/store"
)

// Options are what the library needs beside its database.
type Options struct {
	Jobs  *jobs.Runner // runs scans; nil: none can be asked for
	Cache string       // the data folder's cache/, where header thumbnails go; "" keeps none
	// Records is the records folder in the settings, where records are kept
	// apart from their models; "" (or nil) for beside them.
	Records func() string
	// Samples is the cache of the services' sample pictures; nil fetches and
	// serves none.
	Samples *previews.Cache
	// Pictures says whether samples are fetched and adult pictures covered
	// (Settings › Pictures); nil for both.
	Pictures func() (fetch, cover bool)
	// WriteRecords says whether the app writes our records beside models
	// (Settings › Files beside models); nil for yes. A note and an adult mark
	// go into them.
	WriteRecords func() bool
	// MoveSidecars says whether other tools' files beside a model move and
	// are renamed with it (Settings › Library); nil for yes. Our record
	// always goes with it.
	MoveSidecars func() bool
	// Scanned hears what a whole scan found that no model is (Tend's
	// leftovers), once its models are written; nil for no one.
	Scanned func(context.Context, Scanned)
}

// Library is the person's library.
type Library struct {
	db   *store.Store
	hub  *events.Hub
	log  *slog.Logger
	opts Options

	// rootsMu serialises changes to the roots, so roots.changed events go out
	// in the order the changes were committed and the last one is current.
	rootsMu sync.Mutex
	// personal orders what is written of a model's note and adult mark: a
	// change's commit and its record's write go as one, so the records of two
	// changes are written in the order they were committed, and a move
	// doesn't plan and journal between them (marks.go).
	personal personalLocks

	scanMu      sync.Mutex
	scanWaiting *jobs.Job // a scan queued and not started: asked for again, it is the answer
	scanning    int       // scans running
	scansEnded  int       // scans that have ended: one that gave way sees another ran
	// changesEnded counts the jobs that changed the library's files (moves,
	// renames, deletes): a scan that gave way to one sees it ran.
	changesEnded int
	lastFocus    time.Time // when the window's focus last queued a scan
	hashing      hashJobs  // the hashing other tools' files asked for (read.go)
	usesRead     func()    // tests: called between SetUses' read and its writes
	// kept is a test's: called once Identify or LinkByHand has kept what the
	// model was, before it writes anything else.
	kept func()

	pics   pictureState
	names  namesCache // Search's (search.go)
	counts viewCounts // the views' (views.go)
	moves             // what Undo can take back (move.go)
	// heldFor is how long a move or a delete holds a model's row change
	// before it writes it, at its next chance; tests shorten it.
	heldFor time.Duration
	// batchHeld is how many bytes of headers a scan's batch holds before
	// it is written (batchBytes); tests lower it.
	batchHeld int
}

// New returns the library kept in db.
func New(db *store.Store, hub *events.Hub, log *slog.Logger, opts Options) *Library {
	l := &Library{db: db, hub: hub, log: log.With("component", "library"), opts: opts,
		personal: personalLocks{held: map[int64]chan struct{}{}, gone: map[int64]bool{}, edits: map[int64]uint64{}},
		pics:     pictureState{slots: make(chan struct{}, fetchAtOnce), failed: map[string]bool{}},
		counts:   viewCounts{by: map[string]*int{}, poke: make(chan struct{}, 1), every: countsEvery, soon: countsSoon}, heldFor: time.Second, batchHeld: batchBytes}
	return l
}
