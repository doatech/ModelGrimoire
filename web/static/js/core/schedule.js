// When work runs: one DOM patch per animation frame (docs/frontend.md,
// "Rendering"), and saves that wait for a pause.

// perFrame returns a function that asks for fn to run on the next animation
// frame. Calls before then share that one run.
export function perFrame(fn, { raf = globalThis.requestAnimationFrame.bind(globalThis) } = {}) {
  let asked = false;
  return () => {
    if (asked) return;
    asked = true;
    raf(() => {
      asked = false;
      fn();
    });
  };
}

// debounce returns a function that runs fn with its latest arguments once ms
// have passed without another call. flush runs a waiting call now, cancel
// drops it.
export function debounce(fn, ms, { setTimer = globalThis.setTimeout.bind(globalThis), clearTimer = globalThis.clearTimeout.bind(globalThis) } = {}) {
  let timer = null;
  let args = null;
  const run = () => {
    timer = null;
    const a = args;
    args = null;
    fn(...a);
  };
  const call = (...a) => {
    args = a;
    if (timer !== null) clearTimer(timer);
    timer = setTimer(run, ms);
  };
  call.cancel = () => {
    if (timer !== null) clearTimer(timer);
    timer = null;
    args = null;
  };
  call.flush = () => {
    if (timer === null) return;
    clearTimer(timer);
    run();
  };
  return call;
}

// throttle returns a function that runs fn at most once every ms: at once
// when it hasn't run for ms, else once more when the ms are up, however
// often it was called meanwhile. cancel drops a waiting run.
export function throttle(fn, ms, { setTimer = globalThis.setTimeout.bind(globalThis), clearTimer = globalThis.clearTimeout.bind(globalThis), now = () => performance.now() } = {}) {
  let last = -Infinity;
  let timer = null;
  const run = () => {
    timer = null;
    last = now();
    fn();
  };
  const call = () => {
    if (timer !== null) return;
    const wait = last + ms - now();
    if (wait <= 0) run();
    else timer = setTimer(run, wait);
  };
  call.cancel = () => {
    if (timer !== null) clearTimer(timer);
    timer = null;
  };
  return call;
}

// paced returns pace(target, key, draw): draw runs at most once every ms
// for a target, at once when it hasn't for ms, else the newest draw given
// when the ms are up. A new key (another download drawn on a reused row, a
// figure that stops being live) draws at once. A live figure read twice a
// second jumps; once a second it holds still to be read. cancel
// drops the draws that wait.
export function paced(ms, { setTimer = globalThis.setTimeout.bind(globalThis), clearTimer = globalThis.clearTimeout.bind(globalThis), now = () => performance.now() } = {}) {
  const held = new WeakMap();
  const waiting = new Set();
  const pace = (target, key, draw) => {
    const t = now();
    const s = held.get(target);
    if (s && s.key === key && t - s.at < ms) {
      s.draw = draw;
      if (s.timer === null) {
        waiting.add(s);
        s.timer = setTimer(() => {
          waiting.delete(s);
          s.timer = null;
          s.at = now();
          s.draw();
        }, s.at + ms - t);
      }
      return;
    }
    if (s && s.timer !== null) {
      clearTimer(s.timer);
      waiting.delete(s);
    }
    held.set(target, { key, at: t, timer: null, draw });
    draw();
  };
  pace.cancel = () => {
    for (const s of waiting) {
      clearTimer(s.timer);
      s.timer = null;
    }
    waiting.clear();
  };
  return pace;
}

// afterAll runs fn once every one of results has settled (a result that
// isn't a promise counts as settled), or ms after the call if one hasn't by
// then, so a read that hangs never holds fn back for good.
export function afterAll(results, fn, ms, { setTimer = globalThis.setTimeout.bind(globalThis), clearTimer = globalThis.clearTimeout.bind(globalThis) } = {}) {
  let done = false;
  const run = () => {
    if (done) return;
    done = true;
    clearTimer(timer);
    fn();
  };
  const timer = setTimer(run, ms);
  Promise.allSettled(results).then(run);
}

// inTurn returns a function that runs fn once the runs given before it for the
// same key have ended, so the writes to one thing reach the server in the
// order they were asked and never cross. It answers what fn answers; a run
// that fails doesn't stop the next.
export function inTurn() {
  const last = new Map();
  return (key, fn) => {
    const run = (last.get(key) ?? Promise.resolve()).then(fn);
    const ended = run.then(() => {}, () => {});
    last.set(key, ended);
    ended.then(() => {
      if (last.get(key) === ended) last.delete(key);
    });
    return run;
  };
}
