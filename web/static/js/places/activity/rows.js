// What Activity lists (docs/design.md, "Activity"), worked out from what the
// page holds, with no elements: the jobs running and the download queue
// while it downloads, then what happened under day heads, newest first. Each
// entry has a mark that says what came of it (needs-you, a ring: waiting on
// the person; done; new; plain, a faint ring: nothing changed; problem: a
// job that failed) and at most one button where it helps (Add my key, Show,
// Undo, Details). A download that waits on the person is listed from the
// queue as it is now, in the place of its last failure's entry, so it is
// told once and leaves Needs you as soon as it is answered.

import { counted, dateTime, day, hourMinute, part } from '../../core/format.js';
import { route } from '../../frame/routes.js';

// The tabs: which part of the app an entry or a job is about. An app update
// is in All only.
const ENTRY_TABS = [
  ['download.', 'downloads'],
  ['models.', 'library'], ['library.', 'library'], ['outputs.', 'library'], ['civitai.', 'library'],
  ['tend.', 'tidy'], ['updates.', 'tidy'], ['identify.', 'tidy'],
];
const JOB_TABS = {
  scan: 'library', move: 'library', delete: 'library', offload: 'library', 'bring-back': 'library', export: 'library', restore: 'library', outputs: 'library', sidecars: 'library', hash: 'library', 'civitai-again': 'library',
  apply: 'tidy', rule: 'tidy', 'update-check': 'tidy', identify: 'tidy', 'identify-all': 'tidy',
};

export const tabOfEntry = (kind) => ENTRY_TABS.find(([p]) => kind.startsWith(p))?.[1] ?? '';
export const tabOfJob = (kind) => JOB_TABS[kind] ?? '';

// What came of an entry, by its kind and what its ref counts.
const DONE = new Set(['download.done', 'models.moved', 'models.deleted', 'models.offloaded', 'models.brought', 'tend.applied', 'library.exported', 'library.restored',
  'update.done', 'update.ready', 'civitai.again']);

export function markOf(e) {
  if (DONE.has(e.kind)) return 'done';
  if (e.kind === 'identify.done' && e.ref?.found > 0) return 'done';
  if (e.kind === 'update.found' || (e.kind === 'updates.checked' && e.ref?.updates > 0)) return 'new';
  return 'plain';
}

// The codes a key or a token answers (internal/source): Add my key.
const KEY_CODES = new Set(['token_needed', 'token_rejected']);

// A button that goes somewhere names where in its tooltip: five rows say
// Show, each leading somewhere else.
const go = (label, to, tip) => ({ label, go: to, tip });
const needsYouTab = route('downloads', { item: 'queue', tab: 'needs-you' });

// actOf is an entry's one button, or null: {label, go: route, tip} or
// {label, undo: job}. undone holds the moves whose Undo was pressed; undoable the
// moves the server can still take back (null until it is known).
export function actOf(e, { downloads = [], undone = new Set(), undoable = null } = {}) {
  const ref = e.ref ?? {};
  switch (e.kind) {
    case 'download.done':
      return downloads.some((d) => d.id === ref.download && d.state === 'done')
        ? go('Show', route('downloads', { item: 'queue', tab: 'done-today' }), 'Show in Downloads › Done today')
        : go('Show', route('downloads', { item: 'history' }), 'Show in Downloads › History');
    case 'models.moved':
      return ref.undo && ref.job && !undone.has(ref.job) && (!undoable || undoable.has(ref.job)) ? { label: 'Undo', undo: ref.job } : null;
    case 'updates.checked':
      return ref.updates > 0 ? go('Show', route('tidy', { item: 'updates' }), 'Show in Tidy up › Updates') : null;
    case 'update.found':
    case 'update.ready':
      return go('Show', route('settings', { item: 'about' }), 'Show in Settings › About');
    case 'identify.unproven':
      return ref.model ? go('Show', route('model', { id: ref.model }), 'Show the model') : null;
    case 'identify.done':
      return ref.found > 0 ? null : go('Show', route('tidy', { item: 'unidentified' }), 'Show in Tidy up › Unidentified');
  }
  return null;
}

// needsYou: a download waiting on the person: for a folder, or failed and
// not trying again by itself.
export const needsYou = (d) => d.state === 'needs_you' || (d.state === 'failed' && !d.retryAt);

// needRow is a download that waits on the person, as a row: its sentence,
// its button, and when, from its last failure's entry where there is one.
export function needRow(d, entry = null) {
  const title = d.title || d.file;
  // Its ring says it waits: the words say what for, and the button what
  // answers it.
  const text = d.state === 'needs_you'
    ? `${title} needs a folder.`
    : d.error?.message ? `${title} can’t download: ${d.error.message}` : `${title} can’t download.`;
  const act = d.state === 'needs_you' ? go('Choose a folder', needsYouTab, 'In Downloads › Needs you')
    : KEY_CODES.has(d.error?.code) ? go('Add my key', route('settings', { item: 'accounts' }), 'In Settings › Accounts')
      : go('Show', needsYouTab, 'Show in Downloads › Needs you');
  return { type: 'entry', key: `download-${d.id}`, tab: 'downloads', mark: 'needs-you', text, act, needs: true,
    time: entry?.time ?? d.finished ?? d.started ?? d.created };
}

// A job that ended badly and left no entry of its own (one refused as it
// started): told here, as its problem message says, with its details.
export const STOPPED = new Set(['stopped', 'app_stopping']);
export const failedJob = (j) => j.state === 'failed' && Boolean(j.error) && !STOPPED.has(j.error.code);

export function failedWords(j) {
  if (j.error.code === 'interrupted') return `${j.title} was interrupted: the app closed while it ran.`;
  return `${j.title} didn’t finish. ${j.error.message}`.trim();
}

// problemFacts is what a problem's details say under its title: why, when
// it ran, and its code where the reason doesn't say it already.
export function problemFacts(j) {
  const interrupted = j.error.code === 'interrupted';
  const why = interrupted ? 'The app closed while it ran.' : j.error.message || 'Something went wrong.';
  let when = 'Didn’t start';
  if (j.started) {
    const from = dateTime(j.started);
    const to = j.finished ? dateTime(j.finished) : from;
    const sameDay = !j.finished || new Date(j.started).toDateString() === new Date(j.finished).toDateString();
    when = to === from ? from : sameDay ? `${from} to ${hourMinute(j.finished)}` : `${from} to ${to}`;
  }
  return { why, when, code: interrupted ? '' : j.error.code ?? '' };
}

// jobLine is what a running job says under its title, as facts (ui/rows.js's
// facts): the step it is on. How far it has got is the bar's, in words
// beside it (jobAmount).
export function jobLine(j, { stopping = false } = {}) {
  if (stopping || j.stopping) return ['Stopping…'];
  if (j.state === 'queued') return ['Waiting to start'];
  const p = j.progress;
  if (p?.note) return [p.note];
  return p?.total > 0 ? [] : ['Starting'];
}

// jobAmount is how far a job has got in words, "3 of 9", or '' with no end
// known.
export function jobAmount(j) {
  const p = j.progress;
  if (j.state !== 'running' || !(p?.total > 0)) return '';
  return `${Math.min(p.done, p.total).toLocaleString('en-GB')} of ${p.total.toLocaleString('en-GB')}`;
}

// fraction is how far a job has got, 0 to 1, or null with no end known.
export const fraction = (j) => (j.state === 'running' && j.progress?.total > 0 ? Math.min(1, j.progress.done / j.progress.total) : null);

// The download queue in Running: one row while something downloads, so
// Running is everything the app is doing; the queue itself is Downloads'.
// Its bar is the queue's as Downloads' bar has it: what is in the queue
// today, done today included, by the files with a size.
const IN_QUEUE = new Set(['downloading', 'needs_you', 'failed', 'waiting', 'paused', 'queued']);
const downloading = (downloads) => downloads.filter((d) => d.state === 'downloading').length;

export function queueRow(downloads, now = Date.now()) {
  const n = downloading(downloads);
  if (!n) return null;
  const midnight = new Date(now).setHours(0, 0, 0, 0);
  let done = 0;
  let total = 0;
  for (const d of downloads) {
    const today = IN_QUEUE.has(d.state) || (d.state === 'done' && Date.parse(d.finished) >= midnight);
    if (!today || !(d.size > 0)) continue;
    total += d.size;
    done += d.state === 'done' ? d.size : Math.min(d.doneBytes ?? 0, d.size);
  }
  return { type: 'queue', key: 'queue', tab: 'downloads', title: `Downloading ${counted(n, 'file')}`,
    amount: total ? part(done, total).replace(' / ', ' of ') : '', fraction: total ? done / total : null,
    act: go('Show', route('downloads', { item: 'queue', tab: 'all' }), 'Show in Downloads') };
}

// counts are the sidebar's: the rows Running lists (the jobs running or
// waiting, and the queue while it downloads), and what waits on the person.
export function counts({ jobs = [], downloads = [] }) {
  return { running: jobs.length + (downloading(downloads) ? 1 : 0), needs: downloads.filter(needsYou).length };
}

// listOf answers Activity's rows for the sidebar's item ('everything',
// 'running', 'needs-you') and the tab ('all', 'downloads', 'library',
// 'tidy'): heads ({type: 'head', key, title, state}), jobs ({type: 'job',
// key, job}), the queue (queueRow) and entries ({type: 'entry', key, text, time, mark, act, entry
// | job}). entries are newest first, as the server lists them. A head has
// no count: how many happened on a day tells nothing, and the sidebar counts
// what runs.
export function listOf({ jobs = [], failed = [], entries = [], downloads = [], item = 'everything', tab = 'all', undone = new Set(), undoable = null, now = Date.now() }) {
  const inTab = (t) => tab === 'all' || t === tab;
  const out = [];
  if (item !== 'needs-you') {
    const running = jobs.filter((j) => inTab(tabOfJob(j.kind)));
    const queue = inTab('downloads') ? queueRow(downloads, now) : null;
    // Under Running itself a head would repeat the crumb above it.
    if ((running.length || queue) && item !== 'running') out.push({ type: 'head', key: 'head-running', title: 'Running', state: 'working' });
    for (const j of running) out.push({ type: 'job', key: `job-${j.id}`, job: j });
    if (queue) out.push(queue);
  }
  if (item === 'running') return out;

  // What waits on the person takes its last failure's place.
  const waiting = downloads.filter(needsYou);
  const lastFailure = new Map();
  for (const e of entries) {
    if (e.kind === 'download.failed' && !lastFailure.has(e.ref?.download)) lastFailure.set(e.ref?.download, e);
  }
  const replaced = new Set(waiting.map((d) => lastFailure.get(d.id)).filter(Boolean));
  let rows = waiting.map((d) => needRow(d, lastFailure.get(d.id)));
  if (item !== 'needs-you') {
    const told = new Set(entries.map((e) => e.ref?.job).filter(Boolean));
    for (const e of entries) {
      if (replaced.has(e)) continue;
      rows.push({ type: 'entry', key: `entry-${e.id}`, tab: tabOfEntry(e.kind), mark: markOf(e), text: e.text, time: e.time, act: actOf(e, { downloads, undone, undoable }), entry: e });
    }
    for (const j of failed) {
      if (told.has(j.id)) continue;
      rows.push({ type: 'entry', key: `failed-${j.id}`, tab: tabOfJob(j.kind), mark: 'problem', text: failedWords(j), time: j.finished ?? j.created,
        act: { label: 'Details', details: true }, job: j });
    }
  }
  rows = rows.filter((r) => inTab(r.tab));
  // Newest first; the same time keeps the server's order (an entry's id).
  rows = rows.map((r, i) => ({ r, i, t: Date.parse(r.time) || 0 })).sort((a, b) => b.t - a.t || a.i - b.i).map((x) => x.r);
  let at = -1;
  for (const r of rows) {
    const title = day(r.time, now);
    if (at < 0 || out[at].title !== title) {
      at = out.length;
      out.push({ type: 'head', key: `head-${title}`, title });
    }
    out.push(r);
  }
  return out;
}
