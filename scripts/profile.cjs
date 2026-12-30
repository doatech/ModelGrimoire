#!/usr/bin/env node
// What the page costs the browser, measured on the running app in headless Chromium at
// 1440×900 (docs/performance.md, "Measuring"; #305): for each scenario, the frames it kept
// and the main thread's time by the browser's own counters (style, layout, script, all).
//
//   node scripts/profile.cjs <the app's address, token and all> [scenario ...] [--trace] [--times 3]
//
// Scenarios, all of them when none is named:
//   paint      the page loaded again, to the Library's first row painted (its time, not frames)
//   scroll     the Library's list a screen a frame, its rows read (the budget test's scroll)
//   wheel      the list by the wheel, 150 ticks
//   pointer    the pointer crossing the sidebar and the rows
//   keys       the focus moved down 60 rows by the arrow
//   filter     Filter opened, its query typed, cleared, closed
//   search     Search opened, typed in, closed
//   dialog     Delete's dialog opened on a row and cancelled three times
//   model      a model's page opened from the list by Enter, and Back, three times
//   pane       a model's Details shown and put away as a sheet, six times, at 1000×900
//   place      the rail: Downloads, Tidy up, Activity and back to the Library, twice
//   events     two downloads and a scan: their events at twice the server's rate, put into
//              the page's own stream, as the app refuses to download from this machine; also
//              the time from an event put in to its words on the screen
//
// --trace also says where the time went: tasks over 16 ms, each style or layout over 4 ms
// with how many elements it styled and what ran it, and the functions that took most.
// Style far over script, with many elements a pass, is the browser working out styles it
// could have reused: frontend.md, "Performance", says what makes it.
//
// It wants a large library to mean anything. The budget test makes one and leaves it:
//   MG_KEEP=/tmp/big MG_BUDGETS=1 MG_LARGE=1 go test ./web -run TestTheAppBudget
//   go run ./cmd/modelgrimoire -no-gui -dev -data /tmp/big/data      (prints the address)
// To compare two commits, run each from its own worktree on its own copy of the data
// folder, one after the other: the numbers move with whatever else the machine does.
const { chromium } = require('playwright');

const args = process.argv.slice(2);
const flag = (name, takes) => {
  const i = args.indexOf(name);
  if (i < 0) return undefined;
  return takes ? args.splice(i, 2)[1] : (args.splice(i, 1), true);
};
const trace = flag('--trace');
const times = Number(flag('--times', true) || 3);
const [url, ...asked] = args;
if (!url) {
  console.error('usage: profile.cjs <address> [scenario ...] [--trace] [--times n]');
  process.exit(2);
}
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// frames follows the page's frames while fn runs: how many, and how late.
async function frames(page, fn) {
  await page.evaluate(() => {
    window.__frames = [];
    const f = (now) => {
      window.__frames.push(now);
      window.__raf = requestAnimationFrame(f);
    };
    window.__raf = requestAnimationFrame(f);
  });
  await fn();
  return page.evaluate(() => {
    cancelAnimationFrame(window.__raf);
    const t = window.__frames;
    const gaps = t.slice(1).map((x, i) => x - t[i]);
    return { frames: gaps.length, mean: gaps.reduce((a, b) => a + b, 0) / gaps.length, late: gaps.filter((g) => g > 20).length, slowest: Math.max(...gaps) };
  });
}

// The selectors the scenarios wait on.
const ROW = '.library-list .library-row[data-id] .row-name';

// focusRow puts focus on the list's first row, then the arrow moves it down i rows.
async function focusRow(page, i) {
  await page.focus('.library-list .library-row[data-id]');
  for (let k = 0; k < i; k++) await page.keyboard.press('ArrowDown');
}

// typed types words a key at a time, then answers how long after the last key the
// page drew the frame after the server's answer to it (a read of path whose query
// holds the words), in the page's own clock.
async function typed(page, words, path) {
  for (const c of words.slice(0, -1)) {
    await page.keyboard.type(c);
    await sleep(60);
  }
  const answered = page.waitForResponse((r) => {
    const u = new URL(r.url());
    return u.pathname === path && (u.searchParams.get('q') ?? '').includes(words);
  });
  const t0 = await page.evaluate(() => performance.now());
  await page.keyboard.type(words.slice(-1));
  await answered;
  return page.evaluate((t0) => new Promise((resolve) => requestAnimationFrame(() => resolve(performance.now() - t0))), t0);
}

// back goes back to the Library's list and waits for its rows.
async function back(page) {
  await page.goBack();
  await page.waitForSelector(ROW);
}

const scenarios = {
  paint: (page) => ({
    run: async () => {
      const t0 = Date.now();
      await page.reload();
      await page.waitForFunction((sel) => document.querySelector(sel)?.textContent, ROW, { polling: 'raf' });
      return { painted: Date.now() - t0 };
    },
  }),
  async scroll(page) {
    const run = () => page.evaluate(() => new Promise((resolve) => {
      const s = document.querySelector('.library-list');
      s.scrollTop = 0;
      const t = [];
      let rows = 0;
      const step = (now) => {
        t.push(now);
        rows = Math.max(rows, s.querySelectorAll('.row').length);
        if (t.length > 240 || s.scrollTop + s.clientHeight >= s.scrollHeight) {
          const gaps = t.slice(1).map((x, i) => x - t[i]);
          resolve({ frames: gaps.length, mean: gaps.reduce((a, b) => a + b) / gaps.length, late: gaps.filter((g) => g > 20).length, slowest: Math.max(...gaps), rows });
          return;
        }
        s.scrollTop += s.clientHeight;
        requestAnimationFrame(step);
      };
      requestAnimationFrame(step);
    }));
    return { before: run, run }; // once before, to read the rows
  },
  wheel: (page) => ({
    run: () => frames(page, async () => {
      await page.mouse.move(800, 500);
      for (let i = 0; i < 150; i++) {
        await page.mouse.wheel(0, 100);
        await sleep(8);
      }
      await sleep(300);
    }),
  }),
  pointer: (page) => ({
    run: () => frames(page, async () => {
      await page.mouse.move(140, 400);
      for (let k = 0; k < 4; k++) {
        await page.mouse.move(800, 300 + k * 40, { steps: 12 });
        await sleep(250);
        for (let y = 200; y < 800; y += 8) {
          await page.mouse.move(800 + (y % 50), y);
          await sleep(8);
        }
        await page.mouse.move(140, 400 + k * 30, { steps: 12 });
        await sleep(250);
      }
    }),
  }),
  keys: (page) => ({
    before: () => focusRow(page, 3),
    run: () => frames(page, async () => {
      for (let i = 0; i < 60; i++) {
        await page.keyboard.press('ArrowDown');
        await sleep(30);
      }
      await sleep(300);
    }),
  }),
  filter: (page) => ({
    run: async () => {
      let took;
      const f = await frames(page, async () => {
        await page.click('.library-filter');
        await page.waitForSelector('.filter-query input');
        await page.focus('.filter-query input');
        took = await typed(page, 'moon', '/api/models');
        await sleep(600);
      for (let i = 0; i < 4; i++) {
        await page.keyboard.press('Backspace');
        await sleep(60);
      }
        await sleep(600);
        await page.keyboard.press('Escape');
        await sleep(300);
      });
      return { ...f, lastKey: took };
    },
  }),
  search: (page) => ({
    run: async () => {
      let took;
      const f = await frames(page, async () => {
        await page.keyboard.press('Control+f');
        await page.waitForSelector('.search-input');
        took = await typed(page, 'lake', '/api/search');
        await sleep(600);
        await page.keyboard.press('Escape');
        await sleep(300);
      });
      return { ...f, lastKey: took };
    },
  }),
  dialog: (page) => ({
    before: () => focusRow(page, 3),
    run: () => frames(page, async () => {
      for (let i = 0; i < 3; i++) {
        await page.keyboard.press('Delete');
        await page.waitForSelector('.stage[open] .dialog');
        await sleep(400);
        await page.keyboard.press('Escape');
        await sleep(400);
      }
    }),
  }),
  model: (page) => ({
    before: () => focusRow(page, 3),
    run: () => frames(page, async () => {
      for (let i = 0; i < 3; i++) {
        await page.keyboard.press('Enter');
        await page.waitForFunction(() => location.hash.startsWith('#/model/') && document.querySelector('.model-pane'));
        await sleep(400);
        await back(page);
        await sleep(400);
      }
    }),
  }),
  pane: (page) => ({
    before: async () => {
      await page.setViewportSize({ width: 1000, height: 900 });
      await focusRow(page, 3);
      const id = await page.evaluate(() => document.activeElement.dataset.id);
      await page.evaluate((id) => { location.hash = `#/model/${id}/overview`; }, id);
      await page.waitForSelector('.model-details-pill:not([hidden])');
      await sleep(400);
    },
    run: () => frames(page, async () => {
      for (let i = 0; i < 6; i++) {
        await page.click('.model-details-pill');
        await sleep(400);
        await page.keyboard.press('Escape');
        await sleep(400);
      }
    }),
  }),
  place: (page) => ({
    run: () => frames(page, async () => {
      for (let k = 0; k < 2; k++) {
        for (const p of ['downloads', 'tidy', 'activity', 'library']) {
          await page.click(`.rail-place[data-place="${p}"]`);
          await page.waitForSelector(`.rail-place[data-place="${p}"][aria-current="page"]`);
          await sleep(400);
        }
        await page.waitForSelector(ROW);
      }
    }),
  }),
  events: (page) => {
    const MB = 1024 ** 2;
    const dl = (id, extra) => ({ id, state: 'queued', position: id, title: `Model ${id}`, file: `m${id}.safetensors`, dest: { root: 'r1', path: 'loras/SDXL' }, size: 6000 * MB, doneBytes: 0, speed: 0, eta: 0, connections: 0, source: 'civitai', host: 'civitai.com', link: `https://civitai.com/api/download/models/${id}`, sha256: 'ab', note: '', kind: 'lora', base: 'SDXL', reading: null, error: null, attempts: 0, retryAt: null, checked: false, created: new Date().toISOString(), started: null, finished: null, removed: null, ...extra });
    let seq = 1e9; // after any the server has sent
    const send = (event, data) => page.evaluate(([e, d, id]) => window.__inject(`id: ${id}\nevent: ${e}\ndata: ${JSON.stringify(d)}\n\n`), [event, data, seq++]);
    const scan = (extra) => ({ id: 990001, kind: 'scan', state: 'running', title: 'Reading the library', byPerson: false, stopping: false, ...extra });
    let note = 0;
    return {
      before: async () => {
        for (let i = 1; i <= 12; i++) await send('download.changed', dl(900000 + i, i <= 2 ? { state: 'downloading', speed: 40 * MB, connections: 16, started: new Date().toISOString() } : {}));
        await send('job.added', scan({ progress: { done: 0, total: 20000, note: 'Main/loras/a.safetensors' } }));
        await page.waitForSelector('.library-reading-file');
        await sleep(300);
      },
      run: async () => {
        // An event to the screen: a scan's note put in, to its file's name shown.
        const took = [];
        for (let i = 0; i < 5; i++) {
          const file = `seen_${++note}.safetensors`;
          const t0 = await page.evaluate(() => performance.now());
          await send('job.changed', scan({ progress: { done: note, total: 20000, note: `Main/loras/${file}` } }));
          took.push(await page.evaluate(([f, t0]) => new Promise((resolve) => {
            const look = () => (document.querySelector('.library-reading-file')?.textContent.endsWith(f) ? resolve(performance.now() - t0) : requestAnimationFrame(look));
            look();
          }), [file, t0]));
          await sleep(150);
        }
        const f = await frames(page, async () => {
          const ids = await page.evaluate(() => [...document.querySelectorAll('.library-row[data-id]')].slice(0, 5).map((r) => Number(r.dataset.id)));
          for (let t = 0; t < 32; t++) {
            for (const k of [1, 2]) await send('download.progress', { id: 900000 + k, doneBytes: (t + 1) * 20 * MB * k, speed: (30 + (t % 7)) * MB, eta: 100 - t, connections: 16 });
            await send('job.changed', scan({ progress: { done: t * 600, total: 20000, note: `Main/loras/m${t}.safetensors` } }));
            if (t % 3 === 0 && ids.length) await send('models.changed', { ids });
            await sleep(125);
          }
        });
        return { ...f, toScreen: took };
      },
    };
  },
};

// The page's event stream with a way in for events of our own.
function tapEvents() {
  const real = window.fetch.bind(window);
  window.fetch = async (url, init) => {
    const res = await real(url, init);
    if (!String(url).includes('/api/events') || !res.body) return res;
    const enc = new TextEncoder();
    const { readable, writable } = new TransformStream();
    const w = writable.getWriter();
    window.__inject = (text) => w.write(enc.encode(text));
    (async () => {
      const r = res.body.getReader();
      for (;;) {
        const { value, done } = await r.read();
        if (done) break;
        await w.write(value);
      }
    })().catch(() => {});
    return new Response(readable, { status: res.status, headers: res.headers });
  };
}

// causes reads a trace of the run: what was slow, and what ran it.
function causes(events, profile) {
  const byThread = {};
  for (const e of events) if (e.ph === 'X') (byThread[`${e.pid}:${e.tid}`] ??= []).push(e);
  const main = Object.values(byThread).sort((a, b) => b.length - a.length)[0] || [];
  console.log(`    tasks over 16 ms: ${main.filter((e) => e.name === 'RunTask' && e.dur > 16000).length}`);
  const t0 = main[0]?.ts ?? 0;
  const callers = main.filter((e) => ['EventDispatch', 'FunctionCall', 'FireAnimationFrame', 'TimerFire'].includes(e.name));
  const big = main.filter((e) => (e.name === 'UpdateLayoutTree' || e.name === 'Layout') && e.dur > 4000);
  for (const e of big.slice(0, 12)) {
    const by = callers.filter((c) => c.ts <= e.ts && c.ts + c.dur >= e.ts + e.dur).map((c) => c.name + (c.args?.data?.type ? `:${c.args.data.type}` : '') + (c.args?.data?.functionName ? `:${c.args.data.functionName}` : '')).join(' > ');
    console.log(`    ${e.name === 'Layout' ? 'layout' : 'style '} ${(e.dur / 1000).toFixed(1).padStart(5)} ms at ${((e.ts - t0) / 1000).toFixed(0).padStart(5)} ms${e.args?.elementCount ? `, ${e.args.elementCount} elements` : ''}${by ? `, in ${by}` : ', at the frame'}`);
  }
  if (big.length > 12) console.log(`    and ${big.length - 12} more over 4 ms`);
  const self = {};
  const byId = new Map(profile.nodes.map((n) => [n.id, n]));
  profile.samples.forEach((id, i) => {
    const f = byId.get(id).callFrame;
    if (!f.url) return; // the browser's own: idle, program, garbage
    const k = `${f.functionName || '(anonymous)'} ${f.url.split('/').slice(-2).join('/')}:${f.lineNumber + 1}`;
    self[k] = (self[k] || 0) + profile.timeDeltas[i] / 1000;
  });
  for (const [k, v] of Object.entries(self).sort((a, b) => b[1] - a[1]).slice(0, 8)) console.log(`    ${v.toFixed(1).padStart(7)} ms in ${k}`);
}

(async () => {
  const names = asked.length ? asked : Object.keys(scenarios);
  for (const n of names) if (!scenarios[n]) throw new Error(`no scenario ${n}: ${Object.keys(scenarios).join(', ')}`);
  const browser = await chromium.launch();
  console.log('scenario     frames  a second  over 20 ms  slowest |  style  layout  script     all  (ms of the main thread)');
  for (const name of names) {
    // A page for each scenario, so none starts in the state the last left.
    const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
    page.on('console', (m) => m.type() === 'error' && console.log(`    the page: ${m.text()}`));
    await page.addInitScript(tapEvents);
    // On the Library, whatever place the app kept from the last run (security.md: a route
    // beside the token is kept).
    await page.goto(url.replace('#token=', '#/library&token='));
    await page.waitForFunction((sel) => document.querySelector(sel)?.textContent, ROW);
    await sleep(1500);
    const cdp = await page.context().newCDPSession(page);
    await cdp.send('Performance.enable');
    const metrics = async () => Object.fromEntries((await cdp.send('Performance.getMetrics')).metrics.map((m) => [m.name, m.value]));
    const s = await scenarios[name](page);
    await s.before?.();
    for (let i = 0; i < times; i++) {
      await sleep(400);
      const a = await metrics();
      const f = await s.run();
      const b = await metrics();
      // A page loaded again starts its counters again: they are the run's alone.
      const ms = (k) => ((b[k] - (f.painted !== undefined ? 0 : a[k])) * 1000).toFixed(0).padStart(6);
      const shape = f.painted !== undefined
        ? `painted after ${f.painted} ms`.padStart(44)
        : `${String(f.frames).padStart(7)} ${(1000 / f.mean).toFixed(1).padStart(9)} ${String(f.late).padStart(11)} ${f.slowest.toFixed(0).padStart(8)}`;
      console.log(`${name.padEnd(11)} ${shape} | ${ms('RecalcStyleDuration')} ${ms('LayoutDuration')}  ${ms('ScriptDuration')}  ${ms('TaskDuration')}`);
      if (f.rows !== undefined) console.log(`    at most ${f.rows} rows in the page`);
      if (f.lastKey !== undefined) console.log(`    the last key to its answer drawn: ${f.lastKey.toFixed(0)} ms`);
      if (f.toScreen) console.log(`    an event to the screen: ${f.toScreen.map((t) => t.toFixed(0)).join(', ')} ms`);
    }
    if (trace) {
      // Once more under a trace, whose own cost is why its times aren't the ones above.
      const events = [];
      cdp.on('Tracing.dataCollected', (d) => events.push(...d.value));
      await cdp.send('Profiler.enable');
      await cdp.send('Profiler.setSamplingInterval', { interval: 200 });
      await cdp.send('Tracing.start', { transferMode: 'ReportEvents', traceConfig: { includedCategories: ['devtools.timeline', 'disabled-by-default-devtools.timeline'] } });
      await cdp.send('Profiler.start');
      await s.run();
      const { profile } = await cdp.send('Profiler.stop');
      const done = new Promise((r) => cdp.once('Tracing.tracingComplete', r));
      await cdp.send('Tracing.end');
      await done;
      causes(events, profile);
    }
    await page.close();
  }
  await browser.close();
})().catch((err) => {
  console.error(err.message);
  process.exit(1);
});
