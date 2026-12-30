//go:build !windows

package selfupdate

import (
	"os"
	"testing"
)

func wantMode(t *testing.T, name string, want os.FileMode) {
	t.Helper()
	fi, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != want {
		t.Errorf("%s is made %o, want %o", name, got, want)
	}
}

// The update folder and what a check, an install and a swap keep in it are
// made the person's alone (0700, 0600), as the rest of the data folder is;
// so is the database a rollback puts back.
func TestTheUpdateFolderIsPrivate(t *testing.T) {
	f := newFixture(t)
	f.serve(signed(f.key, "v0.9.1", makeZip(t, goodFiles)))
	f.run(f.u.CheckNow(t.Context(), true))
	wantMode(t, updateDir(f.dir), 0o700)
	wantMode(t, toldPath(f.dir), 0o600)
	f.run(f.u.Install(t.Context(), nil))
	wantMode(t, stagedPath(f.dir), 0o600)

	// A swap that goes well: its journal, read as the new exe is about to
	// start, and the new exe's report.
	t.Setenv(childEnv, "ok")
	d := newSwapDisk(t)
	d.stage(t)
	o := d.options()
	o.Unlock = func() { wantMode(t, applyingPath(d.dir), 0o600) }
	if out, err := Swap(t.Context(), o); err != nil || !out.Handed {
		t.Fatalf("%+v, %v", out, err)
	}
	wantMode(t, reportPath(d.dir), 0o600)

	// A swap put back: what it did, kept for the next start, and the database.
	d = newSwapDisk(t)
	d.journal(t)
	write(t, d.exe+".old", d.oldBytes)
	write(t, d.exe, d.newBytes)
	d.handBack(t)
	wantMode(t, resultPath(d.dir), 0o600)
	wantMode(t, d.db, 0o600)
}
