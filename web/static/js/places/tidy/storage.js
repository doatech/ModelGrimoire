// Storage (docs/design.md, "Tidy up", Storage; spec § 7): where the
// library's bytes are, summed by the database (GET /api/tend/space/where).
// Over the tabs, a summary for each drive the library is on: the library's
// bytes there, over a bar of them, the drive's other files and what is free
// (GET /api/space). The tabs: By kind, By base model, By folder, Largest files. A tab's rows,
// each its name, how many, a bar of its share, the share and its size, Enter
// or a click showing them in the Library, the shares said in a sentence for a
// screen reader; Largest files the largest, each opening its model.

import { h } from '../../core/dom.js';
import { bytes, count, counted } from '../../core/format.js';
import { route } from '../../frame/routes.js';
import { kindIcon } from '../../ui/icons.js';
import { createListFocus } from '../../ui/listfocus.js';
import { drawHead, facts } from '../../ui/rows.js';
import { createSummary } from '../../ui/summary.js';
import { createList } from '../../ui/vlist.js';
import { tipCutNames } from './rows.js';
import { driveFacts, driveSentence, placeFact, placeWords, share, storageShares, usedWords } from './words.js';

export const STORAGE_TABS = [
  { id: '', label: 'By kind' },
  { id: 'base', label: 'By base model' },
  { id: 'folder', label: 'By folder' },
  { id: 'largest', label: 'Largest files' },
];

// storageParts are the rows a tab shows, largest first, each {key, label,
// count, size, route}: kinds named by the layout, bases ("No base model"
// for none), folders by where they are, the rest of the folders together.
export function storageParts(where, tab, { kindLabel = (k) => k, roots = [] } = {}) {
  if (!where) return [];
  const bySize = (a, b) => b.size - a.size;
  switch (tab) {
    case 'base':
      return where.bases.map((b) => ({ key: b.base, label: b.base || 'No base model', count: b.count, size: b.size, route: null })).sort(bySize);
    case 'folder': {
      const out = where.folders.map((f) => ({ key: `${f.folder.root}/${f.folder.path}`, label: placeWords(f.folder, f.place, roots), count: f.count, size: f.size,
        route: route('library', { item: 'folder', root: f.folder.root, path: f.folder.path }) })).sort(bySize);
      if (where.rest?.count) out.push({ key: 'rest', label: 'The other folders', count: where.rest.count, size: where.rest.size, route: null });
      return out;
    }
    case 'largest':
      return [];
  }
  return where.kinds.map((k) => ({ key: k.kind, label: kindLabel(k.kind, true), count: k.count, size: k.size, route: route('library', { item: 'kind', tab: k.kind }) })).sort(bySize);
}

// drivesOf are the drives the library is on, in the library folders'
// order, each {key, name, library, other, free, total}: the bytes of the
// library's folders there (where.roots), the drive's other files, and what
// is free (space: GET /api/space's items). Folders on one drive letter are
// one drive; a folder with no letter known is a drive of its own, named as
// the sidebar's foot names it. A drive that can't be read isn't one.
export function drivesOf(space = [], roots = [], where = null) {
  const held = new Map((where?.roots ?? []).map((r) => [r.root, r.size]));
  const drives = new Map();
  for (const s of space) {
    if (s.free === null || s.free === undefined || !s.total) continue;
    const key = s.drive || `root:${s.root}`;
    const d = drives.get(key) ?? { key, name: s.drive || roots.find((r) => r.id === s.root)?.label || 'Drive', library: 0, free: s.free, total: s.total };
    d.library += held.get(s.root) ?? 0;
    drives.set(key, d);
  }
  // What the drive holds that isn't free and isn't the library's.
  return [...drives.values()].map((d) => ({ ...d, other: Math.max(0, d.total - d.free - d.library) }));
}

// storageWords is the bar's line: how many models. Their bytes, and what
// is free, are each drive's summary's.
export const storageWords = (where) => (where ? counted(where.total.count, 'model') : '');

// largeName is a large file's name in its row: its model's title, else its
// file's name without the extension.
const largeName = (m) => (m ? m.title || m.name.replace(/\.[^.]+$/, '') : '');

// createStorage({go, pics}) answers {el, drives (the summary), draw(where, tab, ctx), home(),
// place(), setPlace(place), destroy()}. The rows are the one list, focus and row style: one Tab stop,
// the arrows inside; Enter or a click opens a kind, a folder or a model.
export function createStorage({ go, pics }) {
  // The shares in a sentence, for a screen reader: the rows' meters show
  // them.
  const shares = h('p', { id: 'tidy-storage-shares', hidden: true });
  const drives = h('div', { class: 'tidy-drives' });
  const scroller = h('div', { class: 'tidy-storage-rows scrolls', role: 'grid', 'aria-label': 'Storage', 'aria-describedby': shares.id });
  const el = h('div', { class: 'tidy-storage' }, shares, scroller);

  // A drive: the library's bytes on it, what its bar holds as facts, each after its key,
  // then the bar, its parts in that order; said in a sentence for a screen
  // reader. A part that holds nothing draws nothing.
  function drawDrives(list) {
    const key = JSON.stringify(list);
    if (drives.dataset.key === key) return;
    drives.dataset.key = key;
    drives.hidden = !list.length;
    drives.replaceChildren(...list.map((d) => {
      const parts = [['library', d.library], ['other', d.other], ['free', d.free]];
      const bar = h('span', { class: 'tidy-drive-bar' }, ...parts.filter(([, n]) => n > 0).map(([part, n]) => {
        const piece = h('span', { class: ['tidy-drive-part', `is-${part}`] });
        piece.style.flexGrow = String(n / d.total);
        return piece;
      }));
      const s = createSummary({ bar, facts: driveFacts(d).map((words, i) => h('span', { class: 'row-fact' },
        h('span', { class: ['tidy-drive-key', `is-${parts[i][0]}`] }), h('span', { class: 'row-fact-words' }, words))) });
      s.set({ figure: bytes(d.library), words: `of models on ${d.name}` });
      s.el.setAttribute('role', 'img');
      s.el.setAttribute('aria-label', driveSentence(d));
      return s.el;
    }));
  }

  let rows = []; // {head: {title, count}} or {part, total} or {large, ctx}

  // A part's bar is of its share, the largest part's filling the column,
  // so the bars use the room and tell the parts apart; one that holds
  // anything shows.
  function drawPart(el, { part: p, total, most }) {
    const pct = share(p.size, total);
    const meter = h('span', { class: 'tidy-share-meter' }, h('span', { class: 'tidy-share-fill' }));
    meter.firstChild.style.transform = `scaleX(${p.size > 0 && most > 0 ? Math.max(0.01, p.size / most) : 0})`;
    el.className = 'row tidy-part';
    el.replaceChildren(
      h('span', { class: 'tidy-part-name', 'data-tip': p.label }, p.label),
      h('span', { class: 'tidy-part-count' }, counted(p.count, 'model')),
      meter,
      h('span', { class: 'tidy-part-pct' }, `${pct}%`),
      h('span', { class: 'tidy-part-size' }, bytes(p.size)),
    );
  }

  function drawLarge(el, { large: m, ctx }) {
    const src = pics.url(m);
    const named = largeName(m);
    el.className = 'row tidy-large';
    el.replaceChildren(
      h('span', { class: 'picture', 'aria-hidden': 'true' }, src ? h('img', { src, alt: '', decoding: 'async', draggable: 'false' }) : kindIcon(m.kind, 14)),
      h('span', { class: 'row-name', 'data-tip': named }, named),
      // Kind, then where, always, so the column means one thing; then how
      // much it is used, where it is.
      h('span', { class: 'row-line' }, facts([ctx.kindLabel(m.kind), placeFact(m.folder, m.place, ctx.roots), usedWords(m.used)])),
      h('span', { class: 'tidy-part-size' }, bytes(m.size)));
  }

  // A group head takes --group-h, its 36 with 1 clear over and under it, as the
  // Library's does.
  const headH = () => parseFloat(getComputedStyle(scroller).getPropertyValue('--group-h')) || 38;
  const list = createList(scroller, {
    height: '--row-h',
    extra: (it) => (it?.head ? headH() - list.rowH : 0),
    make: () => h('div', { role: 'row' }),
    state: (i, it) => (it.head ? { head: it.head } : it.part ? { part: it.part, total: it.total, most: it.most } : { m: it.large.id, pic: pics.url(it.large), size: it.large.size }),
    draw: (el, it, i) => {
      el.setAttribute('aria-rowindex', String(i + 1));
      if (it.head) {
        drawHead(el, it.head);
        return el.removeAttribute('tabindex');
      }
      if (it.part) drawPart(el, it);
      else drawLarge(el, it);
    },
    placed: (el, i) => focus.placed(el, i),
  });
  const routeOf = (it) => (it?.part ? it.part.route : it?.large ? route('model', { id: it.large.id, tab: 'overview' }) : null);
  tipCutNames(scroller);
  const focus = createListFocus(list, scroller, {
    count: () => rows.length,
    isHead: (i) => Boolean(rows[i]?.head),
    name: (i) => rows[i]?.part?.label ?? largeName(rows[i]?.large),
    open: (i) => {
      const r = routeOf(rows[i]);
      if (r) go(r);
    },
  });

  let shownTab = null;
  // ctx: {kindLabel, roots, space}: space is GET /api/space's items.
  function draw(where, tab, ctx) {
    drawDrives(drivesOf(ctx.space, ctx.roots, where));
    const parts = storageParts(where, tab, ctx);
    const total = where?.total.size ?? 0;
    const most = Math.max(0, ...parts.map((p) => p.size));
    shares.textContent = tab === 'largest' ? '' : storageShares(parts.map((p) => ({ label: p.label, size: p.size })), total);
    const title = { '': 'Kinds', base: 'Base models', folder: 'Folders' }[tab];
    const next = [];
    // The largest files only on their own tab: one pill away from the
    // others, never repeated under them.
    if (tab !== 'largest') {
      next.push({ head: { title, count: count(parts.length) } });
      next.push(...parts.map((p) => ({ part: p, total, most })));
    } else {
      const large = where?.largest ?? [];
      if (large.length) {
        next.push({ head: { title: 'Largest files', count: `${count(large.length)} of ${count(where.total.count)}` } });
        next.push(...large.map((m) => ({ large: m, ctx })));
      }
    }
    rows = next;
    list.set(rows);
    // Another tab's rows start at their top; the same tab's keep their place.
    if (tab !== shownTab) {
      shownTab = tab;
      scroller.scrollTop = 0;
      focus.set(0);
    } else focus.set(Math.max(focus.at, 0));
  }

  return {
    el,
    drives,
    draw,
    // home is the rows' one stop, or null while there are none.
    home: () => (rows.some((r) => !r.head) ? { focus: () => focus.focus({ scroll: false }) } : null),
    // place is where the rows are scrolled to and the focused row;
    // setPlace puts them back there.
    place: () => ({ top: scroller.scrollTop, at: focus.at }),
    setPlace({ top, at }) {
      scroller.scrollTop = top;
      focus.set(at);
    },
    destroy() {
      list.destroy();
      focus.destroy();
    },
  };
}
