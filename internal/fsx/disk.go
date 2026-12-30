package fsx

import (
	"errors"
	"os"
	"syscall"
)

// Drive kinds, as settings name them (downloads.diskKinds).
const (
	SSD = "ssd"
	HDD = "hdd"
)

// Allocate makes f size bytes long without writing them, so a download's
// chunks can land anywhere in it (docs/spec.md, § 4 "One file"). On Windows the
// file is marked sparse first; where it can't be (FAT32, exFAT) it is left as
// it is and sparse is false, and the caller writes in file order so the file
// system never fills a large gap with zeros.
func Allocate(f *os.File, size int64) (sparse bool, err error) {
	return allocate(f, size)
}

// NoRoom says whether err is the system's for a drive with no room left to
// write on.
func NoRoom(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || noRoom(err)
}

// FreeSpace is how many bytes the current user may still write on the drive
// that holds dir.
func FreeSpace(dir string) (int64, error) {
	free, _, err := space(dir)
	return free, err
}

// Space is FreeSpace and the drive's whole size, for the sidebar's meter.
func Space(dir string) (free, total int64, err error) {
	return space(dir)
}

// DriveKind says whether the drive holding path is an SSD or a spinning disk:
// SSD, HDD, or "" when it can't be told (a network share, a RAID volume, a
// virtual disk).
func DriveKind(path string) string {
	return driveKind(path)
}

// Drive names the drive that holds path as settings do ("D:"), or "" where
// drives have no letter (a network share; other systems).
func Drive(path string) string {
	return drive(path)
}
