// Pictures (docs/design.md, "Components"): a model's 28 square in a row.
// A model with no picture shows its kind's shape on --track-soft; an adult
// one is covered until a click; one still being read is blank. The picture
// is fetched by its owner (an <img> can't send the token) and given as an
// object URL. The picture large (docs/design.md, "A model")
// reads its pictures through one map, a few kept, and is on the stage, with
// the prompt and settings a picture came with beside it.

import { h, setText } from '../core/dom.js';
import { count } from '../core/format.js';
import { iconButton, setBusy, setSwapped, swapButton } from './button.js';
import { keepFocus } from './focus.js';
import { kindIcon } from './icons.js';
import { flyTo, seat } from './motion.js';
import { show } from './stage.js';

// thumb({src, kind, covered, reading}) answers the square's element.
export function thumb({ src = '', kind = '', covered = false, reading = false } = {}) {
  const el = h('span', { class: ['picture', covered && 'is-covered'], 'aria-hidden': 'true' });
  if (src) el.append(h('img', { src, alt: '', decoding: 'async', draggable: 'false' }));
  else if (!reading) el.append(kindIcon(kind, 14));
  return el;
}

// How many of the pictures the large view has read are kept as URLs: the
// one shown, those either side, and the ones last looked at.
export const KEEP = 8;

// createReader(fetch, {keep}) reads pictures as object URLs, each once while
// it is kept: read(item) answers its URL once fetched and decoded, '' when
// it was let go of meanwhile. keyOf(item) names it. Past keep, the one used
// longest ago is freed first, never one in wanted(key); freeAll lets every
// one go, and an answer still on its way then makes no URL.
export function createReader(fetch, { keyOf, keep = KEEP, wanted = () => false }) {
  const read = new Map(); // key → {ready, url, img}, the last used last
  const free = (e) => e.url && URL.revokeObjectURL(e.url);
  const trim = () => {
    for (const [k, e] of read) {
      if (read.size <= keep) return;
      if (!e.url || wanted(k)) continue;
      read.delete(k);
      free(e);
    }
  };
  return {
    read(item) {
      const k = keyOf(item);
      const had = read.get(k);
      if (had) {
        read.delete(k);
        read.set(k, had);
        return had.ready;
      }
      const e = { url: '', img: null };
      const mine = () => read.get(k) === e;
      e.ready = fetch(item).then(async (blob) => {
        if (!mine()) return '';
        const url = URL.createObjectURL(blob);
        if (blob.type.startsWith('image/')) {
          const img = new Image();
          img.src = url;
          await img.decode().catch(() => {});
          e.img = img; // held, so it stays decoded
        }
        if (!mine()) {
          URL.revokeObjectURL(url);
          return '';
        }
        e.url = url;
        trim();
        return url;
      }, (err) => {
        if (mine()) read.delete(k); // asked again when next wanted
        throw err;
      });
      read.set(k, e);
      return e.ready;
    },
    get size() {
      return [...read.values()].filter((e) => e.url).length;
    },
    freeAll() {
      for (const e of read.values()) free(e);
      read.clear();
    },
  };
}

// What a picture came with: a sample's meta, its prompt and settings as
// the service gave them, which is outside input (any keys, a number written
// as text, a workflow in a string, a prompt of any length). pictureInfo
// answers {prompt, negative, settings: [{label, value}]}, the settings named
// as A1111 writes them and in its order, then the rest as they come; null
// when it says nothing worth showing.
export const INFO_SETTINGS = 30; // settings shown at most
export const INFO_TEXT = 10000; // a prompt's characters shown; Copy copies it whole
const INFO_KEYS = 200; // keys looked at
const INFO_VALUE = 200; // a longer value is passed over: a workflow, a list of hashes
const INFO_LABEL = 40;

const PROMPT = ['prompt'];
const NEGATIVE = ['negativeprompt', 'negative prompt', 'negative_prompt'];
// The settings named first, each by the names the services give it,
// matched ignoring case.
const KNOWN = [
  ['Steps', ['steps']],
  ['Sampler', ['sampler', 'sampler_name']],
  ['Schedule type', ['schedule type', 'scheduler']],
  ['CFG scale', ['cfg scale', 'cfgscale', 'cfg_scale', 'cfg']],
  ['Seed', ['seed']],
  ['Size', ['size']],
  ['Model', ['model']],
];

export function pictureInfo(meta) {
  if (!meta || typeof meta !== 'object' || Array.isArray(meta)) return null;
  const keys = Object.keys(meta).slice(0, INFO_KEYS);
  const named = new Map(); // a key ignoring case → the first key so named
  for (const k of keys) if (!named.has(k.trim().toLowerCase())) named.set(k.trim().toLowerCase(), k);
  const used = new Set();
  const take = (names) => {
    for (const n of names) {
      if (!named.has(n)) continue;
      used.add(named.get(n));
      return meta[named.get(n)];
    }
    return undefined;
  };
  const text = (v) => (typeof v === 'string' ? v.trim() : '');
  // A setting's value in words: a number as it is, words on one line;
  // '' for what isn't one.
  const word = (v) => {
    if (typeof v === 'number') return Number.isFinite(v) ? String(v) : '';
    const t = typeof v === 'string' ? v.replace(/\s+/g, ' ').trim() : '';
    return t.length > INFO_VALUE ? '' : t;
  };
  const prompt = text(take(PROMPT));
  const negative = text(take(NEGATIVE));
  const settings = [];
  const seen = new Set();
  const add = (label, value) => {
    const w = word(value);
    if (!label || !w || seen.has(label.toLowerCase()) || settings.length >= INFO_SETTINGS) return;
    seen.add(label.toLowerCase());
    settings.push({ label, value: w });
  };
  for (const [label, names] of KNOWN) {
    add(label, take(names));
    // Size from a width and a height where it isn't given whole.
    if (label === 'Size' && !seen.has('size') && named.has('width') && named.has('height')) {
      const [wide, high] = [word(take(['width'])), word(take(['height']))];
      if (wide && high) add('Size', `${wide}x${high}`);
    }
  }
  for (const k of keys) if (!used.has(k)) add(labelOf(k), meta[k]);
  return prompt || negative || settings.length ? { prompt, negative, settings } : null;
}

// labelOf names a setting by its key: as written where it is words
// ("Clip skip"), a camelCase or snake_case key as words ("clipSkip" is
// "Clip skip"); '' where it can't be one: empty, long, or holding what
// parts the settings in the copied line.
function labelOf(key) {
  let w = key.trim();
  if (!/\s/.test(w) && /[a-z\d][A-Z]|_/.test(w)) w = w.replace(/_+/g, ' ').replace(/([a-z\d])([A-Z])/g, '$1 $2').toLowerCase();
  w = w.replace(/\s+/g, ' ').trim();
  if (!w || w.length > INFO_LABEL || /[:,]/.test(w)) return '';
  return w.charAt(0).toUpperCase() + w.slice(1);
}

// infoText is what Copy all copies: the prompt and settings as A1111
// writes them into a picture, which Forge and A1111 read back from a paste
// into their prompt: the prompt, "Negative prompt: …", then the settings on
// one line, "Steps: 30, Sampler: Euler a", a value holding a comma or a
// colon quoted, as A1111 quotes it.
export function infoText(info) {
  const quote = (v) => (/[,:\n]/.test(v) ? JSON.stringify(v) : v);
  return [info.prompt, info.negative && `Negative prompt: ${info.negative}`, info.settings.map((x) => `${x.label}: ${quote(x.value)}`).join(', ')]
    .filter(Boolean).join('\n');
}

// Whether the prompt shows beside the picture: the person's choice, kept
// while the page is open.
let infoShown = true;
const COPIED_MS = 1500; // how long Copy says "Copied"

// infoParts draws what a picture came with: the prompt, the negative
// prompt and the settings, selectable, over Copy prompt and Copy all, which
// say "Copied" for a moment, or tell problem when the clipboard refuses. A
// prompt longer than INFO_TEXT is shown cut.
export function infoParts(got, { problem = () => {} } = {}) {
  const part = (head, ...kids) => h('div', { class: 'picture-large-info-part' }, h('h3', { class: 'picture-large-info-head' }, head), ...kids);
  const words = (t) => h('p', { class: 'picture-large-info-words' }, t.length > INFO_TEXT ? `${t.slice(0, INFO_TEXT)}…` : t);
  return [
    h('div', { class: 'picture-large-info-body scrolls selectable' },
      got.prompt ? part('Prompt', words(got.prompt)) : null,
      got.negative ? part('Negative prompt', words(got.negative)) : null,
      got.settings.length ? part('Settings', h('dl', { class: 'picture-large-settings' },
        got.settings.map((x) => h('div', { class: 'picture-large-setting' }, h('dt', null, x.label), h('dd', null, x.value))))) : null),
    h('div', { class: 'picture-large-info-foot' },
      got.prompt ? copyButton('Copy prompt', got.prompt, problem) : null,
      copyButton('Copy all', infoText(got), problem)),
  ];
}

// copyButton copies text and says so in its place for a moment, keeping
// its size: a small thing gets no message (design.md, "Messages").
function copyButton(label, text, problem) {
  let timer = null;
  const b = swapButton([label, 'Copied'], { icons: ['copy', 'check'], kind: 'pill', small: true, onclick: async () => {
    try {
      await navigator.clipboard.writeText(text);
    } catch {
      return problem('It couldn’t be copied.');
    }
    setSwapped(b, true);
    clearTimeout(timer);
    timer = setTimeout(() => setSwapped(b, false), COPIED_MS);
  } });
  return b;
}

// largeBar is what runs along the picture large's top: where it is ("2 of
// 11"), Show first (the picture the model is shown by), the switch that
// hides and shows the prompt, and the close. Its parts, {el, where, lead,
// toggle, closer}, are its owner's to fill.
export function largeBar({ onLead = () => {}, onToggle = () => {}, onClose = () => {} } = {}) {
  const where = h('span', { class: 'picture-large-count', 'aria-hidden': 'true' });
  const lead = swapButton(['Show first', 'Shown first'], { kind: 'pill', class: 'picture-large-lead', hidden: true, 'aria-pressed': 'false', onclick: onLead });
  const toggle = swapButton(['Hide the prompt', 'Show the prompt'], { kind: 'pill', class: 'picture-large-toggle', hidden: true, 'aria-expanded': 'true', onclick: onToggle });
  const closer = iconButton('close', 'Close', { class: 'picture-large-close', onclick: onClose });
  return { el: h('div', { class: 'picture-large-bar' }, where, lead, toggle, closer), where, lead, toggle, closer };
}

// openLarge shows a picture large on the stage (docs/design.md, "A model",
// Pictures): centred, as large as the window allows with 48 round it, never
// larger than its own pixels, with what it came with beside it; where it is
// ("2 of 11"), Show first, Hide the prompt and the close at the top, a step
// at either edge; ← and → step through items, Esc, the close or a click
// beside it closes it. A covered one shows covered until a click.
//   items: the pictures, each {type, cover, meta}; at: the one to show
//   fetch(item) → a Blob; keyOf(item) names one; covered(item) whether it is
//   covered now; uncover(item) uncovers it
//   lead: {on(item), set(item, on)}: whether item is the one the model is
//   shown by, and choosing it or not (a Promise; the owner updates the
//   items, the one shown kept); without it, Show first doesn't show
//   from: the tile it opens from, whose picture flies to it (motion.js)
//   onClose(at, left): it closed on the picture at at (focus goes to its
//   tile), left where it was, for flyTo
//   problem(words): what to say when the clipboard refuses a copy
// It answers {el, update(items, at), close}.
export function openLarge({ items, at, fetch, keyOf, covered = () => false, uncover = () => {}, lead = null, onClose = () => {}, problem = () => {}, returnTo, from = null }) {
  let list = items;
  let shown = Math.max(0, Math.min(at, list.length - 1));
  let showing = ''; // the key of the picture drawn
  let told = null; // the key of the picture whose info is drawn beside it
  const reader = createReader(fetch, { keyOf, wanted: (k) => k === keyOf(list[shown] ?? {}) });
  const frame = h('div', { class: 'picture-large-frame' });
  const words = h('span', { class: 'visually-hidden', 'aria-live': 'polite' });
  const step = (by) => {
    const to = shown + by;
    if (to < 0 || to >= list.length) return;
    shown = to;
    draw();
  };
  const back = iconButton('chevronLeft', 'Previous picture', { class: 'picture-large-step is-back', onclick: () => step(-1) });
  const on = iconButton('chevronRight', 'Next picture', { class: 'picture-large-step is-on', onclick: () => step(1) });
  // Where it is, the prompt's switch and the close, along the top; on the
  // layer, not the picture, so a click on what is between them is beside it.
  const bar = largeBar({ onLead: async () => {
    const item = list[shown];
    if (!item || !lead || leadBtn.getAttribute('aria-busy')) return;
    setBusy(leadBtn, true);
    try {
      await lead.set(item, !lead.on(item));
    } finally {
      setBusy(leadBtn, false);
      drawLead();
    }
  }, onToggle: () => {
    infoShown = !infoShown;
    drawInfo();
  }, onClose: () => close() });
  const { where, toggle, lead: leadBtn } = bar;
  const info = h('section', { class: 'picture-large-info', 'aria-label': 'Prompt and settings', hidden: true });
  const el = h('figure', { class: 'picture-large', tabindex: '-1', role: 'group' }, bar.el, back, on, frame, info, words);
  el.addEventListener('keydown', (ev) => {
    if (ev.altKey || ev.ctrlKey || ev.metaKey) return;
    if (ev.key === 'ArrowLeft' || ev.key === 'ArrowRight') {
      ev.preventDefault();
      step(ev.key === 'ArrowLeft' ? -1 : 1);
    }
  });
  // drawInfo shows what the picture shown came with, unless it is covered
  // or the person hid it; with none, neither it nor its switch shows.
  function drawInfo() {
    const item = list[shown];
    const got = item && !covered(item) ? pictureInfo(item.meta) : null;
    toggle.hidden = !got;
    info.hidden = !got || !infoShown;
    el.classList.toggle('has-info', !info.hidden);
    setSwapped(toggle, !infoShown);
    toggle.setAttribute('aria-expanded', String(infoShown));
    // Drawn again only for another picture: the pictures are read again
    // while samples come, and a selection in the prompt stays.
    if (got && told !== keyOf(item)) {
      told = keyOf(item);
      info.replaceChildren(...infoParts(got, { problem }));
    }
  }
  // drawLead says whether the picture shown is the one the model is shown
  // by; a covered one can't be chosen till it shows.
  function drawLead() {
    const item = list[shown];
    leadBtn.hidden = !lead || !item || covered(item);
    if (leadBtn.hidden) return;
    const on = Boolean(lead.on(item));
    setSwapped(leadBtn, on);
    leadBtn.setAttribute('aria-pressed', String(on));
    leadBtn.classList.toggle('button-chosen', on);
    leadBtn.classList.toggle('button-pill', !on);
  }
  let n = 0; // each draw numbered: a picture read late for one passed over isn't shown
  function draw() {
    const item = list[shown];
    if (!item) return close();
    const label = `Picture ${shown + 1} of ${list.length}`;
    el.setAttribute('aria-label', label);
    words.textContent = label;
    setText(where, `${count(shown + 1)} of ${count(list.length)}`);
    // A step button or the prompt's switch hidden with focus hands it to
    // the one nearest, else to the picture: the arrows are heard in here.
    keepFocus(el, () => {
      back.hidden = shown === 0;
      on.hidden = shown === list.length - 1;
      drawLead();
      drawInfo();
    }, el);
    const key = keyOf(item);
    if (covered(item)) {
      showing = '';
      const cover = h('button', { type: 'button', class: 'picture-large-cover' }, h('span', null, 'Covered'), h('span', { class: 'picture-large-cover-line' }, 'Click to show'));
      cover.addEventListener('click', () => {
        uncover(item);
        draw();
        el.focus({ preventScroll: true });
      });
      frame.replaceChildren(cover);
      return;
    }
    if (key === showing) return;
    const mine = ++n;
    if (!frame.firstChild || frame.firstChild.matches('.picture-large-cover')) frame.replaceChildren(h('span', { class: ['picture-large-blank', seated && 'is-late'] }));
    reader.read(item).then((url) => {
      if (mine !== n || !url) return;
      showing = key;
      frame.replaceChildren(item.type === 'video'
        ? h('video', { class: 'picture-large-picture', src: url, controls: true, loop: true, muted: true, autoplay: true, playsinline: true })
        : h('img', { class: 'picture-large-picture', src: url, alt: '', draggable: 'false' }));
      flyTo(seated, frame.firstChild);
      seated = null;
    }, () => {
      if (mine === n) frame.replaceChildren(h('span', { class: 'picture-large-blank' }, 'This picture couldn’t be read.'));
    });
    // Those either side that can be shown, read ahead so a step shows at once.
    for (const near of [list[shown - 1], list[shown + 1]]) if (near?.ready && !covered(near)) reader.read(near).catch(() => {});
  }
  let seated = seat(from);
  let left = null;
  let closeStage = null;
  const close = () => closeStage?.();
  closeStage = show(el, {
    focus: el,
    returnTo,
    leaving: () => (left = seat(frame.querySelector('img'))),
    onClose: () => {
      reader.freeAll();
      onClose(shown, left);
    },
  });
  draw();
  return {
    el,
    close,
    get at() {
      return shown;
    },
    // update follows the pictures as they come: at is where the one shown
    // is now, else it is found by its key (another chosen to show the model
    // by puts them in another order), else the place stays.
    // A picture is read by its number: numbered again (a newer one of the
    // person's own, another first), what was read or is on its way could be
    // another's, so all are read again.
    update(next, nextAt) {
      const was = list[shown] ? keyOf(list[shown]) : null;
      const at = new Map(list.map((x) => [keyOf(x), x.index]));
      if (next.some((x) => at.has(keyOf(x)) && at.get(keyOf(x)) !== x.index)) {
        reader.freeAll();
        showing = '';
      }
      list = next;
      const found = nextAt ?? list.findIndex((x) => keyOf(x) === was);
      shown = Math.max(0, Math.min(found < 0 ? shown : found, list.length - 1));
      showing = list[shown] && keyOf(list[shown]) === showing ? showing : '';
      draw();
    },
  };
}
