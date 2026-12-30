// Motion from script (docs/frontend.md, "Motion"; design.md, "Motion"): what
// the motion layer's CSS can't move by itself. A place arriving fades in; a
// picture fades in the first time it is drawn; a model's picture flies
// between the place left and the place shown, and between its page and the
// picture large; a gallery's first tiles and a page's parts are dealt, a
// list's rows only brighten; what is chosen glides; a figure counts up; a star and a finished download throw
// sparks; a picture leans to the pointer; what floats fades out where it
// was once it has gone. Each is only with motion: with less motion (the
// system's setting) nothing here runs, and what it would move is there at
// once, or gone. Nothing waits for it: what it moves has already arrived or
// gone, so focus, keys and clicks never wait. The tests run with it still,
// as with less motion, and those of this module with it moving, whatever
// the machine they run on says (setMotion).

import { h } from '../core/dom.js';

const less = globalThis.matchMedia?.('(prefers-reduced-motion: reduce)');
let forced = null;

// moving says whether anything moves now.
export const moving = () => forced ?? !less?.matches;

// setMotion(on) has what this module moves move (true) or stay still
// (false) whatever the system's setting, or follow it again (null): for the
// tests, which run on machines with either (a Windows runner has less
// motion).
export function setMotion(on = null) {
  forced = on;
}

// The tokens it moves by, read from tokens.css when first wanted.
let tokens = null;
function t() {
  if (tokens) return tokens;
  const s = getComputedStyle(document.documentElement);
  const ms = (name, or) => parseFloat(s.getPropertyValue(name)) || or;
  tokens = {
    fast: ms('--duration-fast', 100),
    base: ms('--duration-base', 160),
    slow: ms('--duration-slow', 200),
    move: ms('--duration-move', 240),
    turn: ms('--duration-turn', 800),
    step: ms('--delay-step', 20),
    ease: s.getPropertyValue('--ease-out').trim() || 'ease-out',
  };
  return tokens;
}

const RISE = 8; // px
const DEALT = 16; // the last to wait its turn; those after it come with it

// deal(els, {from, late}) has each fade in and rise to its place, one a step
// after the one before: a gallery's first tiles, a page's parts. Each is in its
// place from the start, so a press on it counts. from is the first's turn;
// late is how many ms ago the first was dealt, for those that come after.
export function deal(els, { from = 0, late = 0 } = {}) {
  if (!moving()) return;
  let i = from;
  for (const el of els) {
    if (!el?.isConnected) continue;
    el.animate([{ opacity: 0, transform: `translateY(${RISE}px)` }, { opacity: 1, transform: 'none' }],
      { duration: t().move, delay: Math.max(0, Math.min(i++, DEALT) * t().step - late), easing: t().ease, fill: 'backwards', id: 'deal' });
  }
}

// brighten(els) has each come up from half its opacity, all at once and
// where they are: a list's rows, which are many and wide, so a wave through
// them would be the whole page moving.
export function brighten(els) {
  if (!moving()) return;
  for (const el of els) if (el?.isConnected) el.animate([{ opacity: 0.5 }, { opacity: 1 }], { duration: t().base, easing: t().ease });
}

// settled ends the dealing of what holds el, so its place can be read.
function settled(el) {
  for (let p = el; p; p = p.parentElement) for (const a of p.getAnimations?.() ?? []) if (a.id === 'deal') a.finish();
}

// createGlide(host, selector) answers a function to call after each draw:
// when the one chosen in host (selector) is another than it was, its fill
// glides there from the one before: a tab's, a segment's, the sidebar's
// item. The fill is a copy under host's words, out of its flow, and takes
// no pointer; the chosen one draws none of its own till it is there. Called
// with true, host holds other things to choose from (another place's
// sidebar), so the one chosen is just there.
export function createGlide(host, selector) {
  let last = null; // {key, el, box}
  let run = null;
  const keyOf = (el) => el.dataset.key ?? el.dataset.id ?? el.dataset.value ?? el.textContent;
  const boxOf = (el) => {
    const a = host.getBoundingClientRect();
    const b = el.getBoundingClientRect();
    return b.width ? { left: b.left - a.left - host.clientLeft + host.scrollLeft, top: b.top - a.top - host.clientTop + host.scrollTop, width: b.width, height: b.height } : null;
  };
  return (other = false) => {
    if (!moving()) return;
    if (other) {
      run?.end();
      last = null;
    }
    const el = host.querySelector(selector);
    if (!el || !host.isConnected) {
      last = null;
      return;
    }
    const key = keyOf(el);
    if (last?.key === key) {
      last.el = el;
      last.box ??= boxOf(el);
      // Drawn anew on its way there (the sidebar, as a count changes): it
      // goes on.
      if (run && !run.el.isConnected) {
        host.append(run.el);
        run.to = el;
        el.classList.add('has-glide');
      }
      return;
    }
    // From where it is on its way, else from the one before, which may have
    // been drawn anew since.
    const from = (run?.el.isConnected && boxOf(run.el)) || (last?.el.isConnected && boxOf(last.el)) || last?.box;
    run?.end();
    const box = boxOf(el);
    last = { key, el, box };
    if (!from || !box) return;
    const copy = h('span', { class: 'glide', 'aria-hidden': 'true' });
    copy.style.borderRadius = getComputedStyle(el).borderRadius;
    host.append(copy);
    host.classList.add('is-gliding');
    el.classList.add('has-glide');
    const px = (b) => ({ left: `${b.left}px`, top: `${b.top}px`, width: `${b.width}px`, height: `${b.height}px` });
    const trip = copy.animate([px(from), px(box)], { duration: t().move, easing: t().ease, fill: 'forwards' });
    const mine = { el: copy, to: el, end: () => {
      if (run !== mine) return;
      run = null;
      trip.onfinish = trip.oncancel = null;
      copy.remove();
      host.classList.remove('is-gliding');
      // Its own fill is there at once in the copy's place, not eased in.
      const { to } = mine;
      to.classList.replace('has-glide', 'has-glided');
      requestAnimationFrame(() => requestAnimationFrame(() => to.classList.remove('has-glided')));
    } };
    run = mine;
    trip.onfinish = trip.oncancel = mine.end;
  };
}

// countTo(el, words) counts the number words start with up from none, over
// --duration-turn: a summary's figure as it is first shown. It takes its
// whole width from the start, so nothing beside it moves. It answers a
// function that ends it.
export function countTo(el, words) {
  el.textContent = words;
  const m = /^\d[\d,]*(?:\.(\d+))?/.exec(words);
  if (!m || !moving()) return () => {};
  const end = Number(m[0].replaceAll(',', ''));
  const rest = words.slice(m[0].length);
  const digits = m[1]?.length ?? 0;
  if (!end) return () => {};
  const began = performance.now();
  let frame = 0;
  const stop = () => {
    cancelAnimationFrame(frame);
    el.style.minWidth = '';
  };
  const step = (now) => {
    if (!el.isConnected) return stop();
    if (!el.style.minWidth) el.style.minWidth = `${el.getBoundingClientRect().width}px`;
    const x = Math.min(1, Math.max(0, (now - began) / t().turn));
    if (x === 1) {
      el.textContent = words;
      return stop();
    }
    el.textContent = (end * (1 - (1 - x) ** 3)).toLocaleString('en-GB', { minimumFractionDigits: digits, maximumFractionDigits: digits }) + rest;
    frame = requestAnimationFrame(step);
  };
  frame = requestAnimationFrame(step);
  return stop;
}

// grow(el) uncovers el from its left: a bar of shares as it is first shown.
export function grow(el) {
  if (moving() && el?.isConnected) el.animate([{ clipPath: 'inset(0 100% 0 0)' }, { clipPath: 'inset(0)' }], { duration: t().turn, easing: t().ease });
}

// burst(el) throws a few sparks out from el's middle, once, in its colour
// (or colour, a token's name): a model put in Favourites, a download
// finished. They are over everything and take no pointer.
const SPARKS = 10;
export function burst(el, { colour = '' } = {}) {
  if (!moving()) return;
  // Once it has been laid out where it shows.
  requestAnimationFrame(() => {
    if (!el.isConnected) return;
    const r = el.getBoundingClientRect();
    if (!shownIn(r)) return;
    const host = h('div', { class: 'burst', popover: 'manual', 'aria-hidden': 'true' });
    host.style.color = colour ? `var(${colour})` : getComputedStyle(el).color;
    document.body.append(host);
    host.showPopover();
    // They stay with el where what is above it comes or goes meanwhile (the
    // queue's summary, as its last download finishes).
    const follow = () => {
      if (!host.isConnected) return;
      const at = el.isConnected ? el.getBoundingClientRect() : null;
      if (at?.width) Object.assign(host.style, { left: `${at.left + at.width / 2}px`, top: `${at.top + at.height / 2}px` });
      requestAnimationFrame(follow);
    };
    follow();
    let going = SPARKS;
    for (let i = 0; i < SPARKS; i++) {
      const spark = h('span', { class: 'burst-spark' });
      host.append(spark);
      const turn = `rotate(${(360 / SPARKS) * i}deg)`;
      const far = Math.max(r.width, r.height) / 2 + (i % 2 ? 8 : 16);
      const a = spark.animate([
        { transform: `${turn} translateY(-4px) scale(1)`, opacity: 1 },
        { transform: `${turn} translateY(${-far}px) scale(1)`, opacity: 1, offset: 0.6 },
        { transform: `${turn} translateY(${-far - 4}px) scale(0)`, opacity: 0 },
      ], { duration: t().turn, easing: t().ease, fill: 'both' });
      a.onfinish = a.oncancel = () => --going || host.remove();
    }
  });
}

// lean(root) has what is marked data-lean, a picture, lean a little to the
// pointer over it and take its light: it sets --lean-x and --lean-y, the
// turns, and --light-x and --light-y, where the light is, on what holds it,
// so a redraw that compares the picture finds it as it was (motion.css draws
// both, under the pointer only).
const LEAN = 5; // degrees, at an edge
export function lean(root = document) {
  let at = null;
  let ev = null;
  let asked = false;
  const NAMES = ['--lean-x', '--lean-y', '--light-x', '--light-y'];
  let on = null; // the style of what holds it, which it is set on
  const letGo = () => {
    for (const n of NAMES) on?.removeProperty(n);
    at = on = null;
  };
  const draw = () => {
    asked = false;
    // One drawn anew since the pointer moved is let go.
    const el = moving() && ev.pointerType !== 'touch' && ev.target.isConnected ? ev.target.closest?.('[data-lean]') : null;
    if (el !== at) letGo();
    if (!el) return;
    at = el;
    on = el.parentElement.style;
    // Its middle stays where it is as it leans, so it is measured from there.
    const r = el.getBoundingClientRect();
    const share = (p, from, size, whole) => Math.min(1, Math.max(0, (p - from - size / 2) / whole + 0.5));
    const x = share(ev.clientX, r.left, r.width, el.offsetWidth || 1);
    const y = share(ev.clientY, r.top, r.height, el.offsetHeight || 1);
    on.setProperty('--lean-x', `${((0.5 - y) * 2 * LEAN).toFixed(2)}deg`);
    on.setProperty('--lean-y', `${((x - 0.5) * 2 * LEAN).toFixed(2)}deg`);
    on.setProperty('--light-x', `${(x * 100).toFixed(1)}%`);
    on.setProperty('--light-y', `${(y * 100).toFixed(1)}%`);
  };
  root.addEventListener('pointermove', (e) => {
    ev = e;
    if (asked) return;
    asked = true;
    requestAnimationFrame(draw);
  }, { passive: true });
}

// arrive(...els) fades each in: the parts of a place shown. A sheet in one that is put away has an opacity of
// its own, so it stays unseen.
export function arrive(...els) {
  if (!moving()) return;
  for (const el of els) if (el?.isConnected) el.animate([{ opacity: 0 }, { opacity: 1 }], { duration: t().base, easing: t().ease });
}

// fadePictures(root) has each picture fade in as it is first drawn: once
// for each URL, so a row drawn again as the list scrolls shows its picture
// at once, as it was.
const SEEN = 4000;
export function fadePictures(root = document) {
  const seen = new Set();
  root.addEventListener('load', (ev) => {
    const img = ev.target;
    if (!(img instanceof HTMLImageElement) || !img.src) return;
    if (seen.has(img.src)) return;
    if (seen.size >= SEEN) seen.clear();
    seen.add(img.src);
    if (!moving() || img.closest('.ghost, .flight, .is-landing')) return;
    img.animate([{ opacity: 0 }, { opacity: 1 }], { duration: t().slow, easing: t().ease });
  }, true);
}

// A model's picture that shows in the place left and in the place shown
// flies from one to the other: a row's square or a tile in the Library and
// the first picture on its page, each marked data-flight="model:<id>".
// takeOff notes, before the place goes, where each such picture shown in
// view sits; land then looks for one of the same name in the place shown,
// for a few frames while its picture is read, and flies it there; name is
// the one the place shown is of, when it is one model's.
const LOOK = 20; // frames land looks for a picture to fly to

function shownIn(r) {
  return r.width > 0 && r.height > 0 && r.bottom > 0 && r.right > 0 && r.top < innerHeight && r.left < innerWidth;
}

const pictureOf = (el) => (el.tagName === 'IMG' ? el : el.querySelector(':scope > img'));
const drawn = (img) => Boolean(img?.complete && img.naturalWidth);

export function takeOff(host) {
  if (!moving() || !host) return null;
  const out = new Map();
  for (const el of host.querySelectorAll('[data-flight]')) {
    const img = pictureOf(el);
    if (!drawn(img)) continue;
    const rect = el.getBoundingClientRect();
    if (!shownIn(rect)) continue;
    out.set(el.dataset.flight, { rect, img, radius: getComputedStyle(el).borderRadius });
  }
  return out.size ? out : null;
}

export function land(host, taken, name = '') {
  if (!taken || !moving()) return;
  // The one known to be going waits where it was, so it is never gone.
  const going = taken.get(name);
  const held = going ? hold(going) : null;
  let frames = 0;
  const look = () => {
    if (!host.isConnected) return held?.remove();
    for (const el of host.querySelectorAll('[data-flight]')) {
      const from = taken.get(el.dataset.flight);
      if (!from || !drawn(pictureOf(el))) continue;
      if (from !== going) held?.remove();
      flyTo(from, el, from === going ? held : null);
      return;
    }
    if (++frames < LOOK) requestAnimationFrame(look);
    else if (held) fadeOut(held);
  };
  requestAnimationFrame(look);
}

// seat notes where the picture el shows sits, with a copy of it to fly: for
// one that stays where it was (a picture on a model's page, opened large).
export function seat(el) {
  const img = moving() && el ? pictureOf(el) : null;
  if (!drawn(img)) return null;
  const rect = el.getBoundingClientRect();
  return shownIn(rect) ? { rect, img: img.cloneNode(), radius: getComputedStyle(el).borderRadius } : null;
}

const boxCSS = (r, radius) => ({ left: `${r.left}px`, top: `${r.top}px`, width: `${r.width}px`, height: `${r.height}px`, borderRadius: radius });

// hold draws the copy that flies, where the picture noted was: one element
// over everything, out of the page's flow, so its box moving moves nothing
// else.
function hold(from) {
  const copy = h('div', { class: 'flight', popover: 'manual', 'aria-hidden': 'true' }, from.img);
  Object.assign(copy.style, boxCSS(from.rect, from.radius));
  document.body.append(copy);
  copy.showPopover();
  return copy;
}

function fadeOut(copy) {
  const fade = copy.animate([{ opacity: 1 }, { opacity: 0 }], { duration: t().fast, easing: t().ease, fill: 'forwards' });
  fade.onfinish = fade.oncancel = () => copy.remove();
}

// flyTo flies what takeOff or seat noted to el, if el shows its picture in
// view: el unseen meanwhile; then el shows and the copy fades, so another
// picture of the same model takes its place softly. copy is the one held
// already.
export function flyTo(from, el, copy = null) {
  const can = from && moving() && el?.isConnected && drawn(pictureOf(el));
  if (can) settled(el);
  const to = can ? el.getBoundingClientRect() : null;
  if (!to || !shownIn(to)) return copy?.remove();
  copy ??= hold(from);
  el.classList.add('is-landing');
  const trip = copy.animate([boxCSS(from.rect, from.radius), boxCSS(to, getComputedStyle(el).borderRadius)],
    { duration: t().move, easing: t().ease, fill: 'forwards' });
  trip.onfinish = () => {
    el.classList.remove('is-landing');
    fadeOut(copy);
  };
  trip.oncancel = () => {
    el.classList.remove('is-landing');
    copy.remove();
  };
}

// leave(el, {scrim}) takes el away: a menu, a popover, what the stage
// showed. With motion it fades out where it was, in --duration-fast, over
// everything, inert and hidden from screen readers; it is gone from where
// it was at once, so what looks for it finds nothing and focus never waits.
// scrim is the colour of a scrim under it, which fades with it. What leaves
// is made again when it next opens, so taking its popover away is safe.
export function leave(el, { scrim = '' } = {}) {
  const rect = moving() && el.isConnected ? el.getBoundingClientRect() : null;
  // A list scrolled inside it shows where it was scrolled to.
  const scrolled = rect ? [el, ...el.querySelectorAll('.menu-list, .dialog-body, .search-results')].filter((x) => x.scrollTop > 0).map((x) => [x, x.scrollTop]) : [];
  if (el.matches(':popover-open')) el.hidePopover();
  el.remove();
  if (!rect || !rect.width || !rect.height) return;
  el.removeAttribute('popover');
  const at = h('div', { class: 'ghost-at' });
  Object.assign(at.style, { left: `${rect.left}px`, top: `${rect.top}px`, width: `${rect.width}px`, height: `${rect.height}px` });
  at.append(el);
  const ghost = h('div', { class: 'ghost', popover: 'manual', inert: true, 'aria-hidden': 'true' }, at);
  if (scrim) ghost.style.background = scrim;
  document.body.append(ghost);
  ghost.showPopover();
  for (const [x, top] of scrolled) x.scrollTop = top;
  const fade = ghost.animate([{ opacity: 1 }, { opacity: 0 }], { duration: t().fast, easing: t().ease, fill: 'forwards' });
  fade.onfinish = fade.oncancel = () => ghost.remove();
}
