// A model's page: the Overview's facts and collection tags, what copies, a
// covered picture, Details, the Metadata with its filter and training tags,
// and the picture large's bar and prompt, drawn by the page's own parts
// with fixed data.

import { h } from '../../core/dom.js';
import { detailsParts } from '../../places/model/details.js';
import { metaFilter, metadataList } from '../../places/model/lists.js';
import { keepParts } from '../../places/model/model.js';
import { overviewParts } from '../../places/model/overview.js';
import { tile } from '../../places/model/pictures.js';
import { setSwapped } from '../../ui/button.js';
import { infoParts, largeBar, pictureInfo } from '../../ui/pictures.js';
import { free, states } from './gallery.js';

const MODEL = {
  id: 1, name: 'Moonlit Forest', file: 'moonlit_forest_v12.safetensors', kind: 'lora', base: 'SDXL', precision: 'fp16', version: 'v1.2',
  size: 228455892, added: '2026-11-02T10:00:00Z', used: 14, source: 'civitai', linked: true, folder: { root: 'r1', path: 'loras/SDXL' },
  collections: [1, 2], service: { about: '' }, kindFrom: 'header', triggers: ['moonlit forest', 'soft glow'], strength: 0.8,
};
const act = {
  covered: () => false,
  kindLabel: () => 'LoRA',
  kindRoute: () => '#/library/kind/lora',
  collections: () => [{ id: 1, name: 'Favourites', favourites: true }, { id: 2, name: 'Night scenes' }],
  collectionHref: () => '#',
  noticeActions: () => [],
  place: () => 'loras / SDXL',
  layout: () => 'forge',
};
const s = { model: MODEL, pics: { items: [] }, versions: { items: [{ id: 1, version: 'v1.2' }, { id: 2, version: 'v1.0' }], newer: { state: 'update', name: 'v1.3' } },
  header: { format: 'safetensors', tensors: 1104, summary: { parameters: 57e6, precision: 'fp16' }, reason: 'Its tensors are LoRA weights for the SDXL UNet.', meta: {} } };
const part = (key, over = {}) => {
  const all = overviewParts({ ...s, ...over }, act, { urlOf: () => '' });
  const box = h('div');
  keepParts(box, all);
  return box.querySelector(`[data-part="${key}"]`);
};

// A LoRA's header with kohya's tag counts: the Metadata's training tags.
const TAGGED = { ...s.header, meta: { ss_network_module: 'networks.lora', ss_network_dim: '32', ss_num_epochs: '10', ss_output_name: 'moonlit',
  ss_tag_frequency: JSON.stringify({ '10_moon': { 'moonlit forest': 48, '1girl': 31, 'soft glow': 22, lantern: 9 }, '5_night': { 'moonlit forest': 12, 'night sky': 7 } }) } };
const metaAct = { ...act, metaFilter: () => metaFilter().el, clearMetaFilter: () => {} };
const meta = (over = {}) => metadataList({ ...s, header: TAGGED, metaQuery: '', ...over }, metaAct);

// What a sample came with, as a service sends it: the picture large's prompt.
const PICTURE = pictureInfo({ prompt: 'masterpiece, a lighthouse on a cliff at dusk, crashing waves, volumetric light', negativePrompt: 'lowres, blurry',
  steps: 30, sampler: 'DPM++ 2M Karras', cfgScale: 7, seed: 1234567890, Size: '832x1216', Model: 'sd_xl_base_1.0', 'Clip skip': '2' });

const COLUMNS = [{ label: 'At rest' }, { label: 'Pointer over', force: 'hover' }, { label: 'Pressed', force: 'active' }, { label: 'Keyboard focus', force: 'focus-visible' }];

const overview = () => states('The Overview’s facts and collections', 'Quiet 28 buttons, a label in --muted and its value; the collections it is in as 24 tags that show each.', {
  columns: COLUMNS,
  lines: [
    { label: 'Kind', make: (c) => {
      const el = part('facts');
      if (c.force) el.querySelector('button.model-fact').dataset.force = c.force;
      return el;
    } },
    { label: 'Collection', make: (c) => {
      const el = part('collections');
      if (c.force) el.querySelector('.model-collection:last-child').dataset.force = c.force;
      return el;
    } },
  ],
});

// What copies on a press answers "Copied" in its place, keeping its size.
const COPY_COLUMNS = [...COLUMNS, { label: 'Copied', copied: true }];
const copying = () => states('What copies', 'Trigger words and training tags as 24 tags that copy each; Copy as a prompt tag and Copy all as small pills; each says “Copied” in its place.', {
  columns: COPY_COLUMNS,
  lines: [
    { label: 'Trigger word', make: (c) => part('triggers', { copied: c.copied ? 'copy:trigger:0' : '' }).querySelector('.model-copy-tag') },
    { label: 'Training tag', make: (c) => meta({ copied: c.copied ? 'copy:tag:0' : '' }).find((el) => el.matches('.model-tags')).querySelector('.model-copy-tag') },
    { label: 'Copy as a prompt tag', make: (c) => part('triggers', { copied: c.copied ? 'copy:prompt-tag' : '' }).querySelector('[data-act="copy:prompt-tag"]') },
    { label: 'Copy all', make: (c) => part('triggers', { copied: c.copied ? 'copy:triggers' : '' }).querySelector('[data-act="copy:triggers"]') },
  ],
});

const filter = () => states('The Metadata’s filter', 'A 320 field over the keys, which narrows them and their values as it is typed.', {
  columns: [{ label: 'At rest' }, { label: 'Pointer over', force: 'hover' }, { label: 'Typing', force: 'focus' }, { label: 'Typed', typed: 'moon' }],
  lines: [{ label: 'Field', make: (c) => {
    const f = metaFilter();
    if (c.force) f.input.dataset.force = c.force;
    f.input.value = c.typed ?? '';
    return f.el;
  } }],
});

// The picture large's buttons: Copy prompt and Copy all say "Copied" in
// their place, the switch "Show the prompt" once it hid it.
const swapped = (b, c) => {
  setSwapped(b, Boolean(c.swapped));
  b.hidden = false;
  return b;
};
const largeButtons = () => states('The picture large’s buttons', 'Copy prompt and Copy all say “Copied” in their place; Show first says Shown first, and Hide the prompt Show the prompt, once pressed; each keeps its size.', {
  columns: [...COLUMNS, { label: 'Pressed and answered', swapped: true }],
  lines: [
    { label: 'Copy prompt', make: (c) => swapped(infoParts(PICTURE)[1].querySelector('.button'), c) },
    { label: 'Copy all', make: (c) => swapped(infoParts(PICTURE)[1].querySelector('.button:last-child'), c) },
    { label: 'Show first', make: (c) => {
      // Pressed, it is the picture the model is shown by: chosen.
      const b = swapped(largeBar().lead, c);
      b.classList.toggle('button-chosen', Boolean(c.swapped));
      b.classList.toggle('button-pill', !c.swapped);
      b.setAttribute('aria-pressed', String(Boolean(c.swapped)));
      return b;
    } },
    { label: 'Hide the prompt', make: (c) => swapped(largeBar().toggle, c) },
  ],
});

const large = () => {
  const bar = largeBar();
  bar.where.textContent = '2 of 11';
  bar.lead.hidden = false;
  bar.toggle.hidden = false;
  return free('The picture large’s bar and the prompt beside the picture', 'Where it is, Show first, Hide the prompt and the close along the layer’s top; what the picture came with in a 320 panel, selectable, over Copy prompt and Copy all.',
    h('div', { class: 'gallery-large-bar' }, bar.el), h('section', { class: 'picture-large-info' }, infoParts(PICTURE)));
};

const covered = () => states('A covered picture', 'Show on --pill-on, in --text-3; its name says it is covered.', {
  columns: [{ label: 'At rest' }, { label: 'Pointer over', force: 'hover' }, { label: 'Keyboard focus', force: 'focus-visible' }],
  lines: [{ label: 'Tile', make: (c) => {
    const t = tile({ index: 1, ready: true, cover: true }, { covered: true, label: 'Picture 2 of 11' });
    if (c.force) t.dataset.force = c.force;
    return h('div', { class: 'gallery-model-tile' }, t);
  } }],
});

// The Overview's top: its first picture large, what names it beside it,
// the rest under them.
const PICS = { items: Array.from({ length: 11 }, (_, i) => ({ index: i, id: `sample:${i}`, from: 'sample', type: 'image', ready: false, cover: false })) };
const top = () => free('The Overview’s top', 'The first picture as wide as three of the strip’s, its name, facts, trigger words and collections beside it; the rest 8 under, eight to a line, the eighth saying how many more.',
  h('div', { class: 'model-reading gallery-model-meta' }, part('top', { pics: PICS }), part('strip', { pics: PICS })));

const details = () => free('Details and the Metadata', 'The file and where it lives, a hand link tagged; the versions, this one tagged; a header summed up as facts, the filter, a LoRA’s training tags, then its keys in groups.',
  h('div', { class: 'model-pane gallery-model-pane' }, h('div', { class: 'pane-body' }, detailsParts({ ...s, versions: { items: [{ ...MODEL }, { ...MODEL, id: 2, version: 'v1.0' }], newer: { state: 'update', name: 'v1.3' } } }, act).map((p) => p.el))),
  h('div', { class: 'model-tab model-metadata gallery-model-meta' }, meta()));

export const modelBoard = {
  id: 'model',
  title: 'A model’s page',
  intro: 'The Overview’s top, its facts and collections, what copies, a covered picture, Details, the Metadata with its filter and training tags, and the picture large’s bar and prompt.',
  groups: () => [top(), overview(), copying(), covered(), details(), filter(), large(), largeButtons()],
};
