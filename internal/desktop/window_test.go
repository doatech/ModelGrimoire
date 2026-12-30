package desktop

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
)

func TestPlaceWindow(t *testing.T) {
	// A main screen of 1920×1080 less a 40 px taskbar, and a second screen of
	// 2560×1400 to its right.
	main := rect{0, 0, 1920, 1040}
	right := rect{1920, 0, 2560, 1400}
	both := []rect{main, right}
	tests := []struct {
		name    string
		saved   *Place
		screens []rect
		scale   float64
		want    Place
	}{
		{"first launch: default size, centred", nil, both, 1, Place{X: 280, Y: 90, Width: 1360, Height: 860}},
		{"first launch at 150%: shrunk to the screen", nil, both, 1.5, Place{X: 0, Y: 0, Width: 1920, Height: 1040}},
		{"where it was", &Place{X: 100, Y: 50, Width: 1200, Height: 800}, both, 1, Place{X: 100, Y: 50, Width: 1200, Height: 800}},
		{"on the second screen", &Place{X: 2200, Y: 100, Width: 1600, Height: 1000}, both, 1, Place{X: 2200, Y: 100, Width: 1600, Height: 1000}},
		{"maximised stays maximised", &Place{X: 100, Y: 50, Width: 1200, Height: 800, Maximized: true}, both, 1,
			Place{X: 100, Y: 50, Width: 1200, Height: 800, Maximized: true}},
		{"half off the edge: moved on", &Place{X: -300, Y: -20, Width: 1200, Height: 800}, both, 1, Place{X: 0, Y: 0, Width: 1200, Height: 800}},
		{"under the taskbar: moved up", &Place{X: 100, Y: 600, Width: 1200, Height: 800}, both, 1, Place{X: 100, Y: 240, Width: 1200, Height: 800}},
		{"mostly on the second screen: kept there", &Place{X: 1800, Y: 100, Width: 1200, Height: 800}, both, 1,
			Place{X: 1920, Y: 100, Width: 1200, Height: 800}},
		{"bigger than its screen: shrunk", &Place{X: 0, Y: 0, Width: 3000, Height: 1500}, []rect{main}, 1, Place{X: 0, Y: 0, Width: 1920, Height: 1040}},
		{"its screen is gone: default on the main one", &Place{X: 2200, Y: 100, Width: 1600, Height: 1000}, []rect{main}, 1,
			Place{X: 280, Y: 90, Width: 1360, Height: 860}},
		{"its screen is gone, maximised: maximised on the main one", &Place{X: 2200, Y: 100, Width: 1600, Height: 1000, Maximized: true}, []rect{main}, 1,
			Place{X: 280, Y: 90, Width: 1360, Height: 860, Maximized: true}},
		{"a screen left of the main one", &Place{X: -1500, Y: 200, Width: 1200, Height: 700}, []rect{main, {-1600, 0, 1600, 900}}, 1,
			Place{X: -1500, Y: 200, Width: 1200, Height: 700}},
		{"a broken saved size", &Place{X: 100, Y: 100}, both, 1, Place{X: 280, Y: 90, Width: 1360, Height: 860}},
		{"no screens reported", nil, nil, 1, Place{X: 0, Y: 0, Width: 1360, Height: 860}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := placeWindow(tt.saved, tt.screens, tt.scale); got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestNavigate(t *testing.T) {
	const origin = "http://127.0.0.1:7788"
	tests := []struct {
		target string
		want   navigation
	}{
		{"http://127.0.0.1:7788/", navAllow},
		{"http://127.0.0.1:7788/#token=abc", navAllow},
		{"http://127.0.0.1:7788/index.html?x=1#settings", navAllow},
		{"https://civitai.com/models/1", navOutside},
		{"https://huggingface.co/", navOutside},
		{"http://127.0.0.1:7789/", navRefuse},      // another port is another server
		{"http://localhost:7788/", navRefuse},      // another origin: no token there
		{"https://127.0.0.1:7788/", navOutside},    // not us; harmless in a browser
		{"http://civitai.com/", navRefuse},         // plain http never leaves the window
		{"http://user@127.0.0.1:7788/", navRefuse}, // a name in the address hides where it goes
		{"https://user:pw@civitai.com/", navRefuse},
		{"file:///C:/Windows/System32/calc.exe", navRefuse},
		{"javascript:alert(1)", navRefuse},
		{"data:text/html,hi", navRefuse},
		{"blob:http://127.0.0.1:7788/0b5f", navRefuse},
		{"about:blank", navRefuse},
		{"mailto:someone@example.com", navRefuse},
		{"ms-settings:privacy", navRefuse},
		{"https:///no-host", navRefuse},
		{"", navRefuse},
		{"%", navRefuse},
	}
	for _, tt := range tests {
		if got := navigate(origin, tt.target); got != tt.want {
			t.Errorf("navigate(%q) = %d, want %d", tt.target, got, tt.want)
		}
	}
}

func TestZoomBy(t *testing.T) {
	tests := []struct {
		cur  float64
		dir  int
		want float64
	}{
		{1, 1, 1.1},
		{1, -1, 0.9},
		{1.1, -1, 1},
		{2, 1, 2},      // the top step
		{0.5, -1, 0.5}, // the bottom step
		{1.3, 1, 1.5},  // between steps (pinch zoom)
		{1.3, -1, 1.25},
		{0.6666667, 1, 0.75}, // a step as WebView2 reports it
		{1.75, 0, 1},
		{3, -1, 2},
	}
	for _, tt := range tests {
		if got := zoomBy(tt.cur, tt.dir); got != tt.want {
			t.Errorf("zoomBy(%v, %d) = %v, want %v", tt.cur, tt.dir, got, tt.want)
		}
	}
}

// The window's colours are tokens.css's, which has one value for each: the
// caption --base, its words --text and the background --base.
func TestTheWindowsColoursAreTheTokens(t *testing.T) {
	css, err := os.ReadFile(filepath.Join("..", "..", "web", "static", "css", "tokens.css"))
	if err != nil {
		t.Fatal(err)
	}
	token := func(name string) uint32 {
		m := regexp.MustCompile(`(?m)^\s*` + name + `: #([0-9A-F]{6});`).FindStringSubmatch(string(css))
		if m == nil {
			t.Fatalf("%s isn't a colour in tokens.css", name)
		}
		v, _ := strconv.ParseUint(m[1], 16, 32)
		return colorref(uint32(v>>16), uint32(v>>8&0xff), uint32(v&0xff))
	}
	if c := windowChrome; c.caption != token("--base") || c.text != token("--text") || c.ground != token("--base") {
		t.Errorf("the window paints %+v", c)
	}
}
