package tend

// Reading again from Civitai (docs/spec.md, § 5 "Civitai"): Civitai
// answers on civitai.com and civitai.red, and what one shows the other may
// not. What was read from one site stays as that site gave it until the
// person, having changed the site, asks for it to be read again: the files a
// look-up found no match for are looked up again, and each model whose
// details Civitai gave has them, and its pictures, read again from the new
// site. Its identity, the version and file ids the two sites share, never
// changes.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/source"
)

// Again is what reading again from the Civitai site in settings would read:
// the files looked up on another site with no match, and the models whose
// details another site gave; and the job reading them, while it waits or
// runs (0 for none).
type Again struct {
	Site   string `json:"site"`
	Files  int    `json:"files"`
	Models int    `json:"models"`
	Job    int64  `json:"job"`
}

// site is the Civitai site in settings.
func (t *Tend) site() string {
	if t.opts.Settings == nil || t.opts.Settings().Accounts.CivitaiSite == "" {
		return "civitai.com"
	}
	return t.opts.Settings().Accounts.CivitaiSite
}

// What reading again from site (?1) takes: files the Unidentified list holds
// as looked up, on another site, and models of Civitai's, present, whose
// details another site gave, by id. One with no site known (its details
// from another tool's file, a database from before, or a look-up by a build
// from before) isn't offered: no site is known to differ. A model that site
// refused when asked keeps what it had, and isn't asked again of it while
// it is the file it was asked for.
var (
	filesAgainSQL  = lookedSQL + ` AND l.site != ?1 AND l.site != ''`
	modelsAgainSQL = `models m WHERE m.source = 'civitai' AND m.site != ?1 AND m.site != '' AND m.state = 'present'
		AND (m.identity IS NOT NULL OR m.linked IS NOT NULL)
		AND NOT EXISTS (SELECT 1 FROM tend_reread r WHERE r.model_id = m.id AND r.site = ?1
			AND r.identity = coalesce(m.identity, m.linked))`
)

// Again says what reading again from the Civitai site in settings would read.
func (t *Tend) Again(ctx context.Context) (Again, error) {
	a := Again{Site: t.site()}
	db := t.db.Read()
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM `+filesAgainSQL, a.Site).Scan(&a.Files); err != nil {
		return Again{}, err
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM `+modelsAgainSQL, a.Site).Scan(&a.Models); err != nil {
		return Again{}, err
	}
	t.allMu.Lock()
	id := t.againJob
	t.allMu.Unlock()
	if t.live(ctx, id) {
		a.Job = id
	}
	return a, nil
}

// ReadAgain queues a network job for the person that reads again from the
// Civitai site in settings what Again counts, and answers it. While one
// waits or runs it starts no other, and answers that one.
func (t *Tend) ReadAgain(ctx context.Context) (jobs.Job, error) {
	if t.opts.Jobs == nil || t.opts.Sources == nil {
		return jobs.Job{}, errNoLookups
	}
	t.allMu.Lock()
	defer t.allMu.Unlock()
	if t.live(ctx, t.againJob) {
		return t.opts.Jobs.Get(ctx, t.againJob)
	}
	site := t.site()
	var files, models int
	db := t.db.Read()
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM `+filesAgainSQL, site).Scan(&files); err != nil {
		return jobs.Job{}, err
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM `+modelsAgainSQL, site).Scan(&models); err != nil {
		return jobs.Job{}, err
	}
	j, err := t.opts.Jobs.Add(ctx, jobs.Spec{Kind: "civitai-again", Lane: jobs.Network, Title: "Refreshing from " + site, ByPerson: true},
		func(ctx context.Context, task *jobs.Task) error {
			return t.readAgain(ctx, task, site, files+models)
		})
	if err == nil {
		t.againJob = j.ID
	}
	return j, err
}

// readAgain looks the files up again, then reads the models again, one at a
// time and each as it is when its turn comes, then fetches the first sample
// picture of each, and says in Activity what it did. A change of site stops
// it: the rest is read from the site it is now, when the person asks.
func (t *Tend) readAgain(ctx context.Context, task *jobs.Task, site string, total int) error {
	var (
		n       again
		stopped error
		moved   string // the site it was changed to meanwhile
		done    int
		after   int64
		read    []int64 // models read again, or identified: their first pictures
	)
	turn := func(name string) bool {
		if stopped = task.Yield(ctx); stopped != nil {
			return false
		}
		if s := t.site(); s != site {
			moved = s
			return false
		}
		task.Progress(jobs.Progress{Done: int64(done), Total: int64(max(total, done+1)), Note: name})
		done++
		return true
	}
	for {
		u, err := t.fileAgain(ctx, site, after)
		if err != nil || u == nil {
			stopped = err
			break
		}
		after = u.ID
		if !turn(u.Name) {
			break
		}
		l, err := t.lookUp(ctx, *u)
		if err == nil && l.by == "" && l.why == "" {
			err = t.keepLookup(context.WithoutCancel(ctx), *u, l.pages, site)
		}
		switch {
		case err != nil && ctx.Err() != nil:
			stopped = context.Cause(ctx)
		case err != nil || l.why != "":
			if err != nil {
				t.log.Info("couldn't look a file up again", "model", u.ID, "err", err)
			}
			n.unlooked++
		case l.by != "":
			n.files++
			n.identified++
			read = append(read, u.ID)
		default:
			n.files++
		}
		if stopped != nil {
			break
		}
	}
	after = 0
	for stopped == nil && moved == "" {
		m, err := t.modelAgain(ctx, site, after)
		if err != nil || m == nil {
			stopped = err
			break
		}
		after = m.id
		if !turn(m.name) {
			break
		}
		why, lasting, err := t.readModel(ctx, m)
		switch {
		case err != nil && ctx.Err() != nil:
			stopped = context.Cause(ctx)
		case err != nil || why != "":
			if err != nil {
				t.log.Info("couldn't read a model again from Civitai", "model", m.id, "err", err)
			} else {
				t.log.Info("a model wasn't read again from Civitai", "model", m.id, "why", why)
			}
			if lasting {
				n.refused++
			} else {
				n.unread++
			}
		default:
			n.models++
			read = append(read, m.id)
		}
	}
	t.changed(Unidentified)
	if stopped == nil && moved == "" && len(read) > 0 {
		// Their cards show the new site's picture at once.
		task.Progress(jobs.Progress{Done: int64(done), Total: int64(max(total, done)), Note: "Fetching " + plural(len(read), "picture")})
		t.opts.Library.FetchFirstSamples(ctx, read)
		if ctx.Err() != nil {
			stopped = context.Cause(ctx)
		}
	}
	text := n.text(site)
	switch {
	case moved != "":
		text = "Stopped: the Civitai site was changed to " + moved + ". " + text + " The rest can be refreshed from " + moved + " in Settings › Accounts."
	case stopped != nil:
		text = "Stopped. " + text + " The rest can still be refreshed in Settings › Accounts."
	}
	if _, err := t.opts.Jobs.AddActivity(context.Background(), "civitai.again", text, jobs.Ref{"job": task.ID()}); err != nil {
		t.log.Warn("couldn't add reading again to the activity list", "err", err)
	}
	return stopped
}

// fileAgain is the first file reading again from site looks up, of id
// past after; nil for none.
func (t *Tend) fileAgain(ctx context.Context, site string, after int64) (*library.Unknown, error) {
	for {
		var id int64
		err := t.db.Read().QueryRowContext(ctx, `SELECT m.id FROM `+filesAgainSQL+` AND m.id > ?2 ORDER BY m.id LIMIT 1`, site, after).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		list, err := t.opts.Library.Unknowns(ctx, library.Selection{IDs: []int64{id}})
		if err != nil || len(list) == 1 {
			return first(list), err
		}
		after = id // identified or gone since: the next one
	}
}

// againModel is a model reading again reads: its id, name, and the identity
// of its file, or of the page's file it is linked to by hand.
type againModel struct {
	id             int64
	name, identity string
}

// modelAgain is the first model reading again from site reads, of id past
// after; nil for none.
func (t *Tend) modelAgain(ctx context.Context, site string, after int64) (*againModel, error) {
	var m againModel
	err := t.db.Read().QueryRowContext(ctx, `SELECT m.id, m.name, coalesce(m.identity, m.linked) FROM `+modelsAgainSQL+`
		AND m.id > ?2 ORDER BY m.id LIMIT 1`, site, after).Scan(&m.id, &m.name, &m.identity)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &m, err
}

// readModel asks Civitai for a model's version and file as they are now on
// the site in settings, and fills the model in with what it says: why says
// why it wasn't, and an error is a site that didn't answer. Where the site
// has no such version or file, or offers it only to use on its own site,
// the refusal lasts: it is kept, with the identity asked for, and the model
// isn't asked for again of that site while it is that file. Any other (a 403, a block, a file changed here) is asked again.
func (t *Tend) readModel(ctx context.Context, m *againModel) (why string, lasting bool, err error) {
	s, err := t.opts.Sources.Named(source.Civitai)
	if err != nil {
		return "", false, err
	}
	site := t.site()
	keep := func(why string) (string, bool, error) {
		return why, true, t.db.Write(context.WithoutCancel(ctx), func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `INSERT INTO tend_reread (model_id, site, asked_ms, identity) SELECT ?1, ?2, ?3, ?4
				WHERE EXISTS (SELECT 1 FROM models WHERE id = ?1)
				ON CONFLICT (model_id) DO UPDATE SET site = excluded.site, asked_ms = excluded.asked_ms, identity = excluded.identity`,
				m.id, site, time.Now().UnixMilli(), m.identity)
			return err
		})
	}
	r, err := s.Resolve(ctx, source.IdentityLink(m.identity))
	switch {
	case apperr.Is(err, source.CodeGone), apperr.Is(err, source.CodeSiteOnly):
		return keep(apperr.Said(apperr.From(err).Message))
	case err != nil:
		return "", false, err
	}
	i := slices.IndexFunc(r.Files, func(f source.File) bool { return f.Identity == m.identity })
	if i < 0 {
		return keep("the version on the site no longer has that file")
	}
	info := t.opts.Settings != nil && t.opts.Settings().Sidecars.CivitaiInfo
	why, err = t.opts.Library.ReadAgain(ctx, m.id, source.Known{Resolved: r, File: r.Files[i]}, info)
	return why, false, err
}

// again counts what reading again did.
type again struct {
	files, identified, unlooked int // files looked up again; of them, identified; and those that couldn't be
	models, refused, unread     int // models read again; those the site has no such file for, kept; and those not read, asked again
}

// text says what reading again from site did.
func (n again) text(site string) string {
	var parts []string
	if n.models > 0 {
		parts = append(parts, "the details and pictures of "+plural(n.models, "model"))
	}
	if n.files > 0 {
		p := plural(n.files, "file") + " looked up again"
		if n.identified > 0 {
			p += fmt.Sprintf(", %s identified", count(n.identified))
		}
		parts = append(parts, p)
	}
	var b strings.Builder
	switch {
	case len(parts) > 0:
		b.WriteString("Refreshed from " + site + ": " + strings.Join(parts, "; ") + ".")
	case n.refused+n.unread+n.unlooked > 0:
		b.WriteString("Nothing was refreshed from " + site + ".")
	default:
		b.WriteString("Nothing needed refreshing from " + site + ".")
	}
	// what a count of models does, in its number
	of := func(n int, one, many string) string {
		if n == 1 {
			return one
		}
		return many
	}
	if n.refused > 0 {
		fmt.Fprintf(&b, " %s doesn't have the file for %s, or offers it only for use on its site; %s.", site, plural(n.refused, "model"),
			of(n.refused, "that model keeps its current details and won't be asked for again", "those models keep their current details and won't be asked for again"))
	}
	if n.unread > 0 {
		fmt.Fprintf(&b, " %s couldn't be refreshed: %s didn't respond, or the file changed here; %s.", plural(n.unread, "model"), site,
			of(n.unread, "that model keeps its current details and can be refreshed later", "those models keep their current details and can be refreshed later"))
	}
	if n.unlooked > 0 {
		fmt.Fprintf(&b, " %s couldn't be looked up: the service didn't respond, or the file changed.", plural(n.unlooked, "file"))
	}
	return b.String()
}
