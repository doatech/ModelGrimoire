package tend

// Identify (docs/spec.md, § 7 "Identify"): a file no service is known for is
// looked up by its bytes. Civitai is asked by its SHA256, or a large file by
// its AutoV1 first, so one no one knows isn't read whole for nothing, and
// then proven by its SHA256; Hugging Face by its name, its size and
// the SHA256 it has for the file. A match fills the model in through the
// library. With none, what its header calls it is searched, and the pages
// found are offered to look at, never taken. A network job looks files up on
// request, and in the background one every 10 seconds while the settings say
// so; the Unidentified list holds what is still unknown.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/source"
)

// Unidentified is the list of models no service is known for.
const Unidentified = "unidentified"

// Unidentified's reasons: pages found by its name, not looked up yet, or
// nothing found.
const (
	ReasonPages     = "pages"
	ReasonUnchecked = "unchecked"
	ReasonUnknown   = "unknown"
)

var unidentifiedReasons = []string{ReasonPages, ReasonUnchecked, ReasonUnknown}

// identifyEvery is how long the background job waits between files.
const identifyEvery = 10 * time.Second

// maxPages is how many pages a look-up offers.
const maxPages = 5

// What identify asks of Civitai, and of Hugging Face.
type (
	hashLookup interface {
		ByHash(ctx context.Context, hash string) (source.Known, error)
		Search(ctx context.Context, name string) ([]source.Page, error)
	}
	nameLookup interface {
		Find(ctx context.Context, name string) ([]source.Named, error)
		Search(ctx context.Context, name string) ([]source.Page, error)
		Resolve(ctx context.Context, link string) (source.Resolved, error)
	}
)

var errNoLookups = apperr.New(apperr.Conflict, "Files can't be looked up here.")

// lookups are the services identify asks; nil for one not there.
func (t *Tend) lookups() (civitai hashLookup, hf nameLookup) {
	if t.opts.Sources == nil {
		return nil, nil
	}
	if s, err := t.opts.Sources.Named(source.Civitai); err == nil {
		civitai, _ = s.(hashLookup)
	}
	if s, err := t.opts.Sources.Named(source.HuggingFace); err == nil {
		hf, _ = s.(nameLookup)
	}
	return civitai, hf
}

// looked is what looking a file up found: the service that knows it, else
// the pages offered; why says it couldn't be finished (it changed or went).
type looked struct {
	by    string
	pages []source.Page
	why   string
}

// lookUp looks one file up, as the spec says, and fills the model in when a
// service knows it. An error is a service that didn't answer: the file is
// looked up again another time.
func (t *Tend) lookUp(ctx context.Context, u library.Unknown) (looked, error) {
	civitai, hf := t.lookups()
	if civitai == nil && hf == nil {
		return looked{}, errNoLookups
	}
	sum := u.SHA256
	hash := func() (string, error) {
		if sum == "" {
			s, err := t.opts.Library.HashModel(ctx, u.ID, nil)
			if err != nil {
				return "", err
			}
			sum = s
		}
		if sum == "" {
			return "", errChanged
		}
		return sum, nil
	}
	match := func(k source.Known) (looked, error) {
		info := t.opts.Settings != nil && t.opts.Settings().Sidecars.CivitaiInfo
		why, err := t.opts.Library.Identify(ctx, u.ID, k, sum, info)
		return looked{by: k.Resolved.Source, why: why}, err
	}
	var near []source.Page
	if civitai != nil {
		var k source.Known
		var err error
		if u.Size >= t.autoV1From && u.AutoV1 != "" && sum == "" {
			if k, err = civitai.ByHash(ctx, u.AutoV1); err == nil {
				s, herr := hash()
				switch {
				case herr != nil:
					return looked{why: whyChanged(herr)}, ignoreChanged(herr)
				case k.File.SHA256 != s:
					// Another file of its AutoV1 (64 KiB of it): its own
					// bytes may still be a file Civitai has.
					near = append(near, source.Page{Title: source.Label(k.Resolved.Title) + " on Civitai", URL: k.Resolved.About.Page})
					k, err = civitai.ByHash(ctx, s)
				}
			}
		} else {
			s, herr := hash()
			if herr != nil {
				return looked{why: whyChanged(herr)}, ignoreChanged(herr)
			}
			k, err = civitai.ByHash(ctx, s)
		}
		switch {
		case err == nil:
			return match(k)
		case !apperr.Is(err, source.CodeGone):
			return looked{}, err
		}
	}
	if hf != nil {
		named, err := hf.Find(ctx, u.Name)
		if err != nil {
			return looked{}, err
		}
		for _, n := range named {
			if n.File.Size == u.Size && n.File.SHA256 != "" {
				s, herr := hash()
				if herr != nil {
					return looked{why: whyChanged(herr)}, ignoreChanged(herr)
				}
				if n.File.SHA256 == s {
					// The file on its branch now, described as a link to it is.
					r, err := hf.Resolve(ctx, n.File.Link)
					if err != nil {
						return looked{}, err
					}
					if len(r.Files) == 1 && r.Files[0].SHA256 == s {
						return match(source.Known{Resolved: r, File: r.Files[0]})
					}
				}
			}
			near = append(near, n.Page)
		}
	}
	// No service knows its bytes: what its header calls it, else its file's
	// name, is searched, and what is found offered.
	names := u.Names
	if len(names) == 0 {
		names = []string{strings.TrimSuffix(u.Name, filepath.Ext(u.Name))}
	}
	for _, name := range names[:min(2, len(names))] {
		for _, s := range []interface {
			Search(context.Context, string) ([]source.Page, error)
		}{civitai, hf} {
			if s == nil {
				continue
			}
			pages, err := s.Search(ctx, name)
			if err != nil {
				return looked{}, err
			}
			near = append(near, pages...)
		}
	}
	var pages []source.Page
	for _, p := range near {
		if p.URL != "" && len(pages) < maxPages && !slices.ContainsFunc(pages, func(q source.Page) bool { return q.URL == p.URL }) {
			pages = append(pages, p)
		}
	}
	return looked{pages: pages}, nil
}

// errChanged is a file that changed, or went, while it was hashed.
var errChanged = errors.New("changed")

func whyChanged(err error) string {
	if errors.Is(err, errChanged) {
		return "the file changed while it was being hashed"
	}
	return ""
}

func ignoreChanged(err error) error {
	if errors.Is(err, errChanged) {
		return nil
	}
	return err
}

// keepLookup keeps what a look-up found of a file no service knows, for its
// file as it is, and the Civitai site it asked.
func (t *Tend) keepLookup(ctx context.Context, u library.Unknown, pages []source.Page, site string) error {
	if pages == nil {
		pages = []source.Page{}
	}
	b, _ := json.Marshal(pages)
	return t.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO tend_lookups (model_id, size, mtime_ms, looked_ms, pages, site)
			SELECT ?1, ?2, ?3, ?4, ?5, ?6 WHERE EXISTS (SELECT 1 FROM models WHERE id = ?1)
			ON CONFLICT (model_id) DO UPDATE SET size = excluded.size, mtime_ms = excluded.mtime_ms, looked_ms = excluded.looked_ms,
			pages = excluded.pages, site = excluded.site`, u.ID, u.Size, u.MTime, time.Now().UnixMilli(), string(b), site)
		return err
	})
}

// Identify queues a network job that looks up the models of a selection no
// service is known for, and answers it. A query that can't be read is
// refused with its *query.Error.
func (t *Tend) Identify(ctx context.Context, sel library.Selection, byPerson bool) (jobs.Job, error) {
	if t.opts.Jobs == nil || t.opts.Sources == nil {
		return jobs.Job{}, errNoLookups
	}
	list, err := t.opts.Library.Unknowns(ctx, sel)
	if err != nil {
		return jobs.Job{}, err
	}
	title := "Identifying " + plural(len(list), "file")
	if len(list) == 1 {
		title = "Identifying " + list[0].Name
	}
	i := 0
	next := func(ctx context.Context, _ map[int64]bool) (*library.Unknown, error) {
		for ; i < len(list); i++ {
			// Each as it is when its turn comes.
			now, err := t.opts.Library.Unknowns(ctx, library.Selection{IDs: []int64{list[i].ID}})
			if err != nil || len(now) == 1 {
				i++
				return first(now), err
			}
		}
		return nil, nil
	}
	return t.opts.Jobs.Add(ctx, jobs.Spec{Kind: "identify", Lane: jobs.Network, Title: title, ByPerson: byPerson},
		func(ctx context.Context, task *jobs.Task) error {
			return t.identify(ctx, task, next, len(list), 0, askedSelection)
		})
}

// IdentifyAll queues a network job for the person that looks up every model
// the Unidentified list holds as not looked up yet (or changed since), then
// fetches the first sample picture of each it identified, and answers it.
// While one waits or runs it starts no other, and answers that one.
func (t *Tend) IdentifyAll(ctx context.Context) (jobs.Job, error) {
	if t.opts.Jobs == nil || t.opts.Sources == nil {
		return jobs.Job{}, errNoLookups
	}
	// Held over the add, so two presses at once start one job.
	t.allMu.Lock()
	defer t.allMu.Unlock()
	if t.live(ctx, t.identifyAll) {
		return t.opts.Jobs.Get(ctx, t.identifyAll)
	}
	by, err := unidentified{t}.counts(ctx)
	if err != nil {
		return jobs.Job{}, err
	}
	n := by[ReasonUnchecked]
	j, err := t.opts.Jobs.Add(ctx, jobs.Spec{Kind: "identify-all", Lane: jobs.Network, Title: "Identifying " + plural(n, "file"), ByPerson: true},
		func(ctx context.Context, task *jobs.Task) error {
			return t.identify(ctx, task, t.unchecked, n, 0, askedAll)
		})
	if err == nil {
		t.identifyAll = j.ID
	}
	return j, err
}

// IdentifyFrom queues a network job of the person's that looks one model no
// service is known for up at a link they give (a model, a version, a
// repository or a file on a service, read as Add reads it), and answers it.
// The file there of the model's SHA256, whatever its name and on whatever
// branch the link names, is the match, taken as lookUp's is; with none
// nothing changes, and Activity says so, in an entry of kind
// identify.unproven where the page has files that could be kept for it by
// hand. A direct link is refused: nothing at it says what bytes it holds.
func (t *Tend) IdentifyFrom(ctx context.Context, id int64, link string) (jobs.Job, error) {
	return t.atLink(ctx, id, link, false)
}

// LinkByHand queues a network job of the person's that keeps the page at a
// link for one model no service is known for, though no file there has its
// bytes (docs/spec.md, § 7 "Identify"), and answers it. The link is
// read as IdentifyFrom reads it, and a file there of the model's SHA256 is
// still a match, taken as one. Else the model takes the page's details,
// linked by hand to the file there of its name, else the version's own, else
// the first the link ticks: never identified by it.
func (t *Tend) LinkByHand(ctx context.Context, id int64, link string) (jobs.Job, error) {
	return t.atLink(ctx, id, link, true)
}

// atLink is IdentifyFrom, or with keep LinkByHand.
func (t *Tend) atLink(ctx context.Context, id int64, link string, keep bool) (jobs.Job, error) {
	if t.opts.Jobs == nil || t.opts.Sources == nil {
		return jobs.Job{}, errNoLookups
	}
	link = strings.TrimSpace(link)
	if source.BareRepo(link) {
		// Add takes "org/name" as a repository; here a relative path would
		// be asked of Hugging Face as one.
		return jobs.Job{}, apperr.Invalidf("url", "That isn't a link. Paste the address of the model's page on Civitai, Hugging Face or ModelScope, starting with https://.")
	}
	s, err := t.opts.Sources.For(link)
	if err != nil {
		return jobs.Job{}, err
	}
	if s.Name() == source.Direct {
		return jobs.Job{}, apperr.Invalidf("url", "A direct link can't be used to identify a file: its SHA256 can't be known without downloading it. "+
			"Paste the link to the model's page on Civitai, Hugging Face or ModelScope.")
	}
	list, err := t.opts.Library.Unknowns(ctx, library.Selection{IDs: []int64{id}})
	if err != nil {
		return jobs.Job{}, err
	}
	if len(list) == 0 {
		return jobs.Job{}, t.notUnknown(ctx, id)
	}
	name := list[0].Name
	title, wasnt := "Identifying "+name+" from a link", " wasn't identified."
	if keep {
		title, wasnt = "Linking "+name+" manually to a page", " wasn't linked to the page."
	}
	return t.opts.Jobs.Add(ctx, jobs.Spec{Kind: "identify", Lane: jobs.Network, Title: title, ByPerson: true},
		func(ctx context.Context, task *jobs.Task) error {
			task.Progress(jobs.Progress{Total: 1, Note: name})
			a, err := t.fromLink(ctx, s, id, name, link)
			if err == nil && keep && a.unproven {
				a, err = t.keepPage(ctx, a)
			}
			text, kind := a.text, "identify.done"
			var stopped error
			switch {
			case err != nil && ctx.Err() != nil:
				text, stopped = "Stopped. "+name+wasnt, context.Cause(ctx)
			case apperr.Is(err, apperr.Busy):
				// The service's own sentence says it will be tried again, as
				// a download is: this isn't.
				text = fmt.Sprintf("%s is busy or not responding, so the link for %s wasn't checked. Nothing was changed. Try again later.",
					serviceName(s.Name()), name)
			case err != nil:
				t.log.Info("couldn't look a link up for a file", "model", id, "err", err)
				text = "The link for " + name + " couldn't be checked. " + apperr.Said(apperr.From(err).Message)
			case a.unproven:
				kind = "identify.unproven" // the page may be kept for it by hand
			}
			t.changed(Unidentified)
			if _, err := t.opts.Jobs.AddActivity(context.Background(), kind, text, jobs.Ref{"job": task.ID(), "model": id}); err != nil {
				t.log.Warn("couldn't add identifying to the activity list", "err", err)
			}
			return stopped
		})
}

// notUnknown says why a model can't be identified: it isn't there, or isn't
// one file no service is known for.
func (t *Tend) notUnknown(ctx context.Context, id int64) error {
	var (
		state  string
		known  bool
		shards int
	)
	err := t.db.Read().QueryRowContext(ctx, `SELECT state, identity IS NOT NULL, shards FROM models WHERE id = ?`, id).Scan(&state, &known, &shards)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return apperr.New(apperr.NotFound, "That model is no longer in the library.")
	case err != nil:
		return err
	case state != "present":
		return apperr.New(apperr.Conflict, "That model's file isn't there, so it can't be identified.")
	case shards > 1:
		return apperr.New(apperr.Conflict, "That model is a sharded set of files, so no single SHA256 can identify it.")
	}
	return apperr.New(apperr.Conflict, "A service is already known for that model.")
}

// atPage is what looking a model up at a link found: what to say in
// Activity, and, with no file there proven to be the model's (unproven), the
// model and the page, which may be kept for it by hand.
type atPage struct {
	text     string
	unproven bool
	u        library.Unknown
	r        source.Resolved
}

// fromLink looks model id up at a link of service s, and fills it in when a
// file there has its SHA256. An error is a link its service didn't answer
// for, or refused.
func (t *Tend) fromLink(ctx context.Context, s source.Service, id int64, name, link string) (atPage, error) {
	// As it is when its turn comes.
	list, err := t.opts.Library.Unknowns(ctx, library.Selection{IDs: []int64{id}})
	if err != nil {
		return atPage{}, err
	}
	if len(list) == 0 {
		return atPage{text: name + " wasn't identified: it is no longer an unidentified file."}, nil
	}
	u := list[0]
	// The link first: a file is read whole only for a link that has a hash
	// it could be held against.
	r, err := s.Resolve(ctx, link)
	if err != nil {
		return atPage{}, err
	}
	// In a repository a size is the file's own, so only a file there of this
	// file's size can be it; Civitai's sizes are to the KB, and say nothing.
	sized := r.Source == source.HuggingFace || r.Source == source.ModelScope
	other := func(f source.File) bool { return sized && f.Size >= 0 && f.Size != u.Size }
	i := -1
	if slices.ContainsFunc(r.Files, func(f source.File) bool { return f.SHA256 != "" && !other(f) }) {
		sum := u.SHA256
		if sum == "" {
			if sum, err = t.opts.Library.HashModel(ctx, u.ID, nil); err != nil {
				return atPage{}, err
			}
		}
		if sum == "" {
			return atPage{text: u.Name + " wasn't identified: the file changed while it was being hashed."}, nil
		}
		// Its bytes alone make the match; of two files of them, the one of its name.
		is := func(named bool) func(source.File) bool {
			return func(f source.File) bool { return f.SHA256 == sum && (!named || strings.EqualFold(f.Name, u.Name)) }
		}
		if i = slices.IndexFunc(r.Files, is(true)); i < 0 {
			i = slices.IndexFunc(r.Files, is(false))
		}
		if i >= 0 {
			info := t.opts.Settings != nil && t.opts.Settings().Sidecars.CivitaiInfo
			why, err := t.opts.Library.Identify(ctx, u.ID, source.Known{Resolved: r, File: r.Files[i]}, sum, info)
			if err != nil {
				return atPage{}, err
			}
			if why != "" {
				return atPage{text: u.Name + " wasn't identified: " + why + "."}, nil
			}
			return atPage{text: fmt.Sprintf("Identified %s from the link: %s in %s on %s.", u.Name, r.Files[i].Name, source.Label(r.Title), serviceName(r.Source))}, nil
		}
	}
	// A file there with no SHA256 that its size doesn't rule out can't be
	// told, and is never taken.
	if i = slices.IndexFunc(r.Files, func(f source.File) bool { return f.SHA256 == "" && !other(f) }); i >= 0 {
		return atPage{text: fmt.Sprintf("%s doesn't give a SHA256 for %s at that link, so there's no way to tell whether %s is that file. Nothing was changed.",
			serviceName(r.Source), r.Files[i].Name, u.Name)}, nil
	}
	switch len(r.Files) {
	case 0:
		return atPage{text: "There is no file at that link, so " + u.Name + " wasn't identified."}, nil
	case 1:
		return atPage{u: u, r: r, unproven: true,
			text: "The file at that link isn't " + u.Name + ". " + u.Name + " may be a converted copy of that file, or a file from another version or branch."}, nil
	}
	return atPage{u: u, r: r, unproven: true, text: fmt.Sprintf("None of the %s at that link is %s. %s may be a converted copy of one of them, or a file from another version or branch.",
		plural(len(r.Files), "file"), u.Name, u.Name)}, nil
}

// keepPage links a model by hand to the page a look-up found no file of its
// bytes at, and answers what to say of it.
func (t *Tend) keepPage(ctx context.Context, a atPage) (atPage, error) {
	f := pageFile(a.r.Files, a.u.Name)
	why, err := t.opts.Library.LinkByHand(ctx, a.u.ID, source.Known{Resolved: a.r, File: f})
	if err != nil {
		return atPage{}, err
	}
	if why != "" {
		return atPage{text: a.u.Name + " wasn't linked to the page: " + why + "."}, nil
	}
	return atPage{text: fmt.Sprintf("Linked %s manually to %s on %s. The page's details and pictures now show for it. The file there, %s, is a different file: "+
		"nothing will be downloaded or replaced without asking.", a.u.Name, source.Label(a.r.Title), serviceName(a.r.Source), source.Label(f.Name))}, nil
}

// pageFile is the file of a page a model is linked to by hand: the one of
// the model's name, else the version's own, else the first the link ticks,
// else the first. It names the page for the model; it is never the model's.
func pageFile(files []source.File, name string) source.File {
	for _, is := range []func(source.File) bool{
		func(f source.File) bool { return strings.EqualFold(f.Name, name) },
		func(f source.File) bool { return f.Primary },
		func(f source.File) bool { return f.Picked },
	} {
		if i := slices.IndexFunc(files, is); i >= 0 {
			return files[i]
		}
	}
	return files[0]
}

func first(list []library.Unknown) *library.Unknown {
	if len(list) == 0 {
		return nil
	}
	return &list[0]
}

// identifyNew starts the background job that looks up the files not looked
// up yet, one every identifyEvery, when the settings say so and it isn't
// running; it goes on until none is left.
func (t *Tend) identifyNew(ctx context.Context) {
	if t.opts.Jobs == nil || t.opts.Sources == nil || t.opts.Settings == nil || !t.opts.Settings().Background.IdentifyNew {
		return
	}
	t.mu.Lock()
	id := t.identifyJob
	t.mu.Unlock()
	if t.live(ctx, id) {
		return
	}
	n, err := t.unchecked(ctx, nil)
	if err != nil && ctx.Err() == nil {
		t.log.Warn("couldn't read the files to identify", "err", err)
	}
	if n == nil {
		return
	}
	j, err := t.opts.Jobs.Add(ctx, jobs.Spec{Kind: "identify", Lane: jobs.Network, Title: "Identifying new files"},
		func(ctx context.Context, task *jobs.Task) error {
			return t.identify(ctx, task, t.unchecked, 0, t.every, askedNew)
		})
	if err != nil {
		t.log.Warn("couldn't start identifying new files", "err", err)
		return
	}
	t.mu.Lock()
	t.identifyJob = j.ID
	t.mu.Unlock()
}

// unchecked is the first model the Unidentified list holds as not looked
// up yet, but those in skip; nil for none.
func (t *Tend) unchecked(ctx context.Context, skip map[int64]bool) (*library.Unknown, error) {
	rows, err := t.db.Read().QueryContext(ctx, `SELECT m.id FROM `+uncheckedSQL)
	if err != nil {
		return nil, err
	}
	var id int64
	for rows.Next() {
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		if !skip[id] {
			break
		}
		id = 0
	}
	rows.Close()
	if err := rows.Err(); err != nil || id == 0 {
		return nil, err
	}
	list, err := t.opts.Library.Unknowns(ctx, library.Selection{IDs: []int64{id}})
	return first(list), err
}

// asked is what an identify job looks up.
type asked int

const (
	askedSelection asked = iota // a selection's models
	askedAll                    // every file not looked up yet, at the person's word
	askedNew                    // the files not looked up yet, in the background
)

// identify looks files up one at a time, as next hands them out, waiting
// every between them, and says in Activity what it found, whatever it found.
// For askedAll it then fetches the first sample picture of each model it
// identified.
func (t *Tend) identify(ctx context.Context, task *jobs.Task, next func(context.Context, map[int64]bool) (*library.Unknown, error),
	total int, every time.Duration, what asked) error {
	var (
		tally   = identified{by: map[string]int{}, asked: what}
		stopped error
		done    = map[int64]bool{}
		matched []int64
	)
	for {
		if len(done) > 0 && every > 0 {
			select {
			case <-ctx.Done():
				stopped = context.Cause(ctx)
			case <-time.After(every):
			}
			if stopped != nil {
				break
			}
		}
		if stopped = task.Yield(ctx); stopped != nil {
			break
		}
		u, err := next(ctx, done)
		if err != nil || u == nil {
			stopped = err
			break
		}
		done[u.ID] = true
		task.Progress(jobs.Progress{Done: int64(len(done) - 1), Total: int64(max(total, len(done))), Note: u.Name})
		site := t.site()
		l, err := t.lookUp(ctx, *u)
		if err == nil && l.by == "" && l.why == "" {
			err = t.keepLookup(context.WithoutCancel(ctx), *u, l.pages, site)
		}
		switch {
		case err != nil && ctx.Err() != nil:
			stopped = context.Cause(ctx)
		case err != nil:
			t.log.Info("couldn't look a file up", "model", u.ID, "err", err)
			tally.failed++
		case l.why != "":
			tally.failed++
		case l.by != "":
			tally.by[l.by]++
			matched = append(matched, u.ID)
		case len(l.pages) > 0:
			tally.pages++
		default:
			tally.unknown++
		}
		if stopped != nil {
			break
		}
	}
	t.changed(Unidentified)
	if what == askedAll && stopped == nil && len(matched) > 0 {
		// Their cards show a picture at once, not as each scrolls into view.
		task.Progress(jobs.Progress{Done: int64(len(done)), Total: int64(max(total, len(done))), Note: "Fetching " + plural(len(matched), "picture")})
		t.opts.Library.FetchFirstSamples(ctx, matched)
		if ctx.Err() != nil {
			stopped = context.Cause(ctx)
		}
	}
	text := tally.text(len(done))
	if stopped != nil {
		text = "Stopped. " + text
	}
	// The entry's ref says how many were identified, so the page marks it
	// as done, or as nothing changed, without reading its sentence.
	if _, err := t.opts.Jobs.AddActivity(context.Background(), "identify.done", text, jobs.Ref{"job": task.ID(), "found": int64(len(matched))}); err != nil {
		t.log.Warn("couldn't add identifying to the activity list", "err", err)
	}
	return stopped
}

// identified counts what a job's look-ups found.
type identified struct {
	by                     map[string]int
	pages, unknown, failed int
	asked                  asked
}

// text says what the look-ups of asked files found.
func (n identified) text(asked int) string {
	if asked == 0 {
		switch n.asked {
		case askedAll:
			return "No files are waiting to be identified."
		case askedNew:
			// Nothing was selected: the new files were looked up, or kept
			// off the list, before its turn came.
			return "No new files were left to identify."
		}
		return "None of the selected models is unidentified, so none was looked up."
	}
	var parts []string
	if c := n.by[source.Civitai]; c > 0 {
		parts = append(parts, count(c)+" identified on Civitai")
	}
	if c := n.by[source.HuggingFace]; c > 0 {
		on := " on Hugging Face"
		if len(parts) == 0 {
			on = " identified on Hugging Face"
		}
		parts = append(parts, count(c)+on)
	}
	if n.pages > 0 {
		parts = append(parts, count(n.pages)+" with pages found by name")
	}
	if n.unknown > 0 {
		parts = append(parts, count(n.unknown)+" not found on any service")
	}
	var b strings.Builder
	looked := asked - n.failed
	fmt.Fprintf(&b, "Looked up %s", plural(looked, "file"))
	if len(parts) > 0 {
		b.WriteString(": " + strings.Join(parts, ", "))
	}
	b.WriteString(".")
	if n.failed > 0 {
		fmt.Fprintf(&b, " %s couldn't be looked up: the service didn't respond, or the file changed.", plural(n.failed, "file"))
	}
	return b.String()
}

type unidentified struct{ t *Tend }

// The Unidentified list's models, read through models_unidentified: most of
// a library may be on it, so it is never read row by row. A model the person
// linked to a page by hand isn't one. Those looked up
// (pages offered, or nothing found) are the few with a lookup for their file
// as it is now, read from tend_lookups first (CROSS JOIN keeps that order:
// the planner would walk the models); the rest are unchecked.
const unknownModel = `m.identity IS NULL AND m.linked IS NULL AND m.state = 'present' AND m.shards = 1`

var (
	notKeptUnknown = notKept(Unidentified, "m.id")
	lookedSQL      = `tend_lookups l CROSS JOIN models m ON m.id = l.model_id AND m.size = l.size AND m.mtime_ms = l.mtime_ms
		WHERE ` + unknownModel + ` AND ` + notKeptUnknown
	uncheckedSQL = `models m INDEXED BY models_unidentified WHERE ` + unknownModel + ` AND ` + notKeptUnknown + `
		AND NOT EXISTS (SELECT 1 FROM tend_lookups l WHERE l.model_id = m.id AND l.size = m.size AND l.mtime_ms = m.mtime_ms)
		ORDER BY m.name COLLATE NOCASE, m.id`
)

// counts says how many models each reason holds: all of them less those
// kept off and those looked up are unchecked.
func (u unidentified) counts(ctx context.Context) (map[string]int, error) {
	db := u.t.db.Read()
	var all, kept int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM models m INDEXED BY models_unidentified WHERE `+unknownModel).Scan(&all); err != nil {
		return nil, err
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM tend_kept k JOIN models m ON m.id = CAST(k.key AS INTEGER)
		WHERE k.kind = 'unidentified' AND `+unknownModel).Scan(&kept); err != nil {
		return nil, err
	}
	var pages, unknown int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE l.pages != '[]'), count(*) FILTER (WHERE l.pages = '[]') FROM `+lookedSQL).
		Scan(&pages, &unknown); err != nil {
		return nil, err
	}
	return map[string]int{ReasonPages: pages, ReasonUnknown: unknown, ReasonUnchecked: all - kept - pages - unknown}, nil
}

func (unidentified) kind() string      { return Unidentified }
func (unidentified) ofModels() bool    { return true }
func (unidentified) reasons() []string { return unidentifiedReasons }

func (u unidentified) count(ctx context.Context, p *places) (Count, error) {
	n, err := u.counts(ctx)
	if err != nil {
		return Count{}, err
	}
	by := map[string]ReasonCount{}
	for r, n := range n {
		by[r] = ReasonCount{Count: n}
	}
	return counted(u, by), nil
}

func (u unidentified) window(ctx context.Context, p *places, reason string, offset, limit int) ([]Item, int, error) {
	by, err := u.counts(ctx)
	if err != nil {
		return nil, 0, err
	}
	// The reasons in their order, each a part of the list read on its own.
	var out []Item
	total := 0
	for _, r := range unidentifiedReasons {
		if reason != "" && r != reason {
			continue
		}
		from, n := max(offset-total, 0), min(by[r], offset+limit-total)
		total += by[r]
		if n <= from {
			continue
		}
		var q string
		switch r {
		case ReasonUnchecked:
			q = `SELECT m.id, m.name, m.root_id, m.dir, '[]' FROM ` + uncheckedSQL
		case ReasonPages:
			q = `SELECT m.id, m.name, m.root_id, m.dir, l.pages FROM ` + lookedSQL + ` AND l.pages != '[]' ORDER BY m.name COLLATE NOCASE, m.id`
		default:
			q = `SELECT m.id, m.name, m.root_id, m.dir, l.pages FROM ` + lookedSQL + ` AND l.pages = '[]' ORDER BY m.name COLLATE NOCASE, m.id`
		}
		items, err := u.read(ctx, p, r, q+` LIMIT ? OFFSET ?`, n-from, from)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, items...)
	}
	return out, total, nil
}

// read reads items of a reason.
func (u unidentified) read(ctx context.Context, p *places, reason, q string, args ...any) ([]Item, error) {
	rows, err := u.t.db.Read().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Item
	for rows.Next() {
		var (
			it        Item
			root, dir string
			pages     string
			found     []source.Page
		)
		if err := rows.Scan(&it.ID, &it.Name, &root, &dir, &pages); err != nil {
			return nil, err
		}
		dir = strings.TrimSuffix(dir, "/")
		json.Unmarshal([]byte(pages), &found)
		it.Kind, it.Reason, it.Folder, it.Place, it.Fixes = Unidentified, reason, &library.Folder{Root: root, Path: dir}, p.in(root, dir), []string{"identify", "keep"}
		switch reason {
		// A line each, said as its reason is: many rows share it.
		case ReasonPages:
			it.Why = plural(len(found), "page") + " found by its name"
			it.Pages = found
		case ReasonUnchecked:
			it.Why = "Not looked up yet"
		default:
			it.Why = "Looked up, nothing found"
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (u unidentified) keys(ctx context.Context, p *places, ids []int64) (map[int64]string, error) {
	return readKeys(ctx, u.t.db, `SELECT m.id, CAST(m.id AS TEXT) FROM models m WHERE `+unknownModel+` AND `+notKeptUnknown+`
		AND m.id IN (SELECT value FROM json_each(?))`, ids)
}

// written are the files beside a model a step writes when it finds what it
// needs, as a plan lists them.
func written(ctx context.Context, t *Tend, p *places, id int64, info bool, place string) ([]File, error) {
	list, err := t.opts.Library.Writes(ctx, id, info)
	if err != nil {
		return nil, err
	}
	var out []File
	for _, w := range list {
		at := place
		if w.Elsewhere {
			at = "Records folder"
		}
		out = append(out, File{Name: w.Name, Place: at, Role: w.Role, Does: "write"})
	}
	return out, nil
}

func (u unidentified) plan(ctx context.Context, p *places, id int64, fix, _ string) (Step, string, error) {
	if fix != "identify" && fix != "keep" {
		return Step{}, "", apperr.Invalidf("items", "Unidentified's fixes are identify and keep.")
	}
	var (
		name, root, dir string
		size, mtime     int64
	)
	err := u.t.db.Read().QueryRowContext(ctx, `SELECT m.name, m.root_id, m.dir, m.size, m.mtime_ms FROM models m
		WHERE m.id = ? AND `+unknownModel+` AND `+notKeptUnknown, id).Scan(&name, &root, &dir, &size, &mtime)
	if errors.Is(err, sql.ErrNoRows) {
		return Step{}, offList, nil
	}
	if err != nil {
		return Step{}, "", err
	}
	if fix == "keep" {
		return keepStep(u.t, Unidentified, name, strconv.FormatInt(id, 10)), "", nil
	}
	place := p.in(root, strings.TrimSuffix(dir, "/"))
	info := u.t.opts.Settings != nil && u.t.opts.Settings().Sidecars.CivitaiInfo
	files, err := written(ctx, u.t, p, id, info, place)
	if err != nil {
		return Step{}, "", err
	}
	step := Step{Op: "identify", Name: name, Title: "Identify " + name,
		Files: append([]File{{Name: name, Place: place, Role: "model", Size: size, Does: "identify"}}, files...),
		Checks: []Check{
			{Check: "unidentified", Text: "Still unidentified, and unchanged since the last scan."},
			{Check: "lookup", Text: "Its SHA256 is looked up on Civitai and Hugging Face."},
			{Check: "record", Text: "If it's found, its details are filled in and your note and mark are kept; the previous details can be restored. If it isn't found, nothing changes."}},
		sum: fmt.Sprintf("%d\x00%d\x00%d", id, size, mtime)}
	step.run = func(ctx context.Context, _ *jobs.Task) (string, error) {
		list, err := u.t.opts.Library.Unknowns(ctx, library.Selection{IDs: []int64{id}})
		if err != nil {
			return "", err
		}
		if len(list) == 0 {
			return "it is no longer unidentified", nil
		}
		if list[0].Size != size || list[0].MTime != mtime {
			return "the file changed since the plan was made", nil
		}
		site := u.t.site()
		l, err := u.t.lookUp(ctx, list[0])
		switch {
		case err != nil && ctx.Err() != nil:
			return "", context.Cause(ctx)
		case err != nil:
			return "Civitai or Hugging Face didn't respond", nil
		case l.why != "" || l.by != "":
			return l.why, nil
		}
		u.t.changed(Unidentified)
		if err := u.t.keepLookup(context.WithoutCancel(ctx), list[0], l.pages, site); err != nil {
			return "", err
		}
		if len(l.pages) > 0 {
			return "no service recognises its SHA256; pages found by its name are listed", nil
		}
		return "no service recognises its SHA256", nil
	}
	return step, "", nil
}
