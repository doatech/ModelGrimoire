package desktop

import (
	"os"

	"golang.org/x/sys/windows"
)

// openURL asks the shell to open the link. The browser it starts gets the link
// on its command line, which only the person's own programs can read; the
// app's own address (in browser mode) carries its token there.
func openURL(u string) error {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(u)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, target, nil, nil, windows.SW_SHOWNORMAL)
}

// AllowForeground lets the process pid bring its window to the front. Windows
// lets only the program the person is using do that, so a second launch hands
// the right to the running app before asking it to show itself.
func AllowForeground(pid int) {
	procAllowSetForegroundWindow.Call(uintptr(uint32(pid)))
}

// Console is where to print when the exe, built as a GUI program, was started
// from a terminal: Windows gives such a program no output of its own, so it
// borrows the terminal's. It is nil when the process has an output (a console
// build, or output sent to a file) or no terminal started it.
func Console() *os.File {
	if h, err := windows.GetStdHandle(windows.STD_OUTPUT_HANDLE); err == nil && h != 0 && h != windows.InvalidHandle {
		return nil
	}
	const attachParentProcess = ^uintptr(0) // (DWORD)-1
	if r, _, _ := procAttachConsole.Call(attachParentProcess); r == 0 {
		return nil
	}
	f, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0)
	if err != nil {
		return nil
	}
	return f
}
