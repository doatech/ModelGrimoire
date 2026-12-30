package selfupdate

// The swap (docs/architecture.md, "Self-update"). An update staged by
// Install is put in place by the old exe when the app next starts, before
// anything opens the database: it copies the database, renames itself
// <exe>.old and the new exe into its place, and starts it with the path of a
// report file. The new exe writes "started" there once it serves. When it
// does, the old process ends. When the new one exits first, or hasn't
// reported in two minutes, the old one stops it, puts itself back with the
// database copy taken before the new one migrated it, and starts as it was.
// A swap a stop interrupted is put back at the next start, which is the new
// exe's: it puts the database copy back, and, as Windows won't rename over a
// running exe's file, starts the old one, <exe>.old, and ends, and the old
// one puts itself back.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/doatech/modelgrimoire/internal/fsx"
)

// EnvReport names the file a new exe started by a swap reports in to.
const EnvReport = "MODELGRIMOIRE_UPDATE_REPORT"

// EnvHandBack is set on the old exe a new one starts to put itself back
// (HandBack).
const EnvHandBack = "MODELGRIMOIRE_UPDATE_HAND_BACK"

// startWait is how long a new exe has to report in: a large library's
// database may take a while to migrate.
const startWait = 2 * time.Minute

// SwapOptions are what a swap at start needs.
type SwapOptions struct {
	Dir     string   // the data folder
	Exe     string   // the running exe
	Version string   // the running version
	Args    []string // this launch's arguments, which the new exe is started with
	DB      string   // the database, copied before the new exe may migrate it
	// Copy copies the database to dst as it is, its WAL included (a store's
	// VACUUM INTO).
	Copy func(ctx context.Context, db, dst string) error
	// Unlock lets the new exe take the data folder; Lock takes it back when
	// the old one carries on.
	Unlock func()
	Stdout io.Writer // the new exe's output; nil for none
	Stderr io.Writer
	Wait   time.Duration // how long the new exe has; 0 for two minutes
	// Retry is how long putting the old exe back is tried again: Windows may
	// hold a stopped exe for a moment. 0 for five seconds.
	Retry time.Duration
	// HandedBack says this process is the old exe a new one handed back to,
	// as the function HandedBack tells; Exe is then the path it goes back to.
	HandedBack bool
	// ByHand says releases are installed by hand here (Options.ByHand): no
	// swap left a file beside the program, so a start removes none.
	ByHand bool
	Log    *slog.Logger
}

// Outcome is what a swap at start did.
type Outcome struct {
	From, To string
	// Handed says the new exe started and reported in: this process ends.
	Handed bool
	// RolledBack says why the new exe was put back ("" when it wasn't); this
	// process carries on as it was.
	RolledBack string
	// Dropped says why a staged update was dropped unused ("" when it
	// wasn't).
	Dropped string
	// HandBack says this process, the new build, found a swap a stop
	// interrupted before it had reported in, and put the database copy back:
	// it ends, and HandBack starts the old exe, which puts itself back.
	HandBack bool
	// Restart says this process ends, and the exe in its place starts
	// again: this is the old build a new one handed back to, and the swap is
	// finished; or the new exe reported in only as its time ran out, and was
	// stopped.
	Restart bool
	// Kept says a swap a stop interrupted couldn't be put back, the database
	// copy taken before it gone: this process, the new build, carries on.
	Kept bool
	// refused says the journal found wasn't a swap's: it was removed, and
	// this start changes nothing else.
	refused bool
}

// applying is what the new exe learns of the swap that started it.
type applying struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Backup string `json:"backup"`
	// HandBack says the old exe takes a hand-back; the journals of
	// v0.9.0 and v0.9.1 haven't it.
	HandBack bool `json:"hand_back"`
}

func updateDir(dir string) string    { return filepath.Join(dir, "update") }
func applyingPath(dir string) string { return filepath.Join(updateDir(dir), "applying.json") }

// Swap puts a staged update in place and starts it, as the package comment
// says. With nothing staged it tidies up after the last swap: the old exe,
// once the new one runs as itself; not where releases are installed by hand
// (ByHand), where a file of that name is the person's.
func Swap(ctx context.Context, o SwapOptions) (Outcome, error) {
	if o.Wait == 0 {
		o.Wait = startWait
	}
	if o.HandedBack {
		return handBack(o)
	}
	var told Outcome // what a swap before this start did, told once
	if os.Getenv(EnvReport) == "" {
		told = readResult(o.Dir)
		// A journal left means a swap a stop interrupted: finish it
		// or undo it before anything else.
		if a, err := readApplying(o.Dir); err == nil {
			out, err := recoverSwap(o, a)
			if err != nil || out.HandBack {
				return out, err
			}
			if out.refused {
				// Nothing more at this start: the old exe goes at a later
				// one, with no journal, as after any swap.
				return told, nil
			}
			if out.Kept {
				told = out // for Activity
			}
		}
	}
	// Read after recovery, which may keep this exe as the swap's new one.
	child := os.Getenv(EnvReport) != ""
	s, err := readStaged(o.Dir)
	if err == nil && s.To == o.Version && s.Exe == o.Exe+".new" {
		if _, gone := os.Stat(o.Exe + ".new"); errors.Is(gone, os.ErrNotExist) {
			// The note of the swap that put this build in place, its exe
			// moved here, left by a start that refused the journal: nothing
			// is staged, and nothing is said.
			os.Remove(stagedPath(o.Dir))
			err = os.ErrNotExist
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		if !child && !o.ByHand {
			// No journal: the exe running started of its own and served at
			// least once since the swap, so the old one's work is done.
			os.Remove(o.Exe + ".old")
		}
		return told, nil
	}
	out := Outcome{From: s.From, To: s.To}
	drop := func(why string, err error) (Outcome, error) {
		os.Remove(stagedPath(o.Dir))
		if s.Exe == o.Exe+".new" {
			os.Remove(s.Exe)
		}
		o.Log.Warn("a staged update was dropped", "to", s.To, "why", why, "err", err)
		out.Dropped = why
		return out, nil
	}
	switch {
	case err != nil:
		return drop("its staging record couldn't be read", err)
	case s.From != o.Version || s.Exe != o.Exe+".new":
		return drop("it was downloaded by another copy of Model Grimoire", nil)
	}
	if sum, err := fileSum(s.Exe); err != nil || sum != s.SHA256 {
		return drop("its exe changed after it was verified", err)
	}

	// The copy first: the new exe may migrate the database.
	backup := ""
	if _, err := os.Stat(o.DB); err == nil {
		removeBefore(o.Dir)
		backup = backupPath(o, s.To)
		if err := o.Copy(ctx, o.DB, backup); err != nil {
			return drop("the library database couldn't be backed up first", err)
		}
	}
	// A stale .old goes before the journal is written: recovery reads an
	// .old as this swap's.
	if err := os.Remove(o.Exe + ".old"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return drop("an old copy of Model Grimoire in the same folder couldn't be removed", err)
	}
	// A report an update before left goes before the journal is written:
	// recovery reads a report as this swap's.
	report := reportPath(o.Dir)
	if err := os.Remove(report); err != nil && !errors.Is(err, os.ErrNotExist) {
		return drop("its staging record couldn't be written", err)
	}
	b, _ := json.Marshal(applying{From: s.From, To: s.To, Backup: backup, HandBack: true})
	if err := fsx.WriteFileAtomic(applyingPath(o.Dir), b, 0o600); err != nil {
		return drop("its staging record couldn't be written", err)
	}
	if err := os.Rename(o.Exe, o.Exe+".old"); err != nil {
		os.Remove(applyingPath(o.Dir))
		return drop("the running Model Grimoire exe couldn't be renamed", err)
	}
	if err := os.Rename(s.Exe, o.Exe); err != nil {
		os.Rename(o.Exe+".old", o.Exe)
		os.Remove(applyingPath(o.Dir))
		return drop("the new exe couldn't replace the old one", err)
	}
	os.Remove(stagedPath(o.Dir))
	o.Log.Info("starting the new version", "from", s.From, "to", s.To)

	o.Unlock()
	cmd := exec.Command(o.Exe, o.Args...)
	cmd.Env = append(os.Environ(), EnvReport+"="+report)
	cmd.Stdout, cmd.Stderr = o.Stdout, o.Stderr
	why, again := "", false
	if err := cmd.Start(); err != nil {
		o.Log.Warn("the new version couldn't be started", "err", err)
		why = "it couldn't be started"
	} else {
		why, again = wait(ctx, cmd, report, s.To, o.Wait)
	}
	if again {
		o.Log.Warn("the new version reported in as it was stopped; starting it again", "to", s.To)
		out.Restart = true
		return out, nil
	}
	if why == "" {
		out.Handed = true
		return out, nil
	}
	o.Log.Warn("the new version didn't start; putting the old one back", "to", s.To, "why", why)
	if err := rollBack(o, backup); err != nil {
		return out, fmt.Errorf("putting %s back after %s didn't start (%s): %w", s.From, s.To, why, err)
	}
	out.RolledBack = why
	return out, nil
}

// wait waits for the new exe to report in; it answers why it didn't ("" when
// it did), having stopped it. again says it reported in only as its time ran
// out and it was stopped: it has started, and nobody asked it to stop, so it
// starts again.
func wait(ctx context.Context, cmd *exec.Cmd, report, to string, d time.Duration) (why string, again bool) {
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(d)
	for {
		select {
		case <-ctx.Done():
			// Stopped while the new one started: it is stopped too, and
			// put back, as it never proved it starts.
			if stop(cmd, exited, report, to) {
				return "", false
			}
			return "Model Grimoire was closed before the new version had started", false
		case err := <-exited:
			if started(report, to) {
				return "", false // it reported in, then ended: the person closed it
			}
			code := -1
			if x, ok := errors.AsType[*exec.ExitError](err); ok {
				code = x.ExitCode()
			}
			return fmt.Sprintf("it closed during startup (exit code %d)", code), false
		case <-tick.C:
			if started(report, to) {
				return "", false
			}
		case <-deadline:
			// A report since the last look keeps it running.
			if started(report, to) {
				return "", false
			}
			if stop(cmd, exited, report, to) {
				return "", true
			}
			return fmt.Sprintf("it still hadn't started after %s", d.Round(time.Second)), false
		}
	}
}

// stop stops the new exe, and says whether it had reported in all the same:
// it may have in the moment before, removing the journal, and is kept then.
func stop(cmd *exec.Cmd, exited <-chan error, report, to string) bool {
	cmd.Process.Kill()
	<-exited
	return started(report, to)
}

// started says whether the new exe, version to, reported in.
func started(report, to string) bool {
	b, err := os.ReadFile(report)
	return err == nil && strings.TrimSpace(string(b)) == "started "+to
}

// rollBack puts the database copy and the old exe back, in the old exe. The
// database goes first, and the old exe is renamed over the new one: until it
// is back in its place, the next start is the new exe's, which finds the
// journal and the old exe beside it and hands back to it again
// (recoverSwap), so a rollback stopped or failed part way is finished. Both
// copies are streamed: a library's database may be gigabytes.
func rollBack(o SwapOptions, backup string) error {
	if backup != "" {
		if err := putBack(o.DB, backup); err != nil {
			return err
		}
	}
	// The new exe is kept aside as a copy, and the old one renamed over it,
	// so there is an exe in its place at every moment: one that can't be put
	// back leaves the new one there, whose next start hands back again.
	if f, err := fsx.OpenRead(o.Exe); err == nil {
		fsx.CopyAtomic(o.Exe+".broken", f, 0o755) // kept to look at; nothing reads it
		f.Close()
	}
	retry := o.Retry
	if retry == 0 {
		retry = 5 * time.Second
	}
	var err error
	for until := time.Now().Add(retry); ; time.Sleep(100 * time.Millisecond) {
		if err = os.Rename(o.Exe+".old", o.Exe); err == nil || time.Now().After(until) {
			break
		}
	}
	if err != nil {
		return err
	}
	// A journal gone already was removed by the new exe as it reported in,
	// a moment before it was stopped: the rollback is done all the same.
	if err := os.Remove(applyingPath(o.Dir)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// putBack writes the copy over the database, its WAL and SHM removed. The
// copy must be a plain file at its name, not a link to one, told through the
// handle it is read from.
func putBack(db, backup string) error {
	named, err := os.Lstat(backup)
	if err != nil {
		return err
	}
	f, err := fsx.OpenRead(backup) // before the WAL goes, which the database still needs
	if err != nil {
		return err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil {
		return err
	} else if !fsx.Regular(named.Mode()) || !fsx.Regular(fi.Mode()) || !os.SameFile(named, fi) {
		return fmt.Errorf("the database copy %s isn't a plain file", backup)
	}
	for _, p := range []string{db + "-wal", db + "-shm"} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return fsx.CopyAtomic(db, f, 0o600)
}

// recoverSwap finishes or undoes a swap a stop interrupted, as its journal
// and the files beside the exe say. A new exe that reported in had started:
// the journal goes. Renames not both done are undone, and the staged update
// is tried again. Otherwise the exe running is the new one, unproven: it
// puts the database copy back and hands back to the old one (HandBack),
// which puts itself back, with the database copy once more, and starts again
// in its place (Restart), saying so in Activity. An old exe that can't take a hand-back (v0.9.0 and v0.9.1)
// leaves the new one in place, and so does a database copy that isn't there
// to put back, which no old exe could finish with (Kept). The journal is a file in the data folder, so
// its word for the database copy is checked first (backupOf): one that names
// a copy no swap takes is removed, and nothing else is changed (refused).
func recoverSwap(o SwapOptions, a applying) (Outcome, error) {
	out := Outcome{From: a.From, To: a.To}
	if started(reportPath(o.Dir), a.To) {
		os.Remove(applyingPath(o.Dir))
		return out, nil
	}
	if _, err := os.Stat(o.Exe + ".new"); err == nil {
		if _, err := os.Stat(o.Exe); errors.Is(err, os.ErrNotExist) {
			if err := os.Rename(o.Exe+".old", o.Exe); err != nil {
				return out, fmt.Errorf("putting the old exe back after a swap that stopped half way: %w", err)
			}
		}
		return out, os.Remove(applyingPath(o.Dir))
	}
	backup, ok := backupOf(o, a)
	if !ok {
		// Not a journal a swap wrote: nothing is put back, and nothing else
		// removed, on its word.
		o.Log.Warn("a swap's journal names a database copy that isn't a swap's; the database and both exes stay as they are", "from", a.From, "to", a.To, "copy", a.Backup)
		out.refused = true
		return out, os.Remove(applyingPath(o.Dir))
	}
	// Both renames were made: a staged note left is this swap's, its exe
	// moved, and would be read as an update not installed.
	os.Remove(stagedPath(o.Dir))
	if _, err := os.Stat(o.Exe + ".old"); err != nil {
		return out, os.Remove(applyingPath(o.Dir)) // nothing to put back
	}
	if !o.HandedBack && !a.HandBack {
		// The old exe can't put itself back: the new one stays, and the
		// database as it is, its copy left in the update folder. It reports
		// in once it serves, as if the swap had started it (Started); until
		// then the journal and the old exe stay, to go back to by hand.
		o.Log.Warn("a swap from a version that can't put itself back was interrupted; keeping the new one", "from", a.From, "to", a.To, "copy", a.Backup)
		os.Setenv(EnvReport, reportPath(o.Dir))
		return out, nil
	}
	if !o.HandedBack && backup != "" && !plain(backup) {
		// No way back: an old exe handed back to fails on a copy that is
		// gone at every start, and one from before this check follows a link
		// at its name. The new one stays as above, and says so (Kept).
		o.Log.Warn("a swap was interrupted before the new version started, and its database copy isn't there to put back; keeping the new one", "from", a.From, "to", a.To, "copy", backup)
		os.Setenv(EnvReport, reportPath(o.Dir))
		out.Kept = true
		return out, nil
	}
	if !o.HandedBack {
		// Windows won't rename over this exe's file while it runs: the old
		// one does it once this one has ended. An old exe of a release up
		// to v0.13.5 opens the copy at the path the journal holds, so the
		// journal is first made to hold the one built here; with that not
		// written, nothing is handed back.
		if backup != "" && a.Backup != backup {
			a.Backup = backup
			b, _ := json.Marshal(a)
			if err := fsx.WriteFileAtomic(applyingPath(o.Dir), b, 0o600); err != nil {
				return out, fmt.Errorf("writing where the database copy is before handing back to %s: %w", a.From, err)
			}
		}
		// Such an exe also looks at the database before it puts the copy
		// back, and stops on one this build migrated: the copy goes back
		// here first, as a rollback writes it. The lock is this exe's, and
		// nothing has opened the database. The copy stays for the old exe,
		// which writes it once more to the same end; stopped part way, the
		// journal is there, and the next start does this again.
		if backup != "" {
			if err := putBack(o.DB, backup); err != nil {
				return out, fmt.Errorf("putting the database back before handing back to %s: %w", a.From, err)
			}
		}
		o.Log.Warn("a swap was interrupted before the new version started; handing back to the old one", "to", a.To)
		out.HandBack = true
		return out, nil
	}
	o.Log.Warn("a swap was interrupted before the new version started; putting the old one back", "to", a.To)
	if err := rollBack(o, backup); err != nil {
		return out, fmt.Errorf("putting %s back after a swap to %s that stopped: %w", a.From, a.To, err)
	}
	out.RolledBack = "Model Grimoire stopped before the new version had started"
	out.Restart = true
	writeResult(o.Dir, out)
	return out, nil
}

// handBack is a swap at start in the old exe a new one handed back to: it
// finishes the swap as the journal says, which another start may have done
// already, and starts again in its place as itself.
func handBack(o SwapOptions) (Outcome, error) {
	a, err := readApplying(o.Dir)
	if err != nil {
		return Outcome{Restart: true}, nil
	}
	out, err := recoverSwap(o, a)
	out.Restart = err == nil
	return out, err
}

// plain says whether name is a plain file: there, and not a link or a folder.
func plain(name string) bool {
	fi, err := os.Lstat(name)
	return err == nil && fsx.Regular(fi.Mode())
}

// backupPath is where a swap to version to keeps its copy of the database.
func backupPath(o SwapOptions, to string) string {
	return filepath.Join(updateDir(o.Dir), filepath.Base(o.DB)+".before-"+to)
}

// backupOf answers the database copy the swap of journal a took, "" for
// none. The journal says only that one was taken and for which version: the
// path is built here as the swap builds it, in this data folder's update
// folder. The path the journal holds is read as text and never handed to the
// system: its folder counts for nothing (the data folder may be reached by
// another path than when the swap was made), and its last part must be the
// copy's name. ok is false for a journal whose version isn't one, or whose
// copy has any other name.
func backupOf(o SwapOptions, a applying) (path string, ok bool) {
	if a.Backup == "" {
		return "", true
	}
	if v, isVersion := ParseVersion(a.To); !isVersion || v.String() != a.To {
		return "", false
	}
	path = backupPath(o, a.To)
	if filepath.Base(a.Backup) != filepath.Base(path) {
		return "", false
	}
	return path, true
}

func reportPath(dir string) string { return filepath.Join(updateDir(dir), "started") }
func resultPath(dir string) string { return filepath.Join(updateDir(dir), "result.json") }

func readApplying(dir string) (applying, error) {
	var a applying
	b, err := os.ReadFile(applyingPath(dir))
	if err != nil {
		return a, err
	}
	return a, json.Unmarshal(b, &a)
}

// writeResult keeps what a rollback did for the old exe's start to tell.
func writeResult(dir string, o Outcome) {
	b, _ := json.Marshal(o)
	fsx.WriteFileAtomic(resultPath(dir), b, 0o600)
}

// readResult reads, once, what a rollback by another process did.
func readResult(dir string) Outcome {
	var o Outcome
	b, err := os.ReadFile(resultPath(dir))
	if err != nil {
		return o
	}
	os.Remove(resultPath(dir))
	json.Unmarshal(b, &o)
	o.Restart, o.Handed, o.HandBack = false, false, false
	return o
}

// removeBefore removes the copies an earlier swap took.
func removeBefore(dir string) {
	entries, _ := os.ReadDir(updateDir(dir))
	for _, e := range entries {
		if strings.Contains(e.Name(), ".before-") {
			os.Remove(filepath.Join(updateDir(dir), e.Name()))
		}
	}
}

// Started reports in, when a swap started this exe: it serves now. It first
// tells the versions it was updated from and to, for Activity: a new exe
// stopped before it reports in is put back with the database as it was, the
// entry with it, and one stopped after it has the entry.
func Started(dir string, tell func(from, to string)) {
	report := os.Getenv(EnvReport)
	if report == "" {
		return
	}
	os.Unsetenv(EnvReport) // not passed on to what this exe starts
	var a applying
	if b, err := os.ReadFile(applyingPath(dir)); err == nil {
		json.Unmarshal(b, &a)
	}
	// Only a report file in this data folder's update folder is written.
	if report != reportPath(dir) {
		return
	}
	tell(a.From, a.To)
	if err := fsx.WriteFileAtomic(report, []byte("started "+a.To+"\n"), 0o600); err != nil {
		return
	}
	os.Remove(applyingPath(dir))
}

// Relaunch starts exe with args, once the app has stopped: the restart that
// installs a staged update, or the old exe put back. exe is the path the app
// started from, not os.Executable, which may name the file it was renamed to.
func Relaunch(exe string, args []string, stdout, stderr io.Writer) error {
	return launch(exe, args, nil, stdout, stderr)
}

// HandBack starts the old exe, <exe>.old, once the new one has stopped and
// let the data folder go, to put itself back (Outcome.HandBack).
func HandBack(exe string, args []string, stdout, stderr io.Writer) error {
	return launch(exe+".old", args, []string{EnvHandBack + "=1"}, stdout, stderr)
}

// HandedBack says whether this exe is the old one a new one started to put
// itself back (HandBack), and answers the path the app runs from: <exe>
// then, not <exe>.old, which it is renamed from.
func HandedBack(exe string) (string, bool) {
	if os.Getenv(EnvHandBack) == "" {
		return exe, false
	}
	os.Unsetenv(EnvHandBack) // not passed on to what this exe starts
	return strings.CutSuffix(exe, ".old")
}

func launch(exe string, args, env []string, stdout, stderr io.Writer) error {
	cmd := exec.Command(exe, args...)
	if env != nil {
		cmd.Env = append(os.Environ(), env...)
	}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
