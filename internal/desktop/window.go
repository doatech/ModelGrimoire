package desktop

import (
	"errors"
	"log/slog"
	"net/url"
)

// ErrNoWindow means this system has no app window; the app opens the default
// browser instead.
var ErrNoWindow = errors.New("the app's window needs Windows and its WebView2")

// WindowOptions are what the window needs.
type WindowOptions struct {
	URL     string // the app's address, with its token in the fragment
	Profile string // WebView2's profile folder, <data>/webview2
	Place   *Place // where the window was when it last closed; nil the first time
	Debug   bool   // dev tools, the browser's own menu and keys
	Log     *slog.Logger
	// EndSession runs on the window's thread when Windows ends the session.
	// Windows may end the process once it returns, so it returns once the app
	// has stopped its work.
	EndSession func()
	// Copied gets the clipboard's text when the window comes to the front
	// and something was copied while it was at the back. It runs on a
	// goroutine of its own.
	Copied func(text string)
}

// Place is where the window is on the screens, in pixels, and whether it is
// maximised (then X, Y, Width and Height are where it goes when restored).
type Place struct {
	X         int  `json:"x"`
	Y         int  `json:"y"`
	Width     int  `json:"width"`
	Height    int  `json:"height"`
	Maximized bool `json:"maximized"`
}

// rect is a screen rectangle in pixels.
type rect struct{ x, y, w, h int }

// Default size, in pixels at 100% scale (spec § 12, "Window").
const defaultWidth, defaultHeight = 1360, 860

// placeWindow decides where the window opens: where it was, if that is still
// on a screen, moved and shrunk to fit the screen it is mostly on; otherwise
// the default size at this scale, centred on the main screen. screens are the
// work areas (the screen less the taskbar), the main one first.
func placeWindow(saved *Place, screens []rect, scale float64) Place {
	if len(screens) == 0 {
		screens = []rect{{0, 0, defaultWidth, defaultHeight}}
	}
	if saved != nil && saved.Width > 0 && saved.Height > 0 {
		win := rect{saved.X, saved.Y, saved.Width, saved.Height}
		best, most := rect{}, 0
		for _, s := range screens {
			if a := overlap(win, s); a > most {
				best, most = s, a
			}
		}
		if most > 0 {
			r := fit(win, best)
			return Place{X: r.x, Y: r.y, Width: r.w, Height: r.h, Maximized: saved.Maximized}
		}
	}
	main := screens[0]
	r := fit(rect{w: int(defaultWidth * scale), h: int(defaultHeight * scale)}, main)
	r.x = main.x + (main.w-r.w)/2
	r.y = main.y + (main.h-r.h)/2
	return Place{X: r.x, Y: r.y, Width: r.w, Height: r.h, Maximized: saved != nil && saved.Maximized}
}

// overlap is the area two rectangles share.
func overlap(a, b rect) int {
	w := min(a.x+a.w, b.x+b.w) - max(a.x, b.x)
	h := min(a.y+a.h, b.y+b.h) - max(a.y, b.y)
	if w <= 0 || h <= 0 {
		return 0
	}
	return w * h
}

// fit shrinks r to the screen s and moves it fully onto it.
func fit(r, s rect) rect {
	r.w, r.h = min(r.w, s.w), min(r.h, s.h)
	r.x = min(max(r.x, s.x), s.x+s.w-r.w)
	r.y = min(max(r.y, s.y), s.y+s.h-r.h)
	return r
}

// navigation is what the window does with a page asking to go somewhere.
type navigation int

const (
	navRefuse  navigation = iota // stay on the page
	navAllow                     // our own origin
	navOutside                   // a web page: offer to open it in the browser
)

// navigate decides where the page may go (docs/security.md, "The window"):
// anywhere on our own origin; to an https: page only in the default browser,
// after the person agrees; nowhere else.
func navigate(origin, target string) navigation {
	u, err := url.Parse(target)
	if err != nil || u.User != nil || u.Opaque != "" {
		return navRefuse
	}
	switch {
	case u.Scheme == "http" && "http://"+u.Host == origin:
		return navAllow
	case u.Scheme == "https" && u.Host != "":
		return navOutside
	}
	return navRefuse
}

// Zoom steps for Ctrl+Plus and Ctrl+Minus; Ctrl+0 goes back to 1.
var zoomSteps = []float64{0.5, 0.67, 0.75, 0.8, 0.9, 1, 1.1, 1.25, 1.5, 1.75, 2}

// zoomBy moves cur one step up (dir > 0) or down (dir < 0), or back to 1
// (dir == 0). A factor between steps (pinch zoom) moves to the next one.
func zoomBy(cur float64, dir int) float64 {
	switch {
	case dir > 0:
		for _, z := range zoomSteps {
			if z > cur+0.01 {
				return z
			}
		}
		return zoomSteps[len(zoomSteps)-1]
	case dir < 0:
		for i := len(zoomSteps) - 1; i >= 0; i-- {
			if zoomSteps[i] < cur-0.01 {
				return zoomSteps[i]
			}
		}
		return zoomSteps[0]
	}
	return 1
}

// chrome is what the window paints itself, as COLORREFs (0x00BBGGRR): the
// page's own colours, as the app is dark only. Windows 11's caption in --base
// and its words in --text, so the title bar runs into the rail and the
// sidebar, and WebView2's background in --base until the page paints. The
// values are tokens.css's, which a test checks.
type chrome struct {
	caption, text, ground uint32
}

func colorref(r, g, b uint32) uint32 { return b<<16 | g<<8 | r }

var windowChrome = chrome{caption: colorref(0x09, 0x09, 0x09), text: colorref(0xF7, 0xF7, 0xF7), ground: colorref(0x09, 0x09, 0x09)}
