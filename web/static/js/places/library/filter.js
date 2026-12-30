// Filter (docs/design.md, "Library", Filter): a 300 popover under its pill.
// "Add a filter…" narrows the kinds of filter under it, words alone: each
// (Kind, Base model, Folder, Collection, Added, Last used) opens its values
// in a list beside it, and Has an update and Not identified are on or off.
// Under a line, "Query": the filters as a query in a mono field. Choosing
// writes the query; typing in it changes the choices, and a query that
// can't be read takes the invalid edge and says why under it, the list
// staying as it was. At its foot, Save as a view and Clear.

import { h } from '../../core/dom.js';
import { button } from '../../ui/button.js';
import { field } from '../../ui/field.js';
import { icon } from '../../ui/icons.js';
import { openMenu } from '../../ui/menu.js';
import { filterOf, hasTerm, setFilter, timeWords, toggleTerm } from './querytext.js';

export const ADDED = [
  { label: 'Today', value: '<1d' },
  { label: 'This week', value: '<7d' },
  { label: 'In the last 30 days', value: '<30d' },
  { label: 'In the last year', value: '<1y' },
  { label: 'Over a year ago', value: '>1y' },
];

export const UNUSED = ['30d', '90d', '180d', '1y'];

// kindsOfFilter are Filter's items: each a key and, for one with values,
// values(choices) → [{label, value}]; on is a filter that is there or not.
// They have no icons: the ones at hand meant other things (a LoRA's shape,
// the Favourites star, Add's plus), and eight short words read at a glance.
export function kindsOfFilter() {
  return [
    { label: 'Kind', key: 'kind', values: (c) => c.kinds.map((k) => ({ label: k.label, value: k.key })) },
    { label: 'Base model', key: 'base', values: (c) => c.bases.map((b) => ({ label: b, value: b })) },
    { label: 'Folder', key: 'path', values: (c) => c.folders.map((f) => ({ label: f.label, value: f.path })) },
    { label: 'Collection', key: 'collection', values: (c) => c.collections.map((x) => ({ label: x.name, value: x.name })) },
    { label: 'Added', key: 'added', values: () => ADDED },
    { label: 'Last used', key: 'unused', values: () => UNUSED.map((v) => ({ label: `over ${timeWords(v)} ago`, value: v })), shows: true },
    { label: 'Has an update', key: 'state', on: 'update' },
    { label: 'Not identified', key: 'state', on: 'unidentified' },
  ];
}

// nameField is Filter by name (design.md, "Library", Tab row): a field
// shaped as a pill, the search icon, then the words. It answers {el, input};
// the Library writes the words into its filters (querytext.js, nameWords).
export function nameField() {
  const input = h('input', { class: 'library-name-input', type: 'text', placeholder: 'Filter by name', 'aria-label': 'Filter by name', autocomplete: 'off', spellcheck: 'false' });
  return { el: h('label', { class: 'library-name' }, icon('search', 14), input), input };
}

// filterPopover(filters, {choices, set, save, clear}) answers {el, focus,
// update(filters), invalid(message)}: set(text) hears the filters as chosen
// or typed, save() Save as a view, clear() Clear.
export function filterPopover(filters, { choices, set, save, clear }) {
  let text = filters;
  const find = h('input', { class: 'filter-find', type: 'text', placeholder: 'Add a filter…', 'aria-label': 'Add a filter', autocomplete: 'off', spellcheck: 'false' });
  const items = h('div', { class: 'filter-items', role: 'menu', 'aria-label': 'Filters' });
  const typed = field({ label: 'Query', mono: true, value: filters, placeholder: 'kind:lora unused:90d', class: 'filter-query' });
  const kinds = kindsOfFilter();

  // Drawn again as a filter is chosen: focus stays on the item it was on
  // (or that its list beside it gives focus back to), never on the page.
  const draw = () => {
    const want = find.value.trim().toLowerCase();
    const had = items.contains(document.activeElement) ? document.activeElement._kind : null;
    items.replaceChildren(...kinds.filter((k) => !want || k.label.toLowerCase().includes(want)).map((k) => {
      const value = k.on ? null : filterOf(text, k.key);
      const on = k.on ? hasTerm(text, k.key, k.on) : value !== null;
      const end = k.shows && value !== null ? (k.values({}).find((v) => v.value === value)?.label ?? value) : '';
      const b = h('button', { type: 'button', class: ['menu-item', 'filter-item', on && 'is-on'], role: k.on ? 'menuitemcheckbox' : 'menuitem',
        'aria-checked': k.on ? String(on) : null, 'aria-haspopup': k.values ? 'menu' : null },
      h('span', { class: 'menu-label' }, k.label), end ? h('span', { class: 'menu-end' }, end) : null,
      k.values ? icon('chevronRight') : k.on && on ? h('span', { class: 'menu-tick' }, icon('check', 14)) : null);
      b._kind = k;
      return b;
    }));
    if (had) [...items.children].find((b) => b._kind === had)?.focus({ preventScroll: true });
  };

  const choose = (k, b) => {
    if (k.on) {
      text = toggleTerm(text, k.key, k.on);
      changed();
      return;
    }
    const values = k.values(choices);
    const now = filterOf(text, k.key);
    const r = b.getBoundingClientRect();
    const list = [...values.map((v) => ({ label: v.label, checked: now !== null && now.toLowerCase() === String(v.value).toLowerCase(), run: () => {
      text = setFilter(text, k.key, v.value);
      changed();
    } }))];
    if (now !== null) list.push({ label: `Any ${k.label.toLowerCase()}`, run: () => {
      text = setFilter(text, k.key, null);
      changed();
    } });
    if (!list.length) list.push({ label: 'None in the library', disabled: true, run: () => {} });
    openMenu([list], { x: r.right + 4, y: r.top - 4, list: true, label: k.label, returnTo: b, current: Math.max(0, list.findIndex((x) => x.checked)) });
  };

  const changed = () => {
    typed.value = text;
    typed.say('');
    draw();
    set(text);
  };

  items.addEventListener('click', (ev) => {
    const b = ev.target.closest('.filter-item');
    if (b) choose(b._kind, b);
  });
  // The arrows go through the items from the field, and back.
  const step = (ev) => {
    const list = [...items.children];
    const i = list.indexOf(document.activeElement);
    const to = { ArrowDown: i + 1, ArrowUp: i - 1, Home: 0, End: list.length - 1 }[ev.key];
    if (to === undefined || (ev.target === find && ev.key !== 'ArrowDown')) {
      if (ev.key === 'ArrowRight' && i >= 0 && list[i]._kind.values) {
        ev.preventDefault();
        choose(list[i]._kind, list[i]);
      }
      return;
    }
    ev.preventDefault();
    if (to < 0) find.focus();
    else list[Math.min(to, list.length - 1)]?.focus();
  };
  find.addEventListener('keydown', step);
  items.addEventListener('keydown', step);
  find.addEventListener('input', draw);

  // Typing the query: asked a moment after the keys stop (10 ms joins
  // what is typed at once).
  let timer = 0;
  typed.input.addEventListener('input', () => {
    clearTimeout(timer);
    timer = setTimeout(() => {
      text = typed.value;
      draw();
      set(text);
    }, 10);
  });

  const el = h('div', { class: 'filter' },
    h('label', { class: 'filter-head' }, icon('filter'), find),
    h('div', { class: 'filter-sep', role: 'separator' }),
    items,
    h('div', { class: 'filter-sep', role: 'separator' }),
    h('div', { class: 'filter-typed' }, h('label', { class: 'filter-query-label', for: typed.input.id }, 'Query'), typed.el),
    h('div', { class: 'filter-foot' },
      button('Save as a view', { kind: 'pill', onclick: save }),
      button('Clear', { kind: 'ghost', class: 'filter-clear', onclick: () => {
        text = '';
        typed.value = '';
        typed.say('');
        draw();
        clear();
      } })));
  draw();
  return {
    el,
    focus: find,
    update(next) {
      text = next;
      if (document.activeElement !== typed.input) typed.value = next;
      draw();
    },
    invalid: (message) => typed.say(message),
  };
}

