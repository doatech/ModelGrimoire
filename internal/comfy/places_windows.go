package comfy

import (
	"os"

	"golang.org/x/sys/windows"
)

// DefaultPlaces are %APPDATA%, the person's home, Desktop, Downloads and
// Documents (wherever Windows keeps them, OneDrive included), and the roots of
// the fixed drives. Network and removable drives are left out: listing one can
// take seconds.
func DefaultPlaces() Places {
	var p Places
	p.Config, _ = os.UserConfigDir()
	if home, err := os.UserHomeDir(); err == nil {
		p.Folders = append(p.Folders, home)
	}
	for _, id := range []*windows.KNOWNFOLDERID{windows.FOLDERID_Desktop, windows.FOLDERID_Downloads, windows.FOLDERID_Documents} {
		if dir, err := windows.KnownFolderPath(id, 0); err == nil {
			p.Folders = append(p.Folders, dir)
		}
	}
	drives, _ := windows.GetLogicalDrives()
	for i := range 26 {
		if drives&(1<<i) == 0 {
			continue
		}
		root := string(rune('A'+i)) + `:\`
		if r, err := windows.UTF16PtrFromString(root); err == nil && windows.GetDriveType(r) == windows.DRIVE_FIXED {
			p.Folders = append(p.Folders, root)
		}
	}
	return p
}
