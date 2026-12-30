package jobs

import (
	"runtime"

	"golang.org/x/sys/windows"
)

var procSetThreadPriority = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadPriority")

const (
	threadModeBackgroundBegin = 0x00010000
	threadModeBackgroundEnd   = 0x00020000
)

// lowerPriority runs the calling goroutine's thread at background priority,
// which lowers its disk and memory priority too, until end is called.
func lowerPriority() (end func(), err error) {
	runtime.LockOSThread()
	if err := setThreadPriority(threadModeBackgroundBegin); err != nil {
		runtime.UnlockOSThread()
		return nil, err
	}
	return func() {
		setThreadPriority(threadModeBackgroundEnd)
		runtime.UnlockOSThread()
	}, nil
}

func setThreadPriority(mode uintptr) error {
	if r, _, err := procSetThreadPriority.Call(uintptr(windows.CurrentThread()), mode); r == 0 {
		return err
	}
	return nil
}
