import { ApiError } from '../core/api.js';
import { choicesOf, createAddList, filesOf, pickOption, sizeOf, stateOf, tick, totals } from '../places/add/addlist.js';
import { deepEqual, equal, settled, test, until } from './runner.js';

const file = (name, more = {}) => ({ name, size: 1 << 30, kind: 'lora', base: 'SDXL', confident: true, picked: false, key: name, folders: [{ folder: { root: 'r1', path: 'loras/SDXL' }, reasons: ['Contains 12 SDXL LoRAs'] }], ...more });
const found = (...urls) => urls.map((url) => ({ url, service: 'direct', key: url }));

// listOf is a list whose look-ups wait until the test answers them.
function listOf() {
  const asked = [];
  const list = createAddList({
    resolve: (e) => new Promise((resolve, reject) => asked.push({ e, resolve, reject })),
    changed: () => {},
  });
  return { list, asked };
}

test('three links are looked up at once, in the order given, the rest waiting', async () => {
  const { list, asked } = listOf();
  list.add(found('a', 'b', 'c', 'd', 'e'), { typed: true });
  deepEqual(asked.map((x) => x.e.url), ['a', 'b', 'c']);
  deepEqual(list.rows().map(stateOf), ['looking', 'looking', 'looking', 'waiting', 'waiting']);
  asked[1].resolve({ id: 'r', files: [file('b.safetensors')] });
  await until(() => asked.length === 4, 'the fourth asked');
  equal(asked[3].e.url, 'd');
  equal(stateOf(list.rows()[1]), 'ready');
});

test('a link given twice is one row; given again as the person’s, it is looked up again as typed', async () => {
  const { list, asked } = listOf();
  list.add(found('a'), { typed: false });
  equal(asked[0].e.typed, false);
  list.add(found('a'), { typed: false });
  equal(list.rows().length, 1, 'one row');
  list.add(found('a'), { typed: true });
  equal(list.rows().length, 1);
  equal(asked.length, 2, 'looked up again');
  equal(asked[1].e.typed, true);
  // The earlier answer comes late: it is dropped.
  asked[0].resolve({ id: 'old', files: [file('old.safetensors')] });
  await settled();
  equal(stateOf(list.rows()[0]), 'looking');
  asked[1].resolve({ id: 'new', files: [file('new.safetensors')] });
  await until(() => stateOf(list.rows()[0]) === 'ready');
  equal(list.rows()[0].res.id, 'new');
});

test('a handed link is held until the person asks; the queue and Leave … out take rows out', async () => {
  const { list, asked } = listOf();
  list.add(found('held'), { held: true });
  equal(asked.length, 0, 'nothing looked up');
  equal(list.held, true);
  equal(stateOf(list.rows()[0]), 'held');
  list.lookAll();
  equal(asked.length, 1);
  equal(list.held, false);
  list.add(found('gone'), { typed: true });
  const gone = list.rows()[1];
  list.remove(gone);
  deepEqual(list.rows().map((e) => e.url), ['held']);
  // Its answer, on its way, is dropped.
  asked[1].resolve({ id: 'x', files: [file('x.safetensors')] });
  asked[0].resolve({ id: 'h', files: [file('h.safetensors')] });
  await until(() => stateOf(list.rows()[0]) === 'ready');
  list.queued(list.rows()[0]);
  equal(list.rows().length, 0);
});

test('a refusal says why on its row; one that may pass is looked up again on asking', async () => {
  const { list, asked } = listOf();
  list.add(found('a'), { typed: true });
  asked[0].reject(new ApiError(503, 'unreachable', 'Civitai can’t be reached.'));
  await until(() => stateOf(list.rows()[0]) === 'failed');
  equal(list.rows()[0].error.message, 'Civitai can’t be reached.');
  list.again((e) => e.url === 'a');
  equal(asked.length, 2);
  // An answer with no file is no file.
  asked[1].resolve({ id: 'r', files: [] });
  await until(() => stateOf(list.rows()[0]) === 'failed');
  equal(list.rows()[0].error.code, 'empty');
});

test('the same file named by two links is listed once: the second says so and isn’t taken', async () => {
  const { list, asked } = listOf();
  list.add(found('a', 'b'), { typed: true });
  asked[0].resolve({ id: 'ra', files: [file('m.safetensors', { key: 'same' })] });
  asked[1].resolve({ id: 'rb', files: [file('m.safetensors', { key: 'same' })] });
  await until(() => list.rows().every((e) => e.state === 'done'));
  deepEqual(list.rows().map(stateOf), ['ready', 'same']);
  const t = totals(list.rows());
  equal(t.ready, 1);
  equal(t.same, 1);
});

test('a row’s state: here, queued, refused, needs a folder', () => {
  const row = (f) => {
    const e = { state: 'done', res: { files: [f] }, ticked: new Set(), extras: false, take: true };
    e.choices = choicesOf(e.res);
    pickOption(e, e.choices.start);
    return e;
  };
  equal(stateOf(row(file('a', { here: { download: 1, folder: { root: 'r1', path: 'loras' }, file: 'a' } }))), 'here');
  equal(stateOf(row(file('a', { queued: { download: 2, state: 'paused' } }))), 'queued');
  equal(stateOf(row(file('a', { refused: { code: 'early_access', message: 'Early access until 2 Jan.' } }))), 'refused');
  equal(stateOf(row(file('a', { confident: false }))), 'needs', 'not confident: it asks');
  const e = row(file('a', { confident: false }));
  e.dest = { root: 'r1', path: 'loras' };
  equal(stateOf(e), 'ready', 'a folder chosen');
});

test('a repo of several models ticks none; its config files go along when asked', () => {
  const res = { files: [file('a/model.safetensors', { dir: 'a', name: 'model.safetensors' }), file('b/model.safetensors', { dir: 'b', name: 'model.safetensors' }), file('config.json', { size: 10 })] };
  const c = choicesOf(res);
  equal(c.mode, 'pick');
  equal(c.options.length, 2);
  deepEqual(c.extras, [2]);
  const e = { state: 'done', res, choices: c, ticked: new Set(), extras: false, take: true };
  pickOption(e, c.start);
  equal(stateOf(e), 'pick');
  tick(e, c.options[1].id);
  tick(e, 'extras');
  deepEqual(filesOf(e), [1, 2]);
  equal(sizeOf(e), (1 << 30) + 10);
  equal(stateOf(e), 'ready');
});

test('a repo of several models takes the kind and folder of the first file ticked, until a folder is chosen', () => {
  const vae = { root: 'r1', path: 'vae' };
  const unet = { root: 'r1', path: 'diffusion_models/Flux' };
  const res = { files: [file('ae.safetensors', { kind: 'vae', folders: [{ folder: vae, reasons: [] }] }), file('flux1-dev.safetensors', { kind: 'diffusion', folders: [{ folder: unet, reasons: [] }] })] };
  const e = { state: 'done', res, choices: choicesOf(res), ticked: new Set(), extras: false, take: true };
  pickOption(e, e.choices.start);
  tick(e, e.choices.options[1].id);
  equal(e.kind, 'diffusion');
  deepEqual(e.dest, unet, 'not the first listed file’s vae folder');
  const mine = { root: 'r1', path: 'mine' };
  e.dest = mine;
  e.placed = true;
  tick(e, e.choices.options[0].id);
  deepEqual(e.dest, mine, 'a folder the person chose stays');
});

test('variants are a choice, the one picked first; a size not given is unknown', () => {
  const res = { files: [file('m-fp16.safetensors', { variant: 'fp16', picked: true }), file('m-fp32.safetensors', { variant: 'fp32', size: -1 })] };
  const c = choicesOf(res);
  deepEqual(c.options.map((o) => o.id), ['fp16', 'fp32']);
  equal(c.start, 'fp16');
  const e = { state: 'done', res, choices: c, ticked: new Set(), extras: false, take: true };
  pickOption(e, 'fp32');
  equal(sizeOf(e), -1);
  const t = totals([e]);
  equal(t.ready, 1);
  equal(t.unknown, 1);
});
