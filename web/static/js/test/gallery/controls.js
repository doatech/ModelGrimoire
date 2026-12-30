// Pill tabs, toggle chips, tags, selects, progress, the parts map, the
// road, pictures and marks.

import { kindMark } from '../../ui/icons.js';
import { partsMap } from '../../ui/parts.js';
import { thumb } from '../../ui/pictures.js';
import { pillTabs, toggleChip } from '../../ui/pilltabs.js';
import { progress } from '../../ui/progress.js';
import { road } from '../../ui/road.js';
import { select } from '../../ui/select.js';
import { stateMark } from '../../ui/states.js';
import { baseTag, tag } from '../../ui/tag.js';
import { free, group, states } from './gallery.js';

const BASES = [{ id: 'all', label: 'All', count: 162 }, { id: 'sdxl', label: 'SDXL', count: 96 }, { id: 'flux', label: 'Flux', count: 38 }];

const tabs = () => states('Pill tabs', 'One Tab stop; the arrows choose. A count after the words; the chosen tab’s in --count-on.', {
  columns: [{ label: 'At rest' }, { label: 'Pointer over', force: 'hover' }, { label: 'Pressed', force: 'active' }, { label: 'Keyboard focus', force: 'focus-visible' }, { label: 'Chosen', chosen: true }],
  lines: [{
    label: 'Base models',
    make: (c) => {
      const t = pillTabs({ label: 'Base models', tabs: BASES, chosen: c.chosen ? 'sdxl' : 'all' });
      const sdxl = t.el.querySelector('[data-id="sdxl"]');
      if (c.force) sdxl.dataset.force = c.force;
      return t.el;
    },
  }],
});

// The pill after a row of tabs that don't all fit, counting those out of
// view; open, its list of them.
const more = () => states('More tabs', 'After a row that doesn’t fit, faded at its cut edge: how many tabs are out of view, a pill whose list chooses one.', {
  columns: [{ label: 'At rest' }, { label: 'Pointer over', force: 'hover' }, { label: 'Pressed', force: 'active' }, { label: 'Keyboard focus', force: 'focus-visible' }, { label: 'Open', open: true }],
  lines: [{
    label: 'N more',
    make: (c) => {
      const b = pillTabs({ label: 'Base models', tabs: BASES, chosen: 'all' }).el.querySelector('.pill-more');
      b.hidden = false;
      b.querySelector('.pill-label').textContent = '3 more';
      if (c.force) b.dataset.force = c.force;
      if (c.open) b.setAttribute('aria-expanded', 'true');
      return b;
    },
  }],
});

const chips = () => states('Toggle chips', 'Display options’ “Show on each row”.', {
  columns: [{ label: 'Off' }, { label: 'Pointer over', force: 'hover' }, { label: 'Keyboard focus', force: 'focus-visible' }, { label: 'On', on: true }],
  lines: [{ label: 'Chip', make: (c) => toggleChip('Version', { on: Boolean(c.on) }) }],
});

const selects = () => states('Selects', 'A field with a chevron in a form, a small pill in a row or a popover; the list is a menu.', {
  columns: [{ label: 'At rest' }, { label: 'Pointer over', force: 'hover' }, { label: 'Keyboard focus', force: 'focus-visible' }],
  lines: [
    { label: 'In a form', make: () => select({ label: 'Layout', options: [{ value: 'comfy', label: 'ComfyUI' }, { value: 'forge', label: 'Forge or A1111' }], value: 'comfy' }).el },
    { label: 'Small', make: () => select({ label: 'Group by', small: true, options: [{ value: 'added', label: 'Date added' }, { value: 'kind', label: 'Kind' }], value: 'added' }).el },
  ],
});

const tags = () => group('Tags', 'A base model’s tag is plain, with no dot; a state’s starts with its shape.', [
  { label: 'base', show: baseTag('SDXL') },
  { label: 'new', show: tag('1.3 is out', { state: 'new' }) },
  { label: 'needs-you', show: tag('File missing', { state: 'needs-you' }) },
  { label: 'plain', show: tag('fp16') },
]);

const bars = () => group('Progress', 'A 4 bar, neutral: the state is the shape beside it. It moves over 200 ms, linearly.', [0, 0.4, 0.65, 1].map((f) => {
  const p = progress({ label: 'Scanning your models', value: f });
  return { label: `${f * 100} %`, show: p.el };
}));

// 57 parts: 38 done, then six on the way among three more done, as the
// Downloads board draws them.
const parts = () => {
  const map = partsMap();
  map.set(Array.from({ length: 57 }, (_, i) => {
    const done = i < 38 || [40, 43, 47].includes(i);
    const on = [38, 39, 41, 42, 44, 45].includes(i);
    return { start: i * 10, end: i * 10 + 10, done: done ? 10 : on ? 4 : 0, active: on };
  }));
  const steps = road();
  steps.set([
    { title: 'Found on Civitai', line: 'juggernautXL_v10.safetensors', state: 'done' },
    { title: 'Folder chosen', line: 'checkpoints / SDXL', state: 'done' },
    { title: 'Downloading', line: 'Over 16 connections', state: 'now' },
    { title: 'Check the file', line: 'Against the hash Civitai lists', state: 'todo' },
    { title: 'Add to your library', state: 'todo' },
  ]);
  // A step in hand that waits takes its state's shape.
  const waits = road();
  waits.set([
    { title: 'Choose a folder', state: 'now', shape: 'needs-you' },
    { title: 'Paused', state: 'now', shape: 'paused' },
    { title: 'Downloading', state: 'now', shape: 'waiting' },
  ]);
  map.el.classList.add('is-running');
  return free('The parts map and the road', 'A download’s parts, done, on the way and to come (breathing while it runs), named in words; its steps down a rail, the one in hand in --weight-medium, one that waits in its state’s shape.', map.el, steps.el, waits.el);
};

const pictures = () => group('Pictures', '28 squares in rows; one missing shows its kind’s shape.', [
  { label: 'picture', show: thumb({ src: 'favicon.svg' }) },
  { label: 'none: its kind', show: thumb({ kind: 'lora' }) },
  { label: 'adult, covered', show: thumb({ src: 'favicon.svg', covered: true }) },
  { label: 'being read', show: thumb({ reading: true }) },
]);

const marks = () => group('Marks', 'A shape with its words; the words say it, the shape is hidden from a screen reader.', [
  { label: 'state', show: stateMark('working', 'Downloading', { fraction: 0.6 }) },
  { label: 'turning', show: stateMark('working', 'Reading its header') },
  { label: 'state', show: stateMark('needs-you', 'Needs a key') },
  { label: 'kind', show: kindMark('checkpoint', 'Checkpoint') },
  { label: 'kind', show: kindMark('text_encoder', 'Text encoder') },
]);

export const controlsBoard = {
  id: 'controls',
  title: 'Choosing and showing',
  intro: 'Pill tabs, chips, selects, tags, progress, the parts map, the road, pictures and marks.',
  groups: () => [tabs(), more(), chips(), selects(), tags(), bars(), parts(), pictures(), marks()],
};
