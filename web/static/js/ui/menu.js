// Menus (docs/design.md, "Components" and "Interaction"; docs/frontend.md,
// "Actions and keys"): a popover of items in groups of four or fewer, the
// less used under More, a list beside its item. Its first item is current;
// the arrows go round, Home and End go to the ends, Enter or Space runs one
// (pressed, not held down), → opens the list beside it and ← or Esc closes
// that; Esc, Tab, a click elsewhere, what it opened over scrolling, or any
// other key closes the menu, focus going back where it was, without a scroll. It stays inside
// the window, and fades out where it was as it closes (motion.js, leave).
// One menu at a time; it closes before its item runs. An item whose action a key does says the key
// at its right, as Windows' menus do.

import { KEYS, keyWords } from '../core/actions.js';
import { h } from '../core/dom.js';
import { backFromPage } from './focus.js';
import { icon } from './icons.js';
import { leave } from './motion.js';
import { tag } from './tag.js';
import { layerHost } from './stage.js';

export const GROUP_MAX = 4;
const GAP = 4; // from what it opens under, or from the menu beside it
const EDGE = 8; // kept from the window's edge
const MODIFIERS = new Set(['Shift', 'Control', 'Alt', 'Meta', 'AltGraph', 'CapsLock']);

let open = null; // the menu shown: {close}

// openMenu shows groups at {x, y} (the pointer), or under anchor.
//   groups: [[item, …], …], each group four items at most:
//     {label, icon, run, action, danger, disabled, why, end, tag, checked, toggle, items}
//   items is a list beside the item: groups as well. action is the id of the
//   action it is, whose key (KEYS) it shows. checked draws a tick
//   (a select's list); with toggle it is on or off of its own (a mark). why says, in its tooltip, why it can't run now.
// list is a select's list or a picker's: its choices, one group of any
// length. current is the item current at first (the chosen one). width, in
// px, widens a list whose choices say more than their names (the add box's
// folders, each with its reason).
// It answers {el, close}.
export function openMenu(groups, { x = 0, y = 0, anchor = null, picker = false, list = false, current = -1, label = '', width = 0, returnTo = document.activeElement, onClose = () => {} } = {}) {
  closeMenu();
  const chain = []; // the root menu, then the lists open beside it
  let closed = false;

  const close = ({ refocus = true } = {}) => {
    if (closed) return;
    closed = true;
    if (open?.close === close) open = null;
    document.removeEventListener('pointerdown', outside, true);
    document.removeEventListener('scroll', scrolled, true);
    while (chain.length) drop(chain.pop());
    // Without a scroll: a row's menu goes back to the focused row, which may
    // be far from where the list was scrolled to (#298).
    if (refocus && returnTo?.isConnected) returnTo.focus({ preventScroll: true });
    onClose();
  };

  const drop = (m) => {
    leave(m.el);
    m.opener?.setAttribute('aria-expanded', 'false');
  };

  // A right click elsewhere puts focus back first, as the next menu goes
  // back to where this one would have.
  // A press on the anchor is its own: it closes the menu itself.
  // A press on something that takes no focus leaves it on the page: it goes
  // back where it was once the press has moved it.
  const outside = (ev) => {
    if (anchor?.contains(ev.target)) return;
    if (chain.some((m) => m.el.contains(ev.target))) return;
    close({ refocus: ev.button === 2 });
    if (ev.button !== 2) setTimeout(() => backFromPage(returnTo));
  };

  // What it opened over scrolling (the wheel beside it) would leave it
  // behind, under another row: it closes, as a click elsewhere would, focus
  // going back without a scroll. A long list scrolling in itself is its own.
  const scrolled = (ev) => {
    if (!chain.some((m) => m.el.contains(ev.target))) close();
  };

  const runItem = (m, b) => {
    const it = b._item;
    if (it.disabled) return;
    if (it.items) return openBeside(m, b, true);
    close();
    it.run?.();
  };

  // openBeside opens an item's list beside it, its first item current when
  // asked from the keys.
  const openBeside = (m, b, keys) => {
    closeAfter(m);
    const sub = build(b._item.items, { label: b._item.label, picker });
    sub.opener = b;
    b.setAttribute('aria-expanded', 'true');
    chain.push(sub);
    place(sub.el, { beside: b, of: m.el });
    if (keys) sub.setCurrent(0);
  };

  const closeAfter = (m) => {
    while (chain.at(-1) !== m) drop(chain.pop());
  };

  // build makes a menu of groups and wires its keys and pointer.
  const build = (g, opts) => {
    const m = menuElement(g, opts);
    m.setCurrent = (i) => {
      m.current = i;
      m.items.forEach((b, j) => b.classList.toggle('is-current', j === i));
      m.items[i]?.focus({ preventScroll: true });
    };
    m.current = -1;
    m.el.popover = 'manual';
    layerHost().append(m.el);
    m.el.showPopover();
    m.el.addEventListener('keydown', (ev) => {
      const n = m.items.length;
      const b = m.items[m.current];
      if (ev.key === 'ArrowDown') m.setCurrent((m.current + 1) % n);
      else if (ev.key === 'ArrowUp') m.setCurrent((m.current - 1 + n) % n);
      else if (ev.key === 'Home') m.setCurrent(0);
      else if (ev.key === 'End') m.setCurrent(n - 1);
      else if (ev.key === 'Enter' || ev.key === ' ') {
        // Not for a key held down: the press that opened the menu, still
        // down, would run its first item.
        if (b && !ev.repeat) runItem(m, b);
      } else if (ev.key === 'ArrowRight') {
        if (b?._item.items && !b._item.disabled) openBeside(m, b, true);
      } else if (ev.key === 'ArrowLeft' || ev.key === 'Escape') {
        if (m.opener) {
          const opener = m.opener;
          closeAfter(chain[chain.indexOf(m) - 1]);
          opener.focus({ preventScroll: true });
        } else if (ev.key === 'Escape') close();
      } else if (ev.key === 'Tab') close();
      else if (MODIFIERS.has(ev.key)) return;
      else close();
      ev.preventDefault();
      ev.stopPropagation();
    });
    m.el.addEventListener('click', (ev) => {
      const b = ev.target.closest('.menu-item');
      if (b) runItem(m, b);
    });
    // The item with focus is the current one, however focus got there.
    m.el.addEventListener('focusin', (ev) => {
      const i = m.items.indexOf(ev.target);
      if (i >= 0 && i !== m.current) m.setCurrent(i);
    });
    // The pointer makes an item current, and opens its list beside it.
    m.el.addEventListener('pointermove', (ev) => {
      const b = ev.target.closest('.menu-item');
      const i = m.items.indexOf(b);
      if (i < 0 || i === m.current) return;
      m.setCurrent(i);
      if (b._item.items && !b._item.disabled) openBeside(m, b, false);
      else closeAfter(m);
    });
    return m;
  };

  const root = build(groups, { picker, list, label });
  chain.push(root);
  if (list && anchor) root.el.style.minWidth = `${anchor.offsetWidth}px`;
  if (width) root.el.style.width = `${Math.min(width, innerWidth - 2 * EDGE)}px`;
  place(root.el, { x, y, anchor });
  // The chosen item, else the first that can run, else the first.
  root.setCurrent(current >= 0 ? current : Math.max(0, root.items.findIndex((b) => !b._item.disabled)));
  document.addEventListener('pointerdown', outside, true);
  document.addEventListener('scroll', scrolled, true);
  open = { close, el: root.el };
  return open;
}

// place puts a menu inside the window: at the pointer, under its anchor
// (over it where there is no room under), or beside an item of the menu it
// came from.
function place(el, { x = 0, y = 0, anchor = null, beside = null, of = null }) {
  // Its size as laid out: it is drawn smaller as it comes.
  const r = { width: el.offsetWidth, height: el.offsetHeight };
  let left = x;
  let top = y;
  if (anchor) {
    const a = anchor.getBoundingClientRect();
    left = a.left;
    top = a.bottom + GAP + r.height <= innerHeight - EDGE ? a.bottom + GAP : a.top - GAP - r.height;
  } else if (beside) {
    const m = of.getBoundingClientRect();
    const b = beside.getBoundingClientRect();
    left = m.right + GAP + r.width <= innerWidth - EDGE ? m.right + GAP : m.left - GAP - r.width;
    top = b.top - GAP;
  }
  el.style.left = `${Math.max(EDGE, Math.min(left, innerWidth - EDGE - r.width))}px`;
  el.style.top = `${Math.max(EDGE, Math.min(top, innerHeight - EDGE - r.height))}px`;
  // It grows from what opened it (motion.css): the corner nearest it.
  const by = (beside ?? anchor)?.getBoundingClientRect() ?? { left: x, right: x, top: y, bottom: y };
  el.style.transformOrigin = `${left + r.width / 2 < by.left ? 'right' : 'left'} ${top + r.height / 2 < by.top ? 'bottom' : 'top'}`;
}

// menuElement builds a menu's element and its items, not shown (the
// gallery draws it so). A group of more than four actions is refused: the
// less used go under More. A list's choices are one group.
export function menuElement(groups, { picker = false, list = false, label = '' } = {}) {
  const el = h('div', { class: ['menu', picker && 'menu-picker', (list || picker) && 'menu-list'], role: 'menu', 'aria-label': label || null });
  const items = [];
  groups.filter((g) => g.length).forEach((group, gi) => {
    if (group.length > GROUP_MAX && !list) throw new Error(`menu: a group of ${group.length} items; ${GROUP_MAX} at most, the less used under More`);
    if (gi > 0) el.append(h('div', { class: 'menu-sep', role: 'separator' }));
    for (const it of group) {
      const key = KEYS[it.action] ?? '';
      const b = h('button', {
        type: 'button',
        role: it.checked === undefined ? 'menuitem' : it.toggle ? 'menuitemcheckbox' : 'menuitemradio',
        class: ['menu-item', it.danger && 'is-danger'],
        tabindex: '-1',
        'aria-disabled': it.disabled ? 'true' : null,
        'aria-checked': it.checked === undefined ? null : String(Boolean(it.checked)),
        'aria-haspopup': it.items ? 'menu' : null,
        'aria-expanded': it.items ? 'false' : null,
        'aria-keyshortcuts': key || null,
        'data-tip': it.disabled && it.why ? it.why : null,
      },
      it.icon ? icon(it.icon) : null,
      h('span', { class: 'menu-label' }, it.label),
      it.tag ? tag(it.tag.words, { state: it.tag.state }) : null,
      it.end ? h('span', { class: 'menu-end' }, it.end) : null,
      // Seen, not read: a screen reader has it from aria-keyshortcuts.
      key ? h('span', { class: 'menu-key', 'aria-hidden': 'true' }, keyWords(key)) : null,
      it.checked !== undefined ? h('span', { class: 'menu-tick' }, icon('check', 14)) : null,
      it.items ? icon('chevronRight') : null);
      b._item = it;
      items.push(b);
      el.append(b);
    }
  });
  return { el, items };
}

export function closeMenu() {
  open?.close({ refocus: false });
}

export const menuOpen = () => open !== null;
