package selfupdate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// childEnv tells the test binary, started as a new exe by a swap, how to
// behave: report in, hang, or exit before it has started; or, as "recover",
// to start as the app does over the data folder dirEnv names.
const (
	childEnv = "MG_SELFUPDATE_CHILD"
	dirEnv   = "MG_SELFUPDATE_DIR"
)

func TestMain(m *testing.M) {
	if os.Getenv(childEnv) == "recover" {
		recoverChild(os.Getenv(dirEnv))
		os.Exit(0)
	}
	if report := os.Getenv(EnvReport); report != "" && os.Getenv(childEnv) != "" {
		switch os.Getenv(childEnv) {
		case "ok":
			Started(filepath.Dir(filepath.Dir(report)), func(_, _ string) {})
			os.Exit(0)
		case "hang":
			time.Sleep(time.Minute)
		case "report-hang":
			// Reports in, then hangs until it is stopped.
			Started(filepath.Dir(filepath.Dir(report)), func(_, _ string) {})
			time.Sleep(time.Minute)
		case "migrate":
			// Changes the database, as a migration would, then exits.
			os.WriteFile(filepath.Join(filepath.Dir(filepath.Dir(report)), "grimoire.db"), []byte("migrated by the new build"), 0o644)
		}
		os.Exit(3)
	}
	os.Exit(m.Run())
}

// recoverChild starts as app.Run does, up to the swap and what it says to
// start next, and adds what the swap did to dir's "runs", a line each.
func recoverChild(dir string) {
	exe, _ := os.Executable()
	exe, back := HandedBack(exe)
	out, err := Swap(context.Background(), SwapOptions{Dir: dir, Exe: exe, Version: "v0.9.0", DB: filepath.Join(dir, "grimoire.db"),
		HandedBack: back, Unlock: func() {}, Log: slog.New(slog.DiscardHandler)})
	if err == nil && out.HandBack {
		err = HandBack(exe, nil, nil, nil)
	}
	// Restart isn't followed: the test makes the next start itself.
	run := struct {
		Outcome
		Err string
	}{Outcome: out}
	if err != nil {
		run.Err = err.Error()
	}
	b, _ := json.Marshal(run)
	f, err := os.OpenFile(filepath.Join(dir, "runs"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err == nil {
		f.Write(append(b, '\n'))
		f.Close()
	}
}

// swapDisk is a data folder and an exe folder as a swap leaves them.
type swapDisk struct {
	dir, exe, db string
	oldBytes     []byte // the running build
	newBytes     []byte // the staged one: this test binary, which can run
}

func newSwapDisk(t *testing.T) *swapDisk {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	nb, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	d := &swapDisk{dir: t.TempDir(), oldBytes: []byte("the old build"), newBytes: nb}
	d.exe = filepath.Join(t.TempDir(), ExeName)
	d.db = filepath.Join(d.dir, "grimoire.db")
	os.MkdirAll(updateDir(d.dir), 0o755)
	write(t, d.exe, d.oldBytes)
	write(t, d.db, []byte("the library as it was"))
	return d
}

func write(t *testing.T, p string, b []byte) {
	t.Helper()
	if err := os.WriteFile(p, b, 0o755); err != nil {
		t.Fatal(err)
	}
}

func read(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return "<" + err.Error() + ">"
	}
	return string(b)
}

// stage writes the staged update, as Install leaves it.
func (d *swapDisk) stage(t *testing.T) {
	t.Helper()
	write(t, d.exe+".new", d.newBytes)
	sum := sha256.Sum256(d.newBytes)
	b, _ := json.Marshal(staged{From: "v0.9.0", To: "v0.9.1", Exe: d.exe + ".new", SHA256: hex.EncodeToString(sum[:])})
	write(t, stagedPath(d.dir), b)
}

// journal writes the swap's journal and the database copy, as step 2 leaves
// them.
func (d *swapDisk) journal(t *testing.T) {
	t.Helper()
	backup := filepath.Join(updateDir(d.dir), "grimoire.db.before-v0.9.1")
	write(t, backup, []byte("the library as it was"))
	b, _ := json.Marshal(applying{From: "v0.9.0", To: "v0.9.1", Backup: backup, HandBack: true})
	write(t, applyingPath(d.dir), b)
}

func (d *swapDisk) swap(t *testing.T, ctx context.Context) Outcome {
	t.Helper()
	o, err := d.trySwap(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func (d *swapDisk) trySwap(ctx context.Context) (Outcome, error) {
	return Swap(ctx, d.options())
}

func (d *swapDisk) options() SwapOptions {
	return SwapOptions{Dir: d.dir, Exe: d.exe, Version: "v0.9.0", DB: d.db, Wait: 30 * time.Second,
		Copy:   func(_ context.Context, db, dst string) error { return os.WriteFile(dst, []byte(read(db)), 0o644) },
		Unlock: func() {}, Log: slog.New(slog.DiscardHandler)}
}

// handBack starts the old build as the new one hands back to it: it puts
// itself back, and starts again as itself.
func (d *swapDisk) handBack(t *testing.T) Outcome {
	t.Helper()
	o := d.options()
	o.HandedBack = true
	out, err := Swap(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Restart {
		t.Fatalf("it doesn't start again: %+v", out)
	}
	return out
}

// The old build, put back: its exe, the database copy, no journal.
func (d *swapDisk) oldIsBack(t *testing.T) {
	t.Helper()
	if read(d.exe) != string(d.oldBytes) || read(d.db) != "the library as it was" {
		t.Fatalf("not put back: exe %d bytes, database %q", len(read(d.exe)), read(d.db))
	}
	if _, err := os.Stat(applyingPath(d.dir)); err == nil {
		t.Fatal("the journal is left")
	}
}

// A stop at each step of a swap, then a start: the old build carries on as
// it was, or the new one that had started stays (docs/conventions.md,
// "Tests"; issue #111's review).
func TestASwapStoppedAtEachStepIsRecovered(t *testing.T) {
	t.Setenv(childEnv, "ok")

	t.Run("after the journal, before the renames: the swap is made again", func(t *testing.T) {
		d := newSwapDisk(t)
		d.stage(t)
		d.journal(t)
		if o := d.swap(t, t.Context()); !o.Handed {
			t.Fatalf("%+v", o)
		}
		if read(d.exe) != string(d.newBytes) || read(d.exe+".old") != string(d.oldBytes) {
			t.Fatal("not swapped")
		}
	})

	t.Run("after the first rename: the old exe is put back, then swapped", func(t *testing.T) {
		d := newSwapDisk(t)
		d.stage(t)
		d.journal(t)
		os.Rename(d.exe, d.exe+".old")
		if o := d.swap(t, t.Context()); !o.Handed {
			t.Fatalf("%+v", o)
		}
		if read(d.exe) != string(d.newBytes) || read(d.exe+".old") != string(d.oldBytes) {
			t.Fatal("not swapped")
		}
	})

	t.Run("after both renames, before the new one reported: the old one is put back and starts", func(t *testing.T) {
		d := newSwapDisk(t)
		d.journal(t)
		write(t, d.exe+".old", d.oldBytes)
		write(t, d.exe, d.newBytes)
		write(t, d.db, []byte("half migrated"))
		// The start is the new build's, started by the person: it puts the
		// database copy back and hands back to the old one, which it can't
		// put back itself.
		if o := d.swap(t, t.Context()); !o.HandBack || o.Restart || o.RolledBack != "" {
			t.Fatalf("%+v", o)
		}
		if read(d.exe) != string(d.newBytes) || read(d.exe+".old") != string(d.oldBytes) {
			t.Fatal("the new build changed what it can't finish")
		}
		if read(d.db) != "the library as it was" {
			t.Fatalf("the old build is started on a database that holds %q", read(d.db))
		}
		if o := d.handBack(t); o.RolledBack == "" {
			t.Fatalf("%+v", o)
		}
		d.oldIsBack(t)
		// The old one, started again, says what happened, once.
		if o := d.swap(t, t.Context()); o.RolledBack != "Model Grimoire stopped before the new version had started" || o.Restart {
			t.Fatalf("the old one heard %+v", o)
		}
		if o := d.swap(t, t.Context()); o.RolledBack != "" {
			t.Fatalf("told twice: %+v", o)
		}
	})

	t.Run("after both renames, before the staged note went: the old one is put back and says so", func(t *testing.T) {
		d := newSwapDisk(t)
		d.stage(t)
		d.journal(t)
		os.Rename(d.exe, d.exe+".old")
		os.Rename(d.exe+".new", d.exe)
		if o := d.swap(t, t.Context()); !o.HandBack {
			t.Fatalf("%+v", o)
		}
		d.handBack(t)
		d.oldIsBack(t)
		if o := d.swap(t, t.Context()); o.RolledBack == "" || o.Dropped != "" {
			t.Fatalf("the old one heard %+v", o)
		}
	})

	t.Run("after both renames, with a report an update before left: the old one is put back", func(t *testing.T) {
		d := newSwapDisk(t)
		d.journal(t)
		write(t, d.exe+".old", d.oldBytes)
		write(t, d.exe, d.newBytes)
		write(t, d.db, []byte("half migrated"))
		write(t, reportPath(d.dir), []byte("started v0.9.0\n")) // the update to v0.9.0
		if o := d.swap(t, t.Context()); !o.HandBack {
			t.Fatalf("an unproven exe was kept: %+v", o)
		}
		d.handBack(t)
		d.oldIsBack(t)
	})

	t.Run("after the new one reported in: it stays, and the old exe goes", func(t *testing.T) {
		d := newSwapDisk(t)
		d.journal(t)
		write(t, d.exe+".old", d.oldBytes)
		write(t, d.exe, d.newBytes)
		write(t, reportPath(d.dir), []byte("started v0.9.1\n"))
		if o := d.swap(t, t.Context()); o.Restart || o.RolledBack != "" {
			t.Fatalf("%+v", o)
		}
		if _, err := os.Stat(d.exe + ".old"); err == nil {
			t.Fatal("the old exe is kept")
		}
		if read(d.exe) != string(d.newBytes) {
			t.Fatal("the new exe went")
		}
	})

	t.Run("an old exe is kept until the new one has started once", func(t *testing.T) {
		d := newSwapDisk(t)
		d.journal(t)
		write(t, d.exe+".old", d.oldBytes)
		write(t, d.exe, d.newBytes)
		d.swap(t, t.Context())
		if read(d.exe+".old") != string(d.oldBytes) {
			t.Fatal("the old build was lost")
		}
	})
}

// The database copy a rollback puts back is read only at the name the swap
// writes it under, in the data folder's update folder: what the journal holds
// is never a path to open. A journal whose copy has another name, or whose
// version isn't one, is removed, by the new build and by an old one handed
// back to, and the database and both exes stay as they are: the old exe goes
// at a later start, as after any swap.
func TestAJournalThatNamesAnotherFileIsRefused(t *testing.T) {
	sep := string(filepath.Separator)
	cases := []struct {
		name    string
		journal func(d *swapDisk, elsewhere string) applying
		// folder makes the copy's name a folder, so a path written through it
		// and up again leads out of the update folder on every system.
		folder bool
	}{
		{"a file outside the data folder", func(d *swapDisk, elsewhere string) applying {
			return applying{From: "v0.9.0", To: "v0.9.1", Backup: filepath.Join(elsewhere, "a file"), HandBack: true}
		}, false},
		{"another file of the update folder", func(d *swapDisk, elsewhere string) applying {
			return applying{From: "v0.9.0", To: "v0.9.1", Backup: filepath.Join(updateDir(d.dir), "told"), HandBack: true}
		}, false},
		{"a version that leaves the update folder", func(d *swapDisk, elsewhere string) applying {
			// Written as it would be in a file, not cleaned: the path it
			// makes is the file beside the data folder.
			to := "v0.9.1" + sep + ".." + sep + ".." + sep + ".." + sep + filepath.Base(elsewhere) + sep + "a file"
			return applying{From: "v0.9.0", To: to, Backup: updateDir(d.dir) + sep + "grimoire.db.before-" + to, HandBack: true}
		}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := newSwapDisk(t)
			elsewhere := filepath.Join(filepath.Dir(d.dir), "elsewhere")
			os.MkdirAll(elsewhere, 0o755)
			for _, p := range []string{filepath.Join(elsewhere, "a file"), filepath.Join(updateDir(d.dir), "told")} {
				write(t, p, []byte("another file"))
			}
			if copied := filepath.Join(updateDir(d.dir), "grimoire.db.before-v0.9.1"); c.folder {
				os.MkdirAll(copied, 0o755)
			} else {
				write(t, copied, []byte("the library as it was"))
			}
			write(t, d.exe, d.newBytes)
			write(t, d.exe+".old", d.oldBytes)
			write(t, d.db, []byte("the library as it is"))
			j := c.journal(d, elsewhere)
			if read(j.Backup) != "another file" {
				t.Fatalf("the journal names %q, which holds %q", j.Backup, read(j.Backup))
			}
			b, _ := json.Marshal(j)
			asItWas := func(who string, o Outcome) {
				t.Helper()
				if o.HandBack || o.RolledBack != "" {
					t.Fatalf("%s took the journal's word: %+v", who, o)
				}
				if read(d.db) != "the library as it is" || read(d.exe) != string(d.newBytes) || read(d.exe+".old") != string(d.oldBytes) {
					t.Fatalf("%s changed the database to %q, the exe to %d bytes, the old exe to %d", who, read(d.db), len(read(d.exe)), len(read(d.exe+".old")))
				}
				if _, err := os.Stat(applyingPath(d.dir)); err == nil {
					t.Fatalf("%s left the journal", who)
				}
			}

			write(t, applyingPath(d.dir), b)
			asItWas("the new build", d.swap(t, t.Context()))

			write(t, applyingPath(d.dir), b)
			asItWas("the old build handed back to", d.handBack(t))

			// A later start, with no journal: the old exe's work is done.
			d.swap(t, t.Context())
			if _, err := os.Stat(d.exe + ".old"); err == nil {
				t.Fatal("the old exe is kept at a start with no journal")
			}
		})
	}
}

// A journal refused leaves a staged note too: that start changes nothing but
// the journal.
func TestAJournalRefusedLeavesTheStagedNote(t *testing.T) {
	d := newSwapDisk(t)
	write(t, d.exe, d.newBytes)
	write(t, d.exe+".old", d.oldBytes)
	// As a swap stopped after its renames leaves it: the note, its exe moved.
	note, _ := json.Marshal(staged{From: "v0.9.0", To: "v0.9.1", Exe: d.exe + ".new"})
	write(t, stagedPath(d.dir), note)
	b, _ := json.Marshal(applying{From: "v0.9.0", To: "v0.9.1", Backup: filepath.Join(updateDir(d.dir), "told"), HandBack: true})
	write(t, applyingPath(d.dir), b)
	if o := d.swap(t, t.Context()); o.HandBack || o.RolledBack != "" || o.Dropped != "" {
		t.Fatalf("%+v", o)
	}
	if _, err := os.Stat(applyingPath(d.dir)); err == nil {
		t.Fatal("the journal is left")
	}
	if read(stagedPath(d.dir)) != string(note) {
		t.Fatalf("the staged note holds %q", read(stagedPath(d.dir)))
	}
}

// The staged note a refused journal leaves is the note of the swap that put
// the running build in place, its exe moved there. The next start, with no
// journal, removes it without a word: it isn't an update that wasn't
// installed, and Activity isn't told to install the version that runs.
func TestAStagedNoteOfTheBuildRunningIsRemovedWithoutAWord(t *testing.T) {
	d := newSwapDisk(t)
	write(t, d.exe, d.newBytes)
	write(t, d.exe+".old", d.oldBytes)
	note, _ := json.Marshal(staged{From: "v0.9.0", To: "v0.9.1", Exe: d.exe + ".new"})
	write(t, stagedPath(d.dir), note)
	b, _ := json.Marshal(applying{From: "v0.9.0", To: "v0.9.1", Backup: filepath.Join(updateDir(d.dir), "told"), HandBack: true})
	write(t, applyingPath(d.dir), b)
	o := d.options()
	o.Version = "v0.9.1"                            // the exe in place, which runs, is the new build
	if _, err := Swap(t.Context(), o); err != nil { // refuses the journal
		t.Fatal(err)
	}
	next, err := Swap(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	if next.Dropped != "" {
		t.Fatalf("the next start of %s says the update to %s wasn't installed: %s", o.Version, next.To, next.Dropped)
	}
	if _, err := os.Stat(stagedPath(d.dir)); err == nil {
		t.Fatal("the staged note is left")
	}
	if read(d.exe) != string(d.newBytes) {
		t.Fatal("the exe changed")
	}
}

// releasedHandBack is the old build a new one hands back to, as each release
// from v0.9.2 to v0.13.5 does it: it looks at the library first, and stops
// on one a newer build saved, in its file or its WAL; then it opens the
// database copy at the path the journal holds, as written, and writes it
// over the database, goes back to its place and removes the journal.
func (d *swapDisk) releasedHandBack() error {
	if _, err := os.Stat(d.db + "-wal"); err == nil || read(d.db) != "the library as it was" {
		return errors.New("the old build can't start: the library was saved by a newer version")
	}
	a, err := readApplying(d.dir)
	if err != nil {
		return err
	}
	if a.Backup != "" {
		b, err := os.ReadFile(a.Backup)
		if err != nil {
			return err
		}
		if err := os.WriteFile(d.db, b, 0o644); err != nil {
			return err
		}
	}
	if err := os.Rename(d.exe+".old", d.exe); err != nil {
		return err
	}
	return os.Remove(applyingPath(d.dir))
}

// A journal is a swap's by what it says as text: its version and its copy's
// name. Where it says the copy's folder is counts for nothing and is never
// looked up, so a swap stopped half way is put back though the data folder
// is reached by another path since, and whatever is at the path the journal
// holds: the copy put back is the one in this data folder's update folder.
// An old exe of an earlier release opens the path the journal holds, so the
// new build writes this data folder's own into the journal before it hands
// back.
func TestAJournalIsTakenWhereverItSaysItsFolderIs(t *testing.T) {
	cases := []struct {
		name string
		// folder is where the journal says the copy is; it may move d.
		folder func(t *testing.T, d *swapDisk) string
	}{
		{"the data folder under the name it had before it moved", func(t *testing.T, d *swapDisk) string {
			was := updateDir(d.dir)
			moved := filepath.Join(filepath.Dir(d.dir), "moved")
			if err := os.Rename(d.dir, moved); err != nil {
				t.Fatal(err)
			}
			d.dir, d.db = moved, filepath.Join(moved, "grimoire.db")
			return was
		}},
		{"a folder that isn't there", func(t *testing.T, d *swapDisk) string {
			return filepath.Join(t.TempDir(), "gone")
		}},
		{"a folder on a share", func(t *testing.T, d *swapDisk) string {
			return "//host.invalid/share/update"
		}},
		{"another folder, holding a file of the copy's name", func(t *testing.T, d *swapDisk) string {
			other := t.TempDir()
			write(t, filepath.Join(other, "grimoire.db.before-v0.9.1"), []byte("another file"))
			return other
		}},
		{"another name for the update folder, a link", func(t *testing.T, d *swapDisk) string {
			link := filepath.Join(t.TempDir(), "another name")
			if err := os.Symlink(updateDir(d.dir), link); err != nil {
				t.Skip(err)
			}
			return link
		}},
	}
	olds := []struct {
		name     string
		handBack func(t *testing.T, d *swapDisk)
	}{
		{"handing back to a released build", func(t *testing.T, d *swapDisk) {
			if err := d.releasedHandBack(); err != nil {
				t.Fatalf("the old build didn't put itself back: %v", err)
			}
		}},
		{"handing back to this build", func(t *testing.T, d *swapDisk) {
			if o := d.handBack(t); o.RolledBack == "" {
				t.Fatalf("the old build didn't put itself back: %+v", o)
			}
		}},
	}
	for _, c := range cases {
		for _, old := range olds {
			t.Run(c.name+", "+old.name, func(t *testing.T) {
				d := newSwapDisk(t)
				write(t, filepath.Join(updateDir(d.dir), "grimoire.db.before-v0.9.1"), []byte("the library as it was"))
				write(t, d.exe, d.newBytes)
				write(t, d.exe+".old", d.oldBytes)
				write(t, d.db, []byte("half migrated"))
				folder := c.folder(t, d)
				b, _ := json.Marshal(applying{From: "v0.9.0", To: "v0.9.1", Backup: folder + string(filepath.Separator) + "grimoire.db.before-v0.9.1", HandBack: true})
				write(t, applyingPath(d.dir), b)
				if o := d.swap(t, t.Context()); !o.HandBack {
					t.Fatalf("the new build didn't hand back: %+v", o)
				}
				old.handBack(t, d)
				d.oldIsBack(t)
			})
		}
	}
}

// The new build puts the database copy back itself before it hands back: an
// old exe of a release up to v0.13.5 looks at the library before it puts the
// copy back, and stops on one the new build migrated. A stop at each step of
// that put-back, then a start, which is the new build's again: it is done
// from the start, to the same end, the copy still there for the old exe,
// which finishes as it does and writes the same copy once more.
func TestAPutBackBeforeAHandBackStoppedAtEachStepIsFinished(t *testing.T) {
	migrated := []byte("migrated by the new build")
	cases := []struct {
		name string
		left func(t *testing.T, d *swapDisk) // what the stop leaves
	}{
		{"before it began", func(t *testing.T, d *swapDisk) {
			write(t, d.db, migrated)
			write(t, d.db+"-wal", []byte("the new build's"))
			write(t, d.db+"-shm", []byte("the new build's"))
		}},
		{"after the WAL went", func(t *testing.T, d *swapDisk) {
			write(t, d.db, migrated)
			write(t, d.db+"-shm", []byte("the new build's"))
		}},
		{"after the WAL and the SHM went", func(t *testing.T, d *swapDisk) {
			write(t, d.db, migrated)
		}},
		{"with the copy half written beside the database", func(t *testing.T, d *swapDisk) {
			write(t, d.db, migrated)
			write(t, filepath.Join(d.dir, ".grimoire.db.tmp-1234"), []byte("the library as"))
		}},
		{"after the copy was in, before the old exe was started", func(t *testing.T, d *swapDisk) {
			write(t, d.db, []byte("the library as it was"))
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := newSwapDisk(t)
			d.journal(t)
			write(t, d.exe+".old", d.oldBytes)
			write(t, d.exe, d.newBytes)
			c.left(t, d)
			// Twice: stopped again before the old exe ran, a start does
			// the same.
			for range 2 {
				if o := d.swap(t, t.Context()); !o.HandBack {
					t.Fatalf("the new build didn't hand back: %+v", o)
				}
				if read(d.db) != "the library as it was" {
					t.Fatalf("the old exe is started on a database that holds %q", read(d.db))
				}
				for _, p := range []string{d.db + "-wal", d.db + "-shm"} {
					if _, err := os.Stat(p); err == nil {
						t.Fatalf("%s, the new build's, is left beside the copy", filepath.Base(p))
					}
				}
				// The rest is the old exe's: the exes, the journal, and the
				// copy for its own put-back.
				if read(d.exe) != string(d.newBytes) || read(d.exe+".old") != string(d.oldBytes) {
					t.Fatal("the new build changed an exe")
				}
				if _, err := os.Stat(applyingPath(d.dir)); err != nil {
					t.Fatal("the journal went before the old exe was back")
				}
				if got := read(filepath.Join(updateDir(d.dir), "grimoire.db.before-v0.9.1")); got != "the library as it was" {
					t.Fatalf("the copy holds %q", got)
				}
			}
			if err := d.releasedHandBack(); err != nil {
				t.Fatal(err)
			}
			d.oldIsBack(t)
		})
	}
}

// The copy put back is a plain file: a link at its name is followed nowhere,
// the rollback fails, and the database stays as it is.
func TestARollbackPutsBackOnlyAPlainFile(t *testing.T) {
	d := newSwapDisk(t)
	other := filepath.Join(t.TempDir(), "another file")
	write(t, other, []byte("another file"))
	backup := filepath.Join(updateDir(d.dir), "grimoire.db.before-v0.9.1")
	if err := os.Symlink(other, backup); err != nil {
		t.Skip(err)
	}
	b, _ := json.Marshal(applying{From: "v0.9.0", To: "v0.9.1", Backup: backup, HandBack: true})
	write(t, applyingPath(d.dir), b)
	write(t, d.exe+".old", d.oldBytes)
	write(t, d.exe, d.newBytes)
	write(t, d.db, []byte("half migrated"))
	o := d.options()
	o.HandedBack = true
	if out, err := Swap(t.Context(), o); err == nil {
		t.Fatalf("a link was put back: %+v", out)
	}
	if read(d.db) != "half migrated" || read(d.exe) != string(d.newBytes) {
		t.Fatalf("the database holds %q, the exe %d bytes", read(d.db), len(read(d.exe)))
	}
}

// A swap a stop interrupted whose database copy is gone, or isn't a plain
// file, has no way back: the new build doesn't hand back to an old one that
// can only fail, or that follows a link. It stays, with the database as it
// is, and says so; the old exe stays until the new one has served, as after
// a swap from a build that can't take a hand-back.
func TestASwapWhoseCopyIsGoneKeepsTheNewBuild(t *testing.T) {
	cases := []struct {
		name string
		copy func(t *testing.T, backup, other string)
	}{
		{"gone", func(t *testing.T, backup, other string) {}},
		{"a link to another file", func(t *testing.T, backup, other string) {
			if err := os.Symlink(other, backup); err != nil {
				t.Skip(err)
			}
		}},
		{"a folder", func(t *testing.T, backup, other string) {
			if err := os.Mkdir(backup, 0o755); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv(EnvReport, "") // the start sets it; put back after
			d := newSwapDisk(t)
			backup := filepath.Join(updateDir(d.dir), "grimoire.db.before-v0.9.1")
			other := filepath.Join(t.TempDir(), "another file")
			write(t, other, []byte("another file"))
			c.copy(t, backup, other)
			b, _ := json.Marshal(applying{From: "v0.9.0", To: "v0.9.1", Backup: backup, HandBack: true})
			write(t, applyingPath(d.dir), b)
			write(t, d.exe+".old", d.oldBytes)
			write(t, d.exe, d.newBytes)
			write(t, d.db, []byte("half migrated"))
			// Twice: stopped again before it serves, a start does the same.
			for range 2 {
				o := d.swap(t, t.Context())
				if o.HandBack || o.Restart || o.RolledBack != "" {
					t.Fatalf("the new build handed back with no copy to put back: %+v", o)
				}
				if !o.Kept || o.From != "v0.9.0" || o.To != "v0.9.1" {
					t.Fatalf("it doesn't say it was kept: %+v", o)
				}
				if read(d.exe) != string(d.newBytes) || read(d.db) != "half migrated" || read(other) != "another file" {
					t.Fatalf("the exe holds %d bytes, the database %q, the other file %q", len(read(d.exe)), read(d.db), read(other))
				}
				if read(d.exe+".old") != string(d.oldBytes) {
					t.Fatal("the old build went before the new one had served")
				}
				os.Setenv(EnvReport, "")
			}
			// It serves, says so, and the old exe goes at the next start.
			d.swap(t, t.Context())
			var told string
			Started(d.dir, func(from, to string) { told = from + " to " + to })
			if told != "v0.9.0 to v0.9.1" {
				t.Fatalf("Activity heard %q", told)
			}
			if _, err := os.Stat(applyingPath(d.dir)); err == nil {
				t.Fatal("the journal is left")
			}
			if o := d.swap(t, t.Context()); o.Kept {
				t.Fatalf("it says it was kept once more: %+v", o)
			}
			if _, err := os.Stat(d.exe + ".old"); err == nil {
				t.Fatal("the old exe is kept")
			}
			if read(d.exe) != string(d.newBytes) {
				t.Fatal("the new exe went")
			}
		})
	}
}

// Where releases are installed by hand no swap left an <exe>.old: a start
// with nothing staged keeps a file of that name, which is the person's.
func TestAStartKeepsAnOldExeWhereReleasesAreInstalledByHand(t *testing.T) {
	d := newSwapDisk(t)
	write(t, d.exe+".old", []byte("kept by hand"))
	o := d.options()
	o.ByHand = true
	if _, err := Swap(t.Context(), o); err != nil {
		t.Fatal(err)
	}
	if read(d.exe+".old") != "kept by hand" {
		t.Fatalf("the file kept as .old holds %q", read(d.exe+".old"))
	}
}

// A swap from v0.9.0 or v0.9.1, which can't take a hand-back, both exes
// stopped before the new one reported in: the new one stays, with the
// database as it is, its copy kept, and the old exe until the new one has
// served.
func TestASwapFromABuildThatCantTakeAHandBackKeepsTheNewOne(t *testing.T) {
	t.Setenv(EnvReport, "") // the swap sets it; put back after
	d := newSwapDisk(t)
	backup := filepath.Join(updateDir(d.dir), "grimoire.db.before-v0.9.1")
	write(t, backup, []byte("the library as it was"))
	b, _ := json.Marshal(map[string]string{"from": "v0.9.0", "to": "v0.9.1", "backup": backup}) // v0.9.0's journal
	write(t, applyingPath(d.dir), b)
	write(t, d.exe+".old", d.oldBytes)
	write(t, d.exe, d.newBytes)
	write(t, d.db, []byte("half migrated"))
	if o := d.swap(t, t.Context()); o.HandBack || o.Restart || o.RolledBack != "" {
		t.Fatalf("%+v", o)
	}
	if read(d.exe) != string(d.newBytes) || read(d.db) != "half migrated" || read(backup) != "the library as it was" {
		t.Fatal("the new build wasn't kept as it was")
	}
	// Stopped again before it serves: the old exe is still there.
	os.Setenv(EnvReport, "")
	d.swap(t, t.Context())
	if read(d.exe+".old") != string(d.oldBytes) {
		t.Fatal("the old build went before the new one had served")
	}
	// It serves, says so, and the old exe goes at the next start.
	var told string
	Started(d.dir, func(from, to string) { told = from + " to " + to })
	if told != "v0.9.0 to v0.9.1" {
		t.Fatalf("Activity heard %q", told)
	}
	if _, err := os.Stat(applyingPath(d.dir)); err == nil {
		t.Fatal("the journal is left")
	}
	d.swap(t, t.Context())
	if _, err := os.Stat(d.exe + ".old"); err == nil {
		t.Fatal("the old exe is kept")
	}
	if read(d.exe) != string(d.newBytes) {
		t.Fatal("the new exe went")
	}
}

// v0.9.0 stopped after its renames, before it removed the staged note: the
// new build kept says nothing of an update not installed.
func TestASwapFromABuildThatCantTakeAHandBackLeavesNoStagedNote(t *testing.T) {
	t.Setenv(EnvReport, "")
	d := newSwapDisk(t)
	d.stage(t)
	b, _ := json.Marshal(map[string]string{"from": "v0.9.0", "to": "v0.9.1"}) // v0.9.0's journal
	write(t, applyingPath(d.dir), b)
	os.Rename(d.exe, d.exe+".old")
	os.Rename(d.exe+".new", d.exe)
	o := d.options()
	o.Version = "v0.9.1" // the new build runs
	out, err := Swap(t.Context(), o)
	if err != nil || out.Dropped != "" || out.HandBack {
		t.Fatalf("%+v, %v", out, err)
	}
	if _, err := os.Stat(stagedPath(d.dir)); err == nil {
		t.Fatal("the staged note is left")
	}
}

// Stopped while the new one starts, the old one stops it and puts itself
// back: the new one never proved it starts.
func TestAStopDuringTheWaitRollsBack(t *testing.T) {
	t.Setenv(childEnv, "hang")
	d := newSwapDisk(t)
	d.stage(t)
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(300*time.Millisecond, cancel)
	o := d.swap(t, ctx)
	if o.Handed || o.RolledBack != "Model Grimoire was closed before the new version had started" {
		t.Fatalf("%+v", o)
	}
	d.oldIsBack(t)
}

// A new build that exits before it reports in is rolled back, saying how it
// ended.
func TestANewBuildThatExitsIsRolledBack(t *testing.T) {
	t.Setenv(childEnv, "broken")
	d := newSwapDisk(t)
	d.stage(t)
	o := d.swap(t, t.Context())
	if o.RolledBack != "it closed during startup (exit code 3)" {
		t.Fatalf("%+v", o)
	}
	d.oldIsBack(t)
	if read(d.exe+".broken") != string(d.newBytes) {
		t.Fatal("the broken build isn't kept aside")
	}
}

// A rollback that fails part way, here as the database's WAL can't be
// removed, is finished at the next start: the old build comes back with the
// database copy, never the database the new build migrated.
func TestARollbackThatFailsIsFinishedAtTheNextStart(t *testing.T) {
	t.Setenv(childEnv, "migrate")
	d := newSwapDisk(t)
	d.stage(t)
	os.MkdirAll(filepath.Join(d.db+"-wal", "held"), 0o755) // a folder: it can't be removed
	if _, err := d.trySwap(t.Context()); err == nil {
		t.Fatal("the rollback didn't fail")
	}
	os.RemoveAll(d.db + "-wal")
	// The next start, of the new exe still in place, hands back.
	if o := d.swap(t, t.Context()); !o.HandBack {
		t.Fatalf("%+v", o)
	}
	if o := d.handBack(t); o.RolledBack == "" {
		t.Fatalf("%+v", o)
	}
	d.oldIsBack(t)
}

// A rollback whose old exe can't be put back leaves the new one in its
// place, never no exe: its next start hands back again.
func TestARollbackLeavesAnExeInPlace(t *testing.T) {
	t.Setenv(childEnv, "migrate")
	d := newSwapDisk(t)
	d.stage(t)
	held := d.exe + ".old"
	var release func()
	o := SwapOptions{Dir: d.dir, Exe: d.exe, Version: "v0.9.0", DB: d.db, Wait: 30 * time.Second, Retry: time.Millisecond,
		Copy:   func(_ context.Context, db, dst string) error { return os.WriteFile(dst, []byte(read(db)), 0o644) },
		Unlock: func() { release = hold(t, held, d.oldBytes) }, // once both renames are made
		Log:    slog.New(slog.DiscardHandler)}
	if _, err := Swap(t.Context(), o); err == nil {
		t.Fatal("the rollback didn't fail")
	}
	if read(d.exe) != string(d.newBytes) {
		t.Fatalf("no exe in its place: %q", read(d.exe))
	}
	release()
	if o := d.swap(t, t.Context()); !o.HandBack {
		t.Fatalf("%+v", o)
	}
	if o := d.handBack(t); o.RolledBack == "" {
		t.Fatalf("%+v", o)
	}
	d.oldIsBack(t)
}

// An old exe held for a moment, as Windows may hold one just stopped, is put
// back once it is let go, within Retry.
func TestARollbackWaitsForAnExeHeldAMoment(t *testing.T) {
	t.Setenv(childEnv, "migrate")
	d := newSwapDisk(t)
	d.stage(t)
	o := SwapOptions{Dir: d.dir, Exe: d.exe, Version: "v0.9.0", DB: d.db, Wait: 30 * time.Second, Retry: time.Minute,
		Copy: func(_ context.Context, db, dst string) error { return os.WriteFile(dst, []byte(read(db)), 0o644) },
		Unlock: func() {
			// Let go of it from another goroutine, waited for before the test
			// ends: a rollback that fails returns before 300 ms, and its
			// folder must still be there to put the exe back in.
			release, let := hold(t, d.exe+".old", d.oldBytes), make(chan struct{})
			go func() { defer close(let); time.Sleep(300 * time.Millisecond); release() }()
			t.Cleanup(func() { <-let })
		},
		Log: slog.New(slog.DiscardHandler)}
	if out, err := Swap(t.Context(), o); err != nil || out.RolledBack == "" {
		t.Fatalf("%+v %v", out, err)
	}
	d.oldIsBack(t)
}

// hold keeps the file at p from being renamed, as an antivirus may on
// Windows, until release: there, a file open for reading can't be; elsewhere
// a folder stands in for it, which can't be renamed over a file. release
// puts it back as b, and may be called from another goroutine.
func hold(t *testing.T, p string, b []byte) (release func()) {
	t.Helper()
	if runtime.GOOS == "windows" {
		f, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		return func() { f.Close() }
	}
	os.Remove(p)
	os.MkdirAll(filepath.Join(p, "held"), 0o755)
	return func() {
		os.RemoveAll(p)
		if err := os.WriteFile(p, b, 0o755); err != nil {
			t.Error(err) // not Fatal, which must be called from the test's goroutine
		}
	}
}

// Recovery runs in the new exe, from <exe> itself, which Windows won't rename
// over while it runs: it hands back to the old one, which puts itself back
// with its database, and the next start runs as the old one (#135). Both
// exes are this test binary, copied, the old one marked by a few bytes after
// its end.
func TestRecoveryFromTheExeItselfPutsTheOldOneBack(t *testing.T) {
	t.Setenv(childEnv, "recover")
	d := newSwapDisk(t)
	d.oldBytes = append(slices.Clone(d.newBytes), "the old build"...)
	d.journal(t)
	write(t, d.exe, d.newBytes)
	write(t, d.exe+".old", d.oldBytes)
	write(t, d.db, []byte("half migrated"))
	// The old exe, started by the new one, may still be ending: Windows
	// won't remove its file until it has.
	t.Cleanup(func() {
		waitUntil(t, "the old exe to end", func() bool {
			err := os.Remove(d.exe)
			return err == nil || errors.Is(err, fs.ErrNotExist)
		})
	})
	runs := filepath.Join(d.dir, "runs")
	start := func() {
		t.Helper()
		cmd := exec.Command(d.exe)
		cmd.Env = append(os.Environ(), dirEnv+"="+d.dir)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, b)
		}
	}
	type run struct {
		Outcome
		Err string
	}
	read := func() []run {
		var out []run
		b, _ := os.ReadFile(runs)
		for line := range strings.Lines(string(b)) {
			var r run
			json.Unmarshal([]byte(line), &r)
			out = append(out, r)
		}
		return out
	}

	start() // the person starts the new build
	waitUntil(t, "the old exe to put itself back", func() bool {
		r := read()
		return len(r) == 2 || len(r) == 1 && !r[0].HandBack // or nothing to wait for
	})
	if r := read(); !r[0].HandBack || r[0].Err != "" || !r[1].Restart || r[1].Err != "" || r[1].RolledBack == "" {
		t.Fatalf("%+v", r)
	}
	d.oldIsBack(t)
	if _, err := os.Stat(d.exe + ".old"); err == nil {
		t.Fatal("the old exe is left beside it")
	}
	if b, _ := os.ReadFile(d.exe + ".broken"); !bytes.Equal(b, d.newBytes) {
		t.Fatal("the new build isn't kept aside")
	}

	start() // the next start, as the restart that follows makes it
	r := read()
	if len(r) != 3 || r[2].Err != "" || r[2].RolledBack != "Model Grimoire stopped before the new version had started" || r[2].Restart || r[2].HandBack {
		t.Fatalf("the next start: %+v", r)
	}
	d.oldIsBack(t)
}

// A new build stopped in the moment after it reported in had started: it
// stays, as it does when the old one reads its report first, and its journal,
// gone already, isn't looked for (desktop#1).
func TestANewBuildStoppedAsItReportsInStays(t *testing.T) {
	t.Setenv(childEnv, "report-hang")
	d := newSwapDisk(t)
	d.stage(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		// Every millisecond, not 20: the stop must come before the swap's
		// own look, every 100 ms, would find the report.
		for !started(reportPath(d.dir), "v0.9.1") && ctx.Err() == nil {
			time.Sleep(time.Millisecond)
		}
		cancel()
	}()
	o := d.swap(t, ctx)
	if !o.Handed || o.RolledBack != "" {
		t.Fatalf("%+v", o)
	}
	if read(d.exe) != string(d.newBytes) {
		t.Fatal("the new build was put back")
	}
}

// A rollback whose journal is gone, removed by the new exe as it reported in
// a moment before it was stopped, is done all the same (desktop#1).
func TestARollbackWithoutItsJournalIsDone(t *testing.T) {
	d := newSwapDisk(t)
	backup := filepath.Join(updateDir(d.dir), "grimoire.db.before-v0.9.1")
	write(t, backup, []byte("the library as it was"))
	write(t, d.exe+".old", d.oldBytes)
	write(t, d.exe, d.newBytes)
	write(t, d.db, []byte("migrated"))
	if err := rollBack(d.options(), backup); err != nil {
		t.Fatal(err)
	}
	d.oldIsBack(t)
}

// A rollback streams its copies of the database and the new exe: a
// library's database may be gigabytes, and neither is read whole
// (desktop#2).
func TestARollbackStreamsItsCopies(t *testing.T) {
	d := newSwapDisk(t)
	backup := filepath.Join(updateDir(d.dir), "grimoire.db.before-v0.9.1")
	const size = 32 << 20
	for _, p := range []string{backup, d.exe} {
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		f.Truncate(size)
		f.Close()
	}
	write(t, d.exe+".old", d.oldBytes)
	write(t, applyingPath(d.dir), []byte("{}"))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if err := rollBack(d.options(), backup); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; n > size/8 {
		t.Fatalf("%d MiB allocated to copy two files of %d MiB", n>>20, size>>20)
	}
	for _, p := range []string{d.db, d.exe + ".broken"} {
		if fi, err := os.Stat(p); err != nil || fi.Size() != size {
			t.Fatalf("%s not copied whole: %v", p, err)
		}
	}
	if read(d.exe) != string(d.oldBytes) {
		t.Fatal("the old exe isn't back")
	}
}

// waitUntil polls what it waits for, every 20 ms, up to a minute: the
// processes it watches run outside the test (docs/conventions.md, "Tests").
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); !cond(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// A new exe whose report lands after the wait's last look, as its time runs
// out, is left running: it has started, and nobody asked it to stop.
func TestANewBuildThatReportsInAsItsTimeRunsOutRuns(t *testing.T) {
	d := newSwapDisk(t)
	report := reportPath(d.dir)
	write(t, report, []byte("started v0.9.1\n"))
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self)
	cmd.Env = append(os.Environ(), childEnv+"=hang", EnvReport+"="+report)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// Its time runs out before the first look, 100 ms in.
	if why, again := wait(t.Context(), cmd, report, "v0.9.1", time.Millisecond); why != "" || again {
		t.Fatalf("%q, again %v", why, again)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatalf("it was stopped: %v", err)
	}
}

// A new exe says in Activity that it was updated before it reports in: one
// stopped between the two is put back with the database as it was, the
// entry with it, and none is left without it.
func TestANewBuildTellsActivityBeforeItReportsIn(t *testing.T) {
	d := newSwapDisk(t)
	d.journal(t)
	t.Setenv(EnvReport, reportPath(d.dir))
	told := ""
	Started(d.dir, func(from, to string) {
		told = from + " to " + to
		if _, err := os.Stat(reportPath(d.dir)); err == nil {
			t.Error("it reported in first")
		}
	})
	if told != "v0.9.0 to v0.9.1" || !started(reportPath(d.dir), "v0.9.1") {
		t.Fatalf("told %q, report %q", told, read(reportPath(d.dir)))
	}
}
