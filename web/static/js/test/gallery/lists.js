// The panel with its bar, tab row, a grouped list and the right pane; the
// pane as a sheet in a narrow window; the bar while the library is read.

import { h } from '../../core/dom.js';
import { button, iconButton } from '../../ui/button.js';
import { icon } from '../../ui/icons.js';
import { createListFocus } from '../../ui/listfocus.js';
import { createPane } from '../../ui/pane.js';
import { thumb } from '../../ui/pictures.js';
import { pillTabs } from '../../ui/pilltabs.js';
import { progress } from '../../ui/progress.js';
import { drawHead, drawRow, facts } from '../../ui/rows.js';
import { stateShape } from '../../ui/states.js';
import { tag } from '../../ui/tag.js';
import { createList } from '../../ui/vlist.js';
import { RAIL } from '../../frame/frame.js';
import { drawEntryRow, drawJobRow, drawQueueRow } from '../../places/activity/activity.js';
import { recentRow } from '../../places/downloads/recent.js';
import { free, stack } from './gallery.js';
import { pickRows, planSamples, storageSamples } from './plan.js';
import { settingsFound, settingsRows } from './settings.js';
import { sidebars } from './sidebar.js';

const MODELS = [
  { head: true, title: 'This week', n: 3 },
  { name: 'Moonlit Forest', line: 'v1.2', base: 'SDXL', size: '218 MB', date: 'Today', update: '1.3 is out' },
  { name: 'Neon Noir', line: 'v2', base: 'Flux', size: '306 MB', date: 'Yesterday' },
  { name: 'Paper Cutout', line: 'v12', base: 'SDXL', size: '228 MB', date: 'Tue', fav: true },
  { head: true, title: 'November', n: 4 },
  { name: 'Soft Portrait', line: 'v3.1', base: 'SDXL', size: '144 MB', date: '28 Nov' },
  { name: 'Ember Glow', line: 'v1.0', base: 'SDXL', size: '73 MB', date: '21 Nov' },
  { name: 'Ink Wash', line: 'v4', base: 'SD 1.5', size: '36 MB', date: '14 Nov' },
  { name: 'Retro Anime 90s', line: 'v3', base: 'Pony', size: '218 MB', date: '9 Nov' },
];

function bar(...right) {
  return h('div', { class: 'panel-bar' },
    h('span', { class: 'gallery-crumb' }, icon('lora'), h('span', null, 'Library'), icon('chevronRight'), h('b', null, 'LoRAs')),
    iconButton('pin', 'Unpin from the sidebar', { class: 'library-pin is-on', 'aria-pressed': 'true' }), iconButton('more', 'More'),
    ...right);
}

function list(selected) {
  const scroller = h('div', { class: 'panel-list scrolls', role: 'grid', 'aria-label': 'LoRAs' });
  let focus = null;
  const vl = createList(scroller, {
    extra: (m) => (m.head ? -8 : 0),
    state: (i) => ({ sel: selected.has(i) }),
    draw: (el, m, i, st) => {
      if (m.head) return drawHead(el, { title: m.title, count: m.n });
      el.setAttribute('role', 'row');
      drawRow(el, {
        box: selected.size > 0,
        selected: st.sel,
        picture: thumb({ src: 'favicon.svg' }),
        name: m.name,
        fav: m.fav,
        line: m.line,
        buttons: [{ icon: 'star', label: 'Add to Favourites' }, { icon: 'plus', label: 'Add to collection' }, { icon: 'more', label: 'More' }],
        tags: [...(m.update ? [tag(m.update, { state: 'new' })] : []), h('span', { class: 'row-col row-col-base' }, m.base)],
        size: m.size,
        date: m.date,
      });
    },
    placed: (el, i) => focus?.placed(el, i),
  });
  focus = createListFocus(vl, scroller, { count: () => MODELS.length, isHead: (i) => Boolean(MODELS[i].head) });
  // Drawn once the list is in the page, where its tokens have values.
  requestAnimationFrame(() => vl.set(MODELS));
  return scroller;
}

function details() {
  const pane = createPane({ label: 'Details', title: 'Moonlit Forest' });
  pane.body.append(h('dl', { class: 'gallery-facts selectable' },
    ...[['Size', '218 MB'], ['Added', '2 Nov 2026'], ['From', 'Civitai'], ['Folder', 'loras / SDXL']].flatMap(([k, v]) => [h('dt', null, k), h('dd', null, v)])));
  return pane;
}

function panel({ selected = new Set(), sheet = false } = {}) {
  const tabs = pillTabs({ label: 'Base models', tabs: [{ id: 'all', label: 'All', count: 162 }, { id: 'sdxl', label: 'SDXL', count: 96 }, { id: 'flux', label: 'Flux', count: 38 }, { id: 'pony', label: 'Pony', count: 21 }], chosen: 'all' });
  const pane = details();
  const p = h('div', { class: ['panel', 'gallery-panel', sheet && 'is-sheet-pane'] },
    bar(h('span', { class: 'panel-bar-words' }, '38.4 GB'), iconButton('list', 'List', { 'aria-pressed': 'true' }), iconButton('tiles', 'Pictures')),
    h('div', { class: 'panel-tabs' }, tabs.el, h('div', { class: 'panel-tools' }, button('Filter', { icon: 'filter' }), button('Display', { icon: 'sliders' }))),
    h('div', { class: 'panel-main' }, list(selected), pane.el));
  if (sheet) pane.sheet.show();
  return p;
}

function reading() {
  const p = progress({ label: 'Scanning the library', value: 128 / 198 });
  return h('div', { class: 'panel gallery-panel-short' },
    h('div', { class: 'panel-bar' },
      h('span', { class: 'gallery-crumb' }, icon('layers'), h('span', null, 'Library'), icon('chevronRight'), h('b', null, 'All models')),
      h('span', { class: 'panel-bar-words' }, 'Scanning 128 of 198'), p.el, button('Stop', { small: true })),
    h('div', { class: 'panel-tabs' }, pillTabs({ label: 'Kinds', tabs: [{ id: 'all', label: 'All', count: 128 }, { id: 'ckpt', label: 'Checkpoints', count: 18 }], chosen: 'all' }).el),
    drawn(drawHead, { state: 'working', title: 'Scanning now' }),
    drawn(drawRow, { picture: thumb({ reading: true }), name: 'loras/SDXL/ember_glow.safetensors', reading: true }),
    drawn(drawHead, { title: 'This week', count: 128 }),
    drawn(drawRow, { picture: thumb({ kind: 'lora' }), name: 'Moonlit Forest', line: 'v1.2', tags: [tag('SDXL')], size: '218 MB' }));
}

// working is the bar while a job runs whose words don't count: its count
// after the bar, in --muted.
function working() {
  const p = progress({ label: 'Moving 3 models', value: 1 / 3 });
  return h('div', { class: 'panel gallery-panel-short' },
    h('div', { class: 'panel-bar' },
      h('span', { class: 'gallery-crumb' }, icon('layers'), h('span', null, 'Library'), icon('chevronRight'), h('b', null, 'All models')),
      h('span', { class: 'panel-bar-words' }, 'Moving 3 models'),
      h('span', { class: 'library-scan' }, stateShape('working', { fraction: 1 / 3 }), p.el, h('span', { class: 'library-work-count' }, '1 of 3'), button('Stop', { kind: 'pill' }))));
}

// downloads are the queue's rows in their states as queue.js draws them (a
// running one with bytes flowing, one paused partway in --muted, one that
// needs the person with its small chosen pill, one just finished in its
// moment) and the Log's lines in columns: one opened,
// whole and wrapped, and the app's own with no name column.
function downloads() {
  const row = (state, name, line, ...end) => h('div', { class: `row download-row is-${state}`, tabindex: '-1' },
    h('span', { class: 'download-row-picture' }, thumb({ kind: 'checkpoint' })),
    h('span', { class: 'row-name' }, name),
    h('span', { class: 'row-line' }, facts(line)),
    h('span', { class: 'download-row-end' }, ...end));
  const bar = (v, flowing = false) => {
    const b = progress({ label: 'How far it has got', value: v });
    b.el.classList.add('download-row-bar');
    b.el.classList.toggle('is-flowing', flowing);
    return b.el;
  };
  const pct = (n) => h('span', { class: 'download-row-pct' }, `${n}%`);
  const logLine = (time, host, name, message, attrs, problem = false, open = false) => h('div', { class: ['log-line', problem && 'is-problem', open && 'is-open'] },
    h('span', { class: 'log-time' }, time), h('span', { class: 'log-host' }, host), h('span', { class: 'log-dot' }),
    h('span', { class: 'log-name' }, h('span', { class: 'log-name-start' }, name.slice(0, -16)), h('span', { class: 'log-name-end' }, name.slice(-16))),
    h('span', { class: 'log-text' }, h('span', { class: 'log-message' }, message), facts(attrs)));
  return h('div', { class: 'panel gallery-panel-short' },
    drawn(drawHead, { state: 'working', title: 'Downloading', count: 1 }),
    row('downloading', 'Juggernaut XL v10', ['9.2 MB/s', 'About 4 minutes left'], bar(0.32, true), pct(32), iconButton('pause', 'Pause', { class: 'download-row-button' })),
    drawn(drawHead, { state: 'needs-you', title: 'Needs you', count: 1 }),
    row('needs', 'Neon Signage v6', ['It has no folder to go to yet.'], button('Choose a folder…', { kind: 'chosen', small: true })),
    drawn(drawHead, { state: 'paused', title: 'Paused', count: 1 }),
    row('paused', 'Aurora XL Base', [], bar(0.41), pct(41), iconButton('resume', 'Resume', { class: 'download-row-button' })),
    drawn(drawHead, { state: 'done', title: 'Done today', count: 1 }),
    finishing(row('done', 'Pony Diffusion V6 XL', ['checkpoints / Pony', 'Done at 14:28'], h('span', { class: 'row-size' }, '6.5 GB'))),
    h('div', { class: 'log-list' },
      logLine('14:29:58', 'civitai.com', 'juggernautXL_v10.safetensors', 'dropped a connection', ['chunk=40 MB', 'why=connection too slow']),
      logLine('14:29:41', 'civitai.com', 'neon_signage_v6.safetensors', 'HTTP 401', ['why=the file needs a signed-in account'], true),
      logLine('14:29:40', 'civitai.com', 'juggernautXL_v10_with_its_baked_vae.safetensors', 'partial file doesn’t match; kept aside',
        ['as=D:\\ComfyUI\\models\\checkpoints\\SDXL\\juggernautXL_v10_with_its_baked_vae.safetensors.part.1', 'why=the server sent another file'], true, true)),
    h('div', { class: 'log-list is-nameless' },
      logLine('14:29:12', 'this PC', '', 'starting', ['data=D:\\ModelGrimoire', 'platform=windows/amd64', 'version=0.9.4'])));
}

// finishing is a row in its moment as its download finishes, held still
// half way, where its wash and tick show whole.
function finishing(el) {
  el.classList.add('is-finishing');
  requestAnimationFrame(() => {
    for (const a of el.getAnimations({ subtree: true })) {
      a.pause();
      a.currentTime = 500;
    }
  });
  return el;
}

// drawn is an element drawn as a list would draw it.
function drawn(draw, data) {
  const el = h('div');
  draw(el, data);
  return el;
}

// The rail as the frame draws it: Library where you are, Downloads and
// Activity with their dots.
const rail = () => h('nav', { class: 'rail', 'aria-label': 'Places' }, ...RAIL.map((p) => h('button', {
  type: 'button', class: 'rail-place', 'aria-label': p.label, 'aria-current': p.id === 'library' ? 'page' : null,
}, icon(p.icon), h('span', { class: 'rail-name' }, p.label), p.id === 'downloads' ? h('span', { class: 'rail-count' }, '2') : null,
  p.id === 'downloads' || p.id === 'activity' ? h('span', { class: 'rail-dot is-working', 'aria-hidden': 'true' }) : null)));

// Activity's rows, as its list draws them.
const JOB = { id: 1, kind: 'identify-all', state: 'running', title: 'Identifying 9 models', stopping: false, progress: { done: 3, total: 9, note: 'glass_morph.safetensors' } };
const QUEUE = { type: 'queue', key: 'queue', title: 'Downloading 2 files', amount: '1.4 of 6.9 GB', fraction: 0.2, act: { label: 'Show', tip: 'Show in Downloads' } };
const ENTRY = { key: 'entry-1', mark: 'done', text: 'Moved 2 models to loras / SDXL / styles.', time: '2026-12-12T13:44:00', act: { label: 'Undo' } };

function activityRow(draw, it, opts) {
  const el = h('div', { tabindex: '0' });
  draw(el, it, opts);
  return el;
}

const entry = (more) => activityRow(drawEntryRow, { ...ENTRY, ...more });

const activityRows = () => stack('Activity’s rows', 'A job: its step, how far beside its bar, Stop; the queue the same while it downloads; an entry: its mark, its sentence, one button, its time.', [
  { of: 'activity job', label: 'Running', make: () => activityRow(drawJobRow, { key: 'job-1', job: JOB }) },
  { of: 'activity job', label: 'Pointer over', force: 'hover', make: () => activityRow(drawJobRow, { key: 'job-1', job: JOB }) },
  { of: 'activity job', label: 'Keyboard focus', force: 'focus-visible', make: () => activityRow(drawJobRow, { key: 'job-1', job: JOB }) },
  { label: 'Stopping', make: () => activityRow(drawJobRow, { key: 'job-1', job: JOB }, { stopping: true }) },
  { label: 'The download queue', make: () => activityRow(drawQueueRow, QUEUE) },
  { of: 'activity entry', label: 'Done', make: () => entry({}) },
  { of: 'activity entry', label: 'Pointer over', force: 'hover', make: () => entry({}) },
  { of: 'activity entry', label: 'Keyboard focus', force: 'focus-visible', make: () => entry({}) },
  { label: 'Something new', make: () => entry({ mark: 'new', text: 'Checked 42 models for updates: 3 have a newer version.', act: { label: 'Show', tip: 'Show in Tidy up › Updates' } }) },
  { label: 'Waiting on you', make: () => entry({ mark: 'needs-you', text: 'Detail Tweaker XL needs a folder.', act: { label: 'Choose a folder', tip: 'In Downloads › Needs you' } }) },
  { label: 'Nothing changed', make: () => entry({ mark: 'plain', text: 'Read the output folders: 7 pictures, 8 models used.', act: null }) },
  { label: 'A problem', make: () => entry({ mark: 'problem', text: 'Scanning the library was interrupted: the app closed while it ran.', act: { label: 'Details' } }) },
]);

// Finished recently, under an empty queue, and a row's picture larger.
const DONE = [{ id: 1, kind: 'lora', title: 'Detail Tweaker XL', file: 'detail_tweaker_xl.safetensors', finished: new Date().toISOString() },
  { id: 2, kind: 'checkpoint', title: 'Juggernaut XL v10', file: 'juggernautXL_v10.safetensors', finished: '2026-12-08T10:00:00Z' }];
const finished = () => free('Finished recently', 'Under an empty queue’s Empty: a --type-label head in --muted over the last 5 downloads that finished, each a 44 row that opens its model; one Tab stop.',
  h('section', { class: 'download-recent' }, h('h3', { class: 'download-recent-head' }, 'Finished recently'),
    h('div', { class: 'download-recent-rows', role: 'group' }, DONE.map((d, i) => recentRow(d, { stop: i === 0 })))));
const peek = () => free('A row’s picture larger', 'Resting on a row’s square: its picture 160 wide at 3:4 beside it, --radius-md, --shadow-pop over a --line edge; --track-soft until it shows.',
  h('div', { class: 'picture-peek gallery-peek' }));

export const listsBoard = {
  id: 'lists',
  title: 'The panel and its lists',
  intro: 'A 48 bar, a 44 tab row, then grouped 44 rows under 36 heads; the right pane beside them, a sheet under 1100.',
  groups: () => [
    free('Grouped list with the right pane', 'One Tab stop: the arrows move over the heads; Space ticks, Enter opens.', panel()),
    free('Selecting', 'Once anything is selected every row shows its box.', panel({ selected: new Set([2, 3]) })),
    free('The pane as a sheet', 'Under 1100 the pane is a sheet over the list’s right edge, with its close.', panel({ sheet: true })),
    free('Scanning', 'The bar says how far; the file in hand is a row still being scanned.', reading()),
    free('Working', 'A job whose words don’t count has its count after the bar.', working()),
    free('Downloads', 'The queue’s rows in their states, and the Log’s lines in columns.', downloads()),
    finished(),
    peek(),
    activityRows(),
    free('The rail', 'The places, the current one --text with its icon --accent-text; Downloads’ dot, and how many, while it downloads.', rail()),
    sidebars(),
    pickRows(),
    planSamples(),
    storageSamples(),
    settingsRows(),
    settingsFound(),
  ],
};
