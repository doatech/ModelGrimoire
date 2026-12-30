// Display options (docs/design.md, "Library", Display options): a 320
// popover under its pill, three rows (Group by, Order by, Row height) each
// with a small select, then "Show on each row" and the parts as toggle chips;
// in the Pictures view only Order by and the parts a tile draws. The Library
// keeps one set in ui-state's display, and a saved view its own; a part
// turned on or off draws the rows again, and a change of Group by, Order by
// or Row height asks the list again.

import { h } from '../../core/dom.js';
import { toggleChip } from '../../ui/pilltabs.js';
import { select } from '../../ui/select.js';
import { PARTS, SHOWN, TILE_PARTS } from './rows.js';

export const GROUPS = [
  { value: 'added', label: 'Date added' },
  { value: 'kind', label: 'Kind' },
  { value: 'base', label: 'Base model' },
  { value: 'folder', label: 'Folder' },
  { value: 'none', label: 'None' },
];

export const ORDER_CHOICES = [
  { value: 'newest', label: 'Newest first' },
  { value: 'oldest', label: 'Oldest first' },
  { value: 'name', label: 'Name' },
  { value: 'size', label: 'Largest first' },
  { value: 'used', label: 'Last used' },
];

export const HEIGHTS = [
  { value: 'comfortable', label: 'Comfortable' },
  { value: 'compact', label: 'Compact' },
];

export const DEFAULTS = { layout: 'list', group: 'added', order: 'newest', height: 'comfortable', show: SHOWN };

// SHAPE is the version of the defaults a view's choices are kept against.
// A row's parts were kept whole, so one kept before a part was on at first
// never had it: reading one older than a version turns on what that
// version turned on, once, and it is kept from then on as the person
// leaves it. 1 turned on Precision, 2 Kind.
export const SHAPE = 2;
const TURNED_ON = [[1, ['precision']], [2, ['kind']]];

// showOf is a kept view's parts, with those turned on since it was kept.
function showOf(d) {
  const kept = d.show.filter((id) => PARTS.some((p) => p.id === id));
  const since = Number.isInteger(d.version) ? d.version : 0;
  const added = TURNED_ON.filter(([v]) => v > since).flatMap(([, ids]) => ids).filter((id) => !kept.includes(id));
  return PARTS.map((p) => p.id).filter((id) => kept.includes(id) || added.includes(id));
}

// LIBRARY is the name the Library's Display options are kept by: one set
// for every item of its sidebar, so the list keeps its shape from one to
// the next. A saved view keeps its own by its address (viewName) once they
// are changed there, the Library's till then. Each address kept its own
// before: All models' ('/library') is the set the Library starts from.
export const LIBRARY = 'library';
export const viewName = (hash) => hash.replace(/^#/, '');
export const displayName = (r, hash) => (r.item === 'view' ? viewName(hash) : LIBRARY);

// displayOf is the Display options kept by a name, the defaults where none
// are kept or a kept one is out of range.
export function displayOf(ui, name) {
  const kept = ui.display ?? {};
  const d = kept[name] ?? kept[LIBRARY] ?? kept['/library'] ?? {};
  const pick = (v, list, def) => (list.some((x) => x.value === v) ? v : def);
  return {
    layout: d.layout === 'pictures' ? 'pictures' : 'list',
    group: pick(d.group, GROUPS, DEFAULTS.group),
    order: pick(d.order, ORDER_CHOICES, DEFAULTS.order),
    height: pick(d.height, HEIGHTS, DEFAULTS.height),
    show: Array.isArray(d.show) ? showOf(d) : [...DEFAULTS.show],
    version: SHAPE,
  };
}

// keep saves the Display options kept by a name, change made to what they
// are; the map keeps at most 200 names, the oldest kept dropped first.
export function keep(app, name, change) {
  app.saveUi((u) => {
    const now = { ...displayOf(u, name), ...change };
    const rest = Object.entries(u.display ?? {}).filter(([k]) => k !== name).slice(-199);
    return { display: Object.fromEntries([...rest, [name, now]]) };
  });
}

// displayPopover is the popover's content for a set of Display options:
// changed(change) hears each choice, as the person makes it. The Pictures
// view is never grouped and its tiles are one height, so it offers Order by
// and the parts a tile draws.
export function displayPopover(d, changed) {
  const row = (label, options, value, key) => h('div', { class: 'display-row' }, h('span', { class: 'display-label' }, label),
    select({ label, options, value, small: true, onchange: (v) => changed({ [key]: v }) }).el);
  const tiles = d.layout === 'pictures';
  const offered = tiles ? PARTS.filter((p) => TILE_PARTS.includes(p.id)) : PARTS;
  const heading = tiles ? 'Show on each tile' : 'Show on each row';
  let show = [...d.show];
  const chips = offered.map((p) => toggleChip(p.label, {
    on: show.includes(p.id),
    onchange: (on) => {
      show = on ? PARTS.map((x) => x.id).filter((id) => id === p.id || show.includes(id)) : show.filter((id) => id !== p.id);
      changed({ show });
    },
  }));
  return h('div', { class: 'display' },
    tiles ? null : row('Group by', GROUPS, d.group, 'group'),
    row('Order by', ORDER_CHOICES, d.order, 'order'),
    tiles ? null : row('Row height', HEIGHTS, d.height, 'height'),
    h('div', { class: 'display-sep', role: 'separator' }),
    h('div', { class: 'display-label display-show' }, heading),
    h('div', { class: 'display-chips', role: 'group', 'aria-label': heading }, chips));
}
