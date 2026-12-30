package library

// Offloading models (docs/spec.md, § 6 "Working with models"): a model whose
// file its source can give again has the file sent to the Recycle Bin, and
// keeps everything else: its row, the person's note, marks and collections,
// its record and the files beside it. The row is missing and offloaded until
// its file is back, downloaded again (Tidy up's Download again, which Bring
// back asks for), put back from the Recycle Bin or relinked.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/sidecar"
	"github.com/doatech/modelgrimoire/internal/source"
)

// OffloadPlan is what offloading models frees, for the person to see first.
type OffloadPlan struct {
	Models []OffloadModel `json:"models"`
	Count  int            `json:"count"` // the models whose files go
	Frees  int64          `json:"frees"` // their bytes, less those a hard link outside keeps
	// Confirm is what the offload needs: the plan as it is now.
	Confirm string `json:"confirm"`
}

// OffloadModel is a model an offload names: its file's size, or why it
// stays.
type OffloadModel struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Folder Folder `json:"folder"`
	Size   int64  `json:"size"`
	Stays  string `json:"stays,omitempty"`
}

// The services whose files a model offloaded is downloaded again from: a
// direct link's server may not have it tomorrow, and nothing says when.
var offloadSources = []string{source.Civitai, source.HuggingFace, source.ModelScope}

// offloadWhy is why model m, as one reads it with its files on disk d,
// can't be offloaded; "" when it can. gone says its service no longer
// lists it, as its last update check found. Its file must be the one a
// hash is held for (docs/conventions.md, "Rows and jobs").
func offloadWhy(m *known, d doomed, gone bool) string {
	switch {
	case m.state != "present":
		return "its file isn't there"
	case d.away:
		return awayWhy
	case m.shards > 1:
		return "it is a set of files, which isn't downloaded again as one"
	case m.linked != "":
		return "it is linked manually to a page, whose file isn't the one here"
	case m.identity == "":
		return "it isn't identified, so there is nowhere to download it again from"
	case !slices.Contains(offloadSources, m.source) || source.IdentityLink(m.identity) == "":
		return "it came from a direct link, which may not have it later"
	case gone:
		return "its service no longer lists it"
	case len(d.own) == 0:
		return "its file isn't there"
	}
	for _, f := range d.own {
		if f.link {
			return "its file is a link to a file elsewhere, so offloading it would free nothing"
		}
		if !f.trash {
			return "its drive has no Recycle Bin, and an offload never deletes for good"
		}
		// An identity names its service's file; only a hash held for the
		// file as it is on disk, its size and time as the plan read them,
		// says this is that file.
		if m.hashOf(f.size, f.mtime) == "" {
			return unprovenWhy
		}
	}
	return ""
}

// unprovenWhy is why an identified model stays when no hash is held for its
// file as it is, or another than its record keeps: Bring back would download
// its service's file, which this one may not be.
const unprovenWhy = "its file changed since it was identified, or was never hashed, so it may not be the file its service has"

// offloadStays is offloadWhy, and for a model that could go, whether the
// hash held for its file is the one its record keeps (recordedHash): a file
// hashed again to another isn't the one that was identified.
func (l *Library) offloadStays(roots []Root, m *known, d doomed, gone bool) string {
	if why := offloadWhy(m, d, gone); why != "" {
		return why
	}
	if kept := l.recordedHash(roots, m); kept != "" {
		for _, f := range d.own {
			if m.hashOf(f.size, f.mtime) != kept {
				return unprovenWhy
			}
		}
	}
	return ""
}

// recordedHash is the SHA256 our record of model m keeps for the file of its
// identity, as Identify or its download wrote it and a read again keeps it;
// "" when nothing says one: no record of ours where it would be, one that
// can't be read, one of another identity or of a page linked by hand.
func (l *Library) recordedHash(roots []Root, m *known) string {
	i := slices.IndexFunc(roots, func(r Root) bool { return r.ID == m.root })
	if i < 0 || m.identity == "" {
		return ""
	}
	at, err := l.recordAt(roots, filepath.Join(roots[i].Path, filepath.FromSlash(m.rel)))
	if err != nil {
		return ""
	}
	r, err := sidecar.ReadRecord(at)
	if err != nil {
		return ""
	}
	s := r.Source
	if s.LinkedBy != "" || !validHash(r.Integrity.SHA256) || source.RecordIdentity(s.Provider, s.URL, s.VersionID, s.FileID) != m.identity {
		return ""
	}
	return strings.ToLower(r.Integrity.SHA256)
}

// OffloadPreview says what offloading the models a selection names frees,
// which of them stay and why, and the value Offload needs.
func (l *Library) OffloadPreview(ctx context.Context, sel Selection) (OffloadPlan, error) {
	_, plan, err := l.offloading(ctx, sel)
	return plan, err
}

// offloading reads the models a selection names and their own files, as an
// offload would send them now; only those that can go are answered.
func (l *Library) offloading(ctx context.Context, sel Selection) ([]doomed, OffloadPlan, error) {
	where, args, err := sel.where()
	if err != nil {
		return nil, OffloadPlan{}, err
	}
	models, err := l.selected(ctx, where, args)
	if err != nil {
		return nil, OffloadPlan{}, err
	}
	gone := map[int64]bool{}
	rows, err := l.db.Read().QueryContext(ctx, `SELECT id FROM models WHERE update_state = 'gone' AND `+where, args...)
	if err != nil {
		return nil, OffloadPlan{}, err
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, OffloadPlan{}, err
		}
		gone[id] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, OffloadPlan{}, err
	}
	pv, err := l.previewing(ctx)
	if err != nil {
		return nil, OffloadPlan{}, err
	}
	plan := OffloadPlan{Models: []OffloadModel{}}
	var list []doomed
	var going []*known
	sum := sha256.New()
	for _, m := range models {
		d, _, _, ok := pv.one(m, "")
		if !ok {
			continue
		}
		d.beside = nil // everything beside it stays
		om := OffloadModel{ID: m.id, Name: m.name, Folder: Folder{Root: m.root, Path: path.Dir("/" + m.rel)[1:]}, Size: m.size,
			Stays: l.offloadStays(pv.roots, m, d, gone[m.id])}
		fmt.Fprintf(sum, "%d\x00%s\n", m.id, om.Stays)
		plan.Models = append(plan.Models, om)
		if om.Stays != "" {
			continue
		}
		for _, f := range d.own {
			fmt.Fprintf(sum, "%s\x00%d\x00%d\n", f.path, f.size, f.mtime)
		}
		plan.Count++
		list = append(list, d)
		going = append(going, m)
	}
	// What a hard link keeps is weighed against the models that go: one
	// that stays, selected or not, keeps its bytes.
	keepers, err := l.linkedNames(ctx, going, false)
	if err != nil {
		return nil, OffloadPlan{}, err
	}
	for _, m := range going {
		if keepers[m.id] == "" {
			plan.Frees += m.size
		}
	}
	io.WriteString(sum, "offload")
	plan.Confirm = hex.EncodeToString(sum.Sum(nil)[:16])
	return list, plan, nil
}

// Offload queues a disk job for the person that offloads the models a
// selection names, as the preview with confirm showed them. A plan that
// changed since is refused as stale, now or when the job starts.
func (l *Library) Offload(ctx context.Context, sel Selection, confirm string) (jobs.Job, error) {
	if l.opts.Jobs == nil {
		return jobs.Job{}, apperr.New(apperr.Conflict, "Models can't be offloaded here.")
	}
	_, plan, err := l.offloading(ctx, sel)
	if err != nil {
		return jobs.Job{}, err
	}
	if confirm == "" || confirm != plan.Confirm {
		return jobs.Job{}, errOffloadStale
	}
	if plan.Count == 0 {
		return jobs.Job{}, apperr.New(apperr.Conflict, "None of these models can be offloaded.")
	}
	title := fmt.Sprintf("Offloading %d models", plan.Count)
	if plan.Count == 1 {
		for _, m := range plan.Models {
			if m.Stays == "" {
				title = "Offloading " + m.Name
			}
		}
	}
	return l.opts.Jobs.Add(ctx, jobs.Spec{Kind: "offload", Lane: jobs.Disk, Title: title, ByPerson: true},
		func(ctx context.Context, t *jobs.Task) error {
			defer l.libraryChanged()
			list, plan, err := l.offloading(ctx, sel)
			if err == nil && plan.Confirm != confirm {
				err = errOffloadStale
			}
			if err != nil {
				if ctx.Err() != nil {
					l.sayOffloaded(t, 0, "Stopped. No model was offloaded.")
				}
				return err
			}
			return l.offloadAll(ctx, t, list)
		})
}

var errOffloadStale = apperr.New(apperr.Stale, "The models or their files changed since the preview. Review what will be offloaded, then offload again.")

// offloadAll sends each model's own files to the Recycle Bin, as a delete
// does (held and looked at first, kept whole when one changed or is open
// elsewhere), and marks its row offloaded; then says in Activity what went
// and what stayed.
func (l *Library) offloadAll(ctx context.Context, t *jobs.Task, list []doomed) error {
	var (
		done    int
		skipped []skip
		stopped error
		changed []int64
	)
	for i, d := range list {
		if err := t.GiveWay(ctx); err != nil {
			stopped = err
			break
		}
		t.Progress(jobs.Progress{Done: int64(i), Total: int64(len(list)), Note: d.m.name})
		why, err := l.offloadOne(ctx, d)
		if err != nil {
			stopped = err
			break
		}
		if why != "" {
			skipped = append(skipped, skip{d.m.name, why})
			continue
		}
		done++
		changed = append(changed, d.m.id)
	}
	if len(changed) > 0 {
		l.modelsWritten(changed, nil)
	}
	text := offloadedText(done, skipped)
	if stopped != nil {
		text = "Stopped. " + text
	}
	l.sayOffloaded(t, done, text)
	return stopped
}

// offloadOne offloads one model under its lock: its row read again and
// weighed again, as the job may have run long since its plan (an update
// check finding it gone, an unlink, its drive gone); then marked, its own files sent, and
// its row missing. The mark comes first, so a model whose file went before
// the app was stopped is found offloaded (recoverOffloads), not merely
// missing. It answers why it stays, "" when it went.
func (l *Library) offloadOne(ctx context.Context, d doomed) (string, error) {
	unlock, err := l.lockPersonal(ctx, d.m.id)
	if err != nil {
		return "", err
	}
	defer unlock()
	now, err := scanKnown(l.db.Read().QueryRowContext(ctx, knownByID, d.m.id))
	if errors.Is(err, sql.ErrNoRows) {
		return offloadChangedWhy, nil
	}
	if err != nil {
		return "", err
	}
	if now.root != d.m.root || now.rel != d.m.rel {
		return offloadChangedWhy, nil
	}
	var gone bool
	if err := l.db.Read().QueryRowContext(ctx, `SELECT update_state = 'gone' FROM models WHERE id = ?`, d.m.id).Scan(&gone); err != nil {
		return "", err
	}
	d.m = now
	// Its folder as it is now: on a drive gone since the plan, its file is
	// out of reach, not sent.
	if d.away, err = l.outOfReach(ctx, now); err != nil {
		return "", err
	}
	roots, err := l.Roots(ctx)
	if err != nil {
		return "", err
	}
	if why := l.offloadStays(roots, now, d, gone); why != "" {
		return why, nil
	}
	// From here its file may go: what is written after is written whatever
	// ctx says, or a model whose file is in the Recycle Bin would read as
	// present.
	wctx := context.WithoutCancel(ctx)
	write := func(q string, args ...any) error {
		return l.db.Write(wctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(wctx, q, args...)
			return err
		})
	}
	at := time.Now().UnixMilli()
	if err := write(`UPDATE models SET offloaded_ms = ? WHERE id = ? AND state = 'present'`, at, d.m.id); err != nil {
		return "", err
	}
	l.at(stepOffloadMarked)
	if why, _ := l.discard(d.own, nil, false); why != "" {
		if err := write(`UPDATE models SET offloaded_ms = NULL WHERE id = ? AND state = 'present'`, d.m.id); err != nil {
			return "", err
		}
		return offloadSaid(why), nil
	}
	l.at(stepOffloadSent)
	return "", write(`UPDATE models SET state = 'missing', offloaded_ms = ? WHERE id = ? AND root_id = ? AND rel_path = ?`,
		at, d.m.id, d.m.root, d.m.rel)
}

// offloadChangedWhy is why an offload leaves a file that isn't as its
// preview had it.
const offloadChangedWhy = "it changed after the offload was confirmed"

// offloadSaid is a reason the delete's steps give, said of an offload.
func offloadSaid(why string) string {
	why = strings.Replace(why, changedWhy, offloadChangedWhy, 1)
	return strings.Replace(why, "then delete it again", "then offload it again", 1)
}

// The steps of an offload, for the tests that stop it there.
const (
	stepOffloadMarked = "offload marked" // its row says offloaded; its file is there
	stepOffloadSent   = "offload sent"   // its file is in the Recycle Bin; its row is present
)

// recoverOffloads finishes or takes back the offloads the app was stopped
// in the middle of: a row still present whose mark is set is missing and
// offloaded when its file has gone, else no longer offloaded. One whose
// library folder can't be reached now waits for the next start.
func (l *Library) recoverOffloads(ctx context.Context) error {
	roots, err := l.Roots(ctx)
	if err != nil {
		return err
	}
	at := map[string]string{}
	for _, r := range roots {
		at[r.ID] = r.Path
	}
	rows, err := l.db.Read().QueryContext(ctx, `SELECT id, root_id, rel_path FROM models WHERE state = 'present' AND offloaded_ms IS NOT NULL`)
	if err != nil {
		return err
	}
	type half struct {
		id        int64
		root, rel string
	}
	var list []half
	for rows.Next() {
		var h half
		if err := rows.Scan(&h.id, &h.root, &h.rel); err != nil {
			rows.Close()
			return err
		}
		list = append(list, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var changed []int64
	for _, h := range list {
		dir, ok := at[h.root]
		if !ok {
			continue
		}
		if _, err := os.Stat(dir); err != nil {
			continue // out of reach: not told from a file gone
		}
		q := `UPDATE models SET offloaded_ms = NULL WHERE id = ? AND state = 'present'`
		if _, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(h.rel))); errors.Is(err, fs.ErrNotExist) {
			q = `UPDATE models SET state = 'missing' WHERE id = ? AND state = 'present'`
		}
		if err := l.db.Write(ctx, func(tx *sql.Tx) error { _, err := tx.ExecContext(ctx, q, h.id); return err }); err != nil {
			return err
		}
		changed = append(changed, h.id)
	}
	if len(changed) > 0 {
		l.modelsWritten(changed, nil)
	}
	return nil
}

// sayOffloaded writes an offload's Activity entry: models.stayed when it
// offloaded none, which Activity doesn't mark as done.
func (l *Library) sayOffloaded(t *jobs.Task, done int, text string) {
	kind := "models.offloaded"
	if done == 0 {
		kind = "models.stayed"
	}
	if _, err := l.opts.Jobs.AddActivity(context.Background(), kind, text, jobs.Ref{"job": t.ID()}); err != nil {
		l.log.Warn("couldn't add an offload to the activity list", "err", err)
	}
}

// offloadedText says what an offload did.
func offloadedText(done int, skipped []skip) string {
	var b strings.Builder
	models := func(n int) string {
		if n == 1 {
			return "1 model"
		}
		return strconv.Itoa(n) + " models"
	}
	if done == 0 {
		b.WriteString("No model was offloaded.")
	} else {
		if done == 1 {
			b.WriteString("Offloaded 1 model: its file is in the Recycle Bin, and Bring back downloads it again.")
		} else {
			fmt.Fprintf(&b, "Offloaded %s: their files are in the Recycle Bin, and Bring back downloads them again.", models(done))
		}
	}
	if n := len(skipped); n > 0 {
		if n == 1 {
			b.WriteString(" 1 wasn't offloaded: ")
		} else {
			fmt.Fprintf(&b, " %d weren't offloaded: ", n)
		}
		b.WriteString(skipText(skipped))
		b.WriteString(".")
	}
	return b.String()
}

// Offloaded answers the ids of the offloaded models a selection names, for
// Bring back.
func (l *Library) Offloaded(ctx context.Context, sel Selection) ([]int64, error) {
	where, args, err := sel.where()
	if err != nil {
		return nil, err
	}
	rows, err := l.db.Read().QueryContext(ctx, `SELECT id FROM models WHERE offloaded_ms IS NOT NULL AND state = 'missing' AND `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
