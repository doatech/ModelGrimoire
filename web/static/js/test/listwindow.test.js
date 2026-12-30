import { ApiError } from '../core/api.js';
import { createListWindow, WINDOW } from '../core/listwindow.js';
import { equal, test } from './runner.js';
import { settled } from './fakeapi.js';

export const model = (id, extra = {}) => ({
  id,
  name: `Model ${id}`,
  file: `model_${id}.safetensors`,
  folder: { root: 'r1', path: 'loras' },
  kind: 'lora',
  base: 'SDXL',
  version: 'v1',
  precision: 'fp16',
  dim: 32,
  size: 1024 * id,
  shards: 1,
  sha256: `${String(id).padStart(8, '0')}aa`,
  source: 'civitai',
  added: '2026-10-01T00:00:00Z',
  used: 0,
  favourite: false,
  status: '',
  state: 'present',
  adult: false,
  preview: false,
  ...extra,
});

// server answers reads by hand: each read waits until answered, so a test
// says in which order answers arrive.
export function fakeServer(total = 1000) {
  const asked = [];
  let size = total;
  const read = (q, offset, limit) =>
    new Promise((resolve, reject) => {
      asked.push({ q, offset, limit, resolve, reject });
    });
  const window = (offset, limit, n = size) => ({
    total: n,
    offset,
    took: 2.5,
    sort: '-added',
    items: Array.from({ length: Math.max(0, Math.min(limit, n - offset)) }, (_, i) => model(offset + i + 1)),
  });
  return {
    read,
    asked,
    set total(n) {
      size = n;
    },
    // answer answers the oldest read still waiting that matches.
    answer(match = () => true, data = null) {
      const i = asked.findIndex((a) => !a.done && match(a));
      const a = asked[i];
      a.done = true;
      a.resolve({ data: data ?? window(a.offset, a.limit), seq: 0 });
      return settled();
    },
    refuse(match, err) {
      const i = asked.findIndex((a) => !a.done && match(a));
      asked[i].done = true;
      asked[i].reject(err);
      return settled();
    },
    waiting: () => asked.filter((a) => !a.done),
  };
}

test('a query’s rows are read in windows of 200, as they are shown', async () => {
  const s = fakeServer(1000);
  const changes = [];
  const list = createListWindow({ read: s.read, changed: (c) => changes.push(c.reset) });
  list.setQuery('kind:lora');
  equal(s.asked[0].offset, 0);
  equal(s.asked[0].limit, WINDOW);
  await s.answer();
  equal(list.total, 1000);
  equal(list.at(0).id, 1);
  equal(list.at(199).id, 200);
  equal(list.at(200), undefined, 'the second window isn’t read yet');
  equal(changes.join(), 'true');
  list.need(150, 450);
  equal(s.waiting().map((a) => a.offset).join(), '200,400', 'the windows shown and not read');
  list.need(150, 450);
  equal(s.waiting().length, 2, 'a window being read isn’t asked for twice');
  await s.answer((a) => a.offset === 400);
  await s.answer((a) => a.offset === 200);
  equal(list.at(450).id, 451);
  equal(list.indexOf(301), 300);
  equal(list.indexOf(999), -1);
});

test('an answer to an earlier query never overwrites a newer one', async () => {
  const s = fakeServer(1000);
  const list = createListWindow({ read: s.read });
  list.setQuery('moon');
  list.setQuery('moonlit');
  await s.answer((a) => a.q === 'moonlit', { total: 3, offset: 0, took: 1, sort: 'name', items: [model(7), model(8), model(9)] });
  await s.answer((a) => a.q === 'moon');
  equal(list.query, 'moonlit');
  equal(list.total, 3);
  equal(list.sort, 'name');
  equal(list.at(0).id, 7);
  // A window read for the old query is dropped too.
  list.setQuery('kind:vae');
  await s.answer();
  list.need(200, 300);
  list.setQuery('kind:lora');
  await s.answer((a) => a.q === 'kind:lora', { total: 2, offset: 0, took: 1, sort: '-added', items: [model(1), model(2)] });
  await s.answer((a) => a.q === 'kind:vae');
  equal(list.total, 2, 'the old query’s window changed nothing');
});

test('a query that can’t be read keeps the rows and says where', async () => {
  const s = fakeServer(500);
  const fails = [];
  const list = createListWindow({ read: s.read, failed: (e) => fails.push(e.message) });
  list.setQuery('kind:lora');
  await s.answer();
  list.setQuery('kind:lorra');
  await s.refuse(() => true, new ApiError(400, 'invalid', '“lorra” isn’t a kind of model.', 'q', '', { start: 5, length: 5 }));
  equal(list.query, 'kind:lora', 'the rows are still the last good query’s');
  equal(list.total, 500);
  equal(JSON.stringify(list.error), '{"message":"“lorra” isn’t a kind of model.","start":5,"length":5,"query":"kind:lorra"}');
  list.setQuery('kind:lora');
  await s.answer();
  equal(list.error, null, 'fixed again');
  // Another failure is said once, and the query is asked again next time.
  list.setQuery('moon');
  await s.refuse(() => true, new ApiError(0, 'unreachable', 'Model Grimoire isn’t answering.'));
  equal(fails.join(), 'Model Grimoire isn’t answering.');
  list.setQuery('moon');
  equal(s.waiting().length, 1);
});

test('a query asked again once answered reads nothing, and says no answer is on its way', async () => {
  const s = fakeServer(500);
  const list = createListWindow({ read: s.read });
  list.setQuery('kind:lora');
  equal(list.asking, true, 'its answer on its way');
  await s.answer();
  equal(list.asking, false);
  list.setQuery('kind:lora');
  equal(s.waiting().length, 0, 'not read again');
  equal(list.asking, false, 'so no answer comes');
  list.setQuery('kind:lorra');
  list.setQuery('kind:lorra');
  equal(list.asking, true, 'asked again while it is read: its answer still comes');
  await s.refuse(() => true, new ApiError(400, 'invalid', '“lorra” isn’t a kind of model.', 'q', '', { start: 5, length: 5 }));
  list.setQuery('kind:lorra');
  equal(s.waiting().length, 0, 'one that can’t be read isn’t read again either');
  equal(list.asking, false);
});

test('model events read the rows shown again: at once when they hold one, else a moment later', async () => {
  const s = fakeServer(1000);
  const timers = [];
  const throttleOpts = { setTimer: (fn, ms) => (timers.push({ fn, ms }), timers.length), clearTimer: (id) => (timers[id - 1] = null), now: () => 0 };
  const list = createListWindow({ read: s.read, settle: 500, throttleOpts });
  list.setQuery('');
  await s.answer();
  list.need(0, 40);
  // A model shown changed: read again now, whatever the throttle says.
  list.modelsChanged([3]);
  equal(s.waiting().length, 1);
  equal(s.waiting()[0].offset, 0);
  s.total = 999;
  await s.answer();
  equal(list.total, 999, 'the total with it');
  // A model not shown: it may have joined the query, so the rows and total
  // are read again, at most once per period.
  list.modelsChanged([5000]);
  equal(s.waiting().length, 1, 'the first runs at once');
  await s.answer();
  list.modelsChanged([5001]);
  list.modelsChanged([5002]);
  equal(s.waiting().length, 0, 'later ones wait');
  equal(timers.filter(Boolean).length, 1);
  timers.find(Boolean).fn();
  equal(s.waiting().length, 1, 'then one read');
  await s.answer();
  // Rows read before a change are read again when shown.
  list.need(900, 950);
  await s.answer();
  list.modelsChanged([920]);
  await s.answer();
  list.need(0, 10);
  equal(s.waiting()[0].offset, 0, 'the first window, read before the change, is read again');
  await s.answer();
  // A read started before a change is dropped for the one after it.
  list.modelsChanged([1]);
  const before = s.waiting()[0];
  list.modelsChanged([1]);
  s.total = 5;
  await s.answer((a) => a !== before);
  await s.answer((a) => a === before, { total: 777, offset: 0, took: 1, sort: '-added', items: [] });
  equal(list.total, 5);
});

test('a model event answers when the rows shown are as the server has them', async () => {
  const s = fakeServer(1000);
  const list = createListWindow({ read: s.read, settle: 0 });
  list.setQuery('');
  let answered = false;
  list.refresh().then(() => (answered = true));
  await settled();
  equal(answered, false, 'the query on its way is waited for');
  await s.answer();
  equal(answered, false, 'nor the read again of what changed while it was read');
  await s.answer();
  equal(answered, true);
  list.need(0, 40);
  answered = false;
  list.modelsChanged([3]).then(() => (answered = true));
  await settled();
  equal(answered, false, 'not while the rows shown are read');
  equal(s.waiting().length, 1);
  await s.answer();
  equal(answered, true, 'once they have answered');
  answered = false;
  list.modelsChanged([3]).then(() => (answered = true));
  await s.refuse(() => true, new Error('gone'));
  equal(answered, true, 'a read that fails has answered too');
});

test('an empty list hears of the models a scan finds', async () => {
  const s = fakeServer(0);
  const list = createListWindow({ read: s.read, settle: 0 });
  list.setQuery('');
  await s.answer();
  equal(list.total, 0);
  list.modelsChanged([1, 2]);
  equal(s.waiting().length, 1, 'the first window is read again');
  s.total = 2;
  await s.answer();
  equal(list.total, 2);
  equal(list.at(1)?.id, 2);
});

test('a model changed while a query is read is read again after it', async () => {
  for (const first of [true, false]) {
    const s = fakeServer(2);
    const list = createListWindow({ read: s.read, settle: 0 });
    if (!first) {
      list.setQuery('');
      await s.answer();
    }
    list.setQuery('moon');
    list.modelsChanged([3]); // a scan wrote it while the query was on its way
    s.total = 3;
    await s.answer((a) => a.q === 'moon');
    equal(s.waiting().map((a) => a.q).join(), 'moon', `${first ? 'the first' : 'a new'} query is read again, and only it`);
    await s.answer((a) => a.q === 'moon');
    equal(list.total, 3);
  }
});

test('a list that’s gone asks for nothing and changes nothing', async () => {
  const s = fakeServer(10);
  let changes = 0;
  const list = createListWindow({ read: s.read, changed: () => changes++ });
  list.setQuery('x');
  list.destroy();
  await s.answer();
  equal(changes, 0);
  equal(list.query, null);
});

test('a window read again tells the first row that holds another model, or -1 when none does', async () => {
  const s = fakeServer(1000);
  const moved = [];
  const list = createListWindow({ read: s.read, changed: (c) => moved.push(c.moved) });
  list.setQuery('');
  await s.answer();
  list.need(0, 20);
  list.refresh();
  await s.answer();
  equal(moved.at(-1), -1, 'the same models in the same rows');
  list.refresh();
  const items = Array.from({ length: WINDOW }, (_, i) => model(i === 5 ? 9999 : i + 1));
  await s.answer(() => true, { total: 1000, offset: 0, took: 1, sort: '-added', items });
  equal(moved.at(-1), 5, 'the row whose model changed');
  list.destroy();
});

test('a grouped read keeps its groups beside the rows, the newest answer’s', async () => {
  const s = fakeServer(10);
  const list = createListWindow({ read: s.read });
  list.setQuery('a');
  list.setQuery('b');
  const groups = (key) => [{ key, count: 10, size: 1, offset: 0 }];
  await s.answer((a) => a.q === 'b', { total: 10, offset: 0, items: [], took: 1, sort: '-added', groups: groups('b'), at: 2000 });
  await s.answer((a) => a.q === 'a', { total: 10, offset: 0, items: [], took: 1, sort: '-added', groups: groups('a'), at: 1000 });
  equal(list.groups[0].key, 'b', 'an earlier query’s groups are dropped with its rows');
  equal(list.readAt, 2000, 'and its clock, which a range is sent back with');
  list.refresh();
  await s.answer(() => true, { total: 10, offset: 0, items: [], took: 1, sort: '-added', groups: null, at: 3000 });
  equal(list.groups, null, 'a read with no grouping has none');
  equal(list.readAt, 3000, 'a read again keeps its own clock');
});
