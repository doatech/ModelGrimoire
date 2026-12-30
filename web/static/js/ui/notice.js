// Notices (docs/design.md, "The frame", Notices): what needs saying inside a
// page, never across a place. A strip with a state's dot, the lead in
// --weight-medium and the rest after it in --muted, 8 apart with no dot, on
// one line, then its buttons (a ghost, then a pill). One at most on a page; it goes when it is answered.

import { h } from '../core/dom.js';
import { button } from './button.js';

const STATES = new Set(['new', 'needs-you', 'done', 'working', '']);

// notice({state, lead, rest, actions: [{label, kind, tip, run}]}) answers
// its element; a button's tip is its tooltip. state colours the dot ('' for none of the states: a quiet one);
// the words say what it is, so the dot is hidden from screen readers.
export function notice({ state = '', lead, rest = '', actions = [] }) {
  if (!STATES.has(state)) throw new Error(`notice: no state "${state}"`);
  return h('div', { class: 'notice', role: 'status' },
    h('span', { class: ['notice-dot', state && `is-${state}`], 'aria-hidden': 'true' }),
    h('p', { class: 'notice-words selectable' }, h('span', { class: 'notice-lead' }, lead), rest ? h('span', { class: 'notice-rest' }, ` ${rest}`) : null),
    ...actions.map((a) => button(a.label, { kind: a.kind ?? 'ghost', onclick: a.run, disabled: a.disabled, why: a.why, 'data-tip': a.tip || null })));
}
