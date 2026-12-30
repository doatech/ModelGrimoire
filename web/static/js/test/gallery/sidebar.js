// The sidebar in its states: an item whose state has something in it and
// one quiet, Settings' Find a setting at rest and with focus, what it
// matches with one current and with none, the Folders head's button that
// unfolds or folds every folder, and Tidy up's Automatic rules, on, off and
// one that couldn't be saved, and the work on the models over its foot.
// Each sample is a whole sidebar, drawn by the real one over fixed stores.

import { createStore } from '../../core/store.js';
import { route } from '../../frame/routes.js';
import { createSidebar } from '../../frame/sidebar.js';
import { findBox } from '../../places/settings/find.js';
import { SECTIONS } from '../../places/settings/words.js';
import { createRules } from '../../places/tidy/rules.js';
import { stack } from './gallery.js';

// app is what the sidebar and the rules read: no drive at the foot, nothing
// folded, the rules' settings as given, and a save that fails with fails.
const app = (background = {}, fails = '', jobs = []) => ({
  stores: {
    ui: createStore({ folded: [] }),
    space: createStore([]),
    roots: createStore([]),
    driveRoot: createStore(''),
    jobs: createStore(jobs),
    settings: createStore({ settings: { background } }),
  },
  saveUi: () => {},
  run: () => {},
  saveSettings: async () => (fails ? { message: fails } : null),
});

// at is the route shown, whose item is where you are; null for none.
const sidebar = (title, groups, a = app(), at = null) => {
  const s = createSidebar(a, { chosen: () => {}, adding: () => {} });
  s.show({ title, groups }, at);
  s.el.classList.add('gallery-sidebar');
  return s.el;
};

const running = route('activity', { item: 'running', tab: 'all' });
const activity = (count, at = null) => sidebar('Activity', [{ id: 'activity.filters', items: [
  { route: route('activity', { item: 'everything', tab: 'all' }), label: 'Everything', icon: 'tray' },
  { route: running, label: 'Running', state: 'working', count },
  { route: route('activity', { item: 'needs-you', tab: 'all' }), label: 'Needs you', state: 'needs-you', count },
] }], app(), at);

// What Find a setting reads, fixed: rows of Downloads and of Files beside
// models, two long enough to take two lines.
const entry = (name, hint = '') => ({ key: `row:${name}:0`, kind: 'row', name, hint });
const SETTINGS_FOUND = [
  { section: SECTIONS.find((x) => x.id === 'downloads'), entries: [entry('Connections for each file', 'At most 2 on a hard disk.'),
    entry('Check each file once it has downloaded', 'Against the hash its site lists. A file that doesn’t match is set aside, never used.')] },
  { section: SECTIONS.find((x) => x.id === 'files'), entries: [entry('Record file (.json)', 'What the app knows of the model, for you and other tools.'),
    entry('Trigger words as a text file', 'A .txt beside each model with its trigger words.'),
    entry('Files beside a model move with it', 'When you move or rename it.')] },
];

// settings is Settings' sidebar with typed in Find a setting, as the field
// draws it: the sections while nothing is, else what matches, the current
// one down the arrows' presses from the first; force is the field's state.
const settings = (typed = '', { down = 0, force = '' } = {}) => {
  const a = { ...app(), emit: () => {} };
  const find = findBox(a, { index: () => SETTINGS_FOUND, choose: () => {} });
  const input = find.field.querySelector('input');
  input.value = typed;
  input.dispatchEvent(new Event('input'));
  for (let i = 0; i < down; i++) input.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown' }));
  if (force) find.field.querySelector('.settings-find').dataset.force = force;
  const at = route('settings', { item: 'library' });
  const s = createSidebar(a, { chosen: () => {}, adding: () => {} });
  s.show({ title: 'Settings', current: at, top: find.field, groups: find.finding()
    ? [{ id: 'settings.found', el: find.list }]
    : [{ id: 'settings.sections', items: SECTIONS.map((x) => ({ route: route('settings', { item: x.id }), label: x.label, icon: x.icon })) }] }, at);
  s.el.classList.add('gallery-sidebar');
  return s.el;
};

const folder = (path, level, open) => ({ route: route('library', { item: 'folder', root: 'r1', path }), label: path.split('/').at(-1), icon: 'folder', level,
  open, toggle: open === undefined ? undefined : () => {} });

const folders = (all, force = '') => {
  const el = sidebar('Library', [{ id: 'library.folders', label: 'Folders',
    add: { label: all ? 'Fold every folder' : 'Unfold every folder', icon: all ? 'foldAll' : 'unfoldAll', run: () => {} },
    items: [folder('checkpoints', 0), folder('loras', 0, true), folder('loras/SDXL', 1)] }]);
  if (force) el.querySelector('.sidebar-group-add').dataset.force = force;
  return el;
};

// rules is Tidy up's sidebar with its rules, every one on or every one off;
// with fails, the first switched and refused, its reason under it.
const rules = (on, { force = '', fails = '' } = {}) => {
  const a = app({ checkModelUpdates: on, identifyNew: on, hardLinkDupes: on, leftoverDays: on ? 30 : 0 }, fails);
  const automatic = createRules(a);
  automatic.draw({ rules: [{ rule: 'updates', ran: '2026-12-01T09:00:00Z' }, { rule: 'links', ran: null }, { rule: 'leftovers', ran: null }], unchecked: 4 });
  const el = sidebar('Tidy up', [{ id: 'tidy.rules', label: 'Automatic', el: automatic.el }], a);
  const first = el.querySelector('.tidy-rule');
  if (force === 'hover') first.dataset.force = force;
  if (force === 'focus-visible') first.querySelector('input').dataset.force = force;
  if (fails) {
    const input = first.querySelector('input');
    input.checked = !input.checked;
    input.dispatchEvent(new Event('change'));
  }
  return el;
};

// work is Downloads' sidebar while work on the models runs over its foot:
// a job that counts in its words, one whose count is beside them, one with
// no end known; force is the button's state.
const LONG_AGO = '2026-12-12T13:40:00Z';
const WORK = {
  identify: { id: 1, kind: 'identify-all', state: 'running', started: LONG_AGO, title: 'Identifying 35 models', progress: { done: 11, total: 35 } },
  move: { id: 2, kind: 'move', state: 'running', started: LONG_AGO, title: 'Moving 3 models', progress: { done: 1, total: 3 } },
  scan: { id: 3, kind: 'scan', state: 'running', started: LONG_AGO, title: 'Scanning', progress: null },
};
const work = (job, force = '') => {
  const el = sidebar('Downloads', [{ id: 'downloads', items: [{ route: route('downloads'), label: 'Queue', icon: 'queue' }] }], app({}, '', [job]));
  if (force) el.querySelector('.sidebar-work').dataset.force = force;
  return el;
};

export const sidebars = () => stack('The sidebar', 'A state with nothing in it is quiet: the item’s colour, and still. Where you are is --hover under --text. Find a setting is a 28 field above the sections; what it matches takes their place, the current one --text on --hover. Folders’ head unfolds every folder, or folds them all. A rule that is on says when it last ran; one that is off says nothing. Work on the models running sits over the foot, its words, its count where they don’t say it, its bar empty while no end is known.', [
  { of: 'state item', label: 'Something in it', make: () => activity('2') },
  { of: 'state item', label: 'Quiet: nothing in it', shared: true, make: () => activity(null) },
  { of: 'state item', label: 'Where you are', make: () => activity('2', running) },
  { of: 'find a setting', label: 'Find a setting', make: () => settings() },
  { of: 'find a setting', label: 'Focus', make: () => settings('', { force: 'focus-within' }) },
  { of: 'setting matches', label: 'What matches, the first current', make: () => settings('file') },
  { of: 'setting matches', label: 'Another current', make: () => settings('file', { down: 1 }) },
  { label: 'Nothing matches', make: () => settings('zzz') },
  { of: 'folders head', label: 'Unfold every folder', make: () => folders(false) },
  { of: 'folders head', label: 'Pointer over', make: () => folders(false, 'hover') },
  { of: 'folders head', label: 'Keyboard focus', make: () => folders(false, 'focus-visible') },
  { of: 'folders head', label: 'Fold every folder', shared: true, make: () => folders(true) },
  { of: 'rules', label: 'Rules on', make: () => rules(true) },
  { of: 'rules', label: 'Pointer over', make: () => rules(true, { force: 'hover' }) },
  { of: 'rules', label: 'Keyboard focus', make: () => rules(true, { force: 'focus-visible' }) },
  { label: 'Rules off', make: () => rules(false) },
  { label: 'Couldn’t be saved', make: () => rules(false, { fails: 'The settings couldn’t be saved. The data folder is read-only.' }) },
  { of: 'work', label: 'Work running', make: () => work(WORK.identify) },
  { of: 'work', label: 'Pointer over', make: () => work(WORK.identify, 'hover') },
  { of: 'work', label: 'Keyboard focus', make: () => work(WORK.identify, 'focus-visible') },
  { label: 'Its count beside it', make: () => work(WORK.move) },
  { label: 'No end known', make: () => work(WORK.scan) },
]);
