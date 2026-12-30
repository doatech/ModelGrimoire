package queue

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/hashing"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/logging"
	"github.com/doatech/modelgrimoire/internal/settings"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/transfer"
)

// start begins fetching a queued download in a worker of its own.
func (q *Queue) start(ctx context.Context, id int64) {
	// Only the queue stops a worker, so it always says why (Run stops them
	// all with errAppStopped).
	wctx, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	w := &worker{cancel: cancel, done: make(chan struct{})}
	q.mu.Lock()
	q.running[id] = w
	q.mu.Unlock()
	d, changed, err := q.claim(ctx, id)
	if err != nil || !changed {
		if err != nil {
			q.log.Warn("couldn't start a download", "id", id, "err", err)
		}
		q.mu.Lock()
		delete(q.running, id)
		q.mu.Unlock()
		cancel(nil)
		close(w.done)
		return
	}
	q.mu.Lock()
	if wt, ok := q.waiting[id]; ok && !wt.lined.IsZero() {
		wt.since, wt.lined = wt.since.Add(time.Since(wt.lined)), time.Time{}
		q.waiting[id] = wt
	}
	q.mu.Unlock()
	q.wg.Go(func() {
		defer func() {
			if p := recover(); p != nil {
				q.log.Error("a download's worker panicked", "id", id, "panic", p)
				q.fail(context.WithoutCancel(ctx), d, apperr.New(apperr.Internal, "Something went wrong inside Model Grimoire. The details are in the log."))
			}
			q.mu.Lock()
			delete(q.running, id)
			q.mu.Unlock()
			cancel(nil)
			close(w.done)
			q.Kick()
		}()
		q.work(wctx, w, d)
	})
}

// claim marks a queued download as downloading.
func (q *Queue) claim(ctx context.Context, id int64) (Download, bool, error) {
	var d Download
	var changed bool
	err := q.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE downloads SET state = 'downloading', started_ms = coalesce(started_ms, ?),
			error_code = '', error_text = '', retry_at = NULL WHERE id = ? AND state = 'queued'`, nowMS(), id)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		changed = n > 0
		d, err = get(ctx, tx, id)
		return err
	})
	if err == nil && changed {
		q.hub.Publish("download.changed", d)
	}
	return d, changed, err
}

// work fetches one download (docs/spec.md, § 4 "One file") and writes how it
// ended.
func (q *Queue) work(ctx context.Context, w *worker, d Download) {
	// Writes after a stop still belong to this download.
	bg := context.WithoutCancel(ctx)
	if d.Dest == nil {
		q.update(bg, d.ID, "state = 'needs_you'")
		return
	}
	root, dir, err := q.folderIn(ctx, *d.Dest)
	if err != nil {
		if apperr.Is(err, CodeNoFolder) {
			q.update(bg, d.ID, "state = 'needs_you', dest_root = NULL, dest_path = NULL")
			return
		}
		q.fail(bg, d, err)
		return
	}
	if err := libraryFolderThere(root); err != nil {
		q.fail(bg, d, err)
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		q.fail(bg, d, apperr.Wrap(err, transfer.CodeDisk, "The folder couldn't be created."))
		return
	}

	p, err := q.opts.Resolver.Probe(ctx, d)
	if err != nil {
		if !q.stopped(ctx, bg, d) {
			q.ended(bg, d, err, time.Time{})
		}
		return
	}
	// Before anything is worked out from its size, which is the server's
	// word: one no drive could hold is refused for good.
	if err := transfer.TooLarge(p.Size); err != nil {
		q.fail(bg, d, err)
		return
	}
	// What the server says now wins: a file changed upstream has a new hash.
	expected := strings.ToLower(p.SHA256)
	if expected == "" {
		expected = d.SHA256
	}

	// Another download's partial file beside the name, unseen when the name
	// was given (its drive away) or put there since: the next free name,
	// before a transfer would set it aside as not its own. One with no
	// resume file is nobody's to carry on, so the transfer does set it aside
	// and the download keeps its name.
	path := filepath.Join(dir, d.File)
	if anothersResume(path, d.identity) {
		if path, err = q.rename(bg, &d); err != nil {
			q.fail(bg, d, err)
			return
		}
	}
	// A file already where this one goes, and no partial file of ours: done
	// if it is this file, else this one takes the next free name. With our
	// resume file and no partial file it may be ours, placed as the app was
	// killed before that file went: done too if it is this file, the resume
	// file going now; if it isn't, the transfer starts over beside it.
	placed := exists(transfer.ResumePath(path)) // ours: another's was left above
	if fi, err := os.Stat(path); err == nil && !(placed && exists(transfer.PartPath(path))) {
		if same, err := SameFile(ctx, path, fi.Size(), p.Size, expected); err != nil {
			if !q.stopped(ctx, bg, d) {
				q.ended(bg, d, err, time.Time{})
			}
			return
		} else if same {
			if placed {
				os.Remove(transfer.ResumePath(path))
			}
			q.finishDone(bg, d, d.File, fi.Size(), expected, expected != "", "The same file was already in the folder.")
			return
		}
		if !placed {
			if path, err = q.rename(bg, &d); err != nil {
				q.fail(bg, d, err)
				return
			}
		}
	}

	s := q.opts.Settings().Downloads
	spec := transfer.Spec{
		Path: path, Identity: d.identity, Size: p.Size, ETag: p.ETag, SHA256: expected, Ranges: p.Ranges,
		CachedHash:  p.SHA256 == "" && expected != "",
		Connections: connections(s, dir, q.opts.DriveKind), CheckHash: s.CheckHashes, Source: q.opts.Resolver.Source(d),
	}
	// What the partial file holds counts only if it carries on: a file
	// changed upstream starts afresh, its old bytes moved aside.
	var had int64
	if p.Size >= 0 && p.Ranges {
		had = min(transfer.Carried(spec), p.Size)
	}
	if p.Size >= 0 {
		if err := roomFor(q.opts.FreeSpace, dir, p.Size-had, q.reserve(w, d, dir, p.Size, had)); err != nil {
			q.fail(bg, d, err)
			return
		}
	}
	var size, etag, sum any
	if p.Size >= 0 {
		size = p.Size
	}
	if p.ETag != "" {
		etag = p.ETag
	}
	if expected != "" {
		sum = expected
	}
	if dd, err := q.update(bg, d.ID, "size = ?, etag = ?, sha256 = ?, done_bytes = ?", size, etag, sum, had); err == nil {
		d = dd
	}

	// A file that can resume keeps its bytes in the row too, now and then, so
	// after a crash the row says what its partial file holds.
	resumes := p.Size >= 0 && p.Ranges
	var kept time.Time
	reported := int64(-1) // the bytes the last report had, -1 before the first
	opts := q.opts.Transfer
	opts.Log = q.logOf(d, p.Host)
	opts.Floor = s.SlowFloor
	opts.Progress = func(pr transfer.Progress) {
		q.mu.Lock()
		if reported >= 0 && pr.Done > reported {
			w.lastByte = time.Now()
		}
		reported = pr.Done
		w.progress = pr
		q.mu.Unlock()
		if resumes && time.Since(kept) >= keepEvery {
			kept = time.Now()
			q.keepDone(bg, d.ID, pr.Done)
		}
		var eta int64
		if pr.Speed > 0 && pr.Size > 0 {
			eta = (pr.Size - pr.Done) * 1000 / pr.Speed
		}
		q.hub.Publish("download.progress", map[string]any{"id": d.ID, "doneBytes": pr.Done, "speed": pr.Speed, "eta": eta, "connections": pr.Connections})
	}
	// As it was when added, never as its name resolves now (docs/security.md,
	// "The network"): fresh links come through this context too.
	tctx := ctx
	if d.local {
		tctx = httpx.AllowLocal(ctx)
	}
	res, err := q.opts.Run(tctx, spec, opts)
	if err == nil {
		q.finishDone(bg, d, d.File, res.Size, res.SHA256, spec.CheckHash && spec.SHA256 != "", "")
		return
	}
	if apperr.Is(err, transfer.CodeNameTaken) {
		// A file took the name while this one came: the next free name.
		newPath, rerr := q.rename(bg, &d)
		if rerr == nil {
			rerr = transfer.Place(res.Path, newPath)
		}
		if rerr != nil {
			q.fail(bg, d, apperr.Wrap(rerr, transfer.CodeDisk, "The finished file couldn't be moved into its folder."))
			return
		}
		q.finishDone(bg, d, filepath.Base(newPath), res.Size, res.SHA256, spec.CheckHash && spec.SHA256 != "", "")
		return
	}
	q.mu.Lock()
	done, last := w.progress.Done, w.lastByte
	if reported < 0 {
		done = had // stopped before it said anything: what it carried on from
	}
	q.mu.Unlock()
	if !resumes {
		done = 0 // a file that comes whole keeps nothing of a stopped try
	}
	if done != d.DoneBytes {
		q.update(bg, d.ID, "done_bytes = ?", done)
	}
	if errors.Is(err, httpx.ErrBlockedAddress) {
		// The transfer only says it was refused; what that means for this
		// download is its service's to say, as its probe does.
		if _, perr := q.opts.Resolver.Probe(ctx, d); apperr.Is(perr, source.CodeAddAgain) {
			err = perr
		}
	}
	if !q.stopped(ctx, bg, d) {
		q.ended(bg, d, err, last)
	}
}

// forgetLink keeps a download that has ended for good with its link and
// identity without their query, which may sign the link: a signed link is a
// credential, not kept after the download (docs/security.md, "Secrets"). It
// answers the download without them, for whatever hears of it next.
func (q *Queue) forgetLink(ctx context.Context, d Download) Download {
	d.url, d.identity = logging.URLString(d.url), withoutQuery(d.identity)
	err := q.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE downloads SET url = ?, identity = ? WHERE id = ? AND state IN ('done', 'cancelled')",
			d.url, d.identity, d.ID)
		return err
	})
	if err != nil {
		q.log.Warn("couldn't forget a download's link", "id", d.ID, "err", err)
	}
	return d
}

// withoutQuery is an identity whose link, if it holds one, has no query.
func withoutQuery(identity string) string {
	var m map[string]any
	if json.Unmarshal([]byte(identity), &m) != nil {
		return identity
	}
	u, ok := m["url"].(string)
	if !ok {
		return identity
	}
	m["url"] = logging.URLString(u)
	b, _ := json.Marshal(m) // keys sorted: still canonical
	return string(b)
}

// keepEvery is how often a running download's bytes are written to its row.
const keepEvery = 5 * time.Second

// keepDone writes how many bytes a running download has, without announcing
// it: the page hears of progress from download.progress.
func (q *Queue) keepDone(ctx context.Context, id int64, done int64) {
	err := q.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE downloads SET done_bytes = max(done_bytes, ?) WHERE id = ?", done, id)
		return err
	})
	if err != nil {
		q.log.Warn("couldn't keep a download's progress", "id", id, "err", err)
	}
}

// stopped reports whether the queue stopped the worker, and writes what that
// means: a pause or a cancel writes its own state; a stop that isn't the
// person's puts the download back in line.
func (q *Queue) stopped(ctx, bg context.Context, d Download) bool {
	switch cause := context.Cause(ctx); {
	case errors.Is(cause, errPaused), errors.Is(cause, errCancelled):
	case errors.Is(cause, errOutside), errors.Is(cause, errMetered), errors.Is(cause, errFewer), errors.Is(cause, errAppStopped):
		q.updateIf(bg, d.ID, "state = 'downloading'", "state = 'queued'")
	default:
		return false
	}
	// A wait for the network the queue stopped starts afresh.
	q.forgetWait(d.ID)
	return true
}

// roomFor checks that dir's drive has the bytes left to fetch free, and
// 64 MiB more, besides what other downloads to it still need. What is
// needed is taken from what is free, never added up: sizes come from
// outside, and near the top of int64 their sum would wrap and seem to fit.
func roomFor(freeSpace func(string) (int64, error), dir string, left, others int64) error {
	free, err := freeSpace(dir)
	if err != nil {
		return nil
	}
	if spare := free - spareSpace; spare >= 0 && spare >= others && spare-others >= left {
		return nil
	}
	need := left + spareSpace
	if need < left {
		need = math.MaxInt64 // wrapped: said as the most there is
	}
	if others > 0 {
		return apperr.New(transfer.CodeNoSpace, "The drive is full. This file needs "+SizeText(need)+
			" free, and the other downloads to the same drive need "+SizeText(others)+" more. Free some space, then retry.")
	}
	return apperr.New(transfer.CodeNoSpace, "The drive is full. This file needs "+SizeText(need)+" free. Free some space, then retry.")
}

// RoomFor is roomFor on the real drive, for the download command.
func RoomFor(dir string, left int64) error { return roomFor(fsx.FreeSpace, dir, left, 0) }

// reserve claims the bytes w's download of size bytes, had of them in its
// partial file, still needs on dir's drive, and answers what the other
// downloads running to that drive still need: each passed the free-space
// check alone, and their partial files are sparse, so the free space doesn't
// count them yet. Claiming and counting under one lock, of two downloads
// starting at once the second counts the first.
func (q *Queue) reserve(w *worker, d Download, dir string, size, had int64) int64 {
	drive := fsx.Drive(dir)
	if drive == "" { // no letter: a share, or another system; its library folder stands in
		drive = "root " + d.Dest.Root
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	w.drive, w.size, w.had = drive, size, had
	var others int64
	for _, o := range q.running {
		if o != w && o.drive == drive {
			others += max(o.size-max(o.had, o.progress.Done), 0)
		}
	}
	return others
}

// SameFile says whether the file at path is the one being fetched: by hash
// when one is known, else by size.
func SameFile(ctx context.Context, path string, have, size int64, sum string) (bool, error) {
	if sum == "" {
		return size >= 0 && have == size, nil
	}
	if size >= 0 && have != size {
		return false, nil
	}
	got, err := hashing.File(ctx, path, nil)
	if err != nil {
		if ctx.Err() != nil {
			return false, context.Cause(ctx)
		}
		return false, nil // gone or unreadable: not the file
	}
	return got == sum, nil
}

// rename gives d the next free name in its folder, and answers its path.
func (q *Queue) rename(ctx context.Context, d *Download) (string, error) {
	dir, err := q.folderPath(ctx, *d.Dest)
	if err != nil {
		return "", err
	}
	var name string
	err = q.db.Write(ctx, func(tx *sql.Tx) error {
		var err error
		if name, err = q.freeName(ctx, tx, d.Dest, d.File, d.version, d.ID, d.identity, "", ""); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE downloads SET file_name = ? WHERE id = ?", name, d.ID)
		return err
	})
	if err != nil {
		return "", err
	}
	d.File = name
	return filepath.Join(dir, name), nil
}

// Connections is connections on the real drive, for the download command.
func Connections(s settings.Downloads, dir string) int { return connections(s, dir, fsx.DriveKind) }

// connections fits the setting to the drive: 2 on a spinning disk, 6 when
// its kind is unknown (docs/spec.md, § 4 "Chunks and connections").
func connections(s settings.Downloads, dir string, kind func(string) string) int {
	k, set := s.DiskKinds[fsx.Drive(dir)]
	if !set {
		k = kind(dir)
	}
	return connectionsFor(s.Connections, k)
}

func connectionsFor(setting int, k string) int {
	switch k {
	case fsx.HDD:
		return min(setting, 2)
	case fsx.SSD:
		return setting
	}
	return min(setting, 6)
}

// finishDone records a download done: its name, size and hash, and whether
// that hash was compared with the one its service gave (checked).
func (q *Queue) finishDone(ctx context.Context, d Download, name string, size int64, sum string, checked bool, note string) {
	var s any
	if sum != "" {
		s = sum
	}
	dd, err := q.update(ctx, d.ID, `state = 'done', file_name = ?, size = ?, done_bytes = ?, sha256 = coalesce(?, sha256),
		finished_ms = ?, attempts = 0, retry_at = NULL, error_code = '', error_text = '', hash_checked = ?`, name, size, size, s, nowMS(), checked)
	if err != nil {
		q.log.Warn("couldn't record a finished download", "id", d.ID, "err", err)
		return
	}
	q.forgetWait(d.ID)
	q.logOf(d, "").Info("download done", "bytes", size, "note", note)
	dd = q.forgetLink(ctx, dd) // the library's model takes its identity
	dd.Note = note
	q.opts.Finished(dd)
}

// ended writes how a download stopped on a failure: waiting for the network,
// or failed. last is when its last byte came in this try (zero for none).
// The wait is dated from the last byte, not from the last answer: a service
// whose API answers while its CDN can't be reached is still no progress.
func (q *Queue) ended(ctx context.Context, d Download, err error, last time.Time) {
	if apperr.Is(err, apperr.Unreachable) {
		now := time.Now()
		q.mu.Lock()
		wt, ok := q.waiting[d.ID]
		switch {
		case !last.IsZero() && (!ok || last.After(wt.since)):
			wt.since = last
		case !ok:
			wt.since = now
		}
		q.waiting[d.ID] = wt
		q.mu.Unlock()
		waited := now.Sub(wt.since)
		if waited < networkGiveUp {
			e := apperr.From(err)
			k := min(checksSoFar(waited), len(networkChecks)-1)
			dd, uerr := q.updateIf(ctx, d.ID, "state = 'downloading'", "state = 'waiting', retry_at = ?, error_code = ?, error_text = ?",
				now.Add(networkChecks[k]).UnixMilli(), string(e.Code), e.Message)
			if uerr != nil || dd.State != Waiting {
				// Paused or cancelled as it failed: it waits for nothing, and
				// its next wait counts from its start.
				q.forgetWait(d.ID)
			}
			return
		}
		err = gaveUp(err)
	}
	q.fail(ctx, d, err)
}

// logOf is the log a download's lines go to: each names the download, its
// title and the host its bytes come from, so Downloads' Log can show them
// (docs/design.md, "Downloads", Log).
func (q *Queue) logOf(d Download, host string) *slog.Logger {
	if host == "" {
		host = d.Host
	}
	return q.log.With("id", d.ID, "title", d.Title, "host", host)
}

// gaveUp is why a download stopped waiting for the network.
func gaveUp(err error) error {
	return apperr.Wrap(err, apperr.Unreachable, "No data arrived for 30 minutes, so the download stopped waiting for the network.")
}

// fail marks a download failed. One that may succeed later tries again by
// itself after 30 s, 2 min and 10 min, if the person allows it.
func (q *Queue) fail(ctx context.Context, d Download, err error) {
	// Only a download still at work fails: one the person paused or cancelled
	// meanwhile keeps that state.
	q.failIf(ctx, d, "state IN ('downloading', 'waiting')", err)
}

// failIf is fail while the row meets cond.
func (q *Queue) failIf(ctx context.Context, d Download, cond string, err error) {
	e := apperr.From(err)
	if e.Code == apperr.Internal {
		q.logOf(d, "").Error("download failed", "err", err)
	} else {
		q.logOf(d, "").Info("download failed", "code", e.Code, "err", err)
	}
	auto := q.opts.Settings().Downloads.AutoRetry && !transfer.Final(err) && !source.Final(err) && d.Attempts < len(retryAfter)
	var retry any
	attempts := d.Attempts
	if auto {
		retry = time.Now().Add(retryAfter[d.Attempts]).UnixMilli()
		attempts++
	}
	dd, uerr := q.updateIf(ctx, d.ID, cond, "state = 'failed', attempts = ?, retry_at = ?, error_code = ?, error_text = ?",
		attempts, retry, string(e.Code), e.Message)
	// Its wait ends once the row says so, not before: a check that read the
	// row still waiting, with the wait already gone and counted, would take
	// it for one to make again. One that didn't fail it isn't this call's to
	// end: a pause or a cancel ended it, or it is a new one.
	if uerr != nil || dd.State != Failed {
		return
	}
	q.forgetWait(d.ID)
	if !auto {
		q.opts.Finished(dd)
	}
}

// checkNetwork looks at the hosts of downloads waiting for the network whose
// time has come, and answers when the next one is due.
func (q *Queue) checkNetwork(ctx context.Context, now time.Time) time.Time {
	due, ended, next := q.dueChecks(ctx, now)
	q.check(ctx, due, ended, now)
	return next
}

// dueChecks reads the downloads waiting for the network whose check is due
// at now, how many waits had ended before it read them, and when the next
// check is due.
func (q *Queue) dueChecks(ctx context.Context, now time.Time) (due []Download, ended int, next time.Time) {
	q.mu.Lock()
	ended = q.forgot
	q.mu.Unlock()
	rows, err := q.db.Read().QueryContext(ctx, "SELECT "+listColumns+" FROM downloads WHERE state = 'waiting'")
	if err != nil {
		return nil, ended, time.Time{}
	}
	for rows.Next() {
		d, err := scanDownload(rows)
		if err != nil {
			break
		}
		if d.RetryAt == nil || !d.RetryAt.After(now) {
			due = append(due, d)
		} else if next.IsZero() || d.RetryAt.Before(next) {
			next = *d.RetryAt
		}
	}
	rows.Close()
	return due, ended, next
}

// check starts a check of the network for each of due, rows read when ended
// waits had ended.
func (q *Queue) check(ctx context.Context, due []Download, ended int, now time.Time) {
	for _, d := range due {
		q.mu.Lock()
		wt, ok := q.waiting[d.ID]
		if !ok && q.forgot != ended {
			// A wait ended since the rows were read, and this row may be the
			// one: paused, cancelled or failed by now, it must not get its
			// wait back, dated now, for its next try to find long over. The
			// rows are read again.
			q.mu.Unlock()
			q.Kick()
			continue
		}
		busy := q.checking[d.ID]
		q.checking[d.ID] = true
		if !ok {
			wt.since = now
			q.waiting[d.ID] = wt
		}
		since := wt.since
		q.mu.Unlock()
		if busy {
			continue
		}
		q.wg.Go(func() {
			defer func() {
				q.mu.Lock()
				delete(q.checking, d.ID)
				q.mu.Unlock()
				q.Kick()
			}()
			pctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			_, err := q.opts.Resolver.Probe(pctx, d)
			cancel()
			if ctx.Err() != nil {
				return
			}
			// What it says is of the wait it checked, by the next check its
			// row named: the person may have resumed it while the probe was
			// out, and it may be running, or waiting again from its start.
			checked := "state = 'waiting' AND retry_at IS NULL"
			if d.RetryAt != nil {
				checked = "state = 'waiting' AND retry_at = " + strconv.FormatInt(d.RetryAt.UnixMilli(), 10)
			}
			// No answer in the check's time is no answer: the network is
			// back only when something answered (spec § 4, "Network").
			unanswered := apperr.Is(err, apperr.Unreachable) || apperr.Is(err, apperr.ServiceTimeout) ||
				errors.Is(err, context.DeadlineExceeded)
			if !unanswered {
				// Any answer means the network is back. The wait is kept
				// until bytes come, as the file may be on a host still out of
				// reach, but the time in line doesn't count: it is dated
				// before the row says queued, so start sees it.
				q.line(d.ID, time.Now())
				if dd, err := q.updateIf(ctx, d.ID, checked, "state = 'queued', retry_at = NULL"); err != nil || dd.State != Queued {
					q.line(d.ID, time.Time{})
				}
				return
			}
			waited := time.Since(since)
			if waited >= networkGiveUp {
				q.failIf(ctx, d, checked, gaveUp(err))
				return
			}
			k := min(checksSoFar(waited), len(networkChecks)-1)
			q.updateIf(ctx, d.ID, checked, "retry_at = ?", time.Now().Add(networkChecks[k]).UnixMilli())
		})
	}
}

// line dates when a download waiting for the network went back in line, or
// with zero says it didn't.
func (q *Queue) line(id int64, at time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if wt, ok := q.waiting[id]; ok {
		wt.lined = at
		q.waiting[id] = wt
	}
}

// checksSoFar is how many checks have been made after waiting this long:
// they come at 2, 7, 17 and 37 s, then every 30 s.
func checksSoFar(waited time.Duration) int {
	var total time.Duration
	n := 0
	for _, d := range networkChecks[:len(networkChecks)-1] {
		total += d
		if waited >= total {
			n++
		}
	}
	return n
}

// SizeText writes a size as the page does (web/static/js/core/format.js):
// 1024-based, as Windows shows sizes, with three significant digits: 512 B,
// 1.5 KB, 228 MB, 6.89 GB, and 0.98 MB for 1000 KB.
func SizeText(n int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	v, i := float64(n), 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	digits := func(v float64) int {
		switch {
		case v >= 100:
			return 0
		case v >= 10:
			return 1
		}
		return 2
	}
	// Three figures at most: from 1000 of a unit, rounding carried, the
	// next (1000 KB is 0.98 MB, 1023.96 KB is 1 MB).
	if r, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'f', digits(v), 64), 64); r >= 1000 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if i == 0 {
		return strconv.FormatInt(n, 10) + " B"
	}
	s := strconv.FormatFloat(v, 'f', digits(v), 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s + " " + units[i]
}
