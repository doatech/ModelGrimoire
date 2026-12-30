// Tidy up's rows (docs/design.md, "Tidy up"), drawn into the elements the
// one list keeps, on the one row style (.row, ui/rows.js's group head):
// what a row shows comes from its item and the place's state, never from
// what its element held before. A row's own controls carry data-act for the
// place's one handler on the list. A name, cut short where the row has no
// room, is shown whole in its tooltip.

import { h } from '../../core/dom.js';
import { bytes } from '../../core/format.js';
import { icon, kindIcon } from '../../ui/icons.js';
import { drawHead, facts, tipWhenCut } from '../../ui/rows.js';
import { stateMark, stateShape } from '../../ui/states.js';
import { tickBox } from '../../ui/switch.js';
import { tag } from '../../ui/tag.js';
import { REASONS, fixLabel, fixTone, goneWords, itemLine, unidentifiedLine, updateLine } from './words.js';

// A small button in a row: a pill, or a ghost; its words, and data-act.
const small = (label, act, { ghost = false, tab = -1, ...props } = {}) =>
  h('button', { type: 'button', class: ['button', ghost ? 'button-ghost' : 'button-pill', 'button-small', 'tidy-act'], 'data-act': act, tabindex: String(tab), ...props }, label);

// picture is a row's 28 square: the model's first picture, its kind's
// shape while it has none, covered when it is adult and pictures are
// covered; a leftover's file icon.
function picture(it, pics) {
  const m = it.model;
  if (!m) return h('span', { class: 'picture tidy-tile', 'aria-hidden': 'true' }, icon('file', 14));
  const covered = m.adult && pics.cover;
  const src = covered ? '' : pics.url(m);
  const el = h('span', { class: ['picture', covered && 'is-covered'], 'aria-hidden': 'true' });
  if (src) el.append(h('img', { src, alt: '', decoding: 'async', draggable: 'false' }));
  else if (!covered) el.append(kindIcon(m.kind, 14));
  return el;
}

// FILE_END is how much of a file's name its middle cut keeps whole at its
// end: the extension and a word.
const FILE_END = 16;

// fileName is a file's name, cut in the middle where the row has no room
// (design.md, "Formats"): its start takes the ellipsis, its end stays, so
// names that start alike still tell apart. Whole code points each.
function fileName(name) {
  const cs = [...name];
  const at = Math.max(0, cs.length - FILE_END);
  return [h('span', { class: 'tidy-file-start' }, cs.slice(0, at).join('')), h('span', { class: 'tidy-file-end' }, cs.slice(at).join(''))];
}

// tipCutNames has a focused row show its name, or its sentence, whole in its
// tooltip where it is cut short, as the pointer on it does.
export const tipCutNames = (scroller) => tipWhenCut(scroller, '.row', '.row-name, .tidy-sentence, .tidy-part-name');

// drawGroupHead draws a group head: the reason's title, its count, and what
// its items have in common.
export function drawGroupHead(el, row) {
  const r = REASONS[row.reason] ?? { title: row.reason, line: '' };
  drawHead(el, { title: r.title, count: row.count, line: r.line });
  el.removeAttribute('tabindex');
}

// drawLoading is a row not read yet: its place kept, nothing in it.
export function drawLoading(el) {
  el.className = 'row tidy-row is-reading';
  el.removeAttribute('aria-selected');
  el.replaceChildren(h('span', { class: 'picture', 'aria-hidden': 'true' }), h('span', { class: 'row-placeholder row-placeholder-short', 'aria-hidden': 'true' }), h('span', { class: 'row-line' }), h('span', { class: 'row-placeholder', 'aria-hidden': 'true' }));
}

// drawPickRow draws a row of a list that is picked and planned (Free up
// space, Missing files, Leftovers): its box, picture, name, why and where,
// size, and its fix select: the fix a pick would give it in --text-3, so
// the column says what picking does, then once picked the fix it takes in
// its operation's colour. st: {picked, fix, locked}.
export function drawPickRow(el, it, st, { roots = [], pics }) {
  el.className = ['row', 'tidy-row', st.picked && 'is-picked', st.locked && 'is-locked'].filter(Boolean).join(' ');
  el.setAttribute('aria-selected', String(Boolean(st.picked)));
  el.dataset.id = String(it.id);
  const name = it.model?.name || it.name;
  const box = tickBox({ checked: st.picked, label: name, disabled: st.locked, class: 'row-box' });
  box.input.tabIndex = -1; // the row is the stop; Space picks it
  // st.fix is what a pick would give, a fix chosen by hand kept once unpicked.
  const shown = st.fix ?? it.fixes?.[0] ?? '';
  const fix = h('button', {
    type: 'button',
    class: ['button', 'button-pill', 'button-small', 'tidy-fix', st.picked && shown && `is-${fixTone(shown)}`],
    'data-act': 'fix',
    'aria-haspopup': 'menu',
    'aria-expanded': 'false',
    'aria-label': st.picked ? `Fix for ${name}: ${fixLabel(shown)}` : `Fix for ${name}: not picked, ${fixLabel(shown)} if picked`,
    'aria-disabled': st.locked ? 'true' : null,
    tabindex: '-1',
  }, h('span', { class: 'select-value' }, fixLabel(shown)), icon('chevronDown'));
  const file = !it.model; // a leftover: a file's name, in mono
  el.replaceChildren(
    box.el,
    picture(it, pics),
    h('span', { class: ['row-name', file && 'is-mono is-file'], 'data-tip': name }, file ? fileName(name) : name),
    h('span', { class: 'row-line' }, facts(itemLine(it, roots))),
    h('span', { class: 'row-size' }, it.frees > 0 ? bytes(it.frees) : it.model ? bytes(it.model.size) : ''),
    fix,
  );
}

// drawUpdateRow draws an Updates row: a newer version is out (its picture,
// name, the version here as a plain tag, the new one with the new dot, how
// much it is used, its size, Skip and Download), or a model that can't be
// checked, in a sentence with Show. st: {sent}.
export function drawUpdateRow(el, it, st, { roots = [], pics }) {
  el.className = 'row tidy-row tidy-update';
  el.removeAttribute('aria-selected');
  el.dataset.id = String(it.id);
  const tab = -1; // the list sets it while the row is focused
  const name = it.model?.name || it.name;
  if (it.reason === 'gone') {
    el.replaceChildren(
      h('span', { class: 'tidy-lead', 'aria-hidden': 'true' }, stateShape('needs-you')),
      h('span', { class: 'tidy-sentence', 'data-tip': goneWords(it) }, goneWords(it)),
      small('Show', 'show', { tab, 'aria-label': `Show ${name}` }),
    );
    return;
  }
  const here = it.model?.version || '';
  const sent = st.sent;
  el.replaceChildren(
    picture(it, pics),
    h('span', { class: 'row-name', 'data-tip': name }, name),
    ...(here ? [h('span', { class: 'tag tidy-version' }, here)] : []),
    h('span', { class: 'tidy-arrow', 'aria-hidden': 'true' }, icon('arrowRight')),
    tag(it.newer || 'Newer file', { state: 'new' }),
    h('span', { class: 'row-line' }, facts(updateLine(it, roots))),
    h('span', { class: 'row-size' }, it.model ? bytes(it.model.size) : ''),
    small('Skip', 'skip', { ghost: true, tab, 'aria-label': `Skip ${it.newer || 'the newer file'} of ${name}`, 'aria-disabled': sent ? 'true' : null }),
    small(sent === 'update' ? 'Queued' : 'Download', 'update', { tab, 'aria-label': `Download ${it.newer || 'the newer file'} of ${name}`, 'aria-disabled': sent ? 'true' : null }),
  );
}

// drawUnidentifiedRow draws an Unidentified row: its kind's shape on a tile,
// the file's name in mono, what a look-up found and where it is, its size, then
// its actions: See the pages, From a link… or Identify, and Ignore.
// st: {busy, asking, now}: Identify can't be pressed while the file is
// looked up, and is busy while this row asked for it; the file in hand says
// so in its line's place.
export function drawUnidentifiedRow(el, it, st, { roots = [], kindLabel = '' }) {
  el.className = 'row tidy-row tidy-unidentified';
  el.removeAttribute('aria-selected');
  el.dataset.id = String(it.id);
  const tab = -1; // the list sets it while the row is focused
  const n = it.pages?.length ?? 0;
  const main = it.reason === 'pages' && n
    ? small(`See the ${n === 1 ? 'page' : `${n} pages`}`, 'pages', { tab })
    : it.reason === 'unchecked'
      ? small('Identify', 'identify', { tab, 'aria-label': `Identify ${it.name}`, 'aria-disabled': st.busy ? 'true' : null, 'aria-busy': st.asking ? 'true' : null })
      : small('From a link…', 'link', { tab, 'aria-label': `Identify ${it.name} from a link` });
  el.replaceChildren(
    h('span', { class: 'picture tidy-tile', 'aria-hidden': 'true' }, kindIcon(it.model?.kind, 14)),
    h('span', { class: 'row-name is-mono is-file', 'data-tip': it.name }, fileName(it.name)),
    // The tile shows the kind; its name is said to a screen reader.
    kindLabel ? h('span', { class: 'visually-hidden' }, kindLabel) : null,
    h('span', { class: 'row-line' }, st.now ? stateMark('working', 'Identifying…') : facts(unidentifiedLine(it, roots))),
    h('span', { class: 'row-size' }, it.model ? bytes(it.model.size) : ''),
    ...(it.reason === 'unchecked' ? [] : [small('Ignore', 'keep', { ghost: true, tab, 'aria-label': `Ignore ${it.name}` })]),
    main,
  );
}
