// Settings (places/settings): a change saves at once and answers under its
// row; a refused value says why with the invalid edge; a crossed save shows
// the value as it is now and says so until the next change; a switch that
// wasn't saved goes back; lists are read again before they are sent; and
// the words each row says.

import { ApiError } from '../core/api.js';
import { createApp } from '../frame/app.js';
import { parse } from '../frame/routes.js';
import { SECTIONS, settingsPlace } from '../places/settings/settings.js';
import { finds, fold } from '../places/settings/find.js';
import { aboutSection } from '../places/settings/about.js';
import { librarySection } from '../places/settings/library.js';
import { accountsSection, againWords } from '../places/settings/accounts.js';
import { numberRow, switchRow } from '../places/settings/fields.js';
import { group, pathParts } from '../places/settings/rows.js';
import { picturesSection } from '../places/settings/sections.js';
import { ACCOUNTS, NUMBERS, RULES, accountButtons, accountLine, holds, hoursWords, placeWords, rememberedName, ruleFigure, speedCheck, updateWords } from '../places/settings/words.js';
import { fakeApi } from './fakeapi.js';
import { deepEqual, equal, settled, test, until } from './runner.js';

const SETTINGS = {
  library: { layout: 'comfyui', baseSubfolders: true, moveSidecars: true },
  downloads: { filesAtOnce: 2, connections: 16, speedLimit: 0, timed: { mode: 'off', start: '01:00', end: '07:00', limit: 0 }, autoRetry: true },
  pictures: { fetchSamples: true, coverAdult: true, outputFolders: ['D:\\out', 'E:\\renders'], workflowsFolder: '' },
  accounts: { civitaiSite: 'civitai.com' },
  background: { checkModelUpdates: true, leftoverDays: 0 },
};

// appOver is an app holding SETTINGS at revision 1, whose PUTs answer from
// handle, else are saved.
async function appOver(handle = () => null) {
  const api = fakeApi((method, path, body) => {
    const own = handle(method, path, body);
    if (own !== null) return own;
    if (path === '/api/settings' && method === 'PUT') return { revision: body.revision + 1, settings: body.settings };
    if (path === '/api/settings') return { revision: 1, settings: structuredClone(SETTINGS) };
    if (path === '/api/layout') return { kinds: [{ kind: 'lora', label: 'LoRA', folder: 'loras' }] };
    if (path === '/api/app') return {};
    return { items: [] };
  });
  const app = createApp({ api, location: { hash: '' }, history: { pushState() {}, replaceState() {} } });
  await app.reload();
  return { app, api };
}

const puts = (api) => api.calls.filter((c) => c.method === 'PUT' && c.path === '/api/settings');

test('a number saves what was typed, once, against the revision held', async () => {
  const { app, api } = await appOver();
  const n = numberRow(app, { group: 'downloads', key: 'filesAtOnce', name: 'Downloads at once' });
  document.body.append(n.row.el);
  n.field.input.value = '3';
  n.field.input.dispatchEvent(new Event('change'));
  await until(() => app.stores.settings.get().revision === 2, 'the save');
  equal(puts(api).length, 1);
  equal(puts(api)[0].body.revision, 1);
  equal(puts(api)[0].body.settings.downloads.filesAtOnce, 3);
  equal(puts(api)[0].body.settings.downloads.connections, 16, 'the rest as held');
  n.row.el.remove();
});

test('a value that can’t be used takes the invalid edge and says why under its row, and isn’t sent', async () => {
  const { app, api } = await appOver();
  const n = numberRow(app, { group: 'downloads', key: 'speedLimit', name: 'Speed limit', unit: 'MB/s', placeholder: 'No limit' });
  document.body.append(n.row.el);
  n.field.input.value = '0';
  n.field.input.dispatchEvent(new Event('change'));
  await settled();
  equal(n.field.input.getAttribute('aria-invalid'), 'true');
  equal(n.row.reason.hidden, false);
  equal(n.row.reason.textContent, 'Use 1 or more, or leave it empty for no limit.');
  equal(n.row.el.contains(n.row.reason), true, 'the reason is under the row');
  equal(puts(api).length, 0);
  // Empty is no limit, and the reason goes as it is typed.
  n.field.input.value = '';
  n.field.input.dispatchEvent(new Event('input'));
  equal(n.row.reason.hidden, true);
  n.row.el.remove();
});

test('the server’s refusal says why under the row', async () => {
  const { app } = await appOver((method, path) => {
    if (method === 'PUT' && path === '/api/settings') throw new ApiError(400, 'invalid', 'Connections per file must be between 1 and 64.', 'downloads.connections');
    return null;
  });
  const n = numberRow(app, { group: 'downloads', key: 'connections', name: 'Connections for each file' });
  document.body.append(n.row.el);
  n.field.input.value = '12';
  n.field.input.dispatchEvent(new Event('change'));
  await until(() => !n.row.reason.hidden, 'the reason');
  equal(n.row.reason.textContent, 'Connections per file must be between 1 and 64.');
  n.row.el.remove();
});

test('a crossed save shows the value as it is now and says so, gone at the next change', async () => {
  let crossed = true;
  const { app } = await appOver((method, path, body) => {
    if (method === 'PUT' && path === '/api/settings' && crossed) {
      crossed = false;
      throw new ApiError(409, 'stale', 'The settings changed.');
    }
    if (method === 'GET' && path === '/api/settings' && !crossed) {
      return { revision: 5, settings: { ...structuredClone(SETTINGS), downloads: { ...SETTINGS.downloads, filesAtOnce: 6 } } };
    }
    return null;
  });
  const a = numberRow(app, { group: 'downloads', key: 'filesAtOnce', name: 'Downloads at once' });
  const b = switchRow(app, { group: 'downloads', key: 'autoRetry', name: 'Try again by itself' });
  document.body.append(a.row.el, b.row.el);
  a.field.input.value = '3';
  a.field.input.dispatchEvent(new Event('change'));
  await until(() => !a.row.crossed.hidden, 'the crossed line');
  equal(a.row.crossed.textContent, 'Changed elsewhere to 6 while you typed 3, so 3 wasn’t saved.');
  equal(a.field.input.value, '6', 'the value as it is now');
  // The next change, made anywhere, clears it.
  b.input.checked = false;
  b.input.dispatchEvent(new Event('change'));
  await until(() => app.stores.settings.get().revision === 6, 'the switch saved');
  equal(a.row.crossed.hidden, true);
  a.row.el.remove();
  b.row.el.remove();
});

test('a switch that wasn’t saved goes back and says why', async () => {
  const { app } = await appOver((method, path) => {
    if (method === 'PUT' && path === '/api/settings') throw new ApiError(500, 'internal', 'The settings couldn’t be written.');
    return null;
  });
  const s = switchRow(app, { group: 'library', key: 'baseSubfolders', name: 'A folder for each base model' });
  document.body.append(s.row.el);
  equal(s.input.checked, true);
  s.input.checked = false;
  s.input.dispatchEvent(new Event('change'));
  await until(() => !s.row.reason.hidden, 'the reason');
  equal(s.input.checked, true, 'back to what is held');
  equal(s.row.reason.textContent, 'The settings couldn’t be written.');
  s.row.el.remove();
});

test('removing an output folder is built from the settings held in its turn, and focus goes to the one in its place', async () => {
  const { app, api } = await appOver();
  const p = picturesSection(app);
  const host = document.createElement('div');
  host.append(...p.groups);
  document.body.append(host);
  // Another change to the list lands before the removal's turn.
  app.stores.settings.set({ revision: 3, settings: { ...structuredClone(SETTINGS), pictures: { ...SETTINGS.pictures, outputFolders: ['D:\\out', 'E:\\renders', 'F:\\more'] } } });
  p.update();
  const remove = [...host.querySelectorAll('button')].find((b) => b.getAttribute('aria-label') === 'Remove D:\\out');
  remove.focus();
  remove.click();
  await until(() => puts(api).length === 1, 'the save');
  deepEqual(puts(api)[0].body.settings.pictures.outputFolders, ['E:\\renders', 'F:\\more']);
  await until(() => document.activeElement?.getAttribute('aria-label') === 'Remove E:\\renders', 'focus on the next');
  host.remove();
});

test('a token’s row says where it stands and offers only what can be done', () => {
  equal(accountLine(undefined), 'Not set');
  equal(accountLine({ set: false }), 'Not set');
  equal(accountLine({ set: true, source: 'saved', last4: '1a2b' }), 'Ends in 1a2b');
  equal(accountLine({ set: true, source: 'env', env: 'HF_TOKEN' }), 'From HF_TOKEN: change it there');
  equal(accountLine({ set: true, source: 'login' }), 'From hf auth login. One pasted here wins.');
  deepEqual(accountButtons({ set: false }), ['paste']);
  deepEqual(accountButtons({ set: true, source: 'saved' }), ['replace', 'remove']);
  deepEqual(accountButtons({ set: true, source: 'login' }), ['paste']);
  deepEqual(accountButtons({ set: true, source: 'env' }), []);
  equal(ACCOUNTS[0].where('civitai.red'), 'https://civitai.red/user/account');
});

test('a token saved hides Paste and hands focus to Replace in its row', async () => {
  const { app } = await appOver();
  app.stores.accounts.set({ civitai: { set: false }, huggingface: { set: false } });
  const s = accountsSection(app);
  const host = document.createElement('div');
  host.append(...s.groups);
  document.body.append(host);
  const paste = host.querySelector('[aria-label="Paste a Civitai API key…"]');
  paste.focus();
  app.stores.accounts.set({ civitai: { set: true, source: 'saved', last4: 'wxyz' }, huggingface: { set: false } });
  equal(paste.hidden, true);
  equal(document.activeElement?.getAttribute('aria-label'), 'Replace the Civitai API key…');
  equal(host.querySelector('[data-service="civitai"] .settings-row-hint').textContent, 'Ends in wxyz');
  app.stores.accounts.set({ civitai: { set: true, source: 'saved', last4: 'wxyz' }, huggingface: { set: false } });
  equal(host.querySelectorAll('[data-service="civitai"] .settings-row-hint .state-done').length, 1, 'one saved here leads with done’s tick, once');
  equal(host.querySelectorAll('[data-service="huggingface"] .settings-row-hint .state').length, 0);
  s.destroy();
  host.remove();
});

test('a library row that goes hands focus to the one in its place, never the page', async () => {
  const comfy = { id: 'c1', label: 'ComfyUI', path: 'D:\\ComfyUI\\models', main: true };
  const forge = { id: 'f1', label: 'Forge', path: 'D:\\Forge\\models', main: false };
  let remembered = [{ kind: 'lora', base: 'SDXL', folder: { root: 'c1', path: 'loras' } }];
  let hidden = [{ root: 'c1', path: 'old' }];
  const { app } = await appOver((method, path, body) => {
    if (path === '/api/destinations') return method === 'PUT' ? { items: (remembered = body.items) } : { items: remembered };
    if (path === '/api/hidden-folders') return method === 'PUT' ? { folders: (hidden = body.folders) } : { folders: hidden };
    if (path === '/api/comfy/installs') return { items: [{ id: 'i1', path: forge.path, kind: 'forge', models: 3, size: 10 }] };
    if (path === '/api/comfy/snippets') return { items: [], files: [] };
    if (path === '/api/roots' && method === 'POST') return forge;
    return null;
  });
  app.stores.roots.set([comfy]);
  const s = librarySection(app);
  const host = document.createElement('div');
  host.append(...s.groups);
  document.body.append(host);
  s.read();
  const byLabel = (l) => [...host.querySelectorAll('button')].find((b) => b.getAttribute('aria-label') === l);
  await until(() => byLabel('Forget where SDXL LoRAs go') && byLabel('Show ComfyUI › old again') && byLabel(`Add ${forge.path} as a library folder`), 'the rows');

  // The last remembered and hidden folders: their box goes, and focus goes
  // on to the control now in their place.
  const remembered1 = byLabel('Forget where SDXL LoRAs go');
  const rememberedBox = remembered1.closest('.settings-group');
  remembered1.focus();
  remembered1.click();
  await until(() => document.activeElement === byLabel('Show ComfyUI › old again'), 'focus on Hidden’s row');
  equal(rememberedBox.hidden, true, 'Remembered folders goes with its last row');
  const hiddenBox = byLabel('Show ComfyUI › old again').closest('.settings-group');
  byLabel('Show ComfyUI › old again').click();
  await until(() => document.activeElement === byLabel(`Add ${forge.path} as a library folder`), 'focus on the install’s Add');
  equal(hiddenBox.hidden, true, 'Hidden folders goes with its last row');

  // An install added: focus goes to the library folder it became.
  byLabel(`Add ${forge.path} as a library folder`).focus();
  byLabel(`Add ${forge.path} as a library folder`).click();
  await until(() => document.activeElement?.getAttribute('aria-label') === 'More: rename, move, remove Forge', 'focus on its More');
  s.destroy();
  host.remove();
});

test('a group put in another order keeps focus in the row that holds it', () => {
  const rows = ['a', 'b', 'c'].map((n) => {
    const el = document.createElement('div');
    el.append(Object.assign(document.createElement('button'), { textContent: n }));
    return el;
  });
  const g = group('Folders', rows);
  document.body.append(g.el);
  const [a, b, c] = rows;
  c.querySelector('button').focus();
  g.set([c, a, b]); // c moved up twice
  deepEqual([...g.box.children], [c, a, b]);
  equal(document.activeElement, c.querySelector('button'));
  g.set([a, c, b]);
  deepEqual([...g.box.children], [a, c, b]);
  g.set([b, a, c]);
  deepEqual([...g.box.children], [b, a, c]);
  equal(document.activeElement, c.querySelector('button'));
  g.el.remove();
});

test('Refresh hidden as it reads hands focus to the Site', async () => {
  const { app } = await appOver((method, path) => {
    if (path === '/api/civitai/read-again' && method === 'POST') return { job: 9 };
    if (path === '/api/civitai/read-again') return { files: 2, models: 3 };
    return null;
  });
  app.stores.accounts.set({ civitai: { set: false }, huggingface: { set: false } });
  const s = accountsSection(app);
  const host = document.createElement('div');
  host.append(...s.groups);
  document.body.append(host);
  s.read();
  const refresh = [...host.querySelectorAll('button')].find((b) => b.textContent === 'Refresh');
  await until(() => !refresh.closest('[hidden]'), 'Refresh offered');
  refresh.focus();
  refresh.click();
  await until(() => refresh.hidden, 'reading');
  equal(document.activeElement?.closest('.segmented') !== null && host.contains(document.activeElement), true, 'focus on the Site');
  s.destroy();
  host.remove();
});

test('Check now ends with its job, whether its end is heard before the check’s answer or by a load', async () => {
  let answer = null;
  let jobs = [];
  const { app } = await appOver((method, path) => {
    if (path === '/api/update/check') return new Promise((r) => (answer = r));
    if (path === '/api/update') return { current: '0.3.0', checked: '2026-12-12T10:00:00Z' };
    if (path.startsWith('/api/jobs')) return { items: jobs };
    return null;
  });
  const s = aboutSection(app);
  const host = document.createElement('div');
  host.append(...s.groups);
  document.body.append(host);
  await s.read();
  const check = [...host.querySelectorAll('button')].find((b) => b.textContent === 'Check now');
  const line = host.querySelector('.settings-update .settings-row-name');
  const checking = () => line.textContent === 'Checking for a newer version…' || check.getAttribute('aria-disabled') === 'true';

  // A check that fails at once: its job.done comes before the answer.
  check.click();
  await until(() => answer, 'the check sent');
  app.event({ id: 1, event: 'job.done', data: JSON.stringify({ id: 5, kind: 'update-check', state: 'failed', error: { code: 'offline', message: 'No answer.' } }) });
  answer({ job: 5 });
  await settled();
  equal(checking(), false, 'its end heard first');

  // One that ends while the stream is away: the load after reads it.
  answer = null;
  check.click();
  await until(() => answer, 'checked again');
  answer({ job: 6 });
  await until(() => checking(), 'checking');
  jobs = [{ id: 6, kind: 'update-check', state: 'done' }];
  await app.reload();
  await settled();
  equal(checking(), false, 'its end read by the load');
  s.destroy();
  host.remove();
});

test('the words of folders, numbers, hours, rules and updates', () => {
  equal(placeWords('ComfyUI', 'loras/SDXL'), 'ComfyUI › loras / SDXL');
  equal(placeWords('ComfyUI', ''), 'ComfyUI');
  const kinds = [{ kind: 'lora', label: 'LoRA' }, { kind: 'checkpoint', label: 'Checkpoint' }];
  equal(rememberedName({ kind: 'lora', base: 'SDXL' }, kinds), 'SDXL LoRAs');
  equal(rememberedName({ kind: 'checkpoint', base: '' }, kinds), 'Checkpoints');
  equal(NUMBERS.filesAtOnce.check('9'), 'Use a whole number from 1 to 8.');
  equal(NUMBERS.filesAtOnce.check('3'), '');
  equal(NUMBERS.connections.check('2.5'), 'Use a whole number from 1 to 64.');
  equal(speedCheck('fast', true), 'Type a speed in MB/s, like 5, or leave it empty for no limit.');
  equal(speedCheck('', true), '');
  equal(speedCheck('', false), 'Type a speed in MB/s, like 5.');
  equal(speedCheck('9999999999999', true), 'Use at most 100,000 MB/s, or leave it empty for no limit.', 'more than the server can hold');
  equal(speedCheck('100000', false), '');
  equal(speedCheck('100001', false), 'Use at most 100,000 MB/s.');
  equal(speedCheck('0.0000001', true), 'Use 1 or more, or leave it empty for no limit.', 'a speed that saves as nothing');
  equal(NUMBERS.slowFloor.check('99999999999999999'), 'Use a whole number from 0 to 1,000,000 KB/s.');
  equal(NUMBERS.slowFloor.check('0'), '');
  equal(NUMBERS.speedLimit.read(5 * 1024 ** 2), '5');
  equal(NUMBERS.speedLimit.read(0), '');
  equal(NUMBERS.speedLimit.write('2.5'), Math.round(2.5 * 1024 ** 2));
  equal(NUMBERS.speedLimit.write(''), 0);
  equal(hoursWords({ mode: 'limit', start: '09:00', end: '18:00', limit: 5 * 1024 ** 2 }), '09:00 to 18:00 at most 5 MB/s');
  equal(hoursWords({ mode: 'window', start: '01:00', end: '07:00' }), 'only 01:00 to 07:00');
  const [updates, identify, links, leftovers] = RULES;
  equal(ruleFigure(links, { on: false, would: 2 }), '2 to link');
  equal(ruleFigure(leftovers, { on: false, would: 0 }), 'None to remove');
  equal(ruleFigure(updates, { on: false, would: 1204 }), '1,204 to check');
  equal(ruleFigure(updates, { on: true }), '', 'on, and not run yet: nothing to say');
  equal(ruleFigure(leftovers, { on: true }), '');
  equal(ruleFigure(identify, { on: false, would: 3 }), '3 to look up');
  equal(ruleFigure(identify, { on: true, would: 0 }), 'None to look up');
  equal(ruleFigure(identify, { on: false, would: null }), '', 'not read yet');
  equal(ruleFigure(links, { on: false, would: null }), '', 'not read yet');
  const now = new Date(2026, 11, 12, 15, 0).getTime();
  equal(ruleFigure(links, { on: true, ran: new Date(2026, 11, 12, 10, 42).toISOString(), now }), 'Ran today 10:42');
  equal(ruleFigure(updates, { on: true, ran: new Date(2026, 11, 11, 10, 42).toISOString(), now }), 'Checked yesterday');
  equal(ruleFigure(links, { on: true, ran: new Date(2026, 11, 8, 10, 42).toISOString(), now }), 'Ran 8 Dec');
  equal(updateWords({ why: 'This is a development build, so it can’t update itself.' }), 'This is a development build, so it can’t update itself.');
  equal(updateWords({ current: '0.9.2', staged: '0.9.3' }), '0.9.3 is ready and starts the next time the app restarts.');
  equal(updateWords({ current: '0.9.2', available: { version: '0.9.3' } }), '0.9.3 is out. You have 0.9.2.');
  equal(updateWords({ current: '0.9.2', checked: new Date(2026, 11, 12, 10, 42).toISOString() }), 'Up to date. Last checked at 10:42.');
  equal(againWords({ files: 14, models: 96 }), 'Tries again to identify 14 files another site didn’t, and refreshes the details and pictures of 96 models.');
  equal(againWords({}), '');
});

test('settings that couldn’t be read head whichever section is open, and General’s address opens Library', async () => {
  const { app } = await appOver((method, path) => (path === '/api/app' ? { settingsBroken: true } : null));
  const panel = document.createElement('div');
  document.body.append(panel);
  const view = settingsPlace(app).mount(panel, parse('#/settings/general'));
  equal(panel.querySelector('.settings-title').textContent, 'Library');
  const lead = () => panel.querySelector('.settings-notice .notice')?.textContent ?? '';
  equal(lead().startsWith('Your settings couldn’t be read'), true, 'on Library');
  view.update(parse('#/settings/automatic'));
  equal(panel.querySelector('.settings-title').textContent, 'Automatic');
  equal(lead().startsWith('Your settings couldn’t be read'), true, 'on Automatic');
  view.unmount();
  panel.remove();
});

test('a folder’s path is cut in the middle, its last two folders whole, and what it holds is two facts', () => {
  deepEqual(pathParts('D:\\Models\\ComfyUI\\models'), ['D:\\Models\\', 'ComfyUI\\models']);
  deepEqual(pathParts('/home/me/ComfyUI/models'), ['/home/me/', 'ComfyUI/models']);
  deepEqual(pathParts('D:\\models'), ['', 'D:\\models'], 'a short path is all end');
  const long = `E:\\${'a'.repeat(40)}\\${'b'.repeat(40)}`;
  const [start, end] = pathParts(long);
  equal(start + end, long);
  equal(end.length, 32, 'a long end is held to its 32 last characters');
  deepEqual(holds(55, 6.28 * 1024 ** 2), ['55 models', '6.28 MB']);
  deepEqual(holds(1, 0), ['1 model', '0 B']);
});

// ── Find a setting ──────────────────────────────────────────────────

// settingsShown mounts Settings in a page of its own, its sidebar's field
// in the document; route changes reach the view as the frame sends them.
// type puts words in the field as typed; found answers the matches as
// [section, name] pairs, and current the one Enter would choose.
async function settingsShown(handle) {
  const { app } = await appOver(handle);
  app.stores.roots.set([{ id: 'r1', label: 'Models', path: 'D:\\Models', main: true }]);
  app.stores.space.set([{ root: 'r1', drive: 'D:', free: 1, total: 2 }]);
  const place = settingsPlace(app);
  const panel = document.createElement('div');
  const field = place.sidebar().top;
  document.body.append(field, panel);
  const view = place.mount(panel, parse('#/settings'));
  const off = app.stores.route.subscribe((r) => view.update(r));
  const input = field.querySelector('input');
  const list = () => place.sidebar().groups[0].el;
  const type = (text) => {
    input.value = text;
    input.dispatchEvent(new Event('input'));
  };
  const key = (k) => {
    const ev = new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true });
    input.dispatchEvent(ev);
    return ev.defaultPrevented;
  };
  const found = () => [...(list()?.querySelectorAll('.settings-match') ?? [])].map((o) => [o.closest('.settings-match-group').querySelector('.settings-match-label').textContent, o.textContent]);
  const current = () => list()?.querySelector('.settings-match[aria-selected="true"]')?.textContent ?? '';
  const done = () => {
    off();
    view.unmount();
    field.remove();
    panel.remove();
  };
  return { app, place, view, panel, input, list, type, key, found, current, done };
}

test('a setting is found by every word typed, in its name or hint, whatever the case and accents', () => {
  const restart = 'Restart connections slower than 0 never restarts one.';
  equal(finds('slow', restart), true);
  equal(finds('RESTART  Slower', restart), true, 'case, and words in any order');
  equal(finds('restart hours', restart), false, 'every word must be there');
  equal(finds('never', restart), true, 'in the hint');
  equal(finds('résumé', 'Resume a download'), true);
  equal(finds('resume', 'Où est le résumé'), true);
  equal(finds('doesn\'t', 'A file that doesn’t match is set aside'), true, 'punctuation is a space');
  equal(finds('', restart), false, 'nothing typed finds nothing');
  equal(finds(' › ', restart), false);
  equal(fold('Record file (.json)'), 'record file json');
});

test('every box and row a section draws is found under its name from any section, and only what shows', async () => {
  const s = await settingsShown();
  for (const sec of SECTIONS) {
    s.view.update(parse(`#/settings/${sec.id}`));
    await settled();
    const shows = (el) => el.checkVisibility() && el.textContent.trim() !== '';
    const drawn = [
      ...[...s.panel.querySelectorAll('.settings-group-label')].filter(shows),
      ...[...s.panel.querySelectorAll('.settings-row-name')].filter((el) => shows(el) && !el.matches('.mono, .is-plain')),
    ].map((el) => el.textContent.trim());
    equal(drawn.length > 0, true, `${sec.label} draws some`);
    // Read from another section, as drawn by its own code there.
    s.view.update(parse(sec.id === 'about' ? '#/settings/library' : '#/settings/about'));
    for (const name of drawn) {
      s.type(name);
      equal(s.found().some(([at, n]) => at === sec.label && n === name), true, `${name} found under ${sec.label}`);
    }
  }
  // A hidden row isn't: Refresh from civitai.com shows only once there is
  // something to read again.
  s.view.update(parse('#/settings/accounts'));
  await until(() => s.panel.querySelector('.settings-row[hidden] .settings-row-name')?.textContent === 'Refresh from civitai.com', 'Refresh named, and hidden');
  s.type('Refresh from');
  deepEqual(s.found(), []);
  s.type('zzz');
  deepEqual(s.found(), []);
  equal(s.list().querySelector('.settings-matches-none').textContent, 'No setting matches “zzz”.');
  s.done();
});

test('a box that shows once its section has read is found while that section is open', async () => {
  const s = await settingsShown((method, path) => (path === '/api/comfy/installs' ? { items: [{ id: 'i1', path: 'E:\\ComfyUI', name: 'ComfyUI', models: 3, size: 10 }] } : null));
  await until(() => s.panel.querySelector('.settings-row-name.mono')?.textContent === 'E:\\ComfyUI', 'the install');
  s.type('comfyui');
  deepEqual(s.found(), [['Library', 'ComfyUI']], 'the box, not the install named by its path');
  s.view.update(parse('#/settings/about'));
  s.type('comfyui ');
  deepEqual(s.found(), []);
  s.done();
});

test('choosing a match opens its section, gives its control focus and marks its row; Esc clears the field, then leaves it', async () => {
  const s = await settingsShown();
  s.input.focus();
  s.type('slower');
  equal(s.input.getAttribute('aria-expanded'), 'true');
  equal(s.place.sidebar().groups[0].id, 'settings.found', 'the matches in the sections’ place');
  deepEqual(s.found(), [['Downloads', 'Restart connections slower than']]);
  equal(s.key('Enter'), true);
  equal(s.app.stores.route.get().item, 'downloads');
  equal(s.panel.querySelector('.settings-title').textContent, 'Downloads');
  const row = document.activeElement.closest('.settings-row');
  equal(row?.querySelector('.settings-row-name').textContent, 'Restart connections slower than', 'its field has focus');
  equal(row.classList.contains('is-found'), true, 'marked');
  equal(s.input.value, '');
  equal(s.place.sidebar().groups[0].id, 'settings.sections', 'the sections back');

  // The arrows move the current one, round; a box is found by its label.
  s.input.focus();
  s.type('speed');
  deepEqual(s.found(), [['Downloads', 'Speed'], ['Downloads', 'Speed limit']]);
  equal(s.current(), 'Speed');
  s.key('ArrowDown');
  equal(s.current(), 'Speed limit');
  s.key('ArrowDown');
  equal(s.current(), 'Speed');
  s.key('ArrowUp');
  s.key('Enter');
  equal(document.activeElement.closest('.settings-row')?.querySelector('.settings-row-name').textContent, 'Speed limit');
  equal(row.classList.contains('is-found'), false, 'one marked at a time');

  s.input.focus();
  s.type('log');
  s.key('Enter');
  equal(s.app.stores.route.get().item, 'advanced');
  equal(document.activeElement.textContent, 'Show the log file', 'a box’s first control');
  equal(document.activeElement.closest('.settings-box').classList.contains('is-found'), true);

  s.input.focus();
  s.type('zzz');
  equal(s.key('Escape'), true, 'Esc clears what is typed');
  equal(s.input.value, '');
  equal(s.key('Escape'), false, 'then the frame’s Esc leaves the field');

  s.type('speed');
  s.done();
  equal(s.input.value, '', 'Settings left, the field is empty');
  equal(s.place.sidebar().groups[0].id, 'settings.sections');
});
