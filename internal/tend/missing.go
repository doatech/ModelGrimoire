package tend

// Missing models (docs/spec.md, § 7 "Missing"): the models whose file a scan
// didn't find, each with a file that may be it (relink), its service to
// fetch it again (download), or nothing but to forget it. The library finds
// the files and changes the rows; Tend lists them and plans the fixes.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/queue"
	"github.com/doatech/modelgrimoire/internal/source"
)

// Missing is the list of models whose file isn't where it was.
const Missing = "missing"

// Missing's reasons: a file that may be it, a source to fetch it again, or
// neither.
const (
	ReasonFound  = "found"
	ReasonSource = "source"
	ReasonLost   = "lost"
)

var missingReasons = []string{ReasonFound, ReasonSource, ReasonLost}

type missing struct{ t *Tend }

// lost is a missing model as the list reads it.
type lost struct {
	id                    int64
	name, root, dir, link string
	service               string
	// page fetches the file of the page a model was linked to by hand, a
	// different file from the one that was here, named pageFile there
	// ("" when nothing kept its name): never fetched as the model's own.
	page, pageFile string
	mayBe          bool               // a present model may be it
	found          *library.Candidate // which, worked out for those shown
}

func (l lost) reason() string {
	switch {
	case l.mayBe:
		return ReasonFound
	case l.link != "":
		return ReasonSource
	}
	return ReasonLost
}

func (l lost) fixes() []string {
	var out []string
	if l.mayBe {
		out = append(out, "relink")
	}
	if l.link != "" {
		out = append(out, "download")
	}
	out = append(out, "forget", "keep")
	if l.page != "" {
		// Last, so it is never the fix suggested: the person picks it.
		out = append(out, "download-page")
	}
	return out
}

// theirFile names the file of the page a model was linked to by hand,
// within a sentence.
func (l lost) theirFile() string {
	if l.pageFile == "" {
		return "the file on its page"
	}
	return source.Label(l.pageFile)
}

// foundBy says how a file that may be a missing model's was found.
var foundBy = map[string]string{"hash": "the same SHA256", "fingerprint": "the same bytes (compared by fingerprint)", "name": "the same name and size"}

func (l lost) item(p *places) Item {
	it := Item{ID: l.id, Kind: Missing, Reason: l.reason(), Name: l.name, Folder: &library.Folder{Root: l.root, Path: l.dir},
		Place: p.in(l.root, l.dir), Fixes: l.fixes()}
	// The list is of files that aren't there: a row says only what may fix
	// it, and the file found, where it is and how it matches. One whose
	// source is unknown says nothing: its group's head says it.
	switch {
	case l.found != nil:
		it.Note = map[string]string{"hash": "hash matches", "fingerprint": "fingerprint matches", "name": "name and size match"}[l.found.By]
		it.Why = fmt.Sprintf("Found as %s in %s (%s)", l.found.Name, p.in(l.found.Folder.Root, l.found.Folder.Path), it.Note)
	case l.link != "":
		it.Why = fmt.Sprintf("%s can download it again", serviceName(l.service))
	case l.page != "":
		it.Why = fmt.Sprintf("Linked manually to a page on %s with a different file", serviceName(l.service))
	}
	return it
}

// read reads missing models, by a condition on models m, with what may fix
// each but which file may be it: found works that out for those shown.
func (m missing) read(ctx context.Context, where string, args ...any) ([]lost, error) {
	m.t.mu.Lock()
	may := m.t.mayBe
	m.t.mu.Unlock()
	if may == nil {
		var err error
		if may, err = m.mayBeFound(ctx); err != nil {
			return nil, err
		}
	}
	rows, err := m.t.db.Read().QueryContext(ctx, `SELECT m.id, m.name, m.root_id, m.dir, coalesce(m.identity, ''),
		coalesce(json_extract(coalesce(m.identity, m.linked), '$.service'), ''), coalesce(m.linked, ''), m.linked_file
		FROM models m INDEXED BY models_missing
		WHERE m.state = 'missing' AND m.offloaded_ms IS NULL AND `+notKept(Missing, "m.id")+`
		AND `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []lost
	for rows.Next() {
		var l lost
		var identity, linked string
		if err := rows.Scan(&l.id, &l.name, &l.root, &l.dir, &identity, &l.service, &linked, &l.pageFile); err != nil {
			return nil, err
		}
		l.dir = strings.TrimSuffix(l.dir, "/")
		switch {
		case identity != "":
			l.link = source.IdentityLink(identity)
		case linked != "":
			l.page = source.IdentityLink(linked)
		}
		l.mayBe = may[l.id]
		out = append(out, l)
	}
	return out, rows.Err()
}

// mayBeFound are the missing models a present one may be. It probes three
// indexes a model, too slow for a read with thousands missing (a folder
// renamed outside the app): Run works it out after the models change, as
// it does the Space list, and a read before that works it out itself.
func (m missing) mayBeFound(ctx context.Context) (map[int64]bool, error) {
	rows, err := m.t.db.Read().QueryContext(ctx, `SELECT m.id FROM models m INDEXED BY models_missing
		WHERE m.state = 'missing' AND `+library.MayBeFoundSQL)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// refreshMissing works Missing's reasons out as the models are now, and
// reports whether they changed: Run's.
func (t *Tend) refreshMissing(ctx context.Context) (bool, error) {
	may, err := missing{t}.mayBeFound(ctx)
	if err != nil {
		return false, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	changed := t.mayBe != nil && !maps.Equal(t.mayBe, may)
	t.mayBe = may
	return changed, nil
}

// found works out the file that may be each one's.
func (m missing) found(ctx context.Context, list []lost) error {
	ids := make([]int64, len(list))
	for i, l := range list {
		ids[i] = l.id
	}
	found, err := m.t.opts.Library.Candidates(ctx, ids)
	if err != nil {
		return err
	}
	for i := range list {
		if c, ok := found[list[i].id]; ok {
			list[i].found = &c
		}
		list[i].mayBe = list[i].found != nil // as it is now
	}
	return nil
}

func (missing) kind() string      { return Missing }
func (missing) ofModels() bool    { return true }
func (missing) reasons() []string { return missingReasons }

func (m missing) count(ctx context.Context, p *places) (Count, error) {
	all, err := m.read(ctx, "1")
	if err != nil {
		return Count{}, err
	}
	by := map[string]ReasonCount{}
	for _, l := range all {
		rc := by[l.reason()]
		rc.Count++
		by[l.reason()] = rc
	}
	return counted(m, by), nil
}

func (m missing) window(ctx context.Context, p *places, reason string, offset, limit int) ([]Item, int, error) {
	// Read whole, through its index, then windowed: which file may be each
	// one's is worked out for the window's alone.
	all, err := m.read(ctx, "1 ORDER BY m.name COLLATE NOCASE, m.id")
	if err != nil {
		return nil, 0, err
	}
	if reason != "" {
		all = slices.DeleteFunc(all, func(l lost) bool { return l.reason() != reason })
	}
	shown := all[min(offset, len(all)):min(offset+limit, len(all))]
	if err := m.found(ctx, shown); err != nil {
		return nil, 0, err
	}
	var out []Item
	for _, l := range shown {
		out = append(out, l.item(p))
	}
	return out, len(all), nil
}

func (m missing) keys(ctx context.Context, p *places, ids []int64) (map[int64]string, error) {
	return readKeys(ctx, m.t.db, `SELECT m.id, CAST(m.id AS TEXT) FROM models m WHERE m.state = 'missing' AND m.offloaded_ms IS NULL
		AND `+notKept(Missing, "m.id")+`
		AND m.id IN (SELECT value FROM json_each(?))`, ids)
}

func (m missing) plan(ctx context.Context, p *places, id int64, fix, _ string) (Step, string, error) {
	if !slices.Contains([]string{"relink", "download", "download-page", "forget", "keep"}, fix) {
		return Step{}, "", apperr.Invalidf("items", "Missing's fixes are relink, download, download-page, forget and keep.")
	}
	list, err := m.read(ctx, "m.id = ?", id)
	if err == nil {
		err = m.found(ctx, list)
	}
	if err != nil {
		return Step{}, "", err
	}
	if len(list) == 0 {
		return Step{}, offList, nil
	}
	l := list[0]
	if fix == "download" && l.page != "" {
		// Download again is the file that was here, which no page has: it
		// says so first, and the page's file is fetched only when asked for
		// by its own fix.
		return Step{Name: l.name}, fmt.Sprintf("the file on the page it was linked to manually, %s, is a different file from %s, which was here. "+
			"To download that file instead, choose the Page’s file fix", l.theirFile(), l.name), nil
	}
	if !slices.Contains(l.fixes(), fix) {
		return Step{Name: l.name}, map[string]string{"relink": "no possible file for it is in the library",
			"download": "its source is unknown", "download-page": "it isn't linked manually to a page"}[fix], nil
	}
	place := p.in(l.root, l.dir)
	// "It" where the step's file line is the missing model; a relink's
	// is the file found, so there it is named.
	still := Check{Check: "missing", Text: fmt.Sprintf("It is still missing from %s.", place)}
	switch fix {
	case "keep":
		return keepStep(m.t, Missing, l.name, strconv.FormatInt(id, 10)), "", nil
	case "forget":
		step := Step{Op: "forget", Name: l.name, Title: "Forget " + l.name, Files: []File{}, sum: strconv.FormatInt(id, 10),
			Checks: []Check{still, {Check: "row", Text: "It is removed from the library with its note, marks and collections; its record on disk stays."}}}
		step.run = func(ctx context.Context, _ *jobs.Task) (string, error) { return m.t.opts.Library.Forget(ctx, id) }
		return step, "", nil
	case "relink":
		f := *l.found
		at := p.in(f.Folder.Root, f.Folder.Path)
		record, err := written(ctx, m.t, p, f.ID, false, at)
		if err != nil {
			return Step{}, "", err
		}
		still.Text = fmt.Sprintf("%s is still missing from %s.", l.name, place)
		step := Step{Op: "relink", Name: l.name, Title: fmt.Sprintf("Relink %s to %s in %s", l.name, f.Name, at),
			Files: append([]File{{Name: f.Name, Place: at, Role: "model", Size: f.Size, Does: "relink"}}, record...),
			Checks: []Check{still, {Check: "same", Text: fmt.Sprintf("It has %s, and came into the library after %s was last seen.", foundBy[f.By], l.name)},
				{Check: "merge", Text: fmt.Sprintf("Its note, marks and collections are merged into %s, the one model that stays.", l.name)}},
			sum: fmt.Sprintf("%d\x00%d\x00%s\x00%d", id, f.ID, f.By, f.Size)}
		step.run = func(ctx context.Context, _ *jobs.Task) (string, error) { return m.t.opts.Library.Relink(ctx, id, f.ID) }
		return step, "", nil
	}
	if fix == "download-page" {
		step := Step{Op: "download-page", Name: l.name, Title: fmt.Sprintf("Download %s, the file on the page %s was linked to", l.theirFile(), l.name),
			Files: []File{}, sum: id0(id, l.page),
			Checks: []Check{still,
				{Check: "other-file", Text: fmt.Sprintf("It is a different file from %s, which was here. The page was linked manually; %s never had the bytes of the file that was here.",
					l.name, serviceName(l.service))},
				{Check: "placed", Text: fmt.Sprintf("It is downloaded, then placed in %s under its own name; if that name is taken, the next free name is used, and no file is overwritten.", place)}}}
		step.run = func(ctx context.Context, _ *jobs.Task) (string, error) { return m.t.downloadPage(ctx, id, l.page) }
		return step, "", nil
	}
	step := Step{Op: "download", Name: l.name, Title: fmt.Sprintf("Download %s again", l.name), Files: []File{}, sum: id0(id, l.link),
		Checks: []Check{still, {Check: "source", Text: fmt.Sprintf("%s has the exact file this model was identified as.", serviceName(l.service))},
			{Check: "placed", Text: fmt.Sprintf("It is downloaded, then placed in %s, where its record is; if the name is taken there, the next free name is used.", place)}}}
	step.run = func(ctx context.Context, _ *jobs.Task) (string, error) { return m.t.downloadAgain(ctx, id) }
	return step, "", nil
}

func id0(id int64, link string) string { return strconv.FormatInt(id, 10) + "\x00" + link }

// downloadAgain queues a missing model's file from its source, to its folder
// under its own name: the download, once done, is the model again.
func (t *Tend) downloadAgain(ctx context.Context, id int64) (string, error) {
	var name, root, dir, identity string
	err := t.db.Read().QueryRowContext(ctx, `SELECT name, root_id, dir, coalesce(identity, '') FROM models
		WHERE id = ? AND state = 'missing'`, id).Scan(&name, &root, &dir, &identity)
	if errors.Is(err, sql.ErrNoRows) {
		return "it is no longer missing", nil
	}
	if err != nil {
		return "", err
	}
	link := source.IdentityLink(identity)
	if link == "" || t.opts.Queue == nil {
		return "its source is unknown", nil
	}
	return t.opts.Queue.AddAgain(ctx, link, identity, queue.Folder{Root: root, Path: strings.TrimSuffix(dir, "/")}, name)
}

// downloadPage queues the file of the page a missing model was linked to by
// hand (page, as the plan read it), to the model's folder under the file's
// own name, or the next free one where that is the model's: a different file
// from the one that was here, asked for as that, and a model of its own.
func (t *Tend) downloadPage(ctx context.Context, id int64, page string) (string, error) {
	var name, root, dir, linked string
	err := t.db.Read().QueryRowContext(ctx, `SELECT name, root_id, dir, coalesce(linked, '') FROM models
		WHERE id = ? AND state = 'missing'`, id).Scan(&name, &root, &dir, &linked)
	if errors.Is(err, sql.ErrNoRows) {
		return "it is no longer missing", nil
	}
	if err != nil {
		return "", err
	}
	if linked == "" || source.IdentityLink(linked) != page {
		return "it is no longer linked to that page", nil
	}
	if t.opts.Queue == nil {
		return "downloads can't be added here", nil
	}
	// Never under the missing model's own name, though it is free: a
	// download landing there would become that model's row.
	return t.opts.Queue.AddBeside(ctx, page, linked, queue.Folder{Root: root, Path: strings.TrimSuffix(dir, "/")}, name)
}

// BringBack queues a network job for the person that queues the files of
// the offloaded models ids from their sources, as Download again does: each,
// once downloaded, is its model again. Its Activity entry
// (models.brought, models.stayed when none was queued) says how many were
// queued, and why the others weren't.
func (t *Tend) BringBack(ctx context.Context, ids []int64) (jobs.Job, error) {
	if t.opts.Jobs == nil || t.opts.Queue == nil {
		return jobs.Job{}, apperr.New(apperr.Conflict, "Models can't be brought back here.")
	}
	if len(ids) == 0 {
		return jobs.Job{}, apperr.New(apperr.Conflict, "None of these models is offloaded.")
	}
	return t.opts.Jobs.Add(ctx, jobs.Spec{Kind: "bring-back", Lane: jobs.Network, Title: "Bringing back " + plural(len(ids), "model"), ByPerson: true},
		func(ctx context.Context, task *jobs.Task) error {
			queued, skipped, stopped := 0, []string{}, error(nil)
			for i, id := range ids {
				if err := task.GiveWay(ctx); err != nil {
					stopped = err
					break
				}
				task.Progress(jobs.Progress{Done: int64(i), Total: int64(len(ids))})
				name, why, err := t.bringBack(ctx, id)
				if err != nil {
					stopped = err
					break
				}
				switch {
				case name == "":
					// back already, or never offloaded: nothing to bring
				case why != "":
					skipped = append(skipped, name+", as "+why)
				default:
					queued++
				}
			}
			text := "Queued nothing to bring back."
			if queued > 0 {
				text = "Queued " + plural(queued, "model") + " to bring back."
			}
			if n := len(skipped); n > 0 {
				who := "1 wasn’t"
				if n > 1 {
					who = strconv.Itoa(n) + " weren’t"
				}
				text += " " + who + ": " + strings.Join(skipped[:min(3, n)], "; ")
				if n > 3 {
					text += fmt.Sprintf("; and %d more", n-3)
				}
				text += "."
			}
			if stopped != nil {
				text = "Stopped. " + text
			}
			kind := "models.brought"
			if queued == 0 {
				kind = "models.stayed"
			}
			if _, err := t.opts.Jobs.AddActivity(context.Background(), kind, text, jobs.Ref{"job": task.ID()}); err != nil {
				t.log.Warn("couldn't add bringing back to the activity list", "err", err)
			}
			return stopped
		})
}

// bringBack queues one offloaded model's file: its name, and why it wasn't
// queued; no name for a model that isn't offloaded now.
func (t *Tend) bringBack(ctx context.Context, id int64) (name, why string, err error) {
	var off bool
	err = t.db.Read().QueryRowContext(ctx, `SELECT name, offloaded_ms IS NOT NULL FROM models WHERE id = ? AND state = 'missing'`, id).Scan(&name, &off)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !off {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	why, err = t.downloadAgain(ctx, id)
	return name, why, err
}
