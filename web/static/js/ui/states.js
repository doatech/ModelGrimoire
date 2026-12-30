// The state shapes (docs/design.md, "Colour": every state has a shape, so it
// reads without colour), each as the States board draws it on a 14 grid. The
// colour is state.css's, by the state's class; the words beside a shape say
// the state, so the shape is hidden from screen readers.

import { h, svg } from '../core/dom.js';

const C = 7; // the grid's centre
const SECTOR = 3.6; // the radius of a working circle's fill

const ring = (attrs = {}) => svg('circle', { cx: C, cy: C, r: 5.5, fill: 'none', stroke: 'currentColor', 'stroke-width': 1.5, ...attrs });
const dot = (r) => svg('circle', { cx: C, cy: C, r, fill: 'currentColor' });

// sectorPath is the working circle's fill as far as fraction (0 to 1) has
// got, clockwise from the top: "" for none, a whole disc for all.
export function sectorPath(fraction) {
  const f = Math.min(Math.max(Number(fraction) || 0, 0), 1);
  if (f === 0) return '';
  if (f === 1) return `M${C} ${C - SECTOR}a${SECTOR} ${SECTOR} 0 1 1 0 ${2 * SECTOR}a${SECTOR} ${SECTOR} 0 1 1 0 ${-2 * SECTOR}Z`;
  const a = 2 * Math.PI * f;
  const x = round(C + SECTOR * Math.sin(a));
  const y = round(C - SECTOR * Math.cos(a));
  return `M${C} ${C}V${C - SECTOR}A${SECTOR} ${SECTOR} 0 ${f > 0.5 ? 1 : 0} 1 ${x} ${y}Z`;
}

const round = (n) => Math.round(n * 100) / 100;

// What each state draws. Working fills as far as it has got; with no end
// known it shows the board's third and turns (state.css). Checking is the
// nearly full circle in done's colour; a step not reached yet is a faint
// dashed ring.
const SHAPES = {
  working: (fraction) => [ring(), svg('path', { class: 'state-fill', d: fraction === undefined ? 'M7 7V3.4A3.6 3.6 0 0 1 10.2 8.7Z' : sectorPath(fraction), fill: 'currentColor' })],
  checking: () => [ring(), svg('path', { class: 'state-fill', d: sectorPath(0.75), fill: 'currentColor' })],
  done: () => [dot(6.2), svg('path', { class: 'state-tick', d: 'M4.4 7.2l1.8 1.8 3.4-3.8', fill: 'none', stroke: 'currentColor', 'stroke-width': 1.6, 'stroke-linecap': 'round', 'stroke-linejoin': 'round' })],
  'needs-you': () => [ring(), svg('path', { d: 'M7 4v3.4M7 9.6v.2', stroke: 'currentColor', 'stroke-width': 1.6, 'stroke-linecap': 'round' })],
  waiting: () => [ring({ 'stroke-dasharray': '2 2.3' })],
  todo: () => [ring({ 'stroke-dasharray': '2 2.3' })],
  paused: () => [
    svg('rect', { x: 3.5, y: 3, width: 2.4, height: 8, rx: 0.8, fill: 'currentColor' }),
    svg('rect', { x: 8.1, y: 3, width: 2.4, height: 8, rx: 0.8, fill: 'currentColor' }),
  ],
  new: () => [dot(4)],
  deletes: () => [dot(4)],
  selected: () => [
    svg('rect', { width: 14, height: 14, rx: 4, fill: 'currentColor' }),
    svg('path', { class: 'state-tick', d: 'M3.6 7.4l2.3 2.2 4.5-5.2', fill: 'none', stroke: 'currentColor', 'stroke-width': 1.2, 'stroke-linecap': 'round', 'stroke-linejoin': 'round' }),
  ],
};

export const stateNames = Object.keys(SHAPES);

// stateShape draws a state at 14 (or size). Working takes how far it has
// got, 0 to 1; left out, no end is known and the circle turns.
export function stateShape(state, { fraction, size = 14 } = {}) {
  const draw = SHAPES[state];
  if (!draw) throw new Error(`no state "${state}"`);
  const turning = state === 'working' && fraction === undefined;
  return svg('svg', { class: ['state', `state-${state}`, turning && 'is-turning'], width: size, height: size, viewBox: '0 0 14 14', 'aria-hidden': 'true' }, draw(fraction));
}

// fillTo moves a working circle on to fraction without drawing it again.
export function fillTo(shape, fraction) {
  shape.classList.remove('is-turning');
  shape.querySelector('.state-fill').setAttribute('d', sectorPath(fraction));
}

// stateMark is a state's shape with its words beside it, which say the
// state: the shape alone is hidden from screen readers.
export function stateMark(state, words, { fraction } = {}) {
  return h('span', { class: 'mark' }, stateShape(state, { fraction }), h('span', { class: 'mark-words' }, words));
}
