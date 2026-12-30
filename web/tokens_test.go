package web

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// rgba is a colour with its alpha, 0 to 1.
type rgba struct{ r, g, b, a float64 }

var (
	hexColour = regexp.MustCompile(`^#([0-9A-Fa-f]{6})$`)
	rgbColour = regexp.MustCompile(`^rgb\((\d+) (\d+) (\d+) / (\d+(?:\.\d+)?)%\)$`)
	tokenLine = regexp.MustCompile(`(?m)^\s*(--[a-z0-9-]+):\s*(.+);$`)
)

func parseColour(s string) (rgba, error) {
	s = strings.TrimSpace(s)
	if m := hexColour.FindStringSubmatch(s); m != nil {
		v, _ := strconv.ParseUint(m[1], 16, 32)
		return rgba{float64(v >> 16), float64(v >> 8 & 0xff), float64(v & 0xff), 1}, nil
	}
	if m := rgbColour.FindStringSubmatch(s); m != nil {
		var c [4]float64
		for i := range c {
			c[i], _ = strconv.ParseFloat(m[i+1], 64)
		}
		return rgba{c[0], c[1], c[2], c[3] / 100}, nil
	}
	return rgba{}, fmt.Errorf("%q isn't a colour as tokens.css writes them", s)
}

// tokens reads tokens.css: each token's value, and each colour's. A token is
// set once: one value, dark only (frontend.md, "Colour").
func tokens(t *testing.T) (all map[string]string, colours map[string]rgba) {
	t.Helper()
	css, err := os.ReadFile(filepath.Join("static", "css", "tokens.css"))
	if err != nil {
		t.Fatal(err)
	}
	all, colours = map[string]string{}, map[string]rgba{}
	for _, m := range tokenLine.FindAllStringSubmatch(string(css), -1) {
		if _, ok := all[m[1]]; ok {
			t.Errorf("%s is set twice in tokens.css", m[1])
		}
		all[m[1]] = m[2]
		if c, err := parseColour(m[2]); err == nil {
			colours[m[1]] = c
		} else if strings.HasPrefix(m[2], "#") || strings.HasPrefix(m[2], "rgb(") {
			t.Errorf("%s: %v", m[1], err)
		}
	}
	return all, colours
}

// designColour reads a value of design.md's Colour tables: "`#6E8BFF`" or
// "`#6E8BFF` at 12 %" or "`#FFFFFF` at 2.5 %".
func designColour(s string) (rgba, error) {
	m := regexp.MustCompile("^`(#[0-9A-Fa-f]{6})`(?: at (\\d+(?:\\.\\d+)?) %)?$").FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return rgba{}, fmt.Errorf("%q isn't a colour", s)
	}
	c, _ := parseColour(m[1])
	if m[2] != "" {
		a, _ := strconv.ParseFloat(m[2], 64)
		c.a = a / 100
	}
	return c, nil
}

// designValue reads a size or a time of design.md's tables as tokens.css
// writes it: "48" is 48px, "160 ms" 160ms, "6 s" 6s, "full" 9999px. It
// answers "" for a value of another kind.
func designValue(s string) string {
	s = strings.TrimSpace(s)
	if s == "full" {
		return "9999px"
	}
	if m := regexp.MustCompile(`^(\d+)(?: (ms|s))?$`).FindStringSubmatch(s); m != nil {
		if m[2] == "" {
			return m[1] + "px"
		}
		return m[1] + m[2]
	}
	return ""
}

// Every token is named in design.md (frontend.md, "CSS": tokens are named as
// it names them), and each colour, size, time and step of type is its
// table's, so the two can't drift apart.
func TestEveryTokenIsInDesign(t *testing.T) {
	all, colours := tokens(t)
	b, err := os.ReadFile(filepath.Join("..", "docs", "design.md"))
	if err != nil {
		t.Fatal(err)
	}
	design := string(b)
	for name := range all {
		if !strings.Contains(design, "`"+name+"`") {
			t.Errorf("%s is in tokens.css but not in design.md", name)
		}
	}
	row := regexp.MustCompile("(?m)^\\| `(--[a-z0-9-]+)` \\| ([^|]+) \\|")
	seen, values := 0, 0
	for _, m := range row.FindAllStringSubmatch(design, -1) {
		got, ok := all[m[1]]
		if c, err := designColour(m[2]); err == nil {
			seen++
			if !ok {
				t.Errorf("design.md's colour %s isn't in tokens.css", m[1])
			} else if colours[m[1]] != c {
				t.Errorf("%s is %s in tokens.css, %s in design.md", m[1], got, strings.TrimSpace(m[2]))
			}
			continue
		}
		if want := designValue(m[2]); want != "" {
			values++
			if got != want {
				t.Errorf("%s is %q in tokens.css, %s in design.md", m[1], got, strings.TrimSpace(m[2]))
			}
		}
	}
	if seen != len(colours) || seen == 0 {
		t.Errorf("design.md's Colour tables have %d colours, tokens.css %d", seen, len(colours))
	}
	if values == 0 {
		t.Error("no size or time of design.md's tables read")
	}
	// The type scale: "| `--type-body` | Inter | 13 / 16 · 400, 510 |" is
	// 400 13px/16px "Inter", the first weight being the step's own.
	step := regexp.MustCompile("(?m)^\\| `(--type-[a-z]+)` \\| (Inter|mono) \\| (\\d+) / (\\d+) · (\\d+)")
	steps := 0
	for _, m := range step.FindAllStringSubmatch(design, -1) {
		steps++
		family := `"Inter"`
		if m[2] == "mono" {
			family = `"JetBrains Mono"`
		}
		want := fmt.Sprintf("%s %spx/%spx %s,", m[5], m[3], m[4], family)
		if !strings.HasPrefix(all[m[1]], want) {
			t.Errorf("%s is %q in tokens.css; design.md's is %s…", m[1], all[m[1]], want)
		}
	}
	if steps != 7 {
		t.Errorf("design.md's type scale has %d steps, not 7", steps)
	}
	for name, want := range map[string]string{"--weight-medium": "510", "--weight-strong": "590"} {
		if all[name] != want {
			t.Errorf("%s is %q, not %s", name, all[name], want)
		}
	}
}

func luminance(c rgba) float64 {
	lin := func(v float64) float64 {
		v /= 255
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.r) + 0.7152*lin(c.g) + 0.0722*lin(c.b)
}

// over puts c over ground, as a wash sits on the page.
func over(c, ground rgba) rgba {
	mix := func(a, b float64) float64 { return a*c.a + b*(1-c.a) }
	return rgba{mix(c.r, ground.r), mix(c.g, ground.g), mix(c.b, ground.b), 1}
}

func ratio(a, b rgba) float64 {
	la, lb := luminance(a), luminance(b)
	return (max(la, lb) + 0.05) / (min(la, lb) + 0.05)
}

// Every pair design.md's Colour tables put together meets its ratio
// (frontend.md, "Testing"): words at 4.5:1 on each surface they sit on, marks
// and control edges at 3:1, a wash put over the ground under it first.
func TestTokensMeetContrast(t *testing.T) {
	_, c := tokens(t)
	// A ground: a surface, or a wash over the surface it sits on.
	type ground struct{ wash, on string }
	colourOf := func(g ground) rgba {
		if g.on == "" {
			return c[g.wash]
		}
		return over(c[g.wash], c[g.on])
	}
	nameOf := func(g ground) string {
		if g.on == "" {
			return g.wash
		}
		return g.wash + " over " + g.on
	}
	lowest, lowestAt := math.Inf(1), ""
	check := func(fg string, g ground, want float64) {
		t.Helper()
		bg := colourOf(g)
		got := ratio(over(c[fg], bg), bg)
		if want == 4.5 && got < lowest {
			lowest, lowestAt = got, fg+" on "+nameOf(g)
		}
		if got < want {
			t.Errorf("%s %v on %s %v is %.2f:1, under %.1f:1", fg, c[fg], nameOf(g), bg, got, want)
		}
	}

	// Every word but the chosen pill's on what the panel, the window and
	// what floats are made of: rows, heads, boxes, fields, menus, dialogs,
	// messages and the add box. The state colours are words too: a failure,
	// a delete, an update.
	words := []string{"--text", "--text-2", "--text-3", "--muted", "--pill-text", "--count-on", "--accent-text",
		"--working", "--done", "--needs-you", "--new", "--danger"}
	everywhere := []ground{{"--base", ""}, {"--panel", ""}, {"--raised", ""}, {"--add", ""}, {"--add-well", ""},
		{"--pill", ""}, {"--pill-hover", ""},
		{"--hover", "--panel"}, {"--ghost-hover", "--panel"}, {"--accent-wash", "--panel"}, {"--accent-wash-soft", "--panel"},
		{"--group-head", "--panel"}, {"--box", "--panel"}, {"--notice", "--panel"}, {"--field", "--panel"},
		{"--segments", "--panel"}, {"--field", "--raised"}, {"--hover", "--base"}, {"--ghost-hover", "--base"}}
	for _, g := range everywhere {
		for _, w := range words {
			check(w, g, 4.5)
		}
	}
	// A chosen pill or segment, Cancel and tooltips: their words and the
	// count on a chosen pill. A menu's current item: its words, and Delete.
	for _, w := range []string{"--text", "--text-2", "--text-3", "--count-on"} {
		check(w, ground{"--pill-on", ""}, 4.5)
	}
	for _, w := range []string{"--text", "--text-2", "--text-3", "--accent-text", "--danger"} {
		check(w, ground{"--ghost-hover", "--raised"}, 4.5)
	}
	// The picture large's "2 of 11" sits on --scrim-deep over the page, at
	// its brightest where the page's words are under it.
	check("--text-3", ground{"--scrim-deep", "--text"}, 4.5)
	// A danger button under the pointer and pressed.
	for _, g := range []ground{{"--danger-wash", "--raised"}, {"--danger-press", "--raised"}, {"--danger-wash", "--panel"}} {
		check("--danger", g, 4.5)
	}
	// The main button's words in each of its states; a ticked box's tick.
	for _, g := range []string{"--main", "--main-hover", "--main-press"} {
		check("--on-main", ground{g, ""}, 4.5)
	}
	check("--on-main", ground{"--accent", ""}, 3)

	// Marks and control edges at 3:1 on what they sit on: a box's or a
	// radio's edge and an off switch, a ticked box, the focus ring, a switch
	// that is on, and progress on its track.
	for _, g := range []ground{{"--base", ""}, {"--panel", ""}, {"--raised", ""}, {"--add-well", ""}, {"--pill", ""},
		{"--hover", "--panel"}, {"--accent-wash", "--panel"}, {"--field", "--raised"}} {
		check("--edge", g, 3)
		check("--accent", g, 3)
		check("--switch-on", g, 3)
	}
	check("--accent", ground{"--pill-on", ""}, 3)
	for _, on := range []string{"--panel", "--raised"} {
		check("--text-3", ground{"--track", on}, 3)
	}
	// A switch's knob on its track, on and off.
	check("--text", ground{"--switch-on", ""}, 3)
	check("--muted", ground{"--track", "--raised"}, 3)
	t.Logf("the lowest words: %.2f:1, %s", lowest, lowestAt)
}
