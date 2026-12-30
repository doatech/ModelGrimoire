// Settings' page, groups and rows (docs/design.md, "Settings"; the Settings
// and SettingsDownloads boards), which first run draws its steps from too.
// A page is its title at --type-title (first run's steps add a line under
// it), then its groups 24 apart: a 28 label in --muted over a box on --box, its rows 16 in
// and a --line-soft between them. A row is its name at --weight-medium over
// a hint in --muted, its control at the right, and under it, when there is
// one, why its value wasn't used (--danger) or that another change crossed
// it (--text-3).

import { h, setText } from '../../core/dom.js';
import { icon } from '../../ui/icons.js';
import { stateShape } from '../../ui/states.js';

let ids = 0;

// settingsPage({title, line}) answers {el, notice, titleEl, lineEl, body}:
// notice is where the page's one notice goes, body takes its groups.
export function settingsPage({ title, line = '' }) {
  const titleEl = h('h2', { class: 'settings-title' }, title);
  const lineEl = h('p', { class: 'settings-line', hidden: !line }, line);
  const notice = h('div', { class: 'settings-notice' });
  const body = h('div', { class: 'settings-groups' });
  const el = h('div', { class: 'settings-page' }, notice, titleEl, lineEl, body);
  return { el, notice, titleEl, lineEl, body };
}

// group(label, rows, {hint, foot}) is a labelled box of rows; foot is a row
// that adds (addButton), across the box's foot. It answers {el, box, label,
// set(rows)}: set puts other rows in, in order, keeping those kept.
export function group(label, rows = [], { hint = '', foot = null, cls = '' } = {}) {
  const id = `settings-group-${++ids}`;
  const labelEl = label ? h('h3', { class: 'settings-group-label', id }, label) : null;
  const hintEl = hint?.length ? h('p', { class: 'settings-group-hint' }, hint) : null;
  const box = h('div', { class: 'settings-box', role: 'group', 'aria-labelledby': label ? id : null });
  const el = h('section', { class: ['settings-group', cls] }, labelEl, hintEl, box);
  const set = (next) => {
    const want = [...next.map((r) => r.el ?? r), ...(foot ? [foot] : [])];
    // Only what comes or goes is touched, so a control keeps its focus: what
    // goes is taken out first, so a row kept is never moved past it.
    for (const node of [...box.children]) if (!want.includes(node)) node.remove();
    // A node moved loses the focus in it, so the row holding focus stays put
    // and the others are put round it (a folder moved up).
    const at = want.findIndex((node) => node.parentNode === box && node.contains(document.activeElement));
    if (at < 0) {
      want.forEach((node, i) => {
        if (box.children[i] !== node) box.insertBefore(node, box.children[i] ?? null);
      });
      return;
    }
    for (let i = at - 1, ref = want[at]; i >= 0; ref = want[i--]) if (want[i].nextSibling !== ref) box.insertBefore(want[i], ref);
    for (let i = at + 1, ref = want[at]; i < want.length; ref = want[i++]) if (ref.nextSibling !== want[i]) box.insertBefore(want[i], ref.nextSibling);
  };
  set(rows);
  return { el, box, label: labelEl, set };
}

// row({name, hint, end, cls}) is a setting's row. end is its controls, at
// the right; more is a line under the words (Download hours' From and To).
// It answers {el, nameEl, hintEl, end, more, reason, crossed, say(text),
// cross(text), hint(text)}.
export function row({ name = '', hint = '', end = [], more = null, lead = null, mono = false, cls = '' } = {}) {
  const id = `settings-row-${++ids}`;
  const nameEl = h('span', { class: ['settings-row-name', mono && 'mono'], id: `${id}-name` }, name);
  const hintEl = h('span', { class: 'settings-row-hint', id: `${id}-hint`, hidden: !hint }, hint);
  const endEl = h('div', { class: 'settings-row-end' }, ...[end].flat().filter(Boolean));
  const moreEl = more ? h('div', { class: 'settings-row-more' }, more) : null;
  const reason = h('p', { class: 'field-reason settings-reason selectable', id: `${id}-reason`, hidden: true }, stateShape('needs-you', { size: 12 }), h('span'));
  const crossed = h('p', { class: 'settings-crossed', id: `${id}-crossed`, role: 'status', hidden: true });
  const el = h('div', { class: ['settings-row', cls], 'data-row': id },
    lead, h('div', { class: 'settings-row-words' }, nameEl, hintEl), endEl, moreEl, reason, crossed);
  const r = {
    el,
    id,
    nameEl,
    hintEl,
    end: endEl,
    more: moreEl,
    reason,
    crossed,
    // say shows why a value wasn't used, under the row; '' clears it.
    say(text) {
      setText(r.reason.lastChild, text || '');
      r.reason.hidden = !text;
    },
    // cross says another change crossed this one's save; '' clears it.
    cross(text) {
      setText(crossed, text || '');
      crossed.hidden = !text;
    },
    hint(text) {
      setText(hintEl, text || '');
      hintEl.hidden = !text;
    },
    // describe has a control read the row's name, hint and lines.
    describe(control, { named = true } = {}) {
      if (named) control.setAttribute('aria-labelledby', nameEl.id);
      control.setAttribute('aria-describedby', [hintEl.id, r.reason.id, crossed.id].join(' '));
    },
  };
  return r;
}

// addButton is a row that adds, 44 across the box's foot with its + icon.
export function addButton(label, onclick) {
  const b = h('button', { type: 'button', class: 'settings-add' }, icon('plus', 16), label);
  b.addEventListener('click', onclick);
  return b;
}

// noneRow is a box's line when it holds nothing yet; focus waits on it when
// the box's last row goes.
export const noneRow = (words) => h('p', { class: 'settings-none', tabindex: '-1' }, words);

// well is a mono well on --field: a release's notes, the app's log.
export const well = (cls, label) => h('pre', { class: ['settings-well', 'mono', 'selectable', 'scrolls', cls], tabindex: '0', 'aria-label': label });

// pathLine is a folder's path on one line, cut in the middle: its start
// takes the ellipsis, its last two folders stay whole (at most PATH_END
// characters), and the whole path is its tooltip. The two parts' text
// together is the path.
export const PATH_END = 32;
export function pathLine(cls = '') {
  const start = h('span', { class: 'settings-path-start' });
  const end = h('span', { class: 'settings-path-end' });
  const el = h('span', { class: ['settings-path-cut', 'mono', 'selectable', cls] }, start, end);
  return {
    el,
    set(path) {
      const p = String(path ?? '');
      if (el.dataset.tip === p) return;
      el.dataset.tip = p;
      const [a, b] = pathParts(p);
      start.textContent = a;
      end.textContent = b;
    },
  };
}

// pathParts splits a path for its middle cut: ["D:\\Models\\", "ComfyUI\\models"].
export function pathParts(path) {
  const cs = [...path];
  const seps = cs.flatMap((c, i) => (c === '\\' || c === '/') && i < cs.length - 1 ? [i] : []);
  let at = seps.length >= 2 ? seps[seps.length - 2] + 1 : 0;
  at = Math.max(at, cs.length - PATH_END);
  return [cs.slice(0, at).join(''), cs.slice(at).join('')];
}

