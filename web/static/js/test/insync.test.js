import { createInStep, createJobsKeeper, createLatest, createViewCounts, hearModels } from '../core/insync.js';
import { createStore } from '../core/store.js';
import { createListWindow } from '../core/listwindow.js';
import { settled } from './fakeapi.js';
import { fakeServer } from './listwindow.test.js';
import { deepEqual, equal, test } from './runner.js';

// fakeTimers runs timers when told to.
function fakeTimers() {
  const timers = new Map();
  let next = 0;
  return {
    setTimer: (fn, ms) => (timers.set(++next, { fn, ms }), next),
    clearTimer: (id) => timers.delete(id),
    timers,
    fire() {
      const [[id, t]] = timers;
      timers.delete(id);
      return t.fn();
    },
  };
}

test('events wait for the load, then the newer ones apply', async () => {
  const applied = [];
  let release;
  const sync = createInStep({ load: () => new Promise((r) => (release = r)), apply: (ev) => applied.push(ev.id) });
  sync.event({ id: 1 }); // heard before the load: in what it reads
  const loading = sync.reload();
  sync.event({ id: 5 });
  sync.event({ id: 7 });
  equal(applied.length, 0, 'nothing applies during the load');
  release(5);
  await loading;
  deepEqual(applied, [7], 'only events newer than the reads');
  sync.event({ id: 4 });
  sync.event({ id: 8 });
  deepEqual(applied, [7, 8], 'after the load, newer events apply at once');
});

test('a failed load is tried again, and events keep waiting meanwhile', async () => {
  const t = fakeTimers();
  const applied = [];
  const failures = [];
  let release;
  const answers = [() => Promise.reject(new Error('boom')), () => Promise.reject(new Error('boom')), () => new Promise((r) => (release = r))];
  const sync = createInStep({
    load: () => answers.shift()(),
    apply: (ev) => applied.push(ev.id),
    failed: (err, tries) => failures.push(tries),
    retry: [100, 400],
    ...t,
  });
  await sync.reload();
  deepEqual(failures, [0]);
  equal([...t.timers.values()][0].ms, 100, 'tried again after the first wait');
  sync.event({ id: 9 });
  equal(applied.length, 0, 'an event waits while the page is out of step');
  await t.fire();
  deepEqual(failures, [0, 1]);
  equal([...t.timers.values()][0].ms, 400, 'a longer wait the next time');
  const third = t.fire();
  sync.event({ id: 11 }); // published while the third load reads
  release(10);
  await third;
  deepEqual(applied, [11], 'once loaded, the events newer than it apply');
  equal(t.timers.size, 0, 'no more tries');
  equal(sync.waiting, 0);
});

test('a load started meanwhile wins over an older one', async () => {
  const applied = [];
  const releases = [];
  const sync = createInStep({ load: () => new Promise((r) => releases.push(r)), apply: (ev) => applied.push(ev.id) });
  const first = sync.reload();
  const second = sync.reload();
  sync.event({ id: 4 });
  releases[1](3);
  await second;
  releases[0](9); // the older load's answer comes last and is ignored
  await first;
  sync.event({ id: 5 });
  deepEqual(applied, [4, 5]);
});

test('an answer older than the latest news of an item is ignored', () => {
  const newer = createLatest();
  equal(newer(17, 40), true);
  equal(newer(17, 38), false, 'a Stop answer read before job.done arrived');
  equal(newer(17, 40), true, 'the same news again is harmless');
  equal(newer(18, 1), true, 'items are apart');
});

test('a view’s answer read before a count heard takes that count', () => {
  const store = createStore([
    { id: 1, name: 'LoRAs', query: 'kind:lora', count: 2 },
    { id: 2, name: 'Typed', query: 'kind:vae', count: 1 },
  ]);
  const counts = createViewCounts(store);
  counts.counted(
    [
      { id: 1, query: 'kind:lora', count: 3 },
      { id: 2, query: 'kind:checkpoint', count: 5 },
    ],
    40,
  );
  deepEqual(
    store.get().map((v) => v.count),
    [3, 1],
    'counts only for a query that is still the view’s',
  );
  // A rename answered after a scan's count came, read before it.
  deepEqual(counts.fresh({ id: 1, name: 'Mine', query: 'kind:lora', count: 2 }, 38), { id: 1, name: 'Mine', query: 'kind:lora', count: 3 });
  deepEqual(counts.fresh({ id: 1, name: 'Mine', query: 'kind:lora', count: 4 }, 40), { id: 1, name: 'Mine', query: 'kind:lora', count: 4 }, 'read after it: its own');
  deepEqual(counts.fresh({ id: 1, name: 'Mine', query: 'kind:vae', count: 1 }, 38), { id: 1, name: 'Mine', query: 'kind:vae', count: 1 }, 'another query: its own');
  deepEqual(counts.fresh({ id: 2, name: 'Typed', query: 'kind:checkpoint', count: 4 }, 38).count, 5, 'a query changed to one counted after the answer');
  deepEqual(counts.fresh({ id: 9, name: 'New', query: '', count: 7 }, 38).count, 7, 'none heard');
});

test('a model event reads the counts and the tree after the rows shown, however the rows are read', async () => {
  const s = fakeServer(1000);
  const timers = [];
  const throttleOpts = { setTimer: (fn, ms) => (timers.push({ fn, ms }), timers.length), clearTimer: (id) => (timers[id - 1] = null), now: () => 0 };
  const list = createListWindow({ read: s.read, settle: 500, throttleOpts });
  list.setQuery('');
  await s.answer();
  list.need(0, 40);
  const listeners = new Set([(ids) => list.modelsChanged(ids), () => undefined]);
  let rereads = 0;
  const hear = (ids) => hearModels(listeners, ids, false, () => rereads++, 1000, { setTimer: () => 0, clearTimer: () => {} });

  // A row shown changed: its read goes first.
  hear([3]);
  await settled();
  equal(rereads, 0, 'not while the rows shown are read');
  await s.answer();
  equal(rereads, 1, 'once they have answered');

  // A model not shown: read at once, then held back by the throttle.
  hear([5000]);
  await s.answer();
  equal(rereads, 2);
  hear([5001]);
  await settled();
  equal(s.waiting().length, 0, 'the rows wait for the throttle');
  equal(rereads, 2, 'and the counts wait for the rows');
  timers.find(Boolean).fn();
  await s.answer();
  equal(rereads, 3);

  // Two events at once: the first's read, overtaken, doesn't count.
  hear([3]);
  hear([4]);
  await s.answer();
  equal(s.waiting().length, 1);
  equal(rereads, 3, 'not while the newest read is on its way');
  await s.answer();
  equal(rereads, 5, 'both, once it has answered');
});

test('a job is heard to have ended from its event, whether or not its start was heard, and from a load', () => {
  const store = createStore([]);
  const jobs = createJobsKeeper(store);
  // An answer named job 3; nothing was heard of it yet: it hasn't ended.
  equal(jobs.ended(3), false);
  jobs.upsert({ id: 3, state: 'running' }, 5);
  equal(jobs.ended(3), false);
  deepEqual(store.get().map((j) => j.id), [3]);
  jobs.upsert({ id: 3, state: 'done' }, 6);
  equal(jobs.ended(3), true);
  deepEqual(store.get(), []);
  // An answer read before an event already applied doesn't undo it.
  jobs.upsert({ id: 3, state: 'running' }, 5);
  deepEqual(store.get(), []);
  // A job that ended during a disconnect is heard of in the load after it.
  jobs.load([{ id: 4, state: 'failed' }, { id: 5, state: 'queued' }]);
  equal(jobs.ended(4), true);
  equal(jobs.endedAs(4), 'failed', 'and how');
  equal(jobs.endedAs(3), 'done');
  equal(jobs.endedAs(5), '');
  equal(jobs.ended(5), false);
  deepEqual(store.get().map((j) => j.id), [5]);
});

test('whenEnded answers the state a job ended in, at once if it was heard, else when an event or a load hears it', async () => {
  const jobs = createJobsKeeper(createStore([]));
  jobs.upsert({ id: 1, state: 'done' }, 3);
  equal(await jobs.whenEnded(1), 'done', 'heard before it was asked');
  const got = [];
  jobs.whenEnded(2).then((s) => got.push(['2', s]));
  jobs.whenEnded(2).then((s) => got.push(['2 again', s]));
  jobs.whenEnded(3).then((s) => got.push(['3', s]));
  jobs.upsert({ id: 2, state: 'running' }, 4);
  await settled();
  deepEqual(got, [], 'not while it runs');
  jobs.upsert({ id: 2, state: 'failed' }, 5);
  // Job 3 ended while the stream was away: the load after it reads so.
  jobs.load([{ id: 3, state: 'cancelled' }]);
  await settled();
  deepEqual(got, [['2', 'failed'], ['2 again', 'failed'], ['3', 'cancelled']]);
});
