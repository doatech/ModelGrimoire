package web

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var procGetProcessMemoryInfo = windows.NewLazySystemDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")

// rss is a process's resident memory: its working set, as Task Manager's
// details show it.
func rss(pid int) (int64, bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0, false
	}
	defer windows.CloseHandle(h)
	var c struct { // PROCESS_MEMORY_COUNTERS
		cb, pageFaults                       uint32
		peakWorkingSet, workingSet           uintptr
		peakPaged, paged, peakNonPaged, nonP uintptr
		pagefile, peakPagefile               uintptr
	}
	c.cb = uint32(unsafe.Sizeof(c))
	if r, _, _ := procGetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&c)), uintptr(c.cb)); r == 0 {
		return 0, false
	}
	return int64(c.workingSet), true
}
