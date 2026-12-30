// The Log (docs/design.md, "Downloads", Log; the Log board): the app's log
// as the page keeps it (app.log, core/log.js), newest at the top, in mono
// on 26 rows, in columns: the time, the site, a dot for a problem, the name
// it is about (no column while no line shown has one), what happened and
// its attributes. A click or Enter opens a line, whole and wrapped, and
// another folds it; its words stay selectable.
// Everything or Problems only; Copy puts the lines shown on the clipboard
// and Show the log file shows it in File Explorer. Read once, then heard;
// the top stays at the top while it is there, and a reader scrolled down
// keeps the lines they read.

import { h } from '../../core/dom.js';
import { perFrame } from '../../core/schedule.js';
import { panelParts } from '../../frame/panel.js';
import { button, setSwapped, swapButton } from '../../ui/button.js';
import { noneLine } from '../../ui/empty.js';
import { createListFocus } from '../../ui/listfocus.js';
import { pillTabs } from '../../ui/pilltabs.js';
import { facts } from '../../ui/rows.js';
import { createList } from '../../ui/vlist.js';
import { logBar, logLine } from './words.js';

// logText is the lines shown as text, as Copy puts them on the clipboard:
// the same columns, two spaces apart.
export const logText = (lines) => lines.map((l) => [l.time, l.host, l.problem ? '!' : ' ', l.text].join('  ')).join('\n');

// NAME_END is how much of a name the Log keeps whole at its end when it
// cuts it in the middle: a file's extension and a word.
const NAME_END = 16;

let only = 'everything'; // the tab chosen, kept while the page is open

export function logView(app, panel) {
  const tabs = pillTabs({ label: 'The log', tabs: [], chosen: only, onchange: (id) => {
    only = id;
    render();
  } });
  // Copy says Copied for a moment, in one cell with its words, so it keeps
  // its size as it does.
  const copy = swapButton(['Copy', 'Copied'], { icons: ['copy', 'check'], kind: 'pill', onclick: () => copyLines() });
  const reveal = button('Show the log file', { icon: 'folder', onclick: () => app.api.send('POST', '/api/app/reveal', { folder: 'logs' }).catch((err) => app.problem(`The log file couldn’t be shown. ${err.message}`)) });
  const parts = panelParts({ crumbs: [{ label: 'Log', icon: 'file' }], tabs: tabs.el, tools: [copy, reveal] }, app.go);
  const scroller = h('div', { class: 'log-list scrolls', role: 'list', 'aria-label': 'The log' });
  const nothing = h('div', { class: 'download-nothing', hidden: true });
  parts.list.append(scroller, nothing);
  panel.replaceChildren(...parts.parts);

  let lines = []; // shown, newest first
  const made = new Map(); // seq → its line's words, made once
  // The lines opened, by seq, and each one's height as drawn. An opened
  // line wraps where only the browser knows, so it is the one row the list
  // is told the height of by measuring it, as it is drawn and as the list
  // narrows or widens. Only a line in the page is measured: one whose row
  // the list dropped is kept aside, still observed, and reads 0, which
  // would move every row under it; it keeps the height it had, and is
  // measured again when it is drawn again.
  const opened = new Set();
  const heights = new Map();
  const seqOf = new WeakMap(); // a line's element → the seq it shows
  const sized = new ResizeObserver((entries) => {
    let moved = false;
    for (const en of entries) {
      const seq = seqOf.get(en.target);
      if (!opened.has(seq)) continue;
      if (!en.target.isConnected) {
        sized.unobserve(en.target);
        continue;
      }
      const px = en.borderBoxSize?.[0]?.blockSize ?? en.target.offsetHeight;
      if (!px) continue;
      if (heights.get(seq) !== px) {
        heights.set(seq, px);
        moved = true;
      }
    }
    if (moved) list.redraw();
  });
  // shape marks a line's element opened or not, and measures it while it is.
  const shape = (el, l) => {
    const open = opened.has(l.seq);
    el.className = ['log-line', l.problem && 'is-problem', open && 'is-open'].filter(Boolean).join(' ');
    seqOf.set(el, l.seq);
    sized.unobserve(el);
    if (open) sized.observe(el);
  };
  const list = createList(scroller, {
    height: '--log-row-h',
    rowsBefore: 4, // the list's padding above its first line
    extra: (l) => (opened.has(l?.seq) ? (heights.get(l.seq) ?? list.rowH) - list.rowH : 0),
    draw: (el, l) => {
      shape(el, l);
      el.setAttribute('role', 'listitem');
      const cs = [...l.name];
      const at = Math.max(0, cs.length - NAME_END);
      el.replaceChildren(
        h('span', { class: 'log-time' }, l.time),
        h('span', { class: 'log-host' }, l.host),
        h('span', { class: 'log-dot', 'aria-hidden': 'true' }),
        h('span', { class: 'log-name selectable' },
          h('span', { class: 'log-name-start' }, cs.slice(0, at).join('')), h('span', { class: 'log-name-end' }, cs.slice(at).join(''))),
        h('span', { class: 'log-text selectable' },
          l.problem ? h('span', { class: 'visually-hidden' }, 'Problem: ') : null,
          h('span', { class: 'log-message' }, l.message),
          l.attrs.length ? facts(l.attrs) : null));
    },
    placed: (el, i) => focus.placed(el, i),
  });
  const focus = createListFocus(list, scroller, { count: () => lines.length, name: (i) => lines[i]?.name ?? '', open: (i, ev) => toggle(i, ev) });

  // toggle opens a line, or folds it. A click that ends a selection, or the
  // second of a double click that picks a word, is the reader's: the line
  // stays as it is.
  function toggle(i, ev) {
    if (ev?.type === 'click' && (ev.detail > 1 || !document.getSelection()?.isCollapsed)) return;
    const l = lines[i];
    if (!l) return;
    if (opened.has(l.seq)) {
      opened.delete(l.seq);
      heights.delete(l.seq);
    } else opened.add(l.seq);
    const el = list.el(i);
    if (el) shape(el, l);
    list.redraw();
  }

  const draw = () => {
    const all = app.log.lines();
    const words = [];
    for (let i = all.length - 1; i >= 0; i--) {
      const e = all[i];
      let l = made.get(e.seq);
      if (!l) made.set(e.seq, (l = logLine(e)));
      words.push(l);
    }
    if (made.size > all.length + 200) {
      const keep = new Set(all.map((e) => e.seq));
      for (const seq of made.keys()) {
        if (keep.has(seq)) continue;
        made.delete(seq);
        opened.delete(seq);
        heights.delete(seq);
      }
    }
    const problems = words.filter((l) => l.problem);
    tabs.update([{ id: 'everything', label: 'Everything' }, { id: 'problems', label: 'Problems only', count: problems.length || null }], only);
    const next = only === 'problems' ? problems : words;
    // Lines that came above the ones read keep a reader scrolled down
    // where they were.
    const added = lines.length && next.length > lines.length ? next.indexOf(lines[0]) : 0;
    if (added > 0 && scroller.scrollTop > 0) scroller.scrollTop += added * list.rowH;
    const at = lines[focus.at]?.seq;
    lines = next;
    // The name's column goes while no line shown has a name: the app's own
    // lines then start what happened where the site ends.
    scroller.classList.toggle('is-nameless', !lines.some((l) => l.name));
    parts.setWords(logBar(all));
    nothing.hidden = lines.length > 0;
    scroller.hidden = !lines.length;
    if (!lines.length) {
      nothing.replaceChildren(noneLine(!app.log.wasRead() ? 'Reading the log…' : only === 'problems' ? 'No problems logged' : 'Nothing logged yet'));
    }
    setDisabledAll(!lines.length);
    list.set(lines);
    const i = lines.findIndex((l) => l.seq === at);
    focus.set(i >= 0 ? i : 0);
    // The first lines read take focus that fell to the page meanwhile.
    if (lines.length && document.activeElement === document.body) focus.focus({ scroll: false });
  };
  const render = perFrame(draw);

  const setDisabledAll = (none) => {
    copy.hidden = none;
  };

  async function copyLines() {
    try {
      await navigator.clipboard.writeText(logText(lines));
      // A small thing gets no message: the button answers.
      setSwapped(copy, true);
      setTimeout(() => setSwapped(copy, false), 2000);
    } catch {
      app.problem('The lines couldn’t be put on the clipboard.');
    }
  }

  const off = app.log.subscribe(render);
  if (!app.log.wasRead()) app.log.read().then(render);
  draw();

  return {
    update() {},
    unmount() {
      off();
      sized.disconnect();
      focus.destroy();
      list.destroy();
    },
    home: () => {
      if (lines.length) {
        focus.focus({ scroll: false });
        return list.el(focus.at);
      }
      // Before the log is read, focus waits for its lines.
      return app.log.wasRead() ? tabs.el.querySelector('[tabindex="0"]') : null;
    },
  };
}
