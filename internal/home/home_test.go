package home

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExplicitFolderWins(t *testing.T) {
	want := t.TempDir()
	got, err := Dir(want)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("Dir(%q) = %q", want, got)
	}
}

func TestRelativeFolderIsMadeAbsolute(t *testing.T) {
	got, err := Dir("data")
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(got) || filepath.Base(got) != "data" {
		t.Errorf("Dir(\"data\") = %q, want an absolute path ending in data", got)
	}
}

func TestTempFolderCounts(t *testing.T) {
	inside := filepath.Join(t.TempDir(), "go-build123", "exe")
	if err := os.MkdirAll(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	if !isTemp(inside) {
		t.Errorf("%q should count as inside the temp folder", inside)
	}
	outside := filepath.Join(filepath.Dir(os.TempDir()), "elsewhere")
	if isTemp(outside) {
		t.Errorf("%q should not count as inside the temp folder", outside)
	}
}

// A release's exe in a temp folder (started straight from its zip, or unpacked
// under /tmp) keeps nothing there: what a temp folder holds is cleaned away.
func TestAReleaseInATempFolderKeepsItsDataInThePersonsOwn(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "share"))
	t.Setenv("LOCALAPPDATA", filepath.Join(t.TempDir(), "Local"))
	own, err := dataHome()
	if err != nil {
		t.Fatal(err)
	}
	temp := filepath.Join(t.TempDir(), "Temp1_ModelGrimoire-portable.zip")
	if err := os.MkdirAll(temp, 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := dirFor(temp, true); err != nil || got != own {
		t.Errorf("a release in a temp folder: %q, %v; want %q", got, err, own)
	}
	wd, _ := os.Getwd()
	if got, err := dirFor(temp, false); err != nil || got != wd {
		t.Errorf("go run from a temp folder: %q, %v; want the working folder %q", got, err, wd)
	}
	cached := filepath.Join(filepath.Dir(os.TempDir()), "cache", "go-build", "cb", "cbe2-d")
	if got, err := dirFor(cached, false); err != nil || got != wd {
		t.Errorf("go run from the build cache: %q, %v; want the working folder %q", got, err, wd)
	}
}

// A release in a temp folder whose working folder holds the database stays
// with it: an update, or a build unpacked over the one before, finds the
// library, and the swap's report, where the build before kept them.
func TestAReleaseInATempFolderStaysWithADatabaseInItsWorkingFolder(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "share"))
	t.Setenv("LOCALAPPDATA", filepath.Join(t.TempDir(), "Local"))
	own, err := dataHome()
	if err != nil {
		t.Fatal(err)
	}
	temp := filepath.Join(t.TempDir(), "Temp1_ModelGrimoire-portable.zip")
	if err := os.MkdirAll(temp, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name  string
		holds func(wd string) error
		stays bool
	}{
		{"the database", func(wd string) error { return os.WriteFile(filepath.Join(wd, database), nil, 0o644) }, true},
		{"settings alone", func(wd string) error { return os.WriteFile(filepath.Join(wd, "settings.json"), nil, 0o644) }, false},
		{"a folder of the database's name", func(wd string) error { return os.Mkdir(filepath.Join(wd, database), 0o755) }, false},
		{"nothing", func(string) error { return nil }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			wd, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			if err := c.holds(wd); err != nil {
				t.Fatal(err)
			}
			want := own
			if c.stays {
				want = wd
			}
			if got, err := dirFor(temp, true); err != nil || got != want {
				t.Errorf("a release in a temp folder, its working folder %q: %q, %v; want %q", wd, got, err, want)
			}
		})
	}
}

// Anywhere else the data stays beside the exe when it can be written there,
// and is the person's own when it can't.
func TestDataStaysBesideAnExeOutsideTemp(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "share"))
	t.Setenv("LOCALAPPDATA", filepath.Join(t.TempDir(), "Local"))
	own, _ := dataHome()
	// A folder the test can write to that isn't in the temp folder: the temp
	// folder is another one while the test runs.
	beside := t.TempDir()
	temp := t.TempDir()
	for _, name := range []string{"TMPDIR", "TEMP", "TMP"} {
		t.Setenv(name, temp)
	}
	if isTemp(beside) {
		t.Fatalf("%q counts as inside the temp folder %q", beside, os.TempDir())
	}
	missing := filepath.Join(beside, "no-such-folder-of-ours")
	for _, release := range []bool{true, false} {
		if got, err := dirFor(beside, release); err != nil || got != beside {
			t.Errorf("a folder that can be written (release %v): %q, %v; want %q", release, got, err, beside)
		}
		if got, err := dirFor(missing, release); err != nil || got != own {
			t.Errorf("a folder that can't be written (release %v): %q, %v; want %q", release, got, err, own)
		}
	}
}

func TestWritable(t *testing.T) {
	dir := t.TempDir()
	if !writable(dir) {
		t.Errorf("%q should be writable", dir)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("the probe file was left behind: %v", entries)
	}
	if writable(filepath.Join(dir, "does-not-exist")) {
		t.Error("a missing folder should not count as writable")
	}
}
