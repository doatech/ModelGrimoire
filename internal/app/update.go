package app

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"

	"github.com/doatech/modelgrimoire/internal/instance"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/selfupdate"
	"github.com/doatech/modelgrimoire/internal/store"
	"github.com/doatech/modelgrimoire/internal/version"
)

// swapped is what the swap at start did, to tell Activity once it exists.
type swapped struct{ selfupdate.Outcome }

// swap puts an update staged by the last run in place and starts it
// (selfupdate.Swap). It lets the data folder's lock go while the new exe
// starts, and takes it again when this one carries on. back says this is the
// old exe a new one handed back to (selfupdate.HandedBack).
func swap(ctx context.Context, dir, exe string, back bool, log *slog.Logger, lock **instance.Lock) (swapped, error) {
	if exe == "" {
		return swapped{}, nil // nothing to swap: an update needs to know the exe
	}
	released := false
	o, err := selfupdate.Swap(ctx, selfupdate.SwapOptions{
		Dir: dir, Exe: exe, Version: version.Version, Args: os.Args[1:], DB: filepath.Join(dir, "grimoire.db"),
		Copy:   store.CopyTo,
		Unlock: func() { (*lock).Release(); released = true },
		Stdout: own(os.Stdout), Stderr: own(os.Stderr), HandedBack: back,
		ByHand: runtime.GOOS != "windows", // as the updater is told
		Log:    log,
	})
	if released && o.Handed {
		*lock = nil // the new exe's now: never let go again
	}
	if released && !o.Handed {
		l, aerr := instance.Acquire(dir)
		if aerr != nil {
			return swapped{o}, fmt.Errorf("taking the data folder back after the update: %w", aerr)
		}
		*lock = l
	}
	return swapped{o}, err
}

// own is the process's own output file, which a child takes over as it is
// and keeps once this process ends (a pipe of ours would break then); nil
// when there is none, as for the GUI build.
func own(f *os.File) io.Writer {
	if f == nil {
		return nil
	}
	if _, err := f.Stat(); err != nil {
		return nil
	}
	return f
}

// tell adds what the swap did to Activity.
func (s swapped) tell(ctx context.Context, runner *jobs.Runner) error {
	var text, kind string
	switch {
	case s.RolledBack != "":
		kind = "update.rolled-back"
		text = fmt.Sprintf("Model Grimoire %s didn't start: %s. %s was restored, with the library as it was before the update.", s.To, s.RolledBack, s.From)
	case s.Kept:
		kind = "update.kept"
		text = fmt.Sprintf("Model Grimoire stopped before %s had started, and the copy of the library from before the update is missing, so %s wasn't restored. %s is kept, with the library as it is; nothing needs doing.", s.To, s.From, s.To)
	case s.Dropped != "":
		kind = "update.dropped"
		text = fmt.Sprintf("The update to %s wasn't installed: %s. Install it again from Settings › About.", s.To, s.Dropped)
	default:
		return nil
	}
	_, err := runner.AddActivity(ctx, kind, text, nil)
	return err
}
