// Our own line drawings (docs/design.md, "Icons"), each as the canvas draws
// it: on a 16 grid, a 1.5 stroke with round caps and joins, in currentColor,
// hidden from screen readers (the button or the words beside one name it).
// A few small ones have a grid of their own, so their stroke is still 1.5 at
// the size they are drawn: the chevrons on 10, a group's caret on 8, pause
// and resume on 12. Filled: the favourite star, More's dots, the caret, pause
// and resume. The state shapes are states.js's.

import { h, svg } from '../core/dom.js';

const path = (d) => ['path', { d }];
const circle = (cx, cy, r) => ['circle', { cx, cy, r }];
const rect = (x, y, width, height, rx) => ['rect', { x, y, width, height, rx }];

// Each drawing: its parts, and its grid and fill where they aren't 16 and a
// stroke. Named for what it shows where one serves several places.
const DRAWINGS = {
  // The app's mark, at the head of first run.
  mark: { parts: [path('M4 3.2h5.2A2.8 2.8 0 0 1 12 6v6.8H6.8A2.8 2.8 0 0 1 4 10z'), path('M4 10a2.8 2.8 0 0 1 2.8-2.8H12')] },

  // The rail's places. Tiles is the Library, the Pictures view, the
  // Pictures settings and a picture's file; broom is Tidy up; sliders is
  // Display options and the Advanced settings.
  tiles: { parts: [rect(2.5, 2.5, 4.5, 4.5, 1.2), rect(9, 2.5, 4.5, 4.5, 1.2), rect(2.5, 9, 4.5, 4.5, 1.2), rect(9, 9, 4.5, 4.5, 1.2)] },
  download: { parts: [path('M8 2.5v8M4.8 7.6L8 10.6l3.2-3M3 13.5h10')] },
broom: { parts: [path('M13.4 2.6L9 7M6.4 6.2l3.4 3.4M6.4 6.2C4.6 6.5 3.2 7.8 2.4 10.4l3.2 3.2c2.6-.8 3.9-2.2 4.2-4M4.6 10.2l-.9 1.5M6.6 11.4l-1 2.2')] },
  tray: { parts: [path('M2.5 9.5h3l1 1.8h3l1-1.8h3M3.2 9.5L4.6 4h6.8l1.4 5.5v2.3a1.2 1.2 0 0 1-1.2 1.2H4.4a1.2 1.2 0 0 1-1.2-1.2z')] },
  search: { parts: [circle(7, 7, 4.3), path('M10.2 10.2l3.3 3.3')] },
  sliders: { parts: [path('M2.5 5h6M12 5h1.5M2.5 11h1.5M7.5 11h6'), circle(10.2, 5, 1.7), circle(5.8, 11, 1.7)] },

  // The sidebar. Layers is All models, the Library settings, Storage and a
  // scan; clock is Recently added, History and About; filter is a saved
  // view and Filter; folder is a folder on disk, Move and
  // Show in folder; file is a file, the Log and Leftovers.
  layers: { parts: [path('M8 2.2l5.6 3-5.6 3-5.6-3zM2.4 8.1l5.6 3 5.6-3M2.4 10.9l5.6 3 5.6-3')] },
  star: { parts: [path('M8 2l1.9 3.9 4.3.6-3.1 3 .7 4.3L8 11.8l-3.8 2 .7-4.3-3.1-3 4.3-.6z')] },
  clock: { parts: [circle(8, 8, 5.5), path('M8 5v3.2l2 1.3')] },
  filter: { parts: [path('M2.5 4.5h11M4.5 8h7M6.5 11.5h3')] },
  folder: { parts: [path('M2.2 5a1.2 1.2 0 0 1 1.2-1.2h2.8l1.4 1.6h5a1.2 1.2 0 0 1 1.2 1.2v5.6a1.2 1.2 0 0 1-1.2 1.2H3.4a1.2 1.2 0 0 1-1.2-1.2z')] },
  file: { parts: [path('M4 2.8h6l2.5 2.5v7.9H4zM6 7h4.5M6 9.5h4.5')] },

  // One drawing for each action, the same in every menu: trash is Delete,
  // pencil Rename, eyeOff Hide and Mark as adult, pin a view pinned to the
  // sidebar, flag a model's marks; gear is Settings, bolt its Automatic
  // rules and key Accounts. The
  // bookmark is a collection, never a folder on disk.
  collection: { parts: [path('M4.5 2.8h7v10.7L8 11l-3.5 2.5z')] },
  trash: { parts: [path('M2.8 4.5h10.4M6.3 4.5V3h3.4v1.5M4.2 4.5l.6 8.3a1 1 0 0 0 1 .9h4.4a1 1 0 0 0 1-.9l.6-8.3M6.8 7v4M9.2 7v4')] },
  pencil: { parts: [path('M10.6 2.9l2.5 2.5-7.4 7.4-3.1.6.6-3.1zM9.2 4.3l2.5 2.5')] },
  eyeOff: { parts: [path('M2.5 2.5l11 11M6.6 4.2A6.4 6.4 0 0 1 8 4c3.4 0 5.5 4 5.5 4a10.6 10.6 0 0 1-1.6 2.1M4.3 5.3C3.1 6.3 2.5 8 2.5 8s2.1 4 5.5 4c1 0 1.9-.3 2.6-.8M6.9 6.9a1.6 1.6 0 0 0 2.2 2.2')] },
  pin: { parts: [path('M8 10.5v3.3M5.2 2.5h5.6M6.2 2.5v3.6L4.2 8.6v1.9h7.6V8.6l-2-2.5V2.5')] },
  flag: { parts: [path('M3.5 13.8V2.6M3.5 3h8.7l-2 3 2 3H3.5')] },
  gear: { parts: [circle(8, 8, 1.9), path('M6.6 3.5L7.0 2.0L9.0 2.0L9.4 3.5L10.2 3.8L11.5 3.0L13.0 4.5L12.2 5.8L12.5 6.6L14.0 7.0L14.0 9.0L12.5 9.4L12.2 10.2L13.0 11.5L11.5 13.0L10.2 12.2L9.4 12.5L9.0 14.0L7.0 14.0L6.6 12.5L5.8 12.2L4.5 13.0L3.0 11.5L3.8 10.2L3.5 9.4L2.0 9.0L2.0 7.0L3.5 6.6L3.8 5.8L3.0 4.5L4.5 3.0L5.8 3.8z')] },
  bolt: { parts: [path('M9 2.2L3.8 9H8l-1 4.8L12.2 7H8z')] },
  key: { parts: [circle(5.5, 10.5, 3), path('M7.6 8.4l5.4-5.4M11 5l1.8 1.8M9.4 6.6l1.4 1.4')] },
  link: { parts: [path('M6.8 9.2a2.6 2.6 0 0 0 3.7 0l2-2a2.6 2.6 0 0 0-3.7-3.7l-.8.8M9.2 6.8a2.6 2.6 0 0 0-3.7 0l-2 2a2.6 2.6 0 0 0 3.7 3.7l.8-.8')] },
  queue: { parts: [path('M3 4.5h10M3 8h10M3 11.5h6')] },
  bars: { parts: [path('M3 13V8.5M8 13V3.5M13 13V6.5')] },

  // The kinds of model (kindIcon), never coloured; kind is the plain
  // square of a kind beyond the six.
  checkpoint: { parts: [path('M8 2.2l5 2.8v6l-5 2.8-5-2.8V5z'), path('M3 5l5 2.8L13 5M8 7.8v6')] },
  lora: { parts: [rect(2.5, 6, 7.5, 7.5, 2), path('M6 6V4.5a2 2 0 0 1 2-2h3.5a2 2 0 0 1 2 2V8a2 2 0 0 1-2 2H10')] },
  vae: { parts: [path('M2.8 3.5L8 8l-5.2 4.5zM13.2 3.5L8 8l5.2 4.5z')] },
  controlnet: { parts: [circle(4, 4, 1.7), circle(12, 8, 1.7), circle(4, 12, 1.7), path('M5.6 4.7l4.8 2.5M5.6 11.3l4.8-2.5')] },
  embedding: { parts: [path('M3.5 4h9M8 4v8.5M6 12.5h4')] },
  upscaler: { parts: [path('M9.5 3H13v3.5M13 3L9 7M3 9.5V13h3.5M3 13l4-4'), rect(3, 3, 3.5, 3.5, 1)] },
  kind: { parts: [rect(3, 3, 10, 10, 2)] },

  // The bar's and the rows' actions. Close is Delete in a menu too;
  // arrowDown is an update; list and tiles are the Library's two views.
  plus: { parts: [path('M8 3.5v9M3.5 8h9')] },
  more: { fill: true, parts: [circle(3.5, 8, 1.2), circle(8, 8, 1.2), circle(12.5, 8, 1.2)] },
  starOn: { fill: true, parts: [path('M8 2l1.9 3.9 4.3.6-3.1 3 .7 4.3L8 11.8l-3.8 2 .7-4.3-3.1-3 4.3-.6z')] },
  list: { parts: [path('M3 4.5h10M3 8h10M3 11.5h10')] },
  close: { parts: [path('M4 4l8 8M12 4l-8 8')] },
  check: { parts: [path('M3.5 8.5l3 3 6-7')] },
  unfoldAll: { parts: [path('M5 6l3-3 3 3M5 10l3 3 3-3')] },
  foldAll: { parts: [path('M5 2.5l3 3 3-3M5 13.5l3-3 3 3')] },
  arrowDown: { parts: [path('M8 3v9M4.5 8.8L8 12l3.5-3.2')] },
  arrowLeft: { parts: [path('M13 8H4M7.2 4.5L3.8 8l3.4 3.5')] },
  external: { parts: [path('M6.5 3.5H3.5v9h9v-3M9.5 3.5h3v3M12.5 3.5L7.5 8.5')] },
  copy: { parts: [rect(5.5, 5.5, 8, 8, 2), path('M10.5 3.2v-.7h-8v8h.7')] },
  retry: { parts: [path('M3 8a5 5 0 1 0 1.46-3.54M4.46 1.7v2.76h2.76')] },
  pause: { grid: 12, fill: true, parts: [rect(2.5, 2, 2.4, 8, 0.8), rect(7.1, 2, 2.4, 8, 0.8)] },
  resume: { grid: 12, fill: 'round', parts: [path('M3.6 2.6v6.8L9.4 6z')] },

  // Small ones: a chevron beside words, and the caret that folds a
  // sidebar group (turned a quarter when folded, by its component).
  chevronDown: { grid: 10, parts: [path('M2 3.5l3 3 3-3')] },
  chevronRight: { grid: 10, parts: [path('M3.5 2l3 3-3 3')] },
  chevronLeft: { grid: 10, parts: [path('M6.5 2l-3 3 3 3')] },
  arrowRight: { grid: 10, parts: [path('M2 5h6M5.5 2.5L8 5 5.5 7.5')] },
  caret: { grid: 8, fill: true, parts: [path('M1.2 2.2h5.6L4 6z')] },
};

// Every icon's name, in the order above: the gallery shows them all.
export const iconNames = Object.keys(DRAWINGS);

// icon draws one by name, at its grid's size unless given another (14 in
// pills, buttons with words and a tick box's 12).
export function icon(name, size) {
  const drawing = DRAWINGS[name];
  if (!drawing) throw new Error(`no icon "${name}"`);
  const grid = drawing.grid ?? 16;
  const px = size ?? grid;
  const paint = !drawing.fill
    ? { fill: 'none', stroke: 'currentColor', 'stroke-width': 1.5, 'stroke-linecap': 'round', 'stroke-linejoin': 'round' }
    // A filled triangle's corners are rounded by a thin stroke of its own colour.
    : drawing.fill === 'round' ? { fill: 'currentColor', stroke: 'currentColor', 'stroke-width': 1, 'stroke-linejoin': 'round' }
    : { fill: 'currentColor' };
  return svg('svg', { class: `icon icon-${name}`, width: px, height: px, viewBox: `0 0 ${grid} ${grid}`, 'aria-hidden': 'true', ...paint },
    drawing.parts.map(([tag, attrs]) => svg(tag, attrs)));
}

// The six kinds with a shape of their own, by the kind's id; any other
// kind is the plain square.
const KIND_SHAPES = new Set(['checkpoint', 'lora', 'vae', 'controlnet', 'embedding', 'upscaler']);

export function kindIcon(kind, size) {
  return icon(KIND_SHAPES.has(kind) ? kind : 'kind', size);
}

// kindMark is a kind's shape with its name beside it ("LoRA").
export function kindMark(kind, label) {
  return h('span', { class: 'mark' }, kindIcon(kind, 16), h('span', { class: 'mark-words' }, label));
}
