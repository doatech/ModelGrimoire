package fsx

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func allocate(f *os.File, size int64) (bool, error) {
	var n uint32
	err := windows.DeviceIoControl(windows.Handle(f.Fd()), windows.FSCTL_SET_SPARSE, nil, 0, nil, 0, &n, nil)
	if errors.Is(err, windows.ERROR_INVALID_FUNCTION) || errors.Is(err, windows.ERROR_NOT_SUPPORTED) {
		return false, nil // the file system has no sparse files
	}
	if err != nil {
		return false, &os.PathError{Op: "set sparse", Path: f.Name(), Err: err}
	}
	return true, f.Truncate(size)
}

func space(dir string) (free, total int64, err error) {
	p, err := windows.UTF16PtrFromString(longPath(dir))
	if err != nil {
		return 0, 0, err
	}
	var avail, size, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(p, &avail, &size, &totalFree); err != nil {
		return 0, 0, &os.PathError{Op: "free space", Path: dir, Err: err}
	}
	return int64(min(avail, 1<<62)), int64(min(size, 1<<62)), nil
}

const (
	ioctlStorageQueryProperty        = 0x002D1400
	storageDeviceSeekPenaltyProperty = 7
	propertyStandardQuery            = 0
)

type storagePropertyQuery struct {
	PropertyID uint32
	QueryType  uint32
	Additional [1]byte
}

type seekPenaltyDescriptor struct {
	Version           uint32
	Size              uint32
	IncursSeekPenalty byte
}

// driveKind asks the volume's disk whether it pays a seek penalty, which is
// how Windows itself tells a spinning disk from an SSD. Opening a volume
// without asking for access needs no rights.
func driveKind(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	p, err := windows.UTF16PtrFromString(longPath(abs))
	if err != nil {
		return ""
	}
	mount := make([]uint16, windows.MAX_PATH+1)
	if windows.GetVolumePathName(p, &mount[0], uint32(len(mount))) != nil {
		return ""
	}
	name := make([]uint16, 64) // \\?\Volume{GUID}\ is 49 characters
	if windows.GetVolumeNameForVolumeMountPoint(&mount[0], &name[0], uint32(len(name))) != nil {
		return ""
	}
	volume := strings.TrimSuffix(windows.UTF16ToString(name), `\`)
	vp, err := windows.UTF16PtrFromString(volume)
	if err != nil {
		return ""
	}
	h, err := windows.CreateFile(vp, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	q := storagePropertyQuery{PropertyID: storageDeviceSeekPenaltyProperty, QueryType: propertyStandardQuery}
	var d seekPenaltyDescriptor
	var n uint32
	err = windows.DeviceIoControl(h, ioctlStorageQueryProperty,
		(*byte)(unsafe.Pointer(&q)), uint32(unsafe.Sizeof(q)),
		(*byte)(unsafe.Pointer(&d)), uint32(unsafe.Sizeof(d)), &n, nil)
	if err != nil || n < uint32(unsafe.Offsetof(d.IncursSeekPenalty))+1 {
		return ""
	}
	if d.IncursSeekPenalty != 0 {
		return HDD
	}
	return SSD
}

func drive(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	v := filepath.VolumeName(abs)
	if len(v) == 2 && v[1] == ':' {
		return strings.ToUpper(v)
	}
	return ""
}

// noRoom reports Windows' own errors for a full drive, which it gives where
// another system gives ENOSPC.
func noRoom(err error) bool {
	const errorHandleDiskFull, errorDiskFull = syscall.Errno(39), syscall.Errno(112)
	return errors.Is(err, errorDiskFull) || errors.Is(err, errorHandleDiskFull)
}
