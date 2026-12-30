package tend

// Updates (docs/spec.md, § 7 "Updates"): a network job asks each model's
// service whether there is a newer version, and the library keeps what it
// found. Civitai is asked about a hundred models in one request: a newer
// version is one for the same base model with a higher version number, and a
// version it no longer lists is gone. A Hugging Face file is asked again on
// its branch: another SHA256 is newer, and a file no longer there is gone.
// Skipping a version skips the older ones too. The Updates list holds the
// models behind or gone; its fixes queue the newer version where the model
// is, skip it, or keep a gone one off the list.

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/queue"
	"github.com/doatech/modelgrimoire/internal/source"
)

// Updates is the list of models with a newer version, or gone from their
// service.
const Updates = "updates"

// Updates' reasons.
const (
	ReasonUpdate = "update"
	ReasonGone   = "gone"
)

var updateReasons = []string{ReasonUpdate, ReasonGone}

// civitaiVersions is what an update check asks of Civitai.
type civitaiVersions interface {
	Versions(ctx context.Context, models []int64) (map[int64][]source.ModelVersion, error)
	ModelOf(ctx context.Context, version int64) (int64, error)
}

// batchModels is how many Civitai models one request asks about.
const batchModels = 100

var errNoChecks = apperr.New(apperr.Conflict, "Updates can't be checked here.")

// CheckUpdates queues a network job that checks the models a selection names
// for updates, and answers it. A query that can't be read is refused with its
// *query.Error.
func (t *Tend) CheckUpdates(ctx context.Context, sel library.Selection, byPerson bool) (jobs.Job, error) {
	if t.opts.Jobs == nil || t.opts.Sources == nil {
		return jobs.Job{}, errNoChecks
	}
	models, err := t.opts.Library.Updatable(ctx, sel)
	if err != nil {
		return jobs.Job{}, err
	}
	ids := make([]int64, len(models))
	for i, m := range models {
		ids[i] = m.ID
	}
	title := "Checking " + plural(len(ids), "model") + " for updates"
	if len(ids) == 1 {
		title = "Checking " + models[0].Name + " for updates"
	}
	lead := ""
	if !byPerson {
		lead = "Daily update check: "
	}
	return t.opts.Jobs.Add(ctx, jobs.Spec{Kind: "update-check", Lane: jobs.Network, Title: title, ByPerson: byPerson},
		func(ctx context.Context, task *jobs.Task) error {
			if !byPerson {
				t.ran(context.WithoutCancel(ctx), RuleUpdates)
			}
			return t.checkUpdates(ctx, task, ids, lead)
		})
}

// checkUpdates asks about each model as it is when the job runs, writes what
// it found, and says so in Activity after lead, whatever it found.
func (t *Tend) checkUpdates(ctx context.Context, task *jobs.Task, ids []int64, lead string) error {
	// The entry's ref says how many have a newer version, so the page marks
	// it as news without reading its sentence.
	say := func(text string, updates int) {
		if _, err := t.opts.Jobs.AddActivity(context.Background(), "updates.checked", text, jobs.Ref{"job": task.ID(), "updates": int64(updates)}); err != nil {
			t.log.Warn("couldn't add an update check to the activity list", "err", err)
		}
	}
	var models []library.Updatable
	if len(ids) > 0 {
		var err error
		if models, err = t.opts.Library.Updatable(ctx, library.Selection{IDs: ids}); err != nil {
			if ctx.Err() != nil {
				say("Stopped. "+led(lead, "Nothing was checked."), 0)
				return context.Cause(ctx)
			}
			say(led(lead, "The check couldn't run: "+strings.TrimSuffix(apperr.Said(apperr.From(err).Message), ".")+"."), 0)
			return err
		}
	}
	var (
		found   []library.Checked
		failed  int
		stopped error
		done    int
	)
	progress := func() { task.Progress(jobs.Progress{Done: int64(done), Total: int64(len(models))}) }
	civitai, _ := t.civitai()
	byModel := map[int64][]library.Updatable{}
	var repos []library.Updatable
	for _, u := range models {
		switch {
		case u.Service == source.HuggingFace:
			repos = append(repos, u)
		case civitai == nil:
			failed++
		default:
			byModel[u.Model] = append(byModel[u.Model], u)
		}
	}
	// A file whose description doesn't name its Civitai model is asked
	// about by its version first.
	if unknown := byModel[0]; len(unknown) > 0 {
		delete(byModel, 0)
		for _, u := range unknown {
			if stopped = task.GiveWay(ctx); stopped != nil {
				break
			}
			m, err := civitai.ModelOf(ctx, u.Version)
			switch {
			case apperr.Is(err, source.CodeGone):
				found = append(found, library.Checked{ID: u.ID, Identity: u.Identity, State: ReasonGone})
				done++
			case err != nil:
				if ctx.Err() != nil {
					stopped = context.Cause(ctx)
					break
				}
				t.log.Info("couldn't ask Civitai which model a version is of", "model", u.ID, "err", err)
				failed++
			default:
				byModel[m] = append(byModel[m], u)
			}
			progress()
			if stopped != nil {
				break
			}
		}
	}
	keys := slices.Sorted(maps.Keys(byModel))
	for i := 0; i < len(keys) && stopped == nil; i += batchModels {
		if stopped = task.GiveWay(ctx); stopped != nil {
			break
		}
		batch := keys[i:min(i+batchModels, len(keys))]
		versions, err := civitai.Versions(ctx, batch)
		for _, m := range batch {
			for _, u := range byModel[m] {
				done++
				if err != nil {
					failed++
					continue
				}
				list, listed := versions[m]
				found = append(found, civitaiFinding(u, list, listed))
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				stopped = context.Cause(ctx)
				break
			}
			t.log.Info("couldn't ask Civitai about models' versions", "err", err)
		}
		progress()
	}
	for _, u := range repos {
		if stopped != nil {
			break
		}
		if stopped = task.GiveWay(ctx); stopped != nil {
			break
		}
		c, ok := t.repoFinding(ctx, u)
		done++
		switch {
		case ok:
			found = append(found, c)
		case ctx.Err() != nil:
			stopped = context.Cause(ctx)
		default:
			failed++
		}
		progress()
	}
	// What was found holds, stopped or not.
	err := t.opts.Library.SetChecked(context.WithoutCancel(ctx), found)
	t.changed(Updates)
	text := led(lead, checkedText(len(ids), found, failed))
	if stopped != nil {
		text = "Stopped. " + text
	}
	updates := 0
	for _, c := range found {
		if c.State == ReasonUpdate {
			updates++
		}
	}
	say(text, updates)
	return cmp.Or(stopped, err)
}

// led puts lead ("Daily update check: ") before a sentence, which then
// goes on from it in lower case.
func led(lead, text string) string {
	if lead == "" || text == "" {
		return text
	}
	return lead + strings.ToLower(text[:1]) + text[1:]
}

// civitai is the Civitai service, as update checks ask it.
func (t *Tend) civitai() (civitaiVersions, error) {
	s, err := t.opts.Sources.Named(source.Civitai)
	if err != nil {
		return nil, err
	}
	c, ok := s.(civitaiVersions)
	if !ok {
		return nil, errNoChecks
	}
	return c, nil
}

// civitaiFinding says whether a Civitai version is behind the versions its
// model has now (list; listed false when Civitai no longer lists the model):
// a version for the same base model with a higher number, past the one
// skipped. An unnumbered version is never behind.
func civitaiFinding(u library.Updatable, list []source.ModelVersion, listed bool) library.Checked {
	c := library.Checked{ID: u.ID, Identity: u.Identity}
	i := slices.IndexFunc(list, func(v source.ModelVersion) bool { return v.ID == u.Version })
	if !listed || i < 0 {
		c.State = ReasonGone
		return c
	}
	mine := list[i]
	n, ok := library.VersionNumber(mine.Name)
	if !ok && u.VersionNum != nil {
		n, ok = *u.VersionNum, true
	}
	if !ok {
		return c
	}
	var newest *source.ModelVersion
	var best float64
	for _, v := range list {
		vn, ok := library.VersionNumber(v.Name)
		if !ok || vn <= n || !strings.EqualFold(v.Base, mine.Base) || u.Skip != nil && u.Skip.Number != nil && vn <= *u.Skip.Number {
			continue
		}
		if newest == nil || vn > best {
			newest, best = &v, vn
		}
	}
	if newest != nil {
		c.State, c.To = ReasonUpdate, &library.UpdateTo{Link: newest.Link, Name: newest.Name, Number: &best}
	}
	return c
}

// commit is a revision that is a commit, whose files never change.
var commit = regexp.MustCompile(`^[0-9a-f]{40}$`)

// repoFinding asks Hugging Face about a file on its branch: another SHA256
// (but the one skipped) is newer, and a file no longer there is gone. ok is
// false when it couldn't tell.
func (t *Tend) repoFinding(ctx context.Context, u library.Updatable) (library.Checked, bool) {
	c := library.Checked{ID: u.ID, Identity: u.Identity}
	if commit.MatchString(u.Revision) {
		return c, true
	}
	s, err := t.opts.Sources.Named(source.HuggingFace)
	if err != nil {
		return c, false
	}
	link := source.HuggingFaceFile(u.RepoType, u.Repo, u.Revision, u.Path)
	f, err := s.Probe(ctx, link)
	switch {
	case apperr.Is(err, source.CodeGone), apperr.Is(err, source.CodeNoRepo):
		c.State = ReasonGone
		return c, true
	case err != nil:
		t.log.Info("couldn't ask Hugging Face about a file", "model", u.ID, "err", err)
		return c, false
	case f.SHA256 == "" || u.SHA256 == "":
		return c, false // nothing to compare: a small file, or one not hashed yet
	case f.SHA256 == u.SHA256 || u.Skip != nil && u.Skip.SHA256 == f.SHA256:
		return c, true
	}
	c.State, c.To = ReasonUpdate, &library.UpdateTo{Link: link, SHA256: f.SHA256}
	return c, true
}

// checkedText says what an update check found.
func checkedText(asked int, found []library.Checked, failed int) string {
	if asked == 0 {
		return "No model could be checked, as none comes from Civitai or Hugging Face."
	}
	var updates, gone int
	for _, c := range found {
		switch c.State {
		case ReasonUpdate:
			updates++
		case ReasonGone:
			gone++
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Checked %s for updates", plural(len(found), "model"))
	switch {
	case len(found) == 0:
	case updates == 0 && gone == 0:
		b.WriteString(": all are up to date")
	default:
		var parts []string
		if updates > 0 {
			parts = append(parts, fmt.Sprintf("%s %s a newer version", count(updates), map[bool]string{true: "has", false: "have"}[updates == 1]))
		}
		if gone > 0 {
			parts = append(parts, fmt.Sprintf("%s %s no longer available on %s service", count(gone), map[bool]string{true: "is", false: "are"}[gone == 1],
				map[bool]string{true: "its", false: "their"}[gone == 1]))
		}
		b.WriteString(": " + strings.Join(parts, ", "))
	}
	b.WriteString(".")
	if failed > 0 {
		fmt.Fprintf(&b, " %s couldn't be checked: the service didn't respond, or the file isn't hashed yet.", plural(failed, "model"))
	}
	return b.String()
}

type updates struct{ t *Tend }

// behind is what the Updates list holds of models, read through the partial
// index on update_state.
var behind = `update_state != '' AND state = 'present' AND ` + notKept(Updates, "models.id")

func (updates) kind() string      { return Updates }
func (updates) ofModels() bool    { return true }
func (updates) reasons() []string { return updateReasons }

func (u updates) count(ctx context.Context, p *places) (Count, error) {
	rows, err := u.t.db.Read().QueryContext(ctx, `SELECT update_state, count(*) FROM models
		WHERE `+behind+` AND update_state IN ('update', 'gone') GROUP BY 1`)
	if err != nil {
		return Count{}, err
	}
	defer rows.Close()
	by := map[string]ReasonCount{}
	for rows.Next() {
		var r string
		var n int
		if err := rows.Scan(&r, &n); err != nil {
			return Count{}, err
		}
		by[r] = ReasonCount{Count: n}
	}
	if err := rows.Err(); err != nil {
		return Count{}, err
	}
	c := counted(u, by)
	// The models library.Updatable would hand a check by their file's
	// identity, counted in models_repo's index alone (every model from a
	// service is in it, present or missing), the missing ones, few, taken
	// off through theirs: never a walk over the library.
	err = u.t.db.Read().QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM models INDEXED BY models_repo WHERE json_extract(identity, '$.service') IN ('civitai', 'huggingface'))
		- (SELECT count(*) FROM models INDEXED BY models_missing WHERE state = 'missing' AND json_extract(identity, '$.service') IN ('civitai', 'huggingface'))`).Scan(&c.Checkable)
	return c, err
}

// updated is a model on the Updates list.
type updated struct {
	id                        int64
	name, root, dir, state    string
	version, service, release string
	linked                    bool // to its page by hand: the update is the page's, not its file's
	to                        *library.UpdateTo
}

const updatedColumns = `id, name, root_id, dir, update_state, version_name,
	coalesce(json_extract(coalesce(identity, linked), '$.service'), ''),
	coalesce(json_extract(identity, '$.revision'), ''), identity IS NULL AND linked IS NOT NULL, coalesce(update_to, '')`

func scanUpdated(row interface{ Scan(...any) error }) (updated, error) {
	var m updated
	var to string
	err := row.Scan(&m.id, &m.name, &m.root, &m.dir, &m.state, &m.version, &m.service, &m.release, &m.linked, &to)
	m.dir = strings.TrimSuffix(m.dir, "/")
	if to != "" {
		var t library.UpdateTo
		if json.Unmarshal([]byte(to), &t) == nil && t.Link != "" {
			m.to = &t
		}
	}
	return m, err
}

// serviceName says a service's name.
func serviceName(s string) string {
	switch s {
	case source.Civitai:
		return "Civitai"
	case source.HuggingFace:
		return "Hugging Face"
	case source.ModelScope:
		return "ModelScope"
	}
	return s
}

// newerName says a newer version, within a sentence: its name, or the newer
// file of the same name.
func (m updated) newerName() string {
	if m.to == nil || m.to.Name == "" {
		return "the newer file"
	}
	return m.to.Name
}

// upperNewer is newerName starting a sentence: a version's name as it is.
func (m updated) upperNewer() string {
	if m.to == nil || m.to.Name == "" {
		return "The newer file"
	}
	return m.to.Name
}

func (m updated) item(p *places) Item {
	it := Item{ID: m.id, Kind: Updates, Reason: m.state, Name: m.name, Folder: &library.Folder{Root: m.root, Path: m.dir},
		Place: p.in(m.root, m.dir), Fixes: []string{"keep"}}
	if m.state == ReasonUpdate && m.to != nil {
		it.Newer = m.to.Name
	}
	switch {
	case m.state == ReasonUpdate && m.service == source.HuggingFace:
		it.Why = fmt.Sprintf("A newer file with the same name is on Hugging Face, on the %s branch.", m.release)
		it.Fixes = []string{"update", "skip"}
	case m.state == ReasonUpdate && m.linked:
		it.Why = fmt.Sprintf("%s is available on %s: a newer version of the page this model is linked to manually.", m.upperNewer(), serviceName(m.service))
		it.Note = "linked to " + cmp.Or(m.version, "its page")
		it.Fixes = []string{"update", "skip"}
	case m.state == ReasonUpdate:
		it.Why = fmt.Sprintf("%s is available on %s.", m.upperNewer(), serviceName(m.service))
		it.Note = cmp.Or(m.version, "this version") + " in the library"
		it.Fixes = []string{"update", "skip"}
	case m.linked:
		it.Why = fmt.Sprintf("%s no longer lists the version this model is linked to manually.", serviceName(m.service))
	case m.service == source.HuggingFace:
		it.Why = fmt.Sprintf("Hugging Face no longer has this file on the %s branch, or the repository is now private.", m.release)
	default:
		it.Why = fmt.Sprintf("%s no longer lists this version.", serviceName(m.service))
	}
	return it
}

func (u updates) window(ctx context.Context, p *places, reason string, offset, limit int) ([]Item, int, error) {
	where := behind + ` AND update_state IN ('update', 'gone')`
	args := []any{}
	if reason != "" {
		where, args = behind+` AND update_state = ?`, []any{reason}
	}
	db := u.t.db.Read()
	var total int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM models WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := db.QueryContext(ctx, `SELECT `+updatedColumns+` FROM models WHERE `+where+`
		ORDER BY name COLLATE NOCASE, id LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Item
	for rows.Next() {
		m, err := scanUpdated(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, m.item(p))
	}
	return out, total, rows.Err()
}

func (u updates) keys(ctx context.Context, p *places, ids []int64) (map[int64]string, error) {
	return readKeys(ctx, u.t.db, `SELECT id, CAST(id AS TEXT) FROM models WHERE `+behind+` AND update_state IN ('update', 'gone')
		AND id IN (SELECT value FROM json_each(?))`, ids)
}

// read reads a model on the list as it is now, nil when it isn't on it.
func (u updates) read(ctx context.Context, id int64) (*updated, error) {
	m, err := scanUpdated(u.t.db.Read().QueryRowContext(ctx, `SELECT `+updatedColumns+` FROM models
		WHERE id = ? AND `+behind+` AND update_state IN ('update', 'gone')`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &m, err
}

func (u updates) plan(ctx context.Context, p *places, id int64, fix, _ string) (Step, string, error) {
	if !slices.Contains([]string{"update", "skip", "keep"}, fix) {
		return Step{}, "", apperr.Invalidf("items", "Updates' fixes are update, skip and keep.")
	}
	m, err := u.read(ctx, id)
	if err != nil {
		return Step{}, "", err
	}
	if m == nil {
		return Step{}, offList, nil
	}
	if !slices.Contains(m.item(p).Fixes, fix) {
		why := "that fix isn't offered for it" // never "": an empty reason would plan a step with nothing to run
		switch fix {
		case "update":
			why = "it has no newer version to download"
		case "skip":
			why = "it has no newer version to skip"
		}
		return Step{Name: m.name}, why, nil
	}
	if fix == "keep" {
		return keepStep(u.t, Updates, m.name, strconv.FormatInt(id, 10)), "", nil
	}
	to := *m.to
	sum := fmt.Sprintf("%d\x00%s\x00%s", id, to.Link, to.SHA256)
	if fix == "skip" {
		step := Step{Op: "skip", Name: m.name, Title: fmt.Sprintf("Skip %s of %s", m.newerName(), m.name), Files: []File{}, sum: sum,
			Checks: []Check{{Check: "newer", Text: "This version is still the update the last check found."},
				{Check: "older", Text: "Older versions are skipped too; a later version shows as an update again."}}}
		step.run = func(ctx context.Context, _ *jobs.Task) (string, error) {
			err := u.t.opts.Library.SkipUpdate(ctx, id, to)
			if apperr.Is(err, apperr.Conflict) {
				return "the update changed since the plan was made", nil
			}
			return "", err
		}
		return step, "", nil
	}
	step := Step{Op: "update", Name: m.name, Title: fmt.Sprintf("Download %s of %s", m.newerName(), m.name), Files: []File{}, sum: sum,
		Checks: []Check{{Check: "newer", Text: "This version is still the update the last check found."},
			{Check: "placed", Text: "It is downloaded, then placed beside the version you have."},
			{Check: "kept", Text: "The version you have stays until you remove it; Reclaimable space lists it as an older version."}}}
	if m.linked {
		step.Title = fmt.Sprintf("Download %s of the page %s is linked to", m.newerName(), m.name)
		step.Checks = []Check{{Check: "newer", Text: "This version is still the update the last check found for the page this model is linked to manually."},
			{Check: "placed", Text: "It is downloaded, then placed beside your file under its own name; no file is overwritten."},
			{Check: "kept", Text: "Your file stays as it is and stays linked to the page; it is a different file and is never replaced."}}
	}
	step.run = func(ctx context.Context, _ *jobs.Task) (string, error) {
		_, why, err := u.t.queueUpdate(ctx, id, to)
		return why, err
	}
	return step, "", nil
}

// Update queues the newer version of a model its last update check found,
// as a model's Download of its update does, and answers how many files it queued.
func (t *Tend) Update(ctx context.Context, id int64) (int, error) {
	to, err := t.opts.Library.UpdateOf(ctx, id)
	if err != nil {
		return 0, err
	}
	if to == nil {
		return 0, apperr.New(apperr.Conflict, "That model has no update to download now.")
	}
	n, why, err := t.queueUpdate(ctx, id, *to)
	if err == nil && why != "" {
		err = apperr.New(apperr.Conflict, "The update wasn't queued: "+why+".")
	}
	return n, err
}

// SkipUpdate skips the newer version of a model its last update check found.
func (t *Tend) SkipUpdate(ctx context.Context, id int64) error {
	to, err := t.opts.Library.UpdateOf(ctx, id)
	if err != nil {
		return err
	}
	if to == nil {
		return apperr.New(apperr.Conflict, "That model has no update to skip now.")
	}
	if err := t.opts.Library.SkipUpdate(ctx, id, *to); err != nil {
		return err
	}
	t.changed(Updates)
	return nil
}

// queueUpdate looks the newer version up and queues its files as the link
// ticks them, each placed as a download is (beside the model's other
// version, by placement's own rule), or waiting for the person where
// placement isn't sure. It answers how many it queued, or why none.
func (t *Tend) queueUpdate(ctx context.Context, id int64, to library.UpdateTo) (int, string, error) {
	now, err := t.opts.Library.UpdateOf(ctx, id)
	if err != nil {
		return 0, "", err
	}
	if now == nil || now.Link != to.Link || now.SHA256 != to.SHA256 {
		return 0, "the update changed since the plan was made", nil
	}
	if t.opts.Queue == nil {
		return 0, "", errNoChecks
	}
	res, why, err := t.opts.Queue.LookUp(ctx, to.Link)
	if err != nil {
		return 0, "", err
	}
	if why != "" {
		return 0, "the newer version's page couldn't be read: " + why, nil
	}
	n := 0
	for i, f := range res.Files {
		if !f.Picked || f.Refused != nil {
			continue
		}
		var dest *queue.Folder
		if f.Confident && len(f.Folders) > 0 {
			dest = &f.Folders[0].Folder
		}
		if why, err := t.opts.Queue.TryAdd(ctx, res.ID, queue.Pick{File: i, Dest: dest}); err != nil || why != "" {
			return n, why, err
		}
		n++
	}
	if n == 0 {
		return 0, "the newer version has no file to download", nil
	}
	return n, "", nil
}
