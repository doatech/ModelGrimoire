// The work on the library's models while it runs (docs/design.md, "Library":
// Working), which the Library's bar, the sidebar's foot and Activity's dot on
// the rail show: the scan, identifying, an update check, a move or a delete.
// Only what the jobs say: which job it is, how far it has got and the file in
// hand, never a guess.

// The jobs whose work changes the models a list shows.
const KINDS = new Set(['scan', 'hash', 'identify', 'identify-all', 'update-check', 'move', 'delete', 'offload', 'civitai-again', 'restore']);
const IDENTIFY = new Set(['identify', 'identify-all']);

// SHOW_AFTER is --delay-progress: work shorter than this says nothing, so a
// quick one doesn't flash.
export const SHOW_AFTER = 400;

// workOf is the job the bar shows of jobs at now (ms): a running one of
// KINDS that started SHOW_AFTER ago or more, the scan first, then the
// person's, then the oldest. null for none; soon is when one will be due,
// for a timer (0 for none).
export function workOf(jobs, now = Date.now()) {
  let soon = 0;
  const due = (jobs ?? []).filter((j) => {
    if (j.state !== 'running' || !KINDS.has(j.kind)) return false;
    const at = Date.parse(j.started ?? '') + SHOW_AFTER;
    if (!(at > now)) return true;
    soon = soon ? Math.min(soon, at) : at;
    return false;
  });
  const rank = (j) => (j.kind === 'scan' ? 0 : j.byPerson ? 1 : 2);
  due.sort((a, b) => rank(a) - rank(b) || Date.parse(a.started) - Date.parse(b.started));
  return { job: due[0] ?? null, soon };
}

const n = (x) => Number(x).toLocaleString('en-GB');

// workWords is what the bar says of a job: a scan, identifying and an
// update check with how far written into the words ("Scanning 128 of
// 198"), identifying the file in hand, then that it fetches their pictures;
// any other its title, how far it is coming beside the bar (workCount).
export function workWords(j) {
  const p = j.progress;
  const far = p?.total > 1 ? `${n(p.done)} of ${n(p.total)}` : '';
  if (j.kind === 'scan') return far ? `Scanning ${far}` : 'Scanning';
  if (IDENTIFY.has(j.kind) && p?.note?.startsWith('Fetching ')) return p.note;
  if (IDENTIFY.has(j.kind) && p?.total > 1) return `Identifying ${n(Math.min(p.done + 1, p.total))} of ${n(p.total)}`;
  if (j.kind === 'update-check' && far) return `Checking ${far} for updates`;
  return j.title;
}

// workCount is how far a job is where its words don't say it ("3 of 20"),
// drawn after the bar on its own; '' where they do, or it doesn't count.
export function workCount(j) {
  const p = j.progress;
  if (!(p?.total > 1) || j.kind === 'scan' || j.kind === 'update-check' || IDENTIFY.has(j.kind)) return '';
  return `${n(p.done)} of ${n(p.total)}`;
}

// identifying says where a model stands in the identifying running: 'now'
// for the file in hand, 'waiting' for one a running or queued job will
// look up (every one not looked up yet, for Identify all and for
// identifying new files; those the Library asked for, by id), '' for none.
// asked: job id → the ids the Library sent it.
export function identifying(m, jobs, asked = new Map()) {
  if (!m || m.status !== 'unidentified') return '';
  let state = '';
  for (const j of jobs ?? []) {
    if (!IDENTIFY.has(j.kind) || (j.state !== 'running' && j.state !== 'queued')) continue;
    const mine = asked.get(j.id)?.includes(m.id);
    const all = m.unchecked && (j.kind === 'identify-all' || (j.kind === 'identify' && !j.byPerson));
    if (!mine && !all) continue;
    if (j.state === 'running' && j.progress?.note === m.file) return 'now';
    state = 'waiting';
  }
  return state;
}
