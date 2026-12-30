// Pill tabs (docs/design.md, "The frame", Pill tabs): a tab list, one Tab
// stop, the chosen tab's; the arrows, Home and End move and choose. Each tab
// has its words and a count after them; the chosen one is kept in view when
// more than fit scroll sideways. A side with tabs out of view fades, and a
// pill after the row says how many are out of view ("3 more") and lists
// them in a menu. Toggle chips (Display options) are pills pressed on or
// off.

import { h, setText } from '../core/dom.js';
import { icon } from './icons.js';
import { openMenu } from './menu.js';
import { createGlide } from './motion.js';

// SLACK is how far, in px, a tab may pass the row's edge and still count as
// in view: its ring's half pixel, and rounding.
const SLACK = 1;

// outOfView is which of tabs, each {left, right}, pass the box's left or
// right edge, by their place.
export function outOfView(tabs, box) {
  const out = [];
  tabs.forEach((t, i) => {
    if (t.left < box.left - SLACK || t.right > box.right + SLACK) out.push(i);
  });
  return out;
}

// pillTabs({label, tabs: [{id, label, count, icon}], chosen, onchange})
// answers {el, list, chosen, update(tabs, chosen)}: el holds the tab list
// (list) and the pill that lists the tabs out of view. A count of null shows
// none; an icon (the add box's tabs) sits before the words.
export function pillTabs({ label, tabs, chosen, onchange = () => {} }) {
  const row = h('div', { class: 'pill-tabs', role: 'tablist', 'aria-label': label });
  const more = h('button', { type: 'button', class: 'pill-more', 'aria-haspopup': 'menu', 'aria-expanded': 'false', hidden: true },
    h('span', { class: 'pill-label' }), icon('chevronDown'));
  const el = h('div', { class: 'pill-tabs-wrap' }, row, more);
  const glide = createGlide(row, '[aria-selected="true"]');
  let current = chosen;
  let list = [];
  const byId = new Map(); // id → its tab, kept while it stays, so focus stays on it

  const make = (t) => h('button', { type: 'button', class: 'pill-tab', role: 'tab', 'data-id': t.id },
    t.icon ? icon(t.icon, 14) : null, h('span', { class: 'pill-label' }), h('span', { class: 'pill-count' }));

  function update(next, nextChosen = current) {
    const had = row.contains(document.activeElement);
    list = next;
    current = list.some((t) => t.id === nextChosen) ? nextChosen : list[0]?.id;
    const keep = new Set(list.map((t) => t.id));
    for (const [id, b] of byId) if (!keep.has(id)) {
      b.remove();
      byId.delete(id);
    }
    list.forEach((t, i) => {
      let b = byId.get(t.id);
      if (!b) byId.set(t.id, (b = make(t)));
      setText(b.querySelector('.pill-label'), t.label);
      const count = b.querySelector('.pill-count');
      count.hidden = t.count === null || t.count === undefined;
      setText(count, count.hidden ? '' : t.count);
      const on = t.id === current;
      b.setAttribute('aria-selected', String(on));
      b.tabIndex = on ? 0 : -1;
      if (row.children[i] !== b) row.insertBefore(b, row.children[i] ?? null);
    });
    byId.get(current)?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    // The row is one Tab stop, the chosen tab's: a tab chosen from outside
    // (history back, the address) takes focus the row held.
    if (had && document.activeElement !== byId.get(current)) byId.get(current)?.focus({ preventScroll: true });
    measure();
    glide();
  }

  // hidden is the tabs out of view, each its element; measure fades the
  // sides that have them and says how many on the pill after the row.
  let hidden = [];
  function measure() {
    const r = row.getBoundingClientRect();
    if (!r.width) return; // not laid out: put away, or not in the page yet
    const pad = parseFloat(getComputedStyle(row).paddingLeft) || 0;
    const kids = [...row.querySelectorAll('.pill-tab')];
    hidden = outOfView(kids.map((b) => b.getBoundingClientRect()), { left: r.left + pad, right: r.right - pad }).map((i) => kids[i]);
    row.classList.toggle('is-cut-start', row.scrollLeft > SLACK);
    row.classList.toggle('is-cut-end', row.scrollLeft + row.clientWidth < row.scrollWidth - SLACK);
    // Hidden with focus, it hands it to the tab chosen: focus never falls
    // to the page.
    const had = more === document.activeElement;
    more.hidden = hidden.length === 0;
    if (had && more.hidden) (row.querySelector('[aria-selected="true"]') ?? row.firstElementChild)?.focus();
    setText(more.querySelector('.pill-label'), `${hidden.length} more`);
    more.setAttribute('aria-label', `${hidden.length} more ${hidden.length === 1 ? 'tab' : 'tabs'}`);
  }
  let asked = false;
  const soon = () => {
    if (asked) return;
    asked = true;
    requestAnimationFrame(() => {
      asked = false;
      measure();
    });
  };
  row.addEventListener('scroll', soon, { passive: true });
  new ResizeObserver(soon).observe(row);

  more.addEventListener('click', () => {
    if (!hidden.length) return;
    more.setAttribute('aria-expanded', 'true');
    const items = hidden.map((b) => {
      const t = list.find((x) => String(x.id) === b.dataset.id);
      return { label: t.label, end: t.count === null || t.count === undefined ? '' : String(t.count), checked: t.id === current, run: () => choose(b) };
    });
    openMenu([items], { anchor: more, list: true, label: `More ${label.toLowerCase()}`, current: Math.max(0, items.findIndex((x) => x.checked)),
      onClose: () => more.setAttribute('aria-expanded', 'false') });
  });

  const choose = (b) => {
    if (!b) return;
    b.focus();
    if (b.dataset.id === String(current)) return;
    const t = list.find((x) => String(x.id) === b.dataset.id);
    update(list, t.id);
    onchange(t.id);
  };
  row.addEventListener('click', (ev) => choose(ev.target.closest('.pill-tab')));
  row.addEventListener('keydown', (ev) => {
    // Alt with an arrow is Back and Forward, the browser's and Windows'.
    if (ev.altKey || ev.ctrlKey || ev.metaKey) return;
    const tabs = [...row.querySelectorAll('.pill-tab')];
    const i = tabs.indexOf(document.activeElement);
    const n = tabs.length;
    const to = { ArrowRight: i + 1, ArrowLeft: i - 1, Home: 0, End: n - 1 }[ev.key];
    if (to === undefined || i < 0) return;
    ev.preventDefault();
    choose(tabs[(to + n) % n]);
  });
  update(tabs, chosen);
  return {
    el,
    list: row,
    get chosen() {
      return current;
    },
    update,
  };
}

// toggleChip(label, {on, onchange}): a 24 pill pressed on or off.
export function toggleChip(label, { on = false, onchange = () => {} } = {}) {
  const el = h('button', { type: 'button', class: 'chip', 'aria-pressed': String(on) }, label);
  el.addEventListener('click', () => {
    const next = el.getAttribute('aria-pressed') !== 'true';
    el.setAttribute('aria-pressed', String(next));
    onchange(next);
  });
  return el;
}
