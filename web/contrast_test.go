package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// What a Windows contrast theme needs of the gallery (docs/design.md,
// "Contrast themes"), checked under forced colours emulated over the DevTools
// protocol. Windows' own themes can't be looked at here: the emulation is the
// check (#204).
const (
	// Controls told apart by fill carry a border, which the theme paints.
	contrastControls = `.button, .select, .pill-tab, .chip, .segment, .switch, .box, .radio, .field-input, .settings-find, .menu-item, .tag`
	// Current, selected, chosen and on take Highlight under HighlightText.
	contrastChosen = `.pill-tab[aria-selected="true"], .segment[aria-checked="true"], .chip[aria-pressed="true"],
		.row[aria-selected="true"], .row.is-picked, .menu-item.is-current, .icon-button[aria-pressed="true"],
		.search-row[aria-selected="true"], .sidebar-item[aria-current="page"], .rail-place[aria-current="page"],
		.settings-match[aria-selected="true"], .box:checked:enabled, .box:indeterminate:enabled, .switch:checked:enabled`
	// (A chosen radio is its 4 px Highlight ring round a Canvas centre.)
	// Marks fill in Highlight or CanvasText.
	contrastMarks = `.progress-value, .tidy-share-fill, .tidy-drive-part:not(.is-free), .tidy-drive-key:not(.is-free)`
	// What a mark fills sits on a track with an edge; a drive's free part
	// is its track.
	contrastTracks = `.progress, .tidy-drive-part.is-free, .tidy-drive-key.is-free`
	// Pictures stay as they are, inside an edge.
	contrastPictures = `.picture`
)

// contrastJS runs the checks under forced colours and returns what fails and
// how many of each it looked at. Before forcing, it marks what has a shadow
// (a raised surface, which needs an edge instead) and checks that focus adds
// no shadow: a ring drawn with box-shadow is gone in a contrast theme.
const contrastJS = `(async () => {
  const q = (s) => [...document.querySelectorAll('.gallery-sample, .gallery-free')].flatMap((g) => [...g.querySelectorAll(s)])
    .filter((e) => e.getClientRects().length > 0);
  const name = (e) => e.tagName.toLowerCase() + [...e.classList].map((c) => '.' + c).join('') +
    ' in ' + (e.closest('[data-state]')?.dataset.state ?? e.closest('.gallery-group')?.querySelector('h2')?.textContent ?? '?');
  const bad = [], seen = {};
  // The ground under an element: the first one up with a background.
  const clear = (c) => c === 'transparent' || /rgba\(.*, 0\)$/.test(c);
  const groundOf = (e) => {
    for (let g = e.parentElement; g; g = g.parentElement) {
      const c = getComputedStyle(g).backgroundColor;
      if (!clear(c)) return c;
    }
    return 'transparent';
  };
  const count = (k) => { seen[k] = (seen[k] ?? 0) + 1; };
  const focusable = q('button, a[href], input, select, textarea, [tabindex]');

  // Unforced: what has a shadow, what is a filled mark (small, or a line;
  // an element or its ::before or ::after), and focus adds none. A mark
  // drawn by a gradient (the busy button's working circle) is one the theme
  // takes away, unforced or not.
  const marks = [], gradients = [];
  for (const e of q('*')) {
    if (getComputedStyle(e).boxShadow !== 'none') e.dataset.shadowed = '';
    for (const pseudo of [null, '::before', '::after']) {
      const cs = getComputedStyle(e, pseudo);
      if (pseudo && (cs.content === 'none' || cs.display === 'none')) continue;
      const w = parseFloat(cs.width), h = parseFloat(cs.height);
      // A 1 px line only divides; a mark is 2 px or more.
      if (!(Math.min(w, h) >= 2) || (w > 16 && h > 4) || cs.opacity === '0' || cs.visibility !== 'visible') continue;
      if (cs.backgroundImage.includes('gradient(')) gradients.push([e, pseudo]);
      if (cs.backgroundColor === 'transparent' || /rgba\(.*, 0\)$/.test(cs.backgroundColor)) continue;
      // A ground that only hides what is behind it (the plan's road under
      // its marks) is no mark.
      if (cs.backgroundColor === (pseudo ? getComputedStyle(e).backgroundColor : groundOf(e))) continue;
      marks.push([e, pseudo]);
    }
  }
  for (const e of focusable) {
    const rest = getComputedStyle(e).boxShadow;
    e.focus({ focusVisible: true });
    if (document.activeElement !== e) continue;
    count('focus without forcing');
    if (getComputedStyle(e).boxShadow !== rest) bad.push('focus draws a shadow on ' + name(e));
    e.blur();
  }

  await window.__force();
  await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
  // What eases to its new colours (a control under the pointer, or forced)
  // is looked at where it ends.
  for (const a of document.getAnimations()) if (a instanceof CSSTransition) a.finish();
  const probe = document.createElement('div');
  document.body.append(probe);
  const sys = (c) => { probe.style.cssText = 'forced-color-adjust: none; background: ' + c; return getComputedStyle(probe).backgroundColor; };
  const hl = sys('Highlight'), ht = sys('HighlightText'), ct = sys('CanvasText'), cv = sys('Canvas');
  const gt = sys('GrayText'), onCanvas = new Set([ct, sys('LinkText'), gt, sys('ButtonText')]);
  probe.remove();
  const edged = (cs) => ['Top', 'Right', 'Bottom', 'Left'].every((s) => cs['border' + s + 'Style'] !== 'none' &&
    parseFloat(cs['border' + s + 'Width']) >= 1 && !clear(cs['border' + s + 'Color']));
  const outlined = (cs) => cs.outlineStyle !== 'none' && parseFloat(cs.outlineWidth) >= 1 && !clear(cs.outlineColor);

  // A ring is the focused element's own outline, 2 px or more (a 1 px one is
  // an edge, a picture's), or one focus brings to what holds it: a cursor
  // row's, there at rest, doesn't count for what is in it. The rename field
  // is drawn only while it has focus, ring and all.
  const ring = (cs) => outlined(cs) ? cs.outlineStyle + cs.outlineWidth + cs.outlineColor + cs.outlineOffset : '';
  const ringed = (cs) => outlined(cs) && parseFloat(cs.outlineWidth) >= 2;
  for (const e of focusable) {
    const chain = [];
    for (let n = e; n && !n.classList.contains('gallery-sample'); n = n.parentElement) chain.push([n, ring(getComputedStyle(n))]);
    e.focus({ focusVisible: true });
    if (document.activeElement !== e) continue;
    count('focus');
    const ok = ringed(getComputedStyle(e)) || e.closest('.rename-field') !== null ||
      chain.some(([n, rest]) => { const r = ring(getComputedStyle(n)); return r && r !== rest; });
    if (!ok) { const cs = getComputedStyle(e); bad.push('no ring on focus: ' + name(e) + ' ' + cs.outlineStyle + ' ' + cs.outlineWidth + ' ' + cs.outlineColor + ' ' + e.matches(':focus-visible')); }
    // A ring drawn outside the element sits on what holds it, one inside on
    // the element: either way it must not be that ground's colour.
    const cs = getComputedStyle(e);
    if (ring(cs) !== '') {
      let g = e;
      if (parseFloat(cs.outlineOffset) > -parseFloat(cs.outlineWidth)) g = e.parentElement;
      while (g && clear(getComputedStyle(g).backgroundColor)) g = g.parentElement;
      const ground = g ? getComputedStyle(g).backgroundColor : cv;
      if (cs.outlineColor === ground) bad.push('a ring the colour of its ground: ' + name(e) + ' ' + cs.outlineColor);
    }
    e.blur();
  }
  for (const e of q(` + "`" + `CONTROLS` + "`" + `)) {
    count('controls');
    if (!edged(getComputedStyle(e))) bad.push('no border at rest: ' + name(e));
  }
  for (const e of q('[data-shadowed]')) {
    const cs = getComputedStyle(e);
    count('raised');
    if (!edged(cs) && !outlined(cs)) bad.push('a raised surface has no edge: ' + name(e));
  }
  for (const e of q(` + "`" + `CHOSEN` + "`" + `)) {
    count('chosen');
    const cs = getComputedStyle(e);
    if (cs.backgroundColor !== hl) bad.push('not Highlight when chosen: ' + name(e) + ' is ' + cs.backgroundColor);
    else if (e.textContent.trim() && cs.color !== ht) bad.push('not HighlightText when chosen: ' + name(e) + ' is ' + cs.color);
  }
  for (const e of q(` + "`" + `MARKS` + "`" + `)) {
    count('marks');
    const c = getComputedStyle(e).backgroundColor;
    if (groundOf(e) === hl ? c !== ht : c !== hl && c !== ct) bad.push('a mark not in Highlight or CanvasText: ' + name(e) + ' is ' + c);
  }
  // Every filled mark is still drawn: in a system colour that isn't its
  // ground's, or with an edge.
  for (const [e, pseudo] of marks) {
    if (e.getClientRects().length === 0) continue;
    count('filled marks');
    const cs = getComputedStyle(e, pseudo), c = cs.backgroundColor;
    if (cs.content === 'none' && pseudo) continue;
    const ground = pseudo ? (clear(getComputedStyle(e).backgroundColor) ? groundOf(e) : getComputedStyle(e).backgroundColor) : groundOf(e);
    if ((clear(c) || c === ground) && !edged(cs) && !outlined(cs)) bad.push('a mark is gone: ' + name(e) + (pseudo ?? '') + ', ' + c + ' on ' + ground);
  }
  for (const [e, pseudo] of gradients) {
    if (e.getClientRects().length === 0) continue;
    count('gradient marks');
    const cs = getComputedStyle(e, pseudo);
    // One the contrast layer takes away itself (a bar's sheen, a light over
    // its fill and no mark) is gone on purpose.
    if (pseudo && cs.display === 'none') continue;
    if (!cs.backgroundImage.includes('gradient(')) bad.push('a mark drawn by a gradient is gone: ' + name(e) + (pseudo ?? ''));
    else {
      const own = getComputedStyle(e).backgroundColor, ground = clear(own) ? groundOf(e) : own;
      if (ground === hl ? cs.color !== ht : e.closest('[aria-disabled="true"], :disabled') ? cs.color !== gt : !onCanvas.has(cs.color)) {
        bad.push('a mark drawn by a gradient isn\'t in its ground\'s pair: ' + name(e) + (pseudo ?? '') + ', ' + cs.color + ' on ' + ground);
      }
    }
  }
  // A switch's knob and a box's tick are drawn by a ::after.
  for (const e of q('.switch:enabled, .box:checked:enabled')) {
    count('knobs');
    const c = getComputedStyle(e, '::after').backgroundColor, on = e.checked;
    if (c !== (on ? ht : getComputedStyle(e).borderTopColor)) bad.push('the knob or tick of ' + name(e) + ' is ' + c);
  }
  // What matched in Search is told by its colour, which the theme takes:
  // it is underlined (its words are held to their pair below).
  for (const e of q('.search-hit')) {
    count('search marks');
    if (!getComputedStyle(e).textDecorationLine.includes('underline')) bad.push('what matched isn\'t underlined: ' + name(e));
  }
  for (const e of q(` + "`" + `TRACKS` + "`" + `)) {
    count('tracks');
    const cs = getComputedStyle(e);
    if (!edged(cs) && !outlined(cs)) bad.push('a track has no edge: ' + name(e));
  }
  for (const e of q(` + "`" + `PICTURES` + "`" + `)) {
    count('pictures');
    const cs = getComputedStyle(e);
    if (!outlined(cs) && !edged(cs)) bad.push('a picture has no edge: ' + name(e));
  }
  // Every word is in its ground's pair: HighlightText on Highlight, and on
  // anything else what the theme writes there. Words the theme forces have a
  // Canvas backplate, so HighlightText needs forced-color-adjust: none.
  const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  for (let n = walker.nextNode(); n; n = walker.nextNode()) {
    const e = n.parentElement;
    if (!n.textContent.trim() || !e.closest('.gallery-sample, .gallery-free') || e.getClientRects().length === 0) continue;
    if (getComputedStyle(e).visibility !== 'visible') continue;
    count('words');
    // Forced words sit on a backplate of Canvas, whatever is under them.
    const cs = getComputedStyle(e), own = cs.backgroundColor;
    const ground = cs.forcedColorAdjust !== 'none' ? cv : clear(own) ? groundOf(e) : own, c = cs.color;
    if (ground !== hl && e.closest('[aria-disabled="true"], :disabled') && c !== gt) bad.push('disabled words not GrayText: "' + n.textContent.trim().slice(0, 24) + '" in ' + name(e) + ', ' + c);
    else if (ground === hl ? c !== ht : !onCanvas.has(c)) bad.push('words not in their ground\'s pair: "' + n.textContent.trim().slice(0, 24) + '" in ' + name(e) + ', ' + c + ' on ' + ground);
  }
  // The scrim goes: the gallery shows no modal dialog, so one is opened.
  const stage = document.createElement('dialog');
  stage.className = 'stage';
  document.body.append(stage);
  stage.showModal();
  count('scrim');
  const scrim = getComputedStyle(stage, '::backdrop').backgroundColor;
  if (!clear(scrim)) bad.push('the scrim stays: ' + scrim);
  stage.close();
  stage.remove();
  return JSON.stringify({ bad: [...new Set(bad)], seen, cv });
})()`

// TestContrastThemes runs the checks in the emulation's light palette and
// its dark one: the system's colour scheme picks which, as Windows has
// light contrast themes and dark ones whatever the app's own colours.
func TestContrastThemes(t *testing.T) {
	srv := httptest.NewServer(http.FileServerFS(Static()))
	defer srv.Close()
	p := openBrowser(t)
	p.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1840, "height": 1200, "deviceScaleFactor": 1, "mobile": false})
	js := strings.NewReplacer("CONTROLS", oneLine(contrastControls), "CHOSEN", oneLine(contrastChosen),
		"MARKS", oneLine(contrastMarks), "TRACKS", oneLine(contrastTracks), "PICTURES", oneLine(contrastPictures)).Replace(contrastJS)
	for _, scheme := range []string{"light", "dark"} {
		media := func(forced string) {
			p.call("Emulation.setEmulatedMedia", map[string]any{"features": []map[string]string{
				{"name": "prefers-color-scheme", "value": scheme}, {"name": "forced-colors", "value": forced}}})
		}
		media("none")
		p.navigate(srv.URL + "/gallery.html")
		p.waitFor(`document.body.dataset.ready === 'true' && document.fonts.status === 'loaded'`)
		// The lists draw their rows a frame after they are in the page.
		p.waitFor(`document.querySelectorAll('.gallery-panel .vlist-slot').length > 0`)
		// A key first, so focus from the script shows as focus from the keys does.
		p.press("Tab")
		// The page asks for the forcing halfway through, after its unforced look.
		p.eval(`window.__force = () => { window.__forceAsked = true; return new Promise((go) => { window.__forcedNow = go; }); }, true`, new(bool))
		p.eval(`window.__run = `+js+`, true`, new(bool))
		p.waitFor(`window.__forceAsked === true`)
		media("active")
		p.eval(`window.__forcedNow(), true`, new(bool))
		var raw string
		p.eval(`window.__run`, &raw)
		var res struct {
			Bad  []string       `json:"bad"`
			Seen map[string]int `json:"seen"`
		}
		if err := json.Unmarshal([]byte(raw), &res); err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"focus without forcing", "focus", "controls", "raised", "chosen", "marks", "tracks", "pictures", "scrim", "words", "knobs", "filled marks", "gradient marks", "search marks"} {
			if res.Seen[k] == 0 {
				t.Errorf("%s: the gallery has nothing for %q to look at", scheme, k)
			}
		}
		for _, b := range res.Bad {
			t.Errorf("%s: %s", scheme, b)
		}
		t.Logf("%s: looked at %v", scheme, res.Seen)
	}
	noConsoleErrors(t, p)
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// No ring is a box-shadow (docs/frontend.md, "CSS"): a rule for focus or a
// drop target that sets one would vanish in a contrast theme.
func TestRingsAreOutlines(t *testing.T) {
	rule := regexp.MustCompile(`(?s)([^{}]+)\{([^{}]*)\}`)
	ring := regexp.MustCompile(`:focus|is-drop`)
	walkUI(t, func(name, body string) {
		if !strings.HasSuffix(name, ".css") {
			return
		}
		for _, m := range rule.FindAllStringSubmatch(cssComment.ReplaceAllString(body, ""), -1) {
			if ring.MatchString(m[1]) && strings.Contains(m[2], "box-shadow") && !strings.Contains(m[2], "box-shadow: none") {
				t.Errorf("%s: %s draws a ring with box-shadow; use outline", name, strings.TrimSpace(m[1]))
			}
		}
	})
}
