package desktop

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procOpenClipboard              = user32.NewProc("OpenClipboard")
	procCloseClipboard             = user32.NewProc("CloseClipboard")
	procGetClipboardData           = user32.NewProc("GetClipboardData")
	procGetClipboardSequenceNumber = user32.NewProc("GetClipboardSequenceNumber")
	procGlobalLock                 = kernel32.NewProc("GlobalLock")
	procGlobalUnlock               = kernel32.NewProc("GlobalUnlock")
	procGlobalSize                 = kernel32.NewProc("GlobalSize")
)

const (
	wmActivate     = 0x0006
	waInactive     = 0
	cfUnicodeText  = 13
	maxCopiedChars = 4096 // more is no link copied to add, and isn't read
)

// clipboardSeq is the clipboard's sequence number: it changes whenever
// anything puts something on it, this app included.
func clipboardSeq() uint32 {
	n, _, _ := procGetClipboardSequenceNumber.Call()
	return uint32(n)
}

// activated is the window coming to the front, or going to the back: what
// was copied while it was at the back, and only that, goes to Copied (the
// app's own copies are made while it is in front).
func (w *Window) activated(front bool) {
	seq := clipboardSeq()
	if !front {
		w.clipSeq = seq
		return
	}
	if seq == w.clipSeq || w.opts.Copied == nil {
		return
	}
	w.clipSeq = seq
	if text := clipboardText(w.hwnd); text != "" {
		go w.opts.Copied(text)
	}
}

// clipboardText is the clipboard's text, if it holds text of at most
// maxCopiedChars; "" otherwise, or when another app holds the clipboard.
func clipboardText(hwnd windows.HWND) string {
	if r, _, _ := procOpenClipboard.Call(uintptr(hwnd)); r == 0 {
		return ""
	}
	defer procCloseClipboard.Call()
	h, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if h == 0 {
		return ""
	}
	size, _, _ := procGlobalSize.Call(h)
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		return ""
	}
	defer procGlobalUnlock.Call(h)
	n := int(size / 2)
	if n == 0 || n > maxCopiedChars+1 {
		return ""
	}
	return windows.UTF16ToString(unsafe.Slice((*uint16)(unsafe.Add(nil, p)), n))
}
