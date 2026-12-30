// Keeping the page in step with the server (docs/api.md, "Events"): events
// wait until a load has read what the page shows, then those newer than the
// load apply. A load that fails is tried again, a little later each time, so
// one failed read never leaves the page deaf to events.

import { afterAll } from './schedule.js';

export const RETRY_MS = [1000, 2000, 5000, 10000, 30000];

// createInStep runs load, which reads and shows the state and answers the
// sequence number the reads were made at, and apply, for an event.
// failed(err, tries) hears of each failed load.
export function createInStep({ load, apply, failed = () => {}, retry = RETRY_MS, setTimer = setTimeout, clearTimer = clearTimeout }) {
  let loadedSeq = null;
  let pending = [];
  let tries = 0;
  let timer = null;
  let generation = 0;

  async function reload() {
    clearTimer(timer);
    timer = null;
    const gen = ++generation;
    loadedSeq = null;
    // Every event heard so far was published before the reads below, so
    // they include it.
    pending = [];
    let seq;
    try {
      seq = await load();
    } catch (err) {
      if (gen !== generation) return;
      failed(err, tries);
      timer = setTimer(reload, retry[Math.min(tries, retry.length - 1)]);
      tries++;
      return;
    }
    if (gen !== generation) return; // a newer load has started
    tries = 0;
    loadedSeq = seq;
    for (const ev of pending.splice(0)) if (ev.id > seq) apply(ev);
  }

  return {
    reload,
    event(ev) {
      if (loadedSeq === null) pending.push(ev);
      else if (ev.id > loadedSeq) apply(ev);
    },
    // waiting is how many events wait for a load; for tests.
    get waiting() {
      return pending.length;
    },
  };
}

// createLatest keeps, per item, the sequence number of the newest news of it:
// newer(id, seq) is false for an answer read before an event that came first,
// so it doesn't undo it.
export function createLatest() {
  const seen = new Map();
  return function newer(id, seq) {
    if (seq < (seen.get(id) ?? 0)) return false;
    seen.set(id, seq);
    return true;
  };
}

// createViewCounts keeps the views' counts in store from views.counted, and
// each count heard with its sequence: a view's answer read before it (a
// rename answered after a scan's count came) takes the count heard, not the
// older one it carries, as no later event would put it right.
export function createViewCounts(store) {
  const heard = new Map(); // by view: {seq, query, count}
  return {
    // counted applies views.counted: counts only, and only for a query that
    // is still the view's.
    counted(items, seq) {
      const fresh = new Map(items.map((v) => [v.id, v]));
      for (const v of items) heard.set(v.id, { seq, query: v.query, count: v.count });
      store.update((list) => list.map((v) => (fresh.get(v.id)?.query === v.query && fresh.get(v.id).count !== v.count ? { ...v, count: fresh.get(v.id).count } : v)));
    },
    // fresh is a view as an answer read at seq has it, with a count of its
    // query heard after that.
    fresh(v, seq) {
      const c = heard.get(v.id);
      return c && c.seq > seq && c.query === v.query && c.count !== v.count ? { ...v, count: c.count } : v;
    },
  };
}

// hearModels tells listeners of a model event (ids, and whether they were
// removed), then runs after once the reads they answered have settled, or ms
// later at most: the rows the person sees are read before the counts and the
// tree (issue #107).
export function hearModels(listeners, ids, removed, after, ms, timers) {
  afterAll([...listeners].map((fn) => fn(ids, removed)), after, ms, timers);
}

// createJobsKeeper keeps the jobs store (the queued and running jobs) from
// events, answers and loads, and the jobs heard to have ended: an action's
// answer names its job, and the job's events may come before it or after
// (docs/frontend.md, "State"). ended(id) is true once the page heard so, and
// endedAs(id) is the state it heard the job end in ('' till then);
// whenEnded(id) answers that state once it is heard, from an event or a load.
export function createJobsKeeper(store) {
  const active = (j) => j.state === 'running' || j.state === 'queued';
  const ended = new Map(); // job id → the state it ended in
  const waiting = new Map(); // job id → the whenEnded answers for it
  const newer = createLatest();
  const end = (j) => {
    ended.set(j.id, j.state);
    for (const resolve of waiting.get(j.id) ?? []) resolve(j.state);
    waiting.delete(j.id);
  };
  return {
    upsert(j, seq) {
      if (!newer(j.id, seq)) return;
      if (!active(j)) end(j);
      store.update((list) => {
        const rest = list.filter((x) => x.id !== j.id);
        if (!active(j)) return rest;
        const i = list.findIndex((x) => x.id === j.id);
        if (i < 0) return [...rest, j];
        return list.map((x) => (x.id === j.id ? j : x));
      });
    },
    // load takes a read of /api/jobs: its ended jobs are heard of too.
    load(items) {
      for (const j of items) if (!active(j)) end(j);
      store.set(items.filter(active));
    },
    ended: (id) => ended.has(id),
    endedAs: (id) => ended.get(id) ?? '',
    whenEnded: (id) => new Promise((resolve) => {
      if (ended.has(id)) return resolve(ended.get(id));
      waiting.set(id, [...(waiting.get(id) ?? []), resolve]);
    }),
  };
}
