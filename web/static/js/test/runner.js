// A tiny test runner for the browser. go test ./web opens test.html headless
// and reads the result.

const tests = [];

// How long one test may take. A test that waits on a timer of the code's
// moves the fake clock instead, so this is only for a hang, which it names.
export const TEST_MS = 5000;

// The timers as the browser has them, kept for the runner and the fake
// clock's own waits while a test has the clock in their place, and its fetch
// for the runner's reports.
const real = {
  setTimeout: globalThis.setTimeout.bind(globalThis),
  clearTimeout: globalThis.clearTimeout.bind(globalThis),
  setInterval: globalThis.setInterval.bind(globalThis),
  clearInterval: globalThis.clearInterval.bind(globalThis),
  now: Date.now,
  perf: performance.now,
  fetch: globalThis.fetch.bind(globalThis),
};

let clock = null;

// What the running test leaves to take down, and what every test does.
let ends = [];
const everyEnd = [];

export function test(name, fn) {
  tests.push({ name, fn });
}

// atEnd has fn run when the running test ends, passed or failed, so a test
// that fails before taking its mount down doesn't fail the ones after it.
// It returns fn run at most once, for the test to call itself.
export function atEnd(fn) {
  let ran = false;
  const once = () => {
    if (ran) return;
    ran = true;
    fn();
  };
  ends.push(once);
  return once;
}

// afterEach has fn run at the end of every test from now on, after the
// test's own atEnd.
export function afterEach(fn) {
  everyEnd.push(fn);
}

// tidy runs what the test left, the last first, then every test's; it gives
// the first error.
function tidy() {
  const left = ends.reverse();
  ends = [];
  let first = null;
  for (const fn of [...left, ...everyEnd]) {
    try {
      fn();
    } catch (err) {
      first ??= err;
    }
  }
  if (first) throw first;
}

const show = (v) => (typeof v === 'string' ? JSON.stringify(v) : String(v));

export function equal(actual, expected, what = '') {
  if (!Object.is(actual, expected)) {
    throw new Error(`${what ? what + ': ' : ''}expected ${show(expected)}, got ${show(actual)}`);
  }
}

export function deepEqual(actual, expected, what = '') {
  const a = JSON.stringify(actual);
  const e = JSON.stringify(expected);
  if (a !== e) throw new Error(`${what ? what + ': ' : ''}expected ${e}, got ${a}`);
}

export function throws(fn, what = '') {
  try {
    fn();
  } catch {
    return;
  }
  throw new Error(`${what ? what + ': ' : ''}expected an error`);
}

// pause waits on the browser's own clock, for the browser's own work (a
// file read, a dialog opening), which a fake clock doesn't move.
export const pause = (ms) => new Promise((resolve) => real.setTimeout(resolve, ms));

// settled waits for promises already running to finish.
export const settled = () => pause(0);

// until waits for cond to hold, asking every 5 ms on the browser's clock for
// up to ms, and fails saying what it waited for. A test waits with it for
// work whose end no frame or promise of the test's marks (a timer of the
// page's on the real clock, a file read), never with a number of milliseconds.
export async function until(cond, what = 'a change', ms = 3000) {
  const end = real.perf.call(performance) + ms;
  while (!cond()) {
    if (real.perf.call(performance) >= end) throw new Error(`timed out waiting for ${what}`);
    await pause(5);
  }
}

// fakeClock puts a clock of the test's in place of setTimeout, setInterval,
// Date.now and performance.now until the test ends, starting at start (a
// time in ms; now by default): time stands still but for advance(ms), which
// runs the timers that fall due, in order, each at its time, letting what
// they start settle after each. Under it a test waits on the code's timers
// (a debounce, a pause's end) in no time at all.
export function fakeClock(start = real.now()) {
  if (clock) return clock.api;
  let now = start;
  const since = real.perf.call(performance) - start; // performance.now runs on with the clock
  let next = 1;
  const timers = new Map(); // id → { at, fn, args, every }
  const add = (fn, ms, args, every) => {
    const id = next++;
    timers.set(id, { at: now + Math.max(0, Number(ms) || 0), fn, args, every });
    return id;
  };
  const clear = (id) => {
    timers.delete(id);
  };
  globalThis.setTimeout = (fn, ms, ...args) => add(fn, ms, args, 0);
  globalThis.setInterval = (fn, ms, ...args) => add(fn, ms, args, Math.max(1, Number(ms) || 0));
  globalThis.clearTimeout = clear;
  globalThis.clearInterval = clear;
  Date.now = () => now;
  performance.now = () => now + since;
  const api = {
    now: () => now,
    async advance(ms) {
      const until = now + ms;
      await settled();
      for (;;) {
        let id = 0;
        let due = null;
        for (const [k, t] of timers) {
          if (t.at <= until && (!due || t.at < due.at)) [id, due] = [k, t];
        }
        if (!due) break;
        now = due.at;
        if (due.every) due.at += due.every;
        else timers.delete(id);
        due.fn(...due.args);
        await settled();
      }
      now = until;
      await settled();
    },
  };
  clock = {
    api,
    restore() {
      globalThis.setTimeout = real.setTimeout;
      globalThis.setInterval = real.setInterval;
      globalThis.clearTimeout = real.clearTimeout;
      globalThis.clearInterval = real.clearInterval;
      Date.now = real.now;
      delete performance.now; // the prototype's again
    },
  };
  return api;
}

// within runs a test up to TEST_MS on the browser's clock.
function within(fn) {
  let timer;
  const late = new Promise((_, reject) => {
    timer = real.setTimeout(() => reject(new Error(`no end within ${TEST_MS / 1000} s`)), TEST_MS);
  });
  return Promise.race([Promise.resolve().then(fn), late]).finally(() => real.clearTimeout(timer));
}

export async function run() {
  // Under go test the page reports back to the test server: that it has
  // started, each test as it begins, with what failed so far, then its
  // result. A run cut short by the server's limit still names its failures,
  // and a page a test blocks, that test.
  const report = new URLSearchParams(location.search).has('report');
  const post = (path, body) =>
    real.fetch(path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }).catch(() => {});
  if (report) await post('/__started', { total: tests.length });
  const failures = [];
  const slow = [];
  for (const [i, t] of tests.entries()) {
    if (report) post('/__progress', { done: i, total: tests.length, running: t.name, failures });
    const began = real.now();
    let failed = false;
    try {
      await within(t.fn);
    } catch (err) {
      failed = true;
      failures.push(`${t.name}: ${err.message}`);
    }
    try {
      tidy();
    } catch (err) {
      // After a failure, what is left can be half made: the failure is the news.
      if (!failed) failures.push(`${t.name}: at its end: ${err.message}`);
    } finally {
      clock?.restore();
      clock = null;
    }
    const took = real.now() - began;
    if (took >= 500) slow.push(`${t.name}: ${took} ms`);
  }
  const out = document.getElementById('result');
  const status = failures.length ? 'fail' : 'pass';
  out.dataset.status = status;
  out.textContent = `${status.toUpperCase()} ${tests.length - failures.length}/${tests.length}`;
  document.getElementById('failures').textContent = failures.join('\n');
  if (report) post('/__report', { status, passed: tests.length - failures.length, total: tests.length, failures, slow });
}
