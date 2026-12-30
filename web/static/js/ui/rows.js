// One row style (docs/frontend.md, "Rendering"; docs/design.md, "The
// frame", Rows): the group head and the row every list draws, into the
// element the virtual list gives it. A list adds its own class for its
// parts; what a row shows comes from its item and the place's state, never
// from what its element held before, as the list draws another row on it
// when rows above it come or go.

import { h } from '../core/dom.js';
import { iconButton } from './button.js';
import { icon } from './icons.js';
import { stateShape } from './states.js';
import { tickBox } from './switch.js';

// tipWhenCut has a row that takes focus (rows, a selector) show its name
// (names, the first in it) whole in its tooltip where the name is cut short
// (design.md, "Components", tooltips): whether it is cut is known only as
// drawn, so it is asked as focus comes. The pointer finds the name's own.
export function tipWhenCut(scroller, rows, names) {
  scroller.addEventListener('focusin', (ev) => {
    const row = ev.target;
    if (!row.matches?.(rows)) return;
    const name = row.querySelector(names);
    // A file's name is cut in the middle: in its start, not as a whole.
    if (name && [name, ...name.children].some((x) => x.scrollWidth > x.clientWidth)) row.dataset.tip = name.textContent;
    else delete row.dataset.tip;
  });
  scroller.addEventListener('focusout', (ev) => {
    if (ev.target.matches?.(rows)) delete ev.target.dataset.tip;
  });
}

// facts makes a row's line of facts, each words of its own, 12 apart, with
// no dot to join them (design.md, "The frame", Rows): a part is its words,
// or {words, icon, cls} for one after its 14 icon (a folder's) or with a
// class of the list's own; an empty one is left out.
export function facts(parts) {
  return h('span', { class: 'row-facts' }, parts.filter((p) => (typeof p === 'string' ? p : p?.words)).map((p) => {
    const { words, icon: name = '', cls = '' } = typeof p === 'string' ? { words: p } : p;
    return h('span', { class: ['row-fact', cls] }, name ? icon(name, 14) : null, h('span', { class: 'row-fact-words' }, words));
  }));
}

// setFacts puts a line of facts in el, touching it only when they change.
export function setFacts(el, parts) {
  const key = JSON.stringify(parts);
  if (el._facts === key) return;
  el._facts = key;
  el.replaceChildren(facts(parts));
}

// drawHead makes el a group head: a state's shape where the group is a
// state, its title, its count, and what the group has in common at its
// right.
export function drawHead(el, { title, count = null, state = '', line = '' }) {
  el.className = 'group-head';
  el.removeAttribute('aria-selected');
  el.replaceChildren(...[
    state ? stateShape(state) : null,
    h('span', { class: 'group-title' }, title),
    count === null ? null : h('span', { class: 'group-count' }, count),
    line ? h('span', { class: 'group-line' }, line) : null,
  ].filter(Boolean));
}

// drawRow makes el a row:
//   box: whether rows are being selected (a 24 box before the picture)
//   selecting: the same, where the list draws the box itself (the
//     Library's, in the picture square): each row says whether it is selected
//   selected: in the selection; picked: picked in Tidy up
//   picture: the 28 square (pictures.js's thumb)
//   name, fav (a small filled star after it), line (what it is, in --muted)
//   buttons: [{icon, label, pressed}] shown under the pointer or with focus
//     in the row, where Tab goes on into them; each has data-act set to its
//     icon's name for the place's handler
//   tags: tag elements; size, date: the numbers' fixed columns
//   reading: still being read (its name a file's, placeholder bars)
//   cls: the list's own class (.library-row, .download-row)
export function drawRow(el, { box = false, selecting = box, selected = false, picked = false, picture = null, name, fav = false, line = '', buttons = [], tags = [], size = null, date = null, reading = false, dimmed = false, compact = false, menu = false, cls = '' }) {
  el.className = ['row', cls, compact && 'row-compact', picked && 'is-picked', reading && 'is-reading', dimmed && 'is-dimmed', menu && 'is-menu'].filter(Boolean).join(' ');
  if (selecting || selected) el.setAttribute('aria-selected', String(selected));
  else el.removeAttribute('aria-selected');
  const parts = [];
  if (box) {
    const b = tickBox({ checked: selected, label: name, class: 'row-box' });
    b.input.tabIndex = -1; // the row is the stop; Space ticks it
    parts.push(b.el);
  }
  if (picture) parts.push(picture);
  parts.push(h('span', { class: 'row-name' }, name));
  if (fav) parts.push(h('span', { class: 'row-fav' }, icon('starOn', 12)));
  parts.push(h('span', { class: 'row-line' }, line));
  if (buttons.length) {
    parts.push(h('span', { class: 'row-buttons' }, buttons.map((b) =>
      iconButton(b.icon, b.label, { 'data-act': b.icon, 'aria-pressed': b.pressed === undefined ? null : String(b.pressed) }))));
  }
  if (reading) {
    parts.push(h('span', { class: 'row-placeholder row-placeholder-short', 'aria-hidden': 'true' }), h('span', { class: 'row-placeholder', 'aria-hidden': 'true' }));
  } else {
    parts.push(...tags);
    if (size !== null) parts.push(h('span', { class: 'row-size' }, size));
    if (date !== null) parts.push(h('span', { class: 'row-date' }, date));
  }
  el.replaceChildren(...parts);
}
