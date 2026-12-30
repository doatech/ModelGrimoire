import { createActions } from '../core/actions.js';
import { marked } from '../core/match.js';
import { STARTERS, countUse, folderMarked, folderWords, keyOf, matchWords, noneWords, remember, results, stillMatches, updateWords } from '../frame/search.js';
import { deepEqual, equal, test } from './runner.js';

const actions = [
  { id: 'add.link', title: 'Add a model from a link', search: true, run() {} },
  { id: 'library.check-updates', title: 'Check every model for updates', search: true, run() {} },
  { id: 'library.scan', title: 'Scan the library for new files', search: true, run() {} },
  { id: 'tidy.open', title: 'Open Tidy up', search: true, run() {} },
];
const answer = {
  models: [{ id: 1, name: 'Moonlit Forest', kind: 'lora', base: 'SDXL', folder: { root: 'r1a2b3c4d', path: 'loras/SDXL' } },
    { id: 2, name: 'Moonrise Harbour', kind: 'lora', base: 'Flux', folder: { root: 'r1a2b3c4d', path: 'loras/Flux' } },
    { id: 3, name: 'Blue Moon XL', kind: 'checkpoint', base: 'SDXL', folder: { root: 'r1a2b3c4d', path: 'checkpoints/SDXL' } }],
  folders: [{ root: 'r1a2b3c4d', path: 'loras/SDXL/moonlight', count: 4, size: 1 }],
  collections: [{ id: 5, name: 'Moon nights', favourites: false, count: 9 }],
};
const titles = (g) => g.items.map((r) => r.item.title ?? r.item.name ?? r.item.path);

test('what is typed finds models, then folders and collections, then actions', () => {
  const groups = results({ text: 'mo', answer, actions });
  deepEqual(groups.map((g) => g.id), ['models', 'places', 'actions']);
  deepEqual(titles(groups[0]), ['Moonlit Forest', 'Moonrise Harbour', 'Blue Moon XL'], 'the server’s order');
  deepEqual(titles(groups[1]), ['Moon nights', 'loras/SDXL/moonlight'], 'a collection at a word’s start before a folder within it');
  deepEqual(titles(groups[2]), ['Add a model from a link', 'Check every model for updates'], 'actions where a word starts');
  equal(matchWords(groups, 'mo'), '3 models, 2 folders or collections and 2 actions match “mo”');
});

test('actions rank by where they match, then by the recent', () => {
  const ranked = (text, recent = []) => titles(results({ text, answer: null, actions, recent }).find((g) => g.id === 'actions'));
  deepEqual(ranked('up'), ['Open Tidy up', 'Check every model for updates'], 'both at a word’s start, the earlier match first');
  deepEqual(ranked('up', ['action:library.check-updates']), ['Check every model for updates', 'Open Tidy up'], 'the recent first among equals');
  deepEqual(ranked('otu'), ['Open Tidy up'], 'initials');
  deepEqual(ranked('ib'), ['Scan the library for new files'], 'anywhere');
  equal(results({ text: 'zzz', answer: null, actions }).length, 0, 'nothing matches');
  equal(matchWords([], ' zzz'), 'Nothing matches “zzz”. Try fewer letters.');
  equal(noneWords('zzz '), 'Nothing matches “zzz”. Try fewer letters.');
});

test('nothing typed lists the recent things, then the actions used most, never a place’s Open', () => {
  const recentItems = [{ type: 'model', key: '#/model/1', item: answer.models[0] }, { type: 'action', key: 'action:library.scan', item: actions[2] }];
  const used = { 'library.scan': 9, 'tidy.open': 7, 'library.check-updates': 2, 'add.link': 4 };
  const groups = results({ text: ' ', answer, actions, recent: ['#/model/1', 'action:library.scan'], recentItems, used });
  deepEqual(groups.map((g) => g.id), ['recent', 'actions']);
  deepEqual(titles(groups[1]), ['Add a model from a link', 'Check every model for updates'], 'the most used first, an action once, no Open');
  deepEqual(results({ text: '', answer, actions, used: { 'add.link': 1 } }).map(titles), [['Add a model from a link']], 'none never used');
  deepEqual(titles(results({ text: 'tidy', answer: null, actions }).at(-1)), ['Open Tidy up'], 'a place’s Open once typed');
  const many = Array.from({ length: 8 }, (_, i) => ({ id: `a.${i}`, title: `Action ${i}`, search: true, run() {} }));
  equal(results({ text: '', actions: many, used: Object.fromEntries(many.map((a, i) => [a.id, i + 1])) })[0].items.length, 5, 'five at most');
});

test('with no action used to list, nothing typed lists the starters offered, under Actions', () => {
  const starters = (more) => results({ text: '', answer, actions, ...more }).map((g) => [g.label, titles(g)]);
  deepEqual(starters({}), [['Actions', ['Add a model from a link', 'Scan the library for new files', 'Check every model for updates']]],
    'nothing opened or run yet: in their order, those offered, never a place’s Open');
  deepEqual(starters({ actions: actions.filter((a) => a.id !== 'add.link') }).map(([, t]) => t), [['Scan the library for new files', 'Check every model for updates']], 'one not offered now is left out');
  const recentItems = [{ type: 'model', key: '#/model/1', item: answer.models[0] }];
  deepEqual(starters({ recentItems }).map(([label]) => label), ['Recent', 'Actions'], 'after the recent');
  equal(starters({ used: { 'tidy.open': 3 } }).at(-1)[1].length, 3, 'a place’s Open run is no action to list');
  deepEqual(starters({ used: { 'library.scan': 1 } }), [['Actions', ['Scan the library for new files']]], 'one used: the used alone');
  deepEqual(results({ text: '', answer, actions: actions.filter((a) => a.id === 'tidy.open') }), [], 'none offered: nothing');
  deepEqual(STARTERS, ['add.link', 'library.scan', 'library.check-updates', 'library.identify-all']);
});

test('what matched is marked in a name, by the rules it matched by; a folder’s in its path, its slashes spaced', () => {
  const marks = (q, text) => marked(q, text).map((p) => (p.hit ? `[${p.text}]` : p.text)).join('');
  equal(marks('moon', 'Moonlit Lake'), '[Moon]lit Lake', 'case as typed or not');
  equal(marks('LAKE', 'Moonlit Lake'), 'Moonlit [Lake]');
  equal(marks('ml', 'Moonlit Lake'), '[M]oonlit [L]ake', 'initials');
  equal(marks('lit', 'Moonlit Lake'), 'Moon[lit] Lake', 'anywhere');
  equal(marks('lake moon', 'Moonlit Lake'), '[Moon]lit [Lake]', 'several words, each where it is');
  equal(marks('café', 'Le Café Noir'), 'Le [Café] Noir', 'an accent as typed');
  equal(marks('cafe', 'Le Café Noir'), 'Le Café Noir', 'not folded: no match, no mark');
  equal(marks('stan', 'İstanbul'), 'İ[stan]bul', 'a letter that lower-cases longer');
  equal(marks('İs', 'İstanbul'), '[İs]tanbul');
  equal(marks('zzz', 'Moonlit Lake'), 'Moonlit Lake', 'nothing matches: nothing marked');
  equal(marks('', 'Moonlit Lake'), 'Moonlit Lake', 'nothing typed');
  equal(marks('ab abc', 'abc'), '[abc]', 'marks that overlap are one');
  const one = [{ id: 'r1', label: 'ComfyUI' }];
  const two = [...one, { id: 'r2', label: 'Forge' }];
  const folder = (q, f, roots) => folderMarked(q, f, roots).map((p) => (p.hit ? `[${p.text}]` : p.text)).join('');
  equal(folder('sdxl', { root: 'r1', path: 'loras/SDXL' }, one), 'loras / [SDXL]');
  equal(folder('loras/sd', { root: 'r1', path: 'loras/SDXL' }, two), 'ComfyUI › [loras / SD]XL', 'a slash typed, its library folder unmarked');
  equal(folder('comfy', { root: 'r1', path: 'loras/SDXL' }, two), 'ComfyUI › loras / SDXL', 'the library folder isn’t what is matched');
  equal(folder('forge', { root: 'r2', path: '' }, two), 'Forge');
});

test('a run of an action is counted, keeping the hundred used most', () => {
  deepEqual(countUse(undefined, 'add.link'), { 'add.link': 1 });
  deepEqual(countUse({ 'add.link': 1 }, 'add.link'), { 'add.link': 2 });
  const full = Object.fromEntries(Array.from({ length: 100 }, (_, i) => [`a.${i}`, i + 2]));
  const next = countUse(full, 'new.one');
  equal(Object.keys(next).length, 100);
  equal(next['a.0'], undefined, 'the least used goes');
  equal(next['new.one'], 1, 'the one just run stays');
});

test('an answer to earlier text is matched against the text as it is now', () => {
  const now = stillMatches(answer, 'moonr');
  deepEqual(now.models.map((m) => m.name), ['Moonrise Harbour']);
  deepEqual(now.folders, []);
  deepEqual(now.collections, []);
  deepEqual(stillMatches(null, 'x'), { models: [], folders: [], collections: [] }, 'no answer yet');
});

test('what matched is told with its nouns agreeing', () => {
  const g = (models, places, acts) => [{ id: 'models', items: Array(models) }, { id: 'places', items: Array(places) }, { id: 'actions', items: Array(acts) }];
  equal(matchWords(g(1, 0, 0), 'x'), '1 model matches “x”');
  equal(matchWords(g(2, 0, 0), 'x'), '2 models match “x”');
  equal(matchWords(g(1, 1, 0), 'x'), '1 model and 1 folder or collection match “x”');
  equal(matchWords(g(0, 2, 0), 'x'), '2 folders or collections match “x”');
  equal(matchWords(g(0, 0, 1), ' x '), '1 action matches “x”');
});

test('recent keeps the last five things opened, newest first, each once', () => {
  let r = [];
  for (const k of ['a', 'b', 'c', 'd', 'e', 'f']) r = remember(r, k);
  deepEqual(r, ['f', 'e', 'd', 'c', 'b']);
  deepEqual(remember(r, 'c'), ['c', 'f', 'e', 'd', 'b']);
  equal(keyOf.model({ id: 4 }), '#/model/4');
  equal(keyOf.folder({ root: 'r1a2b3c4d', path: 'loras/My styles' }), '#/library/folder/r1a2b3c4d/loras/My%20styles');
  equal(keyOf.collection({ id: 2, favourites: true }), '#/library/favourites');
  equal(keyOf.collection({ id: 2, favourites: false }), '#/library/collection/2');
  equal(keyOf.action({ id: 'tidy.open' }), 'action:tidy.open');
});

test('a folder reads with spaced slashes, its library folder first where there are several', () => {
  const one = [{ id: 'r1', label: 'ComfyUI' }];
  const two = [...one, { id: 'r2', label: 'Forge' }];
  equal(folderWords({ root: 'r1', path: 'loras/SDXL' }, one), 'loras / SDXL');
  equal(folderWords({ root: 'r1', path: 'loras/SDXL' }, two), 'ComfyUI › loras / SDXL');
  equal(folderWords({ root: 'r2', path: '' }, two), 'Forge');
});

test('Search lists the actions offered where it is, and only those first run allows', () => {
  const a = createActions();
  a.add({ id: 'one', title: 'One', search: true, run() {} });
  a.add({ id: 'two', title: 'Two', search: true, when: (ctx) => ctx.place === 'library', run() {} });
  a.add({ id: 'menu', title: 'Menu only', menus: ['model'], run() {} });
  deepEqual(a.offered('search', { place: 'tidy' }).map((x) => x.id), ['one']);
  deepEqual(a.offered('search', { place: 'library' }).map((x) => x.id), ['one', 'two']);
  deepEqual(a.offered('search', { place: 'library', only: ['two'] }).map((x) => x.id), ['two']);
  deepEqual(a.offered('model').map((x) => x.id), ['menu']);
});

test('a model’s update tag in Search says it as its row does', () => {
  equal(updateWords({ newer: 'v1.3' }), '1.3 is out');
  equal(updateWords({ newer: 'V5.0' }), '5.0 is out');
  equal(updateWords({ newer: 'beta' }), 'beta is out');
  equal(updateWords({ newer: '' }), 'An update is out', 'a newer file of the same name');
});

test('a search that couldn’t be asked says why, with Try again, and never that nothing matches', async () => {
  const { openSearch } = await import('../frame/search.js');
  const { testStage } = await import('./stage.helpers.js');
  const { closeTop } = await import('../ui/stage.js');
  const { createStore } = await import('../core/store.js');
  const { fakeApi, refuse, settled } = await import('./fakeapi.js');
  testStage();
  let down = true;
  const api = fakeApi((method, path) => {
    if (down) throw refuse(0, 'unreachable', 'Model Grimoire isn’t responding. Check that it’s still running.');
    if (path.startsWith('/api/search')) return { models: [], folders: [], collections: [] };
    return {};
  });
  const app = {
    api,
    stores: { kinds: createStore([]), roots: createStore([]), settings: createStore(null), ui: createStore({ recent: [] }) },
    context: () => ({}),
    actions: { offered: () => [], words: (a) => a.title },
    saveUi: () => {},
  };
  openSearch(app);
  try {
    const input = document.querySelector('.stage .search-input');
    input.value = 'sdxl';
    input.dispatchEvent(new Event('input'));
    await settled();
    await settled();
    const list = document.querySelector('.stage .search-list');
    const box = document.querySelector('.stage .search');
    const said = () => [...box.querySelectorAll('.search-none')].filter((e) => !e.hidden).map((e) => e.textContent).join(' ');
    equal(said().includes('Nothing matches'), false, 'not “Nothing matches”');
    equal(said().includes('isn’t responding'), true, 'why, in words');
    const again = [...box.querySelectorAll('button')].find((b) => b.textContent === 'Try again');
    equal(Boolean(again), true, 'Try again');
    equal(again.closest('[role="listbox"]'), null, 'no button inside the listbox');
    // A press by the keys: focus is on Try again when it is pressed, and
    // stays in Search's field through the draws that follow.
    down = false;
    again.focus();
    again.click();
    await settled();
    await settled();
    equal(document.activeElement, input, 'focus is in the field, not on the page');
    equal(said().includes('isn’t responding'), false, 'asked again, it answers');
    equal(list.textContent.includes('Nothing matches'), true, 'and now nothing matching is said');
  } finally {
    closeTop();
  }
});

test('Enter held down in Search opens nothing, as the press that opened Search may still be down; a fresh Enter opens the result', async () => {
  const { openSearch } = await import('../frame/search.js');
  const { testStage } = await import('./stage.helpers.js');
  const { closeTop, stageOpen } = await import('../ui/stage.js');
  const { createStore } = await import('../core/store.js');
  const { fakeApi, settled } = await import('./fakeapi.js');
  const { until } = await import('./runner.js');
  testStage();
  const api = fakeApi((method, path) => (path.startsWith('/api/search') ? { models: [], folders: [], collections: [] } : {}));
  const actions = createActions();
  let ran = 0;
  actions.add({ id: 'library.scan', title: 'Scan for new files', search: true, run: () => ran++ });
  // Run from Search before: with nothing typed it is the first result.
  let ui = { recent: ['action:library.scan'], used: { 'library.scan': 1 } };
  const store = createStore(ui);
  const app = {
    api,
    stores: { kinds: createStore([]), roots: createStore([]), settings: createStore(null), ui: store },
    context: () => ({}),
    actions,
    saveUi: (fn) => {
      ui = { ...ui, ...fn(ui) };
      store.set(ui);
    },
    go: () => {},
  };
  openSearch(app);
  try {
    await until(() => [...document.querySelectorAll('.stage [data-i]')].some((e) => e.textContent.includes('Scan for new files')), 'the action listed');
    const input = document.querySelector('.stage .search-input');
    const enter = (init = {}) => input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true, ...init }));
    enter({ repeat: true });
    await settled();
    equal(ran, 0, 'nothing run');
    equal(stageOpen(), true, 'Search stays open');
    enter();
    await settled();
    equal(ran, 1, 'a fresh Enter runs it');
    equal(stageOpen(), false);
  } finally {
    closeTop();
  }
});

test('with nothing typed and nothing to list, “Type to find” waits for the recent to be read; an action run is counted', async () => {
  const { openSearch } = await import('../frame/search.js');
  const { testStage } = await import('./stage.helpers.js');
  const { closeTop } = await import('../ui/stage.js');
  const { createStore } = await import('../core/store.js');
  const { fakeApi, settled } = await import('./fakeapi.js');
  testStage();
  let answer;
  const gone = new Promise((resolve) => (answer = resolve));
  const api = fakeApi(async (method, path) => {
    if (path === '/api/models/5') {
      await gone; // a recent model, no longer there
      throw new Error('not found');
    }
    if (path.startsWith('/api/search')) return { models: [], folders: [], collections: [] };
    return {};
  });
  const actions = createActions();
  let ran = 0;
  // A place's Open waits for typing, and is no starter: nothing to list.
  actions.add({ id: 'tidy.open', title: 'Open Tidy up', search: true, run: () => ran++ });
  let ui = { recent: ['#/model/5'], used: { 'tidy.open': 2 } };
  const store = createStore(ui);
  const app = {
    api,
    stores: { kinds: createStore([]), roots: createStore([]), settings: createStore(null), ui: store },
    context: () => ({}),
    actions,
    saveUi: (fn) => {
      ui = { ...ui, ...fn(ui) };
      store.set(ui);
    },
    go: () => {},
  };
  openSearch(app);
  const typeLine = () => [...document.querySelectorAll('.stage .search-none')].some((e) => !e.hidden && e.textContent === 'Type to find models, folders and actions.');
  try {
    await settled();
    equal(typeLine(), false, 'not while the recent are read');
    answer();
    await settled();
    await settled();
    equal(typeLine(), true, 'said once none of them is there');
    const input = document.querySelector('.stage .search-input');
    input.value = 'tidy';
    input.dispatchEvent(new Event('input'));
    await settled();
    const row = [...document.querySelectorAll('.stage [data-i]')].find((e) => e.textContent.includes('Open Tidy up'));
    row.click();
    await settled();
    equal(ran, 1, 'run');
    equal(ui.used['tidy.open'], 3, 'counted in used');
  } finally {
    closeTop();
  }
});
