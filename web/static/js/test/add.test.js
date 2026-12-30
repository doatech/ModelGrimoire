import { h } from '../core/dom.js';
import { createApp } from '../frame/app.js';
import { addBox, handedIn, textOf } from '../places/add/add.js';
import { choicesOf, pickOption, tick } from '../places/add/addlist.js';
import { lookWords } from '../places/add/folder.js';
import { hitFacts } from '../places/add/search.js';
import { cutMiddle, fileOptions, footWords, mainOf, needWhere, needsCounts, pathWords, pickOptions, pickWords, questionOf, readWords, readingsOf, rowSize, standsWords, stateWords, whatItIs } from '../places/add/words.js';
import { ordered } from '../places/add/workflow.js';
import { fakeApi, refuse, settled } from './fakeapi.js';
import { atEnd, deepEqual, equal, test, until } from './runner.js';
import { testStage } from './stage.helpers.js';

const KINDS = [{ kind: 'checkpoint', label: 'Checkpoint', folder: 'checkpoints' }, { kind: 'lora', label: 'LoRA', folder: 'loras' }];
const ROOTS = [{ id: 'r1', label: 'ComfyUI', main: true, path: 'D:\\ComfyUI\\models' }];

const entry = (f, res = {}) => {
  const e = { url: 'https://civitai.com/models/139562', service: 'civitai', state: 'done', res: { source: 'civitai', title: 'RealVisXL V5.0', files: [f], about: { versionName: 'V5.0', author: 'SG_161222' }, ...res }, ticked: new Set(), extras: false, take: true };
  e.choices = choicesOf(e.res);
  pickOption(e, e.choices.start);
  return e;
};
const file = (more = {}) => ({ name: 'realvis.safetensors', size: 6.5 * 1024 ** 3, kind: 'checkpoint', base: 'SDXL', confident: true, precision: 'fp16', key: 'k', folders: [{ folder: { root: 'r1', path: 'checkpoints/SDXL' }, reasons: ['Holds 4 SDXL checkpoints'] }], ...more });

test('a looked-up link is said in the board’s words', () => {
  const e = entry(file());
  equal(whatItIs(e, KINDS), 'Checkpoint for SDXL, by SG_161222');
  deepEqual(fileOptions(e), [{ value: '0', label: 'fp16', end: '6.5 GB', tag: undefined }], 'the variant alone: the title has the version');
  equal(rowSize(e), '6.5 GB');
  deepEqual(standsWords(e, { roots: ROOTS, space: [{ root: 'r1', free: 412 * 1024 ** 3, drive: 'D:' }] }), ['6.5 GB', '412 GB free on D:'], 'not being in the library goes unsaid');
  equal(pathWords(e.dest, ROOTS), 'checkpoints / SDXL');
  equal(pathWords(e.dest, [...ROOTS, { id: 'r2', label: 'Forge' }]), 'ComfyUI › checkpoints / SDXL', 'named by its library folder when there are several');
  deepEqual(stateWords(e, { kinds: KINDS }), { shape: '', line: ['Checkpoint for SDXL'] }, 'ready, the calm default: no shape, and no host for a service');
  const direct = { ...e, url: 'http://127.0.0.1:8795/files/a.safetensors', service: 'direct', res: { ...e.res, source: 'direct' } };
  deepEqual(stateWords(direct, { kinds: KINDS }).line, ['Checkpoint for SDXL', '127.0.0.1:8795'], 'a link to a file names where it comes from');
});

test('the file select says each variant once, tagging the one used last and a pickle', () => {
  const v = (variant, more = {}) => file({ name: `m-${variant}.ckpt`, variant, key: variant, ...more });
  const e = entry(v('fp16 \u00b7 full \u00b7 safetensors', { picked: true }), { variant: 'fp16 \u00b7 pruned \u00b7 safetensors' });
  e.res.files.push(v('fp16 \u00b7 pruned \u00b7 safetensors'), v('fp16 \u00b7 full \u00b7 pickle', { pickle: true }));
  e.choices = choicesOf(e.res);
  deepEqual(fileOptions(e).map((o) => [o.label, o.tag]), [
    ['fp16', undefined],
    ['fp16 pruned', { words: 'Last used' }],
    ['fp16', { words: 'Pickle', state: 'needs-you' }],
  ], '"full" says nothing; the version is the title’s');
});

test('a repo of several models asks for its models, then says how many are ticked', () => {
  const res = { source: 'huggingface', title: 'black-forest-labs/FLUX.1-dev', about: { author: 'black-forest-labs' }, files: [
    file({ name: 'ae.safetensors', kind: 'vae', key: 'a' }), file({ name: 'flux1-dev.safetensors', kind: 'checkpoint', key: 'b' }),
    file({ name: 'README.md', size: 10, key: 'c' }), file({ name: 'LICENSE.md', size: 10, key: 'd' })] };
  const e = { url: 'https://huggingface.co/black-forest-labs/FLUX.1-dev', state: 'done', res, ticked: new Set(), extras: false, take: true };
  e.choices = choicesOf(res);
  pickOption(e, e.choices.start);
  equal(whatItIs(e, KINDS), 'By black-forest-labs', 'not the first file’s kind');
  equal(pickWords(e), 'Choose models');
  equal(stateWords(e).line, 'Choose the models to download');
  equal(rowSize(e), '');
  const extras = pickOptions(e).at(-1);
  deepEqual([extras.label, extras.tip], ['Config files and readme (2)', 'README.md, LICENSE.md']);
  tick(e, e.choices.options[1].id);
  equal(pickWords(e), '1 of 2');
  equal(whatItIs(e, KINDS), 'Checkpoint for SDXL, by black-forest-labs');
});

test('a row that needs the person asks, with each reading’s folder to answer', () => {
  const e = entry(file({ kind: 'lora', base: 'SDXL', confident: false, reading: { header: 'lora', service: 'checkpoint', disagrees: true }, folders: [{ folder: { root: 'r1', path: 'loras/SDXL' }, reasons: [] }] }));
  equal(questionOf(e, KINDS), 'Its file says LoRA, its page says Checkpoint. Where should it go?');
  deepEqual(readingsOf(e, KINDS, ROOTS), [
    { kind: 'lora', folder: { root: 'r1', path: 'loras/SDXL' } },
    { kind: 'checkpoint', folder: { root: 'r1', path: 'checkpoints' } },
  ], 'a ranked folder for the header’s reading, the layout’s folder for the page’s');
  equal(stateWords(e, { kinds: KINDS }).shape, 'needs-you');
  const unsure = entry(file({ confident: false, reading: { reason: 'Its file name says upscaler.' } }));
  equal(questionOf(unsure, KINDS), 'Its file name says upscaler. Where should it go?');
});

test('rows already here, in the queue, refused, looked up and waiting say so', () => {
  const here = entry(file({ here: { download: 4, folder: { root: 'r1', path: 'loras/SDXL' }, file: 'x' } }));
  deepEqual(stateWords(here, { roots: ROOTS }), { shape: 'todo', line: ['In your library', { words: 'loras / SDXL', icon: 'folder' }], dim: true, action: 'show' });
  const queued = entry(file({ queued: { download: 5, state: 'downloading' } }));
  equal(stateWords(queued).line, 'Downloading now');
  equal(stateWords(entry(file({ queued: { download: 5, state: 'queued' } }))).line, 'In the queue');
  const key = entry(file({ refused: { code: 'token_needed', message: 'Civitai requires an API key for this model. Add one in Settings › Accounts.', link: 'https://civitai.com/models/1' } }));
  equal(stateWords(key).action, 'accounts', 'a key in Settings › Accounts lets it through: Open Accounts');
  const local = { url: 'http://192.168.1.5/a.safetensors', state: 'failed', error: { code: 'denied', message: 'Only a link you paste yourself can use http or lead to your own network. Paste it in the add box to add it.' } };
  equal(stateWords(local).line, 'Only a link you paste yourself can use http or lead to your own network. Paste it here to add it.', 'in the add box it is here');
  const refused = entry(file({ refused: { code: 'early_access', message: 'Early access until 2 Jan.', link: 'https://civitai.com/models/1' } }));
  deepEqual(stateWords(refused), { shape: 'needs-you', line: 'Early access until 2 Jan.', action: 'page' });
  const failed = { url: 'https://huggingface.co/black-forest-labs/FLUX.1-dev', state: 'failed', error: { code: 'unreachable', message: 'Hugging Face can’t be reached.' } };
  equal(stateWords(failed).action, 'again', 'one that may pass is tried again');
  const looking = { url: 'https://huggingface.co/black-forest-labs/FLUX.1-dev', service: 'huggingface', state: 'looking' };
  deepEqual(stateWords(looking).line, ['Looking up huggingface.co/black-forest-labs/FLUX.1-dev', 'Reading its file list']);
  const now = Date.parse('2026-12-12T10:00:00Z');
  const paced = { url: 'https://civitai.com/models/1', service: 'civitai', state: 'looking' };
  deepEqual(stateWords(paced, { hosts: [{ host: 'civitai', waitUntil: '2026-12-12T10:00:42Z' }], now }).line, ['Civitai asked us to wait', 'Trying again in 0:42']);
  deepEqual(stateWords({ ...paced, state: 'waiting' }).line, ['civitai.com/models/1', 'Waiting']);
  deepEqual(stateWords({ ...paced, state: 'held' }).line, ['civitai.com/models/1'], 'held: the foot says it once');
});

test('the foot says only what Download and the rows can’t', () => {
  const t = { ready: 2, bytes: 6.8 * 1024 ** 3, unknown: 0, needs: 1, pick: 1, here: 1, queued: 0, same: 0, failed: 1, looking: 1, waiting: 0, held: 0 };
  deepEqual(footWords(t, '412 GB free on D:'), { needs: '2 need you', facts: ['6.8 GB', '412 GB free on D:'] });
  deepEqual(footWords({ ...t, needs: 0, pick: 0, unknown: 1 }), { needs: '', facts: ['6.8 GB and 1 of unknown size'] });
  deepEqual(footWords({ ...t, ready: 0, needs: 0, pick: 0 }), { needs: '', facts: [] }, 'nothing ready: the rows say why');
  deepEqual(footWords({ ...t, held: 7 }), { needs: '', facts: ['7 links to look up'] });
});

test('the Links foot’s main button never counts 0, and offers to leave out what nothing more can come of', () => {
  const none = { ready: 0, bytes: 0, unknown: 0, needs: 0, pick: 0, here: 0, queued: 0, same: 0, failed: 0, looking: 0, waiting: 0, held: 0, queueing: 0 };
  deepEqual(mainOf({ ...none, ready: 2, failed: 2 }), { words: 'Download 2', act: 'download' });
  deepEqual(mainOf({ ...none, queueing: 2, failed: 2 }), { words: 'Download 2', act: 'download' }, 'the same words while it takes them');
  deepEqual(mainOf({ ...none, held: 7, ready: 1 }), { words: 'Look them up', act: 'look' });
  deepEqual(mainOf({ ...none, needs: 1, failed: 2 }), { words: 'Download', act: 'download', why: 'Answer the rows that need you first' });
  deepEqual(mainOf({ ...none, pick: 1 }), { words: 'Download', act: 'download', why: 'Answer the rows that need you first' });
  deepEqual(mainOf({ ...none, looking: 1, failed: 1 }), { words: 'Download', act: 'download', why: 'Nothing is ready to download yet' }, 'one may still come');
  deepEqual(mainOf({ ...none, waiting: 1 }), { words: 'Download', act: 'download', why: 'Nothing is ready to download yet' });
  deepEqual(mainOf({ ...none, failed: 2 }), { words: 'Leave out the 2 that failed', act: 'leave' });
  deepEqual(mainOf({ ...none, failed: 1 }), { words: 'Leave out the one that failed', act: 'leave' });
  deepEqual(mainOf({ ...none, failed: 1, here: 1, queued: 1, same: 1 }), { words: 'Leave them out', act: 'leave' }, 'some didn’t fail');
  deepEqual(mainOf({ ...none, here: 1 }), { words: 'Leave it out', act: 'leave' });
});

test('the Workflow tab’s words: what was read, where each model is, the foot', () => {
  const items = [
    { name: 'SDXL\\base.safetensors', kind: 'checkpoint', state: 'here', here: [{ id: 1, root: 'r1', path: 'checkpoints/SDXL/base.safetensors', reads: true }] },
    { name: 'neon.safetensors', kind: 'lora', state: 'link', url: 'https://civitai.com/api/download/models/1', host: 'civitai.com' },
    { name: 'face.safetensors', kind: 'lora', state: 'missing' },
    { name: 'old.safetensors', kind: 'lora', state: 'missing', off: true },
  ];
  equal(readWords('workflow'), 'ComfyUI workflow');
  equal(readWords('parameters'), 'A1111 parameters');
  deepEqual(needWhere(items[0], { roots: ROOTS }), [{ words: 'checkpoints / SDXL', icon: 'folder' }], 'here: its dot says so, its folder where');
  deepEqual(needWhere(items[1]), [{ words: 'civitai.com', icon: 'link' }]);
  deepEqual(needWhere(items[2]), ['No link']);
  deepEqual(needsCounts(items), { needs: '1 has no link', words: '' }, 'only what needs you');
  deepEqual(needsCounts(items.slice(0, 2)), { needs: '', words: '' });
  deepEqual(needsCounts(items.slice(3)), { needs: '', words: 'No models in the file' }, 'those of nodes that are off are not counted');
  deepEqual(ordered(items).map((x) => x.head ? 'head' : x.name), ['SDXL\\base.safetensors', 'neon.safetensors', 'face.safetensors', 'head', 'old.safetensors'], 'those of nodes that are off last, under their head');
  deepEqual(needWhere({ ...items[1], found: { state: 'found', by: 'hash' } }), [{ words: 'civitai.com', icon: 'link' }, 'Found by its hash'], 'a file found online says how');
  deepEqual(needWhere({ ...items[1], found: { state: 'found', by: 'name' } }), [{ words: 'civitai.com', icon: 'link' }, 'Found by its name']);
  equal(cutMiddle('abcdefghijklmnopqrstuvwxyz', 9), 'abcd…wxyz', 'an ellipsis in the middle');
  equal([...cutMiddle('a😀b😀c😀d😀e😀f😀g😀h', 9)].length, 9, 'cut by whole characters');
  equal(cutMiddle('short.pt', 20), 'short.pt');
});

test('a first look at a folder in words', () => {
  deepEqual(lookWords({ models: 40, size: 61 * 1024 ** 3, layout: 'forge' }), { facts: ['About 40 models', '61 GB'], layout: 'Forge' });
  deepEqual(lookWords({ models: 0, size: 0, layout: '' }), { facts: ['No models found at a first look'], layout: '' });
});

test('a modelgrimoire:// link is handed, and .txt files are read up to 512 KB together', async () => {
  equal(handedIn('see modelgrimoire://add?url=x'), true);
  equal(handedIn('https://civitai.com/models/1'), false);
  const txt = (s, n = s.length) => ({ size: n, text: async () => s });
  equal(await textOf([txt('a'), txt('b')]), 'a\nb');
  equal(await textOf([txt('big', 600 << 10), txt('small')]), 'small', 'one that doesn’t fit takes none of it');
});

// boxOf mounts the add box over a fake server: links are found one a line,
// each looked up as a file, and queued.
function boxOf() {
  const api = fakeApi((method, path, body) => {
    if (path === '/api/links') {
      const items = body.text.split('\n').map((l) => l.trim()).filter(Boolean)
        .map((l) => decodeURIComponent(l.replace(/^modelgrimoire:\/\/add\?url=/, ''))).filter((l) => l.startsWith('http'))
        .map((url) => ({ url, service: 'direct', key: url }));
      return { items, more: false };
    }
    if (path === '/api/resolve') return { id: `r:${body.url}`, source: 'direct', title: '', about: {}, files: [file({ name: body.url.split('/').pop(), key: body.url })] };
    if (path === '/api/downloads') return { results: body.items.map((it, i) => ({ ok: true, download: { id: 100 + i, title: 'x', state: 'queued' } })) };
    if (path === '/api/hosts') return { items: [] };
    throw new Error(`no answer for ${method} ${path}`);
  });
  const app = createApp({ api });
  app.stores.roots.set(ROOTS);
  app.stores.kinds.set(KINDS);
  app.stores.settings.set({ revision: 1, settings: { downloads: { startAtOnce: true } } });
  const host = h('div', { class: 'floats' });
  document.body.append(host);
  atEnd(() => host.remove());
  let opened = false;
  addBox(app, host, { opened: (on) => (opened = on) });
  const resolved = () => api.calls.filter((c) => c.path === '/api/resolve').map((c) => [c.body.url, c.body.typed]);
  return { app, api, host, resolved, box: host.querySelector('.add-box'), isOpen: () => opened };
}

test('Enter held down in the link field takes nothing, as the press that opened the box may still be down; a fresh Enter takes the link', async () => {
  const { app, box, resolved } = boxOf();
  await app.run('add.link');
  await until(() => box.querySelector('.add-field'), 'the field');
  const field = box.querySelector('.add-field');
  // What was typed before the box was put away is still in its field.
  field.value = 'http://127.0.0.1/kept.safetensors';
  field.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', repeat: true, bubbles: true, cancelable: true }));
  await settled();
  deepEqual(resolved(), [], 'nothing looked up');
  equal(field.value, 'http://127.0.0.1/kept.safetensors', 'the field as it was');
  field.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
  await until(() => resolved().length === 1, 'the link looked up');
});

test('the box is full by the room left above it, the window made shorter too', async () => {
  const { app, host, box } = boxOf();
  host.style.position = 'relative';
  host.style.height = '860px';
  await app.run('add.link');
  await until(() => !box.hidden && box.offsetParent === host, 'the box open');
  box.style.height = '500px';
  await until(() => document.body.style.getPropertyValue('--add-h') === '500px', 'its height said');
  equal(box.classList.contains('is-full'), false, 'room above it');
  host.style.height = '600px';
  await until(() => box.classList.contains('is-full'), 'full once the window is shorter, the box’s own size the same');
  host.style.height = '900px';
  await until(() => !box.classList.contains('is-full'), 'and not once it is taller again');
});

test('the box says its height before the frame it opens in is drawn, and is never full while put away', async () => {
  const { app, host, box } = boxOf();
  host.style.position = 'relative';
  host.style.height = '860px';
  // Told after the box's own observer, in the same turn: the height is said by then.
  const said = [];
  const after = new ResizeObserver(() => said.push([document.body.style.getPropertyValue('--add-h'), `${box.offsetHeight}px`, box.hidden]));
  after.observe(box);
  atEnd(() => after.disconnect());
  await new Promise((r) => setTimeout(r, 0));
  await app.run('add.link');
  await until(() => said.some(([, , hidden]) => !hidden), 'the box opened');
  const [h, measured] = said.find(([, , hidden]) => !hidden);
  equal(h, measured, 'its height said in the turn it opened in');
  // Full, then put away: it stops being full.
  host.style.height = `${box.offsetHeight + 100}px`;
  await until(() => box.classList.contains('is-full'), 'full with little room above it');
  box.querySelector('.add-close').click();
  await until(() => box.hidden, 'put away');
  await until(() => said.at(-1)[2], 'measured put away');
  equal(box.classList.contains('is-full'), false, 'never full while put away');
});

test('a paste is the person’s, looked up as typed; Download queues it and the box closes', async () => {
  const { app, api, box, resolved, isOpen } = boxOf();
  await app.run('add.open', { text: 'https://example.com/a.safetensors' });
  equal(isOpen(), true);
  await until(() => box.querySelector('.add-single[data-state="ready"]'), 'the link shown');
  deepEqual(resolved(), [['https://example.com/a.safetensors', true]]);
  box.querySelector('.add-download').click();
  await until(() => !isOpen(), 'the box put away');
  const sent = api.calls.find((c) => c.path === '/api/downloads').body.items;
  deepEqual(sent, [{ resolved: 'r:https://example.com/a.safetensors', file: 0, dest: { root: 'r1', path: 'checkpoints/SDXL' }, kind: 'checkpoint' }], 'no start: Settings › Downloads says');
  deepEqual(app.stores.downloads.get().map((d) => d.id), [100], 'the queue has it at once');
});

test('a handed link waits until Look it up, and is never typed; nor is what is typed after it', async () => {
  const { app, box, resolved } = boxOf();
  // The field, while the box is empty: one link shows whole, without it.
  await app.run('add.link');
  await until(() => box.querySelector('.add-field'), 'the field');
  const field = box.querySelector('.add-field');
  await app.run('add.open', { text: 'modelgrimoire://add?url=https%3A%2F%2Fexample.com%2Fh.safetensors', held: true });
  await until(() => box.querySelector('.add-single[data-state="held"]'), 'held');
  equal(resolved().length, 0, 'nothing looked up');
  box.querySelector('.add-download').click();
  await until(() => resolved().length === 1);
  deepEqual(resolved(), [['https://example.com/h.safetensors', false]]);
  // Typed into the field now, after the box was given a link: not typed.
  field.value = 'https://example.com/t.safetensors';
  field.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
  await until(() => resolved().length === 2);
  deepEqual(resolved()[1], ['https://example.com/t.safetensors', false]);
  // A paste in it is the person’s.
  const dt = new DataTransfer();
  dt.setData('text/plain', 'https://example.com/p.safetensors');
  field.dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true }));
  await until(() => resolved().length === 3);
  deepEqual(resolved()[2], ['https://example.com/p.safetensors', true]);
  await until(() => box.querySelectorAll('.add-row').length === 3, 'three rows');
  equal(box.querySelector('.pill-tab[aria-selected="true"] .pill-label').textContent, 'Links');
  equal(box.querySelector('.pill-tab[aria-selected="true"] .pill-count').textContent, '3');
  // Put away, then typed: the person’s again.
  box.querySelector('.add-close').click();
  await app.run('add.link');
  field.value = 'https://example.com/u.safetensors';
  field.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
  await until(() => resolved().length === 4);
  deepEqual(resolved()[3], ['https://example.com/u.safetensors', true]);
});

test('a link typed in the field and looked up keeps focus in the box, on its Download', async () => {
  const { app, box } = boxOf();
  await app.run('add.open');
  await until(() => box.querySelector('.add-field'), 'the field');
  const field = box.querySelector('.add-field');
  field.focus();
  field.value = 'https://example.com/a.safetensors';
  field.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
  await until(() => box.querySelector('.add-single[data-state="ready"]'), 'the link shown');
  equal(document.activeElement, box.querySelector('.add-single .add-download'), 'not lost to the page with the field');
});

test('Leave … out takes a row out, focus going to the row in its place', async () => {
  const { app, box } = boxOf();
  await app.run('add.open', { text: 'https://example.com/a.safetensors\nhttps://example.com/b.safetensors\nhttps://example.com/c.safetensors' });
  await until(() => box.querySelectorAll('.add-row[data-state="ready"]').length === 3);
  const leave = box.querySelector('.add-row .add-leave');
  leave.focus();
  leave.click();
  await until(() => box.querySelectorAll('.add-row').length === 2);
  await until(() => document.activeElement?.closest('.add-row')?.dataset.key === 'https://example.com/b.safetensors', 'focus on the next row');
  equal(box.querySelector('.add-download').textContent, 'Download 2');
});

test('Download’s answer gives way to an event about the same download heard before it', async () => {
  const { app, api, box, isOpen } = boxOf();
  // The page in step with the events, so it hears them as they come.
  const loads = { '/api/app': {}, '/api/settings': app.stores.settings.get(), '/api/roots': { items: ROOTS }, '/api/layout': { kinds: KINDS } };
  api.read = async (path) => ({ data: loads[path] ?? { items: [] }, seq: 0 });
  await app.reload();
  await app.run('add.open', { text: 'https://example.com/a.safetensors' });
  await until(() => box.querySelector('.add-single[data-state="ready"]'), 'the link shown');
  // The queue starts it before the answer is read: its events are newer.
  const write = api.write;
  api.write = async (method, path, body) => {
    const { data } = await write(method, path, body);
    if (path === '/api/downloads') {
      app.event({ id: 5, event: 'download.added', data: JSON.stringify({ id: 100, title: 'x', state: 'queued' }) });
      app.event({ id: 6, event: 'download.changed', data: JSON.stringify({ id: 100, title: 'x', state: 'downloading' }) });
    }
    return { data, seq: 4 };
  };
  box.querySelector('.add-download').click();
  await until(() => !isOpen(), 'the box put away');
  deepEqual(app.stores.downloads.get().map((d) => [d.id, d.state]), [[100, 'downloading']], 'not drawn as queued again');
});

test('a link pasted anywhere with the list open keeps the list where it was, and focus where it was', async () => {
  const { app, box } = boxOf();
  await app.run('add.open', { text: 'https://example.com/a.safetensors\nhttps://example.com/b.safetensors' });
  await until(() => box.querySelectorAll('.add-row[data-state="ready"]').length === 2, 'two rows');
  const folder = box.querySelectorAll('.add-row')[1].querySelector('button[aria-label^="Folder"]');
  folder.focus();
  await app.run('add.open', { text: 'https://example.com/c.safetensors' });
  await until(() => box.querySelectorAll('.add-row[data-state="ready"]').length === 3, 'three rows');
  equal(document.activeElement, folder, 'the pane wasn’t taken out and put back');
});

test('Try again on a row keeps focus on that row, then on its control once it is looked up', async () => {
  const { app, api, box } = boxOf();
  const send = api.send;
  let refused = 0;
  api.send = async (method, path, body) => {
    if (path === '/api/resolve' && body.url.endsWith('c.safetensors') && refused++ < 2) throw refuse(503, 'unreachable', 'The server can’t be reached.');
    return send(method, path, body);
  };
  await app.run('add.open', { text: 'https://example.com/a.safetensors\nhttps://example.com/b.safetensors\nhttps://example.com/c.safetensors' });
  await until(() => box.querySelector('.add-row[data-key="https://example.com/c.safetensors"] .add-act'), 'Try again on the third');
  const row = box.querySelector('.add-row[data-key="https://example.com/c.safetensors"]');
  row.querySelector('.add-act').focus();
  row.querySelector('.add-act').click();
  // Refused once more: its Try again comes back, and focus with it.
  await until(() => refused === 2 && row.querySelector('.add-act'), 'refused again');
  await until(() => document.activeElement === row.querySelector('.add-act'), 'focus on its Try again');
  row.querySelector('.add-act').click();
  await until(() => row.dataset.state === 'ready', 'looked up');
  await until(() => document.activeElement?.closest('.add-row') === row, 'focus on the row acted on, not the first row’s ×');
  equal(document.activeElement.matches('.add-leave'), false);
});

test('the Workflow tab keeps focus in the box: a file read, then its links given to the Link tab; Esc puts it away', async () => {
  const { app, api, box, isOpen } = boxOf();
  const send = api.send;
  api.send = async (method, path, body) => {
    if (path === '/api/workflows/needs') return { from: 'workflow', fixed: false, items: [{ name: 'a.safetensors', kind: 'lora', state: 'link', url: 'https://example.com/a.safetensors' }] };
    return send(method, path, body);
  };
  await app.run('add.link');
  box.querySelector('.pill-tab:nth-child(3)').click();
  await until(() => box.dataset.tab === 'workflow', 'the Workflow tab');
  const choose = [...box.querySelectorAll('.add-well button')].find((b) => b.textContent === 'Choose a file…');
  choose.focus();
  await app.run('add.workflow', { file: new File(['{}'], 'flow.json', { type: 'application/json' }) });
  await until(() => box.querySelector('.add-wf-row'), 'its rows');
  equal(box.contains(document.activeElement), true, 'focus in the box once the file is read');
  box.querySelector('.add-wf-pane .add-download').focus();
  box.querySelector('.add-wf-pane .add-download').click();
  await until(() => box.dataset.tab === 'link' && box.querySelector('.add-single'), 'the Link tab with its link');
  await until(() => box.contains(document.activeElement), 'focus in the Link tab');
  document.activeElement.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
  equal(isOpen(), false, 'Esc puts it away');
});

test('a model found by Search says who made it, its kind and base, and its downloads, only what is known', () => {
  deepEqual(hitFacts({ by: 'moonlit', kind: 'lora', base: 'SDXL 1.0', downloads: 12345 }, (k) => (k === 'lora' ? 'LoRA' : k)), ['by moonlit', 'LoRA', 'SDXL 1.0', '12,345 downloads']);
  deepEqual(hitFacts({ by: '', kind: '', base: '', downloads: 1 }), ['1 download']);
  deepEqual(hitFacts({ by: 'x', kind: '', base: '', downloads: 0 }), ['by x']);
});

test('Search asks the service chosen for the words, and Look up gives a model’s page to the Link tab', async () => {
  const { app, api, box } = boxOf();
  const send = api.send;
  const asked = [];
  api.send = async (method, path, body) => {
    if (path === '/api/search') {
      asked.push(body);
      return { items: [{ url: `https://${body.service}.example/models/1`, title: 'Moonlit Lake', by: 'moonlit', kind: 'lora', base: 'SDXL 1.0', downloads: 3, adult: true }] };
    }
    return send(method, path, body);
  };
  await app.run('add.link');
  await until(() => box.querySelector('.add-field'), 'the field');
  const typedField = box.querySelector('.add-field');
  box.querySelector('.pill-tab:nth-child(2)').click();
  await until(() => box.dataset.tab === 'search', 'the Search tab');
  const field = box.querySelector('.add-search-field');
  const go = box.querySelector('.add-search-go');
  equal(field.placeholder, 'Search Civitai by name');
  field.value = '  moonlit ';
  field.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
  await until(() => box.querySelector('.add-search-hit'), 'a model found');
  deepEqual(asked, [{ service: 'civitai', text: 'moonlit' }]);
  equal(box.querySelector('.add-search-name').textContent, 'Moonlit LakeAdult', 'an adult one says so');
  equal(box.querySelector('.add-search-hint').textContent, '1 on Civitai, the most downloaded first.');
  [...box.querySelectorAll('.segment')].find((b) => b.textContent === 'Hugging Face').click();
  await until(() => asked.length === 2, 'the same words asked of the other');
  deepEqual(asked[1], { service: 'huggingface', text: 'moonlit' });
  await until(() => box.querySelector('.add-search-hint').textContent.includes('Hugging Face'), 'its answer shown');
  // A search answered again with a result focused keeps focus on it.
  const look = () => [...box.querySelectorAll('.add-search-hit button')].find((b) => b.textContent === 'Look up');
  look().focus();
  go.click();
  await until(() => asked.length === 3, 'asked again');
  await until(() => !go.hasAttribute('aria-busy'), 'answered');
  equal(document.activeElement, look(), 'focus stays on the result it was on');
  const resolved = [];
  const before = api.send;
  api.send = async (method, path, body) => {
    if (path === '/api/resolve') resolved.push([body.url, body.typed]);
    return before(method, path, body);
  };
  look().click();
  await until(() => box.dataset.tab === 'link', 'the Link tab');
  await until(() => box.textContent.includes('huggingface.example'), 'with the page given');
  // The service's link isn't typed, but what is typed after is the person's.
  typedField.value = 'http://192.168.1.5/own.safetensors';
  typedField.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
  await until(() => resolved.length === 2, 'both looked up');
  deepEqual(resolved, [['https://huggingface.example/models/1', false], ['http://192.168.1.5/own.safetensors', true]]);
});

test('a search answered again in another order keeps focus on the result it was on', async () => {
  const { app, api, box } = boxOf();
  const send = api.send;
  const hit = (n) => ({ url: `https://civitai.example/models/${n}`, title: `Model ${n}`, by: 'x', kind: 'lora', base: 'SDXL', downloads: 5, adult: false });
  let asked = 0;
  api.send = async (method, path, body) => (path === '/api/search' ? { items: ++asked === 1 ? [hit(1), hit(2)] : [hit(2), hit(1)] } : send(method, path, body));
  await app.run('add.link');
  box.querySelector('.pill-tab:nth-child(2)').click();
  await until(() => box.dataset.tab === 'search', 'the Search tab');
  const field = box.querySelector('.add-search-field');
  const go = box.querySelector('.add-search-go');
  field.value = 'model';
  go.click();
  await until(() => box.querySelectorAll('.add-search-hit').length === 2, 'two found');
  const look = box.querySelector('[aria-label="Look up Model 2"]');
  look.focus();
  go.click();
  await until(() => asked === 2 && !go.hasAttribute('aria-busy'), 'answered again');
  equal(box.querySelector('.add-search-hit').contains(look), true, 'moved to the top');
  equal(document.activeElement, look);
});

test('Find online asks for the missing models with no link: a file found is looked up, pages are listed, the rest say so', async () => {
  testStage();
  const { app, api, box } = boxOf();
  const send = api.send;
  const items = [
    { name: 'a.safetensors', kind: 'lora', node: '1', input: 'lora_name', state: 'missing' },
    { name: 'b.safetensors', kind: 'lora', node: '2', input: 'lora_name', state: 'missing' },
    { name: 'c.safetensors', kind: 'lora', node: '3', input: 'lora_name', state: 'missing' },
    { name: 'd.safetensors', kind: 'lora', node: '4', input: 'lora_name', state: 'missing', off: true },
  ];
  const finds = [];
  api.send = async (method, path, body) => {
    if (path === '/api/workflows/needs') return { from: 'workflow', fixed: false, items };
    if (path === '/api/workflows/find') {
      finds.push(body);
      return { from: 'workflow', fixed: false, items: [
        { ...items[0], found: { state: 'found', url: 'https://civitai.com/api/download/models/9?fileId=90', source: 'civitai', by: 'hash', title: 'A v1' } },
        { ...items[1], found: { state: 'pages', pages: [{ title: 'B on Civitai', url: 'https://civitai.com/models/2' }] } },
        { ...items[2], found: { state: 'none' } },
        items[3],
      ] };
    }
    return send(method, path, body);
  };
  await app.run('add.link');
  await app.run('add.workflow', { file: new File(['{}'], 'flow.json', { type: 'application/json' }) });
  await until(() => box.querySelector('.add-wf-row'), 'its rows');
  const find = box.querySelector('.add-find');
  equal(find.hidden, false);
  equal(find.textContent, 'Find 3 online', 'counting the missing of nodes that are on');
  equal(box.querySelector('.add-wf-pane .add-download').hidden, true, 'nothing to look up yet');
  find.click();
  await until(() => box.querySelector('.add-wf-row[data-name="a.safetensors"]')?.dataset.state === 'link', 'a file found becomes a link');
  equal(finds.length, 1);
  const row = (n) => box.querySelector(`.add-wf-row[data-name="${n}"]`);
  equal(row('a.safetensors').querySelector('.add-wf-where').textContent.includes('Found by its hash'), true, 'it says how it was found');
  equal(row('b.safetensors').querySelector('.add-wf-act').textContent, 'See the page');
  equal(row('c.safetensors').querySelector('.add-wf-word').textContent, 'Not found online');
  equal(find.hidden, true, 'nothing left to ask');
  equal(box.querySelector('.add-wf-pane .add-download').textContent, 'Look up 1');
  row('b.safetensors').querySelector('.add-wf-act').click();
  await until(() => document.querySelector('.add-wf-pages'), 'the pages, in a dialog');
  const look = [...document.querySelectorAll('.add-wf-pages button')].find((b) => b.textContent === 'Look up');
  look.click();
  await until(() => box.dataset.tab === 'link', 'the page goes to the Link tab');
});

test('Find online is asked once, keeps what it found past a read again, and leaves focus on a row', async () => {
  testStage();
  const { app, api, box } = boxOf();
  const send = api.send;
  const items = [{ name: 'a.safetensors', kind: 'lora', node: '1', input: 'lora_name', state: 'missing' }];
  let finds = 0;
  let needs = 0;
  let answer;
  api.send = async (method, path, body) => {
    if (path === '/api/workflows/needs') {
      needs++;
      return { from: 'workflow', fixed: false, items };
    }
    if (path === '/api/workflows/find') {
      finds++;
      await new Promise((r) => (answer = r));
      return { from: 'workflow', fixed: false, items: [{ ...items[0], found: { state: 'pages', pages: [{ title: 'A on Civitai', url: 'https://civitai.com/models/1' }] } }] };
    }
    return send(method, path, body);
  };
  await app.run('add.link');
  await app.run('add.workflow', { file: new File(['{}'], 'flow.json', { type: 'application/json' }) });
  await until(() => box.querySelector('.add-wf-row'), 'its rows');
  const find = box.querySelector('.add-find');
  find.focus();
  find.click();
  await until(() => answer, 'Find online asked');
  find.click();
  app.emit('models.changed', { ids: [1] });
  await until(() => needs === 2, 'the workflow read again as the library changed');
  answer();
  const row = () => box.querySelector('.add-wf-row[data-name="a.safetensors"]');
  await until(() => row().querySelector('.add-wf-act')?.textContent === 'See the page', 'what was found, past the read again');
  equal(finds, 1, 'a second press while it asks sends nothing');
  equal(find.hidden, true, 'nothing left to ask');
  equal(document.activeElement, row().querySelector('.add-wf-act'), 'focus on the row, not the page');
});

test('the box keeps its width as its tab changes or a row is left out, until it is put away', async () => {
  const { app, api, box } = boxOf();
  const send = api.send;
  api.send = async (method, path, body) => {
    if (path === '/api/workflows/needs') return { from: 'workflow', fixed: false, items: [{ name: 'a.safetensors', kind: 'lora', state: 'link', url: 'https://example.com/a.safetensors' }] };
    return send(method, path, body);
  };
  const tab = (n) => box.querySelector(`.pill-tab:nth-child(${n})`);
  const drawn = () => new Promise((r) => requestAnimationFrame(() => r()));
  await app.run('add.link');
  for (const n of [2, 3, 4, 1]) {
    tab(n).click();
    await drawn();
    equal(box.classList.contains('is-wide'), false, `empty, on tab ${n}: the narrow width`);
  }
  await app.run('add.open', { text: 'https://example.com/a.safetensors\nhttps://example.com/b.safetensors' });
  await until(() => box.classList.contains('is-wide'), 'wide with several links');
  tab(4).click();
  await drawn();
  equal(box.classList.contains('is-wide'), true, 'on Folder on this PC too');
  tab(1).click();
  await until(() => box.querySelectorAll('.add-row[data-state="ready"]').length === 2, 'two rows');
  box.querySelector('.add-row .add-leave').click();
  await until(() => box.querySelectorAll('.add-row').length === 1, 'one left');
  equal(box.classList.contains('is-wide'), true, 'a row left out doesn’t narrow it');
  box.querySelector('.add-close').click();
  box.querySelector('.add-row .add-leave').click();
  await app.run('add.link');
  await drawn();
  equal(box.classList.contains('is-wide'), false, 'put away, it opens as its rows need');
  await app.run('add.workflow', { file: new File(['{}'], 'flow.json', { type: 'application/json' }) });
  await until(() => box.querySelector('.add-wf-row') && box.classList.contains('is-wide'), 'wide with a workflow’s models');
  tab(1).click();
  await drawn();
  equal(box.classList.contains('is-wide'), true, 'on Link too');
});

// afterDownload gives the box links, the fake server looking each up by its
// name: missing can't be added, unsure needs a folder, slow waits until let
// go; then it presses Download once the ready ones are.
async function afterDownload(names, ready) {
  const b = boxOf();
  const send = b.api.send;
  const slow = [];
  b.api.send = async (method, path, body) => {
    if (path === '/api/resolve' && body.url.includes('missing')) throw refuse(404, 'not_found', 'There’s no file at this link.');
    if (path === '/api/resolve' && body.url.includes('slow')) await new Promise((r) => slow.push(r));
    const got = await send(method, path, body);
    if (path === '/api/resolve' && body.url.includes('unsure')) got.files[0] = { ...got.files[0], confident: false };
    return got;
  };
  await b.app.run('add.open', { text: names.map((n) => `https://example.com/${n}.safetensors`).join('\n') });
  await until(() => b.box.querySelectorAll('.add-row[data-state="ready"]').length === ready, `${ready} ready`);
  const main = b.box.querySelector('.add-foot .add-download');
  await until(() => main.textContent === `Download ${ready}`, 'Download counting them');
  main.click();
  await until(() => b.api.calls.some((c) => c.path === '/api/downloads') && !b.box.querySelector('.add-row[data-state="queueing"]'), 'queued');
  await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
  const rows = () => [...b.box.querySelectorAll('.add-row')].map((r) => r.dataset.state);
  return { ...b, main, rows, slow };
}

test('Download with every row ready queues them all and puts the box away', async () => {
  const { box, isOpen, app } = await afterDownload(['a', 'b'], 2);
  await until(() => !isOpen(), 'put away');
  equal(app.stores.downloads.get().length, 2);
  await app.run('add.link');
  await until(() => box.querySelector('.add-field')?.isConnected && !box.querySelector('.add-row'), 'the field, the list empty');
});

test('what Download leaves that failed stays listed, and Leave out … takes it out and puts the box away', async () => {
  const { box, main, rows, isOpen, app } = await afterDownload(['a', 'missing-1', 'b', 'missing-2'], 2);
  equal(isOpen(), true, 'the failures are said on their rows');
  deepEqual(rows(), ['failed', 'failed']);
  equal(main.textContent, 'Leave out the 2 that failed');
  equal(main.getAttribute('aria-disabled'), null);
  main.click();
  await until(() => !isOpen(), 'put away');
  await app.run('add.link');
  await until(() => box.querySelector('.add-field')?.isConnected && !box.querySelector('.add-row'), 'the list empty');
  equal(box.querySelector('.pill-tab[aria-selected="true"]').textContent, 'Link');
});

test('one failure left by Download stays a row in the list, with its foot', async () => {
  const { main, rows, isOpen } = await afterDownload(['a', 'missing', 'b'], 2);
  equal(isOpen(), true);
  deepEqual(rows(), ['failed'], 'a list down to its last row');
  equal(main.isConnected, true);
  equal(main.textContent, 'Leave out the one that failed');
});

test('a row Download leaves needing a folder holds Download back, saying why, never counting 0', async () => {
  const { main, rows, isOpen } = await afterDownload(['a', 'unsure', 'missing'], 1);
  equal(isOpen(), true);
  deepEqual(rows(), ['needs', 'failed']);
  equal(main.textContent, 'Download');
  equal(main.getAttribute('aria-disabled'), 'true');
  equal(main.dataset.tipWhy, 'Answer the rows that need you first');
});

test('a row Download leaves still being looked up holds Download back until it is ready', async () => {
  const { main, rows, isOpen, slow } = await afterDownload(['a', 'slow', 'missing'], 1);
  equal(isOpen(), true);
  deepEqual(rows(), ['looking', 'failed']);
  equal(main.textContent, 'Download');
  equal(main.dataset.tipWhy, 'Nothing is ready to download yet');
  slow.forEach((r) => r());
  await until(() => main.textContent === 'Download 1', 'ready once looked up');
  equal(main.getAttribute('aria-disabled'), null);
});
