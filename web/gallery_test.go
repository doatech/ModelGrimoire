package web

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// box is an element's or a text's box, from its sample's top left.
type box struct {
	What string     `json:"what"`
	R    [4]float64 `json:"r"`
}

// The measure walks a sample: every element and every text (a Range for
// text), its box from the sample's top left. A sample marked data-box="own"
// shows a component whose words follow its state (a running job's step):
// only its own box is measured, which the words must not change. One marked
// data-box="shared" puts a part of its own in another's place (a row's line
// by a mark): it is compared by the boxes it shares with the first.
const measureJS = `(() => {
  // What turns (the spinner, the ring) is measured at its start, and so is
  // what a forced state starts easing: a press's give and a picture's rise
  // are transforms, which draw smaller or larger and move no box.
  for (const a of document.getAnimations()) { a.pause(); a.currentTime = 0; }
  const s = document.querySelectorAll('.gallery-sample')[%d];
  const o = s.getBoundingClientRect();
  const out = [];
  const name = (n) => n.tagName.toLowerCase() + (n.className && typeof n.className === 'string' ? '.' + n.className.trim().split(/\s+/).join('.') : '');
  const walk = (n, path) => {
    if (n.nodeType === 1) {
      if (n.getClientRects().length === 0) return; // not drawn: display: none
      const r = n.getBoundingClientRect();
      const p = path + ' > ' + name(n);
      out.push({ what: p, r: [r.x - o.x, r.y - o.y, r.width, r.height] });
      if (s.dataset.box !== 'own') for (const c of n.childNodes) walk(c, p);
    } else if (n.nodeType === 3 && n.textContent.trim()) {
      const g = document.createRange();
      g.selectNodeContents(n);
      const r = g.getBoundingClientRect();
      out.push({ what: path + ' > "' + n.textContent.trim().slice(0, 20) + '"', r: [r.x - o.x, r.y - o.y, r.width, r.height] });
    }
  };
  for (const c of s.childNodes) walk(c, '');
  return JSON.stringify(out);
})()`

// Nothing changes size on hover, press, focus, selection or any state the
// gallery shows (docs/frontend.md, "Testing"): for each group of
// samples of one component, each sample's state is forced and every box in
// it compared with the first sample's, to 0.5 px.
func TestNothingChangesSize(t *testing.T) {
	srv := httptest.NewServer(http.FileServerFS(Static()))
	defer srv.Close()
	p := openBrowser(t)
	p.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1840, "height": 1200, "deviceScaleFactor": 1, "mobile": false})
	p.navigate(srv.URL + "/gallery.html")
	p.waitFor(`document.body.dataset.ready === 'true' && document.fonts.status === 'loaded'`)
	// The lists draw their rows a frame after they are in the page.
	p.waitFor(`document.querySelectorAll('.gallery-panel .vlist-slot').length > 0`)
	p.call("DOM.enable", nil)
	p.call("CSS.enable", nil)
	var doc struct{ Root struct{ NodeID int } }
	json.Unmarshal(p.call("DOM.getDocument", map[string]any{"depth": 0}), &doc)

	var groups []struct {
		Name    string `json:"name"`
		Samples []int  `json:"samples"`
	}
	var raw string
	// A sample apart adds what the others haven't (a reason under a field);
	// one with no element shows a state its component hasn't.
	p.eval(`JSON.stringify([...document.querySelectorAll('[data-states-of]')].map((g) => ({
		name: g.dataset.statesOf,
		samples: [...g.querySelectorAll('.gallery-sample')].filter((s) => s.firstElementChild && !('apart' in s.dataset)).map((s) => [...document.querySelectorAll('.gallery-sample')].indexOf(s)),
	})))`, &raw)
	if err := json.Unmarshal([]byte(raw), &groups); err != nil {
		t.Fatal(err)
	}
	if len(groups) == 0 {
		t.Fatal("the gallery has no group of samples")
	}

	boxOf := func(sample int) string {
		var mode string
		p.eval(fmt.Sprintf(`document.querySelectorAll('.gallery-sample')[%d].dataset.box ?? ''`, sample), &mode)
		return mode
	}
	measure := func(sample int) []box {
		// Force the sample's pseudo-class state on the element that asks for it.
		var force string
		p.eval(fmt.Sprintf(`document.querySelectorAll('.gallery-sample')[%d].querySelector('[data-force]')?.dataset.force ?? ''`, sample), &force)
		var node int
		if force != "" {
			p.eval(fmt.Sprintf(`(() => { document.querySelectorAll('[data-forcing]').forEach((e) => delete e.dataset.forcing); document.querySelectorAll('.gallery-sample')[%d].querySelector('[data-force]').dataset.forcing = ''; return true })()`, sample), new(bool))
			var q struct{ NodeID int }
			json.Unmarshal(p.call("DOM.querySelector", map[string]any{"nodeId": doc.Root.NodeID, "selector": "[data-forcing]"}), &q)
			node = q.NodeID
			p.call("CSS.forcePseudoState", map[string]any{"nodeId": node, "forcedPseudoClasses": []string{force}})
		}
		var out string
		p.eval(fmt.Sprintf(measureJS, sample), &out)
		if node != 0 {
			p.call("CSS.forcePseudoState", map[string]any{"nodeId": node, "forcedPseudoClasses": []string{}})
		}
		var boxes []box
		if err := json.Unmarshal([]byte(out), &boxes); err != nil {
			t.Fatal(err)
		}
		return boxes
	}

	checked := 0
	for _, g := range groups {
		if len(g.Samples) < 2 {
			continue
		}
		first := measure(g.Samples[0])
		for _, s := range g.Samples[1:] {
			got := measure(s)
			checked++
			if boxOf(s) == "shared" {
				if n := compareShared(got, first, func(what string, got, first [4]float64) {
					t.Errorf("%s: sample %d's %s is %v, the first's %v", g.Name, s, strings.TrimPrefix(what, " > "), round(got), round(first))
				}); n == 0 {
					t.Errorf("%s: sample %d shares no box with the first", g.Name, s)
				}
				continue
			}
			if len(got) != len(first) {
				t.Errorf("%s: sample %d has %d boxes, the first %d", g.Name, s, len(got), len(first))
				continue
			}
			for i := range got {
				if d := maxDiff(got[i].R, first[i].R); d > 0.5 {
					t.Errorf("%s: sample %d's %s is %v, the first's %v", g.Name, s, strings.TrimPrefix(got[i].What, " > "), round(got[i].R), round(first[i].R))
					break
				}
			}
		}
	}
	t.Logf("%d groups, %d samples compared with their group's first", len(groups), checked)
	noConsoleErrors(t, p)
}

// The gallery draws with the app's own stylesheets, every one in the app's
// order, then its own: a component whose sheet it lacks would be measured,
// and looked at in a contrast theme, unstyled.
func TestTheGalleryHasTheAppsStylesheets(t *testing.T) {
	sheet := regexp.MustCompile(`<link rel="stylesheet" href="([^"]+)">`)
	sheets := func(name string) []string {
		b, err := fs.ReadFile(Static(), name)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, m := range sheet.FindAllStringSubmatch(string(b), -1) {
			out = append(out, m[1])
		}
		return out
	}
	app, gallery := sheets("index.html"), sheets("gallery.html")
	if want := append(slices.Clone(app), "js/test/gallery/gallery.css"); !slices.Equal(gallery, want) {
		t.Errorf("gallery.html's stylesheets are\n%s\nnot the app's and its own:\n%s", strings.Join(gallery, "\n"), strings.Join(want, "\n"))
	}
}

// stateClass is a state's class in a box's path (is-on, is-idle): a part
// in another state is the same part.
var stateClass = regexp.MustCompile(`\.is-[\w-]+`)

// compareShared compares the boxes got shares with first, each named by its
// path, its state classes left out, and which of that path it is; it tells
// bad of the first that moved or changed height, and answers how many it
// compared. Widths aren't compared: a part beside the one put in another's
// place (a name beside a count gone) may take the room it leaves.
func compareShared(got, first []box, bad func(what string, got, first [4]float64)) int {
	key := func(bs []box) (map[string]box, []string) {
		m, order, seen := map[string]box{}, []string{}, map[string]int{}
		for _, b := range bs {
			base := stateClass.ReplaceAllString(b.What, "")
			k := fmt.Sprintf("%s#%d", base, seen[base])
			seen[base]++
			m[k] = b
			order = append(order, k)
		}
		return m, order
	}
	was, _ := key(first)
	now, order := key(got)
	n := 0
	for _, k := range order {
		f, ok := was[k]
		if !ok || inIcon(k) {
			continue
		}
		n++
		a, b := now[k].R, f.R
		a[2], b[2] = 0, 0
		if maxDiff(a, b) > 0.5 {
			bad(now[k].What, now[k].R, f.R)
			return n
		}
	}
	return n
}

// inIcon says whether a box's path is inside an icon's svg: what an icon
// draws is its own, not the layout's.
func inIcon(path string) bool {
	i := strings.LastIndex(path, " > svg")
	return i >= 0 && strings.Contains(path[i+len(" > svg"):], " > ")
}

func maxDiff(a, b [4]float64) float64 {
	d := 0.0
	for i := range a {
		d = max(d, math.Abs(a[i]-b[i]))
	}
	return d
}

func round(r [4]float64) [4]float64 {
	for i := range r {
		r[i] = math.Round(r[i]*10) / 10
	}
	return r
}
