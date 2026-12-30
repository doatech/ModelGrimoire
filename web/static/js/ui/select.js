// Selects (docs/design.md, "Components"): a field with a chevron in a
// form, a small pill with one in a row or a popover; its list is a menu
// under it, the chosen value ticked and current. Enter, Space, ↓ or a click
// opens it; the menu's keys choose.

import { h, setText } from '../core/dom.js';
import { button } from './button.js';
import { icon } from './icons.js';
import { openMenu } from './menu.js';

// select({label, options: [{value, label, end, tag}], value, small, icon, width,
// actions: [{label, run}], onchange}) answers {el, value, set(value),
// setOptions(options, value)}. label is its name; the value shown is its
// words, after icon where it has one. end is said at the right of a choice in
// its list (a size, a reason), after its tag ({words, state}: "Last used");
// actions follow the choices in their own group (Another…) and choose
// nothing themselves.
export function select({ label, options, value, small = false, icon: lead = '', width = 0, actions = [], onchange = () => {} }) {
  const valueEl = h('span', { class: 'select-value' });
  const el = small
    ? button('', { kind: 'pill', small: true, class: 'select-small', 'aria-haspopup': 'menu', 'aria-expanded': 'false' })
    : h('button', { type: 'button', class: 'select', 'aria-haspopup': 'menu', 'aria-expanded': 'false' });
  el.replaceChildren(...(lead ? [icon(lead, 16)] : []), valueEl, icon('chevronDown'));
  let current = value;
  let list = options;
  let acts = actions;
  const draw = () => {
    const o = list.find((x) => x.value === current);
    setText(valueEl, o ? o.label : '');
    el.setAttribute('aria-label', `${label}: ${o ? o.label : ''}`);
  };
  const choose = (v) => {
    if (v === current) return;
    current = v;
    draw();
    onchange(v);
  };
  let shown = null;
  const show = () => {
    if (el.getAttribute('aria-disabled') === 'true') return;
    el.setAttribute('aria-expanded', 'true');
    shown = openMenu([
      list.map((o) => ({ label: o.label, end: o.end, tag: o.tag, checked: o.value === current, run: () => choose(o.value) })),
      acts.map((a) => ({ label: a.label, run: a.run })),
    ], {
      anchor: el,
      label,
      list: true,
      width,
      current: list.findIndex((o) => o.value === current),
      returnTo: el,
      onClose: () => el.setAttribute('aria-expanded', 'false'),
    });
  };
  el.addEventListener('click', () => {
    if (el.getAttribute('aria-expanded') === 'true') shown?.close();
    else show();
  });
  el.addEventListener('keydown', (ev) => {
    if (ev.key === 'ArrowDown' || ev.key === 'ArrowUp') {
      ev.preventDefault();
      show();
    }
  });
  draw();
  return {
    el,
    get value() {
      return current;
    },
    set(v) {
      current = v;
      draw();
    },
    // setOptions changes what it offers, and the value chosen.
    setOptions(next, v = current, nextActions = acts) {
      list = next;
      acts = nextActions;
      current = v;
      draw();
    },
  };
}
