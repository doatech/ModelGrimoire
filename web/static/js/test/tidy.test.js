// Tidy up (places/tidy): its words, its picks and how a list is read in
// groups, Updates' rows, Storage's parts, the plan pane, and a planned
// list's picks, plan and Apply over a fake API: a stale plan is made again
// and says what it lost, an answer to earlier picks is dropped, Apply is
// sent once, Shift over rows not read reads them.

import { h } from '../core/dom.js';
import { createJobsKeeper } from '../core/insync.js';
import { createStore } from '../core/store.js';
import { route } from '../frame/routes.js';
import { checkWords, kindTab, mountUnidentified, tabKind, updateRows, updateTabs } from '../places/tidy/direct.js';
import { createGroups } from '../places/tidy/groups.js';
import { createPicks, readAll } from '../places/tidy/picks.js';
import { createPlanPane, stepState } from '../places/tidy/plan.js';
import { createRules } from '../places/tidy/rules.js';
import { drawPickRow, drawUnidentifiedRow, drawUpdateRow } from '../places/tidy/rows.js';
import { mountList } from '../places/tidy/list.js';
import { tidyPlace } from '../places/tidy/tidy.js';
import { createStorage, drivesOf, storageParts, storageWords } from '../places/tidy/storage.js';
import {
  barWords, costFacts, driveFacts, driveSentence, emptyWords, freesWords, groupsOf, itemLine, lostWords, menuOrder, placeWords, planBarWords, plural, ruleDays, ruleLine, ruleOn, RULES, summaryWords, LEFTOVER_DAYS,
  share, sideCount, stepSaid, storageShares, tabsOf, unidentifiedLine, updateLine, whyWords,
} from '../places/tidy/words.js';
import { fakeApi, refuse, settled } from './fakeapi.js';
import { atEnd, deepEqual, equal, test, until } from './runner.js';
import { testStage } from './stage.helpers.js';

const GB = 1024 ** 3;
const MB = 1024 ** 2;
const KB = 1024;

// item is a Tidy up item as the server lists it.
const item = (id, extra = {}) => ({
  id, kind: 'space', reason: 'duplicate', name: `m${id}.safetensors`, folder: { root: 'r1', path: 'loras' }, place: 'loras',
  why: 'An exact duplicate.', note: '', fixes: ['link', 'delete', 'keep'], frees: 100 * MB, safe: true, time: null, ...extra,
});

test('the sidebar says what each list holds: Free up space its bytes, the others a count, nothing for none', () => {
  equal(sideCount({ kind: 'space', count: 7, size: 13.9 * GB }), '13.9 GB');
  equal(sideCount({ kind: 'updates', count: 4, size: 0 }), '4');
  equal(sideCount({ kind: 'missing', count: 0, size: 0 }), null);
  equal(sideCount(undefined), null);
});

test('All groups a list by its reasons, leaving out those shown apart; a reason’s tab is its own group', () => {
  const c = { kind: 'space', count: 7, size: 0, reasons: [
    { reason: 'duplicate', count: 3, size: 0 }, { reason: 'fp32', count: 2, size: 0 }, { reason: 'older', count: 0, size: 0 },
    { reason: 'unidentified', count: 9, size: 0 }, { reason: 'unused', count: 4, size: 0 }] };
  deepEqual(groupsOf(c, ''), [{ reason: 'duplicate', count: 3 }, { reason: 'fp32', count: 2 }]);
  deepEqual(groupsOf(c, 'unidentified'), [{ reason: 'unidentified', count: 9 }]);
  deepEqual(tabsOf(c, '').map((t) => `${t.label} ${t.count}`), ['All 7', 'Duplicates 3', 'Full-precision copies 2', 'Large unidentified 9', 'Unused 4']);
  deepEqual(tabsOf(c, 'older').map((t) => t.id), ['', 'duplicate', 'fp32', 'older', 'unidentified', 'unused'], 'the tab shown stays though empty');
  deepEqual(tabsOf(c, 'linked').map((t) => t.id).at(-1), 'linked', 'and though the list doesn’t count it');
  const one = { kind: 'missing', count: 1, size: 0, reasons: [{ reason: 'lost', count: 1, size: 0 }] };
  deepEqual(tabsOf(one, ''), [], 'one reason: no tabs, as its tab would be All again');
  deepEqual(tabsOf(one, 'lost').map((t) => `${t.label} ${t.count}`), ['All 1', 'Source unknown 1'], 'on its tab, the tabs stay');
  // On the other lists a reason isn't apart.
  deepEqual(groupsOf({ kind: 'unidentified', reasons: [{ reason: 'unidentified', count: 2 }] }, ''), [{ reason: 'unidentified', count: 2 }]);
});

test('Ignore comes before Delete in a fix menu, never after it', () => {
  deepEqual(menuOrder(['link', 'delete', 'keep']), ['link', 'keep', 'delete']);
  deepEqual(menuOrder(['delete', 'keep']), ['keep', 'delete']);
  deepEqual(menuOrder(['identify', 'keep']), ['identify', 'keep']);
  deepEqual(menuOrder(['update', 'skip']), ['update', 'skip']);
});

test('a rule says what it does and when in its tooltip; on, when it last ran or first will; off, nothing', () => {
  const [updates, identify, links, leftovers] = RULES;
  const now = new Date(2026, 11, 12, 15, 0).getTime();
  const ran = new Date(2026, 11, 12, 9, 10).toISOString();
  equal(updates.label, 'Check models for new versions');
  equal(leftovers.does(30), 'Sends leftovers older than 30 days to the Recycle Bin after each scan.');
  equal(leftovers.does(1), 'Sends leftovers older than 1 day to the Recycle Bin after each scan.');
  equal(links.does(), 'After each scan, duplicates on one drive share one copy.');
  equal(ruleLine(links, { on: false, ran }), '', 'off: nothing said');
  equal(ruleLine(updates, { on: false }), '');
  equal(ruleLine(identify, { on: false, unchecked: 35 }), '');
  equal(ruleLine(updates, { on: true, ran, now }), 'Last checked today at 09:10');
  equal(ruleLine(updates, { on: true, ran: null }), 'First checks a minute after the app starts');
  equal(ruleLine(links, { on: true, ran, now }), 'Last ran today at 09:10');
  equal(ruleLine(leftovers, { on: true, ran: null }), 'Runs after the next scan');
  equal(ruleLine(identify, { on: true, unchecked: 1 }), '1 file left to look up');
  equal(ruleLine(identify, { on: true, unchecked: 0 }), 'Every file is looked up');
  equal(ruleLine(identify, { on: true, unchecked: null }), '', 'the counts not read yet: nothing said');
});

test('Remove old leftovers is on for a number of days, and switching it on sets 30', () => {
  equal(ruleOn({ leftoverDays: 0 }, 'leftoverDays'), false);
  equal(ruleOn({ leftoverDays: 7 }, 'leftoverDays'), true);
  equal(ruleOn({ identifyNew: true }, 'identifyNew'), true);
  equal(ruleOn(undefined, 'hardLinkDupes'), false);
  equal(ruleDays({ leftoverDays: 7 }), 7);
  equal(ruleDays({ leftoverDays: 0 }), LEFTOVER_DAYS);
  equal(LEFTOVER_DAYS, 30);
});

test('a step says what it does, then the checks of its own; the foot what the plan frees and costs, a fact a line', () => {
  const del = { op: 'delete', files: [{ name: 'a.safetensors', does: 'trash' }, { name: 'a.preview.png', does: 'trash' }],
    checks: [{ check: 'unused', text: 'No download is writing to it.' }, { check: 'kept', text: 'Its fp16 copy stays.' }] };
  equal(stepSaid(del), 'Goes to the Recycle Bin with the file beside it. Its fp16 copy stays.');
  equal(stepSaid({ op: 'link', to: 'Main › loras / SDXL/a.safetensors', files: [{ does: 'link' }], checks: [] }), 'Becomes another name for the copy kept in Main › loras / SDXL.');
  equal(stepSaid({ op: 'keep', files: [], checks: [] }), 'Stays as it is and is no longer listed.');
  equal(stepSaid({ op: 'link', files: [{ does: 'link' }], checks: [{ check: 'same-hash', text: 'Both files are identical (checked again just before linking).' }] }),
    'Becomes another name for the copy kept.', 'a check every link relies on isn’t said on each');
  deepEqual(costFacts({ steps: [del, { op: 'link', files: [{ does: 'link' }] }] }), [{ icon: 'trash', words: '2 to the Recycle Bin' }, { icon: 'link', words: '1 hard link' }]);
  deepEqual(costFacts({ steps: [{ op: 'keep', files: [] }] }), [{ icon: '', words: '1 step' }]);
  equal(freesWords(11.4 * GB), 'Frees 11.4 GB');
  equal(freesWords(-2 * GB), 'Takes 2 GB', 'separating takes the space again');
  equal(freesWords(0), '');
  equal(whyWords('it is no longer on the list'), 'It is no longer on the list.');
});

test('a plan made again names what it lost against the one shown, and why', () => {
  const before = { steps: [{ kind: 'space', id: 1, name: 'a' }, { kind: 'space', id: 2, name: 'b' }, { kind: 'space', id: 3, name: 'c' }] };
  const after = { steps: [{ kind: 'space', id: 1, name: 'a' }], refused: [{ kind: 'space', id: 2, name: 'b', why: 'its fp16 copy is gone' }, { kind: 'space', id: 3, name: '', why: 'it is no longer on the list' }] };
  equal(lostWords(before, after), 'b can’t be in it now: its fp16 copy is gone; c is no longer on the list');
  equal(lostWords(before, before), '');
});

test('a row says where its item is: after its library folder’s label where there are several', () => {
  const roots = [{ id: 'r1', label: 'ComfyUI', main: true }, { id: 'r2', label: 'Forge', main: false }];
  equal(placeWords({ root: 'r1', path: 'loras/SDXL' }, 'ComfyUI/loras/SDXL', roots), 'ComfyUI › loras / SDXL', 'the main one named too, as Formats has it');
  equal(placeWords({ root: 'r2', path: 'Lora' }, 'Forge/Lora', roots), 'Forge › Lora');
  equal(placeWords(null, 'records/x.json', roots), 'records/x.json', 'outside the library folders, the server’s place');
  equal(placeWords({ root: 'gone', path: 'loras/SDXL' }, 'loras / SDXL', roots), 'loras / SDXL', 'a server’s place, spaced already, stays as it is');
  deepEqual(unidentifiedLine({ reason: 'pages', pages: [{}, {}, {}], folder: { root: 'r1', path: 'loras' } }, roots),
    ['3 pages have a model with this name', { words: 'ComfyUI › loras', icon: 'folder' }], 'facts of their own, the place after the folder’s icon');
  deepEqual(unidentifiedLine({ reason: 'unchecked', folder: { root: 'r1', path: 'vae' } }, roots), [{ words: 'ComfyUI › vae', icon: 'folder' }], 'its kind is its tile’s shape');
  deepEqual(itemLine({ why: 'Copy of a.safetensors in vae.', folder: { root: 'r1', path: 'vae/SDXL' } }, roots),
    ['Copy of a.safetensors in vae', { words: 'ComfyUI › vae / SDXL', icon: 'folder' }]);
  deepEqual(updateLine({ model: { used: 0 }, folder: { root: 'r1', path: 'loras' } }, roots), [{ words: 'ComfyUI › loras', icon: 'folder' }], 'no use, no fact');
});

test('the bar says when the last scan was, or on a reason’s tab what it could free; an empty list adds only the scan', () => {
  const now = new Date(2026, 11, 12, 15, 0).getTime();
  const scan = new Date(2026, 11, 12, 14, 9).toISOString();
  equal(barWords('space', { scan, now }), 'Last scan today at 14:09');
  equal(barWords('unidentified', { scan, now }), 'Last scan today at 14:09');
  equal(barWords('space'), '', 'no scan known: nothing said');
  equal(barWords('updates', { lastCheck: new Date(2026, 11, 12, 9, 10).toISOString(), now }), 'Checked today at 09:10');
  equal(barWords('updates'), '', 'never checked: its Empty says so');
  deepEqual(summaryWords({ kind: 'space', count: 7, size: 13.9 * GB }), { figure: '13.9 GB', words: 'could be freed, in 7 items' });
  deepEqual(summaryWords({ kind: 'space', count: 1, size: 120 * KB }, 'duplicate'), { figure: '120 KB', words: 'could be freed, in 1 item' });
  deepEqual(summaryWords({ kind: 'space', count: 2, size: 120 * KB }, 'linked'), {}, 'separating frees nothing');
  deepEqual(summaryWords({ kind: 'missing', count: 1, size: 0 }), {}, 'nothing to free there');
  equal(emptyWords('updates', { checkable: 0 }).title, 'No model can be checked');
  equal(emptyWords('updates', { checkable: 91 }).title, 'All 91 models are up to date');
  deepEqual(emptyWords('updates', { checkable: 19, never: true }),
    { title: 'Not checked yet', words: 'Asks Civitai and Hugging Face whether 19 models have newer versions.', mark: 'arrowDown' }, 'never checked: what checking does');
  equal(emptyWords('updates', { checkable: 1, never: true }).words, 'Asks Civitai and Hugging Face whether 1 model has a newer version.');
  deepEqual(emptyWords('space', { scan, now }), { title: 'Nothing to free up', words: 'The last scan was today at 14:09.', mark: 'check' });
  deepEqual(emptyWords('leftovers', {}), { title: 'No leftovers', words: '', mark: 'check' }, 'nothing to do: a tick, never the +');
  equal(plural('LoRA'), 'LoRAs');
  equal(plural('Other'), 'Other');
});

test('picks keep the fix chosen by hand, also after the pick is dropped and made again', () => {
  const p = createPicks();
  const it = item(1);
  p.pick(it);
  equal(p.fix(1), 'link', 'the suggested fix');
  p.pick(it, 'delete');
  equal(p.fix(1), 'delete');
  p.toggle(it);
  equal(p.has(1), false);
  equal(p.fixOf(it), 'delete', 'the row still shows the fix chosen');
  p.toggle(it);
  equal(p.fix(1), 'delete', 'picked again with the fix chosen');
  deepEqual(p.items('space'), [{ kind: 'space', id: 1, fix: 'delete', reason: 'duplicate' }]);
  p.forget(1);
  equal(p.fixOf(it), 'link', 'forgotten: the suggested fix again');
});

test('a pick is of the reason of the row it was made on, and a fix chosen on another of its rows takes that row’s', () => {
  const p = createPicks();
  p.pick(item(1));
  const marked = item(1, { reason: 'marked', fixes: ['delete', 'keep'] });
  equal(p.has(marked.id), true, 'one pick, whichever row shows it');
  deepEqual(p.items('space'), [{ kind: 'space', id: 1, fix: 'link', reason: 'duplicate' }], 'the row it was made on');
  p.pick(marked, 'delete');
  deepEqual(p.items('space'), [{ kind: 'space', id: 1, fix: 'delete', reason: 'marked' }], 'the row the fix was chosen on');
  p.clear();
  p.pick({ id: 2, name: 'x.part', fixes: ['delete', 'keep'], frees: 1 });
  deepEqual(p.items('leftovers'), [{ kind: 'leftovers', id: 2, fix: 'delete' }], 'a row with no reason names none');
});

test('a list read whole is read page by page, up to what a plan takes', async () => {
  const all = Array.from({ length: 2300 }, (_, i) => item(i + 1));
  const api = fakeApi((m, path) => {
    const u = new URL(path, 'http://x');
    const offset = Number(u.searchParams.get('offset'));
    const limit = Number(u.searchParams.get('limit'));
    return { total: all.length, offset, items: all.slice(offset, offset + limit) };
  });
  const got = await readAll(api, 'space', '');
  equal(got.length, 2300);
  deepEqual(api.calls.map((c) => new URL(c.path, 'http://x').searchParams.get('offset')), ['0', '1000', '2000']);
  const some = await readAll(api, 'space', 'duplicate', 10, 19);
  deepEqual(some.map((x) => x.id), Array.from({ length: 10 }, (_, i) => i + 11), 'rows 10 to 19 alone');
});

test('a list in groups: a head per reason, its rows from its own reads, its size from its count until read', async () => {
  const answers = [];
  const groups = createGroups({ read: (kind, reason, offset, limit) => new Promise((resolve) => answers.push({ kind, reason, offset, limit, resolve })) });
  atEnd(() => groups.destroy());
  groups.set('space', [{ reason: 'duplicate', count: 2 }, { reason: 'fp32', count: 1 }]);
  equal(groups.total, 5, 'two heads and three rows, before any read');
  equal(groups.isHead(0), true);
  equal(groups.isHead(3), true);
  equal(groups.at(1), undefined, 'not read yet');
  deepEqual(answers.map((a) => `${a.reason}@${a.offset}`), ['duplicate@0', 'fp32@0']);
  answers[0].resolve({ data: { total: 3, offset: 0, items: [item(1), item(2), item(3)] }, seq: 1 });
  answers[1].resolve({ data: { total: 1, offset: 0, items: [item(4, { reason: 'fp32' })] }, seq: 1 });
  await settled();
  await settled();
  equal(groups.total, 6, 'the duplicates’ read said 3');
  deepEqual([1, 2, 3, 5].map((i) => groups.at(i).id), [1, 2, 3, 4]);
  deepEqual(groups.at(4), { head: true, reason: 'fp32', count: 1 });
  deepEqual(groups.placeOf(5), { reason: 'fp32', at: 0 });
  equal(groups.indexOf(4), 5);
  // A group that holds none has no head.
  groups.set('space', [{ reason: 'duplicate', count: 3 }, { reason: 'older', count: 0 }]);
  answers.at(-1).resolve({ data: { total: 0, offset: 0, items: [] }, seq: 2 });
  await settled();
  await settled();
  equal(groups.total, 4);
});

test('Updates lists the newer versions, then what can’t be checked; the check names how many it asks about', () => {
  const items = [
    item(1, { kind: 'updates', reason: 'update', newer: 'v1.3', model: { kind: 'lora' } }),
    item(2, { kind: 'updates', reason: 'update', newer: 'v2', model: { kind: 'checkpoint' } }),
    item(3, { kind: 'updates', reason: 'gone', model: { kind: 'lora' } }),
  ];
  const rows = updateRows(items, '');
  deepEqual(rows.map((r) => (r.head ? `head ${r.reason} ${r.count}` : r.id)), ['head update 2', 1, 2, 'head gone 1', 3], 'the unidentified are Unidentified’s, not said here');
  deepEqual(updateRows(items, 'lora').map((r) => (r.head ? r.reason : r.id)), ['update', 1, 'gone', 3], 'a kind’s tab');
  equal(checkWords(19), 'Check 19 models');
  equal(checkWords(1), 'Check 1 model');
  equal(checkWords(null), 'Check now', 'not known yet');
  deepEqual(updateTabs(items, (k) => ({ lora: 'LoRAs', checkpoint: 'Checkpoints' })[k]).map((t) => `${t.label} ${t.count}`), ['All 2', 'LoRAs 1', 'Checkpoints 1']);
  equal(tabKind(kindTab('text_encoder')), 'text_encoder', 'a kind survives its route');
});

test('Storage names its parts largest first, kinds and folders opening the Library, and says the shares in words', () => {
  const where = {
    total: { count: 214, size: 100 * GB },
    kinds: [{ kind: 'lora', count: 162, size: 12 * GB }, { kind: 'checkpoint', count: 18, size: 71 * GB }],
    bases: [{ base: '', count: 3, size: GB }, { base: 'SDXL', count: 9, size: 9 * GB }],
    folders: [{ folder: { root: 'r1', path: 'loras' }, place: 'loras', count: 9, size: 9 * GB }],
    rest: { count: 2, size: GB },
    largest: [],
  };
  const parts = storageParts(where, '', { kindLabel: (k) => ({ lora: 'LoRAs', checkpoint: 'Checkpoints' })[k] });
  deepEqual(parts.map((p) => p.label), ['Checkpoints', 'LoRAs']);
  deepEqual(parts[0].route, route('library', { item: 'kind', tab: 'checkpoint' }));
  deepEqual(storageParts(where, 'base').map((p) => p.label), ['SDXL', 'No base model']);
  deepEqual(storageParts(where, 'folder', { roots: [{ id: 'r1', main: true, label: 'Main' }] }).map((p) => p.label), ['loras', 'The other folders']);
  equal(storageShares([{ label: 'Checkpoints', size: 71 }, { label: 'LoRAs', size: 12 }, { label: 'ControlNets', size: 7 }, { label: 'VAEs', size: 10 }], 100),
    'Checkpoints take 71 percent of the library, LoRAs 12, ControlNets 7, the rest 10');
  equal(share(1, 1000), 1, 'a part that holds anything shows');
  equal(storageWords(where), '214 models', 'their bytes and the free space are the drives’');
});

test('Storage has a bar for each drive the library is on: the library’s bytes there, the drive’s other files, free', () => {
  const space = [
    { root: 'r1', drive: 'D:', free: 400 * GB, total: 2000 * GB },
    { root: 'r2', drive: 'D:', free: 400 * GB, total: 2000 * GB },
    { root: 'r3', drive: '', free: 5 * GB, total: 50 * GB },
    { root: 'r4', drive: 'E:', free: null, total: null },
    { root: 'r5', drive: 'F:', free: 10 * GB, total: 100 * GB },
  ];
  const roots = [{ id: 'r1', label: 'Main' }, { id: 'r2', label: 'Forge' }, { id: 'r3', label: 'Share' }, { id: 'r4', label: 'Stick' }, { id: 'r5', label: 'Old' }];
  const where = { roots: [{ root: 'r1', size: 300 * GB }, { root: 'r2', size: 12 * GB }, { root: 'r5', size: 95 * GB }] };
  deepEqual(drivesOf(space, roots, where).map((d) => [d.name, d.library / GB, d.other / GB, d.free / GB, d.total / GB]), [
    ['D:', 312, 1288, 400, 2000], // two folders on one drive, their bytes together
    ['Share', 0, 45, 5, 50], // no letter: a drive of its own, named by its folder; no models there
    ['F:', 95, 0, 10, 100], // more than the drive holds (a link elsewhere): no other files, never below none
  ], 'a drive that can’t be read isn’t one');
  deepEqual(drivesOf(space, roots, null).map((d) => d.library), [0, 0, 0], 'Storage not read yet: no bytes of its own');
  const d = { name: 'D:', library: 312 * GB, other: 1100 * GB, free: 412 * GB, total: 1824 * GB };
  deepEqual(driveFacts(d), ['312 GB library', '1.07 TB other', '412 GB free']);
  equal(driveSentence(d), 'D: holds 312 GB of the library and 1.07 TB of other files, with 412 GB free of 1.78 TB');
});

test('the plan pane: nothing picked says so; a plan shows its steps and Apply; while it applies, the step in hand and Stop', () => {
  const ui = createPlanPane();
  document.body.append(ui.pane.el);
  atEnd(() => ui.pane.el.remove());
  ui.update({ state: 'idle' });
  equal(ui.pane.el.querySelector('.plan-note').textContent, 'Pick items to see what would change.');
  equal(ui.pane.el.querySelector('.plan-line').hidden, true, 'nothing picked: only that is said');
  equal(ui.apply.getAttribute('aria-disabled'), 'true');
  const plan = { confirm: 'c1', frees: 300 * MB, refused: [{ kind: 'space', id: 9, name: 'x', why: 'its copy is gone' }], steps: [
    { op: 'link', kind: 'space', id: 1, name: 'a', title: 'Link a', files: [{ name: 'a.safetensors', does: 'link' }], checks: [], frees: 200 * MB },
    { op: 'delete', kind: 'space', id: 2, name: 'b', title: 'Delete b', files: [{ name: 'b.safetensors', does: 'trash' }], checks: [], frees: 100 * MB },
  ] };
  ui.update({ state: 'ready', plan });
  equal(ui.apply.getAttribute('aria-disabled'), null, 'Apply can run');
  deepEqual([...ui.pane.el.querySelectorAll('.plan-op')].map((x) => x.textContent), ['Link', 'Delete']);
  equal(ui.pane.el.querySelector('.plan-frees-all').textContent, 'Frees 300 MB');
  equal(ui.pane.el.querySelector('.plan-line').hidden, false);
  equal(ui.pane.el.querySelector('.plan-line').textContent, 'Nothing changes until you apply it.');
  deepEqual([...ui.pane.el.querySelectorAll('.plan-label')].map((x) => x.textContent), ['Steps2', 'Not in the plan1'], 'each label a title and its count');
  deepEqual([...ui.pane.el.querySelectorAll('.plan-costs .plan-cost')].map((x) => x.textContent), ['1 to the Recycle Bin', '1 hard link']);
  equal(ui.pane.el.querySelector('.plan-cant-row').textContent, 'xIts copy is gone.', 'a pick that can’t be a step, with why');
  ui.update({ state: 'ready', plan, applying: { done: 1, total: 2, freed: 200 * MB } });
  deepEqual([0, 1].map((i) => stepState(i, { done: 1 })), ['done', 'now']);
  deepEqual([...ui.pane.el.querySelectorAll('.plan-step')].map((x) => x.className), ['plan-step is-done', 'plan-step is-now']);
  equal(ui.pane.el.querySelector('.plan-foot-busy').hidden, false);
  equal(ui.pane.el.querySelector('.plan-foot-busy .plan-frees-all').textContent, 'Step 2 of 2');
  equal(ui.pane.el.querySelector('.plan-foot-busy .plan-cost').textContent, '200 MB freed');
  equal(ui.pane.el.querySelector('.plan-line').hidden, true, 'applying: the locked list and the road say it');
  equal(ui.pane.el.querySelector('.plan-step.is-now .plan-said').textContent, 'Checking…');
});

// fakeTidyApp is the app a Tidy up list is given, over a fake API: its
// jobs kept as the frame keeps them, so a job's end is heard from its event
// or a load (end, readJobs).
function fakeTidyApp(handle) {
  const listeners = new Map();
  const app = {
    api: null,
    stores: { jobs: createStore([]), roots: createStore([{ id: 'r1', label: 'Main', main: true }]), settings: createStore(null), kinds: createStore([]) },
    on: (name, fn) => {
      if (!listeners.has(name)) listeners.set(name, new Set());
      listeners.get(name).add(fn);
      return () => listeners.get(name).delete(fn);
    },
    emit: (name, data) => [...(listeners.get(name) ?? [])].forEach((fn) => fn(data)),
    go: () => true,
    problems: [],
    problem(text) {
      this.problems.push(text);
    },
    done: () => {},
  };
  app.api = fakeApi(handle);
  const jobs = createJobsKeeper(app.stores.jobs);
  app.jobEnded = (id) => jobs.whenEnded(id);
  app.end = (j) => {
    jobs.upsert(j, 1);
    app.emit('job.done', j);
  };
  app.readJobs = (items) => {
    jobs.load(items);
    app.emit('loaded');
  };
  return app;
}

// A planned list over a fake API, in a panel in the page; setCounts
// changes what the list holds, as GET /api/tend read again does.
function mountSpace({ handle, tab = '' }) {
  testStage();
  const app = fakeTidyApp(handle);
  let counts = [{ kind: 'space', count: 3, size: 300 * MB, reasons: [{ reason: 'duplicate', count: 3, size: 300 * MB }] }];
  const heard = new Set();
  const panel = h('main', { class: 'panel' });
  panel.style.height = '600px';
  panel.style.width = '1200px';
  document.body.append(panel);
  const view = mountList(app, panel, route('tidy', { item: 'space', tab }), {
    counts: () => counts, readCounts: async () => {}, pics: { url: () => '', cover: true },
    onCounts: (fn) => {
      heard.add(fn);
      return () => heard.delete(fn);
    },
    roots: () => app.stores.roots.get(), kindLabel: (k) => k, scanTime: () => null, lastCheck: () => null,
    crumbs: () => [{ label: 'Free up space', icon: 'bars' }],
  });
  atEnd(() => {
    view.unmount();
    panel.remove();
  });
  return { app, panel, view, rows: () => [...panel.querySelectorAll('.tidy-row:not(.is-reading)')], setCounts(next) {
    counts = next;
    for (const fn of [...heard]) fn();
  } };
}

const windowOf = (items) => (path) => {
  const u = new URL(path, 'http://x');
  const offset = Number(u.searchParams.get('offset'));
  const limit = Number(u.searchParams.get('limit'));
  return { total: items.length, offset, items: items.slice(offset, offset + limit) };
};
const planOf = (picks) => ({
  steps: picks.map((p) => ({ op: p.fix, kind: p.kind, id: p.id, name: `m${p.id}.safetensors`, title: `${p.fix} m${p.id}`, files: [{ name: `m${p.id}.safetensors`, does: 'trash' }], checks: [], frees: 100 * MB })),
  refused: [], files: picks.length, frees: picks.length * 100 * MB, text: 'Plan', confirm: `c${picks.map((p) => p.id).join('-')}`,
});

test('a tab row with no tabs draws no band: its tools sit in the bar before its words, and go back with the tabs, focus kept', async () => {
  const t = mountSpace({ handle: (method, path) => (path.startsWith('/api/tend/space?') ? windowOf([item(1), item(2), item(3)])(path) : {}) });
  const bar = t.panel.querySelector('.panel-bar');
  const row = t.panel.querySelector('.panel-tabs');
  const safe = t.panel.querySelector('.tidy-safe');
  await until(() => t.rows().length === 3, 'the rows');
  equal(row.hidden, true, 'one reason: no tabs, no band');
  equal(safe.closest('.panel-bar'), bar, 'Pick the safe ones in the bar');
  equal(safe.closest('.panel-tools').nextElementSibling, bar.querySelector('.panel-bar-words'), 'before what the bar says');
  equal(safe.checkVisibility(), true);
  safe.focus();
  const two = [{ kind: 'space', count: 5, size: 500 * MB, reasons: [{ reason: 'duplicate', count: 3, size: 300 * MB }, { reason: 'fp32', count: 2, size: 200 * MB }] }];
  t.setCounts(two);
  await until(() => !row.hidden, 'two reasons: the tabs');
  equal(safe.closest('.panel-tabs'), row, 'back in the tab row');
  equal(document.activeElement, safe, 'focus stays on it');
  t.setCounts([{ kind: 'space', count: 3, size: 300 * MB, reasons: [{ reason: 'duplicate', count: 3, size: 300 * MB }] }]);
  await until(() => row.hidden, 'one reason again');
  equal(safe.closest('.panel-bar'), bar, 'in the bar again');
  equal(document.activeElement, safe, 'focus stays on it');
});

test('a stale plan isn’t applied: it is made again from the same picks and says what it lost', async () => {
  const items = [item(1), item(2), item(3)];
  let stale = true;
  const t = mountSpace({ handle: (method, path, body) => {
    if (path.startsWith('/api/tend/space?')) return windowOf(items)(path);
    if (path === '/api/tend/plan') {
      // After the library changed, m2 can't be a step.
      if (!stale) return { ...planOf(body.items.filter((x) => x.id !== 2)), refused: [{ kind: 'space', id: 2, name: 'm2.safetensors', why: 'its copy kept is gone' }] };
      return planOf(body.items);
    }
    if (path === '/api/tend/apply') {
      if (stale) {
        stale = false;
        throw refuse(409, 'stale', 'The plan changed.');
      }
      return { job: 7 };
    }
    throw new Error(`unexpected ${method} ${path}`);
  } });
  await until(() => t.rows().length === 3, 'the rows');
  t.rows()[0].click();
  t.rows()[1].click();
  await until(() => t.panel.querySelectorAll('.plan-step').length === 2, 'the plan of two');
  t.panel.querySelector('.plan-apply').click();
  await until(() => !t.panel.querySelector('.plan-updated').hidden, 'the plan made again');
  equal(t.panel.querySelector('.plan-updated').textContent, 'Updated: m2.safetensors can’t be in it now: its copy kept is gone.');
  equal(t.panel.querySelectorAll('.plan-step').length, 1);
  equal(t.app.api.calls.filter((c) => c.path === '/api/tend/apply').length, 1, 'the stale one sent once, nothing applied');
  // Applied now: one request, with the new plan's confirm.
  t.panel.querySelector('.plan-apply').click();
  t.panel.querySelector('.plan-apply').click();
  await until(() => t.panel.querySelector('.plan-foot-busy').hidden === false, 'applying');
  const applies = t.app.api.calls.filter((c) => c.path === '/api/tend/apply');
  equal(applies.length, 2, 'a second press while it was sent asks nothing');
  deepEqual(applies[1].body, { confirm: 'c1' });
  equal(t.rows()[0].querySelector('.row-box input').disabled, true, 'the list is locked while it applies');
  t.app.end({ id: 7, kind: 'apply', state: 'done' });
  await until(() => t.panel.querySelector('.plan-foot-busy').hidden, 'the end');
  equal(t.rows()[0].getAttribute('aria-selected'), 'false', 'the picks applied go');
  equal(t.rows()[1].getAttribute('aria-selected'), 'true', 'one it couldn’t take stays picked');
});

test('a fix remembered from one row of a model isn’t taken on another of its rows that doesn’t offer it', () => {
  const p = createPicks();
  const dup = item(1); // as a duplicate: link, delete, keep
  const marked = item(1, { reason: 'marked', fixes: ['delete', 'keep'], safe: false });
  p.pick(dup, dup.fixes[0]); // as Pick the safe ones does, or the row's menu
  p.toggle(dup);
  equal(p.fixOf(marked), 'delete', 'its other row shows its own suggested fix');
  p.toggle(marked);
  deepEqual(p.items('space'), [{ kind: 'space', id: 1, fix: 'delete', reason: 'marked' }], 'and is picked with it');
  p.toggle(marked);
  equal(p.fixOf(dup), 'link', 'the row that offers the fix remembered still shows it');
  p.pick(dup, 'keep');
  p.toggle(dup);
  p.toggle(marked);
  deepEqual(p.items('space'), [{ kind: 'space', id: 1, fix: 'keep', reason: 'marked' }], 'a fix both rows offer is remembered on either');
});

test('Pick the safe ones, then the same model picked on its other row: the plan is asked for a fix that row offers', async () => {
  const dup = item(1);
  const marked = item(1, { reason: 'marked', fixes: ['delete', 'keep'], safe: false });
  const t = mountSpace({ handle: (method, path, body) => {
    if (path.startsWith('/api/tend/space?')) {
      const reason = new URL(path, 'http://x').searchParams.get('reason');
      if (reason === 'duplicate' || reason === '') return windowOf([dup])(path);
      if (reason === 'marked') return windowOf([marked])(path);
      return { total: 0, offset: 0, items: [] };
    }
    if (path === '/api/tend/plan') return planOf(body.items);
    throw new Error(`unexpected ${method} ${path}`);
  } });
  t.setCounts([{ kind: 'space', count: 1, size: 100 * MB, reasons: [{ reason: 'duplicate', count: 1, size: 100 * MB }, { reason: 'marked', count: 1, size: 100 * MB }] }]);
  await until(() => t.rows().length === 2, 'the model under each of its reasons');
  const asked = () => t.app.api.calls.filter((c) => c.path === '/api/tend/plan');
  t.panel.querySelector('.tidy-safe').click();
  await until(() => asked().length === 1, 'the plan of the safe ones');
  deepEqual(asked().at(-1).body, { items: [{ kind: 'space', id: 1, fix: 'link', reason: 'duplicate' }] });
  t.rows()[0].click();
  await until(() => t.rows()[0].getAttribute('aria-selected') !== 'true', 'unpicked');
  const before = asked().length;
  t.rows()[1].click();
  await until(() => asked().length > before, 'the plan asked for again');
  deepEqual(asked().at(-1).body, { items: [{ kind: 'space', id: 1, fix: 'delete', reason: 'marked' }] });
});

test('a plan asked for again after the list was worked out names the reason each pick was made on', async () => {
  // m1 is picked as a duplicate; then its copy goes, and the list shows it as marked to remove alone.
  let reason = 'duplicate';
  const rowsOf = () => [item(1, reason === 'duplicate' ? {} : { reason, fixes: ['delete', 'keep'], safe: false })];
  const t = mountSpace({ handle: (method, path, body) => {
    if (path.startsWith('/api/tend/space?')) return new URL(path, 'http://x').searchParams.get('reason') === reason ? windowOf(rowsOf())(path) : { total: 0, offset: 0, items: [] };
    if (path === '/api/tend/plan') {
      if (reason === 'duplicate') return planOf(body.items);
      return { ...planOf([]), refused: body.items.map((x) => ({ kind: x.kind, id: x.id, name: `m${x.id}.safetensors`, why: 'it is no longer listed as a copy of another file' })) };
    }
    throw new Error(`unexpected ${method} ${path}`);
  } });
  t.setCounts([{ kind: 'space', count: 1, size: 100 * MB, reasons: [{ reason: 'duplicate', count: 1, size: 100 * MB }] }]);
  await until(() => t.rows().length === 1, 'the row');
  t.rows()[0].click();
  await until(() => t.panel.querySelectorAll('.plan-step').length === 1, 'the plan');
  const asked = () => t.app.api.calls.filter((c) => c.path === '/api/tend/plan');
  deepEqual(asked().at(-1).body, { items: [{ kind: 'space', id: 1, fix: 'link', reason: 'duplicate' }] }, 'the row’s reason is sent');
  const before = asked().length;
  reason = 'marked';
  t.setCounts([{ kind: 'space', count: 1, size: 100 * MB, reasons: [{ reason: 'marked', count: 1, size: 100 * MB }] }]);
  t.app.emit('tend.changed', { kind: 'space' });
  await until(() => asked().length > before && t.panel.querySelectorAll('.plan-step').length === 0, 'the plan asked for again');
  deepEqual(asked().at(-1).body, { items: [{ kind: 'space', id: 1, fix: 'link', reason: 'duplicate' }] }, 'the pick keeps the reason it was made on');
  await until(() => t.rows().length === 1 && t.rows()[0].textContent.includes('m1.safetensors'), 'the row under its new reason');
  equal(t.rows()[0].getAttribute('aria-selected'), 'true', 'still picked');
  equal(t.panel.querySelectorAll('.plan-cant-row').length, 1, 'and the plan says why it isn’t in it');
  equal(t.panel.querySelector('.plan-cant-row').textContent, 'm1.safetensorsIt is no longer listed as a copy of another file.');
});

test('a plan whose job ended while the stream was away stops applying once the load reads it', async () => {
  const t = mountSpace({ handle: (method, path, body) => {
    if (path.startsWith('/api/tend/space?')) return windowOf([item(1), item(2)])(path);
    if (path === '/api/tend/plan') return planOf(body.items);
    if (path === '/api/tend/apply') return { job: 7 };
    throw new Error(`unexpected ${method} ${path}`);
  } });
  await until(() => t.rows().length === 2, 'the rows');
  t.rows()[0].click();
  await until(() => t.panel.querySelectorAll('.plan-step').length === 1, 'the plan');
  t.panel.querySelector('.plan-apply').click();
  await until(() => t.panel.querySelector('.plan-foot-busy').hidden === false, 'applying');
  t.app.stores.jobs.set([{ id: 7, kind: 'apply', state: 'running', progress: { done: 0, total: 1 } }]);
  // The stream drops, the job ends, and the load after reads it ended.
  t.app.readJobs([{ id: 7, kind: 'apply', state: 'done' }]);
  await until(() => t.panel.querySelector('.plan-foot-busy').hidden, 'the end read by the load');
  equal(t.rows()[1].querySelector('.row-box input').disabled, false, 'the list is no longer locked');
});

test('Identify on an unidentified row ends with its job, also one whose end is heard before the answer', async () => {
  testStage();
  const unchecked = (id) => ({ id, kind: 'unidentified', reason: 'unchecked', name: `m${id}.safetensors`, folder: { root: 'r1', path: 'loras' }, model: { id, kind: 'lora', size: MB } });
  let answer = null;
  const app = fakeTidyApp((method, path) => {
    if (path.startsWith('/api/tend/unidentified?')) return windowOf([unchecked(1), unchecked(2)])(path);
    if (path === '/api/models/identify') return new Promise((r) => (answer = r));
    throw new Error(`unexpected ${method} ${path}`);
  });
  const counts = [{ kind: 'unidentified', count: 2, size: 0, reasons: [{ reason: 'unchecked', count: 2, size: 0 }] }];
  const panel = h('main', { class: 'panel' });
  panel.style.height = '600px';
  panel.style.width = '1200px';
  document.body.append(panel);
  const view = mountUnidentified(app, panel, route('tidy', { item: 'unidentified', tab: '' }), {
    counts: () => counts, readCounts: async () => {}, onCounts: () => () => {}, roots: () => app.stores.roots.get(), kindLabel: (k) => k,
    crumbs: () => [{ label: 'Unidentified', icon: 'bars' }],
  });
  atEnd(() => {
    view.unmount();
    panel.remove();
  });
  const identify = () => panel.querySelector('[data-id="1"] [data-act="identify"]');
  await until(() => identify(), 'the rows');
  identify().click();
  await until(() => answer, 'Identify sent');
  await until(() => identify().getAttribute('aria-disabled') === 'true', 'busy while it runs');
  // The look-up fails at once: its job.done comes before the answer.
  app.end({ id: 4, kind: 'identify', state: 'failed', error: { code: 'offline', message: 'No answer.' } });
  answer({ job: 4 });
  await until(() => identify().getAttribute('aria-disabled') === null, 'no longer busy');
});

test('an answer to earlier picks is dropped: the plan shown is the picks’ as they are', async () => {
  const items = [item(1), item(2)];
  const waiting = [];
  const t = mountSpace({ handle: (method, path, body) => {
    if (path.startsWith('/api/tend/space?')) return windowOf(items)(path);
    if (path === '/api/tend/plan') return new Promise((resolve) => waiting.push(() => resolve(planOf(body.items))));
    throw new Error(`unexpected ${path}`);
  } });
  await until(() => t.rows().length === 2, 'the rows');
  t.rows()[0].click();
  await until(() => waiting.length === 1, 'the first plan asked');
  t.rows()[1].click();
  await until(() => waiting.length === 2, 'the second plan asked');
  waiting[1]();
  await until(() => t.panel.querySelectorAll('.plan-step').length === 2, 'the plan of both');
  waiting[0]();
  await settled();
  await settled();
  equal(t.panel.querySelectorAll('.plan-step').length, 2, 'the earlier answer is dropped');
  equal(t.panel.querySelector('.plan-apply').getAttribute('aria-disabled'), null);
});

test('Shift over rows not read reads them and picks them all; Esc drops the picks', async () => {
  const items = Array.from({ length: 450 }, (_, i) => item(i + 1));
  const t = mountSpace({ handle: (method, path, body) => {
    if (path.startsWith('/api/tend/space?')) return windowOf(items)(path);
    if (path === '/api/tend/plan') return planOf(body.items);
    throw new Error(`unexpected ${path}`);
  } });
  // 450 rows, counted 3 at first: the read says 450.
  await until(() => t.rows().length > 0, 'the rows');
  t.rows()[0].click();
  t.rows()[0].dispatchEvent(new KeyboardEvent('keydown', { key: 'End', shiftKey: true, bubbles: true }));
  await until(() => t.panel.querySelectorAll('.plan-step').length === 100, 'a plan of every row, 100 drawn');
  const asked = t.app.api.calls.filter((c) => c.path.includes('offset=0&limit=450'));
  equal(asked.length, 1, 'the range read whole');
  equal(t.panel.querySelector('.plan-more').textContent, 'And 350 more steps. Copy the plan as text to see them all.');
  equal(t.view.keys.escape(), true);
  await until(() => t.panel.querySelector('.plan-note').textContent === 'Pick items to see what would change.', 'the picks dropped');
});

test('a list whose rows can’t be read says so with Try again, which reads them; focus goes to the rows', async () => {
  let fail = true;
  const t = mountSpace({ handle: (method, path, body) => {
    if (path.startsWith('/api/tend/space?')) {
      if (fail) throw refuse(500, 'internal', 'made to fail');
      return windowOf([item(1), item(2), item(3)])(path);
    }
    if (path === '/api/tend/plan') return planOf(body.items);
    throw new Error(`unexpected ${path}`);
  } });
  const again = () => [...t.panel.querySelectorAll('.tidy-none button')].find((b) => b.textContent === 'Try again');
  await until(() => again(), 'Try again');
  equal(t.panel.querySelector('.tidy-none .empty-title').textContent, 'The list couldn’t be read');
  equal(t.panel.querySelector('.tidy-none .empty-words').textContent, 'made to fail');
  equal(t.panel.querySelector('.tidy-reading').hidden, true, 'no longer reading');
  equal(t.panel.querySelector('.tidy-scroll').hidden, true, 'no blank rows');
  equal(t.panel.querySelector('.tidy-safe').hidden, true, 'nothing to pick');
  deepEqual(t.app.problems, [], 'said in its place, not as a message');
  fail = false;
  again().focus();
  again().click();
  await until(() => t.rows().length === 3, 'the rows read');
  equal(t.panel.querySelector('.tidy-none').hidden, true);
  await until(() => t.rows()[0] === document.activeElement, 'focus on the rows');
});

test('Storage’s rows are one Tab stop: the arrows, Home and End move in them, Enter opens the row', async () => {
  const went = [];
  const storage = createStorage({ go: (r) => went.push(r), pics: { url: () => '' } });
  const box = h('div', { class: 'panel' }, storage.drives, storage.el);
  box.style.height = '400px';
  box.style.display = 'flex';
  box.style.flexDirection = 'column';
  document.body.append(box);
  atEnd(() => {
    storage.destroy();
    box.remove();
  });
  const where = {
    total: { count: 30, size: 100 * GB },
    kinds: [{ kind: 'lora', count: 20, size: 12 * GB }, { kind: 'checkpoint', count: 8, size: 71 * GB }, { kind: 'vae', count: 2, size: GB }],
    bases: [], folders: [], rest: null,
    largest: [{ id: 5, name: 'big.safetensors', kind: 'checkpoint', size: 7 * GB, folder: { root: 'r1', path: 'c' }, place: 'c' }],
  };
  storage.draw(where, '', { kindLabel: (k) => k, roots: [] });
  const rows = () => [...storage.el.querySelectorAll('.tidy-part, .tidy-large')];
  equal(rows().length, 3, 'the largest files only on their own tab');
  equal(document.getElementById(storage.el.querySelector('[role="grid"]').getAttribute('aria-describedby')).textContent,
    'checkpoint take 71 percent of the library, lora 12, vae 1', 'the shares in a sentence');
  equal(rows().filter((r) => r.tabIndex === 0).length, 1, 'one Tab stop');
  storage.home().focus();
  equal(document.activeElement, rows()[0]);
  const key = (k) => document.activeElement.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true }));
  key('ArrowDown');
  equal(document.activeElement, rows()[1], 'ArrowDown');
  key('End');
  equal(document.activeElement, rows()[2], 'End');
  key('Home');
  equal(document.activeElement, rows()[0], 'Home');
  key('Enter');
  deepEqual(went, [route('library', { item: 'kind', tab: 'checkpoint' })]);
  storage.draw(where, 'largest', { kindLabel: (k) => k, roots: [] });
  equal(rows().length, 1);
  deepEqual([...rows()[0].querySelectorAll('.row-fact-words')].map((x) => x.textContent), ['checkpoint', 'c'], 'its kind, then its folder');
  storage.home().focus();
  key('Enter');
  deepEqual(went.at(-1), route('model', { id: 5, tab: 'overview' }));
});

test('Automatic: a rule’s switch saves its setting at once; Remove old leftovers sets 30 days; a refused save goes back and says why', async () => {
  testStage();
  const settings = createStore({ revision: 1, settings: { background: { checkModelUpdates: false, identifyNew: false, hardLinkDupes: false, leftoverDays: 0 } } });
  const saved = [];
  let refusal = null;
  const app = {
    stores: { settings },
    saveSettings: async (group, change) => {
      const held = settings.get();
      const part = change(held.settings);
      saved.push([group, part]);
      if (refusal) return refusal;
      settings.set({ revision: held.revision + 1, settings: { ...held.settings, [group]: { ...held.settings[group], ...part } } });
      return null;
    },
  };
  const rules = createRules(app);
  document.body.append(rules.el);
  atEnd(() => rules.el.remove());
  rules.draw({ rules: [{ rule: 'links', ran: null, would: 3 }, { rule: 'leftovers', ran: null, would: 0 }], unchecked: 35 });
  const sw = (key) => rules.el.querySelector(`[data-rule="${key}"]`);
  const row = (key) => sw(key).closest('.tidy-rule');
  const line = (key) => row(key).querySelector('.tidy-rule-line').textContent;
  equal(rules.el.querySelectorAll('[role="switch"]').length, 4, 'a switch for each rule, Identify new files too');
  equal(sw('identifyNew').getAttribute('aria-labelledby'), row('identifyNew').querySelector('.tidy-rule-name').id, 'the switch is named by its rule');
  equal(line('identifyNew'), '', 'off: no line');
  equal(row('identifyNew').querySelector('.tidy-rule-line').hidden, true);
  equal(row('leftoverDays').dataset.tip, 'Sends leftovers older than 30 days to the Recycle Bin after each scan.', 'what it does is its tooltip');
  equal(document.getElementById(sw('leftoverDays').getAttribute('aria-describedby').split(' ')[0]).textContent, 'Sends leftovers older than 30 days to the Recycle Bin after each scan.', 'and its description');

  sw('leftoverDays').click();
  await until(() => saved.length === 1, 'saved');
  deepEqual(saved[0], ['background', { leftoverDays: 30 }]);
  rules.draw();
  equal(row('leftoverDays').classList.contains('is-on'), true);
  equal(line('leftoverDays'), 'Runs after the next scan');

  sw('identifyNew').click();
  await until(() => saved.length === 2, 'saved');
  deepEqual(saved[1], ['background', { identifyNew: true }]);
  rules.draw();
  equal(line('identifyNew'), '35 files left to look up');

  refusal = { message: 'The settings file couldn’t be written.' };
  sw('hardLinkDupes').click();
  await until(() => !row('hardLinkDupes').querySelector('.tidy-rule-why').hidden, 'why shown');
  equal(sw('hardLinkDupes').checked, false, 'back as it was');
  equal(row('hardLinkDupes').classList.contains('is-on'), false);
  equal(row('hardLinkDupes').querySelector('.tidy-rule-why').textContent, 'The settings file couldn’t be written.');
});

// The place over a fake API, mounted on route r in a panel in the page.
function mountPlace(r, handle) {
  testStage();
  const app = fakeTidyApp(handle);
  Object.assign(app.stores, { space: createStore([]), driveRoot: createStore(''), route: createStore(r) });
  app.actions = { add: () => {} };
  app.saveSettings = async () => null;
  const panel = h('main', { class: 'panel' });
  panel.style.height = '600px';
  panel.style.width = '1200px';
  document.body.append(panel);
  const place = tidyPlace(app);
  let view = place.mount(panel, r);
  atEnd(() => {
    view?.unmount();
    panel.remove();
  });
  return { app, panel, place, get view() {
    return view;
  }, remount(next) {
    view.unmount();
    app.stores.route.set(next);
    view = place.mount(panel, next);
    return view;
  } };
}

const someWhere = {
  total: { count: 3, size: 3 * GB },
  kinds: [{ kind: 'lora', count: 2, size: GB }, { kind: 'checkpoint', count: 1, size: 2 * GB }],
  bases: [], folders: [], rest: null, largest: [],
};
const tendOf = () => ({ kinds: [] });

test('Storage’s Try again, gone once Storage is read, hands focus to its rows', async () => {
  let fail = true;
  const t = mountPlace(route('tidy', { item: 'storage' }), (method, path) => {
    if (path === '/api/tend/space/where') {
      if (fail) throw refuse(500, 'internal', 'made to fail');
      return someWhere;
    }
    if (path === '/api/tend') return tendOf();
    if (path === '/api/tend/rules') return { rules: [] };
    if (path.startsWith('/api/jobs')) return { items: [] };
    throw new Error(`unexpected ${path}`);
  });
  const again = () => [...t.panel.querySelectorAll('.tidy-none button')].find((b) => b.textContent === 'Try again');
  await until(() => again(), 'Try again');
  fail = false;
  again().focus();
  again().click();
  await until(() => t.panel.querySelectorAll('.tidy-part').length === 2, 'Storage read');
  await until(() => document.activeElement?.matches('.tidy-part'), 'focus on the rows');
});

test('Updates: the Empty’s check, gone once every model is up to date, hands focus to the check that is shown', async () => {
  let checked = 0;
  const t = mountPlace(route('tidy', { item: 'updates' }), (method, path) => {
    if (path.startsWith('/api/tend/updates?')) return { items: [], total: 0 };
    if (path === '/api/tend') return { kinds: [{ kind: 'updates', count: 0, size: 0, checkable: 19 }] };
    if (path === '/api/tend/rules') return { rules: [{ rule: 'updates', ran: null }] };
    if (path.startsWith('/api/jobs')) return { items: [] };
    if (path === '/api/models/update-check') {
      checked++;
      return { job: { id: 7 } };
    }
    throw new Error(`unexpected ${path}`);
  });
  const emptyCheck = () => t.panel.querySelector('.tidy-none button');
  await until(() => emptyCheck()?.textContent === 'Check 19 models', 'Not checked yet, with the check');
  emptyCheck().focus();
  emptyCheck().click();
  await until(() => checked === 1, 'the check sent');
  t.app.end({ id: 7, kind: 'update-check', state: 'done', finished: new Date().toISOString() });
  await until(() => /up to date/.test(t.panel.querySelector('.tidy-none')?.textContent ?? ''), 'up to date');
  await until(() => document.activeElement !== document.body, 'focus kept');
  equal(document.activeElement.textContent, 'Check 19 models', 'on the check that is shown');
  equal(document.activeElement.closest('.panel-bar') !== null, true, 'in the bar, as there are no tabs');
});

test('Updates: a kind’s tab left with no newer version shows All, as its tab row does', async () => {
  const behind = item(1, { kind: 'updates', reason: 'update', newer: 'v2', model: { kind: 'checkpoint', name: 'ck', size: MB } });
  const t = mountPlace(route('tidy', { item: 'updates', tab: 'lora' }), (method, path) => {
    if (path.startsWith('/api/tend/updates?')) return { items: [behind], total: 1 };
    if (path === '/api/tend') return { kinds: [{ kind: 'updates', count: 1, size: 0, checkable: 19 }] };
    if (path === '/api/tend/rules') return { rules: [{ rule: 'updates', ran: new Date().toISOString() }] };
    if (path.startsWith('/api/jobs')) return { items: [] };
    throw new Error(`unexpected ${path}`);
  });
  await until(() => t.panel.querySelector('.tidy-row[data-id="1"]'), 'the checkpoint’s row, under All');
  equal(t.panel.querySelector('.tidy-none').hidden, true, 'no Empty saying every model is up to date');
  equal(t.panel.querySelector('.pill-tab[aria-selected="true"]').textContent.startsWith('All'), true, 'All chosen');
});

test('a list left for a model and come back to is where it was: its scroll, and focus on the row it was on', async () => {
  const items = Array.from({ length: 60 }, (_, i) => item(i + 1));
  const t = mountPlace(route('tidy', { item: 'space' }), (method, path, body) => {
    if (path.startsWith('/api/tend/space?')) return windowOf(items)(path);
    if (path === '/api/tend') return { kinds: [{ kind: 'space', count: 60, size: 60 * 100 * MB, reasons: [{ reason: 'duplicate', count: 60, size: 0 }] }] };
    if (path === '/api/tend/plan') return planOf(body.items);
    if (path === '/api/tend/space/where') return someWhere;
    if (path === '/api/tend/rules') return { rules: [] };
    if (path.startsWith('/api/jobs')) return { items: [] };
    throw new Error(`unexpected ${path}`);
  });
  const scroller = () => t.panel.querySelector('.tidy-scroll');
  const key = (k) => document.activeElement.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true }));
  await until(() => t.panel.querySelector('.tidy-row[data-id="2"]'), 'the rows');
  t.view.home().focus();
  key('End');
  key('ArrowUp');
  const row = () => t.panel.querySelector('.tidy-row[data-id="59"]');
  await until(() => row() && document.activeElement === row(), 'focus on the row before the last');
  const top = scroller().scrollTop;
  equal(top > 1000, true, 'scrolled down');
  t.remount(route('model', { id: 59, tab: 'overview' }));
  t.remount(route('tidy', { item: 'space' }));
  t.view.home()?.focus();
  equal(scroller().scrollTop, top, 'its scroll');
  await until(() => document.activeElement === row(), 'focus on the row it was on');

  // Storage, read whole, shows what it showed at once, where it was.
  t.remount(route('tidy', { item: 'storage' }));
  await until(() => t.panel.querySelectorAll('.tidy-part').length === 2, 'Storage');
  t.view.home().focus();
  key('ArrowDown');
  t.remount(route('library', { item: 'all' }));
  t.remount(route('tidy', { item: 'storage' }));
  t.view.home()?.focus();
  equal(document.activeElement, t.panel.querySelectorAll('.tidy-part')[1], 'focus on its row');
});

test('a plan longer than its pane scrolls its steps; the foot, what it frees and Apply, stays in view', async () => {
  const css = h('link', { rel: 'stylesheet', href: 'css/places/tidy.css' });
  document.head.append(css);
  const ui = createPlanPane();
  const box = h('div', null, ui.pane.el);
  box.style.cssText = 'display: flex; height: 400px; width: 340px';
  document.body.append(box);
  atEnd(() => {
    box.remove();
    css.remove();
  });
  await until(() => css.sheet, 'tidy.css');
  const steps = Array.from({ length: 14 }, (_, i) => ({ op: 'delete', kind: 'leftovers', id: i + 1, name: `f${i}`, title: `Delete f${i}`, files: [{ name: `f${i}.part`, does: 'trash' }], checks: [], frees: MB }));
  ui.update({ state: 'ready', plan: { confirm: 'c', frees: 14 * MB, refused: [], steps } });
  const scroll = ui.pane.el.querySelector('.plan-scroll');
  equal(scroll.scrollHeight > scroll.clientHeight, true, 'the steps scroll');
  const pane = ui.pane.el.getBoundingClientRect();
  for (const el of [ui.apply, ui.pane.el.querySelector('.plan-frees-all')]) {
    const r = el.getBoundingClientRect();
    equal(r.top >= pane.top && r.bottom <= pane.bottom, true, `${el.textContent} in view`);
  }
  ui.update({ state: 'ready', plan: { confirm: 'c', frees: 14 * MB, refused: [], steps }, applying: { done: 1, total: 14, freed: MB } });
  const stop = ui.stop.getBoundingClientRect();
  equal(stop.bottom <= pane.bottom, true, 'Stop after this step in view');
});

test('a row’s name, cut short where it has no room, is its tooltip whole', () => {
  const long = `${'a_very_long_checkpoint_file_name_'.repeat(4)}emaonly.safetensors`;
  const tipOf = (draw) => {
    const el = h('div');
    draw(el);
    return el.querySelector('.row-name').dataset.tip;
  };
  equal(tipOf((el) => drawUnidentifiedRow(el, { id: 1, reason: 'unchecked', name: long, folder: { root: 'r1', path: 'c' } }, { busy: false }, {})), long);
  equal(tipOf((el) => drawPickRow(el, item(2, { name: long }), { picked: false, fix: 'link', locked: false }, { pics: { url: () => '', cover: true } })), long);
  equal(tipOf((el) => drawUpdateRow(el, { id: 3, reason: 'update', name: long, newer: '2.0', model: { name: long, kind: 'lora', size: MB } }, { sent: '' }, { pics: { url: () => '', cover: true } })), long);
});

test('an unpicked row’s fix select names the fix a pick would give, one chosen by hand too', () => {
  const p = createPicks();
  const it = item(4, { fixes: ['link', 'delete', 'keep'] });
  const shown = () => {
    const el = h('div');
    drawPickRow(el, it, { picked: p.has(it.id), fix: p.fixOf(it), locked: false }, { pics: { url: () => '', cover: true } });
    return el.querySelector('.tidy-fix .select-value').textContent;
  };
  equal(shown(), 'Link', 'the suggested fix before any choice');
  p.pick(it, 'delete');
  p.toggle(it);
  equal(p.has(it.id), false, 'unpicked');
  equal(shown(), 'Delete', 'the fix chosen by hand, which picking again gives');
});

test('under 1100 the plan bar says what is picked and what the plan frees, with Show the plan and Apply the plan', async () => {
  const css = h('link', { rel: 'stylesheet', href: 'css/places/tidy.css' });
  document.head.append(css);
  atEnd(() => css.remove());
  await until(() => css.sheet, 'tidy.css');
  deepEqual(planBarWords(3, null), ['3 picked']);
  deepEqual(planBarWords(3, { steps: [{}, {}, {}], frees: 13.9 * GB }), ['3 picked', 'Frees 13.9 GB']);
  deepEqual(planBarWords(3, { steps: [{}], frees: 0 }, 'It can’t be.'), ['3 picked', 'It can’t be.']);
  const t = mountSpace({ handle: (method, path, body) => {
    if (path.startsWith('/api/tend/space?')) return windowOf([item(1), item(2), item(3)])(path);
    if (path === '/api/tend/plan') return planOf(body.items);
    if (path === '/api/tend/apply') return { job: 7 };
    throw new Error(`unexpected ${path}`);
  } });
  const frame = h('div', { class: 'frame is-sheet-pane' });
  t.panel.replaceWith(frame);
  frame.append(t.panel);
  atEnd(() => frame.remove());
  const bar = () => t.panel.querySelector('.plan-bar');
  await until(() => t.rows().length === 3, 'the rows');
  equal(bar().checkVisibility(), false, 'nothing picked: no bar');
  t.rows()[0].click();
  t.rows()[1].click();
  const said = () => [...bar().querySelectorAll('.row-fact-words')].map((x) => x.textContent).join('|');
  await until(() => said() === '2 picked|Frees 200 MB', 'the bar');
  equal(bar().checkVisibility(), true);
  const [show, apply] = [...bar().querySelectorAll('button')];
  show.click();
  equal(t.view.sheet().out, true, 'Show the plan puts the sheet out');
  equal(bar().checkVisibility(), false, 'the bar goes while the plan shows');
  t.view.sheet().putAway();
  apply.click();
  await until(() => t.app.api.calls.some((c) => c.path === '/api/tend/apply'), 'applied from the bar');
});

test('the plan bar gives the pane’s reason when the plan can’t be applied', async () => {
  let answer = 'fail';
  const t = mountSpace({ handle: (method, path, body) => {
    if (path.startsWith('/api/tend/space?')) return windowOf([item(1), item(2)])(path);
    if (path === '/api/tend/plan') {
      if (answer === 'fail') throw refuse(500, 'internal', 'The plan couldn’t be made.');
      return { ...planOf([]), refused: body.items.map((x) => ({ kind: x.kind, id: x.id, name: `m${x.id}.safetensors`, why: 'its copy kept is gone' })) };
    }
    return {};
  } });
  const barSaid = () => [...t.panel.querySelectorAll('.plan-bar-what .row-fact-words')].map((x) => x.textContent).join(' | ');
  const why = () => t.panel.querySelector('.plan-bar-apply').dataset.tipWhy;
  await until(() => t.rows().length === 2, 'the rows');
  t.rows()[0].click();
  await until(() => t.panel.querySelector('.plan-note')?.textContent === 'The plan couldn’t be made.', 'the plan failed');
  await until(() => barSaid() === '1 picked | The plan couldn’t be made.', 'the bar says why');
  equal(why(), 'The plan couldn’t be made.', 'and so does its Apply');
  answer = 'none';
  t.rows()[1].click();
  await until(() => barSaid() === '2 picked | None of the picked items can be a step now.', 'the bar says why: no step');
  equal(why(), 'None of the picked items can be a step now.');
});

test('a name cut short in a row is shown whole in its tooltip when the keys bring focus to the row', async () => {
  const long = `${'a_very_long_checkpoint_file_name_'.repeat(6)}emaonly.safetensors`;
  const t = mountSpace({ handle: (method, path) => (path.startsWith('/api/tend/space?') ? windowOf([item(1, { name: long }), item(2)])(path) : {}) });
  await until(() => t.rows().length === 2, 'the rows');
  t.rows()[0].focus();
  equal(document.activeElement, t.rows()[0]);
  equal(t.rows()[0].dataset.tip, long, 'cut short: whole in its tooltip');
  t.rows()[1].focus();
  equal(t.rows()[0].hasAttribute('data-tip'), false, 'gone with focus');
  equal(t.rows()[1].hasAttribute('data-tip'), false, 'a name shown whole has none');

  const storage = createStorage({ go: () => {}, pics: { url: () => '' } });
  const box = h('div', { class: 'panel' }, storage.drives, storage.el);
  box.style.height = '400px';
  box.style.width = '700px';
  box.style.display = 'flex';
  box.style.flexDirection = 'column';
  document.body.append(box);
  atEnd(() => {
    storage.destroy();
    box.remove();
  });
  storage.draw({ ...someWhere, largest: [{ id: 5, name: `${long}`, kind: 'checkpoint', size: 7 * GB, folder: { root: 'r1', path: 'c' }, place: 'c' }] }, 'largest', { kindLabel: (k) => k, roots: [] });
  const large = storage.el.querySelector('.tidy-large');
  large.focus();
  equal(large.dataset.tip, long.replace(/\.[^.]+$/, ''), 'Storage’s largest, too');
});
