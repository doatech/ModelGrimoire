// The download (docs/design.md, "Downloads"; the Downloads board's right
// pane): its picture, its name and what it is; how far it has got, in a
// title-sized percentage over a bar and its speed and time left (none of
// it before its first byte); its parts as a map, named in words; its steps
// down the road; and at its foot what it can do. Made
// once; it shows the download chosen, read from a numbered GET
// /api/downloads/{id} whose answer is dropped when a later read began, read
// again as its state changes and every 2 s while it runs (frontend.md,
// "State"). Under 1100 it is a sheet over the list (ui/pane.js).

import { h, setText } from '../../core/dom.js';
import { paced } from '../../core/schedule.js';
import { button, iconButton } from '../../ui/button.js';
import { icon } from '../../ui/icons.js';
import { createPane } from '../../ui/pane.js';
import { partsMap } from '../../ui/parts.js';
import { thumb } from '../../ui/pictures.js';
import { progress } from '../../ui/progress.js';
import { road } from '../../ui/road.js';
import { setFacts } from '../../ui/rows.js';
import { cutToFit, groupOf, kindLine, leftWords, lineOf, nameOf, ofWords, partsName, partsWords, percentOf, siteOf, stepsOf } from './words.js';
import { bytes } from '../../core/format.js';

export const READ_EVERY = 2000;

// EXT is the longest extension the pane's title keeps on one line, its dot
// in it: ".safetensors".
const EXT = 12;

// section is one of the pane's parts under a label with a caret that folds
// it, kept folded while the page is open.
const folded = new Set();
function section(id, label, ...body) {
  const inner = h('div', { class: 'download-section-body', id: `download-${id}` }, ...body);
  const head = h('button', { type: 'button', class: 'download-section-label', 'aria-expanded': 'true', 'aria-controls': inner.id,
    onclick: () => {
      if (folded.has(id)) folded.delete(id);
      else folded.add(id);
      draw();
    } }, label, h('span', { class: 'download-section-caret' }, icon('caret')));
  const draw = () => {
    head.setAttribute('aria-expanded', String(!folded.has(id)));
    inner.hidden = folded.has(id);
  };
  draw();
  return h('section', { class: 'download-section' }, head, inner);
}

// createDownloadPane(app, {act, steady, line}) answers {el, sheet, show(id),
// shown(), redraw(), destroy()}: act(name, id, returnTo) runs what a button
// names; steady keeps a running download's last speed (words.js); line()
// is what its row's line is read with (why the queue waits, the forecast),
// so the pane says what the row says.
export function createDownloadPane(app, { act, steady, line = () => ({}) }) {
  const pane = createPane({ label: 'The download' });
  pane.el.classList.add('download-pane');
  const pic = h('span', { class: 'download-pane-picture' });
  const kind = h('p', { class: 'download-pane-kind' });
  const pct = h('span', { class: 'download-pane-pct' });
  const amount = h('span', { class: 'download-pane-amount' });
  const bar = progress({ label: 'How far it has got', wide: true });
  const left = h('p', { class: 'download-pane-left' });
  const map = partsMap();
  const partsLine = h('p', { class: 'download-pane-words' });
  const steps = road({ label: 'Its steps' });
  const foot = h('div', { class: 'download-pane-foot' });
  const figures = h('div', { class: 'download-pane-figures' }, pct, amount);
  const how = h('div', { class: 'download-pane-how' }, figures, bar.el, left);
  const parts = section('parts', 'Parts', map.el, partsLine);
  pane.el.insertBefore(pic, pane.el.firstChild);
  pane.body.append(
    kind,
    how,
    parts,
    section('steps', 'Steps', steps.el),
    foot);
  pane.el.addEventListener('click', (ev) => {
    const b = ev.target.closest('[data-act]');
    if (b && shownId !== null && b.getAttribute('aria-disabled') !== 'true') act(b.dataset.act, shownId, b);
  });

  let shownId = null;
  let detail = null; // the last read's answer, for shownId
  let readNo = 0;
  let readAs = ''; // the state the last read was asked in
  const pace = paced(1000);

  async function read() {
    const id = shownId;
    const n = ++readNo;
    readAs = current()?.state ?? '';
    try {
      const det = await app.api.get(`/api/downloads/${id}`);
      if (n !== readNo || id !== shownId) return;
      detail = det;
      draw();
    } catch {
      // The next read, or the next change, tries again.
    }
  }
  const timer = setInterval(() => {
    const d = current();
    if (d?.state === 'downloading' && pane.el.checkVisibility?.() !== false) read();
  }, READ_EVERY);

  const current = () => app.stores.downloads.get().find((x) => x.id === shownId) ?? null;

  let footKey = '';
  function drawFoot(d) {
    const done = d.state === 'done';
    const g = groupOf(d);
    const first = done ? { label: 'Open', act: 'open', icon: '' }
      : g === 'paused' ? { label: 'Resume', act: 'resume', icon: 'resume' }
        : g === 'needs' ? (d.state === 'needs_you' ? { label: 'Choose a folder…', act: 'choose', icon: 'folder' } : { label: 'Try again', act: 'retry', icon: 'retry' })
          : { label: 'Pause', act: 'pause', icon: 'pause' };
    const key = `${first.act}|${done}|${d.source}`;
    if (key === footKey) return;
    footKey = key;
    // A button pressed that becomes another (Pause, then Resume) hands focus
    // to the one in its place, never to the page.
    const at = [...foot.children].indexOf(document.activeElement);
    const parts = [button(first.label, { kind: 'chosen', icon: first.icon, 'data-act': first.act })];
    if (done) {
      parts.push(iconButton('folder', 'Show in folder', { class: 'download-pane-icon', 'data-act': 'reveal' }), h('span', { class: 'download-pane-gap' }),
        button('Remove from the list', { kind: 'ghost', 'data-act': 'remove', 'data-tip': 'The file stays' }));
    } else {
      if (d.source !== 'direct') parts.push(iconButton('external', `Open its page on ${siteOf(d)}`, { class: 'download-pane-icon', 'data-act': 'page' }));
      parts.push(h('span', { class: 'download-pane-gap' }),
        button('Cancel', { kind: 'ghost', class: 'download-pane-cancel', 'data-act': 'cancel', 'aria-label': `Cancel ${nameOf(d)}…` }));
    }
    foot.replaceChildren(...parts);
    if (at >= 0) foot.querySelectorAll('button')[Math.min(at, foot.querySelectorAll('button').length - 1)]?.focus();
  }

  // drawTitle names the download on up to two lines (design.md,
  // "Downloads"): a title cut at its end past them; a file's name (a direct
  // link's title is its file's) cut in the middle to what two lines hold,
  // its end and extension kept, whole in its tooltip and to a screen
  // reader. The two lines' room is the title's width, heard from its
  // observer, twice, less a glyph that a line broken anywhere may leave
  // empty at its end; the name is measured in the title's own font. Its
  // extension is never broken, so a second line starts with it rather
  // than its last letter.
  const titleEl = pane.el.querySelector('.pane-title');
  const pen = document.createElement('canvas').getContext('2d');
  let titleW = 0;
  function drawTitle(d) {
    const name = nameOf(d);
    const file = name === d.file;
    const key = `${file}|${name}|${titleW}`;
    if (titleEl.dataset.key === key) return;
    titleEl.dataset.key = key;
    titleEl.classList.toggle('is-file', file);
    if (!file) {
      pane.setTitle(name);
      delete titleEl.dataset.tip;
      return;
    }
    let shown = name;
    if (titleW) {
      // From its parts: the font shorthand reads empty while figures are
      // tabular, as they are everywhere; a pen has no tabular figures, so
      // each digit is measured as a 0, as wide as each of them.
      const style = getComputedStyle(titleEl);
      pen.font = `${style.fontStyle} ${style.fontWeight} ${style.fontSize} ${style.fontFamily}`;
      pen.letterSpacing = style.letterSpacing;
      const width = (s) => pen.measureText(s.replace(/[0-9]/g, '0')).width;
      shown = cutToFit(name, 2 * titleW - width('W'), width);
    }
    const dot = shown.lastIndexOf('.');
    const ext = dot > 0 && shown.length - dot <= EXT ? shown.slice(dot) : '';
    titleEl.replaceChildren(h('span', { class: 'visually-hidden' }, name),
      h('span', { 'aria-hidden': 'true' }, shown.slice(0, shown.length - ext.length), h('wbr'), h('span', { class: 'download-pane-ext' }, ext)));
    if (shown === name) delete titleEl.dataset.tip;
    else titleEl.dataset.tip = name;
  }
  // Cut again when the title's width changes, and once its font is in.
  const again = () => {
    const d = current();
    if (d) drawTitle(d);
  };
  const sizedTitle = new ResizeObserver(([en]) => {
    if (!en.contentRect.width || en.contentRect.width === titleW) return;
    titleW = en.contentRect.width;
    again();
  });
  sizedTitle.observe(titleEl);
  document.fonts?.ready.then(() => {
    titleEl.dataset.key = '';
    again();
  });

  function draw() {
    const raw = current();
    const d = raw && steady ? steady.of(raw) : raw;
    pane.el.hidden = !d;
    if (!d) return;
    if (d.state !== readAs) read();
    drawTitle(d);
    pane.el.setAttribute('aria-label', nameOf(d));
    if (pic.dataset.kind !== d.kind) {
      pic.dataset.kind = d.kind ?? '';
      pic.replaceChildren(thumb({ kind: d.kind }));
    }
    setText(kind, kindLine(d, app.stores.kinds.get()));
    const p = percentOf(d);
    const g = groupOf(d);
    // Before its first byte there is nothing to measure: no figures, no
    // bar, no parts; its state's line says why it hasn't started.
    const started = d.state === 'done' || d.doneBytes > 0;
    figures.hidden = !started;
    bar.el.hidden = !started;
    how.classList.toggle('is-unstarted', !started);
    setText(pct, d.state === 'done' ? '100%' : p === null ? bytes(d.doneBytes) : `${p}%`);
    setText(amount, d.size > 0 ? ofWords(d.state === 'done' ? d.size : Math.min(d.doneBytes, d.size), d.size) : '');
    bar.set(d.state === 'done' ? 1 : (p ?? 0) / 100);
    // While bytes flow its bar's sheen runs, and its parts on their way
    // breathe while it runs (motion.css).
    bar.el.classList.toggle('is-flowing', g === 'downloading' && d.speed > 0);
    map.el.classList.toggle('is-running', g === 'downloading');
    // The speed and time left at most once a second, as a pair, speed at
    // the left and time left at the right; another state's line at once.
    const words = g === 'downloading' ? leftWords(d) : g ? lineOf(d, g, { ...line(), roots: app.stores.roots.get() ?? [] }) : [];
    left.classList.toggle('is-running', g === 'downloading');
    left.hidden = !words.length;
    pace(left, `${d.id}:${g}`, () => setFacts(left, words));
    const det = detail?.id === d.id ? detail : null;
    const chunks = det?.chunks ?? [];
    map.set(chunks);
    map.el.hidden = !chunks.length;
    if (chunks.length) {
      // Its parts in words are its name and its tooltip, not a line.
      const name = partsName(det);
      map.el.setAttribute('aria-label', name);
      map.el.dataset.tip = name;
    }
    const whole = partsWords(d, det);
    setText(partsLine, whole);
    partsLine.hidden = !whole;
    parts.hidden = !started || (!chunks.length && !whole);
    steps.set(stepsOf(d, { roots: app.stores.roots.get() ?? [] }));
    drawFoot(d);
  }

  return {
    el: pane.el,
    sheet: pane.sheet,
    // show shows download id, read at once.
    show(id) {
      if (id === shownId) return;
      shownId = id;
      detail = null;
      footKey = '';
      readAs = ''; // drawn, it is read
      draw();
    },
    shown: () => shownId,
    redraw: draw,
    destroy() {
      clearInterval(timer);
      pace.cancel();
      sizedTitle.disconnect();
    },
  };
}
