package desktop

import (
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Notifications (docs/spec.md, § 12 "Window"): a balloon from an icon in the
// notification area, which Windows 10 and 11 show as a notification. The
// icon is there only while a notification is; clicking either brings the
// window back.

var (
	shell32              = windows.NewLazySystemDLL("shell32.dll")
	procShellNotifyIconW = shell32.NewProc("Shell_NotifyIconW")
)

const (
	nimAdd        = 0
	nimModify     = 1
	nimDelete     = 2
	nimSetVersion = 4

	nifMessage = 0x01
	nifIcon    = 0x02
	nifTip     = 0x04
	nifInfo    = 0x10

	niifInfo           = 0x01
	notifyIconVersion4 = 4

	wmLButtonUp         = 0x0202
	ninBalloonHide      = 0x0400 + 3 // WM_USER + 3
	ninBalloonTimeout   = 0x0400 + 4
	ninBalloonUserClick = 0x0400 + 5

	wmNotify = 0x8000 + 2 // WM_APP + 2: the notification icon's messages
)

// notifyIconData is NOTIFYICONDATAW.
type notifyIconData struct {
	size            uint32
	hwnd            windows.HWND
	id              uint32
	flags           uint32
	callbackMessage uint32
	icon            windows.Handle
	tip             [128]uint16
	state           uint32
	stateMask       uint32
	info            [256]uint16
	version         uint32 // also the timeout, which Windows ignores now
	infoTitle       [64]uint16
	infoFlags       uint32
	guidItem        windows.GUID
	balloonIcon     windows.Handle
}

// Notify shows a notification, unless the window is in front: the person
// sees the page then.
func (w *Window) Notify(title, text string) {
	w.post(func() {
		if w.inFront() {
			return
		}
		if err := w.showNotification(title, text); err != nil {
			w.log.Warn("couldn't show a notification", "err", err)
		}
	})
}

// inFront reports whether the window is the one the person is using.
func (w *Window) inFront() bool {
	fg, _, _ := procGetForegroundWindow.Call()
	iconic, _, _ := procIsIconic.Call(uintptr(w.hwnd))
	return windows.HWND(fg) == w.hwnd && iconic == 0
}

func (w *Window) iconData() notifyIconData {
	d := notifyIconData{hwnd: w.hwnd, id: 1}
	d.size = uint32(unsafe.Sizeof(d))
	return d
}

// showNotification adds the icon if it isn't there, and shows text from it.
func (w *Window) showNotification(title, text string) error {
	if !w.notifying {
		d := w.iconData()
		d.flags = nifMessage | nifIcon | nifTip
		d.callbackMessage = wmNotify
		d.icon = w.iconSm
		putUTF16(d.tip[:], "Model Grimoire")
		if r, _, err := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&d))); r == 0 {
			return fmt.Errorf("adding the notification icon: %w", err)
		}
		d.version = notifyIconVersion4
		procShellNotifyIconW.Call(nimSetVersion, uintptr(unsafe.Pointer(&d)))
		w.notifying = true
	}
	d := w.iconData()
	d.flags = nifInfo
	d.infoFlags = niifInfo
	putUTF16(d.infoTitle[:], title)
	putUTF16(d.info[:], text)
	if r, _, err := procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&d))); r == 0 {
		return fmt.Errorf("showing the notification: %w", err)
	}
	return nil
}

// notified handles the icon's messages: a click brings the window back, and
// the icon goes with its notification.
func (w *Window) notified(lp uintptr) {
	switch uint32(lp) & 0xFFFF { // the event; the icon's id is above it
	case ninBalloonUserClick, wmLButtonUp:
		w.endNotification()
		w.bringBack()
	case ninBalloonTimeout, ninBalloonHide:
		w.endNotification()
	}
}

// endNotification takes the icon away.
func (w *Window) endNotification() {
	if !w.notifying {
		return
	}
	d := w.iconData()
	procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&d)))
	w.notifying = false
}

// putUTF16 writes s into a fixed field of a Windows structure, cut to fit,
// never in the middle of a character, and ending in NUL.
func putUTF16(dst []uint16, s string) {
	u, _ := windows.UTF16FromString(strings.ReplaceAll(s, "\x00", ""))
	u = u[:len(u)-1] // its NUL
	if len(u) > len(dst)-1 {
		u = u[:len(dst)-1]
		if last := u[len(u)-1]; last >= 0xD800 && last < 0xDC00 { // the first half of a pair
			u = u[:len(u)-1]
		}
	}
	n := copy(dst, u)
	dst[n] = 0
}
