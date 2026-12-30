// The States board: buttons in their states, what each colour means, tick
// boxes, switches and choices, fields, and rows.

import { h } from '../../core/dom.js';
import { button, iconButton, setBusy } from '../../ui/button.js';
import { field } from '../../ui/field.js';
import { kindMark } from '../../ui/icons.js';
import { thumb } from '../../ui/pictures.js';
import { nameField } from '../../places/library/filter.js';
import { drawTile, identifyingMark, pictureBox } from '../../places/library/rows.js';
import { drawRow } from '../../ui/rows.js';
import { segmented } from '../../ui/segmented.js';
import { stateMark } from '../../ui/states.js';
import { radio, tickBox, toggle } from '../../ui/switch.js';
import { baseTag } from '../../ui/tag.js';
import { force, group, stack, states } from './gallery.js';

export const STATES = [
  { label: 'At rest' },
  { label: 'Pointer over', force: 'hover' },
  { label: 'Pressed', force: 'active' },
  { label: 'Keyboard focus', force: 'focus-visible' },
  { label: 'Not available', disabled: true },
];

// Busy: the working circle in the icon's place, or the words breathing.
const busy = (el, c) => {
  if (c.busy) setBusy(el, true);
  return el;
};

const buttons = () => states('Buttons', 'One light button a screen, for the thing most likely wanted. Red words only where files are deleted. Nothing changes size.', {
  columns: [...STATES, { label: 'Busy', busy: true }],
  lines: [
    ['Main', 'main', 'Download'],
    ['Pill', 'pill', 'Filter'],
    ['Ghost', 'ghost', 'Skip'],
    ['Danger', 'danger', 'Delete'],
    ['Chosen', 'chosen', 'Cancel'],
    ['Small, with an icon', 'pill', 'Add to collection', 'plus', true],
  ].map(([label, kind, words, icon = '', small = false]) => ({
    label,
    make: (c) => busy(button(words, { kind, icon, small, disabled: c.disabled, why: c.disabled ? 'Tick the box first' : '' }), c),
  })),
});

const iconButtons = () => states('Icon buttons', 'Named by their tooltip; on, in --text.', {
  columns: [...STATES, { label: 'On', on: true }, { label: 'Busy', busy: true }],
  lines: [
    { label: '28', make: (c) => busy(iconButton('star', 'Add to Favourites', { disabled: c.disabled, 'aria-pressed': c.on ? 'true' : null }), c) },
    { label: '24', make: (c) => busy(iconButton('close', 'Close', { small: true, disabled: c.disabled, 'aria-pressed': c.on ? 'true' : null }), c) },
  ],
});

const colours = () => group('What each colour means', 'Colour is only ever a state; each state has its own shape as well, so it reads without colour too.', [
  { label: 'working', show: stateMark('working', 'Working on it', { fraction: 0.4 }) },
  { label: 'done', show: stateMark('done', 'Done and checked') },
  { label: 'needs-you', show: stateMark('needs-you', 'Needs you') },
  { label: 'waiting', show: stateMark('waiting', 'Waiting its turn') },
  { label: 'paused', show: stateMark('paused', 'Paused') },
  { label: 'new', show: stateMark('new', 'Something new') },
  { label: 'selected', show: stateMark('selected', 'Selected, or on') },
  { label: 'deletes', show: stateMark('deletes', 'Deletes a file') },
  { label: 'kind', show: kindMark('lora', 'Kinds of model') },
]);

const choices = () => states('Tick boxes, switches and choices', 'Each has a 24 px target, its words and all.', {
  columns: [{ label: 'Off' }, { label: 'On', on: true }, { label: 'Some', some: true }, { label: 'Keyboard focus', force: 'focus-visible' }, { label: 'Not available', disabled: true }],
  lines: [
    { label: 'Tick box', make: (c) => focusOn(tickBox({ words: 'Portraits', checked: c.on, some: c.some, disabled: c.disabled }), c) },
    { label: 'Switch', make: (c) => (c.some ? null : focusOn(toggle({ words: 'Link files that match', on: c.on, disabled: c.disabled }), c)) },
    { label: 'Radio', make: (c) => (c.some ? null : focusOn(radio({ name: `radio-${++radios}`, value: 'a', words: 'Chosen', checked: c.on, disabled: c.disabled }), c)) },
    {
      label: 'Segmented',
      make: (c) => {
        if (c.some || c.disabled) return null;
        const s = segmented({ label: 'Layout', options: [{ value: 'comfy', label: 'ComfyUI' }, { value: 'forge', label: 'Forge or A1111' }], value: c.on ? 'forge' : 'comfy' });
        if (c.force) force(s.el, c.force, s.el.querySelector('[tabindex="0"]'));
        return s.el;
      },
    },
  ],
});

// The state is forced on the input, not the label round it.
let radios = 0;
const focusOn = ({ el, input }, c) => {
  if (c.force) input.dataset.force = c.force;
  return el;
};

const limit = (v) => (v === '' || /^[1-9]\d*$/.test(v) ? '' : 'Use 1 or more, or leave it empty for no limit.');

const fields = () => states('Fields', 'At rest, typing, and a value that can’t be used, said under it.', {
  columns: [{ label: 'At rest' }, { label: 'Typing', force: 'focus' }, { label: 'Can’t be used', value: '0', apart: true }, { label: 'A hint', hint: 'MB/s, or empty for no limit', apart: true }],
  lines: [
    {
      label: 'Field',
      make: (c) => {
        const f = field({ label: 'Speed limit', placeholder: 'Speed limit', value: c.force ? '25' : c.value ?? '', hint: c.hint ?? '', check: limit });
        if (c.value) f.validate();
        if (c.force) f.input.dataset.force = c.force;
        return f.el;
      },
    },
    {
      // The Library's, in its tab row: a pill, 200 wide. Typing shows
      // round the field, which holds focus inside it.
      label: 'Filter by name',
      make: (c) => {
        if (c.apart) return null;
        const f = nameField();
        f.el.style.width = '200px';
        if (c.force) {
          f.input.value = 'moonlit';
          f.el.dataset.force = 'focus-within';
        }
        return f.el;
      },
    },
    {
      label: 'In mono',
      make: (c) => {
        const f = field({ label: 'Query', placeholder: 'kind:lora unused:90d', mono: true, value: c.value ? 'kind:' : c.force ? 'kind:lora' : '', hint: c.hint ?? '', check: (v) => (v === 'kind:' ? 'Say which kind: kind:lora.' : '') });
        if (c.value) f.validate();
        if (c.force) f.input.dataset.force = c.force;
        return f.el;
      },
    },
  ],
});

// A row of the Library's, as the board draws it.
const libraryRow = (opts) => {
  const el = h('div', { role: 'row' });
  drawRow(el, {
    picture: thumb({ src: 'favicon.svg' }),
    name: 'Moonlit Forest',
    line: 'v1.2',
    buttons: [{ icon: 'star', label: 'Add to Favourites' }, { icon: 'plus', label: 'Add to collection' }, { icon: 'more', label: 'More' }],
    tags: [baseTag('SDXL')],
    size: '218 MB',
    date: 'Today',
    cls: 'library-row',
    ...opts,
  });
  el.tabIndex = 0;
  return el;
};

// The Library's row while models are selected: the box in its picture
// square's place, so nothing moves.
const selectingRow = (opts) => libraryRow({ selecting: true, picture: pictureBox({ name: 'Moonlit Forest', kind: 'lora' }, { pic: 'favicon.svg', selected: opts.selected }), ...opts });

const rows = () => stack('Rows', 'At rest, pointer over, selected, keyboard focus, still being read. Selecting shows every row’s box in its picture square. While a model is identified its line says where it stands.', [
  { of: 'row', label: 'At rest', make: () => libraryRow({}) },
  { of: 'row', label: 'Pointer over', force: 'hover', make: () => libraryRow({}) },
  { of: 'row', label: 'Keyboard focus', force: 'focus-visible', make: () => libraryRow({}) },
  { of: 'row', label: 'Its menu open', make: () => libraryRow({ menu: true }) },
  { of: 'row', label: 'Being identified', shared: true, make: () => libraryRow({ line: identifyingMark('now') }) },
  { of: 'row', label: 'Waiting to be identified', shared: true, make: () => libraryRow({ line: identifyingMark('waiting') }) },
  { of: 'row', label: 'Selecting', shared: true, make: () => selectingRow({}) },
  { of: 'row', label: 'Selected', shared: true, make: () => selectingRow({ selected: true }) },
  { of: 'row', label: 'Selected, with focus', shared: true, force: 'focus-visible', make: () => selectingRow({ selected: true }) },
  { of: 'row, picking', label: 'Picking (Tidy up)', make: () => libraryRow({ box: true }) },
  { of: 'row, picking', label: 'Picked (Tidy up)', make: () => libraryRow({ box: true, picked: true }) },
  { label: 'Still being read', make: () => libraryRow({ picture: thumb({ reading: true }), name: 'ember_glow.safetensors', line: 'Reading its header', reading: true }) },
  { label: 'Dimmed', make: () => libraryRow({ dimmed: true, line: 'Stays where it is: a file called neon_noir.safetensors is there already' }) },
  { label: 'Compact, 36', make: () => libraryRow({ compact: true }) },
]);

// A tile of the Pictures view's, as the board draws it, 160 wide.
const libraryTile = (opts) => {
  const el = h('div', { class: 'tile' });
  drawTile(el, { id: 1, name: 'Moonlit Forest', kind: 'lora', base: 'SDXL', precision: 'fp16', size: 228589568, favourite: false },
    { show: ['base', 'precision', 'size'], pic: 'favicon.svg', ...opts });
  el.tabIndex = 0;
  const line = h('div', { class: 'tiles-line' }, el);
  line.style.setProperty('--tile-w', '160px');
  line.style.setProperty('--tile-picture-h', '213px');
  return line;
};

const forceTile = (line, state) => force(line, state, line.firstChild);

const tiles = () => stack('Tiles', 'The Pictures view’s tiles take the rows’ states: under the pointer a ring 2 out, the box and the buttons. One with no picture shows its kind’s shape and name.', [
  { of: 'tile', label: 'At rest', make: () => libraryTile({}) },
  { of: 'tile', label: 'Pointer over', make: () => forceTile(libraryTile({}), 'hover') },
  { of: 'tile', label: 'Keyboard focus', make: () => forceTile(libraryTile({}), 'focus-visible') },
  { of: 'tile', label: 'Its menu open', make: () => libraryTile({ menu: true }) },
  { of: 'tile', label: 'Being identified', shared: true, make: () => libraryTile({ identifying: 'now' }) },
  { of: 'tile', label: 'Waiting to be identified', shared: true, make: () => libraryTile({ identifying: 'waiting' }) },
  { of: 'tile', label: 'Selecting', make: () => libraryTile({ box: true }) },
  { of: 'tile', label: 'Selected', make: () => libraryTile({ box: true, selected: true }) },
  { of: 'tile, no picture', label: 'No picture', make: () => libraryTile({ pic: '', kind: 'LoRA' }) },
  { of: 'tile, no picture', label: 'No picture, pointer over', make: () => forceTile(libraryTile({ pic: '', kind: 'LoRA' }), 'hover') },
  { of: 'tile, no picture', label: 'No picture, selected', make: () => libraryTile({ pic: '', kind: 'LoRA', box: true, selected: true }) },
]);

export const statesBoard = {
  id: 'states',
  title: 'Controls and their states',
  intro: 'Every state changes colour or edge only. Nothing changes size.',
  groups: () => [buttons(), iconButtons(), colours(), choices(), fields(), rows(), tiles()],
};
