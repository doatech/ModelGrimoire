import { h } from '../core/dom.js';
import { createSelection } from '../core/selection.js';
import { TYPED, createListFocus, typeAhead, typed as isTyped } from '../ui/listfocus.js';
import { drawHead, drawRow } from '../ui/rows.js';
import { createList } from '../ui/vlist.js';
import { atEnd, equal, fakeClock, pause, test } from './runner.js';

const key = (el, k, opts = {}) => el.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true, ...opts }));

// A grouped list as a place makes one: heads and rows in one virtual list,
// one focus over it, the selection the place's.
function groupedList({ groups = [['This week', 3], ['November', 5]], acts = {} } = {}) {
  const items = [];
  for (const [title, n] of groups) {
    items.push({ head: true, title, n });
    for (let k = 0; k < n; k++) items.push({ id: items.length, name: `${title} ${k + 1}` });
  }
  const scroller = h('div', { class: 'scrolls', role: 'grid', 'aria-label': 'Models' });
  scroller.style.height = '400px';
  document.body.append(scroller);
  const done = atEnd(() => scroller.remove());
  const sel = createSelection((id) => items.findIndex((it) => it.id === id));
  const heard = [];
  let focus = null;
  const list = createList(scroller, {
    height: '--row-h',
    extra: (it) => (it.head ? -8 : 0),
    state: (i, it) => ({ sel: !it.head && sel.has(it.id, i), box: sel.count(items.length) > 0 }),
    draw: (el, it, i, st) => (it.head
      ? drawHead(el, { title: it.title, count: it.n })
      : drawRow(el, { box: st.box, selected: st.sel, name: it.name, line: 'v1.2 · lunaris', size: '218 MB' })),
    placed: (el, i) => focus?.placed(el, i),
  });
  focus = createListFocus(list, scroller, {
    count: () => items.length,
    isHead: (i) => Boolean(items[i]?.head),
    toggle: (i) => {
      sel.set(items[i], !sel.has(items[i].id, i), i);
      heard.push(`toggle ${i}`);
      list.redraw();
    },
    extend: (from, to) => {
      const [a, b] = [Math.min(from, to), Math.max(from, to)];
      sel.addRange(a, b, items.slice(a, b + 1).filter((it) => !it.head));
      heard.push(`extend ${from}-${to}`);
      list.redraw();
    },
    open: (i) => heard.push(`open ${i}`),
    moved: (i) => heard.push(`moved ${i}`),
    id: (i) => items[i]?.id,
    where: (id) => items.findIndex((it) => it.id === id),
    ...acts,
  });
  list.set(items);
  const selected = () => items.filter((it, i) => !it.head && sel.has(it.id, i)).map((it) => items.indexOf(it));
  return { scroller, list, focus, items, sel, heard, selected, done };
}

test('a grouped list is one Tab stop; the arrows move over the group heads and Home and End go to its ends', () => {
  const { list, focus, heard, done } = groupedList();
  const stops = () => [...document.querySelectorAll('.vlist-slot > [tabindex="0"]')];
  equal(stops().length, 1, 'one Tab stop');
  equal(stops()[0], list.el(1), 'the first row, not the head over it');
  focus.focus();
  equal(document.activeElement, list.el(1));
  key(document.activeElement, 'ArrowUp');
  equal(document.activeElement, list.el(1), 'nothing above the first row but its head');
  key(document.activeElement, 'ArrowDown');
  key(document.activeElement, 'ArrowDown');
  key(document.activeElement, 'ArrowDown');
  equal(focus.at, 5, 'past the head of November');
  equal(document.activeElement, list.el(5));
  key(document.activeElement, 'ArrowUp');
  equal(focus.at, 3, 'and back over it');
  key(document.activeElement, 'End');
  equal(focus.at, 9);
  key(document.activeElement, 'Home');
  equal(focus.at, 1);
  equal(stops().length, 1, 'still one Tab stop');
  equal(stops()[0], document.activeElement);
  equal(heard.filter((x) => x.startsWith('moved')).join(), 'moved 1,moved 2,moved 3,moved 5,moved 3,moved 9,moved 1');
  done();
});

test('a row the keys bring into view stops above what floats over the list’s foot', () => {
  const { scroller, list, focus, done } = groupedList({ groups: [['This week', 30]] });
  const gap = () => Math.round(scroller.getBoundingClientRect().bottom - list.el(focus.at).getBoundingClientRect().bottom);
  focus.focus();
  key(document.activeElement, 'End');
  equal(gap(), 0, 'with nothing over its foot, the last row at the foot');
  key(document.activeElement, 'Home');
  // As the Library's list has it while the selection bar shows.
  Object.assign(scroller.style, { paddingBottom: '84px', scrollPaddingBottom: '84px' });
  key(document.activeElement, 'End');
  equal(gap(), 84, 'the last row above its scroll-padding-bottom');
  key(document.activeElement, 'Home');
  for (let i = 0; i < 8; i++) key(document.activeElement, 'ArrowDown');
  equal(gap(), 84, 'and a row moved to by an arrow');
  done();
});

test('Space ticks the row, Shift with the arrows takes the rows between, Enter opens', () => {
  const { focus, heard, selected, done } = groupedList();
  focus.focus();
  key(document.activeElement, ' ');
  equal(selected().join(), '1', 'Space ticks');
  equal(document.activeElement.getAttribute('aria-selected'), 'true');
  key(document.activeElement, 'ArrowDown', { shiftKey: true });
  key(document.activeElement, 'ArrowDown', { shiftKey: true });
  key(document.activeElement, 'ArrowDown', { shiftKey: true });
  equal(selected().join(), '1,2,3,5', 'from the row ticked to the one moved to, over the head');
  key(document.activeElement, 'ArrowDown');
  equal(selected().join(), '1,2,3,5', 'an arrow without Shift moves only');
  key(document.activeElement, 'Enter');
  equal(heard.at(-1), 'open 6');
  key(document.activeElement, 'End', { shiftKey: true });
  equal(selected().join(), '1,2,3,5,6,7,8,9', 'Shift End from the row opened');
  done();
});

test('Space or Enter held down on a row acts once: its repeats tick and open nothing; an arrow held down goes on', () => {
  const { focus, heard, selected, done } = groupedList();
  focus.focus();
  key(document.activeElement, ' ');
  equal(selected().join(), '1', 'Space ticks');
  equal(key(document.activeElement, ' ', { repeat: true }), false, 'its repeat is the list’s still, not the browser’s scroll');
  equal(selected().join(), '1', 'and unticks nothing');
  key(document.activeElement, ' ', { repeat: true });
  equal(selected().join(), '1');
  key(document.activeElement, 'Enter');
  key(document.activeElement, 'Enter', { repeat: true });
  key(document.activeElement, 'Enter', { repeat: true });
  equal(heard.filter((x) => x === 'open 1').length, 1, 'Enter opens once');
  key(document.activeElement, 'ArrowDown', { repeat: true });
  key(document.activeElement, 'ArrowDown', { repeat: true });
  equal(focus.at, 3, 'the arrows repeat');
  key(document.activeElement, ' ');
  equal(selected().join(), '1,3', 'a fresh Space ticks');
  done();
});

test('a click opens; with Ctrl it ticks, with Shift it takes the rows between, on the row’s box it ticks', () => {
  const { list, focus, heard, selected, done } = groupedList();
  const name = (i) => list.el(i).querySelector('.row-name');
  name(2).dispatchEvent(new MouseEvent('click', { bubbles: true }));
  equal(heard.at(-1), 'open 2');
  equal(focus.at, 2, 'the row clicked is the focused row');
  name(3).dispatchEvent(new MouseEvent('click', { bubbles: true, ctrlKey: true }));
  equal(selected().join(), '3', 'Ctrl ticks');
  name(6).dispatchEvent(new MouseEvent('click', { bubbles: true, shiftKey: true }));
  equal(selected().join(), '3,5,6', 'Shift takes the rows from the one ticked');
  list.el(8).querySelector('.row-box').dispatchEvent(new MouseEvent('click', { bubbles: true }));
  equal(selected().join(), '3,5,6,8', 'the box ticks');
  equal(heard.filter((x) => x.startsWith('open')).length, 1, 'none of those opened');
  done();
});

test('Shift takes the rows from the item ticked, wherever rows that came above have put it; from the row that had focus once that item is gone', () => {
  const { list, focus, items, sel, selected, done } = groupedList();
  // A press as the mouse makes it: the row takes focus, then the click comes.
  const press = (i, opts) => {
    list.el(i).focus();
    list.el(i).querySelector('.row-name').dispatchEvent(new MouseEvent('click', { bubbles: true, ...opts }));
  };
  press(3, { ctrlKey: true });
  equal(items[3].name, 'This week 3');
  // A row arrives at the list's top: the place keeps focus on its item,
  // now one row down.
  items.splice(1, 0, { id: 100, name: 'New 1' });
  list.set(items);
  focus.set(4);
  press(7, { shiftKey: true });
  equal(selected().join(), '4,6,7', 'from This week 3, not from the row it had');
  key(list.el(7), 'ArrowDown', { shiftKey: true });
  equal(selected().join(), '4,6,7,8', 'and the keys go on from it');

  // The item ticked leaves the list, the next in its place under focus:
  // Shift starts from that row, not from the one the press lands on.
  sel.clear();
  press(2, { ctrlKey: true });
  items.splice(2, 1);
  list.set(items);
  press(6, { shiftKey: true });
  equal(selected().join(), '2,3,5,6', 'from the row that had focus, over the head');

  // The same from the keys.
  sel.clear();
  press(2, { ctrlKey: true });
  items.splice(2, 1);
  list.set(items);
  key(list.el(2), 'ArrowDown', { shiftKey: true });
  equal(selected().join(), '2,4', 'Shift with an arrow, from the row in its place');
  done();
});

test('Delete and F2 are the place’s where it supplies them; a row’s own buttons keep their keys', () => {
  const heardActs = [];
  const { list, focus, done } = groupedList({ acts: { remove: (i) => heardActs.push(`delete ${i}`), rename: (i) => heardActs.push(`rename ${i}`) } });
  focus.focus();
  key(document.activeElement, 'Delete');
  key(document.activeElement, 'F2');
  equal(heardActs.join(), 'delete 1,rename 1');
  const own = h('button', null, 'More');
  list.el(1).append(own);
  key(own, 'ArrowDown');
  key(own, 'Delete');
  equal(focus.at, 1, 'the arrows in a row’s button don’t move the list');
  equal(heardActs.length, 2, 'nor do its other keys reach the place');
  done();
});

test('a right press on a row takes no focus, so its menu gives focus back where it was', () => {
  const { list, focus, done } = groupedList();
  focus.focus();
  const down = (button) => {
    const ev = new MouseEvent('mousedown', { button, bubbles: true, cancelable: true });
    list.el(4).dispatchEvent(ev);
    return ev.defaultPrevented;
  };
  equal(down(2), true, 'the right press keeps focus where it is');
  equal(down(0), false, 'the left press is the browser’s');
  done();
});

test('20,000 rows keep no more than 80 elements in the page, the focused row’s always, in their order', async () => {
  const scroller = h('div', { class: 'scrolls' });
  scroller.style.height = '600px';
  document.body.append(scroller);
  const done = atEnd(() => scroller.remove());
  let focus = null;
  const list = createList(scroller, { draw: (el, item, i) => drawRow(el, { name: item ?? `row ${i}` }), placed: (el, i) => focus?.placed(el, i) });
  focus = createListFocus(list, scroller, { count: () => 20000 });
  list.set({ total: 20000, at: (i) => (i < 100 ? `model ${i}` : undefined) });
  focus.set(5);
  for (const y of [100000, 320000, 639000]) {
    scroller.scrollTop = y;
    await pause(40);
    const rows = [...scroller.querySelectorAll('.row')];
    equal(rows.length <= 80, true, `at ${y}`);
    const order = rows.map((r) => r._row);
    equal(order.every((n, k) => k === 0 || n > order[k - 1]), true, `in order at ${y}`);
  }
  equal(list.el(5)?.tabIndex, 0, 'the focused row is kept, the Tab stop');
  equal(list.el(5).getAttribute('style'), null, 'a row has no style of its own: its slot carries its place');
  done();
});

test('rows that come above the focused row leave the page’s focus on its item, not on its place (#300)', () => {
  const { list, focus, items, done } = groupedList();
  focus.focus();
  key(document.activeElement, 'ArrowDown');
  equal(document.activeElement.textContent.includes('This week 2'), true, 'on the second row');
  // Two rows arrive at the top of the first group: the place keeps focus on
  // its item, now two rows down.
  items.splice(1, 0, { id: 100, name: 'New 1' }, { id: 101, name: 'New 2' });
  list.set(items);
  focus.set(4);
  equal(focus.at, 4);
  equal(document.activeElement, list.el(4), 'the page’s focus went with it');
  equal(document.activeElement.textContent.includes('This week 2'), true, `focus on ${document.activeElement.textContent}`);
  // A set while focus is elsewhere doesn't take it.
  const other = h('button', { type: 'button' }, 'Elsewhere');
  document.body.append(other);
  other.focus();
  focus.set(1);
  equal(document.activeElement, other, 'focus left where it was');
  other.remove();
  done();
});

test('Space on a list that ticks nothing does nothing, not the browser’s page scroll', () => {
  const { focus, done } = groupedList({ acts: { toggle: null } });
  focus.focus();
  const ev = new KeyboardEvent('keydown', { key: ' ', bubbles: true, cancelable: true });
  document.activeElement.dispatchEvent(ev);
  equal(ev.defaultPrevented, true, 'held');
  done();
});

test('Home goes to the list’s top end: the first row with its group’s head over it', () => {
  const { scroller, focus, done } = groupedList({ groups: [['This week', 60]] });
  focus.focus();
  key(document.activeElement, 'End');
  equal(scroller.scrollTop > 0, true, 'End scrolled down');
  key(document.activeElement, 'Home');
  equal(focus.at, 1);
  equal(scroller.scrollTop, 0, 'the head in view, not scrolled out above');
  done();
});

test('every row drawn can take focus, so a press on one never takes it to none', () => {
  const { list, scroller, done } = groupedList();
  const rows = [...scroller.querySelectorAll('.vlist-slot > *')].filter((el) => el._row >= 0 && !el.classList.contains('group-head'));
  equal(rows.every((el) => el.getAttribute('tabindex') !== null), true, 'each row has its tabindex');
  const other = list.el(3);
  other.focus();
  equal(document.activeElement, other, 'a row never focused takes focus');
  done();
});

test('letters typed find a row by its name: within a second they add up, the same letter again goes on, none found is none', async () => {
  const clock = fakeClock();
  // '' is a group head or a row not read yet: passed over.
  const names = ['Aurora XL', '', 'aurora lite', 'Bloom', 'Bright', 'bloom 2', 'Neon'];
  const find = typeAhead();
  const typed = (key, at) => find(key, at, names.length, (i) => names[i]);
  equal(typed('b', 0), 3, 'the next row starting with it, whatever its case');
  await clock.advance(TYPED - 1);
  equal(typed('r', 3), 4, 'a second letter within the time: “br”, from the focused row on');
  await clock.advance(200);
  equal(typed('o', 4), -1, 'no name starts with “bro”');
  await clock.advance(TYPED + 1);
  equal(typed('B', 4), 5, 'after a pause a new start, past the focused row');
  await clock.advance(200);
  equal(typed('b', 5), 3, 'the same letter again: the next starting with it, round from the end');
  await clock.advance(TYPED + 1);
  equal(typed('a', 3), 0, 'round to the top');
  await clock.advance(200);
  equal(typed('u', 0), 0, '“au”: the focused row stays while it still matches');
  await clock.advance(TYPED + 1);
  equal(typed('a', 0), 2, 'one letter goes on past it');
  await clock.advance(200);
  equal(typed('u', 2), 2, 'and “au” stays there');
});

test('what finds a row is a character typed: a letter, a digit or a mark a name holds, never Space, a chord or a named key', () => {
  for (const key of ['a', 'Ж', '7', '-', '_', '.']) equal(isTyped({ key }), true, key);
  equal(isTyped({ key: ' ' }), false, 'Space ticks');
  equal(isTyped({ key: 'a', ctrlKey: true }), false, 'Ctrl A');
  equal(isTyped({ key: 'a', altKey: true }), false);
  equal(isTyped({ key: 'a', isComposing: true }), false, 'in an IME’s composition');
  for (const key of ['ArrowDown', 'Enter', 'F2', 'Dead']) equal(isTyped({ key }), false, key);
});

test('in a list, a letter moves focus to the row it finds and Shift goes on from there; Space and Ctrl with a letter keep their meaning', () => {
  // November 3 isn't read yet.
  const names = ['', 'This week 1', 'This week 2', 'This week 3', '', 'November 1', 'November 2', '', 'November 4', 'November 5'];
  const { focus, heard, selected, done } = groupedList({ acts: { name: (i) => names[i] } });
  focus.focus();
  equal(key(document.activeElement, 'n'), false, 'taken');
  equal(focus.at, 5, 'past the head, to the first starting with it');
  key(document.activeElement, 'n');
  equal(focus.at, 6, 'the same letter again');
  key(document.activeElement, 'N');
  equal(focus.at, 8, 'past a row not read yet');
  key(document.activeElement, 'ArrowDown', { shiftKey: true });
  equal(selected().join(), '8,9', 'from the row found');
  key(document.activeElement, 'x');
  equal(focus.at, 9, 'nothing found: focus stays');
  key(document.activeElement, ' ');
  equal(heard.at(-1), 'toggle 9', 'Space ticks');
  equal(key(document.activeElement, 't', { ctrlKey: true }), true, 'Ctrl with a letter isn’t the list’s');
  equal(focus.at, 9);
  done();
});
