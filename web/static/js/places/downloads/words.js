// Downloads' words and groups (docs/design.md, "Downloads"): which group a
// download is in, what its row says and the one button that answers it, the
// bar's line, the pane's steps and parts, Cancel's, History's days and the
// log's lines. No elements here: what is drawn is drawn from these.

import { NONE, about, bytes, count, hourMinute, part, serviceName, speed, timeOfDay } from '../../core/format.js';

const MINUTE = 60000;
const DAY = 86400000;
const WEEKDAYS = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'];
const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

// The groups, in the order the queue shows them, each with its state's
// shape.
export const GROUPS = [
  { id: 'downloading', title: 'Downloading', state: 'working' },
  { id: 'checking', title: 'Checking', state: 'checking' },
  { id: 'needs', title: 'Needs you', state: 'needs-you' },
  { id: 'waiting', title: 'Waiting', state: 'waiting' },
  { id: 'paused', title: 'Paused', state: 'paused' },
  { id: 'next', title: 'Up next', state: 'waiting' },
  { id: 'done', title: 'Done today', state: 'done' },
];

// The tabs, and the groups each shows.
export const TABS = [
  { id: 'all', label: 'All', groups: GROUPS.map((g) => g.id) },
  { id: 'needs-you', label: 'Needs you', groups: ['needs'] },
  { id: 'done-today', label: 'Done today', groups: ['done'] },
];

export const nameOf = (d) => d.title || d.file || NONE;

// cutToFit cuts a name to the room it has, as width(text) measures it:
// whole when it fits, else an ellipsis in its middle, its last keep
// characters whole (the extension and a word) and as much of its start as
// fits before them; whole characters, a code point each.
export function cutToFit(name, room, width, keep = 16) {
  const cs = [...name];
  if (cs.length <= keep || width(name) <= room) return name;
  const end = cs.slice(cs.length - keep).join('');
  let lo = 0;
  let hi = cs.length - keep;
  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1;
    if (width(`${cs.slice(0, mid).join('')}…${end}`) <= room) lo = mid;
    else hi = mid - 1;
  }
  return `${cs.slice(0, lo).join('')}…${end}`;
}

// startOfDay is local midnight of the day t is in.
export function startOfDay(t) {
  const d = new Date(t);
  return new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
}

const ms = (t) => (t ? new Date(t).getTime() : NaN);
const retrying = (d, now) => d.state === 'failed' && ms(d.retryAt) > now;

// checking is a download whose bytes are all in, its hash catching up.
export const checking = (d) => d.state === 'downloading' && ((d.size > 0 && d.doneBytes >= d.size) || /SHA256/.test(d.note ?? ''));

// groupOf is the queue's group a download is in, or '' for none: one
// finished before today, or cancelled, is History's.
export function groupOf(d, now = Date.now()) {
  switch (d.state) {
    case 'downloading':
      return checking(d) ? 'checking' : 'downloading';
    case 'needs_you':
      return 'needs';
    case 'failed':
      return retrying(d, now) ? 'waiting' : 'needs';
    case 'waiting':
      return 'waiting';
    case 'paused':
      return 'paused';
    case 'queued':
      return 'next';
    case 'done':
      return ms(d.finished) >= startOfDay(now) ? 'done' : '';
  }
  return '';
}

// byOrder sorts downloads as the queue lists them: by position, then id.
export const byOrder = (a, b) => a.position - b.position || a.id - b.id;

// grouped answers the queue's groups for a tab: [{group, items}], each in
// order (Done today newest first), empty groups left out.
export function grouped(downloads, tab = 'all', now = Date.now()) {
  const want = (TABS.find((t) => t.id === tab) ?? TABS[0]).groups;
  const by = new Map(GROUPS.map((g) => [g.id, []]));
  for (const d of [...downloads].sort(byOrder)) by.get(groupOf(d, now))?.push(d);
  by.get('done').sort((a, b) => ms(b.finished) - ms(a.finished) || b.id - a.id);
  return GROUPS.filter((g) => want.includes(g.id) && by.get(g.id).length).map((g) => ({ group: g, items: by.get(g.id) }));
}

// tabCounts counts each tab's downloads.
export function tabCounts(downloads, now = Date.now()) {
  const n = Object.fromEntries(GROUPS.map((g) => [g.id, 0]));
  for (const d of downloads) {
    const g = groupOf(d, now);
    if (g) n[g]++;
  }
  return Object.fromEntries(TABS.map((t) => [t.id, t.groups.reduce((s, g) => s + n[g], 0)]));
}

// inWords is a wait as a sentence ends it: "10 s", "2 min".
export function inWords(at, now = Date.now()) {
  const s = Math.max(0, Math.round((ms(at) - now) / 1000));
  return s < 90 ? `${s} s` : `${Math.round(s / 60)} min`;
}

// ofWords is a part of a whole as a sentence says it: "4.6 of 6.5 GB".
export const ofWords = (done, total) => part(done, total).replace(' / ', ' of ');

// whereWords names a download's folder as the library writes folders:
// "loras / SDXL", the library folder first where there are several.
export function whereWords(dest, roots = []) {
  if (!dest) return '';
  const root = roots.find((r) => r.id === dest.root);
  const path = dest.path.split('/').filter(Boolean).join(' / ');
  if (!root) return path || 'a library folder that was removed';
  if (roots.length > 1) return path ? `${root.label} › ${path}` : root.label;
  return path || root.label;
}

// siteOf is what a download comes from as people know it: its service's
// name, else its link's host.
export const siteOf = (d) => serviceName(d.source) ?? d.host ?? 'the server';

// keyWords is what a service signs in with.
const keyWord = (d) => (d.source === 'huggingface' ? 'token' : 'key');

// What a failure that waits for the person says, and the one button that
// answers it: key (Settings › Accounts), page (its service's page), retry.
const NEEDS = {
  token_needed: (d) => (serviceName(d.source)
    ? { line: `${siteOf(d)} only gives this file to signed-in accounts.`, button: { label: `Add my ${siteOf(d)} ${keyWord(d)}`, act: 'key' } }
    : { line: 'The server asks for a sign-in the app doesn’t have.', button: { label: 'Try again', act: 'retry' } }),
  token_rejected: (d) => (serviceName(d.source)
    ? { line: `${siteOf(d)} didn’t take your ${keyWord(d)}.`, button: { label: `Change my ${siteOf(d)} ${keyWord(d)}`, act: 'key' } }
    : { line: 'The server didn’t take the sign-in.', button: { label: 'Try again', act: 'retry' } }),
  gated: (d) => ({ line: `${siteOf(d)} asks you to accept the terms on its page.`, button: { label: 'Open its page', act: 'page' } }),
  early_access: (d) => ({ line: `${siteOf(d)} gives this file to its supporters first, for now.`, button: { label: 'Open its page', act: 'page' } }),
  paid: (d) => ({ line: `${siteOf(d)} sells this file.`, button: { label: 'Open its page', act: 'page' } }),
  hash_mismatch: () => ({ line: 'The file didn’t match the hash its page lists, so it was set aside.', button: { label: 'Try again', act: 'retry' } }),
  size_mismatch: () => ({ line: 'The file came at another size than its page said.', button: { label: 'Try again', act: 'retry' } }),
  web_page: () => ({ line: 'A web page came instead of the file.', button: { label: 'Try again', act: 'retry' } }),
  no_space: () => ({ line: 'There isn’t room for it on its drive.', button: { label: 'Try again', act: 'retry' } }),
  file_too_large: () => ({ line: 'The server says it is larger than 1 TB, too large to download.', button: { label: 'Try again', act: 'retry' } }),
  changed: () => ({ line: 'The file changed on the server.', button: { label: 'Try again', act: 'retry' } }),
  gone: () => ({ line: 'The file isn’t on the server any more.', button: { label: 'Try again', act: 'retry' } }),
};

// firstSentence is a message's first sentence, for a row's one line.
const firstSentence = (m) => (m ?? '').split(/(?<=\.)\s/)[0] || 'It stopped.';

// needsWords is what a download that waits for the person needs, in a
// sentence, and the one button that answers it.
export function needsWords(d) {
  if (d.state === 'needs_you') {
    const line = d.reading?.disagrees ? 'Its file and its page disagree about what it is.' : 'It has no folder to go to yet.';
    return { line, button: { label: 'Choose a folder…', act: 'choose' } };
  }
  return NEEDS[d.error?.code]?.(d) ?? { line: firstSentence(d.error?.message), button: { label: 'Try again', act: 'retry' } };
}

// HOLD is how long a running download keeps its last speed and time left
// once its speed reads 0: its bytes are counted in steps of a megabyte or
// two, so a slow one reads 0 between steps without having stalled.
export const HOLD = 10000;

// createSpeedHold keeps each running download's last speed and time left
// while its bytes came within HOLD (spec.md § 4, "The queue"). of(d, now)
// answers d, or a copy of it with them kept, the same copy while d is the
// same object, so a row drawn from it isn't drawn again for nothing.
export function createSpeedHold(hold = HOLD) {
  const last = new Map(); // id → {speed, eta, done, at: when its bytes last grew}
  const copies = new WeakMap(); // d → its copy with the speed kept
  return {
    of(d, now = Date.now()) {
      if (d.state !== 'downloading') {
        last.delete(d.id);
        return d;
      }
      const l = last.get(d.id);
      const at = !l || (d.doneBytes ?? 0) > l.done ? now : l.at;
      if (d.speed > 0) {
        last.set(d.id, { speed: d.speed, eta: d.eta, done: d.doneBytes ?? 0, at });
        return d;
      }
      if (!l) return d;
      l.done = Math.max(l.done, d.doneBytes ?? 0);
      l.at = at;
      if (now - l.at >= hold) return d;
      let c = copies.get(d);
      if (!c) copies.set(d, (c = { ...d, speed: l.speed, eta: l.eta }));
      return c;
    },
  };
}

// leftWords is a running download's speed and time left, as facts
// (ui/rows.js's facts): "9.2 MB/s", "About 4 minutes left".
export function leftWords(d) {
  if (!(d.speed > 0)) return [d.doneBytes > 0 ? 'Waiting for the server' : 'Starting'];
  if (!(d.size > 0)) return [speed(d.speed), 'Its size isn’t known'];
  return [speed(d.speed), d.eta > 0 ? capital(`${about(d.eta)} left`) : 'Almost done'];
}

const capital = (s) => s.charAt(0).toUpperCase() + s.slice(1);

// doneLine is a finished download's facts: where it went, after the
// folder's icon, and when it was checked or done.
const doneLine = (d, roots) => [{ words: whereWords(d.dest, roots), icon: 'folder' }, `${d.checked ? 'Checked' : 'Done'} at ${hourMinute(d.finished)}`];

// lineOf is what a row says beside its name, in its group, as facts: none
// where its head and its bar say it (one paused partway, one up next with
// no forecast). ctx is {now, held, roots, starts: id → when it should start
// (ms), or null}.
export function lineOf(d, group, { now = Date.now(), held = '', roots = [], starts = new Map(), windowStart = '' } = {}) {
  switch (group) {
    case 'downloading':
      return leftWords(d);
    case 'checking':
      return ['Checking the file'];
    case 'needs':
      return [needsWords(d).line];
    case 'waiting':
      if (d.state === 'waiting') return ['No connection', d.retryAt ? `Trying again in ${inWords(d.retryAt, now)}` : 'Trying again soon'];
      return [firstSentence(d.error?.message).replace(/\.$/, ''), `Trying again in ${inWords(d.retryAt, now)}`];
    case 'paused':
      return d.doneBytes > 0 ? [] : ['Not started'];
    case 'next': {
      if (held === 'window') return [windowStart ? `Starts at ${windowStart}` : 'Starts when downloads may run'];
      if (held === 'metered') return ['Waits while the network is metered'];
      const at = starts.get(d.id);
      if (at === undefined || at === null) return [];
      return [at - now < MINUTE / 2 ? 'Starts in a moment' : `Starts in ${about(at - now)}`];
    }
    case 'done':
      return doneLine(d, roots);
  }
  return [];
}

// lineSaid is a line of facts as one sentence, for a screen reader and
// the road: "No connection, trying again in 10 s".
export function lineSaid(parts) {
  return parts.map((p, i) => {
    const w = typeof p === 'string' ? p : p.words;
    return i && /^[A-Z][a-z]/.test(w) ? w.charAt(0).toLowerCase() + w.slice(1) : w;
  }).join(', ');
}

// percentOf is how far a download has got, 0 to 100, or null while its size
// isn't known.
export const percentOf = (d) => (d.size > 0 ? Math.floor((Math.min(d.doneBytes, d.size) / d.size) * 100) : null);

// firstAct is what the row's first menu item, and Space, do now.
export function firstAct(d, now = Date.now()) {
  switch (groupOf(d, now)) {
    case 'downloading':
    case 'checking':
    case 'waiting':
    case 'next':
      return { act: 'pause', label: 'Pause' };
    case 'paused':
      return { act: 'resume', label: 'Resume' };
    case 'needs':
      return d.state === 'needs_you' ? { act: 'choose', label: 'Choose a folder…' } : { act: 'retry', label: 'Try again' };
    case 'done':
      return { act: 'open', label: 'Open' };
  }
  return null;
}

// canBeNext: Download next changes something for one queued behind another,
// or one paused.
export function canBeNext(d, downloads) {
  if (d.state === 'paused') return true;
  if (d.state !== 'queued') return false;
  return [...downloads].filter((x) => x.state === 'queued').sort(byOrder)[0]?.id !== d.id;
}

// listedIndex is where a download goes, counted as PATCH's position counts
// (every download not in history, in the queue's order, but itself), to sit
// before target, or at the end for none.
export function listedIndex(downloads, id, target = null) {
  const others = [...downloads].sort(byOrder).filter((x) => x.id !== id);
  if (target === null) return others.length;
  const i = others.findIndex((x) => x.id === target);
  return i < 0 ? others.length : i;
}

// nextIndex is where Download next puts one: before the first queued.
export function nextIndex(downloads, d) {
  const first = [...downloads].filter((x) => x.state === 'queued' && x.id !== d.id).sort(byOrder)[0];
  return listedIndex(downloads, d.id, first?.id ?? null);
}

// The forecast (spec.md § 4, "The queue"): an estimate drawn from what the
// page has, deciding nothing. What downloads runs for its time left, then
// what is queued, in order, on the lane that frees first, for what is left
// of it at its host's speed. A file with no size or no speed to go by has
// no end, and nothing is planned behind it. It answers {starts: id → ms,
// end: ms or null}.
export function forecast(downloads, { lanes = 2, now = Date.now(), speedOf = () => 0 } = {}) {
  const left = (d) => Math.max(0, d.size - (d.doneBytes ?? 0));
  const running = downloads.filter((d) => d.state === 'downloading' && !checking(d));
  const free = Array.from({ length: Math.max(1, lanes, running.length) }, () => now);
  const starts = new Map();
  const ends = [];
  running.forEach((d, lane) => {
    const s = d.speed > 0 ? d.speed : speedOf(d.host);
    const t = d.eta > 0 ? d.eta : d.size > 0 && s > 0 ? (left(d) / s) * 1000 : null;
    free[lane] = t === null ? Infinity : now + t;
    ends.push(free[lane]);
  });
  for (const d of [...downloads].filter((x) => x.state === 'queued').sort(byOrder)) {
    const lane = free.indexOf(Math.min(...free));
    if (free[lane] === Infinity) {
      starts.set(d.id, null);
      ends.push(Infinity);
      continue;
    }
    starts.set(d.id, free[lane]);
    const s = speedOf(d.host);
    free[lane] = d.size > 0 && s > 0 ? free[lane] + (left(d) / s) * 1000 : Infinity;
    ends.push(free[lane]);
  }
  const end = ends.length && ends.every(Number.isFinite) ? Math.max(...ends) : null;
  return { starts, end };
}

// createHostSpeeds keeps the speed each host gives one file: the last
// minute's samples, and the last seen, kept while the app runs.
export function createHostSpeeds() {
  const samples = [];
  const last = new Map();
  return {
    add(downloads, now = Date.now()) {
      const by = new Map();
      for (const d of downloads) {
        if (d.state !== 'downloading' || !(d.speed > 0) || !d.host) continue;
        const s = by.get(d.host) ?? { sum: 0, n: 0 };
        s.sum += d.speed;
        s.n++;
        by.set(d.host, s);
      }
      for (const [host, s] of by) {
        samples.push({ t: now, host, v: s.sum / s.n });
        last.set(host, s.sum / s.n);
      }
      while (samples.length && samples[0].t < now - MINUTE) samples.shift();
    },
    of(host, now = Date.now()) {
      const recent = samples.filter((s) => s.host === host && s.t >= now - MINUTE);
      if (recent.length) return recent.reduce((a, s) => a + s.v, 0) / recent.length;
      if (last.has(host)) return last.get(host);
      return last.size ? [...last.values()].reduce((a, v) => a + v, 0) / last.size : 0;
    },
  };
}

// barWords is the queue's summary: how far it is, as its figure and as 0 to
// 1, of what (done of total, the files with a size, Done today's among
// them), and when it should be done, or why the whole queue waits. With no
// size known the figure is how many are left; with nothing left, none.
export function barWords(downloads, { held = '', windowStart = '', end = null, now = Date.now() } = {}) {
  const shown = downloads.filter((d) => groupOf(d, now));
  const open = shown.filter((d) => d.state !== 'done');
  if (!open.length) return { figure: '', words: '', fraction: null, when: '' };
  let done = 0;
  let total = 0;
  for (const d of shown) {
    if (!(d.size > 0)) continue;
    total += d.size;
    done += d.state === 'done' ? d.size : Math.min(d.doneBytes ?? 0, d.size);
  }
  let when = '';
  if (held === 'window') when = windowStart ? `Waiting for ${windowStart}` : 'Waiting for the download hours';
  else if (held === 'metered') when = 'Paused on a metered network';
  else if (open.every((d) => d.state === 'paused')) when = 'Paused';
  else if (end !== null) when = `Done at about ${hourMinute(end)}`;
  if (!total) return { figure: count(open.length), words: open.length === 1 ? 'download left' : 'downloads left', fraction: null, when };
  return { figure: `${Math.floor((done / total) * 100)}%`, words: `${ofWords(done, total)}, ${count(open.length)} left`, fraction: done / total, when };
}

// totalSpeed is every running download's speed together.
export const totalSpeed = (downloads) => downloads.reduce((s, d) => s + (d.state === 'downloading' && d.speed > 0 ? d.speed : 0), 0);

// kindLine is the pane's line under the name: "Checkpoint for SDXL, from
// Civitai".
export function kindLine(d, kinds = []) {
  const label = kinds.find((k) => k.kind === d.kind)?.label ?? '';
  const what = [label, label && d.base ? `for ${d.base}` : ''].filter(Boolean).join(' ');
  return what ? `${what}, from ${siteOf(d)}` : `From ${siteOf(d)}`;
}

// stepsOf is the pane's road: found, folder chosen, downloading, checked,
// in the library, each done, in hand or to come, a line only where it says
// what the pane doesn't above it. A step in hand that waits takes its
// state's shape (paused, needs you, waiting); only one running turns.
export function stepsOf(d, { roots = [], now = Date.now() } = {}) {
  const site = siteOf(d);
  const group = groupOf(d, now);
  const finished = d.state === 'done';
  const fetched = finished || group === 'checking';
  const steps = [{ title: `Found on ${site}`, line: d.file, state: 'done' }];
  steps.push(d.dest
    ? { title: 'Folder chosen', line: whereWords(d.dest, roots), state: 'done' }
    : { title: 'Choose a folder', state: 'now', shape: 'needs-you' });
  const conns = d.connections > 0 ? `Over ${d.connections} connection${d.connections === 1 ? '' : 's'}` : '';
  let dl = { title: 'Downloading', line: conns, state: 'now' };
  if (fetched) dl = { title: 'Downloaded', state: 'done' };
  else if (!d.dest || d.state === 'queued') dl = { title: 'Download', state: 'todo' };
  else if (group === 'paused') dl = { title: 'Paused', state: 'now', shape: 'paused' };
  else if (group === 'needs') dl = { title: 'Downloading', state: 'now', shape: 'needs-you' };
  else if (group === 'waiting') dl = { title: 'Downloading', state: 'now', shape: 'waiting' };
  steps.push(dl);
  // A finished one says how it was checked; one to come, how it will be.
  const how = (finished ? d.checked : d.sha256) ? `Against the hash ${site} lists` : 'By its size (no hash given)';
  steps.push(finished ? { title: 'Checked the file', line: how, state: 'done' }
    : { title: 'Check the file', line: how, state: group === 'checking' ? 'now' : 'todo' });
  steps.push(finished
    ? { title: 'Added to your library', line: `In ${whereWords(d.dest, roots)}`, state: 'done' }
    : { title: 'Add to your library', state: 'todo' });
  return steps;
}

// partsWords is the one line Parts says where there is no map of parts to
// show: a file fetched whole. A map says its parts in its name (partsName).
export function partsWords(d, det) {
  const chunks = det?.chunks ?? [];
  if (!chunks.length) return d.state === 'done' ? 'Downloaded whole.' : '';
  if (!(det.chunkSize > 0)) return `${d.host || 'The server'} sends this file whole, so it comes over one connection.`;
  return '';
}

// partsName names the map of parts for a screen reader and its tooltip:
// "41 of 57 parts done, 6 downloading, 8 MB each".
export function partsName(det) {
  const chunks = det?.chunks ?? [];
  const done = chunks.filter((c) => c.done >= c.end - c.start).length;
  const on = chunks.filter((c) => c.done < c.end - c.start && (c.active || c.done > 0)).length;
  const size = det?.chunkSize > 0 ? `, ${bytes(det.chunkSize)} each` : '';
  if (done === chunks.length) return `All ${chunks.length} parts done${size}`;
  return `${done} of ${chunks.length} parts done${on ? `, ${on} downloading` : ''}${size}`;
}

// cancelWords is Cancel's title and what is done of it.
export function cancelWords(d) {
  return {
    title: `Cancel ${nameOf(d)}?`,
    line: d.doneBytes > 0 ? `${d.size > 0 ? ofWords(d.doneBytes, d.size) : bytes(d.doneBytes)} downloaded.` : 'Nothing of it has been downloaded yet.',
  };
}

// dayHead is a History day's head: "Yesterday", "Tue 8 Dec", the year
// added when it isn't this one.
export function dayHead(t, now = Date.now()) {
  const days = Math.round((startOfDay(now) - startOfDay(t)) / DAY);
  if (days === 1) return 'Yesterday';
  const d = new Date(t);
  const head = `${WEEKDAYS[d.getDay()]} ${d.getDate()} ${MONTHS[d.getMonth()]}`;
  return d.getFullYear() === new Date(now).getFullYear() ? head : `${head} ${d.getFullYear()}`;
}

export const HISTORY_DAYS = 30;

// endedAt is when a download in History ended: finished, else taken off
// the list.
const endedAt = (d) => ms(d.finished) || ms(d.removed) || ms(d.created);

// historyDays groups what History shows: the downloads that finished,
// failed or were cancelled before today, in the last 30 days, newest first,
// under a head for each day: [{head, items}]. Each download once, whether
// it came from the queue (finished before today, not taken off) or from
// history.
export function historyDays(downloads, now = Date.now()) {
  const today = startOfDay(now);
  const from = today - HISTORY_DAYS * DAY;
  const seen = new Set();
  const list = [];
  for (const d of downloads) {
    const t = endedAt(d);
    if (seen.has(d.id) || !(t < today && t >= from) || !['done', 'cancelled', 'failed'].includes(d.state)) continue;
    seen.add(d.id);
    list.push(d);
  }
  list.sort((a, b) => endedAt(b) - endedAt(a) || b.id - a.id);
  const days = [];
  for (const d of list) {
    const head = dayHead(endedAt(d), now);
    if (days.at(-1)?.head !== head) days.push({ head, items: [] });
    days.at(-1).items.push(d);
  }
  return days;
}

// historyBar is History's bar line: "12 downloads in the last 30 days".
export const historyBar = (n) => `${n === 1 ? '1 download' : `${n.toLocaleString('en-GB')} downloads`} in the last ${HISTORY_DAYS} days`;

// historyLine is what a History row says, as facts: where a finished one
// went, else what stopped it, in words alone (no shape: it won't start
// again by itself).
export function historyLine(d, roots = []) {
  if (d.state === 'done') return doneLine(d, roots);
  if (d.state === 'cancelled') return ['Cancelled'];
  const m = firstSentence(d.error?.message).replace(/\.$/, '');
  return [`Failed: ${m.charAt(0).toLowerCase()}${m.slice(1)}`];
}

// BYTE_KEYS are a log line's attributes that count bytes, said as sizes.
const BYTE_KEYS = ['bytes', 'size', 'done', 'left', 'written', 'chunk'];

// logLine is a line of the log as the Log draws it, in columns: the time,
// the site (or "this PC"), whether it is a problem, the name it is about,
// what happened, and its attributes as key=value ("chunk=40 MB"); text is
// all of it as Copy and the tooltip say it.
export function logLine(e) {
  const a = e.attrs ?? {};
  const attrs = Object.entries(a).filter(([k, v]) => !['id', 'title', 'host', 'file'].includes(k) && v !== '' && v !== null && v !== undefined)
    .map(([k, v]) => `${k}=${BYTE_KEYS.includes(k) && /^\d+$/.test(String(v)) ? bytes(Number(v)) : v}`);
  const name = a.title || a.file || '';
  const message = e.message ?? '';
  return {
    seq: e.seq,
    time: timeOfDay(e.time),
    host: a.host || 'this PC',
    // The log says its levels in lower case (api.md, "Events": log.line).
    problem: e.level === 'warn' || e.level === 'error',
    name,
    message,
    attrs,
    text: [name, message, ...attrs].filter(Boolean).join('  '),
  };
}

// logBar is the Log's bar line: "214 lines today", "2,000 lines since
// yesterday".
export function logBar(lines, now = Date.now()) {
  if (!lines.length) return '';
  const n = `${lines.length.toLocaleString('en-GB')} ${lines.length === 1 ? 'line' : 'lines'}`;
  const first = ms(lines[0].time);
  return first >= startOfDay(now) ? `${n} today` : `${n} since ${dayHead(first, now).replace('Yesterday', 'yesterday')}`;
}

// The Limits' values, as the sidebar shows them.
export const LIMITS = {
  speed: (s) => (s.speedLimit > 0 ? `${Number((s.speedLimit / 1024 ** 2).toFixed(1))} MB/s` : 'No limit'),
  atOnce: (s) => String(s.filesAtOnce ?? NONE),
  hours: (s) => {
    const t = s.timed ?? {};
    if (t.mode === 'limit') return `${Number(((t.limit ?? 0) / 1024 ** 2).toFixed(1))} MB/s ${t.start}–${t.end}`;
    if (t.mode === 'window') return `Only ${t.start}–${t.end}`;
    return 'Any time';
  },
};

// The sites the app paces, by the id host.changed names them with.
const SITES = { civitai: 'civitai.com', huggingface: 'huggingface.co', modelscope: 'modelscope.cn' };

// sitesOf lists the paced sites with requests in use, or a pause they asked
// for: [{id, label, value, line}].
export function sitesOf(hosts, now = Date.now()) {
  return hosts
    .filter((x) => x.inUse > 0 || ms(x.waitUntil) > now)
    .map((x) => ({ id: x.host, label: SITES[x.host] ?? x.host, value: `${x.inUse} of ${x.limit}`, line: ms(x.waitUntil) > now ? `Waiting until ${hourMinute(x.waitUntil)}` : '' }));
}
