package queue

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	pathpkg "path"
	"path/filepath"
	"strings"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/logging"
	"github.com/doatech/modelgrimoire/internal/safepath"
	"github.com/doatech/modelgrimoire/internal/transfer"
)

const columns = `id, state, position, identity, source, url, title, file_name, dest_root, dest_path,
	size, done_bytes, sha256, etag, attempts, retry_at, error_code, error_text, info,
	created_ms, started_ms, finished_ms, removed_ms, kind, base, reading, version, hash_checked, local`

// listColumns are columns without info, for reads of many rows: info (the
// service's description and raw answer, often tens of KB) is read only for
// one download, as the files beside it are written when it finishes.
var listColumns = strings.Replace(columns, " info,", " NULL,", 1)

type scanner interface{ Scan(...any) error }

func scanDownload(row scanner) (Download, error) {
	var d Download
	var root, path, sha, etag, info, reading sql.NullString
	var size, retry, started, finished, removed sql.NullInt64
	var code, text string
	var created int64
	err := row.Scan(&d.ID, &d.State, &d.Position, &d.identity, &d.Source, &d.url, &d.Title, &d.File, &root, &path,
		&size, &d.DoneBytes, &sha, &etag, &d.Attempts, &retry, &code, &text, &info,
		&created, &started, &finished, &removed, &d.Kind, &d.Base, &reading, &d.version, &d.Checked, &d.local)
	if err != nil {
		return d, err
	}
	if root.Valid {
		d.Dest = &Folder{Root: root.String, Path: path.String}
	}
	if size.Valid {
		d.Size = &size.Int64
	}
	d.SHA256, d.etag, d.info = sha.String, etag.String, info.String
	if reading.Valid {
		var r Reading
		if json.Unmarshal([]byte(reading.String), &r) == nil {
			d.Reading = &r
		}
	}
	if code != "" {
		d.Error = &Failure{Code: apperr.Code(code), Message: text}
	}
	d.RetryAt, d.Started, d.Finished, d.Removed = msPtr(retry), msPtr(started), msPtr(finished), msPtr(removed)
	d.Created = time.UnixMilli(created).UTC()
	d.Link = logging.URLString(d.url)
	if u, err := url.Parse(d.url); err == nil {
		d.Host = u.Hostname() // the link's, as the person gave it: a CDN it redirects to is the service's business
	}
	return d, nil
}

func msPtr(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.UnixMilli(v.Int64).UTC()
	return &t
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func get(ctx context.Context, q querier, id int64) (Download, error) {
	d, err := scanDownload(q.QueryRowContext(ctx, "SELECT "+columns+" FROM downloads WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return d, apperr.New(apperr.NotFound, "That download doesn't exist.")
	}
	return d, err
}

// Get returns one download, with its live progress.
func (q *Queue) Get(ctx context.Context, id int64) (Download, error) {
	d, err := get(ctx, q.db.Read(), id)
	if err != nil {
		return d, err
	}
	q.live(&d)
	return d, nil
}

// live adds what a running download's transfer says now.
func (q *Queue) live(d *Download) {
	q.mu.Lock()
	defer q.mu.Unlock()
	w := q.running[d.ID]
	if w == nil {
		return
	}
	p := w.progress
	if p.Done > d.DoneBytes {
		d.DoneBytes = p.Done
	}
	d.Speed, d.Connections = p.Speed, p.Connections
	if p.Speed > 0 && p.Size > 0 {
		d.ETA = (p.Size - p.Done) * 1000 / p.Speed
	}
	if p.Hashing {
		d.Note = "Checking the SHA256"
	}
}

// List is a window of downloads with the counts the side pane shows.
type List struct {
	Total  int            `json:"total"`
	Offset int            `json:"offset"`
	Items  []Download     `json:"items"`
	Counts map[string]int `json:"counts"`
	Held   string         `json:"held"` // why the whole queue waits: "window", "metered" or ""
}

// Filters by which the queue can be shown (design.md, Downloads).
var filters = map[string]string{
	"":        "",
	"active":  "state = 'downloading'",
	"waiting": "state IN ('waiting', 'needs_you')",
	"queued":  "state = 'queued'",
	"paused":  "state = 'paused'",
	"failed":  "state = 'failed'",
	"today":   "state = 'done' AND finished_ms >= ?",
}

// listed is the condition and order of a list: the queue or history, each
// read in its order through its own index (downloads_queue,
// downloads_history).
func listed(history bool, show string) (where, order string, args []any, err error) {
	cond, ok := filters[show]
	if !ok {
		return "", "", nil, apperr.Invalidf("state", "The state must be all, active, waiting, queued, paused, failed or today.")
	}
	where, order = "removed_ms IS NULL", "position, id"
	if history {
		where, order = "removed_ms IS NOT NULL", "removed_ms DESC, id DESC"
	}
	if cond != "" {
		where += " AND " + cond
		if strings.Contains(cond, "?") {
			args = append(args, startOfToday())
		}
	}
	return where, order, args, nil
}

// ListQueue returns the queue (what isn't in history yet), in order, or the
// history, newest first; show is one of the filters.
func (q *Queue) ListQueue(ctx context.Context, history bool, show string, offset, limit int) (List, error) {
	where, order, args, err := listed(history, show)
	if err != nil {
		return List{}, err
	}
	r := q.db.Read()
	list := List{Offset: offset, Items: []Download{}, Counts: map[string]int{}, Held: q.Held()}
	if err := r.QueryRowContext(ctx, "SELECT count(*) FROM downloads WHERE "+where, args...).Scan(&list.Total); err != nil {
		return list, err
	}
	rows, err := r.QueryContext(ctx, "SELECT "+listColumns+" FROM downloads WHERE "+where+" ORDER BY "+order+" LIMIT ? OFFSET ?",
		append(args, limit, offset)...)
	if err != nil {
		return list, err
	}
	defer rows.Close()
	for rows.Next() {
		d, err := scanDownload(rows)
		if err != nil {
			return list, err
		}
		q.live(&d)
		list.Items = append(list.Items, d)
	}
	if err := rows.Err(); err != nil {
		return list, err
	}
	err = q.count(ctx, list.Counts)
	return list, err
}

// count fills the side pane's counts for the queue.
func (q *Queue) count(ctx context.Context, into map[string]int) error {
	rows, err := q.db.Read().QueryContext(ctx, `SELECT
		count(*),
		count(*) FILTER (WHERE state = 'downloading'),
		count(*) FILTER (WHERE state IN ('waiting', 'needs_you')),
		count(*) FILTER (WHERE state = 'queued'),
		count(*) FILTER (WHERE state = 'paused'),
		count(*) FILTER (WHERE state = 'failed'),
		count(*) FILTER (WHERE state = 'done' AND finished_ms >= ?)
		FROM downloads WHERE removed_ms IS NULL`, startOfToday())
	if err != nil {
		return err
	}
	defer rows.Close()
	rows.Next()
	var all, active, waiting, queued, paused, failed, today int
	if err := rows.Scan(&all, &active, &waiting, &queued, &paused, &failed, &today); err != nil {
		return err
	}
	for k, v := range map[string]int{"all": all, "active": active, "waiting": waiting, "queued": queued, "paused": paused, "failed": failed, "today": today} {
		into[k] = v
	}
	return rows.Err()
}

func startOfToday() int64 {
	now := time.Now()
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).UnixMilli()
}

// Unfinished are the files the downloads not finished yet are fetching,
// lower-cased: each may carry on from its partial file, which Tend therefore
// never lists as left over.
func (q *Queue) Unfinished(ctx context.Context) (map[string]bool, error) {
	rows, err := q.db.Read().QueryContext(ctx, `SELECT dest_root, dest_path, file_name FROM downloads
		WHERE state NOT IN ('done', 'cancelled') AND dest_root IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	type dest struct{ root, dir, file string }
	var list []dest
	for rows.Next() {
		var d dest
		if err := rows.Scan(&d.root, &d.dir, &d.file); err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// The roots read once, and an error said: a partial file left out would
	// be listed as a leftover.
	roots, err := q.opts.Library.Roots(ctx)
	if err != nil {
		return nil, err
	}
	paths := map[string]string{}
	for _, r := range roots {
		paths[r.ID] = r.Path
	}
	out := map[string]bool{}
	for _, d := range list {
		root, ok := paths[d.root]
		if !ok {
			continue // its library folder is gone: it needs a folder again
		}
		if dir, err := safepath.Join(root, d.dir); err == nil {
			out[strings.ToLower(filepath.Join(dir, d.file))] = true
		}
	}
	return out, nil
}

// nextQueued returns up to n queued downloads, first in line first.
func (q *Queue) nextQueued(ctx context.Context, n int) ([]int64, error) {
	rows, err := q.db.Read().QueryContext(ctx, `SELECT id FROM downloads WHERE state = 'queued' AND removed_ms IS NULL
		ORDER BY position, id LIMIT ?`, n+len(q.runningIDs()))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() && len(ids) < n {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if !q.isRunning(id) {
			ids = append(ids, id)
		}
	}
	return ids, rows.Err()
}

func (q *Queue) runningIDs() []int64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	ids := make([]int64, 0, len(q.running))
	for id := range q.running {
		ids = append(ids, id)
	}
	return ids
}

func (q *Queue) isRunning(id int64) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.running[id] != nil
}

// runningByPosition lists the running downloads in queue order.
func (q *Queue) runningByPosition(ctx context.Context) ([]int64, error) {
	rows, err := q.db.Read().QueryContext(ctx, `SELECT id FROM downloads WHERE state = 'downloading' ORDER BY position, id`)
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

// update writes changes to a download and announces it, in one step: set is
// the SET clause's assignments, args their values. It answers the download
// as it is now.
func (q *Queue) update(ctx context.Context, id int64, set string, args ...any) (Download, error) {
	return q.updateIf(ctx, id, "1", set, args...)
}

// updateIf is update while the row meets cond (an SQL condition without
// arguments); otherwise nothing changes or is announced.
func (q *Queue) updateIf(ctx context.Context, id int64, cond, set string, args ...any) (Download, error) {
	var d Download
	var changed bool
	err := q.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "UPDATE downloads SET "+set+" WHERE id = ? AND ("+cond+")", append(args, id)...)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		changed = n > 0
		d, err = get(ctx, tx, id)
		return err
	})
	if err != nil || !changed {
		return d, err
	}
	q.live(&d)
	q.hub.Publish("download.changed", d)
	return d, nil
}

// ForgetInfo forgets what a finished download kept of its resolved link, once
// the files beside it are written from it: nothing reads it again, and it
// would stay in the row for good.
func (q *Queue) ForgetInfo(ctx context.Context, id int64) error { return q.forgetInfo(ctx, id, Done) }

// forgetInfo forgets it for a download that is in state.
func (q *Queue) forgetInfo(ctx context.Context, id int64, state State) error {
	return q.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE downloads SET info = NULL WHERE id = ? AND state = ?`, id, string(state))
		return err
	})
}

// Detail returns one download with its chunk map and the details its
// expanded row shows.
func (q *Queue) Detail(ctx context.Context, id int64) (Detail, error) {
	d, err := q.Get(ctx, id)
	if err != nil {
		return Detail{}, err
	}
	det := Detail{Download: d, Chunks: []transfer.Chunk{}}
	// The worker's chunks are the map only while the row says it runs: one
	// still stopping, read as the row turns paused or done, would leave
	// chunks in progress on a map nothing reads again.
	live := false
	q.mu.Lock()
	if w := q.running[id]; w != nil && d.State == Downloading {
		live = true
		p := w.progress
		det.Chunks, det.ChunkSize, det.Sparse, det.Splits, det.Dropped, det.Hashing = p.Chunks, p.ChunkSize, p.Sparse, p.Splits, p.Dropped, p.Hashing
		if !p.Renewed.IsZero() {
			r := p.Renewed.UTC()
			det.Renewed = &r
		}
	}
	q.mu.Unlock()
	if d.State == Done && d.Size != nil && *d.Size > 0 {
		det.Chunks, det.ChunkSize = transfer.DonePlan(*d.Size)
	}
	if d.Dest == nil {
		return det, nil
	}
	dir, err := q.folderPath(ctx, *d.Dest)
	if err != nil {
		return det, nil
	}
	path := filepath.Join(dir, d.File)
	det.Disk = q.diskKind(dir)
	if d.State == Done {
		// Its partial and resume file are gone: what is there is the file,
		// and the model the library made of it, found by its place.
		det.Path = path
		var id int64
		err := q.db.Read().QueryRowContext(ctx, `SELECT id FROM models WHERE root_id = ? AND rel_path = ?`,
			d.Dest.Root, pathpkg.Join(d.Dest.Path, d.File)).Scan(&id)
		if err == nil {
			det.Model = &id
		}
		// A model that can't be read now is left out: the detail stands
		// without it, as for a file the library hasn't made a model of.
		return det, nil
	}
	det.PartFile, det.ResumeFile = transfer.PartPath(path), transfer.ResumePath(path)
	if !live && d.Size != nil {
		det.Chunks, det.ChunkSize = transfer.ReadPlan(path, *d.Size)
	}
	if len(det.Chunks) == 0 {
		det.Chunks, det.ChunkSize = []transfer.Chunk{}, 0
	}
	return det, nil
}

// diskKind is the kind of the drive holding dir, as the person set it or as
// detected.
func (q *Queue) diskKind(dir string) string {
	if k, ok := q.opts.Settings().Downloads.DiskKinds[fsx.Drive(dir)]; ok {
		return k
	}
	return q.opts.DriveKind(dir)
}
