package fsx

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

func fileKey(f *os.File) (string, error) { return handleKey(windows.Handle(f.Fd())) }

// handleKey is the volume's serial and the 64-bit file index, which NTFS
// keeps unique; ReFS (a Dev Drive) may not, and isn't supported.
func handleKey(h windows.Handle) (string, error) {
	var d windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &d); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x-%x", d.VolumeSerialNumber, uint64(d.FileIndexHigh)<<32|uint64(d.FileIndexLow)), nil
}
