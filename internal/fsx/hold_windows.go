package fsx

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// held is a handle with DELETE access, sharing everything: we and others may
// read the file meanwhile, but an app that opens it without letting it be
// deleted is refused, and one that has it open so refuses the handle. It may
// change the file's attributes, so a read-only file can be removed.
type held struct{ h windows.Handle }

func hold(path string) (held, error) {
	p, err := windows.UTF16PtrFromString(longPath(path))
	if err != nil {
		return held{}, err
	}
	h, err := windows.CreateFile(p, windows.DELETE|windows.FILE_READ_ATTRIBUTES|windows.FILE_WRITE_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL, 0)
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return held{}, fmt.Errorf("%w: %w", ErrInUse, err)
	}
	if err != nil {
		return held{}, err
	}
	return held{h}, nil
}

// fileRenameInfo is FILE_RENAME_INFO: whether to replace (a BOOLEAN in a
// union with a DWORD of flags, for FileRenameInfoEx), a folder the name is
// relative to, the name's length in bytes and the name.
type fileRenameInfo struct {
	ReplaceIfExists uint32
	RootDirectory   windows.Handle
	FileNameLength  uint32
	FileName        [1]uint16
}

// rename renames through the handle itself, never replacing: nothing else
// can have opened the file in a way that refuses it.
func (h held) rename(_, newpath string) error {
	return renameByHandle(h.h, newpath, windows.FileRenameInfo, 0)
}

// renameByHandle renames the file of handle h to newpath through the file
// information class class (FileRenameInfo, whose flags are only whether to
// replace, or FileRenameInfoEx).
func renameByHandle(h windows.Handle, newpath string, class, flags uint32) error {
	name, err := windows.UTF16FromString(longPath(newpath))
	if err != nil {
		return err
	}
	at := unsafe.Offsetof(fileRenameInfo{}.FileName)
	size := int(at) + 2*len(name)
	buf := make([]uint64, (size+7)/8) // aligned for the handle in it
	info := (*fileRenameInfo)(unsafe.Pointer(&buf[0]))
	info.ReplaceIfExists = flags
	info.FileNameLength = uint32(2 * (len(name) - 1))
	copy(unsafe.Slice((*uint16)(unsafe.Pointer(&info.FileName[0])), len(name)), name)
	err = windows.SetFileInformationByHandle(h, class, (*byte)(unsafe.Pointer(&buf[0])), uint32(size))
	if errors.Is(err, windows.ERROR_NOT_SAME_DEVICE) {
		return fmt.Errorf("%w: %w", ErrCrossDevice, err)
	}
	return err
}

// unsupported is how Windows before 10 1809, or a drive that can't, refuses
// an information class or a flag.
func unsupported(err error) bool {
	return errors.Is(err, windows.ERROR_INVALID_PARAMETER) || errors.Is(err, windows.ERROR_NOT_SUPPORTED) ||
		errors.Is(err, windows.ERROR_INVALID_FUNCTION)
}

// remove marks the file to be deleted when the handle closes, read-only or
// not: DeleteFile refuses a read-only file (issue #76), so the attribute is
// ignored, or else cleared through the handle first.
func (h held) remove(string) error {
	flags := uint32(windows.FILE_DISPOSITION_DELETE | windows.FILE_DISPOSITION_IGNORE_READONLY_ATTRIBUTE)
	err := windows.SetFileInformationByHandle(h.h, windows.FileDispositionInfoEx, (*byte)(unsafe.Pointer(&flags)), 4)
	if err == nil || !unsupported(err) {
		return err
	}
	if err := h.clearReadOnly(); err != nil {
		return err
	}
	del := uint32(1) // FILE_DISPOSITION_INFO's DeleteFile, a BOOLEAN
	return windows.SetFileInformationByHandle(h.h, windows.FileDispositionInfo, (*byte)(unsafe.Pointer(&del)), 1)
}

// keep takes back remove: the file stays when the handle closes.
func (h held) keep() error {
	flags := uint32(windows.FILE_DISPOSITION_DO_NOT_DELETE)
	err := windows.SetFileInformationByHandle(h.h, windows.FileDispositionInfoEx, (*byte)(unsafe.Pointer(&flags)), 4)
	if err == nil || !unsupported(err) {
		return err
	}
	del := uint32(0)
	return windows.SetFileInformationByHandle(h.h, windows.FileDispositionInfo, (*byte)(unsafe.Pointer(&del)), 1)
}

// fileBasicInfo is FILE_BASIC_INFO: times (0 leaves one as it is) and
// attributes (0 leaves them as they are).
type fileBasicInfo struct {
	CreationTime, LastAccessTime, LastWriteTime, ChangeTime int64
	FileAttributes                                          uint32
	_                                                       uint32
}

func (h held) clearReadOnly() error {
	var b fileBasicInfo
	if err := windows.GetFileInformationByHandleEx(h.h, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&b)), uint32(unsafe.Sizeof(b))); err != nil {
		return err
	}
	if b.FileAttributes&windows.FILE_ATTRIBUTE_READONLY == 0 {
		return nil
	}
	attrs := b.FileAttributes &^ windows.FILE_ATTRIBUTE_READONLY
	if attrs == 0 {
		attrs = windows.FILE_ATTRIBUTE_NORMAL
	}
	b = fileBasicInfo{FileAttributes: attrs}
	return windows.SetFileInformationByHandle(h.h, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&b)), uint32(unsafe.Sizeof(b)))
}

// replace renames from over the held file with POSIX semantics, which a file
// we hold (sharing delete) doesn't stop, ignoring its read-only attribute.
func (h held) replace(from, to string) error {
	p, err := windows.UTF16PtrFromString(longPath(from))
	if err != nil {
		return err
	}
	f, err := windows.CreateFile(p, windows.DELETE|windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL, 0)
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return fmt.Errorf("%w: %w", ErrInUse, err)
	}
	if err != nil {
		return err
	}
	defer windows.CloseHandle(f)
	return renameByHandle(f, to, windows.FileRenameInfoEx,
		windows.FILE_RENAME_REPLACE_IF_EXISTS|windows.FILE_RENAME_POSIX_SEMANTICS|windows.FILE_RENAME_IGNORE_READONLY_ATTRIBUTE)
}

// at compares the held handle's file with the one path opens now, links
// followed as hold follows them. The path is opened only for its
// attributes, sharing everything, so it needs no right to read the file.
func (h held) at(path string) bool {
	want, err := handleKey(h.h)
	if err != nil {
		return false
	}
	p, err := windows.UTF16PtrFromString(longPath(path))
	if err != nil {
		return false
	}
	f, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(f)
	got, err := handleKey(f)
	return err == nil && got == want
}

func (h held) close() error { return windows.CloseHandle(h.h) }
