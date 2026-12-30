package app

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/doatech/modelgrimoire/internal/desktop"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/settings"
	"github.com/doatech/modelgrimoire/internal/store"
	"github.com/doatech/modelgrimoire/internal/version"
)

// refused is a start refused because the data folder holds a database or a
// settings.json from a newer build, which this one would spoil (spec.md,
// Settings): found before anything is written there. Or a database older
// than this build can move forward, found once an update stopped half way
// has been put back (that older build opens it), before the library or the
// settings are touched.
type refused struct{ lead, text string }

func (r *refused) Error() string { return r.lead + " " + r.text }

// showRefusal says it in Windows' message box; a test replaces it.
var showRefusal = desktop.RefuseStart

// refusalOf reads, writing nothing, whether a start from dir must be refused:
// the library first, as it holds what can't be had again.
func refusalOf(dir string) (*refused, error) {
	newer, by, err := store.Newer(filepath.Join(dir, "grimoire.db"))
	if err != nil {
		return nil, err
	}
	if newer {
		return refusalWords("the library in its data folder was", "the library", by, "move or rename the data folder to start with an empty library"), nil
	}
	newer, by, err = settings.Newer(filepath.Join(dir, "settings.json"))
	if err != nil {
		// spec.md § 11: one that can't be opened at all stops the start too.
		return &refused{
			lead: "Model Grimoire can’t start: settings.json in its data folder can’t be opened.",
			text: "Another app may have the file open, or this Windows account may not have permission to read it. Close that app, or move settings.json out of the data folder to start with the default settings.",
		}, nil
	}
	if newer {
		return refusalWords("the settings in its data folder were", "the settings", by, "move settings.json out of the data folder to start with the default settings"), nil
	}
	return nil, nil
}

// refusalWords names both versions when the newer one is known (FrStartRefused).
func refusalWords(what, it, by, instead string) *refused {
	named := func(v string) string { return "v" + strings.TrimPrefix(v, "v") }
	r := &refused{lead: "Model Grimoire can’t start: " + what + " saved by a newer version."}
	run := "Run a newer version"
	if by != "" {
		r.lead = "Model Grimoire can’t start: " + what + " saved by a newer version, " + named(by) + "."
		run = "Run " + named(by) + " or newer"
	}
	r.text = "This version, " + named(version.Version) + ", can’t open " + it + " without risking data loss, so nothing has been changed. " + run + ", or " + instead + "."
	return r
}

// olderWords says that the library is from a build older than the baseline
// this one starts at, and which release brings it up to date.
func olderWords(by string) *refused {
	named := func(v string) string { return "v" + strings.TrimPrefix(v, "v") }
	saved := "an older version"
	if by != "" {
		saved = "an older version, " + named(by) + ","
	}
	return &refused{
		lead: "Model Grimoire can’t start: the library in its data folder was saved by " + saved + " which this version can’t bring up to date.",
		text: "Nothing has been changed. Open it once in " + store.BaselineRelease + ", then in this version, " + named(version.Version) + ", or move or rename the data folder to start with an empty library.",
	}
}

// fullBelow is the free space under which a start that failed is put down to
// a full drive: the log, the database and its journal each need room to open.
const fullBelow = 1 << 20

// freeSpace reads how much may still be written on a folder's drive; a test
// replaces it.
var freeSpace = fsx.FreeSpace

// starting is what Run knows of its own start when it fails.
type starting struct {
	update  bool // an update's swap started this exe, and the old build waits for it
	logged  bool // the log is open: it has the fault
	serving bool // the start is over: the app serves
}

// sayFailed says, in the box a refusal is said in, why a start failed for a
// reason no refusal names: the window build has no console, so the person
// would see nothing happen (spec.md § 11). It is said only where a person
// waits for a window: not headless, not once the app is stopping because it
// was told to, and not in an exe an update's swap started, which the old
// build waits for and puts itself back after.
func sayFailed(ctx context.Context, mode Mode, err error, dir string, st starting) {
	if err == nil || st.serving || st.update || mode == Headless || ctx.Err() != nil {
		return
	}
	if _, ok := errors.AsType[*refused](err); ok {
		return // said already
	}
	w := failedWords(err, dir, st.logged)
	showRefusal(w.lead, w.text, dir)
}

// failedWords is what the box says of a start that failed: a library that
// can't be read and a full drive in words of their own, anything else with
// the fault, and where the log is when the start got as far as opening it.
func failedWords(err error, dir string, logged bool) *refused {
	switch {
	case store.Damaged(err):
		return &refused{
			lead: "Model Grimoire can’t start: the library in its data folder, grimoire.db, is damaged and can’t be read.",
			text: "Your model files aren’t affected. Move or rename the data folder to start with an empty library, and keep it in case the library can be repaired.",
		}
	case noRoom(err, dir):
		return &refused{
			lead: "Model Grimoire can’t start: the drive its data folder is on is full.",
			text: "Free some space on that drive, then start Model Grimoire again.",
		}
	}
	r := &refused{lead: "Model Grimoire can’t start.", text: "It stopped with this fault: " + err.Error() + "."}
	if logged {
		r.text += " The log in its data folder, logs\\grimoire.log, has what led up to it."
	}
	return r
}

// noRoom says whether a start failed for want of room on the data folder's
// drive: the system or SQLite said so, or next to nothing is free there.
func noRoom(err error, dir string) bool {
	if fsx.NoRoom(err) || store.Full(err) {
		return true
	}
	free, ferr := freeSpace(dir)
	return ferr == nil && free < fullBelow
}

// Line is what the exe prints when Run fails: a refused start already names
// the app; any other error is prefixed with its name.
func Line(err error) string {
	if _, ok := errors.AsType[*refused](err); ok {
		return err.Error()
	}
	return "Model Grimoire: " + err.Error()
}
