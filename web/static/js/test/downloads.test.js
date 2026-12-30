// Downloads (docs/design.md, "Downloads"): the groups and their words, the
// one button that answers what a download needs, where a move or Download
// next puts it, the forecast, the bar's line, the pane's steps and parts,
// Cancel's words, History's days, the log's lines, the Limits' values and
// checks, and that a second press acts once.

import { cellsOf, partsCount } from '../ui/parts.js';
import { createActs } from '../places/downloads/acts.js';
import { numberCheck } from '../places/downloads/limits.js';
import { logText, logView } from '../places/downloads/log.js';
import { queueMenu, queueView, rowMenu } from '../places/downloads/queue.js';
import { historyMenu, historyView } from '../places/downloads/history.js';
import { recentDay, recentDone } from '../places/downloads/recent.js';
import {
  HOLD, LIMITS, barWords, createHostSpeeds, createSpeedHold, canBeNext, cancelWords, cutToFit, dayHead, firstAct, forecast, groupOf, grouped, historyBar, historyDays, historyLine, kindLine, lineOf, lineSaid,
  listedIndex, logBar, logLine, needsWords, nextIndex, partsName, partsWords, sitesOf, startOfDay, stepsOf, tabCounts, whereWords,
} from '../places/downloads/words.js';
import { KEYS, keyWords } from '../core/actions.js';
import { h } from '../core/dom.js';
import { createLog } from '../core/log.js';
import { createStore } from '../core/store.js';
import { fakeApi, settled } from './fakeapi.js';
import { atEnd, deepEqual, equal, fakeClock, test, until } from './runner.js';
import { testStage } from './stage.helpers.js';

const GB = 1024 ** 3;
const MB = 1024 ** 2;
const NOW = new Date(2026, 11, 12, 14, 30).getTime();
const at = (ms) => new Date(ms).toISOString();
const dl = (id, state, more = {}) => ({ id, state, position: id, title: `Model ${id}`, file: `model_${id}.safetensors`, size: GB, doneBytes: 0, speed: 0, eta: 0, source: 'civitai', host: 'civitai.com', dest: { root: 'r1', path: 'loras/SDXL' }, ...more });
const ROOTS = [{ id: 'r1', label: 'ComfyUI', main: true, path: 'D:\\ComfyUI\\models' }];

test('each download is in its group, one finished before today in History’s, and Done today newest first', () => {
  equal(groupOf(dl(1, 'downloading', { doneBytes: MB }), NOW), 'downloading');
  equal(groupOf(dl(1, 'downloading', { doneBytes: GB }), NOW), 'checking', 'all its bytes in: checking');
  equal(groupOf(dl(1, 'downloading', { size: null, note: 'Checking the SHA256' }), NOW), 'checking');
  equal(groupOf(dl(1, 'needs_you'), NOW), 'needs');
  equal(groupOf(dl(1, 'failed', { retryAt: at(NOW + 30000) }), NOW), 'waiting', 'a failure that tries again by itself waits');
  equal(groupOf(dl(1, 'failed', { retryAt: null }), NOW), 'needs', 'one that won’t needs the person');
  equal(groupOf(dl(1, 'waiting'), NOW), 'waiting');
  equal(groupOf(dl(1, 'paused'), NOW), 'paused');
  equal(groupOf(dl(1, 'queued'), NOW), 'next');
  equal(groupOf(dl(1, 'done', { finished: at(NOW - 3600000) }), NOW), 'done');
  equal(groupOf(dl(1, 'done', { finished: at(startOfDay(NOW) - 1) }), NOW), '', 'finished yesterday: History');
  equal(groupOf(dl(1, 'cancelled'), NOW), '');

  const list = [dl(3, 'queued'), dl(1, 'downloading', { doneBytes: MB }), dl(2, 'done', { finished: at(NOW - 7200000) }), dl(4, 'done', { finished: at(NOW - 3600000) }), dl(5, 'paused')];
  deepEqual(grouped(list, 'all', NOW).map((g) => [g.group.id, g.items.map((d) => d.id)]),
    [['downloading', [1]], ['paused', [5]], ['next', [3]], ['done', [4, 2]]], 'groups in order, empty ones left out');
  deepEqual(grouped(list, 'done-today', NOW).map((g) => g.group.id), ['done']);
  deepEqual(tabCounts(list, NOW), { all: 5, 'needs-you': 0, 'done-today': 2 });
});

test('a download that needs the person says what in a sentence, with the one button that answers it', () => {
  deepEqual(needsWords(dl(1, 'failed', { error: { code: 'token_needed', message: '…' } })),
    { line: 'Civitai only gives this file to signed-in accounts.', button: { label: 'Add my Civitai key', act: 'key' } });
  equal(needsWords(dl(1, 'failed', { source: 'huggingface', error: { code: 'token_rejected' } })).button.label, 'Change my Hugging Face token');
  deepEqual(needsWords(dl(1, 'failed', { error: { code: 'gated' } })), { line: 'Civitai asks you to accept the terms on its page.', button: { label: 'Open its page', act: 'page' } });
  deepEqual(needsWords(dl(1, 'needs_you', { dest: null, reading: { disagrees: true } })), { line: 'Its file and its page disagree about what it is.', button: { label: 'Choose a folder…', act: 'choose' } });
  equal(needsWords(dl(1, 'needs_you', { dest: null })).line, 'It has no folder to go to yet.');
  // A direct link has no service to sign in to: it is tried again.
  equal(needsWords(dl(1, 'failed', { source: 'direct', host: 'example.com', error: { code: 'token_needed' } })).button.act, 'retry');
  // A code the page doesn't know says the message's first sentence.
  equal(needsWords(dl(1, 'failed', { error: { code: 'file_too_large', message: '…' } })).line, 'The server says it is larger than 1 TB, too large to download.');
  deepEqual(needsWords(dl(1, 'failed', { error: { code: 'odd', message: 'The disk went away. More words here.' } })), { line: 'The disk went away.', button: { label: 'Try again', act: 'retry' } });
});

test('a row says what it is doing in its group', () => {
  deepEqual(lineOf(dl(1, 'downloading', { speed: 9.2 * MB, eta: 4 * 60000, doneBytes: MB }), 'downloading'), ['9.2 MB/s', 'About 4 minutes left'], 'facts of their own');
  deepEqual(lineOf(dl(1, 'downloading', { speed: 5.6 * MB, eta: 20000, doneBytes: MB }), 'downloading'), ['5.6 MB/s', 'Less than a minute left']);
  deepEqual(lineOf(dl(1, 'downloading'), 'downloading'), ['Starting']);
  deepEqual(lineOf(dl(1, 'downloading', { size: null, speed: MB }), 'downloading'), ['1.0 MB/s', 'Its size isn’t known']);
  deepEqual(lineOf(dl(1, 'downloading', { doneBytes: GB }), 'checking'), ['Checking the file']);
  deepEqual(lineOf(dl(1, 'waiting', { retryAt: at(NOW + 10000) }), 'waiting', { now: NOW }), ['No connection', 'Trying again in 10 s']);
  const failed = lineOf(dl(1, 'failed', { retryAt: at(NOW + 120000), error: { message: 'Civitai is busy. It said so.' } }), 'waiting', { now: NOW });
  deepEqual(failed, ['Civitai is busy', 'Trying again in 2 min']);
  equal(lineSaid(failed), 'Civitai is busy, trying again in 2 min', 'one sentence for a screen reader and the road');
  deepEqual(lineOf(dl(1, 'paused', { doneBytes: 2.1 * GB, size: 6.6 * GB }), 'paused'), [], 'paused partway: its bar says how far, no words');
  deepEqual(lineOf(dl(1, 'paused'), 'paused'), ['Not started']);
  deepEqual(lineOf(dl(1, 'queued'), 'next', { now: NOW, starts: new Map([[1, NOW + 60000]]) }), ['Starts in about 1 minute']);
  deepEqual(lineOf(dl(1, 'queued'), 'next', { now: NOW, starts: new Map([[1, null]]) }), [], 'no forecast: its head says it');
  deepEqual(lineOf(dl(1, 'queued'), 'next', { held: 'window', windowStart: '09:00' }), ['Starts at 09:00']);
  deepEqual(lineOf(dl(1, 'queued'), 'next', { held: 'metered' }), ['Waits while the network is metered']);
  const finished = new Date(NOW);
  finished.setHours(13, 52);
  deepEqual(lineOf(dl(1, 'done', { checked: true, finished: finished.toISOString() }), 'done', { roots: ROOTS }), [{ words: 'loras / SDXL', icon: 'folder' }, 'Checked at 13:52'],
    'where it went after the folder’s icon');
  equal(whereWords({ root: 'r1', path: 'loras/SDXL' }, [...ROOTS, { id: 'r2', label: 'Forge' }]), 'ComfyUI › loras / SDXL', 'the library folder first where there are several');
  equal(whereWords({ root: 'r1', path: '' }, ROOTS), 'ComfyUI');
});

test('a running download keeps its last speed and time left until no bytes have come for 10 s', () => {
  const hold = createSpeedHold();
  const going = dl(1, 'downloading', { doneBytes: 10 * MB, speed: 400 * 1024, eta: 120000 });
  equal(hold.of(going, NOW), going, 'a speed of its own: the download as it is');
  const between = { ...going, doneBytes: 10 * MB, speed: 0, eta: 0 };
  const kept = hold.of(between, NOW + 3000);
  deepEqual([kept.speed, kept.eta], [400 * 1024, 120000], 'between its bytes’ steps: the last speed and time left');
  equal(hold.of(between, NOW + 4000), kept, 'the same copy while the download is the same object');
  deepEqual(lineOf(kept, 'downloading'), ['400.0 KB/s', 'About 2 minutes left']);
  const grew = { ...between, doneBytes: 12 * MB };
  equal(hold.of(grew, NOW + 8000).speed, 400 * 1024, 'bytes came: still kept');
  equal(hold.of(grew, NOW + 8000 + HOLD - 1).speed, 400 * 1024);
  equal(hold.of(grew, NOW + 8000 + HOLD), grew, 'no bytes for 10 s: it says it waits');
  deepEqual(lineOf(grew, 'downloading'), ['Waiting for the server']);
  const starting = dl(2, 'downloading');
  equal(hold.of(starting, NOW), starting, 'never a speed: nothing to keep');
  const paused = dl(1, 'paused', { doneBytes: 12 * MB });
  equal(hold.of(paused, NOW), paused, 'paused: nothing kept');
  equal(hold.of({ ...between }, NOW + 1).speed, 0, 'and forgotten once it stops');
});

test('Space does a row’s first act, and Download next is offered where it moves something', () => {
  equal(firstAct(dl(1, 'downloading', { doneBytes: 1 })).act, 'pause');
  equal(firstAct(dl(1, 'paused')).act, 'resume');
  equal(firstAct(dl(1, 'needs_you')).act, 'choose');
  equal(firstAct(dl(1, 'failed')).act, 'retry');
  const list = [dl(1, 'downloading'), dl(2, 'queued'), dl(3, 'queued'), dl(4, 'paused')];
  equal(canBeNext(list[1], list), false, 'the first queued already is');
  equal(canBeNext(list[2], list), true);
  equal(canBeNext(list[3], list), true, 'a paused one');
  equal(canBeNext(list[0], list), false);
  deepEqual(rowMenu(list[2], list, () => {}).map((g) => g.map((i) => i.label)), [['Pause', 'Download next', 'Open its page…'], ['Cancel…']]);
  deepEqual(rowMenu(dl(5, 'done'), list, () => {}).map((g) => g.map((i) => i.label)), [['Open', 'Show in folder'], ['Remove from the list']]);
  deepEqual(rowMenu(dl(6, 'queued', { source: 'direct' }), list, () => {})[0].map((i) => i.label), ['Pause', 'Download next'], 'a direct link has no page to open');
  equal(rowMenu(list[2], list, () => {})[1][0].danger, true, 'Cancel… in --danger');
});

test('a download’s menu says the keys that work on its row: Space its first act, Enter to open, Delete to cancel or remove', () => {
  const keyed = (groups) => groups.flat().filter((i) => KEYS[i.action]).map((i) => `${i.label} ${keyWords(KEYS[i.action])}`);
  const list = [dl(1, 'downloading'), dl(2, 'queued'), dl(3, 'paused'), dl(4, 'failed'), dl(5, 'needs_you'), dl(6, 'done')];
  deepEqual(list.map((d) => keyed(rowMenu(d, list, () => {}))), [
    ['Pause Space', 'Cancel… Delete'],
    ['Pause Space', 'Cancel… Delete'],
    ['Resume Space', 'Cancel… Delete'],
    ['Try again Space', 'Cancel… Delete'],
    ['Choose a folder… Space', 'Cancel… Delete'],
    ['Open Enter', 'Remove from the list Delete'],
  ], 'the queue: Download next, its page and Show in folder have none');
  deepEqual(keyed(historyMenu(dl(1, 'done'), { inQueue: true }, () => {})), ['Open Enter', 'Remove from the list Delete'], 'History');
  deepEqual(keyed(historyMenu(dl(2, 'cancelled'), { inQueue: false }, () => {})), ['Download again Enter']);
});

test('a move counts every download not in history, finished ones among them, as PATCH does', () => {
  // The queue's order is position, then id; a finished one keeps its place.
  const list = [dl(1, 'done', { position: 1 }), dl(2, 'downloading', { position: 2 }), dl(3, 'queued', { position: 3 }), dl(4, 'queued', { position: 4 })];
  equal(listedIndex(list, 4, 2), 1, 'before download 2: after the finished one');
  equal(listedIndex(list, 2, null), 3, 'at the end');
  equal(listedIndex(list, 4, 3), 2);
  equal(nextIndex(list, list[3]), 2, 'Download next goes before the first queued');
});

test('the forecast plans what is queued on the lanes that free first', () => {
  const list = [
    dl(1, 'downloading', { speed: 10 * MB, eta: 60000, doneBytes: MB }),
    dl(2, 'downloading', { speed: 10 * MB, eta: 120000, doneBytes: MB }),
    dl(3, 'queued', { size: 600 * MB }),
    dl(4, 'queued', { size: 600 * MB }),
    dl(5, 'paused'),
  ];
  const f = forecast(list, { lanes: 2, now: NOW, speedOf: () => 10 * MB });
  equal(f.starts.get(3), NOW + 60000, 'on the lane that frees first');
  equal(f.starts.get(4), NOW + 120000);
  equal(f.end, NOW + 120000 + 60000);
  const unknown = forecast([dl(1, 'downloading', { size: null, speed: 0 }), dl(2, 'queued')], { lanes: 1, now: NOW });
  equal(unknown.starts.get(2), null, 'nothing is planned behind a file with no end');
  equal(unknown.end, null);
});

test('the summary says how far the queue is, and when it should be done or why it waits', () => {
  const list = [dl(1, 'downloading', { doneBytes: 4.6 * GB, size: 6.5 * GB }), dl(2, 'queued', { size: 3.5 * GB }), dl(3, 'done', { finished: at(NOW - 60000), size: 0.5 * GB })];
  const b = barWords(list, { end: new Date(2026, 11, 12, 14, 34).getTime(), now: NOW });
  equal(b.figure, '48%');
  equal(b.words, '5.1 of 10.5 GB, 2 left');
  deepEqual(barWords([dl(1, 'queued', { size: null })], { now: NOW }), { figure: '1', words: 'download left', fraction: null, when: '' }, 'no size known: how many');
  equal(b.when, 'Done at about 14:34');
  equal(barWords(list, { held: 'window', windowStart: '09:00', now: NOW }).when, 'Waiting for 09:00');
  equal(barWords(list, { held: 'metered', now: NOW }).when, 'Paused on a metered network');
  deepEqual(barWords([dl(3, 'done', { finished: at(NOW - 60000) })], { now: NOW }), { figure: '', words: '', fraction: null, when: '' }, 'nothing left: nothing said');
});

test('the pane says what it is, its steps and its parts', () => {
  equal(kindLine(dl(1, 'downloading', { kind: 'checkpoint', base: 'SDXL' }), [{ kind: 'checkpoint', label: 'Checkpoint' }]), 'Checkpoint for SDXL, from Civitai');
  equal(kindLine(dl(1, 'downloading', { kind: '', source: 'direct', host: 'example.com' }), []), 'From example.com');
  const running = dl(1, 'downloading', { doneBytes: 4.6 * GB, size: 6.5 * GB, connections: 16, sha256: 'ab' });
  const said = (steps) => steps.map((s) => [s.title, s.line ?? '', s.state, s.shape ?? '']);
  deepEqual(said(stepsOf(running, { roots: ROOTS })), [
    ['Found on Civitai', 'model_1.safetensors', 'done', ''],
    ['Folder chosen', 'loras / SDXL', 'done', ''],
    ['Downloading', 'Over 16 connections', 'now', ''],
    ['Check the file', 'Against the hash Civitai lists', 'todo', ''],
    ['Add to your library', '', 'todo', ''],
  ], 'a line only where it says what the figures above don’t');
  const done = stepsOf(dl(1, 'done', { checked: false, finished: at(NOW) }), { roots: ROOTS, now: NOW });
  equal(done.every((s) => s.state === 'done'), true, 'a finished one’s steps are all done');
  deepEqual([done[3].title, done[3].line, done[4].line], ['Checked the file', 'By its size (no hash given)', 'In loras / SDXL']);
  // A step in hand that waits takes its state's shape: only one running
  // turns the working circle.
  deepEqual(said(stepsOf(dl(1, 'needs_you', { dest: null }))).slice(1, 3), [['Choose a folder', '', 'now', 'needs-you'], ['Download', '', 'todo', '']]);
  equal(stepsOf(dl(1, 'paused', { doneBytes: MB }))[2].shape, 'paused');
  equal(stepsOf(dl(1, 'failed', { error: { code: 'gone' } }), { now: NOW })[2].shape, 'needs-you');
  equal(stepsOf(dl(1, 'waiting'), { now: NOW })[2].shape, 'waiting');

  const chunks = [{ start: 0, end: 10, done: 10 }, { start: 10, end: 20, done: 4, active: true }, { start: 20, end: 30, done: 0 }];
  equal(partsWords(running, { chunks, chunkSize: 115 * MB }), '', 'a map says its parts in its name, not a line');
  equal(partsName({ chunks, chunkSize: 115 * MB }), '1 of 3 parts done, 1 downloading, 115 MB each');
  equal(partsName({ chunks: chunks.map((c) => ({ ...c, done: 10, active: false })), chunkSize: 8 * MB }), 'All 3 parts done, 8 MB each');
  equal(partsWords(running, { chunks: [{ start: 0, end: 10, done: 3, active: true }], chunkSize: 0 }), 'civitai.com sends this file whole, so it comes over one connection.');
  equal(partsWords(dl(1, 'done'), { chunks: [] }), 'Downloaded whole.');
  equal(partsWords(dl(1, 'queued'), { chunks: [] }), '', 'nothing before it starts');
  deepEqual(cellsOf(chunks), ['done', 'on', '']);
  deepEqual(partsCount(chunks), { all: 3, done: 1, on: 1 });
  // More parts than cells: a cell for each run, done only when all of it
  // is, on the way when some of it is done or coming.
  const many = Array.from({ length: 10 }, (_, i) => ({ start: i, end: i + 1, done: i < 5 ? 1 : 0, active: i === 6 }));
  deepEqual(cellsOf(many, 5), ['done', 'done', 'on', 'on', '']);
});

test('the pane’s title cuts a file’s name in the middle to the room it has, its end whole', () => {
  const one = (s) => [...s].length; // a character is 1 wide
  const name = 'big_checkpoint_xl_with_a_long_name.safetensors';
  equal(cutToFit(name, 100, one), name, 'whole where it fits');
  equal(cutToFit(name, 30, one), 'big_checkpoin…name.safetensors', 'as much of its start as fits, then its end');
  equal(one(cutToFit(name, 30, one)), 30);
  equal(cutToFit(name, 10, one), '…name.safetensors', 'its end kept where nothing of the start fits');
  equal(cutToFit('夜の街_ネオン_style_long_name.safetensors', 25, one), '夜の街_ネオン_…name.safetensors', 'whole characters');
  equal(cutToFit('a.safetensors', 5, one), 'a.safetensors', 'no longer than its end: whole, cut by its lines');
});

test('Cancel says what is done of it', () => {
  deepEqual(cancelWords(dl(1, 'downloading', { title: 'Juggernaut XL v10', doneBytes: 2.1 * GB, size: 6.6 * GB })), { title: 'Cancel Juggernaut XL v10?', line: '2.1 of 6.6 GB downloaded.' });
  equal(cancelWords(dl(1, 'queued')).line, 'Nothing of it has been downloaded yet.');
});

test('History lists what ended before today, 30 days, newest first under a head for each day, each once', () => {
  const day = 86400000;
  const today = startOfDay(NOW);
  const list = [
    dl(1, 'done', { finished: at(today - 2 * 3600000) }),
    dl(2, 'cancelled', { finished: at(today - day - 3600000) }),
    dl(3, 'done', { finished: at(today + 3600000) }),
    dl(4, 'done', { finished: at(today - 40 * day) }),
    dl(5, 'queued'),
    dl(1, 'done', { finished: at(today - 2 * 3600000) }),
  ];
  const days = historyDays(list, NOW);
  deepEqual(days.map((d) => [d.head, d.items.map((x) => x.id)]), [['Yesterday', [1]], ['Thu 10 Dec', [2]]]);
  equal(dayHead(new Date(2025, 11, 8).getTime(), NOW), 'Mon 8 Dec 2025', 'the year where it isn’t this one');
  deepEqual(historyLine(dl(2, 'cancelled')), ['Cancelled']);
  equal(historyBar(12), '12 downloads in the last 30 days');
  equal(historyBar(1), '1 download in the last 30 days');
  deepEqual(historyLine(dl(2, 'failed', { error: { message: 'The file at the link changed. Try again.' } })), ['Failed: the file at the link changed']);
  deepEqual(historyMenu(dl(2, 'cancelled'), { inQueue: false }, () => {}).map((g) => g.map((i) => i.label)), [['Download again'], []]);
  deepEqual(historyMenu(dl(1, 'done'), { inQueue: true }, () => {}).map((g) => g.map((i) => i.label)), [['Open', 'Show in folder'], ['Remove from the list']]);
});

test('a log line says its time, its site, whether it is a problem, and what happened', () => {
  const t = new Date(2026, 11, 12, 14, 29, 58).toISOString();
  const l = logLine({ seq: 9, time: t, level: 'warn', component: 'queue', message: 'HTTP 401', attrs: { id: '12', title: 'Juggernaut XL v10', host: 'civitai.com', bytes: '1048576' } });
  deepEqual(l, { seq: 9, time: '14:29:58', host: 'civitai.com', problem: true, name: 'Juggernaut XL v10', message: 'HTTP 401', attrs: ['bytes=1 MB'],
    text: 'Juggernaut XL v10  HTTP 401  bytes=1 MB' }, 'columns, no dots: the name, what happened, its attributes as key=value');
  deepEqual(logLine({ seq: 3, time: t, level: 'warn', message: 'dropped a connection', attrs: { file: 'big.safetensors', chunk: '41943040', why: 'connection too slow' } }).attrs,
    ['chunk=40 MB', 'why=connection too slow'], 'a chunk is said as a size');
  equal(logLine({ seq: 1, time: t, level: 'info', message: 'starting' }).host, 'this PC');
  deepEqual(['debug', 'info', 'warn', 'error'].map((level) => logLine({ seq: 2, time: t, level, message: 'x' }).problem), [false, false, true, true],
    'a warning or an error, as the server says its level, is a problem');
  equal(logBar([{ time: t }, { time: t }], NOW), '2 lines today');
  equal(logBar([{ time: new Date(2026, 11, 11, 9).toISOString() }], NOW), '1 line since yesterday');
  equal(logBar([], NOW), '');
  equal(logText([l]), '14:29:58  civitai.com  !  Juggernaut XL v10  HTTP 401  bytes=1 MB');
});

test('the Limits say their values, and a typed value is checked before it is saved', () => {
  const s = { speedLimit: 0, filesAtOnce: 2, connections: 16, timed: { mode: 'off', start: '09:00', end: '18:00' } };
  deepEqual([LIMITS.speed(s), LIMITS.atOnce(s), LIMITS.hours(s)], ['No limit', '2', 'Any time']);
  equal(LIMITS.speed({ speedLimit: 5 * MB }), '5 MB/s');
  equal(LIMITS.hours({ timed: { mode: 'limit', start: '09:00', end: '18:00', limit: 5 * MB } }), '5 MB/s 09:00–18:00', 'the speed in those hours, not a word for it');
  equal(LIMITS.hours({ timed: { mode: 'window', start: '09:00', end: '18:00' } }), 'Only 09:00–18:00');
  equal(numberCheck('speed', ''), '', 'empty is no limit');
  equal(numberCheck('speed', '2.5'), '');
  equal(numberCheck('speed', 'fast'), 'Type a speed in MB/s, like 5, or leave it empty for no limit.');
  equal(numberCheck('atOnce', '9'), 'Use 1 to 8.');
  equal(numberCheck('atOnce', '1.5'), 'Type a whole number.');
});

test('Sites lists each paced site with requests in use, and says until when one asked to slow down', () => {
  const until = new Date(NOW + 60000);
  deepEqual(sitesOf([{ host: 'civitai', inUse: 2, limit: 2, waitUntil: null }, { host: 'huggingface', inUse: 0, limit: 4, waitUntil: null },
    { host: 'modelscope', inUse: 0, limit: 4, waitUntil: until.toISOString() }], NOW),
  [{ id: 'civitai', label: 'civitai.com', value: '2 of 2', line: '' },
    { id: 'modelscope', label: 'modelscope.cn', value: '0 of 4', line: `Waiting until ${String(until.getHours()).padStart(2, '0')}:${String(until.getMinutes()).padStart(2, '0')}` }]);
});

// appOf is the app as acts.js uses it, over a fake API.
function appOf(downloads, handle) {
  const api = fakeApi(handle);
  const stores = { downloads: createStore(downloads), roots: createStore(ROOTS), kinds: createStore([]), space: createStore([]) };
  const problems = [];
  return {
    api,
    problems,
    app: { api, stores, problem: (t) => problems.push(t), go: () => {}, putDownload: (d) => stores.downloads.set(stores.downloads.get().map((x) => (x.id === d.id ? d : x))) },
  };
}

test('a second press for the same thing on its way acts once; another waits for it (#267)', async () => {
  let release;
  const { app, api } = appOf([dl(1, 'downloading')], (method, path) => {
    if (path.endsWith('/pause')) return new Promise((resolve) => (release = () => resolve(dl(1, 'paused'))));
    if (path.endsWith('/resume')) return dl(1, 'queued');
    return null;
  });
  const acts = createActs(app);
  const first = acts.run('pause', 1);
  acts.run('pause', 1);
  await settled();
  equal(api.calls.filter((c) => c.path.endsWith('/pause')).length, 1, 'Space twice sends once');
  const resumed = acts.run('resume', 1);
  await settled();
  equal(api.calls.some((c) => c.path.endsWith('/resume')), false, 'a resume waits for the pause’s answer');
  release();
  await first;
  await resumed;
  equal(api.calls.filter((c) => c.path.endsWith('/resume')).length, 1, 'then is sent');
  equal(app.stores.downloads.get()[0].state, 'queued');
});

test('a refused act says why, and the queue’s menu offers what the tab row doesn’t', async () => {
  const { app, problems } = appOf([dl(1, 'paused'), dl(2, 'done', { finished: at(Date.now()) })], () => {
    throw new (class extends Error {})('nope');
  });
  const acts = createActs(app);
  await acts.run('resume', 1);
  equal(problems.length, 1);
  equal(problems[0].startsWith('Model 1 couldn’t be changed.'), true);
  const menu = queueMenu(app, acts);
  deepEqual(menu.map((g) => g.map((i) => [i.label, Boolean(i.disabled)])), [[['Clear finished', false]]]);
});

test('a cancel sends what the person answered about the partial file, and no answer where it didn’t ask', async () => {
  testStage();
  const some = { doneBytes: 2 * GB, size: 6 * GB };
  const { app, api } = appOf([dl(1, 'queued'), dl(2, 'paused', some), dl(3, 'paused', some)],
    (method, path) => (path.endsWith('/cancel') ? dl(Number(path.split('/')[3]), 'cancelled') : null));
  const acts = createActs(app);
  const stage = document.querySelector('dialog.stage');
  // asked opens the dialog for a download and answers its act, still running.
  const asked = async (id) => {
    const done = acts.run('cancel', id);
    await until(() => stage.open && stage.querySelector('.dialog-title')?.textContent === `Cancel Model ${id}?`, `the dialog for ${id}`);
    return { done };
  };
  const sent = async (a) => {
    stage.querySelector('.dialog-action').click();
    await a.done;
    return api.calls.at(-1);
  };

  // Nothing of it shown as downloaded: there is no choice to make, so none
  // is sent, and the server keeps a partial file with some of the file in it.
  let a = await asked(1);
  equal(stage.querySelector('input[name="partial"]'), null, 'no choice where nothing is downloaded');
  deepEqual(await sent(a), { method: 'POST', path: '/api/downloads/1/cancel', body: {} });

  // With some of it downloaded the choice starts on Delete, and is sent.
  a = await asked(2);
  equal(stage.querySelector('input[value="delete"]').checked, true);
  deepEqual((await sent(a)).body, { keepPartial: false });
  a = await asked(3);
  stage.querySelector('input[value="keep"]').click();
  deepEqual((await sent(a)).body, { keepPartial: true });
});

// mountQueue is the queue in a panel in the page, over a fake API that
// answers a pause or resume as the server does: the download in its new
// state.
function mountQueue(downloads, { tab = 'all', kept = {}, history = [], view: viewOf = queueView } = {}) {
  testStage();
  const stores = { downloads: createStore(downloads), roots: createStore(ROOTS), kinds: createStore([]), space: createStore([]),
    settings: createStore(null), driveRoot: createStore('') };
  const routes = [];
  const app = {
    stores,
    api: fakeApi((method, path, body) => {
      if (method === 'PATCH') return { ...stores.downloads.get().find((d) => d.id === Number(path.split('/')[3])), position: body.position - 0.5 };
      const m = path.match(/^\/api\/downloads\/(\d+)\/(pause|resume)$/);
      if (m) return { ...stores.downloads.get().find((d) => d.id === Number(m[1])), state: m[2] === 'pause' ? 'paused' : 'queued', speed: 0 };
      if (path.startsWith('/api/downloads?list=history')) return { items: history };
      if (path.startsWith('/api/downloads/')) return { id: Number(path.split('/')[3]), model: Number(path.split('/')[3]) };
      return { items: [] };
    }),
    on: () => () => {},
    go: (r) => routes.push(r),
    run: () => {},
    problem: () => {},
    putDownload: (d) => stores.downloads.set(stores.downloads.get().map((x) => (x.id === d.id ? d : x))),
  };
  const panel = h('main', { class: 'panel' });
  panel.style.height = '600px';
  panel.style.width = '1200px';
  document.body.append(panel);
  const view = viewOf(app, panel, { place: 'downloads', item: 'queue', tab }, { acts: createActs(app), hostSpeeds: createHostSpeeds(), kept });
  let up = true;
  const unmount = () => {
    if (up) view.unmount();
    up = false;
    panel.remove();
  };
  atEnd(unmount);
  const row = (id) => panel.querySelector(`.download-row[data-id="${id}"]`);
  return { app, panel, view, row, routes, unmount, scroller: panel.querySelector('.download-list') };
}

test('a row’s button is its own download’s, and after a press focus stays with that download as its row moves', async () => {
  const going = (id) => dl(id, 'downloading', { doneBytes: MB, speed: MB, title: `slow_lora_${id}` });
  const { app, row } = mountQueue([going(1), going(2)]);
  const pause1 = row(1).querySelector('[data-act="pause"]');
  equal(pause1.getAttribute('aria-label'), 'Pause slow_lora_1');
  pause1.focus();
  pause1.click();
  await until(() => app.stores.downloads.get()[0].state === 'paused', 'slow_lora_1 paused');
  await until(() => row(1)?.classList.contains('is-paused'), 'slow_lora_1 drawn under Paused');
  const b2 = row(2).querySelector('[data-act]');
  equal(b2.getAttribute('aria-label'), 'Pause slow_lora_2', 'the row in slow_lora_1’s place is named for its own download');
  equal(b2.dataset.tip, 'Pause slow_lora_2');
  equal(row(1).contains(document.activeElement), true, 'focus went with slow_lora_1');
  equal(document.activeElement.dataset.act, 'resume', 'on its Resume button');
  document.activeElement.click();
  await until(() => app.stores.downloads.get()[0].state === 'queued', 'slow_lora_1 resumed');
  equal(app.stores.downloads.get()[1].state, 'downloading', 'slow_lora_2 was never touched');
});

test('the queue and History are where they were left, scroll and focused row, when drawn again while the page is open', async () => {
  const many = Array.from({ length: 40 }, (_, i) => dl(i + 1, 'queued'));
  const finished = Array.from({ length: 40 }, (_, i) => dl(100 + i, 'done', { finished: at(Date.now() - 2 * 86400000 - i * 60000) }));
  for (const [what, opts] of [['the queue', {}], ['History', { history: finished, view: historyView }]]) {
    const kept = {};
    const first = mountQueue(what === 'History' ? [] : many, { ...opts, kept });
    await until(() => first.scroller.querySelector('.download-row'), `${what} drawn`);
    first.view.home()?.focus();
    for (let i = 0; i < 20; i++) document.activeElement.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }));
    const id = document.activeElement.dataset.id;
    first.scroller.scrollTop = 400;
    await until(() => kept.top === 400, `${what}’s scroll heard`);
    first.unmount();
    const again = mountQueue(what === 'History' ? [] : many, { ...opts, kept });
    await until(() => again.scroller.querySelector('.download-row') && !again.scroller.hidden, `${what} drawn again`);
    equal(again.scroller.scrollTop, 400, `${what} is scrolled where it was left`);
    equal(again.view.home()?.dataset.id, id, `${what}’s focused row is the one left focused`);
    again.unmount();
  }
});

test('focus goes on in the list after Show all, and after a row is dragged to a new place', async () => {
  const { view, panel, row, scroller } = mountQueue([dl(1, 'queued'), dl(2, 'queued'), dl(3, 'queued')], { tab: 'needs-you' });
  const showAll = [...panel.querySelectorAll('.download-nothing button')].find((b) => b.textContent === 'Show all');
  showAll.focus();
  view.update({ place: 'downloads', item: 'queue', tab: 'all' });
  await until(() => !scroller.hidden && row(1), 'the rows drawn');
  equal(document.activeElement, row(1), 'Show all went: the list has focus');

  // A press on a row that hasn't had focus gives it focus, as on any row.
  row(3).focus();
  equal(document.activeElement, row(3), 'the row pressed has focus');
  const dt = new DataTransfer();
  row(3).dispatchEvent(new DragEvent('dragstart', { bubbles: true, dataTransfer: dt }));
  const r = row(1).getBoundingClientRect();
  row(1).dispatchEvent(new DragEvent('dragover', { bubbles: true, cancelable: true, dataTransfer: dt, clientY: r.top + 2 }));
  row(1).dispatchEvent(new DragEvent('drop', { bubbles: true, cancelable: true, dataTransfer: dt }));
  row(3)?.dispatchEvent(new DragEvent('dragend', { bubbles: true, dataTransfer: dt }));
  await until(() => panel.querySelector('.download-row.is-next')?.dataset.id === '3', 'model 3 moved first');
  equal(document.activeElement, row(3), 'focus is on the row moved, in its new place');
});

test('the tab row shows while the queue has anything, each tab’s count only while it has one', async () => {
  const { app, panel } = mountQueue([dl(1, 'queued')]);
  const tabRow = panel.querySelector('.panel-tabs');
  equal(tabRow.hidden, false);
  const said = () => [...tabRow.querySelectorAll('.pill-tab')].map((t) => [t.querySelector('.pill-label').textContent, t.querySelector('.pill-count').hidden ? null : t.querySelector('.pill-count').textContent]);
  deepEqual(said(), [['All', '1'], ['Needs you', null], ['Done today', null]], 'every tab, a count of none not shown');
  app.stores.downloads.set([]);
  await until(() => tabRow.hidden, 'an empty queue has no tab row');
});

test('an empty History keeps its line, and focus on it, while the queue changes', async () => {
  const going = dl(1, 'downloading', { doneBytes: MB, speed: MB });
  const { app, panel } = mountQueue([going], { view: historyView });
  const line = () => panel.querySelector('.download-nothing [tabindex="-1"]');
  await until(() => line(), 'the line');
  const was = line();
  was.focus();
  let moves = 0;
  panel.addEventListener('focusin', () => moves++);
  app.stores.downloads.set([{ ...going, doneBytes: 2 * MB }]);
  app.stores.downloads.set([{ ...going, doneBytes: 3 * MB }]);
  await settled();
  equal(line(), was, 'the same line');
  equal(document.activeElement, was, 'focus stays on it');
  equal(moves, 0, 'and isn’t moved, so it isn’t said again');
});

test('the pane shows a download of the tab shown, and says what its row says', async () => {
  const { view, panel, row } = mountQueue([dl(1, 'downloading', { doneBytes: MB, speed: MB }), dl(2, 'queued'), dl(3, 'done', { finished: at(Date.now()) })]);
  const shown = () => panel.querySelector('.download-pane .pane-title')?.textContent ?? '';
  await until(() => row(2), 'the rows drawn');
  row(2).click();
  await until(() => shown().includes('Model 2'), 'Model 2 in the pane');
  const said = row(2).querySelector('.row-line').textContent;
  equal(said !== '', true, 'Up next’s row has a line');
  equal(panel.querySelector('.download-pane-left').textContent, said, 'the pane says it too');
  view.update({ place: 'downloads', item: 'queue', tab: 'done-today' });
  await until(() => shown().includes('Model 3'), 'under Done today the pane shows the one there');
});

// mountLog shows the Log of lines in a panel 400 wide.
function mountLog(lines) {
  testStage();
  const log = createLog(async () => ({ lines }));
  const panel = h('main', { class: 'panel' });
  panel.style.height = '600px';
  panel.style.width = '400px';
  document.body.append(panel);
  const view = logView({ log, api: fakeApi(() => ({})), go: () => {}, problem: () => {} }, panel);
  atEnd(() => {
    view.unmount();
    panel.remove();
  });
  return { log, scroller: panel.querySelector('.log-list') };
}

const LOG_AT = new Date(2026, 11, 12, 14, 29, 58).toISOString();
const LONG_PATH = 'D:\\Models\\'.repeat(20);

test('a Log line opens whole on a click or Enter and folds on another; a click that selects or picks a word leaves it', async () => {
  const t = LOG_AT;
  const { log, scroller } = mountLog([
    { seq: 1, time: t, level: 'info', message: 'serving', attrs: { port: '7788' } },
    { seq: 2, time: t, level: 'info', message: 'starting', attrs: { data: LONG_PATH, platform: 'windows/amd64' } },
  ]);
  await until(() => scroller.querySelectorAll('.log-line').length === 2, 'the lines');
  const [top, under] = scroller.querySelectorAll('.log-line');
  const below = () => new DOMMatrix(getComputedStyle(under.parentElement).transform).m42;
  const rowH = below();
  equal(scroller.classList.contains('is-nameless'), true, 'no line shown has a name: no column for one');
  const click = (detail = 1) => top.dispatchEvent(new MouseEvent('click', { bubbles: true, detail }));
  click();
  equal(top.classList.contains('is-open'), true, 'a click opens it');
  await until(() => below() === top.offsetHeight && below() > rowH, 'the line under it moved down by its height');
  click(2);
  equal(top.classList.contains('is-open'), true, 'a double click’s second press leaves it');
  click();
  equal(top.classList.contains('is-open'), false, 'another click folds it');
  await until(() => below() === rowH, 'the line under it back in its place');
  getSelection().selectAllChildren(top.querySelector('.log-message'));
  atEnd(() => getSelection().removeAllRanges());
  click();
  equal(top.classList.contains('is-open'), false, 'a click that ends a selection leaves it');
  getSelection().removeAllRanges();
  top.focus();
  const enter = () => top.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
  enter();
  equal(top.classList.contains('is-open'), true, 'Enter opens it');
  enter();
  equal(top.classList.contains('is-open'), false, 'and folds it');
  log.heard({ seq: 3, time: t, level: 'info', message: 'resuming', attrs: { title: 'Juggernaut XL v10', host: 'civitai.com' } });
  await until(() => !scroller.classList.contains('is-nameless'), 'a line with a name brings the column');
});

test('a Log line opened keeps its height while its row is out of the page, so the rows under it stay put', async () => {
  const lines = Array.from({ length: 26 }, (_, i) => ({ seq: i + 1, time: LOG_AT, level: 'info', message: `line ${i + 1}`,
    attrs: i === 25 ? { data: LONG_PATH } : {} }));
  const { scroller } = mountLog(lines);
  scroller.style.height = '260px';
  await until(() => scroller.querySelector('.log-line'), 'the lines');
  const frames = () => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
  const tall = () => parseFloat(scroller.querySelector('.vlist-body').style.height);
  const shut = tall();
  // The newest line opened, then ↓, so the list no longer keeps its row in
  // the page; then scrolled a row at a time toward the end, where rows
  // leave the page at the top and none come at the foot to take their
  // elements.
  const row = scroller.querySelector('.log-line');
  row.dispatchEvent(new MouseEvent('click', { bubbles: true, detail: 1 }));
  await until(() => tall() > shut, 'its height measured');
  const open = tall();
  row.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true, cancelable: true }));
  while (row.isConnected && scroller.scrollTop + scroller.clientHeight < scroller.scrollHeight) {
    scroller.scrollTop += 26;
    await frames();
  }
  equal(row.isConnected, false, 'its row out of the page');
  await frames();
  equal(tall(), open, 'the list as tall as with the line open');
  scroller.scrollTop = 0;
  await until(() => scroller.querySelector('.log-line.is-open'), 'its row back');
  await frames();
  equal(tall(), open, 'and when it is back');
});

test('an empty queue lists the last few that finished, newest first, each opening its model', async () => {
  const day = 86400000;
  const now = Date.now();
  const history = [
    dl(1, 'done', { finished: at(now - 3 * day) }),
    dl(2, 'failed', { finished: at(now - day) }),
    dl(3, 'done', { finished: at(now) }),
    dl(4, 'cancelled', { finished: at(now) }),
    ...[5, 6, 7, 8, 9].map((id) => dl(id, 'done', { finished: at(now - 10 * day - id) })),
  ];
  const picked = recentDone(history);
  deepEqual(picked.map((d) => d.id), [3, 1, 5, 6, 7], 'finished ones alone, newest first, five at most');
  equal(recentDay(at(now), now), 'Today');
  equal(recentDay(at(now - day), now), 'Yesterday');

  const { panel, routes } = mountQueue([], { history });
  const rows = () => [...panel.querySelectorAll('.download-recent-row')];
  await until(() => rows().length === 5, 'the rows');
  equal(rows()[0].querySelector('.row-name').textContent, 'Model 3');
  equal(rows()[0].querySelector('.row-date').textContent, 'Today');
  deepEqual(rows().map((r) => r.tabIndex), [0, -1, -1, -1, -1], 'one Tab stop');
  const key = (k) => document.activeElement.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true }));
  rows()[0].focus();
  key('End');
  equal(document.activeElement, rows()[4], 'End to the last');
  key('ArrowUp');
  equal(document.activeElement, rows()[3]);
  equal(rows()[3].tabIndex, 0, 'the stop moves with focus');
  key('Home');
  rows()[0].click();
  await until(() => routes.length, 'the model opened');
  equal(routes[0], '#/model/3', 'its model, from its details');
});

test('a download seen to finish has its moment for 2 s; one finished before the queue showed has none', async () => {
  const clock = fakeClock();
  const now = Date.now();
  const earlier = Array.from({ length: 60 }, (_, i) => dl(10 + i, 'done', { finished: at(now - 60000 - i * 1000), doneBytes: GB }));
  const { app, row, scroller } = mountQueue([dl(1, 'downloading', { doneBytes: MB, speed: MB }), ...earlier]);
  await until(() => row(1) && row(10), 'the rows');
  equal(row(10).classList.contains('is-finishing'), false, 'finished before the queue showed');
  app.stores.downloads.set(app.stores.downloads.get().map((d) => (d.id === 1 ? { ...d, state: 'done', doneBytes: GB, speed: 0, finished: at(now) } : d)));
  await until(() => row(1)?.classList.contains('is-finishing'), 'its moment');
  // Past it, nothing in the queue changes; its row scrolled out of the list
  // and back is drawn again, with no moment.
  await clock.advance(2100);
  scroller.scrollTop = scroller.scrollHeight;
  await until(() => row(69), 'the last row');
  row(69).focus();
  await until(() => !row(1), 'scrolled out of the list');
  scroller.scrollTop = 0;
  await until(() => row(1), 'scrolled back');
  equal(row(1).classList.contains('is-finishing'), false, 'its moment over');
});

test('an empty queue with nothing finished is Empty alone', async () => {
  const { panel } = mountQueue([], { history: [dl(1, 'failed', { finished: at(Date.now()) })] });
  await until(() => panel.querySelector('.empty'), 'Empty');
  await settled();
  equal(panel.querySelector('.download-recent').hidden, true);
});
