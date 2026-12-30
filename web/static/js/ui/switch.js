// Tick boxes, radios and switches (docs/design.md, "Components"): real
// inputs, each in a label with its words, which makes the 24 target. Space
// ticks and switches, as the browser does; a box can show some (a group of
// which some are ticked) and goes to on when pressed.

import { h } from '../core/dom.js';

// choice wraps an input in its label: words beside it, or a 24 target alone
// with label as its name.
function choice(input, words, label) {
  if (words) return h('label', { class: 'choice' }, input, h('span', { class: 'choice-words' }, words));
  if (label) input.setAttribute('aria-label', label);
  return h('label', { class: 'choice choice-alone' }, input);
}

// tickBox({words, label, checked, some, disabled, onchange}) answers
// {el, input}; some is the box of a group of which some are ticked.
export function tickBox({ words = '', label = '', checked = false, some = false, disabled = false, onchange, class: cls } = {}) {
  const input = h('input', { type: 'checkbox', class: 'box', checked, disabled, indeterminate: some });
  if (onchange) input.addEventListener('change', () => onchange(input.checked));
  const el = choice(input, words, label);
  if (cls) el.classList.add(cls);
  return { el, input };
}

// toggle({words, label, on, disabled, onchange}) is a switch: on or off,
// saved as it changes.
export function toggle({ words = '', label = '', on = false, disabled = false, onchange } = {}) {
  const input = h('input', { type: 'checkbox', role: 'switch', class: 'switch', checked: on, disabled });
  if (onchange) input.addEventListener('change', () => onchange(input.checked));
  return { el: choice(input, words, label), input };
}

// radio({name, value, words, checked, disabled, onchange}): one of a group
// by name; the arrows move between them, as the browser does.
export function radio({ name, value, words = '', label = '', checked = false, disabled = false, onchange } = {}) {
  const input = h('input', { type: 'radio', class: 'radio', name, value, checked, disabled });
  if (onchange) input.addEventListener('change', () => input.checked && onchange(value));
  return { el: choice(input, words, label), input };
}
