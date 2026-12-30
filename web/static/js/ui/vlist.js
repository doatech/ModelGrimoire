// The one virtual list (docs/frontend.md, "Rendering"): every long list.
// The body is a spacer as tall as all rows; only the rows in view, up to 8
// more on each side within 80 elements, and the focused row are in the page,
// each in a slot of its own placed with translateY. Where each row sits is
// known without measuring: a row's height is a token read once, and a row
// of another height says by how much (extra: a group head is 8 less). A row is drawn again only when its item is a new
// object or a state it shows changed.
//
// The slot, not the row, carries the place (#305): an element whose style no
// other has is styled from nothing, and so is everything in it when it sets
// what they inherit (a row's colour, a log line's font). A row placed by its
// own transform cost 0.3 ms of style as it came into view, 12 ms a frame at
// a screen a frame; in a bare slot it is styled as its neighbours were.

import { h } from '../core/dom.js';
import { brighten, deal } from './motion.js';

export const MAX_ROWS = 80;
const AROUND = 8;
const DEALING = 400; // ms from the first rows in which those that come are moved too

// createList(scroller, opts) draws rows into scroller, which scrolls.
//   height: the token of a row's height ('--row-h')
//   extra(item, i): px more or less than that for a row of another height
//     (a group head)
//   draw(el, item, i, state): fill a row's element; item is undefined while
//     the row isn't read; state is what state(i, item) answers, compared by
//     its JSON
//   make(): a new row's element
//   placed(el, i): hears every row in the page after each drawing (the
//     list's focus sets its one Tab stop)
//   need(first, last): the rows shown, for a server list to read
//   pieces(el): what of a row is dealt as the list is first shown: a line's
//     tiles. Without it the rows only brighten.
//   rowsBefore: px above the first row (a sticky header inside the scroller)
export function createList(scroller, { height = '--row-h', extra = null, draw, make = () => h('div'), placed = () => {}, need = () => {}, state = () => '', pieces = null, rowsBefore = 0, bodyClass = 'vlist-body' }) {
  // The row's height is read once the list is in the page, where its token
  // has a value.
  let rowH = 0;
  let fixed = 0; // a height set by the owner: a line of tiles
  const readHeight = () => {
    if (fixed) return fixed;
    if (!rowH && scroller.isConnected) rowH = parseFloat(getComputedStyle(scroller).getPropertyValue(height)) || 32;
    return rowH || 32;
  };
  const body = h('div', { class: bodyClass });
  body.style.position = 'relative';
  scroller.append(body);
  let source = { total: 0, at: () => undefined };
  let keep = -1; // the focused row, always in the page
  let tops = null; // with extra: where each row starts
  const shown = new Map(); // row → element
  const free = [];
  let asked = false;
  let dealt = 0; // when its first rows were shown; 0 before

  const top = (i) => (tops ? tops[i] : i * readHeight());
  const heightOf = (i) => (tops ? tops[i + 1] - tops[i] : readHeight());
  const total = () => source.total;

  function layout() {
    readHeight();
    if (!extra) {
      tops = null;
      body.style.height = `${total() * readHeight()}px`;
      return;
    }
    tops = new Array(total() + 1);
    tops[0] = 0;
    for (let i = 0; i < total(); i++) tops[i + 1] = tops[i] + readHeight() + (extra(source.at(i), i) || 0);
    body.style.height = `${tops[total()]}px`;
  }

  // rowAt is the row at y px into the body.
  function rowAt(y) {
    if (!tops) return Math.max(0, Math.min(total() - 1, Math.floor(y / readHeight())));
    let lo = 0;
    let hi = total() - 1;
    while (lo < hi) {
      const mid = (lo + hi + 1) >> 1;
      if (tops[mid] <= y) lo = mid;
      else hi = mid - 1;
    }
    return lo;
  }

  function render() {
    asked = false;
    const n = total();
    const want = new Set();
    let first = 0;
    let last = -1;
    if (n > 0) {
      const y = scroller.scrollTop - rowsBefore;
      first = rowAt(Math.max(0, y));
      last = rowAt(Math.max(0, y + scroller.clientHeight));
      const a = Math.max(0, first - AROUND);
      const b = Math.min(n - 1, last + AROUND, a + MAX_ROWS - 2);
      for (let i = a; i <= b; i++) want.add(i);
      if (keep >= 0 && keep < n) want.add(keep);
      need(first, last);
    }
    for (const [i, el] of shown) {
      if (!want.has(i)) {
        shown.delete(i);
        el._slot.remove();
        free.push(el);
      }
    }
    // The first rows brighten, or their pieces are dealt (motion.js), and so
    // do those that come soon after: blank ones read, the rest of a screen.
    const now = performance.now();
    const all = n > 0 && !dealt;
    if (all) dealt = now;
    const comers = [];
    for (const i of want) {
      if (i >= first && i <= last && (all || (now - dealt < DEALING && !shown.has(i)))) comers.push(i);
      let el = shown.get(i);
      if (!el) {
        el = free.pop() ?? make();
        if (!el._slot) {
          // Nothing to a screen reader: the row is still its list's.
          el._slot = h('div', { class: 'vlist-slot', role: 'presentation' }, el);
          el._slot.style.position = 'absolute';
          el._slot.style.top = '0';
          el._slot.style.left = '0';
          el._slot.style.right = '0';
        }
        el._row = -1;
        el._top = null;
        // In the page in row order, before the next later row, so Tab and a
        // screen reader go down the list; rows already there never move (a
        // moved row loses its focus).
        let next = null;
        for (const [j, other] of shown) if (j > i && (!next || j < next[0])) next = [j, other];
        shown.set(i, el);
        body.insertBefore(el._slot, next ? next[1]._slot : null);
      }
      const item = source.at(i);
      const st = JSON.stringify(state(i, item));
      if (el._row !== i || el._item !== item || el._state !== st) {
        el._row = i;
        el._item = item;
        el._state = st;
        draw(el, item, i, JSON.parse(st || '""'));
      }
      // A row above that grew (an opened download) moves the rows under it,
      // which are not drawn again.
      const y = top(i);
      if (el._top !== y) {
        el._top = y;
        el._slot.style.transform = `translateY(${y}px)`;
      }
      placed(el, i);
    }
    if (!pieces) brighten(comers.map((i) => shown.get(i)));
    else for (const i of comers) deal(pieces(shown.get(i)), { from: i - first, late: now - dealt });
  }

  const ask = () => {
    if (asked) return;
    asked = true;
    requestAnimationFrame(render);
  };
  scroller.addEventListener('scroll', ask, { passive: true });
  const ro = new ResizeObserver(ask);
  ro.observe(scroller);

  return {
    body,
    get rowH() {
      return readHeight();
    },
    // set takes the rows: an array, or {total, at(i)} for a server list.
    set(next) {
      source = Array.isArray(next) ? { total: next.length, at: (i) => next[i] } : next;
      layout();
      render();
    },
    // redraw draws again now: a state changed, or rows were read.
    redraw() {
      layout();
      render();
    },
    ask,
    keep(i) {
      keep = i;
    },
    el: (i) => shown.get(i) ?? null,
    rows: () => [...shown.keys()],
    // scrollTo brings row i into view, below the sticky header and above
    // what floats over the list's foot (its scroll-padding-bottom: the
    // Library's selection bar).
    scrollTo(i) {
      if (i < 0 || i >= total()) return;
      const y = top(i) + rowsBefore;
      const hgt = heightOf(i);
      const view = scroller.clientHeight - (parseFloat(getComputedStyle(scroller).scrollPaddingBottom) || 0);
      if (y - rowsBefore < scroller.scrollTop) scroller.scrollTop = y - rowsBefore;
      else if (y + hgt > scroller.scrollTop + view) scroller.scrollTop = y + hgt - view;
      render();
    },
    // page is how many rows a screen holds.
    page: () => Math.max(1, Math.floor((scroller.clientHeight - rowsBefore) / readHeight()) - 1),
    setRowHeight(px) {
      fixed = px;
    },
    // clear drops every row, kept or free: the next are made afresh (rows
    // and lines of tiles are different elements).
    clear() {
      for (const el of shown.values()) el._slot.remove();
      shown.clear();
      free.length = 0;
      dealt = 0;
    },
    visible() {
      const y = scroller.scrollTop - rowsBefore;
      return [rowAt(Math.max(0, y)), rowAt(Math.max(0, y + scroller.clientHeight))];
    },
    destroy() {
      ro.disconnect();
      scroller.removeEventListener('scroll', ask);
    },
  };
}
