//go:build !windows

package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/doatech/modelgrimoire/internal/apperr"
)

// noDesktop refuses where no screen is reachable: a server reached through
// a tunnel, whose opener would fail out of sight. The page there opens
// outside pages itself; a folder it can't show.
func noDesktop() error {
	if runtime.GOOS == "darwin" || os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "" {
		return nil
	}
	return apperr.New(apperr.Conflict, "The computer Model Grimoire runs on has no desktop to show it on.")
}

// openURL runs the system's opener, only when -browser asks for it: the link
// is visible on the opener's command line to other processes (security.md,
// "The local server").
func openURL(u string) error {
	if err := noDesktop(); err != nil {
		return err
	}
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	cmd := exec.Command(name, u)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() // reap the opener; it exits as soon as the browser has the link
	return nil
}

// reveal opens the folder holding path; the system's opener can't select a
// file in it. A server with no desktop has no opener, and says so.
func reveal(path string) error {
	if err := noDesktop(); err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		path = filepath.Dir(path)
	}
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	cmd := exec.Command(name, path)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

// AllowForeground does nothing here: only Windows guards the foreground.
func AllowForeground(int) {}

// Console is nil here: programs always have their own output.
func Console() *os.File { return nil }

// metered: only Windows says a network is metered.
func metered() bool { return false }

func refuseStart(string, string, string) {}
