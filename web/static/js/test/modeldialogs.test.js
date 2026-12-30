import { h } from '../core/dom.js';
import { identifyAt, identifyLinkDialog, linkAnywayDialog, linkRefusal } from '../ui/identifylink.js';
import { fakeApi } from './fakeapi.js';
import { deleteDialog, deleteWords, filesWords, moveDialog, moveLine, moveSummary, openOffload, pathWords, windowsPath, withWords } from '../ui/modeldialogs.js';
import { notice } from '../ui/notice.js';
import { confirmOpen, openPage } from '../ui/openpage.js';
import { stageOpen } from '../ui/stage.js';
import { atEnd, deepEqual, equal, settled, test, throws, until } from './runner.js';
import { testStage } from './stage.helpers.js';

// factsOf is a row's line as its facts' words.
const factsOf = (line) => [...line.querySelectorAll('.row-fact')].map((f) => f.textContent);

const opener = () => {
  const el = h('button', null, 'Opener');
  document.body.append(el);
  el.focus();
  atEnd(() => el.remove());
  return el;
};

test('what goes with a model is said in words, its record by that word', () => {
  equal(withWords(['paper_cutout_v12.preview.png', 'paper_cutout_v12.safetensors.json'], 'paper_cutout_v12.safetensors'), 'with its preview and record');
  equal(withWords(['a.civitai.info', 'a.txt', 'a.png'], 'a.safetensors'), 'with its Civitai info, trigger words and preview');
  equal(withWords([], 'a.safetensors'), '');
  equal(filesWords([{ name: 'neon_noir.safetensors', role: 'model' }, { name: 'neon_noir.preview.png', role: 'picture' }]), 'neon_noir.safetensors and its preview');
  equal(filesWords([{ name: 'p.safetensors', role: 'model' }, { name: 'p.preview.png', role: 'picture' }, { name: 'p.safetensors.json', role: 'record' }]), 'p.safetensors, its preview and record');
  equal(filesWords([{ name: 'big-00001-of-00002.safetensors', role: 'shard' }, { name: 'big-00002-of-00002.safetensors', role: 'shard' }]), 'big-00001-of-00002.safetensors and 1 more shard');
  equal(filesWords([{ name: 'x.json', role: 'record', elsewhere: true }]), 'Its record in the records folder', 'a model whose file is gone: only what goes');
  const own = [{ name: 'Neon_Noir.safetensors', role: 'model' }, { name: 'neon_noir.preview.png', role: 'picture' }];
  equal(filesWords(own, 'neon_noir'), 'With its preview', 'a file named as the model isn’t named again');
  equal(filesWords(own.slice(0, 1), 'neon_noir'), '', 'nor alone');
  equal(filesWords(own, 'Neon Noir'), 'Neon_Noir.safetensors and its preview', 'a name of its own');
  deepEqual(moveLine({ from: 'loras / SDXL', to: 'loras / SDXL / styles', beside: ['a.preview.png'], stays: '', left: '' }), ['loras / SDXL → loras / SDXL / styles', 'With its preview'], 'facts of their own');
  deepEqual(moveLine({ stays: 'a file called neon_noir.safetensors is there already' }), ['Stays where it is: a file called neon_noir.safetensors is there already']);
});

test('a preview’s folders are written with spaced slashes, the library folder first', () => {
  equal(pathWords('ComfyUI portable/loras/SDXL', ['ComfyUI portable', 'Forge']), 'ComfyUI portable › loras / SDXL');
  equal(pathWords('Forge', ['ComfyUI portable', 'Forge']), 'Forge');
  equal(pathWords('loras/SDXL'), 'loras / SDXL');
  equal(pathWords(''), '–');
  equal(windowsPath({ root: 'r1', path: 'models/Lora' }, [{ id: 'r1', path: 'E:\\forge\\' }]), 'E:\\forge\\models\\Lora', 'as File Explorer writes it, for Delete for good');
});

test('Move’s foot says only that files cross to another drive, or that none of several can move', () => {
  equal(moveSummary({ moves: 2, stays: 1, drives: 'one' }), '', 'the rows count them and say why one stays');
  equal(moveSummary({ moves: 1, stays: 0, drives: 'two' }), 'Each file is copied to the other drive, then removed.');
  equal(moveSummary({ moves: 3, stays: 0, drives: 'both' }), 'Some files are copied to another drive.');
  equal(moveSummary({ moves: 0, stays: 1, drives: 'one' }), '', 'its row says why');
  equal(moveSummary({ moves: 0, stays: 3, drives: 'one' }), 'None of them can move there.');
});

test('Delete counts only what goes, names the one model, and says where the files go', () => {
  const pv = { models: [{ id: 1, name: 'Neon Noir', files: [{ name: 'n.safetensors', role: 'model', size: 10 }] }], files: 2, size: 1024 ** 2, forGood: 0 };
  const w = deleteWords(pv, { name: 'Neon Noir', drive: 'D:' });
  deepEqual([w.title, w.line, w.action, w.summary], ['Delete Neon Noir?', 'Its files go to the Recycle Bin on D:, so you can get them back.', 'Delete', ''], 'its row has its size');
  const three = { models: [{ id: 1, files: [] }, { id: 2, files: [] }, { id: 3, files: [], stays: 'its folder can’t be read now' }], files: 7, size: 1024 ** 2, forGood: 7 };
  const g = deleteWords(three, { drive: 'E:' });
  deepEqual([g.title, g.line, g.action, g.tick], ['Delete 2 models for good?', 'Drive E: has no Recycle Bin, so these files can’t be brought back.', 'Delete for good', 'I understand these 7 files are deleted for good']);
  equal(g.summary, '1 MB in 7 files');
  // Some files on a drive with no Recycle Bin: it says which, and the rest.
  const files = [{ name: 'paper_cutout_v12.safetensors', role: 'model', size: 100 }, { name: 'p.preview.png', role: 'picture', size: 1 }, { name: 'p.json', role: 'record', size: 1 }];
  const two = { models: [{ id: 1, files }, { id: 2, files: [], stays: 'its folder can’t be read now' }], files: 3, size: 1024 ** 2, forGood: 1 };
  equal(deleteWords(two, { drive: 'D:' }).line, '1 file is on a drive with no Recycle Bin and can’t be brought back; the rest go to the Recycle Bin.');
  equal(deleteWords({ ...two, forGood: 3 }).line, 'Their drive has no Recycle Bin, so its files can’t be brought back.', 'no drive known');
  deepEqual(['title', 'action'].map((k) => deleteWords({ ...two, forGood: 0 }, { drive: 'D:' })[k]), ['Delete 1 model?', 'Delete 1 model'], 'with no name, the count');
  equal(deleteWords({ ...two, models: [two.models[1]] }).title, 'None of these can be deleted now');
});

test('Delete starts on Cancel, and deleting for good waits for its box', async () => {
  testStage();
  opener();
  const pv = { models: [{ id: 1, name: 'Neon Noir', folder: { root: 'r1', path: 'loras' }, files: [{ name: 'n.safetensors', role: 'model', size: 10, forGood: true }] }], files: 1, size: 10, forGood: 1, confirm: 'c1' };
  const answer = deleteDialog(pv, { name: 'Neon Noir', place: (f) => f.path, roots: [{ id: 'r1', path: 'E:\\ComfyUI\\models' }] });
  await settled();
  equal(document.activeElement.classList.contains('dialog-cancel'), true, 'focus on Cancel');
  const dialog = document.querySelector('.stage .dialog');
  equal(dialog.classList.contains('is-for-good'), true);
  equal(dialog.getAttribute('role'), 'alertdialog');
  deepEqual([...dialog.querySelectorAll('.dialog-row-line')].map((l) => l.textContent), ['n.safetensors', 'E:\\ComfyUI\\models\\loras'], 'the folder on a line of its own, as File Explorer writes it');
  equal(dialog.classList.contains('dialog-list'), true, 'as wide as a list');
  const buttons = [...dialog.querySelectorAll('.dialog-foot button')];
  equal(buttons.at(-1).classList.contains('dialog-cancel'), true, 'the action first, Cancel last');
  const del = dialog.querySelector('.dialog-action');
  equal(del.getAttribute('aria-disabled'), 'true', 'waits for the box');
  del.click();
  equal(stageOpen(), true, 'a press does nothing yet');
  const box = dialog.querySelector('.dialog-tick input');
  box.click();
  equal(del.getAttribute('aria-disabled'), null);
  del.click();
  deepEqual(await answer, { forGood: true });
});

test('Move previews the folder chosen, drops an answer for an earlier one, and a cancelled folder dialog goes back', async () => {
  testStage();
  opener();
  const asked = [];
  const answers = [];
  const preview = (dest) => new Promise((resolve) => {
    asked.push(dest);
    answers.push(resolve);
  });
  const pv = (to, dest, moves = 1) => ({ place: to, drives: 'one', moves, stays: 1 - moves, more: 0, models: [{ id: 1, name: 'Neon Noir', from: 'loras', to, beside: ['n.preview.png'], file: 'n.safetensors', size: 10, stays: moves ? '' : 'a file called n.safetensors is there already' }], dest });
  const a = { root: 'r1', path: 'loras/SDXL' };
  const b = { root: 'r1', path: 'loras/styles' };
  const chosen = moveDialog({ title: 'Move Neon Noir', ranked: [{ folder: a, reasons: ['Where the layout puts SDXL LoRAs'] }, { folder: b, reasons: ['Holds 12 styles'] }], preview, place: (f) => f.path.split('/').join(' / ') });
  await settled();
  const dialog = document.querySelector('.stage .dialog');
  deepEqual(asked, [a], 'the first folder is previewed at once');
  const choices = [...dialog.querySelectorAll('.move-choice input')];
  equal(choices.length, 3, 'two folders and Another folder…');
  choices[1].click();
  deepEqual(asked, [a, b]);
  answers[1](pv('loras/styles', b));
  answers[0](pv('loras / SDXL', a)); // late: dropped
  await settled();
  deepEqual(factsOf(dialog.querySelector('.dialog-row-line')), ['loras → loras / styles', 'With its preview']);
  equal(dialog.querySelector('.dialog-action').textContent, 'Move');
  // Another folder…, cancelled in Windows' dialog: back to what was chosen.
  choices[2].click();
  deepEqual(asked.at(-1), { dialog: true });
  answers[2](null);
  await settled();
  equal(choices[1].checked, true);
  deepEqual(factsOf(dialog.querySelector('.dialog-row-line')), ['loras → loras / styles', 'With its preview']);
  // A folder where it would stay can't be moved to.
  choices[0].click();
  answers[3](pv('loras / SDXL', a, 0));
  await settled();
  equal(dialog.querySelector('.dialog-action').getAttribute('aria-disabled'), 'true');
  equal(dialog.querySelector('.dialog-row').classList.contains('is-dimmed'), true);
  choices[1].click();
  answers[4](pv('loras/styles', b));
  await settled();
  dialog.querySelector('.dialog-action').click();
  deepEqual(await chosen, b, 'the preview’s dest is sent');
});

test('Move opens on a folder dropped on, listed first where it isn’t ranked, and counts the models from the start', async () => {
  testStage();
  opener();
  const asked = [];
  const dropped = { root: 'r1', path: 'loras/Flux' };
  const ranked = { root: 'r1', path: 'loras/SDXL' };
  const chosen = moveDialog({ title: 'Move 2 models', count: 2, ranked: [{ folder: ranked, reasons: ['Holds 12 SDXL LoRAs already'] }], dest: dropped, preview: (d) => (asked.push(d), new Promise(() => {})), place: (f) => f.path });
  await settled();
  const dialog = document.querySelector('.stage .dialog');
  deepEqual(asked, [dropped], 'the folder dropped on is previewed first');
  const choices = [...dialog.querySelectorAll('.move-choice')];
  equal(choices.length, 3);
  equal(choices[0].textContent, 'loras/FluxWhere you dropped them');
  equal(choices[0].querySelector('input').checked, true);
  equal(dialog.querySelector('.dialog-action').textContent, 'Move 2 models');
  equal(dialog.querySelector('.dialog-action').getAttribute('aria-disabled'), 'true', 'held back while it is worked out');
  dialog.querySelector('.dialog-cancel').click();
  equal(await chosen, null);
});

test('Identify from a link says a refusal under its field and closes on a link taken', async () => {
  testStage();
  opener();
  let reply = 'That isn’t a link to a page on Civitai or Hugging Face.';
  const sent = [];
  identifyLinkDialog({ name: 'mine.safetensors', send: async (url) => (sent.push(url), reply) });
  await settled();
  const input = document.querySelector('.stage .dialog input');
  equal(document.activeElement, input, 'it starts in its field');
  const action = document.querySelector('.stage .dialog-action');
  action.click();
  await settled();
  deepEqual(sent, [], 'nothing typed, nothing sent');
  equal(document.querySelector('.stage .field-reason').hidden, false);
  input.value = 'example.com/x';
  action.click();
  await until(() => sent.length === 1);
  await settled();
  equal(stageOpen(), true);
  equal(document.querySelector('.stage .field-reason').textContent.trim(), reply);
  reply = '';
  input.value = 'https://civitai.com/models/1';
  action.click();
  await until(() => !stageOpen(), 'it closes');
  deepEqual(sent, ['example.com/x', 'https://civitai.com/models/1']);
});

test('a link is refused before it is sent where the server would refuse it', () => {
  equal(linkRefusal('  '), 'Paste the address of its page first.');
  equal(linkRefusal('stabilityai/sdxl-vae'), 'Paste the whole address of the page, not only its name.', 'a bare org/name reads as a path too');
  equal(linkRefusal('https://civitai.com/models/1'), '');
  equal(linkRefusal('example.com/x'), '', 'a host: the server says why');
  equal(linkRefusal('urn:air:sdxl:lora:civitai:1@2'), '');
});

test('a link sent says what was found, or offers Link anyway where the page’s file isn’t this file', async () => {
  testStage();
  const told = [];
  const entries = { 4: { kind: 'identify.done', text: 'Found it.' }, 5: { kind: 'identify.unproven', text: 'None of the files is it.' } };
  let job = 4;
  const app = {
    api: fakeApi((method, path) => (path.endsWith('/identify') ? { job } : { job: 6 })),
    entryOf: async (j) => entries[j] ?? { kind: 'model.linked', text: 'Linked.' },
    done: (text) => told.push(['done', text]),
    problem: (text, actions = []) => told.push(['problem', text, actions.map((a) => a.label)]),
    go: () => {},
  };
  equal(await identifyAt(app, { id: 3, name: 'mine.safetensors' }, 'https://civitai.com/models/1'), '');
  job = 5;
  equal(await identifyAt(app, { id: 3, name: 'mine.safetensors' }, 'https://civitai.com/models/2'), '');
  await settled();
  deepEqual(told, [['done', 'Found it.'], ['problem', 'None of the files is it.', ['Link anyway…', 'Show in Activity']]]);
  deepEqual(app.api.calls.map((c) => [c.path, c.body.url]), [['/api/models/3/identify', 'https://civitai.com/models/1'], ['/api/models/3/identify', 'https://civitai.com/models/2']]);
});

test('Link anyway starts on Cancel; a page opens only after its own ask', async () => {
  testStage();
  opener();
  linkAnywayDialog({ name: 'mine.safetensors', send: async () => '' });
  await settled();
  equal(document.activeElement.classList.contains('dialog-cancel'), true);
  document.activeElement.click();
  const asked = confirmOpen({ url: 'https://example.com/a?b=1' });
  await settled();
  equal(document.querySelector('.stage .open-page-url').textContent, 'https://example.com/a?b=1', 'the whole address');
  equal(document.querySelector('.stage .open-page-host').textContent, 'example.com', 'where it goes, marked in it');
  equal(document.querySelector('.stage .dialog-line').hidden, true, 'and not said again');
  document.querySelector('.stage .dialog-cancel').click();
  equal(await asked, false);
  const yes = confirmOpen({ url: 'https://example.com/' });
  await settled();
  document.querySelector('.stage .dialog-action').click();
  equal(await yes, true);
});

test('an address whose host reads as one place and goes to another names where it goes', async () => {
  testStage();
  opener();
  for (const [url, goes] of [
    ['https://\u0441ivitai.com/models/1', 'xn--ivitai-hrf.com'],
    ['https://civitai.com%2eevil.net/x', 'civitai.com.evil.net'],
    ['https://Civitai.com/models/1', 'civitai.com'],
    ['https://civitai.com@evil.net/', 'evil.net'],
  ]) {
    const asked = confirmOpen({ url });
    await settled();
    equal(document.querySelector('.stage .open-page-host'), null, `${url}: nothing marked as its host`);
    equal(document.querySelector('.stage .dialog-line').textContent, `It goes to ${goes}.`, url);
    document.querySelector('.stage .dialog-cancel').click();
    await asked;
  }
});

test('a page opens in the browser only after the ask, unless the app named it itself', async () => {
  testStage();
  opener();
  const app = { api: fakeApi(() => ({})), problem: () => {} };
  const asked = openPage(app, 'https://example.com/a');
  await settled();
  equal(app.api.calls.length, 0, 'nothing sent while it asks');
  document.querySelector('.stage .dialog-cancel').click();
  await asked;
  equal(app.api.calls.length, 0, 'Cancel opens nothing');
  const yes = openPage(app, 'https://example.com/b');
  await settled();
  document.querySelector('.stage .dialog-action').click();
  await yes;
  await openPage(app, 'https://civitai.com/models/1', { ask: false });
  deepEqual(app.api.calls.map((c) => c.body.url), ['https://example.com/b', 'https://civitai.com/models/1']);
});

test('a notice is its dot, its words and its buttons, a ghost then a pill', () => {
  let ran = 0;
  const el = notice({ state: 'new', lead: 'Version 1.3 is out', rest: 'your 1.2 file stays until you remove it', actions: [{ label: 'Skip', run: () => ran++ }, { label: 'Download 1.3', kind: 'chosen', run: () => (ran += 10) }] });
  equal(el.querySelector('.notice-words').textContent, 'Version 1.3 is out your 1.2 file stays until you remove it');
  equal(el.querySelector('.notice-dot').classList.contains('is-new'), true);
  const [skip, get] = el.querySelectorAll('.button');
  equal(skip.classList.contains('button-ghost'), true);
  equal(get.classList.contains('button-chosen'), true);
  skip.click();
  get.click();
  equal(ran, 11);
  throws(() => notice({ state: 'red', lead: 'x' }), 'a state there isn’t');
});

test('Offload starts on Cancel, dims what stays, and sends the preview’s confirm; none that can go is a message', async () => {
  testStage();
  opener();
  let models = [
    { id: 1, name: 'Neon Noir', folder: { root: 'r1', path: 'loras' }, size: 2048 },
    { id: 2, name: 'Moon', folder: { root: 'r1', path: 'loras' }, size: 10, stays: 'it isn’t identified, so there is nowhere to download it again from' },
  ];
  const api = fakeApi((method, path) => (path === '/api/models/offload/preview' ? { models, count: 1, frees: 2048, confirm: 'c1' } : { job: 7 }));
  const problems = [];
  const app = { api, problem: (text) => problems.push(text) };
  const body = { ids: [1, 2] };
  await openOffload(app, { body, place: (f) => f.path });
  await settled();
  equal(document.activeElement.classList.contains('dialog-cancel'), true, 'focus on Cancel: its files go to the Recycle Bin');
  const dialog = document.querySelector('.stage .dialog');
  deepEqual([...dialog.querySelectorAll('.delete-rows .dialog-row')].map((r) => r.classList.contains('is-dimmed')), [false, true], 'the one that stays is dimmed');
  dialog.querySelector('.dialog-action').click();
  await settled();
  deepEqual(api.calls.at(-1), { method: 'POST', path: '/api/models/offload', body: { ids: [1, 2], confirm: 'c1' } });

  models = models.slice(1);
  await openOffload(app, { body: { ids: [2] }, place: (f) => f.path });
  equal(problems.at(-1), 'Moon can’t be offloaded: it isn’t identified, so there is nowhere to download it again from.');
  models = [models[0], { ...models[0], id: 3, name: 'Sun', stays: 'it is a set of files, which isn’t downloaded again as one' }, { ...models[0], id: 4 }];
  await openOffload(app, { body: { ids: [2, 3, 4] }, place: (f) => f.path });
  equal(problems.at(-1), 'None of these 3 models can be offloaded. Moon can’t be offloaded: it isn’t identified, so there is nowhere to download it again from. The other 2 can’t either.');
  equal(stageOpen(), false, 'no dialog where none can go');
});
