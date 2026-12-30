// Tidy up's plan, the right pane beside a picked list: nothing picked, a
// plan with a pick that can't be in it, and a plan while it applies; a
// picked list's row, its fix select saying what a pick would do until the
// row is picked; and Storage, a bar for each drive over the shares.

import { h } from '../../core/dom.js';
import { createPlanPane } from '../../places/tidy/plan.js';
import { drawPickRow } from '../../places/tidy/rows.js';
import { createStorage } from '../../places/tidy/storage.js';
import { free, stack } from './gallery.js';

const MB = 1024 * 1024;
const GB = 1024 * MB;
const PLAN = {
  confirm: 'gallery',
  frees: 412 * MB,
  steps: [
    { op: 'link', kind: 'space', id: 1, name: 'neon_noir', title: 'Link neon_noir', to: 'loras / Flux/neon_noir.safetensors', frees: 228 * MB,
      files: [{ name: 'neon_noir (copy).safetensors', does: 'link' }], checks: [] },
    { op: 'delete', kind: 'space', id: 2, name: 'moonlit_fp32', title: 'Delete moonlit_fp32', frees: 184 * MB,
      files: [{ name: 'moonlit_fp32.safetensors', does: 'trash' }, { name: 'moonlit_fp32.preview.png', does: 'trash' }],
      checks: [{ check: 'kept', text: 'Its fp16 copy, moonlit_fp16.safetensors, stays.' }] },
    { op: 'keep', kind: 'space', id: 3, name: 'ember_glow', title: 'Ignore ember_glow', frees: 0, files: [], checks: [] },
  ],
  refused: [{ kind: 'space', id: 4, name: 'ink_wash.safetensors', why: 'its copy kept is gone' }],
};

// pane is the plan's pane in a box of a panel's height, as view draws it.
function pane(view) {
  const ui = createPlanPane();
  ui.update(view);
  return h('div', { class: 'panel gallery-plan' }, h('div', { class: 'panel-main' }, ui.pane.el));
}

export const planSamples = () => free('Tidy up’s plan',
  'Nothing picked says only that; a plan says once that nothing changes until it is applied, then its steps, what can’t be in it, and at its foot what it frees and costs, a fact a line. While it applies the step in hand turns, and the foot says how far.',
  pane({ state: 'idle' }),
  pane({ state: 'ready', plan: PLAN }),
  pane({ state: 'ready', plan: PLAN, applying: { done: 1, total: 3, freed: 228 * MB } }));

// row is a Free up space row as the list draws it.
function row(picked, { fix = 'link', force = '' } = {}) {
  const el = h('div', { role: 'row' });
  drawPickRow(el, { id: 1, kind: 'space', name: 'neon_noir (copy)', why: 'Copy of neon_noir.safetensors in loras / Flux', folder: null, place: 'loras / backup',
    fixes: ['link', 'delete', 'keep'], frees: 228 * MB, model: { name: 'neon_noir (copy)', kind: 'lora', size: 228 * MB } },
  { picked, fix, locked: false }, { pics: { url: () => '', cover: true } });
  if (force) el.dataset.force = force;
  return el;
}

export const pickRows = () => stack('Tidy up’s rows', 'Before a row is picked its fix select says, quietly, the fix a pick would give it; picked, the fix it takes in its colour.', [
  { of: 'pick row', label: 'Not picked', make: () => row(false) },
  { of: 'pick row', label: 'Pointer over', make: () => row(false, { force: 'hover' }) },
  { of: 'pick row', label: 'Picked', make: () => row(true) },
  { label: 'Another fix chosen', make: () => row(true, { fix: 'delete' }) },
]);

// Storage as the place draws it: two drives, the library most of one and a
// sliver of the other, then the kinds' shares.
const WHERE = {
  total: { count: 214, size: 312 * GB },
  roots: [{ root: 'r1', label: 'Main', count: 206, size: 311 * GB }, { root: 'r2', label: 'Fast', count: 8, size: GB }],
  kinds: [{ kind: 'checkpoint', count: 18, size: 221 * GB }, { kind: 'lora', count: 162, size: 37 * GB }, { kind: 'vae', count: 9, size: 3 * GB }, { kind: 'embedding', count: 25, size: 0.2 * GB }],
  bases: [], folders: [], rest: null, largest: [],
};
const SPACE = [
  { root: 'r1', drive: 'D:', free: 412 * GB, total: 1863 * GB },
  { root: 'r2', drive: 'E:', free: 180 * GB, total: 476 * GB },
];
const LABELS = { checkpoint: 'Checkpoints', lora: 'LoRAs', vae: 'VAEs', embedding: 'Embeddings' };

function storage() {
  const s = createStorage({ go: () => {}, pics: { url: () => '' } });
  // Drawn once it is in the page, where its tokens have values.
  requestAnimationFrame(() => s.draw(WHERE, '', { kindLabel: (k) => LABELS[k] ?? k, roots: [], space: SPACE }));
  return h('div', { class: 'panel gallery-panel' }, s.drives, s.el);
}

export const storageSamples = () => free('Tidy up’s Storage',
  'A summary for each drive the library is on: the library’s bytes there, over a bar of them, the drive’s other files and free, said as facts in the bar’s order; then the shares, the largest filling the column.',
  storage());
