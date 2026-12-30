import { createActions } from '../core/actions.js';
import { h } from '../core/dom.js';
import { createStore } from '../core/store.js';
import { format, route } from '../frame/routes.js';
import { activityPlace } from '../places/activity/activity.js';
import { actOf, counts, failedWords, jobAmount, jobLine, listOf, markOf, problemFacts } from '../places/activity/rows.js';
import { fakeApi, refuse } from './fakeapi.js';
import { atEnd, deepEqual, equal, settled, test, until } from './runner.js';

const NOW = Date.parse('2026-12-12T15:00:00');
const at = (hm, back = 0) => new Date(NOW - back * 86400000 + (Number(hm.slice(0, 2)) - 15) * 3600000 + Number(hm.slice(3)) * 60000).toISOString();
const entry = (id, kind, text, time, ref = null) => ({ id, kind, text, time, ref });
const job = (id, more = {}) => ({ id, kind: 'identify-all', lane: 'network', state: 'running', title: 'Identifying 9 models', byPerson: true, stopping: false,
  progress: { done: 3, total: 9, note: 'glass_morph.safetensors' }, error: null, created: at('14:40'), started: at('14:40'), finished: null, ...more });
const download = (id, more = {}) => ({ id, state: 'failed', title: 'Juggernaut XL v10', file: 'juggernautXL_v10.safetensors', retryAt: null,
  error: { code: 'token_needed', message: 'Civitai only gives this file to signed-in accounts.' }, created: at('14:20'), started: at('14:21'), finished: at('14:28'), ...more });
const shape = (rows) => rows.map((r) => (r.type === 'head' ? `# ${r.title}` : r.type === 'job' ? `job ${r.job.id}` : r.type === 'queue' ? `${r.title}, ${r.amount}` : `${r.mark} ${r.text}${r.act ? ` [${r.act.label}]` : ''}`));

test('an entry is marked by what came of it, and has the one button that helps', () => {
  equal(markOf(entry(1, 'download.done', '')), 'done');
  equal(markOf(entry(1, 'models.stayed', '')), 'plain', 'nothing moved');
  equal(markOf(entry(1, 'updates.checked', '', '', { job: 3, updates: 4 })), 'new');
  equal(markOf(entry(1, 'updates.checked', '', '', { job: 3, updates: 0 })), 'plain', 'a check that found nothing');
  equal(markOf(entry(1, 'identify.done', '', '', { job: 3, found: 2 })), 'done');
  equal(markOf(entry(1, 'identify.done', '', '', { job: 3, found: 0 })), 'plain');
  equal(markOf(entry(1, 'update.found', '')), 'new');

  const moved = entry(1, 'models.moved', '', '', { job: 8, undo: 1 });
  deepEqual(actOf(moved), { label: 'Undo', undo: 8 });
  equal(actOf(moved, { undone: new Set([8]) }), null, 'pressed once: it goes');
  equal(actOf(entry(1, 'models.moved', '', '', { job: 8 })), null, 'a move that can’t be undone');
  const done = entry(1, 'download.done', '', '', { download: 5 });
  equal(format(actOf(done, { downloads: [{ id: 5, state: 'done' }] }).go), '#/downloads/queue/done-today');
  equal(format(actOf(done).go), '#/downloads/history', 'one gone from the queue is in History');
  equal(format(actOf(entry(1, 'updates.checked', '', '', { updates: 4 })).go), '#/tidy/updates');
  equal(format(actOf(entry(1, 'identify.unproven', '', '', { job: 2, model: 41 })).go), '#/model/41');
  equal(format(actOf(entry(1, 'identify.done', '', '', { found: 0 })).go), '#/tidy/unidentified');
  equal(actOf(entry(1, 'library.exported', '')), null);
  // Each Show names where it goes.
  equal(actOf(done, { downloads: [{ id: 5, state: 'done' }] }).tip, 'Show in Downloads › Done today');
  equal(actOf(done).tip, 'Show in Downloads › History');
  equal(actOf(entry(1, 'update.found', '')).tip, 'Show in Settings › About');
  equal(actOf(entry(1, 'updates.checked', '', '', { updates: 4 })).tip, 'Show in Tidy up › Updates');
  equal(actOf(entry(1, 'identify.done', '', '', { found: 0 })).tip, 'Show in Tidy up › Unidentified');
});

test('the running jobs come first, then what happened under day heads, newest first', () => {
  const entries = [
    entry(5, 'download.done', 'Moonlit Forest 1.2 downloaded to loras / SDXL and checked.', at('13:52'), { download: 2 }),
    entry(4, 'models.moved', 'Moved 2 models to loras / SDXL / styles.', at('13:44'), { job: 8, undo: 1 }),
    entry(3, 'tend.applied', 'Applied a plan: linked 2 exact duplicates.', at('21:15', 1), { job: 7 }),
    entry(2, 'library.exported', 'The library was exported.', at('18:30', 3), { job: 6 }),
  ];
  const rows = listOf({ jobs: [job(9)], entries, now: NOW });
  deepEqual(shape(rows), [
    '# Running', 'job 9',
    '# Today', 'done Moonlit Forest 1.2 downloaded to loras / SDXL and checked. [Show]', 'done Moved 2 models to loras / SDXL / styles. [Undo]',
    '# Yesterday', 'done Applied a plan: linked 2 exact duplicates.',
    '# 9 Dec', 'done The library was exported.',
  ]);
  deepEqual(shape(listOf({ jobs: [job(9)], entries, item: 'running', now: NOW })), ['job 9'], 'Running lists the jobs alone, with no head to repeat its name');
  deepEqual(shape(listOf({ jobs: [job(9)], entries, tab: 'library', now: NOW })), ['# Today', 'done Moved 2 models to loras / SDXL / styles. [Undo]', '# 9 Dec', 'done The library was exported.'],
    'a tab lists what is about its part of the app');
  deepEqual(listOf({ entries: [], now: NOW }), [], 'nothing at all');
});

test('a download waiting on the person is told once, in its last failure’s place, until it is answered', () => {
  const failure = entry(7, 'download.failed', 'Juggernaut XL v10 didn’t download: Civitai only gives this file to signed-in accounts.', at('14:28'), { download: 1 });
  const older = entry(3, 'download.failed', 'Juggernaut XL v10 didn’t download: the server was busy.', at('11:00'), { download: 1 });
  const entries = [failure, older];
  let rows = listOf({ entries, downloads: [download(1)], now: NOW });
  deepEqual(shape(rows), ['# Today', 'needs-you Juggernaut XL v10 can’t download: Civitai only gives this file to signed-in accounts. [Add my key]',
    'plain Juggernaut XL v10 didn’t download: the server was busy.']);
  equal(rows[1].time, failure.time, 'at its failure’s time');
  equal(format(rows[1].act.go), '#/settings/accounts');
  deepEqual(shape(listOf({ entries, downloads: [download(1)], item: 'needs-you', now: NOW })),
    ['# Today', 'needs-you Juggernaut XL v10 can’t download: Civitai only gives this file to signed-in accounts. [Add my key]'], 'Needs you lists it alone');
  // Tried again: it doesn't wait on the person any more.
  rows = listOf({ entries, downloads: [download(1, { state: 'downloading', error: null })], now: NOW });
  deepEqual(shape(rows), ['# Running', 'Downloading 1 file, ', '# Today', 'plain Juggernaut XL v10 didn’t download: Civitai only gives this file to signed-in accounts.',
    'plain Juggernaut XL v10 didn’t download: the server was busy.']);
  // One with no folder, and one trying again by itself, which waits on no one.
  rows = listOf({ entries: [], downloads: [download(2, { state: 'needs_you', error: null, title: 'Aurora' }), download(3, { retryAt: at('15:30') })], now: NOW });
  deepEqual(shape(rows), ['# Today', 'needs-you Aurora needs a folder. [Choose a folder]']);
  equal(format(rows[1].act.go), '#/downloads/queue/needs-you', 'where its folder is chosen');
  // One that failed for another reason is shown where it can be tried again.
  rows = listOf({ entries: [], downloads: [download(4, { error: { code: 'not_found', message: 'The file is gone from the site.' } }), download(5, { error: null })], now: NOW });
  deepEqual(shape(rows), ['# Today', 'needs-you Juggernaut XL v10 can’t download: The file is gone from the site. [Show]', 'needs-you Juggernaut XL v10 can’t download. [Show]']);
  deepEqual(counts({ jobs: [job(1), job(2)], downloads: [download(2, { state: 'needs_you' }), download(3, { retryAt: at('15:30') }), download(4)] }), { running: 2, needs: 2 });
});

test('Running lists the download queue as one row while something downloads, and counts it', () => {
  const gb = 1024 ** 3;
  const downloads = [
    download(1, { state: 'downloading', error: null, size: 4 * gb, doneBytes: 1 * gb }),
    download(2, { state: 'downloading', error: null, size: 2 * gb, doneBytes: 0.5 * gb }),
    download(3, { state: 'queued', error: null, size: 2 * gb, doneBytes: 0 }),
    download(4, { state: 'done', error: null, size: 2 * gb, doneBytes: 2 * gb, finished: at('10:00') }),
    download(5, { state: 'done', error: null, size: 8 * gb, doneBytes: 8 * gb, finished: at('10:00', 1) }), // History's
  ];
  const rows = listOf({ jobs: [job(9)], downloads, item: 'running', now: NOW });
  deepEqual(shape(rows), ['job 9', 'Downloading 2 files, 3.5 of 10 GB'], 'the queue’s bar: what is in it today');
  equal(rows[1].fraction, 0.35);
  equal(format(rows[1].act.go), '#/downloads');
  equal(rows[1].act.tip, 'Show in Downloads');
  deepEqual(shape(listOf({ downloads, now: NOW })).slice(0, 2), ['# Running', 'Downloading 2 files, 3.5 of 10 GB'], 'under Everything too');
  deepEqual(shape(listOf({ downloads, tab: 'library', now: NOW })), [], 'a tab not about downloads leaves it out');
  deepEqual(shape(listOf({ downloads: downloads.slice(2), item: 'running', now: NOW })), [], 'nothing downloading: no row');
  deepEqual(counts({ jobs: [job(9)], downloads }), { running: 2, needs: 0 }, 'the sidebar counts the rows Running lists');
  deepEqual(counts({ downloads: downloads.slice(2) }), { running: 0, needs: 0 });
});

test('a job that failed with no entry of its own is told with its details; one stopped isn’t', () => {
  const failed = [
    job(12, { kind: 'move', state: 'failed', title: 'Moving 3 models', error: { code: 'conflict', message: 'A folder on the way is a file.' }, started: at('14:30'), finished: at('14:31') }),
    job(11, { kind: 'scan', state: 'failed', title: 'Scanning the library', error: { code: 'interrupted', message: '' }, finished: at('09:00') }),
    job(10, { kind: 'apply', state: 'failed', title: 'Applying the plan', error: { code: 'stale', message: 'It changed.' }, finished: at('08:00') }),
  ];
  const entries = [entry(4, 'tend.applied', 'Applied a plan: nothing was done.', at('08:00'), { job: 10 })];
  deepEqual(shape(listOf({ failed, entries, now: NOW }).filter((r) => r.type !== 'head')), [
    'problem Moving 3 models didn’t finish. A folder on the way is a file. [Details]',
    'problem Scanning the library was interrupted: the app closed while it ran. [Details]',
    'done Applied a plan: nothing was done.',
  ], 'a job with an entry is told by its entry');
  equal(failedWords(failed[1]), 'Scanning the library was interrupted: the app closed while it ran.');
  // Its details say why and when, not the sentence again; the code only
  // where the reason doesn't say it.
  const when = (j) => problemFacts({ ...j, error: { code: 'internal', message: '' } }).when;
  deepEqual(problemFacts(job(11, { state: 'failed', error: { code: 'interrupted', message: '' }, started: at('09:00'), finished: at('09:00') })),
    { why: 'The app closed while it ran.', when: '12 Dec 2026, 09:00', code: '' });
  equal(when(job(1, { started: at('09:00'), finished: null })), '12 Dec 2026, 09:00');
  equal(when(job(1, { started: at('09:00'), finished: at('09:04') })), '12 Dec 2026, 09:00 to 09:04');
  equal(when(job(1, { started: at('23:50', 1), finished: at('00:10') })), '11 Dec 2026, 23:50 to 12 Dec 2026, 00:10');
  equal(when(job(1, { started: null })), 'Didn’t start');
  deepEqual(problemFacts(failed[0]), { why: 'A folder on the way is a file.', when: '12 Dec 2026, 14:30 to 14:31', code: 'conflict' });
  equal(problemFacts(job(1, { error: { code: 'internal', message: '' } })).why, 'Something went wrong.');
});

test('a running job says the step it is on, and how far beside its bar', () => {
  deepEqual(jobLine(job(1)), ['glass_morph.safetensors'], 'the file it is on');
  equal(jobAmount(job(1)), '3 of 9');
  deepEqual(jobLine(job(1, { progress: { done: 9, total: 9, note: 'Fetching 6 pictures' } })), ['Fetching 6 pictures']);
  const scan = job(1, { kind: 'scan', progress: { done: 1200, total: 20000, note: 'Main/loras/moon.safetensors' } });
  deepEqual(jobLine(scan), ['Main/loras/moon.safetensors']);
  equal(jobAmount(scan), '1,200 of 20,000');
  equal(jobAmount(job(1, { progress: { done: 12, total: 9, note: '' } })), '9 of 9', 'never past its end');
  deepEqual(jobLine(job(1, { progress: { done: 2, total: 9, note: '' } })), [], 'the count says it all');
  deepEqual(jobLine(job(1, { state: 'queued', progress: null })), ['Waiting to start']);
  equal(jobAmount(job(1, { state: 'queued', progress: { done: 0, total: 9 } })), '', 'not started: no count');
  deepEqual(jobLine(job(1, { stopping: true })), ['Stopping…']);
  deepEqual(jobLine(job(1, { kind: 'scan', progress: null })), ['Starting']);
  equal(jobAmount(job(1, { kind: 'scan', progress: { done: 3, total: 0, note: 'Reading' } })), '', 'no end known');
});

// mountActivity mounts Activity in a panel of the page over a fake app,
// answering reads with what answers holds.
function mountActivity({ entries = [], jobs = [], failedJobs = [], downloads = [], undo = null, handle = null, item = 'everything', undoable = null } = {}) {
  const answers = { entries, jobs: failedJobs, undoable };
  const api = fakeApi((method, path, body) => {
    const own = handle?.(method, path, body);
    if (own !== undefined) return own;
    if (path.startsWith('/api/activity')) return { items: answers.entries };
    if (path.startsWith('/api/jobs?')) return { total: answers.jobs.length, offset: 0, items: answers.jobs };
    // By default every move whose entry offers Undo can still be undone.
    if (path === '/api/models/move/undo') return { jobs: answers.undoable ?? answers.entries.filter((e) => e.ref?.undo).map((e) => e.ref.job) };
    return {};
  });
  const listeners = new Map();
  const app = {
    api,
    actions: createActions(),
    stores: { jobs: createStore(jobs), downloads: createStore(downloads), route: createStore(route('activity', { item, tab: 'all' })) },
    went: [],
    problems: [],
    on(name, fn) {
      if (!listeners.has(name)) listeners.set(name, new Set());
      listeners.get(name).add(fn);
      return () => listeners.get(name).delete(fn);
    },
    emit: (name, data) => [...(listeners.get(name) ?? [])].forEach((fn) => fn(data)),
    go: (r) => app.went.push(typeof r === 'string' ? r : format(r)),
    problem: (text) => app.problems.push(text),
    run() {},
  };
  if (undo) app.actions.add({ id: 'model.undo-move', title: 'Undo the move', run: undo });
  const place = activityPlace(app);
  const panel = h('main', { class: 'panel' });
  const host = h('div', { class: 'frame-main' }, panel);
  host.style.height = '600px';
  host.style.width = '1100px';
  document.body.append(host);
  const view = place.mount(panel, app.stores.route.get());
  atEnd(() => {
    view.unmount();
    host.remove();
  });
  return { app, api, panel, view, answers, place };
}

const texts = (panel) => [...panel.querySelectorAll('.activity-text')].map((el) => el.textContent);
const frame = () => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));

test('Activity reads its entries whole once, joins what the stream told meanwhile, and reads again on a load', async () => {
  const today = new Date().toISOString();
  const { app, api, panel, answers } = mountActivity({ entries: [entry(2, 'library.exported', 'Exported.', today, { job: 1 })] });
  // Heard before the read's answer: kept, above what the read has.
  app.emit('activity.added', entry(3, 'models.deleted', 'Deleted 1 model.', today, { job: 2 }));
  await until(() => texts(panel).length === 2, 'the read');
  deepEqual(texts(panel), ['Deleted 1 model.', 'Exported.']);
  equal(api.calls.filter((c) => c.path.startsWith('/api/activity')).length, 1);
  equal(api.calls.find((c) => c.path.startsWith('/api/activity')).path, '/api/activity?limit=1000', 'the whole list the server keeps');
  app.emit('activity.added', entry(4, 'models.deleted', 'Deleted 2 models.', today, { job: 3 }));
  app.emit('activity.added', entry(4, 'models.deleted', 'Deleted 2 models.', today, { job: 3 }));
  await until(() => texts(panel).length === 3, 'the heard entry');
  deepEqual(texts(panel), ['Deleted 2 models.', 'Deleted 1 model.', 'Exported.'], 'newest first, each once');
  const arrived = panel.querySelector('.activity-entry');
  equal(arrived.classList.contains('is-new'), true, 'a row heard from the stream fades in');
  equal(panel.querySelectorAll('.is-new').length, 1, 'the rows read with the list don’t');
  const hover = (el) => el.dispatchEvent(new PointerEvent('pointerover', { bubbles: true }));
  hover(arrived.querySelector('.activity-text'));
  equal(arrived.querySelector('.activity-text').dataset.tip, undefined, 'a sentence that fits has no tooltip');
  // A load reads again: the server's list as it is now.
  answers.entries = [entry(5, 'download.done', 'Moonlit downloaded.', today, { download: 1 }), entry(4, 'models.deleted', 'Deleted 2 models.', today, { job: 3 }),
    entry(3, 'models.deleted', 'Deleted 1 model.', today, { job: 2 }), entry(2, 'library.exported', 'Exported.', today, { job: 1 })];
  app.emit('loaded');
  await until(() => texts(panel).length === 4, 'the read after the load');
  deepEqual(texts(panel), ['Moonlit downloaded.', 'Deleted 2 models.', 'Deleted 1 model.', 'Exported.']);
  const long = `Deleted ${'a model with a very long name, '.repeat(12)}and one more.`;
  app.emit('activity.added', entry(6, 'models.deleted', long, today, { job: 4 }));
  await until(() => texts(panel)[0] === long, 'the long entry');
  // As activity.css cuts it, which the test page doesn't load.
  Object.assign(panel.querySelector('.activity-text').style, { flex: '1 1 0', minWidth: '0', overflow: 'hidden' });
  hover(panel.querySelector('.activity-text'));
  equal(panel.querySelector('.activity-text').dataset.tip, long, 'one cut short is read whole in its tooltip');
});

test('Stop keeps focus while its job stops, can be pressed again when refused, and hands focus on when the job ends', async () => {
  let refuseNext = true;
  const { app, api, panel } = mountActivity({
    jobs: [job(1, { title: 'First' }), job(2, { title: 'Second' })],
    handle: (method, path) => {
      if (method !== 'POST') return undefined;
      if (refuseNext) {
        refuseNext = false;
        throw refuse(409, 'conflict', 'It has ended.');
      }
      return job(1, { stopping: true });
    },
  });
  await until(() => panel.querySelectorAll('.activity-stop').length === 2, 'the jobs');
  const stop = panel.querySelector('.activity-stop[data-stop="1"]');
  stop.focus();
  stop.click();
  await until(() => app.problems.length === 1, 'the refusal said');
  await frame();
  equal(panel.querySelector('.activity-stop[data-stop="1"]').getAttribute('aria-disabled'), null, 'refused: it can be pressed again');
  panel.querySelector('.activity-stop[data-stop="1"]').click();
  await settled();
  const pressed = panel.querySelector('.activity-stop[data-stop="1"]');
  equal(pressed.getAttribute('aria-disabled'), 'true', 'stopping: it can’t be pressed twice');
  equal(document.activeElement, pressed, 'focus stays on it');
  equal(api.calls.filter((c) => c.method === 'POST').map((c) => c.path).join(), '/api/jobs/1/stop,/api/jobs/1/stop');
  // The job says it is stopping, then ends.
  app.stores.jobs.set([job(1, { title: 'First', stopping: true }), job(2, { title: 'Second' })]);
  await frame();
  equal(document.activeElement, panel.querySelector('.activity-stop[data-stop="1"]'), 'drawn again, the same Stop keeps focus');
  equal(panel.querySelector('.activity-job-line').textContent, 'Stopping…');
  equal(panel.querySelector('.activity-stop[data-stop="1"]').dataset.tipWhy, 'It stops once the file in hand is done.');
  app.stores.jobs.set([job(2, { title: 'Second' })]);
  await frame();
  await frame();
  equal(panel.contains(document.activeElement) && document.activeElement !== document.body, true, 'focus stays in the list, never on the page');
  equal(document.activeElement.closest('.activity-row')?.dataset.key, 'job-2', 'on the row in its place');
});

test('Undo is pressed once: the move goes back through the one action, and the button goes', async () => {
  const undone = [];
  const today = new Date().toISOString();
  const { panel } = mountActivity({
    entries: [entry(4, 'models.moved', 'Moved 2 models to loras / SDXL / styles.', today, { job: 8, undo: 1 })],
    undo: (ctx) => undone.push(ctx.job),
  });
  await until(() => panel.querySelector('.activity-act'), 'the entry');
  equal(panel.querySelector('.activity-act').textContent, 'Undo');
  panel.querySelector('.activity-act').click();
  panel.querySelector('.activity-act')?.click();
  await frame();
  deepEqual(undone, [8], 'once');
  equal(panel.querySelector('.activity-act'), null, 'it goes');
});

test('Activity’s Undo for a move is the Library’s action, never one of its own', () => {
  const { app } = mountActivity();
  equal(app.actions.get('model.undo-move'), null, 'it adds none');
  const theirs = () => {};
  const other = mountActivity({ undo: theirs });
  equal(other.app.actions.get('model.undo-move').run, theirs, 'the one there kept');
});

test('the tabs sort Everything alone, and the crumb leads with the item’s own shape', async () => {
  const today = new Date().toISOString();
  const everything = mountActivity({ entries: [entry(1, 'library.exported', 'Exported.', today)] });
  await until(() => texts(everything.panel).length === 1, 'the entry');
  equal(Boolean(everything.panel.querySelector('.panel-tabs')), true, 'Everything has its tabs');
  equal(Boolean(everything.panel.querySelector('.crumbs-icon .state')), false, 'the tray');
  equal(everything.panel.querySelector('.panel-bar-words').textContent, '', 'no words in the bar');
  everything.view.update(route('activity', { item: 'running', tab: 'all' }));
  await frame();
  equal(everything.panel.querySelector('.panel-tabs'), null, 'Running has none');
  equal(Boolean(everything.panel.querySelector('.crumbs-icon .state-working:not(.is-turning)')), true, 'Running’s circle, standing still');
  equal(everything.panel.querySelector('.crumbs-here').textContent, 'Running');
  everything.view.update(route('activity', { item: 'needs-you', tab: 'all' }));
  await frame();
  equal(everything.panel.querySelector('.panel-tabs'), null, 'Needs you has none');
  equal(Boolean(everything.panel.querySelector('.crumbs-icon .state-needs-you')), true);
  everything.view.update(route('activity', { item: 'everything', tab: 'all' }));
  await frame();
  equal(Boolean(everything.panel.querySelector('.panel-tabs')), true, 'back with Everything');
});

test('the queue’s row follows the downloads, and its Show leads to Downloads', async () => {
  const mb = 1024 ** 2;
  const going = (doneBytes) => download(1, { state: 'downloading', error: null, size: 100 * mb, doneBytes });
  const { app, panel } = mountActivity({ item: 'running', downloads: [going(10 * mb)] });
  await until(() => panel.querySelector('.activity-queue'), 'the queue’s row');
  const row = panel.querySelector('.activity-queue');
  equal(row.querySelector('.activity-job-name').textContent, 'Downloading 1 file');
  equal(row.querySelector('.activity-amount').textContent, '10 of 100 MB');
  app.stores.downloads.set([going(60 * mb)]);
  await until(() => row.querySelector('.activity-amount').textContent === '60 of 100 MB', 'moved on, in place');
  equal(panel.querySelector('.activity-queue'), row, 'the same row');
  equal(row.querySelector('.activity-act').dataset.tip, 'Show in Downloads');
  row.querySelector('.activity-act').click();
  deepEqual(app.went, ['#/downloads']);
  app.stores.downloads.set([download(1, { state: 'done', error: null, size: 100 * mb, doneBytes: 100 * mb })]);
  await until(() => !panel.querySelector('.activity-queue'), 'gone once nothing downloads');
});

test('nothing yet, a read that fails, and a filter with nothing in it each say so', async () => {
  const empty = mountActivity();
  await until(() => empty.panel.querySelector('.empty-title'), 'the empty list');
  equal(empty.panel.querySelector('.empty-title').textContent, 'Nothing has happened yet');
  equal(empty.panel.querySelector('.panel-tabs'), null, 'no tabs over nothing at all');
  equal(empty.panel.querySelector('.empty-words').textContent, 'What the app does shows here.');

  let fail = true;
  const failing = mountActivity({ handle: (m, path) => {
    if (path.startsWith('/api/activity') && fail) throw refuse(500, 'internal', 'The database couldn’t be read.');
    return undefined;
  } });
  await until(() => failing.panel.querySelector('.empty-title'), 'the failure');
  equal(failing.panel.querySelector('.empty-title').textContent, 'Activity couldn’t be read');
  equal(failing.panel.querySelector('.empty-words').textContent, 'The database couldn’t be read.');
  fail = false;
  failing.panel.querySelector('.empty .button-main').click();
  await until(() => failing.panel.querySelector('.empty-title')?.textContent === 'Nothing has happened yet', 'read again');

  const running = mountActivity({ item: 'running', entries: [entry(1, 'library.exported', 'Exported.', new Date().toISOString())] });
  await until(() => running.panel.querySelector('.rows-none'), 'the line');
  equal(running.panel.querySelector('.rows-none span').textContent, 'Nothing is running.');
  running.panel.querySelector('.rows-none button').click();
  deepEqual(running.app.went, ['#/activity']);
});

test('a read overtaken by a newer one is dropped, and 1,000 entries keep at most 80 rows in the page', async () => {
  const today = Date.now();
  const many = Array.from({ length: 1000 }, (_, i) => entry(1000 - i, 'library.exported', `Export ${1000 - i}.`, new Date(today - i * 1000).toISOString()));
  let held = null;
  let reads = 0;
  const { app, panel } = mountActivity({ handle: (m, path) => {
    if (!path.startsWith('/api/activity')) return undefined;
    reads++;
    if (reads === 1) return { items: [entry(1, 'library.exported', 'The first read.', new Date(today).toISOString())] };
    // The second read answers last, with what the list held before.
    if (reads === 2) return new Promise((resolve) => (held = () => resolve({ items: [entry(1, 'library.exported', 'An old answer.', new Date(today).toISOString())] })));
    return { items: many };
  } });
  await until(() => texts(panel)[0] === 'The first read.', 'the first read');
  app.emit('loaded');
  await until(() => held, 'the second read on its way');
  app.emit('loaded');
  await until(() => texts(panel)[0] === 'Export 1000.', 'the third read');
  held();
  await settled();
  await frame();
  equal(texts(panel)[0], 'Export 1000.', 'the overtaken answer is dropped');
  const rows = panel.querySelectorAll('.vlist-slot').length;
  equal(rows > 0 && rows <= 80, true, `${rows} rows in the page`);
});

test('the list is one Tab stop: only the focused row and its own button are stops', async () => {
  const today = Date.now();
  const entries = Array.from({ length: 6 }, (_, i) => entry(10 - i, 'models.moved', `Moved model ${10 - i}.`, new Date(today - i * 1000).toISOString(), { job: 20 - i, undo: 1 }));
  const { panel } = mountActivity({ entries });
  await until(() => panel.querySelectorAll('.activity-act').length === 6, 'the entries');
  const stops = () => [...panel.querySelectorAll('.activity-row, .activity-act')].filter((el) => el.tabIndex >= 0).map((el) => el.closest('.activity-row').dataset.key + (el.matches('button') ? ' button' : ''));
  deepEqual(stops(), ['entry-10', 'entry-10 button'], 'the first row and its Undo');
  panel.querySelector('.activity-row[data-key="entry-10"]').focus();
  document.activeElement.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true, cancelable: true }));
  await frame();
  deepEqual(stops(), ['entry-9', 'entry-9 button'], 'the buttons follow the focused row');
});

test('Undo pressed with the pointer leaves focus on its own row when it goes', async () => {
  const today = Date.now();
  const entries = Array.from({ length: 6 }, (_, i) => entry(10 - i, 'models.moved', `Moved model ${10 - i}.`, new Date(today - i * 1000).toISOString(), { job: 20 - i, undo: 1 }));
  const { panel } = mountActivity({ entries, undo: () => {} });
  await until(() => panel.querySelectorAll('.activity-act').length === 6, 'the entries');
  panel.querySelector('.activity-row[data-key="entry-10"]').focus();
  const undo = panel.querySelector('.activity-row[data-key="entry-7"] .activity-act');
  undo.focus(); // as a press by the pointer gives it
  undo.click();
  await frame();
  equal(panel.querySelector('.activity-row[data-key="entry-7"] .activity-act'), null, 'it goes');
  equal(document.activeElement.dataset.key, 'entry-7', 'focus is on the pressed row');
});

test('Undo is offered only on a move the server can still take back', async () => {
  const today = Date.now();
  const moved = (id, job) => entry(id, 'models.moved', `Moved model ${id}.`, new Date(today - (10 - id) * 1000).toISOString(), { job, undo: 1 });
  // Move 21 was undone before the page was loaded again; 20 is past the last kept.
  const { app, api, panel, answers } = mountActivity({ entries: [moved(3, 22), moved(2, 21), moved(1, 20)], undoable: [22] });
  await until(() => texts(panel).length === 3, 'the entries');
  const undos = () => [...panel.querySelectorAll('.activity-act')].map((b) => b.closest('.activity-row').dataset.key);
  deepEqual(undos(), ['entry-3'], 'only the one that can be');
  // A new move is offered at once; the server, read again, has let the oldest go.
  const reads = () => api.calls.filter((c) => c.path === '/api/models/move/undo').length;
  const before = reads();
  answers.undoable = [23];
  app.emit('activity.added', moved(4, 23));
  await until(() => reads() === before + 1 && undos().length === 1 && undos()[0] === 'entry-4', 'read again');
  deepEqual(undos(), ['entry-4']);
  // A model gone takes its moves' Undo with it.
  answers.undoable = [];
  app.emit('models.removed', { ids: [5] });
  await until(() => undos().length === 0, 'read again on a model gone');
});

test('a move heard while the list is first read keeps its Undo, the undo list read again', async () => {
  const today = new Date().toISOString();
  // The read's undo list is answered before the move ends; asked again, the
  // server can undo it.
  let undoReads = 0;
  const { app, panel } = mountActivity({ handle: (method, path) => {
    if (path === '/api/models/move/undo') return { jobs: undoReads++ === 0 ? [] : [23] };
    return undefined;
  } });
  app.emit('activity.added', entry(4, 'models.moved', 'Moved model 4.', today, { job: 23, undo: 1 }));
  await until(() => texts(panel).length === 1, 'the read');
  const undos = () => [...panel.querySelectorAll('.activity-act')].map((b) => b.closest('.activity-row').dataset.key);
  await until(() => undos().length === 1, 'its Undo');
  deepEqual(undos(), ['entry-4']);
});

test('a reader scrolled down keeps their place as entries arrive; one at the top sees them arrive', async () => {
  const today = Date.now();
  const exported = (id) => entry(id, 'library.exported', `Export ${id}.`, new Date(today - (100 - id) * 1000).toISOString());
  const { app, panel } = mountActivity({ entries: Array.from({ length: 40 }, (_, i) => exported(50 - i)) });
  await until(() => texts(panel).length > 5, 'the entries');
  const scroller = panel.querySelector('.activity-list');
  scroller.scrollTop = 400;
  await frame();
  const rowY = (key) => panel.querySelector(`.activity-row[data-key="${key}"]`)?.getBoundingClientRect().top;
  const seen = [...panel.querySelectorAll('.activity-row')].filter((el) => el.getBoundingClientRect().top >= scroller.getBoundingClientRect().top)
    .sort((a, b) => a.getBoundingClientRect().top - b.getBoundingClientRect().top)[0].dataset.key;
  const y = rowY(seen);
  for (let id = 51; id <= 55; id++) app.emit('activity.added', exported(id));
  await frame();
  equal(rowY(seen), y, 'the row read stays where it was');
  scroller.scrollTop = 0;
  await frame();
  app.emit('activity.added', exported(56));
  await frame();
  equal(scroller.scrollTop, 0, 'at the top');
  equal(texts(panel)[0], 'Export 56.', 'the entry arrives in view');
});

test('coming back to Activity finds the list where it was left, its focused row there', async () => {
  const today = Date.now();
  const exported = (id) => entry(id, 'library.exported', `Export ${id}.`, new Date(today - (100 - id) * 1000).toISOString());
  const { app, panel, view, place } = mountActivity({ entries: Array.from({ length: 40 }, (_, i) => exported(50 - i)) });
  await until(() => texts(panel).length > 5, 'the entries');
  const scroller = () => panel.querySelector('.activity-list');
  scroller().scrollTop = 500;
  await frame();
  const row = panel.querySelector('.activity-row[data-key="entry-35"]');
  row.querySelector('.activity-text').click(); // the row takes focus
  const y = row.getBoundingClientRect().top;
  view.unmount();
  panel.replaceChildren();
  app.emit('activity.added', exported(51)); // heard while away
  const again = place.mount(panel, app.stores.route.get());
  again.home()?.focus({ preventScroll: true });
  equal(document.activeElement.dataset?.key, 'entry-35', 'focus on the row it was on');
  equal(document.activeElement.getBoundingClientRect().top, y, 'where it was');
  // Gone to another filter and back: it starts at the top.
  again.update(route('activity', { item: 'everything', tab: 'library' }));
  await frame();
  equal(scroller().scrollTop, 0);
});

test('focus never falls to the page as Activity’s tab row goes, nor when it is arrived on before it is read', async () => {
  // Running, arrived on before the read: the first drawing with a control takes focus.
  const running = mountActivity({ item: 'running' });
  document.activeElement?.blur();
  running.view.home()?.focus();
  await until(() => document.activeElement?.textContent === 'Show everything', 'on Show everything, once read');
  // Everything with nothing at all, from Downloads' tab: All chosen takes the
  // tab row away, and focus goes to Add a model.
  const { app, panel, view } = mountActivity();
  app.stores.route.set(route('activity', { item: 'everything', tab: 'downloads' }));
  view.update(route('activity', { item: 'everything', tab: 'downloads' }));
  await until(() => panel.querySelector('.pill-tab[aria-selected="true"]')?.textContent.startsWith('Downloads'), 'on Downloads’ tab');
  await until(() => panel.querySelector('.activity-aside button'), 'its line');
  const all = panel.querySelector('.pill-tab');
  all.focus();
  view.update(route('activity', { item: 'everything', tab: 'all' }));
  await until(() => !panel.querySelector('.panel-tabs')?.isConnected, 'the tab row gone');
  await until(() => document.activeElement?.textContent === 'Add a model', 'on Add a model, not the page');
});
