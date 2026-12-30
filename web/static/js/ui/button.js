// Buttons (docs/design.md, "Components"): pills with words, an icon 6
// before them where they have one, and 28 icon buttons named by their
// tooltip. One that can't act now is aria-disabled, so it keeps its place in
// Tab order and its tooltip can say why; a click on it does nothing. One
// whose action a key does says so, and its tooltip shows the key.

import { KEYS } from '../core/actions.js';
import { h } from '../core/dom.js';
import { icon } from './icons.js';

const KINDS = new Set(['main', 'pill', 'ghost', 'danger', 'chosen']);

// Pause and Resume are drawn at 12, the grid they are drawn on, in a pill or
// an icon button alike (design.md, "Icons"; the Downloads board): at 14 or
// 16 their filled shapes outweigh the words and the line icons beside them.
const AT_GRID = new Set(['pause', 'resume']);
const sized = (name, size) => icon(name, AT_GRID.has(name) ? undefined : size);

// button(label, {kind, small, icon, disabled, why, onclick, ...props}):
// kind is main (one a screen), pill, ghost, danger (only where files are
// deleted) or chosen (Cancel, Try again).
export function button(label, { kind = 'pill', small = false, icon: name = '', disabled = false, why = '', onclick, class: cls, ...props } = {}) {
  if (!KINDS.has(kind)) throw new Error(`no button kind "${kind}"`);
  const el = h('button', { type: 'button', class: ['button', `button-${kind}`, small && 'button-small', cls], ...props },
    name ? sized(name, 14) : null, label);
  if (onclick) el.addEventListener('click', (ev) => {
    if (!isDisabled(el)) onclick(ev);
  });
  setDisabled(el, disabled, why);
  return el;
}

// swapButton([words, other], {icons, swapped, ...button's}): a button that
// says one of two things (Copy all, then Copied; Hide the prompt, Show the
// prompt), each with its icon where icons names two. Both are drawn in one
// cell, the one not said hidden, which also keeps it out of the button's
// name: it keeps its size as it changes (design.md, "Principles", 8).
// setSwapped(el, swapped) says the other.
export function swapButton([words, other], { icons = [], swapped = false, class: cls, ...props } = {}) {
  const el = button(null, { ...props, class: ['button-swap', swapped && 'is-swapped', cls].filter(Boolean).join(' ') });
  const side = (node, which) => {
    node.dataset.swap = which;
    return node;
  };
  el.append(...icons.map((name, i) => side(sized(name, 14), i ? 'other' : 'words')),
    h('span', { class: 'button-swap-words' }, side(h('span', null, words), 'words'), side(h('span', null, other), 'other')));
  return el;
}

export const setSwapped = (el, swapped) => el.classList.toggle('is-swapped', swapped);

// iconButton(name, label, {small, action, ...}): a 28 square (24 small)
// with its 16 icon; label is its name and its tooltip, action the id of the
// action it does, whose key (KEYS) it says.
export function iconButton(name, label, { small = false, disabled = false, why = '', action = '', onclick, class: cls, ...props } = {}) {
  const el = h('button', { type: 'button', class: ['icon-button', small && 'icon-button-small', cls], 'aria-label': label, 'data-tip': label, ...props },
    sized(name, small ? 14 : 16));
  if (onclick) el.addEventListener('click', (ev) => {
    if (!isDisabled(el)) onclick(ev);
  });
  setDisabled(el, disabled, why);
  setKey(el, action);
  return el;
}

// setKey says the key that does el's action (KEYS, by the action's id), or
// none where it has none ('').
export function setKey(el, action) {
  if (KEYS[action]) el.setAttribute('aria-keyshortcuts', KEYS[action]);
  else el.removeAttribute('aria-keyshortcuts');
}

// setDisabled says whether a button can act now; why is said in its
// tooltip while it can't.
export function setDisabled(el, disabled, why = '') {
  if (disabled) {
    el.setAttribute('aria-disabled', 'true');
    if (why) el.dataset.tipWhy = why;
  } else {
    el.removeAttribute('aria-disabled');
    delete el.dataset.tipWhy;
  }
}

export const isDisabled = (el) => el.getAttribute('aria-disabled') === 'true';

// setBusy marks a button whose work is running: the same words and width,
// aria-busy for a screen reader.
export function setBusy(el, busy) {
  if (busy) el.setAttribute('aria-busy', 'true');
  else el.removeAttribute('aria-busy');
}
