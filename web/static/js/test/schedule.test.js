import { afterAll, debounce, inTurn, paced, perFrame, throttle } from '../core/schedule.js';
import { deepEqual, equal, test } from './runner.js';
import { settled } from './fakeapi.js';

test('perFrame runs once per frame however often it is asked', () => {
  const frames = [];
  let runs = 0;
  const ask = perFrame(() => runs++, { raf: (fn) => frames.push(fn) });
  ask();
  ask();
  ask();
  equal(frames.length, 1, 'one frame asked for');
  frames.shift()();
  equal(runs, 1);
  ask();
  equal(frames.length, 1, 'a new frame after the run');
});

test('debounce waits for a pause and keeps the last arguments', () => {
  const timers = new Map();
  let next = 0;
  const setTimer = (fn) => (timers.set(++next, fn), next);
  const clearTimer = (id) => timers.delete(id);
  const got = [];
  const save = debounce((v) => got.push(v), 400, { setTimer, clearTimer });
  save(1);
  save(2);
  equal(timers.size, 1, 'one timer waits');
  [...timers.values()][0]();
  equal(got.join(), '2');
  save(3);
  save.flush();
  equal(got.join(), '2,3', 'flush runs it at once');
  save.flush();
  equal(got.join(), '2,3', 'nothing waits after a flush');
  save(4);
  save.cancel();
  equal(timers.has(next), false, 'cancel stops its timer');
  save.flush();
  equal(got.join(), '2,3', 'and drops the call');
});

test('throttle runs at once, then at most once a period', () => {
  const timers = new Map();
  let next = 0;
  let t = 1000;
  const setTimer = (fn, ms) => (timers.set(++next, { fn, ms }), next);
  const clearTimer = (id) => timers.delete(id);
  let runs = 0;
  const reread = throttle(() => runs++, 500, { setTimer, clearTimer, now: () => t });
  reread();
  equal(runs, 1, 'the first call runs at once');
  t += 100;
  reread();
  reread();
  equal(runs, 1, 'calls within the period wait');
  equal(timers.size, 1, 'one run waits');
  equal([...timers.values()][0].ms, 400, 'until the period is up');
  t += 400;
  const [[id, w]] = [...timers];
  timers.delete(id);
  w.fn();
  equal(runs, 2, 'and then runs once');
  t += 600;
  reread();
  equal(runs, 3, 'after a quiet period it runs at once again');
  t += 10;
  reread();
  reread.cancel();
  equal(timers.size, 0, 'cancel drops the waiting run');
});

test('afterAll waits for every read, or for its time, and runs once', async () => {
  const timers = new Map();
  let next = 0;
  const setTimer = (fn, ms) => (timers.set(++next, { fn, ms }), next);
  const clearTimer = (id) => timers.delete(id);
  let answer;
  const rows = new Promise((resolve) => (answer = resolve));
  let runs = 0;
  afterAll([rows, undefined], () => runs++, 1000, { setTimer, clearTimer });
  await settled();
  equal(runs, 0, 'not while a read is on its way');
  answer();
  await settled();
  equal(runs, 1, 'once it has answered');
  equal(timers.size, 0, 'and its timer is dropped');

  let refuse;
  afterAll([new Promise((_, reject) => (refuse = reject))], () => runs++, 1000, { setTimer, clearTimer });
  refuse(new Error('gone'));
  await settled();
  equal(runs, 2, 'a read that fails has answered too');

  afterAll([new Promise(() => {})], () => runs++, 1000, { setTimer, clearTimer });
  const [[, w]] = [...timers];
  equal(w.ms, 1000);
  w.fn();
  equal(runs, 3, 'a read that hangs holds it back only until its time');
  await settled();
  equal(runs, 3);
});

test('inTurn runs one key’s runs one after the other, past a failure, and other keys meanwhile', async () => {
  const turn = inTurn();
  const log = [];
  const ends = {};
  const run = (key, name, fail = false) =>
    turn(key, () => {
      log.push(`start ${name}`);
      return new Promise((resolve, reject) => (ends[name] = () => (log.push(`end ${name}`), fail ? reject(new Error(name)) : resolve(name))));
    });
  const a1 = run(1, 'a1', true);
  const a2 = run(1, 'a2');
  const b1 = run(2, 'b1');
  await settled();
  deepEqual(log, ['start a1', 'start b1'], 'a2 waits for a1; b1 goes meanwhile');
  ends.a1();
  let failed = null;
  await a1.catch((err) => (failed = err.message));
  equal(failed, 'a1', 'a run answers its own failure');
  await settled();
  deepEqual(log, ['start a1', 'start b1', 'end a1', 'start a2'], 'a2 goes after a1, which failed');
  ends.a2();
  ends.b1();
  equal(await a2, 'a2');
  equal(await b1, 'b1');
});

test('paced draws at once, then the newest at most once a period; a new key draws at once', () => {
  const timers = new Map();
  let next = 0;
  let t = 1000;
  const setTimer = (fn, ms) => (timers.set(++next, { fn, ms }), next);
  const clearTimer = (id) => timers.delete(id);
  const pace = paced(1000, { setTimer, clearTimer, now: () => t });
  const el = {};
  const got = [];
  pace(el, 'a', () => got.push(1));
  equal(got.join(), '1', 'at once the first time');
  t += 300;
  pace(el, 'a', () => got.push(2));
  t += 200;
  pace(el, 'a', () => got.push(3));
  equal(got.join(), '1', 'held within the second');
  equal(timers.size, 1, 'one timer waits');
  equal([...timers.values()][0].ms, 700, 'until the second is up');
  [...timers.values()][0].fn();
  timers.clear();
  equal(got.join(), '1,3', 'the newest draw, once');
  t += 100;
  pace(el, 'b', () => got.push(4));
  equal(got.join(), '1,3,4', 'a new key draws at once');
  t += 100;
  pace(el, 'b', () => got.push(5));
  equal(timers.size, 1);
  pace(el, 'c', () => got.push(6));
  equal(timers.size, 0, 'a new key drops the draw that waited');
  equal(got.join(), '1,3,4,6');
  pace(el, 'c', () => got.push(7));
  pace.cancel();
  equal(timers.size, 0, 'cancel drops what waits');
  pace({}, 'c', () => got.push(8));
  equal(got.join(), '1,3,4,6,8', 'each target is paced by itself');
});
