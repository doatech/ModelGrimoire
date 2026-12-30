// What floats: a menu, the list beside it, a select's list, a popover, a
// tooltip, and dialogs, drawn where they are rather than shown, so the
// gallery isn't made inert.

import { h } from '../../core/dom.js';
import { displayPopover } from '../../places/library/display.js';
import { SHOWN } from '../../places/library/rows.js';
import { middle } from '../../core/format.js';
import { marked } from '../../core/match.js';
import { drawMarked, folderMarked } from '../../frame/search.js';
import { dialogElement, dialogRow } from '../../ui/dialog.js';
import { field } from '../../ui/field.js';
import { icon } from '../../ui/icons.js';
import { menuElement } from '../../ui/menu.js';
import { thumb } from '../../ui/pictures.js';
import { facts } from '../../ui/rows.js';
import { free } from './gallery.js';

const rowMenu = () => {
  const m = menuElement([
    [{ label: 'Open', icon: 'file', action: 'model.open' }],
    [{ label: 'Add to Favourites', icon: 'star' }, { label: 'Add to collection', icon: 'plus', items: [[]] }, { label: 'Move…', icon: 'folder' }, { label: 'Rename the file', icon: 'pencil', action: 'model.rename' }],
    [{ label: 'Check for updates', icon: 'arrowDown' }, { label: 'Identify', icon: 'search' }, { label: 'Identify from a link…', icon: 'link' }, { label: 'Show in folder', icon: 'external' }],
    [{ label: 'Mark', icon: 'flag', items: [[]] }, { label: 'Delete…', icon: 'trash', action: 'model.delete', danger: true }],
  ], { label: 'Ember Glow' });
  m.items[0].classList.add('is-current');
  return m.el;
};

// The list beside Mark: keep or remove, then Adult, ticked on one that is.
const markMenu = () => {
  const m = menuElement([
    [{ label: 'Keep' }, { label: 'Remove' }, { label: 'Clear the mark' }],
    [{ label: 'Adult', icon: 'eyeOff', checked: true, toggle: true }],
  ], { label: 'Mark' });
  m.items[3].classList.add('is-current');
  return m.el;
};

const selectionMenu = () => {
  const m = menuElement([
    [{ label: 'Move 3…', icon: 'folder' }, { label: 'Add to collection', icon: 'plus', items: [[]] }],
    [{ label: 'More', icon: 'more', items: [[]] }],
    [{ label: 'Rename the file', icon: 'pencil', action: 'model.rename', disabled: true, why: 'Renames one model at a time' }, { label: 'Delete 3…', icon: 'trash', action: 'model.delete', danger: true }],
  ], { label: '3 selected' });
  m.items[2].classList.add('is-current');
  return m.el;
};

// A done download's menu: an item with no icon keeps the icon's place.
const doneMenu = () => menuElement([
  [{ label: 'Open', action: 'download.open' }, { label: 'Show in folder', icon: 'folder' }],
  [{ label: 'Remove from the list', action: 'download.remove' }],
], { label: 'Paper Cutout' }).el;

const selectList = () => {
  const m = menuElement([['Date added', 'Kind', 'Base model', 'Folder', 'None'].map((label, i) => ({ label, checked: i === 0 }))], { list: true, label: 'Group by' });
  m.items[0].classList.add('is-current');
  return m.el;
};

// The add box's file select: a size at the right of each choice, after a
// tag for the one used last or a pickle.
const fileList = () => {
  const m = menuElement([[
    { label: 'fp16', end: '6.46 GB', checked: true, tag: { words: 'Last used' } },
    { label: 'fp32', end: '12.9 GB', checked: false },
    { label: 'fp16', end: '6.46 GB', checked: false, tag: { words: 'Pickle', state: 'needs-you' } },
  ]], { list: true, label: 'File' });
  return m.el;
};

// Display options as the Library draws them: in the List, and in the
// Pictures view with Order by and what a tile draws.
const display = (layout) => h('div', { class: 'popover', role: 'dialog', 'aria-label': 'Display options' },
  displayPopover({ layout, group: 'added', order: 'newest', height: 'comfortable', show: SHOWN }, () => {}));

const tooltip = () => h('div', { class: 'gallery-row-of' },
  h('div', { class: 'tooltip', role: 'tooltip' }, 'Add to Favourites'),
  h('div', { class: 'tooltip', role: 'tooltip' }, 'Back to Library', h('span', { class: 'tooltip-key' }, 'Alt+←')),
  h('div', { class: 'tooltip', role: 'tooltip' }, 'Paper Cutout Style for Interiors and Product Shots, v12 by foldedpaper'));

// Search's results as it draws them for "lora": what matched marked, the
// first current; then its foot.
const searchResults = () => {
  const row = (current, kind, lead, title, words) => h('div', { class: ['search-row', `search-row-${kind}`], role: 'option', 'aria-selected': String(current) },
    lead, title, h('span', { class: 'search-words' }, words));
  return h('div', { class: 'search' },
    h('div', { class: 'search-list', role: 'listbox', 'aria-label': 'Results' },
      h('div', { class: 'search-group', role: 'group' }, h('div', { class: 'search-label' }, 'Models', h('span', { class: 'search-count' }, '2')),
        row(true, 'model', thumb({ kind: 'lora' }), h('span', { class: 'search-name' }, drawMarked(marked('lora', 'lcm_lora_sd15'))),
          facts(['LoRA', { words: 'loras / SD1.5', icon: 'folder' }])),
        row(false, 'model', thumb({ kind: 'lora' }), h('span', { class: 'search-name' }, drawMarked(marked('lora', 'Flux Realism Lora'))),
          facts(['LoRA', { words: 'loras / Flux', icon: 'folder' }]))),
      h('div', { class: 'search-group', role: 'group' }, h('div', { class: 'search-label' }, 'Folders and collections', h('span', { class: 'search-count' }, '1')),
        row(false, 'place', icon('folder'), h('span', { class: 'search-title' }, drawMarked(folderMarked('lora', { root: 'r1', path: 'loras/SDXL' }))), '5 models'))),
    h('div', { class: 'search-foot' }, facts(['↑↓ to move', 'Enter to open', 'Esc to close'])));
};

const ROWS = [
  ['neon_noir', 'With its preview', '306 MB'],
  ['Soft Portrait', 'soft_portrait.safetensors and its preview', '144 MB'],
  ['Paper Cutout', 'paper_cutout_v12.safetensors, its preview and record', '228 MB'],
];

// A Delete row as deleteDialog draws it: its files, then its folder on a
// line of its own.
const deleteRow = ([name, line, end], where) => {
  const row = dialogRow({ lead: thumb({ src: 'favicon.svg' }), name, line, end });
  row.querySelector('.dialog-row-words').append(h('span', { class: 'dialog-row-line' }, facts([{ words: where, icon: 'folder' }])));
  return row;
};

const deleteDialog = () => dialogElement({
  title: 'Delete 3 models?',
  line: 'Their files go to the Recycle Bin on D:, so you can get them back.',
  width: 'list',
  body: ROWS.map((r) => deleteRow(r, 'loras / SDXL')),
  summary: '678 MB in 7 files',
  action: { label: 'Delete 3 models', kind: 'danger' },
  alert: true,
}).el;

const forGood = () => dialogElement({
  title: 'Delete 3 models for good?',
  line: 'Drive E: has no Recycle Bin, so these files can’t be brought back.',
  width: 'list',
  body: ROWS.map((r) => deleteRow(r, middle('E:\\forge\\models\\Lora\\SDXL\\styles\\portraits\\soft and warm\\kept for later', 72))),
  summary: '678 MB in 7 files',
  action: { label: 'Delete for good' },
  forGood: 'I understand these 7 files are deleted for good',
}).el;

const nameDialog = () => {
  const f = field({ words: 'Name', value: 'Not used in 90 days', check: () => '' });
  return dialogElement({ title: 'Save as a view', line: 'It joins Views in the sidebar.', body: [f.el], action: { label: 'Save' } }).el;
};

export const layersBoard = {
  id: 'layers',
  title: 'What floats',
  intro: 'Menus, popovers and tooltips over the page; dialogs on the stage, the action first and Cancel last.',
  groups: () => [
    free('Menus', 'Groups of four or fewer under lines; a › for a list beside it; Delete in red; the key that does an item at its right. A select’s list ticks its choice, a tag before its end where one says more; a mark is ticked while it is on.', rowMenu(), markMenu(), selectionMenu(), doneMenu(), selectList(), fileList()),
    free('Popover', 'Display options: a menu’s surface with controls in it; in the Pictures view, Order by and what a tile draws.', display('list'), display('pictures')),
    free('Tooltips', '24 tall, 6 below their control; the key that does it after its name; a long name wraps at 280.', tooltip()),
    free('Search', 'What matched in a name in --text, the rest of it --text-3, never bolder; the current result on --ghost-hover; the keys in its foot.', searchResults()),
    free('Dialogs', 'Deleting starts on Cancel. Deleting for good has a red edge and a box to tick before it can run.', deleteDialog(), forGood(), nameDialog()),
  ],
};
