// First run (places/settings/firstrun.js): the installs found are listed
// ticked, the first good one the main one; a folder inside or holding one
// ticked before it says why and keeps Next waiting while it is ticked; the
// foot counts what is ticked; the scan's rows follow its job; and Restore's
// words.

import { createApp } from '../frame/app.js';
import { firstRunPlace, firstRunRows, scanState } from '../places/settings/firstrun.js';
import { changeTags, clashWords, foundWhat, missingWords, pageFileWords, restoreLabel, restoreSentence, scanFootWords, within } from '../places/settings/words.js';
import { fakeApi } from './fakeapi.js';
import { deepEqual, equal, settled, test, until } from './runner.js';

const INSTALLS = [
  { id: 'i1', name: 'ComfyUI', path: 'D:\\ComfyUI\\models', layout: 'comfyui', models: 198, size: 301 * 1024 ** 3 },
  { id: 'i2', name: 'Forge', path: 'E:\\forge\\models', layout: 'forge', models: 16, size: 11 * 1024 ** 3 },
];

test('the installs found are ticked to start, the first the main one, with what was found', () => {
  const rows = firstRunRows({ installs: INSTALLS });
  deepEqual(rows.map((x) => [x.path, x.ticked, x.main, x.why]), [
    ['D:\\ComfyUI\\models', true, true, ''],
    ['E:\\forge\\models', true, false, ''],
  ]);
  equal(foundWhat(rows[0]), 'ComfyUI');
  equal(foundWhat({ install: { name: 'a111', file: 'extra_model_paths.yaml' } }), 'extra_model_paths.yaml', 'a folder an extra paths file names: the file');
  equal(foundWhat({ install: null }), '', 'a folder added here');
  deepEqual(scanFootWords(rows), ['214 models to scan', '312 GB']);
});

test('a folder inside or holding one ticked before it says why; unticking one moves the main tag', () => {
  const roots = [{ id: 'r1', label: 'loras', path: 'D:\\ComfyUI\\models\\loras', main: true }];
  let rows = firstRunRows({ installs: INSTALLS, roots });
  equal(rows[2].key, 'r1', 'a folder added here comes after the installs');
  equal(rows[2].why, 'It is inside D:\\ComfyUI\\models, which is ticked already, so its models would be listed twice.');
  equal(rows[2].main, false);
  deepEqual(scanFootWords(rows), ['214 models to scan', '312 GB'], 'what can’t be added isn’t counted');
  // Unticked, ComfyUI no longer holds it back; the folder inside is fine.
  rows = firstRunRows({ installs: INSTALLS, roots, ticked: new Map([['i1', false]]) });
  equal(rows[2].why, '');
  equal(rows[1].main, true, 'Forge is the first ticked now');
  // A folder holding one before it.
  equal(clashWords('D:\\ComfyUI', ['D:\\ComfyUI\\models']), 'It holds D:\\ComfyUI\\models, which is ticked already, so its models would be listed twice.');
  equal(clashWords('D:\\ComfyUI\\models2', ['D:\\ComfyUI\\models']), '', 'a name that only starts the same');
  equal(within('d:/comfyui/models/loras', 'D:\\ComfyUI\\models'), false, 'one separator at a time');
  equal(within('D:\\COMFYUI\\models\\loras', 'D:\\ComfyUI\\models'), true, 'whatever its case');
});

test('nothing ticked has nothing to scan', () => {
  const rows = firstRunRows({ installs: INSTALLS, ticked: new Map([['i1', false], ['i2', false]]) });
  deepEqual(scanFootWords(rows), ['Nothing to scan yet']);
  equal(rows.some((x) => x.main), false);
  equal(firstRunRows({}).length, 0);
});

test('a library folder of an install found is one row, counted by its scan', () => {
  const roots = [{ id: 'r9', label: 'ComfyUI', path: 'd:\\comfyui\\models\\', main: true }];
  const rows = firstRunRows({ installs: INSTALLS, roots, counts: new Map([['r9', { count: 3, size: 1024 }]]) });
  equal(rows.length, 2);
  equal(rows[0].root.id, 'r9');
  equal(rows[0].models, 3);
});

test('a folder is read, done or waiting as the scan’s job says', () => {
  const root = { id: 'r1', label: 'ComfyUI', path: 'D:\\ComfyUI\\models' };
  const other = { id: 'r2', label: 'Forge', path: '/home/me/forge/models' };
  const job = { kind: 'scan', state: 'running', progress: { done: 128, total: 198, note: 'ComfyUI/checkpoints/SDXL/juggernautXL_v10.safetensors' } };
  deepEqual(scanState(root, { job, seen: new Set(), ended: false }), { state: 'reading', file: 'checkpoints\\SDXL\\juggernautXL_v10.safetensors', done: 128, total: 198 });
  deepEqual(scanState(other, { job, seen: new Set(), ended: false }), { state: 'waiting' });
  deepEqual(scanState(other, { job, seen: new Set(['r2']), ended: false }), { state: 'done' });
  deepEqual(scanState(other, { job: null, seen: new Set(), ended: true }), { state: 'done' });
  equal(scanState({ ...other, label: 'Forge' }, { job: { ...job, progress: { note: 'Forge/Lora/a.safetensors' } }, seen: new Set(), ended: false }).file, 'Lora/a.safetensors');
});

test('Restore says what it would do', () => {
  const p = {
    models: 1204, here: 1180, changes: [{ id: 1 }], collections: [],
    missing: new Array(24).fill(0).map((_, n) => ({ n, to: { root: 'r1', path: '' }, place: 'Main' })),
  };
  equal(restoreSentence(p), '1,204 models in the file: 1,180 in your library, 24 not.');
  equal(restoreSentence({ ...p, collections: ['Portraits'] }), '1,204 models in the file: 1,180 in your library, 24 not.', 'its rows say the collection');
  // Two of the file's models match one here: both sides count the file's.
  equal(restoreSentence({ models: 5, here: 4, changes: [{ id: 1 }], collections: [], missing: [{ n: 3 }, { n: 4 }] }), '5 models in the file: 3 in your library, 2 not.');
  equal(restoreSentence({ models: 3, here: 3, changes: [], collections: [], missing: [] }), '3 models in the file, all in your library with the same notes, marks and collections. There’s nothing to restore.');
  deepEqual(changeTags({ note: { from: '', to: 'x' }, mark: { from: '', to: 'keep' }, collections: ['Portraits'] }),
    [{ words: 'Note', replaces: false }, { words: 'Keep', replaces: false }, { words: '+ Portraits', replaces: false }]);
  deepEqual(changeTags({ note: { from: 'a', to: 'b' }, mark: { from: 'remove', to: 'keep' }, adult: { from: null, to: true } }),
    [{ words: 'Note', replaces: true }, { words: 'Keep', replaces: true }, { words: 'Adult', replaces: false }]);
  equal(restoreLabel({ changes: new Array(312).fill({}), collections: [] }, 3), 'Restore 312 models and download 3');
  equal(restoreLabel({ changes: [], collections: [] }, 1), 'Download 1 model');
  equal(restoreLabel({ changes: [], collections: ['A'] }, 0), 'Make 1 collection');
  equal(restoreLabel({ changes: [], collections: [] }, 0), 'Nothing to restore');
  equal(missingWords({ to: { root: 'r1', path: 'loras/SDXL' }, place: 'Main/loras/SDXL' }), 'Main › loras / SDXL');
  equal(missingWords({ to: null, why: 'Nothing is known to fetch it from.' }), 'Nothing is known to fetch it from.');
  equal(missingWords({ to: { root: 'r1', path: '' }, linked: true, place: 'Main' }), 'Linked manually: the file on its page is different');
  equal(pageFileWords({ pageFile: 'moonlit.safetensors', file: 'mine.safetensors' }), 'moonlit.safetensors is a different file from mine.safetensors, the one this export lists.');
});

// appWith is an app whose roots are roots, answering the rest with nothing.
async function appWith(roots) {
  const api = fakeApi((method, path) => {
    if (path === '/api/roots' && method === 'GET') return { items: roots };
    if (path === '/api/settings') return { revision: 1, settings: { library: { layout: 'comfyui', baseSubfolders: true }, accounts: { civitaiSite: 'civitai.com' } } };
    if (path === '/api/layout') return { kinds: [] };
    if (path === '/api/app') return {};
    return { items: [] };
  });
  const app = createApp({ api, location: { hash: '' }, history: { pushState() {}, replaceState() {} } });
  await app.reload();
  return { app, api };
}

test('first run is gone into only while there is no library folder; its steps go on once one is added', async () => {
  const { app } = await appWith([{ id: 'r1', label: 'ComfyUI', path: 'D:\\ComfyUI\\models', main: true }]);
  app.go('#/library');
  app.go('#/first-run');
  equal(app.stores.route.get().place, 'library', 'by the address, or Back, over a library');
  const empty = await appWith([]);
  empty.app.go('#/first-run');
  equal(empty.app.stores.route.get().place, 'first-run');
  empty.app.stores.roots.set([{ id: 'r2', label: 'Forge', path: 'E:\\forge\\models', main: true }]);
  empty.app.go('#/first-run/accounts');
  equal(empty.app.stores.route.get().place, 'first-run', 'Next goes on to Accounts');
  equal(empty.app.stores.route.get().item, 'accounts');
});

test('the app’s info read again keeps focus on the box that has it', async () => {
  const { app } = await appWith([{ id: 'r1', label: 'ComfyUI', path: 'D:\\ComfyUI\\models', main: true }]);
  const host = document.createElement('div');
  document.body.append(host);
  const view = firstRunPlace(app).mount(host, { place: 'first-run', item: 'folders' });
  await until(() => host.querySelector('.first-run-tick input'), 'the folder’s box');
  const box = host.querySelector('.first-run-tick input');
  box.focus();
  app.stores.info.set({ dataFolder: 'D:\\Grimoire' });
  equal(document.activeElement, box);
  // The shared folder's notice, read again, keeps focus on Keep this folder;
  // once it is answered and goes, focus goes on to the first box.
  app.stores.info.set({ dataFolder: 'D:\\Grimoire', dataFolderShared: true });
  const keep = [...host.querySelectorAll('.first-run-notice button')].find((b) => b.textContent === 'Keep this folder');
  keep.focus();
  app.stores.info.set({ dataFolder: 'D:\\Grimoire', dataFolderShared: true, version: '1' });
  equal(document.activeElement, keep, 'the notice read again');
  app.stores.info.set({ dataFolder: 'D:\\Grimoire', dataFolderShared: false });
  equal(document.activeElement, box, 'the notice gone');
  view.unmount?.();
  host.remove();
});

test('Skip for now takes off only the folders added in first run', async () => {
  const kept = { id: 'r1', label: 'ComfyUI', path: 'D:\\ComfyUI\\models', main: true };
  const { app, api } = await appWith([kept]);
  const host = document.createElement('div');
  document.body.append(host);
  const view = firstRunPlace(app).mount(host, { place: 'first-run', item: 'folders' });
  app.stores.roots.set([kept, { id: 'r2', label: 'loras', path: 'E:\\loras', main: false }]);
  await settled();
  [...host.querySelectorAll('button')].find((b) => b.textContent === 'Skip for now').click();
  await until(() => api.calls.some((c) => c.method === 'DELETE'), 'a folder taken off');
  await settled();
  deepEqual(api.calls.filter((c) => c.method === 'DELETE').map((c) => c.path), ['/api/roots/r2']);
  deepEqual(app.stores.roots.get().map((x) => x.id), ['r1']);
  view.unmount?.();
  host.remove();
});

test('Accounts offers Back and Next alone, and Scan switches looking the models up', async () => {
  const { app, api } = await appWith([{ id: 'r1', label: 'ComfyUI', path: 'D:\\ComfyUI\\models', main: true }]);
  const host = document.createElement('div');
  document.body.append(host);
  const view = firstRunPlace(app).mount(host, { place: 'first-run', item: 'accounts' });
  const shown = () => [...host.querySelectorAll('.first-run-foot button')].filter((b) => !b.hidden).map((b) => b.textContent);
  deepEqual(shown(), ['Back', 'Next']);
  equal(host.querySelector('.first-run-foot-words').textContent, 'You can add these later in Settings.');
  view.update({ place: 'first-run', item: 'scan' });
  deepEqual(shown(), ['Back', 'Open the library']);
  const look = [...host.querySelectorAll('.settings-row')].find((r) => r.querySelector('.settings-row-name')?.textContent === 'Look up new models on Civitai and Hugging Face');
  equal(look.querySelector('input').checked, false, 'off, as Identify new files is to start');
  look.querySelector('input').click();
  await until(() => api.calls.some((c) => c.method === 'PUT' && c.path === '/api/settings'), 'the save');
  equal(api.calls.find((c) => c.method === 'PUT').body.settings.background.identifyNew, true);
  view.unmount?.();
  host.remove();
});
