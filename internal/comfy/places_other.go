//go:build !windows

package comfy

import (
	"os"
	"path/filepath"
)

// DefaultPlaces are this user's settings folder and the usual folders in their
// home, where an install on a Linux server is: its mounts aren't listed, and
// -library names a models folder elsewhere.
func DefaultPlaces() Places {
	var p Places
	p.Config, _ = os.UserConfigDir()
	if home, err := os.UserHomeDir(); err == nil {
		p.Folders = []string{home, filepath.Join(home, "Desktop"), filepath.Join(home, "Downloads"), filepath.Join(home, "Documents")}
	}
	return p
}
