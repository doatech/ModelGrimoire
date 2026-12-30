// The panel's parts (docs/design.md, "The frame"): the 48 bar with where
// you are as a breadcrumb, the view's own buttons and what it shows in a few
// words; the view's summary where it has one; the row of pill tabs with the view's controls at its right; then
// the list, and the right pane beside it where a view has one. Every place
// draws its panel from these, so each looks and moves the same.

import { h, setText } from '../core/dom.js';
import { icon, kindIcon } from '../ui/icons.js';
import { setFacts } from '../ui/rows.js';
import { stateShape } from '../ui/states.js';
import { format } from './routes.js';

// crumbs: [{label, route, icon, kind, state}]: the place's (a link back) and
// the view's name, the last one current. The first one's icon leads (a
// kind's shape for a kind; a state's shape, quiet, where the sidebar's item
// is that state, as Tidy up's Missing files is).
function breadcrumb(crumbs, go) {
  const nav = h('nav', { class: 'crumbs', 'aria-label': 'Where you are' });
  crumbs.forEach((c, i) => {
    const last = i === crumbs.length - 1;
    if (i === 0 && (c.icon || c.kind || c.state)) nav.append(h('span', { class: 'crumbs-icon' }, c.state ? stateShape(c.state) : c.kind ? kindIcon(c.kind, 16) : icon(c.icon)));
    if (i > 0) nav.append(h('span', { class: 'crumbs-chevron', 'aria-hidden': 'true' }, icon('chevronRight')));
    if (last) nav.append(h('h1', { class: 'crumbs-here' }, c.label));
    else {
      const href = c.route ? format(c.route) : '';
      nav.append(h('a', { class: 'crumbs-link', href, onclick: (ev) => {
        ev.preventDefault();
        if (c.route) go(c.route);
      } }, c.label));
    }
  });
  return nav;
}

// barWords puts the bar's words in el: one fact, or several (["55 models",
// "6.28 MB"]) drawn as a row's facts are, 12 apart with no dot between them.
function barWords(el, words) {
  const parts = (Array.isArray(words) ? words : [words]).filter(Boolean);
  if (parts.length > 1 || typeof parts[0] === 'object') setFacts(el, parts);
  else {
    if (el._facts !== undefined) {
      delete el._facts;
      el.replaceChildren();
    }
    setText(el, parts[0] ?? '');
  }
}

// panelParts({crumbs, buttons, words, switches, summary, tabs, tools, pane}) makes the
// panel's parts; go is the app's. It answers {parts, bar, tabRow, tools, main,
// list, setWords, showTabs}: parts go into the panel in order, and the view
// fills list. words are a string or a list of facts (ui/rows.js facts()).
export function panelParts({ crumbs, buttons = [], words = '', switches = [], summary = null, tabs = null, tools = [], pane = null }, go) {
  const wordsEl = h('span', { class: 'panel-bar-words' });
  barWords(wordsEl, words);
  const bar = h('div', { class: 'panel-bar' }, breadcrumb(crumbs, go), ...buttons, wordsEl, ...switches);
  const toolsEl = h('div', { class: 'panel-tools' }, ...tools);
  const tabRow = tabs || tools.length ? h('div', { class: 'panel-tabs' }, tabs, toolsEl) : null;
  const list = h('div', { class: 'panel-list' });
  const main = h('div', { class: 'panel-main' }, list, pane);
  // showTabs(shown) shows the tabs or not. A tab row with no tabs draws no
  // band: its tools go to the bar, before what it says, and back to the row
  // with the tabs. Focus on a tool that moves stays on it.
  const showTabs = (shown) => {
    if (!tabRow) return;
    if (tabs) tabs.hidden = !shown;
    tabRow.hidden = !shown;
    if (toolsEl.parentElement === (shown ? tabRow : bar)) return;
    const had = toolsEl.contains(document.activeElement) ? document.activeElement : null;
    if (shown) tabRow.append(toolsEl);
    else bar.insertBefore(toolsEl, wordsEl);
    had?.focus({ preventScroll: true });
  };
  return { parts: [bar, summary, tabRow, main].filter(Boolean), bar, tabRow, tools: toolsEl, main, list, setWords: (t) => barWords(wordsEl, t), showTabs };
}
