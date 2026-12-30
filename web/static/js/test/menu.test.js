import { h } from '../core/dom.js';
import { closeMenu, GROUP_MAX, menuElement, openMenu } from '../ui/menu.js';
import { deepEqual, equal, settled, test, throws } from './runner.js';
import { testStage } from './stage.helpers.js';

const key = (el, k, opts = {}) => el.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true, ...opts }));

// placed is where a menu was put, not where its entrance has it this frame
// (it rises 4 px as it fades in): its layout box, which no transform moves.
const placed = (el) => ({ left: el.offsetLeft, top: el.offsetTop, right: el.offsetLeft + el.offsetWidth, bottom: el.offsetTop + el.offsetHeight });

function opener() {
  const el = h('button', null, 'Ember Glow');
  document.body.append(el);
  el.focus();
  return el;
}

const rowMenu = (ran) => [
  [{ label: 'Open', icon: 'external', run: () => ran.push('open') }],
  [
    { label: 'Add to Favourites', icon: 'star', run: () => ran.push('fav') },
    { label: 'Add to collection', icon: 'plus', items: [[{ label: 'Portraits', run: () => ran.push('portraits') }, { label: 'Night scenes', run: () => ran.push('night') }]] },
    { label: 'Move', icon: 'folder', run: () => ran.push('move') },
    { label: 'Rename the file', icon: 'file', disabled: true, why: 'Renames one model at a time' },
  ],
  [{ label: 'Delete', icon: 'close', danger: true, run: () => ran.push('delete') }],
];

test('a menu’s groups are four items at most, under lines; the less used go under More', () => {
  const { el, items } = menuElement(rowMenu([]));
  equal(items.length, 6);
  equal(el.querySelectorAll('.menu-sep').length, 2, 'a line between groups');
  equal(items[5].classList.contains('is-danger'), true, 'Delete in red');
  equal(items[2].getAttribute('aria-haspopup'), 'menu', 'a list beside it');
  equal(items[4].getAttribute('aria-disabled'), 'true');
  equal(items[4].dataset.tip, 'Renames one model at a time', 'why it can’t, in its tooltip');
  throws(() => menuElement([Array.from({ length: GROUP_MAX + 1 }, (_, i) => ({ label: `item ${i}` }))]), 'five in a group');
  equal(menuElement([Array.from({ length: 6 }, (_, i) => ({ label: `${i}`, checked: i === 2 }))], { list: true }).items.length, 6, 'a select’s list is one group');
});

test('an item whose action a key does says the key at its right, and to a screen reader; one with none says nothing', () => {
  const { items } = menuElement([
    [{ label: 'Open', action: 'model.open' }, { label: 'Move…', action: 'model.move' }, { label: 'Show in folder' }],
    [{ label: 'Select all', action: 'library.select-all' }, { label: 'Rename the file', action: 'model.rename', disabled: true, why: 'Renames one model at a time' }],
  ]);
  const said = items.map((b) => [b.querySelector('.menu-label').textContent, b.querySelector('.menu-key')?.textContent ?? '', b.getAttribute('aria-keyshortcuts') ?? '']);
  deepEqual(said, [['Open', 'Enter', 'Enter'], ['Move…', '', ''], ['Show in folder', '', ''], ['Select all', 'Ctrl+A', 'Control+A'], ['Rename the file', 'F2', 'F2']]);
  equal(items[0].querySelector('.menu-key').getAttribute('aria-hidden'), 'true', 'read once, from aria-keyshortcuts');
  equal(items[0].lastElementChild.classList.contains('menu-key'), true, 'at its right');
});

test('the arrows go round, Home and End to the ends, Enter runs an item; the menu closes first and focus goes back', () => {
  testStage();
  const ran = [];
  const before = opener();
  let closed = 0;
  let focusWhenRun = null;
  const groups = rowMenu(ran);
  groups[1][2].run = () => {
    focusWhenRun = document.activeElement;
    ran.push('move');
  };
  const m = openMenu(groups, { x: 10, y: 10, onClose: () => closed++ });
  const items = [...m.el.querySelectorAll('.menu-item')];
  equal(document.activeElement, items[0], 'its first item current');
  equal(items[0].classList.contains('is-current'), true);
  key(items[0], 'ArrowUp');
  equal(document.activeElement, items[5], 'up from the first is the last');
  key(items[5], 'ArrowDown');
  equal(document.activeElement, items[0], 'down from the last is the first');
  key(items[0], 'End');
  equal(document.activeElement, items[5]);
  key(items[5], 'Home');
  equal(document.activeElement, items[0]);
  key(items[0], 'ArrowDown');
  key(items[1], 'ArrowDown');
  key(items[2], 'ArrowDown');
  key(items[3], 'ArrowDown');
  key(items[4], 'Enter');
  equal(ran.length, 0, 'an item that can’t run now doesn’t');
  equal(m.el.isConnected, true, 'and the menu stays');
  key(items[4], 'ArrowUp');
  key(items[3], 'Enter');
  equal(ran.join(), 'move');
  equal(focusWhenRun, before, 'it closed, focus back, before its item ran');
  equal(m.el.isConnected, false);
  equal(closed, 1);
  before.remove();
});

test('a key held down runs no item: Enter or Space repeating leaves the menu as it is, and a fresh press runs it', () => {
  testStage();
  const ran = [];
  const before = opener();
  const m = openMenu(rowMenu(ran), { x: 10, y: 10 });
  const items = [...m.el.querySelectorAll('.menu-item')];
  // Opened by an Enter that is still down, its first item current.
  key(items[0], 'Enter', { repeat: true });
  key(items[0], ' ', { repeat: true });
  equal(ran.length, 0, 'no item ran');
  equal(m.el.isConnected, true, 'the menu stays');
  key(items[0], 'ArrowDown', { repeat: true });
  key(items[1], 'ArrowDown', { repeat: true });
  equal(document.activeElement, items[2], 'an arrow held down goes on');
  key(items[2], 'Enter', { repeat: true });
  equal(items[2].getAttribute('aria-expanded'), 'false', 'nor does it open the list beside an item');
  key(items[2], 'ArrowUp');
  key(items[1], 'Enter');
  equal(ran.join(), 'fav', 'a fresh press runs the item');
  equal(m.el.isConnected, false);
  before.remove();
});

test('→ opens the list beside an item and ← or Esc closes it, back on its item; Esc in the menu closes it', () => {
  testStage();
  const ran = [];
  const before = opener();
  const m = openMenu(rowMenu(ran), { x: 10, y: 10 });
  const items = [...m.el.querySelectorAll('.menu-item')];
  items[2].focus();
  key(items[2], 'ArrowRight');
  const sub = document.querySelectorAll('.menu')[1];
  equal(sub !== undefined && sub.isConnected, true, 'the list beside it opens');
  equal(items[2].getAttribute('aria-expanded'), 'true');
  equal(document.activeElement.textContent, 'Portraits', 'its first item current');
  const r = sub.getBoundingClientRect();
  equal(r.left >= m.el.getBoundingClientRect().right, true, 'beside the menu');
  key(document.activeElement, 'ArrowLeft');
  equal(sub.isConnected, false, '← closes it');
  equal(document.activeElement, items[2], 'back on its item');
  key(items[2], 'Enter');
  key(document.activeElement, 'ArrowDown');
  key(document.activeElement, 'Escape');
  equal(document.querySelectorAll('.menu').length, 1, 'Esc in the list closes the list only');
  equal(document.activeElement, items[2]);
  key(items[2], 'ArrowRight');
  key(document.activeElement, 'ArrowDown');
  key(document.activeElement, 'Enter');
  equal(ran.join(), 'night', 'an item of the list runs');
  equal(document.querySelectorAll('.menu').length, 0, 'every menu closes');
  equal(document.activeElement, before);

  const again = openMenu(rowMenu(ran), { x: 10, y: 10 });
  key(again.el.querySelector('.menu-item'), 'Escape');
  equal(again.el.isConnected, false);
  equal(document.activeElement, before, 'Esc gives focus back');
  before.remove();
});

test('Tab, a click elsewhere or any other key closes a menu; a modifier alone doesn’t', () => {
  testStage();
  const before = opener();
  let m = openMenu([[{ label: 'Open' }]], { x: 0, y: 0 });
  key(m.el.querySelector('.menu-item'), 'Shift');
  equal(m.el.isConnected, true, 'Shift alone');
  key(m.el.querySelector('.menu-item'), 'Tab');
  equal(m.el.isConnected, false, 'Tab');
  equal(document.activeElement, before);
  m = openMenu([[{ label: 'Open' }]], { x: 0, y: 0 });
  key(m.el.querySelector('.menu-item'), 'x');
  equal(m.el.isConnected, false, 'a letter: no typeahead');
  equal(document.activeElement, before);
  m = openMenu([[{ label: 'Open' }]], { x: 0, y: 0 });
  document.body.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, button: 0 }));
  equal(m.el.isConnected, false, 'a click elsewhere');
  closeMenu();
  before.remove();
});

test('a menu closes when what it opened over scrolls, focus back where it was; its own list scrolling keeps it', () => {
  testStage();
  const before = opener();
  const scroller = h('div', { class: 'scrolls' });
  document.body.append(scroller);
  const m = openMenu([Array.from({ length: 30 }, (_, i) => ({ label: `Folder ${i}`, checked: i === 0 }))], { x: 0, y: 0, list: true });
  m.el.dispatchEvent(new Event('scroll'));
  equal(m.el.isConnected, true, 'the list scrolling in itself');
  scroller.dispatchEvent(new Event('scroll'));
  equal(m.el.isConnected, false, 'the page under it scrolling');
  equal(document.activeElement, before, 'focus back where it was');
  scroller.remove();
  before.remove();
});

test('one menu at a time, kept inside the window, under its anchor or over it where there is no room', () => {
  testStage();
  const before = opener();
  const first = openMenu([[{ label: 'Open' }]], { x: 10, y: 10 });
  const second = openMenu([[{ label: 'Open' }, { label: 'Move' }]], { x: innerWidth - 4, y: innerHeight - 4 });
  equal(first.el.isConnected, false, 'the first closed');
  const r = placed(second.el);
  equal(r.right <= innerWidth - 8 && r.bottom <= innerHeight - 8, true, 'moved inside the window');
  second.close();
  const anchor = h('button', null, 'More');
  document.body.append(anchor);
  anchor.style.position = 'fixed';
  anchor.style.left = '100px';
  anchor.style.top = '100px';
  const under = openMenu([[{ label: 'Open' }]], { anchor });
  equal(Math.round(placed(under.el).top), Math.round(anchor.getBoundingClientRect().bottom) + 4, 'under it');
  under.close();
  anchor.style.top = `${innerHeight - 40}px`;
  const over = openMenu([[{ label: 'Open' }]], { anchor });
  equal(Math.round(placed(over.el).bottom), Math.round(anchor.getBoundingClientRect().top) - 4, 'over it at the window’s foot');
  over.close();
  anchor.remove();
  before.remove();
});

test('a click outside a menu on what takes no focus gives focus back where it was; one on a control leaves it there', async () => {
  testStage();
  const before = opener();
  const other = h('button', null, 'Downloads');
  document.body.append(other);
  let m = openMenu([[{ label: 'Open' }]], { x: 0, y: 0 });
  document.body.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, button: 0 }));
  equal(m.el.isConnected, false, 'closed');
  await settled();
  equal(document.activeElement, before, 'focus back, not on the page');
  m = openMenu([[{ label: 'Open' }]], { x: 0, y: 0 });
  other.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, button: 0 }));
  other.focus(); // the press's own focus
  await settled();
  equal(document.activeElement, other, 'the control pressed keeps it');
  other.remove();
  before.remove();
});
