package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/version"
)

var discard = slog.New(slog.DiscardHandler)

func abs(p string) string {
	if runtime.GOOS == "windows" {
		return `C:\` + strings.ReplaceAll(p, "/", `\`)
	}
	return "/" + p
}

func TestDefaultsPassCheck(t *testing.T) {
	if err := Check(Defaults()); err != nil {
		t.Fatal(err)
	}
}

func TestCheckRefusesWithAField(t *testing.T) {
	cases := map[string]func(*Settings){
		"downloads.connections":   func(s *Settings) { s.Downloads.Connections = 65 },
		"downloads.speedLimit":    func(s *Settings) { s.Downloads.SpeedLimit = MaxSpeedLimit + 1 },
		"downloads.slowFloor":     func(s *Settings) { s.Downloads.SlowFloor = 9e18 },
		"downloads.filesAtOnce":   func(s *Settings) { s.Downloads.FilesAtOnce = 0 },
		"downloads.timed.start":   func(s *Settings) { s.Downloads.Timed.Start = "25:00" },
		"downloads.timed.limit":   func(s *Settings) { s.Downloads.Timed = Timed{Mode: "limit", Start: "01:00", End: "02:00"} },
		"downloads.diskKinds":     func(s *Settings) { s.Downloads.DiskKinds = map[string]string{"D:": "nvme"} },
		"library.layout":          func(s *Settings) { s.Library.Layout = "auto1111" },
		"accounts.civitaiSite":    func(s *Settings) { s.Accounts.CivitaiSite = "evil.example" },
		"background.leftoverDays": func(s *Settings) { s.Background.LeftoverDays = 400 },
		"sidecars.recordsFolder":  func(s *Settings) { s.Sidecars.RecordsFolder = "relative" },
	}
	for field, change := range cases {
		s := Defaults()
		change(&s)
		err := Check(s)
		e := apperr.From(err)
		if err == nil || e.Code != apperr.Invalid || e.Field != field {
			t.Errorf("%s: got %v (field %q)", field, err, e.Field)
		}
	}
}

// A new data folder doesn't wait on a metered network: Windows marks many
// networks metered unasked. What a folder saved is read as saved.
func TestPauseMeteredIsOffUnlessSaved(t *testing.T) {
	if Defaults().Downloads.PauseMetered {
		t.Fatal("the default is on")
	}
	for _, saved := range []bool{true, false} {
		path := filepath.Join(t.TempDir(), "settings.json")
		body := fmt.Sprintf(`{"version": %d, "downloads": {"pauseMetered": %v}}`, Version, saved)
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		svc, _, err := Load(path, discard)
		if err != nil {
			t.Fatal(err)
		}
		if got := svc.Get().Downloads.PauseMetered; got != saved {
			t.Fatalf("saved %v, read %v", saved, got)
		}
	}
}

func TestLoadMissingFileSavesDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	svc, res, err := Load(path, discard)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Created || res.Broken {
		t.Fatalf("result = %+v", res)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("defaults were not saved")
	}
	if svc.Get().Downloads.Connections != 16 {
		t.Fatal("not the defaults")
	}
}

func TestLoadUnreadableFileKeepsItAside(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, res, err := Load(path, discard)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Broken {
		t.Fatal("want Broken")
	}
	if b, _ := os.ReadFile(path + ".broken"); string(b) != "{not json" {
		t.Fatalf("broken file not kept: %q", b)
	}
}

func TestLoadRefusesNewerSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"version": 99}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load(path, discard); !errors.Is(err, ErrTooNew) {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("a newer settings file must be left alone")
	}
}

// A file that can't be opened stops the start rather than being set aside:
// the next launch may read it again (spec § 11).
func TestLoadRefusesAFileItCannotOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load(path, discard); err == nil {
		t.Fatal("want an error")
	}
	if _, err := os.Stat(path + ".broken"); err == nil {
		t.Fatal("a file that can't be opened must not be set aside")
	}
}

func TestLoadRepairsInsteadOfRefusing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	raw := map[string]any{
		"version":   1,
		"library":   map[string]any{"layout": "nonsense"},
		"sidecars":  map[string]any{"recordsFolder": "relative/path"},
		"downloads": map[string]any{"connections": 500, "filesAtOnce": -3, "timed": map[string]any{"mode": "limit"}},
	}
	b, _ := json.Marshal(raw)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	svc, _, err := Load(path, discard)
	if err != nil {
		t.Fatal(err)
	}
	s := svc.Get()
	if s.Library.Layout != "comfyui" || s.Sidecars.RecordsFolder != "" {
		t.Fatalf("not repaired: %+v", s)
	}
	if s.Library.Layout != "comfyui" || s.Downloads.Connections != MaxConnections || s.Downloads.FilesAtOnce != MinFilesAtOnce {
		t.Fatalf("not repaired: %+v", s)
	}
	if s.Downloads.Timed.Mode != "off" {
		t.Fatalf("timed = %+v", s.Downloads.Timed)
	}
	// The repair is saved, so the next start doesn't have to make it again.
	b, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var onDisk Settings
	if err := json.Unmarshal(b, &onDisk); err != nil || onDisk.Downloads.Connections != MaxConnections || onDisk.Library.Layout != "comfyui" {
		t.Fatalf("saved = %s, %v", b, err)
	}
}

// A file an older build wrote with key bindings loads whole: the keys are
// dropped, the rest kept, and nothing is set aside as .broken.
func TestAnOlderFileWithKeysLoads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	old := `{"version": 1, "library": {"layout": "forge"}, "downloads": {"connections": 4, "filesAtOnce": 2},
		"pictures": {"fetchSamples": false}, "keys": {"palette.open": "Ctrl+K", "panel.toggle": ""}}`
	if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	svc, res, err := Load(path, discard)
	if err != nil {
		t.Fatal(err)
	}
	s := svc.Get()
	if res.Broken || s.Library.Layout != "forge" || s.Downloads.Connections != 4 || s.Downloads.FilesAtOnce != 2 || s.Pictures.FetchSamples {
		t.Fatalf("broken %v, settings %+v", res.Broken, s)
	}
	if _, err := os.Stat(path + ".broken"); err == nil {
		t.Fatal("the file was set aside")
	}
}

func TestUpdateChecksSavesAndAnnounces(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	svc, _, err := Load(path, discard)
	if err != nil {
		t.Fatal(err)
	}
	var announced []Snapshot
	svc.OnChange(func(s Snapshot) { announced = append(announced, s) })

	if _, err := svc.Update(func(s *Settings) error { s.Downloads.Connections = 0; return nil }); err == nil {
		t.Fatal("invalid change accepted")
	}
	if svc.Get().Downloads.Connections != 16 || len(announced) != 0 {
		t.Fatal("a refused change must change nothing")
	}

	got, err := svc.Update(func(s *Settings) error { s.Downloads.Connections = 8; return nil })
	if err != nil || got.Settings.Downloads.Connections != 8 || got.Revision != 2 {
		t.Fatalf("update: %+v, %v", got, err)
	}
	if len(announced) != 1 || announced[0].Settings.Downloads.Connections != 8 || announced[0].Revision != 2 {
		t.Fatal("change not announced")
	}
	again, _, err := Load(path, discard)
	if err != nil || again.Get().Downloads.Connections != 8 {
		t.Fatal("change not saved")
	}
}

func TestGetAnswersWhileASaveIsWritten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	svc, _, err := Load(path, discard)
	if err != nil {
		t.Fatal(err)
	}
	writing, release := make(chan struct{}), make(chan struct{})
	svc.write = func(name string, b []byte, perm fs.FileMode) error {
		close(writing)
		<-release
		return fsx.WriteFileAtomic(name, b, perm)
	}
	done := make(chan error)
	go func() {
		_, err := svc.Update(func(s *Settings) error { s.Downloads.Connections = 8; return nil })
		done <- err
	}()
	<-writing

	// A slow disk holds up only the writer: readers see the settings as
	// they were until the file holds the new ones.
	answered := make(chan Snapshot)
	go func() { answered <- svc.Snapshot() }()
	select {
	case snap := <-answered:
		if snap.Revision != 1 || snap.Settings.Downloads.Connections != 16 || svc.Get().Downloads.Connections != 16 {
			t.Fatalf("read during the save = %+v", snap)
		}
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("Snapshot waited for the save to be written")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if snap := svc.Snapshot(); snap.Revision != 2 || snap.Settings.Downloads.Connections != 8 {
		t.Fatalf("after the save = %+v", snap)
	}
}

func TestAFailedSaveChangesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	svc, _, err := Load(path, discard)
	if err != nil {
		t.Fatal(err)
	}
	announced := 0
	svc.OnChange(func(Snapshot) { announced++ })
	svc.write = func(string, []byte, fs.FileMode) error { return errors.New("disk full") }
	if _, err := svc.Update(func(s *Settings) error { s.Downloads.Connections = 8; return nil }); err == nil {
		t.Fatal("a failed save reported success")
	}
	if snap := svc.Snapshot(); snap.Revision != 1 || snap.Settings.Downloads.Connections != 16 || announced != 0 {
		t.Fatalf("a failed save changed the settings: %+v, announced %d", snap, announced)
	}
}

func TestGetReturnsACopy(t *testing.T) {
	svc, _, err := Load(filepath.Join(t.TempDir(), "settings.json"), discard)
	if err != nil {
		t.Fatal(err)
	}
	s := svc.Get()
	s.Downloads.DiskKinds["D:"] = "ssd"
	s.Pictures.OutputFolders = append(s.Pictures.OutputFolders, abs("out"))
	if len(svc.Get().Downloads.DiskKinds) != 0 || len(svc.Get().Pictures.OutputFolders) != 0 {
		t.Fatal("changing a copy changed the service's settings")
	}
}

func TestReplaceNeedsTheCurrentRevision(t *testing.T) {
	svc, _, err := Load(filepath.Join(t.TempDir(), "settings.json"), discard)
	if err != nil {
		t.Fatal(err)
	}
	read := svc.Snapshot()
	if _, err := svc.Update(func(s *Settings) error { s.Downloads.Notify = false; return nil }); err != nil {
		t.Fatal(err)
	}
	// A page that read before that change would undo it.
	read.Settings.Downloads.Connections = 4
	if _, err := svc.Replace(read.Revision, read.Settings); apperr.CodeOf(err) != apperr.Stale {
		t.Fatalf("stale save: err = %v", err)
	}
	if s := svc.Get(); s.Downloads.Notify || s.Downloads.Connections != 16 {
		t.Fatal("a stale save changed something")
	}
	cur := svc.Snapshot()
	cur.Settings.Downloads.Connections = 4
	saved, err := svc.Replace(cur.Revision, cur.Settings)
	if err != nil || saved.Revision != cur.Revision+1 || saved.Settings.Downloads.Connections != 4 {
		t.Fatalf("saved = %+v, err = %v", saved, err)
	}
}

func TestReplaceTakesNoNewPaths(t *testing.T) {
	svc, _, err := Load(filepath.Join(t.TempDir(), "settings.json"), discard)
	if err != nil {
		t.Fatal(err)
	}
	// The app sets paths from a dialog; the page may only clear or remove them.
	if _, err := svc.Update(func(s *Settings) error {
		s.Pictures.OutputFolders = []string{abs("out/a"), abs("out/b")}
		s.Sidecars.RecordsFolder = abs("records")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*Settings){
		"sidecars.recordsFolder":   func(s *Settings) { s.Sidecars.RecordsFolder = abs("elsewhere") },
		"pictures.workflowsFolder": func(s *Settings) { s.Pictures.WorkflowsFolder = abs("workflows") },
		"pictures.outputFolders":   func(s *Settings) { s.Pictures.OutputFolders = append(s.Pictures.OutputFolders, abs("Windows")) },
	}
	for field, change := range cases {
		cur := svc.Snapshot()
		change(&cur.Settings)
		_, err := svc.Replace(cur.Revision, cur.Settings)
		if e := apperr.From(err); err == nil || e.Code != apperr.Invalid || e.Field != field {
			t.Errorf("%s: err = %v", field, err)
		}
	}
	cur := svc.Snapshot()
	cur.Settings.Sidecars.RecordsFolder = ""
	cur.Settings.Pictures.OutputFolders = cur.Settings.Pictures.OutputFolders[1:]
	if _, err := svc.Replace(cur.Revision, cur.Settings); err != nil {
		t.Fatalf("clearing and removing paths: %v", err)
	}
}

func TestSetFolderFromADialog(t *testing.T) {
	svc, _, err := Load(filepath.Join(t.TempDir(), "settings.json"), discard)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct{ field, path string }{
		{"sidecars.recordsFolder", abs("records")},
		{"sidecars.recordsFolder", abs("records2")}, // replaced
		{"pictures.workflowsFolder", abs("workflows")},
		{"pictures.outputFolders", abs("out/a")},
		{"pictures.outputFolders", abs("out/b")}, // added
		{"pictures.outputFolders", abs("OUT/a")}, // there already
	} {
		if _, err := svc.SetFolder(step.field, step.path); err != nil {
			t.Fatalf("%s = %s: %v", step.field, step.path, err)
		}
	}
	s := svc.Get()
	if s.Sidecars.RecordsFolder != abs("records2") || s.Pictures.WorkflowsFolder != abs("workflows") ||
		strings.Join(s.Pictures.OutputFolders, "|") != abs("out/a")+"|"+abs("out/b") {
		t.Fatalf("settings %+v %+v", s.Sidecars, s.Pictures)
	}
	if _, err := svc.SetFolder("downloads.connections", abs("x")); apperr.From(err).Field != "field" {
		t.Errorf("not a folder setting: %v", err)
	}
	if _, err := svc.SetFolder("pictures.workflowsFolder", "relative"); apperr.From(err).Field != "pictures.workflowsFolder" {
		t.Errorf("a relative path: %v", err)
	}
}

func TestLoadUpgradesAnOlderVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"version": 0, "downloads": {"connections": 8}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	svc, _, err := Load(path, discard)
	if err != nil {
		t.Fatal(err)
	}
	if s := svc.Get(); s.Version != Version || s.Downloads.Connections != 8 || s.Downloads.FilesAtOnce != 2 {
		t.Fatalf("got %+v", s)
	}
}

func TestReadNeverWrites(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if s, err := Read(path); err != nil || s.Downloads.Connections != Defaults().Downloads.Connections {
		t.Fatalf("no file: %+v %v", s.Downloads, err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Read made a file: %v", err)
	}

	d := Defaults()
	d.Downloads.Connections = 4
	d.Downloads.SpeedLimit = 1 << 20
	b, _ := json.Marshal(d)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if s, err := Read(path); err != nil || s.Downloads.Connections != 4 || s.Downloads.SpeedLimit != 1<<20 {
		t.Fatalf("kept settings: %+v %v", s.Downloads, err)
	}

	for body, want := range map[string]error{"{not json": nil, `{"version": 99}`: ErrTooNew} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		s, err := Read(path)
		if err == nil || (want != nil && !errors.Is(err, want)) || s.Downloads.Connections != Defaults().Downloads.Connections {
			t.Errorf("%s: %+v %v", body, s.Downloads, err)
		}
		if got, _ := os.ReadFile(path); string(got) != body {
			t.Errorf("%s: the file changed to %q", body, got)
		}
		if _, err := os.Stat(path + ".broken"); err == nil {
			t.Errorf("%s: kept aside", body)
		}
	}
}

// A file from a newer build is told apart, with the version that wrote it,
// and the version this build writes goes beside the settings.
func TestNewerSaysWhoWroteIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if newer, _, err := Newer(path); newer || err != nil {
		t.Fatalf("no file: newer %v, %v", newer, err)
	}
	if _, _, err := Load(path, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), `"app": "`+version.Version+`"`) {
		t.Errorf("the file doesn't name the version that wrote it:\n%s", b)
	}
	if newer, _, _ := Newer(path); newer {
		t.Error("this build's own file is newer")
	}
	if err := os.WriteFile(path, []byte(`{"version": 99, "app": "0.99.0", "library": {"layout": "comfyui"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if newer, by, err := Newer(path); !newer || by != "0.99.0" || err != nil {
		t.Errorf("Newer = %v, %q, %v; want true, 0.99.0", newer, by, err)
	}
	// One that can't be read is an error, which stops the start (spec.md § 11).
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if newer, _, err := Newer(path); newer || err == nil {
		t.Errorf("unreadable: Newer = %v, %v; want false and an error", newer, err)
	}
}

// Each rule is refused by Check and mended by repair from the same
// predicate. A rule added without a value here fails the test.
func TestEveryRuleRefusedIsMended(t *testing.T) {
	timed := func(mode, start, end string, limit int64) func(*Settings) {
		return func(s *Settings) { s.Downloads.Timed = Timed{Mode: mode, Start: start, End: end, Limit: limit} }
	}
	breaks := map[string][]func(*Settings){
		"library.layout": {func(s *Settings) { s.Library.Layout = "auto1111" }},
		"downloads.filesAtOnce": {
			func(s *Settings) { s.Downloads.FilesAtOnce = 0 },
			func(s *Settings) { s.Downloads.FilesAtOnce = -3 },
			func(s *Settings) { s.Downloads.FilesAtOnce = MaxFilesAtOnce + 1 },
		},
		"downloads.connections": {
			func(s *Settings) { s.Downloads.Connections = 0 },
			func(s *Settings) { s.Downloads.Connections = MaxConnections + 1 },
		},
		"downloads.speedLimit": {
			func(s *Settings) { s.Downloads.SpeedLimit = -1 },
			func(s *Settings) { s.Downloads.SpeedLimit = MaxSpeedLimit + 1 },
		},
		"downloads.slowFloor": {
			func(s *Settings) { s.Downloads.SlowFloor = -1 },
			func(s *Settings) { s.Downloads.SlowFloor = MaxSlowFloor + 1 },
		},
		"downloads.timed.mode": {
			timed("always", "01:00", "07:00", 0),
			timed("", "03:00", "03:00", 0),
		},
		"downloads.timed.start": {timed("off", "25:00", "07:00", 0), timed("window", "", "", 0)},
		"downloads.timed.end": {
			timed("off", "01:00", "7am", 0),
			timed("window", "03:00", "03:00", 0),
			timed("limit", "03:00", "03:00", 0),
		},
		"downloads.timed.limit": {
			timed("limit", "01:00", "02:00", 0), timed("limit", "01:00", "02:00", -5),
			timed("limit", "01:00", "02:00", MaxSpeedLimit+1), timed("off", "01:00", "02:00", 9e18),
		},
		"downloads.diskKinds": {
			func(s *Settings) { s.Downloads.DiskKinds = map[string]string{"D:": "nvme", "E:": "ssd"} },
			func(s *Settings) { s.Downloads.DiskKinds = map[string]string{"d": "ssd"} },
		},
		"sidecars.recordsFolder":   {func(s *Settings) { s.Sidecars.RecordsFolder = "relative" }},
		"pictures.outputFolders":   {func(s *Settings) { s.Pictures.OutputFolders = []string{abs("out"), "relative"} }},
		"pictures.workflowsFolder": {func(s *Settings) { s.Pictures.WorkflowsFolder = "relative" }},
		"accounts.civitaiSite":     {func(s *Settings) { s.Accounts.CivitaiSite = "evil.example" }},
		"background.leftoverDays": {
			func(s *Settings) { s.Background.LeftoverDays = -1 },
			func(s *Settings) { s.Background.LeftoverDays = MaxLeftoverDays + 1 },
		},
	}
	for i, r := range rules {
		tripped := false
		for _, change := range breaks[r.field] {
			s := Defaults()
			change(&s)
			why := r.wrong(&s)
			err := Check(s)
			if why == "" || err == nil || apperr.From(err).Message != why {
				continue // another rule's value, or one an earlier rule refuses first
			}
			tripped = true
			if e := apperr.From(err); e.Code != apperr.Invalid || e.Field != r.field {
				t.Errorf("rule %d: refused as %v (field %q), want field %q", i, err, e.Field, r.field)
			}
			fixed := repair(&s)
			if !slices.Contains(fixed, r.field) {
				t.Errorf("rule %d (%s): repair reports %v", i, r.field, fixed)
			}
			if err := Check(s); err != nil {
				t.Errorf("rule %d (%s): after repair: %v", i, r.field, err)
			}
			if again := repair(&s); len(again) != 0 {
				t.Errorf("rule %d (%s): a second repair mends %v", i, r.field, again)
			}
		}
		if !tripped {
			t.Errorf("rule %d (%s): no value here is refused by it first; add one", i, r.field)
		}
	}
	// Every value above, whichever rule refuses it, is mended.
	for field, changes := range breaks {
		for _, change := range changes {
			s := Defaults()
			change(&s)
			if Check(s) == nil {
				t.Errorf("%s: a value here passes Check", field)
			}
			repair(&s)
			if err := Check(s); err != nil {
				t.Errorf("%s: after repair: %v", field, err)
			}
		}
	}
}

// What Check accepts, repair leaves: the same time twice is no window, and
// none is asked for while the timed setting is off.
func TestRepairLeavesWhatCheckAccepts(t *testing.T) {
	s := Defaults()
	s.Downloads.Timed = Timed{Mode: "off", Start: "03:00", End: "03:00"}
	s.Background.LeftoverDays = 0
	want := s.Clone()
	if err := Check(s); err != nil {
		t.Fatal(err)
	}
	if fixed := repair(&s); len(fixed) != 0 || !reflect.DeepEqual(s, want) {
		t.Fatalf("repair mended %v: %+v", fixed, s)
	}
}

// The log names what was mended by its field.
func TestLoadLogsTheFieldsItMended(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"library":{"layout":"nonsense"},"downloads":{"connections":500}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, _, err := Load(path, slog.New(slog.NewTextHandler(&out, nil))); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.Contains(got, "settings repaired") || !strings.Contains(got, "library.layout downloads.connections") {
		t.Fatalf("log: %s", got)
	}
}

// An unreadable settings.json never takes the place of one kept aside at an
// earlier start, which may hold the person's real settings: the second typo
// wrote over the first file.
func TestLoadKeepsAnEarlierBrokenFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path+".broken", []byte(`{"version":1,"downloads":{"connections":3}, oops`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{second typo"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, res, err := Load(path, discard); err != nil || !res.Broken {
		t.Fatalf("load: %+v %v", res, err)
	}
	if b, _ := os.ReadFile(path + ".broken-2"); string(b) != `{"version":1,"downloads":{"connections":3}, oops` {
		t.Fatalf("the earlier settings.json.broken is gone; .broken-2 holds %q", b)
	}
	if b, _ := os.ReadFile(path + ".broken"); string(b) != "{second typo" {
		t.Fatalf("settings.json.broken holds %q, want the file just set aside", b)
	}
}

// The function told of a change may save a setting itself: it runs with no
// lock held, and is told the settings as they are then (#348).
func TestOnChangeMaySaveASetting(t *testing.T) {
	svc, _, err := Load(filepath.Join(t.TempDir(), "settings.json"), discard)
	if err != nil {
		t.Fatal(err)
	}
	var told []Snapshot
	svc.OnChange(func(s Snapshot) {
		told = append(told, s)
		if len(told) == 1 {
			if _, err := svc.Update(func(s *Settings) error { s.Downloads.Connections = 4; return nil }); err != nil {
				t.Error(err)
			}
		}
	})
	done := make(chan error)
	go func() {
		_, err := svc.Update(func(s *Settings) error { s.Downloads.Connections = 8; return nil })
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a save from OnChange waited for the save that told it")
	}
	if len(told) != 2 || told[0].Revision != 2 || told[0].Settings.Downloads.Connections != 8 ||
		told[1].Revision != 3 || told[1].Settings.Downloads.Connections != 4 {
		t.Fatalf("told %+v", told)
	}
	if snap := svc.Snapshot(); snap.Revision != 3 || snap.Settings.Downloads.Connections != 4 {
		t.Fatalf("after = %+v", snap)
	}
}

// A change that panics, recovered as the server recovers a handler's, leaves
// the next save free (#348).
func TestAChangeThatPanicsLeavesTheNextSaveFree(t *testing.T) {
	svc, _, err := Load(filepath.Join(t.TempDir(), "settings.json"), discard)
	if err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() { recover() }()
		svc.Update(func(*Settings) error { panic("a bug in a change") })
	}()
	done := make(chan error, 1)
	go func() {
		_, err := svc.Update(func(s *Settings) error { s.Downloads.Connections = 4; return nil })
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the next save waits for the one that panicked")
	}
}
