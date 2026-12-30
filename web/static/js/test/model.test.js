import { h } from '../core/dom.js';
import { createApp } from '../frame/app.js';
import { format, route } from '../frame/routes.js';
import { COPIED_MS, keepParts, modelPlace, NOTE_MS, noteBytes, SAMPLES_MS, tabList } from '../places/model/model.js';
import { FILE_END, fileParts, row } from '../places/model/lists.js';
import { createPictureKeeper, fill } from '../places/model/pictures.js';
import { facts } from '../places/model/overview.js';
import { besideWhat, checkedWords, codeWords, copyText, headerFacts, linkParts, metaGroups, noticeOf, promptTag, readWords, splitAbout, strengthWord, tagCounts, TRAINING_TAGS, trainingTags, triggersLine, usedWords, versionName, versionRows } from '../places/model/words.js';
import { closeMenu } from '../ui/menu.js';
import { pageSite } from '../ui/openpage.js';
import { stageOpen } from '../ui/stage.js';
import { fakeApi, fakeHistory } from './fakeapi.js';
import { atEnd, deepEqual, equal, fakeClock, settled, test, until } from './runner.js';
import { testStage } from './stage.helpers.js';

const MODEL = {
  id: 24, name: 'Moonlit Forest', file: 'moonlit_forest_v12.safetensors', folder: { root: 'r1', path: 'loras/SDXL' }, kind: 'lora', base: 'SDXL',
  version: 'v1.2', precision: 'fp16', size: 228455892, shards: 1, sha256: '15276ae99bb375e7', source: 'civitai', linked: false,
  added: '2026-11-02T10:00:00Z', used: 14, favourite: false, status: '', unchecked: false, state: 'present', adult: false, preview: true,
  path: 'loras/SDXL/moonlit_forest_v12.safetensors', kindFrom: 'header', format: 'safetensors', autov2: '15276ae99b', triggers: ['moonlit forest', 'soft glow'],
  note: 'Great at 0.7.', strength: 0.8, identity: { service: 'civitai' }, service: { page: 'https://civitai.com/models/1', about: 'Cool night scenes.\n\nWorks best with https://example.com/guide.' },
  update: null, identified: null, files: 3, versions: 1, collections: [],
};

test('the service’s description: a short first paragraph is the line under the name, the rest About', () => {
  deepEqual(splitAbout('Cool night scenes.\n\nWorks best at 0.7.'), { line: 'Cool night scenes.', about: ['Works best at 0.7.'] });
  deepEqual(splitAbout('One line only.'), { line: 'One line only.', about: [] });
  const long = 'x'.repeat(200);
  deepEqual(splitAbout(`${long}\n\nMore.`), { line: '', about: [long, 'More.'] });
  deepEqual(splitAbout(''), { line: '', about: [] });
  deepEqual(linkParts('See https://example.com/a?b=1. Or https://x.org/(y)'), [{ text: 'See ' }, { url: 'https://example.com/a?b=1' }, { text: '. Or ' }, { url: 'https://x.org/' }, { text: '(y)' }]);
  deepEqual(linkParts('http://plain.example is no link'), [{ text: 'http://plain.example is no link' }]);
});

test('one notice at most, saying one thing: its file missing, then an update, a version gone, no service', () => {
  equal(noticeOf(MODEL), null);
  const update = noticeOf({ ...MODEL, update: { state: 'update', name: 'v1.3' } });
  deepEqual([update.lead, update.rest, update.tip], ['Version 1.3 is out', undefined, 'Your 1.2 file stays until you remove it']);
  equal(noticeOf({ ...MODEL, update: { state: 'update', name: 'v1.3' } }, { queued: true }).lead, 'Version 1.3 is in the queue');
  equal(noticeOf({ ...MODEL, update: { state: 'update', name: 'v1.3' }, state: 'missing' }).lead, 'Its file is missing', 'a missing file comes first');
  const off = noticeOf({ ...MODEL, update: { state: 'update', name: 'v1.3' }, state: 'missing', offloaded: true });
  deepEqual([off.kind, off.lead, off.rest], ['offloaded', 'Offloaded', 'Its file went to the Recycle Bin. Bring back downloads it again from Civitai.'], 'an offloaded file is no problem: it says how it comes back');
  equal(noticeOf({ ...MODEL, update: { state: 'gone' } }).lead, 'Civitai no longer lists this version.');
  const unknown = { ...MODEL, identity: null, status: 'unidentified', source: '' };
  equal(noticeOf({ ...unknown, unchecked: true }).lead, 'Not looked up yet');
  equal(noticeOf(unknown).lead, 'Not found on Civitai or Hugging Face', 'looked up, and nothing found');
  equal(noticeOf(unknown, { identifying: true }).lead, 'Looking it up on Civitai and Hugging Face…');
  equal(noticeOf({ ...MODEL, identity: null, linked: true }), null, 'a hand link needs nothing: Details says it');
  deepEqual([noticeOf({ ...unknown, unchecked: true }).lookedUp, noticeOf(unknown).lookedUp, noticeOf({ ...unknown, unchecked: true }, { identifying: true }).lookedUp], [false, true, false],
    'whether it was looked up, which decides its likely button, kept while it is looked up');
});

test('a LoRA as Forge and A1111 name it in a prompt: its file’s name less its extension, and the suggested strength', () => {
  equal(promptTag(MODEL, 'forge'), '<lora:moonlit_forest_v12:0.8>');
  equal(promptTag({ ...MODEL, file: 'detail.tweaker v1.5.safetensors', strength: 0 }, 'forge'), '<lora:detail.tweaker v1.5:1>', 'dots and spaces kept, the extension gone; none suggested is 1');
  equal(promptTag({ ...MODEL, file: 'Ünïcode name.pt', strength: '0.65' }, 'forge'), '<lora:Ünïcode name:0.65>');
  equal(promptTag(MODEL, 'comfyui'), '', 'ComfyUI loads a LoRA with a node');
  equal(promptTag({ ...MODEL, kind: 'checkpoint' }, 'forge'), '', 'a LoRA only');
  equal(promptTag({ ...MODEL, file: '' }, 'forge'), '');
  deepEqual([0.8, '0.8', ' 0.6 ', 0.75, 1, 1.0, 0.7000000001, -1.5, 2].map(strengthWord), ['0.8', '0.8', '0.6', '0.75', '1', '1', '0.7', '-1.5', '2'], 'to two places at most');
  deepEqual([0, '', 'strong', '0.8x', null, undefined, NaN, Infinity, 0.004, 1e21, {}, true].map(strengthWord), Array(12).fill('1'), 'what isn’t a strength is 1');
  equal(triggersLine(MODEL), 'moonlit forest, soft glow', 'Copy all: the words as one line');
  equal(triggersLine({}), '');
});

test('the facts and the header in words', () => {
  const said = (m) => facts(m, { kindLabel: 'LoRA' }).map((f) => [f.label, f.value].filter(Boolean).join(' ')).join('|');
  equal(said(MODEL), 'Kind LoRA|Base SDXL|Precision fp16|Version 1.2|Strength 0.8', 'each fact its own');
  equal(said({ ...MODEL, precision: '', strength: 0 }), 'Kind LoRA|Base SDXL|Version 1.2', 'none for a precision not known');
  equal(usedWords(MODEL), 'In 14 pictures');
  equal(usedWords({ used: 1 }), 'In 1 picture');
  equal(usedWords({ used: 0 }), '', 'none: Details says –, a row leaves it out');
  equal(pageSite(MODEL), 'civitai.com');
  equal(pageSite({ ...MODEL, service: { page: 'https://evil.example/civitai.com' } }), '', 'another site is asked about first');
  equal(pageSite({ ...MODEL, service: { page: 'http://civitai.com/models/1' } }), '');
  const hd = { format: 'safetensors', tensors: 1104, summary: { parameters: 57e6, precision: 'fp16' }, reason: 'Its tensors are LoRA weights for the SDXL UNet.', meta: { b: '2', a: '1' } };
  deepEqual(headerFacts(hd).map((f) => `${f.label} ${f.value}`), ['Format safetensors', 'Tensors 1,104', 'Parameters 57 M', 'Precision fp16']);
  deepEqual(headerFacts({ format: 'gguf', summary: { parameters: 1.25e9, quant: 'Q4_K_S' } }).map((f) => `${f.label} ${f.value}`), ['Format gguf', 'Parameters 1.3 B', 'Precision Q4_K_S'], 'one not known left out');
  equal(readWords(MODEL, hd, 'LoRA'), 'Read as a LoRA for SDXL: its tensors are LoRA weights for the SDXL UNet.');
  equal(readWords({ ...MODEL, kindFrom: 'person', base: '' }, hd, 'Embedding'), 'Read as an Embedding: you chose it.');
  equal(copyText(hd), 'Format: safetensors\nTensors: 1,104\nParameters: 57 M\nPrecision: fp16\na: 1\nb: 2');
  const named = 'It is named as a pickle file: a tool that goes by its name may load it as one, and a pickle file can run code when it is loaded.';
  equal(codeWords({ format: 'pickle', canRunCode: true }), 'A pickle file: it can run code when it is loaded.');
  equal(codeWords({ ...hd, canRunCode: true }), named, 'a safetensors file named as a pickle isn’t called one');
  equal(codeWords({ format: 'other', canRunCode: true }), named);
  equal(codeWords({ canRunCode: true }), named, 'its header not read');
  deepEqual([hd, null, undefined].map(codeWords), ['', '', ''], 'no mark, no words');
});

test('the header’s keys in groups, the rest folded, open when no group has one', () => {
  const hd = { meta: { ss_num_epochs: '10', ss_network_dim: '32', 'modelspec.title': 'moon', 'modelspec.architecture': 'sdxl', ss_tag_frequency: '{"a": {"moon": 40}}', zeta: 'z', ss_dataset_dirs: '{}' } };
  const g = metaGroups(hd);
  deepEqual(g.groups.map((x) => [x.title, x.items.map((i) => i.key)]), [['Training', ['ss_network_dim', 'ss_num_epochs']], ['Model spec', ['modelspec.architecture', 'modelspec.title']]]);
  deepEqual(g.tags, [{ tag: 'moon', count: 40, at: 0 }]);
  deepEqual(g.rest.map((x) => x.key), ['ss_dataset_dirs', 'zeta'], 'the tags’ own key is the Training tags');
  equal(g.open, false);
  const gguf = metaGroups({ meta: { 'general.name': 'x' } });
  equal(gguf.open, true);
  equal(gguf.groups.length, 0);
  equal(metaGroups({ meta: {} }).any, false, 'nothing to filter');
});

test('a filter keeps the keys whose key or value holds it, ignoring case; the groups follow it', () => {
  const hd = { meta: { ss_num_epochs: '10', ss_network_dim: '32', 'modelspec.title': 'Moonlit', zeta: 'z', ss_dataset_dirs: '{"moon_set": 1}', ss_tag_frequency: '{"a": {"moon": 40, "forest": 12}}' } };
  const g = metaGroups(hd, '  MOON ');
  deepEqual(g.groups.map((x) => [x.title, x.items.map((i) => i.key)]), [['Model spec', ['modelspec.title']]], 'Training has none, and goes');
  deepEqual(g.tags.map((t) => [t.tag, t.at]), [['moon', 0]], 'a tag keeps its place, which names it');
  deepEqual(g.rest.map((x) => x.key), ['ss_dataset_dirs'], 'by its value');
  equal(g.query, 'moon');
  deepEqual(metaGroups(hd, 'epochs').groups.map((x) => x.items.map((i) => i.key)), [['ss_num_epochs']], 'by its key');
  const none = metaGroups(hd, 'nothing here');
  deepEqual([none.tags.length, none.groups.length, none.rest.length, none.any], [0, 0, 0, true]);
});

test('training tags: kohya’s datasets summed, most used first, outside text read with care', () => {
  deepEqual(tagCounts('{"10_a": {"moon": 3, " forest": 2}, "5_b": {"moon": 4, "forest ": "5", "glow": 1}}'),
    [{ tag: 'forest', count: 7 }, { tag: 'moon', count: 7 }, { tag: 'glow', count: 1 }],
    'several datasets summed, a count as text read, a tag’s spaces trimmed');
  deepEqual(tagCounts('{"a": {"moon": 3, "forest": 3}}').map((t) => t.tag), ['forest', 'moon'], 'a tie by name');
  equal(tagCounts('{"a": {"moon": 3'), null, 'cut short: not read');
  equal(tagCounts('not json'), null);
  equal(tagCounts('[1, 2]'), null, 'an array is no datasets');
  equal(tagCounts('null'), null);
  deepEqual(tagCounts('{}'), [], 'an empty object: none');
  deepEqual(tagCounts('{"a": [1], "b": "x", "c": null, "d": {"ok": 1}}'), [{ tag: 'ok', count: 1 }], 'a dataset that isn’t an object is passed over');
  deepEqual(tagCounts('{"a": {"zero": 0, "less": -2, "word": "many", "obj": {}, "nan": "NaN", "big": 1e300, "": 4, "  ": 4, "ok": 2}}'), [{ tag: 'ok', count: 2 }],
    'what isn’t a count, or a tag, is passed over');
  deepEqual(tagCounts('{"a": {"blue, sky": 2, "(masterpiece:1.2)": 3, "[red]": 1, "<lora:x:1>": 1}}').map((t) => t.tag), ['(masterpiece:1.2)', 'blue, sky', '<lora:x:1>', '[red]'],
    'a tag with commas or brackets is one tag, as it is written');
  const many = Object.fromEntries(Array.from({ length: 30 }, (_, i) => [`t${String(i).padStart(2, '0')}`, i + 1]));
  const top = tagCounts(JSON.stringify({ a: many }));
  equal(top.length, TRAINING_TAGS, 'the most used only');
  deepEqual([top[0], top.at(-1)], [{ tag: 't29', count: 30 }, { tag: `t${30 - TRAINING_TAGS}`, count: 31 - TRAINING_TAGS }]);
  // A huge one: the work is capped, and one too long isn't read at all.
  const huge = JSON.stringify(Object.fromEntries(Array.from({ length: 50 }, (_, d) => [`set${d}`, Object.fromEntries(Array.from({ length: 1000 }, (_, i) => [`tag${i}`, 1]))])));
  const started = performance.now();
  equal(tagCounts(huge), null, 'past 256 KB, not read');
  const capped = tagCounts(JSON.stringify({ a: Object.fromEntries(Array.from({ length: 15000 }, (_, i) => [`t${i}`, i < 10000 ? 1 : 9])) }));
  deepEqual(capped.map((t) => t.count), Array(TRAINING_TAGS).fill(1), 'the first 10,000 tags read, no more');
  equal(performance.now() - started < 1000, true, 'quickly');
  equal(tagCounts('{"a": {"' + 'x'.repeat(400) + '": 2}}')[0].tag.length, 256, 'a tag cut as the summary cuts it');
  // Cut short where the scan kept it, or unreadable, the scan's summary stands in.
  const summary = { tags: [{ tag: 'moon', count: 40 }] };
  deepEqual(trainingTags({ meta: { ss_tag_frequency: '{"a": {"moon": 4' + '…' }, summary }), [{ tag: 'moon', count: 40 }]);
  deepEqual(trainingTags({ meta: { ss_tag_frequency: '{"a": {"sun": "4"}}' }, summary }), [{ tag: 'sun', count: 4 }], 'whole, it is read');
  deepEqual(trainingTags({ meta: {}, summary }), [{ tag: 'moon', count: 40 }]);
  deepEqual(trainingTags({ meta: { ss_tag_frequency: 7 } }), [], 'not text');
  deepEqual(trainingTags(null), []);
});

test('versions: the newer one found, then the library’s, those after the one shown older', () => {
  const rows = versionRows({ ...MODEL, update: { state: 'update', name: 'v1.3' } }, { items: [{ id: 30, version: 'v1.25' }, { id: 24, version: 'v1.2' }, { id: 9, version: 'v1.0' }], newer: { state: 'update', name: 'v1.3' } });
  deepEqual(rows.map((r) => [r.name, r.state, r.here]), [['1.3', 'new', false], ['1.25', 'library', false], ['1.2', 'library', true], ['1.0', 'older', false]]);
  deepEqual(versionRows(MODEL, { items: [{ id: 24, version: 'v1.2' }], newer: null }), [], 'itself alone is nothing to tell apart');
});

test('Versions and Files in few words: versions by their number, a file beside it by a noun', () => {
  equal(versionName({ name: 'Moonlit Forest', version: 'v1.0' }, MODEL), 'Version 1.0', 'this model’s name isn’t said again');
  equal(versionName({ name: 'Moonlit Forest XL', version: 'v2.0' }, MODEL), 'Moonlit Forest XL 2.0', 'another name is');
  equal(versionName({ name: 'Moonlit Forest', version: '' }, MODEL), 'Moonlit Forest');
  deepEqual(besideWhat({ role: 'picture' }), { what: 'Preview picture', tip: 'For ComfyUI and Forge' });
  equal(besideWhat({ role: 'record', elsewhere: true }).what, 'Record, in the records folder');
  deepEqual(besideWhat({ role: 'other' }), { what: '', tip: '' });
  equal(checkedWords(MODEL), 'Matches Civitai');
  equal(checkedWords({ ...MODEL, state: 'missing' }), '');
});

test('the tab row: counts where known, none on Versions for a model no service knows', () => {
  const tabs = tabList({ ...MODEL, versions: 2, update: { state: 'update', name: 'v1.3' } }, { items: [{}, {}, {}] });
  deepEqual(tabs.map((t) => [t.label, t.count]), [['Overview', null], ['Pictures', 3], ['Versions', 3], ['Files', 3], ['Metadata', null]]);
  equal(tabList({ ...MODEL, status: 'unidentified', identity: null, versions: 3 }, null)[2].count, null);
  equal(noteBytes('é'), 2, 'a note is measured in UTF-8 bytes, as the server does');
});

test('a file’s name is cut in the middle, its end whole, and is whole in its tooltip', () => {
  const name = `${'a_very_long_name_'.repeat(6)}fp16_pruned_emaonly.safetensors`;
  const [start, end] = fileParts(name);
  equal(start.textContent + end.textContent, name);
  equal(end.textContent, name.slice(-FILE_END), 'its end and extension kept');
  equal(fileParts('ü_é.gguf').map((x) => x.textContent).join('|'), '|ü_é.gguf', 'a short one is all end');
  const el = row({ name, mono: true }).querySelector('.row-name');
  equal(el.dataset.tip, name);
  equal(el.textContent, name);
  equal(row({ name: 'Moonlit Forest' }).querySelector('.row-name').hasAttribute('data-tip'), false, 'a model’s name is cut at its end');
});

test('a part drawn again keeps its element where it shows the same', () => {
  const box = h('div');
  const a = h('p', null, 'a');
  keepParts(box, [{ key: 'a', el: a }, { key: 'b', el: h('p', null, 'b') }]);
  const b = box.children[1];
  keepParts(box, [{ key: 'a', el: h('p', null, 'a') }, { key: 'b', el: h('p', null, 'B') }]);
  equal(box.children[0], a, 'the same words: the same element');
  equal(box.children[1] === b, false, 'other words: the new one');
});

// A model's page over a fake API, in a panel in the page.
function pageOf(handle, { id = 24, tab = 'overview' } = {}) {
  testStage();
  const api = fakeApi(handle);
  const { location, history, nav } = fakeHistory();
  const app = createApp({ api, location, history });
  nav.stepped = app.stepped;
  app.stores.roots.set([{ id: 'r1', label: 'Main', main: true }]);
  app.stores.kinds.set([{ kind: 'lora', label: 'LoRA' }]);
  const problems = [];
  app.setMessages({ problem: (m) => problems.push(m.text), done: () => {} });
  const panel = h('main', { class: 'panel' });
  document.body.append(panel);
  const place = modelPlace(app);
  const view = place.mount(panel, route('model', { id, tab }));
  atEnd(() => {
    view.unmount();
    panel.remove();
  });
  return { app, api, panel, view, problems, nav };
}

const reads = (over = {}) => (method, path, body) => {
  const m = over.model ?? MODEL;
  if (method === 'GET' && path === `/api/models/${m.id}`) return over.detail ? over.detail(path) : m;
  if (path.endsWith('/pictures') && method === 'GET') return over.pictures ?? { items: [], fetch: false };
  if (path.endsWith('/versions')) return { items: [m], by: 'civitai', key: '1', newer: null };
  if (path === '/api/collections') return { items: [{ id: 1, name: 'Favourites', favourites: true, count: 0 }] };
  if (path.includes('/pictures/')) return over.blob ? over.blob(path) : new Blob(['x'], { type: 'image/png' });
  if (over.other) return over.other(method, path, body);
  return {};
};

test('a collection heard in collections.changed isn’t undone by an older read of the collections', async () => {
  const held = [];
  const release = () => held.splice(0).forEach((r) => r({ items: [] }));
  const base = reads();
  const { app, panel } = pageOf((method, path, body) => {
    if (path === '/api/collections') return new Promise((r) => held.push(r));
    if (path === '/api/settings') return { revision: 1, settings: {} };
    if (path === '/api/layout') return { kinds: [{ kind: 'lora', label: 'LoRA' }] };
    if (path === '/api/roots') return { items: [{ id: 'r1', label: 'Main', main: true }] };
    if (path.startsWith('/api/downloads') || path.startsWith('/api/jobs') || path.startsWith('/api/activity')) return { items: [] };
    return base(method, path, body);
  });
  await app.reload();
  app.stores.route.set(route('library', { item: 'collection', id: 2 }));
  await until(() => held.length && panel.querySelector('.model-name'), 'the model and the collections read');
  app.event({ id: 5, event: 'collections.changed', data: JSON.stringify({ items: [{ id: 2, name: 'Product shots' }] }) });
  const back = () => panel.querySelector('.model-back').getAttribute('aria-label');
  await until(() => back() === 'Back to Product shots', 'the collection heard');
  release();
  await settled();
  await new Promise((r) => setTimeout(r, 50)); // the page draws again a turn later
  equal(back(), 'Back to Product shots');
});

test('a model opened from a list, its route naming no tab, shows its Overview', async () => {
  const { panel, view } = pageOf(reads(), { tab: '' });
  await until(() => panel.querySelector('.model-name')?.textContent === 'Moonlit Forest');
  equal(panel.querySelector('.model-tab').classList.contains('model-overview'), true);
  equal(panel.querySelector('[role="tab"][aria-selected="true"]').textContent.startsWith('Overview'), true);
  view.update(route('model', { id: 24, tab: 'files' }));
  view.update(route('model', { id: 24 }));
  await settled();
  equal(panel.querySelector('.model-tab').classList.contains('model-overview'), true, 'back to the Overview');
});

test('an answer for a model passed over is dropped', async () => {
  let release;
  const late = new Promise((r) => (release = r));
  const other = { ...MODEL, id: 7, name: 'Neon Noir' };
  const { panel, view } = pageOf((method, path) => {
    if (path === '/api/models/24') return late.then(() => MODEL);
    if (path === '/api/models/7') return other;
    return reads({ model: other })(method, path);
  });
  view.update(route('model', { id: 7, tab: 'overview' }));
  await until(() => panel.querySelector('.model-name')?.textContent === 'Neon Noir');
  release();
  await settled();
  await settled();
  equal(panel.querySelector('.model-name').textContent, 'Neon Noir', 'the first model’s late answer shows nothing');
  equal(panel.querySelector('.crumbs-here').textContent, 'Neon Noir');
});

test('a read that changed nothing keeps the elements, so a press or a focus in them stays (#297)', async () => {
  const { app, api, panel } = pageOf(reads());
  await until(() => panel.querySelector('.model-facts'));
  const facts = panel.querySelector('.model-facts');
  const fact = facts.querySelector('button');
  fact.focus();
  const details = panel.querySelector('.model-props');
  const asked = api.calls.length;
  app.emit('models.changed', { ids: [24] });
  await until(() => api.calls.length > asked + 2);
  await settled();
  equal(panel.querySelector('.model-facts'), facts);
  equal(document.activeElement, fact, 'focus stays');
  equal(panel.querySelector('.model-props'), details);
  // Another model's change reads nothing.
  const now = api.calls.length;
  app.emit('models.changed', { ids: [99] });
  await settled();
  equal(api.calls.length, now);
});

test('a press that draws its control again, or takes it away, leaves focus in its place, never on the page', async () => {
  let fail = true;
  const { panel, view } = pageOf(reads({ detail: () => {
    if (fail) throw Object.assign(new Error('The database is busy.'), { status: 500 });
    return MODEL;
  } }));
  await until(() => panel.querySelector('.empty .button-main'));
  // Try again: the model read takes the page, and focus goes to its tab.
  fail = false;
  panel.querySelector('.empty .button-main').focus();
  panel.querySelector('.empty .button-main').click();
  await until(() => panel.querySelector('.model-name'));
  equal(document.activeElement, panel.querySelector('[role="tab"][aria-selected="true"]'), 'Try again: the Overview tab');
  // Esc in the note gives focus to its words.
  panel.querySelector('.model-note-words').click();
  const area = panel.querySelector('.model-note-field');
  equal(document.activeElement, area);
  area.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
  await settled();
  equal(document.activeElement, panel.querySelector('.model-note-words'), 'Esc: the note’s words');
  // Another tab chosen while the Details have focus: its tab takes focus.
  panel.querySelector('.model-props').tabIndex = -1;
  panel.querySelector('.model-props').focus();
  view.update(route('model', { id: 24, tab: 'metadata' }));
  equal(document.activeElement, panel.querySelector('[role="tab"][aria-selected="true"]'), 'the Metadata tab');
  equal(document.activeElement.textContent.startsWith('Metadata'), true);
});

test('the Overview: no square, the kind’s fact shows all of its kind, collections only where it is in one, a note’s head only over a note', async () => {
  const { panel } = pageOf(reads({ model: { ...MODEL, note: '' } }));
  await until(() => panel.querySelector('.model-facts'));
  equal(panel.querySelector('.model-square'), null);
  equal(panel.querySelector('.model-fact[data-act="fact:kind"]').dataset.tip, 'Show all LoRAs');
  equal(panel.querySelector('.model-collections'), null, 'in none: nothing');
  equal(panel.querySelector('.model-note .model-section-head'), null, 'no note: Add a note… alone');
  equal(panel.querySelector('.model-note').textContent, 'Add a note…');
  const two = pageOf(reads({ model: { ...MODEL, id: 25, collections: [1] } }), { id: 25 });
  await until(() => two.panel.querySelector('.model-collection'));
  equal(two.panel.querySelector('.model-collection').textContent, 'Favourites');
  equal(two.panel.querySelector('.model-collection .icon-starOn') !== null, true);
  equal(two.panel.querySelector('.model-note .model-section-head').textContent, 'Your note');
  equal(two.panel.querySelector('.model-note-words').hasAttribute('data-tip'), false, 'what it is needs no tooltip');
});

test('the bar is Back and the model’s name; More is the model’s menu, Unmark as adult on its own, the marks one list', async () => {
  const sent = [];
  const unknown = { ...MODEL, identity: null, status: 'unidentified', source: '', adult: true };
  const { panel, view } = pageOf(reads({ model: unknown, other: (method, path, body) => (sent.push([path, body]), {}) }));
  await until(() => panel.querySelector('.model-name'));
  equal(panel.querySelector('.crumbs').textContent, 'Moonlit Forest', 'no crumb before the name: Back says where it goes');
  equal(panel.querySelector('.crumbs-link'), null);
  equal(panel.querySelector('.model-more').getAttribute('aria-keyshortcuts'), 'Shift+F10', 'More says the key that opens it');
  view.keys.menu();
  const items = () => [...document.querySelectorAll('.menu-item')].map((b) => b.querySelector('.menu-label').textContent);
  deepEqual(items(), ['Move…', 'Rename the file', 'Identify', 'Identify from a link…', 'Unmark as adult', 'Mark', 'Delete…']);
  deepEqual([...document.querySelectorAll('.menu-item')].map((b) => b.querySelector('.menu-key')?.textContent ?? '-'), ['-', 'F2', '-', '-', '-', '-', 'Delete'], 'F2 and Delete work on the page');
  const mark = [...document.querySelectorAll('.menu-item')].find((b) => b.textContent === 'Mark');
  mark.click();
  await until(() => document.querySelectorAll('.menu').length === 2);
  const list = [...document.querySelectorAll('.menu')].at(-1);
  deepEqual([...list.querySelectorAll('.menu-item')].map((b) => [b.textContent, b.getAttribute('aria-checked')]), [['Keep', null], ['Remove', null], ['Clear the mark', null]]);
  list.querySelector('.menu-item').click();
  await settled();
  deepEqual(sent.filter(([path]) => path === '/api/models/mark'), [['/api/models/mark', { ids: [24], mark: 'keep' }]]);
  // A hand link offers Unlink, not Identify.
  const linked = pageOf(reads({ model: { ...MODEL, id: 26, identity: null, linked: true } }), { id: 26 });
  await until(() => linked.panel.querySelector('.model-name'));
  linked.view.keys.menu();
  deepEqual(items(), ['Move…', 'Rename the file', 'Unlink', 'Mark as adult', 'Mark', 'Delete…']);
  closeMenu();
  // Unmark as adult, from the menu or the Overview's Adult, sends the mark off.
  view.keys.menu();
  [...document.querySelectorAll('.menu-item')].find((b) => b.textContent === 'Unmark as adult').click();
  await until(() => sent.some(([path]) => path === '/api/models/24'), 'the adult mark sent');
  deepEqual(sent.find(([path]) => path === '/api/models/24')[1], { adult: false });
});

test('an adult model’s Overview says Adult among its facts, which takes the mark off; the bar names its page in words', async () => {
  const sent = [];
  const { panel } = pageOf(reads({ model: { ...MODEL, adult: true }, other: (method, path, body) => {
    if (method === 'PATCH') return (sent.push(body), { ...MODEL, adult: false });
    return {};
  } }));
  await until(() => panel.querySelector('.model-fact[data-act="adult"]'), 'Adult');
  const pill = panel.querySelector('.model-page-link');
  deepEqual([pill.hidden, pill.textContent, pill.dataset.tip], [false, 'Open on Civitai', 'Open its page on Civitai']);
  const adult = panel.querySelector('.model-fact[data-act="adult"]');
  deepEqual([adult.querySelector('.model-fact-value').textContent, adult.dataset.tip], ['Adult', 'Unmark as adult']);
  adult.click();
  await until(() => !panel.querySelector('.model-fact[data-act="adult"]'), 'Adult gone');
  deepEqual(sent, [{ adult: false }]);
});

test('the Pictures tab: each group under its head and count, the setting that holds samples back said once', async () => {
  const items = [{ index: 0, from: 'sample', type: 'image', ready: false }, { index: 1, from: 'output', type: 'image', ready: true }];
  const { panel } = pageOf(reads({ pictures: { items, fetch: false } }), { tab: 'pictures' });
  await until(() => panel.querySelector('.model-pics'));
  deepEqual([...panel.querySelectorAll('.model-pics .group-head')].map((x) => [x.querySelector('.group-title').textContent, x.querySelector('.group-count').textContent]), [['From Civitai', '1'], ['Yours', '1']]);
  equal(panel.querySelector('.model-pics-off').textContent, 'Downloading pictures is offOpen Settings');
  const none = pageOf(reads({ model: { ...MODEL, id: 25 } }), { id: 25, tab: 'pictures' });
  await until(() => none.panel.querySelector('.model-none'));
  equal(none.panel.querySelector('.model-none p').textContent, 'No pictures yet');
});

test('Details: the file and where it lives, the file’s whole name, a hand link tagged; the versions noted', async () => {
  const linked = { ...MODEL, linked: true, identity: null, used: 0 };
  const { panel } = pageOf(reads({ model: linked, other: () => ({}) }));
  await until(() => panel.querySelector('.model-props'));
  const rows = [...panel.querySelectorAll('.model-prop')].map((r) => [r.querySelector('dt').textContent, r.querySelector('dd').textContent]);
  deepEqual(rows.map((r) => r[0]), ['Size', 'Added', 'Used', 'From', 'Folder', 'File'], 'precision is a fact, the format the file’s end');
  deepEqual(rows.slice(2, 4), [['Used', '–'], ['From', 'CivitaiLinked manually']]);
  equal(rows[5][1], 'moonlit_forest_v12.safetensors');
  equal(panel.querySelector('.notice'), null, 'a hand link has no notice');
});

test('Details’ versions: the one shown is this model, the newer one new, the others bare', async () => {
  const m = { ...MODEL, update: { state: 'update', name: 'v1.3' } };
  const { panel } = pageOf((method, path, body) => (path.endsWith('/versions')
    ? { items: [m, { ...m, id: 9, version: 'v1.0' }], by: 'civitai', key: '1', newer: { state: 'update', name: 'v1.3' } }
    : reads({ model: m })(method, path, body)));
  await until(() => panel.querySelector('.model-version'));
  deepEqual([...panel.querySelectorAll('.model-version')].map((v) => v.textContent), ['1.3New', '1.2This model', '1.0']);
  equal(panel.querySelector('.model-pane .model-fold'), null, 'nothing folds');
});

test('Identify shows it is running until its job ends, then the model is read again', async () => {
  let looked = false;
  const sent = [];
  const unknown = () => ({ ...MODEL, status: 'unidentified', identity: null, source: '', unchecked: !looked });
  const { app, panel } = pageOf(reads({ detail: unknown, other: (method, path) => {
    if (path === '/api/models/identify') {
      sent.push(path);
      return { job: 5 };
    }
    return {};
  } }));
  let end;
  app.jobEnded = (id) => (id === 5 ? new Promise((r) => (end = r)) : Promise.resolve('done'));
  await until(() => panel.querySelector('.notice'));
  equal(panel.querySelector('.notice-lead').textContent, 'Not looked up yet');
  const identifyButton = () => [...panel.querySelectorAll('.notice .button')].find((b) => b.textContent === 'Identify');
  const buttons = () => [...panel.querySelectorAll('.notice .button')].map((b) => `${b.textContent}${b.classList.contains('button-chosen') ? ' (pill)' : ''}`);
  deepEqual(buttons(), ['From a link…', 'Identify (pill)'], 'not looked up yet: Identify is the likely one');
  identifyButton().focus();
  identifyButton().click();
  equal(identifyButton().getAttribute('aria-busy'), 'true', 'busy at once');
  deepEqual(buttons(), ['From a link…', 'Identify (pill)'], 'and stays where it was pressed');
  equal(panel.querySelector('.notice-lead').textContent, 'Looking it up on Civitai and Hugging Face…');
  equal(document.activeElement, identifyButton(), 'focus stays on it');
  await until(() => end);
  identifyButton().click();
  await settled();
  equal(sent.length, 1, 'a second press while it runs sends nothing');
  looked = true;
  end('done');
  await until(() => !identifyButton().hasAttribute('aria-busy'));
  await until(() => panel.querySelector('.notice-lead').textContent === 'Not found on Civitai or Hugging Face', 'read again: looked up now');
  deepEqual(buttons(), ['Identify', 'From a link… (pill)'], 'nothing found: a link is the likely one');
  equal(document.activeElement, identifyButton(), 'focus follows Identify to its place');
});

test('Bring back is sent once and stays busy until its job ends, then the model is read again', async () => {
  let back = false;
  const sent = [];
  const { app, panel } = pageOf(reads({ detail: () => ({ ...MODEL, state: 'missing', offloaded: !back }),
    other: (method, path, body) => (path === '/api/models/bring-back' ? (sent.push(body), { job: 6 }) : {}) }));
  let end;
  app.jobEnded = () => new Promise((r) => (end = r));
  const bring = () => [...panel.querySelectorAll('.notice .button')].find((b) => b.textContent === 'Bring back');
  await until(() => bring(), 'the offloaded notice');
  bring().click();
  await until(() => end, 'its job');
  equal(bring().getAttribute('aria-busy'), 'true', 'busy while its job runs');
  bring().click();
  await settled();
  deepEqual(sent, [{ ids: [MODEL.id] }], 'sent once');
  back = true;
  end('done');
  await until(() => !bring(), 'read again: no longer offloaded');
});

test('a page left while Identify runs reads nothing when its job ends', async () => {
  const { app, api, panel, view } = pageOf(reads({ detail: () => ({ ...MODEL, status: 'unidentified', identity: null, source: '', unchecked: true }),
    other: (method, path) => (path === '/api/models/identify' ? { job: 5 } : {}) }));
  let end;
  app.jobEnded = () => new Promise((r) => (end = r));
  await until(() => panel.querySelector('.notice'));
  [...panel.querySelectorAll('.notice .button')].find((b) => b.textContent === 'Identify').click();
  await until(() => end);
  view.unmount();
  const asked = api.calls.length;
  end('done');
  await settled();
  await settled();
  deepEqual(api.calls.slice(asked).map((c) => c.path), [], 'left, it reads nothing more');
});

test('an unidentified model shown is read again when a look-up started elsewhere ends', async () => {
  let looked = false;
  const { app, api, panel } = pageOf(reads({ detail: () => ({ ...MODEL, status: 'unidentified', identity: null, source: '', unchecked: !looked }) }));
  await until(() => panel.querySelector('.notice-lead')?.textContent === 'Not looked up yet');
  looked = true;
  app.emit('job.done', { id: 9, kind: 'identify-all', state: 'done' });
  await until(() => panel.querySelector('.notice-lead').textContent === 'Not found on Civitai or Hugging Face');
  const asked = api.calls.length;
  app.emit('job.done', { id: 10, kind: 'scan', state: 'done' });
  await settled();
  equal(api.calls.length, asked, 'another job reads nothing');
});

// said is what a button that says one of two things says: the words
// drawn, the other hidden.
const said = (b) => [...b.querySelectorAll('.button-swap-words > *')].find((w) => getComputedStyle(w).visibility === 'visible')?.textContent;

// stubClipboard keeps what is copied, as the page can't write to the
// clipboard without the window's focus.
function stubClipboard() {
  const copied = [];
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: async (t) => void copied.push(t) } });
  atEnd(() => delete navigator.clipboard);
  return copied;
}

test('each trigger word copies on a click or the keys and says so in place; Copy all copies the line; a prompt tag with Forge’s layout', async () => {
  const copied = stubClipboard();
  const clock = fakeClock();
  const { app, panel } = pageOf(reads());
  await clock.advance(10);
  const tags = () => [...panel.querySelectorAll('.model-triggers .model-copy-tag')];
  deepEqual(tags().map((t) => [t.querySelector('.model-copy-tag-words').textContent, t.getAttribute('role'), t.classList.contains('selectable')]),
    [['moonlit forest', 'button', true], ['soft glow', 'button', true]], 'a tag each, its words selectable');
  equal(panel.querySelector('[data-act="copy:prompt-tag"]'), null, 'ComfyUI’s layout: no prompt tag');
  tags()[1].click();
  await clock.advance(10);
  deepEqual(copied, ['soft glow']);
  deepEqual(tags().map((t) => [t.classList.contains('is-copied'), t.getAttribute('aria-label')]), [[false, 'Copy moonlit forest'], [true, 'Copied']], 'it answers in place');
  await clock.advance(COPIED_MS);
  equal(tags()[1].classList.contains('is-copied'), false, 'for a moment');
  // The keys press it as a button; a drag that chose some of its words is a selection.
  tags()[0].focus();
  tags()[0].dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
  await clock.advance(10);
  deepEqual(copied, ['soft glow', 'moonlit forest']);
  equal(document.activeElement, tags()[0], 'focus stays on it, drawn again');
  const words = tags()[1].querySelector('.model-copy-tag-words').firstChild;
  const range = document.createRange();
  range.setStart(words, 0);
  range.setEnd(words, 4);
  getSelection().removeAllRanges();
  getSelection().addRange(range);
  tags()[1].click();
  await clock.advance(10);
  getSelection().removeAllRanges();
  equal(copied.length, 2, 'a selection isn’t a press');
  panel.querySelector('[data-act="copy:triggers"]').click();
  await clock.advance(10);
  equal(copied.at(-1), 'moonlit forest, soft glow');
  equal(said(panel.querySelector('[data-act="copy:triggers"]')), 'Copied');
  app.stores.settings.set({ revision: 2, settings: { library: { layout: 'forge' } } });
  await clock.advance(10);
  const tag = panel.querySelector('[data-act="copy:prompt-tag"]');
  equal(tag.dataset.tip, '<lora:moonlit_forest_v12:0.8>', 'its tooltip shows what it copies');
  tag.click();
  await clock.advance(10);
  equal(copied.at(-1), '<lora:moonlit_forest_v12:0.8>');
});

test('Metadata: a filter narrows the keys as it is typed, keeping its focus; the training tags come first, each copies', async () => {
  const copied = stubClipboard();
  const header = { format: 'safetensors', tensors: 4, summary: {}, meta: { ss_network_dim: '32', ss_num_epochs: '10', ss_tag_frequency: '{"a": {"moon": 4, "forest": 2}}', zeta: 'moonbeam', other: 'x' } };
  const { panel } = pageOf(reads({ other: (method, path) => (path.endsWith('/header') ? { header } : {}) }), { tab: 'metadata' });
  await until(() => panel.querySelector('.model-meta-find'));
  const heads = () => [...panel.querySelectorAll('.model-metadata .group-head')].map((x) => [x.querySelector('.group-title').textContent, x.querySelector('.group-count')?.textContent ?? '']);
  deepEqual(heads(), [['Training tags', '2'], ['Training', '2']]);
  deepEqual([...panel.querySelectorAll('.model-tags .model-copy-tag')].map((t) => t.getAttribute('aria-label')), ['Copy moon, 4 pictures', 'Copy forest, 2 pictures']);
  equal(panel.querySelector('.model-more-keys').textContent, 'Show the other 2 keys');
  const find = panel.querySelector('.model-meta-find');
  find.focus();
  const type = (v) => {
    find.value = v;
    find.dispatchEvent(new Event('input', { bubbles: true }));
  };
  type('MOON');
  await settled();
  deepEqual(heads(), [['Training tags', '1'], ['Other keys', '1']], 'the counts follow, a group with none goes, and the rest’s that hold it show');
  equal(panel.querySelector('.model-key-value').textContent, 'moonbeam');
  equal(panel.querySelector('.model-more-keys'), null);
  equal(panel.querySelector('.model-meta-find'), find, 'the same field');
  equal(document.activeElement, find, 'typing keeps its focus');
  type('nothing');
  await settled();
  equal(panel.querySelector('.rows-none').textContent, 'No key or value has “nothing”.Clear the filter');
  panel.querySelector('.rows-none .button').click();
  await settled();
  deepEqual([find.value, document.activeElement === find], ['', true], 'Clear the filter empties it, focus in it');
  deepEqual(heads(), [['Training tags', '2'], ['Training', '2']]);
  type('dim');
  const esc = new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true });
  find.dispatchEvent(esc);
  await settled();
  deepEqual([find.value, esc.defaultPrevented], ['', true], 'Esc clears it first');
  panel.querySelector('.model-tags .model-copy-tag').click();
  await settled();
  deepEqual(copied, ['moon'], 'a tag copies its words, not its count');
  equal(panel.querySelector('.model-tags .model-copy-tag').classList.contains('is-copied'), true);
});

test('Metadata: a file named as a pickle says so under what its header reads as, and under a header that couldn’t be read', async () => {
  const named = 'It is named as a pickle file: a tool that goes by its name may load it as one, and a pickle file can run code when it is loaded.';
  const unread = 'Its header couldn’t be read: the file may be damaged or cut short.';
  // What the tab says of a header: its facts and the lines under them, or the words that stand in for them.
  const shown = async (header) => {
    const { panel } = pageOf(reads({ other: (method, path) => (path.endsWith('/header') ? { header } : {}) }), { tab: 'metadata' });
    const said = () => [...panel.querySelectorAll('.model-metadata :is(.model-meta-fact, .model-meta-why, .model-none:first-child, .model-none:first-child > p)')]
      .filter((x) => !x.querySelector('p')).map((x) => x.textContent);
    await until(() => said().length && said()[0] !== 'Its header is being read…');
    return said();
  };
  deepEqual(await shown({ format: 'safetensors', tensors: 4, canRunCode: true, summary: {} }), ['Format safetensors', 'Tensors 4', 'Read as a LoRA for SDXL: nothing else says otherwise.', named]);
  deepEqual(await shown({ canRunCode: true }), [unread, named], 'not read: it has no format to show');
  deepEqual(await shown(null), [unread]);
});

test('a model removed says so without a read, with the way back to the list', async () => {
  const { app, api, panel } = pageOf(reads());
  await until(() => panel.querySelector('.model-name'));
  const asked = api.calls.length;
  app.emit('models.removed', { ids: [24] });
  equal(api.calls.length, asked, 'no read');
  equal(panel.querySelector('.empty-title').textContent, 'This model isn’t in the library any more');
  equal(panel.querySelector('.empty .button-main').textContent, 'Back to All models');
});

test('Back goes where the page was opened from, past its own tabs; opened by a link, to the Library route shown last', async () => {
  const { app, panel, view, nav } = pageOf(reads());
  await until(() => panel.querySelector('.model-name'));
  const back = panel.querySelector('.model-bar > .model-back');
  equal(back, panel.querySelector('.model-bar').firstElementChild, 'it leads the bar');
  equal(back.getAttribute('aria-label'), 'Back to All models', 'opened by a link: the Library');
  equal(back.hasAttribute('aria-keyshortcuts'), false, 'which Alt+← doesn’t step to');
  // Opened by a link, nothing of the app's is behind it.
  app.go('#/library/favourites', { replace: true });
  app.go('#/model/24', { replace: true });
  back.click();
  equal(format(app.stores.route.get()), '#/library/favourites', 'the Library route shown last, gone to');
  equal(nav.entries.length, 2);

  app.go('#/downloads', { replace: true });
  app.go('#/model/24');
  app.go('#/model/24/files');
  view.update(route('model', { id: 24, tab: 'files' }));
  equal(back.getAttribute('aria-label'), 'Back to Downloads');
  equal(back.hasAttribute('aria-keyshortcuts'), false, 'past its tabs, Alt+← steps through them first');
  back.click();
  await settled();
  equal(format(app.stores.route.get()), '#/downloads', 'stepped back past its tabs');
  deepEqual([nav.i, nav.entries.length], [1, 4], 'in the history, so Forward comes back here');
  app.go('#/model/24/versions');
  view.update(route('model', { id: 24, tab: 'versions' }));
  equal(back.getAttribute('aria-keyshortcuts'), 'Alt+ArrowLeft', 'one step back: Alt+← is Back');
});

test('a tab chosen takes its entry’s place in the history, so the browser’s Back leaves the page as Back does', async () => {
  const { app, panel, view, nav } = pageOf(reads());
  await until(() => panel.querySelector('.model-name'));
  app.go('#/library/kind/lora', { replace: true });
  app.go('#/model/24');
  view.update(route('model', { id: 24 }));
  const tab = (name) => [...panel.querySelectorAll('[role="tab"]')].find((t) => t.textContent.startsWith(name));
  tab('Files').click();
  view.update(app.stores.route.get());
  tab('Metadata').click();
  view.update(app.stores.route.get());
  equal(format(app.stores.route.get()), '#/model/24/metadata', 'the tab shown is in the address');
  deepEqual([nav.i, nav.entries.length], [1, 2], 'no entry of their own');
  const back = panel.querySelector('.model-back');
  equal(back.getAttribute('aria-keyshortcuts'), 'Alt+ArrowLeft', 'one step back: Alt+← is Back');
  equal(app.back(), true);
  await settled();
  equal(format(app.stores.route.get()), '#/library/kind/lora', 'the browser’s Back leaves the page');
});

test('the note is saved a moment after typing stops, one save at a time, never mid-word in an IME', async () => {
  const clock = fakeClock();
  let release = null;
  const saves = [];
  const { panel } = pageOf(reads({ other: (method, path, body) => {
    if (method === 'PATCH') {
      saves.push(body.note);
      return new Promise((r) => (release = () => r({ ...MODEL, note: body.note })));
    }
    return {};
  } }));
  await clock.advance(10);
  panel.querySelector('.model-note-words').click();
  const area = panel.querySelector('.model-note-field');
  equal(document.activeElement, area, 'a click edits it in place');
  const type = (text) => {
    area.value += text;
    area.dispatchEvent(new Event('input', { bubbles: true }));
  };
  type(' Too strong');
  await clock.advance(NOTE_MS - 100);
  deepEqual(saves, [], 'not while typing');
  type(' above 0.9.');
  await clock.advance(NOTE_MS);
  deepEqual(saves, ['Great at 0.7. Too strong above 0.9.']);
  type(' Yes.');
  await clock.advance(NOTE_MS);
  equal(saves.length, 1, 'the second waits for the first');
  release();
  await clock.advance(10);
  equal(saves.length, 2);
  equal(saves[1], 'Great at 0.7. Too strong above 0.9. Yes.');
  release();
  await clock.advance(10);
  // An IME's composition is waited for.
  area.dispatchEvent(new CompositionEvent('compositionstart'));
  type(' にほ');
  await clock.advance(NOTE_MS * 2);
  equal(saves.length, 2, 'not mid-composition');
  area.dispatchEvent(new CompositionEvent('compositionend'));
  await clock.advance(NOTE_MS);
  equal(saves.length, 3);
  release();
  await clock.advance(10);
});

test('the note’s words are a button: Space edits them, as Enter and a click do', async () => {
  const { panel } = pageOf(reads());
  await until(() => panel.querySelector('.model-note-words'));
  const words = panel.querySelector('.model-note-words');
  equal(words.getAttribute('role'), 'button');
  words.focus();
  const space = new KeyboardEvent('keydown', { key: ' ', bubbles: true, cancelable: true });
  words.dispatchEvent(space);
  equal(space.defaultPrevented, true, 'the page doesn’t scroll');
  equal(document.activeElement, panel.querySelector('.model-note-field'), 'Space edits the note');
});

test('the note’s field opened by the keys is brought into view, the draw having given it focus already', async () => {
  const { panel } = pageOf(reads());
  await until(() => panel.querySelector('.model-note-words'));
  const seen = [];
  const real = Element.prototype.scrollIntoView;
  Element.prototype.scrollIntoView = function (o) {
    seen.push([this, o?.block]);
  };
  atEnd(() => (Element.prototype.scrollIntoView = real));
  const words = panel.querySelector('.model-note-words');
  words.focus();
  words.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
  const field = panel.querySelector('.model-note-field');
  equal(document.activeElement, field);
  equal(seen.some(([el, block]) => el === field && block === 'nearest'), true, 'the field is scrolled to');
});

test('F2 on a model whose file is missing says why it can’t be renamed', async () => {
  const { panel, view, problems } = pageOf(reads({ model: { ...MODEL, state: 'missing' } }));
  await until(() => panel.querySelector('.model-name'));
  equal(view.keys.rename(), true, 'the key is answered');
  deepEqual(problems, ['Moonlit Forest can’t be renamed. Its file is missing.']);
  equal(panel.querySelector('.model-rename-input'), null);
});

test('a link in About opens only after the app’s own ask', async () => {
  const opened = [];
  const { panel } = pageOf(reads({ other: (method, path, body) => {
    if (path === '/api/app/open-external') opened.push(body.url);
    return {};
  } }));
  await until(() => panel.querySelector('.model-link'));
  const link = panel.querySelector('.model-link');
  equal(link.textContent, 'https://example.com/guide');
  link.click();
  await until(() => stageOpen());
  equal(document.querySelector('.stage .open-page-url').textContent, 'https://example.com/guide');
  document.querySelector('.stage .dialog-cancel').click();
  await settled();
  deepEqual(opened, [], 'nothing opened on Cancel');
  link.click();
  await until(() => stageOpen());
  document.querySelector('.stage .dialog-action').click();
  await until(() => opened.length === 1);
  deepEqual(opened, ['https://example.com/guide']);
});

test('off Windows the page opens the link itself, as the app may be on another computer', async () => {
  const asked = [];
  const tabs = [];
  const open = window.open;
  window.open = (...args) => tabs.push(args);
  atEnd(() => (window.open = open));
  const { panel, app } = pageOf(reads({ other: (method, path, body) => {
    if (path === '/api/app/open-external') asked.push(body.url);
    return {};
  } }));
  app.stores.info.set({ platform: 'linux/amd64' });
  await until(() => panel.querySelector('.model-link'));
  panel.querySelector('.model-link').click();
  await until(() => stageOpen());
  document.querySelector('.stage .dialog-action').click();
  await until(() => tabs.length === 1);
  deepEqual(tabs, [['https://example.com/guide', '_blank', 'noopener']]);
  deepEqual(asked, [], 'the app isn’t asked');
});

for (const [what, page] of [
  ['javascript:', 'javascript:window.pwned=1'],
  ['http:', 'http://192.168.1.1/cgi-bin/reboot?now=1'],
  ['ms-msdt:', 'ms-msdt:/id PCWDiagnostic'],
  ['data:', 'data:text/html,x'],
  ['https: with a user name', 'https://civitai.com@example.net/models/1'],
]) {
  test(`off Windows a model’s page that isn’t plain https:// (${what}) is never handed to the browser`, async () => {
    const tabs = [];
    const open = window.open;
    window.open = (...args) => tabs.push(args);
    atEnd(() => (window.open = open));
    const { panel, app, problems } = pageOf(reads({ model: { ...MODEL, service: { page, about: '' } } }));
    app.stores.info.set({ platform: 'linux/amd64' });
    await until(() => panel.querySelector('.model-name'), 'the page');
    document.querySelector('.model-page-link').click();
    await until(() => stageOpen(), 'the ask');
    document.querySelector('.stage .dialog-action').click();
    await until(() => problems.length === 1, 'the refusal');
    deepEqual(problems, ['Only https:// links can be opened in the browser.']);
    deepEqual(tabs, []);
  });
}

test('a link in About pressed with the wheel asks first, as a click does', async () => {
  const { panel } = pageOf(reads());
  await until(() => panel.querySelector('.model-link'));
  const press = new MouseEvent('auxclick', { button: 1, bubbles: true, cancelable: true });
  panel.querySelector('.model-link').dispatchEvent(press);
  equal(press.defaultPrevented, true, 'the browser opens no tab of its own');
  await until(() => stageOpen());
  equal(document.querySelector('.stage .open-page-url').textContent, 'https://example.com/guide');
  document.querySelector('.stage .dialog-cancel').click();
});

test('a link in About pressed with the right button is left to the browser', async () => {
  const { panel } = pageOf(reads());
  await until(() => panel.querySelector('.model-link'));
  const press = new MouseEvent('auxclick', { button: 2, bubbles: true, cancelable: true });
  panel.querySelector('.model-link').dispatchEvent(press);
  equal(press.defaultPrevented, false);
  await settled();
  equal(stageOpen(), false, 'nothing is asked');
});

test('the star shows before the server answers, and goes back if it refuses', async () => {
  let refuse;
  const { panel, problems } = pageOf(reads({ other: (method, path) => {
    if (path === '/api/collections/1/add') return new Promise((_, no) => (refuse = () => no(new Error('The database is busy.'))));
    return {};
  } }));
  await until(() => panel.querySelector('.model-name'));
  await settled();
  const star = panel.querySelector('.panel-bar [aria-pressed]');
  equal(star.querySelector('.is-popping'), null, 'a star drawn with the page stays still');
  star.click();
  equal(star.getAttribute('aria-pressed'), 'true', 'at once');
  equal(star.getAttribute('aria-label'), 'Remove from Favourites');
  equal(Boolean(star.querySelector('.icon-starOn.is-popping')), true, 'put in Favourites, it pops');
  await until(() => refuse);
  refuse();
  await until(() => star.getAttribute('aria-pressed') === 'false');
  deepEqual(problems, ['The database is busy.']);
});

test('the tiles’ pictures are freed when the page goes, and none is made after', async () => {
  const made = new Set();
  const create = URL.createObjectURL;
  const revoke = URL.revokeObjectURL;
  URL.createObjectURL = (b) => {
    const u = create.call(URL, b);
    made.add(u);
    return u;
  };
  URL.revokeObjectURL = (u) => {
    made.delete(u);
    revoke.call(URL, u);
  };
  atEnd(() => {
    URL.createObjectURL = create;
    URL.revokeObjectURL = revoke;
  });
  let hold = null;
  const items = [0, 1, 2].map((i) => ({ index: i, from: 'beside', type: 'image', ready: true, cover: false }));
  const { panel, view } = pageOf(reads({
    pictures: { items, fetch: false },
    blob: (path) => (path.endsWith('/2') ? new Promise((r) => (hold = () => r(new Blob(['x'], { type: 'image/png' })))) : new Blob(['x'], { type: 'image/png' })),
  }));
  await until(() => panel.querySelectorAll('.model-overview .model-tile img').length === 2, 'two of three come');
  equal(made.size >= 2, true);
  view.unmount();
  equal(made.size, 0, 'all freed as the page goes');
  hold();
  await settled();
  await settled();
  equal(made.size, 0, 'one that arrives after makes none');
});

test('a read of the pictures sent before the samples’ answer doesn’t put back what it held', async () => {
  const clock = fakeClock();
  const sample = { index: 0, key: 's0', from: 'sample', type: 'image', ready: false, cover: false };
  const waiting = { items: [sample], fetch: true };
  let gets = 0;
  let heldGet = null;
  let heldFetch = null;
  const { panel } = pageOf((method, path, body) => {
    if (method === 'GET' && path === '/api/models/24/pictures') return ++gets === 1 ? waiting : new Promise((r) => (heldGet = () => r(waiting)));
    if (path === '/api/models/24/pictures/fetch') return new Promise((r) => (heldFetch = () => r({ items: [{ ...sample, ready: true }], fetch: false })));
    return reads()(method, path, body);
  });
  await clock.advance(10);
  await until(() => heldFetch, 'the samples asked for');
  await clock.advance(SAMPLES_MS);
  await until(() => heldGet, 'the pictures read again while they come');
  heldFetch();
  await until(() => panel.querySelector('.model-top img'), 'the sample shown, first and large');
  heldGet();
  await clock.advance(10);
  equal(panel.querySelectorAll('.model-overview .model-tile img').length, 1, 'the older read is dropped');
  equal(panel.querySelectorAll('.model-overview .is-blank').length, 0);
});

test('a picture fetched by a number that was another’s by then is asked for again by its own', async () => {
  // The server's order: A, B, C; then C shown first: C, A, B.
  let order = ['A', 'B', 'C'];
  const answers = [];
  const api = { blob: (path) => new Promise((r) => answers.push(() => r(new Blob([order[Number(path.split('/').pop())]], { type: 'image/png' })))) };
  const shown = new Map();
  const keeper = createPictureKeeper(api, { arrived: (key, url) => shown.set(key, url) });
  keeper.show(5);
  const C = { id: 'c', index: 2, ready: true };
  keeper.urlOf(C);
  await until(() => answers.length === 1, 'C asked by its number');
  order = ['C', 'A', 'B']; // the server numbers them again
  answers.shift()(); // … and number 2's answer is B's picture
  await until(() => shown.has('c'), 'an answer');
  keeper.keep([{ id: 'c', index: 0, ready: true }, { id: 'a', index: 1, ready: true }, { id: 'b', index: 2, ready: true }]);
  await until(() => answers.length === 1, 'asked again by its number now');
  const first = shown.get('c');
  answers.shift()();
  await until(() => shown.get('c') !== first, 'its answer');
  equal(await (await fetch(keeper.urlOf(C))).text(), 'C', 'C’s own picture');
  // A tile that shows it as first fetched takes the new one.
  const root = h('div', null, h('button', { 'data-pic': 'c' }, h('img', { src: first })), h('button', { 'data-pic': 'c', class: 'is-blank' }));
  fill(root, 'c', shown.get('c'), 'image/png');
  deepEqual([...root.querySelectorAll('img')].map((i) => i.getAttribute('src')), [shown.get('c'), shown.get('c')], 'every tile of it shows C');
  keeper.freeAll();
});

test('a covered picture isn’t fetched until a click uncovers it', async () => {
  const asked = [];
  const api = { blob: async (path) => (asked.push(path), new Blob(['x'], { type: 'image/png' })) };
  const keeper = createPictureKeeper(api);
  keeper.show(5);
  equal(keeper.urlOf({ index: 0, ready: false }), '', 'one not fetched yet isn’t asked for');
  keeper.urlOf({ index: 1, ready: true });
  keeper.urlOf({ index: 1, ready: true });
  await settled();
  deepEqual(asked, ['/api/models/5/pictures/1'], 'asked once');
  equal(keeper.held, 1);
  keeper.show(6);
  equal(keeper.held, 0, 'another model’s are let go');
});

test('a covered picture uncovers on a click and opens large on the next; what is read can be selected', async () => {
  const items = [{ index: 0, from: 'sample', type: 'image', ready: true, cover: true }];
  const { panel } = pageOf(reads({ pictures: { items, fetch: true } }));
  await until(() => panel.querySelector('.model-top .model-tile'));
  const tile = () => panel.querySelector('.model-top .model-tile');
  equal(tile().classList.contains('is-covered'), true);
  equal(tile().textContent, 'Show', 'one word on the tile');
  equal(tile().getAttribute('aria-label'), 'Covered picture 1 of 1, click to show');
  tile().click();
  await until(() => tile().querySelector('img'), 'fetched once uncovered');
  equal(stageOpen(), false, 'the first click only uncovers');
  tile().click();
  await until(() => stageOpen());
  document.querySelector('.stage .picture-large').dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
  await until(() => !stageOpen());
  for (const sel of ['.model-name', '.model-reading-text', '.model-props']) {
    equal(getComputedStyle(panel.querySelector(sel)).userSelect, 'text', `${sel} can be selected`);
  }
});

test('the Overview shows the first picture large beside the name, the rest after it eight to a line', async () => {
  const items = Array.from({ length: 11 }, (_, i) => ({ index: i, id: `sample:${i}`, from: 'sample', type: 'image', ready: true, cover: false }));
  const { panel } = pageOf(reads({ pictures: { items, fetch: false } }));
  await until(() => panel.querySelector('.model-top'));
  const top = panel.querySelector('.model-top');
  equal(top.querySelector(':scope > .model-tile').getAttribute('aria-label'), 'Picture 1 of 11');
  equal(Boolean(top.querySelector('.model-top-words .model-name')), true, 'its name beside it');
  const strip = [...panel.querySelectorAll('.model-strip > .model-tile')];
  equal(strip.length, 8);
  equal(strip[0].getAttribute('aria-label'), 'Picture 2 of 11');
  equal(strip[7].textContent, '+3', 'the eighth says how many more');
});

test('an Overview with no pictures has its name at the top and no strip', async () => {
  const { panel } = pageOf(reads({ pictures: { items: [], fetch: false } }));
  await until(() => panel.querySelector('.model-name'));
  await settled();
  equal(panel.querySelector('.model-top'), null);
  equal(panel.querySelector('.model-strip'), null);
});

test('Show first on a picture large sends which it is, and the pictures in their new order keep it shown', async () => {
  const a = { index: 0, id: 'beside:.preview.png', from: 'beside', type: 'image', ready: true, cover: false };
  const b = { index: 1, id: 'output:o1', key: 'o1', from: 'output', type: 'image', ready: true, cover: false };
  const sent = [];
  const { panel } = pageOf(reads({
    pictures: { items: [a, b], fetch: false, lead: '' },
    other: (method, path, body) => {
      if (path !== '/api/models/24/lead') return {};
      sent.push([method, body]);
      return { items: [{ ...b, index: 0, lead: true }, { ...a, index: 1 }], fetch: false, lead: b.id };
    },
  }));
  await until(() => panel.querySelector('.model-strip .model-tile'));
  panel.querySelector('.model-strip .model-tile').click();
  await until(() => stageOpen());
  const large = document.querySelector('.stage .picture-large');
  equal(large.querySelector('.picture-large-count').textContent, '2 of 2');
  large.querySelector('.picture-large-lead').click();
  await until(() => large.querySelector('.picture-large-lead').getAttribute('aria-pressed') === 'true', 'Shown first');
  deepEqual(sent, [['PUT', { id: 'output:o1' }]]);
  equal(large.querySelector('.picture-large-count').textContent, '1 of 2', 'still on it, now first');
  equal(panel.querySelector('.model-top > .model-tile').dataset.pic, b.id, 'first on the Overview');
  large.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
  await until(() => !stageOpen());
});

test('a tile’s picture asked for by a number its pictures no longer give it is asked again by its new one', async () => {
  const held = new Map();
  const api = { blob: (path) => new Promise((r) => held.set(path, () => r(new Blob([path], { type: 'image/png' })))) };
  const came = new Map();
  const keeper = createPictureKeeper(api, { arrived: (key, url) => came.set(key, url) });
  keeper.show(5);
  const own = (i, n) => ({ index: n, id: `output:o${i}`, key: `o${i}-1`, from: 'output', ready: true });
  const before = [own(1, 0), own(2, 1)];
  keeper.keep(before);
  for (const p of before) keeper.urlOf(p);
  await settled();
  deepEqual([...held.keys()], ['/api/models/5/pictures/0', '/api/models/5/pictures/1']);
  // A newer picture of the person's own comes first: each moves along one.
  keeper.keep([own(3, 0), own(1, 1), own(2, 2)]);
  held.get('/api/models/5/pictures/0')();
  held.get('/api/models/5/pictures/1')();
  await settled();
  await settled();
  equal(came.size, 0, 'what came by the old numbers isn’t kept');
  await until(() => held.has('/api/models/5/pictures/2'), 'asked again by the new numbers');
  held.get('/api/models/5/pictures/1')();
  held.get('/api/models/5/pictures/2')();
  await until(() => came.size === 2);
  equal(await (await fetch(came.get('output:o1'))).text(), '/api/models/5/pictures/1');
  equal(await (await fetch(came.get('output:o2'))).text(), '/api/models/5/pictures/2');
  keeper.freeAll();
});

test('words typed in the note while a save is on its way are saved once the page has gone to another model, for the model they were typed on', async () => {
  const clock = fakeClock();
  let release = null;
  const saves = [];
  const base = reads();
  const { panel, view } = pageOf((method, path, body) => {
    if (method === 'PATCH') {
      saves.push([path, body.note]);
      return new Promise((r) => (release = () => r({ ...MODEL, note: body.note })));
    }
    if (method === 'GET' && path === '/api/models/25') return { ...MODEL, id: 25, name: 'Dusk Lines', note: '' };
    return base(method, path, body);
  });
  await clock.advance(10);
  panel.querySelector('.model-note-words').click();
  const area = panel.querySelector('.model-note-field');
  const type = (text) => {
    area.value += text;
    area.dispatchEvent(new Event('input', { bubbles: true }));
  };
  type(' Too strong');
  await clock.advance(NOTE_MS);
  deepEqual(saves, [[`/api/models/${MODEL.id}`, 'Great at 0.7. Too strong']]);
  // More is typed while that save is on its way, and the page goes on.
  type(' above 0.9.');
  view.update(route('model', { id: 25, tab: 'overview' }));
  await clock.advance(10);
  equal(saves.length, 1, 'the rest waits for the save on its way');
  release();
  await clock.advance(10);
  deepEqual(saves[1], [`/api/models/${MODEL.id}`, 'Great at 0.7. Too strong above 0.9.'], 'then is saved, for the model it was typed on');
  release();
  await clock.advance(10);
  equal(saves.length, 2);
});
