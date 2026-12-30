// A model's pictures on its page (docs/design.md, "A model", Overview and
// Pictures): the tiles' pictures are
// fetched as blobs (an <img> can't send the token), four at a time, for the
// model shown only; each is kept by its id, whatever its place (one of the
// person's own moves as newer ones come, and the one the model is shown by
// comes first), and all are freed when the model or the page goes. A covered one isn't fetched until uncovered.

import { h } from '../../core/dom.js';
import { button } from '../../ui/button.js';
import { kindIcon } from '../../ui/icons.js';
import { head } from './lists.js';

export const AT_ONCE = 4;

// picKey names a picture by its id (the server's, `GET /api/models/{id}/pictures`), whatever
// its place among them.
export const picKey = (p) => p.id ?? `${p.index}:${p.key ?? ''}`;

// createPictureKeeper(api, {arrived}) answers {show(id), urlOf(p),
// freeAll()}: urlOf answers a picture's URL once fetched ('' till then)
// and asks for it; arrived(key, url) hears each as it comes.
export function createPictureKeeper(api, { arrived = () => {} } = {}) {
  let model = 0;
  let urls = new Map(); // picKey → url, '' while on its way
  let waiting = [];
  let running = 0;
  const failed = new Set(); // asked once and refused: not asked again while it shows
  // A picture is fetched by its number, which changes as the pictures are
  // numbered again (a newer one of the person's own, another first): one
  // on its way by its old number is dropped as it comes and asked again.
  const sent = new Map(); // picKey → the number it was asked by, while on its way
  const stale = new Set();
  // A picture's answer may come after the server numbered them again and
  // before the page hears it: one fetched by a number that isn't its number
  // now is asked for again by its own, its picture shown till then.
  const by = new Map(); // picKey → the number its picture was fetched by
  let listed = new Map(); // picKey → the picture as last listed

  const next = () => {
    while (running < AT_ONCE && waiting.length) {
      const p = waiting.shift();
      const k = picKey(p);
      const mine = model;
      const held = urls;
      running++;
      sent.set(k, p.index);
      api.blob(`/api/models/${mine}/pictures/${p.index}`).then((b) => {
        if (mine !== model || held !== urls || !urls.has(k)) return;
        if (stale.delete(k)) return waiting.push(listed.get(k) ?? p);
        const url = URL.createObjectURL(b);
        const was = urls.get(k);
        if (was) URL.revokeObjectURL(was);
        urls.set(k, url);
        by.set(k, p.index);
        arrived(k, url, b.type);
      }, () => {
        if (mine !== model || held !== urls || !urls.has(k)) return;
        if (stale.delete(k)) return waiting.push(listed.get(k) ?? p);
        if (urls.get(k)) return; // asked again: the picture it had stays till the next read asks again
        urls.delete(k);
        failed.add(k);
      }).finally(() => {
        if (sent.get(k) === p.index) sent.delete(k);
        running--;
        next();
      });
    }
  };
  const freeAll = () => {
    for (const u of urls.values()) if (u) URL.revokeObjectURL(u);
    urls = new Map();
    waiting = [];
    failed.clear();
    sent.clear();
    stale.clear();
    by.clear();
    listed = new Map();
  };
  return {
    // show says which model's pictures are wanted: another's are freed.
    show(id) {
      if (id === model) return;
      freeAll();
      model = id;
    },
    urlOf(p) {
      if (!p.ready) return '';
      const k = picKey(p);
      if (urls.has(k)) return urls.get(k);
      if (failed.has(k)) return '';
      urls.set(k, '');
      waiting.push(p);
      next();
      return '';
    },
    // keep takes the pictures as listed now: it frees the URLs of those no
    // longer listed, and fetches the others by their numbers now.
    keep(items) {
      listed = new Map(items.map((p) => [picKey(p), p]));
      for (const [k, u] of urls) {
        if (listed.has(k)) continue;
        if (u) URL.revokeObjectURL(u);
        urls.delete(k);
        stale.delete(k);
        by.delete(k);
      }
      waiting = waiting.filter((p) => listed.has(picKey(p))).map((p) => listed.get(picKey(p)));
      for (const [k, n] of sent) if (listed.has(k) && listed.get(k).index !== n) stale.add(k);
      for (const [k, n] of by) {
        const p = listed.get(k);
        if (!p || p.index === n || sent.has(k) || waiting.some((w) => picKey(w) === k)) continue;
        waiting.push(p);
      }
      next();
    },
    get held() {
      return [...urls.values()].filter(Boolean).length;
    },
    freeAll,
  };
}

// tile draws a picture's tile, a button: the picture at 3:4, a blank one
// not fetched yet, a covered one with Show, its name saying it is covered.
// more is "+3" on the last of a strip that has more; last marks the one
// last looked at.
export function tile(p, { url = '', covered = false, more = '', last = false, kind = '', label = '' }) {
  const parts = [];
  if (covered) parts.push(h('span', { class: 'model-tile-cover', 'aria-hidden': 'true' }, 'Show'));
  else if (url) parts.push(p.type === 'video' ? h('video', { src: url, muted: true, playsinline: true, preload: 'metadata', 'aria-hidden': 'true' }) : h('img', { src: url, alt: '', draggable: 'false', decoding: 'async' }));
  else if (!p.ready && kind) parts.push(kindIcon(kind, 16));
  if (more) parts.push(h('span', { class: 'model-tile-more' }, more));
  return h('button', {
    type: 'button',
    class: ['model-tile', covered && 'is-covered', last && 'is-last', !url && !covered && 'is-blank'],
    'data-pic': picKey(p),
    'aria-label': covered && label ? `Covered ${label.charAt(0).toLowerCase()}${label.slice(1)}, click to show` : label,
  }, parts);
}

// pictureLight is the light a picture throws on the page round it: itself
// again, blurred (model.css), none until it has come.
const lightOf = (url) => h('img', { src: url, alt: '', draggable: 'false' });
export function pictureLight(p, url = '') {
  return h('span', { class: 'model-light', 'data-light': picKey(p), 'aria-hidden': 'true' }, url ? lightOf(url) : null);
}

// fill puts a picture that arrived into what waits for it: the tiles,
// the Overview's square and its light, and those showing it as it was fetched before
// (by a number that was another's then).
export function fill(root, key, url, type) {
  for (const t of root.querySelectorAll(`[data-pic="${CSS.escape(key)}"]`)) {
    const shown = t.querySelector(':scope > img, :scope > video');
    if (shown) {
      if (shown.src !== url) shown.src = url;
      continue;
    }
    if (!t.classList.contains('is-blank')) continue;
    t.classList.remove('is-blank');
    t.querySelector(':scope > .icon')?.remove();
    t.prepend(type?.startsWith('video/') ? h('video', { src: url, muted: true, playsinline: true, preload: 'metadata', 'aria-hidden': 'true' }) : h('img', { src: url, alt: '', draggable: 'false', decoding: 'async' }));
  }
  for (const l of root.querySelectorAll(`[data-light="${CSS.escape(key)}"]`)) {
    if (!type?.startsWith('video/') && l.firstChild?.src !== url) l.replaceChildren(lightOf(url));
  }
}

// A grid of tiles is one Tab stop (rove), the arrows moving along it, cols
// to a line (its data-cols), Home and End to its ends (gridKey).
export function rove(grid, key = '') {
  const tiles = [...grid.querySelectorAll(':scope > .model-tile')];
  const stop = tiles.find((t) => t === document.activeElement) ?? tiles.find((t) => t.dataset.pic === key) ?? tiles.find((t) => t.tabIndex === 0) ?? tiles[0];
  for (const t of tiles) t.tabIndex = t === stop ? 0 : -1;
}

export function gridKey(ev) {
  const t = ev.target.closest?.('.model-tile');
  const grid = t?.parentElement;
  if (!t || !grid || ev.altKey || ev.ctrlKey || ev.metaKey) return false;
  const tiles = [...grid.querySelectorAll(':scope > .model-tile')];
  const i = tiles.indexOf(t);
  const cols = Number(grid.dataset.cols) || 1;
  const to = { ArrowRight: i + 1, ArrowLeft: i - 1, ArrowDown: i + cols, ArrowUp: i - cols, Home: 0, End: tiles.length - 1 }[ev.key];
  if (to === undefined) return false;
  const next = tiles[Math.max(0, Math.min(to, tiles.length - 1))];
  for (const x of tiles) x.tabIndex = x === next ? 0 : -1;
  next.focus();
  return true;
}

// picturesParts answers the Pictures tab (ModelPictures): the service's
// pictures, then the person's own from their output folders, eight to a
// line, each group under its head with its count; "Downloading pictures is
// off" with Open Settings at the head's right where samples wait for that
// setting.
export function picturesParts(s, act, keeper) {
  const pics = s.pics?.items ?? [];
  const m = s.model;
  const theirs = pics.filter((p) => p.from !== 'output');
  const yours = pics.filter((p) => p.from === 'output');
  const parts = [];
  const grid = (list) => h('div', { class: 'model-grid', 'data-cols': '8', role: 'group' }, list.map((p) => {
    const covered = act.covered(p);
    return tile(p, { url: covered ? '' : keeper.urlOf(p), covered, last: s.lastLooked === picKey(p), kind: m.kind, label: `Picture ${pics.indexOf(p) + 1} of ${pics.length}` });
  }));
  if (theirs.length) {
    const service = act.serviceName(m.source);
    const title = theirs.some((p) => p.from === 'sample') && service ? `From ${service}` : 'Beside its file';
    const off = !s.pics.fetch && theirs.some((p) => p.from === 'sample' && !p.ready);
    const top = head(title, { count: theirs.length });
    if (off) top.append(h('span', { class: 'model-pics-off' }, 'Downloading pictures is off', button('Open Settings', { kind: 'ghost', small: true, 'data-act': 'pictures-setting' })));
    parts.push({ key: 'theirs', el: h('section', { class: 'model-pics', 'aria-label': title }, top, grid(theirs)) });
  }
  if (yours.length) {
    parts.push({ key: 'yours', el: h('section', { class: 'model-pics', 'aria-label': 'Yours' }, head('Yours', { count: yours.length }), grid(yours)) });
  }
  if (!pics.length) {
    parts.push({ key: 'none', el: h('div', { class: 'model-none' },
      h('p', null, 'No pictures yet'),
      h('p', { class: 'model-none-line' }, 'They come from its page, a picture beside it, or your own pictures that used it.')) });
  }
  return parts;
}
