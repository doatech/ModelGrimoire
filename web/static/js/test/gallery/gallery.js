// The component gallery (docs/frontend.md, "The gallery"): a section per
// board, built from the real components with fixed data, so it draws what
// the app draws. #<board> shows one board alone.
//
// A component's samples in its states share data-states-of, so
// TestNothingChangesSize can compare their boxes; a pseudo-class state
// (hover, pressed, focused) is marked data-force on the element that takes
// it, and forced over the DevTools protocol. In a browser by hand those
// samples show at rest unless hovered.

import { h } from '../../core/dom.js';
import { controlsBoard } from './controls.js';
import { feedbackBoard } from './feedback.js';
import { iconsBoard } from './icons.js';
import { layersBoard } from './layers.js';
import { listsBoard } from './lists.js';
import { modelBoard } from './model.js';
import { statesBoard } from './states.js';

const boards = [statesBoard, controlsBoard, listsBoard, modelBoard, layersBoard, feedbackBoard, iconsBoard];

// group is one of a board's groups: a title, a note, and its samples as
// tiles, each a label under what it shows.
export function group(title, note, samples) {
  return h('section', { class: 'gallery-group' },
    h('h2', null, title),
    note ? h('p', { class: 'gallery-note' }, note) : null,
    h('div', { class: 'gallery-tiles' }, samples.map(({ label, show }) =>
      h('figure', { class: 'gallery-tile' }, h('div', { class: 'gallery-sample' }, show), h('figcaption', { class: 'mono' }, label)))));
}

// force marks the element a pseudo-class state is forced on.
export function force(el, state, on = el) {
  if (state) on.dataset.force = state;
  return el;
}

// states lays a component's states out as the States board does: a column
// per state, a line per kind, each line one component in its states.
//   columns: [{label, force, apart, ...}]: the states, left to right; one
//   apart adds what the others haven't (a reason under a field), so it
//   isn't compared with them
//   lines: [{label, make(column) → element}]
export function states(title, note, { columns, lines, wide = false }) {
  const grid = h('div', { class: ['gallery-states', wide && 'is-wide'] });
  grid.style.setProperty('--columns', String(columns.length));
  grid.append(h('div'), ...columns.map((c) => h('div', { class: 'gallery-colhead' }, c.label)));
  for (const line of lines) {
    const row = h('div', { class: 'gallery-line', dataset: { statesOf: `${title} · ${line.label}` } }, h('div', { class: 'gallery-linehead' }, line.label));
    for (const c of columns) {
      const made = line.make(c);
      if (made && c.force && !made.querySelector('[data-force]') && !made.dataset.force) made.dataset.force = c.force;
      row.append(h('div', { class: 'gallery-sample', dataset: { state: c.label, ...(c.apart ? { apart: '' } : {}) } }, made ?? '–'));
    }
    grid.append(row);
  }
  return section(title, note, grid);
}

// stack is samples a line each, for what is wide (rows, messages); lines
// with the same of are one component's states.
//   lines: [{label, of, force, own, shared, make() → element}]; own: the
//   words follow the state, so only the sample's own box is compared;
//   shared: the state puts a part of its own in another's place (a row's
//   line by a mark), so the boxes it shares with the first are compared
export function stack(title, note, lines) {
  const out = h('div', { class: 'gallery-stack' });
  const ofs = new Map();
  for (const line of lines) {
    let into = out;
    if (line.of) {
      into = ofs.get(line.of);
      if (!into) {
        into = h('div', { class: 'gallery-of', dataset: { statesOf: `${title} · ${line.of}` } });
        ofs.set(line.of, into);
        out.append(into);
      }
    }
    const made = line.make();
    if (line.force && !made.querySelector('[data-force]') && !made.dataset.force) made.dataset.force = line.force;
    into.append(h('div', { class: 'gallery-stackline' },
      h('div', { class: 'gallery-linehead' }, line.label),
      h('div', { class: 'gallery-sample is-wide', dataset: { state: line.label, ...(line.own ? { box: 'own' } : line.shared ? { box: 'shared' } : {}) } }, made)));
  }
  return section(title, note, out);
}

// free is a composition shown as it is: a panel, a dialog.
export function free(title, note, ...els) {
  return section(title, note, h('div', { class: 'gallery-free' }, els));
}

const section = (title, note, body) => h('section', { class: 'gallery-group' },
  h('h2', null, title),
  note ? h('p', { class: 'gallery-note' }, note) : null,
  body);

function show() {
  const only = location.hash.slice(1);
  document.body.replaceChildren(...boards
    .filter((b) => !only || b.id === only)
    .map((b) => h('article', { class: 'gallery-board', id: b.id }, h('h1', null, b.title), h('p', { class: 'gallery-note' }, b.intro), ...b.groups())));
  document.body.dataset.ready = 'true';
}

addEventListener('hashchange', show);
show();
